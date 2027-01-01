package engine

import (
	"slices"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/repository"
)

// awaitedRuns are the queued runs that somebody waits for with a request to this process.
//
// Most such runs never queue (see inline.go). One that found no place stood behind all
// that its tenant had in the queue, also behind a thousand runs that were acknowledged
// long ago, until its caller gave up. So every other run that is claimed of a tenant may be
// one of them before older ones. The others still get half of the claims at least, however
// many callers there are, and the tenants take turns as they do without this.
//
// Large ones don't pass small ones by this, or the callers of small runs would wait until
// those of large ones have theirs: a small run that waited in its turn goes before them,
// whether somebody waits for it or not, until they waited for long (see sooner).
//
// Only this process knows of them: where others run what it queues, runs go in the order
// in which they came.
type awaitedRuns struct {
	mu      sync.Mutex
	tenants map[string]*awaitedTenant
}

type awaitedTenant struct {
	// runs are in the order in which their callers came, which is how old they are.
	runs []awaitedRun
	// other is set once one of them was let before an older run, whose turn it is next. It
	// is kept when nobody waits any more: callers who come one by one would have every
	// turn otherwise.
	other bool
}

// awaitedRun is a run that somebody waits for, since then. workflow is empty where the
// caller doesn't know it. begun is set while a worker has it.
type awaitedRun struct {
	id, workflow string
	since        time.Time
	begun        bool
}

// has is which of them is the run, or -1.
func (runs *awaitedTenant) has(id string) int {
	return slices.IndexFunc(runs.runs, func(run awaitedRun) bool { return run.id == id })
}

// mostAwaited is how many of them a claim looks for.
const mostAwaited = 100

// next is which of the runs that no worker has go first: all in their order, or only the
// small ones if one of these waited in its turn while a large one is next that may wait.
// mayWait is whether a large one is and may.
func (runs *awaitedTenant) next(large []string, now time.Time) (waiting []string, mayWait bool) {
	first, smallOnly := true, false
	for _, run := range runs.runs {
		if run.begun {
			continue
		}
		isLarge := slices.Contains(large, run.workflow)
		if first {
			mayWait = isLarge && now.Sub(run.since) < largeWaits
			first, smallOnly = false, mayWait && runs.smallWait(large, now)
		}
		if !smallOnly || !isLarge {
			waiting = append(waiting, run.id)
		}
		if len(waiting) == mostAwaited {
			break
		}
	}
	return waiting, mayWait && !smallOnly
}

// smallWait reports whether a small one waited for as long as it does in its turn.
func (runs *awaitedTenant) smallWait(large []string, now time.Time) bool {
	return slices.ContainsFunc(runs.runs, func(run awaitedRun) bool {
		return !run.begun && now.Sub(run.since) >= smallWaits && !slices.Contains(large, run.workflow)
	})
}

// Awaited notes that somebody waits for a queued run of the workflow, until over is called.
func (service *Service) Awaited(tenant repository.TenantScope, workflowID, executionID string) (over func()) {
	awaited := &service.awaited
	awaited.mu.Lock()
	defer awaited.mu.Unlock()
	if awaited.tenants == nil {
		awaited.tenants = map[string]*awaitedTenant{}
	}
	runs := awaited.tenants[tenant.ID]
	if runs == nil {
		runs = &awaitedTenant{}
		awaited.tenants[tenant.ID] = runs
	}
	runs.runs = append(runs.runs, awaitedRun{id: executionID, workflow: workflowID, since: time.Now()})
	return func() { awaited.over(tenant.ID, executionID) }
}

// over is for a run that nobody waits for any more.
func (awaited *awaitedRuns) over(tenant, executionID string) {
	awaited.mu.Lock()
	defer awaited.mu.Unlock()
	runs := awaited.tenants[tenant]
	if runs == nil {
		return
	}
	if index := runs.has(executionID); index >= 0 {
		runs.runs = slices.Delete(runs.runs, index, index+1)
	}
	awaited.forget(tenant)
}

// forget drops a tenant that there is nothing to know of. The caller holds the lock.
func (awaited *awaitedRuns) forget(tenant string) {
	if runs := awaited.tenants[tenant]; runs != nil && len(runs.runs) == 0 && !runs.other {
		delete(awaited.tenants, tenant)
	}
}

// waitedFor reports whether somebody waits for a run.
func (awaited *awaitedRuns) waitedFor(tenant, executionID string) bool {
	awaited.mu.Lock()
	defer awaited.mu.Unlock()
	runs := awaited.tenants[tenant]
	return runs != nil && runs.has(executionID) >= 0
}

// putBack is for a run that a worker had and that is in the queue again.
func (awaited *awaitedRuns) putBack(tenant, executionID string) {
	awaited.mu.Lock()
	defer awaited.mu.Unlock()
	awaited.begins(tenant, executionID, false)
}

// begins notes whether a worker has a run, and reports whether somebody waits for it. The
// caller holds the lock.
func (awaited *awaitedRuns) begins(tenant, executionID string, begun bool) (waitedFor bool) {
	runs := awaited.tenants[tenant]
	if runs == nil {
		return false
	}
	for index := range runs.runs {
		if runs.runs[index].id == executionID {
			runs.runs[index].begun, waitedFor = begun, true
		}
	}
	return waitedFor
}

func (awaited *awaitedRuns) any() bool {
	awaited.mu.Lock()
	defer awaited.mu.Unlock()
	return len(awaited.tenants) > 0
}

// awaitedTurns is the turns that one claim took. A claim can look at the runs of several
// tenants and take none of theirs, as one whose tenant has as many at work as it may, so
// those turns are given back.
type awaitedTurns struct {
	awaited *awaitedRuns
	tenants []string
}

// before is which runs go before the oldest one of the tenant now: none if somebody waits
// for that one too, or if it is its turn. large are the workflows with large runs.
func (turns *awaitedTurns) before(oldest repository.QueuedRun, large []string) []string {
	tenant := oldest.TenantID
	awaited := turns.awaited
	awaited.mu.Lock()
	defer awaited.mu.Unlock()
	runs := awaited.tenants[tenant]
	if runs == nil || runs.has(oldest.ID) >= 0 {
		return nil
	}
	now := time.Now()
	waiting, mayWait := runs.next(large, now)
	if mayWait && now.Sub(oldest.Since) >= smallWaits && !slices.Contains(large, oldest.WorkflowID) {
		waiting = nil
	}
	if !runs.other && len(waiting) == 0 {
		return nil
	}
	turns.tenants = append(turns.tenants, tenant)
	if runs.other = !runs.other; !runs.other {
		return nil
	}
	return waiting
}

// over is called once the claim is, with the run that it took, if it did.
func (turns *awaitedTurns) over(tenant, executionID string) {
	awaited := turns.awaited
	awaited.mu.Lock()
	defer awaited.mu.Unlock()
	waitedFor := awaited.begins(tenant, executionID, true)
	if last := len(turns.tenants) - 1; last >= 0 && turns.tenants[last] == tenant {
		turns.tenants = turns.tenants[:last]
		if runs := awaited.tenants[tenant]; runs != nil && runs.other && !waitedFor {
			// None of them was there to take, so the older run had its turn.
			runs.other = false
		}
		awaited.forget(tenant)
	}
	for _, other := range turns.tenants {
		if runs := awaited.tenants[other]; runs != nil {
			runs.other = !runs.other
			awaited.forget(other)
		}
	}
}
