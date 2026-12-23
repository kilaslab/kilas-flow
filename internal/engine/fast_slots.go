package engine

import (
	"context"
	"errors"
	"math"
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
}

type fastWaiter struct {
	// settled is closed when the request got a place or lost its turn.
	settled chan struct{}
	// given and lost say which. They are set under the lock, so a request that
	// stops waiting in the same instant knows whether it holds a place.
	given, lost bool
}

func newFastSlots(places int) *fastSlots {
	return &fastSlots{free: places, maxWaiting: places * 8, share: places - places/4, tenants: map[string]*fastTenant{}}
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
	state := slots.tenants[tenant]
	if state == nil {
		state = &fastTenant{id: tenant}
		slots.tenants[tenant] = state
	}
	state.limit, state.patient = most, most == math.MaxInt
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

// release gives back a place acquire handed out, to the next tenant in line.
func (slots *fastSlots) release(tenant string) {
	slots.mu.Lock()
	defer slots.mu.Unlock()
	state := slots.tenants[tenant]
	state.running--
	slots.free++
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
	slots.forget(state)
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
	if tenant.running == 0 && len(tenant.queue) == 0 {
		delete(slots.tenants, tenant.id)
	}
}
