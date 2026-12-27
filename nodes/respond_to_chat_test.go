package nodes_test

// Respond to Chat (kilasflow.respondToChat): what it accepts when saved, the
// runs it refuses, what it says, what it passes on, how it waits for the
// reply, and what it adds to memory.

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// respondToChatRun is a run of the public chat, as the chat boundary starts
// one: a webhook run of a top-level workflow.
var respondToChatRun = engine.ExecutionContext{
	ID: "exec-chat", Mode: string(execution.TriggerWebhook), TenantID: "tenant-a", WorkflowID: "wf-1",
}

// chatMessageInput is the trigger item a chat message starts its run with.
var chatMessageInput = workflow.Item{JSON: map[string]any{"action": "sendMessage", "sessionId": "s-1", "chatInput": "hi"}}

// chatTriggerAnsweringWith is the trigger a run started from: a Chat Trigger
// whose response mode is mode ("" leaves the option out).
func chatTriggerAnsweringWith(mode string) engine.TriggerNode {
	parameters := map[string]any{"public": true}
	if mode != "" {
		parameters["options"] = map[string]any{"responseMode": mode}
	}
	return engine.TriggerNode{Type: nodes.ChatTriggerNodeType, Parameters: parameters}
}

func respondToChatDefinition(t *testing.T) node.Definition {
	t.Helper()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, found := registry.Get(nodes.RespondToChatNodeType, workflow.V(1))
	if !found {
		t.Fatalf("%s is not registered", nodes.RespondToChatNodeType)
	}
	return definition
}

// respondToChatIR is the node as the compiler hands it to the executor.
func respondToChatIR(t *testing.T, parameters map[string]any) workflow.IRNode {
	t.Helper()
	ir := flowNode(t, nodes.RespondToChatNodeType, parameters)
	ir.ID, ir.Name = "respond", "Respond to Chat"
	return ir
}

// chatEvents collects the chat messages a node hands over.
type chatEvents struct {
	events []engine.NodeEvent
}

func (collected *chatEvents) sink(event engine.NodeEvent) {
	collected.events = append(collected.events, event)
}

// messages decodes each chat.message event's detail, and fails on any other
// event: this node publishes nothing else.
func (collected *chatEvents) messages(t *testing.T) []webhook.ChatMessageDetail {
	t.Helper()
	messages := make([]webhook.ChatMessageDetail, 0, len(collected.events))
	for _, event := range collected.events {
		if event.Name != engine.ChatMessageEventName {
			t.Fatalf("event %q published, want only %q", event.Name, engine.ChatMessageEventName)
		}
		if event.NodeID != "respond" {
			t.Errorf("event names node %q, want the Respond to Chat node", event.NodeID)
		}
		var detail webhook.ChatMessageDetail
		if err := json.Unmarshal(event.Detail, &detail); err != nil {
			t.Fatalf("event detail %s: %v", event.Detail, err)
		}
		messages = append(messages, detail)
	}
	return messages
}

func TestRespondToChatIsRegistered(t *testing.T) {
	t.Parallel()

	definition := respondToChatDefinition(t)
	if definition.ExecutorID != nodes.RespondToChatExecutorID {
		t.Errorf("executor = %q, want %q", definition.ExecutorID, nodes.RespondToChatExecutorID)
	}
	if !definition.WholeBatch {
		t.Error("Respond to Chat is resolved one item at a time; it would send its message once per item")
	}
	flowExecutor(t, nodes.RespondToChatExecutorID)

	// The memory input exists only while the message goes to memory.
	for _, c := range []struct {
		parameters map[string]any
		memory     bool
	}{
		{nil, false},
		{map[string]any{"options": map[string]any{}}, false},
		{map[string]any{"options": map[string]any{"memoryConnection": false}}, false},
		{map[string]any{"options": map[string]any{"memoryConnection": "true"}}, false},
		{map[string]any{"options": map[string]any{"memoryConnection": true}}, true},
	} {
		inputs, outputs := definition.PortsFor(c.parameters, workflow.V(1))
		names := make([]string, 0, len(inputs))
		for _, port := range inputs {
			names = append(names, port.Name+":"+string(port.Kind))
		}
		want := []string{"main:" + string(workflow.ConnectionMain)}
		if c.memory {
			want = append(want, "memory:"+string(workflow.ConnectionMemory))
		}
		if !reflect.DeepEqual(names, want) {
			t.Errorf("PortsFor(%v) inputs = %v, want %v", c.parameters, names, want)
		}
		if len(outputs) != 1 || outputs[0].Kind != workflow.ConnectionMain {
			t.Errorf("PortsFor(%v) outputs = %+v, want one main output", c.parameters, outputs)
		}
	}
}

// A configuration the node cannot run is refused when it is saved, naming
// what is wrong; n8n's own spellings are accepted.
func TestRespondToChatValidation(t *testing.T) {
	t.Parallel()
	definition := respondToChatDefinition(t)

	for _, c := range []struct {
		name       string
		parameters map[string]any
		refused    string // a fragment of the refusal; empty when accepted
	}{
		{name: "send by default", parameters: map[string]any{"message": "hi"}},
		{name: "send", parameters: map[string]any{"message": "hi", "operation": "send"}},
		{name: "send and wait", parameters: map[string]any{"message": "hi", "operation": "sendAndWait"}},
		{name: "n8n's first version waiting", parameters: map[string]any{"message": "hi", "waitUserReply": true}},
		{name: "n8n's first version not waiting", parameters: map[string]any{"message": "hi", "waitUserReply": false}},
		{name: "a free-text reply", parameters: map[string]any{"message": "hi", "operation": "sendAndWait", "responseType": "freeText"}},
		{name: "memory on", parameters: map[string]any{"message": "hi", "options": map[string]any{"memoryConnection": true}}},

		{name: "a wait limit after an interval", parameters: waitingWithLimit(map[string]any{"limitType": "afterTimeInterval", "resumeAmount": 45.0, "resumeUnit": "minutes"})},
		{name: "a wait limit of n8n's defaults", parameters: waitingWithLimit(map[string]any{})},
		{name: "a wait limit of 7 days", parameters: waitingWithLimit(map[string]any{"resumeAmount": 7.0, "resumeUnit": "days"})},
		{name: "a wait limit at a time already past", parameters: waitingWithLimit(map[string]any{"limitType": "atSpecifiedTime", "maxDateAndTime": "2020-01-01T00:00:00Z"})},
		{name: "a wait limit from expressions", parameters: waitingWithLimit(map[string]any{"resumeAmount": expr("{{ $json.minutes }}"), "resumeUnit": "minutes"})},
		{name: "a leftover limit on a node that only sends", parameters: map[string]any{"message": "hi", "options": map[string]any{"limitWaitTime": map[string]any{"values": map[string]any{"resumeAmount": -1.0}}}}},

		{name: "a wait limit past 7 days", parameters: waitingWithLimit(map[string]any{"resumeAmount": 169.0, "resumeUnit": "hours"}), refused: "a wait of 169h0m0s is longer than this server's limit of 168h0m0s"},
		{name: "a wait limit past what a duration holds", parameters: waitingWithLimit(map[string]any{"resumeAmount": 1e9, "resumeUnit": "days"}), refused: "longer than this server's limit"},
		{name: "a negative wait limit", parameters: waitingWithLimit(map[string]any{"resumeAmount": -1.0}), refused: "a wait limit cannot be negative"},
		{name: "a wait limit of nothing", parameters: waitingWithLimit(map[string]any{"resumeAmount": 0.0}), refused: "a wait limit must be more than 0"},
		{name: "a wait limit at no time", parameters: waitingWithLimit(map[string]any{"limitType": "atSpecifiedTime"}), refused: "a wait limit at a specified time needs that time"},
		{name: "a wait limit at no date", parameters: waitingWithLimit(map[string]any{"limitType": "atSpecifiedTime", "maxDateAndTime": "soon"}), refused: "the wait limit: "},
		{name: "a wait limit in an unknown unit", parameters: waitingWithLimit(map[string]any{"resumeUnit": "weeks"}), refused: `wait unit "weeks" is not supported`},
		{name: "a wait limit of an unknown type", parameters: waitingWithLimit(map[string]any{"limitType": "never"}), refused: "limitType never is not supported"},
		{name: "a wait limit as a switch", parameters: map[string]any{"message": "hi", "operation": "sendAndWait", "options": map[string]any{"limitWaitTime": true}}, refused: "options.limitWaitTime must be a collection"},
		{name: "wait limit values as text", parameters: map[string]any{"message": "hi", "waitUserReply": true, "options": map[string]any{"limitWaitTime": map[string]any{"values": "1h"}}}, refused: "options.limitWaitTime.values must be a collection"},
		{name: "an unknown operation", parameters: map[string]any{"message": "hi", "operation": "sendAndForget"}, refused: `operation "sendAndForget" is not supported`},
		{name: "an approval reply", parameters: map[string]any{"message": "hi", "operation": "sendAndWait", "responseType": "approval"}, refused: "responseType approval is not supported"},
		{name: "a form reply", parameters: map[string]any{"message": "hi", "responseType": "customForm"}, refused: "responseType customForm is not supported"},
		{name: "waiting as text", parameters: map[string]any{"message": "hi", "waitUserReply": "yes"}, refused: "waitUserReply must be true or false"},
		{name: "memory as text", parameters: map[string]any{"message": "hi", "options": map[string]any{"memoryConnection": "on"}}, refused: "options.memoryConnection must be true or false"},
		{name: "memory as an expression", parameters: map[string]any{"message": "hi", "options": map[string]any{"memoryConnection": map[string]any{"mode": "expression", "value": "{{ $json.remember }}"}}}, refused: "options.memoryConnection must be true or false"},
		{name: "options as an expression", parameters: map[string]any{"message": "hi", "options": map[string]any{"mode": "expression", "value": "{{ $json.options }}"}}, refused: "options cannot be an expression"},
		{name: "options as text", parameters: map[string]any{"message": "hi", "options": "memoryConnection"}, refused: "options must be a collection"},
	} {
		err := definition.Validate(workflow.Node{Type: nodes.RespondToChatNodeType, Parameters: c.parameters})
		switch {
		case c.refused == "" && err != nil:
			t.Errorf("%s: refused with %v, want accepted", c.name, err)
		case c.refused != "" && (err == nil || !strings.Contains(err.Error(), c.refused)):
			t.Errorf("%s: error = %v, want one saying %q", c.name, err, c.refused)
		}
	}
}

// respondToChatDocument is a chat answered by Respond to Chat nodes: the
// trigger, then a Respond to Chat node with parameters, and a Simple Memory
// keyed by the chat's session wired into it when memory is true.
func respondToChatDocument(respond map[string]any, memory bool) workflow.Document {
	document := workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf-1", Name: "Chat",
		Nodes: []workflow.Node{
			{ID: "chat", Name: "When chat message received", Type: nodes.ChatTriggerNodeType, TypeVersion: workflow.V(1),
				Parameters: chatTriggerAnsweringWith(webhook.ChatRespondNodes).Parameters},
			{ID: "respond", Name: "Respond to Chat", Type: nodes.RespondToChatNodeType, TypeVersion: workflow.V(1),
				Parameters: respond},
		},
		Connections: []workflow.Connection{
			{ID: "c-main", Kind: workflow.ConnectionMain, Source: workflow.Endpoint{NodeID: "chat", Port: "main"}, Target: workflow.Endpoint{NodeID: "respond", Port: "main"}},
		},
		Settings: map[string]any{},
	}
	if memory {
		document.Nodes = append(document.Nodes, workflow.Node{
			ID: "memory", Name: "Simple Memory", Type: nodes.MemoryNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{"sessionIdType": "customKey", "sessionKey": expr("{{ $json.sessionId }}")},
		})
		document.Connections = append(document.Connections, workflow.Connection{
			ID: "c-memory", Kind: workflow.ConnectionMemory,
			Source: workflow.Endpoint{NodeID: "memory", Port: "memory"}, Target: workflow.Endpoint{NodeID: "respond", Port: "memory"},
		})
	}
	return document
}

// The message is required: a node left without one does not compile.
func TestRespondToChatRequiresAMessage(t *testing.T) {
	t.Parallel()
	registry := aiRegistry(t)

	for name, parameters := range map[string]map[string]any{
		"absent": {"operation": "send"},
		"empty":  {"operation": "send", "message": ""},
	} {
		_, err := workflow.Compile(respondToChatDocument(parameters, false), registry)
		if err == nil || !strings.Contains(err.Error(), "message is required") {
			t.Errorf("%s: Compile() error = %v, want the missing message named", name, err)
		}
	}
	if _, err := workflow.Compile(respondToChatDocument(map[string]any{"message": "hi"}, false), registry); err != nil {
		t.Errorf("Compile() with a message = %v, want it to compile", err)
	}
}

// A run the node cannot answer fails it by name, before anything is said:
// one not started by a Chat Trigger, or by one answering another way.
func TestRespondToChatRefusesARunItCannotAnswer(t *testing.T) {
	t.Parallel()
	executor := flowExecutor(t, nodes.RespondToChatExecutorID)
	ir := respondToChatIR(t, map[string]any{"message": "hi"})
	input := workflow.NodeInput{"main": {{JSON: map[string]any{"chatInput": "hello"}}}}

	for _, c := range []struct {
		name    string
		trigger engine.TriggerNode
		refused string
	}{
		{"no trigger known", engine.TriggerNode{}, "start this workflow with When chat message received"},
		{"a webhook", engine.TriggerNode{Type: nodes.WebhookNodeType, Parameters: map[string]any{"path": "x"}}, "start this workflow with When chat message received"},
		{"a sub-workflow's trigger", engine.TriggerNode{Type: nodes.ExecuteWorkflowTriggerType}, "start this workflow with When chat message received"},
		{"a chat answering when it finishes", chatTriggerAnsweringWith(webhook.ChatRespondLastNode), "response mode to Using Respond to Chat nodes (responseNodes)"},
		{"a chat with the default answer", chatTriggerAnsweringWith(""), "response mode to Using Respond to Chat nodes"},
		{"a streaming chat", chatTriggerAnsweringWith(webhook.ChatRespondStreaming), "response mode to Using Respond to Chat nodes"},
		{"a chat answered by Respond to Webhook", chatTriggerAnsweringWith(webhook.ChatRespondNode), "response mode to Using Respond to Chat nodes"},
	} {
		events := &chatEvents{}
		output, err := executor.Execute(context.Background(), ir, input,
			engine.Request{Trigger: c.trigger, Execution: respondToChatRun, Events: events.sink})
		if err == nil || !strings.Contains(err.Error(), c.refused) || !strings.Contains(err.Error(), `node "Respond to Chat"`) {
			t.Errorf("%s: error = %v, want the node named and %q", c.name, err, c.refused)
		}
		if output != nil || len(events.events) != 0 {
			t.Errorf("%s: output %v and %d events, want nothing said or passed on", c.name, output, len(events.events))
		}
	}
}

// Sending says the message once, read from the first item, and passes every
// item on unchanged.
func TestRespondToChatSendsOneMessageAndPassesItsItemsOn(t *testing.T) {
	t.Parallel()
	executor := flowExecutor(t, nodes.RespondToChatExecutorID)
	items := []workflow.Item{
		{JSON: map[string]any{"name": "Ada", "sessionId": "s-1"}},
		{JSON: map[string]any{"name": "Grace", "sessionId": "s-1"}},
		{JSON: map[string]any{"name": "Linus", "sessionId": "s-1"}},
	}

	for _, c := range []struct {
		name    string
		message any
		want    string
	}{
		{"an expression", expr(`{{ "Hello " + $json.name + "!" }}`), "Hello Ada!"},
		{"plain text", "Thanks, one moment.", "Thanks, one moment."},
		{"not text", float64(42), "42"},
		{"a date", expr(`{{ DateTime.fromMillis(0, {zone: "utc"}) }}`), "1970-01-01T00:00:00.000+00:00"},
	} {
		events := &chatEvents{}
		output, err := executor.Execute(context.Background(), respondToChatIR(t, map[string]any{"operation": "send", "message": c.message}),
			workflow.NodeInput{"main": items},
			engine.Request{Trigger: chatTriggerAnsweringWith(webhook.ChatRespondNodes), Execution: respondToChatRun, Events: events.sink})
		if err != nil {
			t.Fatalf("%s: Execute() error = %v", c.name, err)
		}
		if got := events.messages(t); !reflect.DeepEqual(got, []webhook.ChatMessageDetail{{ChatMessage: c.want}}) {
			t.Errorf("%s: messages = %#v, want the one message %q", c.name, got, c.want)
		}
		if len(output) != 1 || !reflect.DeepEqual(output[0], items) {
			t.Errorf("%s: output = %#v, want the three items passed on unchanged", c.name, output)
		}
	}

	// With no items the message is still said, and nothing is passed on.
	events := &chatEvents{}
	output, err := executor.Execute(context.Background(), respondToChatIR(t, map[string]any{"message": "Anyone there?"}),
		workflow.NodeInput{}, engine.Request{Trigger: chatTriggerAnsweringWith(webhook.ChatRespondNodes), Execution: respondToChatRun, Events: events.sink})
	if err != nil {
		t.Fatalf("no items: Execute() error = %v", err)
	}
	if got := events.messages(t); len(got) != 1 || got[0].ChatMessage != "Anyone there?" {
		t.Errorf("no items: messages = %#v, want the message said", got)
	}
	if len(output) != 1 || output[0] == nil || len(output[0]) != 0 {
		t.Errorf("no items: output = %#v, want one empty main output", output)
	}
}

// Waiting suspends the run on the chat with the message kept for the chat to
// show, says nothing as an event, and n8n's first version's flag waits too.
func TestRespondToChatWaitsForTheReply(t *testing.T) {
	t.Parallel()
	executor := flowExecutor(t, nodes.RespondToChatExecutorID)
	items := []workflow.Item{{JSON: map[string]any{"name": "Ada"}}}

	for name, parameters := range map[string]map[string]any{
		"sendAndWait":   {"operation": "sendAndWait", "message": expr(`{{ "What is your order number, " + $json.name + "?" }}`)},
		"waitUserReply": {"waitUserReply": true, "message": expr(`{{ "What is your order number, " + $json.name + "?" }}`)},
	} {
		events := &chatEvents{}
		output, err := executor.Execute(context.Background(), respondToChatIR(t, parameters), workflow.NodeInput{"main": items},
			engine.Request{Input: chatMessageInput, Trigger: chatTriggerAnsweringWith(webhook.ChatRespondNodes), Execution: respondToChatRun, Events: events.sink})
		var suspended *engine.SuspendError
		if !errors.As(err, &suspended) {
			t.Fatalf("%s: Execute() = %v, %v; want the run suspended", name, output, err)
		}
		if suspended.Mode != engine.WaitModeChat {
			t.Errorf("%s: wait mode = %q, want %q", name, suspended.Mode, engine.WaitModeChat)
		}
		if suspended.ChatMessage != "What is your order number, Ada?" {
			t.Errorf("%s: message = %q, want the question resolved from the item", name, suspended.ChatMessage)
		}
		if len(events.events) != 0 {
			t.Errorf("%s: %d events published, want the message kept with the wait only", name, len(events.events))
		}
	}
}

// Through the runner, the wait's checkpoint keeps the message and the items
// the node was given, which is what the chat shows and resumes from; and
// the reply resumes the node as its output.
func TestRespondToChatKeepsItsMessageInTheCheckpoint(t *testing.T) {
	t.Parallel()
	registry := aiRegistry(t)
	ir, err := workflow.Compile(respondToChatDocument(map[string]any{
		"operation": "sendAndWait", "message": expr(`{{ "You said: " + $json.chatInput }}`),
	}, false), registry)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), nil, nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	runner := engine.NewRunner(executors)
	message := map[string]any{"action": "sendMessage", "sessionId": "s-1", "chatInput": "hello"}
	request := engine.Request{
		Input: workflow.Item{JSON: message}, Trigger: chatTriggerAnsweringWith(webhook.ChatRespondNodes),
		Execution: respondToChatRun, TriggerNodeID: "chat",
	}

	_, err = runner.Run(context.Background(), ir, request)
	var suspended *engine.SuspendError
	if !errors.As(err, &suspended) {
		t.Fatalf("Run() error = %v, want the run suspended on the chat", err)
	}
	if suspended.NodeID != "respond" || suspended.Mode != engine.WaitModeChat {
		t.Fatalf("suspended at %q in mode %q, want the Respond to Chat node waiting on the chat", suspended.NodeID, suspended.Mode)
	}
	pause, ok := engine.ChatPauseOf(repository.Wait{Mode: engine.WaitModeChat, Checkpoint: suspended.Checkpoint})
	if !ok {
		t.Fatal("ChatPauseOf() could not read the checkpoint")
	}
	if pause.Message != "You said: hello" {
		t.Errorf("checkpoint message = %q, want the message the node sent", pause.Message)
	}
	if len(pause.Items) != 1 || pause.Items[0].JSON["chatInput"] != "hello" || pause.Items[0].JSON["sessionId"] != "s-1" {
		t.Errorf("checkpoint items = %#v, want the chat message the node was given", pause.Items)
	}
	// Another wait mode with the same checkpoint is no chat pause.
	if _, ok := engine.ChatPauseOf(repository.Wait{Mode: engine.WaitModeForm, Checkpoint: suspended.Checkpoint}); ok {
		t.Error("ChatPauseOf() read a form wait as a chat pause")
	}

	var checkpoint engine.Checkpoint
	if err := json.Unmarshal(suspended.Checkpoint, &checkpoint); err != nil {
		t.Fatalf("decode checkpoint: %v", err)
	}
	reply := map[string]any{"action": "sendMessage", "sessionId": "s-1", "chatInput": "A-1234"}
	result, err := runner.Resume(context.Background(), ir, request, checkpoint, workflow.NodeOutput{{{JSON: reply}}})
	if err != nil {
		t.Fatalf("Resume() error = %v", err)
	}
	if got := result.Output["respond"]; len(got) != 1 || len(got[0]) != 1 || got[0][0].JSON["chatInput"] != "A-1234" {
		t.Errorf("resumed output = %#v, want the reply as the node's output", got)
	}
}

// Waiting is refused where nobody could answer, before anything is said or
// stored: inside a called sub-workflow, and on the canvas.
func TestRespondToChatRefusesToWaitWhereNobodyCanAnswer(t *testing.T) {
	t.Parallel()

	memory, err := ai.NewBufferMemory(ai.Retention{}, nil)
	if err != nil {
		t.Fatalf("NewBufferMemory() error = %v", err)
	}
	executor := nodes.NewRespondToChatExecutor(memory, sqlGuard(), localPolicy())
	ir := respondToChatIR(t, map[string]any{
		"operation": "sendAndWait", "message": "Which size?", "options": map[string]any{"memoryConnection": true},
	})
	input := workflow.NodeInput{
		"main":   {{JSON: map[string]any{"sessionId": "s-1"}}},
		"memory": {{JSON: map[string]any{"$ai": simpleMemoryDescriptor("s-1")}}},
	}

	called := respondToChatRun
	called.ParentID = "exec-parent"
	nested := respondToChatRun
	nested.Stack = []string{"wf-parent", "wf-1"}
	canvas := respondToChatRun
	canvas.Mode = string(execution.TriggerManual)
	byKey := canvas
	byKey.ActorKind = repository.ActorKindKey
	byEmbed := canvas
	byEmbed.ActorKind = repository.ActorKindEmbed
	byMember := canvas
	byMember.ActorKind = repository.ActorKindUser
	retried := byMember
	retried.RetryOf = "exec-original"
	chatItem := workflow.Item{JSON: map[string]any{"action": "sendMessage", "sessionId": "s-1", "chatInput": "hi"}}
	noSession := workflow.Item{JSON: map[string]any{"action": "sendMessage", "chatInput": "hi"}}

	subWorkflow := engine.SuspendInCalledWorkflowError("Child", "Respond to Chat").Error()
	onlyAChat := "only a chat can send"
	for _, c := range []struct {
		name    string
		run     engine.ExecutionContext
		trigger workflow.Item
		refused string
	}{
		{"a called sub-workflow", called, chatItem, subWorkflow},
		{"a workflow called from another's stack", nested, chatItem, subWorkflow},
		{"a manual run with no chat message", canvas, workflow.Item{JSON: map[string]any{}}, onlyAChat},
		{"a manual run an API key queued", byKey, chatItem, onlyAChat},
		{"a manual run an embed session for nobody in particular queued", byEmbed, chatItem, "names no actor"},
		{"a member's manual run with no chat session", byMember, noSession, onlyAChat},
		{"a retry of the editor chat's run", retried, chatItem, "a retried run cannot wait"},
	} {
		events := &chatEvents{}
		_, err := executor.Execute(context.Background(), ir, input, engine.Request{
			Trigger: chatTriggerAnsweringWith(webhook.ChatRespondNodes), Execution: c.run, Events: events.sink,
			Workflow: expression.WorkflowContext{ID: "wf-1", Name: "Child"}, Input: c.trigger,
		})
		var suspended *engine.SuspendError
		if errors.As(err, &suspended) {
			t.Errorf("%s: the run suspended, want the wait refused", c.name)
			continue
		}
		if err == nil || !strings.Contains(err.Error(), c.refused) {
			t.Errorf("%s: error = %v, want one saying %q", c.name, err, c.refused)
		}
		if len(events.events) != 0 {
			t.Errorf("%s: %d events published, want nothing said", c.name, len(events.events))
		}
	}
	stored, err := memory.Load(context.Background(), ai.SessionKey{TenantID: "tenant-a", WorkflowID: "wf-1", SessionID: "s-1"})
	if err != nil || len(stored) != 0 {
		t.Errorf("memory after the refusals = %#v, %v; want nothing stored", stored, err)
	}

	// Sending without waiting is not a wait, so the canvas can test it.
	send := respondToChatIR(t, map[string]any{"message": "Which size?"})
	events := &chatEvents{}
	if _, err := executor.Execute(context.Background(), send, workflow.NodeInput{"main": input["main"]}, engine.Request{
		Trigger: chatTriggerAnsweringWith(webhook.ChatRespondNodes), Execution: canvas, Events: events.sink,
	}); err != nil {
		t.Errorf("sending from the canvas: error = %v, want it sent", err)
	}
	if got := events.messages(t); len(got) != 1 || got[0].ChatMessage != "Which size?" {
		t.Errorf("sending from the canvas: messages = %#v, want the message", got)
	}
}

// The editor's test chat answers the wait itself: a manual run a signed-in
// member queued from the chat, with the message's session as its trigger
// item, suspends on the chat like the public chat's run.
func TestRespondToChatWaitsInTheEditorsChat(t *testing.T) {
	t.Parallel()

	executor := nodes.NewRespondToChatExecutor(nil, sqlGuard(), localPolicy())
	ir := respondToChatIR(t, map[string]any{"operation": "sendAndWait", "message": "Which size?"})
	item := workflow.Item{JSON: map[string]any{"action": "sendMessage", "sessionId": "s-1", "chatInput": "a shirt"}}
	// A signed-in member's run, one an embed session queued for a user its
	// host named, and the dashboard's on an install with sign-in off, which
	// carries no actor.
	for _, actor := range []string{repository.ActorKindUser, repository.ActorKindEmbed, ""} {
		run := respondToChatRun
		run.Mode = string(execution.TriggerManual)
		run.ActorKind = actor
		if actor == repository.ActorKindEmbed {
			run.ActorID = "auth0|ada"
		}
		_, err := executor.Execute(context.Background(), ir, workflow.NodeInput{"main": {item}}, engine.Request{
			Trigger: chatTriggerAnsweringWith(webhook.ChatRespondNodes), Execution: run, Events: (&chatEvents{}).sink, Input: item,
		})
		var suspended *engine.SuspendError
		if !errors.As(err, &suspended) {
			t.Fatalf("actor %q: Execute() error = %v, want the run suspended on the chat", actor, err)
		}
		if suspended.Mode != engine.WaitModeChat || suspended.ChatMessage != "Which size?" {
			t.Errorf("actor %q: suspended in mode %q with %q, want the chat wait with the question", actor, suspended.Mode, suspended.ChatMessage)
		}
	}
}

// With options.memoryConnection the message is added to the connected memory
// as the AI's turn, in the session the memory names, when it is sent and when
// it waits; offered but left unwired, nothing is stored and nothing fails.
func TestRespondToChatAddsItsMessageToMemory(t *testing.T) {
	t.Parallel()

	memory, err := ai.NewBufferMemory(ai.Retention{}, nil)
	if err != nil {
		t.Fatalf("NewBufferMemory() error = %v", err)
	}
	executor := nodes.NewRespondToChatExecutor(memory, sqlGuard(), localPolicy())
	request := engine.Request{Input: chatMessageInput, Trigger: chatTriggerAnsweringWith(webhook.ChatRespondNodes), Execution: respondToChatRun}
	main := []workflow.Item{{JSON: map[string]any{"sessionId": "s-1", "name": "Ada"}}}
	wired := workflow.NodeInput{"main": main, "memory": {{JSON: map[string]any{"$ai": simpleMemoryDescriptor("chat-1")}}}}
	session := ai.SessionKey{TenantID: "tenant-a", WorkflowID: "wf-1", SessionID: "chat-1"}

	if _, err := executor.Execute(context.Background(), respondToChatIR(t, map[string]any{
		"message": expr(`{{ "Hi " + $json.name }}`), "options": map[string]any{"memoryConnection": true},
	}), wired, request); err != nil {
		t.Fatalf("send: Execute() error = %v", err)
	}
	_, err = executor.Execute(context.Background(), respondToChatIR(t, map[string]any{
		"operation": "sendAndWait", "message": "Your email?", "options": map[string]any{"memoryConnection": true},
	}), wired, request)
	var suspended *engine.SuspendError
	if !errors.As(err, &suspended) {
		t.Fatalf("send and wait: Execute() error = %v, want the run suspended", err)
	}
	stored, err := memory.Load(context.Background(), session)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if len(stored) != 2 ||
		stored[0].Role != ai.RoleAssistant || stored[0].Content != "Hi Ada" ||
		stored[1].Role != ai.RoleAssistant || stored[1].Content != "Your email?" {
		t.Fatalf("stored = %#v, want the two messages as the AI's turns", stored)
	}

	// Off, or on with nothing wired: nothing more is stored.
	for name, c := range map[string]struct {
		parameters map[string]any
		input      workflow.NodeInput
	}{
		"off with a memory wired": {map[string]any{"message": "not remembered"}, wired},
		"on with nothing wired":   {map[string]any{"message": "not remembered", "options": map[string]any{"memoryConnection": true}}, workflow.NodeInput{"main": main}},
	} {
		if _, err := executor.Execute(context.Background(), respondToChatIR(t, c.parameters), c.input, request); err != nil {
			t.Errorf("%s: Execute() error = %v", name, err)
		}
	}
	if again, _ := memory.Load(context.Background(), session); len(again) != 2 {
		t.Errorf("stored after the runs that do not remember = %#v, want the same two messages", again)
	}

	// A server without Simple Memory conversations says so rather than
	// dropping the message.
	without := nodes.NewRespondToChatExecutor(nil, sqlGuard(), localPolicy())
	if _, err := without.Execute(context.Background(), respondToChatIR(t, map[string]any{
		"message": "hi", "options": map[string]any{"memoryConnection": true},
	}), wired, request); err == nil || !strings.Contains(err.Error(), "keeps no Simple Memory conversations") {
		t.Errorf("no memory store: error = %v, want the missing store named", err)
	}
}

// End to end through the runner: the Simple Memory keyed by the chat's
// session receives the message, and the node's trace row keeps it as its
// response, which is where the public chat reads it from.
func TestRespondToChatRememberedThroughTheRunner(t *testing.T) {
	t.Parallel()
	registry := aiRegistry(t)
	ir, err := workflow.Compile(respondToChatDocument(map[string]any{
		"message": "Thanks, we got it.", "options": map[string]any{"memoryConnection": true},
	}, true), registry)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	memory, err := ai.NewBufferMemory(ai.Retention{}, nil)
	if err != nil {
		t.Fatalf("NewBufferMemory() error = %v", err)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), nil, memory, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	message := map[string]any{"action": "sendMessage", "sessionId": "visitor-7", "chatInput": "here is my file"}
	result, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{
		Input: workflow.Item{JSON: message}, Trigger: chatTriggerAnsweringWith(webhook.ChatRespondNodes),
		Execution: respondToChatRun, TriggerNodeID: "chat",
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	stored, err := memory.Load(context.Background(), ai.SessionKey{TenantID: "tenant-a", WorkflowID: "wf-1", SessionID: "visitor-7"})
	if err != nil || len(stored) != 1 || stored[0].Role != ai.RoleAssistant || stored[0].Content != "Thanks, we got it." {
		t.Errorf("memory for the session = %#v, %v; want the message as the AI's turn", stored, err)
	}
	if got := result.Output["respond"]; len(got) != 1 || len(got[0]) != 1 || got[0][0].JSON["chatInput"] != "here is my file" {
		t.Errorf("output = %#v, want the chat message passed on", got)
	}
	var response json.RawMessage
	for _, run := range result.NodeRuns {
		if run.NodeID == "respond" {
			response = run.Response
		}
	}
	var detail webhook.ChatMessageDetail
	if err := json.Unmarshal(response, &detail); err != nil || detail.ChatMessage != "Thanks, we got it." {
		t.Errorf("trace response = %s (%v), want the message kept with the node's row", response, err)
	}
}

// Waiting is refused in a run no chat message of the session can reach: a
// retry of a chat run, and a run a session loaded by hand started. Nothing is
// said or stored, and sending without waiting still works there.
func TestRespondToChatWaitsOnlyInARunAChatMessageStarted(t *testing.T) {
	t.Parallel()
	memory, err := ai.NewBufferMemory(ai.Retention{}, nil)
	if err != nil {
		t.Fatalf("NewBufferMemory() error = %v", err)
	}
	executor := nodes.NewRespondToChatExecutor(memory, sqlGuard(), localPolicy())
	wait := respondToChatIR(t, map[string]any{
		"operation": "sendAndWait", "message": "Which size?", "options": map[string]any{"memoryConnection": true},
	})
	input := workflow.NodeInput{
		"main":   {{JSON: map[string]any{"sessionId": "s-1"}}},
		"memory": {{JSON: map[string]any{"$ai": simpleMemoryDescriptor("s-1")}}},
	}
	retried := respondToChatRun
	retried.RetryOf = "exec-original"
	loaded := workflow.Item{JSON: map[string]any{"action": "loadPreviousSession", "sessionId": "s-1"}}
	for _, c := range []struct {
		name    string
		run     engine.ExecutionContext
		input   workflow.Item
		refused string
	}{
		{"a retried chat run", retried, chatMessageInput, "retried run cannot wait"},
		{"a session loaded by hand", respondToChatRun, loaded, "started by a chat message"},
		{"a run with no trigger item", respondToChatRun, workflow.Item{}, "started by a chat message"},
	} {
		events := &chatEvents{}
		_, err := executor.Execute(context.Background(), wait, input, engine.Request{
			Input: c.input, Trigger: chatTriggerAnsweringWith(webhook.ChatRespondNodes), Execution: c.run, Events: events.sink,
		})
		var suspended *engine.SuspendError
		if errors.As(err, &suspended) {
			t.Errorf("%s: the run suspended, want the wait refused", c.name)
			continue
		}
		if err == nil || !strings.Contains(err.Error(), c.refused) {
			t.Errorf("%s: error = %v, want one saying %q", c.name, err, c.refused)
		}
		if len(events.events) != 0 {
			t.Errorf("%s: %d events published, want nothing said", c.name, len(events.events))
		}
		send := respondToChatIR(t, map[string]any{"message": "Hello"})
		if _, err := executor.Execute(context.Background(), send, workflow.NodeInput{"main": input["main"]}, engine.Request{
			Input: c.input, Trigger: chatTriggerAnsweringWith(webhook.ChatRespondNodes), Execution: c.run, Events: (&chatEvents{}).sink,
		}); err != nil {
			t.Errorf("%s: sending without waiting: error = %v", c.name, err)
		}
	}
	stored, err := memory.Load(context.Background(), ai.SessionKey{TenantID: "tenant-a", WorkflowID: "wf-1", SessionID: "s-1"})
	if err != nil || len(stored) != 0 {
		t.Errorf("memory after the refusals = %#v, %v; want nothing stored", stored, err)
	}
}

// After an AI Agent the node's item is the agent's answer, with no
// sessionId: a memory keyed from the input (the default) still stores the
// message in the chat's session, read from the run's trigger item, which is
// the conversation the agent remembered the visitor's message in.
func TestRespondToChatRemembersInTheChatSessionAfterAnAgent(t *testing.T) {
	t.Parallel()
	memory, err := ai.NewBufferMemory(ai.Retention{}, nil)
	if err != nil {
		t.Fatalf("NewBufferMemory() error = %v", err)
	}
	executor := nodes.NewRespondToChatExecutor(memory, sqlGuard(), localPolicy())
	fromInput := map[string]any{
		"kind": "memory", "nodeName": "Memory",
		"parameters": map[string]any{"sessionIdType": "fromInput", "sessionKey": expr("{{ $json.sessionId }}")},
	}
	trigger := workflow.Item{JSON: map[string]any{"action": "sendMessage", "sessionId": "visitor-9", "chatInput": "hi"}}
	request := engine.Request{Input: trigger, Trigger: chatTriggerAnsweringWith(webhook.ChatRespondNodes), Execution: respondToChatRun}
	agentAnswer := workflow.NodeInput{
		"main":   {{JSON: map[string]any{"output": "Hello! How can I help?"}}},
		"memory": {{JSON: map[string]any{"$ai": fromInput}}},
	}
	if _, err := executor.Execute(context.Background(), respondToChatIR(t, map[string]any{
		"message": expr("{{ $json.output }}"), "options": map[string]any{"memoryConnection": true},
	}), agentAnswer, request); err != nil {
		t.Fatalf("Execute() after an agent: error = %v, want the message stored in the chat's session", err)
	}
	// The agent's own memory key: the session from the input, scoped to the
	// memory node, as resolveSessionKey builds it for fromInput.
	session := ai.SessionKey{TenantID: "tenant-a", WorkflowID: "wf-1", SessionID: "visitor-9__Memory"}
	stored, err := memory.Load(context.Background(), session)
	if err != nil || len(stored) != 1 || stored[0].Content != "Hello! How can I help?" {
		t.Errorf("memory for the chat's session = %#v, %v; want the agent's answer as the AI's turn", stored, err)
	}

	// An item that carries its own sessionId keeps it.
	own := workflow.NodeInput{
		"main":   {{JSON: map[string]any{"sessionId": "other", "output": "x"}}},
		"memory": {{JSON: map[string]any{"$ai": fromInput}}},
	}
	if _, err := executor.Execute(context.Background(), respondToChatIR(t, map[string]any{
		"message": "kept apart", "options": map[string]any{"memoryConnection": true},
	}), own, request); err != nil {
		t.Fatalf("Execute() with the item's own session: error = %v", err)
	}
	if stored, _ := memory.Load(context.Background(), ai.SessionKey{TenantID: "tenant-a", WorkflowID: "wf-1", SessionID: "other__Memory"}); len(stored) != 1 {
		t.Errorf("memory for the item's own session = %#v, want the message there", stored)
	}
}

// waitingWithLimit is a node that waits, with n8n's wait limit.
func waitingWithLimit(values map[string]any) map[string]any {
	return map[string]any{
		"message": "Which size?", "operation": "sendAndWait",
		"options": map[string]any{"limitWaitTime": map[string]any{"values": values}},
	}
}

// The limit is the wait's deadline, counted from the run's clock and marked
// as one the run goes on at; a wait with none leaves the deadline to the
// engine, which fails the run at it.
func TestRespondToChatLimitsItsWait(t *testing.T) {
	t.Parallel()
	executor := flowExecutor(t, nodes.RespondToChatExecutorID)
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	item := workflow.Item{JSON: map[string]any{
		"minutes": 5.0, "asText": "90", "until": "2026-12-22T17:30:00+07:00",
		"limit": map[string]any{"values": map[string]any{"resumeAmount": 2.0, "resumeUnit": "days"}},
	}}
	for _, c := range []struct {
		name       string
		parameters map[string]any
		want       time.Time // zero for a wait with no limit of its own
		refused    string
	}{
		{name: "no limit", parameters: map[string]any{"message": "Which size?", "operation": "sendAndWait"}},
		{name: "a limit with no values", parameters: map[string]any{"message": "Which size?", "operation": "sendAndWait", "options": map[string]any{"limitWaitTime": map[string]any{}}}},
		{name: "n8n's defaults", parameters: waitingWithLimit(map[string]any{}), want: now.Add(time.Hour)},
		{name: "an interval", parameters: waitingWithLimit(map[string]any{"resumeAmount": 45.0, "resumeUnit": "minutes"}), want: now.Add(45 * time.Minute)},
		{name: "7 days", parameters: waitingWithLimit(map[string]any{"resumeAmount": 7.0, "resumeUnit": "days"}), want: now.Add(engine.MaxWaitTTL)},
		{name: "an amount from an expression", parameters: waitingWithLimit(map[string]any{"resumeAmount": expr("{{ $json.minutes }}"), "resumeUnit": "minutes"}), want: now.Add(5 * time.Minute)},
		{name: "an amount as text", parameters: waitingWithLimit(map[string]any{"resumeAmount": expr("{{ $json.asText }}"), "resumeUnit": "seconds"}), want: now.Add(90 * time.Second)},
		{name: "a date from an expression", parameters: waitingWithLimit(map[string]any{"limitType": "atSpecifiedTime", "maxDateAndTime": expr("{{ $json.until }}")}), want: now.Add(90 * time.Minute)},
		{name: "a date beside a leftover amount", parameters: waitingWithLimit(map[string]any{"limitType": "atSpecifiedTime", "resumeAmount": "", "maxDateAndTime": "2026-12-22T10:00:00Z"}), want: now.Add(time.Hour)},
		{name: "the whole limit from an expression", parameters: map[string]any{"message": "Which size?", "operation": "sendAndWait", "options": map[string]any{"limitWaitTime": expr("{{ $json.limit }}")}}, want: now.Add(48 * time.Hour)},

		{name: "a second past 7 days", parameters: waitingWithLimit(map[string]any{"resumeAmount": expr("{{ 7 * 24 * 3600 + 1 }}"), "resumeUnit": "seconds"}), refused: `node "Respond to Chat": a wait of 168h0m1s is longer than this server's limit of 168h0m0s`},
		{name: "a date already past", parameters: waitingWithLimit(map[string]any{"limitType": "atSpecifiedTime", "maxDateAndTime": "2026-12-22T09:00:00Z"}), refused: "the wait limit has already passed, so the question could never be answered"},
		{name: "an amount that is no number", parameters: waitingWithLimit(map[string]any{"resumeAmount": expr("{{ $json.missing }}s")}), refused: "is not a number"},
	} {
		_, err := executor.Execute(context.Background(), respondToChatIR(t, c.parameters), workflow.NodeInput{"main": {item}}, engine.Request{
			Input: chatMessageInput, Trigger: chatTriggerAnsweringWith(webhook.ChatRespondNodes), Execution: respondToChatRun,
			Now: func() time.Time { return now },
		})
		var suspended *engine.SuspendError
		if c.refused != "" {
			if errors.As(err, &suspended) || err == nil || !strings.Contains(err.Error(), c.refused) {
				t.Errorf("%s: error = %v, want one saying %q", c.name, err, c.refused)
			}
			continue
		}
		if !errors.As(err, &suspended) {
			t.Errorf("%s: error = %v, want the run suspended", c.name, err)
			continue
		}
		if suspended.Mode != engine.WaitModeChat {
			t.Errorf("%s: wait mode = %q, want the chat's: only its next message may answer", c.name, suspended.Mode)
		}
		if !suspended.ExpiresAt.Equal(c.want) || suspended.ContinueAtLimit == c.want.IsZero() {
			t.Errorf("%s: deadline = %v, goes on at it = %v; want %v", c.name, suspended.ExpiresAt, suspended.ContinueAtLimit, c.want)
		}
	}
}
