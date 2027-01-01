package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// composition is everything a sub-workflow test needs: a migrated database, the
// two stores, and a service wired the way the composition root wires it.
type composition struct {
	executions *repository.GORMExecutionStore
	workflows  *repository.GORMWorkflowStore
	catalog    *node.Registry
	service    *engine.Service
	tenant     repository.TenantScope
}

func newComposition(t *testing.T) composition {
	t.Helper()
	return newCompositionWith(t, nil)
}

// newCompositionWith is newComposition with test steps beside the product's
// nodes: each one a node type with one item input and one item output, run by
// the executor given for it.
func newCompositionWith(t *testing.T, steps map[string]engine.ExecutorFunc) composition {
	t.Helper()
	return newCompositionWithFiles(t, steps, nil)
}

func newCompositionWithFiles(t *testing.T, steps map[string]engine.ExecutorFunc, files binary.Store) composition {
	t.Helper()
	ctx := context.Background()
	db, err := database.Open(ctx, config.Database{
		Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "composition.db"),
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	definitions := make([]node.Definition, 0, len(steps))
	for typeID := range steps {
		definitions = append(definitions, stepType(typeID, typeID))
	}
	catalog := testCatalog(t, definitions...)
	executors := withExecutors(t, steps)
	executionStore := repository.NewExecutionStore(db.DB)
	service, err := engine.NewService(engine.ServiceDeps{
		Executions: executionStore, Catalog: catalog,
		Runner: engine.NewRunner(executors), WorkerID: "test-worker",
		DefaultTimeout:         30 * time.Second,
		SubworkflowTriggerType: nodes.ExecuteWorkflowTriggerType, Binaries: files,
	})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	return composition{
		executions: executionStore, workflows: repository.NewWorkflowStore(db.DB),
		catalog: catalog, service: service, tenant: repository.TenantScope{ID: "tenant-a"},
	}
}

// activate saves and activates one workflow, returning its ID.
func (setup composition) activate(t *testing.T, tenant repository.TenantScope, document workflow.Document) string {
	t.Helper()
	stored, err := setup.workflows.SaveDraft(context.Background(), tenant, document)
	if err != nil {
		t.Fatalf("SaveDraft(%q) error = %v", document.Name, err)
	}
	if _, err := setup.workflows.Activate(context.Background(), tenant, stored.ID, setup.catalog); err != nil {
		t.Fatalf("Activate(%q) error = %v", document.Name, err)
	}
	return stored.ID
}

// subworkflow is a callable workflow that stamps a field on every item.
func subworkflow(name, stamp string) workflow.Document {
	return workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, Name: name,
		Nodes: []workflow.Node{
			{ID: "start", Name: "Called", Type: nodes.ExecuteWorkflowTriggerType, TypeVersion: workflow.V(1)},
			{ID: "set", Name: "Stamp", Type: "kilasflow.set", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"assignments": map[string]any{"stamp": stamp}}},
		},
		Connections: []workflow.Connection{{
			ID: "c1", Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: "start", Port: "main"},
			Target: workflow.Endpoint{NodeID: "set", Port: "main"},
		}},
		Settings: map[string]any{},
	}
}

// caller is a manual workflow whose one step calls another workflow.
func caller(name, targetID string, parameters map[string]any) workflow.Document {
	call := map[string]any{"workflowId": targetID}
	for key, value := range parameters {
		call[key] = value
	}
	return workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, Name: name,
		Nodes: []workflow.Node{
			{ID: "manual", Name: "Manual", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "call", Name: "Call", Type: nodes.ExecuteWorkflowNodeType, TypeVersion: workflow.V(1), Parameters: call},
		},
		Connections: []workflow.Connection{{
			ID: "c1", Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: "manual", Port: "main"},
			Target: workflow.Endpoint{NodeID: "call", Port: "main"},
		}},
		Settings: map[string]any{},
	}
}

// runManual queues and runs one workflow, returning its finished record.
func (setup composition) runManual(t *testing.T, workflowID string, input string) execution.Record {
	t.Helper()
	ctx := context.Background()
	queued, err := setup.executions.QueueManualLatest(ctx, setup.tenant, workflowID, setup.catalog, "", json.RawMessage(input))
	if err != nil {
		t.Fatalf("QueueManualLatest() error = %v", err)
	}
	if worked, err := setup.service.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("RunOnce() = (%v, %v), want the queued execution claimed", worked, err)
	}
	record, err := setup.executions.Get(ctx, setup.tenant, queued.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	return record
}

func TestASubWorkflowRunsAndReturnsItsItems(t *testing.T) {
	setup := newComposition(t)
	child := setup.activate(t, setup.tenant, subworkflow("Child", "stamped"))
	parent := setup.activate(t, setup.tenant, caller("Parent", child, nil))

	record := setup.runManual(t, parent, `{"customer":"Ada"}`)
	if record.Status != execution.StatusSucceeded {
		t.Fatalf("parent status = %s, error = %s", record.Status, record.Error)
	}

	// The call's own output is the sub-workflow's items, so the branch
	// continues with what the child produced.
	var outputs map[string][][]workflow.Item
	if err := json.Unmarshal(record.Output, &outputs); err != nil {
		t.Fatalf("decode parent output: %v", err)
	}
	items := outputs["call"]
	if len(items) != 1 || len(items[0]) != 1 || items[0][0].JSON["stamp"] != "stamped" {
		t.Fatalf("parent output = %#v, want the sub-workflow's stamped item", outputs)
	}

	// And the child has a record of its own, with the parent on it.
	page, err := setup.executions.List(context.Background(), setup.tenant, repository.ExecutionFilter{WorkflowID: child})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(page.Records) != 1 {
		t.Fatalf("child executions = %d, want one", len(page.Records))
	}
	if page.Records[0].ParentExecutionID != record.ID {
		t.Errorf("child parent = %q, want the calling execution %q", page.Records[0].ParentExecutionID, record.ID)
	}
	if page.Records[0].Trigger != execution.TriggerSubworkflow {
		t.Errorf("child trigger = %q, want %q", page.Records[0].Trigger, execution.TriggerSubworkflow)
	}
	if page.Records[0].Status != execution.StatusSucceeded {
		t.Errorf("child status = %q, want succeeded", page.Records[0].Status)
	}

	// The chain is walkable from the child, which is what an execution view
	// needs to show where a run came from.
	ancestors, err := setup.executions.Ancestry(context.Background(), setup.tenant, page.Records[0].ID)
	if err != nil {
		t.Fatalf("Ancestry() error = %v", err)
	}
	if len(ancestors) != 1 || ancestors[0].ID != record.ID {
		t.Errorf("ancestry = %#v, want the parent execution", ancestors)
	}
}

// A called workflow that ends in a Loop Over Items returns what left by done, though
// nothing is connected to it. It returned nothing, and the caller's branch ended.
func TestASubWorkflowThatEndsInALoopReturnsItsItems(t *testing.T) {
	setup := newComposition(t)
	document := subworkflow("Loops", "stamped")
	document.Nodes = append(document.Nodes, workflow.Node{ID: "loop", Name: "Loop", Type: nodes.LoopNodeType, TypeVersion: workflow.V(1)},
		codeStep("split", "Split", "return [{ json: { n: 1 } }, { json: { n: 2 } }]"))
	document.Connections = []workflow.Connection{
		mainEdge("c1", "start", "main", "split"), mainEdge("c2", "split", "main", "loop"),
		mainEdge("c3", "loop", "loop", "set"), mainEdge("c4", "set", "main", "loop"),
	}
	record := setup.runManual(t, setup.activate(t, setup.tenant, caller("Parent", setup.activate(t, setup.tenant, document), nil)), `{}`)
	var outputs map[string][][]workflow.Item
	if err := json.Unmarshal(record.Output, &outputs); err != nil {
		t.Fatalf("decode parent output: %v", err)
	}
	if items := outputs["call"]; len(items) != 1 || len(items[0]) != 2 || items[0][1].JSON["n"] != 2.0 || items[0][1].JSON["stamp"] != "stamped" {
		t.Fatalf("parent output = %s, %s, want both stamped items", record.Output, record.Error)
	}
}

// A server may have as few places for runs as its owner likes. Runs that each wait
// for the workflow they call fill them, and what they wait for works all the same.
func TestCallersThatFillEveryPlaceDoNotWaitForEachOther(t *testing.T) {
	const places = 2
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	var inside atomic.Int32
	both := make(chan struct{})
	setup := newCompositionWith(t, map[string]engine.ExecutorFunc{
		"test.meet": func(ctx context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			// Neither called workflow goes on before both callers wait.
			if inside.Add(1) == places {
				close(both)
			}
			select {
			case <-both:
				return workflow.NodeOutput{input["main"]}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	})
	document := subworkflow("Child", "x")
	document.Nodes[1] = workflow.Node{ID: "set", Name: "Meet", Type: "test.meet", TypeVersion: workflow.V(1)}
	parent := setup.activate(t, setup.tenant, caller("Parent", setup.activate(t, setup.tenant, document), nil))
	runs := make([]string, places)
	for index := range runs {
		queued, err := setup.executions.QueueManualLatest(ctx, setup.tenant, parent, setup.catalog, "", json.RawMessage(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		runs[index] = queued.ID
	}
	if err := setup.service.Start(ctx, places); err != nil {
		t.Fatal(err)
	}
	for _, id := range runs {
		for {
			record, err := setup.executions.Get(ctx, setup.tenant, id)
			if err != nil {
				t.Fatalf("the callers still wait: %v", err)
			}
			if record.Status == execution.StatusSucceeded {
				break
			}
			if record.Status == execution.StatusFailed {
				t.Fatalf("a caller failed: %s", record.Error)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
}

func TestFireAndForgetRunsTheChildAndPassesItsInputThrough(t *testing.T) {
	setup := newComposition(t)
	child := setup.activate(t, setup.tenant, subworkflow("Child", "stamped"))
	parent := setup.activate(t, setup.tenant, caller("Parent", child, map[string]any{"mode": "fireAndForget"}))

	record := setup.runManual(t, parent, `{"customer":"Ada"}`)
	if record.Status != execution.StatusSucceeded {
		t.Fatalf("parent status = %s, error = %s", record.Status, record.Error)
	}
	var outputs map[string][][]workflow.Item
	_ = json.Unmarshal(record.Output, &outputs)
	items := outputs["call"]
	// The incoming items pass through, so the branch continues with what it
	// had rather than with nothing.
	if len(items) != 1 || len(items[0]) != 1 || items[0][0].JSON["stamp"] != nil {
		t.Fatalf("parent output = %#v, want the incoming item unchanged", outputs)
	}
	if items[0][0].JSON["customer"] != "Ada" {
		t.Errorf("parent output = %#v, want the incoming item", items[0][0].JSON)
	}

	// It still ran to completion. "Fire and forget" is about the output, not
	// about whether the work happened.
	page, _ := setup.executions.List(context.Background(), setup.tenant, repository.ExecutionFilter{WorkflowID: child})
	if len(page.Records) != 1 || page.Records[0].Status != execution.StatusSucceeded {
		t.Fatalf("child executions = %#v, want one succeeded run", page.Records)
	}
}

// A background call hands the work to the queue. The caller goes on at once and
// does not learn how it ended; the run is one of its own, which says who
// started it.
func TestABackgroundCallIsARunOfItsOwn(t *testing.T) {
	ctx := context.Background()
	ran := make(chan string, 8)
	setup := newCompositionWith(t, map[string]engine.ExecutorFunc{
		"test.job": func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
			if request.Execution.CalledWorkflow() {
				return nil, errors.New("a background run may not wait as if it had a caller")
			}
			customer, _ := input["main"][0].JSON["customer"].(string)
			ran <- customer
			return nil, errors.New("the job broke")
		},
	})
	document := subworkflow("Job", "x")
	document.Nodes[1] = workflow.Node{ID: "set", Name: "Work", Type: "test.job", TypeVersion: workflow.V(1)}
	job := setup.activate(t, setup.tenant, document)
	parent := setup.activate(t, setup.tenant, caller("Shop", job, map[string]any{"mode": "background"}))

	record := setup.runManual(t, parent, `{"customer":"Ada"}`)
	if record.Status != execution.StatusSucceeded {
		t.Fatalf("caller = %s, %s: it must not learn that the job breaks", record.Status, record.Error)
	}
	if !strings.Contains(string(record.Output), "Ada") {
		t.Errorf("caller output = %s, want its own item passed on", record.Output)
	}
	if len(ran) != 0 {
		t.Fatal("the job ran inside the call")
	}
	queued := func() execution.Record {
		t.Helper()
		page, err := setup.executions.List(ctx, setup.tenant, repository.ExecutionFilter{WorkflowID: job})
		if err != nil || len(page.Records) != 1 {
			t.Fatalf("runs of the job = %v, %v, want 1", page.Records, err)
		}
		return page.Records[0]
	}
	if run := queued(); run.Status != execution.StatusQueued || run.Trigger != execution.TriggerSubworkflow || run.TriggerNodeID != "start" ||
		run.ParentExecutionID != "" || run.ActorKind != repository.ActorKindWorkflow || run.ActorID != record.ID || run.ActorLabel != "Shop" {
		t.Errorf("queued run = %+v", run)
	}
	if worked, err := setup.service.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("RunOnce() = %v, %v, want the job claimed", worked, err)
	}
	if run := queued(); run.Status != execution.StatusFailed || !strings.Contains(string(run.Error), "the job broke") || <-ran != "Ada" {
		t.Errorf("the job's run = %s, %s", run.Status, run.Error)
	}
}

// One run for each item, a test run's jobs are tests too, and what may not be
// called may not be queued.
func TestABackgroundCallKeepsTheRulesOfACall(t *testing.T) {
	ctx := context.Background()
	setup := newComposition(t)
	job := setup.activate(t, setup.tenant, subworkflow("Job", "done"))
	count := func(workflowID string) []execution.Record {
		t.Helper()
		page, err := setup.executions.List(ctx, setup.tenant, repository.ExecutionFilter{WorkflowID: workflowID})
		if err != nil {
			t.Fatal(err)
		}
		return page.Records
	}
	call := func(tenant, workflowID string, stack []string) error {
		_, err := setup.service.InvokeWorkflow(ctx, engine.ExecutionContext{ID: "exec_caller", TenantID: tenant, WorkflowID: "wf_gone", Stack: stack, Test: true},
			engine.WorkflowCall{WorkflowID: workflowID, Detach: true, Items: []workflow.Item{{JSON: map[string]any{"n": 1}}}})
		return err
	}
	if err := call(setup.tenant.ID, job, []string{"wf_gone"}); err != nil {
		t.Fatalf("InvokeWorkflow() error = %v", err)
	}
	runs := count(job)
	if len(runs) != 1 || runs[0].ActorLabel != "" {
		t.Fatalf("runs = %+v, want one, by a workflow that is gone", runs)
	}
	stored, err := setup.executions.Get(ctx, setup.tenant, runs[0].ID)
	if err != nil || !stored.Test {
		t.Errorf("the job of a test run is no test: %+v, %v", stored, err)
	}
	if err := call(setup.tenant.ID, job, []string{"wf_gone", job}); err == nil || !strings.Contains(err.Error(), "would repeat") {
		t.Errorf("a workflow queueing itself: %v", err)
	}
	if err := call("tenant-b", job, nil); !errors.Is(err, repository.ErrNotFound) {
		t.Errorf("another tenant's workflow: %v", err)
	}
	if _, err := setup.workflows.Deactivate(ctx, setup.tenant, job); err != nil {
		t.Fatal(err)
	}
	if err := call(setup.tenant.ID, job, nil); !errors.Is(err, repository.ErrNotFound) {
		t.Errorf("an inactive workflow: %v", err)
	}
	if got := count(job); len(got) != 1 {
		t.Errorf("refused calls left %d runs", len(got)-1)
	}
}

// What a run on staging starts is on its side too: a called workflow, the one
// that calls, one put in the queue, and the retry of that. It has no scope, for
// it uses what it names itself.
func TestWhatStagingStartsStaysOnItsSide(t *testing.T) {
	ctx := context.Background()
	var sides []bool
	setup := newCompositionWith(t, map[string]engine.ExecutorFunc{
		"test.side": func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
			if request.Execution.Staging != nil {
				t.Error("a called workflow has the caller's scope")
			}
			sides = append(sides, request.Execution.FromStaging)
			return workflow.NodeOutput{{input["main"][0]}}, nil
		},
	})
	look := subworkflow("Look", "x")
	look.Nodes[1] = workflow.Node{ID: "set", Name: "Look", Type: "test.side", TypeVersion: workflow.V(1)}
	inner := setup.activate(t, setup.tenant, look)
	middle := caller("Middle", inner, nil)
	middle.Nodes[0] = workflow.Node{ID: "manual", Name: "Called", Type: nodes.ExecuteWorkflowTriggerType, TypeVersion: workflow.V(1)}
	outer := setup.activate(t, setup.tenant, middle)
	for _, staging := range []bool{true, false} {
		for _, detach := range []bool{false, true} {
			sides = nil
			result, err := setup.service.InvokeWorkflow(ctx, engine.ExecutionContext{ID: fmt.Sprint("exec_", staging, detach), TenantID: setup.tenant.ID, WorkflowID: "wf_root", FromStaging: staging},
				engine.WorkflowCall{WorkflowID: outer, Detach: detach, Wait: !detach, Items: []workflow.Item{{JSON: map[string]any{"n": 1}}}})
			if err != nil {
				t.Fatal(err)
			}
			want := []bool{staging}
			if detach {
				if worked, err := setup.service.RunOnce(ctx); err != nil || !worked {
					t.Fatalf("RunOnce() = %v, %v", worked, err)
				}
				original, err := setup.executions.Get(ctx, setup.tenant, result.ExecutionID)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := setup.executions.QueueRetry(ctx, setup.tenant, original, repository.RetryOptions{}, setup.catalog); err != nil {
					t.Fatal(err)
				}
				if worked, err := setup.service.RunOnce(ctx); err != nil || !worked {
					t.Fatalf("RunOnce() of the retry = %v, %v", worked, err)
				}
				want = append(want, staging)
			}
			if !slices.Equal(sides, want) {
				t.Errorf("from staging %v, in the background %v: the sides seen = %v, want %v", staging, detach, sides, want)
			}
		}
	}
}

// A node that runs again in the same execution, after a crash or by Retry on
// Fail, finds what it already queued. Two items that are alike are still two
// jobs, and a second pass with something else in a place queues that.
func TestABackgroundCallMadeAgainStartsNothingNew(t *testing.T) {
	ctx := context.Background()
	setup := newComposition(t)
	job := setup.activate(t, setup.tenant, subworkflow("Job", "done"))
	call := func(callerID, key string, n int) string {
		t.Helper()
		result, err := setup.service.InvokeWorkflow(ctx, engine.ExecutionContext{ID: callerID, TenantID: setup.tenant.ID, WorkflowID: "wf_caller"},
			engine.WorkflowCall{WorkflowID: job, Detach: true, Key: key, Items: []workflow.Item{{JSON: map[string]any{"n": n}}}})
		if err != nil {
			t.Fatalf("InvokeWorkflow(%s, %s) error = %v", callerID, key, err)
		}
		return result.ExecutionID
	}
	first := call("exec_1", "call/0/0", 1)
	if again := call("exec_1", "call/0/0", 1); again != first {
		t.Errorf("the same call again = %s, want %s", again, first)
	}
	// The first was picked up meanwhile; it is still that run.
	if worked, err := setup.service.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("RunOnce() = %v, %v", worked, err)
	}
	if again := call("exec_1", "call/0/0", 1); again != first {
		t.Errorf("the same call after the job ran = %s, want %s", again, first)
	}
	ids := map[string]bool{
		first: true, call("exec_1", "call/0/1", 1): true, call("exec_1", "call/0/0", 2): true,
		call("exec_1", "call/1/0", 1): true, call("exec_2", "call/0/0", 1): true, call("exec_1", "", 1): true, call("exec_1", "", 1): true,
	}
	if len(ids) != 7 {
		t.Errorf("seven different calls gave %d runs", len(ids))
	}
	page, err := setup.executions.List(ctx, setup.tenant, repository.ExecutionFilter{WorkflowID: job})
	if err != nil || len(page.Records) != 7 {
		t.Errorf("stored runs = %d, %v, want 7", len(page.Records), err)
	}
}

// Nothing else bounds a workflow that queues a run for each of very many items,
// or two that keep queueing each other.
func TestABackgroundCallStopsAtTheTenantsQueueBound(t *testing.T) {
	ctx := context.Background()
	setup := newComposition(t)
	service, err := engine.NewService(engine.ServiceDeps{
		Executions: setup.executions, Catalog: setup.catalog, Runner: engine.NewRunner(withExecutors(t, nil)), WorkerID: "bounded",
		DefaultTimeout: 30 * time.Second, SubworkflowTriggerType: nodes.ExecuteWorkflowTriggerType, MaxQueuedPerTenant: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	job := setup.activate(t, setup.tenant, subworkflow("Job", "done"))
	call := func(item int) error {
		_, err := service.InvokeWorkflow(ctx, engine.ExecutionContext{ID: "exec_1", TenantID: setup.tenant.ID, WorkflowID: "wf_caller"},
			engine.WorkflowCall{WorkflowID: job, Detach: true, Key: fmt.Sprint(item), Items: []workflow.Item{{JSON: map[string]any{}}}})
		return err
	}
	for item := range 2 {
		if err := call(item); err != nil {
			t.Fatalf("call %d: %v", item, err)
		}
	}
	if err := call(2); !errors.Is(err, execution.ErrTenantQueueFull) {
		t.Fatalf("a call past the bound = %v, want ErrTenantQueueFull", err)
	}
	if worked, err := service.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("RunOnce() = %v, %v", worked, err)
	}
	if err := call(2); err != nil {
		t.Errorf("a call once there is room = %v", err)
	}
}

// The retry of a background run does what the run did: a node with pinned test
// data runs. As a manual run it replayed the pin and reported a success for work
// nobody did.
func TestARetryOfABackgroundRunRunsItsPinnedNodes(t *testing.T) {
	ctx := context.Background()
	var ran atomic.Int32
	setup := newCompositionWith(t, map[string]engine.ExecutorFunc{
		"test.job": func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			if ran.Add(1) == 1 {
				return nil, errors.New("the mail server is down")
			}
			return workflow.NodeOutput{input["main"]}, nil
		},
	})
	document := subworkflow("Job", "x")
	document.Nodes[1] = workflow.Node{ID: "set", Name: "Work", Type: "test.job", TypeVersion: workflow.V(1)}
	document.PinData = map[string][]workflow.Item{"Work": {{JSON: map[string]any{"pinned": true}}}}
	job := setup.activate(t, setup.tenant, document)
	queued, err := setup.service.InvokeWorkflow(ctx, engine.ExecutionContext{ID: "exec_1", TenantID: setup.tenant.ID, WorkflowID: "wf_caller"},
		engine.WorkflowCall{WorkflowID: job, Detach: true, Items: []workflow.Item{{JSON: map[string]any{"customer": "Ada"}}}})
	if err != nil {
		t.Fatal(err)
	}
	last := queued.ExecutionID
	for pass, want := range []execution.Status{execution.StatusFailed, execution.StatusSucceeded, execution.StatusSucceeded} {
		if worked, err := setup.service.RunOnce(ctx); err != nil || !worked {
			t.Fatalf("pass %d: RunOnce() = %v, %v", pass, worked, err)
		}
		record, err := setup.executions.Get(ctx, setup.tenant, last)
		if err != nil || record.Status != want || record.Trigger != execution.TriggerSubworkflow {
			t.Fatalf("pass %d: %s run %s (%s), %v, want a %s sub-workflow run", pass, record.Trigger, record.Status, record.Error, err, want)
		}
		if got := int(ran.Load()); got != pass+1 {
			t.Fatalf("pass %d: the pinned node ran %d times in all, want %d", pass, got, pass+1)
		}
		// A retry of the retry is one as well.
		retry, err := setup.executions.QueueRetry(ctx, setup.tenant, record, repository.RetryOptions{}, setup.catalog)
		if err != nil {
			t.Fatalf("pass %d: QueueRetry() error = %v", pass, err)
		}
		last = retry.ID
	}
}

// A called workflow ends at its own time limit. One that sets none is bounded by its
// caller alone.
func TestACalledWorkflowKeepsItsOwnTimeLimit(t *testing.T) {
	setup := newCompositionWith(t, map[string]engine.ExecutorFunc{
		"test.slow": func(ctx context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			select {
			case <-time.After(500 * time.Millisecond):
				return workflow.NodeOutput{input["main"]}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	})
	for _, limit := range []struct {
		seconds any
		want    execution.Status
	}{{0.05, execution.StatusFailed}, {nil, execution.StatusSucceeded}, {-1, execution.StatusSucceeded}, {20, execution.StatusSucceeded}} {
		name := fmt.Sprintf("Slow %v", limit.seconds)
		child := subworkflow(name, "stamped")
		child.Nodes[1] = workflow.Node{ID: "set", Name: "Slow", Type: "test.slow", TypeVersion: workflow.V(1)}
		if limit.seconds != nil {
			child.Settings[engine.ExecutionTimeoutSetting] = limit.seconds
		}
		called := setup.activate(t, setup.tenant, child)
		record := setup.runManual(t, setup.activate(t, setup.tenant, caller("Calls "+name, called, nil)), `{}`)
		if record.Status != limit.want {
			t.Errorf("with a limit of %v seconds the caller %s (%s), want %s", limit.seconds, record.Status, record.Error, limit.want)
		}
	}
}

// The files on the items go along, there and back, and each run has them as its own:
// what deletes the one leaves the other's.
func TestFilesGoWithTheItemsOfACall(t *testing.T) {
	for _, call := range []struct {
		name       string
		parameters map[string]any
		back       string
	}{
		{"all items", nil, "seen 1"},
		{"a call for each item", map[string]any{"itemsPerCall": "eachItem"}, "seen 0"},
		{"with fields of their own", map[string]any{"inputFields": map[string]any{"only": "this"}}, "seen 1"},
		{"in the background", map[string]any{"mode": "background"}, ""},
	} {
		t.Run(call.name, func(t *testing.T) {
			files, err := binary.NewFileStore(t.TempDir(), 1<<10)
			if err != nil {
				t.Fatal(err)
			}
			read := func(request engine.Request, file workflow.BinaryRef) string {
				body, _, err := request.Binaries.Get(file.ID)
				if err != nil {
					return err.Error()
				}
				defer func() { _ = body.Close() }()
				text, _ := io.ReadAll(body)
				return fmt.Sprintf("%s %s %d %s", file.FileName, file.MediaType, file.Size, text)
			}
			var inCall, back []string
			var setup composition
			setup = newCompositionWithFiles(t, map[string]engine.ExecutorFunc{
				"test.make": func(_ context.Context, _ workflow.IRNode, _ workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
					items := []workflow.Item{{JSON: map[string]any{"item": 0}}, {JSON: map[string]any{"item": 1}}}
					for index := range items {
						file, err := request.Binaries.Put(fmt.Sprintf("%d.txt", index), "text/plain", strings.NewReader(fmt.Sprintf("file %d", index)))
						if err != nil {
							return nil, err
						}
						items[index].Binary = map[string]workflow.BinaryRef{"data": file}
					}
					return workflow.NodeOutput{items}, nil
				},
				"test.read": func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
					items := input["main"]
					for index := range items {
						inCall = append(inCall, read(request, items[index].Binary["data"]))
						own, err := request.Binaries.Put("own.txt", "text/plain", strings.NewReader(fmt.Sprintf("seen %d", index)))
						if err != nil {
							return nil, err
						}
						items[index].Binary = map[string]workflow.BinaryRef{"data": items[index].Binary["data"], "own": own}
					}
					return workflow.NodeOutput{items}, nil
				},
				"test.after": func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
					// The called run goes, and takes nothing that was handed back.
					page, err := setup.executions.List(context.Background(), repository.TenantScope{ID: request.Execution.TenantID}, repository.ExecutionFilter{})
					if err != nil {
						return nil, err
					}
					for _, record := range page.Records {
						if record.ParentExecutionID != "" {
							if err := files.DeleteExecution(binary.Scope{TenantID: record.TenantID, ExecutionID: record.ID}); err != nil {
								return nil, err
							}
						}
					}
					for _, item := range input["main"] {
						back = append(back, read(request, item.Binary["data"]))
						if own, has := item.Binary["own"]; has {
							back = append(back, read(request, own))
						}
					}
					return workflow.NodeOutput{input["main"]}, nil
				},
			}, files)
			child := subworkflow("Reads files", "")
			child.Nodes[1] = workflow.Node{ID: "set", Name: "Read", Type: "test.read", TypeVersion: workflow.V(1)}
			parent := caller("Hands files over", setup.activate(t, setup.tenant, child), call.parameters)
			parent.Nodes = append(parent.Nodes, workflow.Node{ID: "make", Name: "Make", Type: "test.make", TypeVersion: workflow.V(1)},
				workflow.Node{ID: "after", Name: "After", Type: "test.after", TypeVersion: workflow.V(1)})
			parent.Connections = []workflow.Connection{mainEdge("c1", "manual", "main", "make"), mainEdge("c2", "make", "main", "call"), mainEdge("c3", "call", "main", "after")}
			record := setup.runManual(t, setup.activate(t, setup.tenant, parent), `{}`)
			if record.Status != execution.StatusSucceeded {
				t.Fatalf("the caller %s: %s", record.Status, record.Error)
			}
			want := []string{"0.txt text/plain 6 file 0", "1.txt text/plain 6 file 1"}
			wantBack := want
			if call.back == "" {
				// The caller is gone before the background run begins.
				if err := files.DeleteExecution(binary.Scope{TenantID: record.TenantID, ExecutionID: record.ID}); err != nil {
					t.Fatal(err)
				}
				if worked, err := setup.service.RunOnce(context.Background()); err != nil || !worked {
					t.Fatalf("RunOnce() = %v, %v, want the background run", worked, err)
				}
			} else {
				wantBack = []string{want[0], "own.txt text/plain 6 seen 0", want[1], "own.txt text/plain 6 " + call.back}
			}
			if !slices.Equal(inCall, want) {
				t.Errorf("the called workflow reads %q, want %q", inCall, want)
			}
			if !slices.Equal(back, wantBack) {
				t.Errorf("the caller goes on with %q, want %q", back, wantBack)
			}
			if held, err := files.Held(time.Now().Add(time.Hour)); err != nil || len(held) != 0 {
				t.Errorf("still marked as without a run: %v, %v", held, err)
			}
		})
	}
}

// A caller that runs again after a crash makes its files anew. The background run it
// started with the first ones is still the one it asks for.
func TestABackgroundCallWithNewFilesStartsNothingNew(t *testing.T) {
	files, err := binary.NewFileStore(t.TempDir(), 1<<10)
	if err != nil {
		t.Fatal(err)
	}
	setup := newCompositionWithFiles(t, nil, files)
	child := setup.activate(t, setup.tenant, subworkflow("Child", "stamped"))
	started := map[string]bool{}
	for _, text := range []string{"same", "same", "longer"} {
		file, err := files.Put(binary.Scope{TenantID: setup.tenant.ID, ExecutionID: "exec_caller"}, "a.txt", "text/plain", strings.NewReader(text))
		if err != nil {
			t.Fatal(err)
		}
		result, err := setup.service.InvokeWorkflow(context.Background(), engine.ExecutionContext{ID: "exec_caller", TenantID: setup.tenant.ID, WorkflowID: "wf_caller"},
			engine.WorkflowCall{WorkflowID: child, Detach: true, Key: "call/0/0", Items: []workflow.Item{{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": file}}}})
		if err != nil {
			t.Fatal(err)
		}
		started[result.ExecutionID] = true
	}
	if len(started) != 2 {
		t.Errorf("three calls, two of them the same, started %d runs, want 2", len(started))
	}
}

// A file that has no name or no ID, as a script or a pinned item can have it, is left
// out. The call still runs.
func TestACallLeavesOutWhatIsNoFile(t *testing.T) {
	files, err := binary.NewFileStore(t.TempDir(), 1<<10)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	setup := newCompositionWithFiles(t, map[string]engine.ExecutorFunc{
		"test.make": func(_ context.Context, _ workflow.IRNode, _ workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
			file, err := request.Binaries.Put("a.txt", "text/plain", strings.NewReader("a"))
			return workflow.NodeOutput{{{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"": file, "data": file, "pinned": {FileName: "b.txt"}}}}}, err
		},
		"test.read": func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			got = append(got, slices.Sorted(maps.Keys(input["main"][0].Binary))...)
			return workflow.NodeOutput{input["main"]}, nil
		},
	}, files)
	child := subworkflow("Reads files", "")
	child.Nodes[1] = workflow.Node{ID: "set", Name: "Read", Type: "test.read", TypeVersion: workflow.V(1)}
	parent := caller("Hands files over", setup.activate(t, setup.tenant, child), nil)
	parent.Nodes = append(parent.Nodes, workflow.Node{ID: "make", Name: "Make", Type: "test.make", TypeVersion: workflow.V(1)})
	parent.Connections = []workflow.Connection{mainEdge("c1", "manual", "main", "make"), mainEdge("c2", "make", "main", "call")}
	if record := setup.runManual(t, setup.activate(t, setup.tenant, parent), `{}`); record.Status != execution.StatusSucceeded {
		t.Fatalf("the caller %s: %s", record.Status, record.Error)
	}
	if !slices.Equal(got, []string{"data"}) {
		t.Errorf("the called workflow has the files %q, want only data", got)
	}
}

// sharesOne is a store with room for one more file.
type sharesOne struct {
	binary.Store
	shared int
}

func (store *sharesOne) Share(from binary.Scope, id string, to binary.Scope) error {
	if store.shared++; store.shared > 1 {
		return syscall.ENOSPC
	}
	return store.Store.Share(from, id, to)
}

// Files that could not all be handed over are deleted at once, unless the run may be one
// that a call before this one started.
func TestACallThatCannotHandOverItsFilesKeepsNone(t *testing.T) {
	for _, detach := range []bool{false, true} {
		files, err := binary.NewFileStore(t.TempDir(), 1<<10)
		if err != nil {
			t.Fatal(err)
		}
		setup := newCompositionWithFiles(t, nil, &sharesOne{Store: files})
		child := setup.activate(t, setup.tenant, subworkflow("Child", "stamped"))
		items := []workflow.Item{{JSON: map[string]any{}}, {JSON: map[string]any{}}}
		for index := range items {
			file, err := files.Put(binary.Scope{TenantID: setup.tenant.ID, ExecutionID: "exec_caller"}, "a.txt", "text/plain", strings.NewReader("a"))
			if err != nil {
				t.Fatal(err)
			}
			items[index].Binary = map[string]workflow.BinaryRef{"data": file}
		}
		_, err = setup.service.InvokeWorkflow(context.Background(), engine.ExecutionContext{ID: "exec_caller", TenantID: setup.tenant.ID, WorkflowID: "wf_caller"},
			engine.WorkflowCall{WorkflowID: child, Wait: !detach, Detach: detach, Key: "call/0/0", Items: items})
		if !errors.Is(err, syscall.ENOSPC) {
			t.Fatalf("the call = %v, want that the disk is full", err)
		}
		held, err := files.Held(time.Now().Add(time.Hour))
		if err != nil || len(held) > 0 != detach {
			t.Errorf("in the background %v: left for the sweep %v, %v", detach, held, err)
		}
	}
}

func TestASelfCallingWorkflowIsRefusedRatherThanSurvived(t *testing.T) {
	setup := newComposition(t)

	// A workflow that calls itself. Without the call stack this recurses until
	// something else stops it — and with an inline runtime, "something else" is
	// the goroutine stack or the worker pool, neither of which produces an
	// error anyone can read.
	stored, err := setup.workflows.SaveDraft(context.Background(), setup.tenant,
		caller("Ouroboros", "placeholder", nil))
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	document := caller("Ouroboros", stored.ID, nil)
	document.ID = stored.ID
	if _, err := setup.workflows.SaveDraft(context.Background(), setup.tenant, document); err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	if _, err := setup.workflows.Activate(context.Background(), setup.tenant, stored.ID, setup.catalog); err != nil {
		t.Fatalf("Activate() error = %v", err)
	}

	record := setup.runManual(t, stored.ID, `{}`)
	if record.Status != execution.StatusFailed {
		t.Fatalf("status = %s, want a failure rather than a hang", record.Status)
	}
	// The cycle is named, so the author can see which call to remove.
	if !strings.Contains(string(record.Error), "would repeat workflow") {
		t.Errorf("error = %s, want the cycle named", record.Error)
	}
	// No child ran at all. The stack already contains this workflow when the
	// call is made, so the very first recursion is refused — nothing was
	// started and then abandoned, and the worker pool was never at risk.
	page, _ := setup.executions.List(context.Background(), setup.tenant, repository.ExecutionFilter{WorkflowID: stored.ID})
	if len(page.Records) != 1 {
		t.Errorf("executions = %d, want only the run the user started", len(page.Records))
	}
}

func TestAMutualRecursionIsRefusedAtTheSecondVisit(t *testing.T) {
	setup := newComposition(t)

	// A → B → A. A depth counter alone would let this run all the way to the
	// limit and spend the whole budget before failing; the stack refuses the
	// second A immediately.
	first, err := setup.workflows.SaveDraft(context.Background(), setup.tenant, caller("A", "placeholder", nil))
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	second := setup.activate(t, setup.tenant, caller("B", first.ID, nil))
	document := caller("A", second, nil)
	document.ID = first.ID
	if _, err := setup.workflows.SaveDraft(context.Background(), setup.tenant, document); err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	if _, err := setup.workflows.Activate(context.Background(), setup.tenant, first.ID, setup.catalog); err != nil {
		t.Fatalf("Activate() error = %v", err)
	}

	record := setup.runManual(t, first.ID, `{}`)
	if record.Status != execution.StatusFailed {
		t.Fatalf("status = %s, want a failure", record.Status)
	}
	if !strings.Contains(string(record.Error), "would repeat workflow") {
		t.Errorf("error = %s, want the cycle named", record.Error)
	}
}

func TestASubWorkflowCannotReachAnotherTenant(t *testing.T) {
	setup := newComposition(t)
	other := repository.TenantScope{ID: "tenant-b"}

	// The second tenant's workflow exists and is active. Naming its ID from the
	// first tenant must not reach it: the tenant clause is the boundary, so the
	// ID simply does not exist over here.
	foreign := setup.activate(t, other, subworkflow("Someone else's", "leaked"))
	parent := setup.activate(t, setup.tenant, caller("Parent", foreign, nil))

	record := setup.runManual(t, parent, `{}`)
	if record.Status != execution.StatusFailed {
		t.Fatalf("status = %s, want a refusal", record.Status)
	}
	if strings.Contains(string(record.Error), "leaked") {
		t.Fatalf("the other tenant's workflow ran: %s", record.Error)
	}
	page, _ := setup.executions.List(context.Background(), other, repository.ExecutionFilter{WorkflowID: foreign})
	if len(page.Records) != 0 {
		t.Errorf("the other tenant's workflow ran %d times", len(page.Records))
	}
}

func TestAnInactiveSubWorkflowIsRefusedWithAReason(t *testing.T) {
	setup := newComposition(t)
	// A run is pinned to an immutable revision, and the active one is the only
	// revision this server treats as the one that runs.
	draft, err := setup.workflows.SaveDraft(context.Background(), setup.tenant, subworkflow("Never activated", "x"))
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	parent := setup.activate(t, setup.tenant, caller("Parent", draft.ID, nil))

	record := setup.runManual(t, parent, `{}`)
	if record.Status != execution.StatusFailed {
		t.Fatalf("status = %s, want a refusal", record.Status)
	}
	if !strings.Contains(string(record.Error), "is not active") {
		t.Errorf("error = %s, want the activation requirement named", record.Error)
	}
}

// keptOnly is an IF condition passing the items marked keep=yes. A child that
// ends in it returns its items in another order than it made them: the kept
// ones from the true port first, then the rest from the false port.
var keptOnly = []any{map[string]any{"field": "keep", "operator": "equals", "value": "yes"}}

// lineageComposition is a composition with the steps the sub-workflow lineage
// tests are built from. Fan makes x0, x1 and x2 from each item, the first one
// not kept, and copies the item's p onto all three. Parent fan makes p0, p1 and
// p2. Copy rebuilds each item and leaves its lineage to the runner. Probe
// tallies what probe reads for each item it is sent, against label of the item.
func lineageComposition(t *testing.T, probe string, label func(workflow.Item) string, tally *pairingTally) composition {
	t.Helper()
	return newCompositionWith(t, map[string]engine.ExecutorFunc{
		"test.fanOut": func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			var out []workflow.Item
			for _, item := range input["main"] {
				for index, keep := range []string{"no", "yes", "yes"} {
					out = append(out, workflow.Item{JSON: map[string]any{"u": fmt.Sprintf("x%d", index), "keep": keep, "p": item.JSON["p"]}})
				}
			}
			return workflow.NodeOutput{out}, nil
		},
		"test.parentFan": func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
			return workflow.NodeOutput{{{JSON: map[string]any{"p": "p0"}}, {JSON: map[string]any{"p": "p1"}}, {JSON: map[string]any{"p": "p2"}}}}, nil
		},
		"test.copy":  copyWithoutLineage,
		"test.probe": tallyProbe(probe, label, tally),
	})
}

// TestDollarItemAfterASubWorkflowReadsTheCallNotAChildNodeOfTheSameID covers a
// child node that shares its ID with the node calling it.
//
// Node IDs are unique within a workflow, not across workflows: Duplicate keeps
// every one, the n8n importer falls back to `n8n-<index>`, and a document
// written through the API or the CLI uses readable ones. The child's Fan made
// three items, so the child's runner stamped them lost under "call" with each
// one's index, and its IF then handed them back in another order. Returned with
// those stamps, the caller took them for its own Execute Workflow node's, and
// `$('Call').item` read the call's output by the child's indices: x1 read x2,
// x2 read x0 and x0 read x1. A child's lineage names the nodes of the run that
// wrote it, so it ends at the call, and the caller's runner stamps the call's
// own count change: each item then pairs with itself.
func TestDollarItemAfterASubWorkflowReadsTheCallNotAChildNodeOfTheSameID(t *testing.T) {
	var tally pairingTally
	setup := lineageComposition(t, "{{ $('Call').item.json.u }}",
		func(item workflow.Item) string { return fmt.Sprint(item.JSON["u"]) }, &tally)
	child := setup.activate(t, setup.tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, Name: "Child",
		Nodes: []workflow.Node{
			{ID: "start", Name: "Called", Type: nodes.ExecuteWorkflowTriggerType, TypeVersion: workflow.V(1)},
			{ID: "call", Name: "Fan", Type: "test.fanOut", TypeVersion: workflow.V(1)},
			{ID: "if", Name: "IF", Type: "kilasflow.if", TypeVersion: workflow.V(1), Parameters: map[string]any{"conditions": keptOnly}},
		},
		Connections: []workflow.Connection{mainEdge("c1", "start", "main", "call"), mainEdge("c2", "call", "main", "if")},
		Settings:    map[string]any{},
	})
	parent := setup.activate(t, setup.tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, Name: "Parent",
		Nodes: []workflow.Node{
			{ID: "manual", Name: "Manual", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "call", Name: "Call", Type: nodes.ExecuteWorkflowNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"workflowId": child}},
			{ID: "after", Name: "After", Type: "test.copy", TypeVersion: workflow.V(1)},
			{ID: "probe", Name: "Probe", Type: "test.probe", TypeVersion: workflow.V(1)},
		},
		Connections: []workflow.Connection{
			mainEdge("c1", "manual", "main", "call"),
			mainEdge("c2", "call", "main", "after"),
			mainEdge("c3", "after", "main", "probe"),
		},
		Settings: map[string]any{},
	})

	record := setup.runManual(t, parent, `{}`)
	if record.Status != execution.StatusSucceeded {
		t.Fatalf("parent status = %s, error = %s", record.Status, record.Error)
	}
	if len(tally.wrong) > 0 {
		t.Errorf("$('Call').item read the child's lineage: %s", strings.Join(tally.wrong, "; "))
	}
	if got, want := strings.Join(tally.paired, ","), "x1,x2,x0"; got != want || tally.refused != 0 {
		t.Errorf("$('Call').item paired [%s] and refused %d, want [%s] and none refused: the call made each of them", got, tally.refused, want)
	}
}

// TestDollarItemDoesNotReadAChildsLineageUnderAParentNodesID covers a child that
// hands back exact pointers rather than lost stamps.
//
// The child's Copy turned Fan's lost stamps into pointers at Fan's items, and
// the caller has a count-changing node of its own under the same ID. Returned
// with those pointers, every call's items named "fan", so `$('Parent fan').item`
// read the caller's Parent fan by the child's indices, whichever item had made
// the call: six of the nine read another call's item. The Execute Workflow node
// made nine items from three, and says itself which item each call was for.
func TestDollarItemDoesNotReadAChildsLineageUnderAParentNodesID(t *testing.T) {
	var tally pairingTally
	setup := lineageComposition(t, "{{ $('Parent fan').item.json.p }}",
		func(item workflow.Item) string { return fmt.Sprint(item.JSON["p"]) }, &tally)
	child := setup.activate(t, setup.tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, Name: "Child",
		Nodes: []workflow.Node{
			{ID: "start", Name: "Called", Type: nodes.ExecuteWorkflowTriggerType, TypeVersion: workflow.V(1)},
			{ID: "fan", Name: "Fan", Type: "test.fanOut", TypeVersion: workflow.V(1)},
			{ID: "copy", Name: "Copy", Type: "test.copy", TypeVersion: workflow.V(1)},
			{ID: "if", Name: "IF", Type: "kilasflow.if", TypeVersion: workflow.V(1), Parameters: map[string]any{"conditions": keptOnly}},
		},
		Connections: []workflow.Connection{
			mainEdge("c1", "start", "main", "fan"),
			mainEdge("c2", "fan", "main", "copy"),
			mainEdge("c3", "copy", "main", "if"),
		},
		Settings: map[string]any{},
	})
	parent := setup.activate(t, setup.tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, Name: "Parent",
		Nodes: []workflow.Node{
			{ID: "manual", Name: "Manual", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "fan", Name: "Parent fan", Type: "test.parentFan", TypeVersion: workflow.V(1)},
			{ID: "call", Name: "Call", Type: nodes.ExecuteWorkflowNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"workflowId": child, "itemsPerCall": "eachItem"}},
			{ID: "probe", Name: "Probe", Type: "test.probe", TypeVersion: workflow.V(1)},
		},
		Connections: []workflow.Connection{
			mainEdge("c1", "manual", "main", "fan"),
			mainEdge("c2", "fan", "main", "call"),
			mainEdge("c3", "call", "main", "probe"),
		},
		Settings: map[string]any{},
	})

	record := setup.runManual(t, parent, `{}`)
	if record.Status != execution.StatusSucceeded {
		t.Fatalf("parent status = %s, error = %s", record.Status, record.Error)
	}
	if len(tally.wrong) > 0 {
		t.Errorf("$('Parent fan').item read another call's item: %s", strings.Join(tally.wrong, "; "))
	}
	if got, want := strings.Join(tally.paired, ","), "p0,p0,p0,p1,p1,p1,p2,p2,p2"; got != want || tally.refused != 0 {
		t.Errorf("$('Parent fan').item paired [%s] and refused %d, want [%s] and none refused", got, tally.refused, want)
	}
}

// TestACallerCanReadATargetsInputsAndTellALookupFailureFromAFailedRun covers
// what an agent's Workflow Tool needs from the runtime: the trigger a target
// starts from, so the inputs it declares can be offered to the model, and a
// failed call it can word by cause. A target that could not be found is the
// author's to fix; a target that ran and failed is the model's to retry with
// other arguments, so it carries the child's own error.
func TestACallerCanReadATargetsInputsAndTellALookupFailureFromAFailedRun(t *testing.T) {
	var targets struct{ failing, inactive string }
	var describer engine.WorkflowDescriber
	var trigger workflow.Node
	var found bool
	var describeErr, describeInactiveErr, runErr, lookupErr error
	setup := newCompositionWith(t, map[string]engine.ExecutorFunc{
		"test.fail": func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
			return nil, errors.New("the JSON body is not a valid object")
		},
		"test.call": func(ctx context.Context, _ workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
			describer, _ = request.Workflows.(engine.WorkflowDescriber)
			if describer != nil {
				trigger, found, describeErr = describer.SubworkflowTrigger(ctx, request.Execution, targets.failing)
				_, _, describeInactiveErr = describer.SubworkflowTrigger(ctx, request.Execution, targets.inactive)
			}
			_, runErr = request.Workflows.InvokeWorkflow(ctx, request.Execution, engine.WorkflowCall{
				WorkflowID: targets.failing, Items: []workflow.Item{{JSON: map[string]any{"temperature": 37}}}, Wait: true,
			})
			_, lookupErr = request.Workflows.InvokeWorkflow(ctx, request.Execution, engine.WorkflowCall{
				WorkflowID: targets.inactive, Items: []workflow.Item{{JSON: map[string]any{}}}, Wait: true,
			})
			return workflow.NodeOutput{input["main"]}, nil
		},
	})
	targets.failing = setup.activate(t, setup.tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, Name: "Celsius",
		Nodes: []workflow.Node{
			{ID: "start", Name: "Called", Type: nodes.ExecuteWorkflowTriggerType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"inputSource": "fields", "workflowInputs": map[string]any{"values": []any{
					map[string]any{"name": "tempC", "type": "number"},
				}}}},
			{ID: "fail", Name: "Compute", Type: "test.fail", TypeVersion: workflow.V(1)},
		},
		Connections: []workflow.Connection{mainEdge("c1", "start", "main", "fail")},
		Settings:    map[string]any{},
	})
	draft, err := setup.workflows.SaveDraft(context.Background(), setup.tenant, subworkflow("Never activated", "x"))
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	targets.inactive = draft.ID
	parent := setup.activate(t, setup.tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, Name: "Parent",
		Nodes: []workflow.Node{
			{ID: "manual", Name: "Manual", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "call", Name: "Call", Type: "test.call", TypeVersion: workflow.V(1)},
		},
		Connections: []workflow.Connection{mainEdge("c1", "manual", "main", "call")},
		Settings:    map[string]any{},
	})

	if record := setup.runManual(t, parent, `{}`); record.Status != execution.StatusSucceeded {
		t.Fatalf("parent status = %s, error = %s", record.Status, record.Error)
	}

	if describer == nil {
		t.Fatal("the runtime's invoker cannot describe a target")
	}
	if describeErr != nil || !found || trigger.ID != "start" {
		t.Fatalf("SubworkflowTrigger() = (%#v, %v, %v), want the target's own trigger", trigger, found, describeErr)
	}
	if trigger.Parameters["inputSource"] != "fields" {
		t.Errorf("trigger parameters = %#v, want its declared inputs", trigger.Parameters)
	}
	if !errors.Is(describeInactiveErr, repository.ErrNotFound) {
		t.Errorf("describing an inactive target = %v, want a not-found", describeInactiveErr)
	}

	var failed *engine.SubworkflowError
	if !errors.As(runErr, &failed) {
		t.Fatalf("a target that ran and failed = %v (%T), want a SubworkflowError", runErr, runErr)
	}
	if failed.WorkflowID != targets.failing || !strings.Contains(failed.Err.Error(), "the JSON body is not a valid object") {
		t.Errorf("SubworkflowError = %#v, want the target and the child's own error", failed)
	}
	if !strings.Contains(runErr.Error(), fmt.Sprintf("sub-workflow %q failed", targets.failing)) {
		t.Errorf("error = %v, want the wording a caller's trace already reads", runErr)
	}
	if errors.As(lookupErr, &failed) || !errors.Is(lookupErr, repository.ErrNotFound) {
		t.Errorf("an inactive target = %v, want a not-found and no failed run", lookupErr)
	}
}

// A child whose output has no JSON form ends as failed, with its lease given
// back. Left running, it would be claimed when the lease runs out and do
// everything a second time.
func TestASubWorkflowWhoseOutputCannotBeStoredEnds(t *testing.T) {
	setup := newCompositionWith(t, map[string]engine.ExecutorFunc{
		"test.nan": func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
			return workflow.NodeOutput{{{JSON: map[string]any{"ratio": math.NaN()}}}}, nil
		},
	})
	document := subworkflow("Child", "")
	document.Nodes[1] = workflow.Node{ID: "set", Name: "NaN", Type: "test.nan", TypeVersion: workflow.V(1)}
	child := setup.activate(t, setup.tenant, document)
	record := setup.runManual(t, setup.activate(t, setup.tenant, caller("Parent", child, nil)), `{}`)
	page, err := setup.executions.List(context.Background(), setup.tenant, repository.ExecutionFilter{WorkflowID: child})
	if err != nil || len(page.Records) != 1 {
		t.Fatalf("List() = %d runs, %v, want one", len(page.Records), err)
	}
	if called := page.Records[0]; record.Status != execution.StatusFailed || called.Status != execution.StatusFailed || called.FinishedAt == nil {
		t.Errorf("the caller is %s, the child %s", record.Status, called.Status)
	}
}
