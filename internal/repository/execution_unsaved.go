package repository

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"
)

// MarkUnsaved schedules one finished execution for deletion at discardAfter,
// because its workflow's save settings say not to keep it (FEAT-5xp08w).
//
// It only stamps the row. Deleting at once would take the result away from
// every reader that comes for it after the run ends: `kilasflow run --wait`
// polling the API, the editor fetching the trace when its live feed reports
// the end, a webhook boundary in another process answering its caller from
// the record, a retry or "execute step" built on the run. Those readers come
// within moments; DiscardUnsaved deletes the row once the time has passed.
//
// The guard is the finished statuses, so a run that is queued, running,
// cancelling or waiting is never marked — a wait is resumed later, and
// marking it would delete the checkpoint it resumes from. It reports whether
// a row was marked; false (no error) is an execution that is gone, not this
// tenant's, or not finished.
func (store *GORMExecutionStore) MarkUnsaved(ctx context.Context, tenant TenantScope, executionID string, discardAfter time.Time) (bool, error) {
	if err := tenant.validate(); err != nil {
		return false, err
	}
	if executionID == "" || discardAfter.IsZero() {
		return false, fmt.Errorf("execution ID and discard time are required")
	}
	at := discardAfter.UTC()
	result := store.db.WithContext(ctx).Model(&executionModel{}).
		Where("tenant_id = ? AND id = ? AND status IN ?", tenant.ID, executionID, finishedExecutionStatuses).
		Update("discard_after", &at)
	if result.Error != nil {
		return false, fmt.Errorf("mark execution %s unsaved: %w", executionID, result.Error)
	}
	return result.RowsAffected > 0, nil
}

// dueUnsaved narrows a query to the runs that are not kept and whose time has
// come.
//
// The status is compared as an expression to keep it from choosing the index.
// Without statistics SQLite rates the one on status above both the index over
// due runs and a list of ids, and then reads every finished run there is.
func dueUnsaved(cutoff time.Time) func(*gorm.DB) *gorm.DB {
	return func(query *gorm.DB) *gorm.DB {
		return query.Where("discard_after IS NOT NULL AND discard_after <= ? AND status || '' IN ?", cutoff, finishedExecutionStatuses)
	}
}

// unsavedQuery reads one batch of them, the longest due first.
func unsavedQuery(tx *gorm.DB, due func(*gorm.DB) *gorm.DB, limit int) *gorm.DB {
	return due(tx.Model(&executionModel{}).Select("id", "tenant_id")).Order("discard_after ASC, id ASC").Limit(limit)
}

// DiscardUnsaved deletes the executions MarkUnsaved scheduled whose time has
// come, with everything they own, and reports how many went.
//
// It is PruneExpired with another predicate: the same batches, the same
// payload discard before the rows (the row is the only record of what the
// run wrote to disk), and the same row removal (deleteExecutionRows), so a
// run that is not kept leaves exactly what a run retention removed leaves:
// nothing but its line in the usage ledger and its outcome in the
// notification outbox, both written in the transaction that made it terminal
// and neither tied to the execution row.
//
// The finished-status guard is restated on the delete, so a row cannot be
// removed if something moved it back out of a finished status after it was
// marked. Several processes may sweep at once; the loser of a batch removes
// nothing and stops.
func (store *GORMExecutionStore) DiscardUnsaved(
	ctx context.Context,
	now time.Time,
	batch int,
	discard func(tenantID, executionID string) error,
) (int, error) {
	if batch <= 0 {
		batch = DefaultExecutionPruneBatch
	}
	due := dueUnsaved(now.UTC())
	pace := newSweepPace(store.db, batch)
	total := 0
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		wanted := pace.batch
		var candidates []expiredExecution
		reading, err := timed(store.db.WithContext(ctx), func(tx *gorm.DB) error {
			return unsavedQuery(tx, due, wanted).Find(&candidates).Error
		})
		if err != nil {
			return total, fmt.Errorf("read the unsaved executions to discard: %w", err)
		}
		if len(candidates) == 0 {
			return total, nil
		}
		if discard != nil {
			for _, candidate := range candidates {
				if err := discard(candidate.TenantID, candidate.ID); err != nil {
					return total, fmt.Errorf("discard the payloads of execution %s: %w", candidate.ID, err)
				}
			}
		}
		ids := make([]string, 0, len(candidates))
		for _, candidate := range candidates {
			ids = append(ids, candidate.ID)
		}
		removed, held, err := store.deleteExecutionRows(ctx, ids, due)
		if err != nil {
			return total, err
		}
		total += removed
		if removed == 0 || len(candidates) < wanted {
			return total, nil
		}
		if err := rest(ctx, pace.took(reading+held)); err != nil {
			return total, err
		}
	}
}
