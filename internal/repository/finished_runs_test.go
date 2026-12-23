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

func activate(t *testing.T, db *database.DB, of execution.Record) {
	t.Helper()
	if err := db.Exec(`UPDATE workflows SET active = ?, active_version_id = ? WHERE id = ?`, true, of.WorkflowVersionID, of.WorkflowID).Error; err != nil {
		t.Fatal(err)
	}
}

// A run of a version that is not active any more is left out and named, and
// those beside it are stored.
func TestStoreRunningLeavesOutWhatIsNotActive(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-outdated-runs"}
		store := repository.NewExecutionStore(db.DB)
		on, off := queueOneNodeExecution(t, db, tenant, "wf_on"), queueOneNodeExecution(t, db, tenant, "wf_off")
		activate(t, db, on)
		run := func(id string, of execution.Record) execution.Record {
			record := finished(id, tenant, of, execution.StatusSucceeded).Record
			record.Status, record.FinishedAt, record.LeaseOwner = execution.StatusRunning, nil, "api/1"
			return record
		}
		older := run("exec_o3", on)
		older.WorkflowVersionID = off.WorkflowVersionID
		foreign := run("exec_o4", on)
		foreign.TenantID = "drv-somebody-else"
		outdated, err := store.StoreRunning(ctx, []execution.Record{run("exec_o1", off), run("exec_o2", on), older, foreign}, time.Now().Add(time.Minute))
		if err != nil || len(outdated) != 3 || outdated["exec_o2"] {
			t.Fatalf("StoreRunning() = %v, %v, want all but exec_o2 left out", outdated, err)
		}
		if held, err := store.HeldRunning(ctx, "api/1", []string{"exec_o1", "exec_o2", "exec_o3", "exec_o4"}); err != nil || len(held) != 1 {
			t.Errorf("stored %v (%v), want exec_o2 alone", held, err)
		}
	})
}

// The answer to a write can be lost after the write was done. Sent again, it
// changes nothing and still says how the run ended; a run that another worker
// ended meanwhile is not taken for it.
func TestAnOutcomeSentAgainIsStillKnown(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-settled-twice"}
		store := repository.NewExecutionStore(db.DB).WithOutbox(subscribeAll(tenant.ID, "https://host.example/hooks"))
		source := queueOneNodeExecution(t, db, tenant, "wf_twice")
		activate(t, db, source)
		var batch []repository.FinishedRun
		told := make([]execution.Status, 3)
		for index := range told {
			run := finished(fmt.Sprintf("exec_t%d", index), tenant, source, execution.StatusSucceeded)
			at := run.Record.FinishedAt.Add(1234 * time.Nanosecond)
			run.Record.FinishedAt, run.Record.LeaseOwner, run.Settled = &at, "api/1", &told[index]
			started := run.Record
			started.Status, started.FinishedAt = execution.StatusRunning, nil
			if _, err := store.StoreRunning(ctx, []execution.Record{started}, time.Now().Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
			batch = append(batch, run)
		}
		// Somebody cancels the second as it ends, and another worker has the third.
		if err := db.Exec(`UPDATE executions SET status = 'cancelling' WHERE id = 'exec_t1'`).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Exec(`UPDATE executions SET status = 'failed', lease_owner = '', finished_at = ? WHERE id = 'exec_t2'`, time.Now().UTC()).Error; err != nil {
			t.Fatal(err)
		}
		for _, attempt := range []string{"the first time", "sent again"} {
			clear(told)
			if err := store.RecordFinished(ctx, batch); err != nil {
				t.Fatalf("%s: RecordFinished() error = %v", attempt, err)
			}
			if told[0] != execution.StatusSucceeded || told[1] != execution.StatusCancelled || told[2] != "" {
				t.Errorf("%s: the runs ended as %q, want succeeded, cancelled and not known", attempt, told)
			}
			if usage, rows := usageOfTenant(t, db, tenant), outboxRows(t, db, tenant.ID); usage.Executions != 2 || len(rows) != 1 {
				t.Errorf("%s: %d runs counted and %d announced, want 2 and the one that succeeded", attempt, usage.Executions, len(rows))
			}
		}
	})
}

// A run whose sender was told that it was not taken leaves nothing, unless
// another worker has it by now or it was never there.
func TestRecordFinishedTakesBackAWithdrawnRun(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-withdrawn-runs"}
		store := repository.NewExecutionStore(db.DB).WithOutbox(subscribeAll(tenant.ID, "https://host.example/hooks"))
		source := queueOneNodeExecution(t, db, tenant, "wf_withdrawn")
		activate(t, db, source)
		var batch []repository.FinishedRun
		for _, id := range []string{"exec_w1", "exec_w2", "exec_w3"} {
			record := finished(id, tenant, source, execution.StatusSucceeded).Record
			record.Status, record.FinishedAt, record.LeaseOwner = execution.StatusRunning, nil, "api/1"
			if id != "exec_w3" {
				if _, err := store.StoreRunning(ctx, []execution.Record{record}, time.Now().Add(time.Minute)); err != nil {
					t.Fatal(err)
				}
			}
			batch = append(batch, repository.FinishedRun{Record: record, Withdrawn: true})
		}
		if err := db.Exec(`UPDATE executions SET lease_owner = 'worker/2' WHERE id = 'exec_w2'`).Error; err != nil {
			t.Fatal(err)
		}
		if err := store.RecordFinished(ctx, append(batch, finished("exec_w4", tenant, source, execution.StatusSucceeded))); err != nil {
			t.Fatalf("RecordFinished() error = %v", err)
		}
		for id, want := range map[string]bool{"exec_w1": false, "exec_w2": true, "exec_w3": false, "exec_w4": true} {
			if _, err := store.Get(ctx, tenant, id); (err == nil) != want {
				t.Errorf("%s is there: %v (%v), want %v", id, err == nil, err, want)
			}
		}
		if usage, rows := usageOfTenant(t, db, tenant), outboxRows(t, db, tenant.ID); usage.Executions != 1 || len(rows) != 1 {
			t.Errorf("%d runs counted and %d announced, want the finished one alone", usage.Executions, len(rows))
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
