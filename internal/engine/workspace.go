package engine

import (
	"context"
	"errors"
	"fmt"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// This file is what the KilasFlow node reaches: the workflows and executions
// of the one tenant its run belongs to, read and changed through the same
// stores and the same activation path the API uses, with no HTTP call back to
// this server and no credential.
//
// The tenant is bound here, by the runtime, from the execution record the run
// was claimed with. An executor is handed a Workspace whose methods take no
// tenant, so no parameter, expression or item a workflow controls can name
// another tenant's workflow or execution: every read and write below is
// scoped to the tenant the record says, and an id from another tenant reads
// as not found, exactly as a missing id does.
//
// What a confined API caller (an embed session, a scoped API key) may put in
// a document that uses the node is decided where documents are checked, in
// nodes.ConfinedWorkspaceIssues; a run itself carries no caller.

// ErrWorkspaceUnavailable reports a server composed without the stores the
// KilasFlow node needs.
var ErrWorkspaceUnavailable = errors.New("this server does not let a workflow manage its workspace")

// ErrExecutionUnfinished reports a delete of an execution that has not
// finished, which is refused as the API refuses it: deleting queued, running
// or waiting work would be a cancellation nobody recorded.
var ErrExecutionUnfinished = errors.New("the execution has not finished")

// WorkflowActivation is what activating a workflow did.
type WorkflowActivation struct {
	Workflow workflow.StoredWorkflow
	// Notices are what activation could not do for the user, one sentence
	// each, such as a URL to paste into another service's console.
	Notices []string
}

// WorkflowManager lists, reads, activates and deactivates a tenant's
// workflows. Activation goes through the trigger lifecycle exactly as the
// API's activate and deactivate do; see internal/activation.
type WorkflowManager interface {
	ListWorkflows(ctx context.Context, tenant repository.TenantScope, filter repository.WorkflowFilter) (repository.WorkflowSummaryPage, error)
	GetWorkflow(ctx context.Context, tenant repository.TenantScope, workflowID string) (workflow.StoredWorkflow, error)
	ActivateWorkflow(ctx context.Context, tenant repository.TenantScope, workflowID string) (WorkflowActivation, error)
	DeactivateWorkflow(ctx context.Context, tenant repository.TenantScope, workflowID string) (workflow.StoredWorkflow, error)
}

// Workspace is the tenant a run belongs to, as the KilasFlow node sees it.
// Every method is already scoped to that tenant.
type Workspace interface {
	ListWorkflows(ctx context.Context, filter repository.WorkflowFilter) (repository.WorkflowSummaryPage, error)
	GetWorkflow(ctx context.Context, workflowID string) (workflow.StoredWorkflow, error)
	ActivateWorkflow(ctx context.Context, workflowID string) (WorkflowActivation, error)
	DeactivateWorkflow(ctx context.Context, workflowID string) (workflow.StoredWorkflow, error)
	ListExecutions(ctx context.Context, filter repository.ExecutionFilter) (repository.ExecutionPage, error)
	GetExecution(ctx context.Context, executionID string) (execution.Record, error)
	// GetExecutionHead is GetExecution without the data of the run and of its
	// nodes, which can be large.
	GetExecutionHead(ctx context.Context, executionID string) (execution.Record, error)
	DeleteExecution(ctx context.Context, executionID string) error
}

// executionHistory is the listing half of the execution store, which the
// engine's own ExecutionStore does not need for running work.
type executionHistory interface {
	List(ctx context.Context, tenant repository.TenantScope, filter repository.ExecutionFilter) (repository.ExecutionPage, error)
}

// finishedExecutionDeleter is the delete the API's DELETE /executions/{id}
// uses: the rows the retention sweep removes, and the payloads beside them.
type finishedExecutionDeleter interface {
	DeleteFinished(ctx context.Context, tenant repository.TenantScope, executionID string, discard func(tenantID, executionID string) error) error
}

// tenantWorkspace binds a Workspace to the tenant of one execution.
type tenantWorkspace struct {
	service *Service
	tenant  repository.TenantScope
	// workflowID and executionID name the run acting, for the audit trail
	// of an activation or a deactivation.
	workflowID  string
	executionID string
}

// workspaceFor is the Workspace a run of this record acts on, or nil when the
// service was composed without a workflow manager.
func (service *Service) workspaceFor(record execution.Record) Workspace {
	if service.workflowManager == nil || record.TenantID == "" {
		return nil
	}
	return &tenantWorkspace{
		service: service, tenant: repository.TenantScope{ID: record.TenantID},
		workflowID: record.WorkflowID, executionID: record.ID,
	}
}

// actor attributes a lifecycle change to the run that made it, so a workflow
// that another workflow switched off says so in its publish history.
func (workspace *tenantWorkspace) actor(ctx context.Context) context.Context {
	return repository.WithActor(ctx, repository.Actor{
		Kind:  repository.ActorKindWorkflow,
		Label: fmt.Sprintf("workflow %s (execution %s)", workspace.workflowID, workspace.executionID),
	})
}

func (workspace *tenantWorkspace) ListWorkflows(ctx context.Context, filter repository.WorkflowFilter) (repository.WorkflowSummaryPage, error) {
	return workspace.service.workflowManager.ListWorkflows(ctx, workspace.tenant, filter)
}

func (workspace *tenantWorkspace) GetWorkflow(ctx context.Context, workflowID string) (workflow.StoredWorkflow, error) {
	return workspace.service.workflowManager.GetWorkflow(ctx, workspace.tenant, workflowID)
}

func (workspace *tenantWorkspace) ActivateWorkflow(ctx context.Context, workflowID string) (WorkflowActivation, error) {
	return workspace.service.workflowManager.ActivateWorkflow(workspace.actor(ctx), workspace.tenant, workflowID)
}

// DeactivateWorkflow switches a workflow off, its own included. A run that
// switches off its own workflow carries on: the run holds the revision it was
// claimed with, and deactivation only stops new runs from starting (and
// unregisters the triggers that would start them).
func (workspace *tenantWorkspace) DeactivateWorkflow(ctx context.Context, workflowID string) (workflow.StoredWorkflow, error) {
	return workspace.service.workflowManager.DeactivateWorkflow(workspace.actor(ctx), workspace.tenant, workflowID)
}

func (workspace *tenantWorkspace) ListExecutions(ctx context.Context, filter repository.ExecutionFilter) (repository.ExecutionPage, error) {
	history, ok := workspace.service.executions.(executionHistory)
	if !ok {
		return repository.ExecutionPage{}, ErrWorkspaceUnavailable
	}
	workspace.service.CatchUp(ctx, workspace.tenant.ID)
	return history.List(ctx, workspace.tenant, filter)
}

func (workspace *tenantWorkspace) GetExecution(ctx context.Context, executionID string) (execution.Record, error) {
	record, done, err := workspace.service.GetDecoded(ctx, workspace.tenant, executionID)
	if err != nil {
		return execution.Record{}, err
	}
	done()
	return record, nil
}

// GetExecutionHead reads an execution without its data.
func (workspace *tenantWorkspace) GetExecutionHead(ctx context.Context, executionID string) (execution.Record, error) {
	return workspace.service.GetHead(ctx, workspace.tenant, executionID)
}

// DeleteExecution removes one finished execution the way DELETE
// /executions/{id} does: read under the tenant first, refused unless it has
// finished, then its rows and stored payloads, then its live event buffer.
// The run's own execution, and every run still on its call chain, is running,
// so it is refused here and by the delete statement itself.
func (workspace *tenantWorkspace) DeleteExecution(ctx context.Context, executionID string) error {
	deleter, ok := workspace.service.executions.(finishedExecutionDeleter)
	if !ok {
		return ErrWorkspaceUnavailable
	}
	record, err := workspace.service.GetHead(ctx, workspace.tenant, executionID)
	if err != nil {
		return err
	}
	if !executionFinished(record.Status) {
		return fmt.Errorf("%w: it is still %s; cancel it, and wait for it to stop, before deleting it", ErrExecutionUnfinished, record.Status)
	}
	if err := deleter.DeleteFinished(ctx, workspace.tenant, record.ID, workspace.service.DiscardBinaries); err != nil {
		if errors.Is(err, repository.ErrExecutionActive) {
			return fmt.Errorf("%w: it started again before it could be deleted", ErrExecutionUnfinished)
		}
		return err
	}
	if workspace.service.events != nil {
		workspace.service.events.Forget(workspace.tenant.ID, record.ID)
	}
	return nil
}

// executionFinished is the set of statuses the API lets a caller delete.
func executionFinished(status execution.Status) bool {
	switch status {
	case execution.StatusSucceeded, execution.StatusFailed, execution.StatusCancelled:
		return true
	default:
		return false
	}
}
