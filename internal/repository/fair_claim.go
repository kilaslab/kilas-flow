package repository

import (
	"fmt"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/execution"
)

// fairClaimTenant picks the tenant whose queued run the next claim should take
// (FEAT-rdfjh1, fair claiming): of the tenants with a queued run, the one with
// the fewest runs in progress, and among those the one whose oldest queued run
// has waited longest.
//
// Without it the queue is one global oldest-first list, so a tenant that
// queues a thousand runs at once — a bulk import, a webhook storm — holds
// every worker until its backlog drains, and a tenant with one run behind it
// waits the whole backlog out. With it every tenant with work gets a worker
// before any tenant gets a second one, and a burst drains in the slots the
// others leave free.
//
// Runs in progress are counted the way the concurrency quota counts them:
// running or cancelling, top-level only, because an inline sub-workflow run
// holds its parent's worker rather than one of its own.
//
// A tenant in excluded (one this claim found at its concurrency quota) is not
// picked. ok is false when no tenant has a queued run left to pick.
func fairClaimTenant(tx *gorm.DB, excluded []string) (tenantID string, ok bool, err error) {
	executions := tx.NamingStrategy.TableName("executions")
	inProgress := tx.Model(&executionModel{}).
		Select("tenant_id, COUNT(*) AS in_progress").
		Where("status IN ? AND COALESCE(parent_execution_id, '') = ''",
			[]string{string(execution.StatusRunning), string(execution.StatusCancelling)}).
		Group("tenant_id")
	query := tx.Table(executions+" AS queued").
		Select("queued.tenant_id").
		Joins("LEFT JOIN (?) AS fair_load ON fair_load.tenant_id = queued.tenant_id", inProgress).
		Where("queued.status = ?", string(execution.StatusQueued))
	if len(excluded) > 0 {
		query = query.Where("queued.tenant_id NOT IN ?", excluded)
	}
	var picked []string
	err = query.
		Group("queued.tenant_id").
		Order("MAX(COALESCE(fair_load.in_progress, 0)) ASC, MIN(queued.started_at) ASC, queued.tenant_id ASC").
		Limit(1).
		Pluck("queued.tenant_id", &picked).Error
	if err != nil {
		return "", false, fmt.Errorf("pick the tenant to claim for: %w", err)
	}
	if len(picked) == 0 {
		return "", false, nil
	}
	return picked[0], true, nil
}
