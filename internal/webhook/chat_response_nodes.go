package webhook

import (
	"context"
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
// and by nothing else: the chat remembers, per route and session, the run its
// last message started (as a delivery claim under chatSessionKey, so the
// claim is tenant-scoped, purged with the tenant and pruned once it expires).
// The next message finds that run, and when it is waiting on a Respond to
// Chat node the message resumes it, as the node's output, instead of
// starting a new run. A run that finished, failed, or whose wait expired is
// not resumed: the message starts a new run, which the chat then remembers.
// Two messages racing for one wait resume it once: the store consumes a wait
// in one step, and the loser is refused with 409 rather than starting a
// second conversation beside the first.
//
// Messages are read from the run's record, where the runner keeps each one
// with its node's trace row (engine.ChatMessageEventName) and a waiting
// node's in its checkpoint, so a run on another worker answers the same.
// They therefore arrive when the run pauses or finishes, not as each node
// runs.

// ChatResumer is the slice of the engine a chat answered by Respond to Chat
// nodes resumes a waiting run with. The engine's Service implements it.
type ChatResumer interface {
	ActiveWait(ctx context.Context, tenant repository.TenantScope, executionID string) (repository.Wait, error)
	ResumeItems(ctx context.Context, callerTenant, token string, output workflow.NodeOutput, viaEmbed bool) (repository.Wait, execution.Record, error)
}

// chatSessionKey is the delivery identifier under which a chat remembers the
// run a session's last message started. A chat route takes no delivery
// header, so no caller-chosen identifier shares the namespace.
func chatSessionKey(sessionID string) string {
	return "chat-session:" + sessionID
}

// chatSessionWindow is how long a chat remembers a session's last run: as
// long as a wait may last, so a session's wait is never forgotten while it
// can still be answered — unless the session itself began longer ago than
// that, in which case the next message starts a new run.
const chatSessionWindow = engine.MaxWaitTTL

// ChatMessageDetail is the detail of a Respond to Chat node's message event,
// and what its trace row keeps as its Response.
type ChatMessageDetail struct {
	ChatMessage string `json:"chatMessage"`
}

// serveChatResponseNodes answers a message to a chat set to responseNodes:
// it resumes the session's waiting run, or starts a new one, and streams the
// messages that follow.
func (handler *Handler) serveChatResponseNodes(w http.ResponseWriter, r, released *http.Request, binding repository.WebhookBinding, message chatMessage, payload json.RawMessage) {
	tenant := repository.TenantScope{ID: binding.TenantID}
	key := chatSessionKey(message.sessionID)
	ctx := context.WithoutCancel(r.Context())
	owner, claimed, err := handler.bindings.ClaimDelivery(ctx, binding.TenantID, binding.Route, key, "", chatSessionWindow)
	remembered := err == nil
	if err != nil {
		// The session cannot be looked up, so it cannot be resumed: the
		// message starts a run of its own, which is what a chat without
		// waits would do.
		handler.logger.Warn("a chat session's last run could not be looked up",
			"route", binding.Route, "workflow", binding.WorkflowID, "error", err)
	}
	if remembered && !claimed && owner != "" {
		record, since, outcome := handler.resumeChatSession(ctx, w, binding, tenant, owner, message)
		switch outcome {
		case chatResumed:
			handler.count(binding.TenantID, metrics.WebhookAccepted)
			handler.streamChatResponders(w, r, released, binding, record, since)
			return
		case chatRefused:
			return
		}
	}
	record, queued := handler.queueDelivery(w, r, released, binding, payload)
	if !queued {
		return
	}
	if remembered {
		if err := handler.bindings.RecordDeliveryExecution(ctx, binding.TenantID, binding.Route, key, record.ID); err != nil {
			handler.logger.Warn("a chat session's run could not be remembered; its next message starts a new run",
				"route", binding.Route, "workflow", binding.WorkflowID, "execution", record.ID, "error", err)
		}
	}
	handler.streamChatResponders(w, r, released, binding, record, 0)
}

// chatResumeOutcome is what trying to resume a session's run came to.
type chatResumeOutcome int

const (
	// chatNotWaiting: the run is not waiting on the chat (finished, still
	// running, waiting on something else, or its wait expired), so the
	// message starts a new run.
	chatNotWaiting chatResumeOutcome = iota
	// chatResumed: the message resumed the run.
	chatResumed
	// chatRefused: the caller has been answered.
	chatRefused
)

// resumeChatSession resumes the run a session's last message started, when
// it is waiting on a Respond to Chat node. since is how many node runs the
// run had recorded before it paused, so the stream shows only what follows.
func (handler *Handler) resumeChatSession(ctx context.Context, w http.ResponseWriter, binding repository.WebhookBinding, tenant repository.TenantScope, executionID string, message chatMessage) (execution.Record, int, chatResumeOutcome) {
	resumer, ok := handler.runner.(ChatResumer)
	if !ok {
		return execution.Record{}, 0, chatNotWaiting
	}
	wait, err := resumer.ActiveWait(ctx, tenant, executionID)
	if err != nil || wait.Mode != engine.WaitModeChat || wait.ConsumedAt != nil ||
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
	_, record, err := resumer.ResumeItems(ctx, binding.TenantID, wait.ResumeToken, chatReplyOutput(pause.Items, message), false)
	switch {
	case err == nil:
		return record, wait.RunCount, chatResumed
	case errors.Is(err, repository.ErrWaitConsumed), errors.Is(err, engine.ErrWaitConsumed):
		// Another message of this session resumed the run first.
		handler.count(binding.TenantID, metrics.WebhookRefused)
		problem(w, http.StatusConflict, "This conversation is already answering a message. Wait for its reply, then send yours.")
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

// chatReplyOutput is the waiting node's output: each item it was given, with
// the reply's fields in place of the chat fields it carried, so an AI Agent
// after it reads the reply as $json.chatInput. A field the reply does not
// carry (metadata) is removed rather than left from an earlier message.
func chatReplyOutput(items []workflow.Item, message chatMessage) workflow.NodeOutput {
	if len(items) == 0 {
		items = []workflow.Item{{JSON: map[string]any{}}}
	}
	reply := message.item(ChatCaller{})
	merged := make([]workflow.Item, 0, len(items))
	for _, item := range items {
		fields := make(map[string]any, len(item.JSON)+len(reply))
		for key, value := range item.JSON {
			switch key {
			case "action", "sessionId", "chatInput", "metadata", "files":
				continue
			}
			fields[key] = value
		}
		for key, value := range reply {
			fields[key] = value
		}
		merged = append(merged, workflow.Item{JSON: fields})
	}
	return workflow.NodeOutput{merged}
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
	send := func(messages []sentChatMessage) bool {
		for _, message := range messages {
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
	// once a second rather than on every tick.
	var lastWaitCheck time.Time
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
			chunks.fail(binding.NodeID, "The workflow did not finish in time.")
			return
		}
	}
}
