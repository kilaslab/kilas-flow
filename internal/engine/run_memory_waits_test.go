package engine_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/execution"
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
