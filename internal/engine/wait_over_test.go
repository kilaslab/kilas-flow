package engine_test

import (
	"context"
	"encoding/json"
	"strings"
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
// before it gets to the next pause. Pauses that serve a page keep theirs.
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
		var whole int
		must("count", db.Raw("SELECT COUNT(*) FROM execution_waits WHERE execution_id = ? AND LENGTH(checkpoint) > 0", queued.ID).Scan(&whole).Error)
		if want := map[bool]int{true: 1, false: round}[page == nil]; whole != want {
			t.Fatalf("round %d: %d waits hold the run, want %d", round, whole, want)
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
