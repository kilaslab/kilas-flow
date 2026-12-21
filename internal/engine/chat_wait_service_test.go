package engine_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A chat wait through the service, as the public chat drives it: a webhook
// run queued from the trigger, suspended on the chat, resumed with the reply
// as items, and run to the end. The node sees the run's trigger and trigger
// item on both legs (Respond to Chat reads the trigger's response mode and
// the message's session from them), the wait offers no link, and the reply
// is the node's output.
func TestChatWaitRunsFromATriggeredWebhookRunToItsReply(t *testing.T) {
	ctx, db, store, catalog, executors, tenant := waitTestSetup(t)
	hold := &waitSuspender{mode: engine.WaitModeChat, expiresAfter: time.Hour}
	var calls int
	var inputs []workflow.NodeInput
	var requests []engine.Request
	hold.calls = &calls
	hold.requests = &requests
	waitRegisterFakes(t, executors, hold, &calls, &inputs)
	after := &requestRecorder{}
	if err := catalog.Register(waitTestDefinition("test.after", "test.after")); err != nil {
		t.Fatalf("Register(test.after) error = %v", err)
	}
	if err := executors.Register("test.after", after); err != nil {
		t.Fatalf("Register(test.after) error = %v", err)
	}
	document := waitTestWorkflow()
	document.Nodes[3].Type = "test.after"
	workflows := repository.NewWorkflowStore(db.DB)
	stored, err := workflows.SaveDraft(ctx, tenant, document)
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	if stored, err = workflows.Activate(ctx, tenant, stored.ID, catalog); err != nil {
		t.Fatalf("Activate() error = %v", err)
	}
	service := waitTestService(t, store, catalog, executors, "worker-1")

	message := json.RawMessage(`{"action":"sendMessage","sessionId":"s-1","chatInput":"hi"}`)
	queued, err := store.QueueTriggered(ctx, tenant, stored.ID, stored.ActiveVersion.ID, execution.TriggerWebhook, "start", message)
	if err != nil {
		t.Fatalf("QueueTriggered() error = %v", err)
	}
	if worked, err := service.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("RunOnce() = (%v, %v), want the run to start", worked, err)
	}
	wait, err := service.ActiveWait(ctx, tenant, queued.ID)
	if err != nil || wait.Mode != engine.WaitModeChat {
		t.Fatalf("ActiveWait() = (%+v, %v), want a chat wait", wait, err)
	}
	pause, _ := engine.ChatPauseOf(wait)
	if links, ok := service.WaitingLinks(ctx, tenant, queued.ID); !ok || links != (engine.ResumeLinks{ChatMessage: pause.Message, ChatWait: true}) {
		t.Errorf("WaitingLinks() = (%+v, %v), want a waiting run with no link, only its question", links, ok)
	}

	reply := workflow.NodeOutput{{{JSON: map[string]any{"action": "sendMessage", "sessionId": "s-1", "chatInput": "A-1234"}}}}
	if _, _, err := service.ResumeItems(ctx, tenant.ID, wait.ResumeToken, reply, false); err != nil {
		t.Fatalf("ResumeItems() error = %v", err)
	}
	if worked, err := service.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("RunOnce() after the reply = (%v, %v), want the run resumed", worked, err)
	}
	finished, err := service.Get(ctx, tenant, queued.ID)
	if err != nil || finished.Status != execution.StatusSucceeded {
		t.Fatalf("Get() = (%s, %v), want the run finished", finished.Status, err)
	}
	var held json.RawMessage
	for _, run := range finished.NodeRuns {
		if run.NodeID == "hold" {
			held = run.Output
		}
	}
	if items := waitNodeOutput(t, held); len(items) != 1 || items[0]["chatInput"] != "A-1234" {
		t.Errorf("the waiting node's output = %v, want the reply", items)
	}

	// The waiting node ran once, before the wait; the node after it ran on
	// the resumed leg. Both saw the run's trigger and the message.
	if len(requests) != 1 || len(after.requests) != 1 {
		t.Fatalf("the waiting node ran %d times and the next one %d, want once each", len(requests), len(after.requests))
	}
	for leg, request := range map[string]engine.Request{"before the wait": requests[0], "after the reply": after.requests[0]} {
		if request.Trigger.Type != "kilasflow.manual" || request.Execution.Mode != string(execution.TriggerWebhook) || request.Execution.RetryOf != "" {
			t.Errorf("%s: trigger %q, mode %q, retry of %q; want the workflow's trigger on a webhook run",
				leg, request.Trigger.Type, request.Execution.Mode, request.Execution.RetryOf)
		}
		if request.Input.JSON["sessionId"] != "s-1" || request.Input.JSON["action"] != "sendMessage" {
			t.Errorf("%s: trigger item = %v, want the chat message", leg, request.Input.JSON)
		}
	}
}

// requestRecorder passes its items on and keeps each request it ran with.
type requestRecorder struct {
	requests []engine.Request
}

func (recorder *requestRecorder) Execute(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	recorder.requests = append(recorder.requests, request)
	return workflow.NodeOutput{input["main"]}, nil
}
