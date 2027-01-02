// Durable human-approval waits: suspend an execution, hand out an unguessable
// single-use resume token, and continue from the suspension point with the
// exact upstream data when the decision arrives.
//
// This file holds the vocabulary of that path: the modes, the refusals, the
// decision and the signal an executor suspends with. Service.runOnce stores
// the wait and wait_service.go redeems its token:
//
//  1. An executor that needs approval returns SuspendError from Execute. Its
//     message never carries the token: executor errors land in node-run
//     records and logs, and a token there would be a credential in storage.
//  2. The service catches SuspendError, persists the node runs produced so
//     far (a workflow that waits four hours must show four hours of evidence,
//     not an empty inspector), writes the checkpoint through its own column,
//     sets the record to `waiting`, releases the lease and publishes the
//     waiting event.
//  3. The resume URL continues the run at the suspending node. No completed
//     node runs twice, because the checkpoint carries the completed map.
//  4. A wait past its deadline is resolved down the timeout output or as a
//     named failure, so no execution stays suspended forever.
//
// Timeout interplay, stated once because two ceilings look like one: the
// in-process wait node (nodes/wait.go MaxWaitDuration, one hour) holds a
// worker for the whole pause, so execution.default_timeout — two minutes stock —
// usually binds first and the run times out. A suspending wait releases the
// worker, so neither ceiling binds it; the suspension's ExpiresAt is its only
// deadline. The integrator should keep short waits in process (n8n holds
// below ~65s and only offloads above) and suspend above a configured
// threshold, because checkpointing a five-second wait costs two database
// round trips to save nothing.
//
// Tenancy and embedding: a token is looked up under the caller's tenant, and
// a mismatch answers exactly like an unknown token, so tokens cannot oracle
// other tenants' executions. Approval resume is refused to embedded sessions:
// the embed token restricts a request to one workflow and a set of scopes,
// and resuming someone else's approval from inside a host page is precisely
// the confused-deputy shape that restriction exists to stop.
//
// A chat wait is the one an embedded session may answer, and never through a
// token: POST /executions/{id}/chat-reply (internal/api/handlers) names the
// run, and takes the reply only from a session minted for the same host user
// (execution.Record.ActorID) who started that run from the embedded editor's
// chat. Nobody is deputised there: the question was put to the caller.
package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/kilaslab/kilas-flow/internal/events"
)

// Wait modes sharing the token machinery. Approval is the human mode built on
// resume-by-call; the timer modes suspend the same way and resume by deadline.
const (
	// WaitModeApproval suspends until a human approves or rejects.
	WaitModeApproval = "approval"
	// WaitModeInterval suspends for a duration, then resumes.
	WaitModeInterval = "interval"
	// WaitModeUntil suspends until an absolute time, then resumes.
	WaitModeUntil = "until"
	// WaitModeWebhook suspends until a call arrives on the resume URL.
	WaitModeWebhook = "webhook"
	// WaitModeCallback suspends until the service a node called answers on the
	// run's resume URL: a pack operation that declares a wait. Resumed like a
	// webhook wait, except that the answer is a JSON object and becomes the
	// node's item as it is, without the headers and query around it, because
	// the pack that sent the URL and the service that calls it agreed on that
	// shape. Failed by name when nobody answers before the deadline.
	WaitModeCallback = "callback"
	// WaitModeForm suspends until a person submits the hosted form page the
	// suspension carries (SuspendError.Page): a Form node's next page, or the
	// fields a Wait set to resume on a form declares. Resumed like a webhook
	// wait, by a call whose body becomes the node's output, and failed by name
	// like one when nobody answers before the deadline.
	WaitModeForm = "form"
	// WaitModeChat suspends until the person chatting answers: a Respond to
	// Chat node that waits for the user's reply. Only the public chat the
	// run answers, or the editor's chat that started it, resumes it, with the
	// next message of the same session; the
	// resume URL refuses it, and nobody answering before the deadline fails
	// the run by name, like a webhook wait, unless the suspension carries a
	// limit of its own (SuspendError.ContinueAtLimit).
	WaitModeChat = "chat"
)

// ChatSessionMargin is how long past a chat wait's deadline the chat's session
// is still remembered as this run's, so a reply at the last moment, or the
// question the run asks after a limit, still finds the run.
const ChatSessionMargin = time.Hour

// EventExecutionWaiting is published when an execution suspends. Non-terminal
// by construction: events.Type.Terminal reports false for it, so a live feed
// stays open across the wait rather than closing and forcing a reconnect.
const EventExecutionWaiting = events.Type("execution.waiting")

// DefaultApprovalTTL applies when Issue is given no deadline. A day is long
// enough for a human to answer and short enough that a forgotten approval
// does not linger past any reasonable retention.
const DefaultApprovalTTL = 24 * time.Hour

// MaxWaitTTL caps a single suspension. A wait needs a configured limit that
// resolves — down a timeout output or as a named failure — and unbounded is
// not a limit.
const MaxWaitTTL = 7 * 24 * time.Hour

var (
	// ErrWaitNotFound reports an unknown token, or a token looked up under
	// the wrong tenant. Deliberately the same error for both: distinguishing
	// them would let a caller probe which executions exist in other tenants.
	ErrWaitNotFound = errors.New("approval request was not found")
	// ErrWaitConsumed reports a second call on a single-use token.
	ErrWaitConsumed = errors.New("approval request was already answered")
	// ErrWaitExpired reports a resume past the ticket's deadline.
	ErrWaitExpired = errors.New("approval request has expired")
	// ErrWaitEmbedDenied reports an approval resume attempted from an embedded
	// session. The ticket is silent on embedding, so embedding is denied.
	ErrWaitEmbedDenied = errors.New("approval resume is not available to embedded sessions")
	// ErrWaitBadOutput reports a resume whose output cannot be stored as the
	// suspending node's items. It is the caller's to fix, not a server fault.
	ErrWaitBadOutput = errors.New("the resume output cannot become the node's items")
)

// ApprovalDecision is the human outcome recorded on resume. It renders onto
// the node's output as {approved, respondedAt, decidedBy, note}, matching the
// shape n8n's approval nodes emit so an imported workflow branches the same
// way here.
type ApprovalDecision struct {
	Approved    bool
	DecidedBy   string
	RespondedAt time.Time
	Note        string
}

// Output renders the decision as the suspending node's structured output.
func (decision ApprovalDecision) Output() map[string]any {
	respondedAt := decision.RespondedAt
	if respondedAt.IsZero() {
		respondedAt = time.Now().UTC()
	}
	return map[string]any{
		"approved":    decision.Approved,
		"respondedAt": respondedAt.UTC().Format(time.RFC3339),
		"decidedBy":   decision.DecidedBy,
		"note":        decision.Note,
	}
}

// WaitTicket names the wait an executor suspends on.
type WaitTicket struct {
	// Token is the opaque single-use resume credential: 16 bytes of entropy,
	// base64url-encoded. It travels in the resume URL, never in an error, an
	// event, or a log line.
	Token  string
	NodeID string
	Mode   string
}

// SuspendError is what an executor returns to suspend instead of succeed or
// fail. The runner catches it at the attempt boundary — without retrying, and
// without recording a failure — snapshots the run into Checkpoint, and lets
// the service persist the wait durably. Its message never carries a token.
type SuspendError struct {
	Ticket *WaitTicket
	// Mode names the wait (approval, interval, until, webhook). Set by the
	// suspending executor; the service refuses a suspension without one.
	Mode string
	// ExpiresAt bounds the suspension. Zero takes DefaultApprovalTTL at
	// the service boundary; past MaxWaitTTL out fails the run.
	ExpiresAt time.Time
	// Page is the hosted form page the suspension serves while it waits, as
	// the suspending executor rendered it (internal/webhook.FormPage, JSON).
	// Nil for every wait that serves no page. The runner carries it into the
	// checkpoint, which is the only durable state a wait has, so the page
	// survives a restart exactly as the rest of the suspension does.
	Page json.RawMessage
	// ChatMessage is what a Respond to Chat node said before it waits for
	// the reply: the chat shows it when the run pauses. Kept in the
	// checkpoint for the reason Page is: a suspending node has no trace row
	// of its own until it resumes, and the chat may be answered from another
	// process. Empty for every other wait.
	ChatMessage string
	// ContinueAtLimit marks a chat or approval wait whose deadline is a limit its author
	// set: when it passes unanswered the run goes on with the items the node
	// was given, as a timer wait does, instead of failing. A flag rather than
	// a timer mode, because the wait is still the chat's: only the chat's next
	// message answers it early, and the resume URL refuses it. Kept in the
	// checkpoint, so whichever process settles the deadline reads it.
	ContinueAtLimit bool
	// ResumeMethod is the HTTP method that a call to the resume URL has to have, or
	// ResumeAnyMethod. Empty for a wait that is not for a call; a call may still end a
	// timer early then, with a POST. Kept in the checkpoint for the reason Page is.
	ResumeMethod string
	// Reenter, when set, has the resumed run execute the node again instead
	// of completing it with the answer: the executor is handed this state and
	// the answer (Request.Resumed) and goes on from where it stopped. An agent
	// that asks a person before one of its tool calls is halfway through its
	// own work, which no output of its own could stand for. It is run data,
	// kept in the checkpoint and shown nowhere.
	//
	// Such a wait never fails at its deadline: the node is executed again and
	// told that nobody answered (ResumedCall.Expired).
	Reenter json.RawMessage
	// NodeID and Checkpoint are filled by the runner at catch time: the
	// suspending node and the exact run state a resumed run continues from.
	NodeID     string
	Checkpoint []byte
}

func (err *SuspendError) Error() string {
	node := ""
	if err != nil {
		node = err.NodeID
		if err.Ticket != nil {
			node = err.Ticket.NodeID
		}
	}
	return fmt.Sprintf("node %q is waiting for approval", node)
}
