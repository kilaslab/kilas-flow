package webhook_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// Reader: the webhook response (FEAT-5xp08w). A caller held for a lastNode or
// responseNode answer is answered from the run as it ends, so a workflow that
// keeps none of its runs, and writes no progress, still answers every caller —
// including a boundary that never sees the run's events and reads the answer
// from storage, as an API process does for a worker in another process. Only
// afterwards does the sweep delete the run.
func TestAWebhookWhoseRunsAreNotKeptStillAnswersItsCaller(t *testing.T) {
	notKept := map[string]any{"saveDataSuccessExecution": "none", "saveExecutionProgress": false}

	t.Run("last node", func(t *testing.T) {
		h := newHarness(t)
		document := webhookDocument("Last node unsaved", map[string]any{
			"path": "last-unsaved", "httpMethod": http.MethodPost, "responseMode": "lastNode",
		}, workflow.Node{
			ID: "set", Name: "Set", Type: "kilasflow.set", TypeVersion: workflow.V(1),
			Parameters: map[string]any{"assignments": map[string]any{"status": "ready"}},
		})
		document.Settings = notKept
		active := h.activate(t, document)

		recorder := httptest.NewRecorder()
		drainWhile(t, h, func() {
			h.handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, h.url(t, active), strings.NewReader(`{}`)))
		})
		if recorder.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", recorder.Code, recorder.Body)
		}
		if item := decodeBody[map[string]any](t, recorder); item["status"] != "ready" {
			t.Errorf("body = %s, want the Set node's item", recorder.Body)
		}
		assertSweptOnce(t, h)
	})

	t.Run("respond to webhook read from storage", func(t *testing.T) {
		h := newHarness(t)
		document := webhookDocument("Responder unsaved", map[string]any{
			"path": "reply-unsaved", "httpMethod": http.MethodPost, "responseMode": "responseNode",
		}, workflow.Node{
			ID: "respond", Name: "Respond to Webhook", Type: nodes.RespondNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{"respondWith": "json", "responseCode": float64(201), "responseBody": `{"ok":true}`},
		})
		document.Settings = notKept
		active := h.activate(t, document)

		triggers := webhook.NewRegistry()
		if err := nodes.RegisterTriggerKinds(triggers); err != nil {
			t.Fatalf("RegisterTriggerKinds() error = %v", err)
		}
		// A nil broker: this boundary sees no event and must read the answer
		// the run stored.
		boundary := webhook.NewHandler(h.workflows, h.runner, h.credentials, nil, webhook.Limits{
			MaxBodyBytes: 512, ResponseTimeout: 5 * time.Second,
		}).WithTriggers(triggers)

		recorder := httptest.NewRecorder()
		drainWhile(t, h, func() {
			boundary.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, h.url(t, active), strings.NewReader(`{}`)))
		})
		if recorder.Code != http.StatusCreated || recorder.Body.String() != `{"ok":true}` {
			t.Fatalf("answer = (%d, %s), want the Respond node's 201 and body", recorder.Code, recorder.Body)
		}
		assertSweptOnce(t, h)
	})
}

// assertSweptOnce proves the delivery's run was scheduled for deletion: it
// survives a sweep now and is gone after the grace period.
func assertSweptOnce(t *testing.T, h harness) {
	t.Helper()
	store := repository.NewExecutionStore(h.db.DB)
	keep := func(string, string) error { return nil }
	if got, err := store.DiscardUnsaved(context.Background(), time.Now(), 0, keep); err != nil || got != 0 {
		t.Fatalf("sweep inside the grace period = (%d, %v), want nothing deleted", got, err)
	}
	if got, err := store.DiscardUnsaved(context.Background(), time.Now().Add(engine.DefaultUnsavedGrace+time.Minute), 0, keep); err != nil || got != 1 {
		t.Fatalf("sweep after the grace period = (%d, %v), want the delivery's run deleted", got, err)
	}
}
