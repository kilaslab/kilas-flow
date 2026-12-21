package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// chatWaitController is a controller whose one run waits on a Respond to
// Chat node, and that resumes it the way the store does: once.
type chatWaitController struct {
	tenant  string
	record  execution.Record
	wait    *repository.Wait
	waitErr error
	// resumed is the output the run was resumed with; resumeErr what a resume answers.
	resumed   workflow.NodeOutput
	resumes   int
	resumeErr error
	// waitLookups counts the wait lookups a read of the run made.
	waitLookups int
}

func (controller *chatWaitController) Wake() {}

func (controller *chatWaitController) Get(_ context.Context, tenant repository.TenantScope, id string) (execution.Record, error) {
	if tenant.ID != controller.tenant || id != controller.record.ID {
		return execution.Record{}, repository.ErrNotFound
	}
	return controller.record, nil
}

func (controller *chatWaitController) Cancel(context.Context, repository.TenantScope, string) (execution.Record, error) {
	return controller.record, nil
}

func (controller *chatWaitController) ActiveWait(_ context.Context, tenant repository.TenantScope, id string) (repository.Wait, error) {
	if controller.waitErr != nil {
		return repository.Wait{}, controller.waitErr
	}
	if controller.wait == nil || tenant.ID != controller.tenant || id != controller.record.ID {
		return repository.Wait{}, repository.ErrNotFound
	}
	return *controller.wait, nil
}

// WaitingLinks is the engine's, over this controller's one wait: a chat
// wait reports its question, from the one lookup Get makes.
func (controller *chatWaitController) WaitingLinks(ctx context.Context, tenant repository.TenantScope, id string) (engine.ResumeLinks, bool) {
	wait, err := controller.ActiveWait(ctx, tenant, id)
	if err != nil {
		return engine.ResumeLinks{}, false
	}
	controller.waitLookups++
	if wait.Mode != engine.WaitModeChat {
		return engine.ResumeLinks{ResumeURL: "/resume/" + wait.ResumeToken}, true
	}
	question, readable := engine.ChatQuestionOf(wait)
	return engine.ResumeLinks{ChatMessage: question, ChatWait: readable && wait.ConsumedAt == nil}, true
}

func (controller *chatWaitController) ResumeItems(_ context.Context, tenant, token string, output workflow.NodeOutput, viaEmbed bool) (repository.Wait, execution.Record, error) {
	if controller.resumeErr != nil {
		return repository.Wait{}, execution.Record{}, controller.resumeErr
	}
	if viaEmbed || tenant != controller.tenant || controller.wait == nil || token != controller.wait.ResumeToken {
		return repository.Wait{}, execution.Record{}, repository.ErrWaitNotFound
	}
	if controller.wait.ConsumedAt != nil {
		return repository.Wait{}, execution.Record{}, repository.ErrWaitConsumed
	}
	now := time.Now()
	controller.wait.ConsumedAt = &now
	controller.resumes++
	controller.resumed = output
	record := controller.record
	record.Status = execution.StatusQueued
	return *controller.wait, record, nil
}

type fixedTenant string

func (tenant fixedTenant) Resolve(context.Context) repository.TenantScope {
	return repository.TenantScope{ID: string(tenant)}
}

// editorChatRun is a manual run a signed-in member's chat message started,
// waiting on a Respond to Chat node that asked "Which size?".
func editorChatRun(t *testing.T) *chatWaitController {
	t.Helper()
	input, _ := json.Marshal(map[string]any{"action": "sendMessage", "sessionId": "s-1", "chatInput": "a shirt"})
	checkpoint, err := json.Marshal(engine.Checkpoint{
		Version: 1, Mode: engine.WaitModeChat, SuspendNode: "ask", ChatMessage: "Which size?",
		Input: workflow.NodeInput{"main": {{JSON: map[string]any{
			"action": "sendMessage", "sessionId": "s-1", "chatInput": "a shirt", "metadata": map[string]any{"page": "x"}, "order": 42,
		}}}},
	})
	if err != nil {
		t.Fatalf("marshal checkpoint: %v", err)
	}
	return &chatWaitController{
		tenant: "tenant-a",
		record: execution.Record{
			ID: "exec-1", TenantID: "tenant-a", WorkflowID: "wf-1", WorkflowVersionID: "wfv-1",
			Status: execution.StatusWaiting, Trigger: execution.TriggerManual, ActorKind: repository.ActorKindUser, Input: input,
		},
		wait: &repository.Wait{
			TenantID: "tenant-a", ExecutionID: "exec-1", WorkflowID: "wf-1", NodeID: "ask", Mode: engine.WaitModeChat,
			ResumeToken: "token-1", Checkpoint: checkpoint, ExpiresAt: time.Now().Add(time.Hour),
		},
	}
}

func member(ctx context.Context) context.Context {
	return auth.WithPrincipal(ctx, auth.Principal{TenantID: "tenant-a", UserID: "user-1", Kind: auth.KindSession, Label: "a@example.com"})
}

func chatReply(sessionID, text string) *chatReplyInput {
	input := &chatReplyInput{ID: "exec-1"}
	input.Body.SessionID = sessionID
	input.Body.ChatInput = text
	return input
}

func problemStatus(t *testing.T, err error) int {
	t.Helper()
	var status huma.StatusError
	if !errors.As(err, &status) {
		t.Fatalf("error = %v, want an HTTP problem", err)
	}
	return status.GetStatus()
}

// A member's reply resumes the run once, as the waiting node's output: the
// public chat's own reply item, which replaces the chat fields the earlier
// message carried and keeps the item's others.
func TestAMembersChatReplyResumesTheEditorChatsRun(t *testing.T) {
	controller := editorChatRun(t)
	handler := NewExecutions(controller, nil, nil, fixedTenant("tenant-a"), nil)
	output, err := handler.ChatReply(member(context.Background()), chatReply("s-1", "Large"))
	if err != nil {
		t.Fatalf("ChatReply() error = %v", err)
	}
	if output.Status != http.StatusAccepted || output.Body.ID != "exec-1" {
		t.Errorf("answer = %d %q, want 202 for the run", output.Status, output.Body.ID)
	}
	if controller.resumes != 1 || len(controller.resumed) != 1 || len(controller.resumed[0]) != 1 {
		t.Fatalf("resumed %d times with %#v, want once with one item", controller.resumes, controller.resumed)
	}
	item := controller.resumed[0][0].JSON
	if item["chatInput"] != "Large" || item["sessionId"] != "s-1" || item["action"] != "sendMessage" || item["order"] != float64(42) {
		t.Errorf("reply item = %#v, want the reply's chat fields and the item's own", item)
	}
	if _, kept := item["metadata"]; kept {
		t.Errorf("reply item = %#v, want the earlier message's metadata dropped", item)
	}

	// The second reply to the same question loses: the wait is consumed.
	if _, err := handler.ChatReply(member(context.Background()), chatReply("s-1", "Small")); problemStatus(t, err) != http.StatusConflict {
		t.Errorf("second reply: error = %v, want 409", err)
	}
	if controller.resumes != 1 {
		t.Errorf("resumed %d times, want once", controller.resumes)
	}
}

// Two replies racing past the checks: the store's compare-and-set lets one
// through and the other is told the question was answered.
func TestAChatReplyThatLosesTheRaceIsRefused(t *testing.T) {
	controller := editorChatRun(t)
	controller.resumeErr = engine.ErrWaitConsumed
	handler := NewExecutions(controller, nil, nil, fixedTenant("tenant-a"), nil)
	_, err := handler.ChatReply(member(context.Background()), chatReply("s-1", "Large"))
	if problemStatus(t, err) != http.StatusConflict {
		t.Errorf("error = %v, want 409", err)
	}
	controller.resumeErr = repository.ErrWaitExpired
	if _, err := handler.ChatReply(member(context.Background()), chatReply("s-1", "Large")); problemStatus(t, err) != http.StatusConflict {
		t.Errorf("expired during the reply: error = %v, want 409", err)
	}
	controller.resumeErr = errors.New("database is gone")
	if _, err := handler.ChatReply(member(context.Background()), chatReply("s-1", "Large")); problemStatus(t, err) != http.StatusInternalServerError {
		t.Errorf("store failure: error = %v, want 500", err)
	}
}

// Only the caller the editor's chat answers for may reply: a signed-in
// member, or the dashboard on an install with sign-in off, and only to a run
// of that kind.
func TestOnlyTheEditorsChatCallerMayReply(t *testing.T) {
	key := auth.WithPrincipal(context.Background(), auth.Principal{TenantID: "tenant-a", KeyID: "key-1", Kind: auth.KindAPIKey})
	controller := editorChatRun(t)
	handler := NewExecutions(controller, nil, nil, fixedTenant("tenant-a"), nil)
	if _, err := handler.ChatReply(key, chatReply("s-1", "Large")); problemStatus(t, err) != http.StatusForbidden {
		t.Errorf("an API key: error = %v, want 403", err)
	}
	// Sign-in off: no principal, and the member's run is not the dashboard's.
	if _, err := handler.ChatReply(context.Background(), chatReply("s-1", "Large")); problemStatus(t, err) != http.StatusConflict {
		t.Errorf("sign-in off, a member's run: error = %v, want 409", err)
	}
	if controller.resumes != 0 {
		t.Fatalf("resumed %d times, want none", controller.resumes)
	}
	controller.record.ActorKind = ""
	if _, err := handler.ChatReply(context.Background(), chatReply("s-1", "Large")); err != nil {
		t.Errorf("sign-in off, the dashboard's run: error = %v, want it answered", err)
	}
}

// Another tenant's run is not found, and a run in this tenant that the
// editor's chat did not start, or that is not waiting on its chat, is
// refused without being touched.
func TestAChatReplyIsRefusedForARunTheEditorsChatCannotAnswer(t *testing.T) {
	otherTenant := editorChatRun(t)
	handler := NewExecutions(otherTenant, nil, nil, fixedTenant("tenant-b"), nil)
	if _, err := handler.ChatReply(member(context.Background()), chatReply("s-1", "Large")); problemStatus(t, err) != http.StatusNotFound {
		t.Errorf("another tenant: error = %v, want 404", err)
	}
	if otherTenant.resumes != 0 {
		t.Errorf("another tenant's run was resumed")
	}

	for _, c := range []struct {
		name   string
		change func(*chatWaitController)
		reply  *chatReplyInput
	}{
		{"a webhook run", func(c *chatWaitController) { c.record.Trigger = execution.TriggerWebhook }, chatReply("s-1", "Large")},
		{"an API key's run", func(c *chatWaitController) { c.record.ActorKind = repository.ActorKindKey }, chatReply("s-1", "Large")},
		{"an embed session's run", func(c *chatWaitController) { c.record.ActorKind = "embed" }, chatReply("s-1", "Large")},
		{"a retry", func(c *chatWaitController) { c.record.RetryOf = "exec-0" }, chatReply("s-1", "Large")},
		{"another session", func(*chatWaitController) {}, chatReply("s-2", "Large")},
		{"no wait", func(c *chatWaitController) { c.wait = nil }, chatReply("s-1", "Large")},
		{"a form wait", func(c *chatWaitController) { c.wait.Mode = engine.WaitModeForm }, chatReply("s-1", "Large")},
		{"an answered wait", func(c *chatWaitController) { now := time.Now(); c.wait.ConsumedAt = &now }, chatReply("s-1", "Large")},
		{"an expired wait", func(c *chatWaitController) { c.wait.ExpiresAt = time.Now().Add(-time.Minute) }, chatReply("s-1", "Large")},
		{"another run's wait", func(c *chatWaitController) { c.wait.ExecutionID = "exec-2" }, chatReply("s-1", "Large")},
	} {
		controller := editorChatRun(t)
		c.change(controller)
		handler := NewExecutions(controller, nil, nil, fixedTenant("tenant-a"), nil)
		_, err := handler.ChatReply(member(context.Background()), c.reply)
		if problemStatus(t, err) != http.StatusConflict {
			t.Errorf("%s: error = %v, want 409", c.name, err)
		}
		if controller.resumes != 0 {
			t.Errorf("%s: the run was resumed", c.name)
		}
	}

	failing := editorChatRun(t)
	failing.waitErr = errors.New("database is gone")
	handler = NewExecutions(failing, nil, nil, fixedTenant("tenant-a"), nil)
	if _, err := handler.ChatReply(member(context.Background()), chatReply("s-1", "Large")); problemStatus(t, err) != http.StatusInternalServerError {
		t.Errorf("a wait that cannot be read: error = %v, want 500", err)
	}
}

// A run waiting on the chat says what it asked, for the editor's chat to
// show; a run waiting on anything else does not.
func TestAnExecutionWaitingOnTheChatAnswersWithItsQuestion(t *testing.T) {
	controller := editorChatRun(t)
	handler := NewExecutions(controller, nil, nil, fixedTenant("tenant-a"), nil)
	output, err := handler.Get(member(context.Background()), &executionPathInput{ID: "exec-1"})
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if output.Body.WaitingChatMessage == nil || *output.Body.WaitingChatMessage != "Which size?" {
		t.Errorf("waitingChatMessage = %v, want the question", output.Body.WaitingChatMessage)
	}
	if controller.waitLookups != 1 {
		t.Errorf("a read of a waiting run looked its wait up %d times, want once", controller.waitLookups)
	}

	controller.wait.Mode = engine.WaitModeForm
	output, err = handler.Get(member(context.Background()), &executionPathInput{ID: "exec-1"})
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if output.Body.WaitingChatMessage != nil {
		t.Errorf("waitingChatMessage = %q for a form wait, want none", *output.Body.WaitingChatMessage)
	}
}
