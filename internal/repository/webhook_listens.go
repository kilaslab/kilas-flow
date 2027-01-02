package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A webhook trigger answers only while its workflow is active, so somebody who
// builds one had to write the request it will get by hand. A listen is a window
// of a few minutes in which the trigger of a workflow that is not active takes
// one real request, keeps it for whoever asked, and runs nothing.

// webhookListenModel is one such window, and the request it got.
type webhookListenModel struct {
	ID         uint   `gorm:"primaryKey;autoIncrement"`
	TenantID   string `gorm:"not null;size:64;index:idx_webhook_listens_tenant"`
	WorkflowID string `gorm:"not null;size:64"`
	NodeID     string `gorm:"not null;size:64"`
	// Route is the trigger's minted address. One window per trigger.
	Route string `gorm:"not null;size:64;uniqueIndex:uidx_webhook_listens_route"`
	// Item is what the request became, without its secrets. Null until it came.
	Item       []byte
	Files      int `gorm:"not null;default:0"`
	ReceivedAt *time.Time
	ExpiresAt  time.Time `gorm:"not null;index:idx_webhook_listens_expires_at"`
	CreatedAt  time.Time `gorm:"not null"`
}

func (webhookListenModel) TableName(namer schema.Namer) string {
	return namer.TableName("webhook_listens")
}

// WebhookListenKept is how long a request that came is kept for its reader.
const WebhookListenKept = 15 * time.Minute

// WebhookListen is a trigger's window for one request.
type WebhookListen struct {
	NodeID string
	// Bindings are the trigger's address, one for each method it takes.
	Bindings []WebhookBinding
	// ExpiresAt ends the window or, once a request came, the time it is kept.
	ExpiresAt  time.Time
	ReceivedAt *time.Time
	// Item is the request as the trigger hands it to the workflow, without its
	// secrets, and Files how many files it had, which are not kept.
	Item  json.RawMessage
	Files int
}

// WebhookListenRepository opens, reads and closes windows for the API.
type WebhookListenRepository interface {
	// StartWebhookListen opens a trigger's window, in place of one that is open
	// or has its request already.
	StartWebhookListen(ctx context.Context, tenant TenantScope, stored workflow.StoredWorkflow, nodeID string, window time.Duration) (WebhookListen, error)
	// WebhookListen reads a trigger's window. ErrNotFound says there is none:
	// nobody opened one, or it is over.
	WebhookListen(ctx context.Context, tenant TenantScope, stored workflow.StoredWorkflow, nodeID string) (WebhookListen, error)
	StopWebhookListen(ctx context.Context, tenant TenantScope, workflowID, nodeID string) error
}

// WebhookListenCatcher is the half of it that a request meets.
type WebhookListenCatcher interface {
	// ResolveListen returns the trigger whose window is open on a route, one
	// binding for each method it takes, with ListenID set. Like ResolveRoute it
	// takes no tenant, and the binding carries it.
	ResolveListen(ctx context.Context, route string) ([]WebhookBinding, error)
	// KeepListened gives the window its request. It reports false when another
	// request was first or the window is over.
	KeepListened(ctx context.Context, binding WebhookBinding, item json.RawMessage, files int) (bool, error)
}

var (
	_ WebhookListenRepository = (*GORMWorkflowStore)(nil)
	_ WebhookListenCatcher    = (*GORMWorkflowStore)(nil)
)

// draftBindings are the bindings a trigger of the latest revision would get on
// activation. An API endpoint has none: it answers at its own address, never at
// its minted route.
func (store *GORMWorkflowStore) draftBindings(stored workflow.StoredWorkflow, tenantID, nodeID, route string) ([]WebhookBinding, error) {
	if store.webhooks == nil {
		return nil, nil
	}
	var bindings []WebhookBinding
	for _, trigger := range store.webhooks(stored.LatestVersion.Document) {
		if trigger.NodeID != nodeID || trigger.Path == "" || trigger.Method == "" || trigger.Endpoint != nil {
			continue
		}
		// As a binding stores them, so both read the same.
		encoded, err := json.Marshal(trigger.Parameters)
		if err != nil {
			return nil, fmt.Errorf("encode webhook parameters: %w", err)
		}
		binding, err := bindingFromModel(webhookBindingModel{
			TenantID: tenantID, WorkflowID: stored.ID, WorkflowVersionID: stored.LatestVersion.ID,
			NodeID: nodeID, NodeType: trigger.NodeType, Method: trigger.Method,
			Route: route, Path: trigger.Path, Parameters: encoded,
		})
		if err != nil {
			return nil, err
		}
		bindings = append(bindings, binding)
	}
	return bindings, nil
}

// StartWebhookListen implements WebhookListenRepository.
func (store *GORMWorkflowStore) StartWebhookListen(ctx context.Context, tenant TenantScope, stored workflow.StoredWorkflow, nodeID string, window time.Duration) (WebhookListen, error) {
	if err := tenant.validate(); err != nil {
		return WebhookListen{}, err
	}
	bindings, err := store.draftBindings(stored, tenant.ID, nodeID, "")
	if err != nil {
		return WebhookListen{}, err
	}
	if len(bindings) == 0 {
		return WebhookListen{}, mapNotFound(gorm.ErrRecordNotFound, "webhook trigger")
	}
	now := time.Now().UTC()
	model := webhookListenModel{
		TenantID: tenant.ID, WorkflowID: stored.ID, NodeID: nodeID,
		ExpiresAt: now.Add(window), CreatedAt: now,
	}
	if err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		route, err := mintWebhookRoute(tx, tenant.ID, stored.ID, nodeID)
		if err != nil {
			return err
		}
		model.Route = route
		// A new row rather than a changed one: a request that is still on its
		// way into the last window must not end up in this one.
		if err := tx.Where("route = ?", route).Delete(&webhookListenModel{}).Error; err != nil {
			return fmt.Errorf("close the last webhook listen: %w", err)
		}
		if err := tx.Create(&model).Error; err != nil {
			return fmt.Errorf("open webhook listen: %w", err)
		}
		return nil
	}); err != nil {
		return WebhookListen{}, err
	}
	for index := range bindings {
		bindings[index].Route = model.Route
	}
	return WebhookListen{NodeID: nodeID, Bindings: bindings, ExpiresAt: model.ExpiresAt}, nil
}

// WebhookListen implements WebhookListenRepository.
func (store *GORMWorkflowStore) WebhookListen(ctx context.Context, tenant TenantScope, stored workflow.StoredWorkflow, nodeID string) (WebhookListen, error) {
	if err := tenant.validate(); err != nil {
		return WebhookListen{}, err
	}
	var models []webhookListenModel
	if err := store.db.WithContext(ctx).
		Where("tenant_id = ? AND workflow_id = ? AND node_id = ? AND expires_at > ?", tenant.ID, stored.ID, nodeID, time.Now().UTC()).
		Limit(1).Find(&models).Error; err != nil {
		return WebhookListen{}, fmt.Errorf("read webhook listen: %w", err)
	}
	if len(models) == 0 {
		return WebhookListen{}, mapNotFound(gorm.ErrRecordNotFound, "webhook listen")
	}
	model := models[0]
	bindings, err := store.draftBindings(stored, tenant.ID, nodeID, model.Route)
	if err != nil {
		return WebhookListen{}, err
	}
	return WebhookListen{
		NodeID: nodeID, Bindings: bindings, ExpiresAt: model.ExpiresAt,
		ReceivedAt: model.ReceivedAt, Item: model.Item, Files: model.Files,
	}, nil
}

// StopWebhookListen closes a trigger's window and drops the request it got.
func (store *GORMWorkflowStore) StopWebhookListen(ctx context.Context, tenant TenantScope, workflowID, nodeID string) error {
	if err := tenant.validate(); err != nil {
		return err
	}
	if err := store.db.WithContext(ctx).
		Where("tenant_id = ? AND workflow_id = ? AND node_id = ?", tenant.ID, workflowID, nodeID).
		Delete(&webhookListenModel{}).Error; err != nil {
		return fmt.Errorf("close webhook listen: %w", err)
	}
	return nil
}

// ResolveListen implements WebhookListenCatcher.
func (store *GORMWorkflowStore) ResolveListen(ctx context.Context, route string) ([]WebhookBinding, error) {
	if route == "" || !storableRoute(route) {
		return nil, mapNotFound(gorm.ErrRecordNotFound, "webhook listen")
	}
	var models []webhookListenModel
	if err := store.db.WithContext(ctx).
		Where("route = ? AND received_at IS NULL AND expires_at > ?", route, time.Now().UTC()).
		Limit(1).Find(&models).Error; err != nil {
		return nil, fmt.Errorf("resolve webhook listen: %w: %w", ErrUnavailable, err)
	}
	if len(models) == 0 {
		return nil, mapNotFound(gorm.ErrRecordNotFound, "webhook listen")
	}
	model := models[0]
	stored, err := store.Get(ctx, TenantScope{ID: model.TenantID}, model.WorkflowID)
	if err != nil {
		return nil, err
	}
	bindings, err := store.draftBindings(stored, model.TenantID, model.NodeID, model.Route)
	if err != nil {
		return nil, err
	}
	captured, err := store.lifecycleState(ctx, model.TenantID, model.Route)
	if err != nil {
		return nil, err
	}
	for index := range bindings {
		bindings[index].ListenID, bindings[index].Captured = model.ID, captured
	}
	return bindings, nil
}

// KeepListened implements WebhookListenCatcher.
func (store *GORMWorkflowStore) KeepListened(ctx context.Context, binding WebhookBinding, item json.RawMessage, files int) (bool, error) {
	now := time.Now().UTC()
	kept := store.db.WithContext(ctx).Model(&webhookListenModel{}).
		Where("id = ? AND tenant_id = ? AND received_at IS NULL AND expires_at > ?", binding.ListenID, binding.TenantID, now).
		Updates(map[string]any{"item": []byte(item), "files": files, "received_at": now, "expires_at": now.Add(WebhookListenKept)})
	if kept.Error != nil {
		return false, fmt.Errorf("keep the request of a webhook listen: %w", kept.Error)
	}
	return kept.RowsAffected == 1, nil
}

// PruneWebhookListens deletes the windows that are over, with the requests they
// got, at most batch rows per statement, and returns how many went.
func (store *GORMWorkflowStore) PruneWebhookListens(ctx context.Context, now time.Time, batch int) (int64, error) {
	if batch <= 0 {
		batch = 1000
	}
	cutoff := now.UTC()
	return sweepRows(ctx, store.db, batch, "webhook listens",
		func(tx *gorm.DB, limit int) (ids []uint, err error) {
			err = tx.Model(&webhookListenModel{}).
				Where("expires_at < ?", cutoff).
				Order("expires_at ASC, id ASC").
				Limit(limit).
				Pluck("id", &ids).Error
			return ids, err
		},
		func(tx *gorm.DB, ids []uint) *gorm.DB {
			return tx.Where("id IN ? AND expires_at < ?", ids, cutoff).Delete(&webhookListenModel{})
		})
}
