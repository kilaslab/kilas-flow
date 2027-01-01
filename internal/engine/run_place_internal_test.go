package engine

import (
	"context"
	"errors"
	"math"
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
	if slots.free != places || slots.away != 0 || slots.out != 0 || len(slots.returning) != 0 || len(slots.tenants) != 0 {
		t.Errorf("after everybody left: %d places are free, %d and %d runs are away, %d come back, and there are %d tenants", slots.free, slots.away, slots.out, len(slots.returning), len(slots.tenants))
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

// A request of a workflow with small runs goes before the others of its tenant, however
// many came before it, and not before those of another one.
func TestASmallRequestIsNextInItsLine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slots := newFastSlots(2)
		slots.share = 2
		slots.know(t, "small", "large")
		large := placeFor(t, slots, "a", "large")
		large.ran(true)
		running := placeFor(t, slots, "b", "other")
		before, unknown := slots.begins(t, "a", "large"), slots.begins(t, "a", "without a run yet")
		another := slots.begins(t, "b", "large")
		first, second := slots.begins(t, "a", "small"), slots.begins(t, "a", "small")
		// Nobody is away, so each of them could begin.
		large.free()
		synctest.Wait()
		if len(first) != 1 || len(before)+len(unknown)+len(second)+len(another) != 0 {
			t.Fatal("the first small request is not the next one of its tenant")
		}
		(<-first).free()
		synctest.Wait()
		if len(another) != 1 || len(second) != 0 {
			t.Fatal("it was the other tenant's turn")
		}
		(<-another).free()
		synctest.Wait()
		if len(second) != 1 || len(before)+len(unknown) != 0 {
			t.Fatal("the second small request is not the next one of its tenant")
		}
		(<-second).free()
		synctest.Wait()
		if len(before) != 1 || len(unknown) != 0 {
			t.Fatal("the others do not begin in the order in which they came")
		}
		(<-before).free()
		(<-unknown).free()
		running.free()
		slots.empty(t, 2)
	})
}

// A full line has room for a request of a workflow with small runs as long as another
// one is in it, whose run is queued instead: the newest of those.
func TestASmallRequestGetsIntoAFullLine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slots := newFastSlots(1)
		slots.share, slots.maxWaiting = 1, 2
		slots.know(t, "small")
		held := placeFor(t, slots, "a", "small")
		asks := func(tenant, workflow string) chan error {
			answer := make(chan error, 1)
			go func() { answer <- slots.acquire(t.Context(), tenant, workflow, 0, time.Hour) }()
			synctest.Wait()
			return answer
		}
		older, newer := asks("a", "large"), asks("a", "large")
		if refused := asks("a", "large"); len(refused) != 1 || !errors.Is(<-refused, ErrFastBusy) {
			t.Fatal("a large request got into a full line")
		}
		first := asks("a", "small")
		if len(newer) != 1 || !errors.Is(<-newer, ErrFastBusy) || len(older)+len(first) != 0 {
			t.Fatal("the small request does not wait in the place of the newest large one")
		}
		second := asks("a", "small")
		if len(older) != 1 || !errors.Is(<-older, ErrFastBusy) || len(first)+len(second) != 0 {
			t.Fatal("the second does not wait in the place of the older one")
		}
		if refused := asks("a", "small"); len(refused) != 1 || !errors.Is(<-refused, ErrFastBusy) {
			t.Fatal("with only small requests in the line it is full for one more")
		}
		held.free()
		for _, request := range []chan error{first, second} {
			synctest.Wait()
			if len(request) != 1 || <-request != nil {
				t.Fatal("a small request got no place")
			}
			slots.release("a")
		}
		slots.empty(t, 1)

		// The only one of its tenant in the line is refused, and the tenant keeps its turn.
		held = placeFor(t, slots, "b", "small")
		slots.maxWaiting = 1
		older = asks("a", "large")
		first = asks("a", "small")
		if len(older) != 1 || len(first) != 0 || len(slots.turns) != 1 {
			t.Fatalf("the small request does not wait in the place of the large one: %d tenants are in line", len(slots.turns))
		}
		held.free()
		if err := <-first; err != nil {
			t.Fatal(err)
		}
		slots.release("a")
		slots.empty(t, 1)

		// Of another tenant with a longer line it is a large one too that goes.
		slots.maxWaiting = 3
		held = placeFor(t, slots, "b", "small")
		older, first, second = asks("a", "large"), asks("a", "small"), asks("a", "small")
		other := asks("b", "large")
		if len(older) != 1 || len(first)+len(second)+len(other) != 0 {
			t.Fatal("a small request was refused while a large one was in the line")
		}
		held.free()
		for _, request := range []chan error{first, other, second} {
			synctest.Wait()
			if len(request) != 1 || <-request != nil {
				t.Fatal("they do not begin in turns")
			}
			tenant := "a"
			if request == other {
				tenant = "b"
			}
			slots.release(tenant)
		}
		slots.empty(t, 1)
	})
}

// A request that waits for nothing, since its caller has the answer already, takes a
// place that is free and no other request's in the line.
func TestARequestThatDoesNotWaitLeavesTheLineAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slots := newFastSlots(1)
		slots.share, slots.maxWaiting = 1, 1
		slots.know(t, "small")
		if err := slots.acquire(t.Context(), "a", "small", 0, 0); err != nil {
			t.Fatalf("a place is free: %v", err)
		}
		large := slots.begins(t, "a", "large")
		for _, tenant := range []string{"a", "b"} {
			if err := slots.acquire(t.Context(), tenant, "small", 0, 0); !errors.Is(err, ErrFastBusy) {
				t.Errorf("the request of %q ends with %v", tenant, err)
			}
		}
		if slots.waiting != 1 {
			t.Errorf("%d requests wait, want the large one", slots.waiting)
		}
		slots.release("a")
		(<-large).free()
		slots.empty(t, 1)
	})
}

// However many small requests come, the workers have their turn, and with them the
// large runs in the queue.
func TestSmallRequestsLeaveTheWorkersTheirTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slots := newFastSlots(1)
		slots.share = 1
		slots.know(t, "small")
		held := placeFor(t, slots, "a", "small")
		// Two small requests wait all the time, and one worker.
		begun := make(chan string)
		begin := func(tenant, workflow string, most int) {
			go func() {
				if slots.take(t.Context(), tenant, workflow, most, forever) == nil {
					begun <- tenant
				}
			}()
			synctest.Wait()
		}
		begin("a", "small", 1)
		begin("a", "small", 1)
		begin(workersPlace, "", math.MaxInt)
		held.free()
		turns := map[string]int{}
		for range 20 {
			tenant := <-begun
			turns[tenant]++
			if tenant == "a" {
				begin("a", "small", 1)
			} else {
				begin(workersPlace, "", math.MaxInt)
			}
			slots.release(tenant)
		}
		if turns[workersPlace] != 10 {
			t.Errorf("workers began %d of 20 runs, want every other one", turns[workersPlace])
		}
		for range 3 {
			slots.release(<-begun)
		}
		slots.empty(t, 1)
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
		if places[0].is != placed {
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

// Requests, workers and runs that leave and come back, at random. After every step each
// place is counted once, everybody who waits is in the line once, and nobody waits who
// may begin.
func TestPlacesAtRandom(t *testing.T) {
	for seed := range uint64(300) {
		synctest.Test(t, func(t *testing.T) {
			random := rand.New(rand.NewPCG(seed, 0))
			places := 1 + random.IntN(6)
			slots := newFastSlots(places)
			beside := 0
			if slots.maxOut = random.IntN(3); places > fewPlaces && slots.maxOut > 0 {
				beside = 1
			}
			slots.maxWaiting = 1 + random.IntN(places*8)
			if random.IntN(2) == 0 {
				slots.share = places
			}
			type run struct {
				place *runPlace
				back  func()
			}
			var runs []*run
			begun := make(chan *run, 1000)
			check := func(after string) {
				t.Helper()
				synctest.Wait()
				for len(begun) > 0 {
					runs = append(runs, <-begun)
				}
				slots.mu.Lock()
				defer slots.mu.Unlock()
				running, away, waiting, inLine := 0, 0, 0, 0
				for _, tenant := range slots.tenants {
					running, away = running+tenant.running, away+tenant.away
					if len(tenant.queue) > 0 {
						inLine++
					}
					if !tenant.patient {
						waiting += len(tenant.queue)
					}
				}
				if slots.free < -beside || slots.free+running != places || away != slots.away || waiting != slots.waiting || waiting > slots.maxWaiting || inLine != len(slots.turns) {
					t.Fatalf("seed %d, %s: %d places are free and %d taken of %d, %d and %d runs are away, %d and %d of at most %d requests wait, of %d and %d tenants",
						seed, after, slots.free, running, places, slots.away, away, slots.waiting, waiting, slots.maxWaiting, len(slots.turns), inLine)
				}
				for _, tenant := range slots.turns {
					for _, waiter := range tenant.queue {
						if slots.mayBegin(tenant, waiter.workflow) {
							t.Fatalf("seed %d, %s: %q of %q waits and may begin", seed, after, waiter.workflow, tenant.id)
						}
					}
				}
				claimed := 0
				for _, runs := range slots.claimed {
					claimed += runs
				}
				if state := slots.tenants[workersPlace]; state != nil && claimed != state.running || state == nil && claimed > 0 {
					t.Fatalf("seed %d, %s: %d runs of workers are known of %+v", seed, after, claimed, state)
				}
				if slots.free < 0 && slots.beside == "" || slots.beside != "" && slots.atWork(slots.beside) == 0 {
					t.Fatalf("seed %d, %s: %q stands beside the others, and %d places are free", seed, after, slots.beside, slots.free)
				}
				for _, waiter := range slots.returning {
					if slots.left() > 0 && waiter.tenant.mayRun() {
						t.Fatalf("seed %d, %s: a run waits to come back with %d places left", seed, after, slots.left())
					}
					owner := waiter.owner
					if owner == "" {
						owner = waiter.tenant.id
					}
					if slots.longTaken() && waiter.tenant.mayRun() && slots.atWork(owner) == 0 {
						t.Fatalf("seed %d, %s: a run of %q waits to come back and may", seed, after, owner)
					}
				}
			}
			take := func(index int) *run {
				taken := runs[index]
				runs = append(runs[:index], runs[index+1:]...)
				return taken
			}
			workflow := func() string { return string(rune('p' + random.IntN(6))) }
			waits, stop := context.WithTimeout(t.Context(), time.Hour)
			defer stop()
			for range 150 {
				switch step := random.IntN(10); {
				case step < 4:
					tenant, workflow := string(rune('a'+random.IntN(3))), workflow()
					wait := time.Duration(1+random.IntN(60)) * time.Second
					go func() {
						if slots.acquire(waits, tenant, workflow, 0, wait) == nil {
							begun <- &run{place: slots.placeOf(tenant, workflow)}
						}
					}()
					check("a request")
				case step < 5:
					kind, workflow := []string{anyRun, smallRuns, roomyRun, othersRun}[random.IntN(4)], workflow()
					owner := string(rune('a' + random.IntN(5)))
					go func() {
						if slots.acquireWorkers(waits, kind) == nil {
							place := slots.workerPlace(kind)
							place.claimed(owner, workflow)
							begun <- &run{place: place}
						}
					}()
					check("a worker")
				case step < 6:
					time.Sleep(time.Duration(random.IntN(10)) * time.Second)
					check("a while")
				case len(runs) == 0:
				case step < 8:
					index := random.IntN(len(runs))
					if runs[index].back == nil {
						runs[index].back = runs[index].place.leave(t.Context())
						check("one leaves")
						continue
					}
					returns := take(index)
					back := returns.back
					returns.back = nil
					go func() { back(); begun <- returns }()
					check("one comes back")
				default:
					ends := take(random.IntN(len(runs)))
					ends.place.ran(random.IntN(3) == 0)
					ends.place.free()
					check("one ends")
				}
			}
			time.Sleep(time.Hour)
			check("nobody waits any longer")
			for len(runs) > 0 {
				take(0).place.free()
				check("another ends")
			}
			slots.empty(t, places)
		})
	}
}
