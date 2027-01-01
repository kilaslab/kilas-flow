package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/api/handlers"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/endpointaddr"
	"github.com/kilaslab/kilas-flow/internal/endpoints"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/freshcache"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

type workflowResource struct {
	ID            string                   `json:"id"`
	Name          string                   `json:"name"`
	Active        bool                     `json:"active"`
	LatestVersion workflowVersionResource  `json:"latestVersion"`
	ActiveVersion *workflowVersionResource `json:"activeVersion"`
}

type workflowVersionResource struct {
	ID       string            `json:"id"`
	Revision int               `json:"revision"`
	Document workflow.Document `json:"document"`
}

type workflowSummary struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Active         bool   `json:"active"`
	LatestRevision int    `json:"latestRevision"`
}

type executionRequestResource struct {
	ID                string `json:"id"`
	WorkflowID        string `json:"workflowId"`
	WorkflowVersionID string `json:"workflowVersionId"`
	Status            string `json:"status"`
	Trigger           string `json:"trigger"`
	TriggerNodeID     string `json:"triggerNodeId,omitempty"`
	DestinationNodeID string `json:"destinationNodeId,omitempty"`
	DestinationMode   string `json:"destinationMode,omitempty"`
	ReusedExecutionID string `json:"reusedExecutionId,omitempty"`
	Draft             bool   `json:"draft,omitempty"`
}

type recordingExecutionController struct {
	record      execution.Record
	cancelCalls []string
	getCalls    []string
	wakeCalls   int
}

func (controller *recordingExecutionController) Wake() {
	controller.wakeCalls++
}

func (controller *recordingExecutionController) Cancel(_ context.Context, _ repository.TenantScope, executionID string) (execution.Record, error) {
	controller.cancelCalls = append(controller.cancelCalls, executionID)
	return controller.record, nil
}

func (controller *recordingExecutionController) Get(_ context.Context, _ repository.TenantScope, executionID string) (execution.Record, error) {
	controller.getCalls = append(controller.getCalls, executionID)
	return controller.record, nil
}

// saveBeforeExecutionStore simulates a draft save at the exact point a manual
// run is about to persist. The legacy handler read revision 1, then called
// Create, so this interleaving made it queue stale work. QueueManualRun
// must instead select revision 2 inside its own transaction.
type saveBeforeExecutionStore struct {
	*repository.GORMExecutionStore
	before func() error
	ran    bool
}

func (store *saveBeforeExecutionStore) beforePersist() error {
	if store.ran {
		return nil
	}
	store.ran = true
	return store.before()
}

func (store *saveBeforeExecutionStore) Create(ctx context.Context, tenant repository.TenantScope, record execution.Record) (execution.Record, error) {
	if err := store.beforePersist(); err != nil {
		return execution.Record{}, err
	}
	return store.GORMExecutionStore.Create(ctx, tenant, record)
}

func (store *saveBeforeExecutionStore) QueueManualRun(ctx context.Context, tenant repository.TenantScope, catalog workflow.Catalog, run repository.ManualRun) (execution.Record, error) {
	if err := store.beforePersist(); err != nil {
		return execution.Record{}, err
	}
	return store.GORMExecutionStore.QueueManualRun(ctx, tenant, catalog, run)
}

// workflowDraftRequest is the public write shape. Workflow identifiers belong
// to the URL and server responses, not draft request bodies.
type workflowDraftRequest struct {
	SchemaVersion int                   `json:"schemaVersion"`
	Name          string                `json:"name"`
	Nodes         []workflow.Node       `json:"nodes"`
	Connections   []workflow.Connection `json:"connections"`
	Settings      map[string]any        `json:"settings"`
}

func TestWorkflowAPICreatesListsUpdatesAndDeletesDrafts(t *testing.T) {
	handler, _, _ := newWorkflowAPI(t)
	created := createWorkflow(t, handler, validManualWorkflow("First draft"))
	if created.ID == "" || created.LatestVersion.Revision != 1 {
		t.Fatalf("created workflow = %#v, want server ID and revision 1", created)
	}
	if got, want := created.LatestVersion.Document.ID, created.ID; got != want {
		t.Errorf("persisted document ID = %q, want %q", got, want)
	}

	got := requestJSON[workflowResource](t, handler, http.MethodGet, "/api/v1/workflows/"+created.ID, nil, http.StatusOK)
	if got.LatestVersion.Revision != 1 || got.Name != "First draft" {
		t.Errorf("GET workflow = %#v, want first revision", got)
	}

	updated := requestJSON[workflowResource](t, handler, http.MethodPut, "/api/v1/workflows/"+created.ID, workflowDraft(validManualWorkflow("Second draft")), http.StatusOK)
	if got, want := updated.LatestVersion.Revision, 2; got != want {
		t.Errorf("updated revision = %d, want %d", got, want)
	}

	summaries := requestJSON[[]workflowSummary](t, handler, http.MethodGet, "/api/v1/workflows", nil, http.StatusOK)
	if got, want := len(summaries), 1; got != want {
		t.Fatalf("workflow list length = %d, want %d", got, want)
	}
	if summaries[0].ID != created.ID || summaries[0].LatestRevision != 2 {
		t.Errorf("workflow list = %#v, want updated workflow summary", summaries)
	}

	requestJSON[struct{}](t, handler, http.MethodDelete, "/api/v1/workflows/"+created.ID, nil, http.StatusNoContent)
	requestProblem(t, handler, http.MethodGet, "/api/v1/workflows/"+created.ID, nil, http.StatusNotFound)
}

func TestExecutionAPICancelsExecutionThroughRuntimeService(t *testing.T) {
	controller := &recordingExecutionController{record: execution.Record{
		ID: "exec-cancel", WorkflowID: "wf-1", WorkflowVersionID: "wfv-1", Status: execution.StatusCancelling, Trigger: execution.TriggerManual,
	}}
	handler := newTestServer(t, api.Deps{DB: stubPinger{}, ExecutionController: controller})

	got := requestJSON[executionRequestResource](t, handler, http.MethodPost, "/api/v1/executions/exec-cancel/cancel", nil, http.StatusAccepted)
	if got.ID != "exec-cancel" || got.Status != string(execution.StatusCancelling) {
		t.Errorf("cancel response = %#v, want cancelling execution", got)
	}
	if len(controller.cancelCalls) != 1 || controller.cancelCalls[0] != "exec-cancel" {
		t.Errorf("cancelled execution IDs = %v, want [exec-cancel]", controller.cancelCalls)
	}

	recorded := requestJSON[struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}](t, handler, http.MethodGet, "/api/v1/executions/exec-cancel", nil, http.StatusOK)
	if recorded.ID != "exec-cancel" || recorded.Status != string(execution.StatusCancelling) {
		t.Errorf("execution response = %#v, want cancelling execution", recorded)
	}
	// Two loads: the cancel reads the execution to settle whose it is before
	// it cancels anything, and the GET above reads it again.
	if len(controller.getCalls) != 2 || controller.getCalls[0] != "exec-cancel" || controller.getCalls[1] != "exec-cancel" {
		t.Errorf("loaded execution IDs = %v, want [exec-cancel exec-cancel]", controller.getCalls)
	}
}

func TestWorkflowAPIWakesRuntimeAfterQueuingManualRun(t *testing.T) {
	controller := &recordingExecutionController{}
	handler, _, _ := newWorkflowAPIWithController(t, controller)
	created := createWorkflow(t, handler, validManualWorkflow("Wake worker"))

	requestJSON[executionRequestResource](t, handler, http.MethodPost, "/api/v1/workflows/"+created.ID+"/run", nil, http.StatusAccepted)
	if got, want := controller.wakeCalls, 1; got != want {
		t.Errorf("runtime wake calls = %d, want %d", got, want)
	}
}

func TestWorkflowAPIActivatesAndQueuesOnlyLatestValidDraft(t *testing.T) {
	handler, workflows, executions := newWorkflowAPI(t)
	created := createWorkflow(t, handler, validManualWorkflow("Runnable"))

	activated := requestJSON[workflowResource](t, handler, http.MethodPost, "/api/v1/workflows/"+created.ID+"/activate", nil, http.StatusOK)
	if !activated.Active || activated.ActiveVersion == nil || activated.ActiveVersion.Revision != 1 {
		t.Fatalf("activation result = %#v, want active revision 1", activated)
	}

	run := requestJSON[executionRequestResource](t, handler, http.MethodPost, "/api/v1/workflows/"+created.ID+"/run", map[string]any{"input": map[string]any{"customer": "Ada"}}, http.StatusAccepted)
	if run.Status != string(execution.StatusQueued) || run.Trigger != string(execution.TriggerManual) || run.WorkflowVersionID != activated.LatestVersion.ID {
		t.Errorf("run request = %#v, want queued manual request pinned to latest revision", run)
	}
	persisted, err := executions.Get(context.Background(), repository.TenantScope{ID: repository.DefaultTenantID}, run.ID)
	if err != nil {
		t.Fatalf("load queued execution = %v", err)
	}
	if persisted.WorkflowVersionID != activated.LatestVersion.ID {
		t.Errorf("persisted execution version = %q, want %q", persisted.WorkflowVersionID, activated.LatestVersion.ID)
	}

	invalid := validManualWorkflow("Invalid latest draft")
	invalid.Nodes[0].Type = "kilasflow.unknown"
	updated := requestJSON[workflowResource](t, handler, http.MethodPut, "/api/v1/workflows/"+created.ID, workflowDraft(invalid), http.StatusOK)
	if got, want := updated.LatestVersion.Revision, 2; got != want {
		t.Fatalf("invalid draft revision = %d, want %d", got, want)
	}
	requestProblem(t, handler, http.MethodPost, "/api/v1/workflows/"+created.ID+"/activate", nil, http.StatusUnprocessableEntity)
	problem := requestValidationProblem(t, handler, http.MethodPost, "/api/v1/workflows/"+created.ID+"/run", nil)
	if got, want := problem.Errors[0].Value.Code, string(workflow.ErrorUnknownNode); got != want {
		t.Errorf("run validation issue code = %q, want %q", got, want)
	}
	if got, want := problem.Errors[0].Value.NodeID, "manual"; got != want {
		t.Errorf("run validation issue node = %q, want %q", got, want)
	}

	stored, err := workflows.Get(context.Background(), repository.TenantScope{ID: repository.DefaultTenantID}, created.ID)
	if err != nil {
		t.Fatalf("Get() active workflow = %v", err)
	}
	if !stored.Active || stored.ActiveVersion == nil || stored.ActiveVersion.Revision != 1 {
		t.Errorf("invalid draft changed active snapshot = %#v, want revision 1 still active", stored)
	}

	first := requestJSON[workflowResource](t, handler, http.MethodPost, "/api/v1/workflows/"+created.ID+"/deactivate", nil, http.StatusOK)
	second := requestJSON[workflowResource](t, handler, http.MethodPost, "/api/v1/workflows/"+created.ID+"/deactivate", nil, http.StatusOK)
	if first.Active || second.Active {
		t.Errorf("deactivation must be idempotent, got %#v then %#v", first, second)
	}
}

func TestWorkflowAPIRunCanChooseTheTriggerToStartFrom(t *testing.T) {
	handler, _, executions := newWorkflowAPI(t)
	document := validManualWorkflow("Two triggers")
	document.Nodes = append(document.Nodes,
		workflow.Node{ID: "hook", Name: "Webhook", Type: "kilasflow.webhook", TypeVersion: workflow.V(1),
			Parameters: map[string]any{"path": "orders", "httpMethod": "POST"}},
		workflow.Node{ID: "work", Name: "Work", Type: "kilasflow.set", TypeVersion: workflow.V(1),
			Parameters: map[string]any{"assignments": map[string]any{"seen": "yes"}}},
	)
	document.Connections = []workflow.Connection{
		{ID: "c1", Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: "manual", Port: "main"},
			Target: workflow.Endpoint{NodeID: "work", Port: "main"}},
		{ID: "c2", Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: "hook", Port: "main"},
			Target: workflow.Endpoint{NodeID: "work", Port: "main"}},
	}
	created := createWorkflow(t, handler, document)

	// The chosen trigger is what the queued run records, and it is echoed so a
	// client can tell which branch it queued.
	run := requestJSON[executionRequestResource](t, handler, http.MethodPost, "/api/v1/workflows/"+created.ID+"/run",
		map[string]any{"triggerNodeId": "hook", "input": map[string]any{"order": "A-1"}}, http.StatusAccepted)
	if run.TriggerNodeID != "hook" {
		t.Errorf("queued request trigger node = %q, want the chosen %q", run.TriggerNodeID, "hook")
	}
	persisted, err := executions.Get(context.Background(), repository.TenantScope{ID: repository.DefaultTenantID}, run.ID)
	if err != nil {
		t.Fatalf("load queued execution = %v", err)
	}
	if persisted.TriggerNodeID != "hook" {
		t.Errorf("persisted trigger node = %q, want the choice to reach the worker", persisted.TriggerNodeID)
	}

	// Omitting the choice keeps the old behaviour: no named trigger.
	unnamed := requestJSON[executionRequestResource](t, handler, http.MethodPost, "/api/v1/workflows/"+created.ID+"/run", nil, http.StatusAccepted)
	if unnamed.TriggerNodeID != "" {
		t.Errorf("trigger node = %q, want empty when the caller chose nothing", unnamed.TriggerNodeID)
	}

	// A node the run cannot start from is refused by name rather than queued as
	// a run that quietly does something else.
	problem := requestValidationProblem(t, handler, http.MethodPost, "/api/v1/workflows/"+created.ID+"/run",
		map[string]any{"triggerNodeId": "work"})
	if got, want := problem.Errors[0].Value.NodeID, "work"; got != want {
		t.Errorf("validation issue node = %q, want %q", got, want)
	}
	if got, want := problem.Errors[0].Value.Code, string(workflow.ErrorInvalidTopology); got != want {
		t.Errorf("validation issue code = %q, want %q", got, want)
	}
}

// TestWorkflowAPIRunCanStopAtADestinationNode is FEAT-70j6dn's API half of
// "Execute step": the run request names the node to stop at, the queued run
// echoes it, and a node a run cannot stop at is refused by name. Beside
// TestWorkflowAPIRunCanChooseTheTriggerToStartFrom because it is the same
// kind of choice, checked the same way.
func TestWorkflowAPIRunCanStopAtADestinationNode(t *testing.T) {
	handler, _, executions := newWorkflowAPI(t)
	created := createWorkflow(t, handler, manualThenSet("Stops at a node"))
	tenant := repository.TenantScope{ID: repository.DefaultTenantID}

	run := requestJSON[executionRequestResource](t, handler, http.MethodPost, "/api/v1/workflows/"+created.ID+"/run",
		map[string]any{"destinationNodeId": "work"}, http.StatusAccepted)
	if run.DestinationNodeID != "work" || run.DestinationMode != "inclusive" || run.Draft {
		t.Errorf("queued run = %+v, want destination work, inclusive, not a draft", run)
	}
	persisted, err := executions.Get(context.Background(), tenant, run.ID)
	if err != nil {
		t.Fatalf("load queued execution = %v", err)
	}
	if persisted.DestinationNodeID != "work" {
		t.Errorf("persisted destination = %q, want the choice to reach the worker", persisted.DestinationNodeID)
	}
	previous := requestJSON[executionRequestResource](t, handler, http.MethodPost, "/api/v1/workflows/"+created.ID+"/run",
		map[string]any{"destinationNodeId": "work", "destinationMode": "exclusive"}, http.StatusAccepted)
	if previous.DestinationMode != "exclusive" {
		t.Errorf("destination mode = %q, want exclusive echoed", previous.DestinationMode)
	}

	// The body without the new fields queues what it always has.
	whole := requestJSON[executionRequestResource](t, handler, http.MethodPost, "/api/v1/workflows/"+created.ID+"/run", nil, http.StatusAccepted)
	if whole.DestinationNodeID != "" || whole.DestinationMode != "" || whole.ReusedExecutionID != "" || whole.Draft {
		t.Errorf("an ordinary run = %+v, want no partial-run fields", whole)
	}

	for _, body := range []map[string]any{
		{"destinationNodeId": "nowhere"},
		// Nothing delivers items to a trigger, so it has no previous nodes.
		{"destinationNodeId": "manual", "destinationMode": "exclusive"},
	} {
		problem := requestValidationProblem(t, handler, http.MethodPost, "/api/v1/workflows/"+created.ID+"/run", body)
		if got, want := problem.Errors[0].Value.NodeID, body["destinationNodeId"]; got != want {
			t.Errorf("%v: validation issue node = %q, want %q", body, got, want)
		}
	}
	requestProblem(t, handler, http.MethodPost, "/api/v1/workflows/"+created.ID+"/run",
		map[string]any{"destinationNodeId": "work", "destinationMode": "sideways"}, http.StatusUnprocessableEntity)
}

// manualThenSet is a trigger feeding one Set node, "work".
func manualThenSet(name string) workflow.Document {
	document := validManualWorkflow(name)
	document.Nodes = append(document.Nodes, workflow.Node{
		ID: "work", Name: "Work", Type: "kilasflow.set", TypeVersion: workflow.V(1),
		Parameters: map[string]any{"assignments": map[string]any{"seen": "yes"}},
	})
	document.Connections = []workflow.Connection{{
		ID: "c1", Kind: workflow.ConnectionMain,
		Source: workflow.Endpoint{NodeID: "manual", Port: "main"},
		Target: workflow.Endpoint{NodeID: "work", Port: "main"},
	}}
	return document
}

// TestWorkflowAPIRunsAnUnsavedDraftWithoutCreatingARevision is FEAT-70j6dn's
// draft run: Execute on the editor's unsaved canvas. The document in the
// request runs, no revision appears, the execution says it ran a draft and
// answers with that draft, and a draft a save would refuse is refused here.
func TestWorkflowAPIRunsAnUnsavedDraftWithoutCreatingARevision(t *testing.T) {
	// The server with a runtime behind it, so the execution reads back.
	handler, _, workflowID, executions := embedServerWithExecutions(t)
	created := requestJSON[workflowResource](t, handler, http.MethodGet, "/api/v1/workflows/"+workflowID, nil, http.StatusOK)
	path := "/api/v1/workflows/" + created.ID + "/run-draft"

	run := requestJSON[executionRequestResource](t, handler, http.MethodPost, path,
		map[string]any{"document": workflowDraft(manualThenSet("Unsaved")), "destinationNodeId": "work"}, http.StatusAccepted)
	if !run.Draft || run.WorkflowVersionID != created.LatestVersion.ID || run.DestinationNodeID != "work" {
		t.Errorf("draft run = %+v, want draft: true beside revision %s, stopping at work", run, created.LatestVersion.ID)
	}
	stored := requestJSON[workflowResource](t, handler, http.MethodGet, "/api/v1/workflows/"+workflowID, nil, http.StatusOK)
	if stored.LatestVersion.ID != created.LatestVersion.ID || stored.LatestVersion.Revision != 1 || stored.Name != created.Name {
		t.Errorf("after a draft run the workflow is %q at revision %d, want it untouched at revision 1", stored.Name, stored.LatestVersion.Revision)
	}

	// What a worker claims is the draft, not the revision beside it.
	_, claimed, found, err := executions.ClaimNext(context.Background(), "test-worker", time.Now().Add(time.Minute))
	if err != nil || !found {
		t.Fatalf("ClaimNext() = %v, %v, want the draft run", found, err)
	}
	if len(claimed.Nodes) != 2 || claimed.ID != created.ID {
		t.Errorf("the worker claimed %d nodes under id %q, want the draft's 2 under the workflow's own id", len(claimed.Nodes), claimed.ID)
	}

	// The execution answers with the document that ran.
	type ranDocument struct {
		Document workflow.Document `json:"document"`
		Draft    bool              `json:"draft"`
	}
	ran := requestJSON[ranDocument](t, handler, http.MethodGet, "/api/v1/executions/"+run.ID+"/document", nil, http.StatusOK)
	if len(ran.Document.Nodes) != 2 || ran.Document.Name != "Unsaved" || !ran.Draft {
		t.Errorf("GET document = %q with %d nodes (draft %v), want the draft that ran", ran.Document.Name, len(ran.Document.Nodes), ran.Draft)
	}
	saved := requestJSON[executionRequestResource](t, handler, http.MethodPost, "/api/v1/workflows/"+created.ID+"/run", nil, http.StatusAccepted)
	revision := requestJSON[ranDocument](t, handler, http.MethodGet, "/api/v1/executions/"+saved.ID+"/document", nil, http.StatusOK)
	if len(revision.Document.Nodes) != 1 || revision.Draft {
		t.Errorf("GET document of a saved run has %d nodes (draft %v), want the revision's 1", len(revision.Document.Nodes), revision.Draft)
	}

	// A draft is held to what a save and a run are held to.
	unknown := manualThenSet("Unknown node")
	unknown.Nodes[1].Type = "kilasflow.doesNotExist"
	requestValidationProblem(t, handler, http.MethodPost, path, map[string]any{"document": workflowDraft(unknown)})
	nameless := manualThenSet("")
	requestProblem(t, handler, http.MethodPost, path, map[string]any{"document": workflowDraft(nameless)}, http.StatusUnprocessableEntity)
	requestProblem(t, handler, http.MethodPost, path, map[string]any{}, http.StatusUnprocessableEntity)
	// And to a workflow that exists: a draft cannot be run into being.
	requestProblem(t, handler, http.MethodPost, "/api/v1/workflows/wf_missing/run-draft",
		map[string]any{"document": workflowDraft(manualThenSet("Nowhere"))}, http.StatusNotFound)
}

func TestWorkflowAPIManualRunPinsRevisionCurrentAtPersistence(t *testing.T) {
	_, workflows, executions := newWorkflowAPI(t)
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}

	initialHandler := newTestServer(t, api.Deps{
		DB:           stubPinger{},
		NodeRegistry: registry,
		Workflows:    workflows,
		Executions:   executions,
	})
	created := createWorkflow(t, initialHandler, validManualWorkflow("Revision one"))

	latestDraft := validManualWorkflow("Revision two")
	latestDraft.ID = created.ID
	interleavingExecutions := &saveBeforeExecutionStore{
		GORMExecutionStore: executions,
		before: func() error {
			_, err := workflows.SaveDraft(context.Background(), repository.TenantScope{ID: repository.DefaultTenantID}, latestDraft)
			return err
		},
	}
	handler := newTestServer(t, api.Deps{
		DB:           stubPinger{},
		NodeRegistry: registry,
		Workflows:    workflows,
		Executions:   interleavingExecutions,
	})

	run := requestJSON[executionRequestResource](t, handler, http.MethodPost, "/api/v1/workflows/"+created.ID+"/run", nil, http.StatusAccepted)
	stored, err := workflows.Get(context.Background(), repository.TenantScope{ID: repository.DefaultTenantID}, created.ID)
	if err != nil {
		t.Fatalf("Get() after run = %v", err)
	}
	if got, want := stored.LatestVersion.Revision, 2; got != want {
		t.Fatalf("latest revision = %d, want %d", got, want)
	}
	if got, want := run.WorkflowVersionID, stored.LatestVersion.ID; got != want {
		t.Errorf("queued execution version = %q, want current revision %q", got, want)
	}
}

func TestWorkflowAPIOpenAPIDocumentsLifecycleResponseStatuses(t *testing.T) {
	handler, _, _ := newWorkflowAPI(t)
	recorder := get(t, handler, "/api/openapi.json")
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET OpenAPI status = %d, want 200 (body: %s)", recorder.Code, recorder.Body)
	}
	var document struct {
		Paths map[string]map[string]struct {
			Responses map[string]json.RawMessage `json:"responses"`
		} `json:"paths"`
		Components struct {
			Schemas map[string]struct {
				Properties map[string]json.RawMessage `json:"properties"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.NewDecoder(recorder.Body).Decode(&document); err != nil {
		t.Fatalf("decode OpenAPI document = %v", err)
	}
	for _, test := range []struct {
		path, method, status string
	}{
		{"/api/v1/workflows", http.MethodPost, "201"},
		{"/api/v1/workflows/{id}", http.MethodDelete, "204"},
		{"/api/v1/workflows/{id}/run", http.MethodPost, "202"},
		{"/api/v1/executions/{id}/cancel", http.MethodPost, "202"},
		{"/api/v1/executions/{id}", http.MethodGet, "200"},
	} {
		path, found := document.Paths[test.path]
		if !found {
			t.Errorf("OpenAPI paths do not contain %q: %#v", test.path, document.Paths)
			continue
		}
		operation, found := path[strings.ToLower(test.method)]
		if !found {
			t.Errorf("OpenAPI methods for %q do not contain %q: %#v", test.path, test.method, path)
			continue
		}
		if _, found := operation.Responses[test.status]; !found {
			t.Errorf("OpenAPI %s %s responses = %#v, want %s", test.method, test.path, operation.Responses, test.status)
		}
	}
	input, found := document.Components.Schemas["WorkflowDocumentInput"]
	if !found {
		t.Fatalf("OpenAPI schemas do not contain WorkflowDocumentInput: %#v", document.Components.Schemas)
	}
	if _, exposesID := input.Properties["id"]; exposesID {
		t.Error("workflow write schema exposes server-owned id")
	}
}

func newWorkflowAPI(t *testing.T) (http.Handler, *repository.GORMWorkflowStore, *repository.GORMExecutionStore) {
	return newWorkflowAPIWithController(t, nil)
}

// newWorkflowAPIWithEmbed builds one server that has the real repositories and
// an embed issuer, so an embed test exercises the same handlers the dashboard
// uses rather than a parallel stack.
func newWorkflowAPIWithEmbed(t *testing.T, issuer *embed.Issuer) (http.Handler, string, *repository.GORMExecutionStore) {
	t.Helper()
	return newWorkflowAPIWithEmbedConfig(t, issuer, config.Config{})
}

// newWorkflowAPIWithEmbedConfig is newWorkflowAPIWithEmbed on a configuration
// of the caller's; the zero value is replaced by the defaults, as everywhere.
func newWorkflowAPIWithEmbedConfig(t *testing.T, issuer *embed.Issuer, cfg config.Config) (http.Handler, string, *repository.GORMExecutionStore) {
	t.Helper()
	db, err := database.Open(context.Background(), config.Database{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "embed.db"),
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("database.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("database.Migrate() error = %v", err)
	}
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	// A real cipher, not nil: the embed confinement is checked against the
	// credential ids a document references, so a test that needs one stored has
	// to be able to store it. With a nil cipher every credential write answers
	// "credential encryption is not configured".
	cipherKey := make([]byte, credentials.KeySize)
	for index := range cipherKey {
		cipherKey[index] = byte(index + 1)
	}
	cipher, err := credentials.NewCipher(cipherKey)
	if err != nil {
		t.Fatalf("NewCipher() error = %v", err)
	}
	executions := repository.NewExecutionStore(db.DB)
	runtime, err := engine.NewService(engine.ServiceDeps{
		Executions: executions, Catalog: registry, Runner: engine.NewRunner(engine.NewRegistry()),
		Events: events.NewBroker(events.BrokerOptions{}), WorkerID: "embed-test", DefaultTimeout: time.Second,
	})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	handler := newTestServer(t, api.Deps{
		Config:              cfg,
		DB:                  db,
		NodeRegistry:        registry,
		Workflows:           repository.NewWorkflowStore(db.DB).WithWebhooks(webhook.Extract(registry, nodes.WebhookPath)),
		Executions:          executions,
		Credentials:         repository.NewCredentialStore(db.DB, cipher),
		ExecutionController: runtime,
		Events:              events.NewBroker(events.BrokerOptions{}),
		EmbedIssuer:         issuer,
	})
	created := createWorkflow(t, handler, validManualWorkflow("Embeddable"))
	return handler, created.ID, executions
}

func newWorkflowAPIWithController(t *testing.T, controller handlers.ExecutionController, edits ...func(*api.Deps)) (http.Handler, *repository.GORMWorkflowStore, *repository.GORMExecutionStore) {
	t.Helper()
	db, err := database.Open(context.Background(), config.Database{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "workflows.db"),
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("database.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("database.Migrate() error = %v", err)
	}
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	// The same webhook extractor production wires, so an API test exercises
	// binding and route minting rather than silently skipping both.
	workflows := repository.NewWorkflowStore(db.DB).
		WithWebhooks(webhook.Extract(registry, nodes.WebhookPath))
	executions := repository.NewExecutionStore(db.DB)
	deps := api.Deps{
		DB:                  db,
		NodeRegistry:        registry,
		Workflows:           workflows,
		Executions:          executions,
		ExecutionController: controller,
	}
	for _, edit := range edits {
		edit(&deps)
	}
	return newTestServer(t, deps), workflows, executions
}

func createWorkflow(t *testing.T, handler http.Handler, document workflow.Document) workflowResource {
	t.Helper()
	return requestJSON[workflowResource](t, handler, http.MethodPost, "/api/v1/workflows", workflowDraft(document), http.StatusCreated)
}

func workflowDraft(document workflow.Document) workflowDraftRequest {
	return workflowDraftRequest{
		SchemaVersion: document.SchemaVersion,
		Name:          document.Name,
		Nodes:         document.Nodes,
		Connections:   document.Connections,
		Settings:      document.Settings,
	}
}

func validManualWorkflow(name string) workflow.Document {
	return workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		Name:          name,
		Nodes: []workflow.Node{{
			ID:          "manual",
			Name:        "Manual Trigger",
			Type:        "kilasflow.manual",
			TypeVersion: workflow.V(1),
			Position:    workflow.Position{},
		}},
		Connections: []workflow.Connection{},
		Settings:    map[string]any{},
	}
}

func requestJSON[T any](t *testing.T, handler http.Handler, method, path string, body any, wantStatus int) T {
	t.Helper()
	var contents io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal request body = %v", err)
		}
		contents = bytes.NewReader(encoded)
	}
	request := httptest.NewRequest(method, path, contents)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != wantStatus {
		t.Fatalf("%s %s status = %d, want %d (body: %s)", method, path, recorder.Code, wantStatus, recorder.Body)
	}
	var decoded T
	if wantStatus != http.StatusNoContent {
		if err := json.NewDecoder(recorder.Body).Decode(&decoded); err != nil {
			t.Fatalf("decode %s %s response = %v", method, path, err)
		}
	}
	return decoded
}

func requestProblem(t *testing.T, handler http.Handler, method, path string, body any, wantStatus int) {
	t.Helper()
	var contents io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal problem request body = %v", err)
		}
		contents = bytes.NewReader(encoded)
	}
	request := httptest.NewRequest(method, path, contents)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != wantStatus {
		t.Fatalf("%s %s status = %d, want %d (body: %s)", method, path, recorder.Code, wantStatus, recorder.Body)
	}
	if got, want := recorder.Header().Get("Content-Type"), "application/problem+json"; got != want {
		t.Errorf("problem content type = %q, want %q", got, want)
	}
}

func requestValidationProblem(t *testing.T, handler http.Handler, method, path string, body any) struct {
	Errors []struct {
		Value struct {
			Code   string `json:"code"`
			NodeID string `json:"nodeId"`
		} `json:"value"`
	} `json:"errors"`
} {
	t.Helper()
	var contents io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal request body = %v", err)
		}
		contents = bytes.NewReader(encoded)
	}
	request := httptest.NewRequest(method, path, contents)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("%s %s status = %d, want 422 (body: %s)", method, path, recorder.Code, recorder.Body)
	}
	var problem struct {
		Errors []struct {
			Value struct {
				Code   string `json:"code"`
				NodeID string `json:"nodeId"`
			} `json:"value"`
		} `json:"errors"`
	}
	if err := json.NewDecoder(recorder.Body).Decode(&problem); err != nil {
		t.Fatalf("decode validation problem = %v", err)
	}
	if len(problem.Errors) == 0 {
		t.Fatalf("validation problem errors = %#v, want at least one issue", problem)
	}
	return problem
}

type executionSummary struct {
	ID                string `json:"id"`
	WorkflowID        string `json:"workflowId"`
	WorkflowVersionID string `json:"workflowVersionId"`
	Status            string `json:"status"`
	Trigger           string `json:"trigger"`
	StartedAt         string `json:"startedAt"`
	FinishedAt        string `json:"finishedAt"`
	DurationMs        *int64 `json:"durationMs"`
}

type executionListResource struct {
	Items      []executionSummary `json:"items"`
	NextCursor string             `json:"nextCursor"`
}

func TestExecutionAPIListsHistoryNewestFirstWithFiltersAndPaging(t *testing.T) {
	handler, _, executions := newWorkflowAPI(t)
	created := createWorkflow(t, handler, validManualWorkflow("History"))
	other := createWorkflow(t, handler, validManualWorkflow("Other history"))

	tenant := repository.TenantScope{ID: repository.DefaultTenantID}
	base := time.Now().UTC().Add(-time.Hour)
	queued := make([]string, 0, 3)
	for index, status := range []execution.Status{execution.StatusSucceeded, execution.StatusFailed, execution.StatusSucceeded} {
		record, err := executions.Create(context.Background(), tenant, execution.Record{
			WorkflowID:        created.ID,
			WorkflowVersionID: created.LatestVersion.ID,
			Status:            status,
			Trigger:           execution.TriggerManual,
			StartedAt:         base.Add(time.Duration(index) * time.Minute),
		})
		if err != nil {
			t.Fatalf("Create() error = %v", err)
		}
		queued = append(queued, record.ID)
	}
	if _, err := executions.Create(context.Background(), tenant, execution.Record{
		WorkflowID:        other.ID,
		WorkflowVersionID: other.LatestVersion.ID,
		Status:            execution.StatusQueued,
		Trigger:           execution.TriggerSchedule,
		StartedAt:         base.Add(10 * time.Minute),
	}); err != nil {
		t.Fatalf("Create() other workflow error = %v", err)
	}

	page := requestJSON[executionListResource](t, handler, http.MethodGet, "/api/v1/executions?limit=2", nil, http.StatusOK)
	if len(page.Items) != 2 {
		t.Fatalf("page items = %d, want 2", len(page.Items))
	}
	if page.Items[0].Trigger != string(execution.TriggerSchedule) {
		t.Errorf("first item trigger = %q, want the newest execution", page.Items[0].Trigger)
	}
	if page.NextCursor == "" {
		t.Fatal("expected a next cursor while more history remains")
	}

	next := requestJSON[executionListResource](t, handler, http.MethodGet, "/api/v1/executions?limit=2&cursor="+page.NextCursor, nil, http.StatusOK)
	if len(next.Items) != 2 || next.Items[0].ID != queued[1] || next.Items[1].ID != queued[0] {
		t.Fatalf("second page = %#v, want the two oldest executions", next.Items)
	}

	byWorkflow := requestJSON[executionListResource](t, handler, http.MethodGet, "/api/v1/executions?workflowId="+created.ID+"&status=succeeded", nil, http.StatusOK)
	if len(byWorkflow.Items) != 2 {
		t.Fatalf("filtered items = %d, want 2", len(byWorkflow.Items))
	}
	for _, item := range byWorkflow.Items {
		if item.WorkflowID != created.ID || item.Status != string(execution.StatusSucceeded) {
			t.Errorf("filter leaked %#v", item)
		}
	}

	requestProblem(t, handler, http.MethodGet, "/api/v1/executions?cursor=not-a-real-cursor", nil, http.StatusBadRequest)
	requestProblem(t, handler, http.MethodGet, "/api/v1/executions?status=not-a-status", nil, http.StatusUnprocessableEntity)
}

// Every trigger a run can be recorded with is a filter the listing accepts.
// The embedded execution list offers each one, and a trigger the history held
// but the filter refused (hostEvent did) answered 422 rather than its runs.
func TestExecutionAPIFiltersHistoryByEveryRecordedTrigger(t *testing.T) {
	handler, _, executions := newWorkflowAPI(t)
	created := createWorkflow(t, handler, validManualWorkflow("Triggers"))

	tenant := repository.TenantScope{ID: repository.DefaultTenantID}
	base := time.Now().UTC().Add(-time.Hour)
	triggers := []execution.Trigger{
		execution.TriggerManual, execution.TriggerWebhook, execution.TriggerSchedule,
		execution.TriggerPoll, execution.TriggerQueue, execution.TriggerHostEvent, execution.TriggerTool,
		execution.TriggerSubworkflow,
	}
	for index, trigger := range triggers {
		if _, err := executions.Create(context.Background(), tenant, execution.Record{
			WorkflowID:        created.ID,
			WorkflowVersionID: created.LatestVersion.ID,
			Status:            execution.StatusSucceeded,
			Trigger:           trigger,
			StartedAt:         base.Add(time.Duration(index) * time.Minute),
		}); err != nil {
			t.Fatalf("Create(%s) error = %v", trigger, err)
		}
	}

	for _, trigger := range triggers {
		page := requestJSON[executionListResource](t, handler, http.MethodGet,
			"/api/v1/executions?workflowId="+created.ID+"&trigger="+string(trigger), nil, http.StatusOK)
		if len(page.Items) != 1 || page.Items[0].Trigger != string(trigger) {
			t.Errorf("trigger=%s listed %#v, want the one run it started", trigger, page.Items)
		}
	}
	requestProblem(t, handler, http.MethodGet, "/api/v1/executions?trigger=not-a-trigger", nil, http.StatusUnprocessableEntity)
}

func TestExecutionAPIReportsDurationForFinishedRuns(t *testing.T) {
	handler, _, executions := newWorkflowAPI(t)
	created := createWorkflow(t, handler, validManualWorkflow("Duration"))

	startedAt := time.Now().UTC().Add(-time.Minute)
	finishedAt := startedAt.Add(1500 * time.Millisecond)
	if _, err := executions.Create(context.Background(), repository.TenantScope{ID: repository.DefaultTenantID}, execution.Record{
		WorkflowID:        created.ID,
		WorkflowVersionID: created.LatestVersion.ID,
		Status:            execution.StatusSucceeded,
		Trigger:           execution.TriggerManual,
		StartedAt:         startedAt,
		FinishedAt:        &finishedAt,
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	page := requestJSON[executionListResource](t, handler, http.MethodGet, "/api/v1/executions", nil, http.StatusOK)
	if len(page.Items) != 1 {
		t.Fatalf("items = %d, want 1", len(page.Items))
	}
	if page.Items[0].DurationMs == nil || *page.Items[0].DurationMs != 1500 {
		t.Errorf("durationMs = %v, want 1500", page.Items[0].DurationMs)
	}
}

func TestExecutionAPIRedactsCredentialsInResponses(t *testing.T) {
	finished := time.Now().UTC()
	controller := &recordingExecutionController{record: execution.Record{
		ID: "exec-secret", WorkflowID: "wf-1", WorkflowVersionID: "wfv-1",
		Status: execution.StatusSucceeded, Trigger: execution.TriggerWebhook,
		Input:      json.RawMessage(`{"headers":{"Authorization":"Bearer super-secret-token"}}`),
		Output:     json.RawMessage(`{"cookie":"sid=leaky"}`),
		FinishedAt: &finished,
		NodeRuns: []execution.NodeRun{{
			NodeID: "http", Attempt: 1, Sequence: 1, Status: execution.StatusSucceeded,
			Input: json.RawMessage(`{"apiKey":"sk-live-99"}`),
			// Stored as the caller got it, cookie and token included.
			Response: json.RawMessage(`{"body":"{\"token\":\"handed-out\"}","headers":{"Set-Cookie":"sid=handed-over"}}`),
		}},
	}}
	handler := newTestServer(t, api.Deps{DB: stubPinger{}, ExecutionController: controller})

	request := httptest.NewRequest(http.MethodGet, "/api/v1/executions/exec-secret", nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", recorder.Code, recorder.Body)
	}
	body := recorder.Body.String()
	for _, secret := range []string{"super-secret-token", "sid=leaky", "sk-live-99", "handed-out", "handed-over"} {
		if strings.Contains(body, secret) {
			t.Errorf("execution response leaked %q: %s", secret, body)
		}
	}
}

func TestWorkflowAPIReturnsThePinnedRevisionAnExecutionRan(t *testing.T) {
	handler, _, _ := newWorkflowAPI(t)
	created := createWorkflow(t, handler, validManualWorkflow("Pinned"))
	pinnedVersionID := created.LatestVersion.ID

	updated := requestJSON[workflowResource](t, handler, http.MethodPut, "/api/v1/workflows/"+created.ID, workflowDraft(validManualWorkflow("Renamed")), http.StatusOK)
	if updated.LatestVersion.ID == pinnedVersionID {
		t.Fatal("expected the update to create a new revision")
	}

	// An execution inspector replays the revision that actually ran, so reading
	// a superseded version by ID must keep working after later saves.
	version := requestJSON[workflowVersionResource](t, handler, http.MethodGet,
		"/api/v1/workflows/"+created.ID+"/versions/"+pinnedVersionID, nil, http.StatusOK)
	if version.ID != pinnedVersionID || version.Revision != 1 || version.Document.Name != "Pinned" {
		t.Fatalf("pinned version = %#v, want revision 1 named Pinned", version)
	}

	requestProblem(t, handler, http.MethodGet, "/api/v1/workflows/"+created.ID+"/versions/wfv_missing", nil, http.StatusNotFound)

	// A version ID belonging to a different workflow must not be readable
	// through this workflow's path.
	other := createWorkflow(t, handler, validManualWorkflow("Other"))
	requestProblem(t, handler, http.MethodGet, "/api/v1/workflows/"+created.ID+"/versions/"+other.LatestVersion.ID, nil, http.StatusNotFound)
}

type credentialResource struct {
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	Type           string            `json:"type"`
	Fields         map[string]string `json:"fields"`
	AllowedDomains []string          `json:"allowedDomains"`
	Connected      *bool             `json:"connected"`
	ConnectedAs    string            `json:"connectedAs"`
}

type credentialTypeResource struct {
	ID     string `json:"id"`
	Fields []struct {
		Key    string `json:"key"`
		Secret bool   `json:"secret"`
	} `json:"fields"`
}

func TestCredentialAPINeverDisclosesASecretAfterItIsStored(t *testing.T) {
	handler, credentialStore := newCredentialAPI(t)

	created := requestJSON[credentialResource](t, handler, http.MethodPost, "/api/v1/credentials", map[string]any{
		"name":           "Partner API",
		"type":           "httpBasicAuth",
		"fields":         map[string]string{"user": "ada", "password": "hunter2"},
		"allowedDomains": []string{"api.partner.test"},
	}, http.StatusCreated)

	if created.Fields["user"] != "ada" {
		t.Errorf("non-secret field = %q, want it returned", created.Fields["user"])
	}
	if strings.Contains(created.Fields["password"], "hunter2") {
		t.Fatalf("create response disclosed the secret: %#v", created.Fields)
	}

	// Neither list nor get may disclose it either, on any later request.
	listed := requestJSON[[]credentialResource](t, handler, http.MethodGet, "/api/v1/credentials", nil, http.StatusOK)
	fetched := requestJSON[credentialResource](t, handler, http.MethodGet, "/api/v1/credentials/"+created.ID, nil, http.StatusOK)
	for _, body := range []any{listed, fetched} {
		encoded, _ := json.Marshal(body)
		if strings.Contains(string(encoded), "hunter2") {
			t.Errorf("credential read disclosed the secret: %s", encoded)
		}
	}

	// The stored payload itself must be ciphertext, not JSON with the password.
	record, fields, err := credentialStore.Resolve(context.Background(), repository.TenantScope{ID: repository.DefaultTenantID}, created.ID)
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if fields["password"] != "hunter2" || record.Name != "Partner API" {
		t.Fatalf("Resolve() = (%#v, %#v), want the original payload", record, fields)
	}
}

func TestCredentialAPIKeepsAStoredSecretWhenOnlyTheNameChanges(t *testing.T) {
	handler, credentialStore := newCredentialAPI(t)
	created := requestJSON[credentialResource](t, handler, http.MethodPost, "/api/v1/credentials", map[string]any{
		"name": "Original", "type": "httpBearerAuth", "fields": map[string]string{"token": "keep-me"},
	}, http.StatusCreated)

	// The client only ever saw the placeholder, so sending it back must not
	// blank the stored token.
	requestJSON[credentialResource](t, handler, http.MethodPut, "/api/v1/credentials/"+created.ID, map[string]any{
		"name": "Renamed", "fields": map[string]string{"token": created.Fields["token"]},
	}, http.StatusOK)

	_, fields, err := credentialStore.Resolve(context.Background(), repository.TenantScope{ID: repository.DefaultTenantID}, created.ID)
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if fields["token"] != "keep-me" {
		t.Errorf("stored token = %q, want it preserved", fields["token"])
	}
}

func TestCredentialAPIRejectsInvalidPayloadsAndExposesTypeMetadata(t *testing.T) {
	handler, _ := newCredentialAPI(t)

	requestProblem(t, handler, http.MethodPost, "/api/v1/credentials", map[string]any{
		"name": "Missing password", "type": "httpBasicAuth", "fields": map[string]string{"user": "ada"},
	}, http.StatusUnprocessableEntity)
	requestProblem(t, handler, http.MethodPost, "/api/v1/credentials", map[string]any{
		"name": "Unknown type", "type": "nope", "fields": map[string]string{},
	}, http.StatusUnprocessableEntity)
	requestProblem(t, handler, http.MethodGet, "/api/v1/credentials/cred_missing", nil, http.StatusNotFound)

	types := requestJSON[[]credentialTypeResource](t, handler, http.MethodGet, "/api/v1/credential-types", nil, http.StatusOK)
	if len(types) == 0 {
		t.Fatal("credential types are not exposed")
	}
	for _, definition := range types {
		if len(definition.Fields) == 0 {
			t.Errorf("credential type %q has no field metadata", definition.ID)
		}
	}
}

func TestNodeCatalogueIncludesHTTPRequest(t *testing.T) {
	handler, _, _ := newWorkflowAPI(t)

	definitions := requestJSON[[]struct {
		Type       string `json:"type"`
		Parameters []struct {
			Key string `json:"key"`
		} `json:"parameters"`
	}](t, handler, http.MethodGet, "/api/v1/node-types", nil, http.StatusOK)

	for _, definition := range definitions {
		if definition.Type != "kilasflow.httpRequest" {
			continue
		}
		keys := map[string]bool{}
		for _, parameter := range definition.Parameters {
			keys[parameter.Key] = true
		}
		for _, required := range []string{"method", "url", "headers", "body", "responseFormat"} {
			if !keys[required] {
				t.Errorf("HTTP Request metadata is missing parameter %q", required)
			}
		}
		return
	}
	t.Fatal("HTTP Request is not in the node catalogue")
}

func newCredentialAPI(t *testing.T) (http.Handler, *repository.GORMCredentialStore) {
	t.Helper()
	db, err := database.Open(context.Background(), config.Database{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "credentials.db"),
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("database.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("database.Migrate() error = %v", err)
	}
	key := make([]byte, credentials.KeySize)
	for index := range key {
		key[index] = byte(index + 1)
	}
	cipher, err := credentials.NewCipher(key)
	if err != nil {
		t.Fatalf("NewCipher() error = %v", err)
	}
	store := repository.NewCredentialStore(db.DB, cipher)
	return newTestServer(t, api.Deps{DB: db, Credentials: store}), store
}

type importedWorkflowResource struct {
	Workflow    workflowResource `json:"workflow"`
	Unsupported []struct {
		Severity string `json:"severity"`
		NodeName string `json:"nodeName"`
		Field    string `json:"field"`
		Type     string `json:"type"`
		Reason   string `json:"reason"`
	} `json:"unsupported"`
	Webhooks []struct {
		NodeID string `json:"nodeId"`
		Method string `json:"method"`
		Path   string `json:"path"`
		URL    string `json:"url"`
	} `json:"webhooks"`
}

// webhookRouteResource is one address the listing endpoint reports.
type webhookRouteResource struct {
	NodeID string `json:"nodeId"`
	Method string `json:"method"`
	Path   string `json:"path"`
	URL    string `json:"url"`
}

type exportedWorkflowResource struct {
	Format   string          `json:"format"`
	Workflow json.RawMessage `json:"workflow"`
	Lossy    []struct {
		NodeName string `json:"nodeName"`
		Reason   string `json:"reason"`
	} `json:"lossy"`
	SupportedMappings []string `json:"supportedMappings"`
}

const n8nLinear = `{
  "name": "Imported linear",
  "nodes": [
    {"id":"a","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0]},
    {"id":"b","name":"Set","type":"n8n-nodes-base.set","typeVersion":3.4,"position":[220,0],
     "parameters":{"assignments":{"assignments":[{"id":"1","name":"status","value":"ready"}]}}}
  ],
  "connections": {"Manual": {"main": [[{"node":"Set","type":"main","index":0}]]}}
}`

const n8nUnsupported = `{
  "name": "Imported with gap",
  "nodes": [
    {"id":"a","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0]},
    {"id":"b","name":"Run Command","type":"n8n-nodes-base.ssh","typeVersion":1,"position":[220,0]}
  ],
  "connections": {"Manual": {"main": [[{"node":"Run Command","type":"main","index":0}]]}}
}`

func TestWorkflowAPIImportsAnN8NWorkflowAsAnOrdinaryDraft(t *testing.T) {
	handler, _, _ := newWorkflowAPI(t)

	imported := requestJSON[importedWorkflowResource](t, handler, http.MethodPost, "/api/v1/workflows/import",
		map[string]any{"format": "n8n", "workflow": json.RawMessage(n8nLinear)}, http.StatusCreated)

	if imported.Workflow.ID == "" || imported.Workflow.LatestVersion.Revision != 1 {
		t.Fatalf("imported = %#v, want a saved first revision", imported.Workflow)
	}
	if len(imported.Unsupported) != 0 {
		t.Errorf("unsupported = %#v, want none", imported.Unsupported)
	}
	// It went through the ordinary draft path, so it reads back like any other
	// workflow and can be activated.
	requestJSON[workflowResource](t, handler, http.MethodGet, "/api/v1/workflows/"+imported.Workflow.ID, nil, http.StatusOK)
	requestJSON[workflowResource](t, handler, http.MethodPost, "/api/v1/workflows/"+imported.Workflow.ID+"/activate", nil, http.StatusOK)
}

func TestWorkflowAPIImportsAnUnsupportedNodeWithoutMakingItRunnable(t *testing.T) {
	handler, _, _ := newWorkflowAPI(t)

	imported := requestJSON[importedWorkflowResource](t, handler, http.MethodPost, "/api/v1/workflows/import",
		map[string]any{"workflow": json.RawMessage(n8nUnsupported)}, http.StatusCreated)

	if len(imported.Unsupported) == 0 {
		t.Fatal("an unsupported node was imported without being reported")
	}
	if imported.Unsupported[0].Type != "n8n-nodes-base.ssh" {
		t.Errorf("unsupported = %#v, want the exact n8n type named", imported.Unsupported[0])
	}

	// Saved and readable, so the user can see and replace the node...
	got := requestJSON[workflowResource](t, handler, http.MethodGet, "/api/v1/workflows/"+imported.Workflow.ID, nil, http.StatusOK)
	if len(got.LatestVersion.Document.Nodes) != 2 {
		t.Fatalf("nodes = %d, want the unsupported node kept visible", len(got.LatestVersion.Document.Nodes))
	}
	// ...but it can never be activated or run.
	requestProblem(t, handler, http.MethodPost, "/api/v1/workflows/"+imported.Workflow.ID+"/activate", nil, http.StatusUnprocessableEntity)
	requestProblem(t, handler, http.MethodPost, "/api/v1/workflows/"+imported.Workflow.ID+"/run", nil, http.StatusUnprocessableEntity)
}

func TestWorkflowAPIRejectsMalformedImportInput(t *testing.T) {
	handler, _, _ := newWorkflowAPI(t)

	requestProblem(t, handler, http.MethodPost, "/api/v1/workflows/import",
		map[string]any{"workflow": json.RawMessage(`{"name":"x","nodes":[]}`)}, http.StatusUnprocessableEntity)
	requestProblem(t, handler, http.MethodPost, "/api/v1/workflows/import",
		map[string]any{"format": "zapier", "workflow": json.RawMessage(n8nLinear)}, http.StatusUnprocessableEntity)
}

func TestWorkflowAPIExportsN8NJSON(t *testing.T) {
	handler, _, _ := newWorkflowAPI(t)
	imported := requestJSON[importedWorkflowResource](t, handler, http.MethodPost, "/api/v1/workflows/import",
		map[string]any{"workflow": json.RawMessage(n8nLinear)}, http.StatusCreated)

	exported := requestJSON[exportedWorkflowResource](t, handler, http.MethodGet,
		"/api/v1/workflows/"+imported.Workflow.ID+"/export", nil, http.StatusOK)

	if exported.Format != "n8n" || len(exported.SupportedMappings) == 0 {
		t.Fatalf("export = %#v, want the format and advertised mappings", exported)
	}
	var document struct {
		Name  string `json:"name"`
		Nodes []struct {
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"nodes"`
		Connections map[string]map[string][][]struct {
			Node string `json:"node"`
		} `json:"connections"`
	}
	if err := json.Unmarshal(exported.Workflow, &document); err != nil {
		t.Fatalf("decode exported workflow = %v", err)
	}
	if len(document.Nodes) != 2 || document.Nodes[0].Type != "n8n-nodes-base.manualTrigger" {
		t.Fatalf("exported nodes = %#v, want n8n node types", document.Nodes)
	}
	if document.Connections["Manual"]["main"][0][0].Node != "Set" {
		t.Fatalf("exported connections = %#v, want name-keyed edges", document.Connections)
	}

	requestProblem(t, handler, http.MethodGet, "/api/v1/workflows/"+imported.Workflow.ID+"/export?format=zapier", nil, http.StatusUnprocessableEntity)
	requestProblem(t, handler, http.MethodGet, "/api/v1/workflows/wf_missing/export", nil, http.StatusNotFound)
}

// n8nWebhookTemplate is shaped like an imported template: a hardcoded webhook
// path, exactly as every n8n template on the internet ships.
const n8nWebhookTemplate = `{
  "name": "WAHA chatting",
  "nodes": [
    {"id":"a","name":"WAHA Webhook","type":"n8n-nodes-base.webhook","typeVersion":2,"position":[0,0],
     "parameters":{"path":"waha-webhook","httpMethod":"POST","responseMode":"onReceived"}}
  ],
  "connections": {}
}`

// TestImportReportsTheWebhookAddressToPasteIntoTheSender is what makes an
// imported webhook workflow usable.
//
// The public route is opaque and minted rather than taken from the template's
// path, so the caller cannot construct the URL themselves — and without it in
// the response they have an imported workflow and no way to learn where to send
// anything, which is the same failure as not importing it.
func TestImportReportsTheWebhookAddressToPasteIntoTheSender(t *testing.T) {
	handler, _, _ := newWorkflowAPI(t)

	imported := requestJSON[importedWorkflowResource](t, handler, http.MethodPost, "/api/v1/workflows/import",
		map[string]any{"format": "n8n", "workflow": json.RawMessage(n8nWebhookTemplate)}, http.StatusCreated)

	if len(imported.Webhooks) != 1 {
		t.Fatalf("webhooks = %#v, want one address for the template's trigger", imported.Webhooks)
	}
	route := imported.Webhooks[0]
	if route.Method != http.MethodPost {
		t.Errorf("method = %q, want POST", route.Method)
	}
	// The label is what the template called it, so the author recognises it.
	if route.Path != "waha-webhook" {
		t.Errorf("path label = %q, want the template's own path", route.Path)
	}
	// The address is not the label: an opaque route is what makes two tenants
	// importing the same template not collide.
	if !strings.HasPrefix(route.URL, "/webhook/") {
		t.Fatalf("url = %q, want a /webhook/ address", route.URL)
	}
	if strings.HasSuffix(route.URL, "/waha-webhook") {
		t.Errorf("url = %q, want an opaque route rather than the template's path", route.URL)
	}

	// Activating must not change the address that was already reported.
	requestJSON[workflowResource](t, handler, http.MethodPost,
		"/api/v1/workflows/"+imported.Workflow.ID+"/activate", nil, http.StatusOK)

	again := requestJSON[importedWorkflowResource](t, handler, http.MethodPost, "/api/v1/workflows/import",
		map[string]any{"format": "n8n", "workflow": json.RawMessage(n8nWebhookTemplate)}, http.StatusCreated)
	if again.Webhooks[0].URL == route.URL {
		t.Error("a second import of the same template was given the same address")
	}
}

// TestWorkflowWebhooksListMintsOnceAndKeepsTheAddress closes the gap the E2E
// suite used to work around by reading the instance's SQLite: a natively
// authored workflow had no API read path for its own webhook address, and only
// an import reported one.
func TestWorkflowWebhooksListMintsOnceAndKeepsTheAddress(t *testing.T) {
	handler, _, _ := newWorkflowAPI(t)

	created := createWorkflow(t, handler, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, Name: "Order receiver",
		Nodes: []workflow.Node{{
			ID: "trigger", Name: "Webhook", Type: nodes.WebhookNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{"path": "orders", "httpMethod": http.MethodPost, "responseMode": "immediate"},
		}},
		Connections: []workflow.Connection{},
		Settings:    map[string]any{},
	})

	listed := requestJSON[[]webhookRouteResource](t, handler, http.MethodGet,
		"/api/v1/workflows/"+created.ID+"/webhooks", nil, http.StatusOK)
	if len(listed) != 1 {
		t.Fatalf("webhooks = %#v, want the one trigger's address", listed)
	}
	route := listed[0]
	if route.NodeID != "trigger" || route.Method != http.MethodPost || route.Path != "orders" {
		t.Errorf("route = %#v, want the trigger, its method and its path label", route)
	}
	if !regexp.MustCompile(`^/webhook/[0-9a-f]{32}$`).MatchString(route.URL) {
		t.Errorf("url = %q, want an opaque 32-hex-digit route", route.URL)
	}

	// Reading is idempotent: the address reported before activation is the
	// address that answers after it.
	again := requestJSON[[]webhookRouteResource](t, handler, http.MethodGet,
		"/api/v1/workflows/"+created.ID+"/webhooks", nil, http.StatusOK)
	if again[0].URL != route.URL {
		t.Errorf("a second read returned %q, want the same address %q", again[0].URL, route.URL)
	}

	requestJSON[workflowResource](t, handler, http.MethodPost,
		"/api/v1/workflows/"+created.ID+"/activate", nil, http.StatusOK)

	after := requestJSON[[]webhookRouteResource](t, handler, http.MethodGet,
		"/api/v1/workflows/"+created.ID+"/webhooks", nil, http.StatusOK)
	if after[0].URL != route.URL {
		t.Errorf("activation changed the address to %q, want %q", after[0].URL, route.URL)
	}

	// A workflow with nothing to route answers an empty array, not null: a
	// client iterating the body must not have to special-case its absence.
	plain := createWorkflow(t, handler, validManualWorkflow("No trigger"))
	request := httptest.NewRequest(http.MethodGet, "/api/v1/workflows/"+plain.ID+"/webhooks", nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", recorder.Code, recorder.Body)
	}
	if body := strings.TrimSpace(recorder.Body.String()); body != "[]" {
		t.Errorf("body = %q, want an empty array", body)
	}
}

func TestAResourceLocatorSurvivesSaveReloadAndExport(t *testing.T) {
	handler, _, _ := newWorkflowAPI(t)
	// Every declared mode, because the whole point of storing the mode is that
	// it comes back — a locator that lost it would render as the first mode
	// with someone else's value in it.
	for _, mode := range []string{"list", "id"} {
		t.Run(mode, func(t *testing.T) {
			locator := map[string]any{
				"__rl": true, "mode": mode, "value": "wf_target", "cachedResultName": "Enrichment",
			}
			created := createWorkflow(t, handler, workflow.Document{
				SchemaVersion: workflow.CurrentSchemaVersion, Name: "Caller " + mode,
				Nodes: []workflow.Node{
					{ID: "manual", Name: "Manual", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
					{ID: "call", Name: "Call", Type: nodes.ExecuteWorkflowNodeType, TypeVersion: workflow.V(1),
						Parameters: map[string]any{"workflowId": locator}},
				},
				Connections: []workflow.Connection{{
					ID: "c1", Kind: workflow.ConnectionMain,
					Source: workflow.Endpoint{NodeID: "manual", Port: "main"},
					Target: workflow.Endpoint{NodeID: "call", Port: "main"},
				}},
				Settings: map[string]any{},
			})

			reloaded := requestJSON[workflowResource](t, handler, http.MethodGet,
				"/api/v1/workflows/"+created.ID, nil, http.StatusOK)
			var stored map[string]any
			for _, candidate := range reloaded.LatestVersion.Document.Nodes {
				if candidate.ID == "call" {
					stored, _ = candidate.Parameters["workflowId"].(map[string]any)
				}
			}
			if stored == nil {
				t.Fatalf("the locator did not survive the round trip: %#v", reloaded.LatestVersion.Document.Nodes)
			}
			for key, want := range map[string]any{"__rl": true, "mode": mode, "value": "wf_target", "cachedResultName": "Enrichment"} {
				if stored[key] != want {
					t.Errorf("%s = %#v, want %#v", key, stored[key], want)
				}
			}

			exported := requestJSON[exportedWorkflowResource](t, handler, http.MethodGet,
				"/api/v1/workflows/"+created.ID+"/export?format=n8n", nil, http.StatusOK)
			var document struct {
				Nodes []struct {
					Name       string         `json:"name"`
					Parameters map[string]any `json:"parameters"`
				} `json:"nodes"`
			}
			if err := json.Unmarshal(exported.Workflow, &document); err != nil {
				t.Fatalf("decode export: %v", err)
			}
			for _, candidate := range document.Nodes {
				if candidate.Name != "Call" {
					continue
				}
				out, _ := candidate.Parameters["workflowId"].(map[string]any)
				if out["__rl"] != true || out["mode"] != mode || out["value"] != "wf_target" {
					t.Errorf("exported locator = %#v, want the mode and value carried", out)
				}
			}
		})
	}
}

func TestAResourceMapperSurvivesSaveAndReload(t *testing.T) {
	handler, _, _ := newWorkflowAPI(t)

	// The Set node's assignments are the nearest stored shape a registered node
	// carries; what matters here is that the document layer keeps an arbitrary
	// mapper value byte for byte, since no shipped node declares one yet — the
	// database nodes get theirs in p4-9.
	mapper := map[string]any{
		"mappingMode":     "defineBelow",
		"value":           map[string]any{"email": "ada@example.test", "tier": "gold"},
		"matchingColumns": []any{"id"},
		"schema": []any{
			map[string]any{"id": "id", "displayName": "id", "type": "number", "canBeUsedToMatch": true, "readOnly": true},
			map[string]any{"id": "email", "displayName": "email", "type": "string", "required": true},
		},
	}
	created := createWorkflow(t, handler, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, Name: "Mapped",
		Nodes: []workflow.Node{
			{ID: "manual", Name: "Manual", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "set", Name: "Set", Type: "kilasflow.set", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"assignments": map[string]any{"columns": mapper}}},
		},
		Connections: []workflow.Connection{{
			ID: "c1", Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: "manual", Port: "main"},
			Target: workflow.Endpoint{NodeID: "set", Port: "main"},
		}},
		Settings: map[string]any{},
	})

	reloaded := requestJSON[workflowResource](t, handler, http.MethodGet,
		"/api/v1/workflows/"+created.ID, nil, http.StatusOK)
	for _, candidate := range reloaded.LatestVersion.Document.Nodes {
		if candidate.ID != "set" {
			continue
		}
		assignments, _ := candidate.Parameters["assignments"].(map[string]any)
		stored, _ := assignments["columns"].(map[string]any)
		if stored == nil {
			t.Fatalf("the mapper did not survive the round trip: %#v", candidate.Parameters)
		}
		if stored["mappingMode"] != "defineBelow" {
			t.Errorf("mappingMode = %#v, want it kept", stored["mappingMode"])
		}
		values, _ := stored["value"].(map[string]any)
		if values["email"] != "ada@example.test" || values["tier"] != "gold" {
			t.Errorf("values = %#v, want both columns kept", values)
		}
		matching, _ := stored["matchingColumns"].([]any)
		if len(matching) != 1 || matching[0] != "id" {
			t.Errorf("matchingColumns = %#v, want the match kept", stored["matchingColumns"])
		}
		// The schema copy is display data the executor never trusts, but
		// dropping it would make an export lossy.
		if fields, _ := stored["schema"].([]any); len(fields) != 2 {
			t.Errorf("schema = %#v, want the persisted copy kept", stored["schema"])
		}
	}
}

// An API Endpoint's address is its /endpoints URL, under the tenant's handle,
// both in the workflow's own address list (before and after activation) and
// in the tenant-wide endpoint list, which lists only active endpoints.
func TestEndpointAddressesAreReportedUnderTheTenantHandle(t *testing.T) {
	handler, _, _ := newWorkflowAPI(t)

	created := createWorkflow(t, handler, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, Name: "Users API",
		Nodes: []workflow.Node{{
			ID: "get", Name: "Get user", Type: nodes.APIEndpointNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{"method": http.MethodGet, "version": "v1", "path": "/users/:id", "summary": "Read one user", "responseMode": "immediate"},
		}},
		Connections: []workflow.Connection{},
		Settings:    map[string]any{},
	})

	type endpointList struct {
		BaseURL string `json:"baseUrl"`
		Items   []struct {
			Method     string   `json:"method"`
			Pattern    string   `json:"pattern"`
			Version    string   `json:"version"`
			Parameters []string `json:"parameters"`
			Summary    string   `json:"summary"`
			WorkflowID string   `json:"workflowId"`
			NodeID     string   `json:"nodeId"`
			URL        string   `json:"url"`
		} `json:"items"`
	}
	empty := requestJSON[endpointList](t, handler, http.MethodGet, "/api/v1/endpoints", nil, http.StatusOK)
	if len(empty.Items) != 0 || empty.Items == nil {
		t.Errorf("endpoints before activation = %#v, want an empty array", empty.Items)
	}

	listed := requestJSON[[]webhookRouteResource](t, handler, http.MethodGet,
		"/api/v1/workflows/"+created.ID+"/webhooks", nil, http.StatusOK)
	if len(listed) != 1 {
		t.Fatalf("webhooks = %#v, want the endpoint's address", listed)
	}
	if !regexp.MustCompile(`^/endpoints/[a-z2-7]{10}/v1/users/:id$`).MatchString(listed[0].URL) {
		t.Fatalf("url = %q, want /endpoints/<handle>/v1/users/:id", listed[0].URL)
	}

	requestJSON[workflowResource](t, handler, http.MethodPost,
		"/api/v1/workflows/"+created.ID+"/activate", nil, http.StatusOK)

	all := requestJSON[endpointList](t, handler, http.MethodGet, "/api/v1/endpoints", nil, http.StatusOK)
	if len(all.Items) != 1 {
		t.Fatalf("endpoints = %#v, want the one active endpoint", all.Items)
	}
	item := all.Items[0]
	if item.Method != http.MethodGet || item.Pattern != "/v1/users/:id" || item.Version != "v1" ||
		item.Summary != "Read one user" || item.WorkflowID != created.ID || item.NodeID != "get" {
		t.Errorf("endpoint = %#v, want GET /v1/users/:id of the workflow", item)
	}
	if len(item.Parameters) != 1 || item.Parameters[0] != "id" {
		t.Errorf("parameters = %#v, want [id]", item.Parameters)
	}
	if item.URL != listed[0].URL || !strings.HasPrefix(item.URL, all.BaseURL) {
		t.Errorf("url = %q (base %q), want the address the workflow reported, %q", item.URL, all.BaseURL, listed[0].URL)
	}

	// With an API host for the workspace, both lists give the host's address.
	hosted, _, _ := newWorkflowAPIWithController(t, nil, func(deps *api.Deps) {
		deps.EndpointAddress = endpointaddr.New("https://api.example.com", repository.DefaultTenantID)
	})
	onHost := createWorkflow(t, hosted, created.LatestVersion.Document)
	requestJSON[workflowResource](t, hosted, http.MethodPost, "/api/v1/workflows/"+onHost.ID+"/activate", nil, http.StatusOK)
	hostListed := requestJSON[[]webhookRouteResource](t, hosted, http.MethodGet, "/api/v1/workflows/"+onHost.ID+"/webhooks", nil, http.StatusOK)
	hostAll := requestJSON[endpointList](t, hosted, http.MethodGet, "/api/v1/endpoints", nil, http.StatusOK)
	if len(hostListed) != 1 || hostListed[0].URL != "https://api.example.com/v1/users/:id" ||
		hostAll.BaseURL != "https://api.example.com" || len(hostAll.Items) != 1 || hostAll.Items[0].URL != hostListed[0].URL {
		t.Errorf("with an API host: webhooks %#v, list %#v, want https://api.example.com/v1/users/:id", hostListed, hostAll)
	}

	// A host of the workspace's own comes before the API host: both lists,
	// and the host itself, serve the workspace there, and only its API.
	type hostResource struct {
		Host    string `json:"host"`
		BaseURL string `json:"baseUrl"`
	}
	type hostedList struct {
		endpointList
		Host string `json:"host"`
	}
	var served []string
	owned, _, _ := newWorkflowAPIWithController(t, nil, func(deps *api.Deps) {
		var changes freshcache.Changes
		if err := repository.WatchConfiguration(deps.DB.(*database.DB).DB, changes.Changed); err != nil {
			t.Fatalf("WatchConfiguration() error = %v", err)
		}
		store := deps.Workflows.(*repository.GORMWorkflowStore)
		deps.EndpointAddress = endpointaddr.New("https://api.example.com", repository.DefaultTenantID).
			WithHosts(endpointaddr.NewHosts(store, repository.DefaultTenantID, &changes), "https://flows.example.com")
		deps.HomeTenant, deps.HostExempt = repository.DefaultTenantID, repository.DefaultTenantID
		deps.Endpoints = endpoints.NewRouter(store, pipelineFunc(func(w http.ResponseWriter, _ *http.Request, binding repository.WebhookBinding, _ map[string]any) {
			served = append(served, binding.WorkflowID)
			w.WriteHeader(http.StatusOK)
		}), nil).WithAddress(deps.EndpointAddress)
	})
	own := createWorkflow(t, owned, created.LatestVersion.Document)
	requestJSON[workflowResource](t, owned, http.MethodPost, "/api/v1/workflows/"+own.ID+"/activate", nil, http.StatusOK)
	set := requestJSON[hostResource](t, owned, http.MethodPut, "/api/v1/endpoints/host", map[string]string{"host": "API.Acme.test"}, http.StatusOK)
	if set.Host != "api.acme.test" || set.BaseURL != "https://api.acme.test" {
		t.Errorf("set host = %#v, want api.acme.test at https://api.acme.test", set)
	}
	ownListed := requestJSON[[]webhookRouteResource](t, owned, http.MethodGet, "/api/v1/workflows/"+own.ID+"/webhooks", nil, http.StatusOK)
	ownAll := requestJSON[hostedList](t, owned, http.MethodGet, "/api/v1/endpoints", nil, http.StatusOK)
	if len(ownListed) != 1 || ownListed[0].URL != "https://api.acme.test/v1/users/:id" || ownAll.Host != "api.acme.test" ||
		ownAll.BaseURL != "https://api.acme.test" || len(ownAll.Items) != 1 || ownAll.Items[0].URL != ownListed[0].URL {
		t.Errorf("with a workspace host: webhooks %#v, list %#v, want https://api.acme.test/v1/users/:id", ownListed, ownAll)
	}
	atHost := func(host, target string) int {
		request := httptest.NewRequest(http.MethodGet, target, nil)
		request.Host = host
		recorder := httptest.NewRecorder()
		owned.ServeHTTP(recorder, request)
		return recorder.Code
	}
	if code := atHost("api.acme.test", "/v1/users/7"); code != http.StatusOK || len(served) != 1 || served[0] != own.ID {
		t.Errorf("workspace host GET /v1/users/7 = %d, served %v, want the workflow", code, served)
	}
	for _, host := range []string{"api.acme.test", "api.example.com"} {
		for _, target := range []string{"/api/v1/workflows", "/api/v1/endpoints", "/api/v1/health"} {
			if code := atHost(host, target); code != http.StatusNotFound {
				t.Errorf("%s%s = %d, want 404: an API host answers the API only", host, target, code)
			}
		}
	}
	for _, refused := range []string{"api.example.com", "flows.example.com", "example.com", "https://api.acme.test", "localhost", "10.0.0.1"} {
		requestJSON[map[string]any](t, owned, http.MethodPut, "/api/v1/endpoints/host", map[string]string{"host": refused}, http.StatusUnprocessableEntity)
	}
	requestJSON[struct{}](t, owned, http.MethodDelete, "/api/v1/endpoints/host", nil, http.StatusNoContent)
	cleared := requestJSON[hostedList](t, owned, http.MethodGet, "/api/v1/endpoints", nil, http.StatusOK)
	if cleared.Host != "" || cleared.BaseURL != "https://api.example.com" {
		t.Errorf("after clearing: %#v, want the API host again", cleared)
	}
	if code := atHost("api.acme.test", "/api/v1/workflows"); code == http.StatusNotFound {
		t.Errorf("a cleared host still answered as an API host")
	}
}

// pipelineFunc serves a matched endpoint with a function.
type pipelineFunc func(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding, params map[string]any)

func (serve pipelineFunc) ServeEndpoint(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding, params map[string]any) {
	serve(w, r, binding, params)
}

// Two workflows answering the same route is a 409 naming the one already
// serving it, not a 500: /v1/users/:id and /v1/users/:userId are one route.
func TestEndpointConflictIsAConflictAtTheAPI(t *testing.T) {
	handler, _, _ := newWorkflowAPI(t)
	endpoint := func(name, path string) workflow.Document {
		return workflow.Document{
			SchemaVersion: workflow.CurrentSchemaVersion, Name: name,
			Nodes: []workflow.Node{{
				ID: "get", Name: "Get user", Type: nodes.APIEndpointNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"method": http.MethodGet, "version": "v1", "path": path, "responseMode": "immediate"},
			}},
			Connections: []workflow.Connection{}, Settings: map[string]any{},
		}
	}
	owner := createWorkflow(t, handler, endpoint("Owner", "/users/:id"))
	requestJSON[workflowResource](t, handler, http.MethodPost, "/api/v1/workflows/"+owner.ID+"/activate", nil, http.StatusOK)

	claimant := createWorkflow(t, handler, endpoint("Claimant", "/users/:userId"))
	request := httptest.NewRequest(http.MethodPost, "/api/v1/workflows/"+claimant.ID+"/activate", nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("activate the same route twice = %d (%s), want 409", recorder.Code, recorder.Body)
	}
	if body := recorder.Body.String(); !strings.Contains(body, owner.ID) || !strings.Contains(body, "GET /v1/users/:userId") {
		t.Errorf("409 body = %s, want it to name %s and the route", body, owner.ID)
	}
}
