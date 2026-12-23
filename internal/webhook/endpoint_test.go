package webhook_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/endpoints"
	"github.com/kilaslab/kilas-flow/internal/freshcache"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// endpointDocument is an API Endpoint node followed by the given nodes in a
// chain, the way webhookDocument builds a webhook workflow.
func endpointDocument(name string, parameters map[string]any, extra ...workflow.Node) workflow.Document {
	document := webhookDocument(name, nil, extra...)
	document.Nodes[0] = workflow.Node{
		ID: "trigger", Name: "API Endpoint", Type: nodes.APIEndpointNodeType, TypeVersion: workflow.V(1),
		Parameters: parameters,
	}
	return document
}

// respondNode answers with body; a body starting with "{{" is an expression.
func respondNode(body string, code float64) workflow.Node {
	var value any = body
	if strings.HasPrefix(body, "{{") {
		value = map[string]any{"mode": "expression", "value": body}
	}
	return workflow.Node{
		ID: "respond", Name: "Respond", Type: nodes.RespondNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{
			"respondWith": "json", "responseCode": code, "responseBody": value,
		},
	}
}

// endpointServer is the router composition builds, over the harness's own
// handler, store and engine.
func (h harness) endpointServer(t *testing.T) (http.Handler, string) {
	t.Helper()
	handler, ok := h.handler.(*webhook.Handler)
	if !ok {
		t.Fatalf("harness handler is %T, want *webhook.Handler", h.handler)
	}
	handle, err := h.workflows.EndpointHandle(context.Background(), h.tenant)
	if err != nil {
		t.Fatalf("EndpointHandle() error = %v", err)
	}
	return endpoints.NewRouter(h.workflows, handler, webhook.ApplyCORS), "/endpoints/" + handle
}

// followingEndpointServer is endpointServer told of changes, as composition's is.
func (h harness) followingEndpointServer(t *testing.T, changes *freshcache.Changes) (http.Handler, string) {
	t.Helper()
	router, base := h.endpointServer(t)
	return router.(*endpoints.Router).Following(changes), base
}

// serveWhileDraining answers one request while a worker drains the queue
// alongside, because an endpoint answers from its Respond node and so waits
// for the run.
func (h harness) serveWhileDraining(handler http.Handler, request *http.Request) *httptest.ResponseRecorder {
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			if worked, _ := h.runtime.RunOnce(context.Background()); !worked {
				time.Sleep(2 * time.Millisecond)
			}
		}
	}()
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	close(stop)
	<-done
	return recorder
}

// The whole path a caller sees: activate a workflow whose API Endpoint is
// GET /v1/users/:id, call /endpoints/<handle>/v1/users/42?fields=name, and get
// the Respond node's answer built from the path parameter and the query.
func TestAPIEndpointAnswersFromItsRespondNodeEndToEnd(t *testing.T) {
	h := newHarness(t)
	h.activate(t, endpointDocument("Users API", map[string]any{
		"method": http.MethodGet, "version": "v1", "path": "/users/:id",
	}, respondNode(`{{ JSON.stringify({ id: $json.params.id, fields: $json.query.fields }) }}`, 200)))
	router, base := h.endpointServer(t)

	recorder := h.serveWhileDraining(router, httptest.NewRequest(http.MethodGet, base+"/v1/users/42?fields=name", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d (body %s), want 200 from the Respond node", recorder.Code, recorder.Body)
	}
	var body map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("body %q is not JSON: %v", recorder.Body, err)
	}
	if body["id"] != "42" || body["fields"] != "name" {
		t.Errorf("body = %#v, want id 42 and fields name", body)
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}

	// The run is an ordinary durable webhook execution of that workflow.
	record, err := h.runtime.Get(context.Background(), h.tenant, h.lastExecution(t))
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if record.Status != "succeeded" || record.Trigger != "webhook" {
		t.Errorf("execution = %s/%s, want a succeeded webhook run", record.Status, record.Trigger)
	}
}

// A POST endpoint reads its JSON body, a Respond node can set any status, and
// a second endpoint on the same collection path with another method is a
// separate route.
func TestAPIEndpointCreatesFromTheRequestBody(t *testing.T) {
	h := newHarness(t)
	h.activate(t, endpointDocument("Create", map[string]any{
		"method": http.MethodPost, "version": "v1", "path": "/users",
	}, respondNode(`{{ JSON.stringify({ created: $json.body.name }) }}`, 201)))
	h.activate(t, endpointDocument("List", map[string]any{
		"method": http.MethodGet, "version": "v1", "path": "/users",
	}, respondNode(`[]`, 200)))
	router, base := h.endpointServer(t)

	request := httptest.NewRequest(http.MethodPost, base+"/v1/users", strings.NewReader(`{"name":"Ayu"}`))
	request.Header.Set("Content-Type", "application/json")
	recorder := h.serveWhileDraining(router, request)
	if recorder.Code != http.StatusCreated || strings.TrimSpace(recorder.Body.String()) != `{"created":"Ayu"}` {
		t.Fatalf("POST = %d %s, want 201 {\"created\":\"Ayu\"}", recorder.Code, recorder.Body)
	}

	recorder = h.serveWhileDraining(router, httptest.NewRequest(http.MethodGet, base+"/v1/users", nil))
	if recorder.Code != http.StatusOK || strings.TrimSpace(recorder.Body.String()) != `[]` {
		t.Fatalf("GET = %d %s, want 200 []", recorder.Code, recorder.Body)
	}

	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodDelete, base+"/v1/users", nil))
	if recorder.Code != http.StatusMethodNotAllowed || recorder.Header().Get("Allow") != "GET, HEAD, OPTIONS, POST" {
		t.Errorf("DELETE = %d Allow %q, want 405 with GET, HEAD, OPTIONS, POST", recorder.Code, recorder.Header().Get("Allow"))
	}
}

// An endpoint answers only at its /endpoints address. Its binding has a minted
// route like any webhook's, and /webhook/<route> must not become a second door
// that skips the endpoint's own routing.
func TestAPIEndpointIsNotReachableThroughTheWebhookPath(t *testing.T) {
	h := newHarness(t)
	active := h.activate(t, endpointDocument("Users", map[string]any{
		"method": http.MethodPost, "version": "v1", "path": "/users",
	}, respondNode(`{}`, 200)))
	routes, err := h.workflows.WebhookRoutes(context.Background(), h.tenant, active.ID)
	if err != nil || len(routes) != 1 {
		t.Fatalf("WebhookRoutes() = %#v, %v; want one binding", routes, err)
	}
	if routes[0].Endpoint == nil || routes[0].Endpoint.Pattern != "/v1/users" {
		t.Fatalf("binding endpoint = %#v, want /v1/users", routes[0].Endpoint)
	}

	for _, method := range []string{http.MethodPost, http.MethodOptions} {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(method, "/webhook/"+routes[0].Route, strings.NewReader(`{}`))
		request.Header.Set("Origin", "https://app.example")
		request.Header.Set("Access-Control-Request-Method", http.MethodPost)
		h.handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusNotFound {
			t.Errorf("%s /webhook/<endpoint route> = %d, want 404", method, recorder.Code)
		}
	}
	if h.queuedCount() != 0 {
		t.Errorf("a request through /webhook queued %d executions, want none", h.queuedCount())
	}
}

// One tenant's handle never reaches another tenant's endpoint, even on the
// very same pattern, and a deactivated endpoint stops answering.
func TestAPIEndpointStaysInsideItsTenant(t *testing.T) {
	h := newHarness(t)
	other := h
	other.tenant = repository.TenantScope{ID: "tenant-other"}

	h.activate(t, endpointDocument("Mine", map[string]any{
		"method": http.MethodGet, "version": "v1", "path": "/ping",
	}, respondNode(`{"tenant":"default"}`, 200)))
	otherActive := other.activate(t, endpointDocument("Theirs", map[string]any{
		"method": http.MethodGet, "version": "v1", "path": "/ping",
	}, respondNode(`{"tenant":"other"}`, 200)))

	router, mine := h.endpointServer(t)
	_, theirs := other.endpointServer(t)
	if mine == theirs {
		t.Fatalf("two tenants share base %q", mine)
	}
	for base, want := range map[string]string{mine: `{"tenant":"default"}`, theirs: `{"tenant":"other"}`} {
		recorder := h.serveWhileDraining(router, httptest.NewRequest(http.MethodGet, base+"/v1/ping", nil))
		if recorder.Code != http.StatusOK || strings.TrimSpace(recorder.Body.String()) != want {
			t.Errorf("GET %s/v1/ping = %d %s, want 200 %s", base, recorder.Code, recorder.Body, want)
		}
	}

	if _, err := other.workflows.Deactivate(context.Background(), other.tenant, otherActive.ID); err != nil {
		t.Fatalf("Deactivate() error = %v", err)
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, theirs+"/v1/ping", nil))
	if recorder.Code != http.StatusNotFound {
		t.Errorf("deactivated endpoint = %d, want 404", recorder.Code)
	}
	recorder = h.serveWhileDraining(router, httptest.NewRequest(http.MethodGet, mine+"/v1/ping", nil))
	if recorder.Code != http.StatusOK {
		t.Errorf("the other tenant's deactivation took this endpoint down: %d", recorder.Code)
	}
}

// An API endpoint binds exactly the method its node names. An n8n-style
// multipleMethods list on the same node is ignored, so it cannot bind OPTIONS
// (which would turn every CORS preflight into a run) or anything else.
func TestAPIEndpointBindsOnlyItsOwnMethod(t *testing.T) {
	h := newHarness(t)
	active := h.activate(t, endpointDocument("One method", map[string]any{
		"method": http.MethodGet, "version": "v1", "path": "/things",
		"multipleMethods": true, "httpMethods": []any{http.MethodOptions, http.MethodPost},
	}, respondNode(`{}`, 200)))
	routes, err := h.workflows.WebhookRoutes(context.Background(), h.tenant, active.ID)
	if err != nil {
		t.Fatalf("WebhookRoutes() error = %v", err)
	}
	if len(routes) != 1 || routes[0].Method != http.MethodGet {
		t.Fatalf("bindings = %#v, want only GET", routes)
	}
}
