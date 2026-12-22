package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func runOf(t *testing.T, recorder *httptest.ResponseRecorder, status int) string {
	t.Helper()
	if recorder.Code != status {
		t.Fatalf("run = %d, want %d (body: %s)", recorder.Code, status, recorder.Body)
	}
	var run struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &run); err != nil || run.ID == "" {
		t.Fatalf("no run id in %s (%v)", recorder.Body, err)
	}
	return run.ID
}

// A host that mints with testRuns gets a session whose every run is a test
// run, whatever the frame sends: a saved revision, an unsaved draft, a body
// that says test: false, and a retry of a real run.
func TestATestRunsSessionQueuesOnlyTestRuns(t *testing.T) {
	server, keys := newVisibilityAPI(t)
	key := keys["globex"]
	created := server.callJSON(t, http.MethodPost, "/api/v1/workflows", key,
		workflowDraft(crmWorkflow("Trial", sharedPingType)), http.StatusCreated)
	workflowID, _ := created["id"].(string)
	path := "/api/v1/workflows/" + workflowID

	for _, only := range []bool{true, false} {
		minted := server.callJSON(t, http.MethodPost, "/api/v1/embed-sessions", key, map[string]any{
			"workflowId": workflowID, "origin": embedOrigin, "testRuns": only,
			"scopes": []string{"workflow:read", "workflow:write", "workflow:run"},
		}, http.StatusCreated)
		if echoed, _ := minted["testRuns"].(bool); echoed != only {
			t.Errorf("minted testRuns = %v, want %v", minted["testRuns"], only)
		}
		token, _ := minted["token"].(string)
		send := func(method, path string, body any) *httptest.ResponseRecorder {
			return embedRequest(t, server.handler, token, method, path, body)
		}
		finished := server.seedExecution(t, "globex", key, workflowID)
		runs := map[string]string{
			"no body":     runOf(t, send(http.MethodPost, path+"/run", nil), http.StatusAccepted),
			"test: false": runOf(t, send(http.MethodPost, path+"/run", map[string]any{"test": false}), http.StatusAccepted),
			"draft": runOf(t, send(http.MethodPost, path+"/run-draft", map[string]any{
				"document": workflowDraft(crmWorkflow("Trial, edited", sharedPingType)),
			}), http.StatusAccepted),
			"retry of a real run": runOf(t, send(http.MethodPost, "/api/v1/executions/"+finished.ID+"/retry", nil), http.StatusCreated),
		}
		for name, id := range runs {
			detail := server.callJSON(t, http.MethodGet, "/api/v1/executions/"+id, key, nil, http.StatusOK)
			if test, _ := detail["test"].(bool); test != only {
				t.Errorf("testRuns %v, %s: test = %v", only, name, detail["test"])
			}
		}
	}
}

// Only a workflow session runs anything, so the option on another kind is a
// host's mistake, and is named instead of ignored.
func TestTestRunsIsRefusedOnASessionThatCannotRun(t *testing.T) {
	server, keys := newVisibilityAPI(t)
	refused := server.callJSON(t, http.MethodPost, "/api/v1/embed-sessions", keys["globex"], map[string]any{
		"workspace": map[string]any{"key": "customer", "value": "42"}, "origin": embedOrigin,
		"scopes": []string{"workflow:read"}, "testRuns": true,
	}, http.StatusUnprocessableEntity)
	if detail, _ := refused["detail"].(string); !strings.Contains(detail, "testRuns applies to a workflow session only") {
		t.Errorf("refusal = %v", refused)
	}
}
