package repository_test

import (
	"context"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// A tenant's runs of a month are those the ledger has for it and those that began
// in it and go on, without the manual ones and those that other runs started.
func TestRunsInMonthCountsEndedAndOpenRuns(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := limitedTenant(t, db, "drv-month", "")
		other := limitedTenant(t, db, "drv-month-other", "")
		flow := limitsWorkflow(t, db, tenant, "drv_month_wf")
		executions := repository.NewExecutionStore(db.DB)
		december := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

		count := func(month time.Time) int64 {
			t.Helper()
			runs, err := executions.RunsInMonth(ctx, tenant, month)
			if err != nil {
				t.Fatalf("RunsInMonth() error = %v", err)
			}
			return runs
		}
		if got := count(december); got != 0 {
			t.Fatalf("RunsInMonth() = %d for a tenant that ran nothing", got)
		}

		t.Cleanup(func() {
			db.Exec("DELETE FROM usage_days WHERE tenant_id IN (?, ?)", tenant.ID, other.ID)
			db.Exec("DELETE FROM usage_day_shares WHERE tenant_id IN (?, ?)", tenant.ID, other.ID)
		})
		ended := func(table, tenantID, day, trigger, status string, runs int) {
			t.Helper()
			columns, values := `tenant_id, day, "trigger", status, executions, duration_ms, node_runs`, "?, ?, ?, ?, ?, 0, 0"
			if table == "usage_day_shares" {
				columns, values = columns+", share", values+", 3"
			}
			if err := db.Exec("INSERT INTO "+table+" ("+columns+") VALUES ("+values+")", tenantID, day, trigger, status, runs).Error; err != nil {
				t.Fatal(err)
			}
		}
		ended("usage_days", tenant.ID, "2026-12-01", "webhook", "succeeded", 1)
		ended("usage_days", tenant.ID, "2026-12-31", "hostEvent", "failed", 10)
		ended("usage_days", tenant.ID, "2026-12-31", "schedule", "cancelled", 100)
		ended("usage_day_shares", tenant.ID, "2026-12-31", "hostEvent", "failed", 1000)
		// None of these are December's, or count.
		ended("usage_days", tenant.ID, "2026-11-30", "webhook", "succeeded", 7)
		ended("usage_days", tenant.ID, "2027-01-01", "webhook", "succeeded", 7)
		ended("usage_days", tenant.ID, "2026-12-15", "manual", "succeeded", 7)
		ended("usage_days", tenant.ID, "2026-12-15", "subworkflow", "succeeded", 7)
		ended("usage_day_shares", tenant.ID, "2026-12-15", "manual", "succeeded", 7)
		ended("usage_days", other.ID, "2026-12-15", "webhook", "succeeded", 7)
		if got := count(december); got != 1111 {
			t.Errorf("RunsInMonth() = %d of ended runs, want 1111", got)
		}

		open := func(status execution.Status, trigger execution.Trigger, began time.Time) {
			t.Helper()
			if _, err := executions.Create(ctx, tenant, execution.Record{
				WorkflowID: flow.ID, WorkflowVersionID: flow.LatestVersion.ID, Status: status, Trigger: trigger, StartedAt: began,
			}); err != nil {
				t.Fatalf("Create(%s) error = %v", status, err)
			}
		}
		for _, status := range []execution.Status{execution.StatusQueued, execution.StatusRunning, execution.StatusWaiting, execution.StatusCancelling} {
			open(status, execution.TriggerWebhook, december)
			// It waits since November, or is somebody's own.
			open(status, execution.TriggerWebhook, time.Date(2026, 11, 30, 23, 59, 59, 0, time.UTC))
			open(status, execution.TriggerManual, december)
			open(status, execution.TriggerSubworkflow, december)
		}
		// Ended, so the ledger has it.
		open(execution.StatusSucceeded, execution.TriggerWebhook, december)
		if got := count(december); got != 1115 {
			t.Errorf("RunsInMonth() = %d with four open runs, want 1115", got)
		}
		if got := count(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)); got != 7 {
			t.Errorf("RunsInMonth() = %d in January, want 7: a run that is open since December is December's", got)
		}
		// The month is UTC's: it is still December there.
		if got := count(time.Date(2027, 1, 1, 6, 0, 0, 0, time.FixedZone("WIB", 7*3600))); got != 1115 {
			t.Errorf("RunsInMonth() = %d before the UTC month ended, want 1115", got)
		}
		if _, err := executions.RunsInMonth(ctx, repository.TenantScope{}, december); err == nil {
			t.Error("RunsInMonth() with no tenant must be refused")
		}
	})
}
