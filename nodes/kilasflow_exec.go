package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/activation"
	"github.com/kilaslab/kilas-flow/internal/chatfiles"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// executeKilasFlow runs the operation once for each item, with that item's
// parameters resolved, against the workspace the runtime bound to this run.
func executeKilasFlow(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if !request.Execution.Staging.Allows(workflow.StagingSharesWorkspace) {
		return nil, fmt.Errorf("node %q: %w", ir.Name, &workflow.StagingRefusal{Kind: workflow.StagingShared, ID: "the workspace it runs in"})
	}
	if request.Workspace == nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, engine.ErrWorkspaceUnavailable)
	}
	return chatItems(ctx, ir, input, request, func(resolved workflow.IRNode, item workflow.Item) ([]workflow.Item, error) {
		call := &kilasFlowCall{ctx: ctx, ir: resolved, workspace: request.Workspace}
		produced, err := call.run()
		if err != nil {
			return nil, err
		}
		for index := range produced {
			produced[index].Paired = item.Paired
		}
		return produced, nil
	})
}

// kilasFlowCall is one item's work.
type kilasFlowCall struct {
	ctx       context.Context
	ir        workflow.IRNode
	workspace engine.Workspace
}

func (call *kilasFlowCall) run() ([]workflow.Item, error) {
	if err := call.ctx.Err(); err != nil {
		return nil, err
	}
	resource, operation := chatOperation(call.ir, KilasFlowDefaultResource, KilasFlowOperationGetAll)
	if !KilasFlowSupports(resource, operation) {
		return nil, unsupportedChatOperation(call.ir, "KilasFlow", resource, operation)
	}
	switch resource + "." + operation {
	case "workflow.getAll":
		return call.listWorkflows()
	case "workflow.get":
		return call.workflowItem(func(id string) (workflow.StoredWorkflow, []string, error) {
			stored, err := call.workspace.GetWorkflow(call.ctx, id)
			return stored, nil, err
		})
	case "workflow.activate":
		return call.workflowItem(func(id string) (workflow.StoredWorkflow, []string, error) {
			activated, err := call.workspace.ActivateWorkflow(call.ctx, id)
			return activated.Workflow, activated.Notices, err
		})
	case "workflow.deactivate":
		return call.workflowItem(func(id string) (workflow.StoredWorkflow, []string, error) {
			stored, err := call.workspace.DeactivateWorkflow(call.ctx, id)
			return stored, nil, err
		})
	case "execution.getAll":
		return call.listExecutions()
	case "execution.get":
		return call.getExecution()
	case "execution.delete":
		return call.deleteExecution()
	}
	return nil, unsupportedChatOperation(call.ir, "KilasFlow", resource, operation)
}

// --- Workflows ----------------------------------------------------------------

// workflowID reads the Workflow locator: from the list or by ID.
func (call *kilasFlowCall) workflowID() (string, error) {
	raw := call.ir.Parameters["workflowId"]
	value := raw
	if locator, ok := property.ReadLocator(raw); ok {
		value = locator.Value
	}
	id := strings.TrimSpace(textValue(value, ""))
	if id == "" {
		return "", fmt.Errorf("node %q: choose the workflow to act on", call.ir.Name)
	}
	return id, nil
}

func (call *kilasFlowCall) workflowItem(act func(id string) (workflow.StoredWorkflow, []string, error)) ([]workflow.Item, error) {
	id, err := call.workflowID()
	if err != nil {
		return nil, err
	}
	stored, notices, err := act(id)
	if err != nil {
		return nil, call.workflowProblem(id, err)
	}
	object := kilasFlowWorkflowObject(stored)
	if notices != nil {
		list := make([]any, 0, len(notices))
		for _, notice := range notices {
			list = append(list, notice)
		}
		object["notices"] = list
	}
	return []workflow.Item{{JSON: object}}, nil
}

// workflowProblem names a refusal in words that say nothing about any other
// workspace: an id that is another tenant's reads as one that does not exist.
func (call *kilasFlowCall) workflowProblem(id string, err error) error {
	var triggerErr *activation.TriggerError
	switch {
	case errors.Is(err, repository.ErrNotFound):
		return fmt.Errorf("node %q: workflow %q was not found in this workspace", call.ir.Name, truncateUTF8(id, 80))
	case errors.As(err, &triggerErr):
		if triggerErr.RolledBack {
			return fmt.Errorf("node %q: workflow %q was not activated, because a trigger could not register: %v", call.ir.Name, id, triggerErr.Err)
		}
		return fmt.Errorf("node %q: workflow %q: %w", call.ir.Name, id, err)
	default:
		return fmt.Errorf("node %q: workflow %q: %w", call.ir.Name, id, err)
	}
}

func (call *kilasFlowCall) listWorkflows() ([]workflow.Item, error) {
	filters := mapValue(call.ir.Parameters["filters"])
	filter := repository.WorkflowFilter{Name: textValue(filters["name"], "")}
	if raw, present := filters["activeWorkflows"]; present && raw != nil {
		active := boolParameter(raw, true)
		filter.Active = &active
	}
	for _, tag := range strings.Split(textValue(filters["tags"], ""), ",") {
		if tag = strings.TrimSpace(tag); tag != "" {
			filter.Tags = append(filter.Tags, tag)
		}
	}
	want, returnAll := call.wanted()
	items := []workflow.Item{}
	for {
		filter.Limit = repository.MaxWorkflowPageSize
		page, err := call.workspace.ListWorkflows(call.ctx, filter)
		if err != nil {
			return nil, fmt.Errorf("node %q: list workflows: %w", call.ir.Name, err)
		}
		for _, summary := range page.Workflows {
			if !returnAll && len(items) == want {
				return items, nil
			}
			if returnAll && len(items) == KilasFlowMaxItems {
				return nil, call.tooMany("workflows")
			}
			// The whole workflow, as n8n's listing returns it: a template
			// that backs every workflow up reads its nodes from here.
			stored, err := call.workspace.GetWorkflow(call.ctx, summary.ID)
			if errors.Is(err, repository.ErrNotFound) {
				// Deleted between the page and the read.
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("node %q: read workflow %q: %w", call.ir.Name, summary.ID, err)
			}
			items = append(items, workflow.Item{JSON: kilasFlowWorkflowObject(stored)})
		}
		if page.NextCursor == "" {
			return items, nil
		}
		filter.Cursor = page.NextCursor
	}
}

// wanted reads Return All and Limit: how many to return, or every match.
func (call *kilasFlowCall) wanted() (int, bool) {
	if boolParameter(call.ir.Parameters["returnAll"], false) {
		return 0, true
	}
	limit := int(numberValue(call.ir.Parameters["limit"]))
	if _, set := call.ir.Parameters["limit"]; !set {
		limit = kilasFlowDefaultLimit
	}
	return min(max(limit, 1), KilasFlowMaxLimit), false
}

func (call *kilasFlowCall) tooMany(what string) error {
	return fmt.Errorf("node %q: more than %d %s match, the most Return all returns; narrow the filters, or turn Return all off and set a limit",
		call.ir.Name, KilasFlowMaxItems, what)
}

// kilasFlowWorkflowObject is a workflow as the node outputs it: its identity
// and state, and its latest revision's graph.
func kilasFlowWorkflowObject(stored workflow.StoredWorkflow) map[string]any {
	document := stored.LatestVersion.Document
	object := map[string]any{
		"id":             stored.ID,
		"name":           stored.Name,
		"active":         stored.Active,
		"tags":           kilasFlowStrings(document.Tags),
		"latestRevision": float64(stored.LatestVersion.Revision),
		"createdAt":      kilasFlowTime(stored.CreatedAt),
		"updatedAt":      kilasFlowTime(stored.UpdatedAt),
		"nodes":          kilasFlowTree(document.Nodes),
		"connections":    kilasFlowTree(document.Connections),
		"settings":       kilasFlowTree(document.Settings),
	}
	if stored.ActiveVersion != nil {
		object["activeRevision"] = float64(stored.ActiveVersion.Revision)
	}
	if len(stored.Metadata) > 0 {
		metadata := make(map[string]any, len(stored.Metadata))
		for key, value := range stored.Metadata {
			metadata[key] = value
		}
		object["metadata"] = metadata
	}
	return object
}

// --- Executions ---------------------------------------------------------------

func (call *kilasFlowCall) executionID() (string, error) {
	id := strings.TrimSpace(textValue(call.ir.Parameters["executionId"], ""))
	if id == "" {
		return "", fmt.Errorf("node %q: set the execution ID", call.ir.Name)
	}
	return id, nil
}

func (call *kilasFlowCall) executionProblem(id string, err error) error {
	switch {
	case errors.Is(err, repository.ErrNotFound):
		return fmt.Errorf("node %q: execution %q was not found in this workspace", call.ir.Name, truncateUTF8(id, 80))
	case errors.Is(err, engine.ErrExecutionUnfinished):
		return fmt.Errorf("node %q: execution %q: %w", call.ir.Name, id, err)
	default:
		return fmt.Errorf("node %q: execution %q: %w", call.ir.Name, id, err)
	}
}

func (call *kilasFlowCall) includeData() bool {
	return boolParameter(mapValue(call.ir.Parameters["options"])["includeData"], false)
}

func (call *kilasFlowCall) getExecution() ([]workflow.Item, error) {
	id, err := call.executionID()
	if err != nil {
		return nil, err
	}
	read := call.workspace.GetExecutionHead
	if call.includeData() {
		read = call.workspace.GetExecution
	}
	record, err := read(call.ctx, id)
	if err != nil {
		return nil, call.executionProblem(id, err)
	}
	return []workflow.Item{{JSON: kilasFlowExecutionObject(record, call.includeData())}}, nil
}

func (call *kilasFlowCall) deleteExecution() ([]workflow.Item, error) {
	id, err := call.executionID()
	if err != nil {
		return nil, err
	}
	record, err := call.workspace.GetExecutionHead(call.ctx, id)
	if err != nil {
		return nil, call.executionProblem(id, err)
	}
	if err := call.workspace.DeleteExecution(call.ctx, id); err != nil {
		return nil, call.executionProblem(id, err)
	}
	object := kilasFlowExecutionObject(record, false)
	object["deleted"] = true
	return []workflow.Item{{JSON: object}}, nil
}

func (call *kilasFlowCall) listExecutions() ([]workflow.Item, error) {
	filters := mapValue(call.ir.Parameters["filters"])
	filter := repository.ExecutionFilter{WorkflowID: strings.TrimSpace(textValue(filters["workflowId"], ""))}
	if locator, ok := property.ReadLocator(filters["workflowId"]); ok {
		filter.WorkflowID = strings.TrimSpace(textValue(locator.Value, ""))
	}
	if status := strings.TrimSpace(textValue(filters["status"], "")); status != "" {
		statuses, known := kilasFlowStatuses[status]
		if !known {
			return nil, fmt.Errorf("node %q: status filter %q is not one this node runs: use success, error, waiting, running, queued or cancelled",
				call.ir.Name, truncateUTF8(status, 40))
		}
		for _, value := range statuses {
			filter.Statuses = append(filter.Statuses, execution.Status(value))
		}
	}
	includeData := call.includeData()
	want, returnAll := call.wanted()
	items := []workflow.Item{}
	for {
		filter.Limit = repository.MaxExecutionPageSize
		page, err := call.workspace.ListExecutions(call.ctx, filter)
		if err != nil {
			return nil, fmt.Errorf("node %q: list executions: %w", call.ir.Name, err)
		}
		for _, record := range page.Records {
			if !returnAll && len(items) == want {
				return items, nil
			}
			if returnAll && len(items) == KilasFlowMaxItems {
				return nil, call.tooMany("executions")
			}
			if includeData {
				// A listing carries no trace; the detail is read per run.
				full, err := call.workspace.GetExecution(call.ctx, record.ID)
				if errors.Is(err, repository.ErrNotFound) {
					continue
				}
				if err != nil {
					return nil, call.executionProblem(record.ID, err)
				}
				record = full
			}
			items = append(items, workflow.Item{JSON: kilasFlowExecutionObject(record, includeData)})
		}
		if page.NextCursor == "" {
			return items, nil
		}
		filter.Cursor = page.NextCursor
	}
}

// kilasFlowExecutionObject is an execution as the node outputs it, with its
// run data when includeData is set.
func kilasFlowExecutionObject(record execution.Record, includeData bool) map[string]any {
	object := map[string]any{
		"id":                record.ID,
		"workflowId":        record.WorkflowID,
		"workflowVersionId": record.WorkflowVersionID,
		"status":            string(record.Status),
		"finished":          kilasFlowFinished(record.Status),
		"mode":              string(record.Trigger),
		"startedAt":         kilasFlowTime(record.StartedAt),
	}
	if record.FinishedAt != nil {
		object["finishedAt"] = kilasFlowTime(*record.FinishedAt)
	}
	if record.ParentExecutionID != "" {
		object["parentExecutionId"] = record.ParentExecutionID
	}
	if record.RetryOf != "" {
		object["retryOf"] = record.RetryOf
	}
	if len(record.CustomData) > 0 {
		customData := make(map[string]any, len(record.CustomData))
		for key, value := range record.CustomData {
			customData[key] = value
		}
		object["customData"] = customData
	}
	if !includeData {
		return object
	}
	data := map[string]any{"input": kilasFlowRaw(chatfiles.Strip(record.Input)), "output": kilasFlowRaw(record.Output), "error": kilasFlowRaw(record.Error)}
	runs := make([]any, 0, len(record.NodeRuns))
	for _, run := range record.NodeRuns {
		entry := map[string]any{
			"nodeId": run.NodeID, "status": string(run.Status), "runIndex": float64(run.RunIndex), "attempt": float64(run.Attempt),
			"startedAt": kilasFlowTime(run.StartedAt), "input": kilasFlowRaw(run.Input), "output": kilasFlowRaw(run.Output), "error": kilasFlowRaw(run.Error),
		}
		if run.FinishedAt != nil {
			entry["finishedAt"] = kilasFlowTime(*run.FinishedAt)
		}
		runs = append(runs, entry)
	}
	data["nodeRuns"] = runs
	object["data"] = data
	return object
}

// kilasFlowFinished reports a status no run leaves again.
func kilasFlowFinished(status execution.Status) bool {
	switch status {
	case execution.StatusSucceeded, execution.StatusFailed, execution.StatusCancelled:
		return true
	}
	return false
}

// --- Values -------------------------------------------------------------------

func kilasFlowTime(at time.Time) string {
	return at.UTC().Format(time.RFC3339Nano)
}

func kilasFlowStrings(values []string) []any {
	list := make([]any, 0, len(values))
	for _, value := range values {
		list = append(list, value)
	}
	return list
}

// kilasFlowTree is a value as an item holds it: JSON's own maps, lists, strings,
// numbers and booleans.
func kilasFlowTree(value any) any {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	return kilasFlowRaw(encoded)
}

// kilasFlowRaw decodes stored JSON into an item's value, nil when there is none.
func kilasFlowRaw(raw []byte) any {
	if len(raw) == 0 {
		return nil
	}
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil
	}
	return decoded
}
