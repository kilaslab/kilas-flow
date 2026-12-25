package engine

import (
	"context"
	"math"
	"sync"

	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// runPlace is the place of one run among those that run at once, or nil where
// they are not counted. The run gives it up for as long as it waits for memory: a
// small run needs none, and would wait behind large ones that do nothing.
type runPlace struct {
	slots  *fastSlots
	tenant string
	// most is how many places the tenant may have.
	most int

	mu sync.Mutex
	// held is whether the run has its place, and away whether it gave it up for
	// a while.
	held, away bool
}

// placeOf is the place that acquire took for a request's run.
func (slots *fastSlots) placeOf(tenant string) *runPlace {
	return &runPlace{slots: slots, tenant: tenant, most: slots.share, held: true}
}

// placeOfAny is the place that acquireAny took.
func (slots *fastSlots) placeOfAny(holder string) *runPlace {
	return &runPlace{slots: slots, tenant: holder, most: math.MaxInt, held: true}
}

// leave gives the place up until back is called, which waits for it for as long
// as ctx, the run's, goes on. It comes free: whoever has one works, or leaves it
// to wait for memory. Steps of an agent that work beside each other share the place, and
// have it as long as none of them waits.
func (place *runPlace) leave(ctx context.Context) (back func()) {
	place.mu.Lock()
	defer place.mu.Unlock()
	if place.held && place.slots.goAway(place.tenant) {
		place.held, place.away = false, true
	}
	return func() {
		place.mu.Lock()
		defer place.mu.Unlock()
		if place.away {
			place.away, place.held = false, place.slots.takeAgain(ctx, place.tenant, place.most)
		}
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
		place.slots.stayAway()
	}
	place.held, place.away = false, false
}
