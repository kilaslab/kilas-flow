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

// smallFirst is of, with the small runs of a tenant before its older large ones. A small
// one holds these up for a moment only, and behind many of them its caller would give up
// before it began. Among themselves small ones keep their order, and so do large ones.
//
// A run counts as large when its workflow had a large one in this process lately, so the
// first runs of a new one go with the small ones. A process without places for requests
// knows none, and claims in the order in which runs came.
func (service *Service) smallFirst(of repository.ClaimOf) repository.ClaimOf {
	if of.Only != "" || service.inline == nil {
		return of
	}
	large := service.inline.places.large()
	if len(large) == 0 {
		return of
	}
	of.Sooner = func(workflow string, since time.Time) (repository.ClaimOf, bool) {
		now := time.Now()
		if now.Sub(since) >= largeWaits || !slices.Contains(large, workflow) {
			return repository.ClaimOf{}, false
		}
		return repository.ClaimOf{NotOf: large, QueuedBy: now.Add(-smallWaits)}, true
	}
	return of
}
