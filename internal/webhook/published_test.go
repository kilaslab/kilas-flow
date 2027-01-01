package webhook_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/freshcache"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// publish makes document the active version of a workflow that is there.
func (h harness) publish(t *testing.T, workflowID string, document workflow.Document) {
	t.Helper()
	document.ID = workflowID
	if _, err := h.workflows.SaveDraft(context.Background(), h.tenant, document); err != nil {
		t.Errorf("SaveDraft() error = %v", err)
	}
	if _, err := h.workflows.Activate(context.Background(), h.tenant, workflowID, h.registry); err != nil {
		t.Errorf("Activate() error = %v", err)
	}
}

// A request that finds its workflow published anew before its run has changed
// anything is answered by the new version, and nobody hears of it.
func TestARequestGoesToTheVersionPublishedMeanwhile(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		reads := h.reading(t)
		h, acts := fastHarness(t, h, engine.FastOptions{}, engine.InlineOptions{Concurrency: 4})
		version := func(name string, parameters map[string]any) workflow.Document {
			return endpointDocument("Order", automaticEndpoint("/order", parameters), readingNode("look"), acts.node("act"),
				respondNode(`{{ JSON.stringify({ version: "`+name+`", q: $("API Endpoint").first().json.query.q }) }}`, 200))
		}
		active := h.activate(t, version("one", nil))
		router, base := h.endpointServer(t)
		during := func(change func()) {
			var once sync.Once
			reads.do = func(_ context.Context, input workflow.NodeInput) (workflow.NodeOutput, error) {
				once.Do(change)
				return workflow.NodeOutput{input["main"]}, nil
			}
		}

		during(func() { h.publish(t, active.ID, version("two", nil)) })
		if response := call(router, base+"/v1/order?q=7"); response.Code != http.StatusOK || strings.TrimSpace(response.Body.String()) != `{"q":"7","version":"two"}` {
			t.Errorf("answered %d %s, want the new version to answer the same request", response.Code, response.Body)
		}
		if calls := acts.calls.Load(); calls != 1 {
			t.Errorf("the node that acts ran %d times, want once", calls)
		}
		first := h.stored(t, active.ID, 1)[0]
		if first.Status != execution.StatusSucceeded || first.WorkflowVersionID == active.ActiveVersion.ID || len(first.NodeRuns) != 4 {
			t.Errorf("stored %s of version %s with %d steps, want one whole run of the new version", first.Status, first.WorkflowVersionID, len(first.NodeRuns))
		}

		// Another trigger asks something else of a request, so that one is asked
		// to come back, and passes its gates then.
		during(func() {
			h.publish(t, active.ID, version("three", map[string]any{"options": map[string]any{"ipWhitelist": "10.9.9.9"}}))
		})
		if response := call(router, base+"/v1/order?q=7"); response.Code != http.StatusServiceUnavailable || response.Header().Get("Retry-After") == "" ||
			!strings.Contains(response.Body.String(), "has just changed") {
			t.Errorf("with another trigger answered %d %s, want the caller told to come back", response.Code, response.Body)
		}

		h.publish(t, active.ID, version("four", nil))
		during(func() {
			if _, err := h.workflows.Deactivate(context.Background(), h.tenant, active.ID); err != nil {
				t.Error(err)
			}
		})
		if response := call(router, base+"/v1/order?q=7"); response.Code != http.StatusServiceUnavailable {
			t.Errorf("switched off meanwhile answered %d %s", response.Code, response.Body)
		}
		if calls := acts.calls.Load(); calls != 1 {
			t.Errorf("the node that acts ran %d times, want still once", calls)
		}
		settled()
		if rows := h.rows(t, active.ID); len(rows) != 1 {
			t.Errorf("%d runs are stored, want only the one that ran", len(rows))
		}
	})
}

// A delivery whose workflow is switched off while it arrives is told to come back,
// whether its run was to begin here or to be queued.
func TestADeliveryToAWorkflowSwitchedOffMeanwhileComesBack(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		h, acts := fastHarness(t, h, engine.FastOptions{}, engine.InlineOptions{Concurrency: 4})
		for name, header := range map[string]string{"begins": "", "queued": "X-Webhook-Id"} {
			active := h.activate(t, webhookDocument(name, map[string]any{"httpMethod": http.MethodPost, "path": name, "deliveryIdHeader": header}, acts.node("act")))
			body := io.MultiReader(strings.NewReader(`{"n":`), readerFunc(func([]byte) (int, error) {
				if _, err := h.workflows.Deactivate(context.Background(), h.tenant, active.ID); err != nil {
					t.Error(err)
				}
				return 0, io.EOF
			}), strings.NewReader(`1}`))
			request := httptest.NewRequest(http.MethodPost, h.url(t, active), body)
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("X-Webhook-Id", "one")
			response := httptest.NewRecorder()
			h.handler.ServeHTTP(response, request)
			if response.Code != http.StatusServiceUnavailable || response.Header().Get("Retry-After") == "" {
				t.Errorf("%s: answered %d %s, want the sender told to come back", name, response.Code, response.Body)
			}
			if rows := h.rows(t, active.ID); len(rows) != 0 {
				t.Errorf("%s: %d runs are stored", name, len(rows))
			}
		}
		if calls := acts.calls.Load(); calls != 0 {
			t.Errorf("the node ran %d times", calls)
		}
	})
}

// A process remembers the routes that another one replaces. The first request
// that meets such a route is told to come back or goes on, as the trigger has
// it, and the next one is answered by the new version at once.
func TestTheFirstRequestToMeetAnotherServersPublishIsTheLast(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		h, acts := fastHarness(t, h, engine.FastOptions{}, engine.InlineOptions{Concurrency: 4})
		version := func(name string, parameters map[string]any) workflow.Document {
			return endpointDocument("Order", automaticEndpoint("/order", parameters), acts.node("act"), respondNode(name, 200))
		}
		active := h.activate(t, version("one", nil))
		// Nothing tells these of what the test publishes.
		var changes freshcache.Changes
		router, base := h.followingEndpointServer(t, &changes)
		h.handler.(*webhook.Handler).Following(&changes)
		answers := func(key string) string {
			request := httptest.NewRequest(http.MethodGet, base+"/v1/order", nil)
			if key != "" {
				request.Header.Set("Idempotency-Key", key)
			}
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			return fmt.Sprint(response.Code, " ", strings.TrimSpace(response.Body.String()))
		}
		limited := func(name, address string) workflow.Document {
			return version(name, map[string]any{"options": map[string]any{"ipWhitelist": address}})
		}
		for round, test := range []struct {
			name, key   string
			document    workflow.Document
			first, next string
		}{
			{"the same trigger", "", version("two", nil), "200 two", "200 two"},
			{"another trigger", "", limited("three", "192.0.2.1"), "503 ", "200 three"},
			{"another trigger and a key", "k", limited("four", "192.0.2.0/24"), "503 ", "200 four"},
			{"switched off", "", workflow.Document{}, "503 ", "404 "},
		} {
			// The route is remembered once a second has passed since a change.
			time.Sleep(1100 * time.Millisecond)
			if got := answers(""); !strings.HasPrefix(got, "200 ") {
				t.Fatalf("%s: before the publish: %s", test.name, got)
			}
			if test.document.Nodes == nil {
				if _, err := h.workflows.Deactivate(t.Context(), h.tenant, active.ID); err != nil {
					t.Fatal(err)
				}
			} else {
				h.publish(t, active.ID, test.document)
			}
			keyOf := func(request int) string {
				if test.key == "" {
					return ""
				}
				return fmt.Sprint(test.key, round, request)
			}
			// On a slow machine the route may have been read again by then.
			if got := answers(keyOf(1)); !strings.HasPrefix(got, test.first) && !strings.HasPrefix(got, test.next) {
				t.Errorf("%s: the first request: %s, want %s", test.name, got, test.first)
			}
			for request := 2; request < 5; request++ {
				if got := answers(keyOf(request)); !strings.HasPrefix(got, test.next) {
					t.Errorf("%s: request %d: %s, want %s", test.name, request, got, test.next)
				}
			}
		}
	})
}

type readerFunc func([]byte) (int, error)

func (read readerFunc) Read(into []byte) (int, error) { return read(into) }

// Publishing again and again under load turns no request away and runs none
// twice, whichever way its run is started.
func TestPublishingUnderLoadTurnsNobodyAway(t *testing.T) {
	post := func(parameters map[string]any, mode string) map[string]any {
		parameters["method"] = http.MethodPost
		return withExecution(parameters, mode)
	}
	for name, test := range map[string]struct {
		document func(act workflow.Node, version int) workflow.Document
		headers  func(request int) map[string]string
	}{
		"an endpoint": {document: func(act workflow.Node, version int) workflow.Document {
			return endpointDocument("Load", post(automaticEndpoint("/load", nil), "automatic"), act, respondNode(fmt.Sprintf(`{"version":%d}`, version), 200))
		}},
		"an endpoint with a key": {document: func(act workflow.Node, version int) workflow.Document {
			return endpointDocument("Load", post(automaticEndpoint("/load", nil), "automatic"), act, respondNode(fmt.Sprintf(`{"version":%d}`, version), 200))
		}, headers: func(request int) map[string]string {
			return map[string]string{"Idempotency-Key": fmt.Sprintf("request-%d", request)}
		}},
		"an endpoint that queues": {document: func(act workflow.Node, version int) workflow.Document {
			return endpointDocument("Load", post(automaticEndpoint("/load", nil), "durable"), act, respondNode(fmt.Sprintf(`{"version":%d}`, version), 200))
		}},
		"a webhook answered at once": {document: func(act workflow.Node, version int) workflow.Document {
			document := webhookDocument("Load", map[string]any{"httpMethod": http.MethodPost, "path": "load"}, act)
			document.Nodes[1].Parameters = map[string]any{"version": float64(version)}
			return document
		}},
		"a webhook that names its deliveries": {document: func(act workflow.Node, version int) workflow.Document {
			document := webhookDocument("Load", map[string]any{"httpMethod": http.MethodPost, "path": "load", "deliveryIdHeader": "X-Webhook-Id"}, act)
			document.Nodes[1].Parameters = map[string]any{"version": float64(version)}
			return document
		}, headers: func(request int) map[string]string {
			return map[string]string{"X-Webhook-Id": fmt.Sprintf("delivery-%d", request)}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			onEachDatabase(t, func(t *testing.T, h harness) {
				h, acts := fastHarness(t, h, engine.FastOptions{}, engine.InlineOptions{Concurrency: 8})
				active := h.activate(t, test.document(acts.node("act"), 0))
				router, base := h.endpointServer(t)
				target := base + "/v1/load"
				if active.ActiveVersion.Document.Nodes[0].Type == nodes.WebhookNodeType {
					router, target = h.handler, h.url(t, active)
				}
				var requests, refused atomic.Int64
				stop := make(chan struct{})
				var callers sync.WaitGroup
				for range 6 {
					callers.Go(func() {
						for {
							select {
							case <-stop:
								return
							default:
							}
							number := int(requests.Add(1))
							request := httptest.NewRequest(http.MethodPost, target, strings.NewReader(`{"n":1}`))
							request.Header.Set("Content-Type", "application/json")
							if test.headers != nil {
								for header, value := range test.headers(number) {
									request.Header.Set(header, value)
								}
							}
							recorder := httptest.NewRecorder()
							router.ServeHTTP(recorder, request)
							if recorder.Code != http.StatusOK {
								refused.Add(1)
								t.Errorf("request %d was answered %d %s", number, recorder.Code, recorder.Body)
							}
						}
					})
				}
				for version := 1; version <= 12; version++ {
					h.publish(t, active.ID, test.document(acts.node("act"), version))
					time.Sleep(5 * time.Millisecond)
				}
				close(stop)
				callers.Wait()
				if refused.Load() > 0 {
					t.Fatalf("%d of %d requests were turned away", refused.Load(), requests.Load())
				}
				eventually(t, "every request has run", func() bool { return acts.calls.Load() >= requests.Load() })
				settled()
				if acts.calls.Load() != requests.Load() {
					t.Errorf("%d requests ran %d times", requests.Load(), acts.calls.Load())
				}
			})
		})
	}
}
