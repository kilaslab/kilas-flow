package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
)

// dedupeKeyModel is one value a Remove Duplicates node let through, as a
// digest (migration 000053).
type dedupeKeyModel struct {
	ID         uint64    `gorm:"primaryKey;autoIncrement"`
	TenantID   string    `gorm:"not null;size:64"`
	WorkflowID string    `gorm:"not null;size:64"`
	Scope      string    `gorm:"not null;size:255"`
	Digest     string    `gorm:"not null;size:64"`
	CreatedAt  time.Time `gorm:"not null"`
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
	UpdatedAt  time.Time `gorm:"not null"`
}

func (dedupeMarkModel) TableName(namer schema.Namer) string {
	return namer.TableName("dedupe_marks")
}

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

// ClaimDedupeKeys records the digests a scope has not seen, answers which
// were new, and trims the scope to its newest historySize keys. One
// transaction: a failure claims nothing. The unique index decides a race: a
// digest two executions insert at once is new to exactly one of them.
func (store *GORMDedupeStore) ClaimDedupeKeys(ctx context.Context, tenant TenantScope, workflowID, scope string, digests []string, historySize int) ([]bool, error) {
	if err := validateDedupeScope(tenant, workflowID, scope); err != nil {
		return nil, err
	}
	claimed := make([]bool, len(digests))
	if len(digests) == 0 {
		return claimed, nil
	}
	err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		held := make(map[string]bool, len(digests))
		for start := 0; start < len(digests); start += dedupeLookupChunk {
			end := min(start+dedupeLookupChunk, len(digests))
			var found []string
			if err := tx.Model(&dedupeKeyModel{}).
				Where("tenant_id = ? AND workflow_id = ? AND scope = ? AND digest IN ?", tenant.ID, workflowID, scope, digests[start:end]).
				Pluck("digest", &found).Error; err != nil {
				return fmt.Errorf("read the deduplication history: %w", err)
			}
			for _, digest := range found {
				held[digest] = true
			}
		}
		now := time.Now().UTC()
		for index, digest := range digests {
			if held[digest] {
				continue
			}
			row := dedupeKeyModel{TenantID: tenant.ID, WorkflowID: workflowID, Scope: scope, Digest: digest, CreatedAt: now}
			result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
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
		if err := tx.Where("tenant_id = ? AND workflow_id = ? AND scope = ? AND id < ?", tenant.ID, workflowID, scope, oldest[0]).
			Delete(&dedupeKeyModel{}).Error; err != nil {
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
func (store *GORMDedupeStore) LoadDedupeMark(ctx context.Context, tenant TenantScope, workflowID, scope, kind string) (string, bool, error) {
	if err := validateDedupeScope(tenant, workflowID, scope); err != nil {
		return "", false, err
	}
	var model dedupeMarkModel
	err := store.db.WithContext(ctx).
		Where("tenant_id = ? AND workflow_id = ? AND scope = ? AND kind = ?", tenant.ID, workflowID, scope, kind).
		First(&model).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("read the deduplication mark: %w", err)
	}
	return model.Value, true, nil
}

// SwapDedupeMark moves a mark only from the value its caller read: an update
// conditioned on that value, or, for a scope with no mark yet, an insert the
// primary key lets only one writer make.
func (store *GORMDedupeStore) SwapDedupeMark(ctx context.Context, tenant TenantScope, workflowID, scope, kind, previous string, hadPrevious bool, next string) (bool, error) {
	if err := validateDedupeScope(tenant, workflowID, scope); err != nil {
		return false, err
	}
	now := time.Now().UTC()
	db := store.db.WithContext(ctx)
	if !hadPrevious {
		row := dedupeMarkModel{TenantID: tenant.ID, WorkflowID: workflowID, Scope: scope, Kind: kind, Value: next, UpdatedAt: now}
		result := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
		if result.Error != nil {
			return false, fmt.Errorf("record the deduplication mark: %w", result.Error)
		}
		return result.RowsAffected == 1, nil
	}
	result := db.Model(&dedupeMarkModel{}).
		Where("tenant_id = ? AND workflow_id = ? AND scope = ? AND kind = ? AND value = ?", tenant.ID, workflowID, scope, kind, previous).
		Updates(map[string]any{"value": next, "updated_at": now})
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
