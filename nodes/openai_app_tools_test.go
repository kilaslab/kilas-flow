package nodes_test

// The OpenAI node's Message a Model step calls the tools wired to it, as n8n's
// OpenAI node does: a template that hangs a Wikipedia or Calculator tool off
// the node imports with the wire and runs the tool when the model asks for it.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func portNames(ports []workflow.Port) []string {
	names := make([]string, 0, len(ports))
	for _, port := range ports {
		names = append(names, port.Name+":"+string(port.Kind))
	}
	return names
}

func TestTheOpenAINodeHasAToolsPortOnlyWhenItMessagesAModel(t *testing.T) {
	t.Parallel()

	registry := aiRegistry(t)
	definition, found := registry.Get(nodes.OpenAIAppNodeType, workflow.V(1))
	if !found {
		t.Fatal("the OpenAI node is not registered")
	}
	if definition.PortsFor == nil {
		t.Fatal("the OpenAI node resolves no ports from its operation")
	}
	// An unconfigured node is a Message a Model step, so the catalogue offers
	// the port a template wires its tools to.
	if got := strings.Join(portNames(definition.Inputs), ","); got != "main:main,tools:ai_tool" {
		t.Fatalf("static inputs = %s, want the items and the tools port", got)
	}

	withTools := "main:main,tools:ai_tool"
	for _, test := range []struct {
		name       string
		parameters map[string]any
		want       string
	}{
		{"no parameters", nil, withTools},
		{"text with no operation", map[string]any{"resource": "text"}, withTools},
		{"text/message", map[string]any{"resource": "text", "operation": "message"}, withTools},
		{"message with the resource left unset", map[string]any{"operation": "message"}, withTools},
		{"image left to analyze", map[string]any{"resource": "image"}, "main:main"},
		{"image/analyze", map[string]any{"resource": "image", "operation": "analyze"}, "main:main"},
		{"image/generate", map[string]any{"resource": "image", "operation": "generate"}, "main:main"},
		{"audio/transcribe", map[string]any{"resource": "audio", "operation": "transcribe"}, "main:main"},
		{"audio/generate", map[string]any{"resource": "audio", "operation": "generate"}, "main:main"},
		{"text with a media operation", map[string]any{"resource": "text", "operation": "generate"}, "main:main"},
		// Decided at run time, so a wire drawn to the port is not refused for
		// a value nobody can read yet.
		{"resource in an expression", map[string]any{"resource": map[string]any{"mode": "expression", "value": "{{ $json.r }}"}}, withTools},
		{"operation in an expression", map[string]any{"resource": "image", "operation": map[string]any{"mode": "expression", "value": "{{ $json.o }}"}}, withTools},
	} {
		inputs, outputs := definition.PortsFor(test.parameters, workflow.V(1))
		if got := strings.Join(portNames(inputs), ","); got != test.want {
			t.Errorf("%s: inputs = %s, want %s", test.name, got, test.want)
		}
		if got := strings.Join(portNames(outputs), ","); got != "main:main" {
			t.Errorf("%s: outputs = %s, want one main output", test.name, got)
		}
	}

	gemini, _ := registry.Get(nodes.GoogleGeminiAppNodeType, workflow.V(1))
	if gemini.PortsFor != nil || strings.Join(portNames(gemini.Inputs), ",") != "main:main" {
		t.Errorf("Gemini inputs = %v, want the items alone: only the OpenAI node calls tools", portNames(gemini.Inputs))
	}
}

// toolLoopProvider answers each chat completion with the next scripted body
// and keeps every request it was sent.
type toolLoopProvider struct {
	mu      sync.Mutex
	bodies  []map[string]any
	answers []string
}

func (provider *toolLoopProvider) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	decoded := map[string]any{}
	_ = json.Unmarshal(body, &decoded)
	provider.mu.Lock()
	provider.bodies = append(provider.bodies, decoded)
	index := len(provider.bodies) - 1
	if index >= len(provider.answers) {
		index = len(provider.answers) - 1
	}
	answer := provider.answers[index]
	provider.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(answer))
}

func (provider *toolLoopProvider) requests() []map[string]any {
	provider.mu.Lock()
	defer provider.mu.Unlock()
	return append([]map[string]any(nil), provider.bodies...)
}

func calculatorCall(id, expression string) string {
	arguments, _ := json.Marshal(map[string]any{"expression": expression})
	quoted, _ := json.Marshal(string(arguments))
	return `{"choices":[{"message":{"role":"assistant","content":"","tool_calls":[{"id":"` + id +
		`","type":"function","function":{"name":"calculator","arguments":` + string(quoted) +
		`}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`
}

// openAIToolsDocument wires a manual trigger into an OpenAI Message a Model
// step with a Calculator tool on its tools port, the shape an imported
// template has.
func openAIToolsDocument(baseURL string, parameters map[string]any) workflow.Document {
	appParameters := map[string]any{
		"resource": "text", "operation": "message",
		"modelId": modelLocator("gpt-4o-mini"),
		"baseUrl": baseURL,
		"messages": map[string]any{"messageValues": []any{
			map[string]any{"role": "system", "content": "Use the calculator for arithmetic."},
			map[string]any{"role": "user", "content": map[string]any{"mode": "expression", "value": "{{ $json.question }}"}},
		}},
	}
	for key, value := range parameters {
		appParameters[key] = value
	}
	return workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            "wf_openai_tools", Name: "OpenAI with tools",
		Nodes: []workflow.Node{
			{ID: "trigger", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{
				ID: "openai", Name: "OpenAI", Type: nodes.OpenAIAppNodeType, TypeVersion: workflow.V(1),
				Parameters:  appParameters,
				Credentials: map[string]string{nodes.OpenAICredentialType: "cred-key"},
			},
			{
				ID: "calc", Name: "Sums", Type: nodes.CalculatorToolNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"toolName": "calculator", "toolDescription": "Evaluates arithmetic."},
			},
		},
		Connections: []workflow.Connection{
			{ID: "c-main", Kind: workflow.ConnectionMain, Source: workflow.Endpoint{NodeID: "trigger", Port: "main"}, Target: workflow.Endpoint{NodeID: "openai", Port: "main"}},
			{ID: "c-tool", Kind: workflow.ConnectionTool, Source: workflow.Endpoint{NodeID: "calc", Port: "tool"}, Target: workflow.Endpoint{NodeID: "openai", Port: "tools"}},
		},
		Settings: map[string]any{},
	}
}

// runOpenAIToolsDocument compiles and runs the document through the engine,
// with the executors the server registers, and returns the OpenAI node's run.
func runOpenAIToolsDocument(t *testing.T, document workflow.Document, baseURL string, events *[]ai.Event) (engine.NodeRun, error) {
	t.Helper()
	ir, err := workflow.Compile(document, aiRegistry(t))
	if err != nil {
		t.Fatalf("Compile() error = %v, want the tool wired to the OpenAI node accepted", err)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	result, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{
		Input:       workflow.Item{JSON: map[string]any{"question": "What is 6 * 7?"}},
		Credentials: openAICredentialWithURL(baseURL),
		Events: func(event engine.NodeEvent) {
			var decoded ai.Event
			if events != nil && event.NodeID == "openai" && json.Unmarshal(event.Detail, &decoded) == nil {
				*events = append(*events, decoded)
			}
		},
	})
	for _, run := range result.NodeRuns {
		if run.NodeID == "openai" {
			return run, err
		}
	}
	return engine.NodeRun{}, err
}

func toolTurns(t *testing.T, body map[string]any) []map[string]any {
	t.Helper()
	var turns []map[string]any
	for _, message := range promptContents(t, body) {
		if message["role"] == "tool" {
			turns = append(turns, message)
		}
	}
	return turns
}

func TestTheOpenAINodeRunsAConnectedToolAndAnswersWithItsResult(t *testing.T) {
	t.Parallel()

	provider := &toolLoopProvider{answers: []string{
		calculatorCall("call_1", "6 * 7"),
		`{"choices":[{"message":{"role":"assistant","content":"{\"answer\":42}"},"finish_reason":"stop"}],"usage":{"prompt_tokens":20,"completion_tokens":4,"total_tokens":24}}`,
	}}
	server := httptest.NewServer(http.HandlerFunc(provider.serve))
	defer server.Close()

	var events []ai.Event
	run, err := runOpenAIToolsDocument(t, openAIToolsDocument(server.URL, map[string]any{"jsonOutput": true}), server.URL, &events)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	requests := provider.requests()
	if len(requests) != 2 {
		t.Fatalf("model calls = %d, want the tool call and the answer", len(requests))
	}

	// The tool is offered to the model under its own name and schema, beside
	// the stored rows in their order.
	offered, _ := requests[0]["tools"].([]any)
	if len(offered) != 1 || !strings.Contains(mustJSON(t, offered[0]), `"name":"calculator"`) {
		t.Fatalf("tools offered = %s, want the calculator", mustJSON(t, requests[0]["tools"]))
	}
	first := promptContents(t, requests[0])
	if len(first) != 3 || first[0]["role"] != "system" || first[1]["role"] != "system" ||
		first[2]["role"] != "user" || first[2]["content"] != "What is 6 * 7?" {
		t.Fatalf("first conversation = %s, want the JSON ask, then the rows in order", mustJSON(t, first))
	}
	for index, body := range requests {
		if format, _ := body["response_format"].(map[string]any); format["type"] != "json_object" {
			t.Errorf("call %d response_format = %#v, want the JSON ask on every call of the loop", index+1, body["response_format"])
		}
	}

	// The calculator really ran: its result is what the model read next.
	turns := toolTurns(t, requests[1])
	if len(turns) != 1 || turns[0]["content"] != `{"result":42}` || turns[0]["tool_call_id"] != "call_1" {
		t.Fatalf("tool turns sent back = %s, want the calculator's 42 answering call_1", mustJSON(t, turns))
	}

	if len(run.Output) == 0 || len(run.Output[0]) != 1 {
		t.Fatalf("output = %#v, want one item", run.Output)
	}
	item := run.Output[0][0].JSON
	parsed, _ := item["output"].(map[string]any)
	if item["content"] != `{"answer":42}` || parsed["answer"] != float64(42) {
		t.Fatalf("item = %#v, want the final answer, parsed", item)
	}
	if item["toolCalls"] != float64(1) || item["iterations"] != float64(2) || item["finishReason"] != "stop" {
		t.Errorf("item = %#v, want one tool call over two model calls, ending on stop", item)
	}
	if usage, _ := item["usage"].(map[string]any); usage["totalTokens"] != float64(39) {
		t.Errorf("usage = %#v, want both calls counted", item["usage"])
	}
	if _, reached := item["maxToolsIterationsReached"]; reached {
		t.Errorf("item = %#v, want no bound reported on a run that answered", item)
	}

	// The tool call is in the node's own call log and on the feed, filed
	// under the node it came from.
	if !strings.Contains(string(run.AILog), `"calculator"`) || !strings.Contains(string(run.AILog), `"Sums"`) {
		t.Errorf("call log = %s, want the calculator call filed under Sums", run.AILog)
	}
	completed := false
	for _, event := range events {
		if event.Kind == ai.EventToolCompleted && event.Tool == "calculator" && strings.Contains(string(event.Detail), "42") {
			completed = true
		}
	}
	if !completed {
		t.Errorf("events = %#v, want the calculator's result published", events)
	}
}

func TestAFailingToolIsAnsweredToTheModelAndTheNodeStillAnswers(t *testing.T) {
	t.Parallel()

	provider := &toolLoopProvider{answers: []string{
		calculatorCall("call_1", "6 *"),
		`{"choices":[{"message":{"role":"assistant","content":"I could not compute it."},"finish_reason":"stop"}]}`,
	}}
	server := httptest.NewServer(http.HandlerFunc(provider.serve))
	defer server.Close()

	var events []ai.Event
	run, err := runOpenAIToolsDocument(t, openAIToolsDocument(server.URL, nil), server.URL, &events)
	if err != nil {
		t.Fatalf("Run() error = %v, want a tool failure answered to the model rather than failing the node", err)
	}
	requests := provider.requests()
	if len(requests) != 2 {
		t.Fatalf("model calls = %d, want the model told of the failure", len(requests))
	}
	turns := toolTurns(t, requests[1])
	if len(turns) != 1 || !strings.HasPrefix(turns[0]["content"].(string), "tool failed:") {
		t.Fatalf("tool turns = %s, want the failure as the tool's answer", mustJSON(t, turns))
	}
	if run.Output[0][0].JSON["content"] != "I could not compute it." {
		t.Errorf("item = %#v, want the model's answer after the failure", run.Output[0][0].JSON)
	}
	failed := false
	for _, event := range events {
		if event.Kind == ai.EventToolFailed && event.Tool == "calculator" {
			failed = true
		}
	}
	if !failed {
		t.Errorf("events = %#v, want the failure published", events)
	}
}

func TestTheToolLoopStopsAtMaxToolsIterationsWithTheLastAnswer(t *testing.T) {
	t.Parallel()

	// A model that never stops asking.
	provider := &toolLoopProvider{answers: []string{calculatorCall("call_n", "1 + 1")}}
	server := httptest.NewServer(http.HandlerFunc(provider.serve))
	defer server.Close()

	run, err := runOpenAIToolsDocument(t, openAIToolsDocument(server.URL, map[string]any{
		"options": map[string]any{"maxToolsIterations": float64(3)},
	}), server.URL, nil)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	requests := provider.requests()
	// n8n's count: three model calls, so two rounds of tools; the third
	// call's tool request is not run, since no call is left to read it.
	if len(requests) != 3 {
		t.Fatalf("model calls = %d, want 3", len(requests))
	}
	if turns := toolTurns(t, requests[2]); len(turns) != 2 {
		t.Fatalf("tool turns before the last call = %d, want 2", len(turns))
	}
	item := run.Output[0][0].JSON
	if item["maxToolsIterationsReached"] != true || item["toolCalls"] != float64(2) || item["iterations"] != float64(3) {
		t.Fatalf("item = %#v, want the bound reported after two tool calls and three model calls", item)
	}
	if item["content"] != "" || item["finishReason"] != "tool_calls" {
		t.Errorf("item = %#v, want the last call's own answer, as n8n returns it", item)
	}
}

func TestTheOpenAINodeWithoutToolsSendsNoToolsAndAddsNoLoopFields(t *testing.T) {
	t.Parallel()

	provider := &toolLoopProvider{answers: []string{
		`{"choices":[{"message":{"role":"assistant","content":"42"},"finish_reason":"stop"}]}`,
	}}
	server := httptest.NewServer(http.HandlerFunc(provider.serve))
	defer server.Close()

	document := openAIToolsDocument(server.URL, nil)
	document.Nodes = document.Nodes[:2]
	document.Connections = document.Connections[:1]
	run, err := runOpenAIToolsDocument(t, document, server.URL, nil)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	requests := provider.requests()
	if len(requests) != 1 {
		t.Fatalf("model calls = %d, want one completion", len(requests))
	}
	if _, sent := requests[0]["tools"]; sent {
		t.Errorf("body = %s, want no tools offered when none is connected", mustJSON(t, requests[0]))
	}
	item := run.Output[0][0].JSON
	for _, key := range []string{"toolCalls", "iterations", "maxToolsIterationsReached"} {
		if _, present := item[key]; present {
			t.Errorf("item = %#v, want no %s on a step without tools", item, key)
		}
	}
}

func TestToolsConnectedToAMediaOperationAreRefused(t *testing.T) {
	t.Parallel()

	// Only an operation held in an expression can reach the executor with
	// tools on another operation: a literal one compiles with no tools port.
	_, err := runAppNode(t, nodes.OpenAIAppNodeType, nodes.OpenAICredentialType, map[string]any{
		"resource":  map[string]any{"mode": "expression", "value": "{{ 'image' }}"},
		"operation": "generate",
		"modelId":   modelLocator("gpt-image-1"),
		"text":      "a cat",
	}, workflow.NodeInput{
		"main": {{JSON: map[string]any{}}},
		"tools": {{JSON: map[string]any{"$ai": map[string]any{
			"kind": "calculator", "name": "calculator", "description": "Evaluates arithmetic.", "nodeName": "Sums",
		}}}},
	}, engine.Request{Credentials: openAICredentialWithURL("http://127.0.0.1:1")})
	if err == nil || !strings.Contains(err.Error(), "does not call tools") {
		t.Fatalf("Execute() error = %v, want the wiring named", err)
	}
}

func TestALiteralMediaOperationCannotBeWiredToATool(t *testing.T) {
	t.Parallel()

	document := openAIToolsDocument("http://127.0.0.1:1", map[string]any{
		"resource": "image", "operation": "generate", "text": "a cat",
	})
	if _, err := workflow.Compile(document, aiRegistry(t)); err == nil {
		t.Fatal("Compile() accepted a tool wired to image/generate, which has no tools port")
	}
}

func TestTheSecondModelCallReadsTheToolCallThenItsAnswer(t *testing.T) {
	t.Parallel()

	provider := &toolLoopProvider{answers: []string{
		calculatorCall("call_1", "6 * 7"),
		`{"choices":[{"message":{"role":"assistant","content":"42"},"finish_reason":"stop"}]}`,
	}}
	server := httptest.NewServer(http.HandlerFunc(provider.serve))
	defer server.Close()

	if _, err := runOpenAIToolsDocument(t, openAIToolsDocument(server.URL, nil), server.URL, nil); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	requests := provider.requests()
	if len(requests) != 2 {
		t.Fatalf("model calls = %d, want two", len(requests))
	}
	// OpenAI refuses a tool turn that does not answer the assistant turn
	// right before it, so the order is the contract: the rows, then the
	// model's own tool call, then the tool's answer to that call.
	second := promptContents(t, requests[1])
	toolAt := -1
	for index, message := range second {
		if message["role"] == "tool" {
			toolAt = index
			break
		}
	}
	if toolAt < 1 || toolAt != len(second)-1 {
		t.Fatalf("second conversation = %s, want one tool turn, last", mustJSON(t, second))
	}
	assistant := second[toolAt-1]
	calls, _ := assistant["tool_calls"].([]any)
	if assistant["role"] != "assistant" || len(calls) != 1 {
		t.Fatalf("turn before the tool = %s, want the assistant's tool call", mustJSON(t, assistant))
	}
	call, _ := calls[0].(map[string]any)
	function, _ := call["function"].(map[string]any)
	if call["id"] != "call_1" || call["type"] != "function" || function["name"] != "calculator" {
		t.Errorf("assistant tool call = %s, want call_1 asking the calculator", mustJSON(t, call))
	}
	if second[toolAt]["tool_call_id"] != "call_1" {
		t.Errorf("tool turn = %s, want it to answer call_1", mustJSON(t, second[toolAt]))
	}
	if second[toolAt-2]["role"] != "user" || second[toolAt-2]["content"] != "What is 6 * 7?" {
		t.Errorf("second conversation = %s, want the stored rows ahead of the tool call", mustJSON(t, second))
	}
}

func TestTwoToolsUnderOneNameOnTheOpenAINodeAreRefused(t *testing.T) {
	t.Parallel()

	// In a document the compiler refuses the pair, as it does on the agent.
	document := openAIToolsDocument("http://127.0.0.1:1", nil)
	document.Nodes = append(document.Nodes, workflow.Node{
		ID: "calc2", Name: "More Sums", Type: nodes.CalculatorToolNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"toolName": "calculator", "toolDescription": "Evaluates arithmetic too."},
	})
	document.Connections = append(document.Connections, workflow.Connection{
		ID: "c-tool2", Kind: workflow.ConnectionTool,
		Source: workflow.Endpoint{NodeID: "calc2", Port: "tool"}, Target: workflow.Endpoint{NodeID: "openai", Port: "tools"},
	})
	if _, err := workflow.Compile(document, aiRegistry(t)); err == nil || !strings.Contains(err.Error(), `tool name "calculator" is used by both`) {
		t.Fatalf("Compile() error = %v, want the two calculators refused by name", err)
	}

	// And the executor refuses them itself, before any model call, for a
	// graph that reaches it some other way.
	provider := &toolLoopProvider{answers: []string{
		`{"choices":[{"message":{"role":"assistant","content":"42"},"finish_reason":"stop"}]}`,
	}}
	server := httptest.NewServer(http.HandlerFunc(provider.serve))
	defer server.Close()
	calculator := func(nodeName string) workflow.Item {
		return workflow.Item{JSON: map[string]any{"$ai": map[string]any{
			"kind": "calculator", "name": "calculator", "description": "Evaluates arithmetic.", "nodeName": nodeName,
		}}}
	}
	_, err := runAppNode(t, nodes.OpenAIAppNodeType, nodes.OpenAICredentialType, map[string]any{
		"resource": "text", "operation": "message",
		"modelId": modelLocator("gpt-4o-mini"), "baseUrl": server.URL,
		"messages": map[string]any{"messageValues": []any{map[string]any{"role": "user", "content": "What is 6 * 7?"}}},
	}, workflow.NodeInput{
		"main":  {{JSON: map[string]any{}}},
		"tools": {calculator("Sums"), calculator("More Sums")},
	}, engine.Request{Credentials: openAICredentialWithURL(server.URL)})
	if err == nil || !strings.Contains(err.Error(), `tool name "calculator" is used by both node "Sums" and node "More Sums"`) {
		t.Fatalf("Execute() error = %v, want the two calculators refused by name", err)
	}
	if calls := len(provider.requests()); calls != 0 {
		t.Errorf("model calls = %d, want none before the tools are refused", calls)
	}
}

func TestAnOperationInAnExpressionThatMessagesAModelRunsTheTools(t *testing.T) {
	t.Parallel()

	provider := &toolLoopProvider{answers: []string{
		calculatorCall("call_1", "6 * 7"),
		`{"choices":[{"message":{"role":"assistant","content":"42"},"finish_reason":"stop"}]}`,
	}}
	server := httptest.NewServer(http.HandlerFunc(provider.serve))
	defer server.Close()

	// The ports come from the operation as written, so one held in an
	// expression keeps the tools port; the executor reads what it resolved
	// to and, on text/message, runs the tools as a literal one would.
	output, err := runAppNode(t, nodes.OpenAIAppNodeType, nodes.OpenAICredentialType, map[string]any{
		"resource":  map[string]any{"mode": "expression", "value": "{{ 'text' }}"},
		"operation": map[string]any{"mode": "expression", "value": "{{ 'message' }}"},
		"modelId":   modelLocator("gpt-4o-mini"),
		"baseUrl":   server.URL,
		"messages": map[string]any{"messageValues": []any{
			map[string]any{"role": "user", "content": "What is 6 * 7?"},
		}},
	}, workflow.NodeInput{
		"main": {{JSON: map[string]any{}}},
		"tools": {{JSON: map[string]any{"$ai": map[string]any{
			"kind": "calculator", "name": "calculator", "description": "Evaluates arithmetic.", "nodeName": "Sums",
		}}}},
	}, engine.Request{Credentials: openAICredentialWithURL(server.URL)})
	if err != nil {
		t.Fatalf("Execute() error = %v, want an operation that resolves to text/message to run its tools", err)
	}
	requests := provider.requests()
	if len(requests) != 2 {
		t.Fatalf("model calls = %d, want the tool call and the answer", len(requests))
	}
	if offered, _ := requests[0]["tools"].([]any); len(offered) != 1 {
		t.Fatalf("tools offered = %s, want the calculator", mustJSON(t, requests[0]["tools"]))
	}
	if turns := toolTurns(t, requests[1]); len(turns) != 1 || turns[0]["content"] != `{"result":42}` {
		t.Fatalf("tool turns = %s, want the calculator's 42", mustJSON(t, turns))
	}
	if item := output[0][0].JSON; item["content"] != "42" || item["toolCalls"] != float64(1) {
		t.Errorf("item = %#v, want the answer after one tool call", item)
	}
}
