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
// chat then remembers. A run still answering the previous message (queued or
// running, and active within the chat timeout) is not forked: the message is
// refused with 409, and the visitor sends it again once the answer arrives.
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
// While the run works the record is read again about once a second, so a
// message sent before a slow step ("One moment…") reaches the visitor before
// the step ends.

// ChatResumer is the slice of the engine a chat answered by Respond to Chat
// nodes resumes a waiting run with. The engine's Service implements it.
type ChatResumer interface {
	ActiveWait(ctx context.Context, tenant repository.TenantScope, executionID string) (repository.Wait, error)
	ResumeItems(ctx context.Context, callerTenant, token string, output workflow.NodeOutput, viaEmbed bool) (repository.Wait, execution.Record, error)
}

// chatSessionKeyPrefix starts every delivery identifier a chat session is
// remembered under. A chat route takes no delivery header, so no
// caller-chosen identifier shares the namespace.
const chatSessionKeyPrefix = "chat-session:"

// chatSessionKey is the delivery identifier under which a chat remembers the
// run a session's last message started. It is a digest of the session and of
// the signed-in account, so another account's message never finds the run
// (it starts one of its own), and a session id of the longest allowed length
// still fits the store's delivery identifier (128 characters).
func chatSessionKey(caller ChatCaller, sessionID string) string {
	sum := sha256.Sum256([]byte(strconv.Itoa(len(caller.UserID)) + ":" + caller.UserID + "\x00" + sessionID))
	return chatSessionKeyPrefix + hex.EncodeToString(sum[:])
}

// chatSessionWindow is how long a chat remembers a session's last run after
// its last message: as long as a Respond to Chat node waits (the engine's
// default wait, which the node does not change), and an hour more for the
// run to get there. Every message renews it.
const chatSessionWindow = engine.DefaultApprovalTTL + time.Hour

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
	// The look-up, the resume and the renewal run on a context neither a
	// hang-up nor the stop ends, bounded like queueDelivery's accept step.
	accept, cancelAccept := context.WithTimeout(context.WithoutCancel(r.Context()), acceptTimeout)
	defer cancelAccept()
	owner, claimed, err := handler.bindings.ClaimDelivery(accept, binding.TenantID, binding.Route, key, "", chatSessionWindow)
	if err != nil {
		// Without the session's last run the message could only start a
		// second conversation beside a waiting one.
		handler.logger.Warn("a chat session's last run could not be looked up",
			"route", binding.Route, "workflow", binding.WorkflowID, "error", err)
		handler.refuseUnavailable(w, binding)
		return
	}
	if !claimed && owner != "" {
		record, since, outcome := handler.resumeChatSession(accept, w, binding, tenant, owner, message, caller)
		switch outcome {
		case chatResumed:
			handler.rememberChatSession(r, binding, key, record.ID)
			handler.count(binding.TenantID, metrics.WebhookAccepted)
			handler.streamChatResponders(w, r, released, binding, record, since)
			return
		case chatRefused:
			return
		}
	}
	cancelAccept()
	record, queued := handler.queueAdmitted(w, r, binding, payload)
	if !queued {
		if claimed {
			// Nothing ran, so the session is not left pointing at nothing.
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
	handler.streamChatResponders(w, r, released, binding, record, 0)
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
	// answering (finished, waiting on something else, its wait expired, or
	// silent for longer than the chat timeout), so the message starts a new
	// run.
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
func (handler *Handler) resumeChatSession(ctx context.Context, w http.ResponseWriter, binding repository.WebhookBinding, tenant repository.TenantScope, executionID string, message chatMessage, caller ChatCaller) (execution.Record, int, chatResumeOutcome) {
	resumer, ok := handler.runner.(ChatResumer)
	if !ok {
		return execution.Record{}, 0, chatNotWaiting
	}
	wait, err := resumer.ActiveWait(ctx, tenant, executionID)
	switch {
	case err == nil:
	case errors.Is(err, repository.ErrNotFound), errors.Is(err, repository.ErrWaitNotFound), errors.Is(err, engine.ErrWaitNotFound):
		return handler.chatSessionAnswering(ctx, w, binding, tenant, executionID)
	default:
		handler.logger.Warn("a chat session's wait could not be read",
			"route", binding.Route, "workflow", binding.WorkflowID, "execution", executionID, "error", err)
		handler.refuseUnavailable(w, binding)
		return execution.Record{}, 0, chatRefused
	}
	if wait.Mode != engine.WaitModeChat || wait.ConsumedAt != nil ||
		wait.WorkflowID != binding.WorkflowID || !time.Now().Before(wait.ExpiresAt) {
		return execution.Record{}, 0, chatNotWaiting
	}
	pause, ok := engine.ChatPauseOf(wait)
	if !ok {
		return execution.Record{}, 0, chatNotWaiting
	}
	if len(message.files) > 0 {
		// The reply becomes the waiting node's output, and only a run's own
		// trigger stores a message's files.
		handler.count(binding.TenantID, metrics.WebhookRefused)
		problem(w, http.StatusUnsupportedMediaType, "This chat is waiting for a text reply: send it without files.")
		return execution.Record{}, 0, chatRefused
	}
	_, record, err := resumer.ResumeItems(ctx, binding.TenantID, wait.ResumeToken, chatReplyOutput(pause.Items, message, caller), false)
	switch {
	case err == nil:
		return record, wait.RunCount, chatResumed
	case errors.Is(err, repository.ErrWaitConsumed), errors.Is(err, engine.ErrWaitConsumed):
		// Another message of this session resumed the run first.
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
// while it is still answering the previous message (queued or running, and
// active within the chat timeout) the message is refused with 409, rather
// than starting a second run that would answer beside it and take the
// session over. A run silent for longer is presumed stuck, and the message
// starts a new one.
func (handler *Handler) chatSessionAnswering(ctx context.Context, w http.ResponseWriter, binding repository.WebhookBinding, tenant repository.TenantScope, executionID string) (execution.Record, int, chatResumeOutcome) {
	record, err := handler.runner.Get(ctx, tenant, executionID)
	switch {
	case err == nil:
	case errors.Is(err, repository.ErrNotFound):
		// Deleted with its history: nothing is answering.
		return execution.Record{}, 0, chatNotWaiting
	default:
		handler.logger.Warn("a chat session's last run could not be read",
			"route", binding.Route, "workflow", binding.WorkflowID, "execution", executionID, "error", err)
		handler.refuseUnavailable(w, binding)
		return execution.Record{}, 0, chatRefused
	}
	if record.Status != execution.StatusQueued && record.Status != execution.StatusRunning {
		return execution.Record{}, 0, chatNotWaiting
	}
	timeout := handler.limits.ChatTimeout
	if timeout <= 0 {
		timeout = defaultChatTimeout
	}
	if time.Since(lastActivity(record)) >= timeout {
		return execution.Record{}, 0, chatNotWaiting
	}
	handler.count(binding.TenantID, metrics.WebhookRefused)
	problem(w, http.StatusConflict, chatBusyDetail)
	return execution.Record{}, 0, chatRefused
}

// lastActivity is the latest moment a run is known to have done something:
// when it was queued, or when a node of it last started or finished. A
// resumed run keeps its first queue time, so its node runs are what say it
// is at work again.
func lastActivity(record execution.Record) time.Time {
	latest := record.StartedAt
	for _, run := range record.NodeRuns {
		if run.StartedAt.After(latest) {
			latest = run.StartedAt
		}
		if run.FinishedAt != nil && run.FinishedAt.After(latest) {
			latest = *run.FinishedAt
		}
	}
	return latest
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

// streamChatResponders follows a run of a chat answered by Respond to Chat
// nodes and streams its messages, until it finishes or pauses on the chat.
// Each message is sent once, whichever read of the record found it first.
func (handler *Handler) streamChatResponders(w http.ResponseWriter, r, released *http.Request, binding repository.WebhookBinding, record execution.Record, since int) {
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
	tenant := repository.TenantScope{ID: binding.TenantID}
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
			finished, err := handler.runner.Get(ctx, tenant, record.ID)
			if err != nil {
				chunks.fail(binding.NodeID, "Error in workflow")
				return
			}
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
			if running, err := handler.runner.Get(ctx, tenant, record.ID); err == nil {
				if !send(sentChatMessages(running, since)) {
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
			paused, err := handler.runner.Get(ctx, tenant, record.ID)
			if err != nil {
				chunks.fail(binding.NodeID, "Error in workflow")
				return
			}
			messages := sentChatMessages(paused, since)
			messages = append(messages, sentChatMessage{key: wait.NodeID + "#wait", text: pause.Message})
			send(messages)
			return
		}
		if time.Now().After(deadline) {
			// What the run said before the deadline is still the visitor's.
			if late, err := handler.runner.Get(ctx, tenant, record.ID); err == nil {
				if !send(sentChatMessages(late, since)) {
					return
				}
			}
			chunks.fail(binding.NodeID, "The workflow did not finish in time.")
			return
		}
	}
}
