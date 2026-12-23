package endpoints_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/endpoints"
)

// A fast endpoint is found from memory; a durable one of the same tenant is
// looked up for every request, as before, and gets the same answer whether the
// routes are remembered or not.
func TestTheRouterLooksUpOnlyDurableEndpointsEveryTime(t *testing.T) {
	store := &honouringStore{fakeStore: usersStore()}
	fast := 1 // GET /v1/users/:id
	store.bindings["tenant-a"][fast].Parameters = map[string]any{"options": map[string]any{"execution": "fast"}}
	pipeline := &recorder{}
	router := endpoints.NewRouter(store, pipeline, nil)
	serve := func(method, path, workflow string) (looked int) {
		t.Helper()
		before, calls := store.lookups, pipeline.calls
		pipeline.binding.WorkflowID = ""
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(method, path, nil))
		if workflow == "" {
			if pipeline.calls != calls || response.Code < 400 {
				t.Errorf("%s %s = %d, want no endpoint", method, path, response.Code)
			}
		} else if pipeline.binding.WorkflowID != workflow {
			t.Errorf("%s %s went to %q, want %q", method, path, pipeline.binding.WorkflowID, workflow)
		}
		return store.lookups - before
	}
	if serve(http.MethodGet, "/endpoints/acme000001/v1/users/7", "get-user") == 0 {
		t.Error("the first request was not looked up")
	}
	for range 50 {
		if looked := serve(http.MethodGet, "/endpoints/acme000001/v1/users/7", "get-user"); looked != 0 {
			t.Fatalf("a fast endpoint cost %d lookups", looked)
		}
	}
	if pipeline.params["id"] != "7" {
		t.Errorf("params = %v", pipeline.params)
	}
	// The more specific route still wins over the fast one, and is durable.
	if serve(http.MethodGet, "/endpoints/acme000001/v1/users/me", "me") == 0 {
		t.Error("a durable endpoint was served from memory")
	}
	if serve(http.MethodDelete, "/endpoints/acme000001/v1/users/7", "delete-user") == 0 {
		t.Error("a durable endpoint was served from memory")
	}
	// Another tenant's handle has routes of its own.
	if serve(http.MethodGet, "/endpoints/other00002/v1/users/7", "b-get-user") == 0 {
		t.Error("another tenant's endpoint was served from memory")
	}
	serve(http.MethodGet, "/endpoints/acme000001/v1/nothing", "")
	serve(http.MethodPatch, "/endpoints/acme000001/v1/users/7", "")
	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodHead, "/endpoints/acme000001/v1/users/8", nil))
	if pipeline.params["id"] != "8" {
		t.Error("HEAD did not reach the GET endpoint")
	}
}
