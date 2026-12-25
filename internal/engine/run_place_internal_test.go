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

func placeFor(t *testing.T, slots *fastSlots, tenant string) *runPlace {
	t.Helper()
	if err := slots.acquire(t.Context(), tenant, 0, time.Hour); err != nil {
		t.Fatal(err)
	}
	return slots.placeOf(tenant)
}

// A run that comes back gets the next place, before requests that wait longer,
// and does not go on without one.
func TestARunThatComesBackIsNext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slots := newFastSlots(4) // Of which one tenant may have three.
		large, others := placeFor(t, slots, "a"), []*runPlace{placeFor(t, slots, "a"), placeFor(t, slots, "a")}
		back := large.leave(t.Context())
		others = append(others, placeFor(t, slots, "a"))
		order := make(chan string, 2)
		go func() {
			place := placeFor(t, slots, "a")
			order <- "a request"
			place.free()
		}()
		synctest.Wait()
		go func() {
			back()
			order <- "the run"
		}()
		synctest.Wait()
		if len(order) != 0 {
			t.Fatalf("%s went on without a place, or as the tenant's fourth", <-order)
		}
		others[0].free()
		if next := <-order; next != "the run" {
			t.Errorf("%s got the place first", next)
		}
		synctest.Wait()
		if len(order) != 0 {
			t.Error("the request got a place that is not free")
		}
		large.free()
		<-order
		others[1].free()
		others[2].free()
		if slots.free != 4 || len(slots.tenants) != 0 || len(slots.returning) != 0 {
			t.Errorf("after everybody left: %d free, %d tenants, %d coming back", slots.free, len(slots.tenants), len(slots.returning))
		}
	})
}

// A run that was cancelled does not wait for its place, and one that is over
// takes none.
func TestARunThatIsOverTakesNoPlace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slots := newFastSlots(1)
		slots.share = 1
		cancelled, cancel := context.WithCancel(t.Context())
		first := placeFor(t, slots, "a")
		back := first.leave(cancelled)
		second := placeFor(t, slots, "a")
		time.AfterFunc(time.Second, cancel)
		began := time.Now()
		if back(); time.Since(began) != time.Second {
			t.Errorf("the cancelled run went on after %s", time.Since(began))
		}
		first.free()
		back = second.leave(t.Context())
		second.free()
		back()
		if slots.free != 1 || slots.away != 0 || len(slots.tenants) != 0 || len(slots.returning) != 0 {
			t.Errorf("after both ended: %d free, %d tenants, %d coming back", slots.free, len(slots.tenants), len(slots.returning))
		}
	})
}

// Only so many runs may be away from their place: they have begun, and have data
// that nobody counts. One more waits in its place, and so do those behind it.
func TestOnlySoManyRunsLeaveTheirPlace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slots := newFastSlots(1)
		slots.share = 1
		var places []*runPlace
		var backs []func()
		for range slots.maxAway {
			place := placeFor(t, slots, "a")
			places, backs = append(places, place), append(backs, place.leave(t.Context()))
		}
		last := placeFor(t, slots, "a")
		back := last.leave(t.Context())
		if slots.free != 0 {
			t.Fatalf("with %d runs away another left its place", slots.away)
		}
		back()
		last.free()
		backs[0]()
		places[0].free()
		last = placeFor(t, slots, "a")
		last.leave(t.Context())
		if slots.free != 1 {
			t.Error("with a run less away, the next one keeps its place")
		}
		for _, place := range append(places, last) {
			place.free()
		}
		if slots.away != 0 || slots.free != 1 || len(slots.tenants) != 0 {
			t.Errorf("after everybody left: %d away, %d free, %d tenants", slots.away, slots.free, len(slots.tenants))
		}
	})
}

// Large runs that wait for memory and small ones that wait for a place never wait
// for each other in a circle, never are more at once than there are places, and a
// small one does not wait until a large one gets its memory.
func TestRunsLeaveTheirPlaceToWaitForMemory(t *testing.T) {
	const mb = 1 << 20
	for seed := range uint64(150) {
		synctest.Test(t, func(t *testing.T) {
			random := rand.New(rand.NewPCG(seed, 1))
			slots, pool := newFastSlots(4), runmemory.New(100*mb, true)
			var mu sync.Mutex
			working := 0
			work := func(took time.Duration) {
				mu.Lock()
				if working++; working > 4 {
					t.Errorf("seed %d: %d runs at once in 4 places", seed, working)
				}
				mu.Unlock()
				time.Sleep(took)
				mu.Lock()
				working--
				mu.Unlock()
			}
			var all sync.WaitGroup
			began := time.Now()
			for range 12 {
				var asks []int64
				for range 1 + random.IntN(4) {
					asks = append(asks, int64(2+random.IntN(28))*mb)
				}
				took, starts, worker := time.Duration(1+random.IntN(300))*time.Millisecond, time.Duration(random.IntN(1000))*time.Millisecond, random.IntN(3) == 0
				all.Go(func() {
					time.Sleep(starts)
					var place *runPlace
					if worker {
						_ = slots.acquireAny(t.Context(), workersPlace)
						place = slots.placeOfAny(workersPlace)
					} else {
						place = placeFor(t, slots, "a")
					}
					defer place.free()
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
					place := placeFor(t, slots, "small")
					defer place.free()
					work(time.Millisecond)
				})
			}
			all.Wait()
			// Twelve runs of at most four steps of 300 ms, one after the other.
			if took := time.Since(began); took > 16*time.Second {
				t.Errorf("seed %d: they took %s", seed, took)
			}
			if slots.free != 4 || slots.away != 0 || len(slots.returning) != 0 || len(slots.tenants) != 0 || pool.Taken() != 0 {
				t.Errorf("seed %d: after everybody left %d places are free, %d runs come back, and %d MB are taken", seed, slots.free, len(slots.returning), pool.Taken()/mb)
			}
		})
	}
}
