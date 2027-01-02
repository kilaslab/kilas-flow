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

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// draft saves a workflow without activating it.
func (h harness) draft(t *testing.T, document workflow.Document) workflow.StoredWorkflow {
	t.Helper()
	stored, err := h.workflows.SaveDraft(context.Background(), h.tenant, document)
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	return stored
}

// listen opens the window of a draft's first trigger and returns its address.
func (h harness) listen(t *testing.T, stored workflow.StoredWorkflow, window time.Duration) string {
	t.Helper()
	listen, err := h.workflows.StartWebhookListen(context.Background(), h.tenant, stored, "trigger", window)
	if err != nil {
		t.Fatalf("StartWebhookListen() error = %v", err)
	}
	return "/webhook/" + listen.Bindings[0].Route
}

func (h harness) listened(t *testing.T, stored workflow.StoredWorkflow) repository.WebhookListen {
	t.Helper()
	listen, err := h.workflows.WebhookListen(context.Background(), h.tenant, stored, "trigger")
	if err != nil {
		t.Fatalf("WebhookListen() error = %v", err)
	}
	return listen
}

func (h harness) send(method, url, body string, header http.Header) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, url, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	for name, values := range header {
		request.Header[name] = values
	}
	recorder := httptest.NewRecorder()
	h.handler.ServeHTTP(recorder, request)
	return recorder
}

func postParameters(extra map[string]any) map[string]any {
	parameters := map[string]any{"path": "orders", "httpMethod": http.MethodPost, "responseMode": "immediate"}
	for name, value := range extra {
		parameters[name] = value
	}
	return parameters
}

func TestAWebhookThatIsNotActiveTakesOneRequestWhileSomebodyWaitsForIt(t *testing.T) {
	h := newHarness(t)
	stored := h.draft(t, webhookDocument("Draft", postParameters(nil)))
	routes, err := h.workflows.EnsureWebhookRoutes(context.Background(), h.tenant, stored.ID, stored.LatestVersion.Document)
	if err != nil {
		t.Fatal(err)
	}
	address := "/webhook/" + routes[0].Route
	if got := h.send(http.MethodPost, address, `{"id":1}`, nil); got.Code != http.StatusNotFound {
		t.Fatalf("with nobody waiting = %d, want 404", got.Code)
	}

	if opened := h.listen(t, stored, time.Minute); opened != address {
		t.Fatalf("the window is at %s, want the trigger's own address %s", opened, address)
	}
	if listen := h.listened(t, stored); listen.ReceivedAt != nil || listen.Item != nil {
		t.Fatalf("before the request = %+v, want nothing received", listen)
	}
	got := h.send(http.MethodPost, address+"?from=shop", `{"id":7,"password":"x"}`, http.Header{"Authorization": {"Bearer secret-1"}, "X-Shop": {"kopi"}})
	if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"test":true`) {
		t.Fatalf("the request = %d %s, want 200 and that it was a test", got.Code, got.Body)
	}

	listen := h.listened(t, stored)
	if listen.ReceivedAt == nil {
		t.Fatal("the request was not kept")
	}
	var item struct {
		Body    map[string]any    `json:"body"`
		Headers map[string]string `json:"headers"`
		Query   map[string]any    `json:"query"`
	}
	if err := json.Unmarshal(listen.Item, &item); err != nil {
		t.Fatalf("the kept request %s: %v", listen.Item, err)
	}
	if item.Body["id"] != float64(7) || item.Headers["x-shop"] != "kopi" || item.Query["from"] != "shop" {
		t.Errorf("the kept request = %s, want the body, headers and query that were sent", listen.Item)
	}
	if strings.Contains(string(listen.Item), "secret-1") || item.Body["password"] == "x" {
		t.Errorf("the kept request = %s, want its secrets withheld", listen.Item)
	}
	if count := countRows(t, h, "executions"); count != 0 {
		t.Errorf("%d runs started, want none", count)
	}
	if got := h.send(http.MethodPost, address, `{"id":8}`, nil); got.Code != http.StatusNotFound {
		t.Errorf("the request after it = %d, want 404: the wait is over", got.Code)
	}
}

// Whatever an active trigger refuses does not use up the wait either.
func TestAWaitingWebhookChecksTheRequestAsAnActiveOneDoes(t *testing.T) {
	h := newHarness(t)
	header, err := h.credentials.Create(context.Background(), h.tenant, credentials.Record{
		Name: "Shop", Type: "httpHeaderAuth", Fields: map[string]string{"name": "X-Hook-Pass", "value": "k-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	document := webhookDocument("Checked", postParameters(map[string]any{
		"path": "orders/:id", "authentication": "headerAuth",
		"triggerFilter": map[string]any{
			"combinator": "and", "options": map[string]any{"caseSensitive": true, "typeValidation": "loose"},
			"conditions": []any{map[string]any{
				"leftValue":  map[string]any{"mode": "expression", "value": "{{ $json.body.kind }}"},
				"rightValue": "order", "operator": map[string]any{"type": "string", "operation": "equals"},
			}},
		},
	}))
	document.Nodes[0].Credentials = map[string]string{"httpHeaderAuth": header.ID}
	stored := h.draft(t, document)
	address := h.listen(t, stored, time.Minute)
	pass := http.Header{"X-Hook-Pass": {"k-1"}}

	for name, refused := range map[string]struct {
		method, url, body string
		header            http.Header
		status            int
	}{
		"another method":   {http.MethodGet, address, ``, pass, http.StatusNotFound},
		"no password":      {http.MethodPost, address, `{"kind":"order"}`, nil, http.StatusUnauthorized},
		"a wrong password": {http.MethodPost, address, `{"kind":"order"}`, http.Header{"X-Hook-Pass": {"no"}}, http.StatusUnauthorized},
		"filtered out":     {http.MethodPost, address, `{"kind":"refund"}`, pass, http.StatusOK},
		"another path":     {http.MethodPost, address + "/1/2/3", `{"kind":"order"}`, pass, http.StatusNotFound},
	} {
		if got := h.send(refused.method, refused.url, refused.body, refused.header); got.Code != refused.status {
			t.Errorf("%s = %d %s, want %d", name, got.Code, got.Body, refused.status)
		}
		if listen := h.listened(t, stored); listen.ReceivedAt != nil {
			t.Fatalf("%s was kept: %s", name, listen.Item)
		}
	}

	if got := h.send(http.MethodPost, address+"/42", `{"kind":"order"}`, pass); got.Code != http.StatusOK {
		t.Fatalf("the right request = %d %s", got.Code, got.Body)
	}
	item := string(h.listened(t, stored).Item)
	if !strings.Contains(item, `"id":"42"`) || strings.Contains(item, "k-1") {
		t.Errorf("the kept request = %s, want the path parameter and no password", item)
	}
}

func TestABrowserMayAskAWaitingWebhookFirst(t *testing.T) {
	h := newHarness(t)
	address := h.listen(t, h.draft(t, webhookDocument("Browser", postParameters(nil))), time.Minute)
	got := h.send(http.MethodOptions, address, ``, http.Header{"Origin": {"https://shop.example"}, "Access-Control-Request-Method": {"POST"}})
	if got.Code != http.StatusNoContent || !strings.Contains(got.Header().Get("Access-Control-Allow-Methods"), "POST") {
		t.Errorf("the preflight = %d %v, want the trigger's methods", got.Code, got.Header())
	}
}

func TestAWaitEndsByItselfAndIsSweptWithItsRequest(t *testing.T) {
	h := newHarness(t)
	stored := h.draft(t, webhookDocument("Late", postParameters(nil)))
	address := h.listen(t, stored, -time.Second)
	if got := h.send(http.MethodPost, address, `{}`, nil); got.Code != http.StatusNotFound {
		t.Errorf("after the time = %d, want 404", got.Code)
	}
	if _, err := h.workflows.WebhookListen(context.Background(), h.tenant, stored, "trigger"); err == nil {
		t.Error("the wait is still there after its time")
	}
	address = h.listen(t, stored, time.Minute)
	h.send(http.MethodPost, address, `{}`, nil)
	if swept, err := h.workflows.PruneWebhookListens(context.Background(), time.Now().Add(repository.WebhookListenKept-time.Minute), 0); err != nil || swept != 0 {
		t.Errorf("swept %d (%v) while the request is kept, want 0", swept, err)
	}
	if swept, err := h.workflows.PruneWebhookListens(context.Background(), time.Now().Add(repository.WebhookListenKept+time.Minute), 0); err != nil || swept != 1 {
		t.Errorf("swept %d (%v) once the request's time was over, want 1", swept, err)
	}
}

func TestOfManyRequestsAtOnceAWaitingWebhookKeepsOne(t *testing.T) {
	h := newHarness(t)
	address := h.listen(t, h.draft(t, webhookDocument("Busy", postParameters(nil))), time.Minute)
	var group sync.WaitGroup
	answers := make(chan int, 8)
	for range cap(answers) {
		group.Go(func() { answers <- h.send(http.MethodPost, address, `{}`, nil).Code })
	}
	group.Wait()
	close(answers)
	kept := 0
	for code := range answers {
		switch code {
		case http.StatusOK:
			kept++
		case http.StatusNotFound:
		default:
			t.Errorf("a request = %d, want 200 or 404", code)
		}
	}
	if kept != 1 {
		t.Errorf("%d requests were told they were kept, want 1", kept)
	}
}

// Once the workflow is active its requests run it, whoever still waits.
func TestAnActiveWorkflowRunsItsRequestsAlthoughSomebodyWaits(t *testing.T) {
	h := newHarness(t)
	stored := h.draft(t, webhookDocument("Live", postParameters(nil)))
	address := h.listen(t, stored, time.Minute)
	if _, err := h.workflows.Activate(context.Background(), h.tenant, stored.ID, h.registry); err != nil {
		t.Fatal(err)
	}
	if got := h.send(http.MethodPost, address, `{}`, nil); got.Code != http.StatusOK || countRows(t, h, "executions") != 1 {
		t.Errorf("the request = %d and %d runs, want one run", got.Code, countRows(t, h, "executions"))
	}
	if listen := h.listened(t, stored); listen.ReceivedAt != nil {
		t.Error("the request of an active workflow was kept as a test")
	}
}

func TestOnlyATriggerCalledAtSuchAnAddressCanWait(t *testing.T) {
	registry := webhook.NewRegistry()
	if err := nodes.RegisterTriggerKinds(registry); err != nil {
		t.Fatal(err)
	}
	for nodeType, want := range map[string]bool{
		nodes.WebhookNodeType: true, "kilasflow.slackTrigger": true,
		"kilasflow.formTrigger": false, "kilasflow.chatTrigger": false, "kilasflow.mcpTrigger": false,
	} {
		if got := registry.Listens(nodeType); got != want {
			t.Errorf("Listens(%s) = %v, want %v", nodeType, got, want)
		}
	}
}
