//go:build tla

package engine

import "context"

// tlaNobody panics if a place is not back once all runs are over.
func tlaNobody(slots *fastSlots, places int) {
	tlaSettled(slots, places)
	slots.mu.Lock()
	defer slots.mu.Unlock()
	if slots.free != places || len(slots.tenants) != 0 || len(slots.returning) != 0 || len(slots.turns) != 0 {
		panic("a place is not given back")
	}
}

// A step waits for a service, and its run may go out at any moment of that.
//
//tla:model
func aStepWaitsForAService() {
	slots, ctx := newFastSlots(1), context.Background()
	slots.maxOut = 4
	_ = slots.take(ctx, "a", "w", 1, forever)
	place := slots.placeOf("a", "w")
	waitingRun{place, ctx}.Waits(0)()
	place.mu.Lock()
	if place.is != placed {
		panic("the run goes on without a place")
	}
	place.mu.Unlock()
	place.free()
	tlaNobody(slots, 1)
}
