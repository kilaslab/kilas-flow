//go:build tla

package engine

import (
	"context"
	"slices"
)

// tlaSettled panics if somebody waits who may begin, or if places are lost.
func tlaSettled(slots *fastSlots, places int) {
	slots.mu.Lock()
	defer slots.mu.Unlock()
	running, away, out, waiting := 0, 0, 0, 0
	for _, tenant := range slots.tenants {
		running, away, out = running+tenant.running, away+tenant.away, out+tenant.out
		if !tenant.patient {
			waiting += tenant.waiting()
		}
		for _, waiter := range slices.Concat(tenant.queue, tenant.answered) {
			if slots.mayBegin(tenant, waiter.workflow) {
				panic("a run waits that may begin")
			}
		}
	}
	if running+slots.free != places || away != slots.away || out != slots.out || waiting != slots.waiting {
		panic("places are counted wrong")
	}
}

// A run leaves its place for a while, and a request of another tenant wants it.
//
//tla:model
func placesAreHandedOn() {
	slots := newFastSlots(1)
	done, ctx := make(chan struct{}), context.Background()
	go func() {
		if slots.take(ctx, "a", "w", 1, forever) == nil {
			slots.goAway("a", "w", true)
			tlaSettled(slots, 1)
			slots.stayAway("a", false)
		}
		done <- struct{}{}
	}()
	if slots.take(ctx, "b", "v", 1, forever) == nil {
		slots.release("b")
	}
	tlaSettled(slots, 1)
	<-done
	tlaSettled(slots, 1)
}

// A worker that wants small runs only waits beside a run that is away, and stops.
//
//tla:model
func aWorkerWantsAPlace() {
	slots := newFastSlots(1)
	done := make(chan struct{})
	ctx, stop := context.WithCancel(context.Background())
	go func() {
		if slots.acquireWorkers(ctx, smallRuns) == nil {
			slots.release(workersPlace)
		}
		done <- struct{}{}
	}()
	if slots.take(context.Background(), "a", "w", 1, forever) == nil {
		slots.goAway("a", "w", true)
		tlaSettled(slots, 1)
		slots.stayAway("a", false)
	}
	stop()
	<-done
	tlaSettled(slots, 1)
}

// A request gives up while it is given the place.
//
//tla:model
func aRequestGivesUp() {
	slots := newFastSlots(1)
	done := make(chan struct{})
	ctx, leave := context.WithCancel(context.Background())
	_ = slots.take(context.Background(), "a", "w", 1, forever)
	go func() {
		if slots.take(ctx, "a", "w", 1, forever) == nil {
			slots.release("a")
		}
		done <- struct{}{}
	}()
	go func() {
		leave()
		done <- struct{}{}
	}()
	slots.release("a")
	tlaSettled(slots, 1)
	<-done
	<-done
	tlaNobody(slots, 1)
}
