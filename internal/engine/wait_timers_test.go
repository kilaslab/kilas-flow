package engine_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// settlements counts what a service asks its store about waits that are over.
type settlements struct {
	*repository.GORMExecutionStore
	lists, asked, settled atomic.Int64
	now, most             atomic.Int64
	// slow holds up each settlement, and refused fails the first ones.
	slow    time.Duration
	refused int64
}

func (store *settlements) ListExpiredWaits(ctx context.Context, now time.Time, after repository.Wait, limit int) ([]repository.Wait, error) {
	store.lists.Add(1)
	return store.GORMExecutionStore.ListExpiredWaits(ctx, now, after, limit)
}

func (store *settlements) SettleExpiredWait(ctx context.Context, id uint, resolution repository.ExpiredResolution, now time.Time) (repository.Wait, execution.Record, error) {
	if store.asked.Add(1) <= store.refused {
		return repository.Wait{}, execution.Record{}, errors.New("this row cannot be read")
	}
	beside := store.now.Add(1)
	defer store.now.Add(-1)
	for most := store.most.Load(); beside > most && !store.most.CompareAndSwap(most, beside); most = store.most.Load() {
	}
	time.Sleep(store.slow)
	wait, record, err := store.GORMExecutionStore.SettleExpiredWait(ctx, id, resolution, now)
	if err == nil {
		store.settled.Add(1)
	}
	return wait, record, err
}

// timers keeps the wake-ups that a service arms until the test fires them.
type timers struct {
	mu    sync.Mutex
	fires []func()
}

func (kept *timers) arm(_ time.Duration, fire func()) *time.Timer {
	kept.mu.Lock()
	defer kept.mu.Unlock()
	kept.fires = append(kept.fires, fire)
	return &time.Timer{}
}

// fire has all of them end at the same time.
func (kept *timers) fire() (fired int) {
	kept.mu.Lock()
	fires := kept.fires
	kept.fires = nil
	kept.mu.Unlock()
	var all sync.WaitGroup
	for _, fire := range fires {
		all.Go(fire)
	}
	all.Wait()
	return len(fires)
}

// waitingRuns is a server on which runs wait, and their waits are over.
func waitingRuns(t *testing.T, count int) (setup *limited, store *settlements, kept *timers, runs []string) {
	t.Helper()
	setup = newLimited(t, 64*megabyte)
	store = &settlements{GORMExecutionStore: setup.executions}
	setup.over = store
	kept = &timers{}
	setup.serve(t, setup.pool, "first").SetTimerForTest(kept.arm)
	id := setup.save(t, chainOf("Waits", "before test.send", "hold test.hold", "end test.little"))
	for range count {
		runs = append(runs, setup.queue(t, id))
		if worked, err := setup.service.RunOnce(t.Context()); err != nil || !worked {
			t.Fatalf("RunOnce() = %v, %v", worked, err)
		}
	}
	time.Sleep(60 * time.Millisecond)
	return setup, store, kept, runs
}

// goOn runs what was settled, and checks that each run went on once.
func goOn(t *testing.T, setup *limited, runs []string) {
	t.Helper()
	for {
		worked, err := setup.service.RunOnce(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !worked {
			break
		}
	}
	want := succeeded("manual", "before", "hold", "end")
	for _, run := range runs {
		if record := setup.read(t, run); record.Status != execution.StatusSucceeded || !slices.Equal(steps(record), want) {
			t.Fatalf("the run is %s with %v, want %v", record.Status, steps(record), want)
		}
	}
	if sent := setup.sent.Load(); sent != int64(len(runs)) {
		t.Errorf("%d runs sent %d times", len(runs), sent)
	}
}

// Each timer used to go through all the waits that were over, so the work grew with the
// square of their number.
func TestWaitsThatEndTogetherAreEachSettledOnce(t *testing.T) {
	const count = 30
	setup, store, kept, runs := waitingRuns(t, count)
	store.slow = 5 * time.Millisecond
	if fired := kept.fire(); fired != count {
		t.Fatalf("%d timers for %d waits", fired, count)
	}
	if lists, asked, settled := store.lists.Load(), store.asked.Load(), store.settled.Load(); lists != 0 || asked != count || settled != count {
		t.Errorf("%d waits took %d lists and %d settlements, of which %d did something", count, lists, asked, settled)
	}
	if most := store.most.Load(); most > 4 {
		t.Errorf("%d were settled side by side, want at most 4", most)
	}
	goOn(t, setup, runs)
}

// The timers of a server that stopped are gone, and its waits are left to the next
// sweep of any other: all of them, however many there are.
func TestASweepSettlesEveryWaitThatIsOver(t *testing.T) {
	const count = 130
	setup, store, _, runs := waitingRuns(t, count)
	setup.serve(t, setup.pool, "second")
	if settled, err := setup.service.SweepWaits(t.Context()); err != nil || settled != count {
		t.Errorf("SweepWaits() = %d, %v, want all %d", settled, err, count)
	}
	if asked := store.asked.Load(); asked != count {
		t.Errorf("%d waits took %d settlements", count, asked)
	}
	if settled, err := setup.service.SweepWaits(t.Context()); err != nil || settled != 0 {
		t.Errorf("the next SweepWaits() = %d, %v, want nothing left", settled, err)
	}
	goOn(t, setup, runs)
}

// More waits that cannot be settled than are listed at once hold up none after them.
func TestASweepGoesPastWaitsItCannotSettle(t *testing.T) {
	const count, refused = 110, 105
	setup, store, _, _ := waitingRuns(t, count)
	store.refused = refused
	settled, err := setup.service.SweepWaits(t.Context())
	if err == nil || settled != count-refused {
		t.Errorf("SweepWaits() = %d, %v, want the %d others and an error", settled, err, count-refused)
	}
	if lines := strings.Split(fmt.Sprint(err), "\n"); len(lines) != 4 || lines[3] != "and 102 more waits" {
		t.Errorf("the error has %d lines: %v, want three waits and how many more there are", len(lines), err)
	}
	if asked := store.asked.Load(); asked != count {
		t.Errorf("%d waits took %d tries", count, asked)
	}
}

// The timers of one server and the sweeps of others meet at the same waits.
func TestNoWaitIsSettledTwiceByTwoServers(t *testing.T) {
	const count = 40
	setup, store, kept, runs := waitingRuns(t, count)
	var all sync.WaitGroup
	for _, name := range []string{"second", "third"} {
		other := setup.serve(t, setup.pool, name)
		all.Go(func() {
			for range 3 {
				if _, err := other.SweepWaits(t.Context()); err != nil {
					t.Errorf("SweepWaits() of the %s server: %v", name, err)
				}
			}
		})
	}
	all.Go(func() { kept.fire() })
	all.Wait()
	if settled := store.settled.Load(); settled != count {
		t.Errorf("%d waits were settled %d times", count, settled)
	}
	goOn(t, setup, runs)
}

// With the clock set back, a timer goes off before its wait is over.
func TestATimerThatIsEarlyIsArmedAgain(t *testing.T) {
	setup, store, kept, runs := waitingRuns(t, 1)
	setup.service.SetClockForTest(func() time.Time { return time.Now().Add(-time.Minute) })
	if fired := kept.fire(); fired != 1 || store.asked.Load() != 0 {
		t.Fatalf("%d timers settled %d waits that are not over", fired, store.asked.Load())
	}
	setup.service.SetClockForTest(time.Now)
	if fired := kept.fire(); fired != 1 || store.settled.Load() != 1 {
		t.Fatalf("%d timers settled %d waits, want one that was armed again", fired, store.settled.Load())
	}
	goOn(t, setup, runs)
}

// A wait that ended while the server was down does not wait for the next minute.
func TestAWaitThatEndedDuringARestartGoesOnAtOnce(t *testing.T) {
	setup, _, _, runs := waitingRuns(t, 3)
	setup.serve(t, setup.pool, "after-the-restart")
	setup.works(t, 2)
	for _, run := range runs {
		setup.ends(t, run, 20*time.Second)
	}
	if sent := setup.sent.Load(); sent != int64(len(runs)) {
		t.Errorf("%d runs sent %d times", len(runs), sent)
	}
}
