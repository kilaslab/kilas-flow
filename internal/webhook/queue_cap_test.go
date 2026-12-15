package webhook_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// deliver posts one JSON delivery and returns the recorder.
func deliver(h harness, url, deliveryID string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, url, strings.NewReader(`{"n":1}`))
	request.Header.Set("Content-Type", "application/json")
	if deliveryID != "" {
		request.Header.Set("X-Delivery-Id", deliveryID)
	}
	recorder := httptest.NewRecorder()
	h.handler.ServeHTTP(recorder, request)
	return recorder
}

// A tenant whose queue is at execution.max_queued_per_tenant has its next
// webhook delivery refused with 429 and Retry-After, and nothing queued. The
// refusal comes before the delivery id is claimed, so the sender's retry of
// that same delivery runs once the backlog drains rather than being answered
// as a duplicate of nothing. Another tenant's webhooks still queue.
func TestAFullTenantQueueRefusesWebhooksWith429(t *testing.T) {
	h := newHarnessWith(t, func(deps *engine.ServiceDeps) { deps.MaxQueuedPerTenant = 2 })
	other := h
	other.tenant = repository.TenantScope{ID: "tenant-b"}
	parameters := map[string]any{"path": "orders", "httpMethod": http.MethodPost, "deliveryIdHeader": "X-Delivery-Id"}
	mine := h.url(t, h.activate(t, webhookDocument("Orders", parameters)))
	theirs := other.url(t, other.activate(t, webhookDocument("Orders", parameters)))

	for _, id := range []string{"d1", "d2"} {
		if recorder := deliver(h, mine, id); recorder.Code != http.StatusOK {
			t.Fatalf("delivery %s under the bound: status = %d (%s)", id, recorder.Code, recorder.Body)
		}
	}
	refused := deliver(h, mine, "d3")
	if refused.Code != http.StatusTooManyRequests {
		t.Fatalf("delivery past the bound: status = %d (%s), want 429", refused.Code, refused.Body)
	}
	if refused.Header().Get("Retry-After") != "30" {
		t.Errorf("Retry-After = %q, want 30", refused.Header().Get("Retry-After"))
	}
	if strings.Contains(refused.Body.String(), "tenant-") || strings.Contains(refused.Body.String(), "queued, the limit") {
		t.Errorf("the refusal tells the sender more than that it should retry: %s", refused.Body)
	}
	if h.queuedCount() != 2 {
		t.Fatalf("queued %d executions, want the 2 under the bound", h.queuedCount())
	}

	// The other tenant's queue is its own.
	if recorder := deliver(other, theirs, "b1"); recorder.Code != http.StatusOK {
		t.Fatalf("another tenant's delivery: status = %d (%s), want it queued", recorder.Code, recorder.Body)
	}

	// Once the backlog drains, the refused delivery's retry runs.
	h.drain(t)
	if recorder := deliver(h, mine, "d3"); recorder.Code != http.StatusOK {
		t.Fatalf("the refused delivery's retry after the drain: status = %d (%s)", recorder.Code, recorder.Body)
	}
	if h.queuedCount() != 4 {
		t.Fatalf("queued %d executions, want 4 (two, the other tenant's, the retry)", h.queuedCount())
	}
}

// Only webhook deliveries are bounded: a due schedule refused here would be
// lost, where a webhook's sender retries.
func TestAFullTenantQueueStillTakesScheduledRuns(t *testing.T) {
	h := newHarnessWith(t, func(deps *engine.ServiceDeps) { deps.MaxQueuedPerTenant = 1 })
	active := h.activate(t, webhookDocument("Orders", map[string]any{"path": "orders", "httpMethod": http.MethodPost}))
	url := h.url(t, active)
	if recorder := deliver(h, url, ""); recorder.Code != http.StatusOK {
		t.Fatalf("first delivery: status = %d", recorder.Code)
	}
	if recorder := deliver(h, url, ""); recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("second delivery: status = %d, want 429", recorder.Code)
	}
	_, err := h.runtime.QueueScheduled(context.Background(), h.tenant.ID, active.ID, active.ActiveVersion.ID, "trigger", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("a scheduled run past the bound was refused: %v", err)
	}
}

// The engine's own refusal names the bound for the operator's log, and is
// recognisable as ErrTenantQueueFull; zero turns the bound off. QueueWebhook
// itself stays unbounded: Telegram's polling queues its updates through it
// after the offset has moved on, so a refusal there would lose the update.
func TestTheTenantQueueBoundIsOffAtZero(t *testing.T) {
	h := newHarnessWith(t, func(deps *engine.ServiceDeps) { deps.MaxQueuedPerTenant = 0 })
	url := h.url(t, h.activate(t, webhookDocument("Orders", map[string]any{"path": "orders", "httpMethod": http.MethodPost})))
	for index := range 5 {
		if recorder := deliver(h, url, ""); recorder.Code != http.StatusOK {
			t.Fatalf("delivery %d with the bound off: status = %d", index, recorder.Code)
		}
	}
	if err := h.runtime.AdmitWebhook(context.Background(), h.tenant.ID); err != nil {
		t.Fatalf("AdmitWebhook() with the bound off = %v", err)
	}

	capped := newHarnessWith(t, func(deps *engine.ServiceDeps) { deps.MaxQueuedPerTenant = 1 })
	active := capped.activate(t, webhookDocument("Orders", map[string]any{"path": "orders", "httpMethod": http.MethodPost}))
	binding := repository.WebhookBinding{TenantID: capped.tenant.ID, WorkflowID: active.ID, WorkflowVersionID: active.ActiveVersion.ID, NodeID: "trigger"}
	for index := range 2 {
		if _, err := capped.runtime.QueueWebhook(context.Background(), binding, json.RawMessage(`{}`)); err != nil {
			t.Fatalf("QueueWebhook() %d past the bound = %v; a polled update must never be refused", index, err)
		}
	}
	err := capped.runtime.AdmitWebhook(context.Background(), capped.tenant.ID)
	if err == nil || !strings.Contains(err.Error(), "2 queued, the limit is 1") {
		t.Fatalf("AdmitWebhook() = %v, want the bound named", err)
	}
	if !errors.Is(err, execution.ErrTenantQueueFull) {
		t.Fatalf("AdmitWebhook() = %v, want ErrTenantQueueFull", err)
	}
	if err := capped.runtime.AdmitWebhook(context.Background(), "tenant-b"); err != nil {
		t.Fatalf("AdmitWebhook() for a tenant with nothing queued = %v", err)
	}
}

// An MCP Server Trigger is bounded the same way, on the methods that queue a
// run: listing or calling the tools past the bound is an HTTP 429 a client
// can back off on, while the handshake is still answered.
func TestAFullTenantQueueRefusesMCPToolCallsWith429(t *testing.T) {
	h := newHarnessWith(t, func(deps *engine.ServiceDeps) { deps.MaxQueuedPerTenant = 1 })
	active := h.activate(t, mcpDocument(map[string]any{"path": "tools", "authentication": "none"}))
	url := h.url(t, active)
	if _, err := h.runtime.QueueScheduled(context.Background(), h.tenant.ID, active.ID, active.ActiveVersion.ID, "server", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("filling the queue: %v", err)
	}

	initialized, _ := h.rpc(t, h.handler, url, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`, nil)
	if initialized.Code != http.StatusOK {
		t.Fatalf("initialize at the bound = %d (%s), want it answered", initialized.Code, initialized.Body)
	}
	if listed, _ := h.rpc(t, h.handler, url, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`, nil); listed.Code != http.StatusTooManyRequests {
		t.Fatalf("tools/list past the bound = %d (%s), want 429", listed.Code, listed.Body)
	}
	called, _ := h.rpc(t, h.handler, url, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"calculator","arguments":{"expression":"1+1"}}}`, nil)
	if called.Code != http.StatusTooManyRequests || called.Header().Get("Retry-After") != "30" {
		t.Fatalf("tools/call past the bound = %d Retry-After %q (%s), want 429 with Retry-After 30",
			called.Code, called.Header().Get("Retry-After"), called.Body)
	}
	// A tool call sent as a notification runs nothing, so it is not refused.
	if notified, _ := h.rpc(t, h.handler, url, `{"jsonrpc":"2.0","method":"tools/call","params":{"name":"calculator","arguments":{"expression":"1+1"}}}`, nil); notified.Code != http.StatusAccepted {
		t.Fatalf("a tools/call notification at the bound = %d (%s), want 202", notified.Code, notified.Body)
	}
	if h.queuedCount() != 0 {
		t.Fatalf("the refused MCP requests queued %d executions, want none", h.queuedCount())
	}
}
