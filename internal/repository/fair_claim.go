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
	err = fairClaimTenantQuery(tx, excluded, true).Scan(&picked).Error
	if err != nil && strings.Contains(err.Error(), "no such index") {
		// Somebody dropped it. The queue goes on, slower the longer it is.
		err = fairClaimTenantQuery(tx, excluded, false).Scan(&picked).Error
	}
	if err != nil {
		return "", false, fmt.Errorf("pick the tenant to claim for: %w", err)
	}
	if len(picked) == 0 || picked[0] == "" {
		return "", false, nil
	}
	return picked[0], true, nil
}

// fairClaimTenantQuery is the statement fairClaimTenant runs, apart so its
// plan can be checked against the one the server receives. named is whether it names
// its index, where that helps.
func fairClaimTenantQuery(tx *gorm.DB, excluded []string, named bool) *gorm.DB {
	table := tx.NamingStrategy.TableName("executions")
	executions := tx.Statement.Quote(table)
	// queued_tenants walks idx_executions_queued_tenant one tenant at a time
	// (a loose index scan): each step is a seek to the next tenant key, so the
	// pick costs one probe per tenant with queued work rather than a read of
	// every queued row. The tenant's oldest queued run is then the first entry
	// under its key. fair_load reads only the runs in progress, which the
	// worker count bounds.
	//
	// SQLite's planner prefers the equality on status in another index, and would read
	// every queued row for each step, so it is told which index to use.
	//
	// The queued predicate is a literal, not a bound parameter: the index is
	// partial, and a planner can only match its predicate against a constant.
	index := ""
	if named && tx.Dialector.Name() == "sqlite" {
		// Migrations put the prefix of the tables in front of the indexes too.
		index = " INDEXED BY " + tx.Statement.Quote(strings.TrimSuffix(table, "executions")+"idx_executions_queued_tenant")
	}
	query := fmt.Sprintf(`WITH RECURSIVE queued_tenants(tenant_id) AS (
	SELECT MIN(tenant_id) FROM %[1]s%[6]s WHERE status = %[2]s
	UNION ALL
	SELECT (SELECT MIN(peer.tenant_id) FROM %[1]s AS peer%[6]s WHERE peer.status = %[2]s AND peer.tenant_id > queued_tenants.tenant_id)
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
	(SELECT MIN(oldest.started_at) FROM %[1]s AS oldest%[6]s WHERE oldest.status = %[2]s AND oldest.tenant_id = queued_tenants.tenant_id) ASC,
	queued_tenants.tenant_id ASC
LIMIT 1`,
		executions, statusLiteral(execution.StatusQueued),
		statusLiteral(execution.StatusRunning), statusLiteral(execution.StatusCancelling),
		excludedClause(excluded), index)
	var args []any
	if len(excluded) > 0 {
		args = append(args, excluded)
	}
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
