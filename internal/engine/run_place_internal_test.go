package engine

import (
	"context"
	"errors"
	"math/rand/v2"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

func placeFor(t *testing.T, slots *fastSlots, tenant, workflow string) *runPlace {
	t.Helper()
	if err := slots.acquire(t.Context(), tenant, workflow, 0, time.Hour); err != nil {
		t.Fatal(err)
	}
	return slots.placeOf(tenant, workflow)
}

// empty fails unless every place is free and nobody is known any more.
func (slots *fastSlots) empty(t *testing.T, places int) {
	t.Helper()
	if slots.free != places || slots.away != 0 || len(slots.returning) != 0 || len(slots.tenants) != 0 {
		t.Errorf("after everybody left: %d places are free, %d runs are away, %d come back, and there are %d tenants", slots.free, slots.away, len(slots.returning), len(slots.tenants))
	}
}

// know has every one of the workflows run once, with little data.
func (slots *fastSlots) know(t *testing.T, workflows ...string) {
	t.Helper()
	for _, workflow := range workflows {
		place := placeFor(t, slots, "a", workflow)
		place.ran(false)
		place.free()
	}
}

// begins starts a run as soon as it may, and reports on the channel.
func (slots *fastSlots) begins(t *testing.T, tenant, workflow string) chan *runPlace {
	begun := make(chan *runPlace, 1)
	go func() { begun <- placeFor(t, slots, tenant, workflow) }()
	synctest.Wait()
	return begun
}

// A run that comes back gets the next place, before requests that wait longer,
// and does not go on without one.
func TestARunThatComesBackIsNext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slots := newFastSlots(4) // Of which one tenant may have three.
		slots.know(t, "small")
		large, others := placeFor(t, slots, "a", "large"), []*runPlace{placeFor(t, slots, "a", "small"), placeFor(t, slots, "a", "small")}
		back := large.leave(t.Context())
		others = append(others, placeFor(t, slots, "a", "small"))
		request := slots.begins(t, "a", "small")
		returned := make(chan bool, 1)
		go func() { back(); returned <- true }()
		synctest.Wait()
		if len(request) != 0 || len(returned) != 0 {
			t.Fatal("one went on without a place, or as the tenant's fourth")
		}
		others[0].free()
		synctest.Wait()
		if len(request) != 0 || len(returned) != 1 {
			t.Error("the run that comes back is not the first")
		}
		large.free()
		synctest.Wait()
		(<-request).free()
		others[1].free()
		others[2].free()
		slots.empty(t, 4)
	})
}

// A run that was cancelled does not wait for its place, and one that is over
// takes none.
func TestARunThatIsOverTakesNoPlace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slots := newFastSlots(1)
		slots.share = 1
		slots.know(t, "small")
		cancelled, cancel := context.WithCancel(t.Context())
		first := placeFor(t, slots, "a", "large")
		back := first.leave(cancelled)
		second := placeFor(t, slots, "a", "small")
		time.AfterFunc(time.Second, cancel)
		began := time.Now()
		if back(); time.Since(began) != time.Second {
			t.Errorf("the cancelled run went on after %s", time.Since(began))
		}
		first.free()
		back = second.leave(t.Context())
		second.free()
		back()
		slots.empty(t, 1)
	})
}

// A place that a large run left is for small runs. Large ones, and those of which
// nothing is known, wait as if it was still taken: more of them would hold the
// memory that the others wait for. A workflow is large for a while after its last
// large run.
func TestOnlySmallRunsBeginOnAPlaceThatIsLeft(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slots := newFastSlots(1)
		slots.share = 1
		slots.know(t, "small", "large")
		large := placeFor(t, slots, "a", "large")
		// It waits before a small one does, of another workflow of its tenant.
		next, unknown := slots.begins(t, "a", "large"), make(chan bool, 1)
		go func() { unknown <- slots.acquireWorkers(t.Context(), anyRun) == nil }()
		first := slots.begins(t, "a", "without a run yet")
		small := slots.begins(t, "a", "small")
		back := large.leave(t.Context())
		synctest.Wait()
		if len(small) != 1 || len(next) != 0 || len(unknown) != 0 || len(first) != 0 {
			t.Fatalf("the small run begins: %v, the large: %v, the unknown: %v, and a first one: %v", len(small) == 1, len(next) == 1, len(unknown) == 1, len(first) == 1)
		}
		(<-small).free()
		synctest.Wait()
		if len(next) != 0 || len(unknown) != 0 || len(first) != 0 {
			t.Fatal("a run that may be large began while the first one is away")
		}
		back()
		large.free()
		for range 3 {
			select {
			case place := <-next:
				place.free()
			case place := <-first:
				place.ran(false)
				place.free()
			case <-unknown:
				slots.release(workersPlace)
			}
		}
		slots.empty(t, 1)

		// One that was large waits, and one small run in between changes nothing.
		large.ran(false)
		away := placeFor(t, slots, "a", "other")
		away.over(true)
		(<-slots.begins(t, "a", "without a run yet")).free()
		next = slots.begins(t, "a", "large")
		if len(next) != 0 {
			t.Fatal("a workflow with a large run lately began on a place that was left")
		}
		away.free()
		(<-next).free()
		time.Sleep(largeFor + time.Second)
		away = placeFor(t, slots, "a", "other")
		away.over(true)
		(<-slots.begins(t, "a", "large")).free()
		away.free()
		slots.empty(t, 1)
	})
}

// worker waits for a worker's place, and reports on the channel.
func (slots *fastSlots) worker(t *testing.T, what string) chan bool {
	begun := make(chan bool, 1)
	go func() { begun <- slots.acquireWorkers(t.Context(), what) == nil }()
	synctest.Wait()
	return begun
}

// While runs are away a worker gets a place for a small run, and one for the run that
// room was made for, but none for any other.
func TestWorkersBeginOnAPlaceThatIsLeft(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slots := newFastSlots(2)
		slots.share = 2
		slots.know(t, "small")
		first, second := placeFor(t, slots, "a", "large"), placeFor(t, slots, "b", "large")
		other, small := slots.worker(t, anyRun), slots.worker(t, smallRuns)
		back := first.leave(t.Context())
		synctest.Wait()
		if len(small) != 1 || len(other) != 0 {
			t.Fatalf("a place was left: a small run has it: %v, and any run: %v", len(small) == 1, len(other) == 1)
		}
		second.goAway()
		room := slots.worker(t, roomyRun)
		if len(room) != 1 || len(other) != 0 {
			t.Fatalf("all are away: the run that room was made for begins: %v, and any run: %v", len(room) == 1, len(other) == 1)
		}
		// Workers and tenants take turns there too.
		request, small := slots.begins(t, "a", "small"), slots.worker(t, smallRuns)
		slots.release(workersPlace)
		synctest.Wait()
		next := slots.worker(t, smallRuns)
		if len(small) != 1 || len(request) != 0 {
			t.Fatal("it was the workers' turn")
		}
		slots.release(workersPlace)
		synctest.Wait()
		if len(request) != 1 || len(next) != 0 {
			t.Fatal("it was the request's turn")
		}
		(<-request).free()
		slots.release(workersPlace)
		slots.release(workersPlace)
		back()
		first.free()
		second.free()
		synctest.Wait()
		if len(other) != 1 {
			t.Fatal("nobody is away, and no worker begins with any run")
		}
		slots.release(workersPlace)
		slots.empty(t, 2)
	})
}

// A place that is for any run is not taken for a small one: a large run in the queue
// begins as soon as it could without them.
func TestSmallRunsLeaveOthersTheirPlace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slots := newFastSlots(2)
		slots.share = 2
		small := slots.worker(t, smallRuns)
		large := placeFor(t, slots, "a", "large")
		large.goAway()
		synctest.Wait()
		if len(small) != 0 {
			t.Fatal("with two places free and one run away there is one for any run")
		}
		// That one is taken, so the other is for small runs now.
		second := placeFor(t, slots, "b", "large")
		synctest.Wait()
		if len(small) != 1 {
			t.Fatal("nobody told the worker of the place that is left")
		}
		// Small runs one after the other, while a worker waits to begin with any run.
		other := slots.worker(t, anyRun)
		slots.release(workersPlace)
		<-small
		small = slots.worker(t, smallRuns)
		if len(small) != 1 || len(other) != 0 {
			t.Fatal("the place that is left is for a small run again")
		}
		second.free()
		synctest.Wait()
		if len(other) != 0 {
			t.Fatal("any run began on a place that was left")
		}
		slots.release(workersPlace)
		next := slots.worker(t, smallRuns)
		if len(other) != 1 || len(next) != 1 {
			t.Fatal("both places are free: one is for any run and one for a small one")
		}
		slots.release(workersPlace)
		slots.release(workersPlace)
		large.free()
		slots.empty(t, 2)
	})
}

// Workflows whose runs were small may all have a large one next, so many of those may
// begin and leave. There is an end to that, and they come back all the same.
func TestNoRunBeginsWhileManyAreAway(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slots := newFastSlots(1)
		slots.share = 1
		slots.know(t, "small", "a", "b", "c")
		var places []*runPlace
		var backs []func()
		for index := range slots.maxAway {
			place := placeFor(t, slots, "a", string(rune('a'+index)))
			places, backs = append(places, place), append(backs, place.leave(t.Context()))
		}
		begun := slots.begins(t, "b", "small")
		if len(begun) != 0 || slots.free != 1 {
			t.Fatalf("with %d runs away another began, or a place is not free", slots.away)
		}
		backs[0]()
		if !places[0].held {
			t.Fatal("a run that was away has no place again")
		}
		// It may leave once more, and the next one comes back.
		back := places[0].leave(t.Context())
		backs[1]()
		places[1].free()
		(<-begun).free()
		back()
		for _, place := range places {
			place.free()
		}
		slots.empty(t, 1)
	})
}

// Large runs that wait for memory and small ones that wait for a place never wait
// for each other in a circle, never are more at once than there are places, and a
// small one does not wait until a large one gets its memory. No more large runs
// have begun than there are places, unless their workflows only had small ones yet.
func TestRunsLeaveTheirPlaceToWaitForMemory(t *testing.T) {
	const mb = 1 << 20
	for seed := range uint64(200) {
		runs, starting := 12, 1000
		if seed%2 == 1 {
			runs, starting = 30, 100
		}
		synctest.Test(t, func(t *testing.T) {
			random := rand.New(rand.NewPCG(seed, 1))
			slots, pool := newFastSlots(4), runmemory.New(100*mb, true)
			slots.know(t, "small")
			if seed%4 == 0 {
				for run := range runs {
					slots.know(t, string(rune('a'+run)))
				}
			}
			var mu sync.Mutex
			working, begun := 0, 0
			count := func(at *int, by int) int {
				mu.Lock()
				defer mu.Unlock()
				*at += by
				return *at
			}
			work := func(took time.Duration) {
				if now := count(&working, 1); now > 4 {
					t.Errorf("seed %d: %d runs at once in 4 places", seed, now)
				}
				time.Sleep(took)
				count(&working, -1)
			}
			var all sync.WaitGroup
			began := time.Now()
			for run := range runs {
				var asks []int64
				for range 1 + random.IntN(4) {
					asks = append(asks, int64(2+random.IntN(28))*mb)
				}
				took, starts, worker := time.Duration(1+random.IntN(300))*time.Millisecond, time.Duration(random.IntN(starting))*time.Millisecond, random.IntN(3) == 0
				all.Go(func() {
					time.Sleep(starts)
					workflow := "large"
					if seed%4 == 0 {
						workflow = string(rune('a' + run)) // Each is a surprise.
					}
					var place *runPlace
					if worker {
						_ = slots.acquireWorkers(t.Context(), anyRun)
						place = slots.placeOf(workersPlace, "")
						place.workflow = workflow
					} else {
						place = placeFor(t, slots, "a", workflow)
					}
					defer place.free()
					if now := count(&begun, 1); now > 4 && seed%4 != 0 {
						t.Errorf("seed %d: %d large runs have begun in 4 places", seed, now)
					}
					defer count(&begun, -1)
					account := pool.Account()
					defer account.Close()
					ctx := place.during(t.Context())
					for _, bytes := range asks {
						if err := account.Take(ctx, runmemory.Ask{Data: bytes}); err != nil {
							var tooMuch *runmemory.TooMuch
							if !errors.Is(err, runmemory.ErrBusy) && !errors.As(err, &tooMuch) {
								t.Errorf("seed %d: %v", seed, err)
							}
							return
						}
						work(took)
					}
				})
			}
			for range 20 {
				starts := time.Duration(random.IntN(3000)) * time.Millisecond
				all.Go(func() {
					time.Sleep(starts)
					asked := time.Now()
					place := placeFor(t, slots, "small", "small")
					if waited := time.Since(asked); waited > 5*time.Second {
						t.Errorf("seed %d: a small run waited %s", seed, waited)
					}
					defer place.free()
					work(time.Millisecond)
				})
			}
			all.Wait()
			// At most four steps of 300 ms, one run after the other.
			if took := time.Since(began); took > time.Duration(runs)*1300*time.Millisecond {
				t.Errorf("seed %d: they took %s", seed, took)
			}
			slots.empty(t, 4)
			if pool.Taken() != 0 {
				t.Errorf("seed %d: %d MB are taken", seed, pool.Taken()/mb)
			}
		})
	}
}
