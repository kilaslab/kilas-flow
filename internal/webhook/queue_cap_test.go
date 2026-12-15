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
// refusal releases the delivery's claim, so the sender's retry of that same
// delivery runs once the backlog drains rather than being answered as a
// duplicate of nothing. Another tenant's webhooks still queue.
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
// recognisable as ErrTenantQueueFull; zero turns the bound off.
func TestTheTenantQueueBoundIsOffAtZero(t *testing.T) {
	h := newHarnessWith(t, func(deps *engine.ServiceDeps) { deps.MaxQueuedPerTenant = 0 })
	url := h.url(t, h.activate(t, webhookDocument("Orders", map[string]any{"path": "orders", "httpMethod": http.MethodPost})))
	for index := range 5 {
		if recorder := deliver(h, url, ""); recorder.Code != http.StatusOK {
			t.Fatalf("delivery %d with the bound off: status = %d", index, recorder.Code)
		}
	}

	capped := newHarnessWith(t, func(deps *engine.ServiceDeps) { deps.MaxQueuedPerTenant = 1 })
	active := capped.activate(t, webhookDocument("Orders", map[string]any{"path": "orders", "httpMethod": http.MethodPost}))
	binding := repository.WebhookBinding{TenantID: capped.tenant.ID, WorkflowID: active.ID, WorkflowVersionID: active.ActiveVersion.ID, NodeID: "trigger"}
	if _, err := capped.runtime.QueueWebhook(context.Background(), binding, json.RawMessage(`{}`)); err != nil {
		t.Fatalf("first QueueWebhook() error = %v", err)
	}
	_, err := capped.runtime.QueueWebhook(context.Background(), binding, json.RawMessage(`{}`))
	if err == nil || !strings.Contains(err.Error(), "1 queued, the limit is 1") {
		t.Fatalf("second QueueWebhook() error = %v, want the bound named", err)
	}
	if !errors.Is(err, execution.ErrTenantQueueFull) {
		t.Fatalf("second QueueWebhook() error = %v, want ErrTenantQueueFull", err)
	}
}
