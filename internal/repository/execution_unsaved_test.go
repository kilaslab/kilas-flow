package repository_test

import (
	"context"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// An execution its workflow's save settings do not keep (FEAT-5xp08w) is read
// whole until its discard time, and then removed with everything it owns —
// while the usage it was metered at, which the terminal transaction wrote to
// its own table, stays.
func TestAnUnsavedExecutionIsReadableUntilItsTimeAndThenDiscardedWithItsRows(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		fixture := newRetentionFixture(t, db, "drv_unsaved")
		// A draft run, so the execution owns a plan row as well as a trace.
		fixture.queueDraft(t)
		finished := fixture.finish(t, "drv-worker")

		discardAt := time.Now().UTC().Add(time.Minute)
		marked, err := fixture.executions.MarkUnsaved(ctx, fixture.tenant, finished.ID, discardAt)
		if err != nil || !marked {
			t.Fatalf("MarkUnsaved() = (%v, %v), want the finished run marked", marked, err)
		}

		// Before its time: nothing goes, and the record reads whole, which is
		// what `run --wait`, the editor and a webhook boundary depend on.
		removed, err := fixture.executions.DiscardUnsaved(ctx, discardAt.Add(-time.Second), 0, nil)
		if err != nil || removed != 0 {
			t.Fatalf("DiscardUnsaved(before its time) = (%d, %v), want (0, nil)", removed, err)
		}
		read, err := fixture.executions.Get(ctx, fixture.tenant, finished.ID)
		if err != nil {
			t.Fatalf("Get(before its time) error = %v", err)
		}
		if read.Status != execution.StatusSucceeded || len(read.NodeRuns) != 1 || string(read.Output) != `{"ok":true}` {
			t.Fatalf("Get(before its time) = %+v, want the whole finished record", read)
		}

		var discarded []string
		removed, err = fixture.executions.DiscardUnsaved(ctx, discardAt, 0, func(tenantID, executionID string) error {
			discarded = append(discarded, tenantID+"/"+executionID)
			return nil
		})
		if err != nil || removed != 1 {
			t.Fatalf("DiscardUnsaved(at its time) = (%d, %v), want (1, nil)", removed, err)
		}
		if len(discarded) != 1 || discarded[0] != fixture.tenant.ID+"/"+finished.ID {
			t.Errorf("payload discards = %v, want the run's own binaries removed first", discarded)
		}
		if !fixture.gone(t, finished.ID) {
			t.Error("the unsaved execution is still stored after its time")
		}
		if got := nodeRunCount(t, db, finished.ID); got != 0 {
			t.Errorf("node runs after the discard = %d, want 0", got)
		}
		if got := planCount(t, db, finished.ID); got != 0 {
			t.Errorf("execution plans after the discard = %d, want 0", got)
		}

		// Usage is metered when a run ends, not read from the run later, so a
		// run that is not kept is still counted — a host billing on the
		// ledger must not be able to avoid usage by turning saving off.
		day := finished.FinishedAt.UTC().Format(repository.UsageDayLayout)
		usage, err := repository.NewUsageStore(db.DB).Usage(ctx, fixture.tenant, repository.UsageQuery{From: day, To: day})
		if err != nil {
			t.Fatalf("Usage() error = %v", err)
		}
		var counted int64
		for _, row := range usage.Executions {
			if row.Status == execution.StatusSucceeded {
				counted += row.Executions
			}
		}
		if counted < 1 {
			t.Errorf("usage after the discard = %+v, want the discarded run still counted", usage.Executions)
		}
	})
}

// Only a finished run can be marked, and the sweep never removes one that is
// not finished: a waiting run's checkpoint is what its resume continues from.
func TestOnlyAFinishedExecutionIsMarkedUnsaved(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		fixture := newRetentionFixture(t, db, "drv_unsaved_active")
		queued := fixture.queue(t)

		marked, err := fixture.executions.MarkUnsaved(ctx, fixture.tenant, queued.ID, time.Now().Add(-time.Hour))
		if err != nil {
			t.Fatalf("MarkUnsaved(queued) error = %v", err)
		}
		if marked {
			t.Error("MarkUnsaved() marked a queued execution")
		}
		// Another tenant's id reads as nothing to mark.
		other := repository.TenantScope{ID: "drv-unsaved-other"}
		if marked, err := fixture.executions.MarkUnsaved(ctx, other, queued.ID, time.Now()); err != nil || marked {
			t.Errorf("MarkUnsaved(other tenant) = (%v, %v), want (false, nil)", marked, err)
		}
		if removed, err := fixture.executions.DiscardUnsaved(ctx, time.Now().Add(time.Hour), 0, nil); err != nil || removed != 0 {
			t.Fatalf("DiscardUnsaved() = (%d, %v), want nothing removed", removed, err)
		}
		if fixture.gone(t, queued.ID) {
			t.Error("the queued execution was discarded")
		}
	})
}
