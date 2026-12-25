package engine

import (
	"slices"
	"sync"
)

// callers are the runs in the queue whose callers wait for them in this process. Those
// of workflows with small runs are claimed before what else is in the queue: a caller
// gives up after a while, and such a run holds the others up for a moment only.
//
// Tenants take turns there too.
type callers struct {
	mu      sync.Mutex
	waiting []*caller // oldest first
	// turns is when each tenant had its last turn, counted in turn, for as long as
	// anybody waits.
	turns map[string]int
	turn  int
	// ahead is how many of them went before the rest of the queue since that had its
	// turn.
	ahead int
}

type caller struct{ tenant, run, workflow string }

// callersAhead is how many of those runs are claimed for each other one. They are
// short, so the others still get much of the time.
const callersAhead = 10

// Awaited notes that somebody waits here for a run that was queued, until the function
// that it returns is called.
func (service *Service) Awaited(tenantID, executionID, workflowID string) (leave func()) {
	return service.callers.add(tenantID, executionID, workflowID)
}

func (callers *callers) add(tenant, run, workflow string) (leave func()) {
	callers.mu.Lock()
	defer callers.mu.Unlock()
	callers.waiting = append(callers.waiting, &caller{tenant: tenant, run: run, workflow: workflow})
	return func() { callers.forget(run) }
}

// forget is for a run that nobody waits for any more.
func (callers *callers) forget(run string) {
	callers.mu.Lock()
	defer callers.mu.Unlock()
	callers.waiting = slices.DeleteFunc(callers.waiting, func(waits *caller) bool { return waits.run == run })
	if len(callers.waiting) == 0 {
		callers.turns = nil
	}
}

// next is the run to claim before the rest of the queue: the oldest one that may, of
// the tenant whose last turn is longest ago. It is empty if there is none, and once
// after each callersAhead of them. A run is returned once. Whoever can't have it leaves
// it where it is in the queue.
func (callers *callers) next(may func(run, workflow string) bool) string {
	callers.mu.Lock()
	defer callers.mu.Unlock()
	next := -1
	for index, waits := range callers.waiting {
		if (next < 0 || callers.turns[waits.tenant] < callers.turns[callers.waiting[next].tenant]) && may(waits.run, waits.workflow) {
			next = index
		}
	}
	if next < 0 {
		return ""
	}
	if callers.ahead == callersAhead {
		callers.ahead = 0
		return ""
	}
	callers.ahead++
	callers.turn++
	if callers.turns == nil {
		callers.turns = map[string]int{}
	}
	waits := callers.waiting[next]
	callers.turns[waits.tenant] = callers.turn
	callers.waiting = slices.Delete(callers.waiting, next, next+1)
	return waits.run
}
