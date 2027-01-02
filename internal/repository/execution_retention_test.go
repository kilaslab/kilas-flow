package repository_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// retentionFixture is one workflow and its execution store, ready to run
// against whichever driver eachDriver handed over.
type retentionFixture struct {
	executions *repository.GORMExecutionStore
	tenant     repository.TenantScope
	workflowID string
}

// newRetentionFixture saves a one-node workflow the executions can pin to.
//
// The workflow ID is supplied rather than generated so a driver run against the
// shared PostgreSQL server can be told apart from the rows another test left,
// and so eachDriver's tenant-scoped cleanup reaches it.
func newRetentionFixture(t *testing.T, db *database.DB, workflowID string) retentionFixture {
	t.Helper()
	return newRetentionFixtureFor(t, db, "drv-retention", workflowID)
}

// newRetentionFixtureFor is newRetentionFixture for another tenant, which
// must start drv- for eachDriver's cleanup to reach it.
func newRetentionFixtureFor(t *testing.T, db *database.DB, tenantID, workflowID string) retentionFixture {
	t.Helper()
	ctx := context.Background()
	tenant := repository.TenantScope{ID: tenantID}
	workflows := repository.NewWorkflowStore(db.DB)
	saved, err := workflows.SaveDraft(ctx, tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            workflowID, Name: "Retention",
		Nodes: []workflow.Node{{
			ID: "manual", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1),
		}},
		Connections: []workflow.Connection{}, Settings: map[string]any{},
	})
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	return retentionFixture{
		executions: repository.NewExecutionStore(db.DB),
		tenant:     tenant,
		workflowID: saved.ID,
	}
}

// queue puts one manual run on the queue and returns it.
func (fixture retentionFixture) queue(t *testing.T) execution.Record {
	t.Helper()
	queued, err := fixture.executions.QueueManualLatest(context.Background(), fixture.tenant, fixture.workflowID, driverCatalog(), "", nil)
	if err != nil {
		t.Fatalf("QueueManualLatest() error = %v", err)
	}
	return queued
}

// queueDraft puts one run of an unsaved draft on the queue: the execution that
// carries a plan row, with a whole workflow document in it.
func (fixture retentionFixture) queueDraft(t *testing.T) execution.Record {
	t.Helper()
	draft := workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            fixture.workflowID, Name: "Retention, unsaved",
		Nodes: []workflow.Node{{
			ID: "manual", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1),
		}},
		Connections: []workflow.Connection{}, Settings: map[string]any{},
	}
	queued, err := fixture.executions.QueueManualRun(context.Background(), fixture.tenant, driverCatalog(),
		repository.ManualRun{WorkflowID: fixture.workflowID, Draft: &draft})
	if err != nil {
		t.Fatalf("QueueManualRun(draft) error = %v", err)
	}
	return queued
}

// planCount counts the plan rows still attached to an execution.
func planCount(t *testing.T, db *database.DB, executionID string) int64 {
	t.Helper()
	var count int64
	if err := db.Table("execution_plans").
		Where("execution_id = ?", executionID).Count(&count).Error; err != nil {
		t.Fatalf("count execution plans: %v", err)
	}
	return count
}

// finish claims the oldest queued run, writes it a node run, and lands it on a
// terminal status — the shape of every row a prune is meant to remove.
func (fixture retentionFixture) finish(t *testing.T, worker string) execution.Record {
	t.Helper()
	ctx := context.Background()
	claimed, _, ok, err := fixture.executions.ClaimNext(ctx, worker, time.Now().Add(time.Minute))
	if err != nil || !ok {
		t.Fatalf("ClaimNext() = (%v, %v), want a claim", ok, err)
	}
	started := time.Now().UTC()
	if _, err := fixture.executions.CreateNodeRun(ctx, fixture.tenant, execution.NodeRun{
		ExecutionID: claimed.ID, NodeID: "manual", Attempt: 1, Sequence: 1,
		Status: execution.StatusSucceeded, StartedAt: started, LeaseOwner: claimed.LeaseOwner,
		Output: json.RawMessage(`{"ok":true}`),
	}); err != nil {
		t.Fatalf("CreateNodeRun() error = %v", err)
	}
	finished := claimed
	finished.Status = execution.StatusSucceeded
	completed := time.Now().UTC()
	finished.FinishedAt = &completed
	finished.Output = json.RawMessage(`{"ok":true}`)
	stored, err := fixture.executions.UpdateRuntime(ctx, fixture.tenant, finished)
	if err != nil {
		t.Fatalf("UpdateRuntime() error = %v", err)
	}
	return stored
}

// gone reports whether the execution has been deleted.
func (fixture retentionFixture) gone(t *testing.T, executionID string) bool {
	t.Helper()
	_, err := fixture.executions.Get(context.Background(), fixture.tenant, executionID)
	if err == nil {
		return false
	}
	if strings.Contains(err.Error(), "not found") {
		return true
	}
	t.Fatalf("Get(%s) error = %v", executionID, err)
	return false
}

// nodeRunCount counts the trace rows still attached to an execution.
func nodeRunCount(t *testing.T, db *database.DB, executionID string) int64 {
	t.Helper()
	var count int64
	if err := db.Table("execution_node_runs").
		Where("execution_id = ?", executionID).Count(&count).Error; err != nil {
		t.Fatalf("count node runs: %v", err)
	}
	return count
}

// A finished execution and its node runs go once they are older than the bound.
//
// Both halves matter. execution_node_runs' foreign key to executions is
// declared ON DELETE RESTRICT, so a prune that deleted the execution first
// would fail the whole statement rather than cascading — and one that deleted
// only the execution row could not exist at all.
func TestRetentionRemovesAFinishedExecutionWithItsNodeRuns(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		fixture := newRetentionFixture(t, db, "drv_retain")
		// A run of an unsaved draft, so the execution also has a plan row
		// holding that draft (FEAT-70j6dn): it must not outlive the run.
		fixture.queueDraft(t)
		finished := fixture.finish(t, "drv-worker")
		if got := nodeRunCount(t, db, finished.ID); got != 1 {
			t.Fatalf("node runs before the prune = %d, want 1", got)
		}
		if got := planCount(t, db, finished.ID); got != 1 {
			t.Fatalf("execution plans before the prune = %d, want 1", got)
		}

		// A nanosecond of retention puts the cutoff in the immediate past, so
		// anything already finished is expired without the test having to
		// forge a timestamp behind the store's back.
		pruned, err := fixture.executions.PruneExpired(
			context.Background(), repository.ExecutionRetention{MaxAge: time.Nanosecond}, nil)
		if err != nil {
			t.Fatalf("PruneExpired() error = %v", err)
		}
		if pruned != 1 {
			t.Errorf("PruneExpired() = %d, want 1", pruned)
		}
		if !fixture.gone(t, finished.ID) {
			t.Error("the expired execution is still stored")
		}
		if got := nodeRunCount(t, db, finished.ID); got != 0 {
			t.Errorf("node runs after the prune = %d, want 0 — the trace outlived its execution", got)
		}
		if got := planCount(t, db, finished.ID); got != 0 {
			t.Errorf("execution plans after the prune = %d, want 0 — the unsaved draft outlived its execution", got)
		}
	})
}

// An execution that has not been finished for long enough stays.
func TestRetentionKeepsAnExecutionInsideTheAgeBound(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		fixture := newRetentionFixture(t, db, "drv_retain_young")
		fixture.queue(t)
		finished := fixture.finish(t, "drv-worker")

		pruned, err := fixture.executions.PruneExpired(
			context.Background(), repository.ExecutionRetention{MaxAge: time.Hour}, nil)
		if err != nil {
			t.Fatalf("PruneExpired() error = %v", err)
		}
		if pruned != 0 {
			t.Errorf("PruneExpired() = %d, want 0", pruned)
		}
		if fixture.gone(t, finished.ID) {
			t.Error("an execution that finished a moment ago was deleted by an hour of retention")
		}
	})
}

// Retention off keeps everything, which is what an upgrade must get.
func TestRetentionOffDeletesNothing(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		fixture := newRetentionFixture(t, db, "drv_retain_off")
		fixture.queue(t)
		finished := fixture.finish(t, "drv-worker")

		pruned, err := fixture.executions.PruneExpired(
			context.Background(), repository.ExecutionRetention{}, nil)
		if err != nil {
			t.Fatalf("PruneExpired() error = %v", err)
		}
		if pruned != 0 {
			t.Errorf("PruneExpired() = %d, want 0 — the zero policy deleted history nobody asked it to", pruned)
		}
		if fixture.gone(t, finished.ID) {
			t.Error("the zero retention policy deleted a finished execution")
		}
	})
}

// A queued, running or cancelling execution survives however old it is.
//
// The age bound is read from finished_at, which none of these three has, and
// the status is checked again in the DELETE itself. A prune that took a queued
// run would silently drop work nobody cancelled; one that took a running run
// would delete the row its own worker is about to write back to.
func TestRetentionNeverRemovesAQueuedRunningOrCancellingExecution(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		fixture := newRetentionFixture(t, db, "drv_retain_active")

		// A draft run, so the kept execution has a plan to keep with it.
		queued := fixture.queueDraft(t)

		fixture.queue(t)
		running, _, ok, err := fixture.executions.ClaimNext(ctx, "drv-worker-run", time.Now().Add(time.Hour))
		if err != nil || !ok {
			t.Fatalf("ClaimNext() = (%v, %v), want a claim", ok, err)
		}

		fixture.queue(t)
		claimed, _, ok, err := fixture.executions.ClaimNext(ctx, "drv-worker-cancel", time.Now().Add(time.Hour))
		if err != nil || !ok {
			t.Fatalf("ClaimNext() = (%v, %v), want a claim", ok, err)
		}
		cancelling, err := fixture.executions.Cancel(ctx, fixture.tenant, claimed.ID)
		if err != nil {
			t.Fatalf("Cancel() error = %v", err)
		}
		if cancelling.Status != execution.StatusCancelling {
			t.Fatalf("status after Cancel() = %q, want cancelling", cancelling.Status)
		}

		pruned, err := fixture.executions.PruneExpired(
			ctx, repository.ExecutionRetention{MaxAge: time.Nanosecond}, nil)
		if err != nil {
			t.Fatalf("PruneExpired() error = %v", err)
		}
		if pruned != 0 {
			t.Errorf("PruneExpired() = %d, want 0 — it took work out of the queue", pruned)
		}
		for name, id := range map[string]string{
			"queued": queued.ID, "running": running.ID, "cancelling": cancelling.ID,
		} {
			if fixture.gone(t, id) {
				t.Errorf("the %s execution was pruned", name)
			}
		}
		if got := planCount(t, db, queued.ID); got != 1 {
			t.Errorf("the queued draft run has %d plans after the prune, want 1 — it would run its revision instead of its draft", got)
		}
	})
}

// A non-terminal execution that carries a finished_at is still not pruned.
//
// The three cases above are excluded by the age predicate alone, because a run
// that is queued, on a worker or being cancelled has no finished_at to compare.
// This is the row that separates the age predicate from the status guard:
// Create takes a whole record, so a caller can store a running execution with a
// finished timestamp, and on that row the finished_at test says "expired" and
// only the status test says "leave it alone".
func TestRetentionRefusesANonTerminalExecutionThatCarriesAFinishedAt(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		fixture := newRetentionFixture(t, db, "drv_retain_mixed")

		// A version to pin to, obtained the way every execution gets one.
		queued := fixture.queue(t)

		long := time.Now().UTC().Add(-30 * 24 * time.Hour)
		running, err := fixture.executions.Create(ctx, fixture.tenant, execution.Record{
			WorkflowID:        fixture.workflowID,
			WorkflowVersionID: queued.WorkflowVersionID,
			Status:            execution.StatusRunning,
			Trigger:           execution.TriggerManual,
			StartedAt:         long,
			FinishedAt:        &long,
		})
		if err != nil {
			t.Fatalf("Create() error = %v", err)
		}

		pruned, err := fixture.executions.PruneExpired(
			ctx, repository.ExecutionRetention{MaxAge: time.Hour}, nil)
		if err != nil {
			t.Fatalf("PruneExpired() error = %v", err)
		}
		if pruned != 0 {
			t.Errorf("PruneExpired() = %d, want 0 — a running execution was deleted on age alone", pruned)
		}
		if fixture.gone(t, running.ID) {
			t.Error("the running execution was pruned, so its worker will write back to a row that is gone")
		}
	})
}

// A backlog larger than one batch is cleared, a batch at a time.
//
// The batch bound is what keeps a prune from holding one transaction — and on
// SQLite the whole database — open across a history of millions. It only earns
// that if the sweep still finishes, so the loop is what this pins.
func TestRetentionClearsABacklogInBoundedBatches(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		fixture := newRetentionFixture(t, db, "drv_retain_batch")
		const backlog = 5
		finished := make([]string, 0, backlog)
		for range backlog {
			fixture.queue(t)
			finished = append(finished, fixture.finish(t, "drv-worker").ID)
		}

		pruned, err := fixture.executions.PruneExpired(
			context.Background(),
			repository.ExecutionRetention{MaxAge: time.Nanosecond, BatchSize: 2},
			nil)
		if err != nil {
			t.Fatalf("PruneExpired() error = %v", err)
		}
		if pruned != backlog {
			t.Errorf("PruneExpired() = %d, want %d — the sweep stopped after its first batch", pruned, backlog)
		}
		for _, id := range finished {
			if !fixture.gone(t, id) {
				t.Errorf("execution %s survived the sweep", id)
			}
		}
	})
}

// Pruning an execution removes the payloads it wrote to disk.
//
// Through engine.Service.DiscardBinaries rather than a directory the pruner
// works out for itself: the store keys payloads by tenant and execution, and a
// pruner that deleted only the rows would leave the disk growing with nothing
// left to say what is on it.
func TestRetentionDiscardsTheStoredBinaryPayloads(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		fixture := newRetentionFixture(t, db, "drv_retain_binary")
		fixture.queue(t)
		finished := fixture.finish(t, "drv-worker")

		root := t.TempDir()
		payloads, err := binary.NewFileStore(root, 1<<20)
		if err != nil {
			t.Fatalf("NewFileStore() error = %v", err)
		}
		scope := binary.Scope{TenantID: fixture.tenant.ID, ExecutionID: finished.ID}
		if _, err := payloads.Put(scope, "report.txt", "text/plain", strings.NewReader("attachment")); err != nil {
			t.Fatalf("Put() error = %v", err)
		}
		if countFiles(t, root) == 0 {
			t.Fatal("the payload was not written, so its removal proves nothing")
		}

		runtime, err := engine.NewService(engine.ServiceDeps{
			Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
			Executions:     fixture.executions,
			Binaries:       payloads,
			Catalog:        driverCatalog(),
			Runner:         engine.NewRunner(engine.NewRegistry()),
			WorkerID:       "drv-pruner",
			DefaultTimeout: time.Minute,
		})
		if err != nil {
			t.Fatalf("NewService() error = %v", err)
		}

		pruned, err := fixture.executions.PruneExpired(
			ctx, repository.ExecutionRetention{MaxAge: time.Nanosecond}, runtime.DiscardBinaries)
		if err != nil {
			t.Fatalf("PruneExpired() error = %v", err)
		}
		if pruned != 1 {
			t.Fatalf("PruneExpired() = %d, want 1", pruned)
		}
		if got := countFiles(t, root); got != 0 {
			t.Errorf("%d payload files survived the prune — the rows went and the disk did not", got)
		}
	})
}

// countFiles counts the regular files under a directory tree.
func countFiles(t *testing.T, root string) int {
	t.Helper()
	count := 0
	err := filepath.WalkDir(root, func(_ string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			count++
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	return count
}

// waitCount counts the wait rows still attached to an execution.
func waitCount(t *testing.T, db *database.DB, executionID string) int64 {
	t.Helper()
	var count int64
	if err := db.Table("execution_waits").
		Where("execution_id = ?", executionID).Count(&count).Error; err != nil {
		t.Fatalf("count waits: %v", err)
	}
	return count
}

// cancelledAfterWaiting leaves one execution that paused on a wait and was then
// cancelled: a finished run that still owns a wait row, which is what makes
// its deletion a three-table matter.
func cancelledAfterWaiting(t *testing.T, db *database.DB, tenantID, workflowID string) (repository.TenantScope, *repository.GORMExecutionStore, execution.Record) {
	t.Helper()
	tenant, store, claimed := queueAndClaimWaitFixture(t, db, tenantID, workflowID)
	suspendWaitFixture(t, store, tenant, claimed, time.Now().UTC().Add(time.Hour))
	cancelled, err := store.Cancel(context.Background(), tenant, claimed.ID)
	if err != nil {
		t.Fatalf("Cancel() error = %v", err)
	}
	if cancelled.Status != execution.StatusCancelled {
		t.Fatalf("cancelled status = %q, want cancelled", cancelled.Status)
	}
	if waitCount(t, db, claimed.ID) == 0 {
		t.Fatal("the cancelled run kept no wait row, so its removal proves nothing")
	}
	return tenant, store, cancelled
}

// A run that paused on a wait keeps the wait row after it finishes, and
// execution_waits' foreign key is ON DELETE RESTRICT like the node runs' one:
// the sweep has to remove the wait too, or every execution that ever waited
// fails its whole batch.
func TestRetentionRemovesAFinishedExecutionThatOnceWaited(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		_, store, cancelled := cancelledAfterWaiting(t, db, "drv-retention-wait", "drv_retain_wait")

		pruned, err := store.PruneExpired(context.Background(), repository.ExecutionRetention{MaxAge: time.Nanosecond}, nil)
		if err != nil {
			t.Fatalf("PruneExpired() error = %v", err)
		}
		if pruned != 1 {
			t.Fatalf("PruneExpired() = %d, want 1", pruned)
		}
		if waits, runs := waitCount(t, db, cancelled.ID), nodeRunCount(t, db, cancelled.ID); waits != 0 || runs != 0 {
			t.Errorf("after the prune: %d waits and %d node runs remain, want none", waits, runs)
		}
	})
}

// A caller's delete removes what the sweep removes — the execution, its node
// runs, its waits and its stored payloads — for a finished run of its own
// tenant, and nothing else.
func TestDeleteFinishedRemovesEverythingTheExecutionOwns(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant, store, cancelled := cancelledAfterWaiting(t, db, "drv-delete", "drv_delete")

		root := t.TempDir()
		payloads, err := binary.NewFileStore(root, 1<<20)
		if err != nil {
			t.Fatalf("NewFileStore() error = %v", err)
		}
		scope := binary.Scope{TenantID: tenant.ID, ExecutionID: cancelled.ID}
		if _, err := payloads.Put(scope, "report.txt", "text/plain", strings.NewReader("attachment")); err != nil {
			t.Fatalf("Put() error = %v", err)
		}
		discard := func(tenantID, executionID string) error {
			return payloads.DeleteExecution(binary.Scope{TenantID: tenantID, ExecutionID: executionID})
		}

		// Another tenant naming the id gets the answer a missing id gets, and
		// removes nothing — not the rows, and not the payloads either.
		foreign := store.DeleteFinished(ctx, repository.TenantScope{ID: "drv-delete-other"}, cancelled.ID, discard)
		missing := store.DeleteFinished(ctx, tenant, "exec_does_not_exist", discard)
		if !errors.Is(foreign, repository.ErrNotFound) || !errors.Is(missing, repository.ErrNotFound) {
			t.Fatalf("foreign delete = %v, missing delete = %v; want ErrNotFound for both", foreign, missing)
		}
		if foreign.Error() != missing.Error() {
			t.Errorf("foreign delete says %q and a missing id says %q; the two must be indistinguishable", foreign, missing)
		}
		if nodeRunCount(t, db, cancelled.ID) == 0 || countFiles(t, root) == 0 {
			t.Fatal("another tenant's delete removed the execution's trace or payloads")
		}

		if err := store.DeleteFinished(ctx, tenant, cancelled.ID, discard); err != nil {
			t.Fatalf("DeleteFinished() error = %v", err)
		}
		if _, err := store.Get(ctx, tenant, cancelled.ID); !errors.Is(err, repository.ErrNotFound) {
			t.Errorf("Get() after delete error = %v, want ErrNotFound", err)
		}
		if waits, runs, files := waitCount(t, db, cancelled.ID), nodeRunCount(t, db, cancelled.ID), countFiles(t, root); waits != 0 || runs != 0 || files != 0 {
			t.Errorf("after the delete: %d waits, %d node runs and %d payload files remain, want none", waits, runs, files)
		}
		// Deleting it again is a missing id, not a second success.
		if err := store.DeleteFinished(ctx, tenant, cancelled.ID, discard); !errors.Is(err, repository.ErrNotFound) {
			t.Errorf("second DeleteFinished() error = %v, want ErrNotFound", err)
		}
	})
}

// Work that has not finished is refused, whichever unfinished status it is in:
// deleting it would take a run out of the queue nobody cancelled, or strand a
// wait whose approval link is still out there.
func TestDeleteFinishedRefusesAnExecutionThatHasNotFinished(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant, store, claimed := queueAndClaimWaitFixture(t, db, "drv-delete-active", "drv_delete_active")
		payloadsTouched := false
		discard := func(string, string) error { payloadsTouched = true; return nil }

		// Running, on a worker.
		if err := store.DeleteFinished(ctx, tenant, claimed.ID, discard); !errors.Is(err, repository.ErrExecutionActive) {
			t.Errorf("delete of a running execution = %v, want ErrExecutionActive", err)
		}
		// Waiting, on an approval.
		suspendWaitFixture(t, store, tenant, claimed, time.Now().UTC().Add(time.Hour))
		if err := store.DeleteFinished(ctx, tenant, claimed.ID, discard); !errors.Is(err, repository.ErrExecutionActive) {
			t.Errorf("delete of a waiting execution = %v, want ErrExecutionActive", err)
		}
		// Queued, on nobody yet.
		queued, err := store.QueueManualLatest(ctx, tenant, claimed.WorkflowID, driverCatalog(), "", nil)
		if err != nil {
			t.Fatalf("QueueManualLatest() error = %v", err)
		}
		if err := store.DeleteFinished(ctx, tenant, queued.ID, discard); !errors.Is(err, repository.ErrExecutionActive) {
			t.Errorf("delete of a queued execution = %v, want ErrExecutionActive", err)
		}

		if payloadsTouched {
			t.Error("a refused delete discarded payloads")
		}
		if nodeRunCount(t, db, claimed.ID) == 0 || waitCount(t, db, claimed.ID) == 0 {
			t.Error("a refused delete removed the waiting execution's trace or wait")
		}
	})
}

// PruneBeyond counts for each tenant alone, and never takes a run that is not
// finished, however old.
func TestOnlyTheNewestRunsOfEachTenantAreKept(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		busy := newRetentionFixtureFor(t, db, "drv-keep-busy", "wf_keep_busy")
		quiet := newRetentionFixtureFor(t, db, "drv-keep-quiet", "wf_keep_quiet")
		began := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
		// Every run begins a second after the one before it.
		at := 0
		begin := func(record execution.Record) execution.Record {
			at++
			if err := db.Table("executions").Where("id = ?", record.ID).
				Update("started_at", began.Add(time.Duration(at)*time.Second)).Error; err != nil {
				t.Fatal(err)
			}
			return record
		}
		one := func(fixture retentionFixture) execution.Record {
			fixture.queue(t)
			return begin(fixture.finish(t, "worker"))
		}
		quietRun := one(quiet)
		running := busy.queue(t)
		if _, _, ok, err := busy.executions.ClaimNext(ctx, "worker", time.Now().Add(time.Hour)); err != nil || !ok {
			t.Fatalf("ClaimNext() = %v, %v", ok, err)
		}
		begin(running)
		runs := make([]execution.Record, 0, 6)
		for range 6 {
			runs = append(runs, one(busy))
		}

		var discarded []string
		discard := func(tenantID, executionID string) error {
			discarded = append(discarded, tenantID+"/"+executionID)
			return nil
		}
		prune := func(keep, want int) {
			t.Helper()
			if pruned, err := busy.executions.PruneBeyond(ctx, keep, discard); err != nil || pruned != want {
				t.Fatalf("PruneBeyond(%d) = %d, %v, want %d", keep, pruned, err, want)
			}
		}
		prune(0, 0)
		// Somebody may still wait for the answer of a run that ended just now.
		prune(2, 0)
		if err := db.Table("executions").Where("finished_at IS NOT NULL AND tenant_id LIKE 'drv-keep-%'").
			Update("finished_at", time.Now().UTC().Add(-2*time.Minute)).Error; err != nil {
			t.Fatal(err)
		}
		prune(7, 0)
		prune(2, 4)
		for index, run := range runs {
			if gone := busy.gone(t, run.ID); gone != (index < 4) {
				t.Errorf("run %d of 6 gone = %v", index+1, gone)
			}
		}
		if busy.gone(t, running.ID) || quiet.gone(t, quietRun.ID) {
			t.Error("a run at work, or one of another tenant, was deleted")
		}
		if nodeRunCount(t, db, runs[0].ID) != 0 || nodeRunCount(t, db, runs[5].ID) != 1 {
			t.Error("the steps did not go with their run")
		}
		if len(discarded) != 4 || discarded[0] != "drv-keep-busy/"+runs[0].ID {
			t.Errorf("files discarded for %v", discarded)
		}
		prune(2, 0)
	})
}

// PruneForRoom takes the oldest runs of the tenant with the most of them, and no more
// than it has to.
func TestRoomIsMadeWithTheOldestRunsOfTheBusiestTenant(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		flooded := newRetentionFixtureFor(t, db, "drv-room-flooded", "wf_room_flooded")
		quiet := newRetentionFixtureFor(t, db, "drv-room-quiet", "wf_room_quiet")
		began := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
		ids := map[string][]string{}
		for fixture, count := range map[*retentionFixture]int{&flooded: 130, &quiet: 110} {
			for index := range count {
				record := fixture.queue(t)
				if err := db.Table("executions").Where("id = ?", record.ID).Updates(map[string]any{
					"started_at": began.Add(time.Duration(index) * time.Second), "status": "succeeded",
					"finished_at": began.Add(time.Duration(index) * time.Second),
				}).Error; err != nil {
					t.Fatal(err)
				}
				ids[record.TenantID] = append(ids[record.TenantID], record.ID)
			}
		}
		busy, other := ids["drv-room-flooded"], ids["drv-room-quiet"]
		// The oldest waits, and the next ended just now.
		for id, change := range map[string]map[string]any{
			busy[0]: {"status": "running", "finished_at": nil}, busy[1]: {"finished_at": time.Now().UTC()},
		} {
			if err := db.Table("executions").Where("id = ?", id).Updates(change).Error; err != nil {
				t.Fatal(err)
			}
		}
		left := func(tenant string) int64 {
			t.Helper()
			var count int64
			if err := db.Table("executions").Where("tenant_id = ?", tenant).Count(&count).Error; err != nil {
				t.Fatal(err)
			}
			return count
		}

		enough := func(context.Context) (bool, error) { return left("drv-room-flooded") <= 125, nil }
		if _, err := flooded.executions.PruneForRoom(ctx, 100, enough, nil); err != nil {
			t.Fatal(err)
		}
		if got := left("drv-room-flooded"); got > 125 || got < 102 && db.Dialector.Name() == "sqlite" {
			t.Errorf("runs left of the flooded tenant = %d", got)
		}
		if left("drv-room-quiet") != 110 {
			t.Error("the quiet tenant lost runs while the other had some to give")
		}
		if flooded.gone(t, busy[0]) || flooded.gone(t, busy[1]) || !flooded.gone(t, busy[2]) {
			t.Error("want the oldest finished run gone, and neither the one at work nor the one that ended just now")
		}

		never := func(context.Context) (bool, error) { return false, nil }
		if _, err := flooded.executions.PruneForRoom(ctx, 100, never, nil); err != nil {
			t.Fatal(err)
		}
		if got := left("drv-room-flooded"); got != 102 {
			t.Errorf("runs left of the flooded tenant = %d, want its newest 100 and the two that stay", got)
		}
		if got := left("drv-room-quiet"); got != 100 || quiet.gone(t, other[10]) {
			t.Errorf("runs left of the quiet tenant = %d, want its newest 100", got)
		}

		if err := db.Table("executions").Where("id IN ?", []string{busy[0], busy[1], busy[129]}).Update("output", strings.Repeat("x", 5000)).Error; err != nil {
			t.Fatal(err)
		}
		// Two of the three may not go.
		if bytes, err := flooded.executions.PrunableBytes(ctx); err != nil || bytes < 5000 || bytes > 9999 && db.Dialector.Name() == "sqlite" {
			t.Errorf("PrunableBytes() = %d, %v", bytes, err)
		}
		if _, err := flooded.executions.PruneForRoom(ctx, 1, never, nil); err != nil {
			t.Fatal(err)
		}
		if got := left("drv-room-flooded"); got != 3 || flooded.gone(t, busy[0]) || flooded.gone(t, busy[1]) || flooded.gone(t, busy[129]) {
			t.Errorf("runs left of the flooded tenant = %d, want its newest and the two that stay", got)
		}
	})
}
