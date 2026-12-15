package webhook_test

// A streaming API endpoint served by one process while a worker in another
// runs the workflow: the deployment where the API and the workers scale
// apart. The deltas cross over PostgreSQL LISTEN/NOTIFY, so these tests need
// a real server and skip without KILASFLOW_TEST_POSTGRES_DSN. Like the other
// PostgreSQL-gated tests, a combined run must use `go test -p 1`.

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// splitPostgres opens the PostgreSQL test database for one tenant and removes
// every row that tenant left behind when the test ends.
func splitPostgres(t *testing.T, tenant repository.TenantScope) (*database.DB, string) {
	t.Helper()
	dsn := os.Getenv("KILASFLOW_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set KILASFLOW_TEST_POSTGRES_DSN to run the split API and worker streaming tests")
	}
	db := openPostgres(t, dsn)
	if err := database.Migrate(db, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	clean := func() {
		var tables []string
		db.Raw(`SELECT table_name FROM information_schema.columns
			WHERE column_name = 'tenant_id' AND table_schema = current_schema()`).Scan(&tables)
		// Foreign keys decide the order; a few passes settle it without
		// hard-coding the schema.
		for pass := 0; pass < 4; pass++ {
			for _, table := range tables {
				db.Exec(fmt.Sprintf(`DELETE FROM %q WHERE tenant_id = ?`, table), tenant.ID)
			}
		}
	}
	clean()
	t.Cleanup(clean)
	return db, dsn
}

func openPostgres(t *testing.T, dsn string) *database.DB {
	t.Helper()
	db, err := database.Open(context.Background(), config.Database{Driver: "postgres", DSN: dsn}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// splitWorker is a worker process: its own engine, its own broker, and the
// relay that is the only way its events leave it.
func splitWorker(t *testing.T, h harness, db *database.DB, id string, lease time.Duration) *engine.Service {
	t.Helper()
	worker, err := engine.NewService(engine.ServiceDeps{
		Executions: repository.NewExecutionStore(db.DB), Catalog: h.registry, Runner: engine.NewRunner(h.executors),
		Credentials: h.credentials, WorkerID: id, DefaultTimeout: 30 * time.Second,
		LeaseDuration: lease, PollInterval: 50 * time.Millisecond,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Events: events.NewBroker(events.BrokerOptions{}),
		RelaySend: func(channel, payload string) error {
			return db.Exec("SELECT pg_notify(?, ?)", channel, payload).Error
		},
	})
	if err != nil {
		t.Fatalf("NewService(%s) error = %v", id, err)
	}
	return worker
}

// splitAPI makes the harness's engine an API process that runs nothing and
// hears the workers' events over LISTEN, as composition wires a process whose
// role is the API alone.
func splitAPI(t *testing.T, ctx context.Context, h harness, dsn string) {
	t.Helper()
	dropped := make(chan error, 1)
	go func() {
		_ = h.runtime.WatchRemoteEvents(ctx, dsn, "", func(err error) {
			select {
			case dropped <- err:
			default:
			}
		})
	}()
	// One LISTEN round trip before anything runs: a notice sent before the
	// listener subscribes is missed, correctly.
	time.Sleep(time.Second)
	select {
	case err := <-dropped:
		t.Fatalf("the API process could not listen: %v", err)
	default:
	}
}

// scriptedProvider streams answer[n] for its n-th request. A request with no
// script line left streams the last one. hold, when set for a request, is
// closed by the test to let that request finish; until then the request
// stops after its first word, as a provider does while it is still
// generating.
type scriptedProvider struct {
	*httptest.Server
	requests atomic.Int32
}

func newScriptedProvider(t *testing.T, answers [][]string, holdFirst <-chan struct{}) *scriptedProvider {
	t.Helper()
	provider := &scriptedProvider{}
	provider.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := int(provider.requests.Add(1)) - 1
		words := answers[min(n, len(answers)-1)]
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		for index, word := range words {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", `{"choices":[{"delta":{"content":`+strconv.Quote(word)+`}}]}`)
			if flusher != nil {
				flusher.Flush()
			}
			if n == 0 && index == 0 && holdFirst != nil {
				select {
				case <-holdFirst:
				case <-r.Context().Done():
					return
				}
			}
			time.Sleep(5 * time.Millisecond)
		}
		_, _ = w.Write([]byte("data: " + `{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":5,"total_tokens":8}}` + "\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	t.Cleanup(provider.Close)
	return provider
}

type streamEvent struct {
	name string
	data string
}

// readStream delivers a live response's server-sent events as they arrive.
func readStream(body io.Reader) <-chan streamEvent {
	out := make(chan streamEvent, 64)
	go func() {
		defer close(out)
		reader := bufio.NewReader(body)
		var current streamEvent
		for {
			line, err := reader.ReadString('\n')
			line = strings.TrimRight(line, "\n")
			switch {
			case line == "" && current.name != "":
				out <- current
				current = streamEvent{}
			case strings.HasPrefix(line, "event: "):
				current.name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				current.data = strings.TrimPrefix(line, "data: ")
			}
			if err != nil {
				return
			}
		}
	}()
	return out
}

func nextEvent(t *testing.T, stream <-chan streamEvent, within time.Duration) streamEvent {
	t.Helper()
	select {
	case event, open := <-stream:
		if !open {
			t.Fatal("the stream ended early")
		}
		return event
	case <-time.After(within):
		t.Fatalf("no event within %v", within)
	}
	return streamEvent{}
}

func deltaOf(t *testing.T, event streamEvent) string {
	t.Helper()
	var payload struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal([]byte(event.data), &payload); err != nil {
		t.Fatalf("delta %q is not JSON: %v", event.data, err)
	}
	return payload.Text
}

func postStream(t *testing.T, ctx context.Context, url string) *http.Response {
	t.Helper()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("POST %s error = %v", url, err)
	}
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "text/event-stream; charset=utf-8" {
		t.Fatalf("response = %d %q, want a 200 event stream", response.StatusCode, response.Header.Get("Content-Type"))
	}
	return response
}

// The API process answers the caller; a worker elsewhere runs the chain. The
// caller still hears every piece of the answer as it is generated, a piece
// too long for one notification included, and then the result.
func TestAStreamServedApartFromItsWorkerCarriesTheTextOnPostgres(t *testing.T) {
	tenant := repository.TenantScope{ID: "drv-stream-split"}
	db, dsn := splitPostgres(t, tenant)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := newHarnessOn(t, db, tenant)
	splitAPI(t, ctx, h, dsn)

	long := strings.Repeat("<long & escaped> ", 700) // ~12 KB, past one notice
	words := []string{"Halo", ", ", long, "dunia", "!"}
	provider := newScriptedProvider(t, [][]string{words}, nil)
	h.activate(t, chatEndpointDocument("Chat", map[string]any{
		"responseMode": "streaming", "responseData": "allEntries",
	}, provider.URL))
	worker := splitWorker(t, h, db, "stream-split-worker", 0)
	if err := worker.Start(ctx, 1); err != nil {
		t.Fatalf("Start(worker) error = %v", err)
	}
	router, base := h.endpointServer(t)
	server := httptest.NewServer(router)
	defer server.Close()

	response := postStream(t, ctx, server.URL+base+"/v1/chat")
	defer response.Body.Close()
	stream := readStream(response.Body)
	var text strings.Builder
	var deltas int
	for {
		event := nextEvent(t, stream, 20*time.Second)
		if event.name == "delta" {
			deltas++
			text.WriteString(deltaOf(t, event))
			continue
		}
		if event.name != "done" {
			t.Fatalf("stream sent %q %s, want deltas then done", event.name, event.data)
		}
		var result []map[string]any
		if err := json.Unmarshal([]byte(event.data), &result); err != nil || len(result) != 1 || result[0]["text"] != strings.Join(words, "") {
			t.Fatalf("done = %s, want the chain's whole answer", event.data)
		}
		break
	}
	if text.String() != strings.Join(words, "") {
		t.Fatalf("streamed %d bytes in %d deltas, want the whole %d-byte answer the worker generated", text.Len(), deltas, len(strings.Join(words, "")))
	}
	if deltas < 3 {
		t.Errorf("the answer came in %d delta(s); the long piece should have crossed in several notices", deltas)
	}
}

// Remote deltas land in the API process's broker under the run's own tenant:
// a feed for another tenant that names the same execution hears nothing.
func TestRemoteDeltasStayWithTheirTenantOnPostgres(t *testing.T) {
	tenant := repository.TenantScope{ID: "drv-stream-split-tenant"}
	db, dsn := splitPostgres(t, tenant)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := newHarnessOn(t, db, tenant)
	splitAPI(t, ctx, h, dsn)

	provider := newScriptedProvider(t, [][]string{{"tenant ", "secret"}}, nil)
	stored := h.activate(t, chatEndpointDocument("Chat", map[string]any{"responseMode": "streaming"}, provider.URL))
	store := repository.NewExecutionStore(db.DB)
	queued, err := store.QueueManualLatest(ctx, tenant, stored.ID, h.registry, "", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("QueueManualLatest() error = %v", err)
	}
	own := h.broker.Subscribe(tenant.ID, queued.ID, 0)
	defer own.Close()
	other := h.broker.Subscribe("drv-stream-split-intruder", queued.ID, 0)
	defer other.Close()

	worker := splitWorker(t, h, db, "stream-tenant-worker", 0)
	if err := worker.Start(ctx, 1); err != nil {
		t.Fatalf("Start(worker) error = %v", err)
	}
	var heard strings.Builder
	deadline := time.After(20 * time.Second)
	for done := false; !done; {
		select {
		case event := <-own.Events():
			if event.TenantID != tenant.ID {
				t.Fatalf("the run's feed carried tenant %q", event.TenantID)
			}
			if string(event.Type) == "ai.model.delta" {
				var detail struct {
					Delta string `json:"delta"`
				}
				_ = json.Unmarshal(event.Data, &detail)
				heard.WriteString(detail.Delta)
			}
			done = event.Type.Terminal()
		case <-deadline:
			t.Fatal("the run's own feed never ended")
		}
	}
	if heard.String() != "tenant secret" {
		t.Fatalf("own tenant heard %q, want the whole text", heard.String())
	}
	select {
	case event := <-other.Events():
		t.Fatalf("another tenant's feed heard %s from this run", event.Type)
	default:
	}
}

// The worker running the stream's run dies partway through the answer: it
// stops renewing its lease and nothing more of its run reaches anyone.
// Another worker recovers the run once the lease runs out and generates the
// answer again. The caller is told to drop the half answer it has, then
// hears the whole one, and done carries it.
func TestAStreamSurvivesItsWorkerDyingOnPostgres(t *testing.T) {
	tenant := repository.TenantScope{ID: "drv-stream-split-death"}
	db, dsn := splitPostgres(t, tenant)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := newHarnessOn(t, db, tenant)
	splitAPI(t, ctx, h, dsn)

	hold := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(hold) }) }
	defer release()
	whole := []string{"A ", "whole ", "answer."}
	provider := newScriptedProvider(t, [][]string{{"Half ", "an answer"}, whole}, hold)
	h.activate(t, chatEndpointDocument("Chat", map[string]any{
		"responseMode": "streaming", "responseData": "firstEntryJson",
	}, provider.URL))

	// The dying worker has its own connection pool, so closing that pool
	// cuts it off from the database and from the relay as a crash would.
	dyingDB := openPostgres(t, dsn)
	const lease = 2 * time.Second
	dying := splitWorker(t, h, dyingDB, "stream-dying-worker", lease)
	dyingCtx, stopDying := context.WithCancel(ctx)
	defer stopDying()
	if err := dying.Start(dyingCtx, 1); err != nil {
		t.Fatalf("Start(dying) error = %v", err)
	}
	router, base := h.endpointServer(t)
	server := httptest.NewServer(router)
	defer server.Close()

	response := postStream(t, ctx, server.URL+base+"/v1/chat")
	defer response.Body.Close()
	stream := readStream(response.Body)
	if first := nextEvent(t, stream, 20*time.Second); first.name != "delta" || deltaOf(t, first) != "Half " {
		t.Fatalf("first event = %q %s, want the dying worker's first words", first.name, first.data)
	}

	_ = dyingDB.Close()
	survivor := splitWorker(t, h, db, "stream-survivor-worker", lease)
	if err := survivor.Start(ctx, 1); err != nil {
		t.Fatalf("Start(survivor) error = %v", err)
	}

	var after []string
	var text strings.Builder
	for {
		event := nextEvent(t, stream, 30*time.Second)
		after = append(after, event.name)
		switch event.name {
		case "delta":
			text.WriteString(deltaOf(t, event))
			continue
		case "reset":
			if text.Len() != 0 {
				t.Fatalf("reset came after %q of the recovered answer", text.String())
			}
			continue
		case "done":
			var result map[string]any
			if err := json.Unmarshal([]byte(event.data), &result); err != nil || result["text"] != strings.Join(whole, "") {
				t.Fatalf("done = %s, want the recovered run's answer", event.data)
			}
		default:
			t.Fatalf("stream sent %q %s after the worker died, events so far %v", event.name, event.data, after)
		}
		break
	}
	if len(after) == 0 || after[0] != "reset" {
		t.Fatalf("events after the death = %v, want reset first", after)
	}
	if text.String() != strings.Join(whole, "") {
		t.Fatalf("text after reset = %q, want the recovered run's whole answer", text.String())
	}
	if requests := provider.requests.Load(); requests != 2 {
		t.Errorf("the model was asked %d times, want twice: once by each worker", requests)
	}
	// Let the dead worker's request go so its goroutine can end; whatever it
	// does then cannot reach the database or the caller.
	release()
}

// A caller that hangs up mid-stream leaves the run alone: it was queued like
// any other, finishes on its worker, and its record holds the result.
func TestACallerLeavingAStreamLeavesTheRunToFinishOnPostgres(t *testing.T) {
	tenant := repository.TenantScope{ID: "drv-stream-split-leave"}
	db, dsn := splitPostgres(t, tenant)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := newHarnessOn(t, db, tenant)
	splitAPI(t, ctx, h, dsn)

	hold := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(hold) }) }
	defer release()
	provider := newScriptedProvider(t, [][]string{{"Still ", "finishing"}}, hold)
	h.activate(t, chatEndpointDocument("Chat", map[string]any{"responseMode": "streaming"}, provider.URL))
	worker := splitWorker(t, h, db, "stream-leave-worker", 0)
	if err := worker.Start(ctx, 1); err != nil {
		t.Fatalf("Start(worker) error = %v", err)
	}
	router, base := h.endpointServer(t)
	server := httptest.NewServer(router)
	defer server.Close()

	callerCtx, hangUp := context.WithCancel(ctx)
	response := postStream(t, callerCtx, server.URL+base+"/v1/chat")
	stream := readStream(response.Body)
	if first := nextEvent(t, stream, 20*time.Second); first.name != "delta" {
		t.Fatalf("first event = %q, want a delta", first.name)
	}
	hangUp()
	_ = response.Body.Close()
	release()

	store := repository.NewExecutionStore(db.DB)
	deadline := time.Now().Add(20 * time.Second)
	for {
		var ids []string
		db.Raw(`SELECT id FROM executions WHERE tenant_id = ?`, tenant.ID).Scan(&ids)
		if len(ids) == 1 {
			record, err := store.Get(ctx, tenant, ids[0])
			if err == nil && record.Status == execution.StatusSucceeded {
				return
			}
			if err == nil && (record.Status == execution.StatusFailed || record.Status == execution.StatusCancelled) {
				t.Fatalf("the run ended %s after its caller left, want it to finish", record.Status)
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("the run did not finish after its caller left (executions %v)", ids)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
