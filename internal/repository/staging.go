package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Staging side of a workflow, and the one place that writes it. It is a row of
// workflows whose id is made from the workflow's own (workflow.StagingID), with
// revisions, runs and bindings like any other. So whatever starts, stores or
// prunes runs needs to know nothing of it, and whatever lists a tenant's
// workflows has to leave it out (ofProduction).

// ofProduction narrows a query for workflows to the ones somebody made, without
// their staging sides.
func ofProduction(query *gorm.DB) *gorm.DB { return query.Where("staging_of IS NULL") }

// runsInProduction and runsOnStaging narrow a query for rows that name a
// workflow to one side.
const (
	runsInProduction = "workflow_id NOT LIKE '%~staging'"
	runsOnStaging    = "workflow_id LIKE '%~staging'"
)

// StagingState is what a workflow has on staging.
type StagingState struct {
	// Active says whether its staging endpoints answer.
	Active bool
	// Version is the revision staging runs, or ran last. Its document has the
	// choices it was made with. Nil when the workflow was never on staging.
	Version *workflow.Version
}

// StageRequest puts one revision of a workflow on staging.
type StageRequest struct {
	WorkflowID string
	// VersionID names the revision. Empty is the latest one.
	VersionID string
	// Scope is what staging may reach. Its revision is filled in.
	Scope  workflow.StagingScope
	Reason string
}

// StagingRepository stores the staging side of workflows.
type StagingRepository interface {
	// Staging reads what a workflow has on staging.
	Staging(ctx context.Context, tenant TenantScope, workflowID string) (StagingState, error)
	// Stage puts a revision on staging, in place of the one that is there.
	Stage(ctx context.Context, tenant TenantScope, request StageRequest, catalog workflow.Catalog) (StagingState, error)
	// StopStaging takes the workflow off staging. Its choices are kept for the
	// next time.
	StopStaging(ctx context.Context, tenant TenantScope, workflowID string) (StagingState, error)
	// StagingHandle is the address the tenant's staging endpoints are served
	// under, minted on first use.
	StagingHandle(ctx context.Context, tenant TenantScope) (string, error)
	// StagingEndpoints lists the endpoints that answer on staging.
	StagingEndpoints(ctx context.Context, tenant TenantScope) ([]WebhookBinding, error)
}

var _ StagingRepository = (*GORMWorkflowStore)(nil)

// ErrNothingToStage refuses a workflow without an API endpoint. Staging serves
// endpoints, and every other trigger runs in production alone.
var ErrNothingToStage = errors.New("the workflow has no API Endpoint node that is switched on")

// Staging reads what a workflow has on staging.
func (store *GORMWorkflowStore) Staging(ctx context.Context, tenant TenantScope, workflowID string) (StagingState, error) {
	if err := tenant.validate(); err != nil {
		return StagingState{}, err
	}
	if _, err := store.findWorkflow(ctx, tenant, workflowID); err != nil {
		return StagingState{}, err
	}
	return stagingState(store.db.WithContext(ctx), tenant, workflowID)
}

func stagingState(tx *gorm.DB, tenant TenantScope, workflowID string) (StagingState, error) {
	side, found, err := stagingSide(tx, tenant, workflowID)
	if err != nil || !found {
		return StagingState{}, err
	}
	var model workflowVersionModel
	if err := tx.Where("tenant_id = ? AND workflow_id = ? AND revision = ?", tenant.ID, side.ID, side.LatestRevision).
		First(&model).Error; err != nil {
		return StagingState{}, mapNotFound(err, "staging revision")
	}
	version, err := versionFromModel(model)
	if err != nil {
		return StagingState{}, err
	}
	return StagingState{Active: side.Active, Version: &version}, nil
}

// stagingSide reads the row of a workflow's staging side.
func stagingSide(tx *gorm.DB, tenant TenantScope, workflowID string) (workflowModel, bool, error) {
	var side []workflowModel
	if err := tx.Where("tenant_id = ? AND id = ? AND staging_of = ?", tenant.ID, workflow.StagingID(workflowID), workflowID).
		Limit(1).Find(&side).Error; err != nil {
		return workflowModel{}, false, fmt.Errorf("read the staging side: %w", err)
	}
	if len(side) == 0 {
		return workflowModel{}, false, nil
	}
	return side[0], true, nil
}

// Stage puts a revision on staging.
//
// It is one transaction that holds the workflow's row, as a publish does: who
// calls meanwhile gets the revision before or this one, whole, and a server that
// stops in between leaves the one before.
func (store *GORMWorkflowStore) Stage(ctx context.Context, tenant TenantScope, request StageRequest, catalog workflow.Catalog) (StagingState, error) {
	if err := tenant.validate(); err != nil {
		return StagingState{}, err
	}
	if catalog == nil || store.webhooks == nil {
		return StagingState{}, fmt.Errorf("staging needs the node catalogue and the endpoints of a workflow")
	}
	if err := request.Scope.Validate(); err != nil {
		return StagingState{}, err
	}
	var state StagingState
	err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var model workflowModel
		if err := ofProduction(tx).Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tenant_id = ? AND id = ?", tenant.ID, request.WorkflowID).
			First(&model).Error; err != nil {
			return mapNotFound(err, "workflow")
		}
		source, err := lockedVersion(tx, tenant, model, request.VersionID)
		if err != nil {
			return err
		}
		version, err := versionFromModel(source)
		if err != nil {
			return err
		}
		staged, endpoints, err := store.staged(version, request.Scope, catalog)
		if err != nil {
			return err
		}
		if _, err := workflow.CompileUnpinned(staged, catalog); err != nil {
			return err
		}
		if err := refuseUnknownCredentials(tx, tenant, staged); err != nil {
			return err
		}
		if err := refuseInactiveSubworkflows(tx, tenant, model.ID, staged, stagedCalls(store.subworkflows, staged)); err != nil {
			return err
		}

		side, found, err := stagingSide(tx, tenant, model.ID)
		if err != nil {
			return err
		}
		if !found {
			side = workflowModel{ID: workflow.StagingID(model.ID), TenantID: tenant.ID, Name: model.Name, StagingOf: &model.ID}
			if err := tx.Create(&side).Error; err != nil {
				return fmt.Errorf("create the staging side: %w", err)
			}
		}
		definition, err := json.Marshal(staged)
		if err != nil {
			return fmt.Errorf("marshal the staging revision: %w", err)
		}
		appended, err := appendVersion(tx, tenant, side, definition, staged, nil, nil, ActorFrom(ctx))
		if err != nil {
			return err
		}
		if err := tx.Model(&workflowModel{}).Where("tenant_id = ? AND id = ?", tenant.ID, side.ID).
			Updates(map[string]any{
				"name": staged.Name, "latest_revision": appended.Revision,
				"active": true, "active_version_id": appended.ID, "staging_version_id": source.ID,
			}).Error; err != nil {
			return fmt.Errorf("switch staging to the revision: %w", err)
		}
		if err := syncWebhookBindings(tx, tenant.ID, side.ID, appended.ID, endpoints); err != nil {
			return err
		}
		if _, err := prunePolicy(tx, tenant, side.ID, RetentionPolicy{MaxVersions: store.retention.MaxVersions}); err != nil {
			return err
		}
		if err := appendPublishEvent(tx, tenant, model.ID, source.ID, workflow.PublishActionStaged, ActorFrom(ctx), request.Reason); err != nil {
			return err
		}
		stored, err := versionFromModel(appended)
		state = StagingState{Active: true, Version: &stored}
		return err
	})
	if err != nil {
		return StagingState{}, err
	}
	return state, nil
}

// staged is the document staging runs of a revision, and the endpoints it
// answers.
func (store *GORMWorkflowStore) staged(version workflow.Version, scope workflow.StagingScope, catalog workflow.Catalog) (workflow.Document, []WebhookTrigger, error) {
	var starts []string
	for _, trigger := range store.webhooks(version.Document) {
		if trigger.Endpoint != nil {
			starts = append(starts, trigger.NodeID)
		}
	}
	if len(starts) == 0 {
		return workflow.Document{}, nil, ErrNothingToStage
	}
	scope.VersionID, scope.Revision = version.ID, version.Revision
	staged, err := version.Document.ForStaging(scope, workflow.RunsFrom(version.Document, catalog, starts...))
	if err != nil {
		return workflow.Document{}, nil, err
	}
	// Read from what runs, whose endpoints check callers with staging's own
	// credentials. Every other trigger is switched off in it.
	var endpoints []WebhookTrigger
	for _, trigger := range store.webhooks(staged) {
		if trigger.Endpoint != nil {
			endpoints = append(endpoints, trigger)
		}
	}
	return staged, endpoints, nil
}

// stagedCalls reads the workflows a staging revision calls, by what stands in
// for them. A node that is switched off calls none.
func stagedCalls(extract SubworkflowExtractor, staged workflow.Document) SubworkflowExtractor {
	if extract == nil {
		return nil
	}
	running := make(map[string]bool, len(staged.Nodes))
	for _, node := range staged.Nodes {
		running[node.ID] = !node.Disabled
	}
	return func(document workflow.Document) []SubworkflowCall {
		var calls []SubworkflowCall
		for _, call := range extract(document) {
			if !running[call.NodeID] {
				continue
			}
			// One without a stand-in is left as it is, and refused by its run.
			if target, err := staged.Staging.Workflow(strings.TrimSpace(call.WorkflowID)); err == nil {
				call.WorkflowID = target
			}
			calls = append(calls, call)
		}
		return calls
	}
}

// StopStaging takes a workflow off staging. Runs that are going on end as they
// would have.
func (store *GORMWorkflowStore) StopStaging(ctx context.Context, tenant TenantScope, workflowID string) (StagingState, error) {
	if err := tenant.validate(); err != nil {
		return StagingState{}, err
	}
	var state StagingState
	err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var model workflowModel
		if err := ofProduction(tx).Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tenant_id = ? AND id = ?", tenant.ID, workflowID).
			First(&model).Error; err != nil {
			return mapNotFound(err, "workflow")
		}
		side, found, err := stagingSide(tx, tenant, workflowID)
		if err != nil {
			return err
		}
		if found && side.Active {
			if err := tx.Model(&workflowModel{}).Where("tenant_id = ? AND id = ?", tenant.ID, side.ID).
				Updates(map[string]any{"active": false, "staging_version_id": nil}).Error; err != nil {
				return fmt.Errorf("switch staging off: %w", err)
			}
			if err := removeWebhookBindings(tx, tenant.ID, side.ID); err != nil {
				return err
			}
			staged := ""
			if side.StagingVersionID != nil {
				staged = *side.StagingVersionID
			}
			if err := appendPublishEvent(tx, tenant, workflowID, staged, workflow.PublishActionUnstaged, ActorFrom(ctx), ""); err != nil {
				return err
			}
		}
		state, err = stagingState(tx, tenant, workflowID)
		return err
	})
	if err != nil {
		return StagingState{}, err
	}
	return state, nil
}

// deleteStaging deletes the staging side of a workflow that is being deleted.
func deleteStaging(tx *gorm.DB, tenant TenantScope, workflowID string) error {
	side, found, err := stagingSide(tx, tenant, workflowID)
	if err != nil || !found {
		return err
	}
	if err := tx.Model(&workflowModel{}).Where("tenant_id = ? AND id = ?", tenant.ID, side.ID).
		Updates(map[string]any{"active": false, "staging_version_id": nil}).Error; err != nil {
		return fmt.Errorf("switch staging off: %w", err)
	}
	if err := tx.Delete(&side).Error; err != nil {
		return fmt.Errorf("delete the staging side: %w", err)
	}
	for _, remove := range []func(*gorm.DB, string, string) error{
		removeWebhookBindings, deleteStaticData, deleteDedupeHistory, deleteChatMemory,
	} {
		if err := remove(tx, tenant.ID, side.ID); err != nil {
			return err
		}
	}
	return nil
}

// StagingHandlePrefix begins every handle of a staging side, so a person who
// reads an address knows which side it is. No other handle has a hyphen.
const StagingHandlePrefix = "staging-"

// stagingHandleLength is how much is random after the prefix: 80 bits. It is
// not made from the production handle, which every caller knows, because a
// staging endpoint without authentication is open to whoever has its address.
const stagingHandleLength = 16

// StagingHandle returns the tenant's staging handle, making it on first use.
func (store *GORMWorkflowStore) StagingHandle(ctx context.Context, tenant TenantScope) (string, error) {
	// The row is the one of the production handle.
	if _, err := store.EndpointHandle(ctx, tenant); err != nil {
		return "", err
	}
	db := store.db.WithContext(ctx)
	for range 4 {
		var existing endpointHandleModel
		if err := db.Where("tenant_id = ?", tenant.ID).First(&existing).Error; err != nil {
			return "", fmt.Errorf("read staging handle: %w", err)
		}
		if existing.StagingHandle != nil {
			return *existing.StagingHandle, nil
		}
		drawn, err := mintHandle(stagingHandleLength)
		if err != nil {
			return "", err
		}
		// Of two first requests the one that finds it unset writes it, and the
		// next round reads what either wrote.
		err = db.Model(&endpointHandleModel{}).Where("tenant_id = ? AND staging_handle IS NULL", tenant.ID).
			Update("staging_handle", StagingHandlePrefix+drawn).Error
		if err != nil && !errors.Is(err, gorm.ErrDuplicatedKey) {
			return "", fmt.Errorf("record staging handle: %w", err)
		}
	}
	return "", fmt.Errorf("record staging handle: no unique handle after several attempts")
}

// PreviousPublished is the revision production ran before the one it runs now:
// what going back goes back to. ok is false when there is none, or when history
// no longer has it.
func (store *GORMWorkflowStore) PreviousPublished(ctx context.Context, tenant TenantScope, workflowID string) (version workflow.VersionSummary, publishedAt time.Time, ok bool, err error) {
	if err := tenant.validate(); err != nil {
		return workflow.VersionSummary{}, time.Time{}, false, err
	}
	model, err := store.findWorkflow(ctx, tenant, workflowID)
	if err != nil || model.ActiveVersionID == nil {
		return workflow.VersionSummary{}, time.Time{}, false, err
	}
	db := store.db.WithContext(ctx)
	var event []workflowPublishEventModel
	if err := db.Where("tenant_id = ? AND workflow_id = ? AND action = ? AND version_id <> ?",
		tenant.ID, workflowID, string(workflow.PublishActionPublished), *model.ActiveVersionID).
		Order("created_at DESC, id DESC").Limit(1).Find(&event).Error; err != nil {
		return workflow.VersionSummary{}, time.Time{}, false, fmt.Errorf("read the publish history: %w", err)
	}
	if len(event) == 0 {
		return workflow.VersionSummary{}, time.Time{}, false, nil
	}
	var found []workflowVersionModel
	if err := db.Omit("definition", "diagnostics").
		Where("tenant_id = ? AND workflow_id = ? AND id = ?", tenant.ID, workflowID, event[0].VersionID).
		Limit(1).Find(&found).Error; err != nil {
		return workflow.VersionSummary{}, time.Time{}, false, fmt.Errorf("read the revision published before: %w", err)
	}
	if len(found) == 0 {
		return workflow.VersionSummary{}, time.Time{}, false, nil
	}
	return versionSummary(found[0], model.LatestRevision, *model.ActiveVersionID), event[0].CreatedAt, true, nil
}
