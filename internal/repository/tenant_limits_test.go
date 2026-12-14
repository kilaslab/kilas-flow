package repository_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// limitedTenant creates a tenant row carrying settings, as the operator's
// PATCH would have stored them.
func limitedTenant(t *testing.T, db *database.DB, tenantID, settings string) repository.TenantScope {
	t.Helper()
	ctx := context.Background()
	store := repository.NewAuthStore(db.DB)
	if _, err := store.EnsureTenant(ctx, tenantID, tenantID); err != nil {
		t.Fatalf("EnsureTenant(%q) error = %v", tenantID, err)
	}
	if settings != "" {
		if _, err := store.UpdateTenantSettings(ctx, tenantID, func([]byte) ([]byte, error) {
			return []byte(settings), nil
		}); err != nil {
			t.Fatalf("UpdateTenantSettings(%q) error = %v", tenantID, err)
		}
	}
	return repository.TenantScope{ID: tenantID}
}

func limitsWorkflow(t *testing.T, db *database.DB, tenant repository.TenantScope, id string) workflow.StoredWorkflow {
	t.Helper()
	saved, err := repository.NewWorkflowStore(db.DB).SaveDraft(context.Background(), tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            id, Name: "Limits " + id,
		Nodes: []workflow.Node{{
			ID: "manual", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1),
		}},
		Connections: []workflow.Connection{}, Settings: map[string]any{},
	})
	if err != nil {
		t.Fatalf("SaveDraft(%q) error = %v", id, err)
	}
	return saved
}

func queueRuns(t *testing.T, executions *repository.GORMExecutionStore, tenant repository.TenantScope, workflowID string, count int) []string {
	t.Helper()
	ids := make([]string, 0, count)
	for range count {
		queued, err := executions.QueueManualLatest(context.Background(), tenant, workflowID, driverCatalog(), "", nil)
		if err != nil {
			t.Fatalf("QueueManualLatest() error = %v", err)
		}
		ids = append(ids, queued.ID)
		// started_at orders the queue; keep the order these were queued in
		// even on a clock that does not tick between two inserts.
		time.Sleep(2 * time.Millisecond)
	}
	return ids
}

func claim(t *testing.T, executions *repository.GORMExecutionStore, worker string) (execution.Record, bool) {
	t.Helper()
	record, _, ok, err := executions.ClaimNext(context.Background(), worker, time.Now().Add(time.Minute))
	if err != nil {
		t.Fatalf("ClaimNext(%s) error = %v", worker, err)
	}
	return record, ok
}

func finish(t *testing.T, executions *repository.GORMExecutionStore, tenant repository.TenantScope, record execution.Record) {
	t.Helper()
	finished := record
	finished.Status = execution.StatusSucceeded
	now := time.Now().UTC()
	finished.FinishedAt = &now
	finished.Output = json.RawMessage(`{}`)
	if _, err := executions.UpdateRuntime(context.Background(), tenant, finished); err != nil {
		t.Fatalf("UpdateRuntime() error = %v", err)
	}
}

func statusOf(t *testing.T, executions *repository.GORMExecutionStore, tenant repository.TenantScope, id string) execution.Status {
	t.Helper()
	record, err := executions.Get(context.Background(), tenant, id)
	if err != nil {
		t.Fatalf("Get(%s) error = %v", id, err)
	}
	return record.Status
}

// A tenant at limits.maxConcurrentExecutions keeps its further runs queued,
// not failed; another tenant's newer run is claimed past them; and the next
// of the tenant's runs is claimed once one of its running ones has finished.
// A sub-workflow run inline in its parent holds no worker and takes no slot.
func TestAClaimLeavesATenantAtItsConcurrencyLimitQueued(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		capped := limitedTenant(t, db, "drv-capped", `{"limits":{"maxConcurrentExecutions":2}}`)
		free := limitedTenant(t, db, "drv-free", "")
		cappedFlow := limitsWorkflow(t, db, capped, "drv_capped_wf")
		freeFlow := limitsWorkflow(t, db, free, "drv_free_wf")
		executions := repository.NewExecutionStore(db.DB)

		cappedRuns := queueRuns(t, executions, capped, cappedFlow.ID, 4)

		first, _ := claim(t, executions, "w1")
		second, _ := claim(t, executions, "w2")
		if first.ID != cappedRuns[0] || second.ID != cappedRuns[1] {
			t.Fatalf("claimed %s, %s; want the capped tenant's two oldest", first.ID, second.ID)
		}
		// Queued only now, so the capped tenant's two older queued runs are
		// ahead of it in age: it is claimed because they are held back.
		freeRuns := queueRuns(t, executions, free, freeFlow.ID, 1)
		third, ok := claim(t, executions, "w3")
		if !ok || third.ID != freeRuns[0] {
			t.Fatalf("third claim = (%s, %v), want the other tenant's run %s", third.ID, ok, freeRuns[0])
		}
		if extra, ok := claim(t, executions, "w4"); ok {
			t.Fatalf("a claim past the limit took %s (tenant %s)", extra.ID, extra.TenantID)
		}
		for _, id := range cappedRuns[2:] {
			if status := statusOf(t, executions, capped, id); status != execution.StatusQueued {
				t.Errorf("run %s past the limit is %s, want queued", id, status)
			}
		}

		// One finishes, and the next is claimed.
		finish(t, executions, capped, first)
		next, ok := claim(t, executions, "w5")
		if !ok || next.ID != cappedRuns[2] {
			t.Fatalf("after a run finished the claim = (%s, %v), want %s", next.ID, ok, cappedRuns[2])
		}
		if extra, ok := claim(t, executions, "w6"); ok {
			t.Fatalf("a claim past the limit took %s", extra.ID)
		}

		// An inline sub-workflow run is running and has a lease, but it runs
		// in its parent's goroutine: with second finished, next and its child
		// hold one worker, so the last run is claimed.
		if _, _, err := executions.StartChild(context.Background(), capped, repository.ChildExecution{
			WorkflowID: cappedFlow.ID, ParentExecutionID: next.ID, LatestRevision: true,
			LeaseOwner: "w5", LeaseUntil: time.Now().Add(time.Minute),
		}); err != nil {
			t.Fatalf("StartChild() error = %v", err)
		}
		finish(t, executions, capped, second)
		last, ok := claim(t, executions, "w7")
		if !ok || last.ID != cappedRuns[3] {
			t.Fatalf("with one slot free beside an inline child the claim = (%s, %v), want %s", last.ID, ok, cappedRuns[3])
		}
	})
}

// A run whose worker died still holds its slot, so reclaiming it is never held
// back by the limit, and the limit keeps counting it until it is reclaimed.
func TestAReclaimIsNotHeldBackByTheConcurrencyLimit(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		capped := limitedTenant(t, db, "drv-reclaim", `{"limits":{"maxConcurrentExecutions":1}}`)
		flow := limitsWorkflow(t, db, capped, "drv_reclaim_wf")
		executions := repository.NewExecutionStore(db.DB)
		runs := queueRuns(t, executions, capped, flow.ID, 2)

		// Claimed with a lease that has already run out: its worker "died".
		abandoned, ok, err := func() (execution.Record, bool, error) {
			record, _, ok, err := executions.ClaimNext(context.Background(), "dead", time.Now().Add(-time.Second))
			return record, ok, err
		}()
		if err != nil || !ok || abandoned.ID != runs[0] {
			t.Fatalf("first claim = (%s, %v, %v), want %s", abandoned.ID, ok, err, runs[0])
		}
		reclaimed, ok := claim(t, executions, "rescuer")
		if !ok || reclaimed.ID != runs[0] {
			t.Fatalf("reclaim at the limit = (%s, %v), want the abandoned %s", reclaimed.ID, ok, runs[0])
		}
		if extra, ok := claim(t, executions, "other"); ok {
			t.Fatalf("a claim past the limit took %s", extra.ID)
		}
		if status := statusOf(t, executions, capped, runs[1]); status != execution.StatusQueued {
			t.Errorf("the queued run is %s, want queued", status)
		}
	})
}

// The limit holds when claims race: every claimer, on SQLite through its one
// connection and on PostgreSQL through the tenant's quota lock across a pool
// of connections, sees the slots the others took. A tenant with no limit is
// claimed as freely as before.
func TestConcurrentClaimsNeverExceedATenantsLimit(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		const limit, queued, claimers = 3, 12, 12
		capped := limitedTenant(t, db, "drv-race", fmt.Sprintf(`{"limits":{"maxConcurrentExecutions":%d}}`, limit))
		flow := limitsWorkflow(t, db, capped, "drv_race_wf")
		executions := repository.NewExecutionStore(db.DB)
		queueRuns(t, executions, capped, flow.ID, queued)

		claimed := raceClaims(t, executions, claimers)
		if claimed != limit {
			t.Fatalf("%d racing claims took %d runs, want exactly the limit of %d", claimers, claimed, limit)
		}
		running, _ := countByStatus(t, executions, capped)
		if running != limit {
			t.Errorf("%d running after the race, want %d", running, limit)
		}

		// The same race for a tenant without a limit claims one run per claimer.
		unlimited := limitedTenant(t, db, "drv-unlimited", `{"limits":{"maxActiveWorkflows":5}}`)
		other := limitsWorkflow(t, db, unlimited, "drv_unlimited_wf")
		queueRuns(t, executions, unlimited, other.ID, 6)
		if claimed := raceClaims(t, executions, 6); claimed != 6 {
			t.Errorf("6 racing claims of an unlimited tenant took %d runs, want 6", claimed)
		}
	})
}

func raceClaims(t *testing.T, executions *repository.GORMExecutionStore, claimers int) int {
	t.Helper()
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		claimed int
		errs    []error
		start   = make(chan struct{})
	)
	for index := range claimers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, _, ok, err := executions.ClaimNext(context.Background(), fmt.Sprintf("racer-%d", index), time.Now().Add(time.Minute))
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, err)
			}
			if ok {
				claimed++
			}
		}()
	}
	close(start)
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		t.Fatalf("racing claims failed: %v", err)
	}
	return claimed
}

func countByStatus(t *testing.T, executions *repository.GORMExecutionStore, tenant repository.TenantScope) (running, queued int) {
	t.Helper()
	page, err := executions.List(context.Background(), tenant, repository.ExecutionFilter{Limit: 100})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	for _, item := range page.Records {
		switch item.Status {
		case execution.StatusRunning:
			running++
		case execution.StatusQueued:
			queued++
		}
	}
	return running, queued
}

// Racing activations of different workflows cannot both take the last slot of
// limits.maxActiveWorkflows.
func TestConcurrentActivationsNeverExceedATenantsLimit(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		const limit, workflows = 2, 8
		tenant := limitedTenant(t, db, "drv-activate", fmt.Sprintf(`{"limits":{"maxActiveWorkflows":%d}}`, limit))
		store := repository.NewWorkflowStore(db.DB)
		ids := make([]string, 0, workflows)
		for index := range workflows {
			ids = append(ids, limitsWorkflow(t, db, tenant, fmt.Sprintf("drv_act_%d", index)).ID)
		}
		var (
			wg      sync.WaitGroup
			mu      sync.Mutex
			won     int
			refused int
			errs    []error
			start   = make(chan struct{})
		)
		for _, id := range ids {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_, err := store.Activate(context.Background(), tenant, id, driverCatalog())
				mu.Lock()
				defer mu.Unlock()
				var quota *repository.ActiveWorkflowLimitError
				switch {
				case err == nil:
					won++
				case errors.As(err, &quota):
					refused++
				default:
					errs = append(errs, err)
				}
			}()
		}
		close(start)
		wg.Wait()
		if err := errors.Join(errs...); err != nil {
			t.Fatalf("racing activations failed: %v", err)
		}
		if won != limit || refused != workflows-limit {
			t.Errorf("%d racing activations: %d won and %d refused, want %d and %d", workflows, won, refused, limit, workflows-limit)
		}
	})
}
