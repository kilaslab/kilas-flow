package handlers

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/api/middleware"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// This file is `GET /workflows/{id}/triggers`: whether the triggers of an active
// workflow that ask another service for work, or wait for it there, get any.

// What a trigger is doing.
const (
	triggerStarting = "starting"
	triggerOK       = "ok"
	triggerWaiting  = "waiting"
	triggerFailing  = "failing"
)

// WorkflowTriggerResource is how one trigger is doing. It names a problem by its
// code alone: the error itself can hold a host, a login and whatever the other
// side wrote, which not everybody who may open the workflow should read.
type WorkflowTriggerResource struct {
	NodeID   string `json:"nodeId" doc:"The trigger node"`
	NodeType string `json:"nodeType"`
	Kind     string `json:"kind" enum:"poll,connection,call" doc:"poll asks the service at intervals; connection holds a subscription open; call waits to be called or for its time, like a webhook or a schedule, and is listed only while the workspace has no runs left for the month"`
	State    string `json:"state" enum:"starting,ok,waiting,failing" doc:"starting: not polled or connected yet. ok: the last poll succeeded, or the connection stands. waiting: no server has taken the connection. That lasts seconds, but longer with problem over_limit, and when the servers have no room or the workspace may not use this node type. failing: it does not work, for the reason problem gives, and is tried again. Every trigger is failing with problem monthly_limit while the workspace has used its runs for the month."`
	// Problem's values are listed in its schema by triggerProblemCode.
	Problem triggerProblemCode `json:"problem,omitempty" doc:"What is wrong. With state ok it is a warning: the trigger works, but not on everything. The error itself is in the server's log."`
	// OwnProblem is what a monthly limit would hide.
	OwnProblem triggerProblemCode `json:"ownProblem,omitempty" doc:"With problem monthly_limit: what else is wrong with this trigger, as far as it is known. It has to be solved as well before the trigger starts runs again. A trigger that polls is looked after about once an hour meanwhile, without taking anything new."`
	Since      *time.Time         `json:"since,omitempty" doc:"When the problem began or, without one, when the connection was opened"`
	LastCheck  *time.Time         `json:"lastCheckAt,omitempty" doc:"When the last poll that succeeded ended. Absent for a connection."`
	NextCheck  *time.Time         `json:"nextCheckAt,omitempty" doc:"When the next poll is due. Absent for a connection, which is tried again by itself: within a minute, or within half an hour for a problem somebody has to solve. With monthly_limit, when the next month begins."`
}

type triggerProblemCode string

// Schema lists the codes, so that generated clients know them.
func (triggerProblemCode) Schema(huma.Registry) *huma.Schema {
	codes := make([]any, 0, len(triggerproblem.Codes))
	for _, code := range triggerproblem.Codes {
		codes = append(codes, string(code))
	}
	return &huma.Schema{Type: huma.TypeString, Enum: codes}
}

type workflowTriggerListOutput struct {
	Body []WorkflowTriggerResource `nullable:"false"`
}

func (handler *Workflows) registerTriggers(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "list-workflow-triggers", Method: http.MethodGet, Path: "/workflows/{id}/triggers",
		Summary: "List how a workflow's triggers are doing", Description: "Returns the state of each trigger of an active workflow that polls a service or holds a connection open: Gmail, IMAP, RabbitMQ, Kafka, a Telegram bot that is polled and the like. A trigger that cannot log in or reach its server says so here. " +
			"Webhooks, schedules and forms wait to be called and are not listed, unless the workspace has used its runs for the month (limits.maxExecutionsPerMonth): then every trigger is, with problem monthly_limit. " +
			"The list is empty while the workflow is inactive.", Tags: []string{"Workflow lifecycle"},
	}, handler.ListTriggers)
}

// WithTriggerStatus gives the handler the store that knows how triggers are
// doing, and how many consuming ones a workspace may have. A nil store lists none.
func (handler *Workflows) WithTriggerStatus(store repository.TriggerStatusReader, consumersPerTenant int) *Workflows {
	handler.triggerStatus, handler.consumersPerTenant = store, consumersPerTenant
	return handler
}

// ListTriggers answers how the triggers of one workflow are doing.
func (handler *Workflows) ListTriggers(ctx context.Context, input *workflowPathInput) (*workflowTriggerListOutput, error) {
	if err := handler.available(false); err != nil {
		return nil, err
	}
	tenant := handler.tenant(ctx)
	stored, err := handler.workflows.Get(ctx, tenant, input.ID)
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	resources := []WorkflowTriggerResource{}
	if !stored.Active {
		return &workflowTriggerListOutput{Body: resources}, nil
	}
	if handler.triggerStatus != nil {
		statuses, err := handler.triggerStatus.TriggerStatuses(ctx, tenant, stored.ID)
		if err != nil {
			return nil, handler.problem(ctx, err)
		}
		for _, status := range statuses {
			resources = append(resources, workflowTriggerResource(status, handler.consumersPerTenant))
		}
	}
	if admitter, ok := handler.waker.(monthAdmitter); ok && stored.ActiveVersion != nil {
		if refused, limited := errors.AsType[*execution.MonthlyLimitError](admitter.AdmitMonth(ctx, tenant.ID)); limited {
			resources = handler.outOfRuns(tenant, stored.ActiveVersion.Document, refused.ResetsAt, resources)
		}
	}
	return &workflowTriggerListOutput{Body: resources}, nil
}

// startedByOthers are the triggers that no monthly limit stops: a person starts the
// first by hand, and a run of another workflow the rest.
var startedByOthers = []string{"kilasflow.manual", nodes.ExecuteWorkflowTriggerType, nodes.ErrorTriggerNodeType}

// outOfRuns lists the triggers that start nothing before the month ends, with what
// else is known to be wrong with those that are asked.
func (handler *Workflows) outOfRuns(tenant repository.TenantScope, document workflow.Document, resetsAt time.Time, asked []WorkflowTriggerResource) []WorkflowTriggerResource {
	resources := []WorkflowTriggerResource{}
	roots := workflow.ReachOf(document, workflow.CatalogFor(handler.catalog, tenant.ID)).Roots
	for _, node := range document.Nodes {
		if !slices.Contains(roots, node.ID) || node.Disabled || slices.Contains(startedByOthers, node.Type) {
			continue
		}
		kind, own := "call", triggerProblemCode("")
		if index := slices.IndexFunc(asked, func(one WorkflowTriggerResource) bool { return one.NodeID == node.ID }); index >= 0 {
			kind, own = asked[index].Kind, asked[index].Problem
			if code := triggerproblem.Code(own); code == triggerproblem.MonthlyLimit || code == triggerproblem.QueueFull {
				own = ""
			}
		}
		resources = append(resources, WorkflowTriggerResource{
			NodeID: node.ID, NodeType: node.Type, Kind: kind, State: triggerFailing,
			Problem: triggerProblemCode(triggerproblem.MonthlyLimit), OwnProblem: own, NextCheck: &resetsAt,
		})
	}
	return resources
}

func workflowTriggerResource(status repository.TriggerStatus, consumersPerTenant int) WorkflowTriggerResource {
	resource := WorkflowTriggerResource{
		NodeID: status.NodeID, NodeType: status.NodeType, Kind: "poll", State: triggerStarting,
		Problem: triggerProblemCode(status.Problem), Since: status.ProblemSince,
	}
	if !status.Consumes {
		resource.LastCheck, resource.NextCheck = status.LastPollAt, status.NextPollAt
		switch {
		case status.Problem != triggerproblem.None:
			resource.State = triggerFailing
		case status.LastPollAt != nil:
			resource.State = triggerOK
		}
		return resource
	}
	resource.Kind = "connection"
	switch {
	case !status.Live:
		// Whoever wrote the rest is gone.
		resource.State, resource.Problem, resource.Since = triggerWaiting, "", nil
		if consumersPerTenant > 0 && status.Place > consumersPerTenant {
			resource.Problem = triggerProblemCode(triggerproblem.OverLimit)
		}
	case status.ConnectedAt != nil:
		resource.State = triggerOK
		if resource.Since == nil {
			resource.Since = status.ConnectedAt
		}
	case status.Problem != triggerproblem.None:
		resource.State = triggerFailing
	}
	return resource
}

// failingTriggers counts the triggers that do not work, for a page of the list.
// The list is worth more than this mark on it, so a count that cannot be read is
// logged and left out.
func (handler *Workflows) failingTriggers(ctx context.Context, tenant repository.TenantScope, page []repository.WorkflowSummary) map[string]int {
	if handler.triggerStatus == nil {
		return nil
	}
	var active []string
	for _, item := range page {
		if item.Active {
			active = append(active, item.ID)
		}
	}
	failing, err := handler.triggerStatus.FailingTriggers(ctx, tenant, active, handler.consumersPerTenant)
	if err != nil {
		slog.WarnContext(ctx, "the state of triggers could not be read for the workflow list",
			slog.String("request_id", middleware.RequestIDFrom(ctx)), slog.String("error", err.Error()))
	}
	return failing
}
