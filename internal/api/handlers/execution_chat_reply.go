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
	"github.com/kilaslab/kilas-flow/internal/embed"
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
// with sign-in off, a run with no actor, answered from the dashboard); a run
// an embed session queued for a host user, answered by a session for the same
// user (embeddedChatProblem); never an API key's run, which the node refuses
// to wait in anyway; not a retry; waiting on the chat in the session the reply
// names. The wait is consumed in one step, so two replies racing for it resume
// the run once and the other is refused with 409. A reply carries text only:
// the run's own trigger is what stores a message's files.
//
// The wait's mode is what keeps this from becoming a second approval route:
// an approval, a webhook or a form wait of the caller's own run is refused
// here as it is on the resume URL.
func (handler *Executions) ChatReply(ctx context.Context, input *chatReplyInput) (*executionRequestOutput, error) {
	callerKind, err := editorChatCaller(ctx)
	if err != nil {
		return nil, err
	}
	if handler.controller == nil {
		return nil, huma.Error503ServiceUnavailable("execution runtime unavailable")
	}
	replier, ok := handler.controller.(chatReplier)
	if !ok {
		return nil, huma.Error503ServiceUnavailable("execution runtime unavailable")
	}
	tenant := handler.tenants.Resolve(ctx)
	record, done, err := handler.headAndInput(ctx, tenant, input.ID)
	if err != nil {
		return nil, executionLookupProblem(ctx, err)
	}
	defer done()
	if err := handler.ownsExecutionToAct(ctx, record); err != nil {
		return nil, err
	}
	if record.Trigger != execution.TriggerManual || record.ActorKind != callerKind || record.RetryOf != "" {
		return nil, huma.Error409Conflict("This run was not started from the editor's chat.")
	}
	if err := embeddedChatProblem(ctx, record); err != nil {
		return nil, err
	}
	// A session held to test runs does not carry on a real one that its user
	// started under an earlier token.
	if testRunsOnly(ctx) && !record.Test {
		return nil, huma.Error409Conflict("This run is not a test run, and this session only starts test runs.")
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
	pause, readable, err := engine.ReadChatPause(ctx, replier, wait)
	if err != nil {
		return nil, executionLookupProblem(ctx, err)
	}
	if !readable {
		return nil, serverProblem(ctx, "execution wait unreadable", errors.New("the chat wait's checkpoint could not be read"))
	}
	// The rest of the run spends the tenant's credentials on this caller's
	// word, so a confined one is held to what its token grants now, as for a
	// retry: a host that minted the next token with less has taken it back.
	if err := handler.confinedRetryProblem(ctx, record, &repository.RetryOptions{}); err != nil {
		return nil, err
	}
	output := webhook.ChatReplyOutput(pause.Items, input.Body.SessionID, input.Body.ChatInput)
	// Not passed on as an embed's resume, which the engine refuses whatever the
	// wait: everything that makes this caller the one the question was put to
	// was checked above, and wait is a chat wait of this very run.
	_, resumed, err := replier.ResumeItems(ctx, tenant.ID, wait.ResumeToken, output, false)
	switch {
	case err == nil:
		return &executionRequestOutput{Status: http.StatusAccepted, Body: executionRequestResource(resumed)}, nil
	case errors.Is(err, repository.ErrWaitCancelled):
		return nil, huma.Error409Conflict("The run was cancelled.")
	case errors.Is(err, repository.ErrWaitConsumed), errors.Is(err, engine.ErrWaitConsumed):
		return nil, huma.Error409Conflict("The question was already answered.")
	case errors.Is(err, repository.ErrWaitExpired), errors.Is(err, engine.ErrWaitExpired),
		errors.Is(err, repository.ErrWaitNotFound), errors.Is(err, engine.ErrWaitNotFound):
		return nil, huma.Error409Conflict(chatNotWaitingDetail)
	default:
		return nil, serverProblem(ctx, "chat reply failed", err)
	}
}

// editorChatCaller is the actor kind the caller's own editor-chat runs are
// queued under, or the 403 for a caller that has none: user for a signed-in
// member; embed for a session that may run the workflow and names the host's
// user; and no kind on an install with sign-in turned off, whose dashboard
// runs carry no actor. An API key is refused: no chat stands behind it.
func editorChatCaller(ctx context.Context) (string, error) {
	if session, embedded := middleware.EmbedSessionFrom(ctx); embedded {
		// The routing gate asks for the scope first; asked again so this
		// holds whatever that table becomes.
		if !session.Allows(embed.ScopeRun) {
			return "", huma.Error403Forbidden("This embed session cannot answer the editor's chat.")
		}
		if session.Actor == nil || session.Actor.ID == "" {
			return "", huma.Error403Forbidden("This embed session names no actor, so nothing shows that it started this run: create the embed session with an actor to answer the editor's chat.")
		}
		return repository.ActorKindEmbed, nil
	}
	principal, found := auth.PrincipalFrom(ctx)
	if !found {
		return "", nil
	}
	if principal.Kind != auth.KindSession {
		return "", huma.Error403Forbidden("only a signed-in member, or the embedded editor that started the run, can answer the editor's chat")
	}
	return repository.ActorKindUser, nil
}

// embeddedChatProblem refuses an embed session the runs of the host's other
// users. Every user of one embedded workflow reads its executions, session ids
// included, so neither the run nor its chat session tells them apart. The
// actor the host signed into the token does, and it is what stays the same
// when the host replaces an expiring token; the token's own id does not.
func embeddedChatProblem(ctx context.Context, record execution.Record) error {
	session, embedded := middleware.EmbedSessionFrom(ctx)
	if !embedded {
		return nil
	}
	if session.Actor == nil || record.ActorID == "" || record.ActorID != session.Actor.ID {
		return huma.Error403Forbidden("Another user of this embedded editor started this run, so only they can answer it.")
	}
	return nil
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
