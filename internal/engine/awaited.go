package engine

import (
	"slices"
	"sync"

	"github.com/kilaslab/kilas-flow/internal/repository"
)

// awaitedRuns are the queued runs that somebody waits for with a request to this process.
//
// Most such runs never queue (see inline.go). One that found no place stood behind all
// that its tenant had in the queue, also behind a thousand runs that were acknowledged
// long ago, until its caller gave up. So every other claim for a tenant may take one of
// them before older ones. The others still get half of the claims at least, however many
// callers there are, and the tenants take turns as they do without this.
//
// Only this process knows of them: where others run what it queues, runs go in the order
// in which they came.
type awaitedRuns struct {
	mu      sync.Mutex
	tenants map[string]*awaitedTenant
}

type awaitedTenant struct {
	// runs are in the order in which their callers came, which is how old they are.
	runs []string
	// other is set once one of them was let before an older run, whose turn it is next.
	other bool
}

// mostAwaited is how many of them a claim looks for.
const mostAwaited = 100

// Awaited notes that somebody waits for a queued run, until over is called.
func (service *Service) Awaited(tenant repository.TenantScope, executionID string) (over func()) {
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
	runs.runs = append(runs.runs, executionID)
	return func() { awaited.over(tenant.ID, executionID) }
}

// over is for a run that nobody waits for any more, or that has begun.
func (awaited *awaitedRuns) over(tenant, executionID string) {
	awaited.mu.Lock()
	defer awaited.mu.Unlock()
	runs := awaited.tenants[tenant]
	if runs == nil {
		return
	}
	if index := slices.Index(runs.runs, executionID); index >= 0 {
		runs.runs = slices.Delete(runs.runs, index, index+1)
	}
	if len(runs.runs) == 0 {
		delete(awaited.tenants, tenant)
	}
}

func (awaited *awaitedRuns) any() bool {
	awaited.mu.Lock()
	defer awaited.mu.Unlock()
	return len(awaited.tenants) > 0
}

// before is which runs go before the oldest one of the tenant now: none if somebody waits
// for that one too, or if it is its turn.
func (awaited *awaitedRuns) before(tenant, oldest string) []string {
	awaited.mu.Lock()
	defer awaited.mu.Unlock()
	runs := awaited.tenants[tenant]
	if runs == nil || slices.Contains(runs.runs, oldest) {
		return nil
	}
	if runs.other = !runs.other; !runs.other {
		return nil
	}
	return slices.Clone(runs.runs[:min(len(runs.runs), mostAwaited)])
}
