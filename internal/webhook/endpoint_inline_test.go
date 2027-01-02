package webhook_test

import (
	"context"
	"errors"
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
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/shutdown"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const readingNodeType = "test.reads"

// reading adds a node that promises to change nothing. The step node makes no
// such promise.
func (h harness) reading(t *testing.T) *step {
	t.Helper()
	driven := &step{do: func(_ context.Context, input workflow.NodeInput) (workflow.NodeOutput, error) {
		return workflow.NodeOutput{input["main"]}, nil
	}}
	main := []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}}
	if err := h.registry.Register(node.Definition{
		Type: readingNodeType, Version: workflow.V(1), DisplayName: "Reads", Category: "Test",
		Group: []node.NodeGroup{node.GroupTransform}, Inputs: main, Outputs: main, ExecutorID: readingNodeType,
		Harmless: func(map[string]any) bool { return true },
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.executors.Register(readingNodeType, engine.ExecutorFunc(func(ctx context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
		driven.calls.Add(1)
		return driven.do(ctx, input)
	})); err != nil {
		t.Fatal(err)
	}
	return driven
}

func readingNode(id string) workflow.Node {
	return workflow.Node{ID: id, Name: id, Type: readingNodeType, TypeVersion: workflow.V(1)}
}

func automaticEndpoint(path string, more map[string]any) map[string]any {
	parameters := fastEndpoint(path, more)
	withExecution(parameters, "automatic")
	return parameters
}

type storedRow struct {
	ID, Status, LeaseOwner string
	LeaseExpiresAt         *time.Time
}

// rows is what the database holds of a workflow's runs at this moment.
func (h harness) rows(t *testing.T, workflowID string) []storedRow {
	t.Helper()
	var rows []storedRow
	if err := h.db.Raw(`SELECT id, status, lease_owner, lease_expires_at FROM executions WHERE workflow_id = ? ORDER BY started_at`, workflowID).Scan(&rows).Error; err != nil {
		t.Error(err)
	}
	return rows
}

func eventually(t *testing.T, what string, reached func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !reached(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("never happened: %s", what)
		}
	}
}

// The promise of the inline path: whatever a crash would lose has had no
// effect. A run is a row, held under a lease, before the first node that may
// do something, and is not one while it only reads.
func TestAnInlineRunIsStoredBeforeItsFirstEffect(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		reads := h.reading(t)
		h, acts := fastHarness(t, h, engine.FastOptions{}, engine.InlineOptions{Concurrency: 4})
		active := h.activate(t, endpointDocument("Order", automaticEndpoint("/order", nil),
			readingNode("look"), acts.node("act"), readingNode("look again"), respondNode(`{"ok":true}`, 200)))
		var before, during []storedRow
		reads.do = func(_ context.Context, input workflow.NodeInput) (workflow.NodeOutput, error) {
			if reads.calls.Load() == 1 {
				before = h.rows(t, active.ID)
			}
			return workflow.NodeOutput{input["main"]}, nil
		}
		acts.do = func(_ context.Context, input workflow.NodeInput) (workflow.NodeOutput, error) {
			during = h.rows(t, active.ID)
			return workflow.NodeOutput{input["main"]}, nil
		}
		router, base := h.endpointServer(t)
		queued := h.queuedCount()
		if response := call(router, base+"/v1/order"); response.Code != http.StatusOK {
			t.Fatalf("status = %d %s", response.Code, response.Body)
		}
		if len(before) != 0 {
			t.Errorf("while it only read, the run was stored: %+v", before)
		}
		if len(during) != 1 || during[0].Status != "running" || during[0].LeaseOwner == "" ||
			during[0].LeaseExpiresAt == nil || time.Until(*during[0].LeaseExpiresAt) < 20*time.Second {
			t.Errorf("when a node acted the run was stored as %+v, want running under a lease", during)
		}
		record := h.stored(t, active.ID, 1)[0]
		if record.Status != execution.StatusSucceeded || len(record.NodeRuns) != 5 {
			t.Errorf("the run ended as %s with %d steps", record.Status, len(record.NodeRuns))
		}
		if rows := h.rows(t, active.ID); rows[0].LeaseOwner != "" || rows[0].LeaseExpiresAt != nil || (len(during) == 1 && rows[0].ID != during[0].ID) {
			t.Errorf("the ended run is %+v, want the same row with no lease", rows[0])
		}
		if h.queuedCount() != queued {
			t.Error("the run passed the queue")
		}
	})
}

// A run that cannot be stored must not act, and says so.
func TestAnInlineRunThatCannotBeStoredDoesNotAct(t *testing.T) {
	h, acts := fastHarness(t, newHarnessWith(t, func(deps *engine.ServiceDeps) {
		deps.Executions = &failingStore{GORMExecutionStore: deps.Executions.(*repository.GORMExecutionStore), storing: errors.New("no space left")}
	}), engine.FastOptions{}, engine.InlineOptions{Concurrency: 4})
	active := h.activate(t, endpointDocument("Order", automaticEndpoint("/order", nil), acts.node("act"), respondNode(`{"ok":true}`, 200)))
	router, base := h.endpointServer(t)
	if response := call(router, base+"/v1/order"); response.Code != http.StatusServiceUnavailable || response.Header().Get("Retry-After") == "" {
		t.Errorf("status = %d %s, want the caller told to come back", response.Code, response.Body)
	}
	if acts.calls.Load() != 0 {
		t.Error("the node acted although a crash would have forgotten the run")
	}
	settled()
	if rows := h.rows(t, active.ID); len(rows) != 0 {
		t.Errorf("a request that was not taken left %+v", rows)
	}
}

// The answer to a write can be lost after the write was done. The run has a
// row then. Found, the run goes on; not found, its caller is told that it was
// not taken, and the row must not be executed later nor stay.
func TestAnInlineRunWhoseStoringWentUnconfirmedIsNotRunLater(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		for name, unreadable := range map[string]bool{"and is found": false, "and cannot be looked up": true} {
			t.Run(name, func(t *testing.T) {
				h := newHarnessConfigured(t, h.db, h.tenant, func(deps *engine.ServiceDeps) {
					deps.Executions = &failingStore{GORMExecutionStore: deps.Executions.(*repository.GORMExecutionStore),
						storing: errors.New("connection reset"), stores: true, unreadable: unreadable}
				})
				h, acts := fastHarness(t, h, engine.FastOptions{}, engine.InlineOptions{Concurrency: 4})
				active := h.activate(t, endpointDocument("Order "+name, automaticEndpoint("/order", nil), acts.node("act"), respondNode(`{"ok":true}`, 200)))
				router, base := h.endpointServer(t)
				status, calls := http.StatusOK, int64(1)
				if unreadable {
					status, calls = http.StatusServiceUnavailable, 0
				}
				if response := call(router, base+"/v1/order"); response.Code != status {
					t.Errorf("status = %d %s, want %d", response.Code, response.Body, status)
				}
				eventually(t, "the run is settled", func() bool {
					rows := h.rows(t, active.ID)
					if unreadable {
						return len(rows) == 0
					}
					return len(rows) == 1 && rows[0].Status == "succeeded" && rows[0].LeaseOwner == ""
				})
				if acts.calls.Load() != calls {
					t.Errorf("the node ran %d times, want %d", acts.calls.Load(), calls)
				}
				if _, err := h.workflows.Deactivate(context.Background(), h.tenant, active.ID); err != nil {
					t.Fatal(err)
				}
			})
		}
	})
}

// failingStore refuses to store a running run, or to write the outcome of one.
type failingStore struct {
	*repository.GORMExecutionStore
	storing   error
	finishing error
	// stores has a run stored although storing is reported, and unreadable
	// keeps that from being looked up.
	stores, unreadable bool
}

func (store *failingStore) HeldRunning(ctx context.Context, owner string, ids []string) (map[string]bool, error) {
	if store.unreadable {
		return nil, errors.New("connection reset")
	}
	return store.GORMExecutionStore.HeldRunning(ctx, owner, ids)
}

func (store *failingStore) StoreRunning(ctx context.Context, records []execution.Record, until time.Time) (map[string]bool, error) {
	if store.stores {
		if outdated, err := store.GORMExecutionStore.StoreRunning(ctx, records, until); err != nil {
			return outdated, err
		}
	}
	if store.storing != nil {
		return nil, store.storing
	}
	return store.GORMExecutionStore.StoreRunning(ctx, records, until)
}

func (store *failingStore) RecordFinished(ctx context.Context, runs []repository.FinishedRun) error {
	if store.finishing != nil {
		return store.finishing
	}
	return store.GORMExecutionStore.RecordFinished(ctx, runs)
}

// An outcome the database refuses must not leave the run to be claimed and
// executed a second time.
func TestAnInlineRunWhoseOutcomeIsRefusedIsNotRunAgain(t *testing.T) {
	h, acts := fastHarness(t, newHarnessWith(t, func(deps *engine.ServiceDeps) {
		deps.Executions = &failingStore{GORMExecutionStore: deps.Executions.(*repository.GORMExecutionStore), finishing: errors.New("value out of range")}
	}), engine.FastOptions{}, engine.InlineOptions{Concurrency: 4})
	active := h.activate(t, endpointDocument("Order", automaticEndpoint("/order", nil), acts.node("act"), respondNode(`{"ok":true}`, 200)))
	router, base := h.endpointServer(t)
	if response := call(router, base+"/v1/order"); response.Code != http.StatusOK {
		t.Errorf("status = %d %s", response.Code, response.Body)
	}
	eventually(t, "the run is settled", func() bool {
		rows := h.rows(t, active.ID)
		return len(rows) == 1 && rows[0].Status == "failed" && rows[0].LeaseOwner == ""
	})
	if acts.calls.Load() != 1 {
		t.Errorf("the node ran %d times", acts.calls.Load())
	}
}

// A caller that has its answer does not ask again, so what is still to be done
// after the answer may not be lost.
func TestAnInlineRunIsStoredBeforeAnAnswerThatLeavesWork(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		h, acts := fastHarness(t, h, engine.FastOptions{}, engine.InlineOptions{Concurrency: 4})
		entered, release := make(chan struct{}, 1), make(chan struct{})
		var once sync.Once
		defer once.Do(func() { close(release) })
		acts.do = func(_ context.Context, input workflow.NodeInput) (workflow.NodeOutput, error) {
			entered <- struct{}{}
			<-release
			return workflow.NodeOutput{input["main"]}, nil
		}
		active := h.activate(t, endpointDocument("Later", automaticEndpoint("/later", nil), respondNode(`{"ok":true}`, 200), acts.node("act")))
		router, base := h.endpointServer(t)
		if response := call(router, base+"/v1/later"); response.Code != http.StatusOK {
			t.Fatalf("status = %d %s", response.Code, response.Body)
		}
		if rows := h.rows(t, active.ID); len(rows) != 1 || rows[0].Status != "running" {
			t.Errorf("when the caller had its answer the run was %+v, want it stored", rows)
		}
		<-entered
		once.Do(func() { close(release) })
		if record := h.stored(t, active.ID, 1)[0]; record.Status != execution.StatusSucceeded || len(record.NodeRuns) != 3 {
			t.Errorf("the run ended as %s with %d steps", record.Status, len(record.NodeRuns))
		}
	})
}

// servingStore is that of a process that has served for a while. One that has just
// started takes no run over at first.
type servingStore struct {
	*repository.GORMExecutionStore
}

func (servingStore) ServeWorkers(time.Duration) {}

func serving(deps *engine.ServiceDeps) {
	deps.Executions = servingStore{deps.Executions.(*repository.GORMExecutionStore)}
}

// A crash, seen from the database: the lease runs out, a worker takes the run
// over and executes it again. The process that had it, should it still be
// there, stops, and what it did does not overwrite what the worker wrote.
func TestAnInlineRunWhoseLeaseIsLostIsTakenOver(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		h, acts := fastHarness(t, newHarnessConfigured(t, h.db, h.tenant, serving), engine.FastOptions{}, engine.InlineOptions{Concurrency: 4})
		stopped := make(chan struct{})
		acts.do = func(ctx context.Context, input workflow.NodeInput) (workflow.NodeOutput, error) {
			if acts.calls.Load() == 1 {
				<-ctx.Done()
				close(stopped)
				return nil, ctx.Err()
			}
			return workflow.NodeOutput{input["main"]}, nil
		}
		active := h.activate(t, endpointDocument("Lost", automaticEndpoint("/lost", nil), acts.node("act"), respondNode(`{"ok":true}`, 200)))
		router, base := h.endpointServer(t)
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() { done <- call(router, base+"/v1/lost") }()
		eventually(t, "the node is reached", func() bool { return acts.calls.Load() == 1 })
		if err := h.db.Exec(`UPDATE executions SET lease_expires_at = ? WHERE workflow_id = ?`, time.Now().Add(-time.Minute).UTC(), active.ID).Error; err != nil {
			t.Fatal(err)
		}
		eventually(t, "a worker finishes it", func() bool {
			rows := h.rows(t, active.ID)
			return len(rows) == 1 && rows[0].Status == "succeeded"
		})
		select {
		case <-stopped:
		case <-time.After(10 * time.Second):
			t.Fatal("the first process went on with a run it had lost")
		}
		<-done
		settled()
		record := h.stored(t, active.ID, 1)[0]
		if record.Status != execution.StatusSucceeded || acts.calls.Load() != 2 {
			t.Errorf("the run is %s after %d attempts at the node, want succeeded after 2", record.Status, acts.calls.Load())
		}
		if executions, _ := h.usage(t); executions != 1 {
			t.Errorf("usage = %d runs, want 1", executions)
		}
	})
}

// A process that lost its run may still finish it. What it has to say about it
// no longer counts: not to the caller, not to the error workflow, and not to
// what the workflow remembers.
func TestWhatALostInlineRunEndsWithDoesNotCount(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		for _, fails := range []bool{false, true} {
			t.Run(fmt.Sprintf("the lost run fails=%v", fails), func(t *testing.T) {
				h := newHarnessConfigured(t, h.db, h.tenant, func(deps *engine.ServiceDeps) {
					deps.PollInterval = time.Minute
					serving(deps)
				})
				h, acts := fastHarness(t, h, engine.FastOptions{}, engine.InlineOptions{Concurrency: 4})
				alert, err := h.workflows.SaveDraft(context.Background(), h.tenant, workflow.Document{
					SchemaVersion: workflow.CurrentSchemaVersion, Name: "Alert", Settings: map[string]any{}, Connections: []workflow.Connection{},
					Nodes: []workflow.Node{{ID: "e", Name: "e", Type: "kilasflow.errorTrigger", TypeVersion: workflow.V(1)}},
				})
				if err != nil {
					t.Fatal(err)
				}
				path := fmt.Sprintf("/lost-%v", fails)
				var id string
				acts.do = func(ctx context.Context, input workflow.NodeInput) (workflow.NodeOutput, error) {
					if acts.calls.Load() == 1 {
						if err := h.db.Exec(`UPDATE executions SET lease_owner = 'another', lease_expires_at = ? WHERE workflow_id = ?`,
							time.Now().Add(-time.Minute).UTC(), id).Error; err != nil {
							t.Error(err)
						}
						h.runtime.Wake()
						for deadline := time.Now().Add(5 * time.Second); acts.calls.Load() < 2 && time.Now().Before(deadline); {
							time.Sleep(time.Millisecond)
						}
						if fails {
							return nil, errors.New("the lost run failed")
						}
						return workflow.NodeOutput{{{JSON: map[string]any{"by": "the lost run"}}}}, nil
					}
					time.Sleep(200 * time.Millisecond)
					return workflow.NodeOutput{{{JSON: map[string]any{"by": "the worker"}}}}, nil
				}
				document := endpointDocument("Lost", automaticEndpoint(path, map[string]any{"responseMode": "lastNode"}), acts.node("act"))
				document.Settings = map[string]any{"errorWorkflow": alert.ID}
				id = h.activate(t, document).ID
				router, base := h.endpointServer(t)
				if response := call(router, base+"/v1"+path); response.Code != http.StatusOK || strings.TrimSpace(response.Body.String()) != `{"by":"the worker"}` {
					t.Errorf("the caller got %d %s, want what the worker ended with", response.Code, response.Body)
				}
				settled()
				if rows := h.rows(t, id); len(rows) != 1 || rows[0].Status != "succeeded" {
					t.Errorf("the run is %+v", rows)
				}
				if rows := h.rows(t, alert.ID); len(rows) != 0 {
					t.Errorf("the error workflow ran for a run that succeeded: %+v", rows)
				}
			})
		}
	})
}

// With no place left the run waits in the queue, where it is not lost, and its
// caller gets its answer.
func TestAnInlineRunWithNoPlaceIsQueued(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		h, acts := fastHarness(t, h, engine.FastOptions{}, engine.InlineOptions{Concurrency: 1, Wait: 20 * time.Millisecond})
		var running, most atomic.Int64
		acts.do = func(_ context.Context, input workflow.NodeInput) (workflow.NodeOutput, error) {
			most.Store(max(most.Load(), running.Add(1)))
			time.Sleep(60 * time.Millisecond)
			running.Add(-1)
			return workflow.NodeOutput{input["main"]}, nil
		}
		active := h.activate(t, endpointDocument("Busy", automaticEndpoint("/busy", nil), acts.node("act"), respondNode(`{"ok":true}`, 200)))
		router, base := h.endpointServer(t)
		var group sync.WaitGroup
		const callers = 5
		for range callers {
			group.Go(func() {
				if response := call(router, base+"/v1/busy"); response.Code != http.StatusOK || response.Body.String() != `{"ok":true}` {
					t.Errorf("status = %d %s", response.Code, response.Body)
				}
			})
		}
		group.Wait()
		if h.queuedCount() == 0 {
			t.Error("nothing was queued although only one run has a place")
		}
		if most.Load() != 1 {
			t.Errorf("%d runs went on at once in a process that has one place", most.Load())
		}
		for _, record := range h.stored(t, active.ID, callers) {
			if record.Status != execution.StatusSucceeded {
				t.Errorf("run %s = %s", record.ID, record.Status)
			}
		}
		if acts.calls.Load() != callers {
			t.Errorf("the node ran %d times for %d requests", acts.calls.Load(), callers)
		}
	})
}

// What the queue has to see passes it: a tenant with a cap on its runs, a
// workflow that may wait, and a delivery that names itself.
func TestRunsTheQueueHasToSeeAreNotInline(t *testing.T) {
	queues := func(t *testing.T, limit int, document workflow.Document, target string, header http.Header) {
		t.Helper()
		h, _ := fastHarness(t, newHarness(t), engine.FastOptions{}, engine.InlineOptions{
			Concurrency: 4, TenantConcurrency: func(context.Context, string) int { return limit },
		})
		h.activate(t, document)
		router, base := h.endpointServer(t)
		request := httptest.NewRequest(http.MethodGet, base+target, nil)
		for name, values := range header {
			request.Header[name] = values
		}
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != http.StatusOK || h.queuedCount() != 1 {
			t.Errorf("answered %d %s with %d queued, want 200 through the queue", response.Code, response.Body, h.queuedCount())
		}
	}
	plain := func() workflow.Document {
		return endpointDocument("Plain", automaticEndpoint("/plain", nil), respondNode(`{"ok":true}`, 200))
	}
	t.Run("a tenant with a cap", func(t *testing.T) { queues(t, 3, plain(), "/v1/plain", nil) })
	t.Run("a delivery with an ID", func(t *testing.T) {
		document := endpointDocument("Named", automaticEndpoint("/plain", map[string]any{"deliveryIdHeader": "Idempotency-Key"}), respondNode(`{"ok":true}`, 200))
		queues(t, 0, document, "/v1/plain", http.Header{"Idempotency-Key": {"order-7"}})
	})
	t.Run("a workflow that may wait", func(t *testing.T) {
		document := endpointDocument("Waits", automaticEndpoint("/plain", nil), respondNode(`{"ok":true}`, 200),
			workflow.Node{ID: "wait", Name: "Wait", Type: "kilasflow.wait", TypeVersion: workflow.V(1), Parameters: map[string]any{"amount": 1, "unit": "seconds"}})
		queues(t, 0, document, "/v1/plain", nil)
	})
}

// A workflow that waits where nothing said it would, as one whose node reads
// what to do from an expression, is parked and goes on like any other.
func TestAnInlineRunThatWaitsAfterAllIsParked(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		reads := h.reading(t)
		h, acts := fastHarness(t, h, engine.FastOptions{}, engine.InlineOptions{Concurrency: 4})
		acts.do = func(_ context.Context, input workflow.NodeInput) (workflow.NodeOutput, error) {
			// Long enough to be seen waiting on a busy machine.
			return nil, &engine.SuspendError{Mode: engine.WaitModeInterval, ExpiresAt: time.Now().Add(time.Second)}
		}
		active := h.activate(t, endpointDocument("Waits after all", automaticEndpoint("/waits", nil),
			readingNode("look"), acts.node("wait"), respondNode(`{"ok":true}`, 200)))
		router, base := h.endpointServer(t)
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() { done <- call(router, base+"/v1/waits") }()
		eventually(t, "the run waits", func() bool {
			rows := h.rows(t, active.ID)
			return len(rows) == 1 && rows[0].Status == "waiting" && rows[0].LeaseOwner == ""
		})
		eventually(t, "the wait is over and the run with it", func() bool {
			if _, err := h.runtime.SweepWaits(context.Background()); err != nil {
				t.Fatal(err)
			}
			return h.rows(t, active.ID)[0].Status == "succeeded"
		})
		if response := <-done; response.Code != http.StatusOK || response.Body.String() != `{"ok":true}` {
			t.Errorf("the caller got %d %s, want the answer from after the wait", response.Code, response.Body)
		}
		record := h.stored(t, active.ID, 1)[0]
		if record.Status != execution.StatusSucceeded || len(record.NodeRuns) != 4 || reads.calls.Load() != 1 {
			t.Errorf("the run ended as %s with %d steps, the first done %d times", record.Status, len(record.NodeRuns), reads.calls.Load())
		}
	})
}

// A run that takes longer can be followed and cancelled like any other, also
// from another process.
func TestALongInlineRunIsShownAndCanBeCancelled(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		reads := h.reading(t)
		h, _ = fastHarness(t, h, engine.FastOptions{}, engine.InlineOptions{Concurrency: 4})
		for index, cancel := range map[string]func(id string) error{
			"here": func(id string) error {
				_, err := h.runtime.Cancel(context.Background(), h.tenant, id)
				return err
			},
			"elsewhere": func(id string) error {
				return h.db.Exec(`UPDATE executions SET status = 'cancelling' WHERE id = ?`, id).Error
			},
		} {
			t.Run(index, func(t *testing.T) {
				reads.calls.Store(0)
				reads.do = func(ctx context.Context, input workflow.NodeInput) (workflow.NodeOutput, error) {
					if reads.calls.Load() == 1 {
						return workflow.NodeOutput{input["main"]}, nil
					}
					<-ctx.Done()
					return nil, ctx.Err()
				}
				active := h.activate(t, endpointDocument("Long "+index, automaticEndpoint("/long-"+index, nil),
					readingNode("quick"), readingNode("slow"), respondNode(`{"ok":true}`, 200)))
				router, base := h.endpointServer(t)
				done := make(chan *httptest.ResponseRecorder, 1)
				go func() { done <- call(router, base+"/v1/long-"+index) }()
				store := repository.NewExecutionStore(h.db.DB)
				var shown execution.Record
				eventually(t, "the run and its first steps are shown", func() bool {
					rows := h.rows(t, active.ID)
					if len(rows) == 0 {
						return false
					}
					record, err := store.Get(context.Background(), h.tenant, rows[0].ID)
					shown = record
					return err == nil && record.Status == execution.StatusRunning && len(record.NodeRuns) >= 2
				})
				if err := cancel(shown.ID); err != nil {
					t.Fatal(err)
				}
				<-done
				if record := h.stored(t, active.ID, 1)[0]; record.Status != execution.StatusCancelled || len(record.NodeRuns) < 2 {
					t.Errorf("the run ended as %s with %d steps, want cancelled with those it took", record.Status, len(record.NodeRuns))
				}
			})
		}
	})
}

// A stop waits for the runs under way, answers their callers and writes how
// they ended; past its window they are cancelled, which is written too.
func TestInlineRunsAcrossAStop(t *testing.T) {
	for _, stuck := range []bool{false, true} {
		t.Run(fmt.Sprintf("stuck=%v", stuck), func(t *testing.T) {
			onEachDatabase(t, func(t *testing.T, h harness) {
				h, acts := fastHarness(t, h, engine.FastOptions{}, engine.InlineOptions{Concurrency: 4})
				entered, release := make(chan struct{}, 1), make(chan struct{})
				acts.do = func(ctx context.Context, input workflow.NodeInput) (workflow.NodeOutput, error) {
					entered <- struct{}{}
					select {
					case <-release:
						return workflow.NodeOutput{input["main"]}, nil
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}
				active := h.activate(t, endpointDocument("Stopping", automaticEndpoint("/stopping", nil), acts.node("act"), respondNode(`{"ok":true}`, 200)))
				router, base := h.endpointServer(t)
				stopping, stop := context.WithCancelCause(context.Background())
				server := httptest.NewServer(shutdown.Release(stopping, router))
				defer server.Close()
				get := func() (int, string) {
					response, err := http.Get(server.URL + base + "/v1/stopping")
					if err != nil {
						return 0, err.Error()
					}
					defer response.Body.Close()
					body, _ := io.ReadAll(response.Body)
					return response.StatusCode, string(body)
				}
				held := make(chan int, 1)
				go func() { status, _ := get(); held <- status }()
				<-entered
				window, want, ended := 10*time.Second, http.StatusOK, "succeeded"
				if stuck {
					window, want, ended = 700*time.Millisecond, http.StatusServiceUnavailable, "cancelled"
				}
				stop(shutdown.Cause(time.Now(), window))
				drained := make(chan error, 1)
				go func() {
					bounded, cancel := context.WithTimeout(context.Background(), window)
					defer cancel()
					drained <- h.runtime.Drain(bounded)
				}()
				if !stuck {
					if status, body := get(); status != http.StatusServiceUnavailable {
						t.Errorf("a request after the signal got %d %s, want 503", status, body)
					}
					close(release)
				}
				if status := <-held; status != want {
					t.Errorf("the held request got %d, want %d", status, want)
				}
				if err := <-drained; err != nil {
					t.Errorf("Drain() error = %v", err)
				}
				// No waiting: Drain has returned.
				if rows := h.rows(t, active.ID); len(rows) != 1 || rows[0].Status != ended || rows[0].LeaseOwner != "" {
					t.Errorf("after Drain the runs are %+v, want one that %s", rows, ended)
				}
			})
		})
	}
}

// A change made in this process holds from the next request on: nobody chose
// to have it later.
func TestAChangeTakesEffectWithTheNextInlineRun(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		var changes freshcache.Changes
		if err := repository.WatchConfiguration(h.db.DB, changes.Changed); err != nil {
			t.Fatal(err)
		}
		h, _ = fastHarness(t, h, engine.FastOptions{}, engine.InlineOptions{Concurrency: 4, Changes: &changes})
		router, base := h.followingEndpointServer(t, &changes)
		document := endpointDocument("Changing", automaticEndpoint("/changing", nil), respondNode(`{"is":0}`, 200))
		id := h.activate(t, document).ID
		for version := range 5 {
			document.ID, document.Nodes[1] = id, respondNode(fmt.Sprintf(`{"is":%d}`, version), 200)
			h.activate(t, document)
			for range 3 {
				if response := call(router, base+"/v1/changing"); response.Body.String() != fmt.Sprintf(`{"is":%d}`, version) {
					t.Fatalf("version %d answered %d %s", version, response.Code, response.Body)
				}
			}
		}
		if h.queuedCount() != 0 {
			t.Errorf("%d runs were queued", h.queuedCount())
		}
		if _, err := h.workflows.Deactivate(context.Background(), h.tenant, id); err != nil {
			t.Fatal(err)
		}
		if response := call(router, base+"/v1/changing"); response.Code != http.StatusNotFound {
			t.Errorf("deactivated, it answered %d %s", response.Code, response.Body)
		}
	})
}

// What an answer leaves to be done must outlive a crash, also when nobody can
// say beforehand that there is anything: a step may fail, which starts the
// error workflow, and Code may build the name of a helper as it runs.
func TestAnInlineRunIsStoredBeforeAnAnswerThatMayLeaveWork(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		h, _ = fastHarness(t, h, engine.FastOptions{}, engine.InlineOptions{Concurrency: 8})
		read := h.reading(t)
		// Holds the run where it is after its answer.
		hold := make(chan struct{})
		read.do = func(_ context.Context, input workflow.NodeInput) (workflow.NodeOutput, error) {
			<-hold
			return workflow.NodeOutput{input["main"]}, nil
		}
		defer close(hold)
		router, base := h.endpointServer(t)
		for index, test := range []struct {
			name   string
			after  []workflow.Node
			alerts bool
			stored bool
		}{
			{name: "nothing", stored: false},
			{name: "a step that changes nothing", after: []workflow.Node{readingNode("read")}, stored: false},
			{name: "a step whose failure is reported", after: []workflow.Node{readingNode("read")}, alerts: true, stored: true},
			{name: "a stop whose failure is reported", after: []workflow.Node{readingNode("read"), {ID: "stop", Name: "stop", Type: nodes.StopAndErrorNodeType, TypeVersion: workflow.V(1), Parameters: map[string]any{"errorMessage": "no"}}}, alerts: true, stored: true},
			{name: "code", after: []workflow.Node{readingNode("read"), {ID: "code", Name: "code", Type: nodes.JSCodeNodeType, TypeVersion: workflow.V(2), Parameters: map[string]any{"jsCode": "await this['help' + 'ers'].httpRequest({ url: 'https://example.test' }); return items"}}}, stored: true},
		} {
			path := fmt.Sprintf("/later-%d", index)
			document := endpointDocument("Later "+test.name, automaticEndpoint(path, nil), append([]workflow.Node{respondNode(`{"ok":true}`, 200)}, test.after...)...)
			if test.alerts {
				document.Settings = map[string]any{"errorWorkflow": "wf_somewhere"}
			}
			active := h.activate(t, document)
			if response := call(router, base+"/v1"+path); response.Code != http.StatusOK {
				t.Fatalf("%s: status = %d %s", test.name, response.Code, response.Body)
			}
			if len(test.after) == 0 {
				continue
			}
			if rows := h.rows(t, active.ID); (len(rows) == 1) != test.stored {
				t.Errorf("an answer before %s: %d rows when the caller had it, want it stored: %v", test.name, len(rows), test.stored)
			}
		}
	})
}

// A caller that is told of a failure may leave the rest to the error workflow,
// so the failure is written by then.
func TestAReportedFailureIsStoredBeforeItsAnswer(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		h, _ = fastHarness(t, h, engine.FastOptions{}, engine.InlineOptions{Concurrency: 2})
		read := h.reading(t)
		read.do = func(context.Context, workflow.NodeInput) (workflow.NodeOutput, error) { return nil, errors.New("no") }
		document := endpointDocument("Fails", automaticEndpoint("/fails", nil), readingNode("read"), respondNode(`{"ok":true}`, 200))
		document.Settings = map[string]any{"errorWorkflow": "wf_somewhere"}
		active := h.activate(t, document)
		router, base := h.endpointServer(t)
		for asked := 1; asked <= 5; asked++ {
			if response := call(router, base+"/v1/fails"); response.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d %s", response.Code, response.Body)
			}
			if rows := h.rows(t, active.ID); len(rows) != asked || rows[0].Status != "failed" {
				t.Fatalf("%d rows after %d failures", len(rows), asked)
			}
		}
	})
}

// fullStore takes no writes of a run that goes on while it is full, and answers reads.
type fullStore struct {
	*repository.GORMExecutionStore
	full atomic.Bool
}

type noRoom struct{ error }

func (noRoom) Code() int { return 13 }

func (store *fullStore) CreateNodeRuns(ctx context.Context, tenant repository.TenantScope, runs []execution.NodeRun) ([]execution.NodeRun, error) {
	if store.full.Load() {
		return nil, noRoom{errors.New("database or disk is full")}
	}
	return store.GORMExecutionStore.CreateNodeRuns(ctx, tenant, runs)
}

func (store *fullStore) UpdateRuntime(ctx context.Context, tenant repository.TenantScope, record execution.Record) (execution.Record, error) {
	if store.full.Load() {
		return execution.Record{}, noRoom{errors.New("database or disk is full")}
	}
	return store.GORMExecutionStore.UpdateRuntime(ctx, tenant, record)
}

// A run that has done everything waits for a database without room and is written then.
// Requests that need no writing are answered meanwhile, on a server with one place too.
func TestAnInlineRunThatIsOverWaitsForRoomWithoutItsPlace(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		store := &fullStore{}
		h, acts := fastHarness(t, newHarnessConfigured(t, h.db, h.tenant, func(deps *engine.ServiceDeps) {
			store.GORMExecutionStore = deps.Executions.(*repository.GORMExecutionStore)
			deps.Executions = store
		}), engine.FastOptions{}, engine.InlineOptions{Concurrency: 1})
		h.reading(t)
		acts.do = func(_ context.Context, input workflow.NodeInput) (workflow.NodeOutput, error) {
			// Long enough to be shown, after which it is written as a worker's run is.
			time.Sleep(1200 * time.Millisecond)
			store.full.Store(true)
			return workflow.NodeOutput{input["main"]}, nil
		}
		slow := h.activate(t, endpointDocument("Slow", automaticEndpoint("/slow", nil), acts.node("act"), respondNode(`{"ok":true}`, 200)))
		h.activate(t, endpointDocument("Quick", automaticEndpoint("/quick", nil), readingNode("look"), respondNode(`{"ok":true}`, 200)))
		router, base := h.endpointServer(t)
		if response := call(router, base+"/v1/slow"); response.Code != http.StatusOK {
			t.Fatalf("status = %d %s", response.Code, response.Body)
		}
		eventually(t, "the place is free", func() bool { return call(router, base+"/v1/quick").Code == http.StatusOK })
		if row := h.rows(t, slow.ID)[0]; row.Status != "running" || row.LeaseOwner == "" {
			t.Errorf("without room the run is %q of %q, want it still running", row.Status, row.LeaseOwner)
		}
		store.full.Store(false)
		eventually(t, "the run is written", func() bool {
			row := h.rows(t, slow.ID)[0]
			return row.Status == "succeeded" && row.LeaseOwner == ""
		})
		if acts.calls.Load() != 1 {
			t.Errorf("the node ran %d times", acts.calls.Load())
		}
	})
}

// Only so many runs wait like that. Each holds its data, and the next ones would end
// and wait too for as long as the database has no room.
func TestFewRunsWaitForADatabaseWithoutRoom(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		store := &fullStore{}
		h, acts := fastHarness(t, newHarnessConfigured(t, h.db, h.tenant, func(deps *engine.ServiceDeps) {
			store.GORMExecutionStore = deps.Executions.(*repository.GORMExecutionStore)
			deps.Executions = store
		}), engine.FastOptions{}, engine.InlineOptions{Concurrency: 1, Wait: time.Minute})
		h.reading(t)
		var hasRoom atomic.Bool
		acts.do = func(_ context.Context, input workflow.NodeInput) (workflow.NodeOutput, error) {
			if hasRoom.Load() {
				return workflow.NodeOutput{input["main"]}, nil
			}
			time.Sleep(1200 * time.Millisecond)
			store.full.Store(true)
			return workflow.NodeOutput{input["main"]}, nil
		}
		const all = 6
		var flows [all]string
		for index := range flows {
			path := fmt.Sprintf("/slow-%d", index)
			flows[index] = h.activate(t, endpointDocument("Slow "+path, automaticEndpoint(path, nil), acts.node("act"), respondNode(`{"ok":true}`, 200))).ID
		}
		router, base := h.endpointServer(t)
		var calls sync.WaitGroup
		for index := range flows {
			calls.Go(func() { call(router, fmt.Sprintf("%s/v1/slow-%d", base, index)) })
		}
		// Long enough for all of them, one after the other.
		time.Sleep((all + 1) * 1200 * time.Millisecond)
		// One has the place, and two may be away from it.
		if begun := acts.calls.Load(); begun < 1 || begun > 3 {
			t.Errorf("%d runs began without room for what they did, want 3 at most", begun)
		}
		hasRoom.Store(true)
		store.full.Store(false)
		calls.Wait()
		eventually(t, "all that began are written", func() bool {
			for _, flow := range flows {
				for _, row := range h.rows(t, flow) {
					if row.Status != "succeeded" || row.LeaseOwner != "" {
						return false
					}
				}
			}
			return true
		})
		if acts.calls.Load() > all {
			t.Errorf("the nodes ran %d times for %d calls", acts.calls.Load(), all)
		}
	})
}

// awayBefore is a database that is gone before a run reads its variables, and until told.
type awayBefore struct {
	servingStore
	away atomic.Bool
}

func (store *awayBefore) VariablesFor(context.Context, repository.TenantScope, bool) (map[string]any, error) {
	if store.away.Load() {
		return nil, errors.New("unexpected EOF")
	}
	return map[string]any{}, nil
}

func (store *awayBefore) ExecutionState(ctx context.Context, tenant repository.TenantScope, id string) (execution.Status, bool, error) {
	if store.away.Load() {
		return "", false, errors.New("connection refused")
	}
	return store.GORMExecutionStore.ExecutionState(ctx, tenant, id)
}

// A run whose caller was answered at once is left to a worker when the database goes away
// before its first step. A caller that waits is told to try again.
func TestAnInlineRunThatTheDatabaseLeavesBeforeItsFirstStep(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		store := &awayBefore{}
		h, acts := fastHarness(t, newHarnessConfigured(t, h.db, h.tenant, func(deps *engine.ServiceDeps) {
			store.servingStore = servingStore{deps.Executions.(*repository.GORMExecutionStore)}
			deps.Executions, deps.Variables = store, store
		}), engine.FastOptions{}, engine.InlineOptions{Concurrency: 2})
		accepted := h.activate(t, webhookDocument("Accepted", map[string]any{"path": "accepted", "httpMethod": http.MethodPost, "responseMode": "immediate"}, acts.node("act")))
		waiting := h.activate(t, endpointDocument("Waiting", automaticEndpoint("/waiting", nil), acts.node("act"), respondNode(`{"ok":true}`, 200)))
		router, base := h.endpointServer(t)
		store.away.Store(true)
		if response := call(router, base+"/v1/waiting"); response.Code != http.StatusServiceUnavailable || response.Header().Get("Retry-After") == "" {
			t.Errorf("a caller that waits gets %d %s, want to be told to try again", response.Code, response.Body)
		}
		if response := h.serve(http.MethodPost, h.url(t, accepted)); response.Code != http.StatusOK {
			t.Fatalf("status = %d %s", response.Code, response.Body)
		}
		time.Sleep(time.Second)
		rows := h.rows(t, accepted.ID)
		if len(rows) != 1 || rows[0].Status != "running" || len(h.rows(t, waiting.ID)) != 0 {
			t.Fatalf("the runs are %+v and %+v, want one that is not over", rows, h.rows(t, waiting.ID))
		}
		store.away.Store(false)
		if err := h.db.Exec("UPDATE executions SET lease_expires_at = ? WHERE id = ?", time.Now().UTC().Add(-time.Second), rows[0].ID).Error; err != nil {
			t.Fatal(err)
		}
		eventually(t, "a worker does the run", func() bool { return h.rows(t, accepted.ID)[0].Status == "succeeded" })
		if acts.calls.Load() != 1 {
			t.Errorf("the step ran %d times", acts.calls.Load())
		}
	})
}

// Many more callers than places wait for their turn, and none of their runs is queued,
// where it would cost the server many times as much.
func TestManyCallersAreAnsweredWithoutTheQueue(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		h, _ = fastHarness(t, h, engine.FastOptions{}, engine.InlineOptions{Concurrency: 2})
		h.reading(t)
		h.activate(t, endpointDocument("Look", automaticEndpoint("/look", nil), readingNode("look"), respondNode(`{"ok":true}`, 200)))
		router, base := h.endpointServer(t)
		var calls sync.WaitGroup
		var answered atomic.Int64
		for range 200 {
			calls.Go(func() {
				if response := call(router, base+"/v1/look"); response.Code == http.StatusOK {
					answered.Add(1)
				}
			})
		}
		calls.Wait()
		if answered.Load() != 200 {
			t.Errorf("%d of 200 callers were answered", answered.Load())
		}
		if queued := h.queuedCount(); queued != 0 {
			t.Errorf("%d of their runs were queued", queued)
		}
	})
}
