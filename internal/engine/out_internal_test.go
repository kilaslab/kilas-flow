package engine

import (
	"context"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

const kb = 1 << 10

// outSlots is places whose runs may leave them to wait for a service.
func outSlots(places, most int) *fastSlots {
	slots := newFastSlots(places)
	slots.maxOut = most
	return slots
}

// asks has a step of the run wait so long for a service.
func asks(ctx context.Context, took time.Duration) {
	answered := awaiting.Begin(ctx)
	time.Sleep(took)
	answered()
}

// A run that waits for another service leaves its place to any other, once it has waited
// for a moment, and is the next to have one after that.
func TestARunThatWaitsForAServiceLeavesItsPlaceToAnyOther(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slots := outSlots(1, 10)
		slots.share = 1
		first := placeFor(t, slots, "a", "slow")
		ctx := first.during(t.Context())
		second := slots.begins(t, "a", "without a run yet")
		asks(ctx, outAfter-time.Millisecond)
		if synctest.Wait(); len(second) != 0 || slots.out != 0 {
			t.Fatal("it did not keep its place for a quick answer")
		}
		returned := make(chan bool, 1)
		go func() { asks(ctx, time.Second); returned <- true }()
		time.Sleep(outAfter + time.Millisecond)
		if synctest.Wait(); len(second) != 1 || slots.out != 1 || slots.away != 0 {
			t.Fatal("another did not begin on its place")
		}
		third := slots.begins(t, "a", "without a run yet")
		time.Sleep(time.Second)
		if synctest.Wait(); len(returned) != 0 {
			t.Fatal("it went on without a place")
		}
		(<-second).free()
		if synctest.Wait(); len(returned) != 1 || len(third) != 0 {
			t.Fatal("it is not the next to have a place")
		}
		if first.free(); slots.small("slow") {
			t.Error("a run is known that never ended")
		}
		synctest.Wait()
		(<-third).free()
		slots.empty(t, 1)
	})
}

// A number of runs that somebody set is one: whoever waits for a service counts for it.
func TestARunKeepsItsPlaceWhereNoneMayLeave(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slots := newFastSlots(1)
		slots.share = 1
		place := placeFor(t, slots, "a", "slow")
		ctx := place.during(t.Context())
		other := slots.begins(t, "a", "other")
		asks(ctx, time.Hour/2)
		if synctest.Wait(); len(other) != 0 {
			t.Error("another began beside it")
		}
		place.free()
		synctest.Wait()
		(<-other).free()
		slots.empty(t, 1)
	})
}

// One tenant leaves room among the runs that wait for a service, and so does the queue.
func TestNoTenantHasAllRunsThatWaitForServices(t *testing.T) {
	for _, tenant := range []string{"a", workersPlace} {
		synctest.Test(t, func(t *testing.T) {
			slots := outSlots(4, 8)
			var over sync.WaitGroup
			wait := func(tenant string) {
				place := slots.placeOf(tenant, "slow")
				if tenant == workersPlace {
					_ = slots.acquireWorkers(t.Context(), anyRun)
				} else {
					place = placeFor(t, slots, tenant, "slow")
				}
				over.Go(func() {
					defer place.free()
					asks(place.during(t.Context()), time.Minute)
				})
				time.Sleep(outAfter + time.Millisecond)
				synctest.Wait()
			}
			for range 7 {
				wait(tenant)
			}
			if out := slots.outOf(tenant); out != 6 || slots.away != 1 {
				t.Errorf("%d runs of one tenant are out and %d away", out, slots.away)
			}
			wait("b")
			if slots.outOf("b") != 1 {
				t.Error("there is no room for another's")
			}
			over.Wait()
			slots.empty(t, 4)
		})
	}
}

// Each run that waits holds too little to be counted. Together they are: the places of
// those that would hold too much are only for small runs, as if they waited for memory.
func TestRunsThatWaitForServicesHoldALimitedSum(t *testing.T) {
	for _, limit := range []int64{32 * megabytes, 128 * megabytes} {
		synctest.Test(t, func(t *testing.T) {
			random := rand.New(rand.NewPCG(uint64(limit), 1))
			slots, pool := outSlots(10, 500), runmemory.New(limit, true)
			slots.share = 10
			var over sync.WaitGroup
			var begun, held atomic.Int64
			ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
			defer stop()
			for range 300 {
				bytes := int64(300+random.IntN(600)) * kb
				over.Go(func() {
					if slots.acquire(ctx, "a", "body", 0, time.Hour) != nil {
						return
					}
					place := slots.placeOf("a", "body")
					defer place.free()
					account := pool.Account()
					defer account.Close()
					account.Hold(bytes)
					begun.Add(1)
					held.Add(bytes)
					asks(place.during(runmemory.With(t.Context(), account)), time.Minute)
				})
				synctest.Wait()
			}
			time.Sleep(5 * time.Second)
			synctest.Wait()
			// Those with a place hold less than a megabyte each, and are counted by that.
			if most := limit/4/2 + 11*megabytes; held.Load() > most || begun.Load() < 10 {
				t.Errorf("%d runs hold %d MB, of %d MB there are", begun.Load(), held.Load()/megabytes, limit/megabytes)
			}
			slots.mu.Lock()
			if slots.out == 0 || slots.away > 10 {
				t.Errorf("%d runs are out, and %d away", slots.out, slots.away)
			}
			slots.mu.Unlock()
			over.Wait()
			slots.empty(t, 10)
			if back, _, ok := pool.Account().Aside(limit / 5); !ok {
				t.Error("what they took is still counted")
			} else {
				back()
			}
		})
	}
}

const megabytes = 1 << 20

// Those that have places may all wait for what a run without one holds, such as a lock.
// It goes on after a while, and with it the others.
func TestARunGoesOnThatAllOthersWaitFor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slots := outSlots(2, 10)
		slots.share = 2
		lock := make(chan bool, 1) // Time goes on in the test while one waits for this.
		var over sync.WaitGroup
		began := time.Now()
		for range 12 {
			over.Go(func() {
				place := placeFor(t, slots, "a", "locked")
				defer place.free()
				lock <- true
				defer func() { <-lock }()
				asks(place.during(t.Context()), time.Second)
			})
		}
		over.Wait()
		if took := time.Since(began); took < 12*time.Second || took > 12*(time.Second+2*stuckAfter) {
			t.Errorf("they took %s", took)
		}
		slots.empty(t, 2)
	})
}

// randomRuns has runs work, wait for memory and wait for services, in so many steps
// beside each other, some of them cancelled. In the end nothing is held.
func randomRuns(t *testing.T, seed uint64, runs, beside int, unit time.Duration) {
	random := rand.New(rand.NewPCG(seed, 2))
	places := 1 + random.IntN(4)
	slots, pool := outSlots(places, 1+random.IntN(20)), runmemory.New(100*megabytes, true)
	slots.share, slots.maxWaiting = places, 1000
	var working atomic.Int64
	var over sync.WaitGroup
	for run := range runs {
		over.Go(func() {
			random := rand.New(rand.NewPCG(seed, uint64(run)))
			time.Sleep(time.Duration(random.IntN(2000)) * unit)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if random.IntN(5) == 0 {
				time.AfterFunc(time.Duration(random.IntN(3000))*unit, cancel)
			}
			var place *runPlace
			if random.IntN(3) == 0 {
				_ = slots.acquireWorkers(t.Context(), anyRun)
				place = slots.placeOf(workersPlace, "")
			} else {
				place = placeFor(t, slots, string(rune('a'+run%3)), string(rune('p'+run%5)))
			}
			defer place.free()
			account := pool.Account()
			defer account.Close()
			ctx = place.during(runmemory.With(ctx, account))
			var together sync.WaitGroup
			for step := range beside {
				random := rand.New(rand.NewPCG(seed, uint64(1000+run*10+step)))
				together.Go(func() {
					for range 6 {
						switch random.IntN(4) {
						case 0:
							_ = account.Take(ctx, runmemory.Ask{Data: int64(random.IntN(20 * megabytes))})
						case 1:
							answered := awaiting.Begin(ctx)
							select {
							case <-time.After(time.Duration(random.IntN(1500)) * unit):
							case <-ctx.Done():
							}
							answered()
						default:
							// The steps of an agent work on while one of them waits.
							if now := working.Add(1); beside == 1 && ctx.Err() == nil && now > int64(places) {
								t.Errorf("seed %d: %d runs work in %d places", seed, now, places)
							}
							time.Sleep(time.Duration(random.IntN(100)) * unit)
							working.Add(-1)
						}
						if ctx.Err() != nil {
							return
						}
					}
				})
			}
			together.Wait()
			place.ran(account.Large())
		})
	}
	over.Wait()
	slots.empty(t, places)
	back, _, ok := pool.Account().Aside(20 * megabytes)
	if !ok || pool.Taken() != 0 {
		t.Fatalf("seed %d: something is still held", seed)
	}
	back()
}

func TestRunsThatWaitAtRandom(t *testing.T) {
	for seed := range uint64(300) {
		synctest.Test(t, func(t *testing.T) { randomRuns(t, seed, 40, 1, time.Millisecond) })
	}
	// Steps of a run wait for each other's place in a way that stops the clock of synctest.
	for seed := range uint64(8) {
		t.Run("beside", func(t *testing.T) {
			t.Parallel()
			randomRuns(t, seed, 16, 2+int(seed%3), time.Millisecond/4)
		})
	}
}
