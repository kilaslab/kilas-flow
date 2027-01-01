package webhook

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/metrics"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A chat answered by Respond to Chat nodes: the Chat Trigger's
// responseNodes mode.
//
// The answer is the streaming chat's wire format (see streamChat), so a
// widget reads both the same way. Each message a Respond to Chat node sent
// is one begin, one item holding the whole message and one end, under a
// label of its own, in the order the run sent them. The stream ends when the
// run finishes, or when it pauses on a Respond to Chat node that waits for
// the reply; a run that sent nothing ends with no item, which a widget shows
// as an empty reply.
//
// A waiting run is resumed by the chat's next message in the same session,
// and by nothing else: the chat remembers, per route, caller and session, the
// run its last message started or resumed (as a delivery claim under
// chatSessionKey, so the claim is tenant-scoped, purged with the tenant and
// pruned once it expires). The next message finds that run, and when it is
// waiting on a Respond to Chat node the message resumes it, as the node's
// output, instead of starting a new run. A run that finished, failed, or
// whose wait expired is not resumed: the message starts a new run, which the
// chat then remembers. So does a message after the limit a node put on its
// wait (options.limitWaitTime): the run went on by itself at the limit and
// answers nobody, so it is neither resumed nor waited for. A run still answering the previous message is not
// forked: while it is queued, running, or waiting on something other than the
// chat (a timer, a form), and the session's last message arrived less than
// the chat timeout ago, the message is refused with 409, and the visitor sends
// it again once the answer arrives. The timeout is counted from the message,
// not from what the run last did: it is the time the stream gives the run to
// answer, and once the stream has given up the next message starts a new run
// (a run waiting on a timer or a form is left to finish on its own).
// Two messages racing for one wait resume it once: the store consumes a wait
// in one step, and the loser is refused with 409 rather than starting a
// second conversation beside the first.
//
// The session id is the only thing that names a conversation (for a chat
// that requires a sign-in, together with the signed-in account): whoever
// sends a message with it answers the run waiting there. The widget makes a
// random one per conversation; an embedder that chooses its own must not use
// one another visitor could guess, such as an email address.
//
// A reply is admitted like a new message: refused while the server stops and
// when the tenant's queue is full, before anything is claimed or consumed.
//
// Messages are read from the run's record, where the runner keeps each one
// with its node's trace row (engine.ChatMessageEventName) and a waiting
// node's in its checkpoint, so a run on another worker answers the same.
// While the run works its messages are read again about once a second, so a
// message sent before a slow step ("One moment…") reaches the visitor before
// the step ends. That read is narrow where the runner offers it
// (ChatMessagesAfter: the node runs after the last one sent that carry a
// response, and only their status and response), and otherwise the whole
// record. A workflow with a Respond to Chat node always saves its progress as
// it goes (engine.ProgressPersisted), whatever saveExecutionProgress says,
// because these reads are of the stored node runs.

// ChatResumer is the slice of the engine a chat answered by Respond to Chat
// nodes resumes a waiting run with. The engine's Service implements it.
type ChatResumer interface {
	ActiveWait(ctx context.Context, tenant repository.TenantScope, executionID string) (repository.Wait, error)
	ResumeItems(ctx context.Context, callerTenant, token string, output workflow.NodeOutput, viaEmbed bool) (repository.Wait, execution.Record, error)
}

// ChatTimeoutReader says whether the last question an execution asked the
// chat went unanswered until the limit its node set, after which the run goes
// on by itself. The engine's Service implements it.
type ChatTimeoutReader interface {
	ChatWaitTimedOut(ctx context.Context, tenant repository.TenantScope, executionID string) (bool, error)
}

var _ ChatTimeoutReader = (*engine.Service)(nil)

// chatSessionKeyPrefix starts every delivery identifier a chat session is
// remembered under. A chat route takes no delivery header, so no
// caller-chosen identifier shares the namespace.
const chatSessionKeyPrefix = "chat-session:"

// chatSessionKey is the delivery identifier under which a chat remembers the
// run a session's last message started. It is a digest of the session, of
// the signed-in account and of the embed session's end user, so another
// account's or end user's message never finds the run (it starts one of its
// own), and a session id of the longest allowed length still fits the store's
// delivery identifier (128 characters). Each part is length-prefixed under a
// kind of its own, so an account id can never read as an embed subject.
func chatSessionKey(caller ChatCaller, sessionID string) string {
	sum := sha256.Sum256([]byte(
		"user:" + strconv.Itoa(len(caller.UserID)) + ":" + caller.UserID +
			"\x00embed:" + strconv.Itoa(len(caller.Subject)) + ":" + caller.Subject +
			"\x00" + sessionID))
	return chatSessionKeyPrefix + hex.EncodeToString(sum[:])
}

// chatSessionWindow is how long a chat remembers a session's last run after
// its last message: as long as a Respond to Chat node with no limit waits (the
// engine's default wait), and an hour more for the run to get there. A longer
// limit (options.limitWaitTime) is remembered by the engine, which stretches
// the claim as the run suspends (see repository.SuspendWaitParams), and by
// extendChatSession. Every message renews it, so the claim's expiry less this
// window is when the session's last message arrived.
const chatSessionWindow = engine.DefaultApprovalTTL + engine.ChatSessionMargin

// chatWaitMargin is how long past a Respond to Chat node's wait a session is
// still remembered. The engine, as the run suspends, and the stream, on every
// chat pause it sees (see extendChatSession), stretch the claim to the wait's
// end plus this margin; with the default
// wait that is always later than the window the last message renewed the
// claim for, by however long the run took to pause, so the stretch is the
// rule rather than the exception. It is chatSessionWindow less the default
// wait, so a claim stretched over a wait derives a last message the default
// wait before the wait ends (the pause itself, for the default wait): once
// the wait is over, that is never within the chat timeout, and the stretch
// cannot make a later message busy. A wait longer than the default would
// derive a last message after the pause, possibly after now; sessionOf clamps
// it to now, so the derived time is never in the future.
const chatWaitMargin = chatSessionWindow - engine.DefaultApprovalTTL

// sessionClaimer takes or finds a delivery claim together with its expiry.
// The store implements it; a store that does not is claimed through
// ClaimDelivery, and its session's last message is then not known.
type sessionClaimer interface {
	ClaimDeliveryRecord(ctx context.Context, tenantID, route, deliveryID, executionID string, window time.Duration) (repository.DeliveryClaim, bool, error)
}

var _ sessionClaimer = (*repository.GORMWorkflowStore)(nil)

// deliveryExtender keeps a claim that still names an execution until at
// least a moment. The store implements it.
type deliveryExtender interface {
	ExtendDelivery(ctx context.Context, tenantID, route, deliveryID, executionID string, until time.Time) error
}

var _ deliveryExtender = (*repository.GORMWorkflowStore)(nil)

// ChatMessageReader reads, for a chat answered by Respond to Chat nodes, the
// node runs of an execution after a sequence that carry a response, with
// only their node, sequence, status and response: what a running run's poll
// needs, without its inputs and outputs. The engine's Service implements it.
type ChatMessageReader interface {
	ChatMessagesAfter(ctx context.Context, tenant repository.TenantScope, executionID string, afterSequence int) ([]execution.NodeRun, error)
}

var (
	_ ChatResumer       = (*engine.Service)(nil)
	_ ChatMessageReader = (*engine.Service)(nil)
)

// chatSession is what a session's claim says: the run its last message
// started or resumed, and when that message arrived (zero when the store
// cannot say).
type chatSession struct {
	executionID string
	lastMessage time.Time
}

// claimChatSession takes the session's claim, or finds it.
func (handler *Handler) claimChatSession(ctx context.Context, binding repository.WebhookBinding, key string) (chatSession, bool, error) {
	if claimer, ok := handler.bindings.(sessionClaimer); ok {
		claim, claimed, err := claimer.ClaimDeliveryRecord(ctx, binding.TenantID, binding.Route, key, "", chatSessionWindow)
		return sessionOf(claim, time.Now()), claimed, err
	}
	owner, claimed, err := handler.bindings.ClaimDelivery(ctx, binding.TenantID, binding.Route, key, "", chatSessionWindow)
	return chatSession{executionID: owner}, claimed, err
}

// sessionOf is what a session's claim says as of now: its run, and its last
// message as the claim's expiry less chatSessionWindow, never later than now.
// A renewal never derives a time after now; a claim the stream stretched
// over a wait longer than the default would (see chatWaitMargin), and so
// would a clock ahead on the worker that wrote it.
func sessionOf(claim repository.DeliveryClaim, now time.Time) chatSession {
	session := chatSession{executionID: claim.ExecutionID}
	if !claim.ExpiresAt.IsZero() {
		session.lastMessage = claim.ExpiresAt.Add(-chatSessionWindow)
		if session.lastMessage.After(now) {
			session.lastMessage = now
		}
	}
	return session
}

// rereadLastMessage reads the session's claim again for when its last
// message arrived: zero when the store keeps no expiry, or when the claim
// was gone and this read took it afresh (no other message is answering).
func (handler *Handler) rereadLastMessage(ctx context.Context, binding repository.WebhookBinding, key string) (time.Time, error) {
	claimer, ok := handler.bindings.(sessionClaimer)
	if !ok {
		return time.Time{}, nil
	}
	claim, claimed, err := claimer.ClaimDeliveryRecord(ctx, binding.TenantID, binding.Route, key, "", chatSessionWindow)
	if err != nil || claimed {
		return time.Time{}, err
	}
	return sessionOf(claim, time.Now()).lastMessage, nil
}

// deliveryRenewer moves a delivery claim to an execution and keeps it for a
// window from now. The store implements it; a store that does not has the
// claim pointed at the execution and keeps its first expiry.
type deliveryRenewer interface {
	RenewDelivery(ctx context.Context, tenantID, route, deliveryID, executionID string, window time.Duration) error
}

var _ deliveryRenewer = (*repository.GORMWorkflowStore)(nil)

// ChatMessageDetail is the detail of a Respond to Chat node's message event,
// and what its trace row keeps as its Response.
type ChatMessageDetail struct {
	ChatMessage string `json:"chatMessage"`
}

// serveChatResponseNodes answers a message to a chat set to responseNodes:
// it resumes the session's waiting run, or starts a new one, and streams the
// messages that follow.
func (handler *Handler) serveChatResponseNodes(w http.ResponseWriter, r, released *http.Request, binding repository.WebhookBinding, message chatMessage, payload json.RawMessage) {
	if !handler.admitDelivery(w, r, released, binding) {
		return
	}
	tenant := repository.TenantScope{ID: binding.TenantID}
	caller, _ := chatCallerFrom(r)
	key := chatSessionKey(caller, message.sessionID)
	// The look-up and the resume run on a context neither a hang-up nor the
	// stop ends, bounded like queueDelivery's accept step.
	accept, cancelAccept := context.WithTimeout(context.WithoutCancel(r.Context()), acceptTimeout)
	defer cancelAccept()
	session, claimed, err := handler.claimChatSession(accept, binding, key)
	if err != nil {
		// Without the session's last run the message could only start a
		// second conversation beside a waiting one.
		handler.logger.Warn("a chat session's last run could not be looked up",
			"route", binding.Route, "workflow", binding.WorkflowID, "error", err)
		handler.refuseUnavailable(w, binding)
		return
	}
	if !claimed && session.executionID != "" {
		// The session is renewed just before the resume rather than after
		// it: the resumed run is queued again with node runs from before its
		// pause, and a second message in between must already find this one
		// as the session's last.
		remember := func() { handler.rememberChatSession(r, binding, key, session.executionID) }
		record, since, outcome := handler.resumeChatSession(accept, w, binding, tenant, key, session, message, caller, remember)
		switch outcome {
		case chatResumed:
			handler.count(binding.TenantID, metrics.WebhookAccepted)
			// The message is stored with the run, which may answer for long.
			BodyOf(r).Done()
			handler.streamChatResponders(w, r, released, binding, key, record, since)
			return
		case chatRefused:
			return
		}
	}
	cancelAccept()
	// The message starts a run, and only then does it need one of the month's.
	record, queued := execution.Record{}, false
	if handler.admitMonth(w, r, binding) {
		record, queued = handler.queueAdmitted(w, r, binding, payload, message.files)
	}
	if !queued {
		if claimed && r.Context().Err() == nil {
			// Nothing ran, so the session is not left pointing at nothing.
			// Kept when the caller went away mid-queue, as queueAdmitted
			// keeps a delivery's claim: the run may have been stored after
			// all, and the claim with no execution then only makes the next
			// message start a run, which it would anyway.
			release, cancelRelease := context.WithTimeout(context.WithoutCancel(r.Context()), acceptTimeout)
			defer cancelRelease()
			if err := handler.bindings.ReleaseDelivery(release, binding.TenantID, binding.Route, key); err != nil {
				handler.logger.Warn("a chat session's claim could not be released after queueing failed",
					"route", binding.Route, "error", err)
			}
		}
		return
	}
	handler.rememberChatSession(r, binding, key, record.ID)
	handler.streamChatResponders(w, r, released, binding, key, record, 0)
}

// rememberChatSession points the session at the run its message started or
// resumed, and keeps it for chatSessionWindow from now. It has an accept
// step's time of its own, so a slow queue before it cannot leave the session
// unremembered.
func (handler *Handler) rememberChatSession(r *http.Request, binding repository.WebhookBinding, key, executionID string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), acceptTimeout)
	defer cancel()
	var err error
	if renewer, ok := handler.bindings.(deliveryRenewer); ok {
		err = renewer.RenewDelivery(ctx, binding.TenantID, binding.Route, key, executionID, chatSessionWindow)
	} else {
		err = handler.bindings.RecordDeliveryExecution(ctx, binding.TenantID, binding.Route, key, executionID)
	}
	if err != nil {
		handler.logger.Warn("a chat session's run could not be remembered; its next message starts a new run",
			"route", binding.Route, "workflow", binding.WorkflowID, "execution", executionID, "error", err)
	}
}

// refuseUnavailable answers 503 to a chat message whose session could not be
// read: trying again is safe, because nothing was started or consumed.
func (handler *Handler) refuseUnavailable(w http.ResponseWriter, binding repository.WebhookBinding) {
	handler.count(binding.TenantID, metrics.WebhookRefused)
	w.Header().Set("Retry-After", "5")
	problem(w, http.StatusServiceUnavailable, "The conversation could not be read. Try again.")
}

// chatResumeOutcome is what trying to resume a session's run came to.
type chatResumeOutcome int

const (
	// chatNotWaiting: the run is not waiting on the chat and no longer
	// answering (finished, failed, its wait expired or passed its limit, or
	// the session's last message arrived longer than the chat timeout ago), so the message
	// starts a new run.
	chatNotWaiting chatResumeOutcome = iota
	// chatResumed: the message resumed the run.
	chatResumed
	// chatRefused: the caller has been answered.
	chatRefused
)

// chatBusyDetail is the 409 a message gets while the session's run is still
// answering, whether it is still at work or another message just resumed it.
const chatBusyDetail = "The previous message is still being answered. Wait for its reply, then send yours."

// resumeChatSession resumes the run a session's last message started, when
// it is waiting on a Respond to Chat node. since is how many node runs the
// run had recorded before it paused, so the stream shows only what follows.
// remember renews the session's claim for this message; it is called just
// before the resume.
func (handler *Handler) resumeChatSession(ctx context.Context, w http.ResponseWriter, binding repository.WebhookBinding, tenant repository.TenantScope, key string, session chatSession, message chatMessage, caller ChatCaller, remember func()) (execution.Record, int, chatResumeOutcome) {
	executionID := session.executionID
	resumer, ok := handler.runner.(ChatResumer)
	if !ok {
		return execution.Record{}, 0, chatNotWaiting
	}
	wait, err := resumer.ActiveWait(ctx, tenant, executionID)
	switch {
	case err == nil:
	case errors.Is(err, repository.ErrNotFound), errors.Is(err, repository.ErrWaitNotFound), errors.Is(err, engine.ErrWaitNotFound):
		return handler.chatSessionAnswering(ctx, w, binding, tenant, key, session)
	default:
		handler.logger.Warn("a chat session's wait could not be read",
			"route", binding.Route, "workflow", binding.WorkflowID, "execution", executionID, "error", err)
		handler.refuseUnavailable(w, binding)
		return execution.Record{}, 0, chatRefused
	}
	if wait.WorkflowID != binding.WorkflowID {
		return execution.Record{}, 0, chatNotWaiting
	}
	if wait.Mode != engine.WaitModeChat || wait.ConsumedAt != nil {
		// Waiting on a timer or a form (due or not), or on the chat with the
		// wait already taken by another message: the run is still answering
		// the session's last message, which the stream follows for the chat
		// timeout. The message that took the wait arrived no later than it
		// took it, so that moment counts as the session's last message too.
		lastMessage := session.lastMessage
		if wait.ConsumedAt != nil && wait.ConsumedAt.After(lastMessage) {
			lastMessage = *wait.ConsumedAt
		}
		return handler.refuseWhileAnswering(ctx, w, binding, tenant, key, executionID, lastMessage)
	}
	if !time.Now().Before(wait.ExpiresAt) {
		return execution.Record{}, 0, chatNotWaiting
	}
	pause, ok, err := engine.ReadChatPause(ctx, resumer, wait)
	if err != nil {
		handler.logger.Warn("the items a chat session waits with could not be read",
			"route", binding.Route, "workflow", binding.WorkflowID, "execution", executionID, "error", err)
		handler.refuseUnavailable(w, binding)
		return execution.Record{}, 0, chatRefused
	}
	if !ok {
		return execution.Record{}, 0, chatNotWaiting
	}
	if len(message.files) > 0 {
		// The reply becomes the waiting node's output, and a message's files
		// are only stored for the run it starts.
		handler.count(binding.TenantID, metrics.WebhookRefused)
		problem(w, http.StatusUnsupportedMediaType, "This chat is waiting for a text reply: send it without files.")
		return execution.Record{}, 0, chatRefused
	}
	remember()
	_, record, err := resumer.ResumeItems(ctx, binding.TenantID, wait.ResumeToken, chatReplyOutput(pause.Items, message, caller), false)
	switch {
	case err == nil:
		return record, wait.RunCount, chatResumed
	case errors.Is(err, repository.ErrWaitCancelled):
		// The message starts a new run, as it does once the cancelled one is over.
		return execution.Record{}, 0, chatNotWaiting
	case errors.Is(err, repository.ErrWaitConsumed), errors.Is(err, engine.ErrWaitConsumed):
		// Another message of this session resumed the run first, or the
		// wait's limit passed between the look above and the resume. Only
		// the first is being answered; after the limit the message starts a
		// new run, as it does a moment later (see refuseWhileAnswering).
		if reader, ok := handler.runner.(ChatTimeoutReader); ok {
			if timedOut, err := reader.ChatWaitTimedOut(ctx, tenant, executionID); err == nil && timedOut {
				return execution.Record{}, 0, chatNotWaiting
			}
		}
		handler.count(binding.TenantID, metrics.WebhookRefused)
		problem(w, http.StatusConflict, chatBusyDetail)
		return execution.Record{}, 0, chatRefused
	case errors.Is(err, repository.ErrWaitExpired), errors.Is(err, engine.ErrWaitExpired),
		errors.Is(err, repository.ErrWaitNotFound), errors.Is(err, engine.ErrWaitNotFound):
		return execution.Record{}, 0, chatNotWaiting
	default:
		handler.logger.Error("a chat message could not resume its session's run",
			"route", binding.Route, "workflow", binding.WorkflowID, "execution", executionID, "error", err)
		handler.count(binding.TenantID, metrics.WebhookRefused)
		problem(w, http.StatusInternalServerError, "The message could not be delivered.")
		return execution.Record{}, 0, chatRefused
	}
}

// chatSessionAnswering decides for a session's run that waits on nothing:
// while it is still answering the previous message (queued or running) the
// message is refused with 409 (see refuseWhileAnswering), rather than
// starting a second run that would answer beside it and take the session
// over.
func (handler *Handler) chatSessionAnswering(ctx context.Context, w http.ResponseWriter, binding repository.WebhookBinding, tenant repository.TenantScope, key string, session chatSession) (execution.Record, int, chatResumeOutcome) {
	status, err := handler.executionStatus(ctx, tenant, session.executionID)
	switch {
	case err == nil:
	case errors.Is(err, repository.ErrNotFound):
		// Deleted with its history: nothing is answering.
		return execution.Record{}, 0, chatNotWaiting
	default:
		handler.logger.Warn("a chat session's last run could not be read",
			"route", binding.Route, "workflow", binding.WorkflowID, "execution", session.executionID, "error", err)
		handler.refuseUnavailable(w, binding)
		return execution.Record{}, 0, chatRefused
	}
	if status != execution.StatusQueued && status != execution.StatusRunning {
		return execution.Record{}, 0, chatNotWaiting
	}
	return handler.refuseWhileAnswering(ctx, w, binding, tenant, key, session.executionID, session.lastMessage)
}

// refuseWhileAnswering answers 409 to a message whose session's run is still
// answering the previous one, while that message arrived less than the chat
// timeout ago: the stream that answers it is still open, or the visitor has
// not yet been told it gave up. After that the run is left to finish on its
// own, and the message starts a new one. A session whose last message is not
// known (a store that keeps no expiry) is not refused, as a run's activity
// alone cannot tell a stuck run from a slow one.
//
// lastMessage is what the claim said when this message first read it. Another
// message of the session may have arrived since: it renews the claim, then
// takes the wait, and the run is queued again. Read in that order, between
// this message's claim read and its wait read, the run looks busy while the
// claim this message holds says the conversation went quiet long ago, and
// the message would start a second run that takes the session over. So a
// decision to let the message through is checked against the claim read
// again: the other message renewed it before it took the wait this message
// found taken.
//
// A run whose last question went unanswered until its limit is not answering
// anybody, however lately the session's last message arrived: that message's
// answer ended with the question, and the run has gone on without a reply.
// The message starts a new run beside it.
func (handler *Handler) refuseWhileAnswering(ctx context.Context, w http.ResponseWriter, binding repository.WebhookBinding, tenant repository.TenantScope, key, executionID string, lastMessage time.Time) (execution.Record, int, chatResumeOutcome) {
	if reader, ok := handler.runner.(ChatTimeoutReader); ok {
		timedOut, err := reader.ChatWaitTimedOut(ctx, tenant, executionID)
		if err != nil {
			handler.logger.Warn("whether a chat session's last question timed out could not be read",
				"route", binding.Route, "workflow", binding.WorkflowID, "execution", executionID, "error", err)
			handler.refuseUnavailable(w, binding)
			return execution.Record{}, 0, chatRefused
		}
		if timedOut {
			return execution.Record{}, 0, chatNotWaiting
		}
	}
	timeout := handler.limits.ChatTimeout
	if timeout <= 0 {
		timeout = defaultChatTimeout
	}
	answering := func(at time.Time) bool { return !at.IsZero() && time.Since(at) < timeout }
	if !answering(lastMessage) {
		reread, err := handler.rereadLastMessage(ctx, binding, key)
		if err != nil {
			handler.logger.Warn("a chat session's last message could not be read again",
				"route", binding.Route, "workflow", binding.WorkflowID, "error", err)
			handler.refuseUnavailable(w, binding)
			return execution.Record{}, 0, chatRefused
		}
		if !answering(reread) {
			return execution.Record{}, 0, chatNotWaiting
		}
	}
	handler.count(binding.TenantID, metrics.WebhookRefused)
	problem(w, http.StatusConflict, chatBusyDetail)
	return execution.Record{}, 0, chatRefused
}

// chatReplyOutput is the waiting node's output: each item it was given, with
// the reply's fields in place of the chat fields it carried, so an AI Agent
// after it reads the reply as $json.chatInput. A field the reply does not
// carry (metadata, user for a caller with no account) is removed rather than
// left from an earlier message, and so are the earlier message's files, in
// the item's files list and as the binaries it names. The item's other
// binaries and where it came from (its paired item) are kept.
func chatReplyOutput(items []workflow.Item, message chatMessage, caller ChatCaller) workflow.NodeOutput {
	if len(items) == 0 {
		items = []workflow.Item{{JSON: map[string]any{}}}
	}
	reply := message.item(caller)
	merged := make([]workflow.Item, 0, len(items))
	for _, item := range items {
		fields := make(map[string]any, len(item.JSON)+len(reply))
		for key, value := range item.JSON {
			switch key {
			case "action", "sessionId", "chatInput", "metadata", "files", "user", ChatFilesKey:
				continue
			}
			fields[key] = value
		}
		for key, value := range reply {
			fields[key] = value
		}
		merged = append(merged, workflow.Item{JSON: fields, Binary: withoutChatFiles(item), Paired: item.Paired})
	}
	return workflow.NodeOutput{merged}
}

// ChatReplyOutput is the waiting node's output for a reply sent from the
// editor's test chat, which answers a run the editor's own message started:
// the same items chatReplyOutput builds for the public chat, from a text
// reply with no files, metadata or account.
func ChatReplyOutput(items []workflow.Item, sessionID, chatInput string) workflow.NodeOutput {
	return chatReplyOutput(items, chatMessage{action: ChatActionSend, sessionID: sessionID, chatInput: chatInput}, ChatCaller{})
}

// withoutChatFiles is an item's binaries less the ones its files list names:
// the files the earlier message brought, which the Chat Trigger stored.
func withoutChatFiles(item workflow.Item) map[string]workflow.BinaryRef {
	if len(item.Binary) == 0 {
		return nil
	}
	dropped := map[string]bool{}
	files, _ := item.JSON["files"].([]any)
	for _, entry := range files {
		file, _ := entry.(map[string]any)
		if key, ok := file["binaryKey"].(string); ok {
			dropped[key] = true
		}
	}
	kept := make(map[string]workflow.BinaryRef, len(item.Binary))
	for key, reference := range item.Binary {
		if !dropped[key] {
			kept[key] = reference
		}
	}
	if len(kept) == 0 {
		return nil
	}
	return kept
}

// chatMessageOf reads the message a node run sent, if it is a Respond to
// Chat node's run.
func chatMessageOf(run execution.NodeRun) (string, bool) {
	if len(run.Response) == 0 {
		return "", false
	}
	var detail map[string]json.RawMessage
	if json.Unmarshal(run.Response, &detail) != nil {
		return "", false
	}
	raw, present := detail["chatMessage"]
	if !present {
		return "", false
	}
	var text string
	if json.Unmarshal(raw, &text) != nil {
		return "", false
	}
	return text, true
}

// sentChatMessages are the messages a run's Respond to Chat nodes sent after
// its first since node runs, in the order they ran.
func sentChatMessages(record execution.Record, since int) []sentChatMessage {
	runs := make([]execution.NodeRun, 0, len(record.NodeRuns))
	for _, run := range record.NodeRuns {
		if run.Sequence > since && run.Status == execution.StatusSucceeded {
			runs = append(runs, run)
		}
	}
	sort.SliceStable(runs, func(i, j int) bool { return runs[i].Sequence < runs[j].Sequence })
	messages := make([]sentChatMessage, 0, 2)
	for _, run := range runs {
		if text, ok := chatMessageOf(run); ok {
			messages = append(messages, sentChatMessage{key: run.NodeID + "#" + strconv.Itoa(run.Sequence), text: text})
		}
	}
	return messages
}

type sentChatMessage struct {
	// key is the message's own, so two messages of one node (in a loop) are
	// two messages to the widget, not one growing one.
	key  string
	text string
}

// chatMessagesSince are the messages a run's Respond to Chat nodes sent after
// its first since node runs: read narrowly where the runner offers it, and
// from the whole record otherwise.
func (handler *Handler) chatMessagesSince(ctx context.Context, tenant repository.TenantScope, executionID string, since int) ([]sentChatMessage, error) {
	if reader, ok := handler.runner.(ChatMessageReader); ok {
		runs, err := reader.ChatMessagesAfter(ctx, tenant, executionID, since)
		if err != nil {
			return nil, err
		}
		return sentChatMessages(execution.Record{NodeRuns: runs}, since), nil
	}
	record, err := handler.runner.Get(ctx, tenant, executionID)
	if err != nil {
		return nil, err
	}
	return sentChatMessages(record, since), nil
}

// extendChatSession keeps the session remembered until at least until, while
// its claim still names executionID: a run that pauses on a wait outlasting
// the claim stays resumable for as long as it waits. The engine does the same
// as the run suspends; a run that got there before the chat had pointed the
// claim at it is what this is for. The stream calls it on every chat pause it
// sees, and once more as it ends without one (see keepChatSessionLeft), with the wait's end plus chatWaitMargin, which
// with the default wait outlasts the claim whenever the run took any time to
// pause; the store only ever lengthens the claim. It has an accept step's
// time of its own, and a store that cannot extend keeps the claim as it is.
func (handler *Handler) extendChatSession(r *http.Request, binding repository.WebhookBinding, key, executionID string, until time.Time) {
	extender, ok := handler.bindings.(deliveryExtender)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), acceptTimeout)
	defer cancel()
	if err := extender.ExtendDelivery(ctx, binding.TenantID, binding.Route, key, executionID, until); err != nil {
		handler.logger.Warn("a chat session could not be kept for its run's wait; a reply after the session's window starts a new run",
			"route", binding.Route, "workflow", binding.WorkflowID, "execution", executionID, "error", err)
	}
}

// keepChatSessionLeft keeps the session for a wait the stream did not see,
// because the visitor left or the chat timeout passed first. It runs after the
// claim names the run, and the engine stretches a claim that already does, so
// whichever of the two came last keeps it.
func (handler *Handler) keepChatSessionLeft(r *http.Request, binding repository.WebhookBinding, tenant repository.TenantScope, key, executionID string) {
	resumer, ok := handler.runner.(ChatResumer)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), acceptTimeout)
	defer cancel()
	wait, err := resumer.ActiveWait(ctx, tenant, executionID)
	if err != nil || wait.Mode != engine.WaitModeChat {
		return
	}
	handler.extendChatSession(r, binding, key, executionID, wait.ExpiresAt.Add(chatWaitMargin))
}

// streamChatResponders follows a run of a chat answered by Respond to Chat
// nodes and streams its messages, until it finishes or pauses on the chat.
// Each message is sent once, whichever read found it first. key is the
// session's claim, kept for as long as a wait the run pauses on lasts.
func (handler *Handler) streamChatResponders(w http.ResponseWriter, r, released *http.Request, binding repository.WebhookBinding, key string, record execution.Record, since int) {
	tenant := repository.TenantScope{ID: binding.TenantID}
	// settled is set once the run ended or its question was seen: a stream
	// that ends before either still has the session to keep.
	settled := false
	defer func() {
		if !settled {
			handler.keepChatSessionLeft(r, binding, tenant, key, record.ID)
		}
	}()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("X-Accel-Buffering", "no")
	w.Header().Del("Content-Length")
	w.WriteHeader(http.StatusOK)
	controller := http.NewResponseController(w)
	if controller.Flush() != nil {
		return
	}
	chunks := &chatChunks{w: w, controller: controller, now: time.Now}
	sent := map[string]bool{}
	send := func(messages []sentChatMessage) bool {
		for _, message := range messages {
			if sent[message.key] {
				continue
			}
			sent[message.key] = true
			if !chunks.item(message.key, message.text) || !chunks.finish() {
				return false
			}
		}
		return true
	}

	ctx := r.Context()
	timeout := handler.limits.ChatTimeout
	if timeout <= 0 {
		timeout = defaultChatTimeout
	}
	deadline := time.Now().Add(timeout)
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	keepAlive := time.NewTicker(streamKeepAlive)
	defer keepAlive.Stop()
	// lastWaitCheck is when the wait the run is in was last looked at: a
	// run waiting on a timer or a form is followed on, and looked at again
	// once a second rather than on every tick. lastProgressCheck is when a
	// running run's record was last read for the messages it sent so far.
	var lastWaitCheck time.Time
	lastProgressCheck := time.Now()
	for {
		select {
		case <-ctx.Done():
			// The caller left. The run goes on; a waiting run stays
			// resumable by the session's next message.
			return
		case <-keepAlive.C:
			if !chunks.idle() {
				return
			}
			continue
		case <-ticker.C:
		}
		status, err := handler.executionStatus(ctx, tenant, record.ID)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			chunks.fail(binding.NodeID, "Error in workflow")
			return
		}
		switch {
		case terminal(status):
			settled = true
			finished, held, err := handler.finishedRun(ctx, tenant, record.ID, answerFrom{responses: true, first: true})
			if err != nil {
				chunks.fail(binding.NodeID, unreadMessage(execution.Record{ID: record.ID, Status: status}))
				return
			}
			defer held.Close()
			chunks.held = held
			if !send(sentChatMessages(finished, since)) {
				return
			}
			switch {
			case finished.Status == execution.StatusCancelled && released.Context().Err() != nil && ctx.Err() == nil:
				chunks.fail(failedNodeID(finished, binding.NodeID), shutdownCancelledDetail)
			case finished.Status != execution.StatusSucceeded:
				chunks.fail(failedNodeID(finished, binding.NodeID), "Error in workflow")
			}
			return
		case status == execution.StatusRunning && time.Since(lastProgressCheck) >= time.Second:
			lastProgressCheck = time.Now()
			if messages, err := handler.chatMessagesSince(ctx, tenant, record.ID, since); err == nil {
				if !send(messages) {
					return
				}
			}
		case status == execution.StatusWaiting && time.Since(lastWaitCheck) >= time.Second:
			lastWaitCheck = time.Now()
			resumer, ok := handler.runner.(ChatResumer)
			if !ok {
				continue
			}
			wait, err := resumer.ActiveWait(ctx, tenant, record.ID)
			if err != nil {
				continue
			}
			if wait.Mode != engine.WaitModeChat {
				continue
			}
			pause, readable := engine.ChatPauseOf(wait)
			if !readable {
				chunks.fail(wait.NodeID, "Error in workflow")
				return
			}
			settled = true
			handler.extendChatSession(r, binding, key, record.ID, wait.ExpiresAt.Add(chatWaitMargin))
			messages, err := handler.chatMessagesSince(ctx, tenant, record.ID, since)
			if err != nil {
				chunks.fail(binding.NodeID, "Error in workflow")
				return
			}
			messages = append(messages, sentChatMessage{key: wait.NodeID + "#wait", text: pause.Message})
			send(messages)
			return
		}
		if time.Now().After(deadline) {
			// What the run said before the deadline is still the visitor's.
			if late, err := handler.chatMessagesSince(ctx, tenant, record.ID, since); err == nil {
				if !send(late) {
					return
				}
			}
			chunks.fail(binding.NodeID, "The workflow did not finish in time.")
			return
		}
	}
}
