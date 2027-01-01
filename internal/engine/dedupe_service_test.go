package engine_test

import (
	"context"
	"encoding/json"
	"fmt"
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

// A Remove Duplicates node set to drop what earlier executions let through
// does so across real runs of a stored workflow: the history is the
// database's, scheduled and manual runs share it, and deleting the workflow
// forgets it.
func TestRemoveDuplicatesRemembersAcrossExecutions(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := database.Open(ctx, config.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "dedupe.db")}, logger)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, logger); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	catalog := testCatalog(t)
	executionStore := repository.NewExecutionStore(db.DB)
	dedupe := repository.NewDedupeStore(db.DB)
	service, err := engine.NewService(engine.ServiceDeps{
		Executions: executionStore, Catalog: catalog, Dedupe: dedupe,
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
		SchemaVersion: workflow.CurrentSchemaVersion, Name: "Only new orders",
		Nodes: []workflow.Node{
			{ID: "start", Name: "Start", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			codeStep("split", "Split", "return $input.first().json.ids.map(id => ({ json: { id } }))"),
			{ID: "dedupe", Name: "Only new", Type: nodes.RemoveDuplicatesNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{
					"operation":   "removeItemsSeenInPreviousExecutions",
					"dedupeValue": map[string]any{"mode": "expression", "value": "{{ $json.id }}"},
				}},
		},
		Settings: map[string]any{},
	}
	for index, target := range []string{"split", "dedupe"} {
		source := document.Nodes[index].ID
		document.Connections = append(document.Connections, workflow.Connection{
			ID: source + "-" + target, Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: source, Port: "main"},
			Target: workflow.Endpoint{NodeID: target, Port: "main"},
		})
	}
	workflowID := setup.activate(t, setup.tenant, document)
	stored, err := setup.workflows.Get(ctx, setup.tenant, workflowID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}

	run := func(trigger execution.Trigger, ids string) string {
		t.Helper()
		input := json.RawMessage(`{"ids":` + ids + `}`)
		var queued execution.Record
		if trigger == execution.TriggerManual {
			queued, err = executionStore.QueueManualLatest(ctx, setup.tenant, workflowID, catalog, "", input)
		} else {
			queued, err = executionStore.QueueTriggered(ctx, setup.tenant, workflowID, stored.ActiveVersion.ID, trigger, "", input)
		}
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
		if record.Status != execution.StatusSucceeded {
			t.Fatalf("run ended %s: %s", record.Status, record.Error)
		}
		var output map[string][][]workflow.Item
		if err := json.Unmarshal(record.Output, &output); err != nil {
			t.Fatalf("output %s: %v", record.Output, err)
		}
		kept := []any{}
		for _, ports := range output {
			for _, item := range ports[0] {
				kept = append(kept, item.JSON["id"])
			}
		}
		return fmt.Sprint(kept)
	}

	if got := run(execution.TriggerSchedule, `[1,2,3]`); got != "[1 2 3]" {
		t.Fatalf("first run kept %s", got)
	}
	if got := run(execution.TriggerSchedule, `[2,3,4]`); got != "[4]" {
		t.Fatalf("second run kept %s, want only 4", got)
	}
	if got := run(execution.TriggerManual, `[4,5]`); got != "[5]" {
		t.Fatalf("a manual run kept %s, want only 5", got)
	}
	if err := setup.workflows.Delete(ctx, setup.tenant, workflowID); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if claimed, err := dedupe.ClaimDedupeKeys(ctx, setup.tenant, workflowID, "node:dedupe", []string{"probe"}, 10); err != nil || len(claimed) != 1 {
		t.Fatalf("probe claim = %v, %v", claimed, err)
	}
	var rows int64
	if err := db.DB.Table("dedupe_keys").Where("workflow_id = ?", workflowID).Count(&rows).Error; err != nil || rows != 1 {
		t.Fatalf("rows after the workflow was deleted = %d, %v; want only the probe", rows, err)
	}
}
