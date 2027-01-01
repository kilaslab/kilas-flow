package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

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

// The two sides of a workflow, as the API names them.
const (
	EnvironmentProduction = "production"
	EnvironmentStaging    = "staging"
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
	// StageRevision puts a revision on staging, in place of the one that is there.
	StageRevision(ctx context.Context, tenant TenantScope, request StageRequest, catalog workflow.Catalog) (StagingState, error)
	// StopStaging takes the workflow off staging. Its choices are kept for the
	// next time.
	StopStaging(ctx context.Context, tenant TenantScope, workflowID string) (StagingState, error)
	// EndpointPart is the part of a document that runs on staging.
	EndpointPart(document workflow.Document, catalog workflow.Catalog) (workflow.Document, error)
	// PreviousPublished is the revision going back goes back to, if there is one.
	PreviousPublished(ctx context.Context, tenant TenantScope, workflowID string) (*workflow.VersionSummary, error)
}

var _ StagingRepository = (*GORMWorkflowStore)(nil)

// ErrNothingToStage refuses a workflow without an API endpoint. Staging serves
// endpoints, and every other trigger runs in production alone.
var ErrNothingToStage = errors.New("the workflow has no API Endpoint node that is switched on")

// workflowIDSize is the size of the columns that hold a workflow's id.
const workflowIDSize = 64

// ErrStagingIDTooLong refuses a workflow that was given an id so long that the
// one of its staging side would not fit.
var ErrStagingIDTooLong = errors.New("this workflow's id is too long for a staging side: duplicate the workflow and use the copy")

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

// StageRevision puts a revision on staging.
//
// It is one transaction that holds the workflow's row, as a publish does: who
// calls meanwhile gets the revision before or this one, whole, and a server that
// stops in between leaves the one before.
func (store *GORMWorkflowStore) StageRevision(ctx context.Context, tenant TenantScope, request StageRequest, catalog workflow.Catalog) (StagingState, error) {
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
			if len(workflow.StagingID(model.ID)) > workflowIDSize {
				return ErrStagingIDTooLong
			}
			side = workflowModel{ID: workflow.StagingID(model.ID), TenantID: tenant.ID, Name: model.Name, StagingOf: &model.ID}
			if err := tx.Create(&side).Error; err != nil {
				return fmt.Errorf("create the staging side: %w", err)
			}
		}
		definition, err := json.Marshal(staged)
		if err != nil {
			return fmt.Errorf("marshal the staging revision: %w", err)
		}
		appended, err := appendVersion(tx, tenant, side, definition, currentDefaults, staged, nil, nil, ActorFrom(ctx))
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
	part, err := store.EndpointPart(version.Document, catalog)
	if err != nil {
		return workflow.Document{}, nil, err
	}
	scope.VersionID, scope.Revision = version.ID, version.Revision
	staged, err := part.ForStaging(scope)
	if err != nil {
		return workflow.Document{}, nil, err
	}
	// Read from what runs, whose endpoints check callers with staging's own
	// credentials. Every other trigger is switched off in it.
	return staged, store.endpointTriggers(staged), nil
}

// EndpointPart is the part of a document that its API endpoints run, with every
// other node switched off. What another trigger starts runs in production alone,
// or the same schedule would do its work twice. ErrNothingToStage is a document
// without an endpoint.
func (store *GORMWorkflowStore) EndpointPart(document workflow.Document, catalog workflow.Catalog) (workflow.Document, error) {
	if store.webhooks == nil {
		return workflow.Document{}, fmt.Errorf("the endpoints of a workflow cannot be read")
	}
	endpoints := store.endpointTriggers(document)
	if len(endpoints) == 0 {
		return workflow.Document{}, ErrNothingToStage
	}
	starts := make([]string, 0, len(endpoints))
	for _, endpoint := range endpoints {
		starts = append(starts, endpoint.NodeID)
	}
	return document.OnlyRunning(workflow.RunsFrom(document, catalog, starts...)), nil
}

func (store *GORMWorkflowStore) endpointTriggers(document workflow.Document) []WebhookTrigger {
	var endpoints []WebhookTrigger
	for _, trigger := range store.webhooks(document) {
		if trigger.Endpoint != nil {
			endpoints = append(endpoints, trigger)
		}
	}
	return endpoints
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

const (
	// StagingHandlePrefix begins every staging handle, so whoever reads an
	// address knows which side it is. No production handle has a hyphen.
	StagingHandlePrefix = "staging-"
	// StagingHandleLength is how many characters follow the prefix.
	StagingHandleLength = 16
)

// IsStagingHandle reports whether a path segment is written like a staging
// handle, whether or not a workspace has it.
func IsStagingHandle(segment string) bool {
	drawn, found := strings.CutPrefix(strings.ToLower(segment), StagingHandlePrefix)
	if !found || len(drawn) != StagingHandleLength {
		return false
	}
	for _, char := range drawn {
		if (char < 'a' || char > 'z') && (char < '2' || char > '7') {
			return false
		}
	}
	return true
}

// StagingHandle returns the tenant's staging handle, making it on first use.
//
// It is 80 random bits, and not made from the production handle, which every
// caller knows: a staging endpoint without authentication is open to whoever
// has its address.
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
		drawn, err := mintHandle(StagingHandleLength)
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

// PreviousPublished is the revision to go back to from the one production runs:
// the last that was published before this one first was, and that history still
// has. It is nil when there is none.
//
// "Before it first was" and not simply "before it", so that going back twice goes
// back two revisions and does not return to the one that was left.
func (store *GORMWorkflowStore) PreviousPublished(ctx context.Context, tenant TenantScope, workflowID string) (*workflow.VersionSummary, error) {
	if err := tenant.validate(); err != nil {
		return nil, err
	}
	model, err := store.findWorkflow(ctx, tenant, workflowID)
	if err != nil {
		return nil, err
	}
	if !model.Active || model.ActiveVersionID == nil {
		return nil, nil
	}
	db := store.db.WithContext(ctx)
	published := func() *gorm.DB {
		return db.Model(&workflowPublishEventModel{}).Where("tenant_id = ? AND workflow_id = ? AND action = ?",
			tenant.ID, workflowID, string(workflow.PublishActionPublished))
	}
	var first []workflowPublishEventModel
	if err := published().Where("version_id = ?", *model.ActiveVersionID).
		Order("created_at ASC, id ASC").Limit(1).Find(&first).Error; err != nil {
		return nil, fmt.Errorf("read the publish history: %w", err)
	}
	if len(first) == 0 {
		return nil, nil
	}
	var before []string
	if err := published().Where("version_id <> ? AND created_at < ?", *model.ActiveVersionID, first[0].CreatedAt).
		Order("created_at DESC, id DESC").Limit(previousPublishedReach).Pluck("version_id", &before).Error; err != nil {
		return nil, fmt.Errorf("read the publish history: %w", err)
	}
	if len(before) == 0 {
		return nil, nil
	}
	var found []workflowVersionModel
	if err := db.Omit("definition", "diagnostics").
		Where("tenant_id = ? AND workflow_id = ? AND id IN ?", tenant.ID, workflowID, before).Find(&found).Error; err != nil {
		return nil, fmt.Errorf("read the revision published before: %w", err)
	}
	for _, id := range before {
		for _, version := range found {
			if version.ID == id {
				summary := versionSummary(version, model.LatestRevision, *model.ActiveVersionID)
				return &summary, nil
			}
		}
	}
	return nil, nil
}

// previousPublishedReach is how many publishes back a revision is looked for that
// history still has.
const previousPublishedReach = 50
