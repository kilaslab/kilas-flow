package repository

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// workflowMetadataModel is one key of one workflow's host metadata (migration
// 000040). Unlike workflow_tags this table is the source of truth, not an
// index: host metadata is not part of the document, so no revision holds it.
//
// Like workflow_tags it is not in Models(): the drift test compares Models()
// with the migration baseline, and this table is created by a later migration.
type workflowMetadataModel struct {
	TenantID   string `gorm:"primaryKey;size:64"`
	WorkflowID string `gorm:"primaryKey;size:64"`
	MetaKey    string `gorm:"primaryKey;size:64"`
	MetaValue  string `gorm:"not null"`
}

func (workflowMetadataModel) TableName(namer schema.Namer) string {
	return namer.TableName("workflow_metadata")
}

// WorkflowMetadataStore writes host metadata. It is a separate interface from
// WorkflowRepository so a store that predates metadata still satisfies the
// lifecycle surface; the handler answers 503 for a metadata write it cannot
// make rather than dropping the map.
type WorkflowMetadataStore interface {
	// SaveDraftWithMetadata is SaveDraft that also replaces the workflow's
	// host metadata, in the same transaction, so a created or duplicated
	// workflow never exists without the metadata it was created with.
	SaveDraftWithMetadata(context.Context, TenantScope, workflow.Document, map[string]string) (workflow.StoredWorkflow, error)
	// SetMetadata replaces a workflow's host metadata without appending a
	// revision. An empty map clears it.
	SetMetadata(context.Context, TenantScope, string, map[string]string) (workflow.StoredWorkflow, error)
}

var _ WorkflowMetadataStore = (*GORMWorkflowStore)(nil)

// MetadataMatch is one condition of the workflow list's metadata filter: the
// workflow carries Key with exactly Value, or, when AnyValue is set, carries
// Key at all. Keys and values compare exactly, case included.
type MetadataMatch struct {
	Key      string
	Value    string
	AnyValue bool
}

// SaveDraftWithMetadata appends a revision and replaces the workflow's host
// metadata in one transaction.
func (store *GORMWorkflowStore) SaveDraftWithMetadata(ctx context.Context, tenant TenantScope, document workflow.Document, metadata map[string]string) (workflow.StoredWorkflow, error) {
	return store.saveDraft(ctx, tenant, document, draftExtras{metadata: metadata, setMetadata: true})
}

// SetMetadata replaces a workflow's host metadata.
//
// It appends no revision and leaves updated_at alone: metadata is the host's
// bookkeeping, not an edit of the workflow, so filing five hundred workflows
// into folders must not reorder the dashboard's list or its history. The row
// is locked like a save locks it, so a concurrent delete either sees the
// metadata written or this sees the workflow gone.
func (store *GORMWorkflowStore) SetMetadata(ctx context.Context, tenant TenantScope, workflowID string, metadata map[string]string) (workflow.StoredWorkflow, error) {
	if err := tenant.validate(); err != nil {
		return workflow.StoredWorkflow{}, err
	}
	if err := workflow.ValidateMetadata(metadata); err != nil {
		return workflow.StoredWorkflow{}, err
	}
	err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var model workflowModel
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tenant_id = ? AND id = ?", tenant.ID, workflowID).
			First(&model).Error; err != nil {
			return mapNotFound(err, "workflow")
		}
		return replaceWorkflowMetadata(tx, tenant.ID, model.ID, metadata)
	})
	if err != nil {
		return workflow.StoredWorkflow{}, err
	}
	return store.Get(ctx, tenant, workflowID)
}

// replaceWorkflowMetadata makes a workflow's rows say exactly what metadata
// holds: they are deleted and written again, in key order.
func replaceWorkflowMetadata(tx *gorm.DB, tenantID, workflowID string, metadata map[string]string) error {
	if err := deleteWorkflowMetadata(tx, tenantID, workflowID); err != nil {
		return err
	}
	if len(metadata) == 0 {
		return nil
	}
	keys := make([]string, 0, len(metadata))
	for key := range metadata {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	rows := make([]workflowMetadataModel, 0, len(keys))
	for _, key := range keys {
		rows = append(rows, workflowMetadataModel{
			TenantID: tenantID, WorkflowID: workflowID, MetaKey: key, MetaValue: metadata[key],
		})
	}
	if err := tx.Create(&rows).Error; err != nil {
		return fmt.Errorf("write workflow metadata: %w", err)
	}
	return nil
}

// deleteWorkflowMetadata removes one workflow's metadata rows, inside the
// transaction that replaces them or deletes the workflow.
func deleteWorkflowMetadata(tx *gorm.DB, tenantID, workflowID string) error {
	if err := tx.Where("tenant_id = ? AND workflow_id = ?", tenantID, workflowID).Delete(&workflowMetadataModel{}).Error; err != nil {
		return fmt.Errorf("delete workflow metadata: %w", err)
	}
	return nil
}

// loadWorkflowMetadata returns the metadata of the given workflows, keyed by
// workflow ID. A workflow with none has no entry.
func loadWorkflowMetadata(db *gorm.DB, tenantID string, workflowIDs []string) (map[string]map[string]string, error) {
	metadata := map[string]map[string]string{}
	if len(workflowIDs) == 0 {
		return metadata, nil
	}
	var rows []workflowMetadataModel
	if err := db.Where("tenant_id = ? AND workflow_id IN ?", tenantID, workflowIDs).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list workflow metadata: %w", err)
	}
	for _, row := range rows {
		entries := metadata[row.WorkflowID]
		if entries == nil {
			entries = map[string]string{}
			metadata[row.WorkflowID] = entries
		}
		entries[row.MetaKey] = row.MetaValue
	}
	return metadata, nil
}

// errInvalidMetadataMatch marks a filter condition whose key could never be
// stored. The handler refuses such a query before it reaches the store; this
// is the store's own guard, so a caller that skipped the handler still gets an
// error rather than a silently empty page.
var errInvalidMetadataMatch = errors.New("metadata filter key is invalid")

// whereMetadataMatches narrows a workflow query to the rows satisfying every
// match. Each condition is its own IN subquery over the metadata table, built
// from the model so the table prefix applies, and each is answered by the
// (tenant_id, meta_key, meta_value) index on both dialects: no JSON function
// is involved, so SQLite and PostgreSQL run the same SQL.
func whereMetadataMatches(db, query *gorm.DB, tenantID string, matches []MetadataMatch) (*gorm.DB, error) {
	for _, match := range matches {
		if !workflow.ValidMetadataKey(match.Key) {
			return nil, fmt.Errorf("%w: %q", errInvalidMetadataMatch, match.Key)
		}
		subquery := db.Model(&workflowMetadataModel{}).Select("workflow_id").
			Where("tenant_id = ? AND meta_key = ?", tenantID, match.Key)
		if !match.AnyValue {
			subquery = subquery.Where("meta_value = ?", match.Value)
		}
		query = query.Where("id IN (?)", subquery)
	}
	return query, nil
}
