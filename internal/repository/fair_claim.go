package repository

import (
	"errors"
	"fmt"
	"strings"
	"time"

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
	tenantID, err = oneTenant(func(named bool) *gorm.DB { return fairClaimTenantQuery(tx, excluded, named) })
	if err != nil {
		return "", false, fmt.Errorf("pick the tenant to claim for: %w", err)
	}
	return tenantID, tenantID != "", nil
}

// oneTenant is what query finds, or nothing.
func oneTenant(query func(named bool) *gorm.DB) (string, error) {
	var found []string
	err := query(true).Scan(&found).Error
	if err != nil && strings.Contains(err.Error(), "no such index") {
		// Somebody dropped it. The queue goes on, slower the longer it is.
		err = query(false).Scan(&found).Error
	}
	if err != nil || len(found) == 0 {
		return "", err
	}
	return found[0], nil
}

// soonerThan is the queued run of of.Sooner that goes before oldest, the oldest one of
// its tenant, if there is one.
//
// Tenants share the workers as they would without it. A tenant whose oldest run stays
// in the queue would go before the others for as long, so this is only for a run that
// waited longer than any of theirs that this claim could take.
func soonerThan(oldest executionModel, tx *gorm.DB, excluded []string, of ClaimOf, claimable func(*gorm.DB) *gorm.DB) (sooner executionModel, ok bool, err error) {
	runs := of.Sooner(oldest.TenantID, oldest.StartedAt)
	if len(runs) == 0 {
		return executionModel{}, false, nil
	}
	err = of.scope(claimable(claimQueuedQuery(tx, oldest.TenantID, nil))).Where("id IN ?", runs).First(&sooner).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return executionModel{}, false, nil
	}
	if err != nil {
		return executionModel{}, false, fmt.Errorf("find a run that goes sooner: %w", err)
	}
	older, err := oneTenant(func(named bool) *gorm.DB {
		return olderElsewhereQuery(tx, append([]string{oldest.TenantID}, excluded...), sooner.StartedAt, of, named)
	})
	if err != nil {
		return executionModel{}, false, fmt.Errorf("look for older runs of other tenants: %w", err)
	}
	return sooner, older == "", nil
}

// fairClaimTenantQuery is the statement fairClaimTenant runs, apart so its
// plan can be checked against the one the server receives. named is whether it names
// its index, where that helps.
func fairClaimTenantQuery(tx *gorm.DB, excluded []string, named bool) *gorm.DB {
	queuedTenants, executions, index := queuedTenantsQuery(tx, named)
	// The tenant's oldest queued run is the first entry under its key. fair_load reads
	// only the runs in progress, which the worker count bounds.
	query := fmt.Sprintf(`%[1]s
SELECT queued_tenants.tenant_id FROM queued_tenants
LEFT JOIN (
	SELECT tenant_id, COUNT(*) AS in_progress FROM %[2]s
	WHERE status IN (%[4]s, %[5]s) AND COALESCE(parent_execution_id, '') = ''
	GROUP BY tenant_id
) AS fair_load ON fair_load.tenant_id = queued_tenants.tenant_id
WHERE queued_tenants.tenant_id IS NOT NULL%[6]s
ORDER BY COALESCE(fair_load.in_progress, 0) ASC,
	(SELECT MIN(oldest.started_at) FROM %[2]s AS oldest%[7]s WHERE oldest.status = %[3]s AND oldest.tenant_id = queued_tenants.tenant_id) ASC,
	queued_tenants.tenant_id ASC
LIMIT 1`,
		queuedTenants, executions, statusLiteral(execution.StatusQueued),
		statusLiteral(execution.StatusRunning), statusLiteral(execution.StatusCancelling),
		excludedClause(excluded), index)
	var args []any
	if len(excluded) > 0 {
		args = append(args, excluded)
	}
	return tx.Raw(query, args...)
}

// olderElsewhereQuery finds a tenant other than these with a run that was queued by
// then and that of does not leave out by its ID or its workflow.
func olderElsewhereQuery(tx *gorm.DB, tenants []string, then time.Time, of ClaimOf, named bool) *gorm.DB {
	queuedTenants, executions, index := queuedTenantsQuery(tx, named)
	leftOut, args := "", []any{tenants, then}
	if len(of.Except) > 0 {
		leftOut, args = leftOut+" AND older.id NOT IN ?", append(args, of.Except)
	}
	if len(of.NotOf) > 0 {
		leftOut, args = leftOut+" AND older.workflow_id NOT IN ?", append(args, of.NotOf)
	}
	return tx.Raw(fmt.Sprintf(`%[1]s
SELECT queued_tenants.tenant_id FROM queued_tenants
WHERE queued_tenants.tenant_id NOT IN ?
	AND EXISTS (SELECT 1 FROM %[2]s AS older%[3]s WHERE older.status = %[4]s AND older.tenant_id = queued_tenants.tenant_id AND older.started_at <= ?%[5]s)
LIMIT 1`, queuedTenants, executions, index, statusLiteral(execution.StatusQueued), leftOut), args...)
}

// queuedTenantsQuery begins a statement that reads the tenants with a queued run from
// queued_tenants. It comes with the table and with what follows its name to name the
// index.
func queuedTenantsQuery(tx *gorm.DB, named bool) (query, executions, index string) {
	table := tx.NamingStrategy.TableName("executions")
	executions = tx.Statement.Quote(table)
	// queued_tenants walks idx_executions_queued_tenant one tenant at a time
	// (a loose index scan): each step is a seek to the next tenant key, so the
	// pick costs one probe per tenant with queued work rather than a read of
	// every queued row.
	//
	// SQLite's planner prefers the equality on status in another index, and would read
	// every queued row for each step, so it is told which index to use.
	//
	// The queued predicate is a literal, not a bound parameter: the index is
	// partial, and a planner can only match its predicate against a constant.
	if named && tx.Dialector.Name() == "sqlite" {
		// Migrations put the prefix of the tables in front of the indexes too.
		index = " INDEXED BY " + tx.Statement.Quote(strings.TrimSuffix(table, "executions")+"idx_executions_queued_tenant")
	}
	return fmt.Sprintf(`WITH RECURSIVE queued_tenants(tenant_id) AS (
	SELECT MIN(tenant_id) FROM %[1]s%[3]s WHERE status = %[2]s
	UNION ALL
	SELECT (SELECT MIN(peer.tenant_id) FROM %[1]s AS peer%[3]s WHERE peer.status = %[2]s AND peer.tenant_id > queued_tenants.tenant_id)
	FROM queued_tenants WHERE queued_tenants.tenant_id IS NOT NULL
)`, executions, statusLiteral(execution.StatusQueued), index), executions, index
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
