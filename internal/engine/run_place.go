package engine

import (
	"context"
	"sync"

	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// runPlace is the place of one run among those that run at once, or nil where
// they are not counted. The run gives it up for as long as it waits for memory: a
// small run needs none, and would wait behind large ones that do nothing.
type runPlace struct {
	slots  *fastSlots
	tenant string
	// workflow is whose run it is, which a worker knows once it has claimed one.
	workflow string

	mu sync.Mutex
	// held is whether the run has its place, and away whether it gave it up for
	// a while.
	held, away bool
}

// placeOf is the place that acquire took for a run of the workflow, or
// acquireWorkers for one that is not known yet.
func (slots *fastSlots) placeOf(tenant, workflow string) *runPlace {
	return &runPlace{slots: slots, tenant: tenant, workflow: workflow, held: true}
}

// leave gives the place up until back is called, which waits for it for as long
// as ctx, the run's, goes on. It comes free: whoever has one works, or leaves it
// to wait for memory. The tools of an agent that work beside each other share the
// place: while one of them waits, the others work on without it.
func (place *runPlace) leave(ctx context.Context) (back func()) {
	place.goAway()
	return func() {
		place.mu.Lock()
		defer place.mu.Unlock()
		if place.away {
			place.away, place.held = false, place.slots.comeBack(ctx, place.tenant)
		}
	}
}

// goAway gives the place up to small runs, until leave's back or free.
func (place *runPlace) goAway() {
	if place == nil {
		return
	}
	place.mu.Lock()
	defer place.mu.Unlock()
	if place.held {
		place.slots.goAway(place.tenant, place.workflow)
		place.held, place.away = false, true
	}
}

// during is ctx for the run's steps, which leave the place while they wait for
// memory.
func (place *runPlace) during(ctx context.Context) context.Context {
	if place == nil {
		return ctx
	}
	return runmemory.InPlace(ctx, func() func() { return place.leave(ctx) })
}

// ran is called when all steps of the run are done, with whether it was large.
func (place *runPlace) ran(large bool) {
	if place != nil {
		place.slots.mu.Lock()
		defer place.slots.mu.Unlock()
		place.slots.note(place.workflow, large)
	}
}

// over is called when only the trace of the run is left to write. A large run waits
// for others with that, so it does not keep its place.
func (place *runPlace) over(large bool) {
	if place != nil && large {
		place.goAway()
	}
}

// free gives the place up for good.
func (place *runPlace) free() {
	if place == nil {
		return
	}
	place.mu.Lock()
	defer place.mu.Unlock()
	switch {
	case place.held:
		place.slots.release(place.tenant)
	case place.away:
		place.slots.stayAway(place.tenant)
	}
	place.held, place.away = false, false
}
