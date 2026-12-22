package repository_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// claimedRun queues one manual run and claims it.
func claimedRun(t *testing.T, db *database.DB, tenant repository.TenantScope, workflowID string) (*repository.GORMExecutionStore, execution.Record) {
	t.Helper()
	ctx := context.Background()
	workflows := repository.NewWorkflowStore(db.DB)
	saved, err := workflows.SaveDraft(ctx, tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: workflowID, Name: "Node run batches",
		Nodes:       []workflow.Node{{ID: "manual", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1)}},
		Connections: []workflow.Connection{}, Settings: map[string]any{},
	})
	if err != nil {
		t.Fatal(err)
	}
	store := repository.NewExecutionStore(db.DB)
	queued, err := store.QueueManualLatest(ctx, tenant, saved.ID, driverCatalog(), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	claimed, _, found, err := store.ClaimNext(ctx, "batch-test", time.Now().Add(time.Minute))
	if err != nil || !found || claimed.ID != queued.ID {
		t.Fatalf("ClaimNext() = %q, %v, %v, want %q", claimed.ID, found, err, queued.ID)
	}
	return store, claimed
}

func batchRow(claimed execution.Record, node string, runIndex, sequence int, payload string) execution.NodeRun {
	finished := time.Date(2026, 12, 22, 8, 0, 1, 123456000, time.UTC)
	return execution.NodeRun{
		TenantID: claimed.TenantID, ExecutionID: claimed.ID, NodeID: node, Attempt: 1, RunIndex: runIndex, Sequence: sequence,
		Status: execution.StatusSucceeded, Input: json.RawMessage(payload), Output: json.RawMessage(payload), Error: json.RawMessage("null"),
		StartedAt: finished.Add(-time.Second), FinishedAt: &finished, LeaseOwner: claimed.LeaseOwner,
	}
}

// A batch whose keys are free is stored as given, one that repeats or collides
// is repaired as a row by row write was, and one whose lease is gone stores
// nothing.
func TestNodeRunBatches(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-node-run-batch"}
		store, claimed := claimedRun(t, db, tenant, "drv_node_run_batch")

		payload := `{"main":[{"json":{"text":"a \"quoted\" ? é $1 :name"}}]}`
		first := []execution.NodeRun{batchRow(claimed, "a", 0, 1, payload), batchRow(claimed, "b", 0, 2, payload)}
		first[1].Status, first[1].Error = execution.StatusFailed, json.RawMessage(`{"code":"x"}`)
		first[1].Console = json.RawMessage(`[{"level":"log"}]`)
		created, err := store.CreateNodeRuns(ctx, tenant, first)
		if err != nil || len(created) != 2 {
			t.Fatalf("CreateNodeRuns(fresh) = %d rows, %v, want 2", len(created), err)
		}

		// Sequence 2 again, and a second row for b that lost its run index.
		created, err = store.CreateNodeRuns(ctx, tenant, []execution.NodeRun{first[1], batchRow(claimed, "b", 0, 3, payload)})
		if err != nil {
			t.Fatalf("CreateNodeRuns(overlapping) error = %v", err)
		}
		if len(created) != 1 || created[0].Sequence != 3 || created[0].RunIndex != 1 {
			t.Fatalf("CreateNodeRuns(overlapping) = %+v, want only sequence 3 under run index 1", created)
		}

		lost := batchRow(claimed, "c", 0, 4, payload)
		lost.LeaseOwner = "someone-else"
		if _, err := store.CreateNodeRuns(ctx, tenant, []execution.NodeRun{lost}); !errors.Is(err, repository.ErrNotFound) {
			t.Fatalf("CreateNodeRuns(lost lease) error = %v, want ErrNotFound", err)
		}

		stored, err := store.Get(ctx, tenant, claimed.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(stored.NodeRuns) != 3 {
			t.Fatalf("stored %d rows, want 3", len(stored.NodeRuns))
		}
		got, want := stored.NodeRuns[1], first[1]
		if string(got.Input) != payload || string(got.Output) != payload || string(got.Error) != string(want.Error) ||
			string(got.Console) != string(want.Console) || got.Status != want.Status || len(got.Response) > 0 ||
			!got.StartedAt.Equal(want.StartedAt) || got.FinishedAt == nil || !got.FinishedAt.Equal(*want.FinishedAt) {
			t.Errorf("stored row = %+v, want %+v", got, want)
		}
	})
}

// The trace of a long loop is more rows than one statement can take.
func TestAVeryLongTraceIsStored(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-long-trace"}
		store, claimed := claimedRun(t, db, tenant, "drv_long_trace")
		const rows = 5000
		runs := make([]execution.NodeRun, rows)
		for index := range runs {
			runs[index] = batchRow(claimed, fmt.Sprintf("n%d", index%3), index/3, index+1, `null`)
		}
		created, err := store.CreateNodeRuns(ctx, tenant, runs)
		if err != nil || len(created) != rows {
			t.Fatalf("CreateNodeRuns(%d rows) = %d, %v", rows, len(created), err)
		}
	})
}
