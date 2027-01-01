package repository

import (
	"context"
	"fmt"

	"gorm.io/gorm"
)

// TenantPurgeResult names what purging one tenant removed: the execution
// rows, the node-run rows that traced them, the waits that suspended them and
// the idempotency keys that recorded them. It is evidence for a deletion
// request, which is honoured only when the caller can see that it was.
type TenantPurgeResult struct {
	Executions int
	NodeRuns   int
	Waits      int
	// Plans counts the partial-run and draft-run plans kept beside the
	// tenant's executions, each of which may hold an unsaved workflow document.
	Plans int
	// CustomData counts the custom data rows the tenant's workflows saved
	// about their runs with an Execution Data node.
	CustomData int
	// IdempotencyKeys counts the request-idempotency keys the tenant owned.
	IdempotencyKeys int
}

// add counts what another part of a purge removed.
func (result *TenantPurgeResult) add(more TenantPurgeResult) {
	result.Executions += more.Executions
	result.NodeRuns += more.NodeRuns
	result.Waits += more.Waits
	result.Plans += more.Plans
	result.CustomData += more.CustomData
	result.IdempotencyKeys += more.IdempotencyKeys
}

// purgeRest is how long the purge of a tenant rests between its batches, in batches. Less
// than a sweep does, since somebody waits for it.
const purgeRest = 1

// PurgeTenant deletes every execution, node run and wait one tenant owns, and
// the idempotency keys it holds, in one transaction. On SQLite, where nobody else
// writes during that, most of it goes before, in the small batches of a sweep: the
// runs that are over and the keys. A purge that fails on the way has removed those. It is the repository half
// of a tenant deletion: the datastore engine's PurgeTenant owns the catalogue
// and the physical tables, and this owns the trace, because a datastore row
// written once is copied into a node-run row that outlives the datastore.
//
// The waits go first: execution_waits.execution_id is ON DELETE RESTRICT, so a
// leftover wait keeps its execution — and every node run below it — alive.
//
// The idempotency keys travel with the trace: a key's recorded outcome names
// the execution a run queued or the datastore row a write returned, so it is
// the tenant's data and outlives neither.
//
// Node runs and waits go first, in that order. Both foreign keys into
// executions are declared ON DELETE RESTRICT, so deleting an execution that
// still has a trace or a suspended run fails the whole statement rather than
// cascading — and a tenant whose approval has been waiting for days is the
// ordinary case, not an edge one.
//
// An empty tenant purges to zero rather than failing, so a retried deletion
// converges. An empty tenant id is refused outright: it matches nothing, and
// a purge that matches nothing by accident is one typo away from a purge
// that matches everything by accident.
func (store *GORMExecutionStore) PurgeTenant(ctx context.Context, tenant TenantScope) (TenantPurgeResult, error) {
	if err := tenant.validate(); err != nil {
		return TenantPurgeResult{}, err
	}

	before, err := store.purgeAhead(ctx, tenant)
	if err != nil {
		return before, err
	}
	var result TenantPurgeResult
	err = store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// The runs before what belongs to them, as all others take them. The other way round
		// PostgreSQL ends the purge as a deadlock, or the end of a run that comes with it, and
		// a wait stored in between keeps its run. SQLite has no such lock, and one that writes.
		if tx.Name() != "sqlite" {
			if err := tx.Exec("SELECT id FROM executions WHERE tenant_id = ? ORDER BY id FOR UPDATE", tenant.ID).Error; err != nil {
				return fmt.Errorf("lock tenant executions: %w", err)
			}
		}
		nodeRuns := nodeRunsOf(tx, tenant.ID).Delete(&executionNodeRunModel{})
		if nodeRuns.Error != nil {
			return fmt.Errorf("purge tenant node runs: %w", nodeRuns.Error)
		}
		waits := tx.Where("tenant_id = ?", tenant.ID).Delete(&executionWaitModel{})
		if waits.Error != nil {
			return fmt.Errorf("purge tenant waits: %w", waits.Error)
		}
		plans := tx.Where("tenant_id = ?", tenant.ID).Delete(&executionPlanModel{})
		if plans.Error != nil {
			return fmt.Errorf("purge tenant execution plans: %w", plans.Error)
		}
		customData := tx.Where("tenant_id = ?", tenant.ID).Delete(&executionCustomDataModel{})
		if customData.Error != nil {
			return fmt.Errorf("purge tenant execution custom data: %w", customData.Error)
		}
		executions := tx.Where("tenant_id = ?", tenant.ID).Delete(&executionModel{})
		if executions.Error != nil {
			return fmt.Errorf("purge tenant executions: %w", executions.Error)
		}
		// Keep this when the purge orchestrator lands: the schema-driven
		// completeness test requires every tenant_id table be covered. No
		// foreign key ties the keys to executions, so the order is free.
		keys, err := purgeIdempotencyKeys(tx, tenant)
		if err != nil {
			return err
		}
		result = TenantPurgeResult{
			Executions:      int(executions.RowsAffected),
			NodeRuns:        int(nodeRuns.RowsAffected),
			Waits:           int(waits.RowsAffected),
			Plans:           int(plans.RowsAffected),
			CustomData:      int(customData.RowsAffected),
			IdempotencyKeys: int(keys),
		}
		return nil
	})
	if err != nil {
		return before, err
	}
	result.add(before)
	return result, nil
}

// purgeAhead removes in batches what can go without the rest (see PurgeTenant).
func (store *GORMExecutionStore) purgeAhead(ctx context.Context, tenant TenantScope) (TenantPurgeResult, error) {
	pace := store.executionPace(0)
	if pace.free {
		return TenantPurgeResult{}, nil
	}
	pace.rests = purgeRest
	removed, err := store.sweepExecutions(ctx, pace, func(query *gorm.DB) *gorm.DB {
		return query.Where("tenant_id = ? AND status IN ?", tenant.ID, finishedExecutionStatuses)
	}, "started_at ASC, id ASC", nil, nil)
	if err != nil {
		return removed, fmt.Errorf("purge tenant executions: %w", err)
	}
	pace = newDataPace(store.db, DefaultIdempotencySweepBatch)
	pace.rests = purgeRest
	keys, err := sweepLargeRows(ctx, store.db, pace, idempotencyData, "tenant idempotency keys",
		func(tx *gorm.DB, limit int) (ids []uint, err error) {
			err = tx.Model(&idempotencyKeyModel{}).Where("tenant_id = ?", tenant.ID).Limit(limit).Pluck("id", &ids).Error
			return ids, err
		},
		func(tx *gorm.DB, ids []uint) *gorm.DB {
			return tx.Where("id IN ? AND tenant_id = ?", ids, tenant.ID).Delete(&idempotencyKeyModel{})
		})
	removed.IdempotencyKeys = int(keys)
	return removed, err
}

// nodeRunsOf finds the node runs of a tenant through its runs: they are
// indexed by execution alone, and the foreign key leaves none without one.
func nodeRunsOf(tx *gorm.DB, tenantID string) *gorm.DB {
	return tx.Where("tenant_id = ? AND execution_id IN (?)", tenantID,
		tx.Session(&gorm.Session{NewDB: true}).Model(&executionModel{}).Select("id").Where("tenant_id = ?", tenantID))
}
