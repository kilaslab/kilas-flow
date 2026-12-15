package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/nodes"
)

type endpointWorkflowResource struct {
	Document struct {
		SchemaVersion int              `json:"schemaVersion"`
		Name          string           `json:"name"`
		Nodes         []map[string]any `json:"nodes"`
		Connections   []map[string]any `json:"connections"`
		Settings      map[string]any   `json:"settings"`
	} `json:"document"`
}

func endpointRoutes(resource endpointWorkflowResource) map[string]map[string]any {
	routes := map[string]map[string]any{}
	for _, node := range resource.Document.Nodes {
		if node["type"] != "kilasflow.apiEndpoint" {
			continue
		}
		parameters, _ := node["parameters"].(map[string]any)
		routes[parameters["method"].(string)+" "+parameters["path"].(string)] = parameters
	}
	return routes
}

// The draft names the caller's own table, and is accepted as it stands by the
// route that creates workflows: nothing about it is special once saved.
func TestADatastoresRESTAPIDraftCreatesAsAWorkflow(t *testing.T) {
	db, engine := sharedDatastoreDB(t)
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	handler := newTestServer(t, api.Deps{
		DB: db, Datastores: engine, Tenants: fixedTenant{id: "tenant-a"}, NodeRegistry: registry,
		Workflows: repository.NewWorkflowStore(db.DB).WithWebhooks(webhook.Extract(registry, nodes.WebhookPath)),
	})
	table := createDatastoreWithColumns(t, handler, "Order Lines", [2]string{"sku", "string"}, [2]string{"qty", "number"})

	draft := requestJSON[endpointWorkflowResource](t, handler, http.MethodGet,
		"/api/v1/datastores/"+table.ID+"/endpoint-workflow", nil, http.StatusOK)
	if draft.Document.Name != "Order Lines API" || len(endpointRoutes(draft)) != 5 {
		t.Fatalf("draft = %s with routes %v", draft.Document.Name, endpointRoutes(draft))
	}
	if _, ok := endpointRoutes(draft)["GET /order-lines/:id"]; !ok {
		t.Errorf("routes = %v, want them under /order-lines", endpointRoutes(draft))
	}
	for _, node := range draft.Document.Nodes {
		if node["type"] != "kilasflow.datastore" {
			continue
		}
		locator, _ := node["parameters"].(map[string]any)["dataTableId"].(map[string]any)
		if locator["value"] != table.ID {
			t.Errorf("%s reads %v, want %s", node["name"], locator["value"], table.ID)
		}
	}

	created := requestJSON[struct {
		ID string `json:"id"`
	}](t, handler, http.MethodPost, "/api/v1/workflows", draft.Document, http.StatusCreated)
	if created.ID == "" {
		t.Fatal("the created workflow has no id")
	}
}

func TestADatastoresRESTAPIDraftTakesItsOptions(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	table := createDatastoreWithColumns(t, handler, "Products", [2]string{"sku", "string"})

	draft := requestJSON[endpointWorkflowResource](t, handler, http.MethodGet,
		"/api/v1/datastores/"+table.ID+"/endpoint-workflow?resource=items&version=v2&authentication=none&operations=get,%20list",
		nil, http.StatusOK)
	routes := endpointRoutes(draft)
	if len(routes) != 2 {
		t.Fatalf("routes = %v, want list and get", routes)
	}
	for _, route := range []string{"GET /items", "GET /items/:id"} {
		parameters, ok := routes[route]
		if !ok || parameters["version"] != "v2" || parameters["authentication"] != "none" {
			t.Errorf("%s = %v", route, parameters)
		}
	}

	for _, query := range []string{
		"resource=Items", "resource=a%22%29", "operations=list,truncate", "authentication=jwt", "version=one%20two",
	} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet,
			"/api/v1/datastores/"+table.ID+"/endpoint-workflow?"+query, nil))
		if recorder.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s = %d %s, want 422", query, recorder.Code, recorder.Body)
		}
	}
}

func TestAnotherTenantsDatastoreHasNoRESTAPIDraft(t *testing.T) {
	db, engine := sharedDatastoreDB(t)
	a := newTestServer(t, api.Deps{DB: db, Datastores: engine, Tenants: fixedTenant{id: "tenant-a"}})
	b := newTestServer(t, api.Deps{DB: db, Datastores: engine, Tenants: fixedTenant{id: "tenant-b"}})
	private := createDatastoreWithColumns(t, a, "Private", [2]string{"email", "string"})

	recorder := httptest.NewRecorder()
	b.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/datastores/"+private.ID+"/endpoint-workflow", nil))
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("tenant-b drafting tenant-a's table = %d %s, want 404", recorder.Code, recorder.Body)
	}
	var problem map[string]any
	_ = json.Unmarshal(recorder.Body.Bytes(), &problem)
	if detail, _ := problem["detail"].(string); detail != "" && (strings.Contains(detail, "Private") || strings.Contains(detail, "email")) {
		t.Errorf("the 404 names the table: %q", detail)
	}
}

// A datastore session drafts its own table's API and reads every other table,
// in its tenant or another, as unknown; a workflow session reaches none.
func TestEmbedSessionsDraftOnlyTheirOwnDatastoresAPI(t *testing.T) {
	issuer := embedIssuer(t)
	handler := newDatastoreEmbedAPI(t, "tenant-a", issuer)
	mine := createDatastoreWithColumns(t, handler, "Mine", [2]string{"email", "string"})
	theirs := createDatastoreWithColumns(t, handler, "Theirs", [2]string{"email", "string"})

	token := datastoreToken(t, issuer, mine.ID, embed.ScopeDatastoreRead)
	if got := embedRequest(t, handler, token, http.MethodGet, "/api/v1/datastores/"+mine.ID+"/endpoint-workflow", nil); got.Code != http.StatusOK {
		t.Errorf("own draft = %d %s, want 200", got.Code, got.Body)
	}
	if got := embedRequest(t, handler, token, http.MethodGet, "/api/v1/datastores/"+theirs.ID+"/endpoint-workflow", nil); got.Code != http.StatusNotFound {
		t.Errorf("sibling's draft = %d %s, want 404", got.Code, got.Body)
	}

	_, workflowToken, err := issuer.Issue(embed.Request{
		TenantID: "tenant-a", WorkflowID: "wf_1", Scopes: []embed.Scope{embed.ScopeRead}, Origin: hostOrigin,
	})
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}
	if got := embedRequest(t, handler, workflowToken, http.MethodGet, "/api/v1/datastores/"+mine.ID+"/endpoint-workflow", nil); got.Code != http.StatusForbidden {
		t.Errorf("workflow session's draft = %d %s, want 403", got.Code, got.Body)
	}
}
