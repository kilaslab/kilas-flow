package repository

import (
	"context"
	"fmt"

	"github.com/kilaslab/kilas-flow/internal/execution"
)

// tenantCount is one row of a per-tenant count.
type tenantCount struct {
	TenantID string
	Total    int64
}

// QueuedByTenant counts the executions waiting for a worker, per tenant. It is
// QueueDepth split by whose work it is: the shared queue's total says how deep
// it is, this says who is waiting, which is the question fair claiming and the
// per-tenant concurrency quota raise. A tenant with nothing queued is absent.
// For the metrics gauge, read at scrape time.
func (store *GORMExecutionStore) QueuedByTenant(ctx context.Context) (map[string]int64, error) {
	return store.countByTenant(ctx, "count queued executions per tenant",
		"status = ?", string(execution.StatusQueued))
}

// QueuedFor counts one tenant's executions waiting for a worker. It runs on
// every webhook delivery, so the status is written as a literal: the partial
// index on queued rows (tenant_id, started_at, id) only matches a literal
// predicate, and a bound parameter could let a cached generic plan read the
// tenant's whole history instead, during exactly the flood it is counting.
func (store *GORMExecutionStore) QueuedFor(ctx context.Context, tenant TenantScope) (int64, error) {
	if err := tenant.validate(); err != nil {
		return 0, err
	}
	var queued int64
	if err := store.db.WithContext(ctx).Model(&executionModel{}).
		Where("tenant_id = ? AND status = "+statusLiteral(execution.StatusQueued), tenant.ID).
		Count(&queued).Error; err != nil {
		return 0, fmt.Errorf("count the tenant's queued executions: %w", err)
	}
	return queued, nil
}

// InProgressByTenant counts the executions running or being cancelled, per
// tenant, top-level only: the same load the per-tenant concurrency quota
// enforces and fair claiming orders tenants by, since an inline sub-workflow
// run holds its parent's worker rather than one of its own. Unlike the
// per-process running gauge this is read from the database, so it is the
// deployment's total whichever process scrapes it. A tenant with nothing in
// progress is absent.
func (store *GORMExecutionStore) InProgressByTenant(ctx context.Context) (map[string]int64, error) {
	return store.countByTenant(ctx, "count in-progress executions per tenant",
		"status IN ? AND COALESCE(parent_execution_id, '') = ''",
		[]string{string(execution.StatusRunning), string(execution.StatusCancelling)})
}

func (store *GORMExecutionStore) countByTenant(ctx context.Context, what, where string, args ...any) (map[string]int64, error) {
	var rows []tenantCount
	if err := store.db.WithContext(ctx).Model(&executionModel{}).
		Select("tenant_id, COUNT(*) AS total").
		Where(where, args...).
		Group("tenant_id").
		Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	counts := make(map[string]int64, len(rows))
	for _, row := range rows {
		counts[row.TenantID] = row.Total
	}
	return counts, nil
}
