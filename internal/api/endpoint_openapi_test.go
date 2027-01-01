package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The workspace's own OpenAPI document lists its active endpoints with the
// workflow behind each, and nothing of another workspace's.
func TestTheEndpointsOpenAPIDocumentIsTheWorkspacesOwn(t *testing.T) {
	server, keys := newAuthenticatedAPI(t, "acme", "globex")
	acme, globex := keys["acme"], keys["globex"]

	created := server.callJSON(t, http.MethodPost, "/api/v1/workflows", acme, workflowDraft(workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, Name: "Orders API",
		Nodes: []workflow.Node{{
			ID: "place", Name: "Place order", Type: nodes.APIEndpointNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{
				"method": http.MethodPost, "version": "v1", "path": "/orders", "summary": "Place an order",
				"responseMode": "immediate", "authentication": "apiKey",
				"options": map[string]any{"bodySchema": `{"type":"object","required":["sku"],"properties":{"sku":{"type":"string"}}}`},
			},
		}},
		Connections: []workflow.Connection{},
		Settings:    map[string]any{},
	}), http.StatusCreated)
	id, _ := created["id"].(string)

	empty := server.callJSON(t, http.MethodGet, "/api/v1/endpoints/openapi.json", acme, nil, http.StatusOK)
	if paths, _ := empty["paths"].(map[string]any); len(paths) != 0 {
		t.Fatalf("an inactive endpoint is documented: %v", paths)
	}

	if recorder := server.call(t, http.MethodPost, "/api/v1/workflows/"+id+"/activate", acme, nil); recorder.Code != http.StatusOK {
		t.Fatalf("activate answered %d: %s", recorder.Code, recorder.Body)
	}

	document := server.callJSON(t, http.MethodGet, "/api/v1/endpoints/openapi.json", acme, nil, http.StatusOK)
	if document["openapi"] != "3.1.0" {
		t.Fatalf("openapi = %v", document["openapi"])
	}
	servers, _ := document["servers"].([]any)
	server0, _ := servers[0].(map[string]any)
	if url, _ := server0["url"].(string); !strings.HasPrefix(url, "/endpoints/") || len(url) != len("/endpoints/")+10 {
		t.Errorf("server url = %v, want /endpoints/<handle>", server0["url"])
	}
	paths, _ := document["paths"].(map[string]any)
	item, _ := paths["/v1/orders"].(map[string]any)
	operation, _ := item["post"].(map[string]any)
	if operation == nil || operation["summary"] != "Place an order" {
		t.Fatalf("paths = %v", paths)
	}
	origin, _ := operation["x-kilasflow-workflow"].(map[string]any)
	if origin["workflowId"] != id || origin["nodeId"] != "place" {
		t.Errorf("x-kilasflow-workflow = %v, want the workflow behind the endpoint", origin)
	}
	if _, ok := operation["requestBody"]; !ok {
		t.Error("the body schema is not documented")
	}

	other := server.callJSON(t, http.MethodGet, "/api/v1/endpoints/openapi.json", globex, nil, http.StatusOK)
	if paths, _ := other["paths"].(map[string]any); len(paths) != 0 {
		t.Fatalf("globex's document lists acme's endpoints: %v", paths)
	}
	if body := server.call(t, http.MethodGet, "/api/v1/endpoints/openapi.json", globex, nil).Body.String(); strings.Contains(body, id) {
		t.Error("globex's document names acme's workflow")
	}

	// The reference page: the workspace's own document in a sandboxed page,
	// without the workflow names, for the same callers, and nobody else.
	page := server.call(t, http.MethodGet, "/api/v1/endpoints/docs", acme, nil)
	if page.Code != http.StatusOK || !strings.HasPrefix(page.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("docs page = %d %s", page.Code, page.Header().Get("Content-Type"))
	}
	if policy := page.Header().Get("Content-Security-Policy"); !strings.Contains(policy, "sandbox allow-scripts") || strings.Contains(policy, "allow-same-origin") {
		t.Errorf("docs page policy = %q, want a sandbox without allow-same-origin", policy)
	}
	if body := page.Body.String(); !strings.Contains(body, "Place an order") || strings.Contains(body, id) {
		t.Error("the docs page does not carry acme's document, or names its workflow")
	}
	if body := server.call(t, http.MethodGet, "/api/v1/endpoints/docs", globex, nil).Body.String(); strings.Contains(body, "Place an order") {
		t.Error("globex's docs page shows acme's endpoints")
	}
	if anonymous := server.call(t, http.MethodGet, "/api/v1/endpoints/docs", "", nil); anonymous.Code != http.StatusUnauthorized {
		t.Errorf("anonymous docs page = %d, want 401", anonymous.Code)
	}
}
