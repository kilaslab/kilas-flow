package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/repository"
)

// twoWriters is a ledger that takes two writes at a time, as PostgreSQL does.
type twoWriters struct {
	ledger
	begin func(runs []repository.FinishedRun)
}

func (*twoWriters) WritesSideBySide() bool { return true }

func (store *twoWriters) RecordFinished(ctx context.Context, runs []repository.FinishedRun) error {
	store.begin(runs)
	return store.ledger.RecordFinished(ctx, runs)
}

// While a whole batch waits behind the one being written, it is written beside
// it. Runs that changed static data, or are in the database already, wait for
// their turn.
func TestTheRecorderWritesASecondBatchBesideTheFirst(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		runs   int
		change func(index int, run *repository.FinishedRun)
		beside int
	}{
		"a whole batch":     {runs: 2 * fastBatchRuns, beside: fastBatchRuns},
		"less than a batch": {runs: 2*fastBatchRuns - 1},
		"one with static data": {runs: 3 * fastBatchRuns, change: func(index int, run *repository.FinishedRun) {
			if index == fastBatchRuns+5 {
				run.Record.StaticData = json.RawMessage(`{}`)
			}
		}},
		"one stored while it ran": {runs: 3 * fastBatchRuns, change: func(index int, run *repository.FinishedRun) {
			if index == fastBatchRuns+5 {
				run.Record.LeaseOwner = "me"
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			begun := make(chan []repository.FinishedRun, 100)
			hold := make(chan struct{})
			store := &twoWriters{ledger: ledger{hold: hold}, begin: func(runs []repository.FinishedRun) { begun <- runs }}
			recorder := &fastRecorder{
				store: store, healthy: store.healthy, limit: t.Context(), giveUp: func() {}, beside: true,
				kick: make(chan struct{}, 1), stop: make(chan struct{}), ended: make(chan struct{}), most: fastBacklogBytes,
			}
			recorder.room.L = &recorder.mu
			for index := range test.runs {
				run := finishedRun(fmt.Sprint(index))
				if test.change != nil {
					test.change(index, &run)
				}
				recorder.add(t.Context(), run, false)
			}
			go recorder.work()
			sizes := []int{len(<-begun)}
			if test.beside > 0 {
				sizes = append(sizes, len(<-begun))
			}
			select {
			case runs := <-begun:
				t.Errorf("another write of %d runs began beside %v", len(runs), sizes)
			case <-time.After(50 * time.Millisecond):
			}
			slices.Sort(sizes)
			if sizes[0] != fastBatchRuns || (test.beside > 0 && sizes[1] != test.beside) {
				t.Errorf("writes of %v runs at the same time", sizes)
			}
			close(hold)
			if lost := closeRecorder(t, recorder, 10*time.Second); lost != 0 || store.count() != test.runs {
				t.Errorf("%d runs lost and %d stored, want all %d", lost, store.count(), test.runs)
			}
		})
	}
}

// Whatever fails in between, with two writers every run is stored once, a
// reader that caught up finds all that were handed over before, and the static
// data a workflow is left with is that of its last run.
func TestTwoWritersKeepTheOrderThatMatters(t *testing.T) {
	t.Parallel()
	const runs, workflows = 12_000, 5
	random := rand.New(rand.NewPCG(1, 2))
	var mu sync.Mutex
	static := map[string]string{}
	store := &twoWriters{begin: func([]repository.FinishedRun) {}}
	store.stored = make([]string, 0, runs)
	flaky := func(ctx context.Context, batch []repository.FinishedRun) error {
		mu.Lock()
		dice := random.IntN(20)
		mu.Unlock()
		time.Sleep(time.Duration(dice) * 100 * time.Microsecond)
		if dice == 0 {
			return errors.New("deadlock detected")
		}
		if err := store.ledger.RecordFinished(ctx, batch); err != nil {
			return err
		}
		mu.Lock()
		defer mu.Unlock()
		for _, run := range batch {
			if run.Record.StaticData != nil {
				before, _ := strconv.Atoi(static[run.Record.WorkflowID])
				if data, _ := strconv.Atoi(string(run.Record.StaticData)); data < before {
					t.Errorf("the static data of run %d was stored over that of run %d", data, before)
				}
				static[run.Record.WorkflowID] = string(run.Record.StaticData)
			}
		}
		return nil
	}
	recorder := newFastRecorder(sideBySide(flaky), func(context.Context) bool { return true }, slog.New(slog.DiscardHandler), nil)
	if !recorder.beside {
		t.Fatal("the store's second writer is not used")
	}
	want := map[string]string{}
	done := map[string]int{}
	for index := range runs {
		run := finishedRun(fmt.Sprint(index))
		run.Record.WorkflowID = fmt.Sprint(index % workflows)
		if index/1000%3 == 1 && index%7 == 0 {
			run.Record.StaticData = json.RawMessage(fmt.Sprint(index))
			want[run.Record.WorkflowID] = fmt.Sprint(index)
		}
		recorder.addThen(t.Context(), run, false, nil, func() {
			mu.Lock()
			defer mu.Unlock()
			done[run.Record.ID]++
		})
		if index%2500 == 2499 {
			recorder.catchUp(t.Context())
			if count := store.count(); count < index+1 {
				t.Errorf("a reader that caught up found %d runs, want %d", count, index+1)
			}
		}
	}
	if lost := closeRecorder(t, recorder, 20*time.Second); lost != 0 || recorder.bytes != 0 || recorder.prompt != 0 || len(recorder.flying) != 0 {
		t.Errorf("left: %d runs, %d bytes, %d prompt, %d flying", lost, recorder.bytes, recorder.prompt, len(recorder.flying))
	}
	slices.Sort(store.stored)
	if len(store.stored) != runs || len(slices.Compact(store.stored)) != runs || len(done) != runs {
		t.Errorf("%d runs stored and %d told, want %d different ones", len(store.stored), len(done), runs)
	}
	for id, times := range done {
		if times != 1 {
			t.Errorf("run %s was told %d times", id, times)
		}
	}
	for workflow, data := range want {
		if static[workflow] != data {
			t.Errorf("workflow %s is left with the static data of run %s, want %s", workflow, static[workflow], data)
		}
	}
}

type sideBySide func(context.Context, []repository.FinishedRun) error

func (sideBySide) WritesSideBySide() bool { return true }

func (write sideBySide) RecordFinished(ctx context.Context, runs []repository.FinishedRun) error {
	return write(ctx, runs)
}

// A database that goes away while two batches are written has lost neither, and
// what comes back is written in the old order.
func TestTwoWritersGiveTheirRunsBackInOrder(t *testing.T) {
	t.Parallel()
	recorder := &fastRecorder{}
	recorder.room.L = &recorder.mu
	for place := uint64(1); place <= 9; place++ {
		recorder.pending = append(recorder.pending, &pendingRun{place: place})
	}
	recorder.held = 9
	first, second := recorder.take(3), recorder.take(3)
	if recorder.oldest() != 1 {
		t.Errorf("the oldest is %d, want 1", recorder.oldest())
	}
	recorder.settle(second, 1)
	if recorder.oldest() != 1 || recorder.held != 8 {
		t.Errorf("the oldest is %d of %d, want 1 of 8", recorder.oldest(), recorder.held)
	}
	recorder.settle(first, 2)
	var places []uint64
	for _, entry := range recorder.pending {
		places = append(places, entry.place)
	}
	if want := []uint64{3, 5, 6, 7, 8, 9}; !slices.Equal(places, want) || recorder.held != 6 || len(recorder.flying) != 0 || recorder.oldest() != 3 {
		t.Errorf("%v wait, %d held, want %v", places, recorder.held, want)
	}
}
