package nodes_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// fakeWorkspace is one tenant's workflows and executions, served two to a
// page so every listing pages.
type fakeWorkspace struct {
	workflows  []workflow.StoredWorkflow
	executions []execution.Record

	workflowFilters  []repository.WorkflowFilter
	executionFilters []repository.ExecutionFilter
	activated        []string
	deactivated      []string
	deleted          []string
	notices          []string
	deleteErr        error
}

const fakePageSize = 2

func page(cursor string, total int) (int, int, string) {
	start, _ := strconv.Atoi(cursor)
	end := min(start+fakePageSize, total)
	next := ""
	if end < total {
		next = strconv.Itoa(end)
	}
	return start, end, next
}

func (fake *fakeWorkspace) ListWorkflows(_ context.Context, filter repository.WorkflowFilter) (repository.WorkflowSummaryPage, error) {
	fake.workflowFilters = append(fake.workflowFilters, filter)
	matching := []workflow.StoredWorkflow{}
	for _, stored := range fake.workflows {
		if filter.Active != nil && stored.Active != *filter.Active {
			continue
		}
		if filter.Name != "" && !strings.Contains(strings.ToLower(stored.Name), strings.ToLower(filter.Name)) {
			continue
		}
		every := true
		for _, tag := range filter.Tags {
			found := false
			for _, held := range stored.LatestVersion.Document.Tags {
				found = found || strings.EqualFold(held, tag)
			}
			every = every && found
		}
		if every {
			matching = append(matching, stored)
		}
	}
	start, end, next := page(filter.Cursor, len(matching))
	result := repository.WorkflowSummaryPage{NextCursor: next}
	for _, stored := range matching[start:end] {
		result.Workflows = append(result.Workflows, repository.WorkflowSummary{ID: stored.ID, Name: stored.Name, Active: stored.Active})
	}
	return result, nil
}

func (fake *fakeWorkspace) find(id string) (int, error) {
	for index, stored := range fake.workflows {
		if stored.ID == id {
			return index, nil
		}
	}
	return 0, repository.ErrNotFound
}

func (fake *fakeWorkspace) GetWorkflow(_ context.Context, id string) (workflow.StoredWorkflow, error) {
	index, err := fake.find(id)
	if err != nil {
		return workflow.StoredWorkflow{}, err
	}
	return fake.workflows[index], nil
}

func (fake *fakeWorkspace) ActivateWorkflow(_ context.Context, id string) (engine.WorkflowActivation, error) {
	index, err := fake.find(id)
	if err != nil {
		return engine.WorkflowActivation{}, err
	}
	fake.activated = append(fake.activated, id)
	fake.workflows[index].Active = true
	return engine.WorkflowActivation{Workflow: fake.workflows[index], Notices: fake.notices}, nil
}

func (fake *fakeWorkspace) DeactivateWorkflow(_ context.Context, id string) (workflow.StoredWorkflow, error) {
	index, err := fake.find(id)
	if err != nil {
		return workflow.StoredWorkflow{}, err
	}
	fake.deactivated = append(fake.deactivated, id)
	fake.workflows[index].Active = false
	return fake.workflows[index], nil
}

func (fake *fakeWorkspace) ListExecutions(_ context.Context, filter repository.ExecutionFilter) (repository.ExecutionPage, error) {
	fake.executionFilters = append(fake.executionFilters, filter)
	matching := []execution.Record{}
	for _, record := range fake.executions {
		if filter.WorkflowID != "" && record.WorkflowID != filter.WorkflowID {
			continue
		}
		if len(filter.Statuses) > 0 {
			found := false
			for _, status := range filter.Statuses {
				found = found || status == record.Status
			}
			if !found {
				continue
			}
		}
		listed := record
		listed.NodeRuns, listed.Input, listed.Output = nil, nil, nil
		matching = append(matching, listed)
	}
	start, end, next := page(filter.Cursor, len(matching))
	return repository.ExecutionPage{Records: matching[start:end], NextCursor: next}, nil
}

func (fake *fakeWorkspace) GetExecutionHead(ctx context.Context, id string) (execution.Record, error) {
	return fake.GetExecution(ctx, id)
}

func (fake *fakeWorkspace) GetExecution(_ context.Context, id string) (execution.Record, error) {
	for _, record := range fake.executions {
		if record.ID == id {
			return record, nil
		}
	}
	return execution.Record{}, repository.ErrNotFound
}

func (fake *fakeWorkspace) DeleteExecution(ctx context.Context, id string) error {
	if _, err := fake.GetExecution(ctx, id); err != nil {
		return err
	}
	if fake.deleteErr != nil {
		return fake.deleteErr
	}
	fake.deleted = append(fake.deleted, id)
	return nil
}

var kilasFlowEpoch = time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)

func kilasFlowWorkflow(id, name string, active bool, tags ...string) workflow.StoredWorkflow {
	return workflow.StoredWorkflow{
		ID: id, Name: name, Active: active, CreatedAt: kilasFlowEpoch, UpdatedAt: kilasFlowEpoch,
		LatestVersion: workflow.Version{Revision: 3, Document: workflow.Document{
			ID: id, Name: name, Tags: tags,
			Nodes: []workflow.Node{{ID: "start", Name: "Start", Type: "kilasflow.manualTrigger"}},
		}},
	}
}

func kilasFlowFixture() *fakeWorkspace {
	finished := kilasFlowEpoch.Add(time.Minute)
	return &fakeWorkspace{
		workflows: []workflow.StoredWorkflow{
			kilasFlowWorkflow("wf_orders", "Orders sync", true, "sales", "nightly"),
			kilasFlowWorkflow("wf_invoices", "Invoice mailer", false, "sales"),
			kilasFlowWorkflow("wf_backup", "Backup every workflow", true, "ops", "nightly"),
		},
		executions: []execution.Record{
			{ID: "exec_1", WorkflowID: "wf_orders", Status: execution.StatusSucceeded, Trigger: execution.Trigger("manual"),
				StartedAt: kilasFlowEpoch, FinishedAt: &finished, Input: json.RawMessage(`{"order":1}`),
				NodeRuns: []execution.NodeRun{{NodeID: "start", Status: execution.StatusSucceeded, Output: json.RawMessage(`[{"ok":true}]`), StartedAt: kilasFlowEpoch}}},
			{ID: "exec_2", WorkflowID: "wf_orders", Status: execution.StatusFailed, StartedAt: kilasFlowEpoch, FinishedAt: &finished},
			{ID: "exec_3", WorkflowID: "wf_invoices", Status: execution.StatusSucceeded, StartedAt: kilasFlowEpoch, FinishedAt: &finished},
			{ID: "exec_4", WorkflowID: "wf_orders", Status: execution.StatusRunning, StartedAt: kilasFlowEpoch},
		},
	}
}

func kilasFlowRun(t *testing.T, workspace engine.Workspace, parameters map[string]any, inputs ...workflow.Item) ([]workflow.Item, error) {
	t.Helper()
	executor := flowExecutor(t, nodes.KilasFlowExecutorID)
	request := engine.Request{Execution: engine.ExecutionContext{ID: "exec_self", TenantID: "tenant-a", WorkflowID: "wf_self"}, Workspace: workspace}
	input := workflow.NodeInput{"main": inputs}
	output, err := executor.Execute(context.Background(), flowNode(t, nodes.KilasFlowNodeType, parameters), input, request)
	if err != nil {
		return nil, err
	}
	if len(output) != 1 {
		t.Fatalf("output ports = %d, want 1", len(output))
	}
	return output[0], nil
}

func ids(items []workflow.Item) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, fmt.Sprint(item.JSON["id"]))
	}
	return out
}

func TestKilasFlowNodeIsRegisteredWithoutACredential(t *testing.T) {
	t.Parallel()

	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, found := registry.Get(nodes.KilasFlowNodeType, workflow.V(1))
	if !found {
		t.Fatalf("%s is not registered", nodes.KilasFlowNodeType)
	}
	if len(definition.Credentials) != 0 {
		t.Errorf("credentials = %v, want none: the node acts on its own workspace", definition.Credentials)
	}
	if definition.Icon == nil || definition.Icon.Light != "builtin:folder-cog" {
		t.Errorf("icon = %#v, want the builtin folder-cog glyph", definition.Icon)
	}
	flowExecutor(t, nodes.KilasFlowExecutorID)
}

// The default node is n8n's default: list the workflows, a hundred at most.
func TestKilasFlowListsWorkflowsAcrossPages(t *testing.T) {
	t.Parallel()

	fake := kilasFlowFixture()
	items, err := kilasFlowRun(t, fake, map[string]any{})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := strings.Join(ids(items), ","); got != "wf_orders,wf_invoices,wf_backup" {
		t.Errorf("listed %s, want every workflow across both pages", got)
	}
	if fake.workflowFilters[0].Active != nil {
		t.Errorf("Active = %v, want no state filter when the node sets none", *fake.workflowFilters[0].Active)
	}
	first := items[0].JSON
	if first["name"] != "Orders sync" || first["active"] != true || first["latestRevision"] != float64(3) {
		t.Errorf("first item = %v", first)
	}
	if tags, _ := first["tags"].([]any); len(tags) != 2 || tags[0] != "sales" {
		t.Errorf("tags = %#v, want the workflow's tags", first["tags"])
	}
	if listed, _ := first["nodes"].([]any); len(listed) != 1 {
		t.Errorf("nodes = %#v, want the latest revision's graph", first["nodes"])
	}
	if first["createdAt"] != "2026-03-01T09:00:00Z" {
		t.Errorf("createdAt = %v", first["createdAt"])
	}
}

func TestKilasFlowPassesTheWorkflowFiltersOn(t *testing.T) {
	t.Parallel()

	fake := kilasFlowFixture()
	items, err := kilasFlowRun(t, fake, map[string]any{
		"filters": map[string]any{"activeWorkflows": true, "tags": " nightly , sales ,", "name": "ORDERS"},
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := strings.Join(ids(items), ","); got != "wf_orders" {
		t.Errorf("listed %s, want the one active workflow tagged nightly and sales named like orders", got)
	}
	filter := fake.workflowFilters[0]
	if filter.Active == nil || !*filter.Active || filter.Name != "ORDERS" || strings.Join(filter.Tags, "|") != "nightly|sales" {
		t.Errorf("filter = %+v", filter)
	}

	fake = kilasFlowFixture()
	items, err = kilasFlowRun(t, fake, map[string]any{"filters": map[string]any{"activeWorkflows": false}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := strings.Join(ids(items), ","); got != "wf_invoices" {
		t.Errorf("inactive listing = %s, want wf_invoices", got)
	}
}

func TestKilasFlowBoundsAListing(t *testing.T) {
	t.Parallel()

	fake := kilasFlowFixture()
	items, err := kilasFlowRun(t, fake, map[string]any{"limit": 2})
	if err != nil || len(items) != 2 {
		t.Fatalf("limit 2: %d items, err %v", len(items), err)
	}
	items, err = kilasFlowRun(t, fake, map[string]any{"limit": 0})
	if err != nil || len(items) != 1 {
		t.Errorf("limit 0: %d items, err %v; want the smallest limit, one", len(items), err)
	}
	items, err = kilasFlowRun(t, fake, map[string]any{"returnAll": true, "limit": 1})
	if err != nil || len(items) != 3 {
		t.Errorf("returnAll: %d items, err %v; want all three whatever the limit", len(items), err)
	}

	big := &fakeWorkspace{}
	for index := 0; index <= nodes.KilasFlowMaxItems; index++ {
		big.workflows = append(big.workflows, kilasFlowWorkflow(fmt.Sprintf("wf_%04d", index), "w", true))
	}
	_, err = kilasFlowRun(t, big, map[string]any{"returnAll": true})
	if err == nil || !strings.Contains(err.Error(), "more than 1000 workflows") {
		t.Errorf("returnAll over the bound: err = %v, want a refusal naming the bound", err)
	}
	items, err = kilasFlowRun(t, big, map[string]any{"limit": 100000})
	if err != nil || len(items) != nodes.KilasFlowMaxLimit {
		t.Errorf("limit over the bound: %d items, err %v; want %d", len(items), err, nodes.KilasFlowMaxLimit)
	}
}

func TestKilasFlowReadsActivatesAndDeactivatesAWorkflow(t *testing.T) {
	t.Parallel()

	fake := kilasFlowFixture()
	fake.notices = []string{"Paste the webhook URL into the other service."}
	byLocator := map[string]any{"__rl": true, "mode": "list", "value": "wf_invoices", "cachedResultName": "Invoice mailer"}

	items, err := kilasFlowRun(t, fake, map[string]any{"operation": "get", "workflowId": byLocator})
	if err != nil || len(items) != 1 || items[0].JSON["id"] != "wf_invoices" {
		t.Fatalf("get: %v, err %v", items, err)
	}
	items, err = kilasFlowRun(t, fake, map[string]any{"operation": "activate", "workflowId": "wf_invoices"})
	if err != nil || items[0].JSON["active"] != true {
		t.Fatalf("activate: %v, err %v", items, err)
	}
	if notices, _ := items[0].JSON["notices"].([]any); len(notices) != 1 {
		t.Errorf("notices = %#v, want activation's one notice", items[0].JSON["notices"])
	}
	items, err = kilasFlowRun(t, fake, map[string]any{"operation": "deactivate", "workflowId": byLocator})
	if err != nil || items[0].JSON["active"] != false {
		t.Fatalf("deactivate: %v, err %v", items, err)
	}
	if strings.Join(fake.activated, ",") != "wf_invoices" || strings.Join(fake.deactivated, ",") != "wf_invoices" {
		t.Errorf("activated %v, deactivated %v", fake.activated, fake.deactivated)
	}

	_, err = kilasFlowRun(t, fake, map[string]any{"operation": "activate", "workflowId": "wf_elsewhere"})
	if err == nil || !strings.Contains(err.Error(), `workflow "wf_elsewhere" was not found in this workspace`) {
		t.Errorf("unknown id: err = %v", err)
	}
	_, err = kilasFlowRun(t, fake, map[string]any{"operation": "get"})
	if err == nil || !strings.Contains(err.Error(), "choose the workflow") {
		t.Errorf("no id: err = %v", err)
	}
}

// One output per input item, each paired back to the item it came from, and
// each item's own expression resolved.
func TestKilasFlowRunsOncePerItem(t *testing.T) {
	t.Parallel()

	fake := kilasFlowFixture()
	items, err := kilasFlowRun(t, fake, map[string]any{"operation": "get", "workflowId": "={{ $json.target }}"},
		workflow.Item{JSON: map[string]any{"target": "wf_orders"}, Paired: &workflow.PairedItem{ItemIndex: 0}},
		workflow.Item{JSON: map[string]any{"target": "wf_backup"}, Paired: &workflow.PairedItem{ItemIndex: 1}},
	)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := strings.Join(ids(items), ","); got != "wf_orders,wf_backup" {
		t.Errorf("got %s", got)
	}
	if items[1].Paired == nil || items[1].Paired.ItemIndex != 1 {
		t.Errorf("second item paired = %#v, want item 1", items[1].Paired)
	}

	// As the importer writes it: an expression marker inside the locator,
	// and one as the execution listing's workflow filter.
	marker := map[string]any{"mode": "expression", "value": "{{ $json.target }}"}
	items, err = kilasFlowRun(t, fake, map[string]any{"operation": "get", "workflowId": map[string]any{"__rl": true, "mode": "id", "value": marker}},
		workflow.Item{JSON: map[string]any{"target": "wf_backup"}})
	if err != nil || strings.Join(ids(items), ",") != "wf_backup" {
		t.Errorf("imported locator: %v, err %v", ids(items), err)
	}
	items, err = kilasFlowRun(t, fake, map[string]any{"resource": "execution", "filters": map[string]any{"workflowId": marker}},
		workflow.Item{JSON: map[string]any{"target": "wf_invoices"}})
	if err != nil || strings.Join(ids(items), ",") != "exec_3" {
		t.Errorf("imported workflow filter: %v, err %v", ids(items), err)
	}
}

func TestKilasFlowListsExecutionsByWorkflowAndStatus(t *testing.T) {
	t.Parallel()

	fake := kilasFlowFixture()
	items, err := kilasFlowRun(t, fake, map[string]any{
		"resource": "execution", "returnAll": true,
		"filters": map[string]any{"workflowId": map[string]any{"__rl": true, "mode": "id", "value": "wf_orders"}, "status": "success"},
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := strings.Join(ids(items), ","); got != "exec_1" {
		t.Errorf("listed %s, want exec_1", got)
	}
	filter := fake.executionFilters[0]
	if filter.WorkflowID != "wf_orders" || len(filter.Statuses) != 1 || filter.Statuses[0] != execution.StatusSucceeded {
		t.Errorf("filter = %+v", filter)
	}
	if items[0].JSON["finished"] != true || items[0].JSON["status"] != "succeeded" || items[0].JSON["data"] != nil {
		t.Errorf("item = %v, want a finished summary without data", items[0].JSON)
	}

	fake = kilasFlowFixture()
	items, err = kilasFlowRun(t, fake, map[string]any{"resource": "execution", "filters": map[string]any{"status": "running"}})
	if err != nil || strings.Join(ids(items), ",") != "exec_4" {
		t.Errorf("running: %v, err %v", ids(items), err)
	}
	if statuses := fake.executionFilters[0].Statuses; len(statuses) != 2 {
		t.Errorf("running filter = %v, want running and cancelling", statuses)
	}

	items, err = kilasFlowRun(t, kilasFlowFixture(), map[string]any{"resource": "execution", "returnAll": true, "options": map[string]any{"includeData": true}})
	if err != nil || len(items) != 4 {
		t.Fatalf("with data: %d items, err %v", len(items), err)
	}
	data, _ := items[0].JSON["data"].(map[string]any)
	if runs, _ := data["nodeRuns"].([]any); len(runs) != 1 {
		t.Errorf("data = %#v, want the run's node runs read back per execution", data)
	}

	_, err = kilasFlowRun(t, kilasFlowFixture(), map[string]any{"resource": "execution", "filters": map[string]any{"status": "={{ 'bogus' }}"}})
	if err == nil || !strings.Contains(err.Error(), "status filter") {
		t.Errorf("unknown status: err = %v", err)
	}
}

func TestKilasFlowReadsAnExecutionWithOrWithoutItsData(t *testing.T) {
	t.Parallel()

	fake := kilasFlowFixture()
	items, err := kilasFlowRun(t, fake, map[string]any{"resource": "execution", "operation": "get", "executionId": "exec_1"})
	if err != nil || items[0].JSON["data"] != nil || items[0].JSON["workflowId"] != "wf_orders" || items[0].JSON["mode"] != "manual" {
		t.Fatalf("get: %v, err %v", items, err)
	}
	items, err = kilasFlowRun(t, fake, map[string]any{"resource": "execution", "operation": "get", "executionId": "exec_1", "options": map[string]any{"includeData": true}})
	if err != nil {
		t.Fatalf("get with data: err %v", err)
	}
	data, _ := items[0].JSON["data"].(map[string]any)
	input, _ := data["input"].(map[string]any)
	runs, _ := data["nodeRuns"].([]any)
	if input["order"] != float64(1) || len(runs) != 1 {
		t.Errorf("data = %#v", data)
	}
	if run, _ := runs[0].(map[string]any); run["nodeId"] != "start" {
		t.Errorf("node run = %#v", runs[0])
	}

	_, err = kilasFlowRun(t, fake, map[string]any{"resource": "execution", "operation": "get", "executionId": "exec_other"})
	if err == nil || !strings.Contains(err.Error(), `execution "exec_other" was not found in this workspace`) {
		t.Errorf("unknown id: err = %v", err)
	}
	_, err = kilasFlowRun(t, fake, map[string]any{"resource": "execution", "operation": "get"})
	if err == nil || !strings.Contains(err.Error(), "set the execution ID") {
		t.Errorf("no id: err = %v", err)
	}
}

func TestKilasFlowDeletesAFinishedExecution(t *testing.T) {
	t.Parallel()

	fake := kilasFlowFixture()
	items, err := kilasFlowRun(t, fake, map[string]any{"resource": "execution", "operation": "delete", "executionId": "exec_2"})
	if err != nil || items[0].JSON["deleted"] != true || items[0].JSON["id"] != "exec_2" {
		t.Fatalf("delete: %v, err %v", items, err)
	}
	if strings.Join(fake.deleted, ",") != "exec_2" {
		t.Errorf("deleted %v", fake.deleted)
	}

	fake.deleteErr = fmt.Errorf("%w: it is still running", engine.ErrExecutionUnfinished)
	_, err = kilasFlowRun(t, fake, map[string]any{"resource": "execution", "operation": "delete", "executionId": "exec_4"})
	if !errors.Is(err, engine.ErrExecutionUnfinished) {
		t.Errorf("unfinished: err = %v, want ErrExecutionUnfinished", err)
	}
}

func TestKilasFlowNeedsAWorkspace(t *testing.T) {
	t.Parallel()

	_, err := kilasFlowRun(t, nil, map[string]any{})
	if !errors.Is(err, engine.ErrWorkspaceUnavailable) {
		t.Errorf("err = %v, want ErrWorkspaceUnavailable", err)
	}
}

// What n8n's node does and this one does not is refused before a run, and
// again at run time for a document written some other way.
func TestKilasFlowRefusesWhatItDoesNotRun(t *testing.T) {
	t.Parallel()

	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, _ := registry.Get(nodes.KilasFlowNodeType, workflow.V(1))
	for name, parameters := range map[string]map[string]any{
		"workflow create":  {"operation": "create"},
		"workflow update":  {"operation": "update"},
		"workflow delete":  {"operation": "delete"},
		"audit resource":   {"resource": "audit", "operation": "generate"},
		"execution update": {"resource": "execution", "operation": "activate"},
		"unknown status":   {"resource": "execution", "filters": map[string]any{"status": "crashed"}},
	} {
		if err := definition.Validate(workflow.Node{Type: nodes.KilasFlowNodeType, Parameters: parameters}); err == nil {
			t.Errorf("%s: validated, want refused", name)
		}
	}
	if err := definition.Validate(workflow.Node{Type: nodes.KilasFlowNodeType, Parameters: map[string]any{"operation": "={{ $json.op }}"}}); err != nil {
		t.Errorf("expression operation: %v, want left for the run", err)
	}
	fake := kilasFlowFixture()
	_, err := kilasFlowRun(t, fake, map[string]any{"operation": "={{ 'delete' }}", "workflowId": "wf_orders"})
	if err == nil || !strings.Contains(err.Error(), "does not implement workflow: delete") {
		t.Errorf("run-time delete: err = %v", err)
	}
	if len(fake.workflows) != 3 {
		t.Errorf("workflows = %d, want none removed", len(fake.workflows))
	}
}

func kilasFlowDocument(nodesInDocument ...workflow.Node) workflow.Document {
	return workflow.Document{ID: "wf_self", Name: "Self", Nodes: nodesInDocument}
}

// A confined caller is held to less than the node reaches: an embed session
// and a bound key may not place it, and a tenant-wide scoped key may only read.
func TestConfinedCallersAreHeldToTheirOwnAuthority(t *testing.T) {
	t.Parallel()

	read := workflow.Node{ID: "list", Name: "List", Type: nodes.KilasFlowNodeType}
	get := workflow.Node{ID: "get", Name: "Get", Type: nodes.KilasFlowNodeType, Parameters: map[string]any{"resource": "execution", "operation": "get"}}
	activate := workflow.Node{ID: "on", Name: "On", Type: nodes.KilasFlowNodeType, Parameters: map[string]any{"operation": "activate"}}
	deactivate := workflow.Node{ID: "off", Name: "Off", Type: nodes.KilasFlowNodeType, Disabled: true, Parameters: map[string]any{"operation": "deactivate"}}
	remove := workflow.Node{ID: "rm", Name: "Rm", Type: nodes.KilasFlowNodeType, Parameters: map[string]any{"resource": "execution", "operation": "delete"}}
	chosen := workflow.Node{ID: "expr", Name: "Expr", Type: nodes.KilasFlowNodeType, Parameters: map[string]any{"operation": "={{ $json.op }}"}}
	chosenResource := workflow.Node{ID: "expr2", Name: "Expr2", Type: nodes.KilasFlowNodeType, Parameters: map[string]any{"resource": map[string]any{"bad": true}}}
	other := workflow.Node{ID: "set", Name: "Set", Type: "kilasflow.set"}

	refused := nodes.ConfinedWorkspaceIssues(kilasFlowDocument(read, get, other), nodes.KilasFlowRefused, "an embed session")
	if len(refused) != 2 || !strings.Contains(refused[0], `node "List" is a KilasFlow node`) || !strings.Contains(refused[0], "an embed session cannot use one") {
		t.Errorf("refused = %q, want both KilasFlow nodes named and nothing else", refused)
	}

	readOnly := nodes.ConfinedWorkspaceIssues(kilasFlowDocument(read, get, activate, deactivate, remove, chosen, chosenResource, other), nodes.KilasFlowReadOnly, "an agent token")
	want := []string{`"On" would activate a workflow`, `"Off" would deactivate a workflow`, `"Rm" would delete an execution`, `"Expr" chooses its KilasFlow operation by expression`, `"Expr2" chooses`}
	if len(readOnly) != len(want) {
		t.Fatalf("read only = %q, want %d issues", readOnly, len(want))
	}
	for index, fragment := range want {
		if !strings.Contains(readOnly[index], fragment) {
			t.Errorf("issue %d = %q, want it to say %q", index, readOnly[index], fragment)
		}
	}
}

// A session's grant cannot let it place the node, not even one copied from
// the owner's published revision, from which its confinement was minted.
func TestAnEmbedSessionCannotPlaceTheNodeWhateverItWasGranted(t *testing.T) {
	t.Parallel()

	document := kilasFlowDocument(workflow.Node{ID: "list", Name: "List", Type: nodes.KilasFlowNodeType})
	confinement := nodes.DocumentReferences(document)
	if !confinement.AllowsNodeType(nodes.KilasFlowNodeType) {
		t.Fatalf("the published revision's confinement does not list the node type; the test proves nothing")
	}
	issues := nodes.EmbedScopeIssues(document, confinement)
	if len(issues) != 1 || !strings.Contains(issues[0], "reaches every workflow and execution of the workspace") {
		t.Errorf("issues = %q, want the node refused once, by its own reason", issues)
	}
	if issues := nodes.EmbedScopeIssues(document, embed.Confinement{}); len(issues) != 1 {
		t.Errorf("issues with no grant = %q, want one, not a second for the node type", issues)
	}
}
