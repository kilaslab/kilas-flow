package webhook_test

// FEAT-nq1vsx: an MCP Server Trigger's endpoint speaks MCP over Streamable
// HTTP at the workflow's webhook route, behind the webhook boundary's gates.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// mcpDocument is an MCP Server Trigger with a calculator attached.
func mcpDocument(parameters map[string]any) workflow.Document {
	return workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, Name: "MCP server", Settings: map[string]any{},
		Nodes: []workflow.Node{
			{ID: "server", Name: "MCP Server Trigger", Type: nodes.MCPTriggerNodeType, TypeVersion: workflow.V(1), Parameters: parameters},
			{ID: "calc", Name: "Calculator", Type: nodes.CalculatorToolNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"toolName": "calculator", "toolDescription": "Does arithmetic."}},
		},
		Connections: []workflow.Connection{{ID: "c1", Kind: workflow.ConnectionTool,
			Source: workflow.Endpoint{NodeID: "calc", Port: "tool"}, Target: workflow.Endpoint{NodeID: "server", Port: "tools"}}},
	}
}

// working drains the queue in the background while a request waits on it.
func (h harness) working(t *testing.T) func() {
	t.Helper()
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
				time.Sleep(5 * time.Millisecond)
			}
		}
	}()
	var once sync.Once
	return func() { once.Do(func() { close(stop); <-done }) }
}

// rpc posts one JSON-RPC message and decodes the answer, if any.
func (h harness) rpc(t *testing.T, handler http.Handler, url, message string, headers map[string]string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, url, strings.NewReader(message))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	var decoded map[string]any
	if recorder.Body.Len() > 0 && strings.HasPrefix(recorder.Header().Get("Content-Type"), "application/json") {
		if err := json.Unmarshal(recorder.Body.Bytes(), &decoded); err != nil {
			t.Fatalf("the answer is not JSON: %v: %s", err, recorder.Body)
		}
	}
	return recorder, decoded
}

func TestTheMCPEndpointListsAndCallsTheWorkflowsTools(t *testing.T) {
	h := newHarness(t)
	active := h.activate(t, mcpDocument(map[string]any{"path": "tools", "authentication": "none"}))
	url := h.url(t, active)
	stop := h.working(t)
	defer stop()

	// The handshake and a notification are answered here, with no run.
	response, initialize := h.rpc(t, h.handler, url, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`, nil)
	if response.Code != http.StatusOK || initialize["result"].(map[string]any)["protocolVersion"] != "2025-06-18" {
		t.Fatalf("initialize = %d %v", response.Code, initialize)
	}
	if notified, _ := h.rpc(t, h.handler, url, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, nil); notified.Code != http.StatusAccepted || notified.Body.Len() != 0 {
		t.Fatalf("notification = %d %q, want 202 with no body", notified.Code, notified.Body)
	}
	if h.queuedCount() != 0 {
		t.Fatalf("the handshake queued %d executions, want none", h.queuedCount())
	}

	_, listed := h.rpc(t, h.handler, url, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`, nil)
	tools, _ := listed["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 1 || tools[0].(map[string]any)["name"] != "calculator" {
		t.Fatalf("tools/list = %v, want the calculator", listed)
	}

	_, called := h.rpc(t, h.handler, url, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"calculator","arguments":{"expression":"6 * 7"}}}`, nil)
	result, _ := called["result"].(map[string]any)
	content, _ := result["content"].([]any)
	if len(content) != 1 || !strings.Contains(content[0].(map[string]any)["text"].(string), "42") || result["isError"] == true {
		t.Fatalf("tools/call = %v, want 42", called)
	}

	// Every list and call is an execution of the workflow, from its trigger.
	// The answer reaches the caller as the trigger runs, so the run is let
	// finish before its record is read.
	stop()
	h.drain(t)
	if h.queuedCount() != 2 {
		t.Fatalf("queued %d executions, want one for the list and one for the call", h.queuedCount())
	}
	record, err := h.runtime.Get(context.Background(), h.tenant, h.lastExecution(t))
	if err != nil || record.Status != execution.StatusSucceeded || record.Trigger != execution.TriggerWebhook {
		t.Fatalf("the call's execution = %s/%s (%v), want a succeeded webhook run", record.Status, record.Trigger, err)
	}

	restart := h.working(t)
	defer restart()
	_, unknown := h.rpc(t, h.handler, url, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"shell","arguments":{}}}`, nil)
	if code := unknown["error"].(map[string]any)["code"]; code != float64(-32602) {
		t.Fatalf("an unknown tool = %v, want invalid params", unknown)
	}
}

// Tool arguments nested near encoding/json's own limit parse, but wrapped in
// the run's request they could never be read back. They are refused before a
// run is queued.
func TestAnMCPToolCallWithDeeplyNestedArgumentsQueuesNothing(t *testing.T) {
	h := newHarness(t)
	active := h.activate(t, mcpDocument(map[string]any{"path": "tools", "authentication": "none"}))
	arguments := `{"expression":` + strings.Repeat(`[`, 9990) + `1` + strings.Repeat(`]`, 9990) + `}`
	message := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"calculator","arguments":` + arguments + `}}`
	boundary := webhook.NewHandler(h.workflows, h.runner, h.credentials, nil, webhook.DefaultLimits()).WithTriggers(mcpTriggers(t))
	response, called := h.rpc(t, boundary, h.url(t, active), message, nil)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "nest more than 1000 levels") {
		t.Fatalf("tools/call = %d %v, want the arguments refused for their depth", response.Code, called)
	}
	if h.queuedCount() != 0 {
		t.Fatalf("queued %d executions, want none", h.queuedCount())
	}
}

func TestTheMCPEndpointRefusesTheSSETransportClearly(t *testing.T) {
	h := newHarness(t)
	active := h.activate(t, mcpDocument(map[string]any{"path": "tools"}))
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, h.url(t, active), nil)
	request.Header.Set("Accept", "text/event-stream")
	h.handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusMethodNotAllowed || recorder.Header().Get("Allow") != http.MethodPost ||
		!strings.Contains(recorder.Body.String(), "Streamable HTTP") || !strings.Contains(recorder.Body.String(), "SSE transport is not supported") {
		t.Fatalf("GET = %d %q (Allow %q), want 405 naming the transport", recorder.Code, recorder.Body, recorder.Header().Get("Allow"))
	}
	if h.queuedCount() != 0 {
		t.Fatal("a GET queued an execution")
	}
}

func TestTheMCPEndpointEnforcesBearerAndHeaderAuthentication(t *testing.T) {
	h := newHarness(t)
	bearer, err := h.credentials.Create(context.Background(), h.tenant, credentials.Record{
		Name: "MCP clients", Type: "httpBearerAuth", Fields: map[string]string{"token": "s3cret-token"},
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	header, err := h.credentials.Create(context.Background(), h.tenant, credentials.Record{
		Name: "MCP header", Type: "httpHeaderAuth", Fields: map[string]string{"name": "X-MCP-Key", "value": "k3y"},
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`

	bearerDocument := mcpDocument(map[string]any{"path": "bearer", "authentication": "bearerAuth"})
	bearerDocument.Nodes[0].Credentials = map[string]string{"httpBearerAuth": bearer.ID}
	bearerURL := h.url(t, h.activate(t, bearerDocument))
	for name, testCase := range map[string]struct {
		headers map[string]string
		status  int
	}{
		"no token":     {status: http.StatusUnauthorized},
		"wrong token":  {headers: map[string]string{"Authorization": "Bearer nope"}, status: http.StatusUnauthorized},
		"basic scheme": {headers: map[string]string{"Authorization": "Basic s3cret-token"}, status: http.StatusUnauthorized},
		"right token":  {headers: map[string]string{"Authorization": "Bearer s3cret-token"}, status: http.StatusOK},
		"any case":     {headers: map[string]string{"Authorization": "bearer s3cret-token"}, status: http.StatusOK},
	} {
		if response, _ := h.rpc(t, h.handler, bearerURL, ping, testCase.headers); response.Code != testCase.status {
			t.Errorf("bearer, %s: status = %d, want %d (%s)", name, response.Code, testCase.status, response.Body)
		}
	}

	headerDocument := mcpDocument(map[string]any{"path": "header", "authentication": "headerAuth"})
	headerDocument.Nodes[0].Credentials = map[string]string{"httpHeaderAuth": header.ID}
	headerURL := h.url(t, h.activate(t, headerDocument))
	if response, _ := h.rpc(t, h.handler, headerURL, ping, map[string]string{"X-MCP-Key": "wrong"}); response.Code != http.StatusUnauthorized {
		t.Errorf("header, wrong value: status = %d, want 401", response.Code)
	}
	if response, _ := h.rpc(t, h.handler, headerURL, ping, map[string]string{"X-MCP-Key": "k3y"}); response.Code != http.StatusOK {
		t.Errorf("header, right value: status = %d, want 200 (%s)", response.Code, response.Body)
	}
	if h.queuedCount() != 0 {
		t.Fatalf("pings queued %d executions, want none", h.queuedCount())
	}
}

func TestTheMCPEndpointKeepsTheWebhookLimits(t *testing.T) {
	h := newHarness(t)
	active := h.activate(t, mcpDocument(map[string]any{"path": "tools"}))
	url := h.url(t, active)

	// The harness's body limit is 512 bytes.
	huge := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"calculator","arguments":{"expression":"` + strings.Repeat("1+", 400) + `1"}}}`
	if response, _ := h.rpc(t, h.handler, url, huge, nil); response.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("an oversized message: status = %d, want 413", response.Code)
	}

	limited := webhook.NewHandler(h.workflows, h.runner, h.credentials, nil, webhook.DefaultLimits()).
		WithTriggers(mcpTriggers(t)).WithRateLimiter(&tinyLimiter{})
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	if response, _ := h.rpc(t, limited, url, ping, nil); response.Code != http.StatusOK {
		t.Fatalf("first ping: status = %d, want 200", response.Code)
	}
	if response, _ := h.rpc(t, limited, url, ping, nil); response.Code != http.StatusTooManyRequests {
		t.Errorf("second ping: status = %d, want the tenant's webhook allowance spent (429)", response.Code)
	}
	if h.queuedCount() != 0 {
		t.Fatal("a refused message queued an execution")
	}
}

// An endpoint exists only while its workflow is active, like any webhook.
func TestTheMCPEndpointIsGoneWhenTheWorkflowIsDeactivated(t *testing.T) {
	h := newHarness(t)
	active := h.activate(t, mcpDocument(map[string]any{"path": "tools"}))
	url := h.url(t, active)
	if _, err := h.workflows.Deactivate(context.Background(), h.tenant, active.ID); err != nil {
		t.Fatalf("Deactivate() error = %v", err)
	}
	if response, _ := h.rpc(t, h.handler, url, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, nil); response.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 for an inactive workflow", response.Code)
	}
}

func mcpTriggers(t *testing.T) *webhook.Registry {
	t.Helper()
	triggers := webhook.NewRegistry()
	if err := nodes.RegisterTriggerKinds(triggers); err != nil {
		t.Fatalf("RegisterTriggerKinds() error = %v", err)
	}
	return triggers
}

// In a split api+worker deployment the boundary never sees the trigger's
// event, and answers from the answer recorded on the trigger's own run.
func TestTheMCPEndpointAnswersFromTheRecordedAnswer(t *testing.T) {
	h := newHarness(t)
	active := h.activate(t, mcpDocument(map[string]any{"path": "tools"}))
	boundary := webhook.NewHandler(h.workflows, h.runner, h.credentials, nil, webhook.Limits{MaxBodyBytes: 4096, ResponseTimeout: 5 * time.Second}).
		WithTriggers(mcpTriggers(t))
	stop := h.working(t)
	defer stop()
	_, listed := h.rpc(t, boundary, h.url(t, active), `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, nil)
	if tools, _ := listed["result"].(map[string]any)["tools"].([]any); len(tools) != 1 {
		t.Fatalf("tools/list = %v, want the calculator", listed)
	}
}

// failedRunner queues a run that fails before the trigger answers.
type failedRunner struct{}

func (failedRunner) QueueWebhook(context.Context, repository.WebhookBinding, json.RawMessage) (execution.Record, error) {
	return execution.Record{ID: "exec_failed"}, nil
}

func (failedRunner) Get(context.Context, repository.TenantScope, string) (execution.Record, error) {
	return execution.Record{ID: "exec_failed", Status: execution.StatusFailed}, nil
}

// A workflow that fails before its trigger answers is an internal error, told
// without the failure's own text, as a webhook's "Error in workflow" is.
func TestTheMCPEndpointReportsAFailedWorkflowGenerically(t *testing.T) {
	h := newHarness(t)
	active := h.activate(t, mcpDocument(map[string]any{"path": "tools"}))
	boundary := webhook.NewHandler(h.workflows, failedRunner{}, h.credentials, nil, webhook.DefaultLimits()).WithTriggers(mcpTriggers(t))
	_, failed := h.rpc(t, boundary, h.url(t, active), `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, nil)
	errorObject, _ := failed["error"].(map[string]any)
	if errorObject["code"] != float64(-32603) || errorObject["message"] != "the workflow failed before it answered (reference: exec_failed)" {
		t.Fatalf("tools/list = %v, want the generic internal error and the execution to look up", failed)
	}
}

// BUG-iul6f5: a tool that fails tells the MCP client only that it failed and
// which execution to ask about. Its failure — here an upstream's error page
// naming a credential, an internal host and a key, and the URL the tool
// called — stays on the execution, in the trigger's call log, for the owner.
func TestAFailedMCPToolLeaksNothingToTheClient(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"credential cred_7f3a9c rejected by postgres://billing-db.internal:5432/ledger","api_key":"sk_live_51HxQyZsecret"}`))
	}))
	defer upstream.Close()

	h := newHarness(t)
	document := mcpDocument(map[string]any{"path": "tools"})
	document.Nodes[1] = workflow.Node{ID: "charges", Name: "Charges API", Type: nodes.HTTPToolNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"toolName": "charges", "toolDescription": "Reads the charges.", "method": "GET", "url": upstream.URL + "/v1/charges"}}
	document.Connections[0].Source.NodeID = "charges"
	url := h.url(t, h.activate(t, document))
	stop := h.working(t)
	defer stop()

	response, called := h.rpc(t, h.handler, url, `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"charges","arguments":{}}}`, nil)
	executionID := h.lastExecution(t)
	result, _ := called["result"].(map[string]any)
	content, _ := result["content"].([]any)
	if response.Code != http.StatusOK || result["isError"] != true || len(content) != 1 {
		t.Fatalf("tools/call = %d %v, want one tool error", response.Code, called)
	}
	if text := content[0].(map[string]any)["text"]; text != nodes.MCPToolFailed+" Reference: "+executionID {
		t.Errorf("the client was told %q, want the generic failure and execution %s", text, executionID)
	}
	host := strings.TrimPrefix(upstream.URL, "http://")
	// The execution id is random and may itself contain "500"; it was checked
	// above, so the leak check reads the answer without it.
	answer := strings.ReplaceAll(response.Body.String(), executionID, "")
	for _, private := range []string{"cred_7f3a9c", "billing-db", "sk_live", host, "/v1/charges", "Charges API", "500"} {
		if strings.Contains(answer, private) {
			t.Errorf("the answer carries %q: %s", private, response.Body)
		}
	}

	stop()
	h.drain(t)
	record, err := h.runtime.Get(context.Background(), h.tenant, executionID)
	if err != nil || record.Status != execution.StatusSucceeded {
		t.Fatalf("the call's execution = %s (%v), want a succeeded run", record.Status, err)
	}
	var trigger execution.NodeRun
	for _, run := range record.NodeRuns {
		if run.NodeID == "server" {
			trigger = run
		}
	}
	log := string(trigger.AILog)
	for _, detail := range []string{"cred_7f3a9c", "billing-db.internal", "sk_live_51HxQyZsecret", "GET http://" + host} {
		if !strings.Contains(log, detail) {
			t.Errorf("the trigger's call log lacks %q, which the owner needs: %s", detail, log)
		}
	}
	if strings.Contains(string(trigger.Response), "sk_live") {
		t.Errorf("the recorded answer carries the secret: %s", trigger.Response)
	}
}

// A caller an authenticated MCP endpoint refuses learns that it was refused,
// not the scheme the endpoint checks: no credential, a wrong one, and either
// mode read the same. An endpoint that is not there — never activated, or
// deactivated — answers alike whatever the caller sends.
func TestMCPAuthenticationRefusalsSayTheSameThing(t *testing.T) {
	h := newHarness(t)
	header, err := h.credentials.Create(context.Background(), h.tenant, credentials.Record{
		Name: "MCP header", Type: "httpHeaderAuth", Fields: map[string]string{"name": "X-MCP-Key", "value": "k3y"},
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	bearerURL := h.url(t, h.activate(t, bearerMCPDocument(h.mcpCredential(t, h.tenant, "s3cret-token"), "calculator")))
	headerDocument := mcpDocument(map[string]any{"path": "header", "authentication": "headerAuth"})
	headerDocument.Nodes[0].Credentials = map[string]string{"httpHeaderAuth": header.ID}
	headerURL := h.url(t, h.activate(t, headerDocument))
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`

	var first string
	for name, testCase := range map[string]struct {
		url     string
		headers map[string]string
	}{
		"bearer, none":      {url: bearerURL},
		"bearer, wrong":     {url: bearerURL, headers: map[string]string{"Authorization": "Bearer nope"}},
		"bearer, as basic":  {url: bearerURL, headers: map[string]string{"Authorization": "Basic s3cret-token"}},
		"header, none":      {url: headerURL},
		"header, wrong":     {url: headerURL, headers: map[string]string{"X-MCP-Key": "nope"}},
		"header, as bearer": {url: headerURL, headers: map[string]string{"Authorization": "Bearer k3y"}},
	} {
		response, _ := h.rpc(t, h.handler, testCase.url, ping, testCase.headers)
		if response.Code != http.StatusUnauthorized {
			t.Errorf("%s: status = %d, want 401", name, response.Code)
			continue
		}
		if response.Header().Get("WWW-Authenticate") != "" {
			t.Errorf("%s: a challenge naming a scheme was sent: %q", name, response.Header().Get("WWW-Authenticate"))
		}
		body := response.Body.String()
		if strings.Contains(body, "Bearer") || strings.Contains(body, "Header") || !strings.Contains(body, "Authentication failed.") {
			t.Errorf("%s: body = %s, want the one refusal naming no scheme", name, body)
		}
		if first == "" {
			first = body
		} else if body != first {
			t.Errorf("%s: body = %s, want it the same as every other refusal (%s)", name, body, first)
		}
	}

	// Gone and never there are one answer.
	gone := h.activate(t, mcpDocument(map[string]any{"path": "gone"}))
	goneURL := h.url(t, gone)
	if _, err := h.workflows.Deactivate(context.Background(), h.tenant, gone.ID); err != nil {
		t.Fatalf("Deactivate() error = %v", err)
	}
	missing, _ := h.rpc(t, h.handler, "/webhook/0123456789abcdef0123456789abcdef", ping, map[string]string{"Authorization": "Bearer nope"})
	deactivated, _ := h.rpc(t, h.handler, goneURL, ping, map[string]string{"Authorization": "Bearer nope"})
	if missing.Code != http.StatusNotFound || deactivated.Code != missing.Code || deactivated.Body.String() != missing.Body.String() {
		t.Errorf("a deactivated endpoint = %d %s, an unknown one = %d %s; want the same 404", deactivated.Code, deactivated.Body, missing.Code, missing.Body)
	}
	if h.queuedCount() != 0 {
		t.Fatalf("refused requests queued %d executions, want none", h.queuedCount())
	}
}

// mcpCredential stores a bearer token for one tenant's MCP clients.
func (h harness) mcpCredential(t *testing.T, tenant repository.TenantScope, token string) string {
	t.Helper()
	record, err := h.credentials.Create(context.Background(), tenant, credentials.Record{
		Name: "MCP clients", Type: "httpBearerAuth", Fields: map[string]string{"token": token},
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	return record.ID
}

// bearerMCPDocument is an MCP Server Trigger behind a bearer credential, with
// one calculator published under toolName.
func bearerMCPDocument(credentialID, toolName string) workflow.Document {
	document := mcpDocument(map[string]any{"path": "tools", "authentication": "bearerAuth"})
	document.Nodes[0].Credentials = map[string]string{"httpBearerAuth": credentialID}
	document.Nodes[1].Parameters["toolName"] = toolName
	return document
}

// Two tenants publishing the same template each get an endpoint that answers
// with their own tools, behind their own token. One tenant's token never
// opens the other's endpoint, its tools are neither listed nor callable
// there, and a workflow bound to another tenant's credential is closed.
func TestAnMCPEndpointPublishesOnlyItsOwnTenantsTools(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	other := repository.TenantScope{ID: "tenant-b"}

	tokenA, tokenB := "token-of-tenant-a", "token-of-tenant-b"
	urlA := h.url(t, h.activate(t, bearerMCPDocument(h.mcpCredential(t, h.tenant, tokenA), "tenant_a_tool")))
	credentialB := h.mcpCredential(t, other, tokenB)
	draftB, err := h.workflows.SaveDraft(ctx, other, bearerMCPDocument(credentialB, "tenant_b_tool"))
	if err != nil {
		t.Fatalf("SaveDraft(tenant-b) error = %v", err)
	}
	activeB, err := h.workflows.Activate(ctx, other, draftB.ID, h.registry)
	if err != nil {
		t.Fatalf("Activate(tenant-b) error = %v", err)
	}
	routesB, err := h.workflows.WebhookRoutes(ctx, other, activeB.ID)
	if err != nil || len(routesB) == 0 {
		t.Fatalf("WebhookRoutes(tenant-b) = %v, %v", routesB, err)
	}
	urlB := "/webhook/" + routesB[0].Route
	if urlA == urlB {
		t.Fatal("two tenants share one MCP route")
	}

	stop := h.working(t)
	defer stop()
	bearer := func(token string) map[string]string { return map[string]string{"Authorization": "Bearer " + token} }
	list := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`

	// Each token opens its own endpoint only.
	if response, _ := h.rpc(t, h.handler, urlA, list, bearer(tokenB)); response.Code != http.StatusUnauthorized {
		t.Errorf("tenant B's token at tenant A's endpoint: status = %d, want 401", response.Code)
	}
	if response, _ := h.rpc(t, h.handler, urlB, list, bearer(tokenA)); response.Code != http.StatusUnauthorized {
		t.Errorf("tenant A's token at tenant B's endpoint: status = %d, want 401", response.Code)
	}

	// Each endpoint lists its own tool and nothing of the other tenant's.
	for name, testCase := range map[string]struct{ url, token, own string }{
		"tenant A": {urlA, tokenA, "tenant_a_tool"},
		"tenant B": {urlB, tokenB, "tenant_b_tool"},
	} {
		_, listed := h.rpc(t, h.handler, testCase.url, list, bearer(testCase.token))
		tools, _ := listed["result"].(map[string]any)["tools"].([]any)
		if len(tools) != 1 || tools[0].(map[string]any)["name"] != testCase.own {
			t.Errorf("%s: tools/list = %v, want only %s", name, listed, testCase.own)
		}
	}

	// Naming the other tenant's tool is an unknown tool, not a call.
	_, crossed := h.rpc(t, h.handler, urlA,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"tenant_b_tool","arguments":{"expression":"1+1"}}}`, bearer(tokenA))
	if errorObject, _ := crossed["error"].(map[string]any); errorObject["code"] != float64(-32602) {
		t.Errorf("tenant B's tool called at tenant A's endpoint = %v, want unknown tool (invalid params)", crossed)
	}

	// A tenant A workflow that names tenant B's credential cannot use it:
	// either activation refuses it, or the endpoint is closed to every
	// caller, tenant B's token included.
	draftStolen, err := h.workflows.SaveDraft(ctx, h.tenant, bearerMCPDocument(credentialB, "stolen"))
	if err != nil {
		t.Fatalf("SaveDraft(stolen) error = %v", err)
	}
	if stolen, err := h.workflows.Activate(ctx, h.tenant, draftStolen.ID, h.registry); err == nil {
		if response, _ := h.rpc(t, h.handler, h.url(t, stolen), list, bearer(tokenB)); response.Code == http.StatusOK {
			t.Fatalf("a workflow bound to another tenant's credential answered: %d %s", response.Code, response.Body)
		}
	}
}

// Clients are independent: many sessions call at once and each is answered
// with its own result under its own id, never another session's.
func TestConcurrentMCPSessionsEachGetTheirOwnAnswer(t *testing.T) {
	h := newHarness(t)
	url := h.url(t, h.activate(t, mcpDocument(map[string]any{"path": "tools"})))
	stop := h.working(t)
	defer stop()

	const sessions = 8
	type answer struct {
		code int
		body map[string]any
	}
	answers := make([]answer, sessions)
	var group sync.WaitGroup
	for index := range sessions {
		group.Add(1)
		go func() {
			defer group.Done()
			message := fmt.Sprintf(`{"jsonrpc":"2.0","id":"session-%d","method":"tools/call","params":{"name":"calculator","arguments":{"expression":"%d * 1000 + 7"}}}`, index, index)
			request := httptest.NewRequest(http.MethodPost, url, strings.NewReader(message))
			request.Header.Set("Content-Type", "application/json")
			recorder := httptest.NewRecorder()
			h.handler.ServeHTTP(recorder, request)
			var decoded map[string]any
			_ = json.Unmarshal(recorder.Body.Bytes(), &decoded)
			answers[index] = answer{code: recorder.Code, body: decoded}
		}()
	}
	group.Wait()

	for index, got := range answers {
		if got.code != http.StatusOK || got.body["id"] != fmt.Sprintf("session-%d", index) {
			t.Errorf("session %d: %d %v, want 200 under its own id", index, got.code, got.body)
			continue
		}
		result, _ := got.body["result"].(map[string]any)
		content, _ := result["content"].([]any)
		want := strconv.Itoa(index*1000 + 7)
		if len(content) != 1 || !strings.Contains(content[0].(map[string]any)["text"].(string), want) {
			t.Errorf("session %d: result = %v, want %s", index, result, want)
		}
	}
	if queued := h.queuedCount(); queued != sessions {
		t.Errorf("queued %d executions, want one per call (%d)", queued, sessions)
	}
}

// A tools/call without an id is a notification: it is acknowledged with 202
// and runs nothing, rather than queuing an execution nobody can read.
func TestAnMCPToolCallSentAsANotificationRunsNothing(t *testing.T) {
	h := newHarness(t)
	url := h.url(t, h.activate(t, mcpDocument(map[string]any{"path": "tools"})))
	response, _ := h.rpc(t, h.handler, url,
		`{"jsonrpc":"2.0","method":"tools/call","params":{"name":"calculator","arguments":{"expression":"1+1"}}}`, nil)
	if response.Code != http.StatusAccepted || response.Body.Len() != 0 {
		t.Fatalf("status = %d %q, want 202 with no body", response.Code, response.Body)
	}
	if queued := h.queuedCount(); queued != 0 {
		t.Fatalf("a notification queued %d executions, want none", queued)
	}
}

// webhook.require_auth closes an unauthenticated MCP endpoint, before any
// run, and names the modes this trigger actually offers.
func TestRequireAuthClosesAnOpenMCPEndpoint(t *testing.T) {
	h := newHarness(t)
	strict := strictHandler(t, h)
	open := h.activate(t, mcpDocument(map[string]any{"path": "open", "authentication": "none"}))
	response, _ := h.rpc(t, strict, h.url(t, open), `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, nil)
	if response.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (%s)", response.Code, response.Body)
	}
	if body := response.Body.String(); !strings.Contains(body, "Bearer auth or Header auth") || strings.Contains(body, "JWT") {
		t.Errorf("detail = %s, want the MCP trigger's own modes named", body)
	}

	token := "s3cret-token"
	guarded := h.url(t, h.activate(t, bearerMCPDocument(h.mcpCredential(t, h.tenant, token), "calculator")))
	if response, _ := h.rpc(t, strict, guarded, `{"jsonrpc":"2.0","id":1,"method":"ping"}`,
		map[string]string{"Authorization": "Bearer " + token}); response.Code != http.StatusOK {
		t.Errorf("an authenticated endpoint under require_auth: status = %d, want 200 (%s)", response.Code, response.Body)
	}
	if queued := h.queuedCount(); queued != 0 {
		t.Fatalf("queued %d executions, want none", queued)
	}
}
