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

// A poll is the most common loop in n8n templates: ask a service, and while
// the answer is not ready, wait and ask again. It does not close onto a Loop
// Over Items node, so until a loop could pass through a Wait every one of
// them was refused as a cycle. These run it with the real Wait and If nodes.

// pollCheck answers "pending" until its readyOn-th call, then "done", and
// numbers each answer so the test can tell which call reached the end.
type pollCheck struct {
	calls   int
	readyOn int
	inputs  []workflow.NodeInput
}

func (check *pollCheck) Execute(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
	check.calls++
	check.inputs = append(check.inputs, input)
	status := "pending"
	if check.readyOn > 0 && check.calls >= check.readyOn {
		status = "done"
	}
	return workflow.NodeOutput{{{JSON: map[string]any{"status": status, "attempt": float64(check.calls)}}}}, nil
}

type pollProbe struct {
	check      *pollCheck
	doneCalls  int
	doneInputs []workflow.NodeInput
}

// pollShape is where the loop's back edge is drawn. n8n templates use both.
type pollShape int

const (
	// checkFirst asks, and on "not ready" goes to the Wait, which leads back
	// to the check: the back edge closes onto the check, not the Wait.
	checkFirst pollShape = iota
	// waitFirst waits before every check, and "not ready" goes back to the
	// Wait itself.
	waitFirst
)

func savePoll(t *testing.T, ctx context.Context, db *database.DB, catalog *node.Registry, executors *engine.Registry, tenant repository.TenantScope, shape pollShape, waitParameters map[string]any, readyOn int) (string, *pollProbe) {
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
	link := func(id, source, port, target string) workflow.Connection {
		return workflow.Connection{ID: id, Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: source, Port: port},
			Target: workflow.Endpoint{NodeID: target, Port: "main"}}
	}
	connections := []workflow.Connection{
		link("c-ready", "ready", "true", "done"),
		link("c-check", "check", "main", "ready"),
	}
	switch shape {
	case checkFirst:
		connections = append(connections,
			link("c-start", "manual", "main", "check"),
			link("c-not-ready", "ready", "false", "wait"),
			link("c-again", "wait", "main", "check"))
	case waitFirst:
		connections = append(connections,
			link("c-start", "manual", "main", "wait"),
			link("c-then", "wait", "main", "check"),
			link("c-not-ready", "ready", "false", "wait"))
	}
	saved, err := repository.NewWorkflowStore(db.DB).SaveDraft(ctx, tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            "wf_poll", Name: "Poll until ready",
		Nodes: []workflow.Node{
			{ID: "manual", Name: "Manual", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "check", Name: "Check", Type: "test.poll", TypeVersion: workflow.V(1)},
			{ID: "ready", Name: "Ready?", Type: "kilasflow.if", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"conditions": []any{
					map[string]any{"field": "status", "operator": "equals", "value": "done"},
				}}},
			{ID: "wait", Name: "Wait", Type: nodes.WaitNodeType, TypeVersion: workflow.V(1), Parameters: waitParameters},
			{ID: "done", Name: "Done", Type: "test.done", TypeVersion: workflow.V(1)},
		},
		Connections: connections,
		Settings:    map[string]any{},
	})
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	return saved.ID, probe
}

func TestAPollThroughAWaitRunsUntilTheAnswerIsReady(t *testing.T) {
	for _, tc := range []struct {
		name  string
		shape pollShape
		// waits is how often the Wait paused: the check-first poll asks once
		// before its first wait, the wait-first poll waits before every ask.
		waits int
	}{
		{name: "back edge onto the check", shape: checkFirst, waits: 2},
		{name: "back edge onto the wait", shape: waitFirst, waits: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, db, store, catalog, executors, tenant := waitTestSetup(t)
			clock := newWaitClock()
			timers := &waitTimerStub{}
			workflowID, probe := savePoll(t, ctx, db, catalog, executors, tenant, tc.shape,
				map[string]any{"resume": "timeInterval", "amount": float64(2), "unit": "seconds"}, 3)

			queued, err := store.QueueManualLatest(ctx, tenant, workflowID, catalog, "", json.RawMessage(`{}`))
			if err != nil {
				t.Fatalf("QueueManualLatest() error = %v, want the poll accepted", err)
			}
			worker := waitTestServiceWithClock(t, store, catalog, executors, "worker-0", clock, timers)
			if worked, err := worker.RunOnce(ctx); err != nil || !worked {
				t.Fatalf("RunOnce(start) = (%v, %v), want (true, nil)", worked, err)
			}
			for pass := 1; pass <= tc.waits; pass++ {
				waiting, err := store.Get(ctx, tenant, queued.ID)
				if err != nil {
					t.Fatalf("Get(pass %d) error = %v", pass, err)
				}
				if waiting.Status != execution.StatusWaiting {
					t.Fatalf("pass %d: status = %q, want waiting at the Wait (error %s)", pass, waiting.Status, waiting.Error)
				}
				// The deadline is minted from the run's clock, which the test
				// moves: two seconds from the moment the Wait ran, every pass.
				waitFireDeadline(t, clock, timers, 2*time.Second)
				awaitExecutionStatus(t, store, tenant, queued.ID, execution.StatusQueued)
				// A fresh worker each time, so nothing of the loop survives in
				// process memory between passes.
				worker = waitTestServiceWithClock(t, store, catalog, executors, fmt.Sprintf("worker-%d", pass), clock, timers)
				if worked, err := worker.RunOnce(ctx); err != nil || !worked {
					t.Fatalf("RunOnce(pass %d) = (%v, %v), want (true, nil)", pass, worked, err)
				}
			}

			finished, err := store.Get(ctx, tenant, queued.ID)
			if err != nil {
				t.Fatalf("Get(finished) error = %v", err)
			}
			if finished.Status != execution.StatusSucceeded {
				t.Fatalf("status = %q, want succeeded once the answer is ready (error %s)", finished.Status, finished.Error)
			}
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
			// Every pass through the Wait is a row of its own, numbered in
			// order, and so is every check.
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
			if got := runIndexes["wait"]; len(got) != tc.waits || !ascending(got) {
				t.Errorf("wait run indexes = %v, want 0 to %d", got, tc.waits-1)
			}
			if got := runIndexes["check"]; len(got) != 3 || !ascending(got) {
				t.Errorf("check run indexes = %v, want 0 to 2", got)
			}
		})
	}
}

func ascending(indexes []int) bool {
	for position, index := range indexes {
		if index != position {
			return false
		}
	}
	return true
}

// A Wait of zero passes straight through, so a poll whose answer never comes
// would go round as fast as the machine allows. The cap ends it as a failure
// that says what happened and what to build instead.
func TestAPollThatNeverEndsStopsAtTheCap(t *testing.T) {
	restore := engine.SetMaxReentryRunsForTest(5)
	t.Cleanup(restore)
	ctx, db, store, catalog, executors, tenant := waitTestSetup(t)
	workflowID, probe := savePoll(t, ctx, db, catalog, executors, tenant, waitFirst,
		map[string]any{"resume": "timeInterval", "amount": float64(0), "unit": "seconds"}, 0)

	queued, err := store.QueueManualLatest(ctx, tenant, workflowID, catalog, "", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("QueueManualLatest() error = %v", err)
	}
	worker := waitTestService(t, store, catalog, executors, "worker-0")
	if worked, err := worker.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("RunOnce() = (%v, %v), want (true, nil)", worked, err)
	}
	awaitExecutionStatus(t, store, tenant, queued.ID, execution.StatusFailed)
	failed, err := store.Get(ctx, tenant, queued.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	var reported struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(failed.Error, &reported); err != nil {
		t.Fatalf("error %s does not decode: %v", failed.Error, err)
	}
	for _, want := range []string{`"Wait"`, "ran 5 times", "Schedule Trigger"} {
		if !strings.Contains(reported.Message, want) {
			t.Errorf("error = %q, want it to contain %s", reported.Message, want)
		}
	}
	if probe.check.calls != 5 {
		t.Errorf("the check ran %d times, want 5: once after each of the Wait's allowed runs", probe.check.calls)
	}
	if probe.doneCalls != 0 {
		t.Errorf("the ready branch ran %d times, want never", probe.doneCalls)
	}
	var waitRuns, waitFailures int
	for _, run := range failed.NodeRuns {
		if run.NodeID != "wait" {
			continue
		}
		switch run.Status {
		case execution.StatusSucceeded:
			waitRuns++
		case execution.StatusFailed:
			waitFailures++
			if run.RunIndex != 5 {
				t.Errorf("the refused run of the Wait has run index %d, want 5, after its five runs", run.RunIndex)
			}
		}
	}
	if waitRuns != 5 || waitFailures != 1 {
		t.Errorf("the Wait has %d succeeded and %d failed runs, want 5 and the one the cap refused", waitRuns, waitFailures)
	}
}

// The cap is per execution: a poll that ends within it is untouched, however
// close to the cap it comes.
func TestAPollThatEndsAtTheCapSucceeds(t *testing.T) {
	restore := engine.SetMaxReentryRunsForTest(5)
	t.Cleanup(restore)
	ctx, db, store, catalog, executors, tenant := waitTestSetup(t)
	workflowID, probe := savePoll(t, ctx, db, catalog, executors, tenant, waitFirst,
		map[string]any{"resume": "timeInterval", "amount": float64(0), "unit": "seconds"}, 5)

	queued, err := store.QueueManualLatest(ctx, tenant, workflowID, catalog, "", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("QueueManualLatest() error = %v", err)
	}
	worker := waitTestService(t, store, catalog, executors, "worker-0")
	if worked, err := worker.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("RunOnce() = (%v, %v), want (true, nil)", worked, err)
	}
	awaitExecutionStatus(t, store, tenant, queued.ID, execution.StatusSucceeded)
	if probe.check.calls != 5 || probe.doneCalls != 1 {
		t.Errorf("check ran %d times and the ready branch %d, want 5 and 1", probe.check.calls, probe.doneCalls)
	}
}
