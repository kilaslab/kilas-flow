package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// ToolTrigger is one tool a document publishes: a trigger node, and the name,
// description and input schema a host's own agent is offered.
//
// Like webhook bindings, schedules and host events, the caller that owns the
// node definitions supplies these, so the repository knows no node type.
type ToolTrigger struct {
	NodeID      string
	Name        string
	Description string
	// InputSchema is the JSON Schema of the call's input, always an object.
	InputSchema map[string]any
}

// ToolTriggerExtractor pulls the published tools out of a document.
type ToolTriggerExtractor func(workflow.Document) []ToolTrigger

// ToolBinding is one tool an active workflow answers.
type ToolBinding struct {
	Name              string
	Description       string
	InputSchema       map[string]any
	WorkflowID        string
	WorkflowVersionID string
	WorkflowName      string
	NodeID            string
	// Metadata is the workflow's host metadata, or nil when it carries none.
	Metadata map[string]string
}

// ToolRepository reads the tools a tenant's active workflows publish.
type ToolRepository interface {
	Tools(ctx context.Context, tenant TenantScope) ([]ToolBinding, error)
	Tool(ctx context.Context, tenant TenantScope, name string) (ToolBinding, error)
}

// ToolConflictError reports that a workflow could not be activated because
// one of its tools has a name the tenant already uses. A host calls a tool by
// its name alone, so two tools cannot share one.
type ToolConflictError struct {
	Name string
	// WorkflowID is the workflow that holds the name. It is the activating
	// workflow's own id when two of its triggers carry one name, and empty
	// when the holder is not known.
	WorkflowID string
}

func (e *ToolConflictError) Error() string {
	if e.WorkflowID == "" {
		return fmt.Sprintf("another workflow already publishes a tool named %q", e.Name)
	}
	return fmt.Sprintf("workflow %s already publishes a tool named %q", e.WorkflowID, e.Name)
}

// WithTools returns a store that keeps the published tools in step with
// activation. Without an extractor no workflow publishes a tool.
func (store *GORMWorkflowStore) WithTools(extract ToolTriggerExtractor) *GORMWorkflowStore {
	store.tools = extract
	return store
}

// Tools lists every tool the tenant's active workflows publish, by name.
func (store *GORMWorkflowStore) Tools(ctx context.Context, tenant TenantScope) ([]ToolBinding, error) {
	if err := tenant.validate(); err != nil {
		return nil, err
	}
	var models []toolBindingModel
	if err := store.db.WithContext(ctx).Where("tenant_id = ?", tenant.ID).
		Order("name ASC").Find(&models).Error; err != nil {
		return nil, fmt.Errorf("list tools: %w", err)
	}
	return store.toolBindings(ctx, tenant, models)
}

// Tool reads one published tool by name. A name nothing publishes is
// ErrNotFound.
func (store *GORMWorkflowStore) Tool(ctx context.Context, tenant TenantScope, name string) (ToolBinding, error) {
	if err := tenant.validate(); err != nil {
		return ToolBinding{}, err
	}
	var model toolBindingModel
	if err := store.db.WithContext(ctx).
		Where("tenant_id = ? AND name = ?", tenant.ID, name).First(&model).Error; err != nil {
		return ToolBinding{}, mapNotFound(err, "tool")
	}
	bindings, err := store.toolBindings(ctx, tenant, []toolBindingModel{model})
	if err != nil {
		return ToolBinding{}, err
	}
	return bindings[0], nil
}

// toolBindings decodes rows and adds what their workflows carry, with one read
// for all of them.
func (store *GORMWorkflowStore) toolBindings(ctx context.Context, tenant TenantScope, models []toolBindingModel) ([]ToolBinding, error) {
	workflowIDs := make([]string, 0, len(models))
	seen := make(map[string]bool, len(models))
	for _, model := range models {
		if !seen[model.WorkflowID] {
			seen[model.WorkflowID] = true
			workflowIDs = append(workflowIDs, model.WorkflowID)
		}
	}
	names := make(map[string]string, len(workflowIDs))
	if len(workflowIDs) > 0 {
		var owners []workflowModel
		if err := store.db.WithContext(ctx).Select("id", "name").
			Where("tenant_id = ? AND id IN ?", tenant.ID, workflowIDs).Find(&owners).Error; err != nil {
			return nil, fmt.Errorf("read the workflows of the tools: %w", err)
		}
		for _, owner := range owners {
			names[owner.ID] = owner.Name
		}
	}
	metadata, err := loadWorkflowMetadata(store.db.WithContext(ctx), tenant.ID, workflowIDs)
	if err != nil {
		return nil, err
	}
	bindings := make([]ToolBinding, 0, len(models))
	for _, model := range models {
		binding := ToolBinding{
			Name: model.Name, Description: model.Description,
			WorkflowID: model.WorkflowID, WorkflowVersionID: model.WorkflowVersionID,
			WorkflowName: names[model.WorkflowID], NodeID: model.NodeID,
			Metadata: metadata[model.WorkflowID],
		}
		if err := json.Unmarshal(model.InputSchema, &binding.InputSchema); err != nil {
			return nil, fmt.Errorf("decode the input schema of tool %q: %w", model.Name, err)
		}
		bindings = append(bindings, binding)
	}
	return bindings, nil
}

// syncToolBindings replaces a workflow's tools inside the caller's
// transaction, so a workflow is never active with a tool nobody can call, nor
// callable while it is inactive.
//
// The owner of a name is looked up before the insert, because the refusal
// names it; the unique index is what guarantees one owner when two activations
// race, and its refusal is read as the same conflict.
func syncToolBindings(tx *gorm.DB, tenantID, workflowID, versionID string, triggers []ToolTrigger) error {
	if err := removeToolBindings(tx, tenantID, workflowID); err != nil {
		return err
	}
	now := time.Now().UTC()
	// One order for every activation: two that claim the same two names in
	// opposite orders would each hold the index entry the other waits for,
	// which PostgreSQL ends as a deadlock instead of a conflict.
	ordered := append([]ToolTrigger(nil), triggers...)
	sort.SliceStable(ordered, func(left, right int) bool { return ordered[left].Name < ordered[right].Name })
	for _, trigger := range ordered {
		if owner, taken, err := toolOwner(tx, tenantID, trigger.Name); err != nil {
			return err
		} else if taken {
			return &ToolConflictError{Name: trigger.Name, WorkflowID: owner}
		}
		encoded, err := json.Marshal(trigger.InputSchema)
		if err != nil {
			return fmt.Errorf("encode the input schema of tool %q: %w", trigger.Name, err)
		}
		binding := toolBindingModel{
			TenantID: tenantID, Name: trigger.Name, Description: trigger.Description, InputSchema: encoded,
			WorkflowID: workflowID, WorkflowVersionID: versionID, NodeID: trigger.NodeID, CreatedAt: now,
		}
		// A savepoint of its own: on PostgreSQL a refused insert poisons the
		// transaction it ran in, and the conflict is read after it.
		err = tx.Transaction(func(inner *gorm.DB) error { return inner.Create(&binding).Error })
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			owner, _, err := toolOwner(tx, tenantID, trigger.Name)
			if err != nil {
				return err
			}
			return &ToolConflictError{Name: trigger.Name, WorkflowID: owner}
		}
		if err != nil {
			return fmt.Errorf("record the tool of node %q: %w", trigger.NodeID, err)
		}
	}
	return nil
}

// toolOwner names the workflow that publishes a tool under one name.
func toolOwner(tx *gorm.DB, tenantID, name string) (string, bool, error) {
	var owners []toolBindingModel
	if err := tx.Where("tenant_id = ? AND name = ?", tenantID, name).Limit(1).Find(&owners).Error; err != nil {
		return "", false, fmt.Errorf("look up the tool %q: %w", name, err)
	}
	if len(owners) == 0 {
		return "", false, nil
	}
	return owners[0].WorkflowID, true, nil
}

// removeToolBindings drops every tool a workflow publishes.
func removeToolBindings(tx *gorm.DB, tenantID, workflowID string) error {
	if err := tx.Where("tenant_id = ? AND workflow_id = ?", tenantID, workflowID).
		Delete(&toolBindingModel{}).Error; err != nil {
		return fmt.Errorf("remove tool bindings: %w", err)
	}
	return nil
}

// toolBindingModel is one tool an active workflow publishes. Rows exist only
// while the workflow is active, like webhook bindings.
type toolBindingModel struct {
	ID                uint      `gorm:"primaryKey;autoIncrement"`
	TenantID          string    `gorm:"not null;size:64;uniqueIndex:uidx_tool_bindings_name,priority:1;index:idx_tool_bindings_workflow,priority:1"`
	Name              string    `gorm:"not null;size:64;uniqueIndex:uidx_tool_bindings_name,priority:2"`
	Description       string    `gorm:"not null;type:text"`
	InputSchema       []byte    `gorm:"not null"`
	WorkflowID        string    `gorm:"not null;size:64;index:idx_tool_bindings_workflow,priority:2"`
	WorkflowVersionID string    `gorm:"not null;size:64"`
	NodeID            string    `gorm:"not null;size:64"`
	CreatedAt         time.Time `gorm:"not null"`
}

func (toolBindingModel) TableName(namer schema.Namer) string {
	return namer.TableName("tool_bindings")
}
