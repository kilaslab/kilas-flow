package repository_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

func usageOfTenant(t *testing.T, db *database.DB, tenant repository.TenantScope) (row struct{ Executions, NodeRuns, DurationMs int64 }) {
	t.Helper()
	if err := db.Raw(`SELECT COALESCE(SUM(executions), 0) AS executions, COALESCE(SUM(node_runs), 0) AS node_runs,
		COALESCE(SUM(duration_ms), 0) AS duration_ms FROM (SELECT tenant_id, executions, node_runs, duration_ms FROM usage_days
		UNION ALL SELECT tenant_id, executions, node_runs, duration_ms FROM usage_day_shares) AS used WHERE tenant_id = ?`, tenant.ID).Scan(&row).Error; err != nil {
		t.Fatal(err)
	}
	return row
}

// finished is a run of workflow and version that ended a second after it
// started, with one node run.
func finished(id string, tenant repository.TenantScope, of execution.Record, status execution.Status) repository.FinishedRun {
	began := time.Now().UTC().Add(-time.Minute).Truncate(time.Millisecond)
	ended := began.Add(time.Second)
	failure := json.RawMessage(`null`)
	if status == execution.StatusFailed {
		failure = json.RawMessage(`{"code":"execution.failed","message":"boom"}`)
	}
	return repository.FinishedRun{Keep: true, Nodes: 1, Record: execution.Record{
		ID: id, TenantID: tenant.ID, WorkflowID: of.WorkflowID, WorkflowVersionID: of.WorkflowVersionID,
		Status: status, Trigger: execution.TriggerWebhook, TriggerNodeID: "manual",
		Input: json.RawMessage(`[{"json":{"id":1}}]`), Output: json.RawMessage(`[]`), Error: failure,
		StartedAt: began, FinishedAt: &ended,
	}, NodeRuns: []execution.NodeRun{{
		ExecutionID: id, NodeID: "manual", Attempt: 1, Sequence: 1, Status: status,
		Input:  json.RawMessage(`{"main":[[{"json":{"headers":{"authorization":"Bearer very-secret"}}}]]}`),
		Output: json.RawMessage(`[]`), Error: json.RawMessage(`null`), StartedAt: began, FinishedAt: &ended,
	}}}
}

// Runs that already ended are stored whole, metered and announced, and a write
// that is sent again changes nothing.
func TestRecordFinishedStoresMetersAndAnnouncesOnce(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-finished-runs"}
		store := repository.NewExecutionStore(db.DB).WithOutbox(subscribeAll(tenant.ID, "https://host.example/hooks"))
		source := queueOneNodeExecution(t, db, tenant, "wf_finished")

		batch := []repository.FinishedRun{
			finished("exec_f1", tenant, source, execution.StatusSucceeded),
			finished("exec_f2", tenant, source, execution.StatusFailed),
			finished("exec_f3", tenant, source, execution.StatusSucceeded),
		}
		// The third is not kept: metered and announced, no row.
		batch[2].Keep, batch[2].NodeRuns, batch[2].Nodes = false, nil, 4
		if err := store.RecordFinished(ctx, batch); err != nil {
			t.Fatalf("RecordFinished() error = %v", err)
		}
		for index, want := range []execution.Status{execution.StatusSucceeded, execution.StatusFailed} {
			record, err := store.Get(ctx, tenant, batch[index].Record.ID)
			if err != nil {
				t.Fatalf("Get() error = %v", err)
			}
			if record.Status != want || record.Trigger != execution.TriggerWebhook || record.FinishedAt == nil ||
				record.FinishedAt.Sub(record.StartedAt) != time.Second || len(record.NodeRuns) != 1 {
				t.Errorf("stored %+v, want the run as it ended", record)
			}
			if strings.Contains(string(record.NodeRuns[0].Input), "very-secret") {
				t.Errorf("a secret was stored: %s", record.NodeRuns[0].Input)
			}
		}
		if _, err := store.Get(ctx, tenant, "exec_f3"); err == nil {
			t.Error("a run that is not kept was stored")
		}
		usage := usageOfTenant(t, db, tenant)
		if usage.Executions != 3 || usage.NodeRuns != 6 || usage.DurationMs != 3000 {
			t.Errorf("usage = %+v, want 3 runs, 6 node runs and 3 seconds", usage)
		}
		if rows := outboxRows(t, db, tenant.ID); len(rows) != 3 {
			t.Errorf("%d notifications, want one for each run", len(rows))
		}

		// The answer of the first write was lost, so it is sent again beside a
		// new run.
		again := append(batch[:2:2], finished("exec_f4", tenant, source, execution.StatusSucceeded))
		if err := store.RecordFinished(ctx, again); err != nil {
			t.Fatalf("RecordFinished() again: %v", err)
		}
		if usage := usageOfTenant(t, db, tenant); usage.Executions != 4 || usage.NodeRuns != 7 {
			t.Errorf("usage after a repeat = %+v, want the new run alone added", usage)
		}
		if rows := outboxRows(t, db, tenant.ID); len(rows) != 4 {
			t.Errorf("%d notifications after a repeat, want 4", len(rows))
		}
		// Nothing about it can be claimed by a worker.
		if claimed, _, found, err := store.ClaimNext(ctx, "worker", time.Now().Add(time.Minute)); err != nil || !found || claimed.ID != source.ID {
			t.Errorf("claimed %q (%v, %v), want the queued run", claimed.ID, found, err)
		}
	})
}

// A batch is stored whole or not at all, so its writer can find the run that
// does not fit and store the rest.
func TestRecordFinishedStoresAllOrNothing(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-finished-whole"}
		store := repository.NewExecutionStore(db.DB)
		source := queueOneNodeExecution(t, db, tenant, "wf_finished_whole")
		orphan := source
		orphan.WorkflowID = "wf_deleted_meanwhile"
		unfinished := finished("exec_running", tenant, source, execution.StatusRunning)
		for name, bad := range map[string]repository.FinishedRun{
			"a workflow that is gone": finished("exec_orphan", tenant, orphan, execution.StatusSucceeded),
			"a run still going":       unfinished,
			"no tenant":               finished("exec_nobody", repository.TenantScope{}, source, execution.StatusSucceeded),
		} {
			if err := store.RecordFinished(ctx, []repository.FinishedRun{finished("exec_good", tenant, source, execution.StatusSucceeded), bad}); err == nil {
				t.Errorf("%s was stored", name)
			}
			if _, err := store.Get(ctx, tenant, "exec_good"); err == nil {
				t.Errorf("%s: the run beside it was stored", name)
			}
		}
		if usage := usageOfTenant(t, db, tenant); usage.Executions != 0 {
			t.Errorf("usage = %+v for batches that were refused", usage)
		}
		// More than one insert statement holds.
		many := make([]repository.FinishedRun, 0, 1200)
		for index := range 1200 {
			many = append(many, finished(fmt.Sprintf("exec_many_%d", index), tenant, source, execution.StatusSucceeded))
		}
		if err := store.RecordFinished(ctx, many); err != nil {
			t.Fatalf("RecordFinished() of 1200: %v", err)
		}
		if usage := usageOfTenant(t, db, tenant); usage.Executions != 1200 {
			t.Errorf("usage = %+v, want 1200 runs", usage)
		}
		if err := store.RecordFinished(ctx, nil); err != nil {
			t.Errorf("RecordFinished(nothing) error = %v", err)
		}
	})
}
