package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

const hostOrigin = "https://host.example"

func embedIssuer(t *testing.T) *embed.Issuer {
	t.Helper()
	key := make([]byte, 32)
	for index := range key {
		key[index] = byte(index + 11)
	}
	issuer, err := embed.NewIssuer(key, []string{hostOrigin}, nil)
	if err != nil {
		t.Fatalf("NewIssuer() error = %v", err)
	}
	return issuer
}

func embedRequest(t *testing.T, handler http.Handler, token, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	return embedRequestWith(t, handler, token, method, path, body, map[string]string{"Origin": hostOrigin})
}

// embedRequestWith is embedRequest with the browser-set headers named by the
// caller rather than fixed to the host page's origin.
func embedRequestWith(t *testing.T, handler http.Handler, token, method, path string, body any, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body = %v", err)
		}
		reader = bytes.NewReader(encoded)
	} else {
		reader = bytes.NewReader(nil)
	}
	request := httptest.NewRequest(method, path, reader)
	request.Header.Set("Content-Type", "application/json")
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	if token != "" {
		request.Header.Set("X-KilasFlow-Embed", token)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func TestEmbedSessionCreationReturnsOnlyWhatAHostNeeds(t *testing.T) {
	handler, _, _ := newWorkflowAPI(t)
	created := createWorkflow(t, handler, validManualWorkflow("Embeddable"))

	server := newTestServer(t, api.Deps{DB: stubPinger{}, EmbedIssuer: embedIssuer(t)})

	recorder := httptest.NewRecorder()
	body, _ := json.Marshal(map[string]any{
		"workflowId": created.ID,
		"scopes":     []string{"workflow:read", "workflow:write"},
		"origin":     hostOrigin,
		"branding":   map[string]any{"name": "Acme Flows", "accent": "#0ea5e9"},
	})
	request := httptest.NewRequest(http.MethodPost, "/api/v1/embed-sessions", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	server.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body: %s)", recorder.Code, recorder.Body)
	}
	var session struct {
		Token     string   `json:"token"`
		EmbedURL  string   `json:"embedUrl"`
		Scopes    []string `json:"scopes"`
		Origin    string   `json:"origin"`
		ExpiresAt string   `json:"expiresAt"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &session); err != nil {
		t.Fatalf("decode = %v", err)
	}
	if session.Token == "" || !strings.HasPrefix(session.Token, "kfe1.") {
		t.Fatalf("token = %q, want a signed embed token", session.Token)
	}
	if session.EmbedURL != "/embed/"+created.ID || session.Origin != hostOrigin {
		t.Fatalf("session = %#v, want the embed URL and origin echoed", session)
	}
	// The host's browser must receive no workflow content and no tenant detail.
	for _, leak := range []string{"tenantId", "document", "nodes", "credentials"} {
		if strings.Contains(recorder.Body.String(), leak) {
			t.Errorf("embed session response carried %q: %s", leak, recorder.Body)
		}
	}
}

func TestEmbedSessionCreationRefusesAnUnlistedOrigin(t *testing.T) {
	server := newTestServer(t, api.Deps{DB: stubPinger{}, EmbedIssuer: embedIssuer(t)})

	body, _ := json.Marshal(map[string]any{
		"workflowId": "wf-1", "scopes": []string{"workflow:read"}, "origin": "https://evil.example",
	})
	request := httptest.NewRequest(http.MethodPost, "/api/v1/embed-sessions", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body: %s)", recorder.Code, recorder.Body)
	}
}

func TestEmbedSessionCreationRefusesInjectedBranding(t *testing.T) {
	server := newTestServer(t, api.Deps{DB: stubPinger{}, EmbedIssuer: embedIssuer(t)})

	body, _ := json.Marshal(map[string]any{
		"workflowId": "wf-1", "scopes": []string{"workflow:read"}, "origin": hostOrigin,
		"branding": map[string]any{"logoUrl": "javascript:alert(1)"},
	})
	request := httptest.NewRequest(http.MethodPost, "/api/v1/embed-sessions", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body: %s)", recorder.Code, recorder.Body)
	}
}

// embedServer builds one server that has both real repositories and an issuer.
func embedServer(t *testing.T) (http.Handler, *embed.Issuer, string) {
	t.Helper()
	handler, issuer, workflowID, _ := embedServerWithExecutions(t)
	return handler, issuer, workflowID
}

// embedServerWithExecutions also hands back the execution store, for the tests
// that need to write a record the API has no endpoint to create.
func embedServerWithExecutions(t *testing.T) (http.Handler, *embed.Issuer, string, *repository.GORMExecutionStore) {
	t.Helper()
	issuer := embedIssuer(t)
	handler, workflowID, executions := newWorkflowAPIWithEmbed(t, issuer)
	return handler, issuer, workflowID, executions
}

func TestEmbedTokenIsConfinedToItsWorkflow(t *testing.T) {
	handler, issuer, workflowID := embedServer(t)
	_, token, err := issuer.Issue(embed.Request{
		TenantID: "standalone", WorkflowID: workflowID,
		Scopes: []embed.Scope{embed.ScopeRead, embed.ScopeWrite}, Origin: hostOrigin,
	})
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}

	if got := embedRequest(t, handler, token, http.MethodGet, "/api/v1/workflows/"+workflowID, nil); got.Code != http.StatusOK {
		t.Fatalf("own workflow status = %d, want 200 (body: %s)", got.Code, got.Body)
	}
	// A token that leaked out of an iframe must be useless for anything but
	// the one workflow it was minted for.
	if got := embedRequest(t, handler, token, http.MethodGet, "/api/v1/workflows/wf_someone_else", nil); got.Code != http.StatusForbidden {
		t.Errorf("other workflow status = %d, want 403", got.Code)
	}
	if got := embedRequest(t, handler, token, http.MethodGet, "/api/v1/workflows", nil); got.Code != http.StatusForbidden {
		t.Errorf("workflow list status = %d, want 403", got.Code)
	}
	if got := embedRequest(t, handler, token, http.MethodPost, "/api/v1/embed-sessions", map[string]any{
		"workflowId": workflowID, "scopes": []string{"workflow:write"}, "origin": hostOrigin,
	}); got.Code != http.StatusForbidden {
		t.Errorf("minting another session status = %d, want 403", got.Code)
	}
	if got := embedRequest(t, handler, token, http.MethodDelete, "/api/v1/workflows/"+workflowID, nil); got.Code != http.StatusForbidden {
		t.Errorf("delete status = %d, want 403", got.Code)
	}
	if got := embedRequest(t, handler, token, http.MethodPost, "/api/v1/workflows/"+workflowID+"/activate", nil); got.Code != http.StatusForbidden {
		t.Errorf("activate status = %d, want 403", got.Code)
	}
}

func TestAReadOnlyEmbedSessionCannotWriteOrRun(t *testing.T) {
	handler, issuer, workflowID := embedServer(t)
	_, token, err := issuer.Issue(embed.Request{
		TenantID: "standalone", WorkflowID: workflowID,
		Scopes: []embed.Scope{embed.ScopeRead}, Origin: hostOrigin,
	})
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}

	if got := embedRequest(t, handler, token, http.MethodGet, "/api/v1/workflows/"+workflowID, nil); got.Code != http.StatusOK {
		t.Fatalf("read status = %d, want 200 (body: %s)", got.Code, got.Body)
	}
	if got := embedRequest(t, handler, token, http.MethodPut, "/api/v1/workflows/"+workflowID,
		workflowDraft(validManualWorkflow("Renamed"))); got.Code != http.StatusForbidden {
		t.Errorf("write status = %d, want 403", got.Code)
	}
	if got := embedRequest(t, handler, token, http.MethodPost, "/api/v1/workflows/"+workflowID+"/run", nil); got.Code != http.StatusForbidden {
		t.Errorf("run status = %d, want 403", got.Code)
	}
}

func TestAWriteScopedEmbedSessionCanSaveButNotRun(t *testing.T) {
	handler, issuer, workflowID := embedServer(t)
	_, token, err := issuer.Issue(embed.Request{
		TenantID: "standalone", WorkflowID: workflowID,
		Scopes: []embed.Scope{embed.ScopeWrite}, Origin: hostOrigin,
	})
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}

	if got := embedRequest(t, handler, token, http.MethodPut, "/api/v1/workflows/"+workflowID,
		workflowDraft(validManualWorkflow("Saved from embed"))); got.Code != http.StatusOK {
		t.Fatalf("write status = %d, want 200 (body: %s)", got.Code, got.Body)
	}
	if got := embedRequest(t, handler, token, http.MethodPost, "/api/v1/workflows/"+workflowID+"/run", nil); got.Code != http.StatusForbidden {
		t.Errorf("run status = %d, want 403", got.Code)
	}
}

func TestAnEmbedTokenIsRejectedFromAnotherOrigin(t *testing.T) {
	handler, issuer, workflowID := embedServer(t)
	_, token, err := issuer.Issue(embed.Request{
		TenantID: "standalone", WorkflowID: workflowID,
		Scopes: []embed.Scope{embed.ScopeRead}, Origin: hostOrigin,
	})
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}

	// The origin is re-checked on every request, not only at mint time.
	request := httptest.NewRequest(http.MethodGet, "/api/v1/workflows/"+workflowID, nil)
	request.Header.Set("Origin", "https://evil.example")
	request.Header.Set("X-KilasFlow-Embed", token)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 from a different origin (body: %s)", recorder.Code, recorder.Body)
	}
}

// editorOrigin is the origin of every request httptest builds, host example.com
// over plain HTTP, and so the origin an editor iframe served by the test server
// would send on its writes.
const editorOrigin = "http://example.com"

// editorToken mints the session a host normally hands its editor: every
// workflow scope, for hostOrigin.
func editorToken(t *testing.T, issuer *embed.Issuer, workflowID string) string {
	t.Helper()
	_, token, err := issuer.Issue(embed.Request{
		TenantID: "standalone", WorkflowID: workflowID,
		Scopes: []embed.Scope{embed.ScopeRead, embed.ScopeWrite, embed.ScopeRun}, Origin: hostOrigin,
	})
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}
	return token
}

// The editor iframe is served by KilasFlow, so its saves and runs carry
// KilasFlow's own origin rather than the host page's. They are accepted when
// the frame also names the parent it completed the handshake with and that
// parent is the host the token was minted for. A browser in a secure context
// adds Sec-Fetch-Site: same-origin, which is consistent with that and passes.
func TestTheEditorFrameSavesAndRunsFromItsOwnOrigin(t *testing.T) {
	handler, issuer, workflowID := embedServer(t)
	token := editorToken(t, issuer, workflowID)

	for name, headers := range map[string]map[string]string{
		"plain http":     {"Origin": editorOrigin, "X-KilasFlow-Embed-Parent": hostOrigin},
		"secure context": {"Origin": editorOrigin, "X-KilasFlow-Embed-Parent": hostOrigin, "Sec-Fetch-Site": "same-origin"},
	} {
		if got := embedRequestWith(t, handler, token, http.MethodPut, "/api/v1/workflows/"+workflowID,
			workflowDraft(validManualWorkflow("Saved from the frame")), headers); got.Code != http.StatusOK {
			t.Errorf("%s: save status = %d, want 200 (body: %s)", name, got.Code, got.Body)
		}
		if got := embedRequestWith(t, handler, token, http.MethodPost, "/api/v1/workflows/"+workflowID+"/run", nil, headers); got.Code != http.StatusAccepted {
			t.Errorf("%s: run status = %d, want 202 (body: %s)", name, got.Code, got.Body)
		}
	}
}

// KilasFlow's own origin is not a pass by itself. Any page on the embed
// allowlist can frame the editor, so a frame whose parent is not the token's
// host, or that names no parent at all, is refused the way a foreign page is.
// A request claiming the editor's origin while the browser reports a
// cross-site fetch did not come from the editor, whatever it says its parent is.
func TestTheEditorFrameIsRefusedUnlessItsParentIsTheSessionsHost(t *testing.T) {
	handler, issuer, workflowID := embedServer(t)
	token := editorToken(t, issuer, workflowID)

	for name, headers := range map[string]map[string]string{
		"another parent":                 {"Origin": editorOrigin, "X-KilasFlow-Embed-Parent": "https://other.example"},
		"no parent":                      {"Origin": editorOrigin},
		"a cross-site fetch":             {"Origin": editorOrigin, "X-KilasFlow-Embed-Parent": hostOrigin, "Sec-Fetch-Site": "cross-site"},
		"a foreign page naming the host": {"Origin": "https://evil.example", "X-KilasFlow-Embed-Parent": hostOrigin},
	} {
		save := embedRequestWith(t, handler, token, http.MethodPut, "/api/v1/workflows/"+workflowID,
			workflowDraft(validManualWorkflow("Refused")), headers)
		if save.Code != http.StatusForbidden {
			t.Errorf("%s: save status = %d, want 403 (body: %s)", name, save.Code, save.Body)
		}
		if !strings.Contains(save.Body.String(), "This embed session is not allowed from that origin.") {
			t.Errorf("%s: save body = %s, want the origin refusal", name, save.Body)
		}
		if got := embedRequestWith(t, handler, token, http.MethodPost, "/api/v1/workflows/"+workflowID+"/run", nil, headers); got.Code != http.StatusForbidden {
			t.Errorf("%s: run status = %d, want 403 (body: %s)", name, got.Code, got.Body)
		}
	}
}

// Behind a proxy that rewrites Host, the request's own host is not the address
// the browser loaded the editor from, so server.public_url names it instead.
// Once it is set it is the only editor origin: the host a request happened to
// arrive with no longer counts.
func TestTheEditorFramesOriginIsThePublicURLWhenOneIsSet(t *testing.T) {
	cfg := config.Default()
	cfg.Server.PublicURL = "https://flows.example"
	issuer := embedIssuer(t)
	handler, workflowID, _ := newWorkflowAPIWithEmbedConfig(t, issuer, cfg)
	token := editorToken(t, issuer, workflowID)

	if got := embedRequestWith(t, handler, token, http.MethodPut, "/api/v1/workflows/"+workflowID,
		workflowDraft(validManualWorkflow("Saved behind a proxy")),
		map[string]string{"Origin": "https://flows.example", "X-KilasFlow-Embed-Parent": hostOrigin}); got.Code != http.StatusOK {
		t.Errorf("public_url origin: save status = %d, want 200 (body: %s)", got.Code, got.Body)
	}
	if got := embedRequestWith(t, handler, token, http.MethodPut, "/api/v1/workflows/"+workflowID,
		workflowDraft(validManualWorkflow("Refused behind a proxy")),
		map[string]string{"Origin": editorOrigin, "X-KilasFlow-Embed-Parent": hostOrigin}); got.Code != http.StatusForbidden {
		t.Errorf("request host origin: save status = %d, want 403 (body: %s)", got.Code, got.Body)
	}
}

func TestAnExpiredOrForgedEmbedTokenIsRejected(t *testing.T) {
	handler, issuer, workflowID := embedServer(t)

	past := time.Now().UTC().Add(-time.Hour)
	expiredIssuer, _ := embed.NewIssuer(make([]byte, 32), []string{hostOrigin}, func() time.Time { return past })
	_, expired, _ := expiredIssuer.Issue(embed.Request{
		TenantID: "standalone", WorkflowID: workflowID,
		Scopes: []embed.Scope{embed.ScopeRead}, Origin: hostOrigin, Lifetime: time.Minute,
	})

	for name, token := range map[string]string{
		"expired":   expired,
		"forged":    "kfe1.eyJ3aWQiOiJ3Zi0xIn0.AAAA",
		"malformed": "kfe1.garbage",
	} {
		got := embedRequest(t, handler, token, http.MethodGet, "/api/v1/workflows/"+workflowID, nil)
		if got.Code != http.StatusUnauthorized {
			t.Errorf("%s token status = %d, want 401 (body: %s)", name, got.Code, got.Body)
		}
	}
	_ = issuer
}

func TestARequestWithoutAnEmbedTokenIsUnaffected(t *testing.T) {
	handler, _, workflowID := embedServer(t)

	// The internal dashboard must keep working with the middleware mounted.
	got := embedRequest(t, handler, "", http.MethodGet, "/api/v1/workflows", nil)
	if got.Code != http.StatusOK {
		t.Fatalf("dashboard list status = %d, want 200 (body: %s)", got.Code, got.Body)
	}
	if got := embedRequest(t, handler, "", http.MethodGet, "/api/v1/workflows/"+workflowID, nil); got.Code != http.StatusOK {
		t.Errorf("dashboard read status = %d, want 200", got.Code)
	}
}

func TestAnEmbedSessionCanReadTheNodeCatalogueAndItsExecutions(t *testing.T) {
	handler, issuer, workflowID := embedServer(t)
	_, token, err := issuer.Issue(embed.Request{
		TenantID: "standalone", WorkflowID: workflowID,
		Scopes: []embed.Scope{embed.ScopeRead}, Origin: hostOrigin,
	})
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}

	// The editor cannot render without the node catalogue.
	if got := embedRequest(t, handler, token, http.MethodGet, "/api/v1/node-types", nil); got.Code != http.StatusOK {
		t.Errorf("node types status = %d, want 200 (body: %s)", got.Code, got.Body)
	}
	if got := embedRequest(t, handler, token, http.MethodGet, "/api/v1/executions?workflowId="+workflowID, nil); got.Code != http.StatusOK {
		t.Errorf("executions status = %d, want 200 (body: %s)", got.Code, got.Body)
	}
	// Credential values are never returned by this endpoint, only names.
	if got := embedRequest(t, handler, token, http.MethodPost, "/api/v1/credentials", map[string]any{
		"name": "sneaky", "type": "httpBearerAuth", "fields": map[string]string{"token": "x"},
	}); got.Code != http.StatusForbidden {
		t.Errorf("credential create status = %d, want 403", got.Code)
	}
}

func TestAnEmbedSessionCannotReachAnotherWorkflowsExecutions(t *testing.T) {
	handler, issuer, workflowID := embedServer(t)

	// A second workflow with its own execution, owned by the same tenant. The
	// embed session below is scoped to the first one only.
	other := createWorkflow(t, handler, validManualWorkflow("Not embedded"))
	otherExecution := requestJSON[executionRequestResource](t, handler, http.MethodPost,
		"/api/v1/workflows/"+other.ID+"/run", nil, http.StatusAccepted)

	_, token, err := issuer.Issue(embed.Request{
		TenantID: repository.DefaultTenantID, WorkflowID: workflowID,
		Scopes: []embed.Scope{embed.ScopeRead}, Origin: hostOrigin,
	})
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}

	// Reading another workflow's execution by ID must not be possible: the
	// record carries that run's full input, output, and node trace.
	if got := embedRequest(t, handler, token, http.MethodGet, "/api/v1/executions/"+otherExecution.ID, nil); got.Code != http.StatusNotFound {
		t.Errorf("other execution status = %d, want 404 (body: %s)", got.Code, got.Body)
	}
	// Cancelling one is worse still. The status code alone does not show it:
	// the run must also be left as it was, because a refusal that arrives
	// after the cancel has happened is no refusal.
	before := requestJSON[executionRequestResource](t, handler, http.MethodGet, "/api/v1/executions/"+otherExecution.ID, nil, http.StatusOK)
	if got := embedRequest(t, handler, token, http.MethodPost, "/api/v1/executions/"+otherExecution.ID+"/cancel", nil); got.Code == http.StatusAccepted {
		t.Errorf("an embed session cancelled another workflow's execution: %s", got.Body)
	}
	if after := requestJSON[executionRequestResource](t, handler, http.MethodGet, "/api/v1/executions/"+otherExecution.ID, nil, http.StatusOK); after.Status != before.Status {
		t.Errorf("another workflow's execution went from %q to %q after a read-only session's refused cancel", before.Status, after.Status)
	}
	// A session that may run its own workflow holds the scope cancel asks for,
	// so only the ownership check stands between it and the other run. The
	// answer must be the 404 of a missing execution, and the run must be left
	// as it was: a refusal that arrives after the cancel has happened is no
	// refusal.
	_, runner, err := issuer.Issue(embed.Request{
		TenantID: repository.DefaultTenantID, WorkflowID: workflowID,
		Scopes: []embed.Scope{embed.ScopeRead, embed.ScopeRun}, Origin: hostOrigin,
	})
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}
	if got := embedRequest(t, handler, runner, http.MethodPost, "/api/v1/executions/"+otherExecution.ID+"/cancel", nil); got.Code != http.StatusNotFound {
		t.Errorf("cancel of another workflow's execution status = %d, want 404 (body: %s)", got.Code, got.Body)
	}
	if after := requestJSON[executionRequestResource](t, handler, http.MethodGet, "/api/v1/executions/"+otherExecution.ID, nil, http.StatusOK); after.Status != before.Status {
		t.Errorf("another workflow's execution went from %q to %q after a run-scoped session's refused cancel", before.Status, after.Status)
	}
	// An unfiltered listing would page through the whole tenant's history.
	if got := embedRequest(t, handler, token, http.MethodGet, "/api/v1/executions", nil); got.Code != http.StatusForbidden {
		t.Errorf("unfiltered list status = %d, want 403", got.Code)
	}
	if got := embedRequest(t, handler, token, http.MethodGet, "/api/v1/executions?workflowId="+other.ID, nil); got.Code != http.StatusForbidden {
		t.Errorf("other workflow list status = %d, want 403", got.Code)
	}
	// Its own workflow's history stays readable.
	if got := embedRequest(t, handler, token, http.MethodGet, "/api/v1/executions?workflowId="+workflowID, nil); got.Code != http.StatusOK {
		t.Errorf("own list status = %d, want 200 (body: %s)", got.Code, got.Body)
	}
}

func TestAnEmbedSessionCannotStreamAnotherWorkflowsEvents(t *testing.T) {
	handler, issuer, workflowID := embedServer(t)

	other := createWorkflow(t, handler, validManualWorkflow("Not embedded"))
	otherExecution := requestJSON[executionRequestResource](t, handler, http.MethodPost,
		"/api/v1/workflows/"+other.ID+"/run", nil, http.StatusAccepted)

	_, token, err := issuer.Issue(embed.Request{
		TenantID: repository.DefaultTenantID, WorkflowID: workflowID,
		Scopes: []embed.Scope{embed.ScopeRead}, Origin: hostOrigin,
	})
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}

	got := embedRequest(t, handler, token, http.MethodGet, "/api/v1/executions/"+otherExecution.ID+"/events", nil)
	// The stream opens (SSE always does) but must carry no event for a run the
	// session does not own.
	if strings.Contains(got.Body.String(), "event:") {
		t.Fatalf("an embed session streamed another workflow's events: %s", got.Body)
	}
}

func TestAnEmbedSessionCanReadTheSubWorkflowRunsItStarted(t *testing.T) {
	handler, issuer, workflowID, executions := embedServerWithExecutions(t)
	tenant := repository.TenantScope{ID: repository.DefaultTenantID}
	ctx := context.Background()

	// The parent is the session's own workflow; the child belongs to a
	// different one, which the plain ownership check would hide — leaving an
	// embedded editor showing a parent that succeeded with an invisible child
	// and no way to see why it failed.
	parent := requestJSON[executionRequestResource](t, handler, http.MethodPost,
		"/api/v1/workflows/"+workflowID+"/run", nil, http.StatusAccepted)
	callee := createWorkflow(t, handler, validManualWorkflow("Sub-workflow"))
	child, err := executions.Create(ctx, tenant, execution.Record{
		WorkflowID: callee.ID, WorkflowVersionID: callee.LatestVersion.ID,
		Status: execution.StatusSucceeded, Trigger: execution.TriggerSubworkflow,
		ParentExecutionID: parent.ID, StartedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	_, token, err := issuer.Issue(embed.Request{
		TenantID: repository.DefaultTenantID, WorkflowID: workflowID,
		Scopes: []embed.Scope{embed.ScopeRead}, Origin: hostOrigin,
	})
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}
	if got := embedRequest(t, handler, token, http.MethodGet, "/api/v1/executions/"+child.ID, nil); got.Code != http.StatusOK {
		t.Fatalf("child execution status = %d, want 200 (body: %s)", got.Code, got.Body)
	}

	// The boundary still holds for a run of the same other workflow that this
	// session did not start. Ancestry, not workflow identity, is what opened
	// the door.
	unrelated, err := executions.Create(ctx, tenant, execution.Record{
		WorkflowID: callee.ID, WorkflowVersionID: callee.LatestVersion.ID,
		Status: execution.StatusSucceeded, Trigger: execution.TriggerManual, StartedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if got := embedRequest(t, handler, token, http.MethodGet, "/api/v1/executions/"+unrelated.ID, nil); got.Code != http.StatusNotFound {
		t.Errorf("unrelated execution status = %d, want 404 (body: %s)", got.Code, got.Body)
	}
}

// An installation with no embed signing key must answer "embed sessions are not
// configured", not crash.
//
// The review found the opposite: cmd/kilasflow leaves its issuer a nil
// *embed.Issuer when KILASFLOW_EMBED_SIGNING_KEY is unset, the server handed
// that nil pointer to the embed layer as a non-nil interface — so the layer's
// own nil check never fired — and the first three-segment token a stranger sent
// reached Verify on a nil receiver: a 500 with a recovered stack trace per
// request, unauthenticated, on the installations that need the refusal most.
func TestAnInstallationWithNoEmbedKeyAnswers503InsteadOfCrashing(t *testing.T) {
	// The exact wiring main.go produces for a missing key: a typed nil in the
	// Deps field, which is what the embed layer receives as an interface.
	server := newTestServer(t, api.Deps{DB: stubPinger{}, EmbedIssuer: (*embed.Issuer)(nil)})

	// The token is well formed — three segments, the right version — because
	// that is what gets it past the "is this even an embed token" test and into
	// verification. It is not claimed to be valid.
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/workflows", nil)
	request.Header.Set("X-KilasFlow-Embed", "kfe1.eyJ0ZW5hbnRJZCI6InQifQ.c2lnbmF0dXJl")
	server.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 on an instance with no embed key (body: %s)", recorder.Code, recorder.Body)
	}
}
