package redisclient

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"slices"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/idleconn"
)

const (
	// poolTotalIdle bounds the idle connections of every credential together.
	poolTotalIdle = 200
	// poolConnectionLife ends even a busy connection, so a password changed on
	// the server itself is noticed.
	poolConnectionLife = 5 * time.Minute
	// poolCheckAfter is how long a connection may wait before it is asked
	// whether it still works. One the server closed shows on the socket; one a
	// firewall forgot does not, and a command sent into it cannot be told from
	// one that ran, so it is asked first rather than repeated.
	poolCheckAfter = time.Second
	// poolCheckTimeout bounds that question. A connection a firewall dropped
	// silently answers nothing at all, and a new one is quicker than waiting.
	poolCheckTimeout = 2 * time.Second
)

// Pool keeps connections open from one node run to the next.
//
// A run has the connection to itself until it calls Close. There is no session
// to clean in between: this client offers no command that changes one, and
// the login and the database are part of what a connection is reused for,
// with the tenant. The caller's domain scope is asked again every time.
type Pool struct {
	perCredential int
	idleTime      time.Duration
	now           func() time.Time

	// sharing makes runs take turns with the connections that are kept.
	sharing idleconn.Gate[poolKey]

	mu     sync.Mutex
	idle   map[poolKey][]idleClient // oldest first
	total  int
	closed bool
	sweep  *time.Timer
}

type poolKey [sha256.Size]byte

type idleClient struct {
	client *Client
	since  time.Time
}

// NewPool keeps at most perCredential idle connections for each credential,
// each for at most idleTime. A perCredential of zero or less keeps none.
func NewPool(perCredential int, idleTime time.Duration) *Pool {
	if idleTime <= 0 {
		idleTime = time.Minute
	}
	return &Pool{perCredential: perCredential, idleTime: idleTime, now: time.Now, idle: map[poolKey][]idleClient{}}
}

func keyOf(tenant string, settings Settings) poolKey {
	digest := sha256.New()
	flags := "00"
	if settings.TLS {
		flags = "1" + flags[1:]
	}
	if settings.InsecureCerts {
		flags = flags[:1] + "1"
	}
	for _, part := range []string{tenant, settings.Host, settings.Port, settings.Database, settings.User, settings.Password, flags} {
		var size [8]byte
		binary.BigEndian.PutUint64(size[:], uint64(len(part)))
		digest.Write(size[:])
		digest.Write([]byte(part))
	}
	var key poolKey
	digest.Sum(key[:0])
	return key
}

// Dial answers with an idle connection of the same tenant and login, or opens
// one. A nil pool always opens one, which Close then closes.
func (pool *Pool) Dial(ctx context.Context, tenant string, settings Settings) (*Client, error) {
	if pool == nil || pool.perCredential <= 0 {
		return Dial(ctx, settings)
	}
	if _, _, err := target(settings); err != nil {
		return nil, err
	}
	key := keyOf(tenant, settings)
	pool.sharing.Enter(ctx, key, pool.perCredential)
	opened := false
	defer func() {
		// Also when opening it panicked: the place is not this run's to keep.
		if !opened {
			pool.sharing.Leave(key)
		}
	}()
	client, err := pool.open(ctx, key, settings)
	opened = err == nil
	return client, err
}

// open answers with an idle connection, or a new one.
func (pool *Pool) open(ctx context.Context, key poolKey, settings Settings) (*Client, error) {
	for ctx.Err() == nil {
		waiting, found := pool.take(key)
		if !found {
			break
		}
		if !idleconn.Quiet(waiting.client.connection) {
			waiting.client.disconnect()
			continue
		}
		if pool.now().Sub(waiting.since) <= poolCheckAfter || waiting.client.answers(ctx) {
			return waiting.client, nil
		}
		// It went silent. Whatever did that had longer to do it to the rest,
		// and asking each in turn would cost two seconds apiece.
		pool.drop(key)
	}
	client, err := Dial(ctx, settings)
	if err != nil {
		return nil, err
	}
	client.pool, client.key, client.opened = pool, key, pool.now()
	return client, nil
}

// answers asks an idle connection whether it still works, and closes one that
// does not.
func (client *Client) answers(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, poolCheckTimeout)
	defer cancel()
	if reply, err := client.Do(ctx, "PING"); err != nil || reply != "PONG" {
		client.disconnect()
		return false
	}
	return true
}

func (pool *Pool) take(key poolKey) (idleClient, bool) {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	waiting := pool.idle[key]
	if len(waiting) == 0 {
		return idleClient{}, false
	}
	last := waiting[len(waiting)-1]
	pool.remove(key, len(waiting)-1)
	return last, true
}

// drop closes the idle connections of one login.
func (pool *Pool) drop(key poolKey) {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	for _, waiting := range pool.idle[key] {
		waiting.client.disconnect()
		pool.total--
	}
	delete(pool.idle, key)
}

// remove takes one idle connection off the books. The caller holds the lock.
func (pool *Pool) remove(key poolKey, index int) {
	pool.idle[key] = slices.Delete(pool.idle[key], index, index+1)
	if len(pool.idle[key]) == 0 {
		delete(pool.idle, key)
	}
	pool.total--
}

// give keeps a connection its run is done with, and reports whether it did.
func (pool *Pool) give(client *Client) bool {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	if pool.closed || pool.total >= poolTotalIdle || len(pool.idle[client.key]) >= pool.perCredential ||
		!pool.now().Before(client.opened.Add(poolConnectionLife)) {
		return false
	}
	pool.idle[client.key] = append(pool.idle[client.key], idleClient{client: client, since: pool.now()})
	pool.total++
	if pool.sweep == nil {
		pool.sweep = time.AfterFunc(pool.idleTime, pool.expire)
	}
	return true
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
			waiting[0].client.disconnect()
			pool.remove(key, 0)
			waiting = pool.idle[key]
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
	defer pool.mu.Unlock()
	pool.closed = true
	if pool.sweep != nil {
		pool.sweep.Stop()
	}
	for _, waiting := range pool.idle {
		for _, entry := range waiting {
			entry.client.disconnect()
		}
	}
	pool.idle, pool.total = map[poolKey][]idleClient{}, 0
}
