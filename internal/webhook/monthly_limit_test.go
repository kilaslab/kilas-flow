package webhook_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// runsPerMonth limits one tenant, which a test can change while it runs.
type runsPerMonth struct{ atomic.Int64 }

func (limit *runsPerMonth) of(tenantID string) func(*engine.ServiceDeps) {
	return func(deps *engine.ServiceDeps) {
		deps.RunsPerMonth = func(_ context.Context, asked string) int {
			if asked != tenantID {
				return 0
			}
			return int(limit.Load())
		}
	}
}

// outOfRuns fails unless a request was refused because the month's runs are used.
func outOfRuns(t *testing.T, label string, answer *httptest.ResponseRecorder) {
	t.Helper()
	var problem struct{ Code, Detail string }
	if err := json.Unmarshal(answer.Body.Bytes(), &problem); err != nil || answer.Code != http.StatusTooManyRequests || problem.Code != "monthly_execution_limit_reached" {
		t.Errorf("%s = %d %s, want 429 monthly_execution_limit_reached", label, answer.Code, answer.Body)
	}
	if retry := answer.Header().Get("Retry-After"); retry != "" {
		t.Errorf("%s asks to be repeated after %q", label, retry)
	}
}

const testTenant = "default"

func TestAWebhookIsRefusedOnceTheMonthsRunsAreUsed(t *testing.T) {
	var limit runsPerMonth
	limit.Store(2)
	h := newHarnessWith(t, limit.of(testTenant))
	if h.tenant.ID != testTenant {
		t.Fatalf("the harness has tenant %q", h.tenant.ID)
	}
	other := h
	other.tenant = repository.TenantScope{ID: "tenant-b"}
	parameters := map[string]any{"path": "orders", "httpMethod": http.MethodPost, "deliveryIdHeader": "X-Delivery-Id"}
	active := h.activate(t, webhookDocument("Orders", parameters))
	mine, theirs := h.url(t, active), other.url(t, other.activate(t, webhookDocument("Orders", parameters)))

	for _, id := range []string{"d1", "d2"} {
		if answer := deliver(h, mine, id); answer.Code != http.StatusOK {
			t.Fatalf("delivery %s = %d %s", id, answer.Code, answer.Body)
		}
	}
	outOfRuns(t, "a delivery past the limit", deliver(h, mine, "d3"))
	// They still count once they have ended.
	h.drain(t)
	outOfRuns(t, "a delivery after the runs ended", deliver(h, mine, "d3"))
	if h.queuedCount() != 2 {
		t.Errorf("%d runs were queued, want 2", h.queuedCount())
	}
	if answer := deliver(other, theirs, "d1"); answer.Code != http.StatusOK {
		t.Errorf("another tenant's delivery = %d %s", answer.Code, answer.Body)
	}
	// Refused before anything was claimed, so the same delivery is a first one.
	limit.Store(3)
	if answer := deliver(h, mine, "d3"); answer.Code != http.StatusOK || strings.Contains(answer.Body.String(), "duplicate") {
		t.Errorf("the delivery after the limit was raised = %d %s", answer.Code, answer.Body)
	}
	outOfRuns(t, "a delivery past the raised limit", deliver(h, mine, "d4"))

	// What a person runs by hand is not one of them.
	if _, err := repository.NewExecutionStore(h.db.DB).QueueManualLatest(context.Background(), h.tenant, active.ID, h.registry, "", nil); err != nil {
		t.Errorf("a manual run: %v", err)
	}
}

func TestEveryWayToAnswerARequestKeepsToTheMonth(t *testing.T) {
	var limit runsPerMonth
	limit.Store(1)
	for name, endpoint := range map[string]map[string]any{
		"fast": fastEndpoint("/way", nil), "automatic": automaticEndpoint("/way", nil),
		"durable": withExecution(fastEndpoint("/way", nil), "durable"),
	} {
		t.Run(name, func(t *testing.T) {
			h, driven := fastHarness(t, newHarnessWith(t, limit.of(testTenant)), engine.FastOptions{}, engine.InlineOptions{Concurrency: 2})
			h.activate(t, endpointDocument("Way", endpoint, driven.node("work"), respondNode(`{{ "done" }}`, 200)))
			router, base := h.endpointServer(t)
			if answer := call(router, base+"/v1/way"); answer.Code != http.StatusOK {
				t.Fatalf("the month's first run = %d %s", answer.Code, answer.Body)
			}
			outOfRuns(t, "the second", call(router, base+"/v1/way"))
			if calls := driven.calls.Load(); calls != 1 {
				t.Errorf("the workflow ran %d times", calls)
			}
		})
	}
	t.Run("webhook in this process", func(t *testing.T) {
		h, driven := fastHarness(t, newHarnessWith(t, limit.of(testTenant)), engine.FastOptions{}, engine.InlineOptions{Concurrency: 2})
		active := h.activate(t, webhookDocument("Hook", map[string]any{"httpMethod": "POST", "path": "hook"}, driven.node("act")))
		if answer := h.deliver(t, active); answer.Code != http.StatusOK {
			t.Fatalf("the month's first run = %d %s", answer.Code, answer.Body)
		}
		outOfRuns(t, "the second", h.deliver(t, active))
	})
}

// A repeat starts nothing, so it gets its answer however few runs are left.
func TestARepeatedRequestIsAnsweredWithoutRunsLeft(t *testing.T) {
	var limit runsPerMonth
	limit.Store(1)
	s := newKeyedServer(t, newHarnessWith(t, limit.of(testTenant)))
	s.orders(t, nil)
	first := s.post("/v1/orders", "k-1", `{}`)
	if first.Code != http.StatusCreated {
		t.Fatalf("the first request = %d %s", first.Code, first.Body)
	}
	repeats(t, "a repeat", first, s.post("/v1/orders", "k-1", `{}`))
	outOfRuns(t, "another request", s.post("/v1/orders", "k-2", `{}`))
	if rows := countRows(t, s.harness, "endpoint_answers"); rows != 1 {
		t.Errorf("%d keys are claimed, want the first request's", rows)
	}
	limit.Store(2)
	if later := s.post("/v1/orders", "k-2", `{}`); later.Code != http.StatusCreated {
		t.Errorf("the refused request later = %d %s", later.Code, later.Body)
	}
}

func TestAnUploadIsRefusedAndNotKeptWithoutRunsLeft(t *testing.T) {
	var limit runsPerMonth
	limit.Store(1)
	files, err := binary.NewFileStore(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	watched := &watchedFiles{FileStore: files}
	site := newChatSite(t, func(deps *engine.ServiceDeps) {
		deps.Binaries = files
		limit.of(testTenant)(deps)
	}, webhook.Limits{}, func(handler *webhook.Handler) { handler.WithBinaries(watched) })
	server := fileSite{chatSite: site, files: files, executions: repository.NewExecutionStore(site.db.DB)}.endpoints(t)
	server.takes(t, "/files", nil)
	if answer := server.call(formRequest(server.base+"/files", invoice)); answer.Code != http.StatusOK {
		t.Fatalf("the month's first run = %d %s", answer.Code, answer.Body)
	}
	written := watched.writes.Load()
	outOfRuns(t, "the second", server.call(formRequest(server.base+"/files", invoice)))
	if watched.writes.Load() != written {
		t.Error("the refused request's file was written")
	}
}

func TestAnMCPCallIsRefusedWithoutRunsLeft(t *testing.T) {
	var limit runsPerMonth
	limit.Store(1)
	h := newHarnessWith(t, limit.of(testTenant))
	active := h.activate(t, mcpDocument(map[string]any{"path": "tools", "authentication": "none"}))
	if _, err := h.runtime.QueueScheduled(context.Background(), h.tenant.ID, active.ID, active.ActiveVersion.ID, "server", json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	h.drain(t)
	url := h.url(t, active)
	if answer, _ := h.rpc(t, h.handler, url, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`, nil); answer.Code != http.StatusOK {
		t.Errorf("initialize = %d %s, want it answered: it starts no run", answer.Code, answer.Body)
	}
	answer, _ := h.rpc(t, h.handler, url, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`, nil)
	outOfRuns(t, "tools/list", answer)
}

// Whoever fills in the form reads that it did not go through, in their language
// and with no word about somebody's plan. A program reads the code.
func TestAFormSaysThatItTakesNoAnswers(t *testing.T) {
	var limit runsPerMonth
	limit.Store(1)
	h := newHarnessWith(t, limit.of(testTenant))
	url := h.url(t, h.activate(t, formDocument(map[string]any{
		"path": "signup", "formTitle": "Sign up", "responseMode": "immediate",
		"formFields": map[string]any{"values": []any{map[string]any{"fieldLabel": "Name", "fieldType": "text"}}},
	})))
	submit := func(headers map[string]string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, url, strings.NewReader("Name=Ada"))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for name, value := range headers {
			request.Header.Set(name, value)
		}
		return serve(h.handler, request)
	}
	browser := map[string]string{"Accept": "text/html,application/xhtml+xml", "Accept-Language": "id-ID"}
	if answer := submit(browser); answer.Code != http.StatusOK {
		t.Fatalf("the month's first run = %d %s", answer.Code, answer.Body)
	}
	answer := submit(browser)
	if page := answer.Body.String(); answer.Code != http.StatusTooManyRequests || !strings.HasPrefix(answer.Header().Get("Content-Type"), "text/html") ||
		!strings.Contains(page, "Isian Anda belum terkirim") || strings.Contains(page, "run") {
		t.Errorf("a browser gets %d %s", answer.Code, page)
	}
	outOfRuns(t, "a program's submission", submit(nil))
	if h.queuedCount() != 1 {
		t.Errorf("%d runs were queued, want 1", h.queuedCount())
	}
}

// A schedule passes over its time; nothing is queued for later.
func TestAScheduledRunIsRefusedWithoutRunsLeft(t *testing.T) {
	var limit runsPerMonth
	limit.Store(1)
	h := newHarnessWith(t, limit.of(testTenant))
	active := h.activate(t, webhookDocument("Orders", map[string]any{"path": "orders", "httpMethod": http.MethodPost}))
	due := func() error {
		_, err := h.runtime.QueueScheduled(context.Background(), h.tenant.ID, active.ID, active.ActiveVersion.ID, "trigger", json.RawMessage(`{}`))
		return err
	}
	if err := due(); err != nil {
		t.Fatal(err)
	}
	if err := due(); err == nil || !strings.Contains(err.Error(), "has used its 1 runs for this month") {
		t.Errorf("the second scheduled run: %v", err)
	}
}

// A run that was under way when the month's runs were used up goes on, also after
// a pause, and what it starts itself is part of it.
func TestARunUnderWayFinishesWithoutRunsLeft(t *testing.T) {
	var limit runsPerMonth
	limit.Store(1)
	h := newHarnessWith(t, limit.of(testTenant))
	active := h.activate(t, webhookDocument("Orders", map[string]any{"path": "orders", "httpMethod": http.MethodPost},
		workflow.Node{ID: "wait", Name: "Wait", Type: "kilasflow.wait", TypeVersion: workflow.V(1), Parameters: map[string]any{"resume": "webhook"}}))
	if answer := deliver(h, h.url(t, active), ""); answer.Code != http.StatusOK {
		t.Fatalf("delivery = %d %s", answer.Code, answer.Body)
	}
	h.drain(t)
	outOfRuns(t, "a delivery while the run waits", deliver(h, h.url(t, active), ""))
	wait, err := h.runtime.ActiveWait(context.Background(), h.tenant, h.lastExecution(t))
	if err != nil {
		t.Fatalf("ActiveWait() error = %v", err)
	}
	if _, _, err := h.runtime.ResumeItems(context.Background(), h.tenant.ID, wait.ResumeToken, workflow.NodeOutput{{{JSON: map[string]any{"ok": true}}}}, false); err != nil {
		t.Fatalf("ResumeItems() error = %v", err)
	}
	h.drain(t)
	record, err := h.runtime.Get(context.Background(), h.tenant, h.lastExecution(t))
	if err != nil || record.Status != "succeeded" {
		t.Errorf("the run = %s, %v; want it to finish", record.Status, err)
	}
}
