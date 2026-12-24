package api_test

import (
	"maps"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/hostevents"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/tools"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// startingServer is an API whose events and tool calls queue real runs.
func startingServer(t *testing.T) (*authenticatedAPI, string) {
	t.Helper()
	server, keys := newAuthenticatedAPIWith(t, func(deps *api.Deps) {
		wireHostEvents(t, deps, &recordingPublisher{})
		db, runtime := deps.DB.(*database.DB).DB, deps.ExecutionController.(*engine.Service)
		workflows := deps.Workflows.(*repository.GORMWorkflowStore).
			WithHostEvents(hostevents.Extract(deps.NodeRegistry)).WithTools(nodes.ExtractTools)
		deps.Executions = repository.NewExecutionStore(db)
		deps.HostEvents = hostevents.NewService(workflows, workflows, runtime, 0)
		deps.Tools = tools.NewService(workflows, runtime, webhook.NewAnswers(runtime, deps.Events), 50*time.Millisecond)
	}, "acme")
	for name, trigger := range map[string]workflow.Node{
		"Events": {ID: "in", Name: "In", Type: nodes.HostEventNodeType, TypeVersion: workflow.V(1), Parameters: map[string]any{"events": "booking.created"}},
		"Tool": {ID: "in", Name: "In", Type: nodes.ToolTriggerNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{"name": "check_status", "description": "Looks up a repair."}},
	} {
		document := validManualWorkflow(name)
		document.Nodes = []workflow.Node{trigger}
		created := server.callJSON(t, http.MethodPost, "/api/v1/workflows", keys["acme"], workflowDraft(document), http.StatusCreated)
		server.callJSON(t, http.MethodPost, "/api/v1/workflows/"+created["id"].(string)+"/activate", keys["acme"], nil, http.StatusOK)
	}
	return server, keys["acme"]
}

func (server *authenticatedAPI) customData(t *testing.T, key, executionID string) map[string]any {
	t.Helper()
	read := server.callJSON(t, http.MethodGet, "/api/v1/executions/"+executionID, key, nil, http.StatusOK)
	saved, _ := read["customData"].(map[string]any)
	return saved
}

// The host knows who a run is about and the workflow need not say so: what an
// event or a tool call carries as customData is on the run it started, and the
// history finds the run by it.
func TestWhatTheHostSaysAboutARunIsOnTheRunItStarts(t *testing.T) {
	server, key := startingServer(t)
	about := map[string]any{"customer": "Sari", "apiKey": "sk-live", "note": strings.Repeat("é", 300)}

	published := server.callJSON(t, http.MethodPost, "/api/v1/events", key,
		map[string]any{"type": "booking.created", "customData": about}, http.StatusAccepted)
	matched, _ := published["matched"].([]any)
	if len(matched) != 1 {
		t.Fatalf("matched = %v, want the listening workflow", published)
	}
	called := server.callJSON(t, http.MethodPost, "/api/v1/tools/check_status/call", key,
		map[string]any{"customData": about}, http.StatusAccepted)

	for name, id := range map[string]string{
		"event": matched[0].(map[string]any)["executionId"].(string), "tool": called["executionId"].(string),
	} {
		saved := server.customData(t, key, id)
		if note, _ := saved["note"].(string); saved["customer"] != "Sari" || saved["apiKey"] == "sk-live" || len([]rune(note)) != 255 {
			t.Errorf("%s run carries %v, want the customer, a cut note and no secret", name, saved)
		}
	}
	listed := server.callJSON(t, http.MethodGet, "/api/v1/executions?customData="+url.QueryEscape("customer=Sari"), key, nil, http.StatusOK)
	if items, _ := listed["items"].([]any); len(items) != 2 {
		t.Errorf("runs of the customer = %v, want both", listed["items"])
	}
	plain := server.callJSON(t, http.MethodPost, "/api/v1/tools/check_status/call", key, map[string]any{}, http.StatusAccepted)
	if saved := server.customData(t, key, plain["executionId"].(string)); saved != nil {
		t.Errorf("a run nothing was said about carries %v", saved)
	}
}

// Custom data no run can carry is refused before anything starts, and a
// repeated key with other custom data is another request.
func TestCustomDataARunCannotCarryIsRefused(t *testing.T) {
	server, key := startingServer(t)
	eleven := map[string]any{}
	for _, letter := range "abcdefghijk" {
		eleven[string(letter)] = "x"
	}
	for path, body := range map[string]map[string]any{
		"/api/v1/events":                  {"type": "booking.created"},
		"/api/v1/tools/check_status/call": {},
	} {
		for name, bad := range map[string]map[string]any{"a key with a space": {"customer name": "Sari"}, "eleven keys": eleven} {
			request := maps.Clone(body)
			request["customData"] = bad
			if problem := server.callJSON(t, http.MethodPost, path, key, request, http.StatusUnprocessableEntity); problem["errors"] == nil {
				t.Errorf("%s with %s: %v, want the key named", path, name, problem)
			}
		}
	}
	if listed := server.callJSON(t, http.MethodGet, "/api/v1/executions", key, nil, http.StatusOK); len(listed["items"].([]any)) != 0 {
		t.Errorf("refused requests started %v", listed["items"])
	}

	first, _ := server.callTool(t, key, "call-1", `{"customData":{"customer":"Sari"}}`)
	again, _ := server.callTool(t, key, "call-1", `{"customData":{"customer":"Budi"}}`)
	if first.Code != http.StatusAccepted || again.Code != http.StatusConflict {
		t.Errorf("one key for two customers = %d then %d, want 202 then 409", first.Code, again.Code)
	}
}
