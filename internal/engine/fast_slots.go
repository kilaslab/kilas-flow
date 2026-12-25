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
//
// A run that waits for the memory of other large runs gives its place up
// meanwhile (see runPlace), for small runs: more large ones than places would only
// hold what the others wait for. So only a workflow whose runs were small lately
// begins on such a place, and not one without a run yet, or whatever a worker
// claims next. Two workers beside the others may: one that claims only runs that are
// small as far as is known (see smallRuns), and the one that begins the run which room
// was made for, since those that are away wait for that one.
//
// A request that may begin there goes before the others of its tenant that wait for a
// place, and gets into a full line in the place of one of them. Once it waited too long
// it is in the queue behind all that is there, while its caller waits. The others lose
// little: they end up in the queue too, and the workers, who begin what is there, have
// their own turn.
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
	// away is how many runs gave their place up for a while, and maxAway from how
	// many on nothing begins on such a place.
	away, maxAway int
	// returning are those of them that want one again. They go before every
	// request.
	returning []*fastWaiter
	// ran has the workflows that had a run, and until when one counts as one with
	// large runs.
	ran map[string]time.Time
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
	// away is how many of its runs gave their place up for a while.
	away int
}

type fastWaiter struct {
	// workflow is whose run is to begin, or empty if that is not known, or one of
	// anyRun, smallRuns and roomyRun for a worker.
	workflow string
	// tenant is set for a run that comes back.
	tenant *fastTenant
	// settled is closed when the request got a place or lost its turn.
	settled chan struct{}
	// given and lost say which. They are set under the lock, so a request that
	// stops waiting in the same instant knows whether it holds a place.
	given, lost bool
}

func newFastSlots(places int) *fastSlots {
	return &fastSlots{free: places, maxWaiting: places * 8, maxAway: places * 2, share: places - places/4,
		tenants: map[string]*fastTenant{}, ran: map[string]time.Time{}}
}

// acquire takes a place for a run of one of tenant's workflows, waiting at most
// wait. The caller releases it with release.
func (slots *fastSlots) acquire(ctx context.Context, tenant, workflow string, limit int, wait time.Duration) error {
	most := slots.share
	if limit > 0 {
		most = min(limit, slots.share)
	}
	ctx, cancel := context.WithTimeoutCause(ctx, wait, ErrFastBusy)
	defer cancel()
	return slots.take(ctx, tenant, workflow, most)
}

// What a worker takes a place for, before it knows which run it gets. No workflow has
// such an ID.
const (
	anyRun = ""
	// smallRuns is for a run that is small as far as is known. It begins on a place
	// that a waiting run left, and only while there is none for any run.
	smallRuns = "\x00small"
	// roomyRun is for the run that room was made for.
	roomyRun = "\x00roomy"
)

// acquireWorkers takes a place for a worker, which may have all of them, waiting for
// as long as ctx lets it.
func (slots *fastSlots) acquireWorkers(ctx context.Context, what string) error {
	return slots.take(ctx, workersPlace, what, math.MaxInt)
}

func (slots *fastSlots) take(ctx context.Context, tenant, workflow string, most int) error {
	slots.mu.Lock()
	state := slots.of(tenant, most)
	if slots.mayBegin(state, workflow) {
		slots.free--
		state.running++
		// It may have been the last place for any run, so that those left are for
		// small ones now.
		slots.handOut()
		slots.mu.Unlock()
		return nil
	}
	// One that waits for nothing does not get into the line, where it would take the
	// place of another.
	if ctx.Err() != nil {
		slots.forget(state)
		slots.mu.Unlock()
		return context.Cause(ctx)
	}
	inTurns := len(state.queue) > 0
	if !state.patient && slots.waiting >= slots.maxWaiting && !slots.dropFor(state, workflow) {
		slots.forget(state)
		slots.mu.Unlock()
		return ErrFastBusy
	}
	waiter := &fastWaiter{workflow: workflow, settled: make(chan struct{})}
	if !inTurns {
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

// mayBegin reports whether a run may begin now. The caller holds the lock.
func (slots *fastSlots) mayBegin(tenant *fastTenant, workflow string) bool {
	if slots.free == 0 || !tenant.mayRun() {
		return false
	}
	switch workflow {
	case smallRuns:
		return slots.free <= slots.away && slots.away < slots.maxAway
	case roomyRun:
		return true
	}
	if slots.small(workflow) {
		return slots.away < slots.maxAway
	}
	return slots.free > slots.away && tenant.running+tenant.away < tenant.limit
}

// small reports whether the workflow's runs were small lately, as far as they are
// known. The caller holds the lock.
func (slots *fastSlots) small(workflow string) bool {
	until, ran := slots.ran[workflow]
	return ran && !time.Now().Before(until)
}

// isSmall is small for a caller without the lock.
func (slots *fastSlots) isSmall(workflow string) bool {
	slots.mu.Lock()
	defer slots.mu.Unlock()
	return slots.small(workflow)
}

// largeFor is how long a workflow counts as one with large runs after the last.
const largeFor = 10 * time.Minute

// mostRan is how many workflows are remembered. A server with more forgets them
// all now and then: the next run of each is as good as its first.
const mostRan = 10_000

// note remembers whether a run of the workflow was large. The caller holds the lock.
func (slots *fastSlots) note(workflow string, large bool) {
	until, ran := slots.ran[workflow]
	switch {
	case workflow == "" || ran && !large:
		return
	case large:
		until = time.Now().Add(largeFor)
	}
	if !ran && len(slots.ran) >= mostRan {
		clear(slots.ran)
	}
	slots.ran[workflow] = until
}

// large is the workflows that had a large run lately.
func (slots *fastSlots) large() (workflows []string) {
	slots.mu.Lock()
	defer slots.mu.Unlock()
	now := time.Now()
	for workflow, until := range slots.ran {
		if now.Before(until) {
			workflows = append(workflows, workflow)
		}
	}
	return workflows
}

// goAway is release for a large run that comes back, or that is over soon.
func (slots *fastSlots) goAway(tenant, workflow string) {
	slots.mu.Lock()
	defer slots.mu.Unlock()
	slots.note(workflow, true)
	slots.away++
	slots.tenants[tenant].away++
	slots.giveBack(tenant)
}

// comeBack takes a place again for a run that went away: the next one that its
// tenant may have, before any request. It waits as long as ctx goes on, and
// reports whether it has one.
func (slots *fastSlots) comeBack(ctx context.Context, tenant string) bool {
	slots.mu.Lock()
	defer slots.mu.Unlock()
	state := slots.tenants[tenant]
	waiter := &fastWaiter{tenant: state, settled: make(chan struct{})}
	slots.returning = append(slots.returning, waiter)
	slots.handOut()
	slots.mu.Unlock()
	select {
	case <-waiter.settled:
	case <-ctx.Done():
	}
	slots.mu.Lock()
	if !waiter.given {
		slots.returning = slices.DeleteFunc(slots.returning, func(other *fastWaiter) bool { return other == waiter })
		slots.isBack(state)
	}
	return waiter.given
}

// stayAway is for a run that is over while it is away.
func (slots *fastSlots) stayAway(tenant string) {
	slots.mu.Lock()
	defer slots.mu.Unlock()
	slots.isBack(slots.tenants[tenant])
}

// isBack is called for a run that is not away any more. The caller holds the lock.
func (slots *fastSlots) isBack(tenant *fastTenant) {
	slots.away--
	tenant.away--
	slots.handOut()
	slots.forget(tenant)
}

// release gives back a place acquire handed out, to the next tenant in line.
func (slots *fastSlots) release(tenant string) {
	slots.mu.Lock()
	defer slots.mu.Unlock()
	slots.giveBack(tenant)
}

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
		slots.away--
		waiter.tenant.away--
		slots.give(waiter.tenant, waiter)
	}
	for index := 0; slots.free > 0 && index < len(slots.turns); {
		next := slots.turns[index]
		place := slices.IndexFunc(next.queue, func(waiter *fastWaiter) bool {
			return slots.small(waiter.workflow) && slots.mayBegin(next, waiter.workflow)
		})
		if place < 0 {
			place = slices.IndexFunc(next.queue, func(waiter *fastWaiter) bool { return slots.mayBegin(next, waiter.workflow) })
		}
		if place < 0 {
			index++
			continue
		}
		waiter := next.queue[place]
		next.queue = slices.Delete(next.queue, place, place+1)
		slots.count(next, -1)
		slots.give(next, waiter)
		// To the back of the line, or out of it with nothing left to ask for.
		slots.turns = append(slots.turns[:index:index], slots.turns[index+1:]...)
		if len(next.queue) > 0 {
			slots.turns = append(slots.turns, next)
		}
	}
}

func (slots *fastSlots) give(tenant *fastTenant, waiter *fastWaiter) {
	slots.free--
	tenant.running++
	waiter.given = true
	close(waiter.settled)
}

func (slots *fastSlots) count(tenant *fastTenant, waiting int) {
	if !tenant.patient {
		slots.waiting += waiting
	}
}

func (tenant *fastTenant) mayRun() bool { return tenant.running < tenant.limit }

// dropFor makes room in a full line for a request of tenant's, by refusing one of the
// tenant with the longest line: the newest that is not known as small, or the newest.
// When that is tenant itself, only a small request takes the room of another that is
// not. It reports false if there is none.
func (slots *fastSlots) dropFor(tenant *fastTenant, workflow string) bool {
	longest := tenant
	for _, state := range slots.turns {
		if !state.patient && len(state.queue) > len(longest.queue)+1 {
			longest = state
		}
	}
	last := len(longest.queue) - 1
	for last >= 0 && slots.small(longest.queue[last].workflow) {
		last--
	}
	switch {
	case longest == tenant && (last < 0 || !slots.small(workflow)):
		return false
	case last < 0:
		last = len(longest.queue) - 1
	}
	newest := longest.queue[last]
	longest.queue = slices.Delete(longest.queue, last, last+1)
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
