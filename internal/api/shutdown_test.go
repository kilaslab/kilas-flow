package api_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// queueSignal reports each execution a webhook queued, so a test knows the
// request has reached its wait without sleeping.
type queueSignal struct {
	*engine.Service
	queued chan string
}

func (runner queueSignal) QueueWebhook(ctx context.Context, binding repository.WebhookBinding, payload json.RawMessage) (execution.Record, error) {
	record, err := runner.Service.QueueWebhook(ctx, binding, payload)
	if err == nil {
		runner.queued <- record.ID
	}
	return record, err
}

// servingStack is a whole server on a real listener, the way main runs it: the
// webhook boundary and the event stream share one http.Server and one shutdown.
// Its engine has no workers, so a run moves only when the test drains it.
type servingStack struct {
	base    string
	webhook string
	runtime *engine.Service
	broker  *events.Broker
	queued  chan string
	signal  context.CancelFunc
	served  chan error
}

func serveStack(t *testing.T, window time.Duration) servingStack {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := database.Open(context.Background(), config.Database{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "shutdown.db"),
	}, logger)
	if err != nil {
		t.Fatalf("database.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, logger); err != nil {
		t.Fatalf("database.Migrate() error = %v", err)
	}

	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, safehttp.DefaultPolicy(), sqlnode.Guard{}, ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	key := make([]byte, credentials.KeySize)
	for index := range key {
		key[index] = byte(index + 7)
	}
	cipher, err := credentials.NewCipher(key)
	if err != nil {
		t.Fatalf("NewCipher() error = %v", err)
	}

	workflows := repository.NewWorkflowStore(db.DB).WithWebhooks(webhook.Extract(registry, nodes.WebhookPath))
	executions := repository.NewExecutionStore(db.DB)
	credentialStore := repository.NewCredentialStore(db.DB, cipher)
	broker := events.NewBroker(events.BrokerOptions{})
	runtime, err := engine.NewService(engine.ServiceDeps{
		Executions: executions, Catalog: registry, Runner: engine.NewRunner(executors),
		Credentials: credentialStore, WorkerID: "shutdown-test", DefaultTimeout: 5 * time.Second,
		Events: broker,
	})
	if err != nil {
		t.Fatalf("engine.NewService() error = %v", err)
	}
	triggers := webhook.NewRegistry()
	if err := nodes.RegisterTriggerKinds(triggers); err != nil {
		t.Fatalf("RegisterTriggerKinds() error = %v", err)
	}
	runner := queueSignal{Service: runtime, queued: make(chan string, 4)}
	boundary := webhook.NewHandler(workflows, runner, credentialStore, broker,
		webhook.Limits{MaxBodyBytes: 1 << 16, ResponseTimeout: time.Minute}).WithTriggers(triggers)

	// lastNode holds the caller until the run is terminal, which is the mode
	// the shutdown used to answer with an empty 200.
	tenant := repository.TenantScope{ID: repository.DefaultTenantID}
	stored, err := workflows.SaveDraft(context.Background(), tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		Name:          "Held through shutdown",
		Nodes: []workflow.Node{{
			ID: "trigger", Name: "Webhook", Type: nodes.WebhookNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{"path": "held", "httpMethod": http.MethodPost, "responseMode": "lastNode"},
		}, {
			ID: "set", Name: "Set", Type: "kilasflow.set", TypeVersion: workflow.V(1),
			Parameters: map[string]any{"assignments": map[string]any{"status": "ready"}},
		}},
		Connections: []workflow.Connection{{
			ID: "c1", Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: "trigger", Port: "main"},
			Target: workflow.Endpoint{NodeID: "set", Port: "main"},
		}},
		Settings: map[string]any{},
	})
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	if _, err := workflows.Activate(context.Background(), tenant, stored.ID, registry); err != nil {
		t.Fatalf("Activate() error = %v", err)
	}
	routes, err := workflows.WebhookRoutes(context.Background(), tenant, stored.ID)
	if err != nil || len(routes) == 0 {
		t.Fatalf("WebhookRoutes() = %v, %v; want the activated route", routes, err)
	}

	cfg := config.Default()
	cfg.Auth.Enabled = config.AuthOff
	cfg.Server.ShutdownTimeout = window
	server := api.NewServer(api.Deps{
		Config: cfg, Logger: logger, Version: "0.0.0-test",
		DB: db, NodeRegistry: registry, Workflows: workflows, Executions: executions,
		Credentials: credentialStore, ExecutionController: runtime, Events: broker,
		Webhook: boundary,
	})

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen() error = %v", err)
	}
	ctx, signal := context.WithCancel(context.Background())
	served := make(chan error, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		served <- server.Serve(ctx, listener)
	}()
	// The server is stopped before the database it reads is closed, whether or
	// not the test got as far as stopping it.
	t.Cleanup(func() {
		signal()
		select {
		case <-finished:
		case <-time.After(2 * window):
			t.Error("the server did not stop after the test")
		}
	})

	base := "http://" + listener.Addr().String()
	return servingStack{
		base: base, webhook: base + "/webhook/" + routes[0].Route,
		runtime: runtime, broker: broker, queued: runner.queued,
		signal: signal, served: served,
	}
}

type delivered struct {
	status      int
	contentType string
	retryAfter  string
	body        string
	err         error
}

// deliver posts to the held webhook in the background and returns, once its
// execution is queued, the id and where the answer will land.
func (stack servingStack) deliver(t *testing.T) (string, <-chan delivered) {
	t.Helper()
	answers := make(chan delivered, 1)
	go func() {
		response, err := http.Post(stack.webhook, "application/json", strings.NewReader(`{"id":1}`))
		if err != nil {
			answers <- delivered{err: err}
			return
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		answers <- delivered{
			status: response.StatusCode, contentType: response.Header.Get("Content-Type"),
			retryAfter: response.Header.Get("Retry-After"), body: string(body), err: err,
		}
	}()
	select {
	case id := <-stack.queued:
		return id, answers
	case got := <-answers:
		t.Fatalf("the webhook answered before it queued anything: %+v", got)
	case <-time.After(10 * time.Second):
		t.Fatal("the webhook never queued an execution")
	}
	return "", nil
}

func receive[T any](t *testing.T, from <-chan T, what string) T {
	t.Helper()
	select {
	case got := <-from:
		return got
	case <-time.After(10 * time.Second):
		t.Fatalf("%s never happened", what)
	}
	var zero T
	return zero
}

func pending[T any](t *testing.T, from <-chan T, what string) {
	t.Helper()
	select {
	case got := <-from:
		t.Fatalf("%s already happened: %+v", what, got)
	default:
	}
}

// The full shutdown path: a webhook held for its run and an event stream are
// both open at the signal. The stream is released at once, as it always was;
// the webhook keeps waiting, gets the run's real answer when the run finishes
// inside the window, and the shutdown then completes cleanly.
func TestShutdownReleasesStreamsAndAnswersAHeldWebhookFromItsRun(t *testing.T) {
	stack := serveStack(t, 10*time.Second)
	executionID, answers := stack.deliver(t)

	// A frame in the feed, so the stream writes and flushes and the test knows
	// it is open and in its live loop before the signal.
	stack.broker.Publish(events.Event{Type: events.NodeStarted, TenantID: repository.DefaultTenantID, ExecutionID: executionID, NodeID: "trigger"})
	request, err := http.NewRequest(http.MethodGet, stack.base+"/api/v1/executions/"+executionID+"/events", nil)
	if err != nil {
		t.Fatalf("NewRequest() error = %v", err)
	}
	request.Header.Set("Accept", "text/event-stream")
	stream, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("opening the event stream: %v", err)
	}
	defer stream.Body.Close()
	if stream.StatusCode != http.StatusOK {
		t.Fatalf("event stream status = %d, want 200", stream.StatusCode)
	}
	reader := bufio.NewReader(stream.Body)
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("the stream ended before its first frame: %v", err)
		}
		if strings.HasPrefix(line, "data:") {
			break
		}
	}
	streamEnded := make(chan error, 1)
	go func() {
		_, err := io.Copy(io.Discard, reader)
		streamEnded <- err
	}()

	stack.signal()

	// Released at the signal: the stream's run has not finished, so nothing
	// but the shutdown can have ended it.
	if err := receive(t, streamEnded, "the event stream being released at the signal"); err != nil {
		t.Errorf("the stream ended with %v, want a clean end", err)
	}
	// The held webhook is what the shutdown is still waiting on.
	pending(t, answers, "the held webhook's answer")
	pending(t, stack.served, "Serve returning")

	if worked, err := stack.runtime.RunOnce(context.Background()); err != nil || !worked {
		t.Fatalf("RunOnce() = %v, %v; want the queued run to finish", worked, err)
	}

	got := receive(t, answers, "the held webhook's answer")
	if got.err != nil {
		t.Fatalf("the held webhook failed: %v", got.err)
	}
	if got.status != http.StatusOK || !strings.Contains(got.body, `"status":"ready"`) {
		t.Fatalf("held webhook = %d %q, want 200 with the run's last node output", got.status, got.body)
	}
	if err := receive(t, stack.served, "Serve returning"); err != nil {
		t.Errorf("Serve() = %v, want a clean shutdown once the held request was answered", err)
	}
}

// A run that never answers inside the window gets the caller an honest 503 just
// before it closes, and the shutdown still finishes inside its window.
func TestShutdownAnswersAHeldWebhook503WhenItsRunOutlastsTheWindow(t *testing.T) {
	// Long enough that the margin is the full second, twice the longest
	// interval at which http.Server.Shutdown checks its connections.
	window := 4 * time.Second
	stack := serveStack(t, window)
	executionID, answers := stack.deliver(t)

	signalled := time.Now()
	stack.signal()

	got := receive(t, answers, "the held webhook's answer")
	elapsed := time.Since(signalled)
	if got.err != nil {
		t.Fatalf("the held webhook failed: %v", got.err)
	}
	if got.status != http.StatusServiceUnavailable || got.contentType != "application/problem+json" {
		t.Fatalf("held webhook = %d %s %q, want a 503 problem, never an empty 200", got.status, got.contentType, got.body)
	}
	if got.retryAfter != "" {
		t.Errorf("Retry-After = %q, want none: the run it would retry may still finish", got.retryAfter)
	}
	if elapsed >= window {
		t.Errorf("answered %s after the signal, want inside the %s window", elapsed, window)
	}
	if err := receive(t, stack.served, "Serve returning"); err != nil {
		t.Errorf("Serve() = %v, want the shutdown to finish inside its window", err)
	}

	record, err := stack.runtime.Get(context.Background(), repository.TenantScope{ID: repository.DefaultTenantID}, executionID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if record.Status != execution.StatusQueued {
		t.Errorf("execution status = %s, want the accepted delivery still queued", record.Status)
	}
}

// Run keeps its listen error: a port in use is still reported as a failure to
// listen, before anything is served.
func TestRunReportsAnAddressItCannotListenOn(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen() error = %v", err)
	}
	defer occupied.Close()
	port := occupied.Addr().(*net.TCPAddr).Port

	cfg := config.Default()
	cfg.Server.Host = "127.0.0.1"
	cfg.Server.Port = port
	server := api.NewServer(api.Deps{Config: cfg, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Version: "0.0.0-test"})
	err = server.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "listen on") {
		t.Fatalf("Run() = %v, want a listen error", err)
	}
	var opError *net.OpError
	if !errors.As(err, &opError) {
		t.Errorf("Run() = %v, want the listener's own error wrapped", err)
	}
}
