package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
// tenant, route and delivery id, with how long each is kept.
type sessionBindings struct {
	repository.WebhookRepository
	mu      sync.Mutex
	claims  map[string]string
	windows map[string]time.Duration
	// renewals counts RenewDelivery calls per claim.
	renewals map[string]int
	// claimErr, when set, fails every claim.
	claimErr error
}

func newSessionBindings() *sessionBindings {
	return &sessionBindings{claims: map[string]string{}, windows: map[string]time.Duration{}, renewals: map[string]int{}}
}

func (store *sessionBindings) ClaimDelivery(_ context.Context, tenantID, route, deliveryID, executionID string, window time.Duration) (string, bool, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.claimErr != nil {
		return "", false, store.claimErr
	}
	key := tenantID + "|" + route + "|" + deliveryID
	if owner, found := store.claims[key]; found {
		return owner, false, nil
	}
	store.claims[key] = executionID
	store.windows[key] = window
	return executionID, true, nil
}

func (store *sessionBindings) RecordDeliveryExecution(_ context.Context, tenantID, route, deliveryID, executionID string) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.claims[tenantID+"|"+route+"|"+deliveryID] = executionID
	return nil
}

func (store *sessionBindings) RenewDelivery(_ context.Context, tenantID, route, deliveryID, executionID string, window time.Duration) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	key := tenantID + "|" + route + "|" + deliveryID
	if _, found := store.claims[key]; !found {
		return nil
	}
	store.claims[key] = executionID
	store.windows[key] = window
	store.renewals[key]++
	return nil
}

func (store *sessionBindings) ReleaseDelivery(_ context.Context, tenantID, route, deliveryID string) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	key := tenantID + "|" + route + "|" + deliveryID
	if store.claims[key] == "" {
		delete(store.claims, key)
		delete(store.windows, key)
	}
	return nil
}

// claim is the execution a session's claim points at, and whether there is one.
func (store *sessionBindings) claim(caller ChatCaller, sessionID string) (string, bool) {
	store.mu.Lock()
	defer store.mu.Unlock()
	owner, found := store.claims[streamTenant+"|route-chat|"+chatSessionKey(caller, sessionID)]
	return owner, found
}

// remember points a session at a run, as an earlier message would have.
func (store *sessionBindings) remember(caller ChatCaller, sessionID, executionID string) {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.claims[streamTenant+"|route-chat|"+chatSessionKey(caller, sessionID)] = executionID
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
	// queueFull refuses admission as a tenant at its queue bound is.
	queueFull bool
	// queueErr, waitErr and getErr fail QueueWebhook, ActiveWait and Get.
	queueErr, waitErr, getErr error
}

func (runner *sessionRunner) AdmitWebhook(context.Context, string) error {
	runner.mu.Lock()
	defer runner.mu.Unlock()
	if runner.queueFull {
		return execution.ErrTenantQueueFull
	}
	return nil
}

func (runner *sessionRunner) QueueWebhook(_ context.Context, binding repository.WebhookBinding, payload json.RawMessage) (execution.Record, error) {
	runner.mu.Lock()
	defer runner.mu.Unlock()
	if runner.queueErr != nil {
		return execution.Record{}, runner.queueErr
	}
	id := "run-" + string(rune('a'+len(runner.queued)))
	runner.queued = append(runner.queued, string(payload))
	record := &execution.Record{
		ID: id, TenantID: binding.TenantID, WorkflowID: binding.WorkflowID, Status: execution.StatusQueued,
		Input: payload, StartedAt: time.Now(),
	}
	runner.runs[id] = record
	runner.script(runner, record, false)
	return *record, nil
}

func (runner *sessionRunner) Get(_ context.Context, tenant repository.TenantScope, id string) (execution.Record, error) {
	runner.mu.Lock()
	defer runner.mu.Unlock()
	if runner.getErr != nil {
		return execution.Record{}, runner.getErr
	}
	record, found := runner.runs[id]
	if !found || record.TenantID != tenant.ID {
		return execution.Record{}, repository.ErrNotFound
	}
	return *record, nil
}

func (runner *sessionRunner) ActiveWait(_ context.Context, tenant repository.TenantScope, id string) (repository.Wait, error) {
	runner.mu.Lock()
	defer runner.mu.Unlock()
	if runner.waitErr != nil {
		return repository.Wait{}, runner.waitErr
	}
	wait, found := runner.waits[id]
	if !found || wait.TenantID != tenant.ID || wait.ConsumedAt != nil {
		return repository.Wait{}, repository.ErrNotFound
	}
	return *wait, nil
}

// set changes a run under the runner's lock, as a worker would.
func (runner *sessionRunner) set(id string, change func(record *execution.Record)) {
	runner.mu.Lock()
	defer runner.mu.Unlock()
	change(runner.runs[id])
}

// counts is how many runs were queued and resumed so far.
func (runner *sessionRunner) counts() (queued, resumed int) {
	runner.mu.Lock()
	defer runner.mu.Unlock()
	return len(runner.queued), len(runner.resumed)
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
	handler, runner, _ := newSessionChatWithStore(script)
	return handler, runner
}

func newSessionChatWithStore(script func(*sessionRunner, *execution.Record, bool)) (*Handler, *sessionRunner, *sessionBindings) {
	runner := &sessionRunner{runs: map[string]*execution.Record{}, waits: map[string]*repository.Wait{}, script: script}
	bindings := newSessionBindings()
	handler := NewHandler(bindings, runner, nil, nil, Limits{ChatTimeout: 5 * time.Second})
	return handler, runner, bindings
}

func sendChat(t *testing.T, handler *Handler, sessionID, text string) *httptest.ResponseRecorder {
	t.Helper()
	return sendChatAs(t, handler, ChatCaller{}, sessionID, text)
}

// sendChatAs sends a message as a caller the chat's sign-in admitted.
func sendChatAs(t *testing.T, handler *Handler, caller ChatCaller, sessionID, text string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/webhook/route-chat", nil)
	if caller != (ChatCaller{}) {
		withChatCaller(request, caller)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		serveChatMessage(handler, recorder, request, request, chatMessage{action: ChatActionSend, sessionID: sessionID, chatInput: text})
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the chat answer did not end")
	}
	return recorder
}

// serveChatMessage hands one message to the responseNodes path as serveChat
// does: with its trigger item built for the admitted caller.
func serveChatMessage(handler *Handler, w http.ResponseWriter, r, released *http.Request, message chatMessage) {
	binding := chatBinding(map[string]any{"options": map[string]any{"responseMode": ChatRespondNodes}})
	caller, _ := chatCallerFrom(r)
	payload, _ := json.Marshal(message.item(caller))
	handler.serveChatResponseNodes(w, r, released, binding, message, payload)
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

// Two messages of a session racing for its waiting run resume it once: both
// are sent at the same moment through the handler, against a runner that
// consumes a wait in one step as the store does (the store's own race is
// TestConcurrentResumesOfOneWaitGiveOneSuccess), and the loser is refused
// with 409 rather than starting a second run, whether it lost at the resume
// or found the run already answering the winner.
func TestRespondToChatRacingRepliesResumeOnce(t *testing.T) {
	t.Parallel()
	handler, runner := newSessionChat(func(runner *sessionRunner, record *execution.Record, resumed bool) {
		if resumed {
			// Still answering the winner while the loser arrives.
			record.Status = execution.StatusRunning
			record.NodeRuns = append(record.NodeRuns, execution.NodeRun{NodeID: "ask", Sequence: 1, StartedAt: time.Now()})
			return
		}
		runner.pause(record, "ask", "Sure?", map[string]any{}, time.Now().Add(time.Hour))
	})
	handler.limits.ChatTimeout = time.Second
	sendChat(t, handler, "s1", "hi")

	codes := make(chan int, 2)
	var start sync.WaitGroup
	start.Add(1)
	for _, text := range []string{"yes", "yes!"} {
		go func(text string) {
			start.Wait()
			codes <- sendChat(t, handler, "s1", text).Code
		}(text)
	}
	start.Done()
	statuses := map[int]int{<-codes: 1}
	statuses[<-codes]++
	if statuses[http.StatusOK] != 1 || statuses[http.StatusConflict] != 1 {
		t.Errorf("racing replies answered %v, want one 200 and one 409", statuses)
	}
	if queued, resumed := runner.counts(); queued != 1 || resumed != 1 {
		t.Errorf("queued %d runs and resumed %d, want 1 and 1", queued, resumed)
	}
}

// A reply that loses to the wait's deadline (the look-up still saw it
// waiting, the resume found it expired) is not refused: it starts a new run.
func TestRespondToChatStartsAnewWhenTheWaitExpiresAtTheResume(t *testing.T) {
	t.Parallel()
	handler, runner := newSessionChat(func(runner *sessionRunner, record *execution.Record, resumed bool) {
		if record.ID == "run-a" {
			runner.pause(record, "ask", "Sure?", map[string]any{}, time.Now().Add(-time.Minute))
			return
		}
		record.Status = execution.StatusSucceeded
		record.NodeRuns = []execution.NodeRun{sentRun("again", 2, "From the top")}
	})
	sendChat(t, handler, "s1", "hi")
	handler.runner = &lateExpiryRunner{sessionRunner: runner}
	again := sendChat(t, handler, "s1", "hello again")
	if queued, resumed := runner.counts(); queued != 2 || resumed != 0 {
		t.Errorf("an expired wait: queued %d, resumed %d, want 2 and 0", queued, resumed)
	}
	if !strings.Contains(again.Body.String(), "From the top") {
		t.Errorf("the new run answered %q", again.Body.String())
	}
}

// lateExpiryRunner shows every wait as still running for an hour, so only
// the resume itself finds it expired (repository.ErrWaitExpired).
type lateExpiryRunner struct {
	*sessionRunner
}

func (runner *lateExpiryRunner) ActiveWait(ctx context.Context, tenant repository.TenantScope, id string) (repository.Wait, error) {
	wait, err := runner.sessionRunner.ActiveWait(ctx, tenant, id)
	wait.ExpiresAt = time.Now().Add(time.Hour)
	return wait, err
}

// The reply replaces every chat field of the waiting node's items, so a
// field of an earlier message never reads as the reply's: its text, its
// metadata, its files (listed, and as the binaries the list names), and who
// sent it, which is the replying caller or, for one with no account, nobody.
// The item's other binaries and its paired item are kept.
func TestChatReplyOutputReplacesTheChatFields(t *testing.T) {
	t.Parallel()
	paired := &workflow.PairedItem{SourceNodeID: "chat", ItemIndex: 0}
	waiting := []workflow.Item{{
		JSON: map[string]any{
			"chatInput": "old", "metadata": map[string]any{"page": "a"}, "output": "agent text",
			"files":      []any{map[string]any{"fileName": "a.png", "binaryKey": "data0"}},
			"user":       map[string]any{"id": "user-alice", "email": "alice@example.test"},
			ChatFilesKey: []any{},
		},
		Binary: map[string]workflow.BinaryRef{"data0": {FileName: "a.png"}, "report": {FileName: "report.pdf"}},
		Paired: paired,
	}}
	bob := ChatCaller{UserID: "user-bob", Email: "bob@example.test"}
	output := chatReplyOutput(waiting, chatMessage{action: ChatActionSend, sessionID: "s1", chatInput: "new"}, bob)
	reply := output[0][0]
	if reply.JSON["chatInput"] != "new" || reply.JSON["output"] != "agent text" {
		t.Errorf("reply = %v", reply.JSON)
	}
	for _, stale := range []string{"metadata", "files", ChatFilesKey} {
		if _, present := reply.JSON[stale]; present {
			t.Errorf("reply kept the earlier message's %s: %v", stale, reply.JSON)
		}
	}
	if user, _ := reply.JSON["user"].(map[string]any); user["id"] != "user-bob" || user["email"] != "bob@example.test" {
		t.Errorf("reply user = %v, want the replying caller", reply.JSON["user"])
	}
	if _, present := reply.Binary["data0"]; present || reply.Binary["report"].FileName != "report.pdf" {
		t.Errorf("reply binaries = %v, want the earlier message's file gone and the rest kept", reply.Binary)
	}
	if reply.Paired != paired {
		t.Errorf("reply paired item = %v, want the waiting item's", reply.Paired)
	}

	anonymous := chatReplyOutput(waiting, chatMessage{action: ChatActionSend, sessionID: "s1", chatInput: "new"}, ChatCaller{})
	if _, present := anonymous[0][0].JSON["user"]; present {
		t.Errorf("a reply with no account kept the earlier sender: %v", anonymous[0][0].JSON["user"])
	}
}

// greetingScript pauses each new run on a question naming who started it, and
// ends a resumed run with a message naming who replied: what streams to a
// caller shows whose run it came from.
func greetingScript(runner *sessionRunner, record *execution.Record, resumed bool) {
	if resumed {
		var output workflow.NodeOutput
		_ = json.Unmarshal(runner.resumed[len(runner.resumed)-1], &output)
		user, _ := output[0][0].JSON["user"].(map[string]any)
		record.Status = execution.StatusSucceeded
		record.NodeRuns = append(record.NodeRuns, sentRun("thanks", 3, fmt.Sprintf("Thanks, %v", user["email"])))
		return
	}
	var trigger map[string]any
	_ = json.Unmarshal(record.Input, &trigger)
	user, _ := trigger["user"].(map[string]any)
	runner.pause(record, "ask", fmt.Sprintf("Order number for %v?", user["email"]), trigger, time.Now().Add(time.Hour))
}

// A chat that requires a sign-in keeps each account's conversation to itself:
// Bob sending Alice's session id does not resume Alice's waiting run, and
// nothing of her run streams to him; he gets a run of his own. Alice's reply
// still resumes hers, and the reply carries her as its sender.
func TestRespondToChatSessionBelongsToTheSignedInCaller(t *testing.T) {
	t.Parallel()
	handler, runner := newSessionChat(greetingScript)
	alice := ChatCaller{UserID: "user-alice", Email: "alice@example.test"}
	bob := ChatCaller{UserID: "user-bob", Email: "bob@example.test"}

	if body := sendChatAs(t, handler, alice, "shared", "hi").Body.String(); !strings.Contains(body, "Order number for alice@example.test?") {
		t.Fatalf("Alice's first answer = %q", body)
	}
	bobs := sendChatAs(t, handler, bob, "shared", "A-1")
	if queued, resumed := runner.counts(); queued != 2 || resumed != 0 {
		t.Fatalf("Bob's message with Alice's session: queued %d runs and resumed %d, want a run of his own (2 and 0)", queued, resumed)
	}
	if body := bobs.Body.String(); strings.Contains(body, "alice") || !strings.Contains(body, "Order number for bob@example.test?") {
		t.Errorf("Bob was answered %q, want only his own run's question", body)
	}
	alices := sendChatAs(t, handler, alice, "shared", "A-2")
	if queued, resumed := runner.counts(); queued != 2 || resumed != 1 {
		t.Fatalf("Alice's reply: queued %d runs and resumed %d, want her run resumed (2 and 1)", queued, resumed)
	}
	if body := alices.Body.String(); !strings.Contains(body, "Thanks, alice@example.test") {
		t.Errorf("Alice's resumed answer = %q, want her run's reply naming her", body)
	}
}

// The key a session is remembered under fits webhook_deliveries.delivery_id
// (varchar(128)) for the longest session id and a signed-in account, and
// tells sessions and accounts apart.
func TestChatSessionKeyFitsTheDeliveryColumn(t *testing.T) {
	t.Parallel()
	longest := strings.Repeat("s", MaxChatSessionIDLength)
	caller := ChatCaller{UserID: strings.Repeat("u", 64), Email: "someone@example.test"}
	for _, key := range []string{chatSessionKey(caller, longest), chatSessionKey(ChatCaller{}, longest)} {
		if len(key) > 128 || !strings.HasPrefix(key, chatSessionKeyPrefix) {
			t.Errorf("key %q is %d characters, want at most 128 under %q", key, len(key), chatSessionKeyPrefix)
		}
	}
	keys := map[string]bool{
		chatSessionKey(ChatCaller{}, "s1"):                        true,
		chatSessionKey(ChatCaller{}, "s2"):                        true,
		chatSessionKey(ChatCaller{UserID: "a"}, "s1"):             true,
		chatSessionKey(ChatCaller{UserID: "b"}, "s1"):             true,
		chatSessionKey(ChatCaller{UserID: "a:s"}, "1"):            true,
		chatSessionKey(ChatCaller{UserID: "a"}, ":s1"):            true,
		chatSessionKey(ChatCaller{UserID: "a", Email: "x"}, "s1"): true,
	}
	if len(keys) != 6 {
		t.Errorf("%d distinct keys, want 6 (the email is not part of the key, the account and the session are)", len(keys))
	}
}

// A message while the session's run is still answering the previous one
// (queued or running, active within the chat timeout) is refused with 409:
// no second run starts and the session stays with the first. A run silent
// for longer than the timeout is presumed stuck, and the message starts anew.
func TestRespondToChatRefusesAMessageWhileTheRunStillAnswers(t *testing.T) {
	t.Parallel()
	for _, status := range []execution.Status{execution.StatusQueued, execution.StatusRunning} {
		handler, runner, bindings := newSessionChatWithStore(func(_ *sessionRunner, record *execution.Record, _ bool) {
			record.Status = execution.StatusSucceeded
		})
		runner.runs["run-busy"] = &execution.Record{ID: "run-busy", TenantID: streamTenant, WorkflowID: "wf-chat", Status: status, StartedAt: time.Now()}
		bindings.remember(ChatCaller{}, "s1", "run-busy")

		refused := sendChat(t, handler, "s1", "are you there?")
		if refused.Code != http.StatusConflict || !strings.Contains(refused.Body.String(), "still being answered") {
			t.Errorf("%s: answered %d %q, want 409 saying the previous message is still being answered", status, refused.Code, refused.Body.String())
		}
		if refused.Header().Get("Content-Type") != "application/problem+json" {
			t.Errorf("%s: Content-Type = %q, want a problem", status, refused.Header().Get("Content-Type"))
		}
		if queued, _ := runner.counts(); queued != 0 {
			t.Errorf("%s: queued %d runs, want none beside the one answering", status, queued)
		}
		if owner, _ := bindings.claim(ChatCaller{}, "s1"); owner != "run-busy" {
			t.Errorf("%s: the session moved to %q, want it kept on the answering run", status, owner)
		}

		// Silent past the timeout: presumed stuck.
		runner.set("run-busy", func(record *execution.Record) { record.StartedAt = time.Now().Add(-time.Hour) })
		if again := sendChat(t, handler, "s1", "hello?"); again.Code != http.StatusOK {
			t.Errorf("%s: a message after a stuck run answered %d, want a new run", status, again.Code)
		}
		if queued, _ := runner.counts(); queued != 1 {
			t.Errorf("%s: after a stuck run, queued %d runs, want 1", status, queued)
		}
	}
}

// A store that cannot say where the session stands answers 503, and never
// starts a run beside one that may be waiting.
func TestRespondToChatAnswers503WhenTheSessionCannotBeRead(t *testing.T) {
	t.Parallel()
	unreachable := errors.New("connection refused")
	for name, fail := range map[string]func(*sessionRunner, *sessionBindings){
		"the session's claim": func(_ *sessionRunner, bindings *sessionBindings) { bindings.claimErr = unreachable },
		"the run's wait":      func(runner *sessionRunner, _ *sessionBindings) { runner.waitErr = unreachable },
		"the run itself":      func(runner *sessionRunner, _ *sessionBindings) { runner.getErr = unreachable },
	} {
		handler, runner, bindings := newSessionChatWithStore(func(_ *sessionRunner, record *execution.Record, _ bool) {
			record.Status = execution.StatusSucceeded
		})
		runner.runs["run-earlier"] = &execution.Record{ID: "run-earlier", TenantID: streamTenant, WorkflowID: "wf-chat", Status: execution.StatusSucceeded}
		bindings.remember(ChatCaller{}, "s1", "run-earlier")
		fail(runner, bindings)

		answer := sendChat(t, handler, "s1", "hi")
		if answer.Code != http.StatusServiceUnavailable || answer.Header().Get("Retry-After") == "" {
			t.Errorf("%s unreadable: answered %d (Retry-After %q), want 503 with a retry hint", name, answer.Code, answer.Header().Get("Retry-After"))
		}
		if queued, resumed := runner.counts(); queued != 0 || resumed != 0 {
			t.Errorf("%s unreadable: queued %d and resumed %d, want nothing", name, queued, resumed)
		}
	}
}

// lockedRecorder is a response a test reads while the handler still writes it.
type lockedRecorder struct {
	mu       sync.Mutex
	recorder *httptest.ResponseRecorder
}

func (locked *lockedRecorder) Header() http.Header { return locked.recorder.Header() }

func (locked *lockedRecorder) Write(data []byte) (int, error) {
	locked.mu.Lock()
	defer locked.mu.Unlock()
	return locked.recorder.Write(data)
}

func (locked *lockedRecorder) WriteHeader(status int) {
	locked.mu.Lock()
	defer locked.mu.Unlock()
	locked.recorder.WriteHeader(status)
}

func (locked *lockedRecorder) Flush() {
	locked.mu.Lock()
	defer locked.mu.Unlock()
	locked.recorder.Flush()
}

func (locked *lockedRecorder) body() string {
	locked.mu.Lock()
	defer locked.mu.Unlock()
	return locked.recorder.Body.String()
}

// A message a run sends while it still works ("One moment…") reaches the
// visitor before the run ends, once, and the rest follows in order.
func TestRespondToChatStreamsMessagesWhileTheRunWorks(t *testing.T) {
	t.Parallel()
	handler, runner := newSessionChat(func(_ *sessionRunner, record *execution.Record, _ bool) {
		record.Status = execution.StatusRunning
		record.NodeRuns = []execution.NodeRun{sentRun("wait", 2, "One moment…")}
	})
	response := &lockedRecorder{recorder: httptest.NewRecorder()}
	request := httptest.NewRequest(http.MethodPost, "/webhook/route-chat", nil)
	done := make(chan struct{})
	go func() {
		defer close(done)
		serveChatMessage(handler, response, request, request, chatMessage{action: ChatActionSend, sessionID: "s1", chatInput: "hi"})
	}()
	deadline := time.Now().Add(4 * time.Second)
	for !strings.Contains(response.body(), "One moment") {
		if time.Now().After(deadline) {
			t.Fatalf("the message sent while the run works never arrived: %q", response.body())
		}
		time.Sleep(20 * time.Millisecond)
	}
	runner.set("run-a", func(record *execution.Record) {
		record.Status = execution.StatusSucceeded
		record.NodeRuns = append(record.NodeRuns, sentRun("answer", 4, "Here it is"))
	})
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the chat answer did not end")
	}
	if got, want := chatSummary(t, ndjson(t, response.body())), "begin@n1 item@n1:One moment… end@n1 begin@n2 item@n2:Here it is end@n2"; got != want {
		t.Errorf("chunks = %s, want %s", got, want)
	}
}

// At the chat timeout the messages the run already sent are streamed before
// the timeout's error, not dropped with it.
func TestRespondToChatSendsWhatWasSaidBeforeTheDeadline(t *testing.T) {
	t.Parallel()
	handler, runner := newSessionChat(func(_ *sessionRunner, record *execution.Record, _ bool) {
		record.Status = execution.StatusRunning
	})
	handler.limits.ChatTimeout = 400 * time.Millisecond
	go func() {
		// Sent after the stream began and before the deadline, sooner than
		// the record is read again while the run works.
		time.Sleep(100 * time.Millisecond)
		runner.set("run-a", func(record *execution.Record) {
			record.NodeRuns = append(record.NodeRuns, sentRun("wait", 2, "Still looking"))
		})
	}()
	recorder := sendChat(t, handler, "s1", "hi")
	chunks := ndjson(t, recorder.Body.String())
	if got := chatSummary(t, chunks); !strings.HasPrefix(got, "begin@n1 item@n1:Still looking end@n1") {
		t.Errorf("chunks = %s, want the message before the timeout", got)
	}
	if last := chunks[len(chunks)-1]; last["type"] != "error" {
		t.Errorf("last chunk = %v, want the timeout's error", last)
	}
}

// A reply is admitted like a new message: a tenant at its queue bound or a
// server that stops refuses it before the wait is consumed, and a refused
// first message leaves no claim behind for the session.
func TestRespondToChatAdmitsAReplyLikeANewMessage(t *testing.T) {
	t.Parallel()
	handler, runner, bindings := newSessionChatWithStore(func(runner *sessionRunner, record *execution.Record, resumed bool) {
		if resumed {
			record.Status = execution.StatusSucceeded
			return
		}
		runner.pause(record, "ask", "Sure?", map[string]any{}, time.Now().Add(time.Hour))
	})
	sendChat(t, handler, "s1", "hi")
	runner.mu.Lock()
	runner.queueFull = true
	runner.mu.Unlock()

	full := sendChat(t, handler, "s1", "yes")
	if full.Code != http.StatusTooManyRequests || full.Header().Get("Retry-After") == "" {
		t.Errorf("a reply with the queue full answered %d, want 429 with a retry hint", full.Code)
	}
	if _, resumed := runner.counts(); resumed != 0 {
		t.Errorf("a refused reply resumed the run %d times, want the wait kept", resumed)
	}
	if fresh := sendChat(t, handler, "s2", "hello"); fresh.Code != http.StatusTooManyRequests {
		t.Errorf("a new session with the queue full answered %d, want 429", fresh.Code)
	}
	if owner, found := bindings.claim(ChatCaller{}, "s2"); found {
		t.Errorf("a refused first message left a claim (pointing at %q)", owner)
	}

	runner.mu.Lock()
	runner.queueFull = false
	runner.mu.Unlock()
	stopped, stop := context.WithCancel(context.Background())
	stop()
	request := httptest.NewRequest(http.MethodPost, "/webhook/route-chat", nil)
	released := request.WithContext(stopped)
	serveChatMessage(handler, httptest.NewRecorder(), request, released, chatMessage{action: ChatActionSend, sessionID: "s1", chatInput: "yes"})
	if _, resumed := runner.counts(); resumed != 0 {
		t.Errorf("a reply after the server stopped resumed the run %d times, want the wait kept", resumed)
	}

	if ok := sendChat(t, handler, "s1", "yes"); ok.Code != http.StatusOK {
		t.Errorf("the reply once admitted answered %d, want 200", ok.Code)
	}
	if _, resumed := runner.counts(); resumed != 1 {
		t.Errorf("the admitted reply resumed the run %d times, want once", resumed)
	}
}

// The session is remembered for as long as a chat wait lasts from its last
// message, not its first: every message, new run or reply, renews the claim
// for chatSessionWindow. A message whose run cannot be queued releases the
// claim it took.
func TestRespondToChatRenewsTheSessionWithEveryMessage(t *testing.T) {
	t.Parallel()
	if chatSessionWindow < engine.DefaultApprovalTTL || chatSessionWindow >= engine.MaxWaitTTL {
		t.Errorf("chatSessionWindow = %s, want a chat wait (%s) and a margin, not the longest wait (%s)",
			chatSessionWindow, engine.DefaultApprovalTTL, engine.MaxWaitTTL)
	}
	handler, runner, bindings := newSessionChatWithStore(func(runner *sessionRunner, record *execution.Record, resumed bool) {
		runner.pause(record, "ask", "And then?", map[string]any{}, time.Now().Add(time.Hour))
	})
	key := streamTenant + "|route-chat|" + chatSessionKey(ChatCaller{}, "s1")
	sendChat(t, handler, "s1", "hi")
	sendChat(t, handler, "s1", "more")
	bindings.mu.Lock()
	renewals, window, owner := bindings.renewals[key], bindings.windows[key], bindings.claims[key]
	bindings.mu.Unlock()
	if renewals != 2 || window != chatSessionWindow || owner != "run-a" {
		t.Errorf("after a message and a reply: %d renewals for %s pointing at %q, want 2 for %s at run-a",
			renewals, window, owner, chatSessionWindow)
	}
	if _, resumed := runner.counts(); resumed != 1 {
		t.Errorf("resumed %d times, want the reply to resume the run", resumed)
	}

	runner.mu.Lock()
	runner.queueErr = errors.New("database is locked")
	runner.mu.Unlock()
	if failed := sendChat(t, handler, "s9", "hi"); failed.Code != http.StatusInternalServerError {
		t.Errorf("a message that could not be queued answered %d, want 500", failed.Code)
	}
	if owner, found := bindings.claim(ChatCaller{}, "s9"); found {
		t.Errorf("a message that could not be queued left a claim (pointing at %q)", owner)
	}
}

// While the session's run waits, a message with files is refused with 415
// and the wait is kept: the reply becomes a node's output, and only the
// trigger stores a message's files.
func TestRespondToChatRefusesFilesWhileTheRunWaits(t *testing.T) {
	t.Parallel()
	handler, runner := newSessionChat(func(runner *sessionRunner, record *execution.Record, resumed bool) {
		if resumed {
			record.Status = execution.StatusSucceeded
			return
		}
		runner.pause(record, "ask", "Your receipt?", map[string]any{}, time.Now().Add(time.Hour))
	})
	sendChat(t, handler, "s1", "hi")
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/webhook/route-chat", nil)
	serveChatMessage(handler, recorder, request, request, chatMessage{
		action: ChatActionSend, sessionID: "s1", chatInput: "here",
		files: []chatFile{{name: "receipt.png", mimeType: "image/png", data: []byte("png")}},
	})
	if recorder.Code != http.StatusUnsupportedMediaType || !strings.Contains(recorder.Body.String(), "without files") {
		t.Errorf("a reply with files answered %d %q, want 415 asking for text", recorder.Code, recorder.Body.String())
	}
	if queued, resumed := runner.counts(); queued != 1 || resumed != 0 {
		t.Errorf("queued %d and resumed %d, want the wait kept and no new run", queued, resumed)
	}
	if again := sendChat(t, handler, "s1", "R-1"); again.Code != http.StatusOK {
		t.Errorf("the text reply answered %d, want the run resumed", again.Code)
	}
	if _, resumed := runner.counts(); resumed != 1 {
		t.Errorf("resumed %d times, want the text reply to resume the run", resumed)
	}
}

// A session pointing at a run of another workflow (its route moved to a
// different workflow since) never resumes that run: the message starts a run
// of the chat's own workflow.
func TestRespondToChatNeverResumesAnotherWorkflowsWait(t *testing.T) {
	t.Parallel()
	handler, runner, bindings := newSessionChatWithStore(func(_ *sessionRunner, record *execution.Record, _ bool) {
		record.Status = execution.StatusSucceeded
	})
	foreign := &execution.Record{ID: "run-foreign", TenantID: streamTenant, WorkflowID: "wf-other", Status: execution.StatusWaiting}
	runner.runs[foreign.ID] = foreign
	runner.pause(foreign, "ask", "Elsewhere?", map[string]any{}, time.Now().Add(time.Hour))
	bindings.remember(ChatCaller{}, "s1", foreign.ID)

	if answer := sendChat(t, handler, "s1", "hi"); strings.Contains(answer.Body.String(), "Elsewhere") {
		t.Errorf("the chat answered from another workflow's run: %q", answer.Body.String())
	}
	if queued, resumed := runner.counts(); queued != 1 || resumed != 0 {
		t.Errorf("queued %d and resumed %d, want a run of the chat's own workflow and nothing resumed", queued, resumed)
	}
}
