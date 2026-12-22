package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Coding Agent node starts a program on the server's machine. Neither an
// embed session nor a scoped key may place it, or run the owner's workflow that
// holds it: no grant of theirs says so, and a run carries no caller to ask.

func codingAgentNode() workflow.Node {
	return workflow.Node{ID: "fix", Name: "fix", Type: "kilasflow.codingAgent", TypeVersion: workflow.V(1),
		Parameters: map[string]any{"prompt": "Fix the test", "folder": "shop"}}
}

const codingAgentRefusal = "starts a program on the server's machine"

func TestAnEmbedSessionCannotPlaceOrRunACodingAgent(t *testing.T) {
	handler, _, workflowID := embedServer(t)
	document := workflowDraft(documentReferencing("Embeddable", codingAgentNode()))
	token := mintEmbedSession(t, handler, workflowID, "workflow:read", "workflow:write", "workflow:run")
	path := "/api/v1/workflows/" + workflowID
	if got := embedRequest(t, handler, token, http.MethodPut, path, document); got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), codingAgentRefusal) {
		t.Fatalf("save = %d %s, want 403 saying why", got.Code, got.Body)
	}

	requestJSON[workflowResource](t, handler, http.MethodPut, path, document, http.StatusOK)
	requestJSON[workflowResource](t, handler, http.MethodPost, path+"/activate", nil, http.StatusOK)
	owned := mintEmbedSession(t, handler, workflowID, "workflow:read", "workflow:write", "workflow:run")
	for name, got := range map[string]int{
		"run":       embedRequest(t, handler, owned, http.MethodPost, path+"/run", nil).Code,
		"run draft": embedRequest(t, handler, owned, http.MethodPost, path+"/run-draft", map[string]any{"document": document}).Code,
		"save back": embedRequest(t, handler, owned, http.MethodPut, path, document).Code,
	} {
		if got != http.StatusForbidden {
			t.Errorf("%s = %d, want 403", name, got)
		}
	}
}

func TestAScopedKeyCannotPlaceOrRunACodingAgent(t *testing.T) {
	server, keys := newAuthenticatedAPI(t, "tenant-a")
	document := workflowDraft(documentReferencing("Agent", codingAgentNode()))
	scoped := mintScopedKey(t, server, keys["tenant-a"], "agent", map[string]any{"scopes": []string{"workflow:read", "workflow:write", "workflow:run"}})
	created := server.call(t, http.MethodPost, "/api/v1/workflows", scoped, document)
	if created.Code != http.StatusForbidden || !strings.Contains(created.Body.String(), codingAgentRefusal) {
		t.Errorf("create = %d %s, want 403 saying why", created.Code, created.Body)
	}
	saved := server.callJSON(t, http.MethodPost, "/api/v1/workflows", keys["tenant-a"], document, http.StatusCreated)
	workflowID, _ := saved["id"].(string)
	if run := server.call(t, http.MethodPost, "/api/v1/workflows/"+workflowID+"/run", scoped, nil); run.Code != http.StatusForbidden {
		t.Errorf("run = %d, want 403 (body: %s)", run.Code, run.Body)
	}
}
