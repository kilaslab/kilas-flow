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

	"github.com/kilaslab/kilas-flow/internal/chatfiles"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/shutdown"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// sessionBindings remembers delivery claims the way the store does, keyed by
// tenant, route and delivery id, with how long each is kept.
type sessionBindings struct {
	repository.WebhookRepository
	mu      sync.Mutex
	claims  map[string]string
	windows map[string]time.Duration
	expires map[string]time.Time
	// renewals counts RenewDelivery calls per claim.
	renewals map[string]int
	// claimErr, when set, fails every claim.
	claimErr error
	// deadlines are the deadlines of the contexts each call was made on,
	// by method.
	deadlines map[string]time.Time
}

func newSessionBindings() *sessionBindings {
	return &sessionBindings{
		claims: map[string]string{}, windows: map[string]time.Duration{}, expires: map[string]time.Time{},
		renewals: map[string]int{}, deadlines: map[string]time.Time{},
	}
}

func (store *sessionBindings) noteDeadline(ctx context.Context, method string) {
	if deadline, ok := ctx.Deadline(); ok {
		store.deadlines[method] = deadline
	}
}

func (store *sessionBindings) ClaimDelivery(ctx context.Context, tenantID, route, deliveryID, executionID string, window time.Duration) (string, bool, error) {
	claim, claimed, err := store.ClaimDeliveryRecord(ctx, tenantID, route, deliveryID, executionID, window)
	return claim.ExecutionID, claimed, err
}

func (store *sessionBindings) ClaimDeliveryRecord(ctx context.Context, tenantID, route, deliveryID, executionID string, window time.Duration) (repository.DeliveryClaim, bool, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.noteDeadline(ctx, "claim")
	if store.claimErr != nil {
		return repository.DeliveryClaim{}, false, store.claimErr
	}
	key := tenantID + "|" + route + "|" + deliveryID
	if owner, found := store.claims[key]; found {
		return repository.DeliveryClaim{ExecutionID: owner, ExpiresAt: store.expires[key]}, false, nil
	}
	store.claims[key] = executionID
	store.windows[key] = window
	store.expires[key] = time.Now().Add(window)
	return repository.DeliveryClaim{ExecutionID: executionID, ExpiresAt: store.expires[key]}, true, nil
}

func (store *sessionBindings) ExtendDelivery(_ context.Context, tenantID, route, deliveryID, executionID string, until time.Time) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	key := tenantID + "|" + route + "|" + deliveryID
	if store.claims[key] == executionID && store.expires[key].Before(until) {
		store.expires[key] = until
	}
	return nil
}

func (store *sessionBindings) RecordDeliveryExecution(_ context.Context, tenantID, route, deliveryID, executionID string) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.claims[tenantID+"|"+route+"|"+deliveryID] = executionID
	return nil
}

func (store *sessionBindings) RenewDelivery(ctx context.Context, tenantID, route, deliveryID, executionID string, window time.Duration) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.noteDeadline(ctx, "renew")
	key := tenantID + "|" + route + "|" + deliveryID
	if _, found := store.claims[key]; !found {
		return repository.ErrNotFound
	}
	store.claims[key] = executionID
	store.windows[key] = window
	store.expires[key] = time.Now().Add(window)
	store.renewals[key]++
	return nil
}

func (store *sessionBindings) ReleaseDelivery(ctx context.Context, tenantID, route, deliveryID string) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.noteDeadline(ctx, "release")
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

// remember points a session at a run, as a message just now would have.
func (store *sessionBindings) remember(caller ChatCaller, sessionID, executionID string) {
	store.rememberAt(caller, sessionID, executionID, time.Now())
}

// rememberAt points a session at a run, as a message at lastMessage would
// have: the claim expires chatSessionWindow after it.
func (store *sessionBindings) rememberAt(caller ChatCaller, sessionID, executionID string, lastMessage time.Time) {
	store.mu.Lock()
	defer store.mu.Unlock()
	key := streamTenant + "|route-chat|" + chatSessionKey(caller, sessionID)
	store.claims[key] = executionID
	store.expires[key] = lastMessage.Add(chatSessionWindow)
}

// expiry is when a session's claim expires.
func (store *sessionBindings) expiry(caller ChatCaller, sessionID string) time.Time {
	store.mu.Lock()
	defer store.mu.Unlock()
	return store.expires[streamTenant+"|route-chat|"+chatSessionKey(caller, sessionID)]
}

// deadline is the deadline of the context a method was last called on.
func (store *sessionBindings) deadline(method string) time.Time {
	store.mu.Lock()
	defer store.mu.Unlock()
	return store.deadlines[method]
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
	// noRunsLeft refuses a run as a tenant that has used the month's is.
	noRunsLeft bool
	// queueErr, waitErr, getErr and timedOutErr fail QueueWebhook, ActiveWait,
	// Get and ChatWaitTimedOut.
	queueErr, waitErr, getErr, timedOutErr error
	// queueHook, when set, runs as QueueWebhook is called (a slow queue, a
	// caller hanging up mid-queue).
	queueHook func()
	// resumeHook, when set, runs as ResumeItems is called: what happens
	// between a message finding the wait open and taking it.
	resumeHook func()
}

func (runner *sessionRunner) AdmitWebhook(context.Context, string) error {
	runner.mu.Lock()
	defer runner.mu.Unlock()
	if runner.queueFull {
		return execution.ErrTenantQueueFull
	}
	return nil
}

func (runner *sessionRunner) AdmitMonth(context.Context, string) error {
	runner.mu.Lock()
	defer runner.mu.Unlock()
	if runner.noRunsLeft {
		return &execution.MonthlyLimitError{}
	}
	return nil
}

func (runner *sessionRunner) QueueWebhook(_ context.Context, binding repository.WebhookBinding, payload json.RawMessage) (execution.Record, error) {
	runner.mu.Lock()
	hook := runner.queueHook
	runner.mu.Unlock()
	if hook != nil {
		hook()
	}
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

// ChatWaitTimedOut says what the engine reads from the store: the run's last
// question was taken at its deadline or later, which only the limit does.
func (runner *sessionRunner) ChatWaitTimedOut(_ context.Context, tenant repository.TenantScope, id string) (bool, error) {
	runner.mu.Lock()
	defer runner.mu.Unlock()
	if runner.timedOutErr != nil {
		return false, runner.timedOutErr
	}
	wait, found := runner.waits[id]
	return found && wait.TenantID == tenant.ID && wait.Mode == engine.WaitModeChat &&
		wait.ConsumedAt != nil && !wait.ConsumedAt.Before(wait.ExpiresAt), nil
}

// passLimit settles a run's question as the engine does at its limit: the
// wait is taken and the run is queued to go on.
func (runner *sessionRunner) passLimit(id string) {
	runner.mu.Lock()
	defer runner.mu.Unlock()
	now := time.Now()
	runner.waits[id].ExpiresAt, runner.waits[id].ConsumedAt = now, &now
	runner.runs[id].Status = execution.StatusQueued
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
	hook := runner.resumeHook
	runner.mu.Unlock()
	if hook != nil {
		hook()
	}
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

		// The session's last message is older than the timeout: the stream
		// that answered it gave up, and the message starts a new run.
		bindings.rememberAt(ChatCaller{}, "s1", "run-busy", time.Now().Add(-time.Hour))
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

// Without runs left for the month a conversation that is under way goes on, and
// no other begins.
func TestRespondToChatAnswersAWaitingRunWithoutRunsLeft(t *testing.T) {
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
	runner.noRunsLeft = true
	runner.mu.Unlock()
	if reply := sendChat(t, handler, "s1", "yes"); reply.Code != http.StatusOK {
		t.Errorf("a reply to a waiting run = %d %s", reply.Code, reply.Body)
	}
	if queued, resumed := runner.counts(); queued != 1 || resumed != 1 {
		t.Errorf("%d runs were started and %d resumed, want one of each", queued, resumed)
	}
	fresh := sendChat(t, handler, "s2", "hello")
	if fresh.Code != http.StatusTooManyRequests || !strings.Contains(fresh.Body.String(), MonthlyLimitCode) {
		t.Errorf("a new conversation = %d %s, want 429", fresh.Code, fresh.Body)
	}
	if owner, found := bindings.claim(ChatCaller{}, "s2"); found {
		t.Errorf("the refused message left a claim (pointing at %q)", owner)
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
	stopped, stop := context.WithCancelCause(context.Background())
	stop(shutdown.ErrStopping)
	request := httptest.NewRequest(http.MethodPost, "/webhook/route-chat", nil)
	released := request.WithContext(stopped)
	refused := httptest.NewRecorder()
	serveChatMessage(handler, refused, request, released, chatMessage{action: ChatActionSend, sessionID: "s1", chatInput: "yes"})
	if refused.Code != http.StatusServiceUnavailable || refused.Header().Get("Retry-After") == "" {
		t.Errorf("a reply while the server stops answered %d (Retry-After %q), want 503 with a retry hint", refused.Code, refused.Header().Get("Retry-After"))
	}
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
		files: []chatfiles.File{{Name: "receipt.png", MimeType: "image/png", Data: []byte("png")}},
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

// Right after a reply resumes a run, the run is queued again with node runs
// from before its pause, however long the visitor took to reply. A second
// message then is still busy: the 409 window counts from the session's last
// message, not from what the run last did.
func TestRespondToChatRefusesAMessageRightAfterAReplyResumedTheRun(t *testing.T) {
	t.Parallel()
	handler, runner, bindings := newSessionChatWithStore(func(_ *sessionRunner, record *execution.Record, resumed bool) {
		if resumed {
			// Queued again and not yet picked up by a worker.
			record.Status = execution.StatusQueued
		}
	})
	long := time.Now().Add(-time.Hour)
	runner.runs["run-asked"] = &execution.Record{
		ID: "run-asked", TenantID: streamTenant, WorkflowID: "wf-chat", StartedAt: long,
		NodeRuns: []execution.NodeRun{{NodeID: "hello", Sequence: 1, Status: execution.StatusSucceeded, StartedAt: long}},
	}
	runner.pause(runner.runs["run-asked"], "ask", "Your name?", map[string]any{}, time.Now().Add(time.Hour))
	bindings.rememberAt(ChatCaller{}, "s1", "run-asked", long)

	ctx, hangUp := context.WithCancel(context.Background())
	defer hangUp()
	request := httptest.NewRequest(http.MethodPost, "/webhook/route-chat", nil).WithContext(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		serveChatMessage(handler, &lockedRecorder{recorder: httptest.NewRecorder()}, request, request, chatMessage{action: ChatActionSend, sessionID: "s1", chatInput: "Ada"})
	}()
	for deadline := time.Now().Add(4 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, resumed := runner.counts(); resumed == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the reply never resumed the run")
		}
	}
	second := sendChat(t, handler, "s1", "hello?")
	if second.Code != http.StatusConflict {
		t.Errorf("a message right after the resume answered %d, want 409 while the reply is answered", second.Code)
	}
	if queued, _ := runner.counts(); queued != 0 {
		t.Errorf("queued %d runs, want none beside the resumed one", queued)
	}
	hangUp()
	<-done
}

// Once the stream has given up on a run (the chat timeout after the message),
// the next message starts a new run, even while the stuck run still shows
// activity: no stream is left to deliver its answer.
func TestRespondToChatStartsAnewOnceTheStreamGaveUp(t *testing.T) {
	t.Parallel()
	handler, runner := newSessionChat(func(_ *sessionRunner, record *execution.Record, _ bool) {
		record.Status = execution.StatusRunning
	})
	handler.limits.ChatTimeout = 300 * time.Millisecond
	first := sendChat(t, handler, "s1", "hi")
	if chunks := ndjson(t, first.Body.String()); len(chunks) == 0 || chunks[len(chunks)-1]["type"] != "error" {
		t.Fatalf("first answer = %q, want the timeout's error", first.Body.String())
	}
	// The run is still at work and just did something.
	runner.set("run-a", func(record *execution.Record) {
		record.NodeRuns = append(record.NodeRuns, execution.NodeRun{NodeID: "slow", Sequence: 2, Status: execution.StatusRunning, StartedAt: time.Now()})
	})
	if second := sendChat(t, handler, "s1", "still there?"); second.Code != http.StatusOK {
		t.Errorf("a message after the stream gave up answered %d, want a new run", second.Code)
	}
	if queued, _ := runner.counts(); queued != 2 {
		t.Errorf("queued %d runs, want a second one after the first's stream gave up", queued)
	}
}

// A run waiting on a timer or a form is still answering the previous
// message: within the chat timeout of that message a new one is refused with
// 409 rather than forking the session; after it, the message starts a new
// run, and the waiting run finishes on its own.
func TestRespondToChatRefusesAMessageWhileTheRunWaitsOnATimer(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		mode    string
		expires time.Duration
	}{{engine.WaitModeInterval, time.Hour}, {engine.WaitModeInterval, -time.Second}, {engine.WaitModeForm, time.Hour}} {
		mode := c.mode
		if c.expires < 0 {
			mode += " (due)"
		}
		handler, runner, bindings := newSessionChatWithStore(func(_ *sessionRunner, record *execution.Record, _ bool) {
			record.Status = execution.StatusSucceeded
		})
		runner.runs["run-timer"] = &execution.Record{ID: "run-timer", TenantID: streamTenant, WorkflowID: "wf-chat", Status: execution.StatusWaiting, StartedAt: time.Now()}
		runner.waits["run-timer"] = &repository.Wait{
			TenantID: streamTenant, ExecutionID: "run-timer", WorkflowID: "wf-chat", NodeID: "pause",
			Mode: c.mode, ResumeToken: "token-timer", ExpiresAt: time.Now().Add(c.expires),
		}
		bindings.remember(ChatCaller{}, "s1", "run-timer")

		if refused := sendChat(t, handler, "s1", "and?"); refused.Code != http.StatusConflict {
			t.Errorf("%s: a message while the run waits answered %d, want 409", mode, refused.Code)
		}
		if queued, resumed := runner.counts(); queued != 0 || resumed != 0 {
			t.Errorf("%s: queued %d and resumed %d, want nothing", mode, queued, resumed)
		}

		bindings.rememberAt(ChatCaller{}, "s1", "run-timer", time.Now().Add(-time.Hour))
		if again := sendChat(t, handler, "s1", "and?"); again.Code != http.StatusOK {
			t.Errorf("%s: a message past the chat timeout answered %d, want a new run", mode, again.Code)
		}
		if queued, resumed := runner.counts(); queued != 1 || resumed != 0 {
			t.Errorf("%s: queued %d and resumed %d, want a new run and the wait left alone", mode, queued, resumed)
		}
	}
}

// A question nobody answered within its limit is over, and so is the
// visitor's part in that run: it goes on by itself, so the next message
// starts a new run at once, however lately the last one arrived and whatever
// the old run is doing. Without the limit's record the same message would be
// refused as answering beside the run (409).
func TestRespondToChatStartsAnewOnceTheQuestionsLimitPassed(t *testing.T) {
	t.Parallel()
	for name, goesOn := range map[string]func(*sessionRunner){
		"queued": func(*sessionRunner) {},
		"running": func(runner *sessionRunner) {
			runner.set("run-a", func(r *execution.Record) { r.Status = execution.StatusRunning })
		},
		"finished": func(runner *sessionRunner) {
			runner.set("run-a", func(r *execution.Record) { r.Status = execution.StatusSucceeded })
		},
	} {
		handler, runner := newSessionChat(func(runner *sessionRunner, record *execution.Record, _ bool) {
			if record.ID == "run-a" {
				runner.pause(record, "ask", "Which size?", map[string]any{}, time.Now().Add(time.Hour))
				return
			}
			record.Status = execution.StatusSucceeded
			record.NodeRuns = []execution.NodeRun{sentRun("hello", 2, "Hello again")}
		})
		if first := sendChat(t, handler, "s1", "a shirt"); !strings.Contains(first.Body.String(), "Which size?") {
			t.Fatalf("%s: first answer = %q, want the question", name, first.Body.String())
		}
		runner.passLimit("run-a")
		goesOn(runner)

		late := sendChat(t, handler, "s1", "Large")
		if late.Code != http.StatusOK || !strings.Contains(late.Body.String(), "Hello again") {
			t.Errorf("%s: a message after the limit answered %d %q, want a new run's answer", name, late.Code, late.Body.String())
		}
		if queued, resumed := runner.counts(); queued != 2 || resumed != 0 {
			t.Errorf("%s: queued %d and resumed %d, want a new run and nothing resumed", name, queued, resumed)
		}
	}
}

// A message that finds the question open and loses it to the limit before it
// can answer is not told to wait for an answer nobody gives: it starts a new
// run, as a message a moment later does.
func TestRespondToChatStartsAnewWhenTheLimitTakesTheWaitFirst(t *testing.T) {
	t.Parallel()
	handler, runner := newSessionChat(func(runner *sessionRunner, record *execution.Record, _ bool) {
		if record.ID == "run-a" {
			runner.pause(record, "ask", "Which size?", map[string]any{}, time.Now().Add(time.Hour))
			return
		}
		record.Status = execution.StatusSucceeded
		record.NodeRuns = []execution.NodeRun{sentRun("hello", 2, "Hello again")}
	})
	sendChat(t, handler, "s1", "a shirt")
	runner.mu.Lock()
	runner.resumeHook = func() { runner.passLimit("run-a") }
	runner.mu.Unlock()

	if late := sendChat(t, handler, "s1", "Large"); late.Code != http.StatusOK || !strings.Contains(late.Body.String(), "Hello again") {
		t.Errorf("a message the limit beat answered %d %q, want a new run's answer", late.Code, late.Body.String())
	}
	if queued, resumed := runner.counts(); queued != 2 || resumed != 0 {
		t.Errorf("queued %d and resumed %d, want a new run and nothing resumed", queued, resumed)
	}
}

// A run that went on past its limit and asked again is answered by the next
// message; and one whose record cannot be read refuses the message for now
// rather than guess.
func TestRespondToChatAfterALimitAnswersALaterQuestionAndRefusesWhenUnread(t *testing.T) {
	t.Parallel()
	ask := func(runner *sessionRunner, record *execution.Record, resumed bool) {
		if resumed {
			record.Status = execution.StatusSucceeded
			record.NodeRuns = []execution.NodeRun{sentRun("bye", 5, "Thanks")}
			return
		}
		runner.pause(record, "ask", "Which size?", map[string]any{}, time.Now().Add(time.Hour))
	}
	handler, runner := newSessionChat(ask)
	sendChat(t, handler, "s1", "a shirt")
	runner.passLimit("run-a")
	runner.set("run-a", func(record *execution.Record) {
		runner.pause(record, "again", "Still there?", map[string]any{}, time.Now().Add(time.Hour))
	})
	if answered := sendChat(t, handler, "s1", "yes"); !strings.Contains(answered.Body.String(), "Thanks") {
		t.Errorf("a message while the run asks again answered %q, want the run resumed", answered.Body.String())
	}

	handler, runner = newSessionChat(ask)
	sendChat(t, handler, "s1", "a shirt")
	runner.passLimit("run-a")
	runner.mu.Lock()
	runner.timedOutErr = errors.New("the database is unreachable")
	runner.mu.Unlock()
	if refused := sendChat(t, handler, "s1", "Large"); refused.Code != http.StatusServiceUnavailable {
		t.Errorf("a message whose run cannot be read answered %d, want 503", refused.Code)
	}
	if queued, _ := runner.counts(); queued != 1 {
		t.Errorf("queued %d runs, want none started on a guess", queued)
	}
}

// Two end users of one embed integration who pick the same session id hold
// two conversations: the embed subject is part of the session's key, and is
// never named as the item's user.
func TestRespondToChatKeepsEmbedEndUsersApart(t *testing.T) {
	t.Parallel()
	handler, runner := newSessionChat(func(runner *sessionRunner, record *execution.Record, resumed bool) {
		if resumed {
			record.Status = execution.StatusSucceeded
			return
		}
		runner.pause(record, "ask", "Your name?", map[string]any{}, time.Now().Add(time.Hour))
	})
	alice, bob := ChatCaller{Subject: "actor:alice"}, ChatCaller{Subject: "actor:bob"}
	sendChatAs(t, handler, alice, "s1", "hi")
	if answer := sendChatAs(t, handler, bob, "s1", "Bob"); !strings.Contains(answer.Body.String(), "Your name?") {
		t.Errorf("the second end user's message answered %q, want a run of its own", answer.Body.String())
	}
	if queued, resumed := runner.counts(); queued != 2 || resumed != 0 {
		t.Fatalf("queued %d and resumed %d, want two runs and no end user resuming another's", queued, resumed)
	}
	sendChatAs(t, handler, alice, "s1", "Alice")
	if _, resumed := runner.counts(); resumed != 1 {
		t.Errorf("resumed %d times, want the first end user's reply to resume their own run", resumed)
	}
	runner.mu.Lock()
	first := runner.queued[0]
	runner.mu.Unlock()
	if strings.Contains(first, "user") || strings.Contains(first, "alice") {
		t.Errorf("the trigger item %s names the embed subject, want no user", first)
	}

	if chatSessionKey(ChatCaller{UserID: "x"}, "s1") == chatSessionKey(ChatCaller{Subject: "x"}, "s1") {
		t.Error("an account and an embed subject with the same id share a session key")
	}
}

// A run that pauses on a wait outlasting the session's window keeps the
// session for as long as it waits, with a margin; a shorter wait leaves the
// claim as the message renewed it.
func TestRespondToChatKeepsTheSessionForALongWait(t *testing.T) {
	t.Parallel()
	for name, waitFor := range map[string]time.Duration{"a long wait": 3 * chatSessionWindow, "a short wait": time.Hour} {
		var expires time.Time
		handler, _, bindings := newSessionChatWithStore(func(runner *sessionRunner, record *execution.Record, _ bool) {
			expires = time.Now().Add(waitFor)
			runner.pause(record, "ask", "Your name?", map[string]any{}, expires)
		})
		sendChat(t, handler, "s1", "hi")
		got := bindings.expiry(ChatCaller{}, "s1")
		want := time.Now().Add(chatSessionWindow)
		if waitFor > chatSessionWindow {
			want = expires.Add(chatWaitMargin)
		}
		if got.Sub(want).Abs() > 5*time.Second {
			t.Errorf("%s: the session's claim expires at %v, want about %v", name, got, want)
		}
	}
	if chatWaitMargin+defaultChatTimeout >= chatSessionWindow {
		t.Errorf("chatWaitMargin %s with the chat timeout reaches the window %s: a claim stretched over a wait could read as busy once the wait ended",
			chatWaitMargin, chatSessionWindow)
	}
}

// A visitor who left before the run asked keeps the session for the whole
// wait too: the run may have paused before the claim named it, so neither the
// engine's own stretch nor the stream's look at the pause caught it.
func TestRespondToChatKeepsTheSessionForALongWaitOfAVisitorWhoLeft(t *testing.T) {
	t.Parallel()
	expires := time.Now().Add(3 * chatSessionWindow)
	handler, runner, bindings := newSessionChatWithStore(func(runner *sessionRunner, record *execution.Record, _ bool) {
		runner.pause(record, "ask", "Your name?", map[string]any{}, expires)
	})
	ctx, hangUp := context.WithCancel(context.Background())
	defer hangUp()
	runner.queueHook = hangUp
	request := httptest.NewRequest(http.MethodPost, "/webhook/route-chat", nil).WithContext(ctx)
	serveChatMessage(handler, httptest.NewRecorder(), request, request, chatMessage{action: ChatActionSend, sessionID: "s1", chatInput: "hi"})
	if owner, _ := bindings.claim(ChatCaller{}, "s1"); owner != "run-a" {
		t.Fatalf("the session names %q, want the run its message started", owner)
	}
	if got, want := bindings.expiry(ChatCaller{}, "s1"), expires.Add(chatWaitMargin); got.Sub(want).Abs() > time.Second {
		t.Errorf("the session's claim expires at %v, want %v", got, want)
	}
}

// A caller who hangs up while the run is queued leaves the session's claim
// as it is: the run may have been stored after all.
func TestRespondToChatKeepsTheClaimWhenTheCallerLeftMidQueue(t *testing.T) {
	t.Parallel()
	handler, runner, bindings := newSessionChatWithStore(func(_ *sessionRunner, record *execution.Record, _ bool) {
		record.Status = execution.StatusSucceeded
	})
	ctx, hangUp := context.WithCancel(context.Background())
	defer hangUp()
	runner.queueErr = errors.New("context canceled")
	runner.queueHook = hangUp
	request := httptest.NewRequest(http.MethodPost, "/webhook/route-chat", nil).WithContext(ctx)
	serveChatMessage(handler, httptest.NewRecorder(), request, request, chatMessage{action: ChatActionSend, sessionID: "s1", chatInput: "hi"})
	if _, found := bindings.claim(ChatCaller{}, "s1"); !found {
		t.Error("the claim was released though the caller left mid-queue")
	}
}

// The session's renewal and its release each get an accept step's time of
// their own, not what is left of the look-up's after a slow queue.
func TestRespondToChatRenewsAndReleasesOnTheirOwnAcceptTime(t *testing.T) {
	t.Parallel()
	for _, fails := range []bool{false, true} {
		handler, runner, bindings := newSessionChatWithStore(func(_ *sessionRunner, record *execution.Record, _ bool) {
			record.Status = execution.StatusSucceeded
		})
		runner.queueHook = func() { time.Sleep(50 * time.Millisecond) }
		method := "renew"
		if fails {
			runner.queueErr = errors.New("database is locked")
			method = "release"
		}
		sendChat(t, handler, "s1", "hi")
		claimed, after := bindings.deadline("claim"), bindings.deadline(method)
		if claimed.IsZero() || after.IsZero() {
			t.Fatalf("%s: deadlines claim %v and %s %v, want both bounded", method, claimed, method, after)
		}
		if after.Sub(claimed) < 40*time.Millisecond {
			t.Errorf("%s ran on a context ending %v after the look-up's, want its own accept time after the slow queue", method, after.Sub(claimed))
		}
	}
}

// narrowRunner is a sessionRunner that offers the narrow read of the
// messages a run sent, and counts whole-record reads.
type narrowRunner struct {
	*sessionRunner
	gets, narrow int
	afters       []int
}

func (runner *narrowRunner) Get(ctx context.Context, tenant repository.TenantScope, id string) (execution.Record, error) {
	runner.sessionRunner.mu.Lock()
	runner.gets++
	runner.sessionRunner.mu.Unlock()
	return runner.sessionRunner.Get(ctx, tenant, id)
}

// ExecutionState is the status read the stream polls, as the engine's.
func (runner *narrowRunner) ExecutionState(ctx context.Context, tenant repository.TenantScope, id string) (execution.Status, bool, error) {
	record, err := runner.sessionRunner.Get(ctx, tenant, id)
	return record.Status, false, err
}

func (runner *narrowRunner) ChatMessagesAfter(ctx context.Context, tenant repository.TenantScope, id string, after int) ([]execution.NodeRun, error) {
	record, err := runner.sessionRunner.Get(ctx, tenant, id)
	if err != nil {
		return nil, err
	}
	runner.sessionRunner.mu.Lock()
	runner.narrow++
	runner.afters = append(runner.afters, after)
	runner.sessionRunner.mu.Unlock()
	var runs []execution.NodeRun
	for _, run := range record.NodeRuns {
		if run.Sequence > after && len(run.Response) > 0 {
			runs = append(runs, execution.NodeRun{NodeID: run.NodeID, Sequence: run.Sequence, Status: run.Status, Response: run.Response})
		}
	}
	return runs, nil
}

// While a run works, its messages are polled through the narrow read where
// the runner offers it, never by reading the whole record.
func TestRespondToChatPollsTheNarrowReadWhileTheRunWorks(t *testing.T) {
	t.Parallel()
	base := &sessionRunner{runs: map[string]*execution.Record{}, waits: map[string]*repository.Wait{}, script: func(_ *sessionRunner, record *execution.Record, _ bool) {
		record.Status = execution.StatusRunning
		record.NodeRuns = []execution.NodeRun{
			{NodeID: "start", Sequence: 1, Status: execution.StatusSucceeded, Output: json.RawMessage(`[[{"big":true}]]`)},
			sentRun("wait", 2, "One moment…"),
		}
	}}
	runner := &narrowRunner{sessionRunner: base}
	handler := NewHandler(newSessionBindings(), runner, nil, nil, Limits{ChatTimeout: 5 * time.Second})
	response := &lockedRecorder{recorder: httptest.NewRecorder()}
	request := httptest.NewRequest(http.MethodPost, "/webhook/route-chat", nil)
	done := make(chan struct{})
	go func() {
		defer close(done)
		serveChatMessage(handler, response, request, request, chatMessage{action: ChatActionSend, sessionID: "s1", chatInput: "hi"})
	}()
	for deadline := time.Now().Add(4 * time.Second); !strings.Contains(response.body(), "One moment"); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the message sent while the run works never arrived: %q", response.body())
		}
	}
	base.mu.Lock()
	gets, narrow := runner.gets, runner.narrow
	base.mu.Unlock()
	if gets != 0 || narrow == 0 {
		t.Errorf("while the run works: %d whole-record reads and %d narrow reads, want only narrow ones", gets, narrow)
	}
	base.set("run-a", func(record *execution.Record) {
		record.Status = execution.StatusSucceeded
		record.NodeRuns = append(record.NodeRuns, sentRun("answer", 3, "Done"))
	})
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the chat answer did not end")
	}
	if got, want := chatSummary(t, ndjson(t, response.body())), "begin@n1 item@n1:One moment… end@n1 begin@n2 item@n2:Done end@n2"; got != want {
		t.Errorf("chunks = %s, want %s", got, want)
	}
	base.mu.Lock()
	defer base.mu.Unlock()
	for _, after := range runner.afters {
		if after != 0 {
			t.Errorf("a narrow read asked after sequence %d, want the run's own start (0)", after)
		}
	}
}

// interleavedRunner runs between once, just before the first wait read: after
// the message read its session's claim, which is when another message of the
// same session can renew the claim and take the wait.
type interleavedRunner struct {
	*sessionRunner
	once    sync.Once
	between func()
	// consumedRow answers a consumed wait as the row it is, as a store that
	// keeps consumed waits readable would, instead of not found.
	consumedRow bool
}

func (runner *interleavedRunner) ActiveWait(ctx context.Context, tenant repository.TenantScope, id string) (repository.Wait, error) {
	runner.once.Do(runner.between)
	if runner.consumedRow {
		runner.mu.Lock()
		wait, found := runner.waits[id]
		runner.mu.Unlock()
		if found && wait.TenantID == tenant.ID && wait.ConsumedAt != nil {
			return *wait, nil
		}
	}
	return runner.sessionRunner.ActiveWait(ctx, tenant, id)
}

// Two messages of a session that went quiet longer than the chat timeout ago
// arrive together. A renews the claim and takes the wait, and the run is
// queued again, all between B's claim read and B's wait read. B then finds
// the run busy while the claim it read says the conversation went quiet: it
// is refused with 409 rather than starting a second run that takes the
// session over, whether the store answers the taken wait as gone or as
// consumed.
func TestRespondToChatRefusesAMessageThatRacedAReplyAfterAQuietSpell(t *testing.T) {
	t.Parallel()
	for name, consumedRow := range map[string]bool{"the wait gone": false, "the wait consumed": true} {
		inner := &sessionRunner{runs: map[string]*execution.Record{}, waits: map[string]*repository.Wait{},
			script: func(_ *sessionRunner, record *execution.Record, resumed bool) {
				if resumed {
					// Queued again and not yet picked up by a worker.
					record.Status = execution.StatusQueued
				}
			}}
		bindings := newSessionBindings()
		quiet := time.Now().Add(-time.Hour)
		inner.runs["run-asked"] = &execution.Record{ID: "run-asked", TenantID: streamTenant, WorkflowID: "wf-chat", StartedAt: quiet}
		inner.pause(inner.runs["run-asked"], "ask", "Your name?", map[string]any{}, time.Now().Add(time.Hour))
		bindings.rememberAt(ChatCaller{}, "s1", "run-asked", quiet)
		key := chatSessionKey(ChatCaller{}, "s1")
		runner := &interleavedRunner{sessionRunner: inner, consumedRow: consumedRow}
		runner.between = func() {
			// Message A, as resumeChatSession does it: the claim first, then
			// the wait.
			if err := bindings.RenewDelivery(context.Background(), streamTenant, "route-chat", key, "run-asked", chatSessionWindow); err != nil {
				t.Errorf("%s: renewing A's claim: %v", name, err)
			}
			reply := workflow.NodeOutput{{{JSON: map[string]any{"chatInput": "Ada"}}}}
			if _, _, err := inner.ResumeItems(context.Background(), streamTenant, "token-run-asked", reply, false); err != nil {
				t.Errorf("%s: A's resume: %v", name, err)
			}
		}
		handler := NewHandler(bindings, runner, nil, nil, Limits{ChatTimeout: 5 * time.Second})

		raced := sendChat(t, handler, "s1", "Ada")
		if raced.Code != http.StatusConflict || !strings.Contains(raced.Body.String(), "still being answered") {
			t.Errorf("%s: the message that raced the reply answered %d %q, want 409", name, raced.Code, raced.Body.String())
		}
		if queued, resumed := inner.counts(); queued != 0 || resumed != 1 {
			t.Errorf("%s: queued %d and resumed %d, want only A's resume", name, queued, resumed)
		}
		if owner, _ := bindings.claim(ChatCaller{}, "s1"); owner != "run-asked" {
			t.Errorf("%s: the session names %q, want the resumed run-asked", name, owner)
		}
	}
}

// A session's last message is derived from its claim, and is never later
// than now: a claim the stream stretched over a wait longer than the default
// one would otherwise derive a last message in the future.
func TestChatSessionLastMessageIsNeverAfterNow(t *testing.T) {
	t.Parallel()
	now := time.Now()
	for name, c := range map[string]struct {
		expires time.Time
		want    time.Time
	}{
		"renewed a minute ago":            {now.Add(chatSessionWindow - time.Minute), now.Add(-time.Minute)},
		"stretched over the default wait": {now.Add(engine.DefaultApprovalTTL + chatWaitMargin), now},
		"stretched over a 48-hour wait":   {now.Add(48*time.Hour + chatWaitMargin), now},
		"stretched over a 30-day wait":    {now.Add(30*24*time.Hour + chatWaitMargin), now},
		"with no expiry":                  {time.Time{}, time.Time{}},
	} {
		session := sessionOf(repository.DeliveryClaim{ExecutionID: "run-a", ExpiresAt: c.expires}, now)
		if !session.lastMessage.Equal(c.want) {
			t.Errorf("%s: last message %v, want %v", name, session.lastMessage, c.want)
		}
		if session.executionID != "run-a" {
			t.Errorf("%s: execution %q, want run-a", name, session.executionID)
		}
	}
}

// When the claim cannot be read again after such a race, the message is
// answered 503 rather than let through: nothing was started or consumed, and
// trying again is safe.
func TestRespondToChatAnswers503WhenTheRacedClaimCannotBeReadAgain(t *testing.T) {
	t.Parallel()
	inner := &sessionRunner{runs: map[string]*execution.Record{}, waits: map[string]*repository.Wait{},
		script: func(_ *sessionRunner, record *execution.Record, resumed bool) {
			if resumed {
				record.Status = execution.StatusQueued
			}
		}}
	bindings := newSessionBindings()
	quiet := time.Now().Add(-time.Hour)
	inner.runs["run-asked"] = &execution.Record{ID: "run-asked", TenantID: streamTenant, WorkflowID: "wf-chat", StartedAt: quiet}
	inner.pause(inner.runs["run-asked"], "ask", "Your name?", map[string]any{}, time.Now().Add(time.Hour))
	bindings.rememberAt(ChatCaller{}, "s1", "run-asked", quiet)
	key := chatSessionKey(ChatCaller{}, "s1")
	runner := &interleavedRunner{sessionRunner: inner}
	runner.between = func() {
		_ = bindings.RenewDelivery(context.Background(), streamTenant, "route-chat", key, "run-asked", chatSessionWindow)
		reply := workflow.NodeOutput{{{JSON: map[string]any{"chatInput": "Ada"}}}}
		_, _, _ = inner.ResumeItems(context.Background(), streamTenant, "token-run-asked", reply, false)
		bindings.mu.Lock()
		bindings.claimErr = errors.New("database is down")
		bindings.mu.Unlock()
	}
	handler := NewHandler(bindings, runner, nil, nil, Limits{ChatTimeout: 5 * time.Second})

	if raced := sendChat(t, handler, "s1", "Ada"); raced.Code != http.StatusServiceUnavailable {
		t.Errorf("the message answered %d, want 503 when its claim cannot be read again", raced.Code)
	}
	if queued, _ := inner.counts(); queued != 0 {
		t.Errorf("queued %d runs, want none", queued)
	}
}
