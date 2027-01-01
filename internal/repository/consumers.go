package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
)

// A trigger that consumes is a row of poll_cursors without a next poll. The
// row is what one process of many leases to consume for it, and its ID is what
// the messages it stored are remembered under (see QueuedClaim.Route).

// ConsumerRow is one consuming trigger as its lease was taken or renewed.
type ConsumerRow struct {
	ID         string
	TenantID   string
	WorkflowID string
	NodeID     string
	NodeType   string
	// VersionID is the workflow's active version.
	VersionID string
	// Place counts a workspace's consuming triggers, oldest first and from 1.
	// It is what the limit per workspace is held against: whichever process
	// asks gets the same answer, so no two of them can go over it together.
	Place int
	// Renewed says the lease runs from now. A row somebody is publishing over
	// at this moment is passed over, and keeps the lease it had.
	Renewed bool `gorm:"-"`
}

// ConsumerStore leases consuming triggers. Every lease is written and read by
// one clock: PostgreSQL's own where several processes share the database, and
// the machine's with SQLite, which only one process uses.
type ConsumerStore interface {
	// ClaimConsumers leases up to limit triggers that nobody holds, that may
	// be consumed for and that have their place within perTenant. more says
	// others were left. It writes nothing when there are none.
	ClaimConsumers(ctx context.Context, owner string, lease time.Duration, may func(tenantID, nodeType string) bool, perTenant, limit int) (claimed []ConsumerRow, more bool, err error)
	// RenewConsumers renews every lease owner has and returns the rows. One
	// that is missing is owner's no longer: its workflow is inactive or gone,
	// the node consumes no more, or another process has it.
	RenewConsumers(ctx context.Context, owner string, lease time.Duration) ([]ConsumerRow, error)
	// ReleaseConsumers gives leases back, for any process to take at once.
	ReleaseConsumers(ctx context.Context, owner string, ids []string) error
	// WaitingConsumers counts, per workspace that has more than perTenant
	// consuming triggers, how many are over it.
	WaitingConsumers(ctx context.Context, perTenant int) (map[string]int, error)
	// ReportConsumer records how the subscription of a trigger is doing, for the
	// editor to show. It is for a change of that state, not for every retry. It
	// returns ErrLeaseLost, and records nothing, when owner has not the lease.
	ReportConsumer(ctx context.Context, owner, triggerID string, state ConsumerState) error
	// CredentialsChangedAt tells when each of the credentials last changed.
	// One that is missing was deleted.
	CredentialsChangedAt(ctx context.Context, ids []string) (map[string]time.Time, error)
}

// ConsumerState is how a consuming trigger is doing. The zero value is one that
// has just begun and has neither a subscription nor a problem.
type ConsumerState struct {
	// Connected says its subscription stands.
	Connected bool
	// Problem is what is wrong. A trigger can be connected and have one: the
	// rest of a topic is read while one part of it is offline.
	Problem triggerproblem.Code
}

var _ ConsumerStore = (*GORMPollCursorStore)(nil)

// ConsumerLease names the lease a consumed message's run is stored under: the
// trigger's row and the owner it was claimed for. The zero value names none.
type ConsumerLease struct {
	TriggerID, Owner string
}

var (
	// ErrLeaseLost reports that a consumed message was not stored because its
	// trigger is gone or belongs to another process by now.
	ErrLeaseLost = errors.New("the trigger is no longer this process's to consume for")
	// ErrAlreadyQueued reports that a consumed message or a polled item has a run already.
	ErrAlreadyQueued = errors.New("the message has a run already")
)

// lockWorkflow has the workflow's row locked as the foreign key of its new run
// is about to anyway. A publish locks that row before the trigger's, and so has
// this to: the other way round the two could wait for each other.
func (lease ConsumerLease) lockWorkflow(tx *gorm.DB) *gorm.DB {
	if lease == (ConsumerLease{}) {
		return tx
	}
	return tx.Clauses(clause.Locking{Strength: "KEY SHARE"})
}

// hold keeps the trigger's row, and whose it is, as they are until tx ends: a
// purge that deletes it, a publish, and a process that wants to take it over
// come before or after this message, never in between. The lease's own renewal
// is not held up. SQLite runs one transaction at a time and needs no lock.
func (lease ConsumerLease) hold(tx *gorm.DB, tenantID string) error {
	var held []string
	if err := tx.Model(&pollCursorModel{}).Clauses(clause.Locking{Strength: "KEY SHARE"}).
		Where("id = ? AND tenant_id = ? AND lease_owner = ? AND next_poll_at IS NULL", lease.TriggerID, tenantID, lease.Owner).
		Pluck("id", &held).Error; err != nil {
		return fmt.Errorf("check the consumer's lease: %w", err)
	}
	if len(held) == 0 {
		return ErrLeaseLost
	}
	return nil
}

// take holds the lease a consumed message comes under and claims the message
// for executionID, which tx is about to store.
func (claim QueuedClaim) take(tx *gorm.DB, tenantID, executionID string) error {
	if claim.Lease == (ConsumerLease{}) {
		return nil
	}
	if err := claim.Lease.hold(tx, tenantID); err != nil {
		return err
	}
	if claim.Route == "" || claim.DeliveryID == "" {
		return nil
	}
	window := claim.Window
	if window <= 0 {
		window = DefaultDeliveryWindow
	}
	now := time.Now().UTC()
	table := tx.NamingStrategy.TableName("webhook_deliveries")
	taken := tx.Exec("INSERT INTO "+table+" (tenant_id, route, delivery_id, execution_id, expires_at, created_at) VALUES (?, ?, ?, ?, ?, ?) "+
		"ON CONFLICT (route, delivery_id) DO UPDATE SET execution_id = excluded.execution_id, expires_at = excluded.expires_at, created_at = excluded.created_at "+
		"WHERE "+table+".tenant_id = excluded.tenant_id AND "+table+".expires_at < ?",
		tenantID, claim.Route, claim.DeliveryID, executionID, now.Add(window), now, now)
	if taken.Error != nil {
		return fmt.Errorf("claim the message: %w", taken.Error)
	}
	if taken.RowsAffected == 0 && claim.Repeat {
		return ErrAlreadyQueued
	}
	return nil
}

// consumerRows selects the consuming triggers of active workflows, each with
// its place in its workspace.
func consumerRows(tx *gorm.DB) *gorm.DB {
	cursors, workflows := tx.NamingStrategy.TableName("poll_cursors"), tx.NamingStrategy.TableName("workflows")
	return tx.Session(&gorm.Session{NewDB: true}).Table(cursors+" AS consumer").
		Select("consumer.id, consumer.tenant_id, consumer.workflow_id, consumer.node_id, consumer.node_type, "+
			"active.active_version_id AS version_id, "+
			"ROW_NUMBER() OVER (PARTITION BY consumer.tenant_id ORDER BY consumer.created_at, consumer.id) AS place").
		Joins("JOIN "+workflows+" AS active ON active.tenant_id = consumer.tenant_id AND active.id = consumer.workflow_id").
		Where("consumer.next_poll_at IS NULL AND active.active = ? AND active.deleted_at IS NULL AND active.active_version_id IS NOT NULL", true)
}

// leaseTime is the time leases are written and judged by.
func leaseTime(tx *gorm.DB) (time.Time, error) {
	if tx.Name() != "postgres" {
		return time.Now().UTC(), nil
	}
	var now time.Time
	if err := tx.Raw("SELECT clock_timestamp()").Scan(&now).Error; err != nil {
		return time.Time{}, fmt.Errorf("read the database's clock: %w", err)
	}
	return now.UTC(), nil
}

// candidateConsumers bounds how many free triggers one claim chooses from.
const candidateConsumers = 5000

// ClaimConsumers implements ConsumerStore.
//
// Which triggers may be consumed for is asked between reading and leasing: the
// answer can need the database itself, and with SQLite an open transaction has
// the only connection that writes.
func (store *GORMPollCursorStore) ClaimConsumers(ctx context.Context, owner string, lease time.Duration, may func(tenantID, nodeType string) bool, perTenant, limit int) ([]ConsumerRow, bool, error) {
	if strings.TrimSpace(owner) == "" || lease <= 0 {
		return nil, false, errors.New("consumer leases need an owner and a length")
	}
	db := store.db.WithContext(ctx)
	free := func(tx *gorm.DB) (*gorm.DB, time.Time, error) {
		now, err := leaseTime(tx)
		if err != nil {
			return nil, now, err
		}
		within := tx.Session(&gorm.Session{NewDB: true}).Table("(?) AS placed", consumerRows(tx)).
			Select("id").Where("place <= ?", perTenant)
		return tx.Model(&pollCursorModel{}).
			Where("next_poll_at IS NULL AND (lease_until IS NULL OR lease_until < ?)", now).
			Where("id IN (?)", within).
			Order("created_at ASC, id ASC"), now, nil
	}
	query, _, err := free(db)
	if err != nil {
		return nil, false, err
	}
	var candidates []pollCursorModel
	if err := query.Select("id", "tenant_id", "node_type").Find(&candidates).Error; err != nil {
		return nil, false, fmt.Errorf("find free consumers: %w", err)
	}
	var allowed []string
	for _, candidate := range candidates {
		if len(allowed) < candidateConsumers && may(candidate.TenantID, candidate.NodeType) {
			allowed = append(allowed, candidate.ID)
		}
	}
	if len(allowed) == 0 || limit <= 0 {
		return nil, len(allowed) > 0, nil
	}

	var claimed []ConsumerRow
	err = db.Transaction(func(tx *gorm.DB) error {
		query, now, err := free(tx)
		if err != nil {
			return err
		}
		var ids []string
		if err := query.Clauses(clause.Locking{Strength: "UPDATE", Options: clause.LockingOptionsSkipLocked}).
			Where("id IN ?", allowed).Limit(limit).Pluck("id", &ids).Error; err != nil {
			return fmt.Errorf("lock free consumers: %w", err)
		}
		if len(ids) == 0 {
			return nil
		}
		if err := leaseConsumers(tx, ids, owner, now, lease); err != nil {
			return err
		}
		// What the row says is about the subscription of whoever had it before.
		if err := tx.Model(&pollCursorModel{}).Where("id IN ? AND (problem <> '' OR connected_at IS NOT NULL)", ids).
			UpdateColumns(stateColumns(ConsumerState{}, now)).Error; err != nil {
			return fmt.Errorf("clear the state of claimed consumers: %w", err)
		}
		if err := tx.Table("(?) AS placed", consumerRows(tx)).Where("id IN ?", ids).
			Order("place ASC, id ASC").Scan(&claimed).Error; err != nil {
			return fmt.Errorf("read claimed consumers: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	for index := range claimed {
		claimed[index].Renewed = true
	}
	return claimed, len(allowed) > len(claimed), nil
}

func leaseConsumers(tx *gorm.DB, ids []string, owner string, now time.Time, lease time.Duration) error {
	if err := tx.Model(&pollCursorModel{}).Where("id IN ?", ids).
		Updates(map[string]any{"lease_owner": owner, "lease_until": now.Add(lease), "updated_at": now}).Error; err != nil {
		return fmt.Errorf("lease consumers: %w", err)
	}
	return nil
}

// RenewConsumers implements ConsumerStore. Rows another transaction has locked
// are passed over rather than waited for: a publish locks its workflow's rows
// in an order of its own, and waiting for one while holding others could end
// it as a deadlock.
func (store *GORMPollCursorStore) RenewConsumers(ctx context.Context, owner string, lease time.Duration) ([]ConsumerRow, error) {
	if strings.TrimSpace(owner) == "" || lease <= 0 {
		return nil, errors.New("consumer leases need an owner and a length")
	}
	var rows []ConsumerRow
	err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var ids []string
		// The weaker lock, which a message being stored does not stand in the
		// way of (see ConsumerLease.hold): a busy trigger has one most of the
		// time, and would be passed over until its lease ran out.
		if err := tx.Model(&pollCursorModel{}).
			Clauses(clause.Locking{Strength: "NO KEY UPDATE", Options: clause.LockingOptionsSkipLocked}).
			Where("next_poll_at IS NULL AND lease_owner = ?", owner).
			Pluck("id", &ids).Error; err != nil {
			return fmt.Errorf("find own consumers: %w", err)
		}
		renewed := make(map[string]struct{}, len(ids))
		if len(ids) > 0 {
			now, err := leaseTime(tx)
			if err != nil {
				return err
			}
			if err := leaseConsumers(tx, ids, owner, now, lease); err != nil {
				return err
			}
			for _, id := range ids {
				renewed[id] = struct{}{}
			}
		}
		owned := tx.Session(&gorm.Session{NewDB: true}).Model(&pollCursorModel{}).Select("id").
			Where("next_poll_at IS NULL AND lease_owner = ?", owner)
		if err := tx.Table("(?) AS placed", consumerRows(tx)).Where("id IN (?)", owned).
			Order("tenant_id ASC, place ASC").Scan(&rows).Error; err != nil {
			return fmt.Errorf("read own consumers: %w", err)
		}
		for index := range rows {
			_, rows[index].Renewed = renewed[rows[index].ID]
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// ReleaseConsumers implements ConsumerStore.
func (store *GORMPollCursorStore) ReleaseConsumers(ctx context.Context, owner string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	now := time.Now().UTC()
	updates := stateColumns(ConsumerState{}, now)
	updates["lease_owner"], updates["lease_until"], updates["updated_at"] = "", nil, now
	if err := store.db.WithContext(ctx).Model(&pollCursorModel{}).
		Where("next_poll_at IS NULL AND lease_owner = ? AND id IN ?", owner, ids).
		Updates(updates).Error; err != nil {
		return fmt.Errorf("release consumers: %w", err)
	}
	return nil
}

// ReportConsumer implements ConsumerStore. It touches none of the columns the
// lease is made of, so it neither waits for a message being stored nor holds
// one up (see ConsumerLease.hold).
func (store *GORMPollCursorStore) ReportConsumer(ctx context.Context, owner, triggerID string, state ConsumerState) error {
	db := store.db.WithContext(ctx)
	now, err := leaseTime(db)
	if err != nil {
		return err
	}
	result := db.Model(&pollCursorModel{}).
		Where("id = ? AND next_poll_at IS NULL AND lease_owner = ?", triggerID, owner).
		UpdateColumns(stateColumns(state, now))
	if result.Error != nil {
		return fmt.Errorf("report a consumer's state: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return ErrLeaseLost
	}
	return nil
}

// WaitingConsumers implements ConsumerStore.
func (store *GORMPollCursorStore) WaitingConsumers(ctx context.Context, perTenant int) (map[string]int, error) {
	var crowded []struct {
		TenantID string
		Waiting  int
	}
	tx := store.db.WithContext(ctx)
	if err := tx.Table("(?) AS placed", consumerRows(tx)).Select("tenant_id, COUNT(*) AS waiting").
		Where("place > ?", perTenant).Group("tenant_id").Scan(&crowded).Error; err != nil {
		return nil, fmt.Errorf("count waiting consumers: %w", err)
	}
	waiting := make(map[string]int, len(crowded))
	for _, tenant := range crowded {
		waiting[tenant.TenantID] = tenant.Waiting
	}
	return waiting, nil
}

// CredentialsChangedAt implements ConsumerStore.
func (store *GORMPollCursorStore) CredentialsChangedAt(ctx context.Context, ids []string) (map[string]time.Time, error) {
	changed := make(map[string]time.Time, len(ids))
	if len(ids) == 0 {
		return changed, nil
	}
	var models []credentialModel
	if err := store.db.WithContext(ctx).Select("id", "updated_at").Where("id IN ?", ids).Find(&models).Error; err != nil {
		return nil, fmt.Errorf("read when credentials changed: %w", err)
	}
	for _, model := range models {
		changed[model.ID] = model.UpdatedAt.UTC()
	}
	return changed, nil
}
