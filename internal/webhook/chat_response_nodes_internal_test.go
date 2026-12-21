package webhook

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// sessionBindings remembers delivery claims the way the store does, keyed by
// tenant, route and delivery id.
type sessionBindings struct {
	repository.WebhookRepository
	mu     sync.Mutex
	claims map[string]string
}

func (store *sessionBindings) ClaimDelivery(_ context.Context, tenantID, route, deliveryID, executionID string, _ time.Duration) (string, bool, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	key := tenantID + "|" + route + "|" + deliveryID
	if owner, found := store.claims[key]; found {
		return owner, false, nil
	}
	store.claims[key] = executionID
	return executionID, true, nil
}

func (store *sessionBindings) RecordDeliveryExecution(_ context.Context, tenantID, route, deliveryID, executionID string) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.claims[tenantID+"|"+route+"|"+deliveryID] = executionID
	return nil
}

// sessionRunner plays the engine for a chat answered by Respond to Chat
// nodes: each queued run is scripted by script, which receives the run's
// payload and says how it ends.
type sessionRunner struct {
	mu      sync.Mutex
	runs    map[string]*execution.Record
	waits   map[string]*repository.Wait
	queued  []string
	resumed []json.RawMessage
	// script decides what a run looks like once queued or resumed.
	script func(runner *sessionRunner, record *execution.Record, resumed bool)
}

func (runner *sessionRunner) QueueWebhook(_ context.Context, binding repository.WebhookBinding, payload json.RawMessage) (execution.Record, error) {
	runner.mu.Lock()
	defer runner.mu.Unlock()
	id := "run-" + string(rune('a'+len(runner.queued)))
	runner.queued = append(runner.queued, string(payload))
	record := &execution.Record{ID: id, TenantID: binding.TenantID, WorkflowID: binding.WorkflowID, Status: execution.StatusQueued}
	runner.runs[id] = record
	runner.script(runner, record, false)
	return *record, nil
}

func (runner *sessionRunner) Get(_ context.Context, tenant repository.TenantScope, id string) (execution.Record, error) {
	runner.mu.Lock()
	defer runner.mu.Unlock()
	record, found := runner.runs[id]
	if !found || record.TenantID != tenant.ID {
		return execution.Record{}, repository.ErrNotFound
	}
	return *record, nil
}

func (runner *sessionRunner) ActiveWait(_ context.Context, tenant repository.TenantScope, id string) (repository.Wait, error) {
	runner.mu.Lock()
	defer runner.mu.Unlock()
	wait, found := runner.waits[id]
	if !found || wait.TenantID != tenant.ID || wait.ConsumedAt != nil {
		return repository.Wait{}, repository.ErrNotFound
	}
	return *wait, nil
}

func (runner *sessionRunner) ResumeItems(_ context.Context, tenant, token string, output workflow.NodeOutput, _ bool) (repository.Wait, execution.Record, error) {
	runner.mu.Lock()
	defer runner.mu.Unlock()
	for id, wait := range runner.waits {
		if wait.ResumeToken != token || wait.TenantID != tenant {
			continue
		}
		if wait.ConsumedAt != nil {
			return repository.Wait{}, execution.Record{}, repository.ErrWaitConsumed
		}
		if !time.Now().Before(wait.ExpiresAt) {
			return repository.Wait{}, execution.Record{}, repository.ErrWaitExpired
		}
		now := time.Now()
		wait.ConsumedAt = &now
		encoded, _ := json.Marshal(output)
		runner.resumed = append(runner.resumed, encoded)
		record := runner.runs[id]
		record.Status = execution.StatusQueued
		runner.script(runner, record, true)
		return *wait, *record, nil
	}
	return repository.Wait{}, execution.Record{}, repository.ErrWaitNotFound
}

// pause parks a run on a Respond to Chat node that waits, as the engine does.
func (runner *sessionRunner) pause(record *execution.Record, nodeID, message string, input map[string]any, expires time.Time) {
	checkpoint, _ := json.Marshal(engine.Checkpoint{
		Version: 1, Mode: engine.WaitModeChat, SuspendNode: nodeID, ChatMessage: message,
		Input: workflow.NodeInput{"main": {{JSON: input}}},
	})
	record.Status = execution.StatusWaiting
	// The node runs persisted through the suspension, as the engine counts
	// them: the resumed segment's sequences follow.
	persisted := 0
	for _, run := range record.NodeRuns {
		persisted = max(persisted, run.Sequence)
	}
	runner.waits[record.ID] = &repository.Wait{
		TenantID: record.TenantID, ExecutionID: record.ID, WorkflowID: record.WorkflowID, NodeID: nodeID,
		Mode: engine.WaitModeChat, ResumeToken: "token-" + record.ID, Checkpoint: checkpoint,
		RunCount: persisted, ExpiresAt: expires,
	}
}

func sentRun(nodeID string, sequence int, message string) execution.NodeRun {
	response, _ := json.Marshal(ChatMessageDetail{ChatMessage: message})
	return execution.NodeRun{NodeID: nodeID, Sequence: sequence, Status: execution.StatusSucceeded, Response: response}
}

func newSessionChat(script func(*sessionRunner, *execution.Record, bool)) (*Handler, *sessionRunner) {
	runner := &sessionRunner{runs: map[string]*execution.Record{}, waits: map[string]*repository.Wait{}, script: script}
	bindings := &sessionBindings{claims: map[string]string{}}
	handler := NewHandler(bindings, runner, nil, nil, Limits{ChatTimeout: 5 * time.Second})
	return handler, runner
}

func sendChat(t *testing.T, handler *Handler, sessionID, text string) *httptest.ResponseRecorder {
	t.Helper()
	binding := chatBinding(map[string]any{"options": map[string]any{"responseMode": ChatRespondNodes}})
	message := chatMessage{action: ChatActionSend, sessionID: sessionID, chatInput: text}
	payload, _ := json.Marshal(message.item(ChatCaller{}))
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/webhook/route-chat", nil)
	done := make(chan struct{})
	go func() {
		defer close(done)
		handler.serveChatResponseNodes(recorder, request, request, binding, message, payload)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the chat answer did not end")
	}
	return recorder
}

// Each message a Respond to Chat node sent is a begin, an item and an end
// under a label of its own, in the order the run sent them.
func TestRespondToChatMessagesStreamInOrder(t *testing.T) {
	t.Parallel()
	handler, _ := newSessionChat(func(_ *sessionRunner, record *execution.Record, _ bool) {
		record.Status = execution.StatusSucceeded
		record.NodeRuns = []execution.NodeRun{
			sentRun("second", 3, "Second"),
			chatNodeRun("chat", 1, execution.StatusSucceeded, map[string]any{"chatInput": "hi"}),
			sentRun("first", 2, "First"),
		}
	})
	recorder := sendChat(t, handler, "s1", "hi")
	if got, want := chatSummary(t, ndjson(t, recorder.Body.String())), "begin@n1 item@n1:First end@n1 begin@n2 item@n2:Second end@n2"; got != want {
		t.Errorf("chunks = %s, want %s", got, want)
	}
}

// A run that sent nothing ends the stream with no item.
func TestRespondToChatWithNoMessageSendsNothing(t *testing.T) {
	t.Parallel()
	handler, _ := newSessionChat(func(_ *sessionRunner, record *execution.Record, _ bool) {
		record.Status = execution.StatusSucceeded
	})
	recorder := sendChat(t, handler, "s1", "hi")
	if chunks := ndjson(t, recorder.Body.String()); len(chunks) != 0 {
		t.Errorf("chunks = %v, want none", chunks)
	}
}

// A run that waits for the reply ends the stream with its question; the
// session's next message resumes it, merged onto the waiting node's item,
// and streams only what follows. Another session starts a run of its own.
func TestRespondToChatWaitsAndTheSameSessionResumes(t *testing.T) {
	t.Parallel()
	handler, runner := newSessionChat(func(runner *sessionRunner, record *execution.Record, resumed bool) {
		if !resumed {
			record.NodeRuns = []execution.NodeRun{sentRun("hello", 2, "Hello")}
			runner.pause(record, "ask", "Your name?", map[string]any{"chatInput": "hi", "sessionId": "s1", "kept": true}, time.Now().Add(time.Hour))
			return
		}
		record.Status = execution.StatusSucceeded
		record.NodeRuns = append(record.NodeRuns,
			execution.NodeRun{NodeID: "ask", Sequence: 3, Status: execution.StatusSucceeded},
			sentRun("thanks", 4, "Thanks"))
	})
	first := sendChat(t, handler, "s1", "hi")
	if got, want := chatSummary(t, ndjson(t, first.Body.String())), "begin@n1 item@n1:Hello end@n1 begin@n2 item@n2:Your name? end@n2"; got != want {
		t.Errorf("first answer = %s, want %s", got, want)
	}
	second := sendChat(t, handler, "s1", "Ada")
	if got, want := chatSummary(t, ndjson(t, second.Body.String())), "begin@n1 item@n1:Thanks end@n1"; got != want {
		t.Errorf("resumed answer = %s, want %s", got, want)
	}
	if len(runner.queued) != 1 || len(runner.resumed) != 1 {
		t.Fatalf("queued %d runs and resumed %d, want 1 and 1", len(runner.queued), len(runner.resumed))
	}
	var output workflow.NodeOutput
	if err := json.Unmarshal(runner.resumed[0], &output); err != nil || len(output) != 1 || len(output[0]) != 1 {
		t.Fatalf("resumed with %s", runner.resumed[0])
	}
	reply := output[0][0].JSON
	if reply["chatInput"] != "Ada" || reply["sessionId"] != "s1" || reply["action"] != ChatActionSend || reply["kept"] != true {
		t.Errorf("reply item = %v, want the reply's fields merged onto the waiting node's item", reply)
	}
	other := sendChat(t, handler, "s2", "hello?")
	if len(runner.queued) != 2 {
		t.Errorf("a message of another session queued %d runs in all, want 2", len(runner.queued))
	}
	if !strings.Contains(other.Body.String(), "Your name?") {
		t.Errorf("another session's new run answered %q", other.Body.String())
	}
}

// A wait already consumed by another message of the session refuses the
// second one, and an expired wait is not resumed: the message starts anew.
func TestRespondToChatResumesOnceAndNeverAnExpiredWait(t *testing.T) {
	t.Parallel()
	handler, runner := newSessionChat(func(runner *sessionRunner, record *execution.Record, resumed bool) {
		if resumed {
			record.Status = execution.StatusSucceeded
			return
		}
		runner.pause(record, "ask", "Sure?", map[string]any{}, time.Now().Add(time.Hour))
	})
	sendChat(t, handler, "s1", "hi")
	// Consumed between the look-up and the resume: the other message won.
	runner.mu.Lock()
	wait := runner.waits["run-a"]
	runner.mu.Unlock()
	if _, _, err := runner.ResumeItems(context.Background(), streamTenant, wait.ResumeToken, nil, false); err != nil {
		t.Fatalf("first resume: %v", err)
	}
	runner.mu.Lock()
	wait.ConsumedAt = nil // the look-up still sees it waiting
	consumed := time.Now()
	runner.mu.Unlock()
	racing := &raceRunner{sessionRunner: runner, consumedAt: consumed}
	handler.runner = racing
	refused := sendChat(t, handler, "s1", "yes")
	if refused.Code != http.StatusConflict {
		t.Errorf("a second resume answered %d, want 409", refused.Code)
	}

	expiring, runner2 := newSessionChat(func(runner *sessionRunner, record *execution.Record, resumed bool) {
		if record.ID == "run-a" {
			runner.pause(record, "ask", "Sure?", map[string]any{}, time.Now().Add(-time.Minute))
			return
		}
		record.Status = execution.StatusSucceeded
		record.NodeRuns = []execution.NodeRun{sentRun("again", 2, "From the top")}
	})
	sendChat(t, expiring, "s1", "hi")
	again := sendChat(t, expiring, "s1", "hello again")
	if len(runner2.queued) != 2 || len(runner2.resumed) != 0 {
		t.Errorf("an expired wait: queued %d, resumed %d, want 2 and 0", len(runner2.queued), len(runner2.resumed))
	}
	if !strings.Contains(again.Body.String(), "From the top") {
		t.Errorf("the new run answered %q", again.Body.String())
	}
}

// raceRunner reports the wait as waiting, then finds it consumed when the
// resume is made, as a second message racing the first does.
type raceRunner struct {
	*sessionRunner
	consumedAt time.Time
}

func (runner *raceRunner) ResumeItems(context.Context, string, string, workflow.NodeOutput, bool) (repository.Wait, execution.Record, error) {
	return repository.Wait{}, execution.Record{}, repository.ErrWaitConsumed
}

// The reply replaces every chat field of the waiting node's items, so a
// field of an earlier message never reads as the reply's.
func TestChatReplyOutputReplacesTheChatFields(t *testing.T) {
	t.Parallel()
	output := chatReplyOutput([]workflow.Item{{JSON: map[string]any{
		"chatInput": "old", "metadata": map[string]any{"page": "a"}, "files": []any{}, "output": "agent text",
	}}}, chatMessage{action: ChatActionSend, sessionID: "s1", chatInput: "new"})
	reply := output[0][0].JSON
	if reply["chatInput"] != "new" || reply["output"] != "agent text" {
		t.Errorf("reply = %v", reply)
	}
	for _, stale := range []string{"metadata", "files"} {
		if _, present := reply[stale]; present {
			t.Errorf("reply kept the earlier message's %s: %v", stale, reply)
		}
	}
}
