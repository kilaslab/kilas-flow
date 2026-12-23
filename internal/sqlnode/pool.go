package sqlnode

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/kilaslab/kilas-flow/internal/idleconn"
	"github.com/kilaslab/kilas-flow/internal/panics"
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
	// poolCheckAfter is how long a connection may wait before it is asked
	// whether it still works. One the server closed shows on the socket; one a
	// firewall forgot does not, and would take a run's whole time limit with it.
	poolCheckAfter   = time.Second
	poolCheckTimeout = 2 * time.Second
	// poolRoomTries and poolRoomPause are how often, and how long apart, a run
	// asks again for a connection from a server that has none left.
	poolRoomTries = 5
	poolRoomPause = 100 * time.Millisecond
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
//     connection that cannot be cleaned, or was left inside a transaction, or
//     whose run called set_config or setseed, is closed. This is a security property and not tidiness: a workflow that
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
	// sharing makes runs take turns with the connections that are kept.
	sharing idleconn.Gate[poolKey]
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

// enter waits its turn for a connection of key, and leave ends the use of one.
func (pool *Pool) enter(ctx context.Context, key poolKey) {
	if pool.perCredential > 0 {
		pool.sharing.Enter(ctx, key, pool.perCredential)
	}
}

func (pool *Pool) leave(key poolKey) {
	if pool.perCredential > 0 {
		pool.sharing.Leave(key)
	}
}

// take hands out the most recently used idle connection that still works, if
// there is one.
func (pool *Pool) take(ctx context.Context, key poolKey) *Connection {
	for ctx.Err() == nil {
		waiting, found := pool.pop(key)
		if !found {
			return nil
		}
		connection := waiting.connection
		open := idleconn.Quiet(connection.session.PgConn().Conn())
		if open && (pool.now().Sub(waiting.since) <= poolCheckAfter || connection.answers(ctx)) {
			return connection
		}
		go func() { _ = connection.db.Close() }()
		if open {
			// It went silent. Whatever did that had longer to do it to the
			// rest, and asking each in turn would cost two seconds apiece.
			pool.drop(func(peer *Connection) bool { return peer.key == key })
		}
	}
	return nil
}

// drop closes the idle connections that match, without waiting for it.
func (pool *Pool) drop(match func(*Connection) bool) {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	for key, waiting := range pool.idle {
		for index := len(waiting) - 1; index >= 0; index-- {
			if peer := waiting[index].connection; match(peer) {
				pool.remove(key, index)
				go func() { _ = peer.db.Close() }()
			}
		}
	}
}

// makeRoom is called when a server has no connection left to give, which may
// be because this pool holds them. One of this credential's own is used if it
// came back meanwhile; otherwise those of every other credential for the same
// server are closed, and the caller dials again.
func (pool *Pool) makeRoom(ctx context.Context, key poolKey, server string) *Connection {
	pool.drop(func(peer *Connection) bool { return peer.server == server && peer.key != key })
	select {
	case <-time.After(poolRoomPause):
	case <-ctx.Done():
	}
	return pool.take(ctx, key)
}

func (pool *Pool) pop(key poolKey) (idleConnection, bool) {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	waiting := pool.idle[key]
	if len(waiting) == 0 {
		return idleConnection{}, false
	}
	last := waiting[len(waiting)-1]
	pool.remove(key, len(waiting)-1)
	return last, true
}

// answers asks an idle connection whether it still works.
func (connection *Connection) answers(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, poolCheckTimeout)
	defer cancel()
	return connection.session.Ping(ctx) == nil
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
		pool.leave(connection.key)
		return
	}
	if !connection.used {
		pool.mu.Unlock()
		if connection.session.IsClosed() || connection.session.PgConn().TxStatus() != 'I' {
			_ = connection.db.Close()
		} else {
			pool.keep(connection)
		}
		pool.leave(connection.key)
		return
	}
	pool.resets.Add(1)
	pool.mu.Unlock()
	go func() {
		defer pool.resets.Done()
		defer pool.leave(connection.key)
		ctx, cancel := context.WithTimeout(context.Background(), poolResetTimeout)
		defer cancel()
		if err := panics.Catch(nil, "cleaning a database connection", func() error { return connection.reset(ctx) }); err != nil {
			_ = connection.db.Close()
			// database/sql does not close a connection it takes to be in use,
			// which is how a panic in the driver leaves it, its transaction open.
			_ = connection.session.PgConn().Conn().Close()
			if errors.Is(err, errResetRefused) {
				// The server answered and will not do it, now or next time.
				pool.mu.Lock()
				pool.refused[connection.key] = pool.now().Add(poolRefusalTime)
				pool.mu.Unlock()
			}
			return
		}
		connection.used = false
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

// resetSession also throws away the server's plans of the functions the run
// called, which the next run makes again. Leaving them would take seven
// statements in place of one, and five times as long.
const resetSession = "DISCARD ALL"

var (
	errInTransaction = errors.New("the connection was left inside a transaction")
	errReplaced      = errors.New("the connection ended during its run")
	errResetRefused  = errors.New("the server does not reset sessions")
)

// withSession hands over the driver's connection.
func (connection *Connection) withSession(ctx context.Context, use func(*pgx.Conn) error) error {
	handle, err := connection.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer handle.Close()
	return handle.Raw(func(driverConnection any) error {
		wrapped, ok := driverConnection.(*stdlib.Conn)
		if !ok {
			return errors.New("not a PostgreSQL connection")
		}
		return use(wrapped.Conn())
	})
}

// reset returns the session to the state a new connection starts in, on the
// server and in the driver: what the driver remembers of a statement's types
// belongs to the tables and search path of the run that sent it, and used for
// the next run it would write a value as the wrong type.
func (connection *Connection) reset(ctx context.Context) error {
	session := connection.session
	switch {
	case session.IsClosed():
		return errReplaced
	case session.PgConn().TxStatus() != 'I':
		return errInTransaction
	}
	// Through the handle, so nothing else is using the connection.
	return connection.withSession(ctx, func(current *pgx.Conn) error {
		if current != session {
			return errReplaced
		}
		err := session.PgConn().Exec(ctx, resetSession).Close()
		if err == nil {
			err = session.DeallocateAll(ctx)
		}
		var refusal *pgconn.PgError
		if errors.As(err, &refusal) && refusal.Severity == "ERROR" {
			return fmt.Errorf("%w: %w", errResetRefused, err)
		}
		return err
	})
}
