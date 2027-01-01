package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/kilaslab/kilas-flow/internal/execution"
)

// ErrExecutionActive reports a delete of an execution that has not finished.
var ErrExecutionActive = errors.New("execution has not finished")

// finishedExecutionStatuses are the statuses no worker will act on again, and
// so the only ones a caller may delete: succeeded, failed, cancelled. Queued
// and running are work in flight, cancelling is work being stopped, and waiting
// is parked on an approval or a timer a later request resumes.
var finishedExecutionStatuses = []string{
	string(execution.StatusSucceeded),
	string(execution.StatusFailed),
	string(execution.StatusCancelled),
}

// DeleteFinished deletes one finished execution of one tenant, with the node
// runs that traced it, the waits it was suspended on, the plan a partial or
// draft run kept beside it, and its stored binary payloads.
//
// It is the caller-requested twin of PruneExpired and shares that sweep's row
// removal (deleteExecutionRows), so there is one answer to what deleting an
// execution removes. discard removes the stored payloads, as it does there, and
// is called before the rows go for the same reason: the execution row is the
// only record of what the run wrote to disk.
//
// An id that is not this tenant's reads as ErrNotFound, exactly as a missing
// one does. An execution that is queued, running, being cancelled or waiting is
// refused with ErrExecutionActive: deleting it would take work out of the queue
// that nobody cancelled, or strand a wait whose approval link is still out
// there. The status is checked again by the delete statement itself, so a run
// cannot slip from finished back into the queue between the read and the
// delete.
func (store *GORMExecutionStore) DeleteFinished(
	ctx context.Context,
	tenant TenantScope,
	executionID string,
	discard func(tenantID, executionID string) error,
) error {
	if err := tenant.validate(); err != nil {
		return err
	}
	var current executionModel
	if err := store.db.WithContext(ctx).Select("id", "status").
		Where("tenant_id = ? AND id = ?", tenant.ID, executionID).
		First(&current).Error; err != nil {
		return mapNotFound(err, "execution")
	}
	finished := func(query *gorm.DB) *gorm.DB {
		return query.Where("tenant_id = ? AND status IN ?", tenant.ID, finishedExecutionStatuses)
	}
	switch execution.Status(current.Status) {
	case execution.StatusSucceeded, execution.StatusFailed, execution.StatusCancelled:
	default:
		return fmt.Errorf("%w: execution %s is %s", ErrExecutionActive, executionID, current.Status)
	}

	if _, err := readAhead(store.db.WithContext(ctx), executionData, []string{executionID}); err != nil {
		return fmt.Errorf("read the execution to delete: %w", err)
	}
	if discard != nil {
		if err := discard(tenant.ID, executionID); err != nil {
			return fmt.Errorf("discard the payloads of execution %s: %w", executionID, err)
		}
	}
	removed, _, err := store.deleteExecutionRows(ctx, []string{executionID}, finished)
	if err != nil {
		return err
	}
	if removed.Executions == 0 {
		// Another request, or the retention sweep, removed it first.
		return fmt.Errorf("%w: execution", ErrNotFound)
	}
	return nil
}

// deleteExecutionRows removes the executions among ids that still satisfy
// guard, with every row that belongs to them, in one transaction, and reports
// what went and how long it held the database, which leaves out
// the time it waited for its turn. It is the one place an execution's rows are
// deleted outside a whole-tenant purge: the retention sweep and a caller's
// delete both end here.
//
// guard is the caller's statement of which of those ids may go — an age bound
// for the sweep, a tenant and a finished status for a request. It is applied
// twice: once to choose the executions whose rows are removed, so a run the
// guard protects keeps its trace, and once on the delete itself, which is what
// makes that statement, read on its own, unable to remove a protected row.
func (store *GORMExecutionStore) deleteExecutionRows(ctx context.Context, ids []string, guard func(*gorm.DB) *gorm.DB) (TenantPurgeResult, time.Duration, error) {
	var removed TenantPurgeResult
	if len(ids) == 0 {
		return removed, 0, nil
	}
	var began time.Time
	err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		began = time.Now()
		// Locked in one order, and before what belongs to them, as all others take them. SQLite
		// has no such lock, and one that writes.
		var doomed []string
		if err := guard(tx.Model(&executionModel{}).Clauses(clause.Locking{Strength: "UPDATE"}).Where("id IN ?", ids)).
			Order("id").Pluck("id", &doomed).Error; err != nil {
			return fmt.Errorf("read the executions to delete: %w", err)
		}
		if len(doomed) == 0 {
			return nil
		}
		// Node runs and waits first. Both foreign keys into executions are
		// declared ON DELETE RESTRICT, so deleting an execution that still has
		// a trace, or a wait it once resumed from, fails the whole statement
		// rather than cascading. A finished run keeps its consumed waits, so
		// the second delete is the ordinary case for any run that paused.
		rows, err := deleteOf(tx, doomed, &executionNodeRunModel{}, "node runs")
		if err != nil {
			return err
		}
		waits, err := deleteOf(tx, doomed, &executionWaitModel{}, "waits")
		if err != nil {
			return err
		}
		// A plan goes with its execution, and the unsaved draft it may hold
		// with it. No foreign key ties the two, so the order is free; it is
		// limited to the executions chosen above, so a run the guard protects
		// keeps its plan.
		plans, err := deleteOf(tx, doomed, &executionPlanModel{}, "plans")
		if err != nil {
			return err
		}
		// The custom data the workflow saved about each run, likewise.
		customData, err := deleteOf(tx, doomed, &executionCustomDataModel{}, "custom data")
		if err != nil {
			return err
		}
		result := guard(tx.Where("id IN ?", doomed)).Delete(&executionModel{})
		if result.Error != nil {
			return fmt.Errorf("delete executions: %w", result.Error)
		}
		removed = TenantPurgeResult{Executions: int(result.RowsAffected), NodeRuns: rows, Waits: waits, Plans: plans, CustomData: customData}
		return nil
	})
	if err != nil {
		return TenantPurgeResult{}, 0, err
	}
	return removed, time.Since(began), nil
}

// deleteOf deletes the rows of one table that belong to these executions.
func deleteOf(tx *gorm.DB, executionIDs []string, model any, what string) (int, error) {
	result := tx.Where("execution_id IN ?", executionIDs).Delete(model)
	if result.Error != nil {
		return 0, fmt.Errorf("delete execution %s: %w", what, result.Error)
	}
	return int(result.RowsAffected), nil
}
