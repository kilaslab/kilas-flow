package webhook_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/tools"
	"github.com/kilaslab/kilas-flow/internal/webhook"
)

// Whoever waits for the answer of a run does not wait for what its tenant has in the
// queue already.
func TestACallerDoesNotWaitForRunsThatNobodyWaitsFor(t *testing.T) {
	h, service := toolHarness(t, true, 20*time.Second, nil)
	immediate := h.activate(t, webhookDocument("Acknowledged", map[string]any{"path": "now", "httpMethod": http.MethodPost, "responseMode": "immediate"}))
	held := h.activate(t, webhookDocument("Held", map[string]any{"path": "held", "httpMethod": http.MethodPost, "responseMode": "lastNode"}))
	h.activate(t, toolCallDocument(respondText("done")))
	server := h.stoppable(t, webhook.Limits{MaxBodyBytes: 512, ResponseTimeout: 20 * time.Second})
	for range 6 {
		_, answers := server.post(t, context.Background(), h.url(t, immediate))
		if got := awaitAnswer(t, answers); got.response.StatusCode != http.StatusOK {
			t.Fatalf("status = %d", got.response.StatusCode)
		}
		server.awaitReturn(t, 5*time.Second)
	}
	// Every other run is one of theirs, and the first after each that somebody waits for.
	begin := func(runs int) {
		for range runs {
			if worked, err := h.runtime.RunOnce(context.Background()); err != nil || !worked {
				t.Fatalf("RunOnce() = %v, %v", worked, err)
			}
		}
	}
	_, answers := server.post(t, context.Background(), h.url(t, held))
	server.stillWaiting(t, "before its run began")
	begin(1)
	if got := awaitAnswer(t, answers); got.response.StatusCode != http.StatusOK || !strings.Contains(got.body, "id") {
		t.Errorf("it is answered with %d %q", got.response.StatusCode, got.body)
	}

	called := make(chan tools.Outcome, 1)
	go func() {
		outcome, err := callTool(context.Background(), h, service, tools.Call{Input: map[string]any{"receipt": "SRV-1"}})
		if err != nil {
			t.Error(err)
		}
		called <- outcome
	}()
	time.Sleep(200 * time.Millisecond)
	begin(2)
	select {
	case outcome := <-called:
		if string(outcome.Result) != string(json.RawMessage(`"done"`)) {
			t.Errorf("the tool gave %+v", outcome)
		}
	case <-time.After(5 * time.Second):
		t.Error("a tool's caller waits behind them")
	}
}
