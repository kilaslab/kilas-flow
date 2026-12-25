package engine

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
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
	// ahead is how many of them went since the rest of the queue had its turn, and
	// between how many of the rest did since.
	ahead, between int
	// waited is how long the last run of the rest was in the queue that nobody waits for.
	waited time.Duration
}

type caller struct {
	tenant, run, workflow string
	// left is whether the run is in the queue no more.
	left bool
}

const (
	// callersAhead is how many of those runs are claimed for each other one. They are
	// short, so the others still get much of the time.
	callersAhead = 10
	// othersWait is how long the others may wait while the callers go ahead. After
	// that the oldest is next, whoever it is, so the others do not fall behind however
	// long callers keep coming. With 200 large requests at once on one CPU, small ones
	// went unanswered with half of it.
	othersWait = time.Minute
	// askedAtOnce is how many tenants' callers a worker tries to claim a run for before
	// it takes what is next in the queue.
	askedAtOnce = 4
)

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

// claim is ClaimNextOf, with the runs before the others whose callers wait here.
func (service *Service) claim(ctx context.Context, workerID string, leaseUntil time.Time, of repository.ClaimOf) (record execution.Record, document workflow.Document, claimed bool, err error) {
	callers := &service.callers
	if service.inline != nil && of.Only == "" && callers.turnBeforeTheRest() {
		var refused []string // tenants
		for range askedAtOnce {
			first := callers.next(func(waits *caller) bool {
				return service.inline.places.isSmall(waits.workflow) && !slices.Contains(of.Except, waits.run) && !slices.Contains(refused, waits.tenant)
			})
			if first.run == "" {
				break
			}
			record, document, claimed, err = service.executions.ClaimNextOf(ctx, workerID, leaseUntil, repository.ClaimOf{Only: first.run})
			if err != nil {
				return record, document, claimed, err
			}
			if claimed {
				callers.went(first.run)
				return record, document, claimed, nil
			}
			// Another worker has it, or its tenant may not have one more yet. Then it
			// is the first of its tenant's again next time.
			if status, _, err := service.executions.ExecutionState(ctx, repository.TenantScope{ID: first.tenant}, first.run); err != nil || status != execution.StatusQueued {
				callers.leaves(first.run)
				continue
			}
			refused = append(refused, first.tenant)
		}
	}
	if of.Any() {
		record, document, claimed, err = service.executions.ClaimNext(ctx, workerID, leaseUntil)
	} else {
		record, document, claimed, err = service.executions.ClaimNextOf(ctx, workerID, leaseUntil, of)
	}
	if err == nil && of.Only == "" {
		waited := time.Duration(0)
		if claimed {
			waited = time.Since(record.StartedAt)
		}
		callers.restHadItsTurn(record.ID, waited)
	}
	return record, document, claimed, err
}

// turnBeforeTheRest is whether a run that somebody waits for may go now, before the
// rest of the queue.
func (callers *callers) turnBeforeTheRest() bool {
	callers.mu.Lock()
	defer callers.mu.Unlock()
	if callers.ahead >= callersAhead && callers.between > 0 {
		callers.ahead = 0
	}
	return callers.ahead < callersAhead && callers.waited < othersWait
}

// restHadItsTurn is for a claim among all the runs. It got run after waited, or none.
func (callers *callers) restHadItsTurn(run string, waited time.Duration) {
	callers.mu.Lock()
	defer callers.mu.Unlock()
	callers.between++
	for _, waits := range callers.waiting {
		if waits.run == run {
			waits.left = true
			// Whatever is behind it waits no longer than that.
			waited = min(waited, callers.waited)
		}
	}
	callers.waited = waited
}

// next is the run to claim before the rest of the queue: the oldest one that may, of
// the tenant whose last turn is longest ago. It is empty if there is none.
func (callers *callers) next(may func(*caller) bool) caller {
	callers.mu.Lock()
	defer callers.mu.Unlock()
	var next *caller
	for _, waits := range callers.waiting {
		if !waits.left && (next == nil || callers.turns[waits.tenant] < callers.turns[next.tenant]) && may(waits) {
			next = waits
		}
	}
	if next == nil {
		return caller{}
	}
	callers.turn++
	if callers.turns == nil {
		callers.turns = map[string]int{}
	}
	callers.turns[next.tenant] = callers.turn
	return *next
}

// went is for a run that next returned and that was claimed.
func (callers *callers) went(run string) {
	callers.leaves(run)
	callers.mu.Lock()
	defer callers.mu.Unlock()
	callers.ahead++
	callers.between = 0
}

// leaves is for a run that is in the queue no more.
func (callers *callers) leaves(run string) {
	callers.mu.Lock()
	defer callers.mu.Unlock()
	for _, waits := range callers.waiting {
		waits.left = waits.left || waits.run == run
	}
}
