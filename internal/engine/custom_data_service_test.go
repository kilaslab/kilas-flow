package engine_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// An Execution Data node tags the run it is part of, in the database: the
// pairs are on the execution when it is read back, they stay when a later
// node fails the run, and the history filters by them, within the tenant.
func TestExecutionDataIsSavedOnTheExecution(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := database.Open(ctx, config.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "custom.db")}, logger)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, logger); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	catalog := testCatalog(t)
	executionStore := repository.NewExecutionStore(db.DB)
	service, err := engine.NewService(engine.ServiceDeps{
		Executions: executionStore, Catalog: catalog, CustomData: executionStore,
		Runner: engine.NewRunner(withExecutors(t, nil)), WorkerID: "test-worker",
		DefaultTimeout: 30 * time.Second, Logger: logger,
	})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	setup := composition{
		executions: executionStore, workflows: repository.NewWorkflowStore(db.DB),
		catalog: catalog, service: service, tenant: repository.TenantScope{ID: "tenant-a"},
	}
	document := workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, Name: "Tagged orders",
		Nodes: []workflow.Node{
			{ID: "start", Name: "Start", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "tag", Name: "Tag", Type: nodes.ExecutionDataNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"dataToSave": map[string]any{"values": []any{
					map[string]any{"key": "orderId", "value": "={{ $json.order }}"},
					map[string]any{"key": "customer", "value": "acme"},
				}}}},
			{ID: "stop", Name: "Fail", Type: "kilasflow.stopAndError", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"errorMessage": "declined"}},
		},
		Settings: map[string]any{},
	}
	document.Connections = []workflow.Connection{
		{ID: "start-tag", Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: "start", Port: "main"}, Target: workflow.Endpoint{NodeID: "tag", Port: "main"}},
		{ID: "tag-stop", Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: "tag", Port: "main"}, Target: workflow.Endpoint{NodeID: "stop", Port: "main"}},
	}
	workflowID := setup.activate(t, setup.tenant, document)

	queued, err := executionStore.QueueManualLatest(ctx, setup.tenant, workflowID, catalog, "", json.RawMessage(`{"order":"A-7"}`))
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	if worked, err := service.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("RunOnce() = (%v, %v)", worked, err)
	}
	record, err := executionStore.Get(ctx, setup.tenant, queued.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if record.Status != execution.StatusFailed {
		t.Fatalf("run ended %s, want failed by Stop and Error", record.Status)
	}
	if record.CustomData["orderId"] != "A-7" || record.CustomData["customer"] != "acme" || len(record.CustomData) != 2 {
		t.Errorf("custom data = %v, want orderId A-7 and customer acme kept on the failed run", record.CustomData)
	}

	page, err := executionStore.List(ctx, setup.tenant, repository.ExecutionFilter{
		CustomData: []repository.CustomDataMatch{{Key: "orderId", Value: "A-7"}}, Limit: 10,
	})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(page.Records) != 1 || page.Records[0].ID != queued.ID || page.Records[0].CustomData["customer"] != "acme" {
		t.Errorf("filtered list = %+v, want the tagged run with its data", page.Records)
	}
	other, err := executionStore.List(ctx, repository.TenantScope{ID: "tenant-b"}, repository.ExecutionFilter{
		CustomData: []repository.CustomDataMatch{{Key: "orderId", AnyValue: true}}, Limit: 10,
	})
	if err != nil {
		t.Fatalf("List() for another tenant error = %v", err)
	}
	if len(other.Records) != 0 {
		t.Errorf("another tenant's filter found %d executions, want none", len(other.Records))
	}
}
