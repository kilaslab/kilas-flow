package endpoints_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/apiroute"
	"github.com/kilaslab/kilas-flow/internal/endpointaddr"
	"github.com/kilaslab/kilas-flow/internal/endpoints"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// fakeStore holds endpoints per tenant behind handles, like the real store.
type fakeStore struct {
	handles  map[string]string // handle -> tenant
	bindings map[string][]repository.WebhookBinding
	staging  map[string][]repository.WebhookBinding
	// leak, when set, is returned for every tenant's listing: it is how a
	// store bug that crossed tenants would look to the router.
	leak []repository.WebhookBinding
}

// EndpointHandle skips staging handles, which the real store keeps in a column
// of their own.
func (f *fakeStore) EndpointHandle(_ context.Context, tenant repository.TenantScope) (string, error) {
	for handle, owner := range f.handles {
		if owner == tenant.ID && !repository.IsStagingHandle(handle) {
			return handle, nil
		}
	}
	return "", repository.ErrNotFound
}

func (f *fakeStore) StagingHandle(_ context.Context, tenant repository.TenantScope) (string, error) {
	for handle, owner := range f.handles {
		if owner == tenant.ID && repository.IsStagingHandle(handle) {
			return handle, nil
		}
	}
	return "", repository.ErrNotFound
}

func (f *fakeStore) TenantForEndpointHandle(_ context.Context, handle string) (string, error) {
	// Like the real store, handles match without regard to case.
	if tenant, ok := f.handles[strings.ToLower(handle)]; ok {
		return tenant, nil
	}
	return "", repository.ErrNotFound
}

func (f *fakeStore) Endpoints(_ context.Context, tenant repository.TenantScope) ([]repository.WebhookBinding, error) {
	return append(append([]repository.WebhookBinding{}, f.bindings[tenant.ID]...), f.leak...), nil
}

func (f *fakeStore) StagingEndpoints(_ context.Context, tenant repository.TenantScope) ([]repository.WebhookBinding, error) {
	return append(append([]repository.WebhookBinding{}, f.staging[tenant.ID]...), f.leak...), nil
}

func endpoint(tenant, workflowID, method, version, path string) repository.WebhookBinding {
	pattern := apiroute.MustParse(version, path)
	return repository.WebhookBinding{
		TenantID: tenant, WorkflowID: workflowID, NodeID: "endpoint", Method: method,
		Route: workflowID + "-route", Path: pattern.Display, Parameters: map[string]any{},
		Endpoint: &repository.EndpointRoute{Version: pattern.Version, Pattern: pattern.Display, Key: pattern.Key},
	}
}

// recorder is the pipeline: it records which binding it was handed.
type recorder struct {
	binding repository.WebhookBinding
	params  map[string]any
	calls   int
}

func (r *recorder) ServeEndpoint(w http.ResponseWriter, _ *http.Request, binding repository.WebhookBinding, params map[string]any) {
	r.binding, r.params = binding, params
	r.calls++
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(binding.WorkflowID))
}

func newRouter(store *fakeStore, pipeline *recorder) *endpoints.Router {
	return endpoints.NewRouter(store, pipeline, func(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding) {
		w.Header().Set("Access-Control-Allow-Origin", r.Header.Get("Origin"))
		w.Header().Set("X-Test-CORS-From", binding.WorkflowID)
	})
}

func serve(router http.Handler, method, target string, header http.Header) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, target, nil)
	for name, values := range header {
		request.Header[name] = values
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func usersStore() *fakeStore {
	return &fakeStore{
		handles: map[string]string{"acme000001": "tenant-a", "other00002": "tenant-b"},
		bindings: map[string][]repository.WebhookBinding{
			"tenant-a": {
				endpoint("tenant-a", "list-users", http.MethodGet, "v1", "/users"),
				endpoint("tenant-a", "get-user", http.MethodGet, "v1", "/users/:id"),
				endpoint("tenant-a", "me", http.MethodGet, "v1", "/users/me"),
				endpoint("tenant-a", "delete-user", http.MethodDelete, "v1", "/users/:id"),
				endpoint("tenant-a", "create-user", http.MethodPost, "v1", "/users"),
				endpoint("tenant-a", "get-user-v2", http.MethodGet, "v2", "/users/:id"),
				endpoint("tenant-a", "order-line", http.MethodGet, "v1", "/orders/:orderId/lines/:line"),
				endpoint("tenant-a", "root", http.MethodGet, "", "/"),
			},
			"tenant-b": {
				endpoint("tenant-b", "b-get-user", http.MethodGet, "v1", "/users/:id"),
			},
		},
	}
}

func TestRouterMatchesMethodAndPattern(t *testing.T) {
	cases := []struct {
		name, method, target, workflow string
		params                         map[string]any
	}{
		{"collection", http.MethodGet, "/endpoints/acme000001/v1/users", "list-users", map[string]any{}},
		{"trailing slash is the same path", http.MethodGet, "/endpoints/acme000001/v1/users/", "list-users", map[string]any{}},
		{"parameter", http.MethodGet, "/endpoints/acme000001/v1/users/42", "get-user", map[string]any{"id": "42"}},
		{"a literal beats a parameter", http.MethodGet, "/endpoints/acme000001/v1/users/me", "me", map[string]any{}},
		{"a parameter still serves a method the literal lacks", http.MethodDelete, "/endpoints/acme000001/v1/users/me", "delete-user", map[string]any{"id": "me"}},
		{"another method on the same path", http.MethodPost, "/endpoints/acme000001/v1/users", "create-user", map[string]any{}},
		{"the version selects the endpoint", http.MethodGet, "/endpoints/acme000001/v2/users/7", "get-user-v2", map[string]any{"id": "7"}},
		{"two parameters", http.MethodGet, "/endpoints/acme000001/v1/orders/o-1/lines/3", "order-line", map[string]any{"orderId": "o-1", "line": "3"}},
		{"a value is decoded once", http.MethodGet, "/endpoints/acme000001/v1/users/a%20b%25c", "get-user", map[string]any{"id": "a b%c"}},
		{"HEAD is served by GET", http.MethodHead, "/endpoints/acme000001/v1/users/9", "get-user", map[string]any{"id": "9"}},
		{"an endpoint with no version at the root", http.MethodGet, "/endpoints/acme000001", "root", map[string]any{}},
		{"the root with a slash", http.MethodGet, "/endpoints/acme000001/", "root", map[string]any{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pipeline := &recorder{}
			response := serve(newRouter(usersStore(), pipeline), tc.method, tc.target, nil)
			if response.Code != http.StatusOK || pipeline.calls != 1 {
				t.Fatalf("status = %d, calls = %d, body %s", response.Code, pipeline.calls, response.Body)
			}
			if pipeline.binding.WorkflowID != tc.workflow {
				t.Fatalf("served %q, want %q", pipeline.binding.WorkflowID, tc.workflow)
			}
			if len(pipeline.params) != len(tc.params) {
				t.Fatalf("params = %v, want %v", pipeline.params, tc.params)
			}
			for name, want := range tc.params {
				if pipeline.params[name] != want {
					t.Fatalf("params[%s] = %v, want %v", name, pipeline.params[name], want)
				}
			}
		})
	}
}

func TestRouterRefusesWhatNoEndpointAnswers(t *testing.T) {
	for _, target := range []string{
		"/endpoints/unknown123/v1/users",          // no such handle
		"/endpoints/acme000001/v3/users/1",        // no such version
		"/endpoints/acme000001/v1/users/1/extra",  // longer than every pattern
		"/endpoints/acme000001/v1/Users",          // literals are case-sensitive
		"/endpoints/acme000001/v1/users/a%2Fb",    // an encoded slash is not a value
		"/endpoints/acme000001/v1/users//1",       // empty segment
		"/endpoints/acme000001/v1/users/../users", // dot segment
		"/endpoints/acme000001/v1/users/%2e%2e",   // an encoded one, which would reach :id
		"/endpoints/",
		"/endpoints",
	} {
		pipeline := &recorder{}
		response := serve(newRouter(usersStore(), pipeline), http.MethodGet, target, nil)
		if response.Code != http.StatusNotFound || pipeline.calls != 0 {
			t.Errorf("%s: status = %d, calls = %d, want 404 and no run", target, response.Code, pipeline.calls)
		}
		if got := response.Header().Get("Content-Type"); got != "application/problem+json" {
			t.Errorf("%s: content type = %q", target, got)
		}
	}
}

func TestRouterAnswers405WithAllow(t *testing.T) {
	pipeline := &recorder{}
	response := serve(newRouter(usersStore(), pipeline), http.MethodPatch, "/endpoints/acme000001/v1/users/5", nil)
	if response.Code != http.StatusMethodNotAllowed || pipeline.calls != 0 {
		t.Fatalf("status = %d, calls = %d, want 405 and no run", response.Code, pipeline.calls)
	}
	// /users/5 matches /users/:id only (GET, DELETE); /users/me's GET is not
	// offered for a path it does not match.
	if got, want := response.Header().Get("Allow"), "DELETE, GET, HEAD, OPTIONS"; got != want {
		t.Fatalf("Allow = %q, want %q", got, want)
	}
	// A path where only a literal endpoint matches on another method.
	response = serve(newRouter(usersStore(), pipeline), http.MethodPut, "/endpoints/acme000001/v1/users", nil)
	if got, want := response.Header().Get("Allow"), "GET, HEAD, OPTIONS, POST"; response.Code != http.StatusMethodNotAllowed || got != want {
		t.Fatalf("status %d Allow = %q, want 405 %q", response.Code, got, want)
	}
}

func TestRouterPreflightUsesTheRequestedMethodsEndpoint(t *testing.T) {
	pipeline := &recorder{}
	response := serve(newRouter(usersStore(), pipeline), http.MethodOptions, "/endpoints/acme000001/v1/users", http.Header{
		"Origin":                         {"https://app.example"},
		"Access-Control-Request-Method":  {"POST"},
		"Access-Control-Request-Headers": {"content-type, authorization"},
	})
	if response.Code != http.StatusNoContent || pipeline.calls != 0 {
		t.Fatalf("status = %d, calls = %d, want 204 and no run", response.Code, pipeline.calls)
	}
	if got := response.Header().Get("X-Test-CORS-From"); got != "create-user" {
		t.Fatalf("CORS answer came from %q, want the POST endpoint", got)
	}
	if got := response.Header().Get("Access-Control-Allow-Methods"); got != "GET, HEAD, OPTIONS, POST" {
		t.Fatalf("Allow-Methods = %q", got)
	}
	if got := response.Header().Get("Access-Control-Allow-Headers"); got != "content-type, authorization" {
		t.Fatalf("Allow-Headers = %q", got)
	}

	// A method no endpoint answers gets the list and no origin, which a
	// browser treats as a refusal.
	response = serve(newRouter(usersStore(), pipeline), http.MethodOptions, "/endpoints/acme000001/v1/users", http.Header{
		"Origin": {"https://app.example"}, "Access-Control-Request-Method": {"DELETE"},
	})
	if response.Code != http.StatusNoContent || response.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("status = %d, origin = %q, want 204 and no origin", response.Code, response.Header().Get("Access-Control-Allow-Origin"))
	}

	// A path nothing answers is a 404, preflight or not.
	response = serve(newRouter(usersStore(), pipeline), http.MethodOptions, "/endpoints/acme000001/v1/nothing", nil)
	if response.Code != http.StatusNotFound {
		t.Fatalf("preflight on an unknown path = %d, want 404", response.Code)
	}
}

func TestRouterKeepsTenantsApart(t *testing.T) {
	store := usersStore()
	pipeline := &recorder{}
	router := newRouter(store, pipeline)

	// The same pattern in two tenants: each handle reaches its own.
	if response := serve(router, http.MethodGet, "/endpoints/other00002/v1/users/1", nil); response.Code != http.StatusOK ||
		pipeline.binding.WorkflowID != "b-get-user" || pipeline.binding.TenantID != "tenant-b" {
		t.Fatalf("tenant B's handle served %q of %q (status %d)", pipeline.binding.WorkflowID, pipeline.binding.TenantID, response.Code)
	}
	if response := serve(router, http.MethodGet, "/endpoints/acme000001/v1/users/1", nil); response.Code != http.StatusOK ||
		pipeline.binding.TenantID != "tenant-a" {
		t.Fatalf("tenant A's handle served tenant %q (status %d)", pipeline.binding.TenantID, response.Code)
	}

	// Tenant B has no /users list, and tenant A's must not answer under B's
	// handle.
	calls := pipeline.calls
	if response := serve(router, http.MethodGet, "/endpoints/other00002/v1/users", nil); response.Code != http.StatusNotFound || pipeline.calls != calls {
		t.Fatalf("tenant B's handle reached another tenant's endpoint: status %d", response.Code)
	}

	// Defence in depth: even if a listing returned another tenant's row, the
	// router serves only rows of the tenant the handle named.
	store.leak = []repository.WebhookBinding{endpoint("tenant-a", "leaked", http.MethodGet, "v1", "/secret")}
	if response := serve(router, http.MethodGet, "/endpoints/other00002/v1/secret", nil); response.Code != http.StatusNotFound || pipeline.calls != calls {
		t.Fatalf("a row of another tenant was served: status %d", response.Code)
	}
}

// hostStore is the workspace hosts as the store gives them.
type hostStore map[string]string

func (store hostStore) EndpointHosts(context.Context) ([]repository.EndpointHost, error) {
	now, held := time.Now(), []repository.EndpointHost{}
	for host, tenant := range store {
		held = append(held, repository.EndpointHost{Host: host, TenantID: tenant, ProvenAt: &now})
	}
	return held, nil
}

// The API host serves its workspace at the root, with no handle, and only that
// workspace; a workspace's own host does the same for it; /endpoints/<handle>
// keeps answering on the instance. Its own test rather than a case of
// TestRouterKeepsTenantsApart: it needs a Host header and a router built
// WithAddress.
func TestRouterServesTheAPIHostsWorkspaceAtTheRoot(t *testing.T) {
	store := usersStore()
	pipeline := &recorder{}
	hosts := endpointaddr.NewHosts(hostStore{"api.beta.test": "tenant-b"}, "tenant-a", nil)
	router := newRouter(store, pipeline).WithAddress(endpointaddr.New("https://api.example.com", "tenant-a").
		WithHosts(hosts, "https://flows.example.com"))

	at := func(host, method, target string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, target, nil)
		request.Host = host
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		return response
	}
	onHost := func(method, target string) *httptest.ResponseRecorder { return at("api.example.com", method, target) }

	if response := onHost(http.MethodGet, "/v1/users/me"); response.Code != http.StatusOK || pipeline.binding.WorkflowID != "me" {
		t.Fatalf("host GET /v1/users/me served %q (status %d)", pipeline.binding.WorkflowID, response.Code)
	}
	if response := onHost(http.MethodGet, "/v1/users/7"); response.Code != http.StatusOK || pipeline.params["id"] != "7" {
		t.Fatalf("host GET /v1/users/7 params %v (status %d)", pipeline.params, response.Code)
	}
	if response := onHost(http.MethodGet, "/"); response.Code != http.StatusOK || pipeline.binding.WorkflowID != "root" {
		t.Fatalf("host GET / served %q (status %d)", pipeline.binding.WorkflowID, response.Code)
	}
	// Another workspace is not reachable through the host, by handle or otherwise.
	calls := pipeline.calls
	for _, target := range []string{"/endpoints/other00002/v1/users/1", "/other00002/v1/users/1"} {
		if response := onHost(http.MethodGet, target); response.Code != http.StatusNotFound || pipeline.calls != calls {
			t.Fatalf("host %s reached an endpoint: status %d", target, response.Code)
		}
	}
	// The handle address still answers on the instance, for both workspaces.
	if response := serve(router, http.MethodGet, "/endpoints/acme000001/v1/users/me", nil); response.Code != http.StatusOK {
		t.Fatalf("the handle address stopped answering: status %d", response.Code)
	}
	// The instance's own host serves endpoints under their handle only.
	if response := at("flows.example.com", http.MethodGet, "/v1/users/me"); response.Code != http.StatusNotFound {
		t.Fatalf("the instance's own host served an endpoint at its root: status %d", response.Code)
	}

	// The second workspace's own host serves it, and only it.
	if response := at("API.beta.test:443", http.MethodGet, "/v1/users/9"); response.Code != http.StatusOK ||
		pipeline.binding.WorkflowID != "b-get-user" || pipeline.params["id"] != "9" {
		t.Fatalf("workspace host GET /v1/users/9 served %q %v (status %d)", pipeline.binding.WorkflowID, pipeline.params, response.Code)
	}
	calls = pipeline.calls
	for _, target := range []string{"/v1/users", "/", "/v2/users/1", "/endpoints/acme000001/v1/users", "/acme000001/v1/users"} {
		if response := at("api.beta.test", http.MethodGet, target); response.Code != http.StatusNotFound || pipeline.calls != calls {
			t.Fatalf("workspace host %s reached the other workspace: status %d", target, response.Code)
		}
	}
	// And the API host does not reach the second workspace's endpoint either.
	if response := onHost(http.MethodGet, "/v1/users/9"); response.Code != http.StatusOK || pipeline.binding.WorkflowID != "get-user" {
		t.Fatalf("API host GET /v1/users/9 served %q, want its own workspace's", pipeline.binding.WorkflowID)
	}
}

func TestRouterWithoutAStoreIsUnavailable(t *testing.T) {
	response := serve(endpoints.NewRouter(nil, nil, nil), http.MethodGet, "/endpoints/acme000001/v1/users", nil)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", response.Code)
	}
	if !strings.Contains(response.Body.String(), "not available") {
		t.Fatalf("body = %s", response.Body)
	}
}

// awayStore is a store whose database stops answering, at the lookup of the
// handle or at the one of its endpoints.
type awayStore struct {
	*fakeStore
	handle, list error
}

func (s *awayStore) TenantForEndpointHandle(ctx context.Context, handle string) (string, error) {
	if s.handle != nil {
		return "", s.handle
	}
	return s.fakeStore.TenantForEndpointHandle(ctx, handle)
}

func (s *awayStore) Endpoints(ctx context.Context, tenant repository.TenantScope) ([]repository.WebhookBinding, error) {
	if s.list != nil {
		return nil, s.list
	}
	return s.fakeStore.Endpoints(ctx, tenant)
}

// A 404 tells a caller, and the caches and monitors in between, that an
// endpoint is gone. While the database is away nobody knows, whether the
// endpoint runs fast or not, so the caller is asked to come back.
func TestTheRouterAsksCallersToTryAgainWhileTheDatabaseIsAway(t *testing.T) {
	away := fmt.Errorf("%w: connection refused", repository.ErrUnavailable)
	for name, broken := range map[string]awayStore{"at the handle": {handle: away}, "at the endpoints": {list: away}} {
		for _, execution := range []string{"durable", "fast"} {
			store := &awayStore{fakeStore: usersStore()}
			for index := range store.bindings["tenant-a"] {
				store.bindings["tenant-a"][index].Parameters = map[string]any{"options": map[string]any{"execution": execution}}
			}
			pipeline := &recorder{}
			router := endpoints.NewRouter(store, pipeline, nil).WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil)))
			serve := func(method, path string) *httptest.ResponseRecorder {
				response := httptest.NewRecorder()
				router.ServeHTTP(response, httptest.NewRequest(method, path, nil))
				return response
			}
			store.handle, store.list = broken.handle, broken.list
			for _, method := range []string{http.MethodGet, http.MethodDelete, http.MethodOptions} {
				answer := serve(method, "/endpoints/acme000001/v1/users/7")
				if answer.Code != http.StatusServiceUnavailable || answer.Header().Get("Retry-After") == "" {
					t.Errorf("%s, %s %s = %d, Retry-After %q, want 503 and a time to try again", name, execution, method, answer.Code, answer.Header().Get("Retry-After"))
				}
				if strings.Contains(answer.Body.String(), "connection refused") {
					t.Errorf("%s: a stranger was told what failed inside: %s", name, answer.Body)
				}
			}
			if pipeline.calls != 0 {
				t.Errorf("%s: a request nobody could place ran a workflow", name)
			}
			store.handle, store.list = nil, nil
			if answer := serve(http.MethodGet, "/endpoints/acme000001/v1/users/7"); answer.Code != http.StatusOK {
				t.Errorf("%s: with the database back the endpoint answers %d", name, answer.Code)
			}
			if answer := serve(http.MethodGet, "/endpoints/nobody/v1/users/7"); answer.Code != http.StatusNotFound {
				t.Errorf("a handle nobody has answers %d, want 404", answer.Code)
			}
		}
	}
}
