package engine_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// A loop that sends one message a round, through a workflow of its own, and pauses
// after each keeps one copy of its run however many rounds it has. Every round goes on
// from where the one before stopped, also when the server that took the run is killed
// before it gets to the next pause. The link of a
// pause that serves a page still shows it.
func TestALoopWithAPauseKeepsOneCopyOfItsRun(t *testing.T) {
	for name, page := range map[string]json.RawMessage{"pause": nil, "page": json.RawMessage(`{"title":"Go on?"}`)} {
		t.Run(name, func(t *testing.T) { loopWithAPause(t, page) })
	}
}

func loopWithAPause(t *testing.T, page json.RawMessage) {
	ctx, db, store, catalog, executors, tenant := waitTestSetup(t)
	const rounds = 12
	text := strings.Repeat("a long note. ", 400)
	sent := map[float64]int{}
	must := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s error = %v", what, err)
		}
	}
	must("Register(rows)", executors.Register("test.rows", engine.ExecutorFunc(
		func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
			var rows []workflow.Item
			for row := range rounds {
				rows = append(rows, workflow.Item{JSON: map[string]any{"n": float64(row), "note": text}})
			}
			return workflow.NodeOutput{rows}, nil
		})))
	must("Register(send)", executors.Register("test.send", engine.ExecutorFunc(
		func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			for _, item := range input["main"] {
				n, _ := item.JSON["n"].(float64)
				sent[n]++
			}
			return workflow.NodeOutput{input["main"]}, nil
		})))
	must("Register(hold)", executors.Register("test.hold", engine.ExecutorFunc(
		func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
			return nil, &engine.SuspendError{Mode: engine.WaitModeInterval, ExpiresAt: time.Now().Add(time.Hour), Page: page}
		})))
	var doneInputs []workflow.NodeInput
	var doneCalls int
	must("Register(passthrough)", executors.Register("test.passthrough", &waitPassthrough{calls: &doneCalls, inputs: &doneInputs}))
	for _, definition := range []node.Definition{waitTestDefinition("test.rows", "test.rows"), waitTestDefinition("test.send", "test.send")} {
		must("Register("+definition.Type+")", catalog.Register(definition))
	}

	link := func(source, target, port string) workflow.Connection {
		return workflow.Connection{ID: source + "-" + target, Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: source, Port: port}, Target: workflow.Endpoint{NodeID: target, Port: "main"}}
	}
	one := func(id, kind string, parameters map[string]any) workflow.Node {
		return workflow.Node{ID: id, Name: id, Type: kind, TypeVersion: workflow.V(1), Parameters: parameters}
	}
	workflows := repository.NewWorkflowStore(db.DB)
	child, err := workflows.SaveDraft(ctx, tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_wait_over_child", Name: "Send one",
		Nodes:       []workflow.Node{one("called", "kilasflow.executeWorkflowTrigger", nil), one("send", "test.send", nil)},
		Connections: []workflow.Connection{link("called", "send", "main")}, Settings: map[string]any{},
	})
	must("SaveDraft(child)", err)
	_, err = workflows.Activate(ctx, tenant, child.ID, catalog)
	must("Activate(child)", err)
	saved, err := workflows.SaveDraft(ctx, tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_wait_over", Name: "One message a round",
		Nodes: []workflow.Node{one("manual", "kilasflow.manual", nil), one("rows", "test.rows", nil),
			one("loop", nodes.LoopNodeType, map[string]any{"batchSize": float64(1), "maxIterations": float64(100)}),
			one("call", "kilasflow.executeWorkflow", map[string]any{"workflowId": child.ID, "itemsPerCall": "eachItem"}),
			one("hold", "test.hold", nil), one("done", "test.done", nil)},
		Connections: []workflow.Connection{link("manual", "rows", "main"), link("rows", "loop", "main"), link("loop", "call", "loop"),
			link("call", "hold", "main"), link("hold", "loop", "main"), link("loop", "done", "done")},
		Settings: map[string]any{},
	})
	must("SaveDraft()", err)
	queued, err := store.QueueManualLatest(ctx, tenant, saved.ID, catalog, "", json.RawMessage(`{}`))
	must("QueueManualLatest()", err)

	newService := func() *engine.Service {
		service, err := engine.NewService(engine.ServiceDeps{
			Executions: store, Catalog: catalog, Runner: engine.NewRunner(executors),
			WorkerID: "worker-1", DefaultTimeout: 30 * time.Second, PublicBaseURL: "https://flow.example.com",
		})
		must("NewService()", err)
		return service
	}
	var tokens []string
	for round := 1; round <= rounds+1; round++ {
		if round%3 == 0 {
			_, _, claimed, err := store.ClaimNext(ctx, "killed", time.Now().UTC().Add(time.Millisecond))
			if err != nil || !claimed {
				t.Fatalf("ClaimNext(killed) = (%v, %v), want the run", claimed, err)
			}
			time.Sleep(5 * time.Millisecond)
		}
		service := newService()
		if worked, err := service.RunOnce(ctx); err != nil || !worked {
			t.Fatalf("RunOnce(round %d) = (%v, %v), want (true, nil)", round, worked, err)
		}
		if round > rounds {
			break
		}
		wait, err := store.FindActiveWait(ctx, tenant, queued.ID)
		if err != nil {
			record, _ := store.Get(ctx, tenant, queued.ID)
			t.Fatalf("round %d: FindActiveWait() error = %v, the run is %s: %s", round, err, record.Status, record.Error)
		}
		if whole := wholeWaits(t, db, queued.ID); whole != 1 {
			t.Fatalf("round %d: %d waits hold the run, want 1", round, whole)
		}
		tokens = append(tokens, wait.ResumeToken)
		_, _, err = service.ResumeCall(ctx, tenant.ID, wait.ResumeToken, engine.WebhookCall{Body: map[string]any{"round": round}}, false)
		must("ResumeCall()", err)
	}

	finished, err := store.Get(ctx, tenant, queued.ID)
	must("Get()", err)
	if finished.Status != execution.StatusSucceeded {
		t.Fatalf("status = %q (%s), want succeeded", finished.Status, finished.Error)
	}
	if whole := wholeWaits(t, db, queued.ID); whole != 0 {
		t.Errorf("%d waits hold the run once it is over, want none", whole)
	}
	for row := range rounds {
		if sent[float64(row)] != 1 {
			t.Errorf("row %d was sent %d times, want once", row, sent[float64(row)])
		}
	}
	if doneCalls != 1 || len(doneInputs[0]["main"]) != rounds {
		t.Errorf("the step after the loop ran %d times, want once with all %d rounds", doneCalls, rounds)
	}
	for round, token := range tokens {
		wait, err := newService().WaitInfo(ctx, tenant.ID, token)
		must("WaitInfo()", err)
		if _, serves := engine.FormPageOf(wait); wait.ConsumedAt == nil || serves != (page != nil) {
			t.Errorf("round %d: its link answers (%+v, page %v)", round+1, wait, serves)
		}
	}
}

// A run that is cancelled, by another process, at the moment it is to wait ends there:
// its server does not find out from a context, and nobody else would end it before its
// lease ran out. The same holds for its first wait and for one after another.
func TestARunCancelledBeforeItWaitsIsOver(t *testing.T) {
	for _, before := range []int{1, 2} {
		t.Run(fmt.Sprintf("wait %d", before), func(t *testing.T) {
			ctx, db, store, catalog, executors, tenant := waitTestSetup(t)
			other := waitTestService(t, store, catalog, executors, "worker-2")
			waits, done := 0, 0
			var inputs []workflow.NodeInput
			pass := &waitPassthrough{calls: &done, inputs: &inputs}
			hold := engine.ExecutorFunc(func(_ context.Context, _ workflow.IRNode, _ workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
				if waits++; waits == before {
					if _, err := other.Cancel(context.WithoutCancel(ctx), tenant, request.Execution.ID); err != nil {
						t.Errorf("Cancel() error = %v", err)
					}
				}
				return nil, &engine.SuspendError{Mode: engine.WaitModeApproval}
			})
			if err := errors.Join(executors.Register("test.hold", hold), executors.Register("test.passthrough", pass),
				catalog.Register(waitTestDefinition("test.again", "test.hold"))); err != nil {
				t.Fatal(err)
			}
			document := waitTestWorkflow()
			document.Nodes[1].Type = "test.again"
			saved, err := repository.NewWorkflowStore(db.DB).SaveDraft(ctx, tenant, document)
			if err != nil {
				t.Fatalf("SaveDraft() error = %v", err)
			}
			queued, err := store.QueueManualLatest(ctx, tenant, saved.ID, catalog, "", json.RawMessage(`{}`))
			if err != nil {
				t.Fatalf("QueueManualLatest() error = %v", err)
			}
			service := waitTestService(t, store, catalog, executors, "worker-1")
			for round := 1; round <= before; round++ {
				if worked, err := service.RunOnce(ctx); err != nil || !worked {
					t.Fatalf("RunOnce() = (%v, %v), want (true, nil)", worked, err)
				}
				if round < before {
					wait, err := store.FindActiveWait(ctx, tenant, queued.ID)
					if err != nil {
						t.Fatalf("FindActiveWait() error = %v", err)
					}
					if _, _, err := service.ResumeApproval(ctx, tenant.ID, wait.ResumeToken, engine.ApprovalDecision{Approved: true}, false); err != nil {
						t.Fatalf("ResumeApproval() error = %v", err)
					}
				}
			}
			ended, err := store.Get(ctx, tenant, queued.ID)
			if err != nil {
				t.Fatalf("Get() error = %v", err)
			}
			if ended.Status != execution.StatusCancelled || ended.FinishedAt == nil || !strings.Contains(string(ended.Error), "execution.cancelled") {
				t.Errorf("the run is %s, finished %v, with %s, want it cancelled", ended.Status, ended.FinishedAt, ended.Error)
			}
			last, want := ended.NodeRuns[len(ended.NodeRuns)-1], document.Nodes[before].ID
			if last.NodeID != want || last.Status != execution.StatusCancelled {
				t.Errorf("its last step is %s, %s, want %s cancelled; runs=%s", last.NodeID, last.Status, want, describeRuns(ended))
			}
			if _, err := store.FindActiveWait(ctx, tenant, queued.ID); !errors.Is(err, repository.ErrNotFound) {
				t.Errorf("FindActiveWait() = %v, want nothing open", err)
			}
		})
	}
}

// settledMeanwhile is a store where somebody settles the waits that a sweep has just
// listed, and has their runs wait again.
type settledMeanwhile struct {
	*repository.GORMExecutionStore
	settle func()
}

func (store settledMeanwhile) ListExpiredWaits(ctx context.Context, now time.Time, after repository.Wait, most int) ([]repository.Wait, error) {
	waits, err := store.GORMExecutionStore.ListExpiredWaits(ctx, now, after, most)
	if len(waits) > 0 {
		store.settle()
	}
	return waits, err
}

// A wait that was settled between the list and its turn is nobody's any more: the sweep
// neither fails it nor says that it cannot be read.
func TestASweepPassesAWaitThatWasSettledMeanwhile(t *testing.T) {
	for name, page := range map[string]json.RawMessage{"pause": nil, "page": json.RawMessage(`{"title":"Go on?"}`)} {
		t.Run(name, func(t *testing.T) { sweepAfterAnother(t, page) })
	}
}

func sweepAfterAnother(t *testing.T, page json.RawMessage) {
	ctx, db, store, catalog, executors, tenant := waitTestSetup(t)
	clock := newWaitClock()
	done := 0
	var inputs []workflow.NodeInput
	if err := errors.Join(
		executors.Register("test.hold", engine.ExecutorFunc(func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
			return nil, &engine.SuspendError{Mode: engine.WaitModeInterval, ExpiresAt: clock.Now().Add(time.Minute), Page: page}
		})),
		executors.Register("test.passthrough", &waitPassthrough{calls: &done, inputs: &inputs}),
		catalog.Register(waitTestDefinition("test.again", "test.hold"))); err != nil {
		t.Fatal(err)
	}
	document := waitTestWorkflow()
	document.Nodes[1].Type = "test.again"
	saved, err := repository.NewWorkflowStore(db.DB).SaveDraft(ctx, tenant, document)
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	queued, err := store.QueueManualLatest(ctx, tenant, saved.ID, catalog, "", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("QueueManualLatest() error = %v", err)
	}
	timer := waitTestServiceWithClock(t, store, catalog, executors, "worker-1", clock, &waitTimerStub{})
	if _, err := timer.RunOnce(ctx); err != nil {
		t.Fatalf("RunOnce() error = %v", err)
	}
	clock.Advance(time.Minute)
	var logged bytes.Buffer
	var once sync.Once
	sweeper, err := engine.NewService(engine.ServiceDeps{
		Executions: settledMeanwhile{store, func() {
			once.Do(func() {
				if settled, err := timer.SweepWaits(ctx); err != nil || settled != 1 {
					t.Errorf("SweepWaits(timer) = (%d, %v), want (1, nil)", settled, err)
				}
				if _, err := timer.RunOnce(ctx); err != nil {
					t.Errorf("RunOnce() error = %v", err)
				}
			})
		}}, Catalog: catalog, Runner: engine.NewRunner(executors), WorkerID: "worker-2", DefaultTimeout: 30 * time.Second,
		Logger: slog.New(slog.NewTextHandler(&logged, nil)),
	})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	sweeper.SetClockForTest(clock.Now)
	if settled, err := sweeper.SweepWaits(ctx); err != nil || settled != 0 {
		t.Errorf("SweepWaits() = (%d, %v), want (0, nil)", settled, err)
	}
	if strings.Contains(logged.String(), "level=ERROR") {
		t.Errorf("the sweep logged %s", logged.String())
	}
	awaitExecutionStatus(t, store, tenant, queued.ID, execution.StatusWaiting)
}
