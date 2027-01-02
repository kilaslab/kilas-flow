package repository

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
)

// dedupeKeyModel is one value a Remove Duplicates node let through, as a
// digest (migration 000053).
type dedupeKeyModel struct {
	ID         uint64 `gorm:"primaryKey;autoIncrement"`
	TenantID   string `gorm:"not null;size:64"`
	WorkflowID string `gorm:"not null;size:64"`
	Scope      string `gorm:"not null;size:255"`
	Digest     string `gorm:"not null;size:64"`
	// ClaimedBy is the DedupeClaimant that let it through, empty in a row from
	// before migration 000081.
	ClaimedBy string    `gorm:"not null"`
	CreatedAt time.Time `gorm:"not null"`
}

func (dedupeKeyModel) TableName(namer schema.Namer) string {
	return namer.TableName("dedupe_keys")
}

// dedupeMarkModel is the highest value of one kind a scope let through.
type dedupeMarkModel struct {
	TenantID   string    `gorm:"primaryKey;size:64"`
	WorkflowID string    `gorm:"primaryKey;size:64"`
	Scope      string    `gorm:"primaryKey;size:255"`
	Kind       string    `gorm:"primaryKey;size:16"`
	Value      string    `gorm:"not null;size:64"`
	Moves      string    `gorm:"not null"`
	UpdatedAt  time.Time `gorm:"not null"`
}

func (dedupeMarkModel) TableName(namer schema.Namer) string {
	return namer.TableName("dedupe_marks")
}

// DedupeClaimant is the run that lets values through a Remove Duplicates node. What it
// claimed counts for every other run as soon as it is claimed, or two at once would
// both let it through. It does not count for the run itself when that starts again:
// what it did with the values was lost with the server that stopped.
type DedupeClaimant struct {
	// Run is the execution that a sub-workflow belongs to in the end, and Own the
	// one that the node is in: the same, but in a sub-workflow.
	Run, Own string
	// Attempt is one server's go at Run. Kept are those before it whose work is part
	// of this one, as the run waited after them.
	Attempt string
	Kept    []string
	// Undone are the executions that Run retries: none of them succeeded.
	Undone []string
}

// String is what the history has of the claimant. IDs hold no space.
func (by DedupeClaimant) String() string {
	switch {
	case by.Run == "":
		return ""
	case by.Own == by.Run || by.Own == "":
		return by.Run + " " + by.Attempt
	default:
		return by.Run + " " + by.Attempt + " " + by.Own
	}
}

// MayTake reports whether a value is new to this claimant although another has it: an
// attempt at the same run that was broken off, or a run that it retries.
func (by DedupeClaimant) MayTake(holder string) bool {
	parts := strings.Fields(holder)
	if by.Run == "" || len(parts) < 2 {
		return false
	}
	if parts[0] == by.Run {
		return parts[1] != by.Attempt && !slices.Contains(by.Kept, parts[1])
	}
	return slices.Contains(by.Undone, parts[0]) || slices.Contains(by.Undone, parts[len(parts)-1])
}

// DedupeMark is a scope's mark of one kind: the value, and who moved it there, in the
// words of the node that reads it.
type DedupeMark struct{ Value, Moves string }

// GORMDedupeStore keeps each workflow's deduplication history, scoped to its
// tenant like every other read and write here.
type GORMDedupeStore struct {
	db *gorm.DB
}

// NewDedupeStore constructs the deduplication history persistence boundary.
func NewDedupeStore(db *gorm.DB) *GORMDedupeStore {
	return &GORMDedupeStore{db: db}
}

// dedupeLookupChunk bounds the IN list of one lookup, well under SQLite's
// variable limit.
const dedupeLookupChunk = 500

func validateDedupeScope(tenant TenantScope, workflowID, scope string) error {
	if err := tenant.validate(); err != nil {
		return err
	}
	if workflowID == "" {
		return fmt.Errorf("a workflow ID is required")
	}
	if scope == "" {
		return fmt.Errorf("a deduplication scope is required")
	}
	return nil
}

// dedupeWriteOrder is the order in which a claim writes its digests, and the ID of each
// one that is fresh, zero where the database counts itself.
//
// A claim holds what it wrote until it ends. Two that named the same digests in another
// order waited for each other, PostgreSQL ended one of them after a second, and its run
// failed. So every claim there writes in the order of the digests. The IDs keep the
// order of the items, which is the one that the history forgets in. SQLite has one
// writer.
func dedupeWriteOrder(tx *gorm.DB, digests []string, fresh int) (order []int, ids []uint64, err error) {
	order, ids = make([]int, len(digests)), make([]uint64, len(digests))
	for index := range order {
		order[index] = index
	}
	if !isPostgres(tx) || len(digests) < 2 {
		return order, ids, nil
	}
	slices.SortFunc(order, func(a, b int) int { return strings.Compare(digests[a], digests[b]) })
	if fresh == 0 {
		return order, ids, nil
	}
	table := `"` + tx.NamingStrategy.TableName("dedupe_keys") + `"`
	ids = ids[:0]
	if err := tx.Raw("SELECT nextval(pg_get_serial_sequence(?, 'id')) FROM generate_series(1, ?)", table, len(digests)).Scan(&ids).Error; err != nil {
		return nil, nil, fmt.Errorf("number the deduplication history: %w", err)
	}
	return order, ids, nil
}

// ClaimDedupeKeys records the digests a scope has not seen, or that by may take
// over, answers which those were, and trims the scope to its newest historySize
// keys. One transaction: a failure claims nothing. The unique index decides a
// race: a digest two executions insert at once is new to exactly one of them. So is
// one that two take over, by who has it.
func (store *GORMDedupeStore) ClaimDedupeKeys(ctx context.Context, tenant TenantScope, workflowID, scope string, digests []string, historySize int, by DedupeClaimant) ([]bool, error) {
	if err := validateDedupeScope(tenant, workflowID, scope); err != nil {
		return nil, err
	}
	claimed := make([]bool, len(digests))
	if len(digests) == 0 {
		return claimed, nil
	}
	err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		held := make(map[string]dedupeKeyModel, len(digests))
		for start := 0; start < len(digests); start += dedupeLookupChunk {
			end := min(start+dedupeLookupChunk, len(digests))
			var found []dedupeKeyModel
			if err := tx.Select("id", "digest", "claimed_by").
				Where("tenant_id = ? AND workflow_id = ? AND scope = ? AND digest IN ?", tenant.ID, workflowID, scope, digests[start:end]).
				Find(&found).Error; err != nil {
				return fmt.Errorf("read the deduplication history: %w", err)
			}
			for _, row := range found {
				held[row.Digest] = row
			}
		}
		now := time.Now().UTC()
		order, ids, err := dedupeWriteOrder(tx, digests, len(digests)-len(held))
		if err != nil {
			return err
		}
		for _, index := range order {
			digest := digests[index]
			var result *gorm.DB
			if row, seen := held[digest]; !seen {
				row = dedupeKeyModel{ID: ids[index], TenantID: tenant.ID, WorkflowID: workflowID, Scope: scope, Digest: digest, ClaimedBy: by.String(), CreatedAt: now}
				result = tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
			} else if by.MayTake(row.ClaimedBy) {
				result = tx.Model(&dedupeKeyModel{}).Where("id = ? AND claimed_by = ?", row.ID, row.ClaimedBy).
					Update("claimed_by", by.String())
			} else {
				continue
			}
			if result.Error != nil {
				return fmt.Errorf("record the deduplication history: %w", result.Error)
			}
			claimed[index] = result.RowsAffected == 1
		}
		if historySize <= 0 {
			return nil
		}
		// The oldest key still kept is the historySize-th newest; everything
		// before it goes.
		var oldest []uint64
		if err := tx.Model(&dedupeKeyModel{}).
			Where("tenant_id = ? AND workflow_id = ? AND scope = ?", tenant.ID, workflowID, scope).
			Order("id DESC").Offset(historySize-1).Limit(1).
			Pluck("id", &oldest).Error; err != nil {
			return fmt.Errorf("trim the deduplication history: %w", err)
		}
		if len(oldest) == 0 {
			return nil
		}
		old := tx.Where("tenant_id = ? AND workflow_id = ? AND scope = ? AND id < ?", tenant.ID, workflowID, scope, oldest[0])
		if isPostgres(tx) {
			// One that another claim holds is left to the next claim: waiting for it
			// could be waiting for each other.
			old = tx.Where("id IN (?)", old.Model(&dedupeKeyModel{}).Select("id").Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}))
		}
		if err := old.Delete(&dedupeKeyModel{}).Error; err != nil {
			return fmt.Errorf("trim the deduplication history: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return claimed, nil
}

// LoadDedupeMark reads a scope's mark of one kind.
func (store *GORMDedupeStore) LoadDedupeMark(ctx context.Context, tenant TenantScope, workflowID, scope, kind string) (DedupeMark, bool, error) {
	if err := validateDedupeScope(tenant, workflowID, scope); err != nil {
		return DedupeMark{}, false, err
	}
	var model dedupeMarkModel
	err := store.db.WithContext(ctx).
		Where("tenant_id = ? AND workflow_id = ? AND scope = ? AND kind = ?", tenant.ID, workflowID, scope, kind).
		First(&model).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return DedupeMark{}, false, nil
	}
	if err != nil {
		return DedupeMark{}, false, fmt.Errorf("read the deduplication mark: %w", err)
	}
	return DedupeMark{Value: model.Value, Moves: model.Moves}, true, nil
}

// SwapDedupeMark changes a mark only from what its caller read: an update
// conditioned on that, or, for a scope with no mark yet, an insert the
// primary key lets only one writer make.
func (store *GORMDedupeStore) SwapDedupeMark(ctx context.Context, tenant TenantScope, workflowID, scope, kind string, previous DedupeMark, hadPrevious bool, next DedupeMark) (bool, error) {
	if err := validateDedupeScope(tenant, workflowID, scope); err != nil {
		return false, err
	}
	now := time.Now().UTC()
	db := store.db.WithContext(ctx)
	if !hadPrevious {
		row := dedupeMarkModel{TenantID: tenant.ID, WorkflowID: workflowID, Scope: scope, Kind: kind, Value: next.Value, Moves: next.Moves, UpdatedAt: now}
		result := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
		if result.Error != nil {
			return false, fmt.Errorf("record the deduplication mark: %w", result.Error)
		}
		return result.RowsAffected == 1, nil
	}
	result := db.Model(&dedupeMarkModel{}).
		Where("tenant_id = ? AND workflow_id = ? AND scope = ? AND kind = ? AND value = ? AND moves = ?", tenant.ID, workflowID, scope, kind, previous.Value, previous.Moves).
		Updates(map[string]any{"value": next.Value, "moves": next.Moves, "updated_at": now})
	if result.Error != nil {
		return false, fmt.Errorf("record the deduplication mark: %w", result.Error)
	}
	return result.RowsAffected == 1, nil
}

// ClearDedupe forgets a scope's keys and marks.
func (store *GORMDedupeStore) ClearDedupe(ctx context.Context, tenant TenantScope, workflowID, scope string) error {
	if err := validateDedupeScope(tenant, workflowID, scope); err != nil {
		return err
	}
	return store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("tenant_id = ? AND workflow_id = ? AND scope = ?", tenant.ID, workflowID, scope).Delete(&dedupeKeyModel{}).Error; err != nil {
			return fmt.Errorf("clear the deduplication history: %w", err)
		}
		if err := tx.Where("tenant_id = ? AND workflow_id = ? AND scope = ?", tenant.ID, workflowID, scope).Delete(&dedupeMarkModel{}).Error; err != nil {
			return fmt.Errorf("clear the deduplication history: %w", err)
		}
		return nil
	})
}

// deleteDedupeHistory removes one workflow's deduplication history, inside
// the transaction that deletes the workflow.
func deleteDedupeHistory(tx *gorm.DB, tenantID, workflowID string) error {
	if err := tx.Where("tenant_id = ? AND workflow_id = ?", tenantID, workflowID).Delete(&dedupeKeyModel{}).Error; err != nil {
		return fmt.Errorf("delete the deduplication history: %w", err)
	}
	if err := tx.Where("tenant_id = ? AND workflow_id = ?", tenantID, workflowID).Delete(&dedupeMarkModel{}).Error; err != nil {
		return fmt.Errorf("delete the deduplication history: %w", err)
	}
	return nil
}
