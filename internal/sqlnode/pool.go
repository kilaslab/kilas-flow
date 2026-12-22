package sqlnode

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/kilaslab/kilas-flow/internal/idleconn"
)

// Defaults for a Pool.
const (
	// DefaultPoolIdle is how many connections one credential may keep open
	// between node runs.
	DefaultPoolIdle = 10
	// DefaultPoolIdleTime is how long an unused connection is kept.
	DefaultPoolIdleTime = time.Minute
	// poolTotalIdle bounds the idle connections of every credential together,
	// so a server with many tenants does not collect file descriptors.
	poolTotalIdle = 200
	// poolConnectionLife ends even a busy connection, so a password changed or
	// a role dropped on the database itself is noticed.
	poolConnectionLife = 5 * time.Minute
	// poolResetTimeout bounds the clean-up between two runs. A server that
	// takes longer has its connection closed instead.
	poolResetTimeout = 5 * time.Second
	// poolRefusalTime is how long a credential whose connections cannot be
	// cleaned is opened afresh for every run before cleaning is tried again.
	poolRefusalTime = 10 * time.Minute
)

// Pool keeps PostgreSQL connections open from one node run to the next.
//
// Opening one costs the database a new process and a password check, several
// milliseconds of its time, which for a workflow that reads one row was more
// than everything else it did.
//
// What a run may assume of a connection does not change:
//
//   - It has the connection to itself, from Open to Close.
//   - It starts with a clean session. Everything a statement can leave behind
//     (settings, roles, temporary tables, advisory locks, prepared statements,
//     cursors, LISTEN) is discarded when the run before it closes, and a
//     connection that cannot be cleaned, or was left inside a transaction, is
//     closed. This is a security property and not tidiness: a workflow that
//     sets the current user for row-level security must not hand that user to
//     the next caller.
//   - It is reached only with the same tenant, the same credential fields and
//     the same allowed domains it was opened with. Changing any of them, or
//     deleting the credential, means the old connection is never handed out
//     again, and it is closed when its idle time is up.
//
// The address was checked when the connection was dialled, and an open socket
// cannot move, so reusing one resolves nothing again.
//
// MySQL is left out: its driver offers no way to reset a session.
type Pool struct {
	perCredential int
	idleTime      time.Duration
	now           func() time.Time

	mu      sync.Mutex
	idle    map[poolKey][]idleConnection // oldest first
	total   int
	refused map[poolKey]time.Time // credentials whose sessions cannot be reset
	closed  bool
	sweep   *time.Timer
	// resets counts the clean-ups still running, which Close waits for.
	resets sync.WaitGroup
}

type poolKey [sha256.Size]byte

type idleConnection struct {
	connection *Connection
	since      time.Time
}

// NewPool keeps at most perCredential idle connections for each credential,
// each for at most idleTime. A perCredential of zero or less keeps none, which
// opens a connection for every node run.
func NewPool(perCredential int, idleTime time.Duration) *Pool {
	if idleTime <= 0 {
		idleTime = DefaultPoolIdleTime
	}
	return &Pool{
		perCredential: perCredential, idleTime: idleTime, now: time.Now,
		idle: map[poolKey][]idleConnection{}, refused: map[poolKey]time.Time{},
	}
}

// key identifies who may share a connection. Every part is length-prefixed, so
// two different credentials can never spell the same key.
func (pool *Pool) key(driver Driver, fields map[string]string, guard Guard) poolKey {
	digest := sha256.New()
	write := func(value string) {
		var size [8]byte
		binary.BigEndian.PutUint64(size[:], uint64(len(value)))
		digest.Write(size[:])
		digest.Write([]byte(value))
	}
	write(string(driver))
	write(guard.Tenant)
	names := make([]string, 0, len(fields))
	for name := range fields {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		write(name)
		write(fields[name])
	}
	domains := slices.Clone(guard.AllowedDomains)
	slices.Sort(domains)
	write(strings.Join(domains, "\n"))
	var key poolKey
	digest.Sum(key[:0])
	return key
}

// take hands out the most recently used idle connection that is still open, if
// there is one.
func (pool *Pool) take(key poolKey) *Connection {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	for {
		waiting := pool.idle[key]
		if len(waiting) == 0 {
			return nil
		}
		last := waiting[len(waiting)-1].connection
		pool.remove(key, len(waiting)-1)
		if idleconn.Quiet(last.socket) {
			return last
		}
		go func() { _ = last.db.Close() }()
	}
}

// remove takes one idle connection off the books. The caller holds the lock.
func (pool *Pool) remove(key poolKey, index int) {
	pool.idle[key] = slices.Delete(pool.idle[key], index, index+1)
	if len(pool.idle[key]) == 0 {
		delete(pool.idle, key)
	}
	pool.total--
}

// give cleans a connection a run is done with and keeps it for the next one.
// It returns at once: the run does not wait for the clean-up.
func (pool *Pool) give(connection *Connection) {
	pool.mu.Lock()
	until, refused := pool.refused[connection.key]
	if refused && !pool.now().Before(until) {
		delete(pool.refused, connection.key)
		refused = false
	}
	if pool.closed || refused || pool.perCredential <= 0 || !pool.now().Before(connection.opened.Add(poolConnectionLife)) {
		pool.mu.Unlock()
		_ = connection.db.Close()
		return
	}
	pool.resets.Add(1)
	pool.mu.Unlock()
	go func() {
		defer pool.resets.Done()
		ctx, cancel := context.WithTimeout(context.Background(), poolResetTimeout)
		defer cancel()
		if err := connection.reset(ctx); err != nil {
			_ = connection.db.Close()
			var refusal *pgconn.PgError
			if errors.As(err, &refusal) {
				// The server answered and will not do it, now or next time.
				pool.mu.Lock()
				pool.refused[connection.key] = pool.now().Add(poolRefusalTime)
				pool.mu.Unlock()
			}
			return
		}
		pool.keep(connection)
	}()
}

func (pool *Pool) keep(connection *Connection) {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	if pool.closed || pool.total >= poolTotalIdle || len(pool.idle[connection.key]) >= pool.perCredential {
		// Outside the lock: closing says goodbye to the server first.
		go func() { _ = connection.db.Close() }()
		return
	}
	pool.idle[connection.key] = append(pool.idle[connection.key], idleConnection{connection: connection, since: pool.now()})
	pool.total++
	if pool.sweep == nil {
		pool.sweep = time.AfterFunc(pool.idleTime, pool.expire)
	}
}

// expire closes the connections nobody has used for the idle time, and comes
// back while any are left.
func (pool *Pool) expire() {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	pool.sweep = nil
	cutoff := pool.now().Add(-pool.idleTime)
	for key, waiting := range pool.idle {
		for len(waiting) > 0 && !waiting[0].since.After(cutoff) {
			stale := waiting[0].connection
			pool.remove(key, 0)
			waiting = pool.idle[key]
			go func() { _ = stale.db.Close() }()
		}
	}
	for key, until := range pool.refused {
		if !pool.now().Before(until) {
			delete(pool.refused, key)
		}
	}
	if pool.total > 0 && !pool.closed {
		pool.sweep = time.AfterFunc(pool.idleTime/2+time.Millisecond, pool.expire)
	}
}

// Idle is how many connections are waiting for a run.
func (pool *Pool) Idle() int {
	if pool == nil {
		return 0
	}
	pool.mu.Lock()
	defer pool.mu.Unlock()
	return pool.total
}

// Close closes every idle connection. One still in use is closed by the run
// that holds it.
func (pool *Pool) Close() {
	if pool == nil {
		return
	}
	pool.mu.Lock()
	pool.closed = true
	if pool.sweep != nil {
		pool.sweep.Stop()
	}
	idle := pool.idle
	pool.idle, pool.total = map[poolKey][]idleConnection{}, 0
	pool.mu.Unlock()
	for _, waiting := range idle {
		for _, entry := range waiting {
			_ = entry.connection.db.Close()
		}
	}
	pool.resets.Wait()
}

// resetSession is DISCARD ALL without DISCARD PLANS, which only throws away
// work the next run would repeat. Spelled out because DISCARD ALL refuses to
// run beside anything else and this has to be one round trip.
const resetSession = "CLOSE ALL; SET SESSION AUTHORIZATION DEFAULT; RESET ALL; DEALLOCATE ALL; UNLISTEN *; " +
	"SELECT pg_advisory_unlock_all(); DISCARD TEMP; DISCARD SEQUENCES"

var errInTransaction = errors.New("the connection was left inside a transaction")

// reset returns the session to the state a new connection starts in.
func (connection *Connection) reset(ctx context.Context) error {
	session, err := connection.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer session.Close()
	return session.Raw(func(driverConnection any) error {
		wrapped, ok := driverConnection.(*stdlib.Conn)
		if !ok {
			return errors.New("not a PostgreSQL connection")
		}
		raw := wrapped.Conn().PgConn()
		if raw.TxStatus() != 'I' {
			return errInTransaction
		}
		connection.socket = raw.Conn()
		return raw.Exec(ctx, resetSession).Close()
	})
}
