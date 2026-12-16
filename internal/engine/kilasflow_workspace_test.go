package engine_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/activation"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// workspaceComposition is the engine as the server composes it for the
// KilasFlow node: a real database, and the activation path the API uses.
type workspaceComposition struct {
	composition
}

func newWorkspaceComposition(t *testing.T) workspaceComposition {
	t.Helper()
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := database.Open(ctx, config.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "workspace.db")}, logger)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, logger); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	catalog := testCatalog(t)
	executionStore := repository.NewExecutionStore(db.DB)
	workflowStore := repository.NewWorkflowStore(db.DB)
	service, err := engine.NewService(engine.ServiceDeps{
		Executions: executionStore, Catalog: catalog,
		Runner: engine.NewRunner(withExecutors(t, nil)), WorkerID: "test-worker",
		DefaultTimeout: 30 * time.Second, Logger: logger,
		SubworkflowTriggerType: nodes.ExecuteWorkflowTriggerType,
		WorkflowManager:        activation.New(workflowStore, catalog, nil),
	})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	return workspaceComposition{composition{
		executions: executionStore, workflows: workflowStore,
		catalog: catalog, service: service, tenant: repository.TenantScope{ID: "tenant-a"},
	}}
}

// lineOf is a manual trigger followed by the given nodes in a line.
func lineOf(name string, steps ...workflow.Node) workflow.Document {
	document := workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, Name: name, Settings: map[string]any{},
		Nodes: []workflow.Node{{ID: "start", Name: "Start", Type: "kilasflow.manual", TypeVersion: workflow.V(1)}},
	}
	previous := "start"
	for _, step := range steps {
		step.TypeVersion = workflow.V(1)
		document.Nodes = append(document.Nodes, step)
		document.Connections = append(document.Connections, workflow.Connection{
			ID: previous + "-" + step.ID, Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: previous, Port: "main"}, Target: workflow.Endpoint{NodeID: step.ID, Port: "main"},
		})
		previous = step.ID
	}
	return document
}

func kilasFlowStep(id string, parameters map[string]any) workflow.Node {
	return workflow.Node{ID: id, Name: "Manage " + id, Type: nodes.KilasFlowNodeType, Parameters: parameters}
}

// run queues a manual run of a tenant's workflow and works it to the end.
func (setup workspaceComposition) run(t *testing.T, tenant repository.TenantScope, workflowID, input string) execution.Record {
	t.Helper()
	ctx := context.Background()
	queued, err := setup.executions.QueueManualLatest(ctx, tenant, workflowID, setup.catalog, "", json.RawMessage(input))
	if err != nil {
		t.Fatalf("queue %s: %v", workflowID, err)
	}
	if worked, err := setup.service.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("RunOnce() = (%v, %v)", worked, err)
	}
	record, err := setup.executions.Get(ctx, tenant, queued.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	return record
}

// items is a finished run's output of one node.
func items(t *testing.T, record execution.Record, nodeID string) []workflow.Item {
	t.Helper()
	if record.Status != execution.StatusSucceeded {
		t.Fatalf("run %s ended %s: %s", record.ID, record.Status, record.Error)
	}
	var outputs map[string][][]workflow.Item
	if err := json.Unmarshal(record.Output, &outputs); err != nil {
		t.Fatalf("decode output: %v", err)
	}
	if len(outputs[nodeID]) != 1 {
		t.Fatalf("output of %s = %#v", nodeID, outputs)
	}
	return outputs[nodeID][0]
}

func itemIDs(list []workflow.Item) string {
	out := make([]string, 0, len(list))
	for _, item := range list {
		out = append(out, fmt.Sprint(item.JSON["id"]))
	}
	return strings.Join(out, ",")
}

// A run reaches its own tenant and nothing else: another tenant's workflow
// and execution ids read as ids that do not exist, whatever the node is
// asked to do with them, and nothing of the other tenant changes or shows up
// in a listing.
func TestTheKilasFlowNodeCannotReachAnotherTenant(t *testing.T) {
	setup := newWorkspaceComposition(t)
	ctx := context.Background()
	tenantB := repository.TenantScope{ID: "tenant-b"}

	foreign := setup.activate(t, tenantB, lineOf("Tenant B secret", workflow.Node{ID: "set", Name: "Set", Type: "kilasflow.set",
		Parameters: map[string]any{"assignments": map[string]any{"secret": "b"}}}))
	foreignRun := setup.run(t, tenantB, foreign, `{}`)
	if foreignRun.Status != execution.StatusSucceeded {
		t.Fatalf("tenant B's run ended %s: %s", foreignRun.Status, foreignRun.Error)
	}

	probe := setup.activate(t, setup.tenant, lineOf("Probe", kilasFlowStep("kf", map[string]any{
		"resource": "={{ $json.resource }}", "operation": "={{ $json.operation }}",
		"workflowId": "={{ $json.id }}", "executionId": "={{ $json.id }}",
	})))
	for _, attempt := range []struct{ resource, operation, id, want string }{
		{"workflow", "get", foreign, "was not found in this workspace"},
		{"workflow", "activate", foreign, "was not found in this workspace"},
		{"workflow", "deactivate", foreign, "was not found in this workspace"},
		{"execution", "get", foreignRun.ID, "was not found in this workspace"},
		{"execution", "delete", foreignRun.ID, "was not found in this workspace"},
	} {
		input := fmt.Sprintf(`{"resource":%q,"operation":%q,"id":%q}`, attempt.resource, attempt.operation, attempt.id)
		record := setup.run(t, setup.tenant, probe, input)
		if record.Status != execution.StatusFailed || !strings.Contains(string(record.Error), attempt.want) {
			t.Errorf("%s %s of tenant B's %s: status %s, error %s; want refused as not found", attempt.resource, attempt.operation, attempt.id, record.Status, record.Error)
		}
	}

	stored, err := setup.workflows.Get(ctx, tenantB, foreign)
	if err != nil || !stored.Active {
		t.Errorf("tenant B's workflow: active %v, err %v; want untouched", stored.Active, err)
	}
	if _, err := setup.executions.Get(ctx, tenantB, foreignRun.ID); err != nil {
		t.Errorf("tenant B's execution: %v, want it still there", err)
	}

	lister := setup.activate(t, setup.tenant, lineOf("Lister",
		kilasFlowStep("workflows", map[string]any{"returnAll": true}),
		kilasFlowStep("executions", map[string]any{"resource": "execution", "returnAll": true, "filters": map[string]any{"status": "={{ '' }}"}}),
		kilasFlowStep("filtered", map[string]any{"resource": "execution", "returnAll": true, "filters": map[string]any{"workflowId": foreign}}),
	))
	record := setup.run(t, setup.tenant, lister, `{}`)
	var outputs map[string][][]workflow.Item
	if record.Status != execution.StatusSucceeded || json.Unmarshal(record.Output, &outputs) != nil {
		t.Fatalf("lister ended %s: %s", record.Status, record.Error)
	}
	if len(outputs["filtered"][0]) != 0 {
		t.Errorf("executions of tenant B's workflow, listed from tenant A = %s, want none", itemIDs(outputs["filtered"][0]))
	}
	// The listings ran before the last step; read them from the node runs.
	for _, nodeRun := range record.NodeRuns {
		var ports [][]workflow.Item
		if nodeRun.NodeID == "filtered" || json.Unmarshal(nodeRun.Output, &ports) != nil || len(ports) != 1 {
			continue
		}
		listed := itemIDs(ports[0])
		if strings.Contains(listed, foreign) || strings.Contains(listed, foreignRun.ID) {
			t.Errorf("%s listed %s, which holds tenant B's", nodeRun.NodeID, listed)
		}
		if nodeRun.NodeID == "workflows" && (!strings.Contains(listed, probe) || !strings.Contains(listed, lister)) {
			t.Errorf("workflows listed %s, want tenant A's own", listed)
		}
		if nodeRun.NodeID == "executions" && strings.Count(listed, "exec_") < 5 {
			t.Errorf("executions listed %s, want tenant A's probes", listed)
		}
	}
}

// A run that switches its own workflow off finishes as it started: it holds
// the revision it was claimed with, the rest of its nodes run, and only new
// runs are stopped. The deactivation is recorded as the run's doing.
func TestAWorkflowThatDeactivatesItselfFinishesItsRun(t *testing.T) {
	setup := newWorkspaceComposition(t)
	ctx := context.Background()

	self := setup.activate(t, setup.tenant, lineOf("Self-stopping",
		kilasFlowStep("off", map[string]any{"operation": "deactivate", "workflowId": "={{ $json.self }}"}),
		workflow.Node{ID: "after", Name: "After", Type: "kilasflow.set", Parameters: map[string]any{"assignments": map[string]any{"after": "ran"}}},
		kilasFlowStep("read", map[string]any{"operation": "get", "workflowId": "={{ $('Start').item.json.self }}"}),
	))
	before, err := setup.workflows.Get(ctx, setup.tenant, self)
	if err != nil || before.ActiveVersion == nil {
		t.Fatalf("Get() = %+v, %v", before, err)
	}

	record := setup.run(t, setup.tenant, self, fmt.Sprintf(`{"self":%q}`, self))
	read := items(t, record, "read")
	if len(read) != 1 || read[0].JSON["active"] != false {
		t.Errorf("the run read its workflow back as %v, want it inactive", read)
	}
	if record.WorkflowVersionID != before.ActiveVersion.ID {
		t.Errorf("the run's revision = %s, want the one it was claimed with, %s", record.WorkflowVersionID, before.ActiveVersion.ID)
	}
	ran := map[string]execution.Status{}
	for _, nodeRun := range record.NodeRuns {
		ran[nodeRun.NodeID] = nodeRun.Status
	}
	if ran["after"] != execution.StatusSucceeded || ran["read"] != execution.StatusSucceeded {
		t.Errorf("node runs = %v, want every node after the deactivation run", ran)
	}

	after, err := setup.workflows.Get(ctx, setup.tenant, self)
	if err != nil || after.Active {
		t.Errorf("after the run: active %v, err %v; want inactive", after.Active, err)
	}
	events, err := setup.workflows.ListPublishEvents(ctx, setup.tenant, self)
	if err != nil || len(events) == 0 {
		t.Fatalf("ListPublishEvents() = %v, %v", events, err)
	}
	if events[0].ActorKind != repository.ActorKindWorkflow || !strings.Contains(events[0].ActorLabel, record.ID) {
		t.Errorf("latest publish event = %+v, want it attributed to the run", events[0])
	}

	// And it can switch itself on again the same way, through the same checks.
	switcher := setup.activate(t, setup.tenant, lineOf("Switcher",
		kilasFlowStep("on", map[string]any{"operation": "activate", "workflowId": self})))
	switched := items(t, setup.run(t, setup.tenant, switcher, `{}`), "on")
	if len(switched) != 1 || switched[0].JSON["active"] != true {
		t.Errorf("activation output = %v, want the workflow active", switched)
	}
}

// A run cannot delete itself, nor any run on its call chain: each is still
// running, and the delete is refused exactly as the API refuses it. A
// finished run of the same tenant is deleted.
func TestTheKilasFlowNodeDeletesOnlyFinishedExecutions(t *testing.T) {
	setup := newWorkspaceComposition(t)
	ctx := context.Background()

	done := setup.activate(t, setup.tenant, lineOf("Done", workflow.Node{ID: "set", Name: "Set", Type: "kilasflow.set",
		Parameters: map[string]any{"assignments": map[string]any{"x": "1"}}}))
	finished := setup.run(t, setup.tenant, done, `{}`)

	deleter := setup.activate(t, setup.tenant, lineOf("Deleter",
		kilasFlowStep("rm", map[string]any{"resource": "execution", "operation": "delete", "executionId": "={{ $json.id }}"})))

	own := setup.activate(t, setup.tenant, lineOf("Self-deleter",
		kilasFlowStep("rm", map[string]any{"resource": "execution", "operation": "delete", "executionId": "={{ $execution.id }}"})))
	ownRun := setup.run(t, setup.tenant, own, `{}`)
	if ownRun.Status != execution.StatusFailed || !strings.Contains(string(ownRun.Error), "has not finished") {
		t.Errorf("deleting its own run: status %s, error %s; want refused as unfinished", ownRun.Status, ownRun.Error)
	}
	if _, err := setup.executions.Get(ctx, setup.tenant, ownRun.ID); err != nil {
		t.Errorf("the run's own record: %v, want it kept", err)
	}

	// A sub-workflow handed its caller's id: the caller is running, waiting
	// on the call, so it is refused too, and the caller's record stays.
	child := setup.activate(t, setup.tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, Name: "Delete my caller", Settings: map[string]any{},
		Nodes: []workflow.Node{
			{ID: "called", Name: "Called", Type: nodes.ExecuteWorkflowTriggerType, TypeVersion: workflow.V(1)},
			{ID: "rm", Name: "Remove", Type: nodes.KilasFlowNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"resource": "execution", "operation": "delete", "executionId": "={{ $json.id }}"}},
		},
		Connections: []workflow.Connection{{ID: "c1", Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: "called", Port: "main"}, Target: workflow.Endpoint{NodeID: "rm", Port: "main"}}},
	})
	parent := lineOf("Caller",
		// Its own running record, found the way a workflow would find it.
		kilasFlowStep("stamp", map[string]any{"resource": "execution", "limit": 1,
			"filters": map[string]any{"workflowId": "={{ $workflow.id }}", "status": "running"}}),
		workflow.Node{ID: "call", Name: "Call", Type: nodes.ExecuteWorkflowNodeType, Parameters: map[string]any{"workflowId": child}},
	)
	parentRun := setup.run(t, setup.tenant, setup.activate(t, setup.tenant, parent), `{}`)
	if parentRun.Status != execution.StatusFailed || !strings.Contains(string(parentRun.Error), "has not finished") {
		t.Errorf("a child deleting its caller: status %s, error %s; want refused as unfinished", parentRun.Status, parentRun.Error)
	}
	if _, err := setup.executions.Get(ctx, setup.tenant, parentRun.ID); err != nil {
		t.Errorf("the caller's record: %v, want it kept", err)
	}

	deleted := items(t, setup.run(t, setup.tenant, deleter, fmt.Sprintf(`{"id":%q}`, finished.ID)), "rm")
	if len(deleted) != 1 || deleted[0].JSON["deleted"] != true {
		t.Errorf("delete output = %v", deleted)
	}
	if _, err := setup.executions.Get(ctx, setup.tenant, finished.ID); err == nil {
		t.Errorf("the finished run is still there")
	}
}
