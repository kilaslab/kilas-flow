package webhook_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// A workflow that logs somebody in answers with a cookie or a token. The caller
// gets it as the workflow wrote it, whether this process ran the workflow or
// another one did and left the answer in storage, and whoever reads the run
// afterwards does not.
func TestACookieAndATokenReachTheCallerButNotTheRunsReader(t *testing.T) {
	const cookie = "sid=s3cret-session; HttpOnly; Path=/"
	h := newHarness(t)
	active := h.activate(t, webhookDocument("Log in", map[string]any{
		"path": "log-in", "httpMethod": http.MethodPost, "responseMode": "responseNode",
	}, workflow.Node{
		ID: "respond", Name: "Respond to Webhook", Type: nodes.RespondNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{
			"respondWith": "json", "responseCode": float64(200), "responseBody": `{"token":"s3cret-token","user":"ana"}`,
			"responseHeaders": map[string]any{"Set-Cookie": cookie, "X-Auth-Token": "s3cret-header"},
		},
	}))
	triggers := webhook.NewRegistry()
	if err := nodes.RegisterTriggerKinds(triggers); err != nil {
		t.Fatalf("RegisterTriggerKinds() error = %v", err)
	}
	// A nil broker: this boundary sees no event, as when another process runs
	// the workflow, and must read the stored answer.
	elsewhere := webhook.NewHandler(h.workflows, h.runner, h.credentials, nil, webhook.Limits{
		MaxBodyBytes: 512, ResponseTimeout: 5 * time.Second,
	}).WithTriggers(triggers)

	for name, boundary := range map[string]http.Handler{"this process": h.handler, "another process": elsewhere} {
		recorder := httptest.NewRecorder()
		drainWhile(t, h, func() {
			boundary.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, h.url(t, active), strings.NewReader(`{}`)))
		})
		if got := recorder.Header().Get("Set-Cookie"); got != cookie {
			t.Errorf("%s: Set-Cookie = %q, want %q", name, got, cookie)
		}
		if got := recorder.Header().Get("X-Auth-Token"); got != "s3cret-header" {
			t.Errorf("%s: X-Auth-Token = %q", name, got)
		}
		if !strings.Contains(recorder.Body.String(), "s3cret-token") {
			t.Errorf("%s: body = %s, want the token", name, recorder.Body)
		}
	}

	scope := repository.TenantScope{ID: repository.DefaultTenantID}
	page, err := repository.NewExecutionStore(h.db.DB).List(context.Background(), scope, repository.ExecutionFilter{Limit: 10})
	if err != nil || len(page.Records) != 2 {
		t.Fatalf("List() = %d runs, %v, want 2", len(page.Records), err)
	}
	for _, run := range page.Records {
		record, err := h.runner.Get(context.Background(), scope, run.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, node := range record.NodeRuns {
			shown := execution.RedactResponse(node.Response)
			if strings.Contains(string(shown)+string(node.Input)+string(node.Output), "s3cret") {
				t.Errorf("node %s shows a credential: %s %s", node.NodeID, shown, node.Output)
			}
			if len(shown) > 0 && !json.Valid(shown) {
				t.Errorf("not JSON: %s", shown)
			}
		}
	}
}
