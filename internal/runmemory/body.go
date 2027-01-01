package runmemory

import (
	"context"
	"slices"
	"time"
)

// The body of a request exists a few times while a run is made of it, and many
// small objects take forty times their text. So large bodies take turns, in two
// lines: one in which they arrive, as long as their sender takes, and one in
// which they are read, stored or handed to a run, which takes a moment. They have
// a small part of the memory of the runs, and may always take a little of it,
// however much the runs hold, so that a server with much to do still answers.
//
// Nobody has run anything for a body that waits, so it is not kept waiting long:
// its sender is told to come back.

// place is where a body is.
type place int

const (
	arriving place = iota
	reading
	places
)

// Of the pool, bodies that arrive have the 16th part and those that are read the
// 4th, and both together may take the 8th whatever runs hold. One workspace has
// three quarters of each.
const (
	arrivingShare = 16
	readingShare  = 4
	alwaysShare   = 8
)

// They are variables for tests, which would wait for them.
var (
	// BodyWait is how long a body waits for its turn.
	BodyWait = 10 * time.Second
	// SlowBody is how long a body may be arriving before it makes room for one
	// that has waited for patience.
	SlowBody = 10 * time.Second
	patience = time.Second
)

// lines are the bodies of a pool. The pool's lock guards them.
type lines struct {
	held    [places]int64
	tenants [places]map[string]int64
	// ahead is what those of a workspace hold that went ahead of an older one.
	ahead [places]map[string]int64
	// here are the bodies that arrive, first come first, and waiting those that
	// wait for a turn.
	here    []*Body
	waiting []*bodyWaiter
}

type bodyWaiter struct {
	body  *Body
	to    place
	bytes int64
	given chan struct{}
}

// Body is the memory of one request's body, until it is a run's. A nil Body has
// all it needs.
type Body struct {
	account *Account
	tenant  string
	// drop ends the reading of one that is slow.
	drop func()

	// The pool's lock guards what follows.
	in      bool
	ahead   bool
	at      place
	bytes   int64
	since   time.Time
	dropped bool
}

// Body is for a request to one of tenant's workflows. drop is called at most
// once, and only while the body arrives, when others wait for a slow one.
func (pool *Pool) Body(tenant string, drop func()) *Body {
	if pool == nil {
		return nil
	}
	return &Body{account: pool.Account(), tenant: tenant, drop: drop}
}

// Arrive takes the memory for a body of so many bytes to arrive in. It answers
// ErrBusy when no turn came in time.
func (body *Body) Arrive(ctx context.Context, bytes int64) error {
	return body.take(ctx, arriving, bytes)
}

// Read takes the memory for all that is made of the body, itself included. It
// answers a TooMuch when there will never be enough.
func (body *Body) Read(ctx context.Context, bytes int64) error {
	return body.take(ctx, reading, bytes)
}

func (body *Body) take(ctx context.Context, to place, bytes int64) error {
	if body == nil {
		return nil
	}
	pool := body.account.pool
	if bytes > pool.limit {
		return &TooMuch{Need: bytes, Limit: pool.limit}
	}
	waiting := &bodyWaiter{body: body, to: to, bytes: bytes, given: make(chan struct{})}
	pool.mu.Lock()
	pool.bodies.waiting = append(pool.bodies.waiting, waiting)
	pool.settle()
	pool.mu.Unlock()
	select {
	case <-waiting.given:
		pool.collect()
		return nil
	default:
	}
	limit := time.NewTimer(BodyWait)
	defer limit.Stop()
	look := time.NewTicker(patience)
	defer look.Stop()
	for ended := error(nil); ended == nil; {
		select {
		case <-waiting.given:
			pool.collect()
			return nil
		case <-look.C:
			pool.dropSlow(to)
			continue
		case <-ctx.Done():
			ended = context.Cause(ctx)
		case <-limit.C:
			ended = ErrBusy
		}
		pool.mu.Lock()
		defer pool.mu.Unlock()
		if index := slices.Index(pool.bodies.waiting, waiting); index >= 0 {
			pool.bodies.waiting = slices.Delete(pool.bodies.waiting, index, index+1)
			pool.settle()
			return ended
		}
	}
	return nil // Given in the meantime.
}

// dropSlow ends the body that arrives for longest, if it is slow and somebody
// waits to arrive.
func (pool *Pool) dropSlow(to place) {
	if to != arriving {
		return
	}
	pool.mu.Lock()
	defer pool.mu.Unlock()
	for _, body := range pool.bodies.here {
		if time.Since(body.since) < SlowBody {
			return
		}
		if !body.dropped && body.drop != nil {
			body.dropped = true
			go body.drop()
			return
		}
	}
}

// Hold counts bytes that take no turn, whatever there is, until Close.
func (body *Body) Hold(bytes int64) {
	if body == nil {
		return
	}
	pool := body.account.pool
	pool.mu.Lock()
	defer pool.mu.Unlock()
	body.account.body = true
	body.account.set(body.account.data+bytes, 0)
	pool.settle()
}

// Keep gives back all but so many bytes.
func (body *Body) Keep(bytes int64) {
	if body == nil {
		return
	}
	pool := body.account.pool
	pool.mu.Lock()
	defer pool.mu.Unlock()
	if body.in && bytes < body.bytes {
		body.put(body.at, bytes)
		pool.settle()
	}
}

// Run hands what the body holds to the run that is made of it, which closes the
// account. came is how much that is; the body holds nothing then. Where there is no
// room for such a run (see Start) it reports false and the body keeps it: the run is
// to wait without it, in the queue.
func (body *Body) Run() (account *Account, came int64, handed bool) {
	if body == nil {
		return nil, 0, true
	}
	pool := body.account.pool
	pool.mu.Lock()
	defer pool.mu.Unlock()
	came = body.bytes
	if came > small && !pool.mayStart(body.account, StartNeeds*came) {
		return nil, 0, false
	}
	account = body.account
	body.leave()
	account.body = false
	if came > small {
		account.begin(came, StartNeeds*came, came)
	} else {
		account.set(came, 0)
	}
	body.account = pool.Account()
	pool.settle()
	return account, came, true
}

// Close gives back everything, unless a run has it.
func (body *Body) Close() {
	if body == nil {
		return
	}
	pool := body.account.pool
	pool.mu.Lock()
	defer pool.mu.Unlock()
	if body.account.data > 0 {
		body.leave()
		body.account.set(0, 0)
		pool.settle()
	}
}

// put has the body hold so many bytes in a line. The caller holds the lock.
func (body *Body) put(at place, bytes int64) {
	lines := &body.account.pool.bodies
	body.leave()
	body.in, body.at, body.bytes = true, at, bytes
	lines.held[at] += bytes
	if lines.tenants[at] == nil {
		lines.tenants[at], lines.ahead[at] = map[string]int64{}, map[string]int64{}
	}
	lines.tenants[at][body.tenant] += bytes
	if body.ahead {
		lines.ahead[at][body.tenant] += bytes
	}
	if at == arriving {
		body.since = time.Now()
		lines.here = append(lines.here, body)
	}
	body.account.body = true
	body.account.set(bytes, 0)
}

// leave takes the body out of its line. The caller holds the lock.
func (body *Body) leave() {
	if !body.in {
		return
	}
	lines := &body.account.pool.bodies
	lines.held[body.at] -= body.bytes
	if lines.tenants[body.at][body.tenant] -= body.bytes; lines.tenants[body.at][body.tenant] == 0 {
		delete(lines.tenants[body.at], body.tenant)
	}
	if body.ahead {
		if lines.ahead[body.at][body.tenant] -= body.bytes; lines.ahead[body.at][body.tenant] == 0 {
			delete(lines.ahead[body.at], body.tenant)
		}
	}
	if body.at == arriving {
		lines.here = slices.DeleteFunc(lines.here, func(other *Body) bool { return other == body })
	}
	body.in, body.bytes = false, 0
}

// settleBodies gives the bodies that wait their turn. The caller holds the lock.
func (pool *Pool) settleBodies() {
	lines := &pool.bodies
	if len(lines.waiting) == 0 {
		return
	}
	share := [places]int64{pool.limit / arrivingShare, pool.limit / readingShare}
	full := [places]bool{}
	// over are the workspaces with a body that waits because they have their part.
	over := [places]map[string]bool{{}, {}}
	lines.waiting = slices.DeleteFunc(lines.waiting, func(waiting *bodyWaiter) bool {
		body, at := waiting.body, waiting.to
		if full[at] {
			return false
		}
		// A workspace that has its part waits, and holds up nobody else. Its smaller
		// bodies may still go ahead of one that waits, since that can be for a slow
		// sender. But those that did have a quarter of the part: with a smaller one
		// always at hand, the older one would never find room.
		part, tenant := share[at]*3/4, lines.tenants[at][body.tenant]
		ahead := over[at][body.tenant]
		if tenant > 0 && tenant+waiting.bytes > part || ahead && lines.ahead[at][body.tenant]+waiting.bytes > part/4 {
			over[at][body.tenant] = true
			return false
		}
		// One that is larger than the share gets its turn alone.
		if held := lines.held[at]; held > 0 && held+waiting.bytes > share[at] {
			full[at] = true
			return false
		}
		more := waiting.bytes - body.bytes
		always := lines.held[arriving]+lines.held[reading]+more <= pool.limit/alwaysShare
		if !always && (len(pool.asking) > 0 || len(pool.rooms) > 0 || pool.madeFor != "" || pool.data+max(pool.saving, pool.largestSave())+more > pool.limit) {
			return false
		}
		body.leave()
		body.ahead = ahead
		body.put(at, waiting.bytes)
		close(waiting.given)
		return true
	})
}
