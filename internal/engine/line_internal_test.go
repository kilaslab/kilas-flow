package engine

import (
	"context"
	"errors"
	"slices"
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

// While large runs are at work one waits twice as long at most: how soon its turn comes is a
// guess then. A small run passes the large ones in the queue, so to wait in the line first
// only adds to that. Once there were none for a while it is as before.
func TestNobodyWaitsForMuchLongerBesideLargeRuns(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		slots := longLine(10, nil)
		slots.note("large", true)
		refused, last := ask(slots, "a", "w", 4000, 10*time.Millisecond)
		if refused < 2300 || refused > 2500 || last > 2*time.Second {
			t.Errorf("%d were turned away within %s, want about 2400 within 2s", refused, last)
		}
		time.Sleep(largeLately)
		if refused, _ := ask(slots, "a", "w", 4000, 10*time.Millisecond); refused != 0 {
			t.Errorf("%d were turned away long after the last large run", refused)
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

// Runs whose callers have their answer have every other turn beside the requests of their
// tenant, and all of them without any.
func TestAnsweredRunsHaveEveryOtherTurn(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		slots := longLine(1, nil)
		if err := slots.acquire(context.Background(), "a", "w", 0, 0); err != nil {
			t.Fatal(err)
		}
		served := make(chan string, 10)
		wait := func(kind string, acquire func(context.Context) error) {
			go func() {
				if acquire(context.Background()) == nil {
					served <- kind
				}
			}()
			synctest.Wait()
		}
		for range 5 {
			if slots.reserve("w", 0) == 0 {
				t.Fatal("there is no room")
			}
			wait("answered", func(ctx context.Context) error {
				return slots.acquireAnswered(ctx, "a", "w", answeredMemory, time.Minute)
			})
		}
		for range 3 {
			wait("asks", func(ctx context.Context) error { return slots.acquire(ctx, "a", "w", 0, time.Minute) })
		}
		var order []string
		for range 8 {
			slots.release("a")
			order = append(order, <-served)
		}
		slots.release("a")
		if want := []string{"asks", "answered", "asks", "answered", "asks", "answered", "answered", "answered"}; !slices.Equal(order, want) {
			t.Errorf("served %v, want %v", order, want)
		}
		if len(slots.tenants) != 0 || slots.waiting != 0 {
			t.Errorf("%d tenants and %d waiting are left", len(slots.tenants), slots.waiting)
		}
	})
}

// A full line gives up an answered run, which is as well off in the queue, before a
// request that somebody waits for.
func TestAFullLineGivesUpAnsweredRunsFirst(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		slots := longLine(1, nil)
		slots.maxLine, slots.maxWaiting = 4, 4
		if err := slots.acquire(context.Background(), "a", "w", 0, 0); err != nil {
			t.Fatal(err)
		}
		var lost atomic.Int64
		var asking sync.WaitGroup
		for range 4 {
			if slots.reserve("w", 0) == 0 {
				t.Fatal("there is no room for four")
			}
			asking.Go(func() {
				if slots.acquireAnswered(context.Background(), "a", "w", answeredMemory, time.Minute) != nil {
					lost.Add(1)
				}
			})
		}
		synctest.Wait()
		if slots.reserve("w", 0) != 0 {
			t.Error("a full line has room for another answered run")
		}
		var refused atomic.Int64
		for range 5 {
			asking.Go(func() {
				if slots.acquire(context.Background(), "a", "w", 0, time.Minute) != nil {
					refused.Add(1)
				}
			})
			synctest.Wait()
		}
		if lost.Load() != 4 || refused.Load() != 1 {
			t.Errorf("%d answered runs and %d requests gave way, want 4 and 1", lost.Load(), refused.Load())
		}
		for range 5 {
			slots.release("a")
			synctest.Wait()
		}
		asking.Wait()
	})
}

// Runs whose callers have their answer wait on while their turn is near, unless memory
// gets short: the queue is not in memory. A caller who waits for the answer stays.
func TestAnsweredRunsLeaveTheLineWhenMemoryGetsShort(t *testing.T) {
	t.Parallel()
	for _, roomy := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			slots := longLine(1, nil)
			slots.roomy = func() bool { return roomy }
			left := map[bool]int{}
			var mu sync.Mutex
			var group sync.WaitGroup
			for range 15 {
				for _, answered := range []bool{true, false} {
					group.Go(func() {
						err := slots.takeFor(context.Background(), "a", &fastWaiter{workflow: "w", answered: answered}, slots.share, time.Second)
						if err != nil {
							mu.Lock()
							defer mu.Unlock()
							left[answered]++
							return
						}
						time.Sleep(50 * time.Millisecond)
						slots.release("a")
					})
				}
			}
			group.Wait()
			if left[false] > 0 || roomy != (left[true] == 0) {
				t.Errorf("roomy %v: %d answered runs and %d requests left the line", roomy, left[true], left[false])
			}
		})
	}
}

// Only so many answered runs wait: each holds all it needs, and its sender comes back with
// the next at once. A sender beyond them waits itself, for a second at the most.
func TestTooManyAnsweredRunsHoldTheirSendersBack(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		slots := longLine(1, nil)
		slots.maxAnswered = 3*answeredMemory + 100
		if err := slots.acquire(context.Background(), "a", "w", 0, 0); err != nil {
			t.Fatal(err)
		}
		var group sync.WaitGroup
		for range 3 {
			if slots.reserve("w", 0) == 0 {
				t.Fatal("there is no room for three")
			}
			group.Go(func() {
				if slots.acquireAnswered(context.Background(), "a", "w", answeredMemory, time.Minute) == nil {
					slots.release("a")
				}
			})
			synctest.Wait()
		}
		if slots.reserve("w", 0) != 0 {
			t.Error("there is room for a fourth")
		}
		slots.unreserve(answeredMemory) // the next one has the room of one of the three
		if slots.reserve("w", 1000) != 0 {
			t.Error("its input is not counted")
		}
		if slots.reserve("w", 10) != answeredMemory+10*answeredCopies {
			t.Error("there is no room for one with little input")
		}
		began := time.Now()
		if err := slots.acquireBriefly(context.Background(), "a", "w", time.Second); !errors.Is(err, ErrFastBusy) || time.Since(began) != time.Second {
			t.Errorf("a sender got %v after %s, want it sent to the queue after 1s", err, time.Since(began))
		}
		slots.release("a")
		group.Wait()
		slots.unreserve(10 * answeredCopies)
		if slots.answeredBytes != 0 || slots.waiting != 0 || len(slots.tenants) != 0 {
			t.Errorf("%d bytes reserved, %d waiting and %d tenants are left", slots.answeredBytes, slots.waiting, len(slots.tenants))
		}
	})
}
