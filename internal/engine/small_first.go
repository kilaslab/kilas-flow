package engine

import (
	"slices"
	"time"

	"github.com/kilaslab/kilas-flow/internal/repository"
)

const (
	// smallWaits is how long a small run waits in its turn. A server with a shorter
	// queue runs everything in the order it came.
	smallWaits = 2 * time.Second
	// largeWaits is how long a large one may wait while small ones go first. After that
	// it is next, so large ones do not fall behind however many small ones keep coming.
	largeWaits = time.Minute
)

// sooner is of, with the runs of a tenant that somebody waits for before older ones (see
// awaitedRuns), and its small runs before older large ones. A small
// one holds these up for a moment only, and behind many of them its caller would give up
// before it began. Among themselves small ones keep their order, and so do large ones.
//
// A run counts as large when its workflow had a large one in this process lately, so the
// first runs of a new one go with the small ones. A process without places
// knows none, and claims in the order in which runs came. over is to be called after the
// claim, with the run that it took, if it did.
func (service *Service) sooner(of repository.ClaimOf) (_ repository.ClaimOf, over func(tenant, executionID string)) {
	turns := &awaitedTurns{awaited: &service.awaited}
	if of.Only != "" {
		return of, turns.over
	}
	var large []string
	if service.places != nil {
		large = service.places.large()
	}
	if len(large) == 0 && !service.awaited.any() {
		return of, turns.over
	}
	of.Sooner = func(oldest repository.QueuedRun) (repository.ClaimOf, bool) {
		if runs := turns.before(oldest.TenantID, oldest.ID); len(runs) > 0 {
			return repository.ClaimOf{OneOf: runs}, true
		}
		now := time.Now()
		if now.Sub(oldest.Since) >= largeWaits || !slices.Contains(large, oldest.WorkflowID) {
			return repository.ClaimOf{}, false
		}
		return repository.ClaimOf{NotOf: large, QueuedBy: now.Add(-smallWaits)}, true
	}
	return of, turns.over
}
