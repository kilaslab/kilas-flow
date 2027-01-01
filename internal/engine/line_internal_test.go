package engine

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// longLine is places whose line is as long as a server's.
func longLine(places int, ending <-chan struct{}) *fastSlots {
	slots := newFastSlots(places)
	slots.longerLine(longestWait, ending)
	return slots
}

// ask has so many requests ask for a place at once, each for a run that takes so long,
// and tells how many were turned away and after how long the last of them was.
func ask(slots *fastSlots, tenant, workflow string, requests int, run time.Duration) (refused int, last time.Duration) {
	var group sync.WaitGroup
	var mu sync.Mutex
	began := time.Now()
	for range requests {
		group.Go(func() {
			if err := slots.acquire(context.Background(), tenant, workflow, 0, time.Second); err != nil {
				mu.Lock()
				defer mu.Unlock()
				refused, last = refused+1, max(last, time.Since(began))
				return
			}
			time.Sleep(run)
			slots.release(tenant)
		})
	}
	group.Wait()
	return refused, last
}

// More callers than eight to a place wait for their turn when it comes soon, also longer
// than one waits otherwise.
func TestManyCallersOfShortRunsWaitInTheLine(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		slots := longLine(10, nil)
		began := time.Now()
		// 8 of the 10 places, 10 ms each: 800 a second.
		if refused, _ := ask(slots, "a", "w", 4000, 10*time.Millisecond); refused != 0 {
			t.Errorf("%d of 4000 callers were turned away", refused)
		}
		if took := time.Since(began); took != 5*time.Second {
			t.Errorf("they were served in %s, want 5s", took)
		}
		if slots.waiting != 0 || len(slots.tenants) != 0 || slots.free != 10 {
			t.Errorf("after them: %d waiting, %d tenants, %d free", slots.waiting, len(slots.tenants), slots.free)
		}
	})
}

// Callers whose turn is far off are turned away after the usual time, as the queue is
// better for them: another process may have a worker.
func TestCallersOfLongRunsDoNotWaitForLonger(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		slots := longLine(10, nil)
		refused, last := ask(slots, "a", "w", 300, 2*time.Second)
		if refused != 292 || last != time.Second {
			t.Errorf("%d were turned away within %s, want 292 within 1s", refused, last)
		}
	})
}

// Nobody waits for longer than a second once the server stops, so that it does not stop
// later because of them.
func TestNobodyWaitsForLongerOnceTheServerStops(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ending := make(chan struct{})
		slots := longLine(10, ending)
		time.AfterFunc(1500*time.Millisecond, func() { close(ending) })
		refused, last := ask(slots, "a", "w", 4000, 10*time.Millisecond)
		if last != 2*time.Second || refused < 2300 || refused > 2500 {
			t.Errorf("%d were turned away within %s, want about 2400 within 2s", refused, last)
		}
	})
}

// Of a workflow with large runs no more wait than before, and they cost the others of
// their tenant and other tenants nothing.
func TestLargeRunsDoNotGetALongerLine(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		slots := longLine(4, nil)
		slots.note("large", true)
		var others, large atomic.Int64
		var group sync.WaitGroup
		group.Go(func() {
			refused, last := ask(slots, "a", "large", 500, 20*time.Millisecond)
			large.Store(int64(refused))
			if last > time.Second {
				t.Errorf("one with large runs waited for %s", last)
			}
		})
		synctest.Wait()
		if slots.largeOnes != slots.maxWaiting {
			t.Errorf("%d with large runs wait, want %d", slots.largeOnes, slots.maxWaiting)
		}
		for _, tenant := range []string{"a", "b"} {
			group.Go(func() {
				refused, _ := ask(slots, tenant, "small", 100, 20*time.Millisecond)
				others.Add(int64(refused))
			})
		}
		group.Wait()
		if large.Load() < 400 || others.Load() != 0 || slots.largeOnes != 0 || slots.waiting != 0 {
			t.Errorf("turned away: %d large, %d others; left in the line: %d large, %d in all", large.Load(), others.Load(), slots.largeOnes, slots.waiting)
		}
	})
}

// Too many requests with large runs make room among themselves: nobody else in the line
// leaves for them.
func TestLargeRunsSendNobodyElseAway(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		slots := longLine(4, nil)
		slots.note("large", true)
		var group sync.WaitGroup
		flood := func(tenant string, requests int) {
			group.Go(func() { ask(slots, tenant, "large", requests, 20*time.Millisecond) })
			synctest.Wait()
		}
		flood("a", 40)
		// Nothing is known of these yet, and they are the newest of their tenant.
		var refused int
		group.Go(func() { refused, _ = ask(slots, "a", "new", 20, 20*time.Millisecond) })
		synctest.Wait()
		flood("b", 40)
		slots.mu.Lock()
		large := slots.largeOnes
		slots.mu.Unlock()
		if large != slots.maxWaiting {
			t.Errorf("%d with large runs wait, want %d", large, slots.maxWaiting)
		}
		group.Wait()
		if refused != 0 {
			t.Errorf("%d of a workflow nothing is known of were turned away", refused)
		}
	})
}

// A workflow that has not run yet begins after the usual wait, also where its tenant has
// many callers of one whose runs are small.
func TestANewWorkflowHasItsTurnBesideManySmallRuns(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		slots := longLine(10, nil)
		slots.note("small", false)
		ctx, stop := context.WithCancel(context.Background())
		var group sync.WaitGroup
		for range 300 {
			group.Go(func() {
				for ctx.Err() == nil && slots.acquire(ctx, "a", "small", 0, time.Second) == nil {
					time.Sleep(10 * time.Millisecond)
					slots.release("a")
				}
			})
		}
		time.Sleep(5 * time.Second)
		began := time.Now()
		if err := slots.acquire(ctx, "a", "new", 0, time.Second); err != nil {
			t.Errorf("it got %v", err)
		} else {
			slots.release("a")
		}
		if waited := time.Since(began); waited > 1100*time.Millisecond {
			t.Errorf("it waited for %s, want about 1s", waited)
		}
		stop()
		group.Wait()
	})
}

// A line that is full of one tenant's requests makes room for another's, whose turn comes
// next.
func TestALongLineKeepsNoOtherTenantOut(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		slots := longLine(4, nil)
		slots.maxLine = 1000
		var refused atomic.Int64
		var flood sync.WaitGroup
		flood.Go(func() {
			turnedAway, _ := ask(slots, "flood", "w", 2000, time.Millisecond)
			refused.Store(int64(turnedAway))
		})
		synctest.Wait()
		began := time.Now()
		if err := slots.acquire(context.Background(), "quiet", "v", 0, time.Second); err != nil {
			t.Fatalf("beside a flood another tenant got %v", err)
		}
		if waited := time.Since(began); waited > time.Millisecond {
			t.Errorf("it waited for %s", waited)
		}
		slots.release("quiet")
		flood.Wait()
		// 3 began, 1,000 waited.
		if refused.Load() != 997 {
			t.Errorf("%d of the flood were turned away, want 997", refused.Load())
		}
	})
}

// One that is to be queued rather than wait does not get into the line.
func TestNoWaitIsNoWait(t *testing.T) {
	t.Parallel()
	slots := longLine(1, nil)
	if err := slots.acquire(context.Background(), "a", "w", 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := slots.acquire(context.Background(), "a", "w", 0, 0); !errors.Is(err, ErrFastBusy) {
		t.Errorf("got %v", err)
	}
	slots.release("a")
	if len(slots.tenants) != 0 {
		t.Errorf("%d tenants are left", len(slots.tenants))
	}
}
