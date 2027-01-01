package endpoints_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/endpointaddr"
	"github.com/kilaslab/kilas-flow/internal/endpoints"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// docsFor turns public docs on for the tenants it lists.
type docsFor map[string]bool

func (d docsFor) Enabled(_ context.Context, tenantID string) bool { return d[tenantID] }

func TestPublicDocsAreOffUntilTheWorkspaceTurnsThemOn(t *testing.T) {
	pipeline := &recorder{}
	for name, router := range map[string]http.Handler{
		"no policy":  newRouter(usersStore(), pipeline),
		"policy off": newRouter(usersStore(), pipeline).WithPublicDocs(docsFor{"tenant-b": true}),
	} {
		for _, target := range []string{"/endpoints/acme000001/docs", "/endpoints/acme000001/openapi.json"} {
			response := serve(router, http.MethodGet, target, nil)
			if response.Code != http.StatusNotFound || !strings.Contains(response.Body.String(), "No endpoint answers this path.") {
				t.Errorf("%s: GET %s = %d %s, want the plain 404", name, target, response.Code, response.Body)
			}
		}
	}
}

func TestPublicDocsDescribeOnlyTheirOwnWorkspace(t *testing.T) {
	store := usersStore()
	// Even a listing that leaked another tenant's row must not publish it.
	store.leak = []repository.WebhookBinding{endpoint("tenant-a", "leaked", http.MethodGet, "v1", "/secret")}
	router := newRouter(store, &recorder{}).WithPublicDocs(docsFor{"tenant-a": true, "tenant-b": true})

	response := serve(router, http.MethodGet, "/endpoints/other00002/openapi.json", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d %s", response.Code, response.Body)
	}
	for header, want := range map[string]string{
		"Content-Type": "application/json", "X-Content-Type-Options": "nosniff",
		"Cache-Control": "public, max-age=30", "Access-Control-Allow-Origin": "*",
	} {
		if got := response.Header().Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}
	var document struct {
		Servers []struct{ URL string } `json:"servers"`
		Paths   map[string]map[string]map[string]any
	}
	if err := json.Unmarshal(response.Body.Bytes(), &document); err != nil {
		t.Fatal(err)
	}
	if len(document.Paths) != 1 || document.Paths["/v1/users/{id}"] == nil {
		t.Fatalf("tenant B's document lists %v", keysOf(document.Paths))
	}
	if len(document.Servers) != 1 || document.Servers[0].URL != "/endpoints/other00002" {
		t.Errorf("servers = %v", document.Servers)
	}
	if strings.Contains(response.Body.String(), "x-kilasflow") || strings.Contains(response.Body.String(), "b-get-user") {
		t.Error("the published document names the workflow behind an endpoint")
	}

	page := serve(router, http.MethodGet, "/endpoints/other00002/docs", nil)
	if page.Code != http.StatusOK || !strings.HasPrefix(page.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("docs page = %d %s", page.Code, page.Header().Get("Content-Type"))
	}
	if !strings.Contains(page.Body.String(), "/endpoints/other00002/openapi.json") {
		t.Error("the page does not load its own workspace's document")
	}
	// The page renders tenant text with script on, so it runs as no origin
	// at all, like every other tenant-written response here.
	if policy := page.Header().Get("Content-Security-Policy"); !strings.Contains(policy, "sandbox allow-scripts") ||
		strings.Contains(policy, "allow-same-origin") {
		t.Errorf("page policy = %q, want a sandbox without allow-same-origin", policy)
	}

	head := serve(router, http.MethodHead, "/endpoints/other00002/openapi.json", nil)
	if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Length") != strconv.Itoa(response.Body.Len()) {
		t.Errorf("HEAD = %d with %d bytes, Content-Length %s", head.Code, head.Body.Len(), head.Header().Get("Content-Length"))
	}
	etag := response.Header().Get("ETag")
	if etag == "" {
		t.Fatal("no ETag")
	}
	for _, match := range []string{etag, "W/" + etag, `"other", ` + etag, "*"} {
		if again := serve(router, http.MethodGet, "/endpoints/other00002/openapi.json", http.Header{"If-None-Match": {match}}); again.Code != http.StatusNotModified || again.Body.Len() != 0 {
			t.Errorf("If-None-Match %s = %d, want 304", match, again.Code)
		}
	}
	if again := serve(router, http.MethodGet, "/endpoints/other00002/openapi.json", http.Header{"If-None-Match": {`"stale"`}}); again.Code != http.StatusOK {
		t.Errorf("a stale ETag = %d, want 200", again.Code)
	}
	// A handle typed in capitals resolves, and the document names the
	// canonical one rather than echoing the request.
	if upper := serve(router, http.MethodGet, "/endpoints/OTHER00002/openapi.json", nil); upper.Code != http.StatusOK ||
		strings.Contains(upper.Body.String(), "OTHER00002") {
		t.Errorf("uppercase handle = %d %s", upper.Code, upper.Body)
	}
	if post := serve(router, http.MethodPost, "/endpoints/other00002/openapi.json", nil); post.Code != http.StatusNotFound {
		t.Errorf("POST = %d, want 404", post.Code)
	}
	for _, target := range []string{"/endpoints/other00002/docs/", "/endpoints/other00002/v1/docs", "/endpoints/unknown001/docs"} {
		if response := serve(router, http.MethodGet, target, nil); response.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", target, response.Code)
		}
	}

	// On the API host, the workspace's reference is at the root, names the
	// host, and its page reads the document from the host; the handle address
	// names the host too, since that is where the workspace is served.
	hosted := newRouter(usersStore(), &recorder{}).WithPublicDocs(docsFor{"tenant-b": true}).
		WithAddress(endpointaddr.New("https://api.example.com", "tenant-b"))
	for _, target := range []string{"/openapi.json", "/endpoints/other00002/openapi.json"} {
		request := httptest.NewRequest(http.MethodGet, target, nil)
		if target == "/openapi.json" {
			request.Host = "api.example.com"
		}
		response := httptest.NewRecorder()
		hosted.ServeHTTP(response, request)
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"url": "https://api.example.com"`) {
			t.Errorf("GET %s = %d %s, want a document naming the host", target, response.Code, response.Body)
		}
	}
	request := httptest.NewRequest(http.MethodGet, "/docs", nil)
	request.Host = "api.example.com"
	hostPage := httptest.NewRecorder()
	hosted.ServeHTTP(hostPage, request)
	if hostPage.Code != http.StatusOK || !strings.Contains(hostPage.Body.String(), `"/openapi.json"`) {
		t.Errorf("host docs page = %d, want it to read /openapi.json", hostPage.Code)
	}
}

// The paths are not reserved: a workspace's own endpoint there answers, in any
// method, and the published reference steps aside.
func TestAnEndpointAtADocsPathWins(t *testing.T) {
	store := usersStore()
	store.bindings["tenant-a"] = append(store.bindings["tenant-a"],
		endpoint("tenant-a", "own-docs", http.MethodGet, "", "/docs"),
		endpoint("tenant-a", "own-spec", http.MethodPost, "", "/openapi.json"),
	)
	pipeline := &recorder{}
	router := newRouter(store, pipeline).WithPublicDocs(docsFor{"tenant-a": true})

	if response := serve(router, http.MethodGet, "/endpoints/acme000001/docs", nil); response.Code != http.StatusOK || response.Body.String() != "own-docs" {
		t.Errorf("GET docs = %d %q, want the workspace's own endpoint", response.Code, response.Body)
	}
	if response := serve(router, http.MethodGet, "/endpoints/acme000001/openapi.json", nil); response.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET openapi.json = %d, want 405 from the workspace's POST endpoint", response.Code)
	}
}

func keysOf[V any](object map[string]V) []string {
	list := make([]string, 0, len(object))
	for key := range object {
		list = append(list, key)
	}
	return list
}

// countingStore counts listings, and fails them on demand.
type countingStore struct {
	*fakeStore
	listings int
	fail     bool
}

func (c *countingStore) Endpoints(ctx context.Context, tenant repository.TenantScope) ([]repository.WebhookBinding, error) {
	c.listings++
	if c.fail {
		return nil, errors.New("database is down")
	}
	return c.fakeStore.Endpoints(ctx, tenant)
}

// An anonymous caller cannot make the instance describe a workspace's
// endpoints on every request: the document is built once and served from
// memory, so each request costs only the route lookup any 404 costs.
func TestThePublishedDocumentIsBuiltOnceAndServedFromMemory(t *testing.T) {
	store := &countingStore{fakeStore: usersStore()}
	router := endpoints.NewRouter(store, &recorder{}, nil).WithPublicDocs(docsFor{"tenant-a": true})

	first := serve(router, http.MethodGet, "/endpoints/acme000001/openapi.json", nil)
	if first.Code != http.StatusOK {
		t.Fatalf("status = %d", first.Code)
	}
	afterFirst := store.listings
	for range 10 {
		serve(router, http.MethodGet, "/endpoints/acme000001/openapi.json", nil)
	}
	// Each request still matches the path against the workspace's routes
	// (one listing), but none builds the document again (no second one).
	if got := store.listings - afterFirst; got != 10 {
		t.Errorf("ten more requests listed endpoints %d times, want 10 (the route lookup only)", got)
	}
}

func TestAPublishedDocumentThatCannotBeBuiltIsUnavailable(t *testing.T) {
	store := &countingStore{fakeStore: usersStore()}
	router := endpoints.NewRouter(store, &recorder{}, nil).WithPublicDocs(docsFor{"tenant-a": true})
	store.fail = true
	// The route lookup fails first and the router answers its usual 404; the
	// document is never served from a failed listing.
	response := serve(router, http.MethodGet, "/endpoints/acme000001/openapi.json", nil)
	if response.Code == http.StatusOK {
		t.Fatalf("status = %d, want a refusal", response.Code)
	}
}
