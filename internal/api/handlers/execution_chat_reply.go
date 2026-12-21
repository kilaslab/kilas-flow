package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/api/middleware"
	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// chatReplier is the controller half the editor's test chat answers a
// Respond to Chat node's wait with: the run's open wait, and the one-step
// resume that consumes it. The engine's Service implements it; a controller
// that does not answers the endpoint with 503.
type chatReplier interface {
	ActiveWait(ctx context.Context, tenant repository.TenantScope, executionID string) (repository.Wait, error)
	ResumeItems(ctx context.Context, callerTenant, token string, output workflow.NodeOutput, viaEmbed bool) (repository.Wait, execution.Record, error)
}

var _ chatReplier = (*engine.Service)(nil)

type chatReplyInput struct {
	ID   string `path:"id" minLength:"1" doc:"Execution identifier"`
	Body struct {
		SessionID string `json:"sessionId" minLength:"1" maxLength:"200" doc:"The editor chat's session: the sessionId of the message that started the run"`
		ChatInput string `json:"chatInput" minLength:"1" maxLength:"65536" doc:"The reply, which becomes the waiting node's output as chatInput"`
	}
}

// chatNotWaitingDetail is the 409 for a run with no chat question open:
// finished, waiting on something else, its wait expired, or answered.
const chatNotWaitingDetail = "This run is not waiting for a chat reply."

// ChatReply answers the question a Respond to Chat node asked in a run the
// editor's test chat started, as the public chat's next message would: the
// reply becomes the waiting node's output (webhook.ChatReplyOutput, the
// public path's own rule) and the run goes on.
//
// Only what the editor's chat can start is answered here: a manual run a
// signed-in member queued, answered by a signed-in member (on an install
// with sign-in off, a run with no actor, answered from the dashboard); never
// an API key's or an embed session's run, which the node refuses to wait in
// anyway; not a retry; waiting on the chat in the session the reply names. The wait is consumed in one step, so two replies
// racing for it resume the run once and the other is refused with 409. A
// reply carries text only: the run's own trigger is what stores a message's
// files.
func (handler *Executions) ChatReply(ctx context.Context, input *chatReplyInput) (*executionRequestOutput, error) {
	callerKind, member := editorChatCaller(ctx)
	if !member {
		return nil, huma.Error403Forbidden("only a signed-in member can answer the editor's chat")
	}
	if handler.controller == nil {
		return nil, huma.Error503ServiceUnavailable("execution runtime unavailable")
	}
	replier, ok := handler.controller.(chatReplier)
	if !ok {
		return nil, huma.Error503ServiceUnavailable("execution runtime unavailable")
	}
	tenant := handler.tenants.Resolve(ctx)
	record, err := handler.controller.Get(ctx, tenant, input.ID)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, huma.Error404NotFound("execution not found")
	}
	if err != nil {
		return nil, serverProblem(ctx, "execution lookup failed", err)
	}
	if err := handler.ownsExecutionToAct(ctx, record); err != nil {
		return nil, err
	}
	if record.Trigger != execution.TriggerManual || record.ActorKind != callerKind || record.RetryOf != "" {
		return nil, huma.Error409Conflict("This run was not started from the editor's chat.")
	}
	if chatSessionOf(record.Input) != input.Body.SessionID {
		return nil, huma.Error409Conflict("This run belongs to another chat session.")
	}
	wait, err := replier.ActiveWait(ctx, tenant, record.ID)
	switch {
	case err == nil:
	case errors.Is(err, repository.ErrNotFound), errors.Is(err, repository.ErrWaitNotFound), errors.Is(err, engine.ErrWaitNotFound):
		return nil, huma.Error409Conflict(chatNotWaitingDetail)
	default:
		return nil, serverProblem(ctx, "execution wait lookup failed", err)
	}
	if wait.ExecutionID != record.ID || wait.Mode != engine.WaitModeChat || wait.ConsumedAt != nil || !time.Now().Before(wait.ExpiresAt) {
		return nil, huma.Error409Conflict(chatNotWaitingDetail)
	}
	pause, readable := engine.ChatPauseOf(wait)
	if !readable {
		return nil, serverProblem(ctx, "execution wait unreadable", errors.New("the chat wait's checkpoint could not be read"))
	}
	output := webhook.ChatReplyOutput(pause.Items, input.Body.SessionID, input.Body.ChatInput)
	_, resumed, err := replier.ResumeItems(ctx, tenant.ID, wait.ResumeToken, output, false)
	switch {
	case err == nil:
		return &executionRequestOutput{Status: http.StatusAccepted, Body: executionRequestResource(resumed)}, nil
	case errors.Is(err, repository.ErrWaitConsumed), errors.Is(err, engine.ErrWaitConsumed):
		return nil, huma.Error409Conflict("The question was already answered.")
	case errors.Is(err, repository.ErrWaitExpired), errors.Is(err, engine.ErrWaitExpired),
		errors.Is(err, repository.ErrWaitNotFound), errors.Is(err, engine.ErrWaitNotFound):
		return nil, huma.Error409Conflict(chatNotWaitingDetail)
	default:
		return nil, serverProblem(ctx, "chat reply failed", err)
	}
}

// editorChatCaller reports whether the caller is one the editor's chat
// answers for, and the actor kind its runs are queued under: a signed-in
// member (user), or, on an install with sign-in turned off, the dashboard
// itself, whose runs carry no actor. An embed session and an API key are
// not: a run they queue never waits on the editor's chat.
func editorChatCaller(ctx context.Context) (string, bool) {
	if _, embedded := middleware.EmbedSessionFrom(ctx); embedded {
		return "", false
	}
	principal, found := auth.PrincipalFrom(ctx)
	if !found {
		return "", true
	}
	if principal.Kind != auth.KindSession {
		return "", false
	}
	return repository.ActorKindUser, true
}

// chatSessionOf is the sessionId of a run's trigger item: the chat message
// that started it.
func chatSessionOf(input json.RawMessage) string {
	var item struct {
		SessionID string `json:"sessionId"`
	}
	if json.Unmarshal(input, &item) != nil {
		return ""
	}
	return item.SessionID
}

// waitingChatMessage is the question a run waiting on a Respond to Chat node
// asked, for the editor's chat to show: empty when the run waits on anything
// else, or the controller cannot say.
func (handler *Executions) waitingChatMessage(ctx context.Context, tenant repository.TenantScope, executionID string) (string, bool) {
	replier, ok := handler.controller.(chatReplier)
	if !ok {
		return "", false
	}
	wait, err := replier.ActiveWait(ctx, tenant, executionID)
	if err != nil || wait.Mode != engine.WaitModeChat || wait.ConsumedAt != nil {
		return "", false
	}
	pause, readable := engine.ChatPauseOf(wait)
	if !readable {
		return "", false
	}
	return pause.Message, true
}
