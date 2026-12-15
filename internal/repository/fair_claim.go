package repository

import (
	"fmt"
	"strings"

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
	var picked []string
	if err := fairClaimTenantQuery(tx, excluded).Scan(&picked).Error; err != nil {
		return "", false, fmt.Errorf("pick the tenant to claim for: %w", err)
	}
	if len(picked) == 0 || picked[0] == "" {
		return "", false, nil
	}
	return picked[0], true, nil
}

// fairClaimTenantQuery is the statement fairClaimTenant runs, apart so its
// plan can be checked against the one the server receives.
func fairClaimTenantQuery(tx *gorm.DB, excluded []string) *gorm.DB {
	executions := tx.Statement.Quote(tx.NamingStrategy.TableName("executions"))
	if tx.Dialector.Name() == "sqlite" {
		return fairClaimTenantGrouped(tx, executions, excluded)
	}
	// queued_tenants walks idx_executions_queued_tenant one tenant at a time
	// (a loose index scan): each step is a seek to the next tenant key, so the
	// pick costs one probe per tenant with queued work rather than a read of
	// every queued row. The tenant's oldest queued run is then the first entry
	// under its key. fair_load reads only the runs in progress, which the
	// worker count bounds.
	//
	// The queued predicate is a literal, not a bound parameter: the index is
	// partial, and a planner can only match its predicate against a constant.
	query := fmt.Sprintf(`WITH RECURSIVE queued_tenants(tenant_id) AS (
	SELECT MIN(tenant_id) FROM %[1]s WHERE status = %[2]s
	UNION ALL
	SELECT (SELECT MIN(peer.tenant_id) FROM %[1]s AS peer WHERE peer.status = %[2]s AND peer.tenant_id > queued_tenants.tenant_id)
	FROM queued_tenants WHERE queued_tenants.tenant_id IS NOT NULL
)
SELECT queued_tenants.tenant_id FROM queued_tenants
LEFT JOIN (
	SELECT tenant_id, COUNT(*) AS in_progress FROM %[1]s
	WHERE status IN (%[3]s, %[4]s) AND COALESCE(parent_execution_id, '') = ''
	GROUP BY tenant_id
) AS fair_load ON fair_load.tenant_id = queued_tenants.tenant_id
WHERE queued_tenants.tenant_id IS NOT NULL%[5]s
ORDER BY COALESCE(fair_load.in_progress, 0) ASC,
	(SELECT MIN(oldest.started_at) FROM %[1]s AS oldest WHERE oldest.status = %[2]s AND oldest.tenant_id = queued_tenants.tenant_id) ASC,
	queued_tenants.tenant_id ASC
LIMIT 1`,
		executions, statusLiteral(execution.StatusQueued),
		statusLiteral(execution.StatusRunning), statusLiteral(execution.StatusCancelling),
		excludedClause(excluded))
	var args []any
	if len(excluded) > 0 {
		args = append(args, excluded)
	}
	return tx.Raw(query, args...)
}

// fairClaimTenantGrouped is the pick for SQLite: one pass over the queued rows,
// grouped by tenant. SQLite's planner prefers the equality on status in
// idx_executions_status_started to the range seek the loose index scan needs,
// which would read every queued row once per tenant; grouping reads them once,
// as the pick always has. SQLite is the single-node
// tier, where the backlog this guards against is not the shape to plan for.
func fairClaimTenantGrouped(tx *gorm.DB, executions string, excluded []string) *gorm.DB {
	exclude := ""
	var args []any
	if len(excluded) > 0 {
		exclude = " AND queued.tenant_id NOT IN ?"
		args = append(args, excluded)
	}
	query := fmt.Sprintf(`SELECT queued.tenant_id FROM %[1]s AS queued
LEFT JOIN (
	SELECT tenant_id, COUNT(*) AS in_progress FROM %[1]s
	WHERE status IN (%[3]s, %[4]s) AND COALESCE(parent_execution_id, '') = ''
	GROUP BY tenant_id
) AS fair_load ON fair_load.tenant_id = queued.tenant_id
WHERE queued.status = %[2]s%[5]s
GROUP BY queued.tenant_id
ORDER BY MAX(COALESCE(fair_load.in_progress, 0)) ASC, MIN(queued.started_at) ASC, queued.tenant_id ASC
LIMIT 1`,
		executions, statusLiteral(execution.StatusQueued),
		statusLiteral(execution.StatusRunning), statusLiteral(execution.StatusCancelling), exclude)
	return tx.Raw(query, args...)
}

func excludedClause(excluded []string) string {
	if len(excluded) == 0 {
		return ""
	}
	return " AND queued_tenants.tenant_id NOT IN ?"
}

// statusLiteral spells an execution status as an SQL string literal. Only the
// package's own status constants reach it, never caller input; it exists so
// the claim queries can name a status the way the partial queue index names
// it.
func statusLiteral(status execution.Status) string {
	return "'" + strings.ReplaceAll(string(status), "'", "''") + "'"
}
