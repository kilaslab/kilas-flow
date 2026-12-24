// Package activation is the one path a workflow is switched on and off by:
// the repository's activation, which pins the latest revision behind the
// catalogue, sub-workflow and quota checks, and the trigger lifecycle around
// it, which tells remote services where to deliver and stops telling them.
//
// The API's activate and deactivate run through it, and so does the
// KilasFlow node, so a workflow switched on from inside another workflow is
// held to exactly the rules a caller of the API is.
package activation

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Triggers runs a workflow's trigger lifecycle hooks around activation.
type Triggers interface {
	Activated(ctx context.Context, tenantID, workflowID string, declared map[string]string) ([]webhook.Notice, error)
	Deactivated(ctx context.Context, tenantID, workflowID string, declared map[string]string)
}

// TriggerError is a trigger that could not register while a workflow was
// activated or a revision published. RolledBack says whether that was taken
// back again, as it must be: a workflow whose triggers half-registered looks
// like it is listening and is not.
type TriggerError struct {
	Err        error
	RolledBack bool
	// RollbackErr is why the rollback failed, when it did.
	RollbackErr error
}

func (failure *TriggerError) Error() string {
	if !failure.RolledBack {
		return fmt.Sprintf("a trigger could not register and the workflow could not be rolled back: %v", failure.Err)
	}
	return failure.Err.Error()
}

func (failure *TriggerError) Unwrap() error { return failure.Err }

// Manager activates and deactivates a tenant's workflows.
type Manager struct {
	workflows repository.WorkflowRepository
	catalog   workflow.Catalog
	// triggers is optional: without it a workflow still activates and routes,
	// it simply never tells a remote service where to deliver.
	triggers Triggers
	advisor  Advisor
}

// Advisor reads the revision a workflow was just switched to and names the
// steps in it that cannot work as they are set, such as a value its data table
// refuses. It only speaks: the workflow runs either way, because the table can
// be put right without touching the workflow, and an advisor that cannot tell
// says nothing.
type Advisor func(ctx context.Context, tenantID string, document workflow.Document) []webhook.Notice

// advisorDeadline bounds what an activation waits for advice.
const advisorDeadline = 5 * time.Second

// WithAdvisor adds an advisor's notices to those of the triggers. It may be nil.
func (manager *Manager) WithAdvisor(advisor Advisor) *Manager {
	manager.advisor = advisor
	return manager
}

// advised is the notices of a switch that worked: the triggers', then the
// advisor's about the revision that now runs.
func (manager *Manager) advised(ctx context.Context, tenant repository.TenantScope, stored workflow.StoredWorkflow, notices []webhook.Notice) []webhook.Notice {
	if manager.advisor == nil || stored.ActiveVersion == nil {
		return notices
	}
	ctx, cancel := context.WithTimeout(ctx, advisorDeadline)
	defer cancel()
	return append(notices, manager.advisor(ctx, tenant.ID, stored.ActiveVersion.Document)...)
}

// New composes a Manager. triggers may be nil.
func New(workflows repository.WorkflowRepository, catalog workflow.Catalog, triggers Triggers) *Manager {
	return &Manager{workflows: workflows, catalog: catalog, triggers: triggers}
}

// ErrUnavailable reports a Manager composed without a workflow store or a
// catalogue.
var ErrUnavailable = errors.New("workflow activation is not available")

// Activate pins the workflow's latest revision and registers its triggers.
//
// The hooks run after the commit, never inside it: a remote call can block
// for seconds against somebody else's API while holding a row lock, and it
// cannot be rolled back. When one fails the workflow is deactivated again and
// a *TriggerError says so.
func (manager *Manager) Activate(ctx context.Context, tenant repository.TenantScope, workflowID string) (workflow.StoredWorkflow, []webhook.Notice, error) {
	if manager == nil || manager.workflows == nil || manager.catalog == nil {
		return workflow.StoredWorkflow{}, nil, ErrUnavailable
	}
	stored, err := manager.workflows.Activate(ctx, tenant, workflowID, workflow.CatalogFor(manager.catalog, tenant.ID))
	if err != nil {
		return workflow.StoredWorkflow{}, nil, err
	}
	return manager.register(ctx, tenant, stored)
}

// ActivateRevision is Activate for a caller that was checked against one
// revision: it pins that one, or answers repository.ErrRevisionChanged when it
// is no longer the latest.
func (manager *Manager) ActivateRevision(ctx context.Context, tenant repository.TenantScope, workflowID, versionID string) (workflow.StoredWorkflow, []webhook.Notice, error) {
	if manager == nil || manager.workflows == nil || manager.catalog == nil {
		return workflow.StoredWorkflow{}, nil, ErrUnavailable
	}
	stored, err := manager.workflows.ActivateRevision(ctx, tenant, workflowID, versionID, workflow.CatalogFor(manager.catalog, tenant.ID))
	if err != nil {
		return workflow.StoredWorkflow{}, nil, err
	}
	return manager.register(ctx, tenant, stored)
}

// register runs the trigger hooks of a workflow that was just activated, and
// switches it off again when one fails.
func (manager *Manager) register(ctx context.Context, tenant repository.TenantScope, stored workflow.StoredWorkflow) (workflow.StoredWorkflow, []webhook.Notice, error) {
	if manager.triggers == nil {
		return stored, manager.advised(ctx, tenant, stored, nil), nil
	}
	notices, err := manager.triggers.Activated(ctx, tenant.ID, stored.ID, manager.LifecycleIDs())
	if err != nil {
		_, rollbackErr := manager.workflows.Deactivate(ctx, tenant, stored.ID)
		return workflow.StoredWorkflow{}, nil, &TriggerError{Err: err, RolledBack: rollbackErr == nil, RollbackErr: rollbackErr}
	}
	return stored, manager.advised(ctx, tenant, stored, notices), nil
}

// Publish pins a named revision, usually an older one, and registers its
// triggers. A revision can hold a trigger the running one does not, and a
// remote service delivers nothing until it has been told where to.
//
// The hooks run after the commit, as Activate's do. When one fails, the
// revision that was running is pinned again, so that a workflow in use is not
// switched off by a publish that did not work out. A workflow that was not
// running another revision is deactivated. Either way a *TriggerError says so.
func (manager *Manager) Publish(ctx context.Context, tenant repository.TenantScope, workflowID, versionID, reason string) (workflow.StoredWorkflow, []webhook.Notice, error) {
	if manager == nil || manager.workflows == nil || manager.catalog == nil {
		return workflow.StoredWorkflow{}, nil, ErrUnavailable
	}
	if manager.triggers == nil {
		stored, err := manager.workflows.PublishVersion(ctx, tenant, workflowID, versionID, workflow.CatalogFor(manager.catalog, tenant.ID), reason)
		if err != nil {
			return workflow.StoredWorkflow{}, nil, err
		}
		return stored, manager.advised(ctx, tenant, stored, nil), nil
	}
	before, err := manager.workflows.Get(ctx, tenant, workflowID)
	if err != nil {
		return workflow.StoredWorkflow{}, nil, err
	}
	stored, err := manager.workflows.PublishVersion(ctx, tenant, workflowID, versionID, workflow.CatalogFor(manager.catalog, tenant.ID), reason)
	if err != nil {
		return workflow.StoredWorkflow{}, nil, err
	}
	notices, err := manager.triggers.Activated(ctx, tenant.ID, stored.ID, manager.LifecycleIDs())
	if err != nil {
		rollbackErr := manager.unpublish(ctx, tenant, before, versionID)
		return workflow.StoredWorkflow{}, nil, &TriggerError{Err: err, RolledBack: rollbackErr == nil, RollbackErr: rollbackErr}
	}
	return stored, manager.advised(ctx, tenant, stored, notices), nil
}

// unpublish takes back a revision whose triggers could not register: to the
// revision that ran before it, or to inactive when there was none. A revision
// that no longer compiles cannot be pinned again, and then inactive is what is
// left.
func (manager *Manager) unpublish(ctx context.Context, tenant repository.TenantScope, before workflow.StoredWorkflow, versionID string) error {
	if before.Active && before.ActiveVersion != nil && before.ActiveVersion.ID != versionID {
		if _, err := manager.workflows.PublishVersion(ctx, tenant, before.ID, before.ActiveVersion.ID, workflow.CatalogFor(manager.catalog, tenant.ID), republishedReason); err == nil {
			// A trigger both revisions share may just have been registered the
			// other one's way. The revision was running before this, so a
			// service that is still refusing does not switch it off now.
			_, _ = manager.triggers.Activated(ctx, tenant.ID, before.ID, manager.LifecycleIDs())
			return nil
		}
	}
	_, err := manager.workflows.Deactivate(ctx, tenant, before.ID)
	return err
}

// republishedReason is what the publish history says beside the revision that
// was pinned again.
const republishedReason = "a trigger of the other version could not register"

// Deactivate unregisters the workflow's triggers and unpins it. It is
// idempotent and keeps the previously pinned revision.
//
// Unregistering runs before the bindings are dropped, because a hook needs
// the route to tell the service which registration to remove.
func (manager *Manager) Deactivate(ctx context.Context, tenant repository.TenantScope, workflowID string) (workflow.StoredWorkflow, error) {
	if manager == nil || manager.workflows == nil {
		return workflow.StoredWorkflow{}, ErrUnavailable
	}
	if manager.triggers != nil {
		manager.triggers.Deactivated(ctx, tenant.ID, workflowID, manager.LifecycleIDs())
	}
	return manager.workflows.Deactivate(ctx, tenant, workflowID)
}

// LifecycleIDs maps a trigger node type to the lifecycle hook it declares, read
// from the catalogue so no node type name appears here.
func (manager *Manager) LifecycleIDs() map[string]string {
	declared := map[string]string{}
	lister, ok := manager.catalog.(interface{ List() []node.Definition })
	if !ok {
		return declared
	}
	for _, definition := range lister.List() {
		if definition.LifecycleID != "" {
			declared[definition.Type] = definition.LifecycleID
		}
	}
	return declared
}

// The engine's half: the KilasFlow node lists, reads and switches workflows
// through the same Manager.
var _ engine.WorkflowManager = (*Manager)(nil)

// ListWorkflows lists one page of the tenant's workflow summaries.
func (manager *Manager) ListWorkflows(ctx context.Context, tenant repository.TenantScope, filter repository.WorkflowFilter) (repository.WorkflowSummaryPage, error) {
	if manager == nil || manager.workflows == nil {
		return repository.WorkflowSummaryPage{}, ErrUnavailable
	}
	return manager.workflows.ListSummaries(ctx, tenant, filter)
}

// GetWorkflow reads one of the tenant's workflows with its latest revision.
func (manager *Manager) GetWorkflow(ctx context.Context, tenant repository.TenantScope, workflowID string) (workflow.StoredWorkflow, error) {
	if manager == nil || manager.workflows == nil {
		return workflow.StoredWorkflow{}, ErrUnavailable
	}
	return manager.workflows.Get(ctx, tenant, workflowID)
}

// ActivateWorkflow is Activate with its notices as sentences.
func (manager *Manager) ActivateWorkflow(ctx context.Context, tenant repository.TenantScope, workflowID string) (engine.WorkflowActivation, error) {
	stored, notices, err := manager.Activate(ctx, tenant, workflowID)
	if err != nil {
		return engine.WorkflowActivation{}, err
	}
	activation := engine.WorkflowActivation{Workflow: stored}
	for _, notice := range notices {
		activation.Notices = append(activation.Notices, notice.Message)
	}
	return activation, nil
}

// DeactivateWorkflow is Deactivate.
func (manager *Manager) DeactivateWorkflow(ctx context.Context, tenant repository.TenantScope, workflowID string) (workflow.StoredWorkflow, error) {
	return manager.Deactivate(ctx, tenant, workflowID)
}
