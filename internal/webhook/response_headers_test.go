package webhook_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const (
	sessionCookie = "session=s3cret-one; Path=/; HttpOnly"
	refreshCookie = "refresh=s3cret-two; Path=/v1/refresh; HttpOnly"
)

// cookieAnswer is a login's Respond node: two cookies under one name, one of
// them from the data.
func cookieAnswer(respond map[string]any) workflow.Node {
	parameters := map[string]any{
		"respondWith": "text", "responseBody": "in",
		"responseHeaders": map[string]any{
			"Set-Cookie": []any{sessionCookie, map[string]any{"mode": "expression", "value": "{{ 'refresh=s3cret-two' + '; Path=/v1/refresh; HttpOnly' }}"}},
			"X-Id":       "7",
		},
	}
	for name, value := range respond {
		parameters[name] = value
	}
	return workflow.Node{ID: "respond", Name: "Respond to Webhook", Type: nodes.RespondNodeType, TypeVersion: workflow.V(1), Parameters: parameters}
}

func assertBothCookies(t *testing.T, way string, response *httptest.ResponseRecorder) {
	t.Helper()
	if got := response.Header().Values("Set-Cookie"); response.Code != http.StatusOK || !slices.Equal(got, []string{sessionCookie, refreshCookie}) {
		t.Errorf("%s: answered %d with Set-Cookie = %q, want both cookies in order", way, response.Code, got)
	}
	if got := response.Header().Values("X-Id"); !slices.Equal(got, []string{"7"}) {
		t.Errorf("%s: X-Id = %q", way, got)
	}
}

// However a run is carried out, its caller gets both cookies, and whoever reads
// the run afterwards gets neither.
func TestAnAnswerSetsTwoCookiesOnEveryPath(t *testing.T) {
	t.Run("queued", func(t *testing.T) {
		h := newHarness(t)
		active := h.activate(t, webhookDocument("Log in", map[string]any{
			"path": "log-in", "httpMethod": http.MethodPost, "responseMode": "responseNode",
		}, cookieAnswer(nil)))
		triggers := webhook.NewRegistry()
		if err := nodes.RegisterTriggerKinds(triggers); err != nil {
			t.Fatalf("RegisterTriggerKinds() error = %v", err)
		}
		// No broker: this boundary has to read the answer back from storage,
		// as it does when another process runs the workflow.
		elsewhere := webhook.NewHandler(h.workflows, h.runner, h.credentials, nil, webhook.Limits{
			MaxBodyBytes: 512, ResponseTimeout: 5 * time.Second,
		}).WithTriggers(triggers)
		for way, boundary := range map[string]http.Handler{"from the event": h.handler, "from storage": elsewhere} {
			recorder := httptest.NewRecorder()
			drainWhile(t, h, func() {
				boundary.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, h.url(t, active), strings.NewReader(`{}`)))
			})
			assertBothCookies(t, way, recorder)
		}
		for _, run := range h.stored(t, active.ID, 2) {
			record, err := h.runner.Get(context.Background(), h.tenant, run.ID)
			if err != nil {
				t.Fatal(err)
			}
			for _, step := range record.NodeRuns {
				if shown := string(execution.RedactResponse(step.Response)); strings.Contains(shown, "s3cret") {
					t.Errorf("the run shows a cookie: %s", shown)
				}
			}
		}
	})
	t.Run("inline webhook", func(t *testing.T) {
		h, _ := fastHarness(t, newHarness(t), engine.FastOptions{}, engine.InlineOptions{Concurrency: 2})
		active := h.activate(t, webhookDocument("Log in", map[string]any{
			"path": "log-in", "httpMethod": http.MethodPost, "responseMode": "responseNode",
		}, cookieAnswer(nil)))
		response := h.deliver(t, active)
		assertBothCookies(t, "inline", response)
		if h.queuedCount() != 0 {
			t.Error("the run was queued")
		}
	})
	t.Run("endpoint", func(t *testing.T) {
		h, _ := fastHarness(t, newHarness(t), engine.FastOptions{}, engine.InlineOptions{Concurrency: 2})
		h.activate(t, endpointDocument("Fast", fastEndpoint("/fast", nil), cookieAnswer(nil)))
		h.activate(t, endpointDocument("Automatic", automaticEndpoint("/automatic", nil), cookieAnswer(nil)))
		router, base := h.endpointServer(t)
		assertBothCookies(t, "fast", call(router, base+"/v1/fast"))
		assertBothCookies(t, "automatic", call(router, base+"/v1/automatic"))
	})
	t.Run("file", func(t *testing.T) {
		h, files := harnessWithFiles(t)
		h.handler.(*webhook.Handler).WithBinaries(files)
		payload := filePayload()
		active := h.activate(t, fileResponder(t, "file", upstreamFile(t, payload), cookieAnswer(map[string]any{"respondWith": "binary"}).Parameters))
		recorder := httptest.NewRecorder()
		drainWhile(t, h, func() {
			h.handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, h.url(t, active), strings.NewReader(`{}`)))
		})
		assertBothCookies(t, "file", recorder)
		if recorder.Body.Len() != len(payload) {
			t.Errorf("body = %d bytes, want the file's %d", recorder.Body.Len(), len(payload))
		}
	})
}

// The trigger's own headers go out with an immediate answer, in the shape an
// import keeps and in the one the editor writes.
func TestAnImmediateAnswerSetsTwoCookies(t *testing.T) {
	h := newHarness(t)
	for path, headers := range map[string]map[string]any{
		"listed": {"entries": []any{
			map[string]any{"name": "Set-Cookie", "value": sessionCookie}, map[string]any{"name": "Set-Cookie", "value": refreshCookie},
			map[string]any{"name": "X-Id", "value": "7"},
		}},
		"mapped": {"Set-Cookie": []any{sessionCookie, refreshCookie}, "X-Id": "7"},
	} {
		active := h.activate(t, webhookDocument("Ack "+path, map[string]any{
			"path": path, "httpMethod": http.MethodPost, "responseMode": "immediate",
			"options": map[string]any{"responseHeaders": headers},
		}))
		assertBothCookies(t, path, h.deliver(t, active))
	}
}

// A trigger saved in n8n's shape answered with the last value of a header listed
// twice before two cookies could be sent, and only the cookies change.
func TestAnImportedHeaderListKeepsItsLastValue(t *testing.T) {
	h := newHarness(t)
	active := h.activate(t, webhookDocument("Ack", map[string]any{
		"path": "ack", "httpMethod": http.MethodPost, "responseMode": "immediate",
		"options": map[string]any{"responseHeaders": map[string]any{"entries": []any{
			map[string]any{"name": "Cache-Control", "value": "public, max-age=60"}, map[string]any{"name": "cache-control", "value": "no-store"},
			map[string]any{"name": "X-A", "value": "1"}, map[string]any{"name": "X-A", "value": "2"},
		}}},
	}))
	response := h.deliver(t, active)
	for name, want := range map[string]string{"Cache-Control": "no-store", "X-A": "2"} {
		if got := response.Header().Values(name); !slices.Equal(got, []string{want}) {
			t.Errorf("%s = %q, want only %q", name, got, want)
		}
	}
}

// Naming a header twice, in one spelling or two, reaches past nothing the
// server decides for itself.
func TestARepeatedHeaderCannotWeakenTheSandbox(t *testing.T) {
	h := newHarness(t)
	weak := "sandbox allow-scripts allow-same-origin"
	headers := map[string]any{
		"Content-Security-Policy": []any{weak, "default-src *"}, "content-security-policy": weak,
		"X-Content-Type-Options": []any{"sniff", "off"}, "x-content-type-options": "sniff",
		"Content-Type": []any{"image/svg+xml", "text/html"},
	}
	responder := h.activate(t, respondDocument("weakened-twice", map[string]any{
		"respondWith": "text", "responseBody": `<script>alert(1)</script>`, "responseHeaders": headers,
	}))
	immediate := h.activate(t, webhookDocument("Ack", map[string]any{
		"path": "ack-twice", "httpMethod": http.MethodPost, "responseMode": "immediate",
		"options": map[string]any{"responseData": "<p>hi</p>", "responseHeaders": headers},
	}))
	for way, active := range map[string]workflow.StoredWorkflow{"respond node": responder, "immediate": immediate} {
		recorder := httptest.NewRecorder()
		drainWhile(t, h, func() {
			h.handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, h.url(t, active), strings.NewReader(`{}`)))
		})
		assertSandboxed(t, recorder)
		for _, name := range []string{"Content-Security-Policy", "X-Content-Type-Options", "Content-Type"} {
			if got := recorder.Header().Values(name); len(got) != 1 || strings.Contains(got[0], "allow-same-origin") {
				t.Errorf("%s: %s = %q, want one value, the server's", way, name, got)
			}
		}
	}
}

// The response headers of a trigger go with every answer its workflow gives,
// and a Respond to Webhook node has the last word on its own.
func TestTheTriggersHeadersGoWithEveryAnswer(t *testing.T) {
	options := func() map[string]any {
		return map[string]any{"responseHeaders": map[string]any{
			"Cache-Control": "no-store", "X-Id": "trigger", "Content-Type": "application/hal+json", "Content-Length": "3",
		}}
	}
	respond := workflow.Node{ID: "respond", Name: "Respond", Type: nodes.RespondNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"respondWith": "json", "responseBody": map[string]any{"mode": "expression", "value": `{{ {"ok": true} }}`}, "responseHeaders": map[string]any{"X-Id": "node"}}}
	check := func(t *testing.T, response *httptest.ResponseRecorder, id string) {
		t.Helper()
		header := response.Header()
		if response.Code != http.StatusOK || header.Get("Cache-Control") != "no-store" || !slices.Equal(header.Values("X-Id"), []string{id}) ||
			header.Get("Content-Type") != "application/hal+json" || header.Get("Content-Length") != "" {
			t.Errorf("answer = %d %v, want the trigger's headers and X-Id %q", response.Code, header, id)
		}
	}
	for _, mode := range []string{"fast", "automatic", "durable"} {
		t.Run(mode, func(t *testing.T) {
			h, _ := fastHarness(t, newHarness(t), engine.FastOptions{}, engine.InlineOptions{Concurrency: 2})
			for path, more := range map[string]map[string]any{
				"/last": {"responseMode": "lastNode"}, "/all": {"responseMode": "lastNode", "responseData": "allEntries"},
				"/none": {"responseMode": "lastNode", "responseData": "noData"},
			} {
				more["options"] = options()
				h.activate(t, endpointDocument("Last "+path, withExecution(fastEndpoint(path, more), mode),
					workflow.Node{ID: "set", Name: "Set", Type: "kilasflow.noOp", TypeVersion: workflow.V(1), Parameters: map[string]any{}}))
			}
			h.activate(t, endpointDocument("Respond", withExecution(fastEndpoint("/respond", map[string]any{"options": options()}), mode), respond))
			h.activate(t, endpointDocument("Fails", withExecution(fastEndpoint("/fails", map[string]any{"responseMode": "lastNode", "options": options()}), mode),
				workflow.Node{ID: "stop", Name: "Stop", Type: "kilasflow.stopAndError", TypeVersion: workflow.V(1),
					Parameters: map[string]any{"errorType": "errorMessage", "errorMessage": "no"}}))
			router, base := h.endpointServer(t)
			stop := h.working(t)
			defer stop()
			for _, path := range []string{"/last", "/all", "/none"} {
				check(t, call(router, base+"/v1"+path), "trigger")
			}
			check(t, call(router, base+"/v1/respond"), "node")
			if failed := call(router, base+"/v1/fails"); failed.Code != http.StatusInternalServerError || failed.Header().Get("X-Id") != "" ||
				failed.Header().Get("Content-Type") != "application/json" {
				t.Errorf("a failed run answered %d %v, want none of the trigger's headers", failed.Code, failed.Header())
			}
		})
	}
	t.Run("webhook", func(t *testing.T) {
		h := newHarness(t)
		active := h.activate(t, webhookDocument("Last", map[string]any{
			"path": "last", "httpMethod": http.MethodPost, "responseMode": "lastNode",
			"options": map[string]any{"responseHeaders": map[string]any{"Content-Type": "text/html", "Content-Security-Policy": "default-src *"}},
		}))
		stop := h.working(t)
		defer stop()
		response := h.deliver(t, active)
		if response.Header().Get("Content-Type") != "text/html" || !strings.HasPrefix(response.Header().Get("Content-Security-Policy"), "sandbox") {
			t.Errorf("answer = %d %v, want HTML in the sandbox", response.Code, response.Header())
		}
	})
}
