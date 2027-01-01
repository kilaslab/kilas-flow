package repository

import (
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/tenantlimits"
)

// ActiveWorkflowLimitError refuses an activation that would take a tenant past
// its limits.maxActiveWorkflows. It is the tenant's plan, not the document,
// that is in the way: deactivating another workflow, or the operator raising
// the limit, is the fix.
type ActiveWorkflowLimitError struct {
	Limit  int
	Active int64
}

func (err *ActiveWorkflowLimitError) Error() string {
	return fmt.Sprintf("this tenant may have at most %d active workflows and has %d; deactivate one, or ask the operator to raise the limit", err.Limit, err.Active)
}

// The first key of the two-key PostgreSQL advisory locks that serialise one
// tenant's quota checks, one class per quota, so a claim never waits behind an
// activation. The second key hashes the table prefix and the tenant, so two
// prefixed installs sharing a database do not serialise each other's tenants
// (advisory locks are per database, not per schema). A hash collision costs a
// wait between two tenants, never a wrong answer.
const (
	quotaLockConcurrentExecutions int32 = 0x4b460001
	quotaLockActiveWorkflows      int32 = 0x4b460002
	quotaLockChatMemory           int32 = 0x4b460003
	// quotaLockEndpointKeys guards the per-workspace endpoint key cap.
	// 0x4b460003 and 0x4b460004 are taken by chat memory.
	quotaLockEndpointKeys int32 = 0x4b460005
	// lockLastAttempt is no tenant's: it is the deployment's (mayTryOnceMore).
	lockLastAttempt int32 = 0x4b460006
)

// tenantLimitsIn reads the tenant's limits section through tx, so the value
// the quota is checked against is the one committed when the transaction
// read it rather than one a cache held. A tenant with no row (an install
// without authentication, a test) has no limits.
func tenantLimitsIn(tx *gorm.DB, tenantID string) (tenantlimits.TenantSettings, error) {
	var tenant tenantModel
	if err := tx.Select("id", "settings").Where("id = ?", tenantID).Limit(1).Find(&tenant).Error; err != nil {
		return tenantlimits.TenantSettings{}, fmt.Errorf("read tenant limits: %w", err)
	}
	return tenantlimits.FromDocument(tenant.Settings), nil
}

// lockTenantQuota serialises one tenant's check of one quota across every
// process sharing the database, until tx ends.
//
// On PostgreSQL it takes a transaction-scoped advisory lock. The count that
// follows it is a new statement, and under READ COMMITTED (the driver's
// default, which this relies on) a new statement sees every claim or
// activation the previous holder committed, so two processes cannot both see
// one slot free. On SQLite it does nothing: the store runs on one connection,
// so the transaction already excludes every other writer and reader.
//
// wait false tries the lock instead of waiting for it and reports whether it
// was taken. A transaction that already holds one quota lock must not wait
// for another, or two of them could each hold what the other waits for.
func lockTenantQuota(tx *gorm.DB, class int32, tenantID string, wait bool) (bool, error) {
	if !isPostgres(tx) {
		return true, nil
	}
	key := tablePrefix(tx) + tenantID
	if wait {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(?::integer, hashtext(?))", class, key).Error; err != nil {
			return false, fmt.Errorf("lock tenant quota: %w", err)
		}
		return true, nil
	}
	var taken bool
	if err := tx.Raw("SELECT pg_try_advisory_xact_lock(?::integer, hashtext(?))", class, key).Scan(&taken).Error; err != nil {
		return false, fmt.Errorf("lock tenant quota: %w", err)
	}
	return taken, nil
}

// runningSlots counts the tenant's executions holding a worker: running or
// cancelling, and started by a claim. A sub-workflow run inline in its
// parent's goroutine (parent_execution_id set, created already running by
// StartChild) holds no worker of its own and is not counted; a run whose
// worker died still holds its slot until it is reclaimed, which is why such a
// reclaim is never held back by the quota. The exception is one with a single
// attempt left, which may have to wait for the last attempt of a run of another
// tenant: it holds no slot, and takes one like a queued run.
//
// The tenant and the parent are compared as expressions on purpose: the bare
// columns would let a planner choose the tenant or the parent index, which
// walk the tenant's (or everybody's) whole execution history on every claim.
// As written the only index that applies is (status, started_at, id), which
// reads just the deployment's running rows: at most every process's pool.
func runningSlots(tx *gorm.DB, tenantID string, expired time.Time) (int64, error) {
	var running int64
	err := tx.Model(&executionModel{}).
		Where("status IN ? AND (tenant_id || '') = ? AND COALESCE(parent_execution_id, '') = ''",
			[]string{string(execution.StatusRunning), string(execution.StatusCancelling)}, tenantID).
		Where("NOT ("+oneAttemptLeft+" AND lease_expires_at IS NOT NULL AND lease_expires_at <= ?)", expired).
		Count(&running).Error
	if err != nil {
		return 0, fmt.Errorf("count the tenant's running executions: %w", err)
	}
	return running, nil
}

// quotaAdmission is one concurrency-quota decision for one queued run.
type quotaAdmission struct {
	// ok admits the run: the tenant has no quota, or a slot is free.
	ok bool
	// locked reports that the decision took the tenant's quota lock, which
	// the transaction now holds until it ends.
	locked bool
}

// admitUnderConcurrencyQuota decides whether a queued run of tenantID may
// start now, inside the claiming transaction. A tenant with no quota is
// admitted after one read of its settings and takes no lock. A tenant whose
// quota lock another claim holds is not admitted when wait is false: the run
// stays queued for a later claim, which is never wrong, only later.
func admitUnderConcurrencyQuota(tx *gorm.DB, tenantID string, wait bool, expired time.Time) (quotaAdmission, error) {
	limits, err := tenantLimitsIn(tx, tenantID)
	if err != nil {
		return quotaAdmission{}, err
	}
	limit := limits.ConcurrentExecutions()
	if limit == 0 {
		return quotaAdmission{ok: true}, nil
	}
	taken, err := lockTenantQuota(tx, quotaLockConcurrentExecutions, tenantID, wait)
	if err != nil || !taken {
		return quotaAdmission{}, err
	}
	running, err := runningSlots(tx, tenantID, expired)
	if err != nil {
		return quotaAdmission{locked: true}, err
	}
	return quotaAdmission{ok: running < int64(limit), locked: true}, nil
}

// activeWorkflowQuota reads the tenant's limits.maxActiveWorkflows, 0 for
// none, and when there is one takes the tenant's activation quota lock until
// tx ends. It is called first in the activating transaction, holding no row
// lock yet, so waiting for the quota lock cannot close a cycle with another
// activation that holds the row this one is about to lock.
func activeWorkflowQuota(tx *gorm.DB, tenantID string) (int, error) {
	limits, err := tenantLimitsIn(tx, tenantID)
	if err != nil {
		return 0, err
	}
	limit := limits.ActiveWorkflows()
	if limit == 0 {
		return 0, nil
	}
	if _, err := lockTenantQuota(tx, quotaLockActiveWorkflows, tenantID, true); err != nil {
		return 0, err
	}
	return limit, nil
}

// refuseOverActiveWorkflowQuota fails an activation that would take the
// tenant past limit, counting the tenant's workflows that are active now
// (deleted ones are not). The caller calls it only for a workflow that is not
// active yet: republishing an active one changes no count. Lowering the quota
// below the count deactivates nothing; it only refuses the next activation.
func refuseOverActiveWorkflowQuota(tx *gorm.DB, tenantID string, limit int) error {
	if limit == 0 {
		return nil
	}
	var active int64
	if err := ofProduction(tx.Model(&workflowModel{})).Where("tenant_id = ? AND active = ?", tenantID, true).Count(&active).Error; err != nil {
		return fmt.Errorf("count the tenant's active workflows: %w", err)
	}
	if active >= int64(limit) {
		return &ActiveWorkflowLimitError{Limit: limit, Active: active}
	}
	return nil
}
