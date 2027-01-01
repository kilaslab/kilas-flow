package endpoints_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/endpointaddr"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

const (
	stagingHandle      = "staging-abcdefgh22223333"
	otherStagingHandle = "staging-zzzzzzzz77777777"
)

// stagedStore has /v1/users on both sides of tenant-a, /v1/new on staging alone
// and /v1/old in production alone. tenant-b has a staging side too.
func stagedStore(execution string) *fakeStore {
	on := func(binding repository.WebhookBinding, staging bool) repository.WebhookBinding {
		binding.Staging = staging
		binding.Parameters = map[string]any{"options": map[string]any{"execution": execution}}
		return binding
	}
	return &fakeStore{
		handles: map[string]string{
			"acme000001": "tenant-a", stagingHandle: "tenant-a",
			"other00002": "tenant-b", otherStagingHandle: "tenant-b",
		},
		bindings: map[string][]repository.WebhookBinding{"tenant-a": {
			on(endpoint("tenant-a", "users", http.MethodGet, "v1", "/users"), false),
			on(endpoint("tenant-a", "old", http.MethodGet, "v1", "/old"), false),
			// What would take every address on the API host if it could.
			on(endpoint("tenant-a", "greedy", http.MethodGet, "", "/:a/:b/:c/:d"), false),
			on(endpoint("tenant-a", "own", http.MethodGet, "", "/endpoints/:name"), false),
		}, "tenant-b": {on(endpoint("tenant-b", "orders", http.MethodGet, "v1", "/orders"), false)}},
		staging: map[string][]repository.WebhookBinding{
			"tenant-a": {
				on(endpoint("tenant-a", "users~staging", http.MethodGet, "v1", "/users"), true),
				on(endpoint("tenant-a", "new~staging", http.MethodGet, "v1", "/new"), true),
			},
			"tenant-b": {on(endpoint("tenant-b", "b~staging", http.MethodGet, "v1", "/users"), true)},
		},
	}
}

// Each side answers at its own handle, on the instance and on the API host, and
// a path only the other side has is a 404. Asked twice, so the second answer
// comes from memory for an endpoint that is remembered.
func TestStagingAndProductionAnswerAtTheirOwnAddresses(t *testing.T) {
	for _, execution := range []string{"durable", "fast"} {
		t.Run(execution, func(t *testing.T) {
			pipeline := &recorder{}
			router := newRouter(stagedStore(execution), pipeline).
				WithAddress(endpointaddr.New("https://api.example.com", "tenant-a").
					WithHosts(endpointaddr.NewHosts(hostStore{"api.beta.test": "tenant-b"}, "default", nil), "https://flows.example.com")).
				WithPublicDocs(docsFor{"tenant-a": true})
			cases := []struct{ host, path, workflow string }{
				{"flows.example.com", "/endpoints/acme000001/v1/users", "users"},
				{"flows.example.com", "/endpoints/acme000001/v1/new", ""},
				{"flows.example.com", "/endpoints/" + stagingHandle + "/v1/users", "users~staging"},
				{"flows.example.com", "/endpoints/STAGING-ABCDEFGH22223333/v1/users", "users~staging"},
				{"flows.example.com", "/endpoints/" + stagingHandle + "/v1/new", "new~staging"},
				{"flows.example.com", "/endpoints/" + stagingHandle + "/v1/old", ""},
				{"flows.example.com", "/endpoints/staging-aaaaaaaaaaaaaaaa/v1/users", ""},
				{"flows.example.com", "/endpoints/" + otherStagingHandle + "/v1/users", "b~staging"},
				{"api.example.com", "/v1/users", "users"},
				{"api.example.com", "/v1/new", ""},
				{"api.example.com", "/endpoints/" + stagingHandle + "/v1/users", "users~staging"},
				// A greedy production route matches these paths, and they
				// still never reach production.
				{"api.example.com", "/endpoints/" + stagingHandle + "/v1/old", ""},
				{"api.example.com", "/endpoints/staging-aaaaaaaaaaaaaaaa/v1/users", ""},
				{"api.example.com", "/endpoints/" + otherStagingHandle + "/v1/users", ""},
				{"api.example.com", "/endpoints/" + stagingHandle, ""},
				// A workspace's own host keeps the same two sides, and neither
				// side of another workspace.
				{"api.beta.test", "/v1/orders", "orders"},
				{"api.beta.test", "/v1/users", ""},
				{"api.beta.test", "/endpoints/" + otherStagingHandle + "/v1/users", "b~staging"},
				{"api.beta.test", "/endpoints/" + otherStagingHandle + "/v1/orders", ""},
				{"api.beta.test", "/endpoints/" + stagingHandle + "/v1/users", ""},
				{"api.beta.test", "/endpoints/acme000001/v1/users", ""},
				// Anything not written like a staging handle stays the user's own.
				{"api.example.com", "/endpoints/staging-rooms", "own"},
				{"api.example.com", "/a/b/c/d", "greedy"},
				// The reference is production's. Staging has none in public.
				{"flows.example.com", "/endpoints/" + stagingHandle + "/openapi.json", ""},
				{"flows.example.com", "/endpoints/" + stagingHandle + "/docs", ""},
			}
			for range 2 {
				for _, item := range cases {
					calls := pipeline.calls
					request := httptest.NewRequest(http.MethodGet, item.path, nil)
					request.Host = item.host
					response := httptest.NewRecorder()
					router.ServeHTTP(response, request)
					switch {
					case item.workflow == "":
						if response.Code != http.StatusNotFound || pipeline.calls != calls {
							t.Errorf("%s%s = %d, served %q, want 404", item.host, item.path, response.Code, pipeline.binding.WorkflowID)
						}
					case pipeline.calls != calls+1 || pipeline.binding.WorkflowID != item.workflow:
						t.Errorf("%s%s served %q (%d), want %q", item.host, item.path, pipeline.binding.WorkflowID, response.Code, item.workflow)
					}
				}
			}
		})
	}
}

// A listing that mixed up the sides serves neither.
func TestTheRouterServesNoBindingOfTheOtherSide(t *testing.T) {
	store := stagedStore("durable")
	store.bindings["tenant-a"], store.staging["tenant-a"] = store.staging["tenant-a"], store.bindings["tenant-a"]
	pipeline := &recorder{}
	router := newRouter(store, pipeline)
	for _, handle := range []string{"acme000001", stagingHandle} {
		if response := serve(router, http.MethodGet, "/endpoints/"+handle+"/v1/users", nil); response.Code != http.StatusNotFound || pipeline.calls != 0 {
			t.Errorf("%s = %d, want 404", handle, response.Code)
		}
	}
}
