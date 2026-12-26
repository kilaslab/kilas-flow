package engine_test

import (
	"context"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/jsrun"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// crowded is an install whose steps may run twice, and where so many runs meet at
// each test.pause for the first time, all with what they made before.
func crowded(t *testing.T, limit int64, runs int) *limited {
	t.Helper()
	setup := newLimited(t, limit)
	setup.harmless = true
	setup.serve(t, setup.pool, "memory-worker")
	var mu sync.Mutex
	here, all := 0, make(chan struct{})
	setup.between = func(ctx context.Context) error {
		mu.Lock()
		if here++; here == runs {
			close(all)
		}
		mu.Unlock()
		select {
		case <-all:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return setup
}

// steps is which nodes a run's trace has, in their order.
func steps(record execution.Record) (nodes []string) {
	for _, run := range record.NodeRuns {
		nodes = append(nodes, run.NodeID+" "+string(run.Status))
	}
	return nodes
}

func succeeded(nodes ...string) (all []string) {
	for _, node := range nodes {
		all = append(all, node+" "+string(execution.StatusSucceeded))
	}
	return all
}

// Runs that together have more than there is go through all the same, one after the
// other in the end, and nothing of the tries before is left in their trace.
func TestARunThatIsTurnedAwayStartsAgain(t *testing.T) {
	const runs = 4
	setup := crowded(t, 128*megabyte, runs)
	id := setup.save(t, chainOf("Crowd", "first test.fill 10", "meet test.pause", "second test.fill 14", "third test.fill 14", "end test.little"))
	var queued []string
	for range runs {
		queued = append(queued, setup.queue(t, id))
	}
	setup.works(t, runs)
	for _, run := range queued {
		setup.ends(t, run, time.Minute)
		record := setup.read(t, run)
		if record.Status != execution.StatusSucceeded {
			t.Errorf("a run is %s with %s", record.Status, record.Error)
		}
		if got, want := steps(record), succeeded("manual", "first", "meet", "second", "third", "end"); !slices.Equal(got, want) {
			t.Errorf("its trace is %v, want %v", got, want)
		}
		for index, run := range record.NodeRuns {
			if run.Sequence != index+1 {
				t.Errorf("step %d has number %d", index+1, run.Sequence)
			}
		}
	}
	if tries := setup.fills["first"].Load(); tries == runs || tries > 3*runs {
		t.Errorf("%d runs began %d times", runs, tries)
	}
	if known := setup.service.TurnedAwayKnownForTest(); known != 0 {
		t.Errorf("%d runs are still known", known)
	}
	setup.idle(t)
}

// A run that has sent something would be lost, and the others are not. Whoever comes
// last, they go back to the queue for it.
func TestARunThatSentSomethingIsNotTurnedAwayForOthers(t *testing.T) {
	const runs = 4
	setup := crowded(t, 128*megabyte, runs)
	meet, met := setup.between, atomic.Int64{}
	setup.between = func(ctx context.Context) error {
		if met.Add(1) > runs {
			// The second pause of the one that sends: the others wait already.
			time.Sleep(300 * time.Millisecond)
		}
		return meet(ctx)
	}
	others := setup.save(t, chainOf("Starts again", "first test.fill 10", "meet test.pause", "second test.fill 14", "third test.fill 14", "end test.little"))
	sends := setup.queue(t, setup.save(t, chainOf("Sends", "send test.send", "fill test.fill 10", "together test.pause", "later test.pause", "more test.fill 14", "most test.fill 14", "over test.little")))
	queued := []string{sends}
	for range runs - 1 {
		queued = append(queued, setup.queue(t, others))
	}
	setup.works(t, runs)
	for _, run := range queued {
		setup.ends(t, run, time.Minute)
		if record := setup.read(t, run); record.Status != execution.StatusSucceeded {
			t.Errorf("a run is %s with %s", record.Status, record.Error)
		}
	}
	if sent, tries := setup.sent.Load(), setup.fills["first"].Load(); sent != 1 || tries < runs {
		t.Errorf("it sent %d times, and the others began %d times", sent, tries)
	}
	setup.idle(t)
}

// More runs than there are workers for, each with a step that takes little and one
// that takes much to save. The workers begin the next run whenever one was turned away, and
// yet it does not get what that one gave back: few runs begin twice.
func TestRunsAreDoneBeforeNewOnesTakeTheirMemory(t *testing.T) {
	const runs, workers = 12, 8
	setup := crowded(t, 128*megabyte, workers)
	id := setup.save(t, chainOf("Many", "first test.fill 11", "same test.same"))
	var queued []string
	for range runs {
		queued = append(queued, setup.queue(t, id))
	}
	setup.works(t, workers)
	for _, run := range queued {
		setup.ends(t, run, time.Minute)
	}
	if tries := setup.fills["first"].Load(); tries == runs || tries > 2*runs {
		t.Errorf("%d runs began %d times", runs, tries)
	}
	setup.idle(t)
}

// One that did something outside itself is not begun again, and neither is one that
// was for too long. They fail with the reason, and start their error workflow.
func TestARunThatCannotStartAgainFails(t *testing.T) {
	const runs = 4
	for name, test := range map[string]struct {
		step    string
		longest time.Duration
	}{
		"it sent something": {"send test.send", time.Hour},
		"for too long":      {"send test.little", 0},
	} {
		t.Run(name, func(t *testing.T) {
			defer engine.TurnedAwayForTest(test.longest)()
			setup := crowded(t, 128*megabyte, runs)
			alert := setup.activate(t, setup.tenant, workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, Name: "Alert", Settings: map[string]any{},
				Nodes: []workflow.Node{{ID: "error", Name: "error", Type: nodes.ErrorTriggerNodeType, TypeVersion: workflow.V(1)}}, Connections: []workflow.Connection{}})
			document := chainOf("Sends", test.step, "first test.fill 10", "meet test.pause", "second test.fill 14", "third test.fill 14", "end test.little")
			document.Settings["errorWorkflow"] = alert
			id := setup.save(t, document)
			var queued []string
			for range runs {
				queued = append(queued, setup.queue(t, id))
			}
			setup.together(t, runs)
			failed := 0
			for _, run := range queued {
				if record := setup.read(t, run); record.Status == execution.StatusFailed {
					failed++
					if !strings.Contains(string(record.Error), "other large runs hold the memory") {
						t.Errorf("it failed with %s", record.Error)
					}
				}
			}
			page, err := setup.executions.List(t.Context(), setup.tenant, repository.ExecutionFilter{WorkflowID: alert})
			if err != nil {
				t.Fatal(err)
			}
			if starts := setup.fills["first"].Load(); failed == 0 || len(page.Records) != failed || starts != runs {
				t.Errorf("%d of %d failed after %d starts, with %d error workflows", failed, runs, starts, len(page.Records))
			}
			if sent := setup.sent.Load(); test.step == "send test.send" && sent != runs {
				t.Errorf("%d runs sent %d times", runs, sent)
			}
		})
	}
}

// Meanwhile the run is queued, under its ID, for whoever goes on with the queue. Who
// watches it hears that what it showed comes again.
func TestARunThatIsTurnedAwayOutlivesTheServer(t *testing.T) {
	setup := crowded(t, 64*megabyte, 1)
	other := setup.pool.Account()
	setup.between = func(ctx context.Context) error { return setup.crowdOut(ctx, other) }
	setup.events = events.NewBroker(events.BrokerOptions{})
	setup.serve(t, setup.pool, "before-the-restart")
	id := setup.save(t, chainOf("Alone", "first test.fill 3", "meet test.pause", "second test.fill 3", "end test.little"))
	run := setup.queue(t, id)
	watch := setup.events.Subscribe(setup.tenant.ID, run, 0)
	defer watch.Close()
	if _, err := setup.service.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	for again := false; !again; {
		select {
		case event := <-watch.Events():
			again = events.StartIsRecovery(event) && event.Status == execution.StatusQueued
		case <-time.After(5 * time.Second):
			t.Fatal("nobody was told")
		}
	}
	record := setup.read(t, run)
	if record.Status != execution.StatusQueued || len(record.NodeRuns) != 0 || record.FinishedAt != nil {
		t.Fatalf("the run is %s with %v", record.Status, steps(record))
	}
	setup.between = nil
	other.Close()
	setup.serve(t, runmemory.New(64*megabyte, true), "after-the-restart")
	setup.together(t, 1)
	if record := setup.read(t, run); record.Status != execution.StatusSucceeded || len(record.NodeRuns) != 5 {
		t.Errorf("the run is %s with %v, %s", record.Status, steps(record), record.Error)
	}
}

// After a wait a run starts again from there: what it did before the wait stays, and is
// not done twice.
func TestARunThatIsTurnedAwayAfterAWaitGoesOnFromThere(t *testing.T) {
	const runs = 4
	setup := crowded(t, 128*megabyte, runs)
	setup.service.SetTimerForTest(neverWakes)
	id := setup.save(t, chainOf("Waits", "before test.send", "early test.fill 1", "hold test.hold",
		"first test.fill 10", "meet test.pause", "second test.fill 14", "third test.fill 14", "end test.little"))
	var queued []string
	for range runs {
		queued = append(queued, setup.queue(t, id))
	}
	setup.together(t, runs)
	time.Sleep(60 * time.Millisecond)
	if count, err := setup.service.SweepWaits(t.Context()); err != nil || count != runs {
		t.Fatalf("SweepWaits() = %d, %v", count, err)
	}
	setup.works(t, runs)
	for _, run := range queued {
		setup.ends(t, run, time.Minute)
		if got, want := steps(setup.read(t, run)), succeeded("manual", "before", "early", "hold", "first", "meet", "second", "third", "end"); !slices.Equal(got, want) {
			t.Errorf("its trace is %v, want %v", got, want)
		}
	}
	if sent, early, tries := setup.sent.Load(), setup.fills["early"].Load(), setup.fills["first"].Load(); sent != runs || early != runs || tries == runs {
		t.Errorf("%d runs sent %d times, and made %d and %d lists", runs, sent, early, tries)
	}
}

// A Wait does nothing outside its run. A run that finds no memory at one, to keep what
// it has, starts again as at any other such step. It fails if it sent something before.
func TestAWaitWithoutMemoryStartsAgain(t *testing.T) {
	for name, test := range map[string]struct {
		before string
		others int64
		want   execution.Status
	}{
		"no room to begin": {"look test.little", 52 * megabyte, execution.StatusQueued},
		"no room to write": {"look test.little", 50 * megabyte, execution.StatusQueued},
		"something sent":   {"look test.send", 50 * megabyte, execution.StatusFailed},
	} {
		t.Run(name, func(t *testing.T) {
			setup := crowded(t, 64*megabyte, 1)
			other := setup.pool.Account()
			setup.between = func(ctx context.Context) error { return setup.crowdOutBy(ctx, other, test.others) }
			document := chainOf("Pauses", test.before, "first test.fill 3", "meet test.pause", "hold kilasflow.wait", "end test.little")
			document.Nodes[4].Parameters = map[string]any{"resume": "timeInterval", "amount": 0.05, "unit": "seconds"}
			run := setup.queue(t, setup.save(t, document))
			_, _ = setup.service.RunOnce(t.Context())
			if record := setup.read(t, run); record.Status != test.want || (test.want == execution.StatusFailed && !strings.Contains(string(record.Error), `node \"hold\"`)) {
				t.Fatalf("the run is %s with %s and %v, want it %s at its Wait", record.Status, record.Error, steps(record), test.want)
			}
			setup.between = nil
			if test.want == execution.StatusQueued {
				// With less room than it missed it would only come to its Wait again.
				if need := setup.service.TurnedAwayNeedForTest(run); need < 6*megabyte {
					t.Errorf("it is to begin with room for %d bytes, want its data and the text of that", need)
				}
			}
			other.Close()
			if test.want == execution.StatusFailed {
				setup.idle(t)
				return
			}
			setup.together(t, 1)
			if record := setup.read(t, run); record.Status != execution.StatusWaiting {
				t.Fatalf("the run is %s with %s, want it waiting", record.Status, record.Error)
			}
			// It goes on from the Wait and not from its start.
			time.Sleep(60 * time.Millisecond)
			if count, err := setup.service.SweepWaits(t.Context()); err != nil || count != 1 {
				t.Fatalf("SweepWaits() = %d, %v", count, err)
			}
			setup.together(t, 1)
			record := setup.read(t, run)
			if got, want := steps(record), succeeded("manual", "look", "first", "meet", "hold", "end"); record.Status != execution.StatusSucceeded || !slices.Equal(got, want) {
				t.Errorf("the run is %s with %s, and its trace is %v, want %v", record.Status, record.Error, got, want)
			}
			if tries := setup.fills["first"].Load(); tries != 2 {
				t.Errorf("it began %d times, want 2", tries)
			}
			setup.idle(t)
		})
	}
}

// One that is cancelled before it is back in the queue is cancelled, and not failed.
func TestARunIsCancelledWhileItIsTurnedAway(t *testing.T) {
	setup := crowded(t, 64*megabyte, 1)
	other := setup.pool.Account()
	defer other.Close()
	setup.between = func(ctx context.Context) error { return setup.crowdOut(ctx, other) }
	run := setup.queue(t, setup.save(t, chainOf("Cancelled", "first test.fill 3", "meet test.pause", "second test.fill 3", "end test.little")))
	setup.store.putBack = func(record execution.Record) error {
		_, err := setup.executions.Cancel(context.Background(), setup.tenant, record.ID)
		return err
	}
	if _, err := setup.service.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	if record := setup.read(t, run); record.Status != execution.StatusCancelled || record.FinishedAt == nil {
		t.Errorf("the run is %s with %s", record.Status, record.Error)
	}
	if known := setup.service.TurnedAwayKnownForTest() + setup.service.PutBackForTest(); known != 0 {
		t.Errorf("%d runs are still known", known)
	}
}

// One whose script was stopped because the server was out of memory starts again once,
// with no other large run beside it. It fails when that happens then too, or when it
// did something before.
func TestARunStartsAgainAfterAStoppedScript(t *testing.T) {
	for name, test := range map[string]struct {
		step         string
		stops, tries int64
		want         execution.Status
	}{
		"once":              {"send test.little", 1, 2, execution.StatusSucceeded},
		"always":            {"send test.little", 9, 2, execution.StatusFailed},
		"it sent something": {"send test.send", 9, 1, execution.StatusFailed},
	} {
		t.Run(name, func(t *testing.T) {
			setup := crowded(t, 64*megabyte, 1)
			var stopped int64
			setup.between = func(context.Context) error {
				if stopped++; stopped <= test.stops {
					return jsrun.KilledError()
				}
				return nil
			}
			run := setup.queue(t, setup.save(t, chainOf("Stopped", test.step, "first test.fill 3", "script test.pause", "end test.little")))
			other := setup.pool.Account()
			defer other.Close()
			other.Hold(3 * megabyte)
			for range 2 {
				if _, err := setup.service.RunOnce(t.Context()); err != nil {
					t.Fatal(err)
				}
				// Time to hear that there is room, if that were so.
				time.Sleep(50 * time.Millisecond)
			}
			if tries := setup.fills["first"].Load(); tries != 1 {
				t.Errorf("it started %d times, also beside another large run", tries)
			}
			other.Close()
			setup.worksUntil(t, 1, []string{run}, test.want)
			if tries := setup.fills["first"].Load(); tries != test.tries {
				t.Errorf("it is %s after %d tries, want %d", test.want, tries, test.tries)
			}
			if known := setup.service.TurnedAwayKnownForTest() + setup.service.PutBackForTest(); known != 0 {
				t.Errorf("%d runs are still known", known)
			}
		})
	}
}

// One that another worker has by now is that worker's to tell of.
func TestARunThatIsAnothersIsNotSaidToWait(t *testing.T) {
	setup := crowded(t, 64*megabyte, 1)
	other := setup.pool.Account()
	defer other.Close()
	setup.between = func(ctx context.Context) error { return setup.crowdOut(ctx, other) }
	setup.events = events.NewBroker(events.BrokerOptions{})
	setup.serve(t, setup.pool, "slow-worker")
	run := setup.queue(t, setup.save(t, chainOf("Taken over", "first test.fill 3", "meet test.pause", "second test.fill 3", "end test.little")))
	setup.store.putBack = func(record execution.Record) error {
		return setup.db.Exec("UPDATE executions SET lease_owner = 'another' WHERE id = ?", record.ID).Error
	}
	watch := setup.events.Subscribe(setup.tenant.ID, run, 0)
	defer watch.Close()
	if _, err := setup.service.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	for done := false; !done; {
		select {
		case event := <-watch.Events():
			if event.Status == execution.StatusQueued {
				t.Error("it was said to be in the queue again")
			}
		case <-time.After(200 * time.Millisecond):
			done = true
		}
	}
	if known := setup.service.TurnedAwayKnownForTest() + setup.service.PutBackForTest(); known != 0 {
		t.Errorf("%d runs are still known", known)
	}
}

// neverWakes is a timer that a test's own sweeps make up for.
func neverWakes(time.Duration, func()) *time.Timer { return time.NewTimer(time.Hour) }

// crowdOut has other take most, and wait for the rest before the run asks for more.
func (setup *limited) crowdOut(ctx context.Context, other *runmemory.Account) error {
	return setup.crowdOutBy(ctx, other, 52*megabyte)
}

func (setup *limited) crowdOutBy(ctx context.Context, other *runmemory.Account, holds int64) error {
	other.Hold(holds)
	go func() { _ = other.Take(context.WithoutCancel(ctx), runmemory.Ask{Data: 60*megabyte - holds}) }()
	for !other.Wanted() && ctx.Err() == nil {
		time.Sleep(time.Millisecond)
	}
	return ctx.Err()
}

// A wait with much data ends while large runs keep the memory taken: it takes its turn
// with them. The small ones do not wait for it.
func TestALargeWaitTakesItsTurn(t *testing.T) {
	setup := newLimited(t, 128*megabyte)
	setup.service.SetTimerForTest(neverWakes)
	large := setup.queue(t, setup.save(t, chainOf("Large", "much test.fill 12", "hold test.hold", "end test.little")))
	setup.together(t, 1)
	small := setup.queue(t, setup.save(t, chainOf("Small", "hold test.hold", "end test.little")))
	setup.together(t, 1)
	time.Sleep(60 * time.Millisecond)

	other := setup.pool.Account()
	other.Hold(110 * megabyte)
	setup.works(t, 2)
	if _, err := setup.service.SweepWaits(t.Context()); err != nil {
		t.Fatal(err)
	}
	setup.ends(t, small, 20*time.Second)
	if record := setup.read(t, large); record.Status != execution.StatusWaiting {
		t.Errorf("the large run is %s", record.Status)
	}
	// Nobody sweeps again: it was waiting all the while.
	other.Close()
	setup.ends(t, large, 20*time.Second)
}
