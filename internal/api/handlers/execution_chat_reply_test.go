package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/api/middleware"
	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/embed"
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
	controller.resumeErr = repository.ErrWaitCancelled
	if _, err := handler.ChatReply(member(context.Background()), chatReply("s-1", "Large")); err == nil || err.Error() != chatNotWaitingDetail {
		t.Errorf("cancelled during the reply: error = %v, want %q", err, chatNotWaitingDetail)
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
	output, err := handler.Get(member(context.Background()), &getExecutionInput{Data: true, ID: "exec-1"})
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
	output, err = handler.Get(member(context.Background()), &getExecutionInput{Data: true, ID: "exec-1"})
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if output.Body.WaitingChatMessage != nil {
		t.Errorf("waitingChatMessage = %q for a form wait, want none", *output.Body.WaitingChatMessage)
	}
}

// embedVerifier hands EmbedAuth one session, whatever the token.
type embedVerifier struct{ session embed.Session }

func (verifier embedVerifier) Verify(string) (embed.Session, error) { return verifier.session, nil }

// ada is a session a host minted for one of its users, on the run's workflow.
func ada() embed.Session {
	return embed.Session{
		ID: "sid-1", TenantID: "tenant-a", WorkflowID: "wf-1", Origin: "https://host.example",
		Scopes: []embed.Scope{embed.ScopeRun}, Actor: &embed.Actor{ID: "auth0|ada"},
	}
}

// embedded is the context a request of the session reaches a handler with. The
// request is a read the gate allows, so a session the gate itself would refuse
// a reply is still put to the handler.
func embedded(t *testing.T, session embed.Session) context.Context {
	t.Helper()
	var ctx context.Context
	gate := middleware.EmbedAuth(embedVerifier{session: session}, "")(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		ctx = r.Context()
	}))
	request := httptest.NewRequest(http.MethodGet, "/api/v1/executions/exec-1", nil)
	request.Header.Set("X-KilasFlow-Embed", "kfe1.token")
	recorder := httptest.NewRecorder()
	gate.ServeHTTP(recorder, request)
	if ctx == nil {
		t.Fatalf("the embed gate answered %d: %s", recorder.Code, recorder.Body)
	}
	return ctx
}

// ranVersions serves the one revision the waiting run ran.
type ranVersions struct{ document workflow.Document }

func (versions ranVersions) GetVersionByID(context.Context, repository.TenantScope, string, string) (workflow.Version, error) {
	return workflow.Version{Document: versions.document}, nil
}

func (versions ranVersions) Get(context.Context, repository.TenantScope, string) (workflow.StoredWorkflow, error) {
	return workflow.StoredWorkflow{}, repository.ErrNotFound
}

// adasChatRun is editorChatRun started from the embedded editor for ada.
func adasChatRun(t *testing.T) *chatWaitController {
	controller := editorChatRun(t)
	controller.record.ActorKind = repository.ActorKindEmbed
	controller.record.ActorID = "auth0|ada"
	return controller
}

// The host user who started the run from the embedded editor answers it, also
// from the next token the host mints for them.
func TestAnEmbedSessionAnswersTheRunItsUserStarted(t *testing.T) {
	refreshed := ada()
	refreshed.ID = "sid-2"
	for name, session := range map[string]embed.Session{"the session that started it": ada(), "the user's next token": refreshed} {
		controller := adasChatRun(t)
		handler := NewExecutions(controller, nil, nil, fixedTenant("tenant-a"), nil).WithWorkflowVersions(ranVersions{})
		if _, err := handler.ChatReply(embedded(t, session), chatReply("s-1", "Large")); err != nil {
			t.Errorf("%s: ChatReply() error = %v", name, err)
			continue
		}
		if controller.resumes != 1 || controller.resumed[0][0].JSON["chatInput"] != "Large" {
			t.Errorf("%s: resumed %d times with %#v, want once with the reply", name, controller.resumes, controller.resumed)
		}
	}
}

// Everything else an embed session could name is refused without touching the
// run: a run of somebody else, and any wait that is not this chat's.
func TestAnEmbedSessionAnswersNothingButItsUsersOwnChatRun(t *testing.T) {
	keep := func(*embed.Session) {}
	same := func(*chatWaitController) {}
	for _, c := range []struct {
		name    string
		session func(*embed.Session)
		run     func(*chatWaitController)
		reply   string
		status  int
	}{
		{"no run scope", func(s *embed.Session) { s.Scopes = []embed.Scope{embed.ScopeRead, embed.ScopeWrite} }, same, "s-1", http.StatusForbidden},
		{"no actor", func(s *embed.Session) { s.Actor = nil }, same, "s-1", http.StatusForbidden},
		{"no actor, a run with none", func(s *embed.Session) { s.Actor = nil }, func(c *chatWaitController) { c.record.ActorID = "" }, "s-1", http.StatusForbidden},
		{"another user, who read the session id off the run", func(s *embed.Session) { s.Actor = &embed.Actor{ID: "auth0|bob"} }, same, "s-1", http.StatusForbidden},
		{"another user with the same name", func(s *embed.Session) { s.Actor = &embed.Actor{ID: "auth0|bob", DisplayName: "Ada"} }, func(c *chatWaitController) { c.record.ActorLabel = "Ada" }, "s-1", http.StatusForbidden},
		{"a run of an embed that named nobody", keep, func(c *chatWaitController) { c.record.ActorID = "" }, "s-1", http.StatusForbidden},
		{"another workflow", func(s *embed.Session) { s.WorkflowID = "wf-2" }, same, "s-1", http.StatusNotFound},
		{"a member's run", keep, func(c *chatWaitController) { c.record.ActorKind = repository.ActorKindUser }, "s-1", http.StatusConflict},
		{"an API key's run", keep, func(c *chatWaitController) { c.record.ActorKind = repository.ActorKindKey }, "s-1", http.StatusConflict},
		{"the dashboard's run with sign-in off", keep, func(c *chatWaitController) { c.record.ActorKind = "" }, "s-1", http.StatusConflict},
		{"a public chat's run", keep, func(c *chatWaitController) { c.record.Trigger = execution.TriggerWebhook }, "s-1", http.StatusConflict},
		{"a retry", keep, func(c *chatWaitController) { c.record.RetryOf = "exec-0" }, "s-1", http.StatusConflict},
		{"another chat session", keep, same, "s-2", http.StatusConflict},
		{"an approval", keep, func(c *chatWaitController) { c.wait.Mode = engine.WaitModeApproval }, "s-1", http.StatusConflict},
		{"a webhook wait", keep, func(c *chatWaitController) { c.wait.Mode = engine.WaitModeWebhook }, "s-1", http.StatusConflict},
		{"a form wait", keep, func(c *chatWaitController) { c.wait.Mode = engine.WaitModeForm }, "s-1", http.StatusConflict},
		{"a timer", keep, func(c *chatWaitController) { c.wait.Mode = engine.WaitModeInterval }, "s-1", http.StatusConflict},
		{"an expired question", keep, func(c *chatWaitController) { c.wait.ExpiresAt = time.Now().Add(-time.Second) }, "s-1", http.StatusConflict},
	} {
		session, controller := ada(), adasChatRun(t)
		c.session(&session)
		c.run(controller)
		handler := NewExecutions(controller, nil, nil, fixedTenant("tenant-a"), nil).WithWorkflowVersions(ranVersions{})
		if _, err := handler.ChatReply(embedded(t, session), chatReply(c.reply, "Large")); problemStatus(t, err) != c.status {
			t.Errorf("%s: error = %v, want %d", c.name, err, c.status)
		}
		if controller.resumes != 0 {
			t.Errorf("%s: the run was resumed", c.name)
		}
	}

	// A session with no actor is told what its host has to change, not that
	// the run is somebody else's.
	session := ada()
	session.Actor = nil
	handler := NewExecutions(adasChatRun(t), nil, nil, fixedTenant("tenant-a"), nil).WithWorkflowVersions(ranVersions{})
	if _, err := handler.ChatReply(embedded(t, session), chatReply("s-1", "Large")); err == nil || !strings.Contains(err.Error(), "names no actor") {
		t.Errorf("no actor: error = %v, want it to name the missing actor", err)
	}
}

// The rest of the run executes on the reply's word, so it is held to what the
// replying token grants, not to what the one that started the run did.
func TestAnEmbedSessionsReplyIsHeldToItsOwnGrant(t *testing.T) {
	document := workflow.Document{Nodes: []workflow.Node{{
		ID: "call", Name: "Call", Type: "kilasflow.httpRequest", TypeVersion: workflow.V(1),
		Credentials: map[string]string{"httpHeaderAuth": "cred-1"},
	}}}
	controller := adasChatRun(t)
	handler := NewExecutions(controller, nil, nil, fixedTenant("tenant-a"), nil).WithWorkflowVersions(ranVersions{document: document})
	if _, err := handler.ChatReply(embedded(t, ada()), chatReply("s-1", "Large")); problemStatus(t, err) != http.StatusForbidden {
		t.Errorf("a credential outside the grant: error = %v, want 403", err)
	}
	if controller.resumes != 0 {
		t.Error("the run was resumed")
	}
}
