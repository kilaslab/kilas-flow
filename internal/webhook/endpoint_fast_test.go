package webhook_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/shutdown"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const stepNodeType = "test.step"

// step is the node a test drives: what it does is do, and calls counts how
// often it was reached.
type step struct {
	calls atomic.Int64
	do    func(ctx context.Context, input workflow.NodeInput) (workflow.NodeOutput, error)
}

func (step *step) node(id string) workflow.Node {
	return workflow.Node{ID: id, Name: strings.ToUpper(id[:1]) + id[1:], Type: stepNodeType, TypeVersion: workflow.V(1)}
}

// newFastHarness is a harness whose engine executes fast endpoints, as the
// process that serves the API and runs the workers does.
func newFastHarness(t *testing.T, options engine.FastOptions, configure func(*engine.ServiceDeps)) (harness, *step) {
	t.Helper()
	return fastHarness(t, newHarnessWith(t, configure), options)
}

func fastHarness(t *testing.T, h harness, options engine.FastOptions, inline ...engine.InlineOptions) (harness, *step) {
	t.Helper()
	driven := &step{do: func(_ context.Context, input workflow.NodeInput) (workflow.NodeOutput, error) {
		return workflow.NodeOutput{input["main"]}, nil
	}}
	main := []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}}
	if err := h.registry.Register(node.Definition{
		Type: stepNodeType, Version: workflow.V(1), DisplayName: "Step", Category: "Test",
		Group: []node.NodeGroup{node.GroupTransform}, Inputs: main, Outputs: main, ExecutorID: stepNodeType,
	}); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	if err := h.executors.Register(stepNodeType, engine.ExecutorFunc(func(ctx context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
		driven.calls.Add(1)
		return driven.do(ctx, input)
	})); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	if err := h.runtime.EnableFast(options); err != nil {
		t.Fatalf("EnableFast() error = %v", err)
	}
	for _, options := range inline {
		if err := h.runtime.EnableInline(options); err != nil {
			t.Fatalf("EnableInline() error = %v", err)
		}
	}
	pool, stopPool := context.WithCancel(context.Background())
	if err := h.runtime.Start(pool, 1); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	t.Cleanup(func() {
		stopPool()
		bounded, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = h.runtime.Drain(bounded)
	})
	return h, driven
}

// fastEndpoint is GET /v1/<path> answered by a Respond node, on the fast path.
func fastEndpoint(path string, more map[string]any) map[string]any {
	parameters := map[string]any{"method": http.MethodGet, "version": "v1", "path": path}
	for name, value := range more {
		parameters[name] = value
	}
	return withExecution(parameters, "fast")
}

// withExecution chooses the endpoint's Execution beside its other options.
func withExecution(parameters map[string]any, mode string) map[string]any {
	options := map[string]any{"execution": mode}
	if others, ok := parameters["options"].(map[string]any); ok {
		for name, value := range others {
			if name != "execution" {
				options[name] = value
			}
		}
	}
	parameters["options"] = options
	return parameters
}

func call(router http.Handler, url string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, url, nil))
	return recorder
}

// stored waits for a workflow's runs to be written and returns them with
// their node runs, newest first.
func (h harness) stored(t *testing.T, workflowID string, want int) []execution.Record {
	t.Helper()
	store := repository.NewExecutionStore(h.db.DB)
	var page repository.ExecutionPage
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		var err error
		if page, err = store.List(context.Background(), h.tenant, repository.ExecutionFilter{WorkflowID: workflowID, Limit: 250}); err != nil {
			t.Fatalf("List() error = %v", err)
		}
		ended := 0
		for _, item := range page.Records {
			if item.FinishedAt != nil {
				ended++
			}
		}
		if ended >= want {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d runs were stored and ended, want %d", ended, want)
		}
	}
	records := make([]execution.Record, 0, len(page.Records))
	for _, item := range page.Records {
		record, err := store.Get(context.Background(), h.tenant, item.ID)
		if err != nil {
			t.Fatalf("Get() error = %v", err)
		}
		records = append(records, record)
	}
	return records
}

// settled gives the recorder time to write whatever it holds.
func settled() { time.Sleep(500 * time.Millisecond) }

func (h harness) usage(t *testing.T) (executions, nodeRuns int64) {
	t.Helper()
	var row struct{ Executions, NodeRuns int64 }
	if err := h.db.Raw(`SELECT COALESCE(SUM(executions), 0) AS executions, COALESCE(SUM(node_runs), 0) AS node_runs
		FROM (SELECT tenant_id, executions, node_runs FROM usage_days
		UNION ALL SELECT tenant_id, executions, node_runs FROM usage_day_shares) AS used WHERE tenant_id = ?`, h.tenant.ID).Scan(&row).Error; err != nil {
		t.Fatal(err)
	}
	return row.Executions, row.NodeRuns
}

// onEachDatabase runs a test on SQLite and, where there is one, PostgreSQL.
func onEachDatabase(t *testing.T, test func(t *testing.T, h harness)) {
	t.Run("sqlite", func(t *testing.T) { test(t, newHarness(t)) })
	t.Run("postgres", func(t *testing.T) {
		if os.Getenv("KILASFLOW_TEST_POSTGRES_DSN") == "" {
			t.Skip("set KILASFLOW_TEST_POSTGRES_DSN to run the PostgreSQL half")
		}
		tenant := repository.TenantScope{ID: "fast-endpoints"}
		db, _ := splitPostgres(t, tenant)
		test(t, newHarnessOn(t, db, tenant))
	})
}

// What a caller gets and what is stored must not depend on the way the
// workflow ran. Each workflow is called both ways and compared whole.
func TestAFastEndpointAnswersAndRecordsWhatADurableOneDoes(t *testing.T) {
	noted := map[string]any{"dataToSave": map[string]any{"values": []any{
		map[string]any{"key": "order", "value": "42"}, map[string]any{"key": "password", "value": "hunter2"},
	}}}
	workflows := map[string]struct {
		parameters map[string]any
		nodes      func(*step) []workflow.Node
	}{
		"respond node": {nodes: func(*step) []workflow.Node {
			return []workflow.Node{respondNode(`{{ JSON.stringify({ id: $json.params.id, q: $json.query.q }) }}`, 201)}
		}},
		"last node": {parameters: map[string]any{"responseMode": "lastNode"}, nodes: func(*step) []workflow.Node {
			return []workflow.Node{{ID: "set", Name: "Set", Type: "kilasflow.set", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"assignments": map[string]any{"status": "ready"}}}}
		}},
		"a node that fails": {nodes: func(driven *step) []workflow.Node {
			return []workflow.Node{driven.node("broken"), respondNode(`{}`, 200)}
		}},
		"a node that notes custom data": {nodes: func(*step) []workflow.Node {
			return []workflow.Node{{ID: "note", Name: "Note", Type: "kilasflow.executionData", TypeVersion: workflow.V(1), Parameters: noted},
				respondNode(`{"ok":true}`, 200)}
		}},
		"an output that is not JSON": {nodes: func(driven *step) []workflow.Node {
			return []workflow.Node{respondNode(`{"ok":true}`, 200), driven.node("broken")}
		}},
		"a run that answers nobody": {nodes: func(driven *step) []workflow.Node {
			return []workflow.Node{driven.node("quiet")}
		}},
	}
	onEachDatabase(t, func(t *testing.T, h harness) {
		h = newHarnessConfigured(t, h.db, h.tenant, func(deps *engine.ServiceDeps) {
			deps.CustomData = repository.NewExecutionStore(h.db.DB)
		})
		h, driven := fastHarness(t, h, engine.FastOptions{}, engine.InlineOptions{Concurrency: 4})
		router, base := h.endpointServer(t)
		for name, test := range workflows {
			t.Run(name, func(t *testing.T) {
				driven.do = func(_ context.Context, input workflow.NodeInput) (workflow.NodeOutput, error) {
					switch name {
					case "a node that fails":
						return nil, errors.New("the ledger is closed")
					case "an output that is not JSON":
						return workflow.NodeOutput{{{JSON: map[string]any{"ratio": math.NaN()}}}}, nil
					}
					return workflow.NodeOutput{input["main"]}, nil
				}
				slug := strings.ReplaceAll(name, " ", "-")
				results := map[string]string{}
				queued := map[string]int{}
				for _, mode := range []string{"durable", "automatic", "fast"} {
					parameters := fastEndpoint("/"+slug+"/:id", test.parameters)
					withExecution(parameters, mode)
					active := h.activate(t, endpointDocument(name, parameters, test.nodes(driven)...))
					before := h.queuedCount()
					response := call(router, base+"/v1/"+slug+"/42?q=why")
					queued[mode] = h.queuedCount() - before
					record := h.stored(t, active.ID, 1)[0]
					results[mode] = fmt.Sprintf("%d %v %s\n%s", response.Code, response.Header(), response.Body, withoutIdentity(t, record))
					if _, err := h.workflows.Deactivate(context.Background(), h.tenant, active.ID); err != nil {
						t.Fatal(err)
					}
				}
				for _, mode := range []string{"fast", "automatic"} {
					if results[mode] != results["durable"] {
						t.Errorf("the %s run differs:\n--- %s\n%s\n--- durable\n%s", mode, mode, results[mode], results["durable"])
					}
				}
				if queued["durable"] != 1 || queued["fast"] != 0 || queued["automatic"] != 0 {
					t.Errorf("queued = %v, want only the durable run queued", queued)
				}
			})
		}
		executions, nodeRuns := h.usage(t)
		if executions != int64(3*len(workflows)) || nodeRuns%3 != 0 || nodeRuns == 0 {
			t.Errorf("usage = %d runs, %d node runs, want both ways metered alike", executions, nodeRuns)
		}
	})
}

// withoutIdentity is a record as JSON without what differs between any two
// runs: identifiers, times, and the lease only a queued run has.
func withoutIdentity(t *testing.T, record execution.Record) string {
	t.Helper()
	if record.ID == "" || record.FinishedAt == nil || record.StartedAt.IsZero() || record.FinishedAt.Before(record.StartedAt) {
		t.Errorf("record %q started %v and ended %v", record.ID, record.StartedAt, record.FinishedAt)
	}
	strip := func(value reflect.Value) {
		for index := range value.NumField() {
			field, name := value.Field(index), value.Type().Field(index).Name
			switch name {
			case "ID", "ExecutionID", "WorkflowID", "WorkflowVersionID", "StartedAt", "FinishedAt", "LeaseOwner",
				"LeaseExpiresAt", "QueuedAt", "ClaimedAt", "DiscardAfter":
				if field.CanSet() {
					field.SetZero()
				}
			}
		}
	}
	strip(reflect.ValueOf(&record).Elem())
	for index := range record.NodeRuns {
		strip(reflect.ValueOf(&record.NodeRuns[index]).Elem())
	}
	encoded, err := json.MarshalIndent(record, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

// Callers at once share a compiled workflow, the caches and the recorder. Each
// must get its own answer, and each run must be stored once. Run with -race.
func TestFastRunsAtOnceDoNotMix(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		h, driven := fastHarness(t, h, engine.FastOptions{Concurrency: 16, Wait: 20 * time.Second})
		active := h.activate(t, endpointDocument("Echo", fastEndpoint("/echo/:id", nil), driven.node("pass"),
			respondNode(`{{ JSON.stringify({ id: $('API Endpoint').item.json.params.id }) }}`, 200)))
		router, base := h.endpointServer(t)

		// As many as one page of the run list holds.
		const callers, each = 20, 5
		var group sync.WaitGroup
		for caller := range callers {
			group.Go(func() {
				for turn := range each {
					id := fmt.Sprintf("%d-%d", caller, turn)
					if response := call(router, base+"/v1/echo/"+id); response.Code != http.StatusOK || response.Body.String() != `{"id":"`+id+`"}` {
						t.Errorf("caller %s got %d %s", id, response.Code, response.Body)
					}
				}
			})
		}
		group.Wait()
		seen := map[string]bool{}
		for _, record := range h.stored(t, active.ID, callers*each) {
			if record.Status != execution.StatusSucceeded || len(record.NodeRuns) != 3 {
				t.Errorf("run %s = %s with %d node runs, want succeeded with 3", record.ID, record.Status, len(record.NodeRuns))
			}
			seen[string(record.Output)] = true
		}
		if len(seen) != callers*each {
			t.Errorf("%d different outputs were stored, want %d", len(seen), callers*each)
		}
		if executions, nodeRuns := h.usage(t); executions != callers*each || nodeRuns != 3*callers*each {
			t.Errorf("usage = %d runs, %d node runs", executions, nodeRuns)
		}
	})
}

// A run its workflow does not keep is metered and leaves nothing behind.
func TestAFastRunFollowsTheWorkflowsSavingSettings(t *testing.T) {
	h, driven := newFastHarness(t, engine.FastOptions{}, nil)
	driven.do = func(_ context.Context, input workflow.NodeInput) (workflow.NodeOutput, error) {
		if driven.calls.Load() > 1 {
			return nil, errors.New("no more")
		}
		return workflow.NodeOutput{input["main"]}, nil
	}
	document := endpointDocument("Unsaved", fastEndpoint("/unsaved", nil), driven.node("work"), respondNode(`{"ok":true}`, 200))
	document.Settings = map[string]any{"saveDataSuccessExecution": "none"}
	active := h.activate(t, document)
	router, base := h.endpointServer(t)

	if response := call(router, base+"/v1/unsaved"); response.Code != http.StatusOK {
		t.Fatalf("status = %d %s", response.Code, response.Body)
	}
	if response := call(router, base+"/v1/unsaved"); response.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d %s, want the failed run's 500", response.Code, response.Body)
	}
	h.stored(t, active.ID, 1)
	settled()
	if records := h.stored(t, active.ID, 1); len(records) != 1 || records[0].Status != execution.StatusFailed {
		t.Fatalf("stored = %d runs, want the failed one alone", len(records))
	}
	if executions, nodeRuns := h.usage(t); executions != 2 || nodeRuns != 5 {
		t.Errorf("usage = %d runs, %d node runs, want both runs and their 5 nodes", executions, nodeRuns)
	}
}

// Overload: with every place taken a request is refused within the wait, runs
// nothing, and says when to come back. The run that has the place is not
// disturbed, and the place is given on.
func TestAFastEndpointRefusesWhatItHasNoPlaceFor(t *testing.T) {
	h, driven := newFastHarness(t, engine.FastOptions{Concurrency: 1, Wait: 30 * time.Millisecond}, nil)
	entered, release := make(chan struct{}, 4), make(chan struct{})
	driven.do = func(_ context.Context, input workflow.NodeInput) (workflow.NodeOutput, error) {
		entered <- struct{}{}
		<-release
		return workflow.NodeOutput{input["main"]}, nil
	}
	active := h.activate(t, endpointDocument("Slow", fastEndpoint("/slow", nil), driven.node("work"), respondNode(`{"ok":true}`, 200)))
	router, base := h.endpointServer(t)

	first := make(chan *httptest.ResponseRecorder, 1)
	go func() { first <- call(router, base+"/v1/slow") }()
	<-entered
	refused := call(router, base+"/v1/slow")
	if refused.Code != http.StatusServiceUnavailable || refused.Header().Get("Retry-After") != "1" ||
		refused.Header().Get("Content-Type") != "application/problem+json" {
		t.Errorf("refusal = %d %v %s, want 503 with Retry-After", refused.Code, refused.Header(), refused.Body)
	}
	if driven.calls.Load() != 1 {
		t.Errorf("the node ran %d times, want the refused request to run nothing", driven.calls.Load())
	}
	close(release)
	if response := <-first; response.Code != http.StatusOK {
		t.Errorf("the run that had the place answered %d %s", response.Code, response.Body)
	}
	h.stored(t, active.ID, 1)
	if response := call(router, base+"/v1/slow"); response.Code != http.StatusOK {
		t.Errorf("a request after the overload answered %d %s", response.Code, response.Body)
	}
	if records := h.stored(t, active.ID, 2); len(records) != 2 {
		t.Errorf("stored = %d runs, want 2", len(records))
	}
}

// The tenant's plan caps its fast runs too.
func TestAFastEndpointKeepsToTheTenantsConcurrency(t *testing.T) {
	h, driven := newFastHarness(t, engine.FastOptions{
		Concurrency: 8, Wait: 30 * time.Millisecond, TenantConcurrency: func(context.Context, string) int { return 2 },
	}, nil)
	entered, release := make(chan struct{}, 8), make(chan struct{})
	driven.do = func(_ context.Context, input workflow.NodeInput) (workflow.NodeOutput, error) {
		entered <- struct{}{}
		<-release
		return workflow.NodeOutput{input["main"]}, nil
	}
	h.activate(t, endpointDocument("Capped", fastEndpoint("/capped", nil), driven.node("work"), respondNode(`{}`, 200)))
	router, base := h.endpointServer(t)
	var group sync.WaitGroup
	for range 2 {
		group.Go(func() {
			if response := call(router, base+"/v1/capped"); response.Code != http.StatusOK {
				t.Errorf("status = %d, want 200 within the cap", response.Code)
			}
		})
	}
	<-entered
	<-entered
	if response := call(router, base+"/v1/capped"); response.Code != http.StatusServiceUnavailable {
		t.Errorf("a third run at once answered %d, want 503", response.Code)
	}
	close(release)
	group.Wait()
}

// Shutdown: a request the signal finds running is answered with its run's
// result, new ones are told to come back, and Drain returns with every run
// written.
func TestAFastRunFinishesAndIsWrittenWhenTheServerStops(t *testing.T) {
	h, driven := newFastHarness(t, engine.FastOptions{}, nil)
	entered, release := make(chan struct{}, 1), make(chan struct{})
	driven.do = func(_ context.Context, input workflow.NodeInput) (workflow.NodeOutput, error) {
		entered <- struct{}{}
		<-release
		return workflow.NodeOutput{input["main"]}, nil
	}
	active := h.activate(t, endpointDocument("Stopping", fastEndpoint("/stopping", nil), driven.node("work"), respondNode(`{"ok":true}`, 200)))
	router, base := h.endpointServer(t)
	stopping, stop := context.WithCancelCause(context.Background())
	server := httptest.NewServer(shutdown.Release(stopping, router))
	defer server.Close()

	held := make(chan answer, 1)
	get := func() answer {
		response, err := http.Get(server.URL + base + "/v1/stopping")
		if err != nil {
			return answer{err: err}
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		return answer{response: response, body: string(body), err: err}
	}
	go func() { held <- get() }()
	<-entered

	const window = 10 * time.Second
	stop(shutdown.Cause(time.Now(), window))
	drained := make(chan error, 1)
	go func() {
		bounded, cancel := context.WithTimeout(context.Background(), window)
		defer cancel()
		drained <- h.runtime.Drain(bounded)
	}()
	if late := get(); late.err != nil || late.response.StatusCode != http.StatusServiceUnavailable || late.response.Header.Get("Retry-After") == "" {
		t.Errorf("a request after the signal got %+v, want 503 with Retry-After", late)
	}
	select {
	case err := <-drained:
		t.Fatalf("Drain returned (%v) with a run still going", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	if got := awaitAnswer(t, held); got.response.StatusCode != http.StatusOK || got.body != `{"ok":true}` {
		t.Errorf("the held request got %d %s, want its run's answer", got.response.StatusCode, got.body)
	}
	if err := <-drained; err != nil {
		t.Errorf("Drain() error = %v", err)
	}
	// No waiting here: Drain has returned, so the run is in the database.
	page, err := repository.NewExecutionStore(h.db.DB).List(context.Background(), h.tenant, repository.ExecutionFilter{WorkflowID: active.ID, Limit: 10})
	if err != nil || len(page.Records) != 1 || page.Records[0].Status != execution.StatusSucceeded {
		t.Errorf("after Drain the stored runs are %+v (%v), want the one that finished", page.Records, err)
	}
}

// A run that outlasts the shutdown window is cancelled, its caller is told so,
// and it is still written.
func TestAFastRunPastTheShutdownWindowIsCancelledAndWritten(t *testing.T) {
	h, driven := newFastHarness(t, engine.FastOptions{}, nil)
	entered := make(chan struct{}, 1)
	driven.do = func(ctx context.Context, _ workflow.NodeInput) (workflow.NodeOutput, error) {
		entered <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	active := h.activate(t, endpointDocument("Endless", fastEndpoint("/endless", nil), driven.node("work"), respondNode(`{}`, 200)))
	router, base := h.endpointServer(t)
	stopping, stop := context.WithCancelCause(context.Background())
	server := httptest.NewServer(shutdown.Release(stopping, router))
	defer server.Close()
	held := make(chan int, 1)
	go func() {
		response, err := http.Get(server.URL + base + "/v1/endless")
		if err != nil {
			held <- 0
			return
		}
		_ = response.Body.Close()
		held <- response.StatusCode
	}()
	<-entered
	// Within the 2 seconds the harness holds a request.
	const window = time.Second
	stop(shutdown.Cause(time.Now(), window))
	bounded, cancel := context.WithTimeout(context.Background(), window)
	defer cancel()
	if err := h.runtime.Drain(bounded); err != nil {
		t.Errorf("Drain() error = %v", err)
	}
	if status := <-held; status != http.StatusServiceUnavailable {
		t.Errorf("the held request got %d, want 503", status)
	}
	if record := h.stored(t, active.ID, 1)[0]; record.Status != execution.StatusCancelled {
		t.Errorf("the run is stored as %s, want cancelled", record.Status)
	}
}

// Neither a caller that hangs up nor one that is timed out stops the run: it
// may have charged a card by then, and its record says so.
func TestAFastRunOutlivesItsCaller(t *testing.T) {
	for name, giveUp := range map[string]func(*testing.T, http.Handler, *http.Request, <-chan struct{}){
		"the client leaves": func(t *testing.T, router http.Handler, request *http.Request, entered <-chan struct{}) {
			ctx, hangUp := context.WithCancel(request.Context())
			done := make(chan *httptest.ResponseRecorder, 1)
			go func() {
				recorder := httptest.NewRecorder()
				router.ServeHTTP(recorder, request.WithContext(ctx))
				done <- recorder
			}()
			<-entered
			hangUp()
			if recorder := <-done; recorder.Body.Len() != 0 {
				t.Errorf("a client that left was written %s", recorder.Body)
			}
		},
		// The harness answers after 2 seconds.
		"the answer takes too long": func(t *testing.T, router http.Handler, request *http.Request, _ <-chan struct{}) {
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, request)
			if recorder.Code != http.StatusGatewayTimeout {
				t.Errorf("status = %d, want 504", recorder.Code)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			h, driven := newFastHarness(t, engine.FastOptions{}, nil)
			entered, release := make(chan struct{}, 1), make(chan struct{})
			driven.do = func(_ context.Context, input workflow.NodeInput) (workflow.NodeOutput, error) {
				entered <- struct{}{}
				<-release
				return workflow.NodeOutput{input["main"]}, nil
			}
			active := h.activate(t, endpointDocument("Outlives", fastEndpoint("/outlives", nil), driven.node("work"), respondNode(`{}`, 200)))
			router, base := h.endpointServer(t)
			giveUp(t, router, httptest.NewRequest(http.MethodGet, base+"/v1/outlives", nil), entered)
			close(release)
			if record := h.stored(t, active.ID, 1)[0]; record.Status != execution.StatusSucceeded {
				t.Errorf("the run is stored as %s, want succeeded", record.Status)
			}
		})
	}
}

// The workflow's own time limit holds, and the caller hears of it.
func TestAFastRunKeepsToTheWorkflowsTimeout(t *testing.T) {
	h, driven := newFastHarness(t, engine.FastOptions{}, nil)
	driven.do = func(ctx context.Context, _ workflow.NodeInput) (workflow.NodeOutput, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	document := endpointDocument("Limited", fastEndpoint("/limited", nil), driven.node("work"), respondNode(`{}`, 200))
	document.Settings = map[string]any{"executionTimeout": float64(1)}
	active := h.activate(t, document)
	router, base := h.endpointServer(t)
	if response := call(router, base+"/v1/limited"); response.Code != http.StatusInternalServerError {
		t.Errorf("status = %d %s, want 500", response.Code, response.Body)
	}
	record := h.stored(t, active.ID, 1)[0]
	if record.Status != execution.StatusFailed || !strings.Contains(string(record.Error), "execution.timeout") {
		t.Errorf("the run is stored as %s with %s, want a timeout", record.Status, record.Error)
	}
}

// A node that panics fails its run, not the server, and gives its place back.
func TestAPanicInAFastRunFailsThatRunAlone(t *testing.T) {
	h, driven := newFastHarness(t, engine.FastOptions{Concurrency: 1}, nil)
	driven.do = func(_ context.Context, input workflow.NodeInput) (workflow.NodeOutput, error) {
		if driven.calls.Load() == 1 {
			panic("a bug")
		}
		return workflow.NodeOutput{input["main"]}, nil
	}
	active := h.activate(t, endpointDocument("Panics", fastEndpoint("/panics", nil), driven.node("work"), respondNode(`{"ok":true}`, 200)))
	router, base := h.endpointServer(t)
	if response := call(router, base+"/v1/panics"); response.Code != http.StatusInternalServerError || strings.Contains(response.Body.String(), "a bug") {
		t.Errorf("answer = %d %s, want a plain 500", response.Code, response.Body)
	}
	if response := call(router, base+"/v1/panics"); response.Code != http.StatusOK {
		t.Errorf("the next request got %d %s", response.Code, response.Body)
	}
	statuses := map[execution.Status]int{}
	for _, record := range h.stored(t, active.ID, 2) {
		statuses[record.Status]++
	}
	if statuses[execution.StatusFailed] != 1 || statuses[execution.StatusSucceeded] != 1 {
		t.Errorf("stored = %v, want one failed and one succeeded", statuses)
	}
}

// The error workflow of a failed fast run starts, from a record it can read.
func TestAFailedFastRunStartsItsErrorWorkflow(t *testing.T) {
	h, driven := newFastHarness(t, engine.FastOptions{}, nil)
	driven.do = func(context.Context, workflow.NodeInput) (workflow.NodeOutput, error) {
		return nil, errors.New("the ledger is closed")
	}
	alert, err := h.workflows.SaveDraft(context.Background(), h.tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, Name: "Alert",
		Nodes:       []workflow.Node{{ID: "error", Name: "Error Trigger", Type: "kilasflow.errorTrigger", TypeVersion: workflow.V(1)}},
		Connections: []workflow.Connection{}, Settings: map[string]any{},
	})
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	document := endpointDocument("Fails", fastEndpoint("/fails", nil), driven.node("work"), respondNode(`{}`, 200))
	document.Settings = map[string]any{"errorWorkflow": alert.ID}
	active := h.activate(t, document)
	router, base := h.endpointServer(t)
	call(router, base+"/v1/fails")
	failed := h.stored(t, active.ID, 1)[0]
	reported := h.stored(t, alert.ID, 1)[0]
	if !strings.Contains(string(reported.Input)+string(reported.Output), failed.ID) {
		t.Errorf("the error workflow got %s %s, want run %s", reported.Input, reported.Output, failed.ID)
	}
}

// A file the run stored is answered with, and does not outlive a run nobody
// keeps: the run gets a row to be deleted by.
func TestAFastEndpointAnswersWithAFile(t *testing.T) {
	withFiles, files := harnessWithFiles(t)
	h, _ := fastHarness(t, withFiles, engine.FastOptions{})
	h.handler.(*webhook.Handler).WithBinaries(files)
	payload := filePayload()
	source := fileResponder(t, "unused", upstreamFile(t, payload), map[string]any{"respondWith": "binary", "responseCode": float64(200)})
	document := endpointDocument("File", fastEndpoint("/file", nil), source.Nodes[1:]...)
	document.Settings = map[string]any{"saveDataSuccessExecution": "none"}
	active := h.activate(t, document)
	router, base := h.endpointServer(t)
	response := call(router, base+"/v1/file")
	if response.Code != http.StatusOK || response.Body.String() != string(payload) {
		t.Fatalf("answer = %d with %d bytes, want the file's %d", response.Code, response.Body.Len(), len(payload))
	}
	h.stored(t, active.ID, 1)
	assertSweptOnce(t, h)
}

// A process without workers of its own, or an endpoint nobody switched, goes
// through the queue as before.
func TestAFastEndpointIsQueuedWhereNothingRunsIt(t *testing.T) {
	h := newHarness(t)
	h.activate(t, endpointDocument("Split", fastEndpoint("/split", nil), respondNode(`{"ok":true}`, 200)))
	router, base := h.endpointServer(t)
	response := h.serveWhileDraining(router, httptest.NewRequest(http.MethodGet, base+"/v1/split", nil))
	if response.Code != http.StatusOK || h.queuedCount() != 1 {
		t.Errorf("answer = %d with %d runs queued, want 200 from one queued run", response.Code, h.queuedCount())
	}
}

// Deactivating an endpoint, or publishing another version, reaches a fast
// endpoint within the time its route may be remembered.
func TestAChangeToAFastEndpointTakesEffect(t *testing.T) {
	h, _ := newFastHarness(t, engine.FastOptions{}, nil)
	document := endpointDocument("Changing", fastEndpoint("/changing", nil), respondNode(`{"is":1}`, 200))
	active := h.activate(t, document)
	router, base := h.endpointServer(t)
	within := func(what string, want int, body string) {
		t.Helper()
		began := time.Now()
		for {
			response := call(router, base+"/v1/changing")
			if response.Code == want && (body == "" || response.Body.String() == body) {
				return
			}
			if time.Since(began) > 3*time.Second {
				t.Fatalf("%s: still %d %s", what, response.Code, response.Body)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	within("first version", http.StatusOK, `{"is":1}`)
	document.ID, document.Nodes[1] = active.ID, respondNode(`{"is":2}`, 200)
	h.activate(t, document)
	within("second version", http.StatusOK, `{"is":2}`)
	if _, err := h.workflows.Deactivate(context.Background(), h.tenant, active.ID); err != nil {
		t.Fatal(err)
	}
	within("deactivated", http.StatusNotFound, "")
}

// A fast endpoint cannot lead to a node that parks its run, and says so before
// it is published.
func TestAFastEndpointThatWouldWaitIsNotActivated(t *testing.T) {
	h := newHarness(t)
	wait := workflow.Node{ID: "wait", Name: "Wait a day", Type: "kilasflow.wait", TypeVersion: workflow.V(1),
		Parameters: map[string]any{"resume": "timeInterval", "amount": float64(1), "unit": "days"}}
	for mode, want := range map[string]bool{"fast": false, "durable": true} {
		parameters := fastEndpoint("/waits", nil)
		withExecution(parameters, mode)
		stored, err := h.workflows.SaveDraft(context.Background(), h.tenant, endpointDocument("Waits "+mode, parameters, wait, respondNode(`{}`, 200)))
		if err != nil {
			t.Fatalf("SaveDraft() error = %v", err)
		}
		_, err = h.workflows.Activate(context.Background(), h.tenant, stored.ID, h.registry)
		if activated := err == nil; activated != want {
			t.Errorf("%s: activated = %v (%v), want %v", mode, activated, err, want)
		}
		if mode == "fast" && (err == nil || !strings.Contains(err.Error(), "Wait a day")) {
			t.Errorf("the refusal does not name the node: %v", err)
		}
	}
}

// A signed request runs once on the fast path too, and one that was refused
// for want of a place has not been used up: its sender may send it again.
func TestAFastEndpointRunsASignedRequestOnce(t *testing.T) {
	h, driven := newFastHarness(t, engine.FastOptions{Concurrency: 1, Wait: 20 * time.Millisecond}, nil)
	entered, release := make(chan struct{}, 4), make(chan struct{})
	driven.do = func(_ context.Context, input workflow.NodeInput) (workflow.NodeOutput, error) {
		entered <- struct{}{}
		<-release
		return workflow.NodeOutput{input["main"]}, nil
	}
	const secret = "fast-signing-secret-17"
	document := endpointDocument("Signed", fastEndpoint("/signed", map[string]any{"method": http.MethodPost, "authentication": "hmacAuth"}),
		driven.node("work"), respondNode(`{"charged":true}`, 200))
	document.Nodes[0].Credentials = map[string]string{"hmacAuth": h.hmacCredential(t, h.tenant, secret)}
	h.activate(t, document)
	router, base := h.endpointServer(t)
	send := func(body, signedAs string) *httptest.ResponseRecorder {
		stamp := fmt.Sprint(time.Now().Unix() / 100 * 100)
		request := httptest.NewRequest(http.MethodPost, base+"/v1/signed", strings.NewReader(body))
		request.Header.Set("X-Signature", signBody(signedAs, stamp, body))
		request.Header.Set("X-Signature-Timestamp", stamp)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		return recorder
	}
	first := make(chan *httptest.ResponseRecorder, 1)
	go func() { first <- send(`{"n":1}`, secret) }()
	<-entered
	if response := send(`{"n":2}`, secret); response.Code != http.StatusServiceUnavailable {
		t.Errorf("without a place the second request got %d", response.Code)
	}
	if response := send(`{"n":1}`, secret); !strings.Contains(response.Body.String(), `"duplicate":true`) {
		t.Errorf("a repeat of the running request got %d %s", response.Code, response.Body)
	}
	if response := send(`{"n":3}`, "a guess"); response.Code != http.StatusUnauthorized {
		t.Errorf("a wrong signature got %d", response.Code)
	}
	close(release)
	if response := <-first; response.Code != http.StatusOK {
		t.Errorf("the first request got %d %s", response.Code, response.Body)
	}
	if response := send(`{"n":2}`, secret); response.Code != http.StatusOK || response.Body.String() != `{"charged":true}` {
		t.Errorf("the refused request sent again got %d %s, want it to run", response.Code, response.Body)
	}
	if response := send(`{"n":2}`, secret); !strings.Contains(response.Body.String(), `"duplicate":true`) {
		t.Errorf("its repeat got %d %s", response.Code, response.Body)
	}
	if driven.calls.Load() != 2 {
		t.Errorf("the workflow ran %d times, want 2", driven.calls.Load())
	}
}

// A node taken away after activation fails the run, which its owner finds
// under Executions, whichever way the endpoint runs.
func TestAFastRunWhoseWorkflowNoLongerCompilesIsRecorded(t *testing.T) {
	db := newHarness(t)
	before, driven := fastHarness(t, db, engine.FastOptions{})
	active := before.activate(t, endpointDocument("Gone", fastEndpoint("/gone", nil), driven.node("work"), respondNode(`{}`, 200)))
	// The next version of the server has no such node.
	h := newHarnessOn(t, before.db, before.tenant)
	if err := h.runtime.EnableFast(engine.FastOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := h.runtime.Start(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	router, base := h.endpointServer(t)
	response := call(router, base+"/v1/gone")
	if response.Code != http.StatusInternalServerError || strings.TrimSpace(response.Body.String()) != `{"message":"Error in workflow"}` {
		t.Errorf("answer = %d %s, want what a failed workflow answers", response.Code, response.Body)
	}
	if record := h.stored(t, active.ID, 1)[0]; record.Status != execution.StatusFailed || !strings.Contains(string(record.Error), stepNodeType) {
		t.Errorf("stored as %s with %s, want a failure that names the node", record.Status, record.Error)
	}
	if executions, _ := h.usage(t); executions != 1 {
		t.Errorf("usage = %d runs, want 1", executions)
	}
}

// While fast runs go on they count as running, and an alert about a failure
// nobody keeps still has a run to link to for a while.
func TestAFastRunIsCountedAndItsFailureCanBeRead(t *testing.T) {
	h, driven := newFastHarness(t, engine.FastOptions{}, nil)
	entered, release := make(chan struct{}, 1), make(chan struct{})
	driven.do = func(context.Context, workflow.NodeInput) (workflow.NodeOutput, error) {
		entered <- struct{}{}
		<-release
		return nil, errors.New("the ledger is closed")
	}
	alert, err := h.workflows.SaveDraft(context.Background(), h.tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, Name: "Alert",
		Nodes:       []workflow.Node{{ID: "error", Name: "Error Trigger", Type: "kilasflow.errorTrigger", TypeVersion: workflow.V(1)}},
		Connections: []workflow.Connection{}, Settings: map[string]any{},
	})
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	document := endpointDocument("Fails unsaved", fastEndpoint("/fails-unsaved", nil), driven.node("work"), respondNode(`{}`, 200))
	document.Settings = map[string]any{"errorWorkflow": alert.ID, "saveDataErrorExecution": "none"}
	active := h.activate(t, document)
	router, base := h.endpointServer(t)
	answered := make(chan struct{})
	go func() {
		defer close(answered)
		call(router, base+"/v1/fails-unsaved")
	}()
	<-entered
	if running := h.runtime.InFlight(); running != 1 {
		t.Errorf("InFlight() = %d during a fast run, want 1", running)
	}
	close(release)
	<-answered
	h.stored(t, alert.ID, 1)
	if record := h.stored(t, active.ID, 1)[0]; record.Status != execution.StatusFailed {
		t.Errorf("stored as %s", record.Status)
	}
	swept := repository.NewExecutionStore(h.db.DB)
	if removed, err := swept.DiscardUnsaved(context.Background(), time.Now().Add(time.Hour), 0, func(string, string) error { return nil }); err != nil || removed != 1 {
		t.Errorf("the sweep removed %d (%v), want the failure nobody keeps", removed, err)
	}
}

// unreadableVersions is a store whose database is away when a run asks for its
// workflow.
type unreadableVersions struct {
	*repository.GORMExecutionStore
	away  atomic.Bool
	reads atomic.Int64
}

func (store *unreadableVersions) RanDocument(ctx context.Context, tenant repository.TenantScope, record execution.Record) (workflow.Document, error) {
	store.reads.Add(1)
	if store.away.Load() {
		return workflow.Document{}, errors.New("read the version: connection refused")
	}
	return store.GORMExecutionStore.RanDocument(ctx, tenant, record)
}

// A request that got as far as a workflow nobody can read has run nothing, so
// its caller may send it again, and so may one whose key could not be checked.
func TestAFastEndpointAsksToTryAgainWhileTheDatabaseIsAway(t *testing.T) {
	store := &unreadableVersions{}
	h, driven := newFastHarness(t, engine.FastOptions{}, func(deps *engine.ServiceDeps) {
		store.GORMExecutionStore = deps.Executions.(*repository.GORMExecutionStore)
		deps.Executions = store
	})
	h.activate(t, endpointDocument("Away", fastEndpoint("/away", nil), driven.node("work"), respondNode(`{"ok":true}`, 200)))
	keyed := fastEndpoint("/keyed", map[string]any{"authentication": nodes.EndpointAuthAPIKey})
	h.activate(t, endpointDocument("Keyed", keyed, driven.node("work"), respondNode(`{"ok":true}`, 200)))
	h.handler.(*webhook.Handler).WithEndpointKeys(unreadableKeys{}, nil)
	router, base := h.endpointServer(t)
	store.away.Store(true)
	for _, path := range []string{"/v1/away", "/v1/keyed"} {
		request := httptest.NewRequest(http.MethodGet, base+path, nil)
		request.Header.Set("X-API-Key", "kfk1_aaaaaaaaaaaa_whatever")
		answer := httptest.NewRecorder()
		router.ServeHTTP(answer, request)
		if answer.Code != http.StatusServiceUnavailable || answer.Header().Get("Retry-After") == "" || strings.Contains(answer.Body.String(), "refused") {
			t.Errorf("%s = %d, Retry-After %q, %s; want 503 and a time to try again", path, answer.Code, answer.Header().Get("Retry-After"), answer.Body)
		}
	}
	if driven.calls.Load() != 0 {
		t.Error("a workflow nobody could read ran")
	}
	store.away.Store(false)
	if answer := call(router, base+"/v1/away"); answer.Code != http.StatusOK {
		t.Errorf("with the database back = %d %s", answer.Code, answer.Body)
	}
}

// A workflow there is no memory to keep is read for each run, and runs like any
// other.
func TestAWorkflowThatIsNotKeptRunsAllTheSame(t *testing.T) {
	for name, limit := range map[string]struct{ memory, most int64 }{"kept": {1 << 20, 1}, "not kept": {1, 3}} {
		t.Run(name, func(t *testing.T) {
			store := &unreadableVersions{}
			h, driven := newFastHarness(t, engine.FastOptions{}, func(deps *engine.ServiceDeps) {
				store.GORMExecutionStore = deps.Executions.(*repository.GORMExecutionStore)
				deps.Executions, deps.CompiledMemory = store, limit.memory
			})
			h.activate(t, endpointDocument("Kept", fastEndpoint("/kept", nil), driven.node("work"), respondNode(`{"ok":true}`, 200)))
			router, base := h.endpointServer(t)
			for range 3 {
				if answer := call(router, base+"/v1/kept"); answer.Code != http.StatusOK || strings.TrimSpace(answer.Body.String()) != `{"ok":true}` {
					t.Fatalf("answer = %d %s", answer.Code, answer.Body)
				}
			}
			if reads := store.reads.Load(); limit.most == 3 && reads != 3 || limit.most == 1 && reads == 3 {
				t.Errorf("the workflow was read %d times for 3 runs, want %d", reads, limit.most)
			}
		})
	}
}

type unreadableKeys struct{}

func (unreadableKeys) VerifyEndpointKey(context.Context, repository.TenantScope, string) (repository.EndpointKey, error) {
	return repository.EndpointKey{}, errors.New("read endpoint key: connection refused")
}
