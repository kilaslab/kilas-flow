package engine

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// The time of a run, and of what runs within it, stands still while it waits for the
// place that it left to a service's wait, and at no other time.
func TestTheTimeOfARunStandsStillWhileItWaitsForItsPlace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slots := outSlots(1, 10)
		slots.share = 1
		place := placeFor(t, slots, "a", "slow")
		ctx, cancel := withBudget(place.with(t.Context()), 10*time.Second)
		defer cancel()
		within, over := withBudget(ctx, 5*time.Second)
		defer over()
		child, stop := context.WithTimeout(within, time.Hour)
		defer stop()
		began := time.Now()
		go func() {
			time.Sleep(time.Second)
			other := placeFor(t, slots, "b", "other")
			time.Sleep(20 * time.Second)
			other.free()
		}()
		asks(place.during(ctx), 2*time.Second)
		// It has waited for 14 s, until it goes on beside the other one or that one is over.
		waited := time.Since(began) - 2*time.Second
		if waited < 10*time.Second || child.Err() != nil {
			t.Fatalf("after %s: %v", waited, child.Err())
		}
		<-child.Done()
		if took := time.Since(began) - waited; took != 5*time.Second || !errors.Is(child.Err(), context.DeadlineExceeded) || !errors.Is(context.Cause(child), context.DeadlineExceeded) {
			t.Errorf("the time within it ended after %s, %v", took, child.Err())
		}
		if until, _ := ctx.Deadline(); until.Sub(began) != 10*time.Second+waited {
			t.Errorf("the run ends after %s, and it waited %s", until.Sub(began), waited)
		}
		<-ctx.Done()
		if took := time.Since(began) - waited; took != 10*time.Second || !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			t.Errorf("the run ended after %s, %v", took, ctx.Err())
		}
		over()
		cancel()
		if len(place.budgets) != 0 {
			t.Error("what is over is kept")
		}
		place.free()
	})
}

// It is a context like any other to those made of it.
func TestABudgetIsAContext(t *testing.T) {
	place := placeFor(t, outSlots(1, 10), "a", "any")
	for name, end := range map[string]func(cancelParent, cancel func()){
		"its parent": func(cancelParent, _ func()) { cancelParent() },
		"itself":     func(_, cancel func()) { cancel() },
	} {
		why := errors.New("why")
		parent, cancelParent := context.WithCancelCause(place.with(t.Context()))
		ctx, cancel := withBudget(parent, time.Hour)
		child, stop := context.WithCancel(ctx)
		defer stop()
		var called sync.WaitGroup
		called.Add(1)
		context.AfterFunc(ctx, called.Done)
		if !context.AfterFunc(ctx, func() { t.Error("this was taken back") })() {
			t.Error("it was called already")
		}
		end(func() { cancelParent(why) }, cancel)
		<-child.Done()
		called.Wait()
		if ctx.Err() != context.Canceled || child.Err() != context.Canceled {
			t.Errorf("%s: %v, %v", name, ctx.Err(), child.Err())
		}
		if name == "its parent" && context.Cause(child) != why {
			t.Errorf("the cause is %v", context.Cause(child))
		}
		late, stopLate := context.WithCancel(ctx)
		defer stopLate()
		<-late.Done()
		cancel()
		cancelParent(nil)
	}
	if len(place.budgets) != 0 {
		t.Error("what is over is kept")
	}
}

// What was cancelled before it began has no time at all.
func TestABudgetOfWhatIsOverIsOver(t *testing.T) {
	place := placeFor(t, outSlots(1, 10), "a", "any")
	for range 100 {
		parent, cancelParent := context.WithCancel(place.with(t.Context()))
		cancelParent()
		ctx, cancel := withBudget(parent, time.Hour)
		if ctx.Err() != context.Canceled {
			t.Fatal("it is not over")
		}
		cancel()
	}
}
