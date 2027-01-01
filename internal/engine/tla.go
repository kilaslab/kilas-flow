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

// Requests of two tenants and a worker want the two places, and one leaves its
// place for a while.
//
//tla:model
func placesAreHandedOn() {
	slots := newFastSlots(2)
	done, ctx := make(chan struct{}), context.Background()
	small, stop := context.WithCancel(ctx)
	go func() {
		if slots.take(ctx, "a", "w", 1, forever) == nil {
			slots.goAway("a", "w", true)
			tlaSettled(slots, 2)
			slots.stayAway("a", false)
		}
		done <- struct{}{}
	}()
	go func() {
		if slots.take(ctx, "b", "v", 1, forever) == nil {
			slots.release("b")
		}
		tlaSettled(slots, 2)
		done <- struct{}{}
	}()
	go func() {
		if slots.acquireWorkers(small, smallRuns) == nil {
			slots.release(workersPlace)
		}
		done <- struct{}{}
	}()
	<-done
	<-done
	tlaSettled(slots, 2)
	stop()
	<-done
	tlaSettled(slots, 2)
}

// A request gives up while places are given out.
//
//tla:model
func aRequestGivesUp() {
	slots := newFastSlots(1)
	done := make(chan struct{})
	ctx, leave := context.WithCancel(context.Background())
	for index := range 3 {
		go func() {
			own := context.Background()
			if index == 0 {
				own = ctx
			}
			if slots.take(own, "a", "w", 1, forever) == nil {
				slots.release("a")
			}
			tlaSettled(slots, 1)
			done <- struct{}{}
		}()
	}
	leave()
	for range 3 {
		<-done
	}
	tlaSettled(slots, 1)
}
