package webhook_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/api/middleware"
	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/signin"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// chatDocument is a workflow started by a Chat Trigger, its other nodes wired
// one after the other.
func chatDocument(name string, trigger map[string]any, extra ...workflow.Node) workflow.Document {
	document := webhookDocument(name, trigger, extra...)
	document.Nodes[0].ID, document.Nodes[0].Name, document.Nodes[0].Type = "chat", "When chat message received", nodes.ChatTriggerNodeType
	for index := range document.Connections {
		if document.Connections[index].Source.NodeID == "trigger" {
			document.Connections[index].Source.NodeID = "chat"
		}
	}
	return document
}

// replyNode is a Set node answering with the text a chat shows.
func replyNode(id, output string) workflow.Node {
	return workflow.Node{
		ID: id, Name: "Reply " + id, Type: "kilasflow.set", TypeVersion: workflow.V(1),
		Parameters: map[string]any{"assignments": map[string]any{"output": output}},
	}
}

// chatSite is a harness with a boundary wired the way composition wires a
// chat's: limits large enough for real messages, and the chat's own options.
type chatSite struct {
	harness
	boundary *webhook.Handler
}

func newChatSite(t *testing.T, configure func(*engine.ServiceDeps), limits webhook.Limits, options ...func(*webhook.Handler)) chatSite {
	t.Helper()
	h := newHarnessWith(t, configure)
	triggers := webhook.NewRegistry()
	if err := nodes.RegisterTriggerKinds(triggers); err != nil {
		t.Fatalf("RegisterTriggerKinds() error = %v", err)
	}
	if limits.MaxBodyBytes == 0 {
		limits.MaxBodyBytes = 64 << 10
	}
	if limits.ResponseTimeout == 0 {
		limits.ResponseTimeout = 5 * time.Second
	}
	boundary := webhook.NewHandler(h.workflows, h.runner, h.credentials, h.broker, limits).WithTriggers(triggers)
	for _, option := range options {
		option(boundary)
	}
	return chatSite{harness: h, boundary: boundary}
}

// serve answers one request while a worker drains the queue beside it, as a
// deployment's workers would, and stops draining once the answer is in.
func (site chatSite) serve(request *http.Request) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	stop, drained := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(drained)
		for {
			select {
			case <-stop:
				return
			default:
			}
			if worked, _ := site.runtime.RunOnce(context.Background()); !worked {
				time.Sleep(5 * time.Millisecond)
			}
		}
	}()
	site.boundary.ServeHTTP(recorder, request)
	close(stop)
	<-drained
	return recorder
}

func chatPost(url, body string) *http.Request {
	request := httptest.NewRequest(http.MethodPost, url, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	return request
}

const helloMessage = `{"action":"sendMessage","sessionId":"session-1","chatInput":"Hello there"}`

// publicChat is a chat's trigger parameters, public, with options merged in.
func publicChat(options map[string]any, extra map[string]any) map[string]any {
	parameters := map[string]any{"public": true, "mode": webhook.ChatModeHosted}
	if options != nil {
		parameters["options"] = options
	}
	for key, value := range extra {
		parameters[key] = value
	}
	return parameters
}

// triggerItem is the item a chat's run started with: what the workflow saw.
func (site chatSite) triggerItem(t *testing.T) map[string]any {
	t.Helper()
	record, err := site.runtime.Get(context.Background(), site.tenant, site.lastExecution(t))
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	for _, run := range record.NodeRuns {
		if run.NodeID != "chat" {
			continue
		}
		var ports [][]workflow.Item
		if err := json.Unmarshal(run.Output, &ports); err != nil || len(ports) == 0 || len(ports[0]) == 0 {
			t.Fatalf("the trigger's output %s is not one item", run.Output)
		}
		return ports[0][0].JSON
	}
	t.Fatalf("the run %s has no trigger run", record.ID)
	return nil
}

// A private chat has no address at all, and making it public gives it one
// that stays the same however often it is switched off and on again.
func TestAChatHasAnAddressOnlyWhilePublic(t *testing.T) {
	site := newChatSite(t, nil, webhook.Limits{})
	ctx := context.Background()

	private := site.activate(t, chatDocument("Private", map[string]any{"public": false}, replyNode("reply", "hi")))
	if routes, err := site.workflows.WebhookRoutes(ctx, site.tenant, private.ID); err != nil || len(routes) != 0 {
		t.Fatalf("routes = %v (%v), want none for a private chat", routes, err)
	}

	document := chatDocument("Toggled", publicChat(nil, nil), replyNode("reply", "hi"))
	public := site.activate(t, document)
	address := site.url(t, public)
	if answer := site.serve(chatPost(address, helloMessage)); answer.Code != http.StatusOK {
		t.Fatalf("public chat answered %d (%s)", answer.Code, answer.Body)
	}

	reactivate := func(isPublic bool) {
		t.Helper()
		next := chatDocument("Toggled", publicChat(nil, map[string]any{"public": isPublic}), replyNode("reply", "hi"))
		next.ID = public.ID
		if _, err := site.workflows.SaveDraft(ctx, site.tenant, next); err != nil {
			t.Fatalf("SaveDraft() error = %v", err)
		}
		if _, err := site.workflows.Activate(ctx, site.tenant, public.ID, site.registry); err != nil {
			t.Fatalf("Activate() error = %v", err)
		}
	}
	reactivate(false)
	if answer := site.serve(chatPost(address, helloMessage)); answer.Code != http.StatusNotFound {
		t.Fatalf("a chat made private answered %d (%s), want 404", answer.Code, answer.Body)
	}
	if page := site.serve(httptest.NewRequest(http.MethodGet, address, nil)); page.Code != http.StatusNotFound {
		t.Fatalf("a private chat's page answered %d, want 404", page.Code)
	}
	reactivate(true)
	if again := site.url(t, public); again != address {
		t.Fatalf("address after making the chat public again = %s, want the same %s", again, address)
	}
	if answer := site.serve(chatPost(address, helloMessage)); answer.Code != http.StatusOK {
		t.Fatalf("the chat made public again answered %d (%s)", answer.Code, answer.Body)
	}
}

// The default answer: the run's reply item, and a trigger item that carries
// the protocol's fields and nothing the caller added — a `user` it names
// above all.
func TestAChatAnswersWithItsRunsReply(t *testing.T) {
	site := newChatSite(t, nil, webhook.Limits{})
	address := site.url(t, site.activate(t, chatDocument("Replies", publicChat(nil, nil), replyNode("reply", "Hi, how can I help?"))))

	answer := site.serve(chatPost(address, `{"action":"sendMessage","sessionId":"s.1:a-b_c","chatInput":"Hello",`+
		`"metadata":{"page":"/pricing"},"user":{"id":"admin"},"extra":"dropped"}`))
	if answer.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", answer.Code, answer.Body)
	}
	var reply map[string]any
	if err := json.Unmarshal(answer.Body.Bytes(), &reply); err != nil || reply["output"] != "Hi, how can I help?" {
		t.Fatalf("reply = %s, want the Set node's output", answer.Body)
	}
	if got := answer.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	item := site.triggerItem(t)
	want := map[string]any{"action": "sendMessage", "sessionId": "s.1:a-b_c", "chatInput": "Hello", "metadata": map[string]any{"page": "/pricing"}}
	encodedItem, _ := json.Marshal(item)
	encodedWant, _ := json.Marshal(want)
	if string(encodedItem) != string(encodedWant) {
		t.Errorf("trigger item = %s, want %s", encodedItem, encodedWant)
	}
}

// A failed run answers the generic failure, never the node that failed or its
// message.
func TestAChatWhoseRunFailsAnswersTheGenericError(t *testing.T) {
	site := newChatSite(t, nil, webhook.Limits{})
	address := site.url(t, site.activate(t, chatDocument("Fails", publicChat(nil, nil), workflow.Node{
		ID: "stop", Name: "Secret step", Type: nodes.StopAndErrorNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"errorMessage": "database password rejected"},
	})))
	answer := site.serve(chatPost(address, helloMessage))
	if answer.Code != http.StatusInternalServerError || strings.TrimSpace(answer.Body.String()) != `{"message":"Error in workflow"}` {
		t.Fatalf("answer = %d %s, want 500 Error in workflow", answer.Code, answer.Body)
	}
}

// A run that does not finish in time is answered 504; the bound is the chat's.
func TestAChatThatWaitsTooLongIsAnswered504(t *testing.T) {
	site := newChatSite(t, nil, webhook.Limits{ChatTimeout: 100 * time.Millisecond})
	address := site.url(t, site.activate(t, chatDocument("Slow", publicChat(nil, nil), replyNode("reply", "late"))))
	// No worker drains, so the run never starts.
	recorder := httptest.NewRecorder()
	site.boundary.ServeHTTP(recorder, chatPost(address, helloMessage))
	if recorder.Code != http.StatusGatewayTimeout {
		t.Fatalf("status = %d (%s), want 504", recorder.Code, recorder.Body)
	}
}

// Answered by a Respond to Webhook node, exactly as a webhook is.
func TestAChatAnswersFromARespondNode(t *testing.T) {
	site := newChatSite(t, nil, webhook.Limits{})
	address := site.url(t, site.activate(t, chatDocument("Responds", publicChat(map[string]any{"responseMode": webhook.ChatRespondNode}, nil), workflow.Node{
		ID: "respond", Name: "Respond", Type: nodes.RespondNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"respondWith": "json", "responseCode": float64(202), "responseBody": `{"output":"from the node"}`},
	})))
	answer := site.serve(chatPost(address, helloMessage))
	if answer.Code != http.StatusAccepted || answer.Body.String() != `{"output":"from the node"}` {
		t.Fatalf("answer = %d %s, want the Respond node's 202", answer.Code, answer.Body)
	}

	// The same mode with no Respond node reached answers 200 and nothing.
	silent := site.url(t, site.activate(t, chatDocument("Silent", publicChat(map[string]any{"responseMode": webhook.ChatRespondNode}, nil), replyNode("reply", "unsaid"))))
	if answer := site.serve(chatPost(silent, helloMessage)); answer.Code != http.StatusOK || answer.Body.Len() != 0 {
		t.Fatalf("answer = %d %q, want 200 and no body", answer.Code, answer.Body)
	}
}

// A streaming chat whose run has nothing that streams still answers in the
// stream's format: its reply, whole, between a begin and an end.
func TestAStreamingChatSendsAReplyItCouldNotStreamWhole(t *testing.T) {
	site := newChatSite(t, nil, webhook.Limits{})
	address := site.url(t, site.activate(t, chatDocument("Streams", publicChat(map[string]any{"responseMode": webhook.ChatRespondStreaming}, nil), replyNode("reply", "No model here"))))
	answer := site.serve(chatPost(address, helloMessage))
	if answer.Code != http.StatusOK || answer.Header().Get("Content-Type") != "application/json; charset=utf-8" {
		t.Fatalf("answer = %d %q", answer.Code, answer.Header().Get("Content-Type"))
	}
	var types []string
	for _, line := range strings.Split(strings.TrimSpace(answer.Body.String()), "\n") {
		var chunk map[string]any
		if err := json.Unmarshal([]byte(line), &chunk); err != nil {
			t.Fatalf("line %q is not JSON", line)
		}
		types = append(types, fmt.Sprint(chunk["type"], ":", chunk["content"]))
	}
	if got := strings.Join(types, " "); got != "begin:<nil> item:No model here end:<nil>" {
		t.Errorf("chunks = %s", got)
	}
}

// A last node that drops the item (a Filter that keeps nothing after a step
// that set the text) answers {}: n8n's last-node-executed rule. An earlier
// node's text is never the answer — not held, not to a history load by a
// run, and not as a streamed reply, which then sends no item at all.
func TestAChatWhoseLastNodeDroppedTheItemAnswersNothingEarlier(t *testing.T) {
	site := newChatSite(t, nil, webhook.Limits{})
	dropAll := func() workflow.Node {
		return workflow.Node{
			ID: "filter", Name: "Filter", Type: nodes.FilterNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{"conditions": []any{map[string]any{"field": "absent", "operator": "equals", "value": "yes"}}},
		}
	}
	for name, test := range map[string]struct {
		options map[string]any
		message string
	}{
		"held":                {nil, helloMessage},
		"history load by run": {map[string]any{"loadPreviousSession": webhook.ChatLoadManually}, `{"action":"loadPreviousSession","sessionId":"session-1"}`},
	} {
		t.Run(name, func(t *testing.T) {
			address := site.url(t, site.activate(t, chatDocument("Dropped "+name, publicChat(test.options, nil), replyNode("set", "RAW"), dropAll())))
			answer := site.serve(chatPost(address, test.message))
			if answer.Code != http.StatusOK || strings.TrimSpace(answer.Body.String()) != "{}" {
				t.Fatalf("answer = %d %s, want 200 {}", answer.Code, answer.Body)
			}
			if strings.Contains(answer.Body.String(), "RAW") {
				t.Errorf("answer = %s carries the dropped text", answer.Body)
			}
		})
	}
	t.Run("streamed", func(t *testing.T) {
		address := site.url(t, site.activate(t, chatDocument("Dropped streamed",
			publicChat(map[string]any{"responseMode": webhook.ChatRespondStreaming}, nil), replyNode("set", "RAW"), dropAll())))
		answer := site.serve(chatPost(address, helloMessage))
		if answer.Code != http.StatusOK || strings.Contains(answer.Body.String(), "RAW") {
			t.Fatalf("answer = %d %s, want 200 without the dropped text", answer.Code, answer.Body)
		}
		for _, line := range strings.Split(answer.Body.String(), "\n") {
			if strings.Contains(line, `"type":"item"`) || strings.Contains(line, `"type":"error"`) {
				t.Errorf("chunk %s, want no item and no error", line)
			}
		}
	})
}

// fakeHistory records what the boundary asked and answers a fixed
// conversation.
type fakeHistory struct {
	mu       sync.Mutex
	requests []webhook.ChatHistoryRequest
	messages []webhook.ChatMessage
	err      error
}

func (history *fakeHistory) ChatHistory(_ context.Context, request webhook.ChatHistoryRequest) ([]webhook.ChatMessage, error) {
	history.mu.Lock()
	defer history.mu.Unlock()
	history.requests = append(history.requests, request)
	return history.messages, history.err
}

// blockingHistory holds every read until released, counting the reads in
// flight.
type blockingHistory struct {
	release  chan struct{}
	inFlight chan struct{}
}

func (history *blockingHistory) ChatHistory(ctx context.Context, _ webhook.ChatHistoryRequest) ([]webhook.ChatMessage, error) {
	history.inFlight <- struct{}{}
	select {
	case <-history.release:
	case <-ctx.Done():
	}
	return nil, nil
}

// memoryChat is a chat that loads earlier messages from a Simple Memory wired
// into its trigger.
func memoryChat(name string) workflow.Document {
	document := chatDocument(name, publicChat(map[string]any{"loadPreviousSession": webhook.ChatLoadMemory}, nil), replyNode("reply", "x"))
	document.Nodes = append(document.Nodes, simpleMemory())
	document.Connections = append(document.Connections, workflow.Connection{
		ID: "c-memory", Kind: workflow.ConnectionMemory,
		Source: workflow.Endpoint{NodeID: "memory", Port: "memory"}, Target: workflow.Endpoint{NodeID: "chat", Port: "memory"},
	})
	return document
}

// A workspace's chats load at most a few conversations from memory at once:
// the store may be the customer's own database or Redis, and a load starts no
// run the queue bound would see. A load past the bound waits briefly for a
// slot and is then refused with 503 and Retry-After; a slot freed lets the
// next load through.
func TestAChatBoundsTheConversationsItLoadsAtOnce(t *testing.T) {
	history := &blockingHistory{release: make(chan struct{}), inFlight: make(chan struct{}, 16)}
	site := newChatSite(t, nil, webhook.Limits{}, func(handler *webhook.Handler) {
		handler.WithChatHistory(history).WithChatReadWaitForTest(50 * time.Millisecond)
	})
	address := site.url(t, site.activate(t, memoryChat("Busy memory")))
	load := `{"action":"loadPreviousSession","sessionId":"session-9"}`

	var wait sync.WaitGroup
	answers := make(chan int, webhook.MaxChatHistoryReadsForTest)
	for range webhook.MaxChatHistoryReadsForTest {
		wait.Add(1)
		go func() {
			defer wait.Done()
			recorder := httptest.NewRecorder()
			site.boundary.ServeHTTP(recorder, chatPost(address, load))
			answers <- recorder.Code
		}()
	}
	for range webhook.MaxChatHistoryReadsForTest {
		select {
		case <-history.inFlight:
		case <-time.After(5 * time.Second):
			t.Fatal("the bounded loads did not all start")
		}
	}

	refused := httptest.NewRecorder()
	site.boundary.ServeHTTP(refused, chatPost(address, load))
	if refused.Code != http.StatusServiceUnavailable || refused.Header().Get("Retry-After") == "" {
		t.Fatalf("a load past the bound = %d %s, want 503 with Retry-After", refused.Code, refused.Body)
	}
	if len(history.inFlight) != 0 {
		t.Error("the refused load reached the memory")
	}

	close(history.release)
	wait.Wait()
	close(answers)
	for code := range answers {
		if code != http.StatusOK {
			t.Errorf("a bounded load = %d, want 200", code)
		}
	}
	if again := site.serve(chatPost(address, load)); again.Code != http.StatusOK {
		t.Errorf("a load once slots are free = %d %s, want 200", again.Code, again.Body)
	}
}

func simpleMemory() workflow.Node {
	return workflow.Node{
		ID: "memory", Name: "Simple Memory", Type: nodes.MemoryNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"sessionIdType": "customKey", "sessionKey": "fixed"},
	}
}

// loadPreviousSession in each of its three modes: off answers nothing without
// a run, memory reads the trigger's memory without a run, and by hand runs the
// workflow and answers with what it returns.
func TestAChatLoadsItsEarlierMessagesTheWayItIsSetTo(t *testing.T) {
	history := &fakeHistory{messages: []webhook.ChatMessage{
		{Role: webhook.ChatRoleHuman, Content: "What is open on Sunday?"},
		{Role: "tool", Content: "opening_hours: {...}"},
		{Role: webhook.ChatRoleAI, Content: "The bakery."},
	}}
	site := newChatSite(t, nil, webhook.Limits{}, func(handler *webhook.Handler) { handler.WithChatHistory(history) })
	load := `{"action":"loadPreviousSession","sessionId":"session-9"}`

	t.Run("off", func(t *testing.T) {
		address := site.url(t, site.activate(t, chatDocument("Off", publicChat(nil, nil), replyNode("reply", "x"))))
		before := site.queuedCount()
		answer := site.serve(chatPost(address, load))
		if answer.Code != http.StatusOK || strings.TrimSpace(answer.Body.String()) != `{"data":[]}` {
			t.Fatalf("answer = %d %s, want an empty list", answer.Code, answer.Body)
		}
		if site.queuedCount() != before {
			t.Error("loading with the option off ran the workflow")
		}
	})

	t.Run("from memory", func(t *testing.T) {
		document := chatDocument("Memory", publicChat(map[string]any{"loadPreviousSession": webhook.ChatLoadMemory}, nil), replyNode("reply", "x"))
		document.Nodes = append(document.Nodes, simpleMemory())
		document.Connections = append(document.Connections, workflow.Connection{
			ID: "c-memory", Kind: workflow.ConnectionMemory,
			Source: workflow.Endpoint{NodeID: "memory", Port: "memory"}, Target: workflow.Endpoint{NodeID: "chat", Port: "memory"},
		})
		stored := site.activate(t, document)
		before := site.queuedCount()
		answer := site.serve(chatPost(site.url(t, stored), load))
		if answer.Code != http.StatusOK {
			t.Fatalf("answer = %d %s", answer.Code, answer.Body)
		}
		var body struct {
			Data []struct {
				ID     []string       `json:"id"`
				Kwargs map[string]any `json:"kwargs"`
			} `json:"data"`
		}
		if err := json.Unmarshal(answer.Body.Bytes(), &body); err != nil || len(body.Data) != 2 {
			t.Fatalf("body = %s, want the human and the AI turn", answer.Body)
		}
		if body.Data[0].ID[2] != "HumanMessage" || body.Data[1].ID[2] != "AIMessage" || body.Data[1].Kwargs["content"] != "The bakery." {
			t.Errorf("body = %s", answer.Body)
		}
		if site.queuedCount() != before {
			t.Error("loading from memory ran the workflow")
		}
		history.mu.Lock()
		request := history.requests[len(history.requests)-1]
		history.mu.Unlock()
		if request.TenantID != site.tenant.ID || request.WorkflowID != stored.ID || request.Limit != 200 {
			t.Errorf("request = %+v, want this chat's tenant and workflow, at most 200 messages", request)
		}
		if request.Memory["type"] != nodes.MemoryNodeType || request.Memory["name"] != "Simple Memory" {
			t.Errorf("memory = %v, want the node wired into the trigger", request.Memory)
		}
		if request.Item["sessionId"] != "session-9" || request.Item["action"] != webhook.ChatActionLoad {
			t.Errorf("item = %v, want the session the visitor named", request.Item)
		}
	})

	t.Run("from memory when it cannot be read", func(t *testing.T) {
		failing := &fakeHistory{err: fmt.Errorf("dial redis: connection refused at 10.0.0.7")}
		broken := newChatSite(t, nil, webhook.Limits{}, func(handler *webhook.Handler) { handler.WithChatHistory(failing) })
		document := chatDocument("Broken", publicChat(map[string]any{"loadPreviousSession": webhook.ChatLoadMemory}, nil), replyNode("reply", "x"))
		document.Nodes = append(document.Nodes, simpleMemory())
		document.Connections = append(document.Connections, workflow.Connection{
			ID: "c-memory", Kind: workflow.ConnectionMemory,
			Source: workflow.Endpoint{NodeID: "memory", Port: "memory"}, Target: workflow.Endpoint{NodeID: "chat", Port: "memory"},
		})
		answer := broken.serve(chatPost(broken.url(t, broken.activate(t, document)), load))
		if answer.Code != http.StatusInternalServerError || strings.Contains(answer.Body.String(), "10.0.0.7") {
			t.Fatalf("answer = %d %s, want a 500 that names nothing", answer.Code, answer.Body)
		}
	})

	t.Run("by a run", func(t *testing.T) {
		address := site.url(t, site.activate(t, chatDocument("By hand", publicChat(map[string]any{
			"loadPreviousSession": webhook.ChatLoadManually, "responseMode": webhook.ChatRespondStreaming,
		}, nil), workflow.Node{
			ID: "history", Name: "History", Type: "kilasflow.set", TypeVersion: workflow.V(1),
			Parameters: map[string]any{"assignments": map[string]any{"data": map[string]any{"mode": "expression", "value": "{{ [$json.sessionId] }}"}}},
		})))
		answer := site.serve(chatPost(address, load))
		// Answered as the run finishes, not streamed: what the widget waits for
		// is the list.
		var body struct {
			Data []string `json:"data"`
		}
		if answer.Code != http.StatusOK || answer.Header().Get("Content-Type") != "application/json" ||
			json.Unmarshal(answer.Body.Bytes(), &body) != nil || len(body.Data) != 1 || body.Data[0] != "session-9" {
			t.Fatalf("answer = %d %s, want the run's own list as JSON", answer.Code, answer.Body)
		}
		item := site.triggerItem(t)
		if item["action"] != webhook.ChatActionLoad || item["sessionId"] != "session-9" || item["chatInput"] != nil {
			t.Errorf("trigger item = %v, want the load action and the session alone", item)
		}
	})

	t.Run("by a run whose list comes after a node that says something", func(t *testing.T) {
		// A node with an `output` runs first and the list is built after it:
		// the answer is the last node's item, the list, never the earlier
		// text a walk back to "the newest item that says something" found.
		address := site.url(t, site.activate(t, chatDocument("By hand, two steps", publicChat(map[string]any{
			"loadPreviousSession": webhook.ChatLoadManually,
		}, nil), replyNode("lookup", "Earlier text the visitor must not see"), workflow.Node{
			ID: "history", Name: "History", Type: "kilasflow.set", TypeVersion: workflow.V(1),
			Parameters: map[string]any{"include": "none", "assignments": map[string]any{"data": map[string]any{"mode": "expression", "value": "{{ ['restored'] }}"}}},
		})))
		answer := site.serve(chatPost(address, load))
		var body struct {
			Data []string `json:"data"`
		}
		if answer.Code != http.StatusOK || json.Unmarshal(answer.Body.Bytes(), &body) != nil || len(body.Data) != 1 || body.Data[0] != "restored" {
			t.Fatalf("answer = %d %s, want the last node's list", answer.Code, answer.Body)
		}
		if strings.Contains(answer.Body.String(), "Earlier text") {
			t.Errorf("answer = %s carries an earlier node's text", answer.Body)
		}
	})
}

// An embedded chat has no page, and answers messages all the same.
func TestAnEmbeddedChatHasNoPage(t *testing.T) {
	site := newChatSite(t, nil, webhook.Limits{})
	address := site.url(t, site.activate(t, chatDocument("Embedded", publicChat(nil, map[string]any{"mode": webhook.ChatModeWebhook}), replyNode("reply", "hi"))))
	if page := site.serve(httptest.NewRequest(http.MethodGet, address, nil)); page.Code != http.StatusNotFound {
		t.Fatalf("page = %d, want 404", page.Code)
	}
	if answer := site.serve(chatPost(address, helloMessage)); answer.Code != http.StatusOK {
		t.Fatalf("message = %d %s, want it answered", answer.Code, answer.Body)
	}
}

// The hosted page, served under its own policy with the chat's settings as
// data, at its address and the address with the n8n-style suffix, to GET and
// to HEAD.
func TestAHostedChatServesItsPage(t *testing.T) {
	store, err := binary.NewFileStore(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatalf("NewFileStore() error = %v", err)
	}
	site := newChatSite(t, nil, webhook.Limits{}, func(handler *webhook.Handler) {
		handler.WithPublicURL("https://flows.example/").WithBinaries(store)
	})
	hostile := `</script><script>alert(document.cookie)</script>`
	address := site.url(t, site.activate(t, chatDocument("Page", publicChat(map[string]any{
		"title": hostile, "customCss": "body { color: red } " + hostile, "responseMode": webhook.ChatRespondStreaming,
		"loadPreviousSession": webhook.ChatLoadManually, "allowFileUploads": true, "allowedFilesMimeTypes": "image/*",
		"allowedOrigins": "https://shop.example", "showWelcomeScreen": true,
	}, map[string]any{"initialMessages": "Hi!\n\n  " + hostile + "  \n"}), replyNode("reply", "x"))))

	for _, path := range []string{address, address + "/chat"} {
		page := site.serve(httptest.NewRequest(http.MethodGet, path, nil))
		if page.Code != http.StatusOK || page.Header().Get("Content-Type") != "text/html; charset=utf-8" {
			t.Fatalf("GET %s = %d %q", path, page.Code, page.Header().Get("Content-Type"))
		}
		policy := page.Header().Get("Content-Security-Policy")
		if !strings.Contains(policy, "script-src 'nonce-") || strings.Contains(policy, "sandbox") ||
			!strings.HasSuffix(policy, "frame-ancestors 'self' https://shop.example") {
			t.Errorf("policy = %q", policy)
		}
		for header, want := range map[string]string{"X-Content-Type-Options": "nosniff", "Referrer-Policy": "same-origin", "Cache-Control": "no-store"} {
			if got := page.Header().Get(header); got != want {
				t.Errorf("%s = %q, want %q", header, got, want)
			}
		}
		body := page.Body.String()
		nonce := policy[strings.Index(policy, "'nonce-")+7:]
		nonce = nonce[:strings.Index(nonce, "'")]
		if !strings.Contains(body, `<script type="module" nonce="`+nonce+`" src="https://flows.example/chat-widget/v1/hosted.js"></script>`) {
			t.Errorf("the page does not load the widget under its nonce:\n%s", body)
		}
		if strings.Count(body, "<script") != 2 {
			t.Errorf("the page has a script beside the config and the widget:\n%s", body)
		}
		start := strings.Index(body, `id="kilasflow-chat-config">`) + len(`id="kilasflow-chat-config">`)
		var config map[string]any
		if err := json.Unmarshal([]byte(body[start:start+strings.Index(body[start:], "</script>")]), &config); err != nil {
			t.Fatalf("config is not JSON: %v", err)
		}
		i18n := config["i18n"].(map[string]any)
		if config["webhookUrl"] != "https://flows.example"+path || config["mode"] != "fullscreen" || config["streaming"] != true ||
			config["loadPreviousSession"] != true || config["allowFileUploads"] != true || config["allowedFilesMimeTypes"] != "image/*" ||
			config["showWelcomeScreen"] != true || config["credentials"] != "same-origin" || i18n["title"] != hostile ||
			i18n["inputPlaceholder"] != webhook.ChatDefaultInputPlaceholder {
			t.Errorf("config = %v", config)
		}
		if messages := config["initialMessages"].([]any); len(messages) != 2 || messages[1] != hostile {
			t.Errorf("initialMessages = %v, want the two lines that are not blank", messages)
		}
	}
	first := site.serve(httptest.NewRequest(http.MethodGet, address, nil)).Header().Get("Content-Security-Policy")
	second := site.serve(httptest.NewRequest(http.MethodGet, address, nil)).Header().Get("Content-Security-Policy")
	if first == second {
		t.Error("two page loads shared a nonce")
	}
	head := site.serve(httptest.NewRequest(http.MethodHead, address, nil))
	if head.Code != http.StatusOK || head.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Errorf("HEAD = %d %q, want the page's", head.Code, head.Header().Get("Content-Type"))
	}
}

// A HEAD is a page's alone: a webhook bound on GET is not run by one.
// pageConfig is the configuration a hosted chat page hands its widget.
func pageConfig(t *testing.T, page *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	body := page.Body.String()
	start := strings.Index(body, `id="kilasflow-chat-config">`)
	if page.Code != http.StatusOK || start < 0 {
		t.Fatalf("page = %d %s", page.Code, body)
	}
	start += len(`id="kilasflow-chat-config">`)
	var config map[string]any
	if err := json.Unmarshal([]byte(body[start:start+strings.Index(body[start:], "</script>")]), &config); err != nil {
		t.Fatalf("config is not JSON: %v", err)
	}
	return config
}

// The page offers only what this server can serve: no attach button where
// there is no binary storage to keep a file in, and no history from memory
// where no history reader is wired. A history the workflow builds itself
// needs neither.
func TestAHostedChatAdvertisesOnlyWhatTheServerServes(t *testing.T) {
	bare := newChatSite(t, nil, webhook.Limits{})
	document := memoryChat("Bare")
	document.Nodes[0].Parameters["options"].(map[string]any)["allowFileUploads"] = true
	config := pageConfig(t, bare.serve(httptest.NewRequest(http.MethodGet, bare.url(t, bare.activate(t, document)), nil)))
	if config["allowFileUploads"] != false || config["loadPreviousSession"] != false {
		t.Errorf("config = %v, want neither uploads nor history from memory offered", config)
	}
	manual := bare.url(t, bare.activate(t, chatDocument("Manual", publicChat(map[string]any{"loadPreviousSession": webhook.ChatLoadManually}, nil), replyNode("reply", "x"))))
	if config := pageConfig(t, bare.serve(httptest.NewRequest(http.MethodGet, manual, nil))); config["loadPreviousSession"] != true {
		t.Errorf("config = %v, want a history built by a run offered", config)
	}

	wired := newChatSite(t, nil, webhook.Limits{}, func(handler *webhook.Handler) { handler.WithChatHistory(&fakeHistory{}) })
	if config := pageConfig(t, wired.serve(httptest.NewRequest(http.MethodGet, wired.url(t, wired.activate(t, memoryChat("Wired"))), nil))); config["loadPreviousSession"] != true {
		t.Errorf("config = %v, want history from memory offered once a reader is wired", config)
	}
}

// An embedded chat has no page, and says so before anything else: no sign-in
// page and no password prompt for an address that has no page to protect.
func TestAnEmbeddedChatAnswersItsMissingPageBeforeAuthenticating(t *testing.T) {
	site := newChatSite(t, nil, webhook.Limits{}, func(handler *webhook.Handler) {
		handler.WithChatIdentity(webhook.ChatIdentityFunc(func(*http.Request, string, string) (webhook.ChatCaller, bool, error) {
			return webhook.ChatCaller{}, false, nil
		}))
	})
	for _, authentication := range []string{webhook.ChatAuthUser, "basicAuth"} {
		document := chatDocument("Embedded "+authentication, publicChat(nil, map[string]any{"mode": webhook.ChatModeWebhook, "authentication": authentication}), replyNode("reply", "x"))
		if authentication == "basicAuth" {
			credential, err := site.credentials.Create(context.Background(), site.tenant, credentials.Record{
				Name: "Chat door", Type: "httpBasicAuth", Fields: map[string]string{"user": "ada", "password": "hunter2"},
			})
			if err != nil {
				t.Fatalf("Create() error = %v", err)
			}
			document.Nodes[0].Credentials = map[string]string{"httpBasicAuth": credential.ID}
		}
		address := site.url(t, site.activate(t, document))
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			answer := site.serve(httptest.NewRequest(method, address, nil))
			if answer.Code != http.StatusNotFound || answer.Header().Get("WWW-Authenticate") != "" || strings.Contains(answer.Body.String(), "Sign in") {
				t.Errorf("%s %s = %d (WWW-Authenticate %q) %s, want a plain 404", authentication, method, answer.Code, answer.Header().Get("WWW-Authenticate"), answer.Body)
			}
		}
	}
}

func TestHeadDoesNotRunAGetWebhook(t *testing.T) {
	site := newChatSite(t, nil, webhook.Limits{})
	address := site.url(t, site.activate(t, webhookDocument("GET hook", map[string]any{"path": "get", "httpMethod": http.MethodGet})))
	if head := site.serve(httptest.NewRequest(http.MethodHead, address, nil)); head.Code != http.StatusNotFound {
		t.Fatalf("HEAD to a GET webhook = %d, want 404", head.Code)
	}
	if site.queuedCount() != 0 {
		t.Error("a HEAD ran a GET webhook")
	}
}

// Basic auth: no header and a wrong password are refused with a challenge
// whose realm names this chat, on the page and on a message alike.
func TestABasicAuthChatChallengesPerChat(t *testing.T) {
	site := newChatSite(t, nil, webhook.Limits{})
	credential, err := site.credentials.Create(context.Background(), site.tenant, credentials.Record{
		Name: "Chat door", Type: "httpBasicAuth", Fields: map[string]string{"user": "ada", "password": "hunter2"},
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	document := chatDocument("Locked", publicChat(nil, map[string]any{"authentication": "basicAuth"}), replyNode("reply", "hi"))
	document.Nodes[0].Credentials = map[string]string{"httpBasicAuth": credential.ID}
	address := site.url(t, site.activate(t, document))
	route := strings.TrimPrefix(address, "/webhook/")

	for name, request := range map[string]func() *http.Request{
		"page without a password": func() *http.Request { return httptest.NewRequest(http.MethodGet, address, nil) },
		"message with the wrong password": func() *http.Request {
			request := chatPost(address, helloMessage)
			request.SetBasicAuth("ada", "wrong")
			return request
		},
	} {
		answer := site.serve(request())
		if answer.Code != http.StatusUnauthorized || answer.Header().Get("WWW-Authenticate") != `Basic realm="chat `+route+`"` {
			t.Errorf("%s: %d %q, want 401 with this chat's realm", name, answer.Code, answer.Header().Get("WWW-Authenticate"))
		}
	}
	if site.queuedCount() != 0 {
		t.Fatal("a refused caller queued a run")
	}
	request := chatPost(address, helloMessage)
	request.SetBasicAuth("ada", "hunter2")
	if answer := site.serve(request); answer.Code != http.StatusOK {
		t.Fatalf("the right password: %d %s", answer.Code, answer.Body)
	}
}

// KilasFlow user auth: closed without a sign-in check; a refused message is
// a problem document and a refused page is a page leading to sign-in; an
// admitted user is named on the item.
func TestAKilasFlowUserAuthChatAdmitsOnlyWhoTheSignInCheckAdmits(t *testing.T) {
	var asked []string
	identity := webhook.ChatIdentityFunc(func(r *http.Request, tenantID, workflowID string) (webhook.ChatCaller, bool, error) {
		asked = append(asked, tenantID+"/"+workflowID)
		if r.Header.Get("X-Test-User") == "ada" {
			return webhook.ChatCaller{UserID: "usr-ada", Email: "ada@example.test"}, true, nil
		}
		return webhook.ChatCaller{}, false, nil
	})
	site := newChatSite(t, nil, webhook.Limits{}, func(handler *webhook.Handler) {
		handler.WithChatIdentity(identity).WithPublicURL("https://flows.example")
	})
	stored := site.activate(t, chatDocument("Members", publicChat(nil, map[string]any{"authentication": webhook.ChatAuthUser}), replyNode("reply", "hi")))
	address := site.url(t, stored)

	refused := site.serve(chatPost(address, helloMessage))
	if refused.Code != http.StatusUnauthorized || refused.Header().Get("Content-Type") != "application/problem+json" {
		t.Fatalf("message without a sign-in = %d %q", refused.Code, refused.Header().Get("Content-Type"))
	}
	page := site.serve(httptest.NewRequest(http.MethodGet, address, nil))
	if page.Code != http.StatusUnauthorized || page.Header().Get("Content-Type") != "text/html; charset=utf-8" ||
		!strings.Contains(page.Body.String(), `href="https://flows.example/login?next=`+strings.ReplaceAll(address, "/", "%2F")+`"`) {
		t.Fatalf("page without a sign-in = %d %q\n%s", page.Code, page.Header().Get("Content-Type"), page.Body)
	}
	if policy := page.Header().Get("Content-Security-Policy"); !strings.Contains(policy, "sandbox") || strings.Contains(policy, "script-src") {
		t.Errorf("sign-in page policy = %q, want the hosted form pages' policy", policy)
	}
	if strings.Contains(page.Body.String(), "<script") {
		t.Error("the sign-in page carries a script")
	}

	admitted := chatPost(address, helloMessage)
	admitted.Header.Set("X-Test-User", "ada")
	if answer := site.serve(admitted); answer.Code != http.StatusOK {
		t.Fatalf("signed-in message = %d %s", answer.Code, answer.Body)
	}
	user, _ := site.triggerItem(t)["user"].(map[string]any)
	if user["id"] != "usr-ada" || user["email"] != "ada@example.test" {
		t.Errorf("user = %v, want the signed-in user", user)
	}
	if len(asked) == 0 || asked[0] != site.tenant.ID+"/"+stored.ID {
		t.Errorf("the check was asked about %v, want this chat's tenant and workflow", asked)
	}

	// The same chat on a boundary with no sign-in check wired refuses
	// everyone rather than admitting them.
	unwired := newChatSite(t, nil, webhook.Limits{})
	unwiredAddress := unwired.url(t, unwired.activate(t, chatDocument("Members", publicChat(nil, map[string]any{"authentication": webhook.ChatAuthUser}), replyNode("reply", "hi"))))
	request := chatPost(unwiredAddress, helloMessage)
	request.Header.Set("X-Test-User", "ada")
	if answer := unwired.serve(request); answer.Code != http.StatusInternalServerError || unwired.queuedCount() != 0 {
		t.Fatalf("with no sign-in check = %d %s, want it closed", answer.Code, answer.Body)
	}
}

// webhook.require_auth refuses an open chat and admits one that
// authenticates, naming the chat's own modes.
func TestRequireAuthCountsAChatsOwnModes(t *testing.T) {
	site := newChatSite(t, nil, webhook.Limits{}, func(handler *webhook.Handler) {
		handler.RequireAuthentication(true).WithChatIdentity(webhook.ChatIdentityFunc(func(*http.Request, string, string) (webhook.ChatCaller, bool, error) {
			return webhook.ChatCaller{}, true, nil
		}))
	})
	open := site.url(t, site.activate(t, chatDocument("Open", publicChat(nil, map[string]any{"authentication": "none"}), replyNode("reply", "hi"))))
	refused := site.serve(chatPost(open, helloMessage))
	if refused.Code != http.StatusForbidden || !strings.Contains(refused.Body.String(), "Basic auth or KilasFlow user auth") {
		t.Fatalf("open chat = %d %s, want 403 naming the chat's modes", refused.Code, refused.Body)
	}
	members := site.url(t, site.activate(t, chatDocument("Members", publicChat(nil, map[string]any{"authentication": webhook.ChatAuthUser}), replyNode("reply", "hi"))))
	if answer := site.serve(chatPost(members, helloMessage)); answer.Code != http.StatusOK {
		t.Fatalf("authenticated chat = %d %s", answer.Code, answer.Body)
	}
}

// The body limit, the queue bound and the rate limit hold for a chat as for
// any webhook, and none of their refusals queues a run.
func TestAChatIsHeldToTheWebhookLimits(t *testing.T) {
	t.Run("body limit", func(t *testing.T) {
		site := newChatSite(t, nil, webhook.Limits{MaxBodyBytes: 256})
		address := site.url(t, site.activate(t, chatDocument("Small", publicChat(nil, nil), replyNode("reply", "hi"))))
		answer := site.serve(chatPost(address, `{"action":"sendMessage","sessionId":"s","chatInput":"`+strings.Repeat("x", 300)+`"}`))
		if answer.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413", answer.Code)
		}
	})
	t.Run("queue bound", func(t *testing.T) {
		site := newChatSite(t, func(deps *engine.ServiceDeps) { deps.MaxQueuedPerTenant = 1 }, webhook.Limits{ChatTimeout: 50 * time.Millisecond})
		address := site.url(t, site.activate(t, chatDocument("Busy", publicChat(nil, nil), replyNode("reply", "hi"))))
		// Not drained: the first run stays queued and times out its caller.
		first := httptest.NewRecorder()
		site.boundary.ServeHTTP(first, chatPost(address, helloMessage))
		second := httptest.NewRecorder()
		site.boundary.ServeHTTP(second, chatPost(address, helloMessage))
		if second.Code != http.StatusTooManyRequests || second.Header().Get("Retry-After") == "" {
			t.Fatalf("second = %d %s, want 429 with Retry-After", second.Code, second.Body)
		}
		if site.queuedCount() != 1 {
			t.Errorf("queued %d runs, want 1", site.queuedCount())
		}
	})
	t.Run("per caller", func(t *testing.T) {
		site := newChatSite(t, nil, webhook.Limits{ChatCallerPerMinute: 2})
		address := site.url(t, site.activate(t, chatDocument("Shared", publicChat(nil, nil), replyNode("reply", "hi"))))
		from := func(request *http.Request, peer string) *http.Request {
			request.RemoteAddr = peer
			return request
		}
		// Opening the page sends no message, so it spends none of the
		// caller's allowance however often it is reloaded.
		for range 5 {
			if page := site.serve(from(httptest.NewRequest(http.MethodGet, address, nil), "198.51.100.7:4000")); page.Code != http.StatusOK {
				t.Fatalf("page = %d", page.Code)
			}
		}
		for index := range 2 {
			if answer := site.serve(from(chatPost(address, helloMessage), "198.51.100.7:4000")); answer.Code != http.StatusOK {
				t.Fatalf("message %d within the allowance = %d %s", index+1, answer.Code, answer.Body)
			}
		}
		before := site.queuedCount()
		third := site.serve(from(chatPost(address, `{"action":"loadPreviousSession","sessionId":"session-1"}`), "198.51.100.7:4001"))
		if third.Code != http.StatusTooManyRequests || third.Header().Get("Retry-After") == "" {
			t.Fatalf("a third message from the same network = %d %s, want 429 with Retry-After", third.Code, third.Body)
		}
		if site.queuedCount() != before {
			t.Error("a message past the caller's allowance queued a run")
		}
		// IPv6 callers count by their /64, and another network has its own
		// allowance.
		if other := site.serve(from(chatPost(address, helloMessage), "[2001:db8:1::5]:4000")); other.Code != http.StatusOK {
			t.Errorf("another network = %d %s, want 200", other.Code, other.Body)
		}
		if page := site.serve(from(httptest.NewRequest(http.MethodGet, address, nil), "198.51.100.7:4000")); page.Code != http.StatusOK {
			t.Errorf("the page of a caller out of messages = %d, want 200", page.Code)
		}
	})
	t.Run("per caller before the workspace allowance", func(t *testing.T) {
		// The workspace allows four messages; one network may send two. A
		// network that keeps sending past its two is refused by its own
		// limit before it spends a workspace token, so another network
		// still gets through.
		workspace := &allowanceLimiter{capacity: 4}
		site := newChatSite(t, nil, webhook.Limits{ChatCallerPerMinute: 2}, func(handler *webhook.Handler) { handler.WithRateLimiter(workspace) })
		address := site.url(t, site.activate(t, chatDocument("Drained", publicChat(nil, nil), replyNode("reply", "hi"))))
		for index := range 20 {
			request := chatPost(address, helloMessage)
			request.RemoteAddr = "198.51.100.7:4000"
			request.Header.Set("Origin", "https://shop.example")
			answer := site.serve(request)
			want := http.StatusOK
			if index >= 2 {
				want = http.StatusTooManyRequests
			}
			if answer.Code != want {
				t.Fatalf("message %d from the first network = %d %s, want %d", index+1, answer.Code, answer.Body, want)
			}
			// The refusal carries CORS, so a widget on another site can read
			// the 429 and its Retry-After rather than seeing a network error.
			if got := answer.Header().Get("Access-Control-Allow-Origin"); got != "https://shop.example" {
				t.Fatalf("message %d from the first network: Access-Control-Allow-Origin = %q, want the page's origin", index+1, got)
			}
		}
		if spent := workspace.spent(); spent != 2 {
			t.Errorf("the first network spent %d workspace tokens, want 2 (refused messages spend none)", spent)
		}
		request := chatPost(address, helloMessage)
		request.RemoteAddr = "203.0.113.9:5000"
		if other := site.serve(request); other.Code != http.StatusOK {
			t.Errorf("a second network = %d %s, want 200: the first network drained the workspace allowance", other.Code, other.Body)
		}
	})
	t.Run("rate limit", func(t *testing.T) {
		site := newChatSite(t, nil, webhook.Limits{}, func(handler *webhook.Handler) { handler.WithRateLimiter(&tinyLimiter{}) })
		address := site.url(t, site.activate(t, chatDocument("Throttled", publicChat(nil, nil), replyNode("reply", "hi"))))
		if page := site.serve(httptest.NewRequest(http.MethodGet, address, nil)); page.Code != http.StatusOK {
			t.Fatalf("page = %d", page.Code)
		}
		// The workspace's webhook allowance is spent by the page as by any
		// request to the webhook surface (unlike the per-caller one above).
		if answer := site.serve(chatPost(address, helloMessage)); answer.Code != http.StatusTooManyRequests {
			t.Fatalf("a message past the workspace allowance (the page spent it) = %d, want 429", answer.Code)
		}
		if site.queuedCount() != 0 {
			t.Error("a throttled message queued a run")
		}
	})
}

// allowanceLimiter is a workspace allowance of capacity requests that never
// refills, and counts what was spent from it.
type allowanceLimiter struct {
	mu       sync.Mutex
	capacity int
	spends   int
}

func (limiter *allowanceLimiter) Allow(context.Context, string, string) (bool, time.Duration, error) {
	limiter.mu.Lock()
	defer limiter.mu.Unlock()
	if limiter.spends >= limiter.capacity {
		return false, time.Minute, nil
	}
	limiter.spends++
	return true, 0, nil
}

func (limiter *allowanceLimiter) spent() int {
	limiter.mu.Lock()
	defer limiter.mu.Unlock()
	return limiter.spends
}

// A browser's preflight for a JSON post: an allowed origin is answered with
// the methods the chat takes, and another origin gets no Allow-Origin.
func TestAChatAnswersABrowserPreflight(t *testing.T) {
	site := newChatSite(t, nil, webhook.Limits{})
	address := site.url(t, site.activate(t, chatDocument("Shop chat", publicChat(map[string]any{"allowedOrigins": "https://shop.example"}, nil), replyNode("reply", "hi"))))
	preflight := func(origin string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodOptions, address, nil)
		request.Header.Set("Origin", origin)
		request.Header.Set("Access-Control-Request-Method", http.MethodPost)
		request.Header.Set("Access-Control-Request-Headers", "content-type")
		return site.serve(request)
	}
	allowed := preflight("https://shop.example")
	if allowed.Code != http.StatusNoContent || allowed.Header().Get("Access-Control-Allow-Origin") != "https://shop.example" ||
		allowed.Header().Get("Access-Control-Allow-Methods") != "GET, POST, OPTIONS" ||
		allowed.Header().Get("Access-Control-Allow-Headers") != "content-type" {
		t.Errorf("allowed preflight = %d %v", allowed.Code, allowed.Header())
	}
	if other := preflight("https://evil.example"); other.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("another origin got Access-Control-Allow-Origin %q", other.Header().Get("Access-Control-Allow-Origin"))
	}
	request := chatPost(address, helloMessage)
	request.Header.Set("Origin", "https://shop.example")
	if answer := site.serve(request); answer.Header().Get("Access-Control-Allow-Origin") != "https://shop.example" {
		t.Errorf("the message answer carried no Allow-Origin for the allowed page")
	}
}

// A chat's allowed origins decide which sites may send it messages at all.
// CORS alone only hides the answer, and a message with files is a multipart
// form post a browser sends with no preflight, so a page on any site could run
// the workflow. A message from an origin the list does not name is refused
// before it is counted or queued; the instance's own page, a caller that names
// no origin, and a chat open to `*` are not held to the list.
func TestAChatTakesMessagesOnlyFromTheOriginsItAllows(t *testing.T) {
	store, err := binary.NewFileStore(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatalf("NewFileStore() error = %v", err)
	}
	workspace := &allowanceLimiter{capacity: 1000}
	site := newChatSite(t, func(deps *engine.ServiceDeps) { deps.Binaries = store }, webhook.Limits{ChatCallerPerMinute: 1000},
		func(handler *webhook.Handler) {
			handler.WithBinaries(store).WithRateLimiter(workspace).WithPublicURL("https://flows.example:443/kf/")
		})
	listed := site.url(t, site.activate(t, chatDocument("Shop chat", publicChat(map[string]any{
		"allowedOrigins": "https://Shop.example/, https://www.shop.example", "allowFileUploads": true, "allowedFilesMimeTypes": "text/plain",
	}, nil), replyNode("reply", "hi"))))
	anyone := site.url(t, site.activate(t, chatDocument("Open chat", publicChat(map[string]any{
		"allowedOrigins": "*", "allowFileUploads": true, "allowedFilesMimeTypes": "text/plain",
	}, nil), replyNode("reply", "hi"))))
	unlisted := site.url(t, site.activate(t, chatDocument("Default chat", publicChat(nil, nil), replyNode("reply", "hi"))))

	type message func(address string) *http.Request
	jsonMessage := func(address string) *http.Request { return chatPost(address, helloMessage) }
	historyLoad := func(address string) *http.Request {
		return chatPost(address, `{"action":"loadPreviousSession","sessionId":"session-1"}`)
	}
	// The post a widget sends with a file: multipart/form-data, which a
	// browser sends cross-site with no preflight.
	multipartMessage := func(address string) *http.Request {
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		_ = writer.WriteField("action", "sendMessage")
		_ = writer.WriteField("sessionId", "s-files")
		_ = writer.WriteField("chatInput", "a file")
		header := textproto.MIMEHeader{}
		header.Set("Content-Disposition", `form-data; name="files"; filename="note.txt"`)
		header.Set("Content-Type", "text/plain")
		part, _ := writer.CreatePart(header)
		_, _ = part.Write([]byte("hello file"))
		_ = writer.Close()
		request := httptest.NewRequest(http.MethodPost, address, &body)
		request.Header.Set("Content-Type", writer.FormDataContentType())
		return request
	}
	send := func(build message, address string, headers map[string]string) *httptest.ResponseRecorder {
		return site.serve(withHeaders(build(address), headers))
	}
	kinds := map[string]message{"JSON": jsonMessage, "multipart": multipartMessage, "loadPreviousSession": historyLoad}

	refused := []struct {
		name    string
		headers map[string]string
	}{
		{"another site", map[string]string{"Origin": "https://evil.example"}},
		{"a listed name under another site", map[string]string{"Origin": "https://shop.example.evil.example"}},
		{"a listed host on another scheme", map[string]string{"Origin": "http://shop.example"}},
		{"a sandboxed frame", map[string]string{"Origin": "null"}},
		{"server.public_url's name under another site", map[string]string{"Origin": "https://flows.example.evil"}},
		// With server.public_url set, the request's Host is not this
		// instance's origin. A page on a name its author controls, rebound by
		// DNS to this instance's address, sends that name as Host and as
		// Origin alike; it must not pass for the hosted page.
		{"the request's own Host when public_url is set", map[string]string{"Origin": "http://example.com"}},
		{"a DNS-rebound name, as Host and Origin", map[string]string{"Origin": "http://rebound.example", "Host": "rebound.example"}},
	}
	for name, build := range kinds {
		for _, sender := range refused {
			queued, spent := site.queuedCount(), workspace.spent()
			answer := send(build, listed, sender.headers)
			if answer.Code != http.StatusForbidden || answer.Header().Get("Content-Type") != "application/problem+json" {
				t.Errorf("%s from %s = %d %q %s, want 403 as a problem", name, sender.name, answer.Code, answer.Header().Get("Content-Type"), answer.Body)
			}
			if got := answer.Header().Get("Access-Control-Allow-Origin"); got != "" {
				t.Errorf("%s from %s carried Access-Control-Allow-Origin %q", name, sender.name, got)
			}
			if site.queuedCount() != queued || workspace.spent() != spent {
				t.Errorf("%s from %s queued %d runs and spent %d workspace tokens, want none", name, sender.name,
					site.queuedCount()-queued, workspace.spent()-spent)
			}
		}
	}

	admitted := []struct {
		name    string
		address string
		headers map[string]string
	}{
		{"a listed origin", listed, map[string]string{"Origin": "https://shop.example"}},
		{"another listed origin, in other case", listed, map[string]string{"Origin": "https://WWW.shop.example"}},
		{"no Origin (a server, curl)", listed, nil},
		{"server.public_url's origin, its default port left out", listed, map[string]string{"Origin": "https://flows.example"}},
		{"server.public_url's origin, whatever Host the proxy sends", listed, map[string]string{"Origin": "https://flows.example", "Host": "kilasflow:8080"}},
		{"any origin when the list is *", anyone, map[string]string{"Origin": "https://evil.example"}},
		{"null when the list is *", anyone, map[string]string{"Origin": "null"}},
		{"any origin with no list", unlisted, map[string]string{"Origin": "https://evil.example"}},
	}
	for _, sender := range admitted {
		for name, build := range kinds {
			if sender.address == unlisted && name == "multipart" {
				// The chat with no list takes no files.
				continue
			}
			queued := site.queuedCount()
			answer := send(build, sender.address, sender.headers)
			if answer.Code != http.StatusOK {
				t.Errorf("%s, %s = %d %s, want 200", sender.name, name, answer.Code, answer.Body)
				continue
			}
			if name != "loadPreviousSession" && site.queuedCount() != queued+1 {
				t.Errorf("%s, %s queued %d runs, want 1", sender.name, name, site.queuedCount()-queued)
			}
		}
	}

	// n8n's shape of the address, with /chat after the route, is the same
	// chat and held to the same list.
	if answer := send(jsonMessage, listed+"/chat", map[string]string{"Origin": "https://evil.example"}); answer.Code != http.StatusForbidden {
		t.Errorf("an unlisted origin at /chat = %d, want 403", answer.Code)
	}
	if answer := send(jsonMessage, listed+"/chat", map[string]string{"Origin": "https://shop.example"}); answer.Code != http.StatusOK {
		t.Errorf("a listed origin at /chat = %d %s, want 200", answer.Code, answer.Body)
	}

	// Another webhook keeps today's answer: the list only withholds the CORS
	// header, and the request runs.
	hook := site.url(t, site.activate(t, webhookDocument("Hook", map[string]any{
		"path": "orders", "httpMethod": http.MethodPost, "responseMode": "immediate", "options": map[string]any{"allowedOrigins": "https://shop.example"},
	})))
	queued := site.queuedCount()
	request := httptest.NewRequest(http.MethodPost, hook, strings.NewReader(`{"a":1}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "https://evil.example")
	if answer := site.serve(request); answer.Code != http.StatusOK || answer.Header().Get("Access-Control-Allow-Origin") != "" || site.queuedCount() != queued+1 {
		t.Errorf("a plain webhook from an unlisted origin = %d (Allow-Origin %q, %d queued), want 200 with no Allow-Origin and one run",
			answer.Code, answer.Header().Get("Access-Control-Allow-Origin"), site.queuedCount()-queued)
	}
}

// withHeaders sets headers on request, Host as the request's own Host (the
// name a browser asked for), and returns it.
func withHeaders(request *http.Request, headers map[string]string) *http.Request {
	for name, value := range headers {
		if name == "Host" {
			request.Host = value
			continue
		}
		request.Header.Set(name, value)
	}
	return request
}

// Without server.public_url, this instance's origin is the one the request
// arrived at: its scheme (TLS, else the first entry of a proxy's
// X-Forwarded-Proto, in any case) and its Host. It is the same rule the
// embedded editor and KilasFlow user auth hold an Origin to (embed.SelfOrigin).
func TestAChatWithoutAPublicURLTakesTheRequestsOwnOrigin(t *testing.T) {
	site := newChatSite(t, nil, webhook.Limits{})
	listed := site.url(t, site.activate(t, chatDocument("Shop chat", publicChat(map[string]any{
		"allowedOrigins": "https://shop.example",
	}, nil), replyNode("reply", "hi"))))

	for _, test := range []struct {
		name    string
		headers map[string]string
		tls     bool
		want    int
	}{
		{"the instance's own origin, unlisted", map[string]string{"Origin": "http://example.com"}, false, http.StatusOK},
		{"the instance's own origin behind a TLS proxy", map[string]string{"Origin": "https://example.com", "X-Forwarded-Proto": "https"}, false, http.StatusOK},
		{"a proxy chain's first entry, in any case", map[string]string{"Origin": "https://example.com", "X-Forwarded-Proto": "HTTPS, http"}, false, http.StatusOK},
		{"a TLS connection, whatever a header says", map[string]string{"Origin": "https://example.com", "X-Forwarded-Proto": "http"}, true, http.StatusOK},
		{"the request's Host, as the browser named it", map[string]string{"Origin": "http://flows.internal:8080", "Host": "flows.internal:8080"}, false, http.StatusOK},
		{"plain http on a request a proxy says is https", map[string]string{"Origin": "http://example.com", "X-Forwarded-Proto": "https"}, false, http.StatusForbidden},
		{"https on a plain request", map[string]string{"Origin": "https://example.com"}, false, http.StatusForbidden},
		{"another host", map[string]string{"Origin": "http://evil.example"}, false, http.StatusForbidden},
	} {
		request := withHeaders(chatPost(listed, helloMessage), test.headers)
		if test.tls {
			request.TLS = &tls.ConnectionState{}
		}
		queued := site.queuedCount()
		answer := site.serve(request)
		if answer.Code != test.want {
			t.Errorf("%s = %d %s, want %d", test.name, answer.Code, answer.Body, test.want)
		}
		if want := map[bool]int{true: 1, false: 0}[test.want == http.StatusOK]; site.queuedCount()-queued != want {
			t.Errorf("%s queued %d runs, want %d", test.name, site.queuedCount()-queued, want)
		}
	}
}

// The origin check holds every chat message to the list, whatever mode or
// authentication the chat has, and nothing else: an embedded chat at both of
// its addresses; a KilasFlow user auth chat before its sign-in check is
// asked; and never the page (GET, HEAD) or a preflight (OPTIONS), which run
// nothing and only lack the CORS header the list withholds.
func TestTheOriginCheckHoldsEveryChatMessageAndNothingElse(t *testing.T) {
	var asked int
	site := newChatSite(t, nil, webhook.Limits{}, func(handler *webhook.Handler) {
		handler.WithPublicURL("https://flows.example").WithChatIdentity(webhook.ChatIdentityFunc(func(*http.Request, string, string) (webhook.ChatCaller, bool, error) {
			asked++
			return webhook.ChatCaller{UserID: "usr-ada"}, true, nil
		}))
	})
	list := map[string]any{"allowedOrigins": "https://shop.example"}
	embedded := site.url(t, site.activate(t, chatDocument("Embedded", publicChat(list, map[string]any{"mode": webhook.ChatModeWebhook}), replyNode("reply", "hi"))))
	members := site.url(t, site.activate(t, chatDocument("Members", publicChat(list, map[string]any{"authentication": webhook.ChatAuthUser}), replyNode("reply", "hi"))))
	hosted := site.url(t, site.activate(t, chatDocument("Hosted", publicChat(list, nil), replyNode("reply", "hi"))))

	message := func(address, origin string) *httptest.ResponseRecorder {
		return site.serve(withHeaders(chatPost(address, helloMessage), map[string]string{"Origin": origin}))
	}
	for _, address := range []string{embedded, embedded + "/chat"} {
		queued := site.queuedCount()
		if answer := message(address, "https://evil.example"); answer.Code != http.StatusForbidden || site.queuedCount() != queued {
			t.Errorf("an embedded chat at %s, from another site = %d (%d queued), want 403 and none", address, answer.Code, site.queuedCount()-queued)
		}
		if answer := message(address, "https://shop.example"); answer.Code != http.StatusOK {
			t.Errorf("an embedded chat at %s, from a listed site = %d %s, want 200", address, answer.Code, answer.Body)
		}
	}

	queued := site.queuedCount()
	if answer := message(members, "https://evil.example"); answer.Code != http.StatusForbidden || asked != 0 || site.queuedCount() != queued {
		t.Errorf("a user auth chat from another site = %d (sign-in check asked %d times, %d queued), want 403 before the check", answer.Code, asked, site.queuedCount()-queued)
	}
	if answer := message(members, "https://flows.example"); answer.Code != http.StatusOK || asked != 1 {
		t.Errorf("a user auth chat from its own page = %d (sign-in check asked %d times), want 200 after the check", answer.Code, asked)
	}

	for _, origin := range []string{"https://evil.example", "null", "http://example.com"} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			page := site.serve(withHeaders(httptest.NewRequest(method, hosted, nil), map[string]string{"Origin": origin}))
			if page.Code != http.StatusOK || page.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Errorf("%s of the page from %s = %d (Allow-Origin %q), want 200 with none", method, origin, page.Code, page.Header().Get("Access-Control-Allow-Origin"))
			}
		}
		preflight := withHeaders(httptest.NewRequest(http.MethodOptions, hosted, nil), map[string]string{
			"Origin": origin, "Access-Control-Request-Method": http.MethodPost, "Access-Control-Request-Headers": "content-type",
		})
		if answer := site.serve(preflight); answer.Code != http.StatusNoContent || answer.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("a preflight from %s = %d (Allow-Origin %q), want 204 with none", origin, answer.Code, answer.Header().Get("Access-Control-Allow-Origin"))
		}
	}
	if site.queuedCount() != queued+1 {
		t.Errorf("the pages and preflights queued %d runs, want none", site.queuedCount()-queued-1)
	}
}

// A refused message is refused at the boundary: the caller learns what to
// fix, and no run is queued.
func TestAnInvalidChatMessageQueuesNothing(t *testing.T) {
	site := newChatSite(t, nil, webhook.Limits{})
	address := site.url(t, site.activate(t, chatDocument("Strict", publicChat(nil, nil), replyNode("reply", "hi"))))
	for body, status := range map[string]int{
		`{"action":"sendMessage","sessionId":"bad id","chatInput":"hi"}`:                http.StatusBadRequest,
		`{"action":"sendMessage","sessionId":"s","chatInput":` + strings.Repeat("[", 5): http.StatusBadRequest,
		`{"action":"shout","sessionId":"s"}`:                                            http.StatusBadRequest,
	} {
		if answer := site.serve(chatPost(address, body)); answer.Code != status || answer.Header().Get("Content-Type") != "application/problem+json" {
			t.Errorf("%s = %d %s, want %d as a problem", body, answer.Code, answer.Body, status)
		}
	}
	form := httptest.NewRequest(http.MethodPost, address, strings.NewReader("--x--"))
	form.Header.Set("Content-Type", "multipart/form-data; boundary=x")
	if answer := site.serve(form); answer.Code != http.StatusUnsupportedMediaType {
		t.Errorf("multipart with uploads off = %d, want 415", answer.Code)
	}
	if site.queuedCount() != 0 {
		t.Errorf("an invalid message queued %d runs", site.queuedCount())
	}
}

// Files sent with a message reach the workflow as binary data, stored under
// the run that received them, with n8n's `files` summary and no encoded
// bytes left on the item.
func TestAChatMessageCarriesItsFilesIntoTheRun(t *testing.T) {
	store, err := binary.NewFileStore(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatalf("NewFileStore() error = %v", err)
	}
	site := newChatSite(t, func(deps *engine.ServiceDeps) { deps.Binaries = store }, webhook.Limits{},
		func(handler *webhook.Handler) { handler.WithBinaries(store) })
	address := site.url(t, site.activate(t, chatDocument("Uploads", publicChat(map[string]any{
		"allowFileUploads": true, "allowedFilesMimeTypes": "image/*, text/plain",
	}, nil), replyNode("reply", "got it"))))

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("action", "sendMessage")
	_ = writer.WriteField("sessionId", "s-files")
	_ = writer.WriteField("chatInput", "two files")
	_ = writer.WriteField("metadata", `{"from":"widget"}`)
	for _, file := range [][3]string{{"photo.png", "image/png", "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"}, {"note.txt", "text/plain", "hello file"}} {
		header := textproto.MIMEHeader{}
		header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="files"; filename=%q`, file[0]))
		header.Set("Content-Type", file[1])
		part, _ := writer.CreatePart(header)
		_, _ = part.Write([]byte(file[2]))
	}
	_ = writer.Close()
	request := httptest.NewRequest(http.MethodPost, address, &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	if answer := site.serve(request); answer.Code != http.StatusOK {
		t.Fatalf("answer = %d %s", answer.Code, answer.Body)
	}

	record, err := site.runtime.Get(context.Background(), site.tenant, site.lastExecution(t))
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	var trigger [][]workflow.Item
	for _, run := range record.NodeRuns {
		if run.NodeID == "chat" {
			_ = json.Unmarshal(run.Output, &trigger)
		}
	}
	if len(trigger) == 0 || len(trigger[0]) == 0 {
		t.Fatalf("no trigger item in %s", record.ID)
	}
	item := trigger[0][0]
	if _, encoded := item.JSON[webhook.ChatFilesKey]; encoded {
		t.Error("the encoded files are still on the item")
	}
	files, _ := item.JSON["files"].([]any)
	if len(files) != 2 || item.JSON["metadata"].(map[string]any)["from"] != "widget" {
		t.Fatalf("item = %v, want two files described and the metadata", item.JSON)
	}
	described := files[1].(map[string]any)
	if described["fileName"] != "note.txt" || described["mimeType"] != "text/plain" || described["fileExtension"] != "txt" ||
		described["binaryKey"] != "data1" || described["fileSize"] != float64(len("hello file")) {
		t.Errorf("file = %v", described)
	}
	reference, found := item.Binary["data1"]
	if !found {
		t.Fatalf("binaries = %v, want data0 and data1", item.Binary)
	}
	contents, _, err := store.Get(binary.Scope{TenantID: site.tenant.ID, ExecutionID: record.ID}, reference.ID)
	if err != nil {
		t.Fatalf("the file is not stored under its run: %v", err)
	}
	defer contents.Close()
	if stored, _ := io.ReadAll(contents); string(stored) != "hello file" {
		t.Errorf("stored = %q, want the bytes sent", stored)
	}
}

// A message with files on a server with no binary storage is refused before
// a run that could only fail.
func TestAChatRefusesFilesItHasNowhereToKeep(t *testing.T) {
	site := newChatSite(t, nil, webhook.Limits{})
	address := site.url(t, site.activate(t, chatDocument("No storage", publicChat(map[string]any{"allowFileUploads": true}, nil), replyNode("reply", "hi"))))
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("action", "sendMessage")
	_ = writer.WriteField("sessionId", "s")
	_ = writer.WriteField("chatInput", "")
	part, _ := writer.CreateFormFile("files", "a.txt")
	_, _ = part.Write([]byte("x"))
	_ = writer.Close()
	request := httptest.NewRequest(http.MethodPost, address, &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	if answer := site.serve(request); answer.Code != http.StatusUnsupportedMediaType || site.queuedCount() != 0 {
		t.Fatalf("answer = %d %s with %d queued, want 415 and nothing queued", answer.Code, answer.Body, site.queuedCount())
	}
}

// Each chat request is counted once, accepted or refused.
func TestEveryChatAnswerIsCountedOnce(t *testing.T) {
	recorder := &outcomeRecorder{}
	site := newChatSite(t, nil, webhook.Limits{}, func(handler *webhook.Handler) { handler.WithMetrics(recorder) })
	address := site.url(t, site.activate(t, chatDocument("Counted", publicChat(nil, nil), replyNode("reply", "hi"))))
	site.serve(httptest.NewRequest(http.MethodGet, address, nil))
	site.serve(chatPost(address, helloMessage))
	site.serve(chatPost(address, `{"action":"nope","sessionId":"s"}`))
	site.serve(chatPost(address, `{"action":"loadPreviousSession","sessionId":"s"}`))
	tenant := site.tenant.ID
	want := []string{tenant + " accepted", tenant + " accepted", tenant + " refused", tenant + " accepted"}
	if got := recorder.outcomes(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("outcomes = %v, want %v", got, want)
	}
}

// Extract binds a trigger whose declaration says to, and carries the memory
// wired into it; a node whose BindWhen says no binds nothing.
func TestExtractHonoursBindWhenAndCarriesTheTriggersMemory(t *testing.T) {
	extract := webhook.Extract(newHarness(t).registry, nodes.WebhookPath)
	document := chatDocument("Extracted", publicChat(map[string]any{"loadPreviousSession": webhook.ChatLoadMemory}, nil), replyNode("reply", "hi"))
	document.Nodes = append(document.Nodes, simpleMemory())
	document.Connections = append(document.Connections, workflow.Connection{
		ID: "c-memory", Kind: workflow.ConnectionMemory,
		Source: workflow.Endpoint{NodeID: "memory", Port: "memory"}, Target: workflow.Endpoint{NodeID: "chat", Port: "memory"},
	})
	triggers := extract(document)
	if len(triggers) != 2 || triggers[0].Method != http.MethodPost || triggers[1].Method != http.MethodGet {
		t.Fatalf("triggers = %+v, want POST and GET", triggers)
	}
	memory, _ := triggers[0].Parameters["$chatMemory"].(map[string]any)
	if memory["id"] != "memory" || memory["type"] != nodes.MemoryNodeType || memory["parameters"].(map[string]any)["sessionKey"] != "fixed" {
		t.Errorf("carried memory = %v, want the node wired into the trigger", memory)
	}

	document.Nodes[0].Parameters["public"] = false
	if private := extract(document); len(private) != 0 {
		t.Errorf("a private chat extracted %d bindings, want none", len(private))
	}
	document.Nodes[0].Parameters["public"] = true
	document.Nodes[len(document.Nodes)-1].Disabled = true
	if carried := extract(document); carried[0].Parameters["$chatMemory"] != nil {
		t.Error("a disabled memory was carried")
	}
}

// A chat streams its agents and nothing else: Extract carries their IDs under
// $streamNodes, and a workflow with no agent carries an empty list, which
// streams nothing rather than everything.
func TestExtractCarriesAChatsAgentsAsItsStreamNodes(t *testing.T) {
	extract := webhook.Extract(newHarness(t).registry, nodes.WebhookPath)
	streaming := publicChat(map[string]any{"responseMode": webhook.ChatRespondStreaming}, nil)
	agent := func(id string, disabled bool) workflow.Node {
		return workflow.Node{ID: id, Name: "Agent " + id, Type: nodes.AgentNodeType, TypeVersion: workflow.V(1), Disabled: disabled}
	}
	chain := workflow.Node{ID: "chain", Name: "Classify", Type: nodes.ChainNodeType, TypeVersion: workflow.V(1)}
	streamed := func(document workflow.Document) any {
		t.Helper()
		triggers := extract(document)
		if len(triggers) == 0 {
			t.Fatal("the chat bound nothing")
		}
		value, present := triggers[0].Parameters["$streamNodes"]
		if !present {
			t.Fatal("the chat carries no $streamNodes, so every node would stream")
		}
		return value
	}
	document := chatDocument("Agents", streaming, replyNode("reply", "hi"))
	document.Nodes = append(document.Nodes, chain, agent("agent-a", false), agent("agent-b", false), agent("agent-off", true))
	if got := fmt.Sprint(streamed(document)); got != "[agent-a agent-b]" {
		t.Errorf("stream nodes = %s, want the two enabled agents", got)
	}
	bare := chatDocument("No agent", streaming, replyNode("reply", "hi"))
	bare.Nodes = append(bare.Nodes, chain)
	if ids, ok := streamed(bare).([]string); !ok || ids == nil || len(ids) != 0 {
		t.Errorf("stream nodes = %#v, want an empty list (stream nothing)", streamed(bare))
	}
}

// usersByEmail answers the session gate's account re-read.
type usersByEmail map[string]repository.User

func (users usersByEmail) FindUserForLogin(_ context.Context, email string) (repository.User, error) {
	user, found := users[email]
	if !found {
		return repository.User{}, repository.ErrNotFound
	}
	return user, nil
}

// The sign-in check composed exactly as wireChat composes it — the API's own
// SessionGate and ChatCallers, handed to the boundary as ChatIdentityFunc —
// with a real session cookie driven through ServeHTTP: a member of the chat's
// own workspace is admitted (page, HEAD and message, framed by this instance
// alone), a member of another workspace is not, and a post from another
// origin is not, cookie or no.
func TestAKilasFlowUserAuthChatAdmitsASessionAsComposedInProduction(t *testing.T) {
	key := make([]byte, 32)
	for index := range key {
		key[index] = byte(index*7 + 1)
	}
	issuer, err := auth.NewIssuer(key, time.Hour, nil)
	if err != nil {
		t.Fatalf("NewIssuer() error = %v", err)
	}
	users := usersByEmail{}
	sessions := middleware.NewSessionGate(middleware.AuthOptions{
		SignIn: signin.Fixed(config.AuthOn), Sessions: issuer, Users: users,
	})
	callers := middleware.NewChatCallers(sessions, nil, "", nil)
	site := newChatSite(t, nil, webhook.Limits{}, func(handler *webhook.Handler) {
		handler.WithChatIdentity(webhook.ChatIdentityFunc(callers.Identify))
	})
	member := repository.User{ID: "usr-ada", TenantID: site.tenant.ID, Email: "ada@example.test", PasswordHash: "pbkdf2-sha256$600000$c2FsdA$aGFzaA"}
	stranger := repository.User{ID: "usr-bob", TenantID: "tenant-elsewhere", Email: "bob@example.test", PasswordHash: "pbkdf2-sha256$600000$c2FsdA$aGFzaA"}
	users[member.Email], users[stranger.Email] = member, stranger
	cookie := func(user repository.User) *http.Cookie {
		_, token, err := issuer.IssueSession(user.ID, user.TenantID, user.Email, auth.UserVersion(user.PasswordHash, false))
		if err != nil {
			t.Fatalf("IssueSession() error = %v", err)
		}
		return &http.Cookie{Name: auth.CookieName(false), Value: token}
	}
	address := site.url(t, site.activate(t, chatDocument("Members", publicChat(map[string]any{"allowedOrigins": "*"},
		map[string]any{"authentication": webhook.ChatAuthUser}), replyNode("reply", "hi"))))

	message := func(user *repository.User, origin string) *httptest.ResponseRecorder {
		request := chatPost(address, helloMessage)
		if user != nil {
			request.AddCookie(cookie(*user))
		}
		if origin != "" {
			request.Header.Set("Origin", origin)
		}
		return site.serve(request)
	}
	if answer := message(&member, ""); answer.Code != http.StatusOK {
		t.Fatalf("a member's message = %d %s, want 200", answer.Code, answer.Body)
	}
	if got, _ := site.triggerItem(t)["user"].(map[string]any); got["id"] != member.ID || got["email"] != member.Email {
		t.Errorf("user on the item = %v, want the member", got)
	}
	if answer := message(&member, "http://example.com"); answer.Code != http.StatusOK {
		t.Errorf("a member's message from the page's own origin = %d %s, want 200", answer.Code, answer.Body)
	}
	before := site.queuedCount()
	for name, answer := range map[string]*httptest.ResponseRecorder{
		"another workspace's member":  message(&stranger, ""),
		"a member, from another site": message(&member, "https://evil.example"),
		"no session":                  message(nil, ""),
	} {
		if answer.Code != http.StatusUnauthorized {
			t.Errorf("%s = %d %s, want 401", name, answer.Code, answer.Body)
		}
	}
	if site.queuedCount() != before {
		t.Error("a refused caller queued a run")
	}

	for _, method := range []string{http.MethodGet, http.MethodHead} {
		signedIn := httptest.NewRequest(method, address, nil)
		signedIn.AddCookie(cookie(member))
		page := site.serve(signedIn)
		if page.Code != http.StatusOK {
			t.Fatalf("%s of the page, signed in = %d, want 200", method, page.Code)
		}
		// Allowed origins say `*`, but a page that acts with the visitor's
		// session is framed by this instance alone.
		if policy := page.Header().Get("Content-Security-Policy"); !strings.HasSuffix(policy, "; frame-ancestors 'self'") {
			t.Errorf("%s policy = %q, want frame-ancestors 'self' alone", method, policy)
		}
		if method == http.MethodHead && page.Body.Len() != 0 {
			t.Errorf("HEAD answered a body of %d bytes", page.Body.Len())
		}
		signedOut := site.serve(httptest.NewRequest(method, address, nil))
		if signedOut.Code != http.StatusUnauthorized {
			t.Errorf("%s of the page, signed out = %d, want 401", method, signedOut.Code)
		}
	}

	// With server.public_url set, the sign-in check and the chat's own origin
	// check name the same origin as this instance's (embed.SelfOrigin):
	// public_url's, never the request's Host, which a DNS-rebound name would
	// make its own. The chat here takes any origin, so the sign-in check
	// alone decides; the listed chat refuses before it.
	public := middleware.NewChatCallers(sessions, nil, "https://flows.example:443/", nil)
	behindProxy := newChatSite(t, nil, webhook.Limits{}, func(handler *webhook.Handler) {
		handler.WithChatIdentity(webhook.ChatIdentityFunc(public.Identify)).WithPublicURL("https://flows.example:443/")
	})
	member.TenantID = behindProxy.tenant.ID
	users[member.Email] = member
	open := behindProxy.url(t, behindProxy.activate(t, chatDocument("Members", publicChat(map[string]any{"allowedOrigins": "*"},
		map[string]any{"authentication": webhook.ChatAuthUser}), replyNode("reply", "hi"))))
	listed := behindProxy.url(t, behindProxy.activate(t, chatDocument("Listed members", publicChat(map[string]any{"allowedOrigins": "https://shop.example"},
		map[string]any{"authentication": webhook.ChatAuthUser}), replyNode("reply", "hi"))))
	for _, test := range []struct {
		name, address string
		headers       map[string]string
		want          int
	}{
		{"public_url's origin", open, map[string]string{"Origin": "https://flows.example"}, http.StatusOK},
		{"public_url's origin, listed chat", listed, map[string]string{"Origin": "https://flows.example"}, http.StatusOK},
		{"the request's Host", open, map[string]string{"Origin": "http://example.com"}, http.StatusUnauthorized},
		{"a DNS-rebound name", open, map[string]string{"Origin": "http://rebound.example", "Host": "rebound.example"}, http.StatusUnauthorized},
		{"a DNS-rebound name, listed chat", listed, map[string]string{"Origin": "http://rebound.example", "Host": "rebound.example"}, http.StatusForbidden},
	} {
		request := withHeaders(chatPost(test.address, helloMessage), test.headers)
		request.AddCookie(cookie(member))
		queued := behindProxy.queuedCount()
		answer := behindProxy.serve(request)
		if answer.Code != test.want {
			t.Errorf("behind public_url, %s = %d %s, want %d", test.name, answer.Code, answer.Body, test.want)
		}
		if test.want != http.StatusOK && behindProxy.queuedCount() != queued {
			t.Errorf("behind public_url, %s queued a run", test.name)
		}
	}
}

// A chat is never deduplicated by a header its sender sets: a document whose
// Chat Trigger carries a deliveryIdHeader anyway answers every message, so a
// header can neither swallow a visitor's message as a duplicate nor name a
// delivery claim beside the chat's sessions.
func TestAChatIgnoresADeliveryIDHeader(t *testing.T) {
	site := newChatSite(t, nil, webhook.Limits{})
	document := chatDocument("Header", publicChat(nil, map[string]any{"deliveryIdHeader": "X-Delivery-Id"}), replyNode("reply", "hi"))
	address := site.url(t, site.activate(t, document))
	for attempt := 1; attempt <= 2; attempt++ {
		request := chatPost(address, helloMessage)
		request.Header.Set("X-Delivery-Id", "chat-session:same")
		answer := site.serve(request)
		if answer.Code != http.StatusOK || strings.Contains(answer.Body.String(), "duplicate") || !strings.Contains(answer.Body.String(), "hi") {
			t.Fatalf("message %d answered %d (%s), want the run's reply", attempt, answer.Code, answer.Body)
		}
	}
}

func TestWithoutDeliveryHeaderLeavesTheBindingItCopies(t *testing.T) {
	binding := repository.WebhookBinding{Parameters: map[string]any{"deliveryIdHeader": "X-Id", "public": true}}
	stripped := webhook.WithoutDeliveryHeaderForTest(binding)
	if _, present := stripped.Parameters["deliveryIdHeader"]; present || stripped.Parameters["public"] != true {
		t.Errorf("stripped parameters = %v, want public kept and no deliveryIdHeader", stripped.Parameters)
	}
	if binding.Parameters["deliveryIdHeader"] != "X-Id" {
		t.Error("stripping changed the binding it copied")
	}
}
