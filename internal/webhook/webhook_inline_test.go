package webhook_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func (h harness) deliver(t *testing.T, active workflow.StoredWorkflow) *httptest.ResponseRecorder {
	t.Helper()
	return h.serve(http.MethodPost, h.url(t, active))
}

// The usual webhook is acknowledged and then worked on. Its sender does not
// ask again, so the run is in the database before the acknowledgement.
func TestAWebhookIsStoredBeforeItIsAcknowledged(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		// Two places, because the worker has one while it looks at the queue.
		h, acts := fastHarness(t, h, engine.FastOptions{}, engine.InlineOptions{Concurrency: 2})
		entered, release := make(chan struct{}, 8), make(chan struct{})
		acts.do = func(_ context.Context, input workflow.NodeInput) (workflow.NodeOutput, error) {
			entered <- struct{}{}
			<-release
			return workflow.NodeOutput{input["main"]}, nil
		}
		active := h.activate(t, webhookDocument("Hook", map[string]any{"httpMethod": "POST", "path": "hook"}, acts.node("act")))
		response := h.deliver(t, active)
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "Workflow was started") {
			t.Fatalf("answered %d %s", response.Code, response.Body)
		}
		if rows := h.rows(t, active.ID); len(rows) != 1 || rows[0].Status != "running" || rows[0].LeaseOwner == "" {
			t.Errorf("when it was acknowledged the run was %+v, want it running under a lease", rows)
		}
		<-entered
		if h.queuedCount() != 0 {
			t.Error("the run passed the queue")
		}
		// With both taken the others are stored and acknowledged all the same. Where
		// their turn does not come soon, they go to the queue.
		began := time.Now()
		const deliveries = 4
		for delivery := 2; delivery <= deliveries; delivery++ {
			if next := h.deliver(t, active); next.Code != http.StatusOK {
				t.Errorf("delivery %d was answered %d %s", delivery, next.Code, next.Body)
			}
		}
		if took := time.Since(began); took > 500*time.Millisecond {
			t.Errorf("the sender waited %v for a place", took)
		}
		if rows := h.rows(t, active.ID); len(rows) != deliveries {
			t.Errorf("when they were acknowledged %d runs were stored, want %d", len(rows), deliveries)
		}
		eventually(t, "those without a place are in the queue", func() bool {
			queued := 0
			for _, row := range h.rows(t, active.ID) {
				if row.Status == "queued" && row.LeaseOwner == "" && row.LeaseExpiresAt == nil {
					queued++
				}
			}
			return queued == deliveries-2
		})
		close(release)
		for _, record := range h.stored(t, active.ID, deliveries) {
			if record.Status != "succeeded" || len(record.NodeRuns) != 2 {
				t.Errorf("run %s ended as %s with %d steps", record.ID, record.Status, len(record.NodeRuns))
			}
		}
		if acts.calls.Load() != deliveries {
			t.Errorf("the node ran %d times for %d deliveries", acts.calls.Load(), deliveries)
		}
	})
}

// Webhooks that come faster than there are places are worked off without the queue,
// beside callers that wait, and each once.
func TestManyWebhooksWaitForAPlaceWithoutTheQueue(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		h, acts := fastHarness(t, h, engine.FastOptions{}, engine.InlineOptions{Concurrency: 3})
		h.reading(t)
		hook := h.activate(t, webhookDocument("Hook", map[string]any{"httpMethod": "POST", "path": "hook"}, acts.node("act")))
		h.activate(t, endpointDocument("Look", automaticEndpoint("/look", nil), readingNode("look"), respondNode(`{"ok":true}`, 200)))
		router, base := h.endpointServer(t)
		var senders sync.WaitGroup
		const deliveries = 100
		for range deliveries {
			senders.Go(func() {
				if response := h.deliver(t, hook); response.Code != http.StatusOK {
					t.Errorf("a delivery was answered %d %s", response.Code, response.Body)
				}
			})
			senders.Go(func() {
				if response := call(router, base+"/v1/look"); response.Code != http.StatusOK {
					t.Errorf("a caller was answered %d %s", response.Code, response.Body)
				}
			})
		}
		senders.Wait()
		for _, record := range h.stored(t, hook.ID, deliveries) {
			if record.Status != execution.StatusSucceeded || len(record.NodeRuns) != 2 {
				t.Errorf("run %s ended as %s with %d steps", record.ID, record.Status, len(record.NodeRuns))
			}
		}
		if acts.calls.Load() != deliveries || h.queuedCount() != 0 {
			t.Errorf("the node ran %d times for %d deliveries, and %d were queued", acts.calls.Load(), deliveries, h.queuedCount())
		}
	})
}

// A stop leaves an acknowledged webhook that waits for a place to the queue, where the
// next process finds it, and is not held up by it.
func TestAWebhookThatWaitsForAPlaceOutlivesAStop(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		h, acts := fastHarness(t, h, engine.FastOptions{}, engine.InlineOptions{Concurrency: 2, Wait: 300 * time.Millisecond})
		entered := make(chan struct{}, 8)
		acts.do = func(ctx context.Context, _ workflow.NodeInput) (workflow.NodeOutput, error) {
			entered <- struct{}{}
			<-ctx.Done()
			return nil, ctx.Err()
		}
		active := h.activate(t, webhookDocument("Hook", map[string]any{"httpMethod": "POST", "path": "hook"}, acts.node("act")))
		const deliveries = 5
		for range deliveries {
			if response := h.deliver(t, active); response.Code != http.StatusOK {
				t.Fatalf("answered %d %s", response.Code, response.Body)
			}
		}
		<-entered
		bounded, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := h.runtime.Drain(bounded); err != nil {
			t.Errorf("Drain() error = %v", err)
		}
		// No waiting: Drain has returned.
		states := map[string]int{}
		for _, row := range h.rows(t, active.ID) {
			if row.LeaseOwner != "" {
				t.Errorf("run %s is %s and still held", row.ID, row.Status)
			}
			states[row.Status]++
		}
		if begun := int(acts.calls.Load()); states["cancelled"] != begun || states["queued"] != deliveries-begun || begun > 2 {
			t.Errorf("%d runs began, and after the stop they are %v", begun, states)
		}
	})
}

// takesThePlace has a request take the only place, until free is called.
func (h harness) takesThePlace(t *testing.T) (free func()) {
	t.Helper()
	inside, hold, over := make(chan struct{}), make(chan struct{}), make(chan struct{})
	h.reading(t).do = func(_ context.Context, input workflow.NodeInput) (workflow.NodeOutput, error) {
		close(inside)
		<-hold
		return workflow.NodeOutput{input["main"]}, nil
	}
	h.activate(t, endpointDocument("Busy", automaticEndpoint("/busy", nil), readingNode("look"), respondNode(`{"ok":true}`, 200)))
	router, base := h.endpointServer(t)
	go func() { defer close(over); call(router, base+"/v1/busy") }()
	<-inside
	return func() { close(hold); <-over }
}

// One that is cancelled while it waits for a place does nothing, and is over at once.
func TestAWebhookIsCancelledWhileItWaitsForAPlace(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		h, acts := fastHarness(t, h, engine.FastOptions{}, engine.InlineOptions{Concurrency: 1})
		free := h.takesThePlace(t)
		active := h.activate(t, webhookDocument("Hook", map[string]any{"httpMethod": "POST", "path": "hook"}, acts.node("act")))
		if response := h.deliver(t, active); response.Code != http.StatusOK {
			t.Fatalf("answered %d %s", response.Code, response.Body)
		}
		if _, err := h.runtime.Cancel(context.Background(), h.tenant, h.rows(t, active.ID)[0].ID); err != nil {
			t.Fatal(err)
		}
		record := h.stored(t, active.ID, 1)[0]
		free()
		if record.Status != execution.StatusCancelled || acts.calls.Load() != 0 {
			t.Errorf("it ended as %s and the node ran %d times", record.Status, acts.calls.Load())
		}
	})
}

// A webhook with much input does not wait in memory: the queue has it in the database.
func TestAWebhookWithMuchInputWaitsInTheQueue(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		h, acts := fastHarness(t, h, engine.FastOptions{}, engine.InlineOptions{Concurrency: 1})
		h = h.roomy(t)
		free := h.takesThePlace(t)
		defer free()
		active := h.activate(t, webhookDocument("Hook", map[string]any{"httpMethod": "POST", "path": "hook"}, acts.node("act")))
		for body, queued := range map[string]int{
			`{"text":"` + strings.Repeat("x", 1000) + `"}`:   0,
			`{"text":"` + strings.Repeat("x", 40_000) + `"}`: 1,
			`{"list":[` + strings.Repeat("1,", 5000) + `1]}`: 1,
		} {
			request := httptest.NewRequest(http.MethodPost, h.url(t, active), strings.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			before, began := h.queuedCount(), time.Now()
			h.handler.ServeHTTP(response, request)
			if response.Code != http.StatusOK || h.queuedCount()-before != queued || time.Since(began) > 500*time.Millisecond {
				t.Errorf("%.20s... of %d bytes: answered %d after %s, and %d were queued, want %d", body, len(body), response.Code, time.Since(began), h.queuedCount()-before, queued)
			}
		}
	})
}

func TestAWebhookThatCannotBeStoredIsNotAcknowledged(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, on harness) {
		for _, stores := range []bool{false, true} {
			h, acts := fastHarness(t, newHarnessConfigured(t, on.db, on.tenant, func(deps *engine.ServiceDeps) {
				deps.Executions = &failingStore{GORMExecutionStore: deps.Executions.(*repository.GORMExecutionStore),
					storing: errors.New("no space left"), stores: stores, unreadable: true}
			}), engine.FastOptions{}, engine.InlineOptions{Concurrency: 2})
			active := h.activate(t, webhookDocument(fmt.Sprint("Hook ", stores), map[string]any{"httpMethod": "POST", "path": fmt.Sprint("hook-", stores)}, acts.node("act")))
			for range 3 { // the places of the first two are free again
				if response := h.deliver(t, active); response.Code != http.StatusServiceUnavailable || response.Header().Get("Retry-After") == "" {
					t.Errorf("answered %d %s, want the sender told to come back", response.Code, response.Body)
				}
			}
			// Its row may be there all the same. The sender was told no, so it
			// is taken back.
			eventually(t, "nothing is left of the deliveries", func() bool { return len(h.rows(t, active.ID)) == 0 })
			if executions, _ := h.usage(t); executions != 0 || acts.calls.Load() != 0 {
				t.Errorf("%d runs were counted and the node ran %d times", executions, acts.calls.Load())
			}
		}
	})
}

// A webhook that answers from its run does so from this process as well.
func TestAWebhookAnswersFromItsInlineRun(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		h, acts := fastHarness(t, h, engine.FastOptions{}, engine.InlineOptions{Concurrency: 2})
		for mode, last := range map[string]workflow.Node{"responseNode": respondNode(`{"by":"node"}`, 201), "lastNode": acts.node("last")} {
			acts.do = func(context.Context, workflow.NodeInput) (workflow.NodeOutput, error) {
				return workflow.NodeOutput{{{JSON: map[string]any{"by": "last"}}}}, nil
			}
			active := h.activate(t, webhookDocument("Hook "+mode, map[string]any{"httpMethod": "POST", "path": mode, "responseMode": mode}, last))
			response := h.deliver(t, active)
			want := map[string]string{"responseNode": `{"by":"node"}`, "lastNode": `{"by":"last"}`}[mode]
			if strings.TrimSpace(response.Body.String()) != want || h.queuedCount() != 0 {
				t.Errorf("%s answered %d %s with %d queued, want %s", mode, response.Code, response.Body, h.queuedCount(), want)
			}
			if record := h.stored(t, active.ID, 1)[0]; record.Status != "succeeded" {
				t.Errorf("%s ended as %s", mode, record.Status)
			}
		}
	})
}

// A run that cannot be stored did nothing and says so, also where a node
// carries on past the failure: the caller would hear that all is well while the
// request it asked for was never sent.
func TestARunThatCannotBeStoredIsRefusedWhateverItsNodesMakeOfThat(t *testing.T) {
	h, _ := fastHarness(t, newHarnessWith(t, func(deps *engine.ServiceDeps) {
		deps.Executions = &failingStore{GORMExecutionStore: deps.Executions.(*repository.GORMExecutionStore), storing: errors.New("no space left")}
	}), engine.FastOptions{}, engine.InlineOptions{Concurrency: 4})
	router, base := h.endpointServer(t)
	send := "await this.helpers.httpRequest({ url: 'https://example.test' });"
	for name, code := range map[string]workflow.Node{
		"code that catches it": {Parameters: map[string]any{"jsCode": "try { " + send + " } catch (error) {} return items"}},
		"a node that goes on":  {Parameters: map[string]any{"jsCode": send + " return items"}, Settings: map[string]any{"onError": "continueRegularOutput"}},
		"a node that tries again": {Parameters: map[string]any{"jsCode": "try { " + send + " } catch (error) { throw new Error('mine') } return items"},
			Settings: map[string]any{"retryOnFail": true, "maxTries": 2, "waitBetweenTries": 1}},
	} {
		code.ID, code.Name, code.Type, code.TypeVersion = "code", "code", nodes.JSCodeNodeType, workflow.V(2)
		path := strings.ReplaceAll(name, " ", "-")
		hook := h.activate(t, webhookDocument("Hook "+name, map[string]any{"httpMethod": "POST", "path": path, "responseMode": "responseNode"}, code, respondNode(`{"ok":true}`, 200)))
		last := h.activate(t, webhookDocument("Last "+name, map[string]any{"httpMethod": "POST", "path": path + "-last", "responseMode": "lastNode"}, code))
		h.activate(t, endpointDocument("Endpoint "+name, automaticEndpoint("/"+path, nil), code, respondNode(`{"ok":true}`, 200)))
		for by, response := range map[string]*httptest.ResponseRecorder{
			"a webhook": h.deliver(t, hook), "a last node": h.deliver(t, last), "an endpoint": call(router, base+"/v1/"+path),
		} {
			if response.Code != http.StatusServiceUnavailable || response.Header().Get("Retry-After") == "" {
				t.Errorf("%s, asked for by %s: %d %s, want the caller told to come back", name, by, response.Code, response.Body)
			}
		}
	}
	settled()
	if executions, _ := h.usage(t); executions != 0 {
		t.Errorf("%d runs were counted that were not taken", executions)
	}
}

// slowStore takes its time to store a run, until told otherwise or given up on.
type slowStore struct {
	*repository.GORMExecutionStore
	takes time.Duration
}

func (store *slowStore) StoreRunning(ctx context.Context, records []execution.Record, until time.Time) (map[string]bool, error) {
	select {
	case <-time.After(store.takes):
		return store.GORMExecutionStore.StoreRunning(ctx, records, until)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// What the database takes to store a run is not the workflow's own time.
func TestASlowStoreTakesNothingOfTheWorkflowsTime(t *testing.T) {
	h, acts := fastHarness(t, newHarnessWith(t, func(deps *engine.ServiceDeps) {
		deps.Executions = &slowStore{GORMExecutionStore: deps.Executions.(*repository.GORMExecutionStore), takes: 1300 * time.Millisecond}
	}), engine.FastOptions{}, engine.InlineOptions{Concurrency: 1})
	document := webhookDocument("Hook", map[string]any{"httpMethod": "POST", "path": "hook"}, acts.node("act"))
	document.Settings["executionTimeout"] = 1
	active := h.activate(t, document)
	if response := h.deliver(t, active); response.Code != http.StatusOK {
		t.Fatalf("answered %d %s", response.Code, response.Body)
	}
	if record := h.stored(t, active.ID, 1)[0]; record.Status != execution.StatusSucceeded || acts.calls.Load() != 1 {
		t.Errorf("the run ended as %s after the node ran %d times: %s", record.Status, acts.calls.Load(), record.Error)
	}
}

// Senders do not wait in line for a database that does not answer.
func TestSendersWaitOnceForADatabaseThatHangs(t *testing.T) {
	h, acts := fastHarness(t, newHarnessWith(t, func(deps *engine.ServiceDeps) {
		deps.Executions = &slowStore{GORMExecutionStore: deps.Executions.(*repository.GORMExecutionStore), takes: time.Hour}
	}), engine.FastOptions{}, engine.InlineOptions{Concurrency: 16})
	active := h.activate(t, webhookDocument("Hook", map[string]any{"httpMethod": "POST", "path": "hook"}, acts.node("act")))
	address, began := h.url(t, active), time.Now()
	var group sync.WaitGroup
	for range 6 {
		group.Go(func() {
			if response := h.serve(http.MethodPost, address); response.Code != http.StatusServiceUnavailable {
				t.Errorf("answered %d %s", response.Code, response.Body)
			}
		})
	}
	group.Wait()
	if took := time.Since(began); took > 12*time.Second {
		t.Errorf("the last of 6 senders was answered after %v", took)
	}
	if acts.calls.Load() != 0 {
		t.Errorf("the node ran %d times", acts.calls.Load())
	}
}

// A workflow that was switched off or replaced while its request was on the
// way does not run any more, as the queue does not take it.
func TestAWorkflowSwitchedOffMeanwhileDoesNotAct(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		h, acts := fastHarness(t, h, engine.FastOptions{}, engine.InlineOptions{Concurrency: 4})
		for name, change := range map[string]func(workflow.StoredWorkflow) error{
			"switched off": func(active workflow.StoredWorkflow) error {
				_, err := h.workflows.Deactivate(context.Background(), h.tenant, active.ID)
				return err
			},
			"replaced": func(active workflow.StoredWorkflow) error {
				return h.db.Exec("UPDATE workflows SET active_version_id = 'wfv_other' WHERE id = ?", active.ID).Error
			},
		} {
			for _, accepted := range []bool{true, false} {
				active := h.activate(t, webhookDocument(name, map[string]any{"httpMethod": "POST", "path": fmt.Sprint(name[:4], accepted)}, acts.node("act")))
				url := h.url(t, active)
				binding, err := h.workflows.Resolve(context.Background(), http.MethodPost, url[strings.LastIndex(url, "/")+1:])
				if err != nil {
					t.Fatal(err)
				}
				if err := change(active); err != nil {
					t.Fatal(err)
				}
				run, err := h.runtime.StartInline(context.Background(), binding, engine.Payload{Text: []byte(`{}`)}, accepted)
				if accepted {
					if !errors.Is(err, engine.ErrNotStored) {
						t.Errorf("%s: StartInline() error = %v, want ErrNotStored", name, err)
					}
				} else if err != nil {
					t.Fatal(err)
				} else if <-run.Done(); !run.Refused() {
					t.Errorf("%s: a run went on with %+v", name, run.Record())
				}
				if rows := h.rows(t, active.ID); len(rows) != 0 {
					t.Errorf("%s: it left %+v", name, rows)
				}
			}
		}
		if acts.calls.Load() != 0 {
			t.Errorf("the node ran %d times", acts.calls.Load())
		}
	})
}

// A run that can be seen running is seen to end.
func TestTheEndOfAnAcknowledgedRunIsAnnounced(t *testing.T) {
	h, acts := fastHarness(t, newHarness(t), engine.FastOptions{}, engine.InlineOptions{Concurrency: 2})
	for _, fails := range []bool{false, true} {
		entered, release := make(chan struct{}, 1), make(chan struct{})
		acts.do = func(_ context.Context, input workflow.NodeInput) (workflow.NodeOutput, error) {
			entered <- struct{}{}
			<-release
			if fails {
				return nil, errors.New("no")
			}
			return workflow.NodeOutput{input["main"]}, nil
		}
		active := h.activate(t, webhookDocument(fmt.Sprint("Hook", fails), map[string]any{"httpMethod": "POST", "path": fmt.Sprint("hook", fails)}, acts.node("act")))
		h.deliver(t, active)
		<-entered
		subscription := h.broker.Subscribe(h.tenant.ID, h.rows(t, active.ID)[0].ID, 0)
		close(release)
		want := map[bool]events.Type{false: events.ExecutionCompleted, true: events.ExecutionFailed}[fails]
		deadline := time.After(5 * time.Second)
		for ended := false; !ended; {
			select {
			case event := <-subscription.Events():
				ended = event.Type == want
			case <-deadline:
				t.Fatalf("no %s was announced", want)
			}
		}
		subscription.Close()
	}
}

// A script calls the webhook and asks for its run next. The run is written
// after the answer, and is there all the same when it is asked for.
func TestARunIsInTheHistoryOnceItsAnswerIsRead(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		h, _ = fastHarness(t, h, engine.FastOptions{}, engine.InlineOptions{Concurrency: 4})
		h.reading(t)
		active := h.activate(t, webhookDocument("Hook", map[string]any{"httpMethod": "POST", "path": "hook", "responseMode": "lastNode"}, readingNode("act")))
		listed := func() int {
			h.runtime.CatchUp(context.Background(), h.tenant.ID)
			return len(h.rows(t, active.ID))
		}
		for sent := 1; sent <= 20; sent++ {
			if response := h.deliver(t, active); response.Code != http.StatusOK {
				t.Fatalf("answered %d %s", response.Code, response.Body)
			}
			if got := listed(); got != sent {
				t.Fatalf("after %d answers the history holds %d runs", sent, got)
			}
		}
		// Many at once, each of whose callers asks.
		var senders sync.WaitGroup
		for range 40 {
			senders.Go(func() {
				before := listed()
				h.deliver(t, active)
				if got := listed(); got <= before {
					t.Errorf("the history held %d runs before a call and %d after it", before, got)
				}
			})
		}
		senders.Wait()
		if got := listed(); got != 60 || h.queuedCount() != 0 {
			t.Errorf("the history holds %d of 60 runs, %d passed the queue", got, h.queuedCount())
		}
	})
}

// A run may work on after its answer. Whoever reads the history does not wait
// for that, and finds the runs that have ended.
func TestReadingTheHistoryDoesNotWaitForWorkAfterAnAnswer(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		h, acts := fastHarness(t, h, engine.FastOptions{Concurrency: 4}, engine.InlineOptions{Concurrency: 4})
		release := make(chan struct{})
		acts.do = func(_ context.Context, input workflow.NodeInput) (workflow.NodeOutput, error) {
			<-release
			return workflow.NodeOutput{input["main"]}, nil
		}
		h.reading(t)
		h.activate(t, endpointDocument("Works on", fastEndpoint("/on", nil), respondNode(`{"ok":true}`, 200), acts.node("act")))
		ends := h.activate(t, webhookDocument("Hook", map[string]any{"httpMethod": "POST", "path": "hook", "responseMode": "lastNode"}, readingNode("read")))
		router, base := h.endpointServer(t)
		if response := call(router, base+"/v1/on"); response.Code != http.StatusOK {
			t.Fatalf("answered %d %s", response.Code, response.Body)
		}
		if response := h.deliver(t, ends); response.Code != http.StatusOK {
			t.Fatalf("answered %d %s", response.Code, response.Body)
		}
		began := time.Now()
		h.runtime.CatchUp(context.Background(), h.tenant.ID)
		if took := time.Since(began); took > 400*time.Millisecond {
			t.Errorf("the reader waited %v", took)
		}
		if rows := h.rows(t, ends.ID); len(rows) != 1 {
			t.Errorf("the history holds %d runs, want the one that ended", len(rows))
		}
		close(release)
	})
}

// Whoever reads the history does not wait for a database that is stuck.
func TestReadingTheHistoryDoesNotHangWithTheDatabase(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, on harness) {
		hang := make(chan struct{})
		h, _ := fastHarness(t, newHarnessConfigured(t, on.db, on.tenant, func(deps *engine.ServiceDeps) {
			deps.Executions = &hangingStore{GORMExecutionStore: deps.Executions.(*repository.GORMExecutionStore), until: hang}
		}), engine.FastOptions{}, engine.InlineOptions{Concurrency: 1})
		h.reading(t)
		active := h.activate(t, webhookDocument("Hook", map[string]any{"httpMethod": "POST", "path": "hook", "responseMode": "lastNode"}, readingNode("act")))
		if response := h.deliver(t, active); response.Code != http.StatusOK {
			t.Fatalf("answered %d %s", response.Code, response.Body)
		}
		began := time.Now()
		if _, err := h.runtime.Get(context.Background(), h.tenant, "exec_unknown"); !errors.Is(err, repository.ErrNotFound) {
			t.Errorf("Get() error = %v", err)
		}
		if took := time.Since(began); took > 3*time.Second {
			t.Errorf("the reader waited %v", took)
		}
		close(hang)
		h.stored(t, active.ID, 1)
	})
}

// A run whose sender was answered at once is over when its nodes are, but what
// it did waits in memory for the database. Only so much waits: past that a run
// keeps its place, and the next ones stay in the queue. One that may have had an
// effect always keeps it, for it has that again if the server dies first.
func TestFewAcknowledgedRunsWaitForASlowDatabase(t *testing.T) {
	const places, all, large, most = 3, 40, 64 << 10, 1 << 20
	for name, test := range map[string]struct {
		acts bool
		most int64
	}{"that read": {false, places + most/large}, "that act": {true, places}} {
		t.Run(name, func(t *testing.T) {
			onEachDatabase(t, func(t *testing.T, h harness) {
				hang := make(chan struct{})
				h, driven := fastHarness(t, newHarnessConfigured(t, h.db, h.tenant, func(deps *engine.ServiceDeps) {
					deps.Executions = &hangingStore{GORMExecutionStore: deps.Executions.(*repository.GORMExecutionStore), until: hang}
					deps.Memory = runmemory.New(8*most, false)
				}), engine.FastOptions{}, engine.InlineOptions{Concurrency: places})
				step := driven.node("act")
				if !test.acts {
					driven, step = h.reading(t), readingNode("look")
				}
				driven.do = func(context.Context, workflow.NodeInput) (workflow.NodeOutput, error) {
					return workflow.NodeOutput{{{JSON: map[string]any{"text": strings.Repeat("x", large)}}}}, nil
				}
				active := h.activate(t, webhookDocument("Hook", map[string]any{"httpMethod": "POST", "path": "hook", "responseMode": "immediate"}, step))
				for delivery := range all {
					if response := h.deliver(t, active); response.Code != http.StatusOK {
						t.Fatalf("delivery %d was answered %d %s", delivery+1, response.Code, response.Body)
					}
				}
				settled()
				if ran := driven.calls.Load(); ran == 0 || ran > test.most {
					t.Errorf("%d of %d runs were made while none could be written, want at most %d", ran, all, test.most)
				}
				close(hang)
				for _, record := range h.stored(t, active.ID, all) {
					if record.Status != "succeeded" || len(record.NodeRuns) != 2 {
						t.Errorf("run %s ended as %s with %d steps", record.ID, record.Status, len(record.NodeRuns))
					}
				}
				if ran := driven.calls.Load(); ran != all {
					t.Errorf("the node ran %d times for %d deliveries", ran, all)
				}
			})
		})
	}
}

type hangingStore struct {
	*repository.GORMExecutionStore
	until chan struct{}
}

func (store *hangingStore) RecordFinished(ctx context.Context, runs []repository.FinishedRun) error {
	<-store.until
	return store.GORMExecutionStore.RecordFinished(ctx, runs)
}

// UpdateRuntime is how a worker stores the end of a run it took from the queue.
// The database is stuck for that one too.
func (store *hangingStore) UpdateRuntime(ctx context.Context, tenant repository.TenantScope, record execution.Record) (execution.Record, error) {
	<-store.until
	return store.GORMExecutionStore.UpdateRuntime(ctx, tenant, record)
}
