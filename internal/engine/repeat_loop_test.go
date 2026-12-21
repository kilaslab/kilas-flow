package engine_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// A repeat is a loop with neither a Wait nor a Loop Over Items in it, which
// ends because a branch inside it leaves: retry the model until its answer
// passes a check, fetch the next page until there is none. n8n runs these, and
// they were refused as cycles. These run them with the real If node.

type repeatShape int

const (
	// retry asks, and on "not ready" asks again at once.
	retry repeatShape = iota
	// retryPerBatch is a retry inside a Loop Over Items body over three items,
	// one at a time: "ready" goes back to the loop for the next item.
	retryPerBatch
	// retryBetweenWaits is a retry inside a poll: it asks again at once after
	// an odd attempt and waits two seconds after an even one. It never ends:
	// the poll's cap ends it.
	retryBetweenWaits
)

type repeatOptions struct {
	shape   repeatShape
	readyOn int
}

func saveRepeat(t *testing.T, ctx context.Context, db *database.DB, catalog *node.Registry, executors *engine.Registry, tenant repository.TenantScope, options repeatOptions) (string, *pollProbe) {
	t.Helper()
	probe := &pollProbe{check: &pollCheck{readyOn: options.readyOn}}
	for id, executor := range map[string]engine.Executor{
		"test.poll":        probe.check,
		"test.passthrough": &waitPassthrough{calls: &probe.doneCalls, inputs: &probe.doneInputs},
	} {
		if err := executors.Register(id, executor); err != nil {
			t.Fatalf("Register(%q) error = %v", id, err)
		}
	}
	if err := catalog.Register(waitTestDefinition("test.poll", "test.poll")); err != nil {
		t.Fatalf("Register(poll) error = %v", err)
	}
	link := func(id, source, port, target string) workflow.Connection {
		return workflow.Connection{ID: id, Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: source, Port: port},
			Target: workflow.Endpoint{NodeID: target, Port: "main"}}
	}
	documentNodes := []workflow.Node{
		{ID: "manual", Name: "Manual", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
		{ID: "check", Name: "Check", Type: "test.poll", TypeVersion: workflow.V(1)},
		{ID: "done", Name: "Done", Type: "test.done", TypeVersion: workflow.V(1)},
		{ID: "ready", Name: "Ready?", Type: "kilasflow.if", TypeVersion: workflow.V(1),
			Parameters: map[string]any{"conditions": []any{
				map[string]any{"field": "status", "operator": "equals", "value": "done"},
			}}},
	}
	var connections []workflow.Connection
	switch options.shape {
	case retry:
		connections = append(connections,
			link("c-start", "manual", "main", "check"),
			link("c-check", "check", "main", "ready"),
			link("c-ready", "ready", "true", "done"),
			link("c-again", "ready", "false", "check"))
	case retryPerBatch:
		waitRegisterNumbered(t, catalog, executors, 3)
		documentNodes = append(documentNodes,
			workflow.Node{ID: "items", Name: "Items", Type: "test.items", TypeVersion: workflow.V(1)},
			workflow.Node{ID: "loop", Name: "Loop", Type: nodes.LoopNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"batchSize": float64(1), "maxIterations": float64(20)}})
		connections = append(connections,
			link("c-start", "manual", "main", "items"),
			link("c-items", "items", "main", "loop"),
			link("c-batch", "loop", "loop", "check"),
			link("c-check", "check", "main", "ready"),
			link("c-again", "ready", "false", "check"),
			link("c-next", "ready", "true", "loop"),
			link("c-all", "loop", "done", "done"))
	case retryBetweenWaits:
		documentNodes = append(documentNodes,
			workflow.Node{ID: "wait", Name: "Wait", Type: nodes.WaitNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"resume": "timeInterval", "amount": float64(2), "unit": "seconds"}},
			workflow.Node{ID: "odd", Name: "Odd attempt?", Type: "test.parity", TypeVersion: workflow.V(1)})
		registerParity(t, catalog, executors)
		connections = append(connections,
			link("c-start", "manual", "main", "wait"),
			link("c-then", "wait", "main", "check"),
			link("c-check", "check", "main", "ready"),
			link("c-ready", "ready", "true", "done"),
			link("c-not-ready", "ready", "false", "odd"),
			link("c-again", "odd", "odd", "check"),
			link("c-pause", "odd", "even", "wait"))
	}
	saved, err := repository.NewWorkflowStore(db.DB).SaveDraft(ctx, tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            "wf_repeat", Name: "Retry until ready",
		Nodes:       documentNodes,
		Connections: connections,
		Settings:    map[string]any{},
	})
	if err != nil {
		t.Fatalf("SaveDraft() error = %v, want the loop accepted", err)
	}
	return saved.ID, probe
}

// registerParity adds a router that sends an answer with an odd attempt
// number to its "odd" output and any other to "even".
func registerParity(t *testing.T, catalog *node.Registry, executors *engine.Registry) {
	t.Helper()
	parity := engine.ExecutorFunc(func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
		odd, even := []workflow.Item{}, []workflow.Item{}
		for _, item := range input["main"] {
			if attempt, _ := item.JSON["attempt"].(float64); int(attempt)%2 == 1 {
				odd = append(odd, item)
			} else {
				even = append(even, item)
			}
		}
		return workflow.NodeOutput{odd, even}, nil
	})
	if err := executors.Register("test.parity", parity); err != nil {
		t.Fatalf("Register(parity) error = %v", err)
	}
	definition := waitTestDefinition("test.parity", "test.parity")
	definition.Outputs = []workflow.Port{{Name: "odd", Kind: workflow.ConnectionMain}, {Name: "even", Kind: workflow.ConnectionMain}}
	if err := catalog.Register(definition); err != nil {
		t.Fatalf("Register(parity) error = %v", err)
	}
}

func runRepeatOnce(t *testing.T, options repeatOptions, want execution.Status) (execution.Record, *pollProbe) {
	t.Helper()
	ctx, db, store, catalog, executors, tenant := waitTestSetup(t)
	workflowID, probe := saveRepeat(t, ctx, db, catalog, executors, tenant, options)
	queued, err := store.QueueManualLatest(ctx, tenant, workflowID, catalog, "", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("QueueManualLatest() error = %v, want the loop accepted", err)
	}
	worker := waitTestService(t, store, catalog, executors, "worker-0")
	if worked, err := worker.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("RunOnce() = (%v, %v), want (true, nil)", worked, err)
	}
	awaitExecutionStatus(t, store, tenant, queued.ID, want)
	record, err := store.Get(ctx, tenant, queued.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	return record, probe
}

func wantRepeatCapFailure(t *testing.T, record execution.Record, node string, runs int) {
	t.Helper()
	message := capMessage(t, record)
	for _, want := range []string{fmt.Sprintf("%q", node), fmt.Sprintf("ran %d times in one execution", runs), "Loop Over Items"} {
		if !strings.Contains(message, want) {
			t.Errorf("error = %q, want it to contain %s", message, want)
		}
	}
}

func TestARetryLoopRunsUntilTheAnswerIsReady(t *testing.T) {
	finished, probe := runRepeatOnce(t, repeatOptions{shape: retry, readyOn: 3}, execution.StatusSucceeded)
	if probe.check.calls != 3 {
		t.Errorf("the check ran %d times, want 3: twice not ready, then ready", probe.check.calls)
	}
	if probe.doneCalls != 1 {
		t.Fatalf("the ready branch ran %d times, want once", probe.doneCalls)
	}
	items := probe.doneInputs[0]["main"]
	if len(items) != 1 || items[0].JSON["attempt"] != float64(3) || items[0].JSON["status"] != "done" {
		t.Errorf("the ready branch got %v, want the third check's ready answer alone", items)
	}
	// Each pass is a row of its own on both nodes of the loop, numbered in
	// order, and each check after the first was fed the answer before it.
	runIndexes := map[string][]int{}
	for _, run := range finished.NodeRuns {
		if run.Status == execution.StatusSkipped {
			continue
		}
		if run.Status != execution.StatusSucceeded {
			t.Errorf("%s run %d status = %q, want succeeded", run.NodeID, run.RunIndex, run.Status)
		}
		runIndexes[run.NodeID] = append(runIndexes[run.NodeID], run.RunIndex)
	}
	for _, nodeID := range []string{"check", "ready"} {
		if got := runIndexes[nodeID]; len(got) != 3 || !ascending(got) {
			t.Errorf("%s run indexes = %v, want 0 to 2", nodeID, got)
		}
	}
	for attempt, input := range probe.check.inputs[1:] {
		got := input["main"]
		if len(got) != 1 || got[0].JSON["attempt"] != float64(attempt+1) || got[0].JSON["status"] != "pending" {
			t.Errorf("check %d was fed %v, want answer %d, not ready", attempt+2, got, attempt+1)
		}
	}
}

// A condition that is never met would go round as fast as the machine allows.
// The cap ends it as a failure that names the node and what to do instead.
func TestARetryLoopThatNeverEndsStopsAtTheCap(t *testing.T) {
	t.Cleanup(engine.SetMaxPollPassesForTest(5))
	failed, probe := runRepeatOnce(t, repeatOptions{shape: retry}, execution.StatusFailed)
	wantRepeatCapFailure(t, failed, "Check", 5)
	if probe.check.calls != 5 {
		t.Errorf("the check ran %d times, want 5", probe.check.calls)
	}
	if probe.doneCalls != 0 {
		t.Errorf("the ready branch ran %d times, want never", probe.doneCalls)
	}
	var refused int
	for _, run := range failed.NodeRuns {
		if run.NodeID == "check" && run.Status == execution.StatusFailed {
			refused++
			if run.RunIndex != 5 {
				t.Errorf("the refused run of the check has run index %d, want 5", run.RunIndex)
			}
		}
	}
	if refused != 1 {
		t.Errorf("the check has %d refused runs, want the one the cap refused", refused)
	}
}

func TestARetryLoopThatEndsAtTheCapSucceeds(t *testing.T) {
	t.Cleanup(engine.SetMaxPollPassesForTest(5))
	_, probe := runRepeatOnce(t, repeatOptions{shape: retry, readyOn: 5}, execution.StatusSucceeded)
	if probe.check.calls != 5 || probe.doneCalls != 1 {
		t.Errorf("check ran %d times and the ready branch %d, want 5 and 1", probe.check.calls, probe.doneCalls)
	}
}

// Inside a Loop Over Items body the count starts afresh for every batch, so
// three items that need three tries each finish under a cap of five, and each
// item leaves the loop once.
func TestARetryInsideALoopCountsEachBatchAfresh(t *testing.T) {
	t.Cleanup(engine.SetMaxPollPassesForTest(5))
	_, probe := runRepeatOnce(t, repeatOptions{shape: retryPerBatch, readyOn: 3}, execution.StatusSucceeded)
	if probe.check.calls != 9 {
		t.Errorf("the check ran %d times, want three tries for each of three items", probe.check.calls)
	}
	if probe.doneCalls != 1 {
		t.Fatalf("the loop's done branch ran %d times, want once", probe.doneCalls)
	}
	if got := len(probe.doneInputs[0]["main"]); got != 3 {
		t.Errorf("the loop's done branch got %d items, want one ready answer per batch", got)
	}
}

// A retry inside a poll is counted afresh on every pass of the poll, the way
// it is for every batch of a Loop Over Items: each pass asks twice, so under a
// cap of three the retry never reaches its own cap, and the poll's own cap
// ends the run at its fourth pass, after six asks on four workers. Counted
// over the whole run instead, the retry would be refused on its fourth ask.
func TestARetryInsideAPollCountsEachPassAfresh(t *testing.T) {
	t.Cleanup(engine.SetMaxPollPassesForTest(3))
	ctx, db, store, catalog, executors, tenant := waitTestSetup(t)
	clock := newWaitClock()
	timers := &waitTimerStub{}
	workflowID, probe := saveRepeat(t, ctx, db, catalog, executors, tenant, repeatOptions{shape: retryBetweenWaits})
	queued, err := store.QueueManualLatest(ctx, tenant, workflowID, catalog, "", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("QueueManualLatest() error = %v", err)
	}
	worker := waitTestServiceWithClock(t, store, catalog, executors, "worker-0", clock, timers)
	if worked, err := worker.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("RunOnce(start) = (%v, %v), want (true, nil)", worked, err)
	}
	for pass := 1; pass <= 3; pass++ {
		awaitExecutionStatus(t, store, tenant, queued.ID, execution.StatusWaiting)
		waitFireDeadline(t, clock, timers, 2*time.Second)
		awaitExecutionStatus(t, store, tenant, queued.ID, execution.StatusQueued)
		worker = waitTestServiceWithClock(t, store, catalog, executors, fmt.Sprintf("worker-%d", pass), clock, timers)
		if worked, err := worker.RunOnce(ctx); err != nil || !worked {
			t.Fatalf("RunOnce(pass %d) = (%v, %v), want (true, nil)", pass, worked, err)
		}
	}
	awaitExecutionStatus(t, store, tenant, queued.ID, execution.StatusFailed)
	failed, err := store.Get(ctx, tenant, queued.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	wantCapFailure(t, failed, 3)
	if probe.check.calls != 6 {
		t.Errorf("the check ran %d times, want 6: twice on each of the poll's three passes", probe.check.calls)
	}
}

// saveRetryWorkflow saves a retry around the given extra nodes and wiring:
// manual → check → ready, ready's false branch back to check.
func saveRetryWorkflow(t *testing.T, ctx context.Context, db *database.DB, tenant repository.TenantScope, extra []workflow.Node, connections ...workflow.Connection) string {
	t.Helper()
	documentNodes := append([]workflow.Node{
		{ID: "manual", Name: "Manual", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
		{ID: "check", Name: "Check", Type: "test.poll", TypeVersion: workflow.V(1)},
	}, extra...)
	saved, err := repository.NewWorkflowStore(db.DB).SaveDraft(ctx, tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_retry_shape", Name: "Retry shape",
		Nodes: documentNodes, Connections: append([]workflow.Connection{
			repeatLink("c-start", "manual", "main", "check", "main"),
		}, connections...),
		Settings: map[string]any{},
	})
	if err != nil {
		t.Fatalf("SaveDraft() error = %v, want the loop accepted", err)
	}
	return saved.ID
}

func repeatLink(id, source, port, target, input string) workflow.Connection {
	return workflow.Connection{ID: id, Kind: workflow.ConnectionMain,
		Source: workflow.Endpoint{NodeID: source, Port: port},
		Target: workflow.Endpoint{NodeID: target, Port: input}}
}

func registerRetryProbe(t *testing.T, catalog *node.Registry, executors *engine.Registry, readyOn int) *pollProbe {
	t.Helper()
	probe := &pollProbe{check: &pollCheck{readyOn: readyOn}}
	for id, executor := range map[string]engine.Executor{
		"test.poll":        probe.check,
		"test.passthrough": &waitPassthrough{calls: &probe.doneCalls, inputs: &probe.doneInputs},
	} {
		if err := executors.Register(id, executor); err != nil {
			t.Fatalf("Register(%q) error = %v", id, err)
		}
	}
	if err := catalog.Register(waitTestDefinition("test.poll", "test.poll")); err != nil {
		t.Fatalf("Register(poll) error = %v", err)
	}
	return probe
}

func runRepeatQueued(t *testing.T, ctx context.Context, store *repository.GORMExecutionStore, catalog *node.Registry, executors *engine.Registry, tenant repository.TenantScope, workflowID string, want execution.Status) execution.Record {
	t.Helper()
	queued, err := store.QueueManualLatest(ctx, tenant, workflowID, catalog, "", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("QueueManualLatest() error = %v, want the loop accepted", err)
	}
	worker := waitTestService(t, store, catalog, executors, "worker-0")
	if worked, err := worker.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("RunOnce() = (%v, %v), want (true, nil)", worked, err)
	}
	awaitExecutionStatus(t, store, tenant, queued.ID, want)
	record, err := store.Get(ctx, tenant, queued.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	return record
}

// A Merge fed from inside a retry runs once the loop is over, on the last
// answer the loop's node gave. The last pass does not go back round, and that
// pass must not be taken for the node's output: the Merge would be handed
// nothing on that side and the run would succeed having dropped the answer.
func TestAMergeAfterARetryGetsTheLastAnswer(t *testing.T) {
	ctx, db, store, catalog, executors, tenant := waitTestSetup(t)
	probe := registerRetryProbe(t, catalog, executors, 3)
	workflowID := saveRetryWorkflow(t, ctx, db, tenant, []workflow.Node{
		{ID: "ready", Name: "Ready?", Type: "kilasflow.if", TypeVersion: workflow.V(1),
			Parameters: map[string]any{"conditions": []any{
				map[string]any{"field": "status", "operator": "equals", "value": "done"},
			}}},
		{ID: "other", Name: "Other", Type: "test.start", TypeVersion: workflow.V(1)},
		{ID: "merge", Name: "Merge", Type: "kilasflow.merge", TypeVersion: workflow.V(1),
			Parameters: map[string]any{"mode": "append"}},
		{ID: "done", Name: "Done", Type: "test.done", TypeVersion: workflow.V(1)},
	},
		repeatLink("c-check", "check", "main", "ready", "main"),
		repeatLink("c-again", "ready", "false", "check", "main"),
		repeatLink("c-answer", "check", "main", "merge", "input1"),
		repeatLink("c-other", "manual", "main", "other", "main"),
		repeatLink("c-other-in", "other", "main", "merge", "input2"),
		repeatLink("c-merged", "merge", "main", "done", "main"))
	runRepeatQueued(t, ctx, store, catalog, executors, tenant, workflowID, execution.StatusSucceeded)
	if probe.check.calls != 3 {
		t.Errorf("the check ran %d times, want 3", probe.check.calls)
	}
	// test.start and test.done share the passthrough probe: Other runs once,
	// and Done once with what the Merge put together.
	if probe.doneCalls != 2 {
		t.Fatalf("the passthrough nodes ran %d times, want Other and Done once each", probe.doneCalls)
	}
	merged := probe.doneInputs[1]["main"]
	answered := false
	for _, item := range merged {
		if item.JSON["attempt"] == float64(3) && item.JSON["status"] == "done" {
			answered = true
		}
	}
	if len(merged) != 2 || !answered {
		t.Errorf("Done got %v, want the third answer beside the other branch's item", merged)
	}
}

// A Loop Over Items the retry feeds on every pass runs a batch on every pass,
// and a batch starts afresh only the loops inside that Loop Over Items' body.
// The retry is not one of them, so it still stops at the cap.
func TestARetryThatFeedsALoopOverItemsStopsAtTheCap(t *testing.T) {
	t.Cleanup(engine.SetMaxPollPassesForTest(5))
	ctx, db, store, catalog, executors, tenant := waitTestSetup(t)
	probe := registerRetryProbe(t, catalog, executors, 0)
	workflowID := saveRetryWorkflow(t, ctx, db, tenant, []workflow.Node{
		{ID: "ready", Name: "Ready?", Type: "kilasflow.if", TypeVersion: workflow.V(1),
			Parameters: map[string]any{"conditions": []any{
				map[string]any{"field": "status", "operator": "equals", "value": "done"},
			}}},
		{ID: "loop", Name: "Loop", Type: nodes.LoopNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{"batchSize": float64(1), "maxIterations": float64(1000)}},
		{ID: "body", Name: "Body", Type: "test.mark", TypeVersion: workflow.V(1)},
		{ID: "done", Name: "Done", Type: "test.done", TypeVersion: workflow.V(1)},
	},
		// The answer is never ready, so the retry never ends by itself, and
		// every answer also goes on into the Loop Over Items.
		repeatLink("c-check", "check", "main", "ready", "main"),
		repeatLink("c-again", "ready", "false", "check", "main"),
		repeatLink("c-feed", "check", "main", "loop", "main"),
		repeatLink("c-batch", "loop", "loop", "body", "main"),
		repeatLink("c-next", "body", "main", "loop", "main"),
		repeatLink("c-all", "loop", "done", "done", "main"))
	failed := runRepeatQueued(t, ctx, store, catalog, executors, tenant, workflowID, execution.StatusFailed)
	wantRepeatCapFailure(t, failed, "Check", 5)
	if probe.check.calls != 5 {
		t.Errorf("the check ran %d times, want 5", probe.check.calls)
	}
}
