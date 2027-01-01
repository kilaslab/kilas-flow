package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// PollCursor is one leased poll trigger row.
type PollCursor struct {
	ID         string
	TenantID   string
	WorkflowID string
	NodeID     string
	NodeType   string
	Interval   time.Duration
	Cursor     string
	NextPollAt *time.Time
	LeaseUntil *time.Time
	LeaseOwner string
	// LastPollAt is when the last poll that succeeded ended.
	LastPollAt *time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// PollTrigger is one poll node as activation stores it.
type PollTrigger struct {
	NodeID   string
	NodeType string
	// Consumes says the trigger holds a subscription open instead of polling:
	// its row is claimed by ConsumerStore and has no next poll. Interval and
	// Reschedule are not read then.
	Consumes bool
	// Interval is how soon the poller looks again when it cannot read the
	// node's own poll times.
	Interval time.Duration
	// Reschedule answers when a trigger that has polled before polls next,
	// given when it was planned to. Nil keeps the plan.
	Reschedule func(planned, now time.Time) time.Time
}

// PollExtractor reads poll triggers from a document.
type PollExtractor func(workflow.Document) []PollTrigger

// DuePoll is one claimed poll tick.
type DuePoll struct {
	Cursor            PollCursor
	WorkflowVersionID string
}

// PollCursorStore is the persistence seam the poller uses.
type PollCursorStore interface {
	ClaimDue(ctx context.Context, now time.Time, workerID string, lease time.Duration, without ...string) ([]DuePoll, error)
	Extend(ctx context.Context, due DuePoll, until time.Time, workerID string) (held bool, err error)
	Release(ctx context.Context, due DuePoll, workerID string) error
	Complete(ctx context.Context, due DuePoll, cursor string, next time.Time, workerID string) error
	Postpone(ctx context.Context, due DuePoll, next time.Time, workerID string, problem triggerproblem.Code) error
	Defer(ctx context.Context, due DuePoll, next time.Time, workerID string) error
}

type pollCursorModel struct {
	ID         string `gorm:"primaryKey;size:64"`
	TenantID   string `gorm:"not null;size:64;uniqueIndex:uidx_poll_cursors_node,priority:1"`
	WorkflowID string `gorm:"not null;size:64;uniqueIndex:uidx_poll_cursors_node,priority:2"`
	NodeID     string `gorm:"not null;size:64;uniqueIndex:uidx_poll_cursors_node,priority:3"`
	NodeType   string `gorm:"not null;size:128"`
	IntervalNs int64  `gorm:"not null"`
	Cursor     string `gorm:"not null"`
	NextPollAt *time.Time
	LeaseUntil *time.Time
	LeaseOwner string `gorm:"not null;size:128;default:''"`
	LastPollAt *time.Time
	// Problem, ProblemSince and ConnectedAt are how the trigger is doing; see
	// TriggerStatus.
	Problem      string `gorm:"not null;size:32;default:''"`
	ProblemSince *time.Time
	ConnectedAt  *time.Time
	// RetrySoon says a credential was changed while this poll ran with the old
	// one. A claim clears it.
	RetrySoon bool      `gorm:"not null;default:false"`
	CreatedAt time.Time `gorm:"not null"`
	UpdatedAt time.Time `gorm:"not null"`
}

func (pollCursorModel) TableName(namer schema.Namer) string {
	return namer.TableName("poll_cursors")
}

// GORMPollCursorStore persists leased poll cursors.
type GORMPollCursorStore struct {
	db *gorm.DB
}

// NewPollCursorStore constructs the poll persistence boundary.
func NewPollCursorStore(db *gorm.DB) *GORMPollCursorStore {
	return &GORMPollCursorStore{db: db}
}

var _ PollCursorStore = (*GORMPollCursorStore)(nil)

// ClaimDue locks one due row whose lease has expired (or was never taken) and
// stamps a new lease. LIMIT 1 + SKIP LOCKED fans replicas onto different
// rows; the UPDATE re-applies the predicate so a lost race is RowsAffected 0
// rather than a double claim. next_poll_at is not advanced here: Complete
// does that after the tick so a crash mid-poll retries the same cursor.
//
// workerID names this one claim, not the process: a process whose claim ran out
// may hold the row again, and the first claim must not write to it then. The
// rows of the workspaces in without are passed over.
func (store *GORMPollCursorStore) ClaimDue(ctx context.Context, now time.Time, workerID string, lease time.Duration, without ...string) ([]DuePoll, error) {
	now = now.UTC()
	if lease <= 0 {
		lease = 3 * time.Minute
	}
	until := now.Add(lease)
	claimed := make([]DuePoll, 0, 1)
	err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		dueWhere := "next_poll_at IS NOT NULL AND next_poll_at <= ? AND (lease_until IS NULL OR lease_until < ?)"
		for range claimScanLimit {
			var model pollCursorModel
			find := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: clause.LockingOptionsSkipLocked}).
				Where(dueWhere, now, now)
			if len(without) > 0 {
				find = find.Where("tenant_id NOT IN ?", without)
			}
			err := find.
				Order("next_poll_at ASC, id ASC").
				First(&model).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			if err != nil {
				return fmt.Errorf("find due polls: %w", err)
			}
			var parent workflowModel
			if err := tx.Where("tenant_id = ? AND id = ? AND active = ?", model.TenantID, model.WorkflowID, true).First(&parent).Error; err != nil {
				if err := tx.Where("id = ?", model.ID).Delete(&pollCursorModel{}).Error; err != nil {
					return fmt.Errorf("drop orphaned poll: %w", err)
				}
				continue
			}
			result := tx.Model(&pollCursorModel{}).
				Where("id = ? AND "+dueWhere, model.ID, now, now).
				Updates(map[string]any{"lease_until": until, "lease_owner": workerID, "retry_soon": false, "updated_at": now})
			if result.Error != nil {
				return fmt.Errorf("lease poll: %w", result.Error)
			}
			if result.RowsAffected == 0 {
				continue
			}
			model.LeaseUntil = &until
			model.LeaseOwner = workerID
			versionID := ""
			if parent.ActiveVersionID != nil {
				versionID = *parent.ActiveVersionID
			}
			claimed = append(claimed, DuePoll{Cursor: pollFromModel(model), WorkflowVersionID: versionID})
			return nil
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return claimed, nil
}

// Extend keeps a claimed poll until the given moment. It answers false when the
// claim is no longer held: the workflow was deactivated, or another worker has the
// row. What the poll read is not this worker's to use then.
func (store *GORMPollCursorStore) Extend(ctx context.Context, due DuePoll, until time.Time, workerID string) (held bool, err error) {
	result := store.db.WithContext(ctx).Model(&pollCursorModel{}).
		Where("id = ? AND lease_owner = ?", due.Cursor.ID, workerID).
		UpdateColumn("lease_until", until.UTC())
	if result.Error != nil {
		return false, fmt.Errorf("extend the claim of a poll: %w", result.Error)
	}
	return result.RowsAffected > 0, nil
}

// Release gives back a claimed poll that was not finished. It stays due, with the
// cursor and the problem it had.
func (store *GORMPollCursorStore) Release(ctx context.Context, due DuePoll, workerID string) error {
	err := store.db.WithContext(ctx).Model(&pollCursorModel{}).
		Where("id = ? AND lease_owner = ?", due.Cursor.ID, workerID).
		Updates(map[string]any{"lease_until": nil, "lease_owner": "", "updated_at": time.Now().UTC()}).Error
	if err != nil {
		return fmt.Errorf("give back a poll: %w", err)
	}
	return nil
}

// CredentialRepairs is told when a person changed a credential.
type CredentialRepairs interface {
	RetryRepaired(ctx context.Context, tenant TenantScope) error
}

var _ CredentialRepairs = (*GORMPollCursorStore)(nil)

// RetryRepaired makes the failing polls of a workspace due. A refused login is
// put right in the credential, and the next try may be hours away by then. Which
// credential a poll uses is not stored, so a change of any is worth one try, but
// not to a service that asks to be called less often. A poll that is running has
// read the old credential, so it is marked to go again if it fails.
//
// Only a change by a person counts. A token renewed on its own says nothing of
// another login, and counting it would ask an account that refuses every few
// minutes, until it locks.
//
// Rows are written one at a time, each in a transaction of its own: holding one
// while waiting for the next could deadlock with a publish, which locks its
// workflow's rows in an order of its own.
func (store *GORMPollCursorStore) RetryRepaired(ctx context.Context, tenant TenantScope) error {
	if err := tenant.validate(); err != nil {
		return err
	}
	const running = "next_poll_at IS NOT NULL AND lease_until >= ?"
	const failing = "problem NOT IN ? AND next_poll_at > ? AND (lease_until IS NULL OR lease_until < ?)"
	db, now := store.db.WithContext(ctx), time.Now().UTC()
	leftAlone := []string{"", string(triggerproblem.RateLimited)}
	var ids []string
	if err := db.Model(&pollCursorModel{}).Where("tenant_id = ?", tenant.ID).
		Where("("+running+") OR ("+failing+")", now, leftAlone, now, now).Pluck("id", &ids).Error; err != nil {
		return fmt.Errorf("find polls to retry: %w", err)
	}
	for _, id := range ids {
		// In this order: a poll that ends in between is found failing.
		marked := db.Model(&pollCursorModel{}).Where("id = ? AND "+running, id, now).UpdateColumn("retry_soon", true)
		if marked.Error != nil {
			return fmt.Errorf("mark a running poll: %w", marked.Error)
		}
		if marked.RowsAffected > 0 {
			continue
		}
		if err := db.Model(&pollCursorModel{}).Where("id = ? AND "+failing, id, leftAlone, now, now).
			UpdateColumn("next_poll_at", now).Error; err != nil {
			return fmt.Errorf("retry a failing poll: %w", err)
		}
	}
	return nil
}

// Complete writes the new cursor, clears the lease, and schedules the next tick.
// The UPDATE is gated on lease_owner so an expired worker cannot rewind a
// watermark after another replica has claimed the row.
//
// next comes from the poll times of the version that was claimed. If another
// one was published while the poll ran, that time is not its, and the poll is
// due at once instead: the next one reads the new poll times. The version is
// read after the UPDATE because that is what waits for a publish in progress,
// which holds the poll's row until it commits; one that has not got to the row
// yet finds it as written here.
func (store *GORMPollCursorStore) Complete(ctx context.Context, due DuePoll, cursor string, next time.Time, workerID string) error {
	return store.finish(ctx, due, next, workerID, map[string]any{
		"cursor": cursor, "last_poll_at": time.Now().UTC(), "problem": "", "problem_since": nil,
	})
}

// Postpone is Complete for a poll that failed. It leaves the cursor and
// last_poll_at alone: a trigger whose cursor holds no moment goes on from the
// last poll, and would skip what arrived before a failed one. problem is what the
// editor shows of the failure until a poll succeeds.
func (store *GORMPollCursorStore) Postpone(ctx context.Context, due DuePoll, next time.Time, workerID string, problem triggerproblem.Code) error {
	return store.finish(ctx, due, next, workerID, problemColumns(problem, time.Now().UTC()))
}

// Defer puts off a poll that was not made. The trigger keeps its cursor, and the
// problem it had.
func (store *GORMPollCursorStore) Defer(ctx context.Context, due DuePoll, next time.Time, workerID string) error {
	return store.finish(ctx, due, next, workerID, map[string]any{})
}

func (store *GORMPollCursorStore) finish(ctx context.Context, due DuePoll, next time.Time, workerID string, updates map[string]any) error {
	if strings.TrimSpace(workerID) == "" {
		return fmt.Errorf("poll complete requires the claiming worker")
	}
	now := time.Now().UTC()
	updates["next_poll_at"], updates["updated_at"] = next.UTC(), now
	updates["lease_until"], updates["lease_owner"] = nil, ""
	return store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&pollCursorModel{}).
			Where("id = ? AND lease_owner = ?", due.Cursor.ID, workerID).
			Updates(updates)
		if result.Error != nil {
			return fmt.Errorf("complete poll: %w", result.Error)
		}
		if result.RowsAffected == 0 {
			return fmt.Errorf("%w: poll cursor", ErrNotFound)
		}
		if problem, failed := updates["problem"].(string); failed && problem != "" && problem != string(triggerproblem.RateLimited) {
			if err := tx.Model(&pollCursorModel{}).Where("id = ? AND retry_soon = ?", due.Cursor.ID, true).
				Update("next_poll_at", now).Error; err != nil {
				return fmt.Errorf("retry a repaired poll: %w", err)
			}
		}
		var published int64
		if err := tx.Model(&workflowModel{}).
			Where("tenant_id = ? AND id = ? AND active_version_id <> ?", due.Cursor.TenantID, due.Cursor.WorkflowID, due.WorkflowVersionID).
			Count(&published).Error; err != nil {
			return fmt.Errorf("read the version a poll belongs to: %w", err)
		}
		if published == 0 {
			return nil
		}
		if err := tx.Model(&pollCursorModel{}).Where("id = ?", due.Cursor.ID).
			Update("next_poll_at", now).Error; err != nil {
			return fmt.Errorf("replan poll: %w", err)
		}
		return nil
	})
}

func pollFromModel(model pollCursorModel) PollCursor {
	return PollCursor{
		ID: model.ID, TenantID: model.TenantID, WorkflowID: model.WorkflowID, NodeID: model.NodeID,
		NodeType: model.NodeType, Interval: time.Duration(model.IntervalNs), Cursor: model.Cursor,
		NextPollAt: model.NextPollAt, LeaseUntil: model.LeaseUntil, LeaseOwner: model.LeaseOwner,
		LastPollAt: model.LastPollAt, CreatedAt: model.CreatedAt, UpdatedAt: model.UpdatedAt,
	}
}

func syncPolls(tx *gorm.DB, tenantID, workflowID string, triggers []PollTrigger) error {
	now := time.Now().UTC()
	wanted := make(map[string]PollTrigger, len(triggers))
	for _, trigger := range triggers {
		wanted[trigger.NodeID] = trigger
	}
	// Locked, so that a poll finishing right now is either read here with the
	// cursor and time it wrote, or waits and finds the new version.
	var existing []pollCursorModel
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND workflow_id = ?", tenantID, workflowID).Find(&existing).Error; err != nil {
		return fmt.Errorf("list poll cursors: %w", err)
	}
	kept := make(map[string]struct{}, len(existing))
	for _, row := range existing {
		trigger, keep := wanted[row.NodeID]
		if !keep {
			if err := tx.Where("id = ?", row.ID).Delete(&pollCursorModel{}).Error; err != nil {
				return fmt.Errorf("drop removed poll: %w", err)
			}
			continue
		}
		kept[row.NodeID] = struct{}{}
		interval := trigger.Interval
		if interval <= 0 {
			interval = time.Minute
		}
		updates := map[string]any{
			"node_type":   trigger.NodeType,
			"interval_ns": int64(interval),
			"updated_at":  now,
		}
		if consumed := row.NextPollAt == nil; consumed != trigger.Consumes {
			// The node was replaced by one of the other kind under the same ID.
			// What the row knew belongs to the old one, and so does a lease on
			// it: clearing its owner is what ends that one's work, and what
			// stops a poll still running from planning a next one.
			updates["cursor"], updates["last_poll_at"] = "", nil
			updates["lease_owner"], updates["lease_until"] = "", nil
			updates["next_poll_at"] = firstPoll(trigger, now)
			updates["problem"], updates["problem_since"], updates["connected_at"] = "", nil, nil
		}
		// The published version may poll at other times, and the stored time
		// comes from the old ones: a trigger moved from every month to every
		// minute would not look again until next month. A trigger without a
		// cursor still owes its baseline, which stays due as planned.
		// One that fails polls at once instead: publishing is how its settings are
		// put right, and its next try may be hours away by now.
		if !trigger.Consumes && row.Problem != "" && row.NextPollAt != nil {
			updates["next_poll_at"] = now
		} else if !trigger.Consumes && trigger.Reschedule != nil && row.Cursor != "" && row.NextPollAt != nil {
			updates["next_poll_at"] = trigger.Reschedule(*row.NextPollAt, now)
		}
		if err := tx.Model(&pollCursorModel{}).Where("id = ?", row.ID).Updates(updates).Error; err != nil {
			return fmt.Errorf("update poll cursor for node %q: %w", row.NodeID, err)
		}
	}
	for _, trigger := range triggers {
		if _, ok := kept[trigger.NodeID]; ok {
			continue
		}
		interval := trigger.Interval
		if interval <= 0 {
			interval = time.Minute
		}
		id, err := workflow.NewID("poll")
		if err != nil {
			return err
		}
		row := pollCursorModel{
			ID: id, TenantID: tenantID, WorkflowID: workflowID, NodeID: trigger.NodeID,
			NodeType: trigger.NodeType, IntervalNs: int64(interval), Cursor: "",
			NextPollAt: firstPoll(trigger, now), CreatedAt: now, UpdatedAt: now,
		}
		if err := tx.Create(&row).Error; err != nil {
			return fmt.Errorf("create poll cursor for node %q: %w", trigger.NodeID, err)
		}
	}
	return nil
}

// firstPoll is when a trigger published now polls first: at once, or never
// when it consumes. No poller claims a row without a next poll, nor does one of
// a version from before there were consumers.
func firstPoll(trigger PollTrigger, now time.Time) *time.Time {
	if trigger.Consumes {
		return nil
	}
	return &now
}

func removePolls(tx *gorm.DB, tenantID, workflowID string) error {
	if err := tx.Where("tenant_id = ? AND workflow_id = ?", tenantID, workflowID).
		Delete(&pollCursorModel{}).Error; err != nil {
		return fmt.Errorf("clear poll cursors: %w", err)
	}
	return nil
}
