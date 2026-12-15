package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func endpointDraft(name, method, path string) workflowDraftRequest {
	return workflowDraft(workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, Name: name,
		Nodes: []workflow.Node{{
			ID: "endpoint", Name: "Endpoint", Type: nodes.APIEndpointNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{
				"method": method, "version": "v1", "path": path,
				"responseMode": "immediate", "authentication": "none",
			},
		}},
		Connections: []workflow.Connection{},
		Settings:    map[string]any{},
	})
}

// An embed session may not activate an endpoint that answers requests another
// workflow of its tenant already serves — a literal route over that
// workflow's parameter route would take them — and no refusal it reads names
// the other workflow. The tenant's own key may, as before, and is still told
// which workflow holds a route.
func TestAnEmbedSessionCannotTakeOverAnotherWorkflowsEndpoint(t *testing.T) {
	server, keys := newAuthenticatedAPI(t, "acme")
	acme := keys["acme"]
	create := func(name, method, path string) string {
		created := server.callJSON(t, http.MethodPost, "/api/v1/workflows", acme, endpointDraft(name, method, path), http.StatusCreated)
		id, _ := created["id"].(string)
		return id
	}
	activateAs := func(token, id string) (int, string) {
		recorder := embedRequest(t, server.handler, token, http.MethodPost, "/api/v1/workflows/"+id+"/activate", nil)
		return recorder.Code, recorder.Body.String()
	}

	other := create("Another customer's users", http.MethodGet, "/users/:id")
	if recorder := server.call(t, http.MethodPost, "/api/v1/workflows/"+other+"/activate", acme, nil); recorder.Code != http.StatusOK {
		t.Fatalf("tenant activation = %d %s", recorder.Code, recorder.Body)
	}

	for _, c := range []struct{ name, method, path string }{
		{"a literal over the parameter", http.MethodGet, "/users/me"},
		{"the same shape", http.MethodGet, "/users/:userId"},
	} {
		t.Run(c.name, func(t *testing.T) {
			mine := create("Mine", c.method, c.path)
			token := mintEmbedSessionAs(t, server, acme, mine, "workflow:read", "workflow:activate")
			status, body := activateAs(token, mine)
			if status != http.StatusConflict {
				t.Fatalf("embed activation = %d %s, want 409", status, body)
			}
			if strings.Contains(body, other) {
				t.Fatalf("the refusal names the other workflow: %s", body)
			}
			stored := server.callJSON(t, http.MethodGet, "/api/v1/workflows/"+mine, acme, nil, http.StatusOK)
			if stored["active"] == true {
				t.Fatal("the refused workflow is active")
			}
		})
	}

	t.Run("what serves other requests activates", func(t *testing.T) {
		for _, c := range []struct{ method, path string }{
			{http.MethodPost, "/users/me"},
			{http.MethodGet, "/users/me/settings"},
			{http.MethodGet, "/accounts/:id"},
		} {
			mine := create("Mine", c.method, c.path)
			token := mintEmbedSessionAs(t, server, acme, mine, "workflow:read", "workflow:activate")
			if status, body := activateAs(token, mine); status != http.StatusOK {
				t.Errorf("embed activation of %s %s = %d %s, want 200", c.method, c.path, status, body)
			}
		}
	})

	t.Run("the tenant's key keeps its say", func(t *testing.T) {
		mine := create("Tenant's me", http.MethodGet, "/users/me")
		if recorder := server.call(t, http.MethodPost, "/api/v1/workflows/"+mine+"/activate", acme, nil); recorder.Code != http.StatusOK {
			t.Fatalf("tenant activation of an overlapping literal = %d %s, want 200", recorder.Code, recorder.Body)
		}
		// Once the tenant activated it, an editor session on it can publish
		// it again without being refused its own route.
		token := mintEmbedSessionAs(t, server, acme, mine, "workflow:read", "workflow:activate")
		if status, body := activateAs(token, mine); status != http.StatusOK {
			t.Fatalf("embed re-activation of a tenant-approved route = %d %s, want 200", status, body)
		}
		same := create("Same shape", http.MethodGet, "/users/:userId")
		recorder := server.call(t, http.MethodPost, "/api/v1/workflows/"+same+"/activate", acme, nil)
		if recorder.Code != http.StatusConflict || !strings.Contains(recorder.Body.String(), other) {
			t.Fatalf("tenant conflict = %d %s, want 409 naming %s", recorder.Code, recorder.Body, other)
		}
	})
}
