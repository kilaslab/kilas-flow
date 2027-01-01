package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// together runs what is queued with so many workers and fails when they are not
// done after a while.
func (setup *limited) together(t *testing.T, workers int) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var all sync.WaitGroup
	for range workers {
		all.Go(func() {
			for ran := true; ran && ctx.Err() == nil; {
				var err error
				if ran, err = setup.service.RunOnce(ctx); err != nil {
					t.Errorf("RunOnce() error = %v", err)
				}
			}
		})
	}
	done := make(chan struct{})
	go func() {
		all.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Minute):
		t.Fatalf("the runs are not done after a minute, with %d MB taken", setup.pool.Taken()>>20)
	}
}

func onError(document workflow.Document, nodeID, mode string) workflow.Document {
	for index := range document.Nodes {
		if document.Nodes[index].ID == nodeID {
			document.Nodes[index].Settings = map[string]any{"onError": mode}
		}
	}
	return document
}

// The items of a step that continues on error make one row, saved when the last
// is done. Memory to save each of them was set aside until then, so two runs that
// fit side by side waited for each other for good.
func TestAStepResolvedItemByItemIsSavedOnce(t *testing.T) {
	setup := newLimited(t, 40*megabyte)
	setup.fillBytes = 500_000
	id := setup.save(t, onError(chainOf("Item by item", "list test.fill 7", "each test.fill 1", "after test.little"), "each", "continueRegularOutput"))
	queued := []string{setup.queue(t, id), setup.queue(t, id)}
	setup.together(t, 2)
	for _, run := range queued {
		if record := setup.read(t, run); record.Status != execution.StatusSucceeded || len(record.NodeRuns) != 4 || len(record.NodeRuns[2].Output) < 7*500_000 {
			t.Errorf("the run is %s with %s, after %d steps, the second with %.100s", record.Status, record.Error, len(record.NodeRuns), record.NodeRuns[2].Output)
		}
	}
	setup.idle(t)
}

// A pause whose rows are not stored yet stores them first. It held what its
// checkpoint takes by then, and waited for itself.
func TestAPauseDoesNotWaitForItself(t *testing.T) {
	for _, size := range []int{300_000, 700_000, 900_000} {
		setup := newLimited(t, 64*megabyte)
		setup.fillBytes = size
		document := chainOf("Pause", "a test.fill 16", "hold test.hold", "after test.little")
		document.Settings["saveExecutionProgress"] = false
		run := setup.queue(t, setup.save(t, document))
		setup.together(t, 1)
		record := setup.read(t, run)
		if fits := size < 900_000; fits && record.Status != execution.StatusWaiting {
			t.Errorf("%d bytes: the run is %s with %s", size, record.Status, record.Error)
		} else if !fits && record.Status != execution.StatusFailed {
			t.Errorf("%d bytes, which do not fit: the run is %s", size, record.Status)
		}
		setup.idle(t)
	}
}

// A step that goes on past a failed item asks for room for what the others gave,
// as one without a failure does.
func TestWhatIsLeftOfAFailedBatchIsAskedFor(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	child := chainOf("Child", "big test.fill 1")
	child.Nodes[0].Type = "kilasflow.executeWorkflowTrigger"
	childID := setup.save(t, child)
	for count, fits := range map[int]bool{5: true, 20: false} {
		document := onError(chainOf("Parent", fmt.Sprintf("list test.fill %d", count), "call kilasflow.executeWorkflow", "after test.little"), "call", "continueRegularOutput")
		setup.fillBytes = 1_000_000
		document.Nodes[2].Parameters = map[string]any{"itemsPerCall": "eachItem",
			"workflowId": map[string]any{"__rl": true, "mode": "id", "value": map[string]any{"mode": "expression", "value": "{{ $itemIndex === 0 ? 'wf_none' : '" + childID + "' }}"}}}
		most := int64(0)
		setup.store.saveRows = func(context.Context, []execution.NodeRun) error {
			most = max(most, setup.pool.Taken())
			return nil
		}
		run := setup.queue(t, setup.save(t, document))
		setup.together(t, 1)
		record := setup.read(t, run)
		if most > 64*megabyte {
			t.Errorf("%d items: %d MB were taken of 64", count, most>>20)
		}
		if fits && (record.Status != execution.StatusSucceeded || len(record.NodeRuns[2].Input) < 5_000_000 || len(record.NodeRuns[2].Output) < 4_000_000) {
			t.Errorf("%d items: the run is %s with %s, its input %d bytes and its output %d", count, record.Status, record.Error, len(record.NodeRuns[2].Input), len(record.NodeRuns[2].Output))
		} else if !fits && (record.Status != execution.StatusFailed || !strings.Contains(string(record.Error), runmemory.Setting)) {
			t.Errorf("%d items: the run is %s with %s, want too much", count, record.Status, record.Error)
		}
	}
	setup.idle(t)
}

// Whatever large runs do at once, each of them ends: as it would alone, or with
// a message that names the setting.
func TestLargeRunsAtOnceAllEnd(t *testing.T) {
	rounds := 6
	if testing.Short() {
		rounds = 2
	}
	outcomes := map[execution.Status]int{}
	for seed := range rounds {
		random := rand.New(rand.NewPCG(uint64(seed), 9))
		setup := newLimited(t, 48*megabyte)
		setup.fillBytes = 200_000 + random.IntN(400_000)
		setup.between = func(ctx context.Context) error {
			time.Sleep(time.Duration(rand.IntN(30)) * time.Millisecond)
			return nil
		}
		child := chainOf("Child", "one test.fill 2", "two test.fill 1")
		child.Nodes[0].Type = "kilasflow.executeWorkflowTrigger"
		childID := setup.save(t, child)
		var queued []string
		for range 5 {
			var steps []string
			for index := range 2 + random.IntN(4) {
				steps = append(steps, fmt.Sprintf("s%d %s %d", index, []string{"test.fill", "test.fill", "test.fill", "test.pause", "test.hold", "kilasflow.executeWorkflow"}[random.IntN(6)], 1+random.IntN(12)))
			}
			document := chainOf("Random", steps...)
			document.Settings["saveExecutionProgress"] = random.IntN(2) == 0
			for index := range document.Nodes[1:] {
				step := &document.Nodes[index+1]
				if random.IntN(3) == 0 {
					step.Settings = map[string]any{"onError": "continueRegularOutput"}
				}
				if step.Type == "test.fill" && index > 0 {
					step.Parameters["mb"] = 1.0 // for each item, if it continues on error
				}
				if step.Type == "kilasflow.executeWorkflow" {
					step.Parameters = map[string]any{"itemsPerCall": "eachItem", "workflowId": map[string]any{"__rl": true, "mode": "id", "value": childID}}
				}
			}
			id := setup.save(t, document)
			queued = append(queued, setup.queue(t, id), setup.queue(t, id))
		}
		setup.together(t, 5)
		// Those that paused go on, again at once.
		waiting := func(id string) bool { return setup.read(t, id).Status == execution.StatusWaiting }
		for began := time.Now(); slices.ContainsFunc(queued, waiting) && time.Since(began) < time.Minute; time.Sleep(20 * time.Millisecond) {
			if _, err := setup.service.SweepWaits(t.Context()); err != nil {
				t.Fatal(err)
			}
			setup.together(t, 5)
		}
		for _, id := range queued {
			record := setup.read(t, id)
			outcomes[record.Status]++
			switch record.Status {
			case execution.StatusSucceeded:
			case execution.StatusFailed:
				if !strings.Contains(string(record.Error), runmemory.Setting) {
					t.Errorf("round %d: a run failed with %s", seed, record.Error)
				}
			default:
				steps, _ := json.Marshal(slices.Collect(func(yield func(string) bool) {
					for _, run := range record.NodeRuns {
						if !yield(run.NodeID + " " + string(run.Status)) {
							return
						}
					}
				}))
				t.Errorf("round %d: a run is %s after %s", seed, record.Status, steps)
			}
		}
		setup.idle(t)
	}
	t.Logf("outcomes: %v", outcomes)
	if outcomes[execution.StatusSucceeded] == 0 {
		t.Error("no run succeeded, so this test says little")
	}
}

// What sub-workflows hand back counts as each of them ends, and not when the
// last one has: each of these fits well, and twenty do not.
func TestWhatSubWorkflowsHandBackCountsOneByOne(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	child := chainOf("Child", "fill test.fill 4")
	child.Nodes[0].Type = "kilasflow.executeWorkflowTrigger"
	setup.fills["fill"] = &atomic.Int64{}
	parent := chainOf("Parent", "call kilasflow.executeWorkflow")
	parent.Nodes[1].Parameters = map[string]any{"workflowId": setup.save(t, child), "itemsPerCall": "eachItem"}
	list := "[" + strings.Repeat("{},", 19) + "{}]"
	parent.Nodes = slices.Insert(parent.Nodes, 1, workflow.Node{ID: "list", Name: "list", Type: nodes.SplitOutNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"fieldToSplitOut": "list"}})
	parent.Connections = []workflow.Connection{
		{ID: "1", Kind: workflow.ConnectionMain, Source: workflow.Endpoint{NodeID: parent.Nodes[0].ID, Port: "main"}, Target: workflow.Endpoint{NodeID: "list", Port: "main"}},
		{ID: "2", Kind: workflow.ConnectionMain, Source: workflow.Endpoint{NodeID: "list", Port: "main"}, Target: workflow.Endpoint{NodeID: "call", Port: "main"}},
	}
	setup.tooMuch(t, setup.runManual(t, setup.save(t, parent), `{"list":`+list+`}`), "call")
	if ran := setup.fills["fill"].Load(); ran >= 20 {
		t.Errorf("all %d sub-workflows ran before the run was told that it holds too much", ran)
	}
}

// A run that is turned away because others hold the memory fails, also where
// its steps go on past errors: it would end well with a part of its items
// replaced by that message, and nobody would run it again.
func TestARunThatIsTurnedAwayFailsPastContinueOnError(t *testing.T) {
	for _, mode := range []string{"continueRegularOutput", "continueErrorOutput"} {
		setup := newLimited(t, 64*megabyte)
		alert := workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, Name: "Alert", Settings: map[string]any{},
			Nodes: []workflow.Node{{ID: "error", Name: "error", Type: nodes.ErrorTriggerNodeType, TypeVersion: workflow.V(1)}}, Connections: []workflow.Connection{}}
		alertID := setup.save(t, alert)
		document := onError(chainOf("Turned away", "list test.fill 7", "each test.fill 1", "after test.little"), "each", mode)
		document.Settings["errorWorkflow"] = alertID
		id := setup.save(t, document)
		queued := []string{setup.queue(t, id), setup.queue(t, id), setup.queue(t, id)}
		setup.together(t, 3)
		failed := 0
		for _, run := range queued {
			record := setup.read(t, run)
			switch record.Status {
			case execution.StatusSucceeded:
				for _, step := range record.NodeRuns {
					if strings.Contains(string(step.Output), runmemory.Setting) {
						t.Errorf("%s: the run succeeded, and %s put out that there was no room", mode, step.NodeID)
					}
				}
			case execution.StatusFailed:
				if failed++; !strings.Contains(string(record.Error), runmemory.Setting) {
					t.Errorf("%s: the run failed with %s", mode, record.Error)
				}
				if last := record.NodeRuns[len(record.NodeRuns)-1]; last.NodeID != "each" || last.Status != execution.StatusFailed {
					t.Errorf("%s: its last step is %s, which %s", mode, last.NodeID, last.Status)
				}
			default:
				t.Errorf("%s: the run is %s", mode, record.Status)
			}
		}
		page, err := setup.executions.List(context.Background(), setup.tenant, repository.ExecutionFilter{WorkflowID: alertID})
		if err != nil || len(page.Records) != failed {
			t.Errorf("%s: %d runs failed, and the error workflow ran %d times (%v)", mode, failed, len(page.Records), err)
		}
		for _, alert := range page.Records {
			if heard := setup.read(t, alert.ID); heard.Status != execution.StatusSucceeded || !strings.Contains(string(heard.Output), runmemory.Setting) {
				t.Errorf("%s: the error workflow is %s with %s and heard %.300s", mode, heard.Status, heard.Error, heard.Output)
			}
		}
		setup.idle(t)
	}
}

// Whatever a step makes of being turned away, the run is over.
func TestAStepCannotHideThatItsRunWasTurnedAway(t *testing.T) {
	for name, answer := range map[string]error{"no error": nil, "another error": errors.New("the tool failed"), "a pause": &engine.SuspendError{Mode: engine.WaitModeInterval, ExpiresAt: time.Now().Add(time.Hour)}} {
		for _, mode := range []string{"stopWorkflow", "continueRegularOutput", "continueErrorOutput"} {
			setup := newLimited(t, 64*megabyte)
			run := setup.queue(t, setup.save(t, onError(chainOf("Hides it", "some test.fill 2", "step test.pause", "after test.little"), "step", mode)))
			// Somebody who holds much and waits for more: the run and they would
			// wait for each other.
			other := setup.pool.Account()
			other.Hold(40 * megabyte)
			ctx, leave := context.WithCancel(context.Background())
			left := make(chan error, 1)
			setup.between = func(step context.Context) error {
				go func() { left <- other.Take(ctx, runmemory.Ask{Data: 20 * megabyte}) }()
				time.Sleep(50 * time.Millisecond)
				if err := runmemory.Gather(step, 30*megabyte); !errors.Is(err, runmemory.ErrBusy) {
					t.Errorf("%s: the step was told %v", name, err)
				}
				return answer
			}
			setup.together(t, 1)
			leave()
			<-left
			other.Close()
			record := setup.read(t, run)
			if record.Status != execution.StatusFailed || !strings.Contains(string(record.Error), runmemory.Setting) || record.NodeRuns[len(record.NodeRuns)-1].NodeID != "step" {
				t.Errorf("%s, %s: the run is %s with %s after %d steps", name, mode, record.Status, record.Error, len(record.NodeRuns))
			}
			setup.idle(t)
		}
	}
}

// A run whose sub-workflow was turned away is over too.
func TestACallThatWasTurnedAwayEndsItsRun(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	child := chainOf("Child", "step test.pause")
	child.Nodes[0].Type = "kilasflow.executeWorkflowTrigger"
	childID := setup.save(t, child)
	document := onError(chainOf("Parent", "some test.fill 2", "call kilasflow.executeWorkflow", "after test.little"), "call", "continueRegularOutput")
	document.Nodes[2].Parameters = map[string]any{"workflowId": childID}
	run := setup.queue(t, setup.save(t, document))
	other := setup.pool.Account()
	other.Hold(40 * megabyte)
	ctx, leave := context.WithCancel(context.Background())
	left := make(chan error, 1)
	setup.between = func(step context.Context) error {
		go func() { left <- other.Take(ctx, runmemory.Ask{Data: 20 * megabyte}) }()
		time.Sleep(50 * time.Millisecond)
		return runmemory.Gather(step, 30*megabyte)
	}
	setup.together(t, 1)
	leave()
	<-left
	other.Close()
	if record := setup.read(t, run); record.Status != execution.StatusFailed || !strings.Contains(string(record.Error), runmemory.Setting) || record.NodeRuns[len(record.NodeRuns)-1].NodeID != "call" {
		t.Errorf("the run is %s with %s after %d steps", record.Status, record.Error, len(record.NodeRuns))
	}
	setup.idle(t)
}

// Items that failed go on with what they were given, which is saved with their
// step and is asked for like any other output. Where that never fits, they go on
// without it.
func TestFailedItemsAreAskedFor(t *testing.T) {
	for _, step := range []string{"each", "once"} {
		for count, whole := range map[int]bool{6: true, 14: false} {
			setup := newLimited(t, 64*megabyte)
			setup.between = func(context.Context) error { return errors.New("no luck") }
			document := onError(chainOf("Fails item by item", fmt.Sprintf("list test.fill %d", count), "step test.pause", "after test.little"), "step", "continueErrorOutput")
			if step == "once" {
				document.Nodes[2].Type = "test.whole"
			}
			document.Connections[2].Source.Port = "error"
			most := int64(0)
			setup.store.saveRows = func(context.Context, []execution.NodeRun) error {
				most = max(most, setup.pool.Taken())
				return nil
			}
			run := setup.queue(t, setup.save(t, document))
			began := time.Now()
			setup.together(t, 1)
			record := setup.read(t, run)
			if took := time.Since(began); most > 64*megabyte || took > 4*time.Second {
				t.Errorf("%s, %d items: %d MB were taken of 64, in %s", step, count, most>>20, took)
			}
			if record.Status != execution.StatusSucceeded || len(record.NodeRuns) != 4 {
				t.Fatalf("%s, %d items: the run is %s with %s", step, count, record.Status, record.Error)
			}
			output := string(record.NodeRuns[2].Output)
			if strings.Count(output, "no luck") != count || (len(output) > count*megabyte) != whole {
				t.Errorf("%s, %d items: the step put out %d errors in %d bytes", step, count, strings.Count(output, "no luck"), len(output))
			}
			setup.idle(t)
		}
	}
}

// The alert about a run goes out however much the run holds and however full
// the memory is: that is when it is needed.
func TestTheAlertAboutARunNeedsNoRoom(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	alert := workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, Name: "Alert", Settings: map[string]any{},
		Nodes: []workflow.Node{{ID: "error", Name: "error", Type: nodes.ErrorTriggerNodeType, TypeVersion: workflow.V(1)}}, Connections: []workflow.Connection{}}
	alertID := setup.save(t, alert)
	document := chainOf("Fails", "some test.fill 5", "step test.pause")
	document.Settings["errorWorkflow"] = alertID
	run := setup.queue(t, setup.save(t, document))
	other := setup.pool.Account()
	setup.between = func(context.Context) error {
		other.Hold(60 * megabyte)
		return errors.New("the step failed")
	}
	began := time.Now()
	setup.together(t, 1)
	if record := setup.read(t, run); record.Status != execution.StatusFailed {
		t.Fatalf("the run is %s", record.Status)
	}
	page, err := setup.executions.List(context.Background(), setup.tenant, repository.ExecutionFilter{WorkflowID: alertID})
	if err != nil || len(page.Records) != 1 {
		t.Fatalf("the error workflow ran %d times (%v)", len(page.Records), err)
	}
	if heard := setup.read(t, page.Records[0].ID); heard.Status != execution.StatusSucceeded || time.Since(began) > 20*time.Second {
		t.Errorf("the error workflow is %s with %s after %s", heard.Status, heard.Error, time.Since(began))
	}
	other.Close()
	setup.idle(t)
}

func ended(record execution.Record) bool { return record.FinishedAt != nil }

// largeInput is a run's input of so many small objects.
func largeInput(rows int) (input map[string]any, text json.RawMessage) {
	list := make([]any, rows)
	for index := range list {
		list[index] = map[string]any{"a": 1.0}
	}
	input = map[string]any{"rows": list}
	text, _ = json.Marshal(input)
	return input, text
}

func (setup *limited) queueWith(t *testing.T, workflowID string, input json.RawMessage) string {
	t.Helper()
	record, err := setup.executions.QueueManualLatest(t.Context(), setup.tenant, workflowID, setup.catalog, "", input)
	if err != nil {
		t.Fatal(err)
	}
	return record.ID
}

// stands says what every run and the memory are at, for a test that gives up.
func (setup *limited) stands() string {
	var rows []struct {
		ID, Status, LeaseOwner string
		StartedAt              time.Time
		LeaseExpiresAt         *time.Time
		ReclaimCount           int64
	}
	if err := setup.db.Table("executions").Order("started_at, id").Find(&rows).Error; err != nil {
		return err.Error()
	}
	said := fmt.Sprintf("at %s, %d KB of memory are taken. %s", time.Now().UTC().Format(time.TimeOnly), setup.pool.Taken()>>10, setup.service.StandsForTest())
	for _, row := range rows {
		said += fmt.Sprintf("\n%s %s, since %s, lease %q until %v, taken over %d times", row.ID, row.Status, row.StartedAt.UTC().Format(time.TimeOnly), row.LeaseOwner, row.LeaseExpiresAt, row.ReclaimCount)
	}
	return said
}

// worksUntil works off the queue until all the runs have a status, going back to it for
// those that were put back.
func (setup *limited) worksUntil(t *testing.T, workers int, runs []string, want execution.Status) {
	t.Helper()
	began := time.Now()
	for _, run := range runs {
		for {
			record := setup.read(t, run)
			if record.Status == want {
				break
			}
			if ended(record) || time.Since(began) > 20*time.Second {
				t.Fatalf("the run is %s with %s, want %s; %s", record.Status, record.Error, want, setup.stands())
			}
			setup.together(t, workers)
			time.Sleep(5 * time.Millisecond)
		}
	}
}

// Runs that waited ask for all that their data takes once it is read, and not only
// for its text: many small objects take forty times that. With no room for it they
// wait in the queue, and none fails.
func TestRunsThatGoOnAskForWhatTheirDataTakes(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	id := setup.save(t, chainOf("Go on", "hold test.hold", "pause test.pause", "after test.little"))
	input, text := largeInput(30_000)
	takes := runmemory.Size(input)
	var queued []string
	for range 5 {
		queued = append(queued, setup.queueWith(t, id, text))
	}
	setup.worksUntil(t, 3, queued, execution.StatusWaiting)
	setup.idle(t)
	var within, most atomic.Int64
	setup.between = func(context.Context) error {
		inside := within.Add(1)
		defer within.Add(-1)
		most.Store(max(most.Load(), inside))
		// The run holds what it came with, what the first step put out, and what the
		// one that waited did.
		if taken := setup.pool.Taken(); taken < inside*3*takes || taken > 64*megabyte {
			t.Errorf("%d MB are taken by %d runs whose input takes %d", taken>>20, inside, takes>>20)
		}
		time.Sleep(50 * time.Millisecond)
		return nil
	}
	time.Sleep(100 * time.Millisecond)
	if _, err := setup.service.SweepWaits(t.Context()); err != nil {
		t.Fatal(err)
	}
	setup.worksUntil(t, 3, queued, execution.StatusSucceeded)
	if most.Load() != 1 {
		t.Errorf("%d runs went on at once, and there is room for one", most.Load())
	}
	setup.idle(t)
}

// A run that was put back can be another worker's before the one that did so waits for
// its room. The room is told to nobody then, and the next that waits has it.
func TestRoomForARunThatBeganMeanwhileIsTheNextOnes(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	id := setup.save(t, chainOf("Large", "pause test.pause", "after test.little"))
	_, text := largeInput(30_000)
	// Each run says that it is in its step, and is let go on by the test.
	inside, goOn := make(chan struct{}), make(chan struct{})
	setup.between = func(context.Context) error {
		inside <- struct{}{}
		<-goOn
		return nil
	}
	var workers sync.WaitGroup
	work := func() {
		workers.Go(func() {
			if _, err := setup.service.RunOnce(t.Context()); err != nil {
				t.Errorf("RunOnce() error = %v", err)
			}
		})
	}
	first, second := setup.queueWith(t, id, text), setup.queueWith(t, id, text)
	work()
	<-inside
	setup.store.isBack = func(run string) {
		setup.store.isBack = nil
		if run != second {
			t.Errorf("run %s was put back, want the second", run)
		}
		goOn <- struct{}{}
		setup.until(t, first, ended)
		work()
		<-inside
	}
	if _, err := setup.service.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	third := setup.queueWith(t, id, text)
	if _, err := setup.service.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	if record := setup.read(t, third); record.Status != execution.StatusQueued {
		t.Fatalf("the third run is %s, and the second has the memory", record.Status)
	}
	setup.between = nil
	goOn <- struct{}{}
	workers.Wait()
	setup.worksUntil(t, 1, []string{second, third}, execution.StatusSucceeded)
	setup.idle(t)
}

// A run that was accepted waits in the queue when others have the memory that it
// starts with. No worker waits with it: the small runs behind it go ahead, and it
// starts as soon as there is room.
func TestAQueuedRunWithoutRoomGoesBackToTheQueue(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	id := setup.save(t, chainOf("Back", "after test.little"))
	_, text := largeInput(40_000)
	other := setup.pool.Account()
	other.Hold(50 * megabyte)
	large, small := setup.queueWith(t, id, text), setup.queueWith(t, id, json.RawMessage(`{"a":1}`))
	began := time.Now()
	setup.together(t, 1)
	if record := setup.read(t, small); record.Status != execution.StatusSucceeded || time.Since(began) > 10*time.Second {
		t.Errorf("the small run behind it is %s after %s", record.Status, time.Since(began))
	}
	record := setup.read(t, large)
	if record.Status != execution.StatusQueued || record.LeaseOwner != "" || len(record.NodeRuns) != 0 {
		t.Errorf("without room the large run is %s, held by %q, with %d steps and %s", record.Status, record.LeaseOwner, len(record.NodeRuns), record.Error)
	}
	// Nothing polls here: whoever gives memory back has the queue looked at again.
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	if err := setup.service.Start(ctx, 1); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	other.Close()
	for began := time.Now(); !ended(setup.read(t, large)) && time.Since(began) < 5*time.Second; {
		time.Sleep(5 * time.Millisecond)
	}
	if record := setup.read(t, large); record.Status != execution.StatusSucceeded {
		t.Errorf("with room it is %s with %s", record.Status, record.Error)
	}
	// One that needs more than there ever is fails, and says why.
	_, huge := largeInput(300_000)
	never := setup.queueWith(t, id, huge)
	for began := time.Now(); !ended(setup.read(t, never)) && time.Since(began) < 5*time.Second; {
		time.Sleep(5 * time.Millisecond)
	}
	if record := setup.read(t, never); record.Status != execution.StatusFailed || !strings.Contains(string(record.Error), runmemory.Setting) {
		t.Errorf("a run that never fits is %s with %s", record.Status, record.Error)
	}
}

// What a run asks for to save a step is what the step takes, also where its items
// are small and say more about where they come from than they hold. Half of that
// was asked for, and a server saved twice as many steps at once as fit.
func TestSavingManySmallItemsAsksForWhatTheyTake(t *testing.T) {
	setup := newLimited(t, 256*megabyte)
	setup.fillBytes = 100
	var checked atomic.Int64
	setup.store.saveRows = func(ctx context.Context, rows []execution.NodeRun) error {
		account := runmemory.From(ctx)
		takes := int64(0)
		for _, row := range rows {
			if len(row.Output) > megabyte {
				checked.Add(1)
			}
			takes += account.Saving(int64(len(row.Input)), int64(len(row.Output)))
		}
		if asked := setup.pool.Taken() - account.Data(); takes > megabyte && (asked < takes*95/100 || asked > takes*130/100) {
			t.Errorf("%d bytes are asked for to save %s, which takes %d", asked, rows[0].NodeID, takes)
		}
		return nil
	}
	record := setup.runManual(t, setup.save(t, chainOf("Small items", "rows test.fill 12000", "same test.same", "again kilasflow.noOp", "after test.little")), `{}`)
	if record.Status != execution.StatusSucceeded || checked.Load() < 3 {
		t.Fatalf("the run is %s with %s, and %d large steps were looked at", record.Status, record.Error, checked.Load())
	}
	setup.idle(t)
}
