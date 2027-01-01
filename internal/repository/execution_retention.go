package repository

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/execution"
)

// ExecutionRetention bounds how much execution history an installation keeps.
//
// It is one global policy rather than one per tenant because tenancy on the
// main API does not exist yet — every request resolves to the default tenant —
// so a per-tenant policy would have no authority to attach itself to. When
// tenants gain a real identity this becomes a per-tenant lookup, and the
// pruner's shape does not have to change for it.
type ExecutionRetention struct {
	// MaxAge deletes an execution that has been finished for longer than this.
	// Zero keeps every execution and is the default, so an upgrade never
	// silently deletes a customer's run history.
	MaxAge time.Duration
	// BatchSize is the most one delete transaction removes. Zero takes
	// DefaultExecutionPruneBatch.
	BatchSize int
}

// prunes reports whether this policy would delete anything.
func (policy ExecutionRetention) prunes() bool { return policy.MaxAge > 0 }

// DefaultExecutionPruneBatch is the most executions one prune transaction
// removes: enough that clearing a backlog of millions does not cost a round
// trip per row. Where rows are slow to delete a sweep takes fewer (sweepPace).
const DefaultExecutionPruneBatch = 200

// activeExecutionStatuses are the statuses a prune must never touch. An
// execution in one of them is queued, on a worker, or being cancelled, and
// deleting it would take work out of the queue that nobody asked to cancel.
var activeExecutionStatuses = []string{
	string(execution.StatusQueued),
	string(execution.StatusRunning),
	string(execution.StatusCancelling),
}

// PruneExpired deletes executions that finished before the policy's age bound,
// with their node runs and their stored binary payloads, and reports how many
// went.
//
// discard removes one execution's stored payloads — engine.Service's
// DiscardBinaries in the server, nil where there is no binary storage. It is a
// callback rather than a dependency because the engine imports this package,
// and it is called before the rows go rather than after: the execution row is
// the only record of what that execution wrote to disk, so a failure between
// the two must leave a row the next sweep retries, not a directory nothing
// points at any more.
//
// Selection is by finished_at and never by started_at. A queued or running
// execution has no finished_at at all, and an execution that started three
// weeks ago and is still going is exactly the row a prune must leave alone.
func (store *GORMExecutionStore) PruneExpired(
	ctx context.Context,
	policy ExecutionRetention,
	discard func(tenantID, executionID string) error,
) (int, error) {
	if !policy.prunes() {
		return 0, nil
	}
	// Fixed once for the whole sweep rather than recomputed per batch, so a
	// long sweep cannot chase a moving cutoff and never terminate.
	expired := expiredBefore(time.Now().UTC().Add(-policy.MaxAge))
	swept, err := store.sweepExecutions(ctx, store.executionPace(policy.BatchSize), expired, expiredOrder, discard, nil)
	return swept.Executions, err
}

const expiredOrder = "finished_at ASC, id ASC"

// PruneBeyond keeps the newest keep runs of each tenant and deletes the finished
// ones before them, with everything they own, and reports how many went.
//
// It counts for each tenant alone, so that a flood of calls to one cannot push
// the history of another out. A run that is queued, at work or waiting counts
// but always stays, and so does one that ended just now. Runs that began in the same instant as the last one kept
// stay too: that way the count reads only the index (tenant_id, started_at).
func (store *GORMExecutionStore) PruneBeyond(
	ctx context.Context,
	keep int,
	discard func(tenantID, executionID string) error,
) (int, error) {
	if keep <= 0 {
		return 0, nil
	}
	total, tenant, ended := 0, "", time.Now().UTC().Add(-answeredWithin)
	for {
		// One tenant after the other, each a step into the index, rather than a
		// DISTINCT over every run there is.
		var next []string
		if err := store.db.WithContext(ctx).Model(&executionModel{}).Where("tenant_id > ?", tenant).
			Order("tenant_id").Limit(1).Pluck("tenant_id", &next).Error; err != nil {
			return total, fmt.Errorf("read the next tenant with runs: %w", err)
		}
		if len(next) == 0 {
			return total, nil
		}
		tenant = next[0]
		oldest, err := store.oldestToKeep(ctx, tenant, keep)
		if err != nil {
			return total, err
		}
		if oldest == nil {
			continue
		}
		swept, err := store.sweepExecutions(ctx, store.executionPace(0), olderThan(tenant, *oldest, ended), "started_at ASC, id ASC", discard, nil)
		total += swept.Executions
		if err != nil {
			return total, err
		}
	}
}

// answeredForRoom is answeredWithin for PruneForRoom. A flood that fills a disk
// leaves no time for a minute.
const answeredForRoom = 15 * time.Second

// PruneForRoom deletes the oldest finished runs until enough says that there is
// room, and reports how many went. Each tenant keeps its newest keep runs, which is
// one at least.
//
// It takes them from the tenant with the most runs first, which is where a flood
// of calls leaves them, and goes on to the next only when that one has no more to
// give. A run that is queued, at work or waiting stays.
func (store *GORMExecutionStore) PruneForRoom(
	ctx context.Context,
	keep int,
	enough func(ctx context.Context) (bool, error),
	discard func(tenantID, executionID string) error,
) (int, error) {
	if done, err := enough(ctx); done || err != nil {
		return 0, err
	}
	var tenants []string
	if err := store.db.WithContext(ctx).Model(&executionModel{}).Group("tenant_id").
		Having("COUNT(*) > ?", keep).Order("COUNT(*) DESC, tenant_id").Pluck("tenant_id", &tenants).Error; err != nil {
		return 0, fmt.Errorf("find the tenants with the most runs: %w", err)
	}
	total, ended := 0, time.Now().UTC().Add(-answeredForRoom)
	for _, tenant := range tenants {
		if done, err := enough(ctx); done || err != nil {
			return total, err
		}
		oldest, err := store.oldestToKeep(ctx, tenant, keep)
		if err != nil {
			return total, err
		}
		if oldest == nil {
			continue
		}
		swept, err := store.sweepExecutions(ctx, store.executionPace(0), olderThan(tenant, *oldest, ended), "started_at ASC, id ASC", discard, enough)
		total += swept.Executions
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

// PrunableBytes is how much data PruneForRoom could delete in the end.
func (store *GORMExecutionStore) PrunableBytes(ctx context.Context) (int64, error) {
	db := store.db.WithContext(ctx)
	over := db.Model(&executionModel{}).Select("id").
		Where("finished_at < ? AND status NOT IN ?", time.Now().UTC().Add(-answeredForRoom), activeExecutionStatuses)
	total := int64(0)
	for _, rows := range executionData {
		var bytes int64
		if err := db.Model(rows.model).Where(rows.key+" IN (?)", over).
			Select("COALESCE(SUM(" + rows.size + " + " + rows.rest + "), 0)").Scan(&bytes).Error; err != nil {
			return 0, fmt.Errorf("measure the finished runs: %w", err)
		}
		total += bytes
	}
	return total, nil
}

// oldestToKeep is when the last of a tenant's newest keep runs began, or nil when it
// has fewer.
func (store *GORMExecutionStore) oldestToKeep(ctx context.Context, tenant string, keep int) (*time.Time, error) {
	var oldest []time.Time
	if err := store.db.WithContext(ctx).Model(&executionModel{}).Where("tenant_id = ?", tenant).
		Order("started_at DESC").Offset(keep-1).Limit(1).Pluck("started_at", &oldest).Error; err != nil {
		return nil, fmt.Errorf("find the oldest run to keep: %w", err)
	}
	if len(oldest) == 0 {
		return nil, nil
	}
	return &oldest[0], nil
}

// answeredWithin is how long a run stays at least once it is over. Whoever waits for
// its answer reads it from there, and so does the run of an error workflow.
const answeredWithin = time.Minute

// olderThan narrows a query to the runs of a tenant that began before oldest and are
// over since ended.
func olderThan(tenantID string, oldest, ended time.Time) func(*gorm.DB) *gorm.DB {
	return func(query *gorm.DB) *gorm.DB {
		return query.Where("tenant_id = ? AND started_at < ? AND finished_at < ? AND status NOT IN ?",
			tenantID, oldest, ended, activeExecutionStatuses)
	}
}

// expiredBefore narrows a query to the runs that finished before cutoff.
func expiredBefore(cutoff time.Time) func(*gorm.DB) *gorm.DB {
	return func(query *gorm.DB) *gorm.DB {
		return query.Where("finished_at IS NOT NULL AND finished_at < ? AND status NOT IN ?", cutoff, activeExecutionStatuses)
	}
}

// sweepExecutions deletes the executions that due selects, in that order, with
// everything they own, a batch at a time. enough, when set, is asked before each
// batch and ends the sweep with a yes.
//
// The rows go through deleteExecutionRows, the removal a caller's own delete
// uses, under due as its guard: the predicates are repeated rather than
// trusting the ids the read returned. Another KilasFlow process may be sweeping
// the same database and a row may already be gone; more to the point,
// re-stating them is what makes the delete, read on its own, unable to remove a
// run that is queued, on a worker, or being cancelled.
func (store *GORMExecutionStore) sweepExecutions(
	ctx context.Context,
	pace *sweepPace,
	due func(*gorm.DB) *gorm.DB,
	order string,
	discard func(tenantID, executionID string) error,
	enough func(ctx context.Context) (bool, error),
) (TenantPurgeResult, error) {
	var total TenantPurgeResult
	var others othersSweep[string]
	for {
		// Between batches rather than inside one: a shutdown stops the sweep at
		// a transaction boundary instead of aborting one half-done.
		if err := ctx.Err(); err != nil {
			return total, err
		}
		if enough != nil {
			if done, err := enough(ctx); done || err != nil {
				return total, err
			}
		}

		wanted := pace.batch
		var candidates []sweptExecution
		// Outside a transaction on purpose: the read is the long part of a sweep
		// over a large history, and holding it open would keep a write
		// transaction, on SQLite the whole database, locked for its duration.
		if err := sweptExecutions(store.db.WithContext(ctx), due, order, wanted).Find(&candidates).Error; err != nil {
			return total, fmt.Errorf("read the executions to delete: %w", err)
		}
		if len(candidates) == 0 {
			return total, nil
		}
		ids := make([]string, 0, len(candidates))
		for _, candidate := range candidates {
			ids = append(ids, candidate.ID)
		}
		began := time.Now()
		taken, err := readAhead(store.db.WithContext(ctx), executionData, ids)
		if err != nil {
			return total, fmt.Errorf("read the executions to delete: %w", err)
		}
		reading := time.Since(began)

		if discard != nil {
			for _, candidate := range candidates[:taken] {
				if err := discard(candidate.TenantID, candidate.ID); err != nil {
					return total, fmt.Errorf("discard the payloads of execution %s: %w", candidate.ID, err)
				}
			}
		}

		removed, held, err := store.deleteExecutionRows(ctx, ids[:taken], due)
		if err != nil {
			return total, err
		}
		total.add(removed)
		if others.stuck(removed.Executions == 0, ids[0]) || taken == len(candidates) && len(candidates) < wanted {
			return total, nil
		}
		if err := rest(ctx, pace.after(taken, held, reading)); err != nil {
			return total, err
		}
	}
}

// executionPace is that of a sweep that takes up to batch executions at a time.
func (store *GORMExecutionStore) executionPace(batch int) *sweepPace {
	if batch <= 0 {
		batch = DefaultExecutionPruneBatch
	}
	return newDataPace(store.db, batch)
}

// sweptExecution is one candidate for deletion, carrying the tenant that owns
// its payloads.
type sweptExecution struct {
	ID       string
	TenantID string
}

// sweptExecutions reads one batch of candidates.
func sweptExecutions(tx *gorm.DB, due func(*gorm.DB) *gorm.DB, order string, limit int) *gorm.DB {
	return due(tx.Model(&executionModel{}).Select("id", "tenant_id")).Order(order).Limit(limit)
}
