package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

func TestFastSlotsNeverHandOutMoreThanThereAre(t *testing.T) {
	t.Parallel()
	slots := newFastSlots(4)
	var inside, refused atomic.Int64
	perTenant := map[string]*atomic.Int64{"a": {}, "b": {}, "c": {}}
	limits := map[string]int{"a": 0, "b": 1, "c": 2}
	var group sync.WaitGroup
	for index := range 60 {
		tenant := []string{"a", "b", "c"}[index%3]
		group.Go(func() {
			for turn := range 30 {
				ctx, cancel := context.WithCancel(context.Background())
				if turn%7 == 0 {
					// Some give up at about the moment they are let in.
					go cancel()
				}
				err := slots.acquire(ctx, tenant, "", limits[tenant], time.Duration(turn%5)*time.Millisecond)
				if err != nil {
					refused.Add(1)
					cancel()
					continue
				}
				if now := inside.Add(1); now > 4 {
					t.Errorf("%d runs at once in 4 places", now)
				}
				if now := perTenant[tenant].Add(1); limits[tenant] > 0 && now > int64(limits[tenant]) {
					t.Errorf("tenant %s has %d runs at once, its limit is %d", tenant, now, limits[tenant])
				}
				time.Sleep(50 * time.Microsecond)
				perTenant[tenant].Add(-1)
				inside.Add(-1)
				slots.release(tenant)
				cancel()
			}
		})
	}
	group.Wait()
	if slots.free != 4 || slots.waiting != 0 || len(slots.tenants) != 0 || len(slots.turns) != 0 {
		t.Errorf("after everybody left: %d free, %d waiting, %d tenants, %d turns, %d refused", slots.free, slots.waiting, len(slots.tenants), len(slots.turns), refused.Load())
	}
}

// waitForLine waits until count requests are in line.
func waitForLine(t *testing.T, slots *fastSlots, count int) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		slots.mu.Lock()
		waiting := slots.waiting
		slots.mu.Unlock()
		if waiting == count {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d in line, want %d", waiting, count)
		}
	}
}

// One tenant's flood costs another tenant one turn and no more.
func TestFastSlotsTakeTurnsBetweenTenants(t *testing.T) {
	t.Parallel()
	slots := newFastSlots(1)
	if err := slots.acquire(context.Background(), "flood", "", 0, time.Second); err != nil {
		t.Fatal(err)
	}
	served := make(chan string, 16)
	wait := func(tenant string) {
		go func() {
			if slots.acquire(context.Background(), tenant, "", 0, 10*time.Second) == nil {
				served <- tenant
			}
		}()
	}
	for index := range 5 {
		wait("flood")
		waitForLine(t, slots, index+1)
	}
	wait("quiet")
	waitForLine(t, slots, 6)
	var order []string
	previous := "flood"
	for range 6 {
		slots.release(previous)
		previous = <-served
		order = append(order, previous)
	}
	if at := slices.Index(order, "quiet"); at > 1 {
		t.Errorf("served %v, want the quiet tenant's one request among the first two", order)
	}
}

// A tenant at its own limit does not hold a free place back from the others,
// and a line that is too long is refused at once.
func TestFastSlotsPassOverATenantAtItsLimitAndRefuseALongLine(t *testing.T) {
	t.Parallel()
	slots := newFastSlots(2)
	if err := slots.acquire(context.Background(), "small", "", 1, time.Second); err != nil {
		t.Fatal(err)
	}
	if err := slots.acquire(context.Background(), "small", "", 1, time.Millisecond); !errors.Is(err, ErrFastBusy) {
		t.Errorf("a second run of a tenant limited to one got %v", err)
	}
	if err := slots.acquire(context.Background(), "other", "", 0, 0); err != nil {
		t.Errorf("the free place was kept from another tenant: %v", err)
	}
	slots.maxWaiting = 1
	ended, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = slots.acquire(ended, "other", "", 0, time.Minute) }()
	waitForLine(t, slots, 1)
	began := time.Now()
	if err := slots.acquire(context.Background(), "third", "", 0, 5*time.Second); !errors.Is(err, ErrFastBusy) || time.Since(began) > time.Second {
		t.Errorf("a full line answered %v after %s, want a refusal at once", err, time.Since(began))
	}
}

// A flood that fills the line gives up its own requests for other tenants',
// and a tenant whose runs never end leaves places for them.
func TestAFloodCostsTheOtherTenantsNothing(t *testing.T) {
	t.Parallel()
	slots := newFastSlots(8)
	ended, stop := context.WithCancel(context.Background())
	var flood sync.WaitGroup
	for range 200 {
		flood.Go(func() {
			for ended.Err() == nil {
				if slots.acquire(ended, "flood", "", 0, time.Second) != nil {
					time.Sleep(100 * time.Microsecond)
					continue
				}
				time.Sleep(5 * time.Millisecond)
				slots.release("flood")
			}
		})
	}
	waitForLine(t, slots, slots.maxWaiting)
	for range 100 {
		if err := slots.acquire(context.Background(), "quiet", "", 0, time.Second); err != nil {
			t.Fatalf("beside a flood another tenant got %v", err)
		}
		slots.release("quiet")
	}
	stop()
	flood.Wait()
	if slots.free != 8 || slots.waiting != 0 || len(slots.tenants) != 0 {
		t.Errorf("after the flood: %d free, %d waiting, %d tenants", slots.free, slots.waiting, len(slots.tenants))
	}

	for range 6 {
		if err := slots.acquire(context.Background(), "slow", "", 100, 0); err != nil {
			t.Fatal(err)
		}
	}
	if err := slots.acquire(context.Background(), "slow", "", 100, time.Millisecond); !errors.Is(err, ErrFastBusy) {
		t.Errorf("one tenant took more than three quarters of the places: %v", err)
	}
	if err := slots.acquire(context.Background(), "quiet", "", 0, 0); err != nil {
		t.Errorf("a tenant of slow runs left no place: %v", err)
	}
}

// ledger is a store of finished runs a test can break.
type ledger struct {
	mu       sync.Mutex
	stored   []string
	batches  []int
	away     bool
	full     bool
	room     int // the most runs one write has room for; 0 is no limit
	refuses  map[string]bool
	stumbles int
	hold     chan struct{}
}

func (ledger *ledger) RecordFinished(ctx context.Context, runs []repository.FinishedRun) error {
	ledger.mu.Lock()
	hold := ledger.hold
	ledger.mu.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	ledger.mu.Lock()
	defer ledger.mu.Unlock()
	if ledger.away {
		return errors.New("connection refused")
	}
	if ledger.full || (ledger.room > 0 && len(runs) > ledger.room) {
		return &pgconn.PgError{Code: "53100", Message: "could not extend file"}
	}
	if ledger.stumbles > 0 {
		ledger.stumbles--
		return errors.New("deadlock detected")
	}
	for _, run := range runs {
		if ledger.refuses[run.Record.ID] {
			return errors.New("violates foreign key constraint")
		}
	}
	for _, run := range runs {
		ledger.stored = append(ledger.stored, run.Record.ID)
	}
	ledger.batches = append(ledger.batches, len(runs))
	return nil
}

func (ledger *ledger) healthy(context.Context) bool {
	ledger.mu.Lock()
	defer ledger.mu.Unlock()
	return !ledger.away
}

func (ledger *ledger) set(change func(*lockedLedger)) {
	ledger.mu.Lock()
	defer ledger.mu.Unlock()
	change((*lockedLedger)(ledger))
}

// lockedLedger is a ledger whose lock is held.
type lockedLedger ledger

func (ledger *ledger) count() int {
	ledger.mu.Lock()
	defer ledger.mu.Unlock()
	return len(ledger.stored)
}

func finishedRun(id string) repository.FinishedRun {
	return repository.FinishedRun{Keep: true, Record: execution.Record{ID: id}}
}

func recorderOn(store *ledger) *fastRecorder {
	return newFastRecorder(store, store.healthy, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
}

func closeRecorder(t *testing.T, recorder *fastRecorder, within time.Duration) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), within)
	defer cancel()
	return recorder.close(ctx)
}

func TestTheRecorderWritesEverythingOnceAndInBatches(t *testing.T) {
	t.Parallel()
	store := &ledger{}
	recorder := recorderOn(store)
	var group sync.WaitGroup
	for writer := range 20 {
		group.Go(func() {
			for run := range 100 {
				recorder.add(context.Background(), finishedRun(fmt.Sprintf("%d-%d", writer, run)), false)
			}
		})
	}
	group.Wait()
	if lost := closeRecorder(t, recorder, 10*time.Second); lost != 0 {
		t.Errorf("%d runs were not written", lost)
	}
	slices.Sort(store.stored)
	if len(store.stored) != 2000 || len(slices.Compact(store.stored)) != 2000 {
		t.Errorf("%d runs were stored, want 2000 different ones", len(store.stored))
	}
	if largest := slices.Max(store.batches); largest > fastBatchRuns || len(store.batches) > 500 {
		t.Errorf("%d writes of up to %d runs", len(store.batches), largest)
	}
}

// Large runs go out a few at a time, in order and without waiting for the next
// turn, because what is written is held several times while it is sent.
func TestTheRecorderBoundsAWriteByItsSize(t *testing.T) {
	t.Parallel()
	hold := make(chan struct{})
	store := &ledger{hold: hold}
	recorder := recorderOn(store)
	large := func(id string, bytes int) repository.FinishedRun {
		run := finishedRun(id)
		run.Record.Input = make([]byte, bytes)
		return run
	}
	var want []string
	add := func(id string, bytes int) {
		want = append(want, id)
		recorder.add(context.Background(), large(id, bytes), false)
	}
	for index := range 12 {
		add(fmt.Sprintf("half %d", index), fastBatchBytes/2-2048)
	}
	add("small", 10)
	add("larger than any write", fastBatchBytes*2)
	add("last", 10)
	close(hold)
	recorder.catchUp(t.Context())
	if !slices.Equal(store.stored, want) {
		t.Errorf("stored %v, want %v", store.stored, want)
	}
	// The first write may have begun with the first run alone.
	if largest := slices.Max(store.batches); largest > 3 || len(store.batches) < 7 {
		t.Errorf("written as %v runs, want two large ones at a time", store.batches)
	}
	if lost := closeRecorder(t, recorder, time.Second); lost != 0 || recorder.bytes != 0 {
		t.Errorf("%d runs and %d bytes were left", lost, recorder.bytes)
	}
}

// A run that asks to be stored now is stored when add returns.
func TestTheRecorderWritesARunSomebodyWaitsFor(t *testing.T) {
	t.Parallel()
	store := &ledger{}
	recorder := recorderOn(store)
	defer closeRecorder(t, recorder, time.Second)
	recorder.add(context.Background(), finishedRun("before"), false)
	recorder.add(context.Background(), finishedRun("now"), true)
	if store.count() != 2 {
		t.Errorf("%d runs stored, want both", store.count())
	}
}

// A run the database refuses is given up on alone. A refusal that was only a
// deadlock is tried again.
func TestTheRecorderPassesOverARunThatCannotBeStored(t *testing.T) {
	t.Parallel()
	store := &ledger{refuses: map[string]bool{"r17": true, "r40": true}}
	recorder := recorderOn(store)
	for index := range 50 {
		recorder.add(context.Background(), finishedRun(fmt.Sprintf("r%d", index)), false)
	}
	recorder.add(context.Background(), finishedRun("last"), true)
	if store.count() != 49 {
		t.Errorf("%d runs stored, want the 49 that can be", store.count())
	}
	store.set(func(store *lockedLedger) { store.stumbles = 1 })
	recorder.add(context.Background(), finishedRun("deadlocked"), true)
	if store.count() != 50 {
		t.Error("a run was given up on after one refusal")
	}
	if lost := closeRecorder(t, recorder, time.Second); lost != 0 {
		t.Errorf("%d runs left", lost)
	}
}

// While the database is away nothing is dropped: the backlog fills, a run past
// it waits, and everything is written once the database is back.
func TestTheRecorderKeepsRunsWhileTheDatabaseIsAway(t *testing.T) {
	t.Parallel()
	store := &ledger{away: true}
	recorder := recorderOn(store)
	heavy := finishedRun("heavy")
	heavy.Record.Output = []byte(strings.Repeat("x", fastBacklogBytes-10_000))
	recorder.add(context.Background(), heavy, false)
	waited := make(chan struct{})
	go func() {
		defer close(waited)
		light := finishedRun("light")
		light.Record.Output = []byte(strings.Repeat("y", 20_000))
		recorder.add(context.Background(), light, false)
	}()
	select {
	case <-waited:
		t.Fatal("a run was taken into a full backlog")
	case <-time.After(300 * time.Millisecond):
	}
	store.set(func(store *lockedLedger) { store.away = false })
	select {
	case <-waited:
	case <-time.After(10 * time.Second):
		t.Fatal("the backlog did not empty once the database was back")
	}
	if lost := closeRecorder(t, recorder, 5*time.Second); lost != 0 || store.count() != 2 {
		t.Errorf("lost %d, stored %d, want both stored", lost, store.count())
	}
}

// A full disk still answers reads, so it looks healthy. Its runs wait for room
// as those of an absent database do; each used to be tried twice and dropped.
func TestTheRecorderKeepsRunsWhileTheDiskIsFull(t *testing.T) {
	t.Parallel()
	store := &ledger{full: true}
	recorder := recorderOn(store)
	recorder.add(context.Background(), finishedRun("one"), false)
	time.Sleep(3 * fastFlushEvery)
	recorder.add(context.Background(), finishedRun("two"), false)
	store.set(func(store *lockedLedger) { store.full = false })
	if lost := closeRecorder(t, recorder, 5*time.Second); lost != 0 || store.count() != 2 {
		t.Errorf("lost %d, stored %d, want both stored", lost, store.count())
	}
}

// A disk that is nearly full may have room for some of a batch.
func TestTheRecorderWritesWhatFitsOnANearlyFullDisk(t *testing.T) {
	t.Parallel()
	store := &ledger{room: 10}
	recorder := recorderOn(store)
	for index := range 300 {
		recorder.add(context.Background(), finishedRun(fmt.Sprint(index)), false)
	}
	if lost := closeRecorder(t, recorder, 5*time.Second); lost != 0 || store.count() != 300 {
		t.Errorf("lost %d, stored %d, want all 300 stored", lost, store.count())
	}
}

// Closing with the database away, or hanging, ends at its deadline and says
// how much was lost. Nobody is left waiting.
func TestClosingTheRecorderIsBoundedAndHonest(t *testing.T) {
	t.Parallel()
	for name, store := range map[string]*ledger{"away": {away: true}, "hanging": {hold: make(chan struct{})}} {
		recorder := recorderOn(store)
		for index := range 3 {
			recorder.add(context.Background(), finishedRun(fmt.Sprint(index)), false)
		}
		waiting := make(chan struct{})
		go func() {
			defer close(waiting)
			recorder.add(context.Background(), finishedRun("waited for"), true)
		}()
		time.Sleep(50 * time.Millisecond)
		began := time.Now()
		if lost := closeRecorder(t, recorder, 400*time.Millisecond); lost != 4 {
			t.Errorf("%s: %d runs reported lost, want 4", name, lost)
		}
		if took := time.Since(began); took > 3*time.Second {
			t.Errorf("%s: close took %s", name, took)
		}
		select {
		case <-waiting:
		case <-time.After(5 * time.Second):
			t.Errorf("%s: a run still waits to be written", name)
		}
	}
}

// Neither a run waiting for room nor one waiting to be written holds up a
// shutdown whose time is over.
func TestARunStopsWaitingForTheRecorderWhenTheServerMayNot(t *testing.T) {
	t.Parallel()
	recorder := recorderOn(&ledger{away: true})
	heavy := finishedRun("heavy")
	heavy.Record.Output = make([]byte, fastBacklogBytes)
	recorder.add(context.Background(), heavy, false)
	over, end := context.WithCancel(context.Background())
	var waiting sync.WaitGroup
	for index := range 6 {
		waiting.Go(func() { recorder.add(over, finishedRun(fmt.Sprint(index)), index%2 == 0) })
	}
	time.Sleep(50 * time.Millisecond)
	end()
	released := make(chan struct{})
	go func() {
		waiting.Wait()
		close(released)
	}()
	select {
	case <-released:
	case <-time.After(5 * time.Second):
		t.Fatal("a run still waits for the database")
	}
	if lost := closeRecorder(t, recorder, 200*time.Millisecond); lost != 7 {
		t.Errorf("%d runs reported lost, want all 7", lost)
	}
}

// A run that has a row already would run again if the server died before its outcome is
// written, so few of them wait for that. Those that are not stored yet still have room.
func TestFewStoredRunsWaitForTheRecorder(t *testing.T) {
	t.Parallel()
	recorder := recorderOn(&ledger{away: true})
	over, end := context.WithCancel(context.Background())
	var taken atomic.Int64
	var waiting sync.WaitGroup
	for index := range 2 * fastStoredRuns {
		waiting.Go(func() {
			run := finishedRun(fmt.Sprint(index))
			run.Record.LeaseOwner = "here"
			recorder.addThen(over, run, true, func() {
				if over.Err() == nil {
					taken.Add(1)
				}
			}, nil)
		})
	}
	time.Sleep(50 * time.Millisecond)
	if taken := taken.Load(); taken != fastStoredRuns {
		t.Errorf("%d stored runs gave their places back, want %d", taken, fastStoredRuns)
	}
	recorder.add(over, finishedRun("not stored"), false)
	end()
	waiting.Wait()
	closeRecorder(t, recorder, 200*time.Millisecond)
}

// A run its sender is told was not taken is taken back without waiting for
// room: the sender waits for its answer meanwhile.
func TestAWithdrawalDoesNotWaitForRoom(t *testing.T) {
	store := &ledger{away: true}
	recorder := recorderOn(store)
	for index := range fastBacklogRuns {
		recorder.add(context.Background(), finishedRun(strconv.Itoa(index)), false)
	}
	added := make(chan struct{})
	go func() {
		defer close(added)
		withdrawn := finishedRun("withdrawn")
		withdrawn.Withdrawn = true
		recorder.add(context.Background(), withdrawn, false)
	}()
	select {
	case <-added:
	case <-time.After(5 * time.Second):
		t.Error("a withdrawal waits for room")
	}
	store.set(func(ledger *lockedLedger) { ledger.away = false })
	if lost := closeRecorder(t, recorder, 20*time.Second); lost != 0 || store.count() != fastBacklogRuns+1 {
		t.Errorf("%d runs were lost and %d written", lost, store.count())
	}
}
