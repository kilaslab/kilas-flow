package api_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// Readers: `kilasflow run --wait` and the editor's run view (FEAT-5xp08w).
// Both read a finished run over the API after it ends — the CLI polls
// GET /executions/{id}, the editor fetches the record and its trace when the
// live feed reports the end, and a late subscriber to the event stream gets
// a terminal frame built from the record. A run its workflow's settings say
// not to keep must answer all three until the grace period has passed, and
// answer 404 once the sweep has deleted it.
func TestAnUnsavedRunIsServedByTheAPIUntilTheSweepDeletesIt(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, config.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "saving.db")}, slog.New(slog.NewTextHandler(io.Discard, nil)))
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
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, safehttp.DefaultPolicy(), sqlnode.Guard{}, ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	executions := repository.NewExecutionStore(db.DB)
	broker := events.NewBroker(events.BrokerOptions{})
	service, err := engine.NewService(engine.ServiceDeps{
		Executions: executions, Catalog: registry, Runner: engine.NewRunner(executors),
		Events: broker, WorkerID: "saving-api", DefaultTimeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	handler := newTestServer(t, api.Deps{
		DB: db, NodeRegistry: registry,
		Workflows:           repository.NewWorkflowStore(db.DB).WithWebhooks(webhook.Extract(registry, nodes.WebhookPath)),
		Executions:          executions,
		ExecutionController: service,
		Events:              broker,
	})

	document := validManualWorkflow("Unsaved over the API")
	document.Nodes = append(document.Nodes, workflow.Node{
		ID: "set", Name: "Stamp", Type: "kilasflow.set", TypeVersion: workflow.V(1),
		Parameters: map[string]any{"assignments": map[string]any{"stamp": "done"}},
	})
	document.Connections = []workflow.Connection{{
		ID: "c1", Kind: workflow.ConnectionMain,
		Source: workflow.Endpoint{NodeID: "manual", Port: "main"},
		Target: workflow.Endpoint{NodeID: "set", Port: "main"},
	}}
	document.Settings = map[string]any{"saveManualExecutions": false}
	created := createWorkflow(t, handler, document)
	tenant := repository.TenantScope{ID: repository.DefaultTenantID}
	queued, err := executions.QueueManualLatest(ctx, tenant, created.ID, registry, "", nil)
	if err != nil {
		t.Fatalf("QueueManualLatest() error = %v", err)
	}
	if worked, err := service.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("RunOnce() = (%v, %v)", worked, err)
	}

	path := "/api/v1/executions/" + queued.ID
	record := requestJSON[execution.Record](t, handler, http.MethodGet, path, nil, http.StatusOK)
	if record.Status != execution.StatusSucceeded || len(record.NodeRuns) != 2 {
		t.Fatalf("GET %s = (%s, %d node runs), want the whole finished run", path, record.Status, len(record.NodeRuns))
	}
	var outputs map[string]json.RawMessage
	if err := json.Unmarshal(record.Output, &outputs); err != nil || !strings.Contains(string(outputs["set"]), "done") {
		t.Errorf("GET %s output = %s, want the Set node's item", path, record.Output)
	}
	stream := httptest.NewRecorder()
	handler.ServeHTTP(stream, httptest.NewRequest(http.MethodGet, path+"/events", nil))
	if stream.Code != http.StatusOK || !strings.Contains(stream.Body.String(), "execution.completed") {
		t.Errorf("GET %s/events = (%d, %s), want the run's terminal frame", path, stream.Code, stream.Body)
	}

	discarded, err := executions.DiscardUnsaved(ctx, time.Now().Add(engine.DefaultUnsavedGrace+time.Minute), 0, func(string, string) error { return nil })
	if err != nil || discarded != 1 {
		t.Fatalf("DiscardUnsaved() = (%d, %v), want the run deleted", discarded, err)
	}
	gone := httptest.NewRecorder()
	handler.ServeHTTP(gone, httptest.NewRequest(http.MethodGet, path, nil))
	if gone.Code != http.StatusNotFound {
		t.Errorf("GET %s after the sweep = %d, want 404", path, gone.Code)
	}
	goneStream := httptest.NewRecorder()
	handler.ServeHTTP(goneStream, httptest.NewRequest(http.MethodGet, path+"/events", nil))
	if goneStream.Code != http.StatusNotFound {
		t.Errorf("GET %s/events after the sweep = %d, want 404", path, goneStream.Code)
	}
}

// The settings are validated where the rest of the document is, so a value
// n8n would not write is refused with a path that names it, instead of being
// read silently as "keep everything".
func TestAMalformedSaveSettingIsRefusedAtActivation(t *testing.T) {
	handler, _, _ := newWorkflowAPI(t)
	document := validManualWorkflow("Malformed saving")
	document.Settings = map[string]any{"saveDataErrorExecution": "sometimes"}
	created := createWorkflow(t, handler, document)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/workflows/"+created.ID+"/activate", nil))
	if recorder.Code != http.StatusUnprocessableEntity || !strings.Contains(recorder.Body.String(), "/settings/saveDataErrorExecution") {
		t.Fatalf("activate = (%d, %s), want 422 naming /settings/saveDataErrorExecution", recorder.Code, recorder.Body)
	}
}
