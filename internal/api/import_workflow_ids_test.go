package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

const n8nSubWorkflow = `{
  "name": "Enrich",
  "nodes": [
    {"id": "a", "name": "When called", "type": "n8n-nodes-base.executeWorkflowTrigger", "typeVersion": 1.1, "position": [0, 0], "parameters": {"inputSource": "passthrough"}},
    {"id": "b", "name": "Tag", "type": "n8n-nodes-base.set", "typeVersion": 3.4, "position": [220, 0], "parameters": {"assignments": {"assignments": [{"id": "x", "name": "tagged", "value": true, "type": "boolean"}]}, "options": {}}}
  ],
  "connections": {"When called": {"main": [[{"node": "Tag", "type": "main", "index": 0}]]}}
}`

const n8nCaller = `{
  "name": "Caller",
  "nodes": [
    {"id": "a", "name": "On click", "type": "n8n-nodes-base.manualTrigger", "typeVersion": 1, "position": [0, 0], "parameters": {}},
    {"id": "b", "name": "Enrich it", "type": "n8n-nodes-base.executeWorkflow", "typeVersion": 1.2, "position": [220, 0], "parameters": {"workflowId": {"__rl": true, "mode": "list", "value": "n8nEnrich", "cachedResultName": "Enrich"}, "options": {}}}
  ],
  "connections": {"On click": {"main": [[{"node": "Enrich it", "type": "main", "index": 0}]]}}
}`

func workflowIDIssue(issues []importIssueResponse) *importIssueResponse {
	for index := range issues {
		if issues[index].Field == "workflowId" {
			return &issues[index]
		}
	}
	return nil
}

// Moving a workflow that calls another: the sub-workflow is imported first,
// and the caller is imported with the n8n ID mapped to the ID it was given,
// so the call runs it rather than blocking on an ID from another server.
func TestImportMapsASubWorkflowCallToTheImportedSubWorkflow(t *testing.T) {
	handler, _, _ := newWorkflowAPI(t)

	sub := importN8nWorkflow(t, handler, n8nSubWorkflow)
	unmapped := importN8nWorkflow(t, handler, n8nCaller)
	if workflowIDIssue(unmapped.Unsupported) == nil {
		t.Fatalf("unmapped caller reported %v, want the n8n workflow ID reported", unmapped.Unsupported)
	}

	mapped := requestJSON[importedWorkflowResponse](t, handler, http.MethodPost, "/api/v1/workflows/import", map[string]any{
		"format": "n8n", "workflow": json.RawMessage(n8nCaller),
		"workflowIds": map[string]string{"n8nEnrich": sub.Workflow.ID},
	}, http.StatusCreated)
	if issue := workflowIDIssue(mapped.Unsupported); issue != nil {
		t.Fatalf("mapped caller still reports the workflow ID: %s", issue.Reason)
	}

	stored := requestJSON[struct {
		LatestVersion struct {
			Document struct {
				Nodes []struct {
					Name       string         `json:"name"`
					Parameters map[string]any `json:"parameters"`
				} `json:"nodes"`
			} `json:"document"`
		} `json:"latestVersion"`
	}](t, handler, http.MethodGet, "/api/v1/workflows/"+mapped.Workflow.ID, nil, http.StatusOK)
	found := false
	for _, node := range stored.LatestVersion.Document.Nodes {
		if node.Name != "Enrich it" {
			continue
		}
		found = true
		locator, _ := node.Parameters["workflowId"].(map[string]any)
		if locator["value"] != sub.Workflow.ID || locator["mode"] != "id" {
			t.Errorf("stored workflowId = %v, want a By ID locator on %s", node.Parameters["workflowId"], sub.Workflow.ID)
		}
	}
	if !found {
		t.Fatal("the stored caller has no Enrich it node")
	}
}

// A map naming a workflow this tenant does not have is refused before
// anything is saved: the call would point at nothing, or at a workflow the
// caller cannot see.
func TestImportRefusesAMapToAWorkflowThatDoesNotExist(t *testing.T) {
	handler, _, _ := newWorkflowAPI(t)
	for name, mapping := range map[string]map[string]string{
		"missing workflow": {"n8nEnrich": "wf_does_not_exist"},
		"empty target":     {"n8nEnrich": " "},
		"empty n8n ID":     {" ": "wf_x"},
	} {
		body := requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/workflows/import", map[string]any{
			"format": "n8n", "workflow": json.RawMessage(n8nCaller), "workflowIds": mapping,
		}, http.StatusUnprocessableEntity)
		if detail, _ := body["detail"].(string); !strings.Contains(detail, "workflowIds") {
			t.Errorf("%s: detail = %q, want it to name workflowIds", name, detail)
		}
	}
	if listed := requestJSON[[]any](t, handler, http.MethodGet, "/api/v1/workflows", nil, http.StatusOK); len(listed) != 0 {
		t.Errorf("workflows after refused imports = %d, want none saved", len(listed))
	}
}

// A paste maps the same way, and saves nothing.
func TestConvertMapsASubWorkflowCall(t *testing.T) {
	handler, _, _ := newWorkflowAPI(t)
	sub := importN8nWorkflow(t, handler, n8nSubWorkflow)
	converted := requestJSON[struct {
		Nodes []struct {
			Name       string         `json:"name"`
			Parameters map[string]any `json:"parameters"`
		} `json:"nodes"`
		Unsupported []importIssueResponse `json:"unsupported"`
	}](t, handler, http.MethodPost, "/api/v1/workflows/convert", map[string]any{
		"format": "n8n", "workflow": json.RawMessage(n8nCaller),
		"workflowIds": map[string]string{"n8nEnrich": sub.Workflow.ID},
	}, http.StatusOK)
	if issue := workflowIDIssue(converted.Unsupported); issue != nil {
		t.Fatalf("converted call still reports the workflow ID: %s", issue.Reason)
	}
	for _, node := range converted.Nodes {
		if node.Name == "Enrich it" {
			if locator, _ := node.Parameters["workflowId"].(map[string]any); locator["value"] != sub.Workflow.ID {
				t.Errorf("workflowId = %v, want %s", node.Parameters["workflowId"], sub.Workflow.ID)
			}
		}
	}
}

// The convert response lists the n8n workflow IDs the document calls, so the
// import dialog can offer a map before anything is saved, and says which one
// the request's map already sends where.
func TestConvertListsTheCalledWorkflowIDs(t *testing.T) {
	handler, _, _ := newWorkflowAPI(t)
	type reference struct {
		N8NWorkflowID string `json:"n8nWorkflowId"`
		WorkflowID    string `json:"workflowId"`
		Nodes         []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"nodes"`
	}
	type converted struct {
		WorkflowReferences []reference `json:"workflowReferences"`
	}
	unmapped := requestJSON[converted](t, handler, http.MethodPost, "/api/v1/workflows/convert", map[string]any{
		"format": "n8n", "workflow": json.RawMessage(n8nCaller),
	}, http.StatusOK)
	if len(unmapped.WorkflowReferences) != 1 {
		t.Fatalf("workflowReferences = %+v, want one", unmapped.WorkflowReferences)
	}
	only := unmapped.WorkflowReferences[0]
	if only.N8NWorkflowID != "n8nEnrich" || only.WorkflowID != "" || len(only.Nodes) != 1 || only.Nodes[0].Name != "Enrich it" {
		t.Errorf("unmapped reference = %+v, want n8nEnrich called by Enrich it, unmapped", only)
	}

	sub := importN8nWorkflow(t, handler, n8nSubWorkflow)
	mapped := requestJSON[converted](t, handler, http.MethodPost, "/api/v1/workflows/convert", map[string]any{
		"format": "n8n", "workflow": json.RawMessage(n8nCaller),
		"workflowIds": map[string]string{"n8nEnrich": sub.Workflow.ID},
	}, http.StatusOK)
	if len(mapped.WorkflowReferences) != 1 || mapped.WorkflowReferences[0].WorkflowID != sub.Workflow.ID {
		t.Errorf("mapped workflowReferences = %+v, want n8nEnrich sent to %s", mapped.WorkflowReferences, sub.Workflow.ID)
	}

	plain := requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/workflows/convert", map[string]any{
		"format": "n8n", "workflow": json.RawMessage(n8nSubWorkflow),
	}, http.StatusOK)
	if references, ok := plain["workflowReferences"].([]any); !ok || len(references) != 0 {
		t.Errorf("workflowReferences = %v, want an empty list for a workflow that calls none", plain["workflowReferences"])
	}
}
