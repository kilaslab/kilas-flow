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
		large := placeFor(t, slots, "a", "large")
		// It waits before a small one does, of another workflow of its tenant.
		next, unknown := slots.begins(t, "a", "large"), make(chan bool, 1)
		go func() { unknown <- slots.acquireAny(t.Context(), workersPlace) == nil }()
		small := slots.begins(t, "a", "small")
		back := large.leave(t.Context())
		synctest.Wait()
		if len(small) != 1 || len(next) != 0 || len(unknown) != 0 {
			t.Fatalf("the small run begins: %v, the large: %v, and the unknown: %v", len(small) == 1, len(next) == 1, len(unknown) == 1)
		}
		(<-small).free()
		synctest.Wait()
		if len(next) != 0 || len(unknown) != 0 {
			t.Fatal("a run that may be large began while the first one is away")
		}
		back()
		large.free()
		for range 2 {
			select {
			case place := <-next:
				place.free()
			case <-unknown:
				slots.release(workersPlace)
			}
		}
		slots.empty(t, 1)

		time.Sleep(largeFor + time.Second)
		away := placeFor(t, slots, "a", "other")
		away.over(true)
		(<-slots.begins(t, "a", "large")).free()
		away.free()
		slots.empty(t, 1)
	})
}

// A workflow is not known as large before its first large run, so many of its runs
// may begin and leave. There is an end to that, and they come back all the same.
func TestNoRunBeginsWhileManyAreAway(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slots := newFastSlots(1)
		slots.share = 1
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
// have begun than there are places, once it is known that they are large.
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
						_ = slots.acquireAny(t.Context(), workersPlace)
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
