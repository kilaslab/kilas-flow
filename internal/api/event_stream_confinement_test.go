package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const eventStreamRefusal = "which every workflow of the workspace shares"

func eventStreamDraft(name string) workflowDraftRequest {
	return workflowDraft(documentReferencing(name, workflow.Node{
		ID: "send", Name: "Send", Type: nodes.SendEventNodeType, TypeVersion: workflow.V(1), Parameters: map[string]any{"channel": "orders-7"},
	}))
}

// A channel is the workspace's. Whoever was given one workflow of it could
// otherwise listen to, or speak in, what another customer's workflow uses.
func TestAnEmbedSessionOfOneWorkflowHasNoEventStreams(t *testing.T) {
	handler, _, workflowID := embedServer(t)
	path := "/api/v1/workflows/" + workflowID
	token := mintEmbedSession(t, handler, workflowID, "workflow:read", "workflow:write", "workflow:run")
	if got := embedRequest(t, handler, token, http.MethodPut, path, eventStreamDraft("Embeddable")); got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), eventStreamRefusal) {
		t.Errorf("save = %d, want 403 saying why (body: %s)", got.Code, got.Body)
	}
	// Nor when the owner's own revision has one.
	requestJSON[workflowResource](t, handler, http.MethodPut, path, eventStreamDraft("Embeddable"), http.StatusOK)
	runner := mintEmbedSession(t, handler, workflowID, "workflow:read", "workflow:run")
	if got := embedRequest(t, handler, runner, http.MethodPost, path+"/run", nil); got.Code != http.StatusForbidden {
		t.Errorf("run = %d, want 403 (body: %s)", got.Code, got.Body)
	}
}

func TestAKeyOfOneWorkflowHasNoEventStreams(t *testing.T) {
	server, keys := newAuthenticatedAPI(t, "tenant-a")
	scopes := []string{"workflow:read", "workflow:write", "workflow:run"}
	agent := mintScopedKey(t, server, keys["tenant-a"], "agent", map[string]any{"scopes": scopes})
	created := server.callJSON(t, http.MethodPost, "/api/v1/workflows", agent, eventStreamDraft("Whole workspace"), http.StatusCreated)
	workflowID, _ := created["id"].(string)
	bound := mintScopedKey(t, server, keys["tenant-a"], "bound agent", map[string]any{"scopes": scopes, "workflowId": workflowID})
	if got := server.call(t, http.MethodPut, "/api/v1/workflows/"+workflowID, bound, eventStreamDraft("Bound")); got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), eventStreamRefusal) {
		t.Errorf("save = %d, want 403 saying why (body: %s)", got.Code, got.Body)
	}
}
