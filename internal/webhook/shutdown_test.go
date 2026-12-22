package webhook_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/shutdown"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// signallingRunner reports each queued execution on a channel, so a test knows
// the request has reached its wait without sleeping or reading the
// unsynchronised list recordingRunner keeps.
type signallingRunner struct {
	*engine.Service
	queued chan string
}

func (runner signallingRunner) QueueWebhook(ctx context.Context, binding repository.WebhookBinding, payload json.RawMessage) (execution.Record, error) {
	executionID, err := workflow.NewID("exec")
	if err != nil {
		return execution.Record{}, err
	}
	return runner.QueueWebhookClaimed(ctx, executionID, repository.QueuedClaim{}, binding, payload)
}

func (runner signallingRunner) QueueWebhookClaimed(ctx context.Context, executionID string, claim repository.QueuedClaim, binding repository.WebhookBinding, payload json.RawMessage) (execution.Record, error) {
	record, err := runner.Service.QueueWebhookClaimed(ctx, executionID, claim, binding, payload)
	if err == nil {
		runner.queued <- record.ID
	}
	return record, err
}

// watchedWriter records whether the handler wrote anything at all, which is
// the only way to see a write aimed at a client that has gone away.
type watchedWriter struct {
	http.ResponseWriter
	wrote *atomic.Bool
}

func (w watchedWriter) WriteHeader(status int) {
	w.wrote.Store(true)
	w.ResponseWriter.WriteHeader(status)
}

func (w watchedWriter) Write(body []byte) (int, error) {
	w.wrote.Store(true)
	return w.ResponseWriter.Write(body)
}

// stoppableServer is the inbound boundary behind a real listener and
// shutdown.Release, the arrangement api.Server builds, with the stop signal in
// the test's hands. A real connection is the point: only a socket tells a
// handler that its client went away.
type stoppableServer struct {
	url      string
	queued   chan string
	returned chan struct{}
	wrote    *atomic.Bool
	stop     func(window time.Duration)
	// requests carries each request's context as the server handed it over,
	// so a store fake inside the handler can wait until the stop or a hang-up
	// has actually reached the request before it goes on.
	requests chan context.Context
	// logged is what the handler logged at warning level and above. Read it
	// only after the handler has returned.
	logged *bytes.Buffer
}

// stoppableOptions swaps the stores the handler reads, so a test can act at an
// exact point inside the request. Each is built from the server before it
// starts serving, so a fake can reach the server's requests and its stop.
type stoppableOptions struct {
	bindings    func(server stoppableServer, real repository.WebhookRepository) repository.WebhookRepository
	credentials func(server stoppableServer, real repository.CredentialRepository) repository.CredentialRepository
}

func (h harness) stoppable(t *testing.T, limits webhook.Limits) stoppableServer {
	return h.stoppableWith(t, limits, stoppableOptions{})
}

func (h harness) stoppableWith(t *testing.T, limits webhook.Limits, options stoppableOptions) stoppableServer {
	t.Helper()
	triggers := webhook.NewRegistry()
	if err := nodes.RegisterTriggerKinds(triggers); err != nil {
		t.Fatalf("RegisterTriggerKinds() error = %v", err)
	}
	logged := &bytes.Buffer{}
	runner := signallingRunner{Service: h.runtime, queued: make(chan string, 4)}
	stopping, stop := context.WithCancelCause(context.Background())
	t.Cleanup(func() { stop(context.Canceled) })
	server := stoppableServer{
		queued:   runner.queued,
		returned: make(chan struct{}, 4),
		wrote:    &atomic.Bool{},
		stop:     func(window time.Duration) { stop(shutdown.Cause(time.Now(), window)) },
		requests: make(chan context.Context, 16),
		logged:   logged,
	}

	var bindings repository.WebhookRepository = h.workflows
	if options.bindings != nil {
		bindings = options.bindings(server, h.workflows)
	}
	var creds repository.CredentialRepository = h.credentials
	if options.credentials != nil {
		creds = options.credentials(server, h.credentials)
	}
	boundary := webhook.NewHandler(bindings, runner, creds, h.broker, limits).WithTriggers(triggers).
		WithLogger(slog.New(slog.NewTextHandler(logged, &slog.HandlerOptions{Level: slog.LevelWarn})))

	listener := httptest.NewServer(shutdown.Release(stopping, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() { server.returned <- struct{}{} }()
		server.requests <- r.Context()
		boundary.ServeHTTP(watchedWriter{ResponseWriter: w, wrote: server.wrote}, r)
	})))
	t.Cleanup(listener.Close)
	server.url = listener.URL
	return server
}

type answer struct {
	response *http.Response
	body     string
	err      error
}

// post sends one delivery in the background and returns where its answer
// lands, once the execution it queued exists.
func (server stoppableServer) post(t *testing.T, ctx context.Context, path string) (string, <-chan answer) {
	return server.postWith(t, ctx, path, nil)
}

// postWith is post with extra request headers.
func (server stoppableServer) postWith(t *testing.T, ctx context.Context, path string, header http.Header) (string, <-chan answer) {
	t.Helper()
	answers := make(chan answer, 1)
	go func() { answers <- server.send(ctx, path, header, `{"id":7}`) }()
	select {
	case id := <-server.queued:
		return id, answers
	case got := <-answers:
		t.Fatalf("the delivery was answered before it queued anything: %+v", got)
	case <-time.After(10 * time.Second):
		t.Fatal("the delivery never queued an execution")
	}
	return "", nil
}

// send delivers one request and returns its answer, or the error the client
// saw.
func (server stoppableServer) send(ctx context.Context, path string, header http.Header, payload string) answer {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, server.url+path, strings.NewReader(payload))
	if err != nil {
		return answer{err: err}
	}
	request.Header.Set("Content-Type", "application/json")
	for name, values := range header {
		request.Header[name] = values
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return answer{err: err}
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	return answer{response: response, body: string(body), err: err}
}

// stillWaiting fails if the handler has returned. It can only prove the
// handler was still waiting at the moment it looked, which is what it claims.
func (server stoppableServer) stillWaiting(t *testing.T, during string) {
	t.Helper()
	select {
	case <-server.returned:
		t.Fatalf("the handler returned %s, wrote anything = %v", during, server.wrote.Load())
	case <-time.After(150 * time.Millisecond):
	}
}

func (server stoppableServer) awaitReturn(t *testing.T, within time.Duration) {
	t.Helper()
	select {
	case <-server.returned:
	case <-time.After(within):
		t.Fatalf("the handler was still waiting after %s", within)
	}
}

func awaitAnswer(t *testing.T, answers <-chan answer) answer {
	t.Helper()
	select {
	case got := <-answers:
		if got.err != nil {
			t.Fatalf("the delivery failed: %v", got.err)
		}
		return got
	case <-time.After(10 * time.Second):
		t.Fatal("the delivery was never answered")
	}
	return answer{}
}

// The bug: a server stop released the held request, awaitResponse returned
// without writing, and net/http sent an empty 200 for a run that went on to
// finish. The caller now keeps waiting and gets what the run answers.
func TestAHeldWebhookAnswersWithTheRunsResultWhenTheServerStopsWhileItWaits(t *testing.T) {
	for name, tc := range map[string]struct {
		parameters map[string]any
		nodes      []workflow.Node
		wantStatus int
		wantBody   string
	}{
		// Answered from the durable record when the run is terminal.
		"last node": {
			parameters: map[string]any{"path": "held-last", "httpMethod": http.MethodPost, "responseMode": "lastNode"},
			nodes: []workflow.Node{{
				ID: "set", Name: "Set", Type: "kilasflow.set", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"assignments": map[string]any{"status": "ready"}},
			}},
			wantStatus: http.StatusOK,
			wantBody:   `"status":"ready"`,
		},
		// Answered from the Respond node's live event, mid-run.
		"respond node": {
			parameters: map[string]any{"path": "held-respond", "httpMethod": http.MethodPost, "responseMode": "responseNode"},
			nodes: []workflow.Node{{
				ID: "respond", Name: "Respond to Webhook", Type: nodes.RespondNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"respondWith": "json", "responseCode": float64(201), "responseBody": `{"ok":true}`},
			}},
			wantStatus: http.StatusCreated,
			wantBody:   `{"ok":true}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			active := h.activate(t, webhookDocument("Held "+name, tc.parameters, tc.nodes...))
			server := h.stoppable(t, webhook.Limits{MaxBodyBytes: 512, ResponseTimeout: 30 * time.Second})

			_, answers := server.post(t, context.Background(), h.url(t, active))
			server.stillWaiting(t, "before the run was drained")

			stopped := time.Now()
			server.stop(30 * time.Second)
			server.stillWaiting(t, "at the shutdown signal, before its run had answered")

			// The run finishes inside the window, as it does once the engine
			// lets in-flight runs drain.
			h.drain(t)
			got := awaitAnswer(t, answers)
			if got.response.StatusCode != tc.wantStatus {
				t.Fatalf("status = %d, want %d from the run (body: %q)", got.response.StatusCode, tc.wantStatus, got.body)
			}
			if !strings.Contains(got.body, tc.wantBody) {
				t.Errorf("body = %q, want the run's own answer containing %s", got.body, tc.wantBody)
			}
			// Answered as soon as the run did, not at the end of the window.
			if elapsed := time.Since(stopped); elapsed > 10*time.Second {
				t.Errorf("answered %s after the signal, want it as soon as the run finished", elapsed)
			}
		})
	}
}

func TestAHeldWebhookWritesNothingWhenItsClientLeaves(t *testing.T) {
	for name, stopFirst := range map[string]bool{
		// Today's behaviour, kept: no stop, the client hangs up.
		"before any shutdown": false,
		// The hold must still see the connection: a client that leaves during
		// a shutdown ends the wait at once, without an answer.
		"while held by a shutdown": true,
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			active := h.activate(t, webhookDocument("Left "+name, map[string]any{
				"path": "left", "httpMethod": http.MethodPost, "responseMode": "lastNode",
			}))
			server := h.stoppable(t, webhook.Limits{MaxBodyBytes: 512, ResponseTimeout: time.Minute})

			client, leave := context.WithCancel(context.Background())
			defer leave()
			_, answers := server.post(t, client, h.url(t, active))
			if stopFirst {
				server.stop(time.Minute)
				server.stillWaiting(t, "at the shutdown signal")
			}

			leave()
			// Well inside both the response timeout and the window, so the
			// only thing that can have ended the wait is the client leaving.
			server.awaitReturn(t, 10*time.Second)
			if server.wrote.Load() {
				t.Error("the handler wrote a response to a client that had left")
			}
			if got := <-answers; got.err == nil {
				t.Errorf("the client that left received an answer: %d %q", got.response.StatusCode, got.body)
			}

			// The run finishing afterwards changes nothing: there is nobody to
			// tell, and nothing is written twice.
			h.drain(t)
			if server.wrote.Load() {
				t.Error("the handler wrote after the client had left")
			}
		})
	}
}

func TestAHeldWebhookAnswers503NotAnEmpty200WhenTheWindowClosesFirst(t *testing.T) {
	h := newHarness(t)
	active := h.activate(t, webhookDocument("Never answers", map[string]any{
		"path": "window", "httpMethod": http.MethodPost, "responseMode": "lastNode",
	}))
	server := h.stoppable(t, webhook.Limits{MaxBodyBytes: 512, ResponseTimeout: time.Minute})

	executionID, answers := server.post(t, context.Background(), h.url(t, active))
	window := 600 * time.Millisecond
	stopped := time.Now()
	server.stop(window)

	// Nothing drains the queue: the run never answers.
	got := awaitAnswer(t, answers)
	elapsed := time.Since(stopped)
	if got.response.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 when the window closed first (body: %q)", got.response.StatusCode, got.body)
	}
	if contentType := got.response.Header.Get("Content-Type"); contentType != "application/problem+json" {
		t.Errorf("Content-Type = %q, want a problem body", contentType)
	}
	var body struct {
		Status int    `json:"status"`
		Detail string `json:"detail"`
	}
	if err := json.Unmarshal([]byte(got.body), &body); err != nil {
		t.Fatalf("decode problem body %q: %v", got.body, err)
	}
	if body.Status != http.StatusServiceUnavailable || !strings.Contains(body.Detail, "shutting down") {
		t.Errorf("problem = %+v, want a 503 that says the server is shutting down", body)
	}
	// A retry hint invites a second run of a delivery whose first may still
	// finish.
	if retry := got.response.Header.Get("Retry-After"); retry != "" {
		t.Errorf("Retry-After = %q, want none", retry)
	}
	// It waited for the window, less its margin, and not for the response
	// timeout.
	if holdFor := window - shutdown.Margin(window); elapsed < holdFor {
		t.Errorf("answered %s after the signal, before the %s the window allowed", elapsed, holdFor)
	}
	if elapsed > 10*time.Second {
		t.Errorf("answered %s after the signal, want it bounded by the window", elapsed)
	}

	// The delivery was accepted and stays accepted: answering the caller did
	// not touch the run.
	record, err := h.runtime.Get(context.Background(), h.tenant, executionID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if record.Status != execution.StatusQueued {
		t.Errorf("execution status = %s, want it still queued", record.Status)
	}
}

func TestAHeldWebhookStillAnswers504AtItsResponseTimeout(t *testing.T) {
	h := newHarness(t)
	active := h.activate(t, webhookDocument("Timeout first", map[string]any{
		"path": "timeout-first", "httpMethod": http.MethodPost, "responseMode": "lastNode",
	}))
	// The response timeout is the shorter bound, so it decides.
	server := h.stoppable(t, webhook.Limits{MaxBodyBytes: 512, ResponseTimeout: 700 * time.Millisecond})

	_, answers := server.post(t, context.Background(), h.url(t, active))
	server.stop(time.Minute)

	got := awaitAnswer(t, answers)
	if got.response.StatusCode != http.StatusGatewayTimeout {
		t.Fatalf("status = %d, want the response timeout's 504 (body: %q)", got.response.StatusCode, got.body)
	}
}

// The worker that runs the delivery is stopped by the same signal: on a
// SIGTERM the engine interrupts its in-flight run and settles it as cancelled.
// That terminal record is the server stopping, not the workflow failing, so
// the held caller gets the shutdown's 503 — never the generic 500 a failed run
// answers, which a sender reads as "the workflow broke" and retries.
func TestAHeldWebhookWhoseRunTheShutdownCancelsIsAnswered503NotAWorkflowError(t *testing.T) {
	entered := make(chan struct{}, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}
		<-r.Context().Done()
	}))
	t.Cleanup(upstream.Close)

	h := newHarness(t)
	active := h.activate(t, webhookDocument("Cancelled by shutdown", map[string]any{
		"path": "cancelled", "httpMethod": http.MethodPost, "responseMode": "lastNode",
	}, workflow.Node{
		ID: "call", Name: "Slow call", Type: "kilasflow.httpRequest", TypeVersion: workflow.V(1),
		Parameters: map[string]any{"method": "GET", "url": upstream.URL + "/slow"},
	}))
	server := h.stoppable(t, webhook.Limits{MaxBodyBytes: 512, ResponseTimeout: 30 * time.Second})

	executionID, answers := server.post(t, context.Background(), h.url(t, active))

	// The worker, mid-run in the slow node when the signal arrives.
	workerCtx, stopWorker := context.WithCancel(context.Background())
	defer stopWorker()
	worked := make(chan error, 1)
	go func() {
		_, err := h.runtime.RunOnce(workerCtx)
		worked <- err
	}()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the run never reached its slow node")
	}

	server.stop(30 * time.Second)
	server.stillWaiting(t, "at the shutdown signal, before its run had settled")
	stopWorker()
	select {
	case err := <-worked:
		if err != nil {
			t.Fatalf("RunOnce() error = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the interrupted run never settled")
	}

	got := awaitAnswer(t, answers)
	record, err := h.runtime.Get(context.Background(), h.tenant, executionID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if record.Status != execution.StatusCancelled {
		t.Fatalf("execution status = %s, want the run the shutdown interrupted settled as cancelled", record.Status)
	}
	if got.response.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d %q, want the shutdown's 503 for a run the shutdown cancelled", got.response.StatusCode, got.body)
	}
	if contentType := got.response.Header.Get("Content-Type"); contentType != "application/problem+json" {
		t.Errorf("Content-Type = %q, want a problem body", contentType)
	}
	if !strings.Contains(got.body, "shutting down") {
		t.Errorf("body = %q, want it to say the server is shutting down", got.body)
	}
	if retry := got.response.Header.Get("Retry-After"); retry != "" {
		t.Errorf("Retry-After = %q, want none", retry)
	}
}
