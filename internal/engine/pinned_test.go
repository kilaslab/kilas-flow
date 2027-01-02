package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// pinnedExecutors is the registry the pinned runs use: both node types record
// their invocations, which is the one fact these tests exist to assert — a
// pinned node is not executed.
func pinnedExecutors(t *testing.T, invoked *[]string, received *[]workflow.Item) *engine.Registry {
	t.Helper()
	executors := engine.NewRegistry()
	if err := executors.Register("test.start", engine.ExecutorFunc(
		func(_ context.Context, node workflow.IRNode, _ workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			*invoked = append(*invoked, node.Name)
			return workflow.NodeOutput{{{JSON: map[string]any{"customer": "Ada"}}}}, nil
		})); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	if err := executors.Register("test.step", engine.ExecutorFunc(
		func(_ context.Context, node workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			*invoked = append(*invoked, node.Name)
			if node.Name == "After" && received != nil {
				*received = append(*received, input["main"]...)
			}
			return workflow.NodeOutput{input["main"]}, nil
		})); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	if err := nodes.RegisterExecutors(executors, safehttp.DefaultPolicy(), sqlnode.Guard{}, ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	return executors
}

// TestPinnedNodeReplaysItsItemsInsteadOfExecuting is FEAT-jrrqs2's engine half:
// the document pins a node's output, and a run feeds those items as that
// node's output without invoking it. The trace row is marked, because a node
// that never ran must not read as one that did.
func TestPinnedNodeReplaysItsItemsInsteadOfExecuting(t *testing.T) {
	catalog := testCatalog(t, startType("test.start", "Start"), stepType("test.step", "Step"))
	pinned := []workflow.Item{
		{JSON: map[string]any{"pinned": float64(1)}},
		{JSON: map[string]any{"pinned": float64(2)}},
	}

	ir := compileDoc(t, catalog, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            "wf_pinned", Name: "A pinned node",
		Nodes: []workflow.Node{
			{ID: "start", Name: "Start", Type: "test.start", TypeVersion: workflow.V(1)},
			{ID: "held", Name: "Held", Type: "test.step", TypeVersion: workflow.V(1)},
			{ID: "after", Name: "After", Type: "test.step", TypeVersion: workflow.V(1)},
		},
		Connections: []workflow.Connection{
			mainEdge("c1", "start", "main", "held"),
			mainEdge("c2", "held", "main", "after"),
		},
		Settings: map[string]any{},
		PinData:  map[string][]workflow.Item{"Held": pinned},
	})

	var invoked []string
	var received []workflow.Item
	runner := engine.NewRunner(pinnedExecutors(t, &invoked, &received))

	result, err := runner.Run(context.Background(), ir, engine.Request{Input: workflow.Item{JSON: map[string]any{}}})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	for _, name := range invoked {
		if name == "Held" {
			t.Error("a pinned node was executed")
		}
	}
	if len(received) != 2 || received[0].JSON["pinned"] != float64(1) || received[1].JSON["pinned"] != float64(2) {
		t.Errorf("the node below a pinned one received %#v, want the pinned items", received)
	}

	var row *engine.NodeRun
	for index, run := range result.NodeRuns {
		if run.NodeID == "held" {
			row = &result.NodeRuns[index]
		}
	}
	if row == nil {
		t.Fatal("the pinned node has no trace row")
	}
	if !row.Pinned {
		t.Error("the pinned node's trace row is not marked as pinned")
	}
	if row.Skipped {
		t.Error("a pinned node is not a pruned branch")
	}
	if len(row.Output) != 1 || len(row.Output[0]) != 2 || row.Output[0][0].JSON["pinned"] != float64(1) {
		t.Errorf("the pinned node's trace output = %#v, want the pinned items", row.Output)
	}
}

// TestAPinnedTriggerReplaysItsItems is the other start of a run: a trigger the
// author pinned produces its pinned items rather than firing, which is what
// makes a whole workflow testable against recorded data.
func TestAPinnedTriggerReplaysItsItems(t *testing.T) {
	catalog := testCatalog(t, startType("test.start", "Start"), stepType("test.step", "Step"))

	ir := compileDoc(t, catalog, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            "wf_pinned_trigger", Name: "A pinned trigger",
		Nodes: []workflow.Node{
			{ID: "start", Name: "Start", Type: "test.start", TypeVersion: workflow.V(1)},
			{ID: "after", Name: "After", Type: "test.step", TypeVersion: workflow.V(1)},
		},
		Connections: []workflow.Connection{
			mainEdge("c1", "start", "main", "after"),
		},
		Settings: map[string]any{},
		PinData:  map[string][]workflow.Item{"Start": {{JSON: map[string]any{"recorded": true}}}},
	})

	var invoked []string
	var received []workflow.Item
	runner := engine.NewRunner(pinnedExecutors(t, &invoked, &received))

	result, err := runner.Run(context.Background(), ir, engine.Request{Input: workflow.Item{JSON: map[string]any{}}})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	for _, name := range invoked {
		if name == "Start" {
			t.Error("a pinned trigger was executed")
		}
	}
	if len(received) != 1 || received[0].JSON["recorded"] != true {
		t.Errorf("the node below a pinned trigger received %#v, want the recorded item", received)
	}
	for _, run := range result.NodeRuns {
		if run.NodeID == "start" && !run.Pinned {
			t.Error("the pinned trigger's trace row is not marked as pinned")
		}
	}
}

// chain is Start -> Held -> After -> Later, the graph the partial-run tests
// below narrow.
func chain(pinData map[string][]workflow.Item) workflow.Document {
	return workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            "wf_partial", Name: "A partial run",
		Nodes: []workflow.Node{
			{ID: "start", Name: "Start", Type: "test.start", TypeVersion: workflow.V(1)},
			{ID: "held", Name: "Held", Type: "test.step", TypeVersion: workflow.V(1)},
			{ID: "after", Name: "After", Type: "test.step", TypeVersion: workflow.V(1)},
			{ID: "later", Name: "Later", Type: "test.step", TypeVersion: workflow.V(1)},
		},
		Connections: []workflow.Connection{
			mainEdge("c1", "start", "main", "held"),
			mainEdge("c2", "held", "main", "after"),
			mainEdge("c3", "after", "main", "later"),
		},
		Settings: map[string]any{},
		PinData:  pinData,
	}
}

// TestAPartialRunExecutesOnlyWhatItsDestinationNeeds is FEAT-70j6dn's runner
// half, "Execute step": the run stops at the destination, nothing below it
// runs, and a node whose output is already known (pinned, or reused from an
// earlier run) starts the run by replaying it, so nothing above it runs either.
func TestAPartialRunExecutesOnlyWhatItsDestinationNeeds(t *testing.T) {
	catalog := testCatalog(t, startType("test.start", "Start"), stepType("test.step", "Step"))
	recorded := workflow.NodeOutput{{{JSON: map[string]any{"from": "the last run"}}}}

	for _, test := range []struct {
		name     string
		pinData  map[string][]workflow.Item
		partial  engine.Partial
		invoked  []string
		received [2]string
		marked   map[string]string
	}{
		{
			name:    "nothing known: every node above the destination runs",
			partial: engine.Partial{DestinationNodeID: "after"},
			invoked: []string{"Start", "Held", "After"}, received: [2]string{"customer", "Ada"},
		},
		{
			name:    "a pinned node starts the run",
			pinData: map[string][]workflow.Item{"Held": {{JSON: map[string]any{"customer": "pinned"}}}},
			partial: engine.Partial{DestinationNodeID: "after"},
			invoked: []string{"After"}, received: [2]string{"customer", "pinned"}, marked: map[string]string{"held": "pinned"},
		},
		{
			name: "a reused output starts the run",
			// The destination has an earlier output too, and runs anyway.
			partial: engine.Partial{DestinationNodeID: "after", Reused: map[string]workflow.NodeOutput{"held": recorded, "start": recorded, "after": recorded}},
			invoked: []string{"After"}, received: [2]string{"from", "the last run"}, marked: map[string]string{"held": "reused"},
		},
		{
			name:    "exclusive stops before the destination",
			partial: engine.Partial{DestinationNodeID: "after", Exclusive: true},
			invoked: []string{"Start", "Held"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			ir := compileDoc(t, catalog, chain(test.pinData))
			var invoked []string
			var received []workflow.Item
			runner := engine.NewRunner(pinnedExecutors(t, &invoked, &received))
			partial := test.partial

			result, err := runner.Run(context.Background(), ir, engine.Request{Input: workflow.Item{JSON: map[string]any{}}, Partial: &partial})
			if err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			if !slices.Equal(invoked, test.invoked) {
				t.Errorf("executed %v, want %v", invoked, test.invoked)
			}
			if key := test.received[0]; key != "" && (len(received) != 1 || received[0].JSON[key] != test.received[1]) {
				t.Errorf("the destination received %#v, want %s = %s", received, key, test.received[1])
			}
			for _, run := range result.NodeRuns {
				mark := ""
				switch {
				case run.Pinned:
					mark = "pinned"
				case run.Reused:
					mark = "reused"
				}
				if want := test.marked[run.NodeID]; mark != want {
					t.Errorf("node %q trace row marked %q, want %q", run.NodeID, mark, want)
				}
				if run.NodeID == "later" {
					t.Error("a node below the destination has a trace row")
				}
			}
		})
	}

	// A destination the run cannot reach is refused rather than run as nothing.
	ir := compileDoc(t, catalog, chain(nil))
	var invoked []string
	runner := engine.NewRunner(pinnedExecutors(t, &invoked, nil))
	for _, partial := range []engine.Partial{
		{DestinationNodeID: "missing"},
		{DestinationNodeID: "start", Exclusive: true},
	} {
		if _, err := runner.Run(context.Background(), ir, engine.Request{Input: workflow.Item{JSON: map[string]any{}}, Partial: &partial}); err == nil {
			t.Errorf("Run() with partial %+v succeeded, want it refused", partial)
		}
	}
	if len(invoked) != 0 {
		t.Errorf("a refused partial run executed %v", invoked)
	}
}

// pinnedRunService is a worker over a real store, for the tests that need an
// execution's trigger kind and its stored trace: which run replays a pin, and
// which earlier outputs a partial run reuses.
func pinnedRunService(t *testing.T) (*repository.GORMWorkflowStore, *repository.GORMExecutionStore, *node.Registry, *engine.Service) {
	t.Helper()
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := database.Open(ctx, config.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "kilasflow.db")}, logger)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, logger); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, safehttp.DefaultPolicy(), sqlnode.Guard{}, ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	executions := repository.NewExecutionStore(db.DB)
	service, err := engine.NewService(engine.ServiceDeps{
		Executions: executions, Catalog: catalog, Runner: engine.NewRunner(executors),
		WorkerID: "test-worker", DefaultTimeout: time.Second,
	})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	return repository.NewWorkflowStore(db.DB), executions, catalog, service
}

// setChain is Manual -> A -> B -> C, each a Set node adding one field.
func setChain(id string) workflow.Document {
	set := func(nodeID, field string) workflow.Node {
		return workflow.Node{
			ID: nodeID, Name: strings.ToUpper(nodeID), Type: "kilasflow.set", TypeVersion: workflow.V(1),
			Parameters: map[string]any{"assignments": map[string]any{field: "ran"}},
		}
	}
	return workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            id, Name: "Set chain",
		Nodes: []workflow.Node{
			{ID: "manual", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			set("a", "a"), set("b", "b"), set("c", "c"),
		},
		Connections: []workflow.Connection{
			mainEdge("c1", "manual", "main", "a"),
			mainEdge("c2", "a", "main", "b"),
			mainEdge("c3", "b", "main", "c"),
		},
		Settings: map[string]any{},
	}
}

// ranAs runs the queued execution and returns each node's trace status and
// first output item, by node ID.
func ranAs(t *testing.T, service *engine.Service, executions *repository.GORMExecutionStore, tenant repository.TenantScope, executionID string) (map[string]execution.Status, map[string]map[string]any) {
	t.Helper()
	ctx := context.Background()
	if worked, err := service.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("RunOnce() = %v, %v, want the queued execution claimed", worked, err)
	}
	record, err := executions.Get(ctx, tenant, executionID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if record.Status != execution.StatusSucceeded {
		t.Fatalf("execution status = %q (%s), want succeeded", record.Status, record.Error)
	}
	statuses := make(map[string]execution.Status, len(record.NodeRuns))
	first := make(map[string]map[string]any, len(record.NodeRuns))
	for _, run := range record.NodeRuns {
		statuses[run.NodeID] = run.Status
		var output workflow.NodeOutput
		if err := json.Unmarshal(run.Output, &output); err != nil {
			t.Fatalf("decode node %q output: %v", run.NodeID, err)
		}
		if len(output) > 0 && len(output[0]) > 0 {
			first[run.NodeID] = output[0][0].JSON
		}
	}
	return statuses, first
}

// TestOnlyAManualRunReplaysPinnedData is FEAT-70j6dn's rule for run modes, and
// n8n's: pinned data is a development aid. A manual run feeds the pin instead
// of executing the node; a run started by a webhook (and so by a schedule, a
// poll, a host event or another workflow, which compile the same way) ignores
// the pin and executes the node for real.
func TestOnlyAManualRunReplaysPinnedData(t *testing.T) {
	ctx := context.Background()
	workflows, executions, catalog, service := pinnedRunService(t)
	tenant := repository.TenantScope{ID: "tenant-a"}

	document := setChain("wf_modes")
	document.PinData = map[string][]workflow.Item{"B": {{JSON: map[string]any{"pinned": "yes"}}}}
	stored, err := workflows.SaveDraft(ctx, tenant, document)
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}

	manual, err := executions.QueueManualLatest(ctx, tenant, stored.ID, catalog, "", nil)
	if err != nil {
		t.Fatalf("QueueManualLatest() error = %v", err)
	}
	statuses, first := ranAs(t, service, executions, tenant, manual.ID)
	if statuses["b"] != execution.StatusPinned || first["b"]["pinned"] != "yes" {
		t.Errorf("manual run: node b = %q %v, want its pinned item replayed", statuses["b"], first["b"])
	}
	if first["c"]["pinned"] != "yes" || first["c"]["a"] != nil {
		t.Errorf("manual run: node c received %v, want the pinned item and nothing from above the pin", first["c"])
	}

	if _, err := workflows.Activate(ctx, tenant, stored.ID, catalog); err != nil {
		t.Fatalf("Activate() error = %v", err)
	}
	production, err := executions.QueueTriggered(ctx, tenant, stored.ID, stored.LatestVersion.ID, execution.TriggerWebhook, "", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("QueueTriggered() error = %v", err)
	}
	statuses, first = ranAs(t, service, executions, tenant, production.ID)
	if statuses["b"] != execution.StatusSucceeded || first["b"]["pinned"] != nil || first["b"]["b"] != "ran" {
		t.Errorf("webhook run: node b = %q %v, want it executed and its pin ignored", statuses["b"], first["b"])
	}
	if first["c"]["a"] != "ran" || first["c"]["pinned"] != nil {
		t.Errorf("webhook run: node c received %v, want what the real nodes above it produced", first["c"])
	}

	// A retry of the webhook run is a webhook run again: no pin there either.
	original, err := executions.Get(ctx, tenant, production.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	retried, err := executions.QueueRetry(ctx, tenant, original, repository.RetryOptions{}, catalog)
	if err != nil {
		t.Fatalf("QueueRetry() error = %v", err)
	}
	if statuses, _ = ranAs(t, service, executions, tenant, retried.ID); statuses["b"] != execution.StatusSucceeded {
		t.Errorf("retry of the webhook run: node b = %q, want it executed", statuses["b"])
	}
}

// TestAPartialRunReusesWhatStillHoldsFromTheLastRun is the service half of
// "Execute step": the nodes above the destination are fed from the workflow's
// last manual run while nothing above them changed, and run again from the
// first node that did. It runs an unsaved draft, which must not become a
// revision.
func TestAPartialRunReusesWhatStillHoldsFromTheLastRun(t *testing.T) {
	ctx := context.Background()
	workflows, executions, catalog, service := pinnedRunService(t)
	tenant := repository.TenantScope{ID: "tenant-a"}
	stored, err := workflows.SaveDraft(ctx, tenant, setChain("wf_reuse"))
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	queue := func(run repository.ManualRun) execution.Record {
		t.Helper()
		run.WorkflowID = stored.ID
		record, err := executions.QueueManualRun(ctx, tenant, catalog, run)
		if err != nil {
			t.Fatalf("QueueManualRun(%+v) error = %v", run, err)
		}
		return record
	}

	// Nothing has run yet, so there is nothing to reuse: every node the
	// destination needs executes, and nothing below it.
	first := queue(repository.ManualRun{DestinationNodeID: "b"})
	if first.ReusedExecutionID != "" {
		t.Errorf("the first run builds on %q, want nothing", first.ReusedExecutionID)
	}
	statuses, _ := ranAs(t, service, executions, tenant, first.ID)
	want := map[string]execution.Status{"manual": execution.StatusSucceeded, "a": execution.StatusSucceeded, "b": execution.StatusSucceeded}
	if !maps.Equal(statuses, want) {
		t.Errorf("first partial run = %v, want %v", statuses, want)
	}

	// The same step again: the node above it is fed from the run before.
	second := queue(repository.ManualRun{DestinationNodeID: "b"})
	if second.ReusedExecutionID != first.ID || second.DestinationNodeID != "b" || second.DestinationMode != execution.DestinationInclusive {
		t.Errorf("second run = %+v, want it to stop at b and build on %s", second, first.ID)
	}
	statuses, outputs := ranAs(t, service, executions, tenant, second.ID)
	want = map[string]execution.Status{"a": execution.StatusReused, "b": execution.StatusSucceeded}
	if !maps.Equal(statuses, want) {
		t.Errorf("second partial run = %v, want %v", statuses, want)
	}
	if outputs["b"]["a"] != "ran" || outputs["b"]["b"] != "ran" {
		t.Errorf("node b produced %v, want the reused item with its own field added", outputs["b"])
	}

	// An unsaved edit to B, run up to C: A still holds (its row was reused
	// from the first run, and nothing above it changed), B changed and runs,
	// and C has never run.
	draft := setChain(stored.ID)
	draft.Nodes[2].Parameters = map[string]any{"assignments": map[string]any{"b": "edited"}}
	third := queue(repository.ManualRun{DestinationNodeID: "c", Draft: &draft})
	if !third.Draft || third.WorkflowVersionID != stored.LatestVersion.ID {
		t.Errorf("draft run = %+v, want it marked draft beside the latest revision", third)
	}
	statuses, outputs = ranAs(t, service, executions, tenant, third.ID)
	want = map[string]execution.Status{"a": execution.StatusReused, "b": execution.StatusSucceeded, "c": execution.StatusSucceeded}
	if !maps.Equal(statuses, want) {
		t.Errorf("draft partial run = %v, want %v", statuses, want)
	}
	if outputs["c"]["b"] != "edited" || outputs["c"]["c"] != "ran" {
		t.Errorf("node c produced %v, want the draft's edit to b carried", outputs["c"])
	}
	after, err := workflows.Get(ctx, tenant, stored.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if after.LatestVersion.ID != stored.LatestVersion.ID {
		t.Errorf("the draft run created revision %s, want the workflow left at %s", after.LatestVersion.ID, stored.LatestVersion.ID)
	}
	ran, err := executions.RanDocument(ctx, tenant, third)
	if err != nil || ran.Nodes[2].Parameters["assignments"].(map[string]any)["b"] != "edited" {
		t.Errorf("RanDocument() = %v, %v, want the draft that ran", ran.Nodes, err)
	}

	// "Execute previous nodes" of C against the saved revision: B is not what
	// ran last (the draft was), so it runs again; C itself does not.
	fourth := queue(repository.ManualRun{DestinationNodeID: "c", Exclusive: true})
	statuses, outputs = ranAs(t, service, executions, tenant, fourth.ID)
	want = map[string]execution.Status{"a": execution.StatusReused, "b": execution.StatusSucceeded}
	if !maps.Equal(statuses, want) {
		t.Errorf("exclusive partial run = %v, want %v", statuses, want)
	}
	if outputs["b"]["b"] != "ran" {
		t.Errorf("node b produced %v, want the saved revision's value", outputs["b"])
	}

	// A run that names an input is a new start: the trigger runs with it, and
	// nothing of the last run is fed.
	fifth := queue(repository.ManualRun{DestinationNodeID: "a", Input: json.RawMessage(`{"customer":"Ada"}`)})
	statuses, _ = ranAs(t, service, executions, tenant, fifth.ID)
	want = map[string]execution.Status{"manual": execution.StatusSucceeded, "a": execution.StatusSucceeded}
	if !maps.Equal(statuses, want) {
		t.Errorf("partial run with a new input = %v, want %v", statuses, want)
	}
	// A step run that names none works on what the trigger produced last
	// time, whatever input that run had: the chat message or the test call a
	// person is debugging against.
	sixth := queue(repository.ManualRun{DestinationNodeID: "a"})
	statuses, outputs = ranAs(t, service, executions, tenant, sixth.ID)
	want = map[string]execution.Status{"manual": execution.StatusReused, "a": execution.StatusSucceeded}
	if !maps.Equal(statuses, want) {
		t.Errorf("partial run with no input after one with an input = %v, want %v", statuses, want)
	}
	if outputs["a"]["customer"] != "Ada" {
		t.Errorf("node a produced %v, want the earlier run's trigger item carried", outputs["a"])
	}

	// Also below the first step: what it made of the old input is not fed.
	seventh := queue(repository.ManualRun{DestinationNodeID: "c", Input: json.RawMessage(`{"customer":"Grace"}`)})
	statuses, outputs = ranAs(t, service, executions, tenant, seventh.ID)
	want = map[string]execution.Status{"manual": execution.StatusSucceeded, "a": execution.StatusSucceeded, "b": execution.StatusSucceeded, "c": execution.StatusSucceeded}
	if !maps.Equal(statuses, want) || outputs["c"]["customer"] != "Grace" {
		t.Errorf("run with another input = %v and c produced %v, want every node to run on the new input", statuses, outputs["c"])
	}

	// A retry of a draft run runs the draft again, not the revision beside it.
	finished, err := executions.Get(ctx, tenant, third.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	retried, err := executions.QueueRetry(ctx, tenant, finished, repository.RetryOptions{}, catalog)
	if err != nil {
		t.Fatalf("QueueRetry() error = %v", err)
	}
	if !retried.Draft || retried.DestinationNodeID != "c" || retried.ReusedExecutionID != third.ReusedExecutionID {
		t.Errorf("retry of the draft run = %+v, want the same draft, destination and earlier run", retried)
	}
	if _, outputs = ranAs(t, service, executions, tenant, retried.ID); outputs["c"]["b"] != "edited" {
		t.Errorf("the retried draft run's node c produced %v, want the draft's edit", outputs["c"])
	}
	// Retried on the current revision, the same run is the saved workflow's:
	// the draft is exactly what must not run, the earlier run it built on is
	// resolved afresh, and it is still a run of that one step. It names the
	// run it retries either way.
	current, err := executions.QueueRetry(ctx, tenant, finished, repository.RetryOptions{CurrentRevision: true}, catalog)
	if err != nil {
		t.Fatalf("QueueRetry(current revision) error = %v", err)
	}
	if current.Draft || current.DestinationNodeID != "c" || current.RetryOf != finished.ID || retried.RetryOf != finished.ID {
		t.Errorf("retry on the current revision = %+v, want the saved revision, the same destination and retryOf %q", current, finished.ID)
	}
	if _, outputs = ranAs(t, service, executions, tenant, current.ID); outputs["c"]["b"] != "ran" {
		t.Errorf("the current-revision retry's node c produced %v, want the saved revision's value", outputs["c"])
	}

	// A destination the graph cannot stop at is refused when it is queued.
	for _, run := range []repository.ManualRun{
		{WorkflowID: stored.ID, DestinationNodeID: "missing"},
		{WorkflowID: stored.ID, DestinationNodeID: "manual", Exclusive: true},
	} {
		var refused *workflow.ValidationErrors
		if _, err := executions.QueueManualRun(ctx, tenant, catalog, run); !errors.As(err, &refused) {
			t.Errorf("QueueManualRun(%+v) error = %v, want a validation refusal", run, err)
		}
	}
}

// TestAStepRunStartsAsTheLastRunDid is "Execute step" in an editor that was
// reloaded: it no longer knows which trigger the last run started from, or with
// what, so it names neither. The step still gets that run's data, also when the
// trigger has to run again.
func TestAStepRunStartsAsTheLastRunDid(t *testing.T) {
	ctx := context.Background()
	workflows, executions, catalog, service := pinnedRunService(t)
	tenant := repository.TenantScope{ID: "tenant-a"}
	stored, err := workflows.SaveDraft(ctx, tenant, setChain("wf_step_start"))
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	queue := func(run repository.ManualRun) execution.Record {
		t.Helper()
		run.WorkflowID = stored.ID
		record, err := executions.QueueManualRun(ctx, tenant, catalog, run)
		if err != nil {
			t.Fatalf("QueueManualRun(%+v) error = %v", run, err)
		}
		return record
	}
	input := json.RawMessage(`{"customer":"Ada"}`)
	whole := queue(repository.ManualRun{TriggerNodeID: "manual", Input: input})
	ranAs(t, service, executions, tenant, whole.ID)

	step := queue(repository.ManualRun{DestinationNodeID: "a"})
	if step.TriggerNodeID != "manual" || string(step.Input) != string(input) || step.ReusedExecutionID != whole.ID {
		t.Errorf("step run starts at %q with %s and builds on %q, want what the last run had", step.TriggerNodeID, step.Input, step.ReusedExecutionID)
	}
	statuses, outputs := ranAs(t, service, executions, tenant, step.ID)
	want := map[string]execution.Status{"manual": execution.StatusReused, "a": execution.StatusSucceeded}
	if !maps.Equal(statuses, want) || outputs["a"]["customer"] != "Ada" {
		t.Errorf("step run = %v with %v, want %v on the last run's data", statuses, outputs["a"], want)
	}

	// The trigger was renamed since: its output no longer holds, so it runs
	// again, and has the same input to run with.
	draft := setChain(stored.ID)
	draft.Nodes[0].Name = "Renamed start"
	again := queue(repository.ManualRun{DestinationNodeID: "a", Draft: &draft})
	statuses, outputs = ranAs(t, service, executions, tenant, again.ID)
	want = map[string]execution.Status{"manual": execution.StatusSucceeded, "a": execution.StatusSucceeded}
	if !maps.Equal(statuses, want) || outputs["a"]["customer"] != "Ada" {
		t.Errorf("step run after an edit to the trigger = %v with %v, want %v on the last run's input", statuses, outputs["a"], want)
	}

	// An input of the caller's own is a new start, from every trigger.
	fresh := queue(repository.ManualRun{DestinationNodeID: "a", Input: json.RawMessage(`{"customer":"Eve"}`)})
	if fresh.TriggerNodeID != "" || string(fresh.Input) != `{"customer":"Eve"}` {
		t.Errorf("step run with its own input starts at %q with %s, want the caller's request as it was", fresh.TriggerNodeID, fresh.Input)
	}
	ranAs(t, service, executions, tenant, fresh.ID)

	// An input that is no object fails its run, and only that one.
	queue(repository.ManualRun{TriggerNodeID: "manual", Input: json.RawMessage(`"hello"`)})
	if worked, err := service.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("RunOnce() = %v, %v, want the queued execution claimed", worked, err)
	}
	after := queue(repository.ManualRun{DestinationNodeID: "a"})
	if after.TriggerNodeID != "manual" || !execution.NoInput(after.Input) {
		t.Errorf("step run after an unusable input starts at %q with %s, want the trigger and no input", after.TriggerNodeID, after.Input)
	}
	ranAs(t, service, executions, tenant, after.ID)

	// A retry on the newest revision keeps its own start and input, not those of
	// a run made since.
	ranAs(t, service, executions, tenant, queue(repository.ManualRun{TriggerNodeID: "manual", Input: input}).ID)
	retry, err := executions.QueueRetry(ctx, tenant, after, repository.RetryOptions{CurrentRevision: true}, catalog)
	if err != nil {
		t.Fatalf("QueueRetry() error = %v", err)
	}
	if retry.TriggerNodeID != after.TriggerNodeID || !execution.NoInput(retry.Input) {
		t.Errorf("retry starts at %q with %s, want %q and no input", retry.TriggerNodeID, retry.Input, after.TriggerNodeID)
	}
	ranAs(t, service, executions, tenant, retry.ID)

	// The trigger of the last run is gone, or no longer leads to the step: the
	// run starts as any other does.
	ranAs(t, service, executions, tenant, queue(repository.ManualRun{TriggerNodeID: "manual", Input: input}).ID)
	for name, change := range map[string]func(*workflow.Document){
		"gone": func(document *workflow.Document) {
			document.Nodes[0].ID = "other"
			document.Connections[0].Source.NodeID = "other"
		},
		"leads elsewhere": func(document *workflow.Document) {
			other := document.Nodes[0]
			other.ID, other.Name = "other", "Other start"
			document.Nodes = append(document.Nodes, other)
			document.Connections[2].Source.NodeID = "other"
		},
	} {
		draft := setChain(stored.ID)
		change(&draft)
		run := queue(repository.ManualRun{DestinationNodeID: "c", Draft: &draft})
		if run.TriggerNodeID != "" || !execution.NoInput(run.Input) {
			t.Errorf("%s: step run starts at %q with %s, want every trigger and no input", name, run.TriggerNodeID, run.Input)
		}
		statuses, _ := ranAs(t, service, executions, tenant, run.ID)
		if statuses["other"] != execution.StatusSucceeded || statuses["c"] != execution.StatusSucceeded {
			t.Errorf("%s: step run = %v, want the other trigger and c to run", name, statuses)
		}
	}
}

// A workflow is built from its first step on, so a step is run while the ones
// after it are still empty. What is wrong with those does not refuse the run,
// nor does what is wrong with the step an "execute previous nodes" stops before;
// what the run does get to is held to the same checks as ever.
func TestAStepRunIsNotRefusedForWhatComesAfterIt(t *testing.T) {
	ctx := context.Background()
	workflows, executions, catalog, service := pinnedRunService(t)
	tenant := repository.TenantScope{ID: "tenant-a"}

	document := setChain("wf_half_built")
	document.Nodes[2].Parameters = nil                // B has no fields to set yet
	document.Nodes[3].Type = "kilasflow.doesNotExist" // C is of a pack that was removed
	stored, err := workflows.SaveDraft(ctx, tenant, document)
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	queue := func(destination string, exclusive bool) (execution.Record, error) {
		return executions.QueueManualRun(ctx, tenant, catalog, repository.ManualRun{
			WorkflowID: stored.ID, DestinationNodeID: destination, Exclusive: exclusive,
		})
	}
	for _, run := range []struct {
		destination string
		exclusive   bool
	}{{"a", false}, {"b", true}} {
		queued, err := queue(run.destination, run.exclusive)
		if err != nil {
			t.Fatalf("run up to %+v was refused: %v", run, err)
		}
		statuses, _ := ranAs(t, service, executions, tenant, queued.ID)
		_, ran := statuses["a"]
		if _, further := statuses["b"]; !ran || further {
			t.Errorf("run up to %+v ran %v, want a and nothing after it", run, statuses)
		}
	}

	for _, run := range []struct {
		name, destination string
		exclusive         bool
		want              string
	}{
		{"the step itself", "b", false, "b"},
		{"a step above it", "c", true, "b"},
		{"the whole workflow", "", false, "b"},
	} {
		_, err := queue(run.destination, run.exclusive)
		var refused *workflow.ValidationErrors
		if !errors.As(err, &refused) || !slices.ContainsFunc(refused.Issues, func(issue workflow.ValidationError) bool { return issue.NodeID == run.want }) {
			t.Errorf("%s: err = %v, want it refused for node %s", run.name, err, run.want)
		}
	}
}
