package nodes_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// stubWorkflows stands in for the runtime's sub-workflow invoker.
type stubWorkflows struct {
	mu    sync.Mutex
	calls []engine.WorkflowCall
	items []workflow.Item
	err   error
}

func (stub *stubWorkflows) InvokeWorkflow(_ context.Context, _ engine.ExecutionContext, call engine.WorkflowCall) (engine.WorkflowCallResult, error) {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	stub.calls = append(stub.calls, call)
	if stub.err != nil {
		return engine.WorkflowCallResult{}, stub.err
	}
	return engine.WorkflowCallResult{ExecutionID: "exec-child", Items: stub.items}, nil
}

// scriptProvider serves one chat-completion body per model turn.
func scriptProvider(t *testing.T, bodies []string) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	turn := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if turn >= len(bodies) {
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"out of script"},"finish_reason":"stop"}]}`))
			return
		}
		_, _ = w.Write([]byte(bodies[turn]))
		turn++
	}))
	t.Cleanup(server.Close)
	return server
}

func assistantToolCalls(calls ...string) string {
	var rendered []string
	for index, call := range calls {
		rendered = append(rendered, fmt.Sprintf(`{"id":"c%d","type":"function","function":%s}`, index+1, call))
	}
	return `{"choices":[{"message":{"role":"assistant","tool_calls":[` + strings.Join(rendered, ",") + `]},"finish_reason":"tool_calls"}],"usage":{"total_tokens":10}}`
}

func assistantAnswer(content string) string {
	encoded, _ := json.Marshal(content)
	return `{"choices":[{"message":{"role":"assistant","content":` + string(encoded) + `},"finish_reason":"stop"}],"usage":{"total_tokens":5}}`
}

func agentIR(t *testing.T, parameters map[string]any) workflow.IRNode {
	t.Helper()
	definition, _ := aiRegistry(t).Lookup(nodes.AgentNodeType, workflow.V(1))
	return workflow.IRNode{
		ID: "agent", Name: "AI Agent", Type: nodes.AgentNodeType, TypeVersion: workflow.V(1),
		Parameters: parameters, Definition: definition,
	}
}

func modelItem(providerURL string) workflow.Item {
	return workflow.Item{JSON: map[string]any{"$ai": map[string]any{
		"kind": "model", "model": "gpt-test", "baseUrl": providerURL, "credentialId": "cred-key",
	}}}
}

func toolItem(descriptor map[string]any) workflow.Item {
	return workflow.Item{JSON: map[string]any{"$ai": descriptor}}
}

func agentCredentials() *stubCredentials {
	return &stubCredentials{credential: engine.Credential{
		ID: "cred-key", Name: "Provider", Type: "httpBearerAuth",
		Fields: map[string]string{"token": "sk-live-secret"},
	}}
}

func agentExecution() engine.ExecutionContext {
	return engine.ExecutionContext{ID: "exec-1", TenantID: "tenant-1", WorkflowID: "wf_agent"}
}

func TestAgentRunsHTTPWorkflowAndCalculatorToolsInOneRun(t *testing.T) {
	t.Parallel()

	var toolPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		toolPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"rate":0.9}`))
	}))
	defer upstream.Close()

	workflows := &stubWorkflows{items: []workflow.Item{{JSON: map[string]any{"total": 3}}}}
	provider := scriptProvider(t, []string{
		assistantToolCalls(
			`{"name":"calc","arguments":"{\"expression\":\"7 * 6\"}"}`,
			`{"name":"get_rate","arguments":"{\"input\":{}}"}`,
			`{"name":"rates_tool","arguments":"{\"input\":{\"currency\":\"CHF\"}}"}`,
		),
		assistantAnswer("42 at 0.9 totals 3"),
	})

	var published []engine.NodeEvent
	executor := nodes.NewAgentExecutor(ai.NewLoopRuntime(), localPolicy(), nil)
	output, err := executor.Execute(context.Background(), agentIR(t, map[string]any{"prompt": "Do it all."}), workflow.NodeInput{
		"main":  {{JSON: map[string]any{}}},
		"model": {modelItem(provider.URL)},
		"tools": {
			toolItem(map[string]any{
				"kind": "calculator", "name": "calc", "description": "Arithmetic.", "nodeName": "Calc",
				"parameters": map[string]any{"expression": ""},
			}),
			toolItem(map[string]any{
				"kind": "tool", "name": "get_rate", "description": "Rate.", "nodeName": "Rate",
				"parameters":  map[string]any{"method": "GET", "url": upstream.URL + "/rate/CHF"},
				"credentials": map[string]any{},
			}),
			toolItem(map[string]any{
				"kind": "workflow", "name": "rates_tool", "description": "Totals.", "nodeName": "Rates",
				"workflowId": "wf_rates", "parameters": map[string]any{},
			}),
		},
	}, engine.Request{
		Credentials: agentCredentials(), Workflows: workflows,
		Execution: agentExecution(),
		Events:    func(event engine.NodeEvent) { published = append(published, event) },
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(output[0]) != 1 || output[0][0].JSON["output"] != "42 at 0.9 totals 3" {
		t.Fatalf("agent output = %#v, want the final answer", output[0])
	}
	if output[0][0].JSON["toolCalls"] != float64(3) {
		t.Errorf("toolCalls = %#v, want 3", output[0][0].JSON["toolCalls"])
	}
	if toolPath != "/rate/CHF" {
		t.Errorf("HTTP tool called %q, want /rate/CHF", toolPath)
	}
	if len(workflows.calls) != 1 || workflows.calls[0].WorkflowID != "wf_rates" {
		t.Fatalf("sub-workflow calls = %#v, want one call to wf_rates", workflows.calls)
	}
	if workflows.calls[0].Items[0].JSON["currency"] != "CHF" {
		t.Errorf("sub-workflow input = %#v, want the model's argument", workflows.calls[0].Items[0].JSON)
	}
	completed := 0
	for _, event := range published {
		if event.Name == string(ai.EventToolCompleted) {
			completed++
		}
	}
	if completed != 3 {
		t.Errorf("tool completions = %d, want 3", completed)
	}
}

func TestAgentRunsOneToolCallPerItem(t *testing.T) {
	t.Parallel()

	provider := scriptProvider(t, []string{
		assistantToolCalls(`{"name":"calc","arguments":"{\"expression\":\"2 + 3\"}"}`),
		assistantAnswer("five"),
		assistantToolCalls(`{"name":"calc","arguments":"{\"expression\":\"4 * 5\"}"}`),
		assistantAnswer("twenty"),
	})

	executor := nodes.NewAgentExecutor(ai.NewLoopRuntime(), localPolicy(), nil)
	ir := agentIR(t, map[string]any{"prompt": "Add."})
	input := func() workflow.NodeInput {
		return workflow.NodeInput{
			"main":  {{JSON: map[string]any{}}},
			"model": {modelItem(provider.URL)},
			"tools": {toolItem(map[string]any{
				"kind": "calculator", "name": "calc", "description": "Arithmetic.", "nodeName": "Calc",
				"parameters": map[string]any{"expression": ""},
			})},
		}
	}
	request := func() engine.Request {
		return engine.Request{
			Credentials: agentCredentials(), Execution: agentExecution(),
			Events: func(event engine.NodeEvent) {},
		}
	}
	first, err := executor.Execute(context.Background(), ir, workflow.NodeInput{
		"main":  {{JSON: map[string]any{"n": 1}}, {JSON: map[string]any{"n": 2}}},
		"model": input()["model"], "tools": input()["tools"],
	}, request())
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(first[0]) != 2 {
		t.Fatalf("outputs = %d items, want one per incoming item", len(first[0]))
	}
	if first[0][0].JSON["output"] != "five" || first[0][1].JSON["output"] != "twenty" {
		t.Errorf("outputs = %#v, want per-item answers", first[0])
	}
}

func TestWorkflowToolSurfacesTheEnginesRecursionRefusal(t *testing.T) {
	t.Parallel()

	workflows := &stubWorkflows{err: fmt.Errorf("sub-workflow call would repeat workflow %q: wf_child → wf_child", "wf_child")}
	provider := scriptProvider(t, []string{
		assistantToolCalls(`{"name":"child","arguments":"{}"}`),
		assistantAnswer("giving up"),
	})

	var published []engine.NodeEvent
	executor := nodes.NewAgentExecutor(ai.NewLoopRuntime(), localPolicy(), nil)
	_, err := executor.Execute(context.Background(), agentIR(t, map[string]any{"prompt": "Recurse."}), workflow.NodeInput{
		"main":  {{JSON: map[string]any{}}},
		"model": {modelItem(provider.URL)},
		"tools": {toolItem(map[string]any{
			"kind": "workflow", "name": "child", "description": "Child.", "nodeName": "Child",
			"workflowId": "wf_child", "parameters": map[string]any{},
		})},
	}, engine.Request{
		Credentials: agentCredentials(), Workflows: workflows, Execution: agentExecution(),
		Events: func(event engine.NodeEvent) { published = append(published, event) },
	})
	if err != nil {
		t.Fatalf("Execute() error = %v, want the agent to recover after the refused call", err)
	}
	named := false
	for _, event := range published {
		if event.Name == string(ai.EventToolFailed) && strings.Contains(string(event.Detail), "repeat workflow") {
			named = true
		}
	}
	if !named {
		t.Errorf("no tool failure named the cycle; events = %v", published)
	}
}

// describingWorkflows is a sub-workflow invoker that can also read the
// trigger each target starts from, the way the runtime's own can.
type describingWorkflows struct {
	stubWorkflows
	triggers map[string]workflow.Node
}

func (stub *describingWorkflows) SubworkflowTrigger(_ context.Context, _ engine.ExecutionContext, workflowID string) (workflow.Node, bool, error) {
	trigger, ok := stub.triggers[workflowID]
	if !ok {
		return workflow.Node{}, false, fmt.Errorf("%w: active workflow", repository.ErrNotFound)
	}
	return trigger, true, nil
}

// schemaRecordingProvider serves one chat-completion body per model turn and
// keeps the tool schemas the first turn offered, by tool name.
func schemaRecordingProvider(t *testing.T, bodies []string) (*httptest.Server, func() map[string]map[string]any) {
	t.Helper()
	var mu sync.Mutex
	turn := 0
	offered := map[string]map[string]any{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var request struct {
			Tools []struct {
				Function struct {
					Name       string         `json:"name"`
					Parameters map[string]any `json:"parameters"`
				} `json:"function"`
			} `json:"tools"`
		}
		_ = json.NewDecoder(r.Body).Decode(&request)
		if turn == 0 {
			for _, tool := range request.Tools {
				offered[tool.Function.Name] = tool.Function.Parameters
			}
		}
		w.Header().Set("Content-Type", "application/json")
		if turn >= len(bodies) {
			_, _ = w.Write([]byte(assistantAnswer("out of script")))
			return
		}
		_, _ = w.Write([]byte(bodies[turn]))
		turn++
	}))
	t.Cleanup(server.Close)
	return server, func() map[string]map[string]any {
		mu.Lock()
		defer mu.Unlock()
		return offered
	}
}

// TestWorkflowToolOffersTheSubworkflowsDeclaredInputs covers a Workflow Tool
// whose target declares the fields it expects. Offered a bare {input: object},
// a model guesses the names — {"input":{"temperature":37}} — and the
// sub-workflow computes NaN from the tempC nobody sent. The declared fields are
// offered by name and type instead, less the ones the author fixed in Workflow
// inputs, and a target that declares nothing keeps the open input object.
func TestWorkflowToolOffersTheSubworkflowsDeclaredInputs(t *testing.T) {
	t.Parallel()

	workflows := &describingWorkflows{
		stubWorkflows: stubWorkflows{items: []workflow.Item{{JSON: map[string]any{"fahrenheit": 98.6}}}},
		triggers: map[string]workflow.Node{
			"wf_celsius": {ID: "start", Type: nodes.ExecuteWorkflowTriggerType, Parameters: map[string]any{
				"inputSource": "fields",
				"workflowInputs": map[string]any{"values": []any{
					map[string]any{"name": "tempC", "type": "number"},
					map[string]any{"name": "roundTo", "type": "number"},
					map[string]any{"name": "unit", "type": "string"},
				}},
			}},
			"wf_open": {ID: "start", Type: nodes.ExecuteWorkflowTriggerType, Parameters: map[string]any{"inputSource": "passthrough"}},
		},
	}
	// The first two calls break the declared inputs: a text for a number, and
	// a required input left out. Each goes back to the model as the tool's
	// failure, so it can correct itself, and never reaches the sub-workflow.
	provider, offered := schemaRecordingProvider(t, []string{
		assistantToolCalls(`{"name":"celsius_to_fahrenheit","arguments":"{\"tempC\":\"tiga\",\"roundTo\":1}"}`),
		assistantToolCalls(`{"name":"celsius_to_fahrenheit","arguments":"{\"tempC\":37}"}`),
		assistantToolCalls(`{"name":"celsius_to_fahrenheit","arguments":"{\"tempC\":37,\"roundTo\":1}"}`),
		assistantAnswer("98.6F"),
	})
	var mu sync.Mutex
	var toolErrors []string

	executor := nodes.NewAgentExecutor(ai.NewLoopRuntime(), localPolicy(), nil)
	output, err := executor.Execute(context.Background(), agentIR(t, map[string]any{"prompt": "Convert 37C."}), workflow.NodeInput{
		"main":  {{JSON: map[string]any{}}},
		"model": {modelItem(provider.URL)},
		"tools": {
			toolItem(map[string]any{
				"kind": "workflow", "name": "celsius_to_fahrenheit", "description": "Converts.", "nodeName": "Convert",
				"workflowId": "wf_celsius",
				"parameters": map[string]any{"workflowId": "wf_celsius", "workflowInputs": map[string]any{"unit": "F"}},
			}),
			toolItem(map[string]any{
				"kind": "workflow", "name": "open_tool", "description": "Anything.", "nodeName": "Open",
				"workflowId": "wf_open", "parameters": map[string]any{"workflowId": "wf_open"},
			}),
		},
	}, engine.Request{
		Credentials: agentCredentials(), Workflows: workflows, Execution: agentExecution(),
		Events: func(event engine.NodeEvent) {
			if event.Name != string(ai.EventToolFailed) {
				return
			}
			encoded, _ := json.Marshal(event.Detail)
			mu.Lock()
			toolErrors = append(toolErrors, string(encoded))
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if output[0][0].JSON["output"] != "98.6F" {
		t.Fatalf("agent output = %#v, want the final answer", output[0])
	}
	if len(toolErrors) != 2 || !strings.Contains(toolErrors[0], `tempC`) || !strings.Contains(toolErrors[0], "must be a number") ||
		!strings.Contains(toolErrors[1], `roundTo`) || !strings.Contains(toolErrors[1], "required") {
		t.Fatalf("tool failures = %q, want the text for a number and the missing input refused by name", toolErrors)
	}

	schema := offered()["celsius_to_fahrenheit"]
	properties, _ := schema["properties"].(map[string]any)
	for _, name := range []string{"tempC", "roundTo"} {
		property, _ := properties[name].(map[string]any)
		if property["type"] != "number" {
			t.Errorf("tool schema %q = %#v, want a number property", name, properties[name])
		}
	}
	if _, offeredFixed := properties["unit"]; offeredFixed {
		t.Errorf("tool schema = %#v, want unit left out: the author fixed it", schema)
	}
	if _, generic := properties["input"]; generic {
		t.Errorf("tool schema = %#v, want the declared inputs instead of an open input object", schema)
	}
	required, _ := schema["required"].([]any)
	if fmt.Sprint(required) != "[tempC roundTo]" {
		t.Errorf("required = %v, want the declared inputs the model defines, in declared order", required)
	}

	open, _ := offered()["open_tool"]["properties"].(map[string]any)
	if _, generic := open["input"]; !generic {
		t.Errorf("open tool schema = %#v, want the input object a passthrough target takes", offered()["open_tool"])
	}

	if len(workflows.calls) != 1 {
		t.Fatalf("sub-workflow calls = %#v, want one", workflows.calls)
	}
	sent := workflows.calls[0].Items[0].JSON
	if sent["tempC"] != float64(37) || sent["roundTo"] != float64(1) || sent["unit"] != "F" {
		t.Errorf("sub-workflow input = %#v, want the model's typed inputs and the fixed unit", sent)
	}
}

// TestWorkflowToolWordsAFailedCallByItsCause covers the text a model reads
// when a sub-workflow call fails. A target that ran and failed hands back the
// child's own error, so the model can correct its arguments and try again;
// telling it the tool is unavailable made it give up on a call it could have
// fixed. Only a target the lookup could not find keeps that wording.
func TestWorkflowToolWordsAFailedCallByItsCause(t *testing.T) {
	t.Parallel()

	failure := func(t *testing.T, cause error) string {
		t.Helper()
		provider := scriptProvider(t, []string{
			assistantToolCalls(`{"name":"child","arguments":"{\"input\":{\"temperature\":37}}"}`),
			assistantAnswer("done"),
		})
		var detail string
		executor := nodes.NewAgentExecutor(ai.NewLoopRuntime(), localPolicy(), nil)
		_, err := executor.Execute(context.Background(), agentIR(t, map[string]any{"prompt": "Convert."}), workflow.NodeInput{
			"main":  {{JSON: map[string]any{}}},
			"model": {modelItem(provider.URL)},
			"tools": {toolItem(map[string]any{
				"kind": "workflow", "name": "child", "description": "Child.", "nodeName": "Child",
				"workflowId": "wf_child", "parameters": map[string]any{},
			})},
		}, engine.Request{
			Credentials: agentCredentials(), Workflows: &stubWorkflows{err: cause}, Execution: agentExecution(),
			Events: func(event engine.NodeEvent) {
				if event.Name == string(ai.EventToolFailed) {
					detail = string(event.Detail)
				}
			},
		})
		if err != nil {
			t.Fatalf("Execute() error = %v, want the agent to carry on after the failed call", err)
		}
		return detail
	}

	ran := failure(t, &engine.SubworkflowError{
		WorkflowID: "wf_child",
		Err:        fmt.Errorf(`execute node "set": node "Compute": the JSON body is not a valid object`),
	})
	if !strings.Contains(ran, `the sub-workflow \"wf_child\" failed: execute node \"set\": node \"Compute\": the JSON body is not a valid object`) {
		t.Errorf("a failed run = %s, want the sub-workflow's own error", ran)
	}
	if strings.Contains(ran, "not active") || strings.Contains(ran, "unavailable") {
		t.Errorf("a failed run = %s, want no claim that the tool is unavailable", ran)
	}

	missing := failure(t, fmt.Errorf("%w: active workflow", repository.ErrNotFound))
	if !strings.Contains(missing, "not active") {
		t.Errorf("a target the lookup could not find = %s, want it named not active", missing)
	}
}

func TestHTTPToolDerivesSchemaFromFromAIAndSubstitutes(t *testing.T) {
	t.Parallel()

	var toolPath string
	var sawSchema map[string]any
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		toolPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tempC":19}`))
	}))
	defer upstream.Close()

	var mu sync.Mutex
	turn := 0
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var request struct {
			Tools []struct {
				Function struct {
					Name       string         `json:"name"`
					Parameters map[string]any `json:"parameters"`
				} `json:"function"`
			} `json:"tools"`
		}
		_ = json.NewDecoder(r.Body).Decode(&request)
		if len(request.Tools) == 1 {
			sawSchema = request.Tools[0].Function.Parameters
		}
		w.Header().Set("Content-Type", "application/json")
		turn++
		if turn == 1 {
			_, _ = w.Write([]byte(assistantToolCalls(`{"name":"get_weather","arguments":"{\"city\":\"Utrecht\"}"}`)))
			return
		}
		_, _ = w.Write([]byte(assistantAnswer("19C")))
	}))
	defer provider.Close()

	executor := nodes.NewAgentExecutor(ai.NewLoopRuntime(), localPolicy(), nil)
	output, err := executor.Execute(context.Background(), agentIR(t, map[string]any{"prompt": "Weather?"}), workflow.NodeInput{
		"main":  {{JSON: map[string]any{}}},
		"model": {modelItem(provider.URL)},
		"tools": {toolItem(map[string]any{
			"kind": "tool", "name": "get_weather", "description": "Weather by city.", "nodeName": "Weather",
			"parameters": map[string]any{
				"method": "GET",
				"url":    map[string]any{"mode": "expression", "value": upstream.URL + "/weather/{{ $fromAI('city', 'the city to look up') }}"},
			},
			"credentials": map[string]any{},
		})},
	}, engine.Request{
		Credentials: agentCredentials(), Execution: agentExecution(),
		Events: func(event engine.NodeEvent) {},
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(output[0]) != 1 || output[0][0].JSON["output"] != "19C" {
		t.Fatalf("agent output = %#v, want the final answer", output[0])
	}
	// The schema is derived: the one $fromAI call advertises one property
	// carrying its description.
	properties, _ := sawSchema["properties"].(map[string]any)
	city, _ := properties["city"].(map[string]any)
	if city["description"] != "the city to look up" {
		t.Errorf("tool schema = %#v, want the derived city property", sawSchema)
	}
	// And the model's argument replaced the call at invoke time.
	if toolPath != "/weather/Utrecht" {
		t.Errorf("tool called %q, want the model's argument substituted", toolPath)
	}
}

// observedByModel runs an agent that calls one HTTP tool once against upstream,
// and returns what the model was handed back for that call: the tool message in
// the request the provider received for its second turn. Asserting there, not
// on the tool's own return value, is what pins what the model can see.
func observedByModel(t *testing.T, upstream http.HandlerFunc) string {
	t.Helper()

	server := httptest.NewServer(upstream)
	defer server.Close()

	var mu sync.Mutex
	turn := 0
	var observation string
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var request struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&request)
		for _, message := range request.Messages {
			if message.Role == "tool" {
				observation = message.Content
			}
		}
		w.Header().Set("Content-Type", "application/json")
		turn++
		if turn == 1 {
			_, _ = w.Write([]byte(assistantToolCalls(`{"name":"list_users","arguments":"{}"}`)))
			return
		}
		_, _ = w.Write([]byte(assistantAnswer("done")))
	}))
	defer provider.Close()

	executor := nodes.NewAgentExecutor(ai.NewLoopRuntime(), localPolicy(), nil)
	if _, err := executor.Execute(context.Background(), agentIR(t, map[string]any{"prompt": "How many users?"}), workflow.NodeInput{
		"main":  {{JSON: map[string]any{}}},
		"model": {modelItem(provider.URL)},
		"tools": {toolItem(map[string]any{
			"kind": "tool", "name": "list_users", "description": "List every user.", "nodeName": "List users",
			"parameters":  map[string]any{"method": "GET", "url": server.URL + "/users"},
			"credentials": map[string]any{},
		})},
	}, engine.Request{
		Credentials: agentCredentials(), Execution: agentExecution(),
		Events: func(event engine.NodeEvent) {},
	}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if observation == "" {
		t.Fatal("the model was never handed a tool result")
	}
	return observation
}

func TestHTTPToolHandsTheModelEveryElementOfAnArrayResponse(t *testing.T) {
	t.Parallel()

	// The request node makes one item per array element; the tool used to keep
	// the first, so an agent asked how many users there were answered one.
	observation := observedByModel(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
			{"id":1,"name":"Rina Wijaya","plan":"pro"},
			{"id":2,"name":"Budi Santoso","plan":"free"},
			{"id":3,"name":"Sari Lestari","plan":"pro"}
		]`))
	})

	var users []map[string]any
	if err := json.Unmarshal([]byte(observation), &users); err != nil {
		t.Fatalf("observation = %q, want a JSON array of the users: %v", observation, err)
	}
	if len(users) != 3 {
		t.Fatalf("observation = %s, want all 3 users", observation)
	}
	for index, name := range []string{"Rina Wijaya", "Budi Santoso", "Sari Lestari"} {
		if users[index]["name"] != name {
			t.Errorf("user %d = %#v, want %q, in the order the endpoint sent them", index, users[index], name)
		}
	}
}

func TestHTTPToolHandsTheModelASingleObjectResponseUnchanged(t *testing.T) {
	t.Parallel()

	observation := observedByModel(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":1,"name":"Rina Wijaya","plan":"pro"}`))
	})

	if observation != `{"id":1,"name":"Rina Wijaya","plan":"pro"}` {
		t.Fatalf("observation = %q, want the one object, not wrapped in an array", observation)
	}
}

// TestHTTPToolFollowsARedirectByDefault: a model cannot follow a 301 itself,
// and n8n's tool always follows, so a tool node that never set the option must
// hand the model the moved endpoint's answer, not the redirect page.
func TestHTTPToolFollowsARedirectByDefault(t *testing.T) {
	t.Parallel()

	observation := observedByModel(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/users" {
			http.Redirect(w, r, "/v2/users", http.StatusMovedPermanently)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":1,"name":"Rina Wijaya"}`))
	})

	if observation != `{"id":1,"name":"Rina Wijaya"}` {
		t.Fatalf("observation = %q, want the answer of the endpoint the redirect points at", observation)
	}
}

// TestHTTPToolCutsAnOversizeResponseAndSaysSo: the cap keeps an endpoint's whole
// payload out of the model's context, and the note is what stops the cut from
// being a silent one — a model that reads 200 rows out of 3000 must know it.
func TestHTTPToolCutsAnOversizeResponseAndSaysSo(t *testing.T) {
	t.Parallel()

	// 12 rows of 30 KiB is 360 KiB of JSON, past the 256 KiB cap.
	observation := observedByModel(t, func(w http.ResponseWriter, _ *http.Request) {
		rows := make([]map[string]any, 12)
		for index := range rows {
			rows[index] = map[string]any{"id": index + 1, "note": strings.Repeat("é", 15*1024)}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(rows)
	})

	shown, note, found := strings.Cut(observation, "\n[truncated: ")
	if !found {
		t.Fatalf("an oversize response reached the model with no truncation note (%d bytes)", len(observation))
	}
	if len(shown) > 256*1024 {
		t.Errorf("the model was handed %d bytes of response, want at most the 262144-byte cap", len(shown))
	}
	if !utf8.ValidString(shown) {
		t.Error("the cut split a multi-byte character")
	}
	if !strings.HasPrefix(shown, `[{"id":1,`) {
		t.Errorf("the kept part starts %q, want the start of the array", shown[:20])
	}
	for _, want := range []string{"12 items", "only the first", "bytes are omitted", "partial result"} {
		if !strings.Contains(note, want) {
			t.Errorf("truncation note = %q, want it to say %q", note, want)
		}
	}
}

func parserItem(schema map[string]any, maxRetries float64) workflow.Item {
	return toolItem(map[string]any{
		"kind": "parser", "nodeName": "Parser",
		"schema": schema, "maxRetries": maxRetries,
	})
}

func TestAgentParserReturnsTheParsedObject(t *testing.T) {
	t.Parallel()

	provider := scriptProvider(t, []string{
		assistantToolCalls(`{"name":"format_final_json_response","arguments":"{\"city\":\"Utrecht\",\"tempC\":19}"}`),
	})

	executor := nodes.NewAgentExecutor(ai.NewLoopRuntime(), localPolicy(), nil)
	output, err := executor.Execute(context.Background(), agentIR(t, map[string]any{"prompt": "Weather?"}), workflow.NodeInput{
		"main":  {{JSON: map[string]any{}}},
		"model": {modelItem(provider.URL)},
		"outputParser": {parserItem(map[string]any{
			"type": "object",
			"properties": map[string]any{
				"city":  map[string]any{"type": "string"},
				"tempC": map[string]any{"type": "number"},
			},
			"required": []any{"city"},
		}, 2)},
	}, engine.Request{
		Credentials: agentCredentials(), Execution: agentExecution(),
		Events: func(event engine.NodeEvent) {},
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	// The output item carries the parsed object, not a JSON string, and it
	// validates against the declared schema.
	parsed, ok := output[0][0].JSON["output"].(map[string]any)
	if !ok {
		t.Fatalf("output = %#v, want the parsed object", output[0][0].JSON["output"])
	}
	if parsed["city"] != "Utrecht" || parsed["tempC"] != float64(19) {
		t.Errorf("output = %#v, want the validated answer", parsed)
	}
}

func TestChainParserRetriesOnceThenReturnsTheObject(t *testing.T) {
	t.Parallel()

	var calls int
	var mu sync.Mutex
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		w.Header().Set("Content-Type", "application/json")
		if calls == 1 {
			_, _ = w.Write([]byte(assistantAnswer("nope")))
			return
		}
		_, _ = w.Write([]byte(assistantAnswer(`{"city":"Utrecht"}`)))
	}))
	defer provider.Close()

	var published []engine.NodeEvent
	definition, _ := aiRegistry(t).Lookup(nodes.ChainNodeType, workflow.V(1))
	ir := workflow.IRNode{
		ID: "chain", Name: "Chain", Type: nodes.ChainNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"promptType": "auto", "inputField": "q"},
		Definition: definition,
	}
	executor := nodes.NewChainExecutor(localPolicy(), 0)
	output, err := executor.Execute(context.Background(), ir, workflow.NodeInput{
		"main":  {{JSON: map[string]any{"q": "Where?"}}},
		"model": {modelItem(provider.URL)},
		"outputParser": {parserItem(map[string]any{
			"type": "object",
			"properties": map[string]any{
				"city": map[string]any{"type": "string"},
			},
		}, 2)},
	}, engine.Request{
		Credentials: agentCredentials(), Execution: agentExecution(),
		Events: func(event engine.NodeEvent) { published = append(published, event) },
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	parsed, ok := output[0][0].JSON["output"].(map[string]any)
	if !ok || parsed["city"] != "Utrecht" {
		t.Fatalf("output = %#v, want the parsed object", output[0][0].JSON["output"])
	}
	if calls != 2 {
		t.Errorf("model calls = %d, want the first attempt plus one retry", calls)
	}
	started := 0
	for _, event := range published {
		if event.Name == string(ai.EventModelStarted) {
			started++
		}
	}
	if started != 2 {
		t.Errorf("model started events = %d, want the retry count visible in events", started)
	}
}

func TestChainHasNoMemorySlot(t *testing.T) {
	t.Parallel()

	definition, found := aiRegistry(t).Get(nodes.ChainNodeType, workflow.V(1))
	if !found {
		t.Fatal("the Basic LLM Chain node is not registered")
	}
	for _, port := range definition.Inputs {
		if port.Kind == workflow.ConnectionMemory {
			t.Errorf("chain has a memory input %q; the chain must stay memoryless so a wired memory cannot silently do nothing", port.Name)
		}
	}
}

// TestToolFamilyDefinitions pins the catalogue shape the importer maps
// onto. It needs the five RegisterAll lines; without them the lookups fail
// and TestEveryBuiltinExecutorIsReferenced names the dead executors.
func TestToolFamilyDefinitions(t *testing.T) {
	t.Parallel()

	registry := aiRegistry(t)
	singleToolPort := func(t *testing.T, nodeType string) {
		t.Helper()
		definition, found := registry.Get(nodeType, workflow.V(1))
		if !found {
			t.Fatalf("%s is not registered", nodeType)
		}
		if len(definition.Inputs) != 0 {
			t.Errorf("%s inputs = %#v, want none", nodeType, definition.Inputs)
		}
		if len(definition.Outputs) != 1 || definition.Outputs[0].Kind != workflow.ConnectionTool {
			t.Errorf("%s outputs = %#v, want a single ai_tool port", nodeType, definition.Outputs)
		}
		if definition.Codex == nil || len(definition.Codex.Categories) == 0 {
			t.Errorf("%s has no picker codex; tool variants must re-file under AI tools", nodeType)
		}
	}
	singleToolPort(t, nodes.WorkflowToolNodeType)
	singleToolPort(t, nodes.CalculatorToolNodeType)
	singleToolPort(t, nodes.MCPClientToolNodeType)
	singleToolPort(t, nodes.DatastoreToolNodeType)

	parser, found := registry.Get(nodes.OutputParserNodeType, workflow.V(1))
	if !found {
		t.Fatal("kilasflow.outputParser is not registered")
	}
	if len(parser.Outputs) != 1 || parser.Outputs[0].Kind != workflow.ConnectionOutputParser {
		t.Errorf("outputParser outputs = %#v, want a single ai_outputParser port", parser.Outputs)
	}

	agent, found := registry.Get(nodes.AgentNodeType, workflow.V(1))
	if !found {
		t.Fatal("the AI Agent node is not registered")
	}
	parsers := 0
	for _, port := range agent.Inputs {
		if port.Kind == workflow.ConnectionOutputParser {
			parsers++
			if port.MaxConnections != 1 {
				t.Errorf("agent outputParser port allows %d connections, want at most one", port.MaxConnections)
			}
		}
	}
	if parsers != 1 {
		t.Errorf("agent has %d output parser ports, want exactly one", parsers)
	}

	calculator, found := registry.Get(nodes.CalculatorNodeType, workflow.V(1))
	if !found {
		t.Fatal("kilasflow.calculator is not registered")
	}
	if len(calculator.Inputs) != 1 || calculator.Inputs[0].Kind != workflow.ConnectionMain {
		t.Errorf("calculator inputs = %#v, want one main port", calculator.Inputs)
	}
	if err := calculator.Validate(workflow.Node{Parameters: map[string]any{}}); err == nil {
		t.Error("calculator without an expression was accepted")
	}
	if err := parser.Validate(workflow.Node{Parameters: map[string]any{
		"schemaType": "jsonSchema", "jsonSchema": `{"type":"object"}`,
	}}); err != nil {
		t.Errorf("Validate(valid parser) = %v", err)
	}
	if err := parser.Validate(workflow.Node{Parameters: map[string]any{
		"schemaType": "jsonSchema", "jsonSchema": `{"type":"paragraph"}`,
	}}); err == nil {
		t.Error("parser with an unknown schema type was accepted")
	}
	// An empty schema describes no answer: accepted here, every run failed
	// with "the output parser carries no schema".
	for _, empty := range []any{`{}`, map[string]any{}} {
		if err := parser.Validate(workflow.Node{Parameters: map[string]any{
			"schemaType": "jsonSchema", "jsonSchema": empty,
		}}); err == nil || !strings.Contains(err.Error(), "jsonSchema is empty") {
			t.Errorf("Validate(jsonSchema %#v) = %v, want the empty schema refused", empty, err)
		}
	}
}

// TestIntermediateStepsKeepTheirOwnAnswers: some servers number their calls
// anew on every turn, so an id alone does not say which answer is a call's.
func TestIntermediateStepsKeepTheirOwnAnswers(t *testing.T) {
	t.Parallel()
	provider := scriptProvider(t, []string{
		assistantToolCalls(`{"name":"calculator","arguments":"{\"expression\":\"1+1\"}"}`),
		assistantToolCalls(`{"name":"calculator","arguments":"{\"expression\":\"2+2\"}"}`),
		assistantAnswer("done"),
	})
	output, err := nodes.NewAgentExecutor(ai.NewLoopRuntime(), localPolicy(), nil).Execute(context.Background(),
		agentIR(t, map[string]any{"prompt": "Add", "returnIntermediateSteps": true}),
		workflow.NodeInput{
			"main": {{JSON: map[string]any{}}}, "model": {modelItem(provider.URL)},
			"tools": {toolItem(map[string]any{
				"kind": "calculator", "name": "calculator", "description": "Adds.", "nodeName": "Calculator",
				"parameters": map[string]any{"expression": ""},
			})},
		}, engine.Request{Credentials: agentCredentials(), Execution: agentExecution(), Events: func(engine.NodeEvent) {}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	encoded, _ := json.Marshal(output[0][0].JSON["intermediateSteps"])
	var steps []struct{ Observation string }
	if err := json.Unmarshal(encoded, &steps); err != nil || len(steps) != 2 {
		t.Fatalf("intermediateSteps = %s, %v, want two steps", encoded, err)
	}
	if !strings.Contains(steps[0].Observation, "2") || !strings.Contains(steps[1].Observation, "4") {
		t.Errorf("observations = %q and %q, want 2 and 4", steps[0].Observation, steps[1].Observation)
	}
}
