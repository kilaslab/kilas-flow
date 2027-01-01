package engine

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// full is places that runs of tenant a have all, claimed by workers, for so long.
func full(t *testing.T, places int, since time.Duration) (slots *fastSlots, runs []*runPlace) {
	t.Helper()
	slots = newFastSlots(places)
	slots.maxOut = places
	for range places {
		if err := slots.acquireWorkers(t.Context(), anyRun); err != nil {
			t.Fatal(err)
		}
		place := slots.placeOf(workersPlace, "")
		place.claimed("a", "slow")
		runs = append(runs, place)
	}
	slots.gave = time.Now().Add(-since)
	return slots, runs
}

func acquired(slots *fastSlots, tenant, workflow string) bool {
	return slots.acquire(context.Background(), tenant, workflow, 0, 0) == nil
}

// Runs of one tenant that take long had all places until one of them was over. A tenant
// with none at work gets one beside them then.
func TestATenantWithNoRunAtWorkBeginsBesideTheOthers(t *testing.T) {
	t.Parallel()
	slots, runs := full(t, 4, besideAfter)
	if acquired(slots, "a", "") {
		t.Error("the tenant that has them all gets one more")
	}
	if !acquired(slots, "b", "") {
		t.Fatal("another tenant waits for them")
	}
	if acquired(slots, "b", "") || acquired(slots, "c", "") {
		t.Error("two begin beside the others")
	}
	slots.release("b")
	if !acquired(slots, "c", "") {
		t.Error("the next one waits although the first is over")
	}
	// One of the others is over, and whoever is next has its place, whose turn it is not
	// to wait for the one beside them.
	runs[0].free()
	if !acquired(slots, "a", "") {
		t.Error("one of the others is over, and its place is kept")
	}
	slots.release("c")
	if acquired(slots, "b", "") {
		t.Error("one begins beside the others right after a place was given")
	}
	slots.gave = time.Now().Add(-besideAfter)
	if !acquired(slots, "b", "") {
		t.Error("nobody begins beside them any more")
	}
	slots.release("b")
	slots.release("a")
	for _, run := range runs[1:] {
		run.free()
	}
	if slots.free != 4 || len(slots.claimed) != 0 || len(slots.tenants) != 0 {
		t.Errorf("left behind: %d free, %v, %d tenants", slots.free, slots.claimed, len(slots.tenants))
	}

	// On a server that is to do little at once it waits.
	if slots, _ := full(t, 3, besideAfter); acquired(slots, "b", "") {
		t.Error("one begins beside the others where there are three places")
	}
	slots, _ = full(t, 4, besideAfter)
	if slots.maxOut = 0; acquired(slots, "b", "") {
		t.Error("one begins beside the others where all runs under way are limited")
	}
	// Where a large run waits for memory, one that may need some waits behind it.
	slots, runs = full(t, 4, besideAfter)
	slots.note("tiny", false)
	runs[0].goAway()
	if !acquired(slots, "c", "tiny") {
		t.Fatal("a small run does not get the place that a large one left")
	}
	slots.gave = time.Now().Add(-besideAfter)
	if acquired(slots, "b", "") {
		t.Error("one that is not known as small begins while large runs wait for memory")
	}
	if !acquired(slots, "b", "tiny") {
		t.Error("a small one waits")
	}
}

// It does not ask again: whoever waits hears of it once all have been taken for a while.
func TestOneThatWaitsBeginsBesideTheOthersInTime(t *testing.T) {
	t.Parallel()
	slots, _ := full(t, 4, besideAfter-200*time.Millisecond)
	began := time.Now()
	if err := slots.acquire(t.Context(), "b", "", 0, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(began); took < 150*time.Millisecond || took > 5*time.Second {
		t.Errorf("it began after %v", took)
	}
	slots.release("b")

	// So does the worker for such runs, and it knows whose those are.
	if err := slots.acquireWorkers(t.Context(), othersRun); err != nil {
		t.Fatal(err)
	}
	if busy := slots.tenantsAtWork(); !slices.Equal(busy, []string{"a"}) {
		t.Errorf("%v have runs at work", busy)
	}
	place := slots.workerPlace(othersRun)
	place.claimed("b", "quick")
	// Its run waits for a service, and comes back beside the others too.
	if !slots.goOut(workersPlace) {
		t.Fatal("it cannot wait without a place")
	}
	place.holdsNone()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if !slots.comeBack(ctx, workersPlace, "b", true, true) {
		t.Error("it does not come back")
	}
	place.free()
}

// Once a few slow runs had all places, the requests of tenants that always have one
// waiting got each that came free, as the one beside the others: the workers, and runs
// that came back, had no turn until the requests stopped.
func TestRequestsWithoutEndLeaveThePlacesToTheOthers(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		slots, runs := full(t, 4, 0)
		away := runs[0]
		if !slots.goOut(workersPlace) {
			t.Fatal("it cannot wait without a place")
		}
		away.holdsNone()
		if err := slots.acquireWorkers(t.Context(), anyRun); err != nil {
			t.Fatal(err)
		}
		runs[0] = slots.workerPlace(anyRun)
		runs[0].claimed("a", "slow")
		for index, run := range runs {
			time.AfterFunc(time.Duration(3+index)*time.Second, run.free)
		}
		ctx, stop := context.WithTimeout(t.Context(), 20*time.Second)
		defer stop()
		var requests, worked, other atomic.Int64
		for index := range 16 {
			tenant := string(rune('b' + index))
			for range 2 {
				go func() {
					for ctx.Err() == nil {
						if slots.acquire(ctx, tenant, "quick", 0, time.Second) == nil {
							requests.Add(1)
							place := slots.placeOf(tenant, "quick")
							time.Sleep(50 * time.Millisecond)
							place.free()
						}
					}
				}()
			}
		}
		go func() {
			for ctx.Err() == nil && slots.acquireWorkers(ctx, anyRun) == nil {
				place := slots.workerPlace(anyRun)
				place.claimed("a", "queued")
				time.Sleep(50 * time.Millisecond)
				place.free()
				worked.Add(1)
			}
		}()
		go func() {
			for ctx.Err() == nil && slots.acquireWorkers(ctx, othersRun) == nil {
				place := slots.workerPlace(othersRun)
				place.claimed("z", "queued")
				time.Sleep(50 * time.Millisecond)
				place.free()
				other.Add(1)
			}
		}()
		time.Sleep(4 * time.Second)
		began := time.Now()
		if !slots.comeBack(ctx, workersPlace, "a", true, true) {
			t.Error("a run does not come back")
		}
		if took := time.Since(began); took > time.Second {
			t.Errorf("a run came back after %v", took)
		}
		runs = append(runs, slots.placeOf(workersPlace, ""))
		runs[4].owner = "a"
		runs[4].free()
		<-ctx.Done()
		synctest.Wait()
		// 17 take turns, in two to four places for 50 ms each.
		if worked.Load() < 20 {
			t.Errorf("a worker had %d turns beside %d requests", worked.Load(), requests.Load())
		}
		if requests.Load() < 200 {
			t.Errorf("%d requests had a place", requests.Load())
		}
		t.Logf("%d requests, %d runs of the queue, %d beside", requests.Load(), worked.Load(), other.Load())
		time.Sleep(time.Minute)
		synctest.Wait()
		slots.empty(t, 4)
	})
}

// The worker for runs of tenants without one at work stands in the line for itself: each
// place beside the others that it got had cost the other workers their turn, so that they
// had next to none beside requests that take equally long.
func TestTheWorkerBesideCostsTheOthersNoTurn(t *testing.T) {
	t.Parallel()
	turns := func(beside bool) int64 {
		var worked atomic.Int64
		synctest.Test(t, func(t *testing.T) {
			slots := newFastSlots(4)
			slots.maxOut = 4
			ctx, stop := context.WithTimeout(t.Context(), 20*time.Minute)
			defer stop()
			for index := range 8 {
				tenant := string(rune('b' + index%4))
				go func() {
					time.Sleep(time.Duration(index) * 750 * time.Millisecond)
					for ctx.Err() == nil && slots.acquire(ctx, tenant, "slow", 0, 10*time.Minute) == nil {
						place := slots.placeOf(tenant, "slow")
						time.Sleep(3 * time.Second)
						place.free()
					}
				}()
			}
			worker := func(what, owner string, count *atomic.Int64) {
				for ctx.Err() == nil && slots.acquireWorkers(ctx, what) == nil {
					place := slots.workerPlace(what)
					place.claimed(owner, "queued")
					time.Sleep(50 * time.Millisecond)
					place.free()
					count.Add(1)
				}
			}
			time.Sleep(6 * time.Second)
			go worker(anyRun, "a", &worked)
			var other atomic.Int64
			if beside {
				go worker(othersRun, "z", &other)
			}
			<-ctx.Done()
			time.Sleep(time.Minute)
			synctest.Wait()
			slots.empty(t, 4)
		})
		return worked.Load()
	}
	if with, without := turns(true), turns(false); with < without*2/3 {
		t.Errorf("the other workers had %d turns, and %d without it", with, without)
	}
}

// A run that stays where it is because too many wait already is still the one beside the
// others.
func TestARunThatCannotLeaveStaysBeside(t *testing.T) {
	t.Parallel()
	slots, runs := full(t, 4, besideAfter)
	if err := slots.acquireWorkers(t.Context(), othersRun); err != nil {
		t.Fatal(err)
	}
	place := slots.workerPlace(othersRun)
	place.claimed("b", "quick")
	slots.holdsStill("b", slots.holdsNone("b"))
	if slots.beside != "b" || slots.claimed["b"] != 1 {
		t.Errorf("%q stands beside the others, and %v have places", slots.beside, slots.claimed)
	}
	runs[0].free()
	if !acquired(slots, "c", "") {
		t.Error("the place of one that is over is given to nobody")
	}
	place.free()
	if slots.beside != "" {
		t.Errorf("%q still stands beside them", slots.beside)
	}
}
