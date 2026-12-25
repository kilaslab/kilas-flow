package engine

import (
	"context"
	"errors"
	"math"
	"slices"
	"sync"
	"time"
)

// ErrFastBusy is returned when every place for a fast run stayed taken for as
// long as a request may wait for one. Nothing ran, so the caller may retry.
var ErrFastBusy = errors.New("every place for a fast run is taken")

// fastSlots hands out the places fast runs execute in.
//
// Tenants take turns: a place that comes free goes to the next tenant in line
// and not to the next request, so one tenant's flood makes its own requests
// wait and costs another tenant one turn. When the line is full, the tenant
// with the longest one loses its newest request. No tenant may take the last
// quarter of the places, so one whose runs are slow leaves room for the rest.
// A tenant whose plan allows fewer runs at once is passed over while it has
// that many.
type fastSlots struct {
	mu      sync.Mutex
	free    int
	waiting int
	// maxWaiting refuses at once what could not be served in time anyway, so
	// an overload costs the server a refusal and not a queue.
	maxWaiting int
	// share is how many places one tenant may have.
	share   int
	tenants map[string]*fastTenant
	// turns is every tenant with a request waiting, next one first.
	turns []*fastTenant
	// returning are the runs that gave their place up for a while and want one
	// again. They go before every request.
	returning []*fastWaiter
	// away is how many runs gave their place up for a while, and maxAway how
	// many may: each has begun, and has some data that nobody counts.
	away, maxAway int
}

type fastTenant struct {
	id      string
	running int
	// limit is the tenant's own cap, never more than the share.
	limit int
	// patient waits outside the bounds of the line: it is this process's own
	// workers, of which there are few, and not requests.
	patient bool
	queue   []*fastWaiter // oldest first
	// away is how many of its runs wait to have their place again.
	away int
}

type fastWaiter struct {
	// tenant is set for a run that comes back.
	tenant *fastTenant
	// settled is closed when the request got a place or lost its turn.
	settled chan struct{}
	// given and lost say which. They are set under the lock, so a request that
	// stops waiting in the same instant knows whether it holds a place.
	given, lost bool
}

func newFastSlots(places int) *fastSlots {
	return &fastSlots{free: places, maxWaiting: places * 8, maxAway: places * 4, share: places - places/4, tenants: map[string]*fastTenant{}}
}

// acquire takes a place for one of tenant's runs, waiting at most wait. The
// caller releases it with release.
func (slots *fastSlots) acquire(ctx context.Context, tenant string, limit int, wait time.Duration) error {
	most := slots.share
	if limit > 0 {
		most = min(limit, slots.share)
	}
	ctx, cancel := context.WithTimeoutCause(ctx, wait, ErrFastBusy)
	defer cancel()
	return slots.take(ctx, tenant, most)
}

// acquireAny takes a place for a holder that may have all of them, waiting for
// as long as ctx lets it.
func (slots *fastSlots) acquireAny(ctx context.Context, holder string) error {
	return slots.take(ctx, holder, math.MaxInt)
}

func (slots *fastSlots) take(ctx context.Context, tenant string, most int) error {
	slots.mu.Lock()
	state := slots.of(tenant, most)
	if slots.free > 0 && len(state.queue) == 0 && state.mayRun() {
		slots.free--
		state.running++
		slots.mu.Unlock()
		return nil
	}
	if !state.patient && slots.waiting >= slots.maxWaiting && !slots.dropFor(state) {
		slots.forget(state)
		slots.mu.Unlock()
		return ErrFastBusy
	}
	waiter := &fastWaiter{settled: make(chan struct{})}
	if len(state.queue) == 0 {
		slots.turns = append(slots.turns, state)
	}
	state.queue = append(state.queue, waiter)
	slots.count(state, 1)
	slots.mu.Unlock()

	var cause error
	select {
	case <-waiter.settled:
		cause = ErrFastBusy
	case <-ctx.Done():
		cause = context.Cause(ctx)
	}
	slots.mu.Lock()
	defer slots.mu.Unlock()
	switch {
	case waiter.given:
		return nil
	case waiter.lost:
		return ErrFastBusy
	}
	for index, queued := range state.queue {
		if queued == waiter {
			state.queue = append(state.queue[:index:index], state.queue[index+1:]...)
			break
		}
	}
	slots.count(state, -1)
	if len(state.queue) == 0 {
		slots.leaveTurns(state)
	}
	slots.forget(state)
	return cause
}

// of is the tenant, whose runs may have so many places. The caller holds the lock.
func (slots *fastSlots) of(tenant string, most int) *fastTenant {
	state := slots.tenants[tenant]
	if state == nil {
		state = &fastTenant{id: tenant}
		slots.tenants[tenant] = state
	}
	state.limit, state.patient = most, most == math.MaxInt
	return state
}

// goAway is release for a run that comes back (see takeAgain). It reports false
// when it is to keep its place, because enough others are away.
func (slots *fastSlots) goAway(tenant string) bool {
	slots.mu.Lock()
	defer slots.mu.Unlock()
	if slots.away >= slots.maxAway {
		return false
	}
	slots.away++
	slots.giveBack(tenant)
	return true
}

// stayAway is for a run that is over before it comes back.
func (slots *fastSlots) stayAway() {
	slots.mu.Lock()
	defer slots.mu.Unlock()
	slots.away--
}

// takeAgain is take for a run that had a place and gave it up for a while. The
// next one that its tenant may have is its own, before any request's. It reports
// whether it got one before ctx ended.
func (slots *fastSlots) takeAgain(ctx context.Context, tenant string, most int) bool {
	slots.mu.Lock()
	defer func() {
		slots.away--
		slots.mu.Unlock()
	}()
	state := slots.of(tenant, most)
	waiter := &fastWaiter{tenant: state, settled: make(chan struct{})}
	state.away++
	slots.returning = append(slots.returning, waiter)
	slots.handOut()
	slots.mu.Unlock()
	select {
	case <-waiter.settled:
	case <-ctx.Done():
	}
	slots.mu.Lock()
	if waiter.given {
		return true
	}
	slots.returning = slices.DeleteFunc(slots.returning, func(other *fastWaiter) bool { return other == waiter })
	state.away--
	slots.forget(state)
	return false
}

// release gives back a place acquire handed out, to the next tenant in line.
func (slots *fastSlots) release(tenant string) {
	slots.mu.Lock()
	defer slots.mu.Unlock()
	slots.giveBack(tenant)
}

// giveBack is release for who holds the lock.
func (slots *fastSlots) giveBack(tenant string) {
	state := slots.tenants[tenant]
	state.running--
	slots.free++
	slots.handOut()
	slots.forget(state)
}

// handOut gives the free places to those who wait. The caller holds the lock.
func (slots *fastSlots) handOut() {
	for index := 0; slots.free > 0 && index < len(slots.returning); {
		waiter := slots.returning[index]
		if !waiter.tenant.mayRun() {
			index++
			continue
		}
		slots.returning = slices.Delete(slots.returning, index, index+1)
		slots.free--
		waiter.tenant.running++
		waiter.tenant.away--
		waiter.given = true
		close(waiter.settled)
	}
	for index := 0; slots.free > 0 && index < len(slots.turns); {
		next := slots.turns[index]
		if !next.mayRun() {
			index++
			continue
		}
		waiter := next.queue[0]
		next.queue = next.queue[1:]
		slots.count(next, -1)
		slots.free--
		next.running++
		waiter.given = true
		close(waiter.settled)
		// To the back of the line, or out of it with nothing left to ask for.
		slots.turns = append(slots.turns[:index:index], slots.turns[index+1:]...)
		if len(next.queue) > 0 {
			slots.turns = append(slots.turns, next)
		}
	}
}

func (slots *fastSlots) count(tenant *fastTenant, waiting int) {
	if !tenant.patient {
		slots.waiting += waiting
	}
}

func (tenant *fastTenant) mayRun() bool { return tenant.running < tenant.limit }

// dropFor makes room in a full line for a request of tenant's, by refusing the
// newest request of the tenant with the longest line. It reports false when
// that is tenant itself.
func (slots *fastSlots) dropFor(tenant *fastTenant) bool {
	longest := tenant
	for _, state := range slots.turns {
		if !state.patient && len(state.queue) > len(longest.queue)+1 {
			longest = state
		}
	}
	if longest == tenant {
		return false
	}
	last := len(longest.queue) - 1
	newest := longest.queue[last]
	longest.queue = longest.queue[:last]
	slots.waiting--
	newest.lost = true
	close(newest.settled)
	return true
}

func (slots *fastSlots) leaveTurns(tenant *fastTenant) {
	for index, state := range slots.turns {
		if state == tenant {
			slots.turns = append(slots.turns[:index:index], slots.turns[index+1:]...)
			return
		}
	}
}

// forget drops a tenant with nothing running and nothing waiting.
func (slots *fastSlots) forget(tenant *fastTenant) {
	if tenant.running == 0 && len(tenant.queue) == 0 && tenant.away == 0 {
		delete(slots.tenants, tenant.id)
	}
}
