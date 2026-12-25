package engine

import (
	"slices"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/repository"
)

// callers are the runs in the queue whose callers wait for them in this process. After
// callerWaits, one of a workflow with small runs goes before the other runs of its
// tenant: it holds them up for a moment only, and many callers give up after a few
// seconds. A server with a shorter queue runs everything in the order it came.
type callers struct {
	mu      sync.Mutex
	waiting []*caller // oldest first
}

type caller struct {
	tenant, run, workflow string
	// first is when it begins to go before the others.
	first time.Time
}

const (
	// callerWaits is how long such a run waits in its turn, or half of its caller's time
	// if that is less.
	callerWaits = 2 * time.Second
	// othersWait is how long the others of the tenant may wait while callers' runs go
	// first. After that the oldest is next, whoever it is, so the others do not fall
	// behind however long callers keep coming.
	othersWait = time.Minute
	// mostSooner is how many runs a claim asks for by name. A statement takes no end of
	// them.
	mostSooner = 500
)

// Awaited notes that somebody waits here for a run that was queued, for that long at
// most, until the function that it returns is called.
func (service *Service) Awaited(tenantID, executionID, workflowID string, most time.Duration) (leave func()) {
	callers := &service.callers
	callers.mu.Lock()
	defer callers.mu.Unlock()
	waits := &caller{tenant: tenantID, run: executionID, workflow: workflowID, first: time.Now().Add(min(callerWaits, most/2))}
	callers.waiting = append(callers.waiting, waits)
	return func() {
		callers.mu.Lock()
		defer callers.mu.Unlock()
		callers.waiting = slices.DeleteFunc(callers.waiting, func(other *caller) bool { return other == waits })
	}
}

// callersSooner is of, with the callers' runs sooner that go before others now.
func (service *Service) callersSooner(of repository.ClaimOf) repository.ClaimOf {
	if of.Only != "" || service.inline == nil || !service.callers.any() {
		return of
	}
	of.Sooner = func(tenant string, since time.Time) []string {
		return service.callers.sooner(tenant, since, service.inline.places.isSmall)
	}
	return of
}

func (callers *callers) any() bool {
	callers.mu.Lock()
	defer callers.mu.Unlock()
	return slices.ContainsFunc(callers.waiting, (*caller).goesFirst)
}

func (waits *caller) goesFirst() bool { return !time.Now().Before(waits.first) }

// sooner is which runs go before the tenant's oldest one in the queue, which was queued
// at since.
func (callers *callers) sooner(tenant string, since time.Time, small func(workflow string) bool) (runs []string) {
	if time.Since(since) >= othersWait {
		return nil
	}
	callers.mu.Lock()
	defer callers.mu.Unlock()
	for _, waits := range callers.waiting {
		if len(runs) < mostSooner && waits.tenant == tenant && waits.goesFirst() && small(waits.workflow) {
			runs = append(runs, waits.run)
		}
	}
	return runs
}
