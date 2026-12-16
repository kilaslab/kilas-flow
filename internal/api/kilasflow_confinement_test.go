package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The KilasFlow node reaches every workflow and execution of the workspace,
// and a run carries no caller, so the node would act with the tenant's whole
// authority for whoever saved or ran it. These tests read the refusals off
// the real surface: a confined caller may place the node only as far as its
// own authority goes.

func kilasFlowNode(id string, parameters map[string]any) workflow.Node {
	return workflow.Node{ID: id, Name: id, Type: "kilasflow.kilasflow", TypeVersion: workflow.V(1), Parameters: parameters}
}

func TestAnEmbedSessionCannotPlaceOrRunTheKilasFlowNode(t *testing.T) {
	handler, _, workflowID := embedServer(t)

	token := mintEmbedSession(t, handler, workflowID, "workflow:read", "workflow:write", "workflow:run")
	listing := documentReferencing("Embeddable", kilasFlowNode("list", map[string]any{}))
	got := embedRequest(t, handler, token, http.MethodPut, "/api/v1/workflows/"+workflowID, workflowDraft(listing))
	if got.Code != http.StatusForbidden {
		t.Fatalf("save status = %d, want 403 for a node that lists the workspace (body: %s)", got.Code, got.Body)
	}
	if body := got.Body.String(); !strings.Contains(body, "reaches every workflow and execution") || !strings.Contains(body, `node \"list\" is a KilasFlow node`) {
		t.Errorf("the refusal does not name the node and why: %s", body)
	}

	// Not even the owner's published revision lets a session run it: the
	// session's confinement is minted from that revision, so it would grant
	// the node type, and the node would then read every customer's
	// workflows for a guest confined to one.
	requestJSON[workflowResource](t, handler, http.MethodPut, "/api/v1/workflows/"+workflowID, workflowDraft(listing), http.StatusOK)
	requestJSON[workflowResource](t, handler, http.MethodPost, "/api/v1/workflows/"+workflowID+"/activate", nil, http.StatusOK)
	runner := mintEmbedSession(t, handler, workflowID, "workflow:read", "workflow:run")
	run := embedRequest(t, handler, runner, http.MethodPost, "/api/v1/workflows/"+workflowID+"/run", nil)
	if run.Code != http.StatusForbidden {
		t.Fatalf("run status = %d, want 403 for the owner's revision holding the node (body: %s)", run.Code, run.Body)
	}
	saveBack := embedRequest(t, handler, token, http.MethodPut, "/api/v1/workflows/"+workflowID, workflowDraft(listing))
	if saveBack.Code != http.StatusForbidden {
		t.Errorf("saving the owner's own document back = %d, want 403 (body: %s)", saveBack.Code, saveBack.Body)
	}
}

func TestAScopedKeyMayPlaceTheKilasFlowNodeOnlyToRead(t *testing.T) {
	server, keys := newAuthenticatedAPI(t, "tenant-a")
	tenantKey := keys["tenant-a"]

	agent := mintScopedKey(t, server, tenantKey, "agent", map[string]any{
		"scopes": []string{"workflow:read", "workflow:write", "workflow:run"},
	})
	reads := documentReferencing("Agent reads",
		kilasFlowNode("workflows", map[string]any{"filters": map[string]any{"tags": "nightly"}}),
		kilasFlowNode("execution", map[string]any{"resource": "execution", "operation": "get", "executionId": "={{ $json.id }}"}),
	)
	server.callJSON(t, http.MethodPost, "/api/v1/workflows", agent, workflowDraft(reads), http.StatusCreated)

	for name, node := range map[string]workflow.Node{
		"activate":         kilasFlowNode("on", map[string]any{"operation": "activate", "workflowId": "wf_other"}),
		"deactivate":       kilasFlowNode("off", map[string]any{"operation": "deactivate", "workflowId": "wf_other"}),
		"execution delete": kilasFlowNode("rm", map[string]any{"resource": "execution", "operation": "delete", "executionId": "exec_1"}),
		"by expression":    kilasFlowNode("any", map[string]any{"operation": "={{ $json.op }}"}),
	} {
		created := server.call(t, http.MethodPost, "/api/v1/workflows", agent, workflowDraft(documentReferencing("Agent writes", node)))
		if created.Code != http.StatusForbidden {
			t.Errorf("%s: create status = %d, want 403 (body: %s)", name, created.Code, created.Body)
			continue
		}
		if !strings.Contains(created.Body.String(), "agent token") {
			t.Errorf("%s: the refusal does not name the caller: %s", name, created.Body)
		}
	}

	// A revision the tenant saved with a writing node is the tenant's, but
	// the agent may not run it: the run is where the node would act.
	writes := documentReferencing("Tenant writes", kilasFlowNode("off", map[string]any{"operation": "deactivate", "workflowId": "wf_other"}))
	created := server.callJSON(t, http.MethodPost, "/api/v1/workflows", tenantKey, workflowDraft(writes), http.StatusCreated)
	workflowID, _ := created["id"].(string)
	run := server.call(t, http.MethodPost, "/api/v1/workflows/"+workflowID+"/run", agent, nil)
	if run.Code != http.StatusForbidden {
		t.Fatalf("agent run status = %d, want 403 for a revision that deactivates (body: %s)", run.Code, run.Body)
	}
	server.callJSON(t, http.MethodPost, "/api/v1/workflows/"+workflowID+"/run", tenantKey, nil, http.StatusAccepted)

	// A token bound to one workflow may not place the node at all: it is
	// confined to its own workflow's runs, and the node reads the others.
	bound := mintScopedKey(t, server, tenantKey, "bound agent", map[string]any{
		"scopes": []string{"workflow:read", "workflow:write", "workflow:run"}, "workflowId": workflowID,
	})
	updated := server.call(t, http.MethodPut, "/api/v1/workflows/"+workflowID, bound, workflowDraft(reads))
	if updated.Code != http.StatusForbidden || !strings.Contains(updated.Body.String(), "reaches every workflow and execution") {
		t.Errorf("bound save status = %d, want 403 naming the node (body: %s)", updated.Code, updated.Body)
	}
}
