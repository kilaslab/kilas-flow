package webhook_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/nodes"
)

// requestLog keeps what the handler records, for a test to read.
type requestLog struct {
	mu   sync.Mutex
	rows []repository.EndpointRequest
}

func (log *requestLog) Record(request repository.EndpointRequest) {
	log.mu.Lock()
	defer log.mu.Unlock()
	log.rows = append(log.rows, request)
}

func (log *requestLog) take(t *testing.T) repository.EndpointRequest {
	t.Helper()
	log.mu.Lock()
	defer log.mu.Unlock()
	if len(log.rows) != 1 {
		t.Fatalf("recorded %d requests, want 1: %+v", len(log.rows), log.rows)
	}
	row := log.rows[0]
	log.rows = nil
	return row
}

func (h harness) withRequestLog() *requestLog {
	log := &requestLog{}
	h.handler.(*webhook.Handler).WithEndpointRequests(log)
	return log
}

// Each request an endpoint answers is recorded once, with the route it
// matched rather than the path sent, the status the caller got, the key it
// used and the run it started; and nothing the caller sent.
func TestEveryEndpointAnswerIsRecorded(t *testing.T) {
	h := newHarness(t)
	keys := h.withEndpointKeys(t)
	log := h.withRequestLog()
	stored := h.activate(t, endpointDocument("Users", map[string]any{
		"method": http.MethodGet, "version": "v1", "path": "/users/:id", "authentication": nodes.EndpointAuthAPIKey,
		"options": map[string]any{"rateLimit": float64(2), "querySchema": `{"type":"object","properties":{"page":{"type":"integer"}}}`},
	}, respondNode(`{{ JSON.stringify({ id: $json.params.id }) }}`, 201)))
	router, base := h.endpointServer(t)
	partner := h.mintKey(t, keys, h.tenant, repository.EndpointKeySpec{Name: "Partner"})
	prefix, secret, _ := auth.SplitEndpointKey(partner)

	call := func(method, path, key string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, base+path, nil)
		request.RemoteAddr = "203.0.113.7:4000"
		if key != "" {
			request.Header.Set("X-API-Key", key)
		}
		return h.serveWhileDraining(router, request)
	}

	// Answered by the Respond node: the run is named, and so is the key.
	if got := call(http.MethodGet, "/v1/users/secret-user-42?page=3", partner); got.Code != http.StatusCreated {
		t.Fatalf("status = %d (%s), want 201", got.Code, got.Body)
	}
	answered := log.take(t)
	if answered.Status != http.StatusCreated || answered.Method != http.MethodGet || answered.Pattern != "/v1/users/:id" ||
		answered.TenantID != h.tenant.ID || answered.WorkflowID != stored.ID || answered.NodeID != "trigger" ||
		answered.KeyPrefix != prefix || answered.ExecutionID != h.lastExecution(t) || answered.WorkflowVersionID == "" ||
		answered.At.IsZero() || answered.DurationMS < 0 {
		t.Fatalf("recorded = %+v", answered)
	}
	encoded, _ := json.Marshal(answered)
	for _, sent := range []string{"secret-user-42", "page", secret} {
		if strings.Contains(string(encoded), sent) {
			t.Errorf("the recorded row holds %q, which the caller sent: %s", sent, encoded)
		}
	}

	// Refused before a run: no run, no key.
	if got := call(http.MethodGet, "/v1/users/1", ""); got.Code != http.StatusUnauthorized {
		t.Fatalf("no key = %d, want 401", got.Code)
	}
	if refused := log.take(t); refused.Status != http.StatusUnauthorized || refused.ExecutionID != "" || refused.KeyPrefix != "" {
		t.Errorf("refused = %+v, want 401 with no run and no key", refused)
	}

	// A bad query is a 400 with the key that sent it.
	if got := call(http.MethodGet, "/v1/users/1?page=first", partner); got.Code != http.StatusBadRequest {
		t.Fatalf("bad query = %d, want 400", got.Code)
	}
	if invalid := log.take(t); invalid.Status != http.StatusBadRequest || invalid.ExecutionID != "" || invalid.KeyPrefix != prefix {
		t.Errorf("invalid = %+v, want 400 with the key and no run", invalid)
	}

	// The endpoint's own limit: the third call from this key in a minute.
	if got := call(http.MethodGet, "/v1/users/2", partner); got.Code != http.StatusTooManyRequests {
		t.Fatalf("over the limit = %d (%s), want 429", got.Code, got.Body)
	}
	if limited := log.take(t); limited.Status != http.StatusTooManyRequests || limited.ExecutionID != "" {
		t.Errorf("limited = %+v, want 429 with no run", limited)
	}
}

// A route the router cannot match is not an endpoint's request: it has no
// workflow to belong to, and logging it would let any caller fill the log.
func TestAnUnmatchedPathIsNotRecorded(t *testing.T) {
	h := newHarness(t)
	log := h.withRequestLog()
	h.activate(t, endpointDocument("Users", map[string]any{
		"method": http.MethodGet, "version": "v1", "path": "/users", "responseMode": nodes.ResponseModeImmediate,
	}))
	router, base := h.endpointServer(t)
	for _, request := range []*http.Request{
		httptest.NewRequest(http.MethodGet, base+"/v1/nothing-here", nil),
		httptest.NewRequest(http.MethodDelete, base+"/v1/users", nil),
		httptest.NewRequest(http.MethodGet, "/endpoints/not-a-handle/v1/users", nil),
	} {
		router.ServeHTTP(httptest.NewRecorder(), request)
	}
	if len(log.rows) != 0 {
		t.Errorf("recorded %+v, want nothing", log.rows)
	}
	request := httptest.NewRequest(http.MethodGet, base+"/v1/users", nil)
	router.ServeHTTP(httptest.NewRecorder(), request)
	if row := log.take(t); row.Status != http.StatusOK || row.ExecutionID == "" {
		t.Errorf("immediate answer = %+v, want 200 with its run", row)
	}
}

// A caller that hangs up before the run answers is recorded as 499, not as
// the empty 200 net/http would send to nobody.
func TestACallerThatLeftIsRecordedAs499(t *testing.T) {
	h := newHarness(t)
	log := h.withRequestLog()
	h.activate(t, endpointDocument("Slow", map[string]any{
		"method": http.MethodGet, "version": "v1", "path": "/slow",
	}, respondNode(`ok`, 200)))
	router, base := h.endpointServer(t)
	// Nothing drains the queue, so the run never answers and the caller
	// gives up while the endpoint waits for its Respond node.
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	request := httptest.NewRequest(http.MethodGet, base+"/v1/slow", nil).WithContext(ctx)
	router.ServeHTTP(httptest.NewRecorder(), request)
	if row := log.take(t); row.Status != repository.StatusClientClosed || row.ExecutionID == "" {
		t.Errorf("left = %+v, want 499 with the run it queued", row)
	}
}

// An endpoint serves its workflow's published version: a saved draft changes
// nothing a caller sees until it is published, and publishing an older
// version rolls the endpoint back. The log names the version that answered.
func TestAnEndpointServesThePublishedVersion(t *testing.T) {
	h := newHarness(t)
	log := h.withRequestLog()
	parameters := map[string]any{"method": http.MethodGet, "version": "v1", "path": "/greeting"}
	first := h.activate(t, endpointDocument("Greeting", parameters, respondNode(`{"say":"one"}`, 200)))
	router, base := h.endpointServer(t)
	ask := func() (string, string) {
		t.Helper()
		got := h.serveWhileDraining(router, httptest.NewRequest(http.MethodGet, base+"/v1/greeting", nil))
		if got.Code != http.StatusOK {
			t.Fatalf("status = %d (%s)", got.Code, got.Body)
		}
		return strings.TrimSpace(got.Body.String()), log.take(t).WorkflowVersionID
	}
	one := first.ActiveVersion.ID
	if body, version := ask(); body != `{"say":"one"}` || version != one {
		t.Fatalf("first = %s from %s, want one from %s", body, version, one)
	}

	draft := endpointDocument("Greeting", parameters, respondNode(`{"say":"two"}`, 200))
	draft.ID = first.ID
	if _, err := h.workflows.SaveDraft(context.Background(), h.tenant, draft); err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	if body, version := ask(); body != `{"say":"one"}` || version != one {
		t.Errorf("after a draft = %s from %s, want the published one", body, version)
	}

	second, err := h.workflows.Activate(context.Background(), h.tenant, first.ID, h.registry)
	if err != nil {
		t.Fatalf("Activate() error = %v", err)
	}
	two := second.ActiveVersion.ID
	if body, version := ask(); body != `{"say":"two"}` || version != two || two == one {
		t.Errorf("after publishing = %s from %s, want two from a new version", body, version)
	}

	if _, err := h.workflows.PublishVersion(context.Background(), h.tenant, first.ID, one, h.registry, "roll back"); err != nil {
		t.Fatalf("PublishVersion() error = %v", err)
	}
	if body, version := ask(); body != `{"say":"one"}` || version != one {
		t.Errorf("after rolling back = %s from %s, want one from %s", body, version, one)
	}
}

// The method is logged as the route knows it, so a caller's "get" is the GET
// route's row, not one of its own.
func TestTheMethodIsLoggedInCapitals(t *testing.T) {
	h := newHarness(t)
	log := h.withRequestLog()
	h.activate(t, endpointDocument("Users", map[string]any{
		"method": http.MethodGet, "version": "v1", "path": "/users", "responseMode": nodes.ResponseModeImmediate,
	}))
	router, base := h.endpointServer(t)
	request := httptest.NewRequest("get", base+"/v1/users", nil)
	if got := h.serveWhileDraining(router, request); got.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", got.Code, got.Body)
	}
	if row := log.take(t); row.Method != http.MethodGet {
		t.Errorf("method = %q, want GET", row.Method)
	}
}

// A handler that panics is logged as the 500 its caller gets, not as the
// empty 200 an unwritten status reads as, and the panic still reaches
// whatever recovers it.
func TestAPanicIsLoggedAsA500(t *testing.T) {
	h := newHarness(t)
	log := h.withRequestLog()
	h.activate(t, endpointDocument("Users", map[string]any{
		"method": http.MethodGet, "version": "v1", "path": "/users", "responseMode": nodes.ResponseModeImmediate,
	}))
	router, base := h.endpointServer(t)
	h.runner.panics = "boom"
	func() {
		defer func() {
			if recovered := recover(); recovered != "boom" {
				t.Errorf("recovered %v, want the handler's own panic", recovered)
			}
		}()
		router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, base+"/v1/users", nil))
	}()
	if row := log.take(t); row.Status != http.StatusInternalServerError || row.ExecutionID != "" {
		t.Errorf("panicked = %+v, want 500 with no run", row)
	}
}
