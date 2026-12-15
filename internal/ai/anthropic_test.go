package ai_test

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
)

// anthropicStub records every Messages API request and answers each with the
// next canned body.
type anthropicStub struct {
	mu        sync.Mutex
	requests  []map[string]any
	headers   []http.Header
	paths     []string
	responses []string
	stream    bool
}

func (stub *anthropicStub) serve(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stub.mu.Lock()
		defer stub.mu.Unlock()
		body, _ := io.ReadAll(r.Body)
		decoded := map[string]any{}
		_ = json.Unmarshal(body, &decoded)
		stub.requests = append(stub.requests, decoded)
		stub.headers = append(stub.headers, r.Header.Clone())
		stub.paths = append(stub.paths, r.URL.Path)
		if len(stub.responses) == 0 {
			http.Error(w, `{"type":"error","error":{"type":"invalid_request_error","message":"no more answers"}}`, http.StatusBadRequest)
			return
		}
		answer := stub.responses[0]
		stub.responses = stub.responses[1:]
		if stub.stream {
			w.Header().Set("Content-Type", "text/event-stream")
		} else {
			w.Header().Set("Content-Type", "application/json")
		}
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(server.Close)
	return server
}

func TestAnthropicSendsTheMessagesAPIShapeAndReadsTheAnswer(t *testing.T) {
	t.Parallel()

	stub := &anthropicStub{responses: []string{`{
		"type":"message","role":"assistant","stop_reason":"end_turn",
		"content":[{"type":"text","text":"Hello, "},{"type":"text","text":"Ada."}],
		"usage":{"input_tokens":11,"output_tokens":4,"cache_read_input_tokens":5,"cache_creation_input_tokens":2}
	}`}}
	server := stub.serve(t)

	temperature := 0.0
	model := ai.NewAnthropic(server.Client(), server.URL, "sk-ant-test", ai.AnthropicOptions{})
	response, err := model.Complete(context.Background(), ai.ModelRequest{
		Model: "claude-opus-5-5",
		Messages: []ai.Message{
			{Role: ai.RoleSystem, Content: "You are terse."},
			{Role: ai.RoleUser, Content: "Say hello", Images: []string{"data:image/png;base64,iVBORw0KGgo="}},
		},
		Tools:       []ai.ToolDefinition{{Name: "get_weather", Description: "Weather"}},
		Temperature: &temperature,
	})
	if err != nil {
		t.Fatalf("Complete() error = %v", err)
	}
	if response.Message.Content != "Hello, Ada." || response.FinishReason != "end_turn" {
		t.Fatalf("response = %#v, want the joined text and Anthropic's stop reason", response)
	}
	// Cached input is billed input, so it counts as prompt tokens, the way
	// OpenAI's prompt_tokens counts it.
	if want := (ai.Usage{PromptTokens: 18, CompletionTokens: 4, TotalTokens: 22}); response.Usage != want {
		t.Errorf("usage = %#v, want %#v", response.Usage, want)
	}

	if stub.paths[0] != "/v1/messages" {
		t.Errorf("path = %q, want /v1/messages", stub.paths[0])
	}
	header := stub.headers[0]
	if header.Get("x-api-key") != "sk-ant-test" || header.Get("anthropic-version") != ai.AnthropicAPIVersion {
		t.Errorf("headers = %v, want x-api-key and anthropic-version", header)
	}
	if header.Get("Authorization") != "" {
		t.Errorf("Authorization = %q, want none: Anthropic reads x-api-key", header.Get("Authorization"))
	}
	sent := stub.requests[0]
	if sent["system"] != "You are terse." {
		t.Errorf("system = %#v, want the system turn as the top-level field", sent["system"])
	}
	if sent["max_tokens"] != float64(ai.DefaultAnthropicMaxTokens) {
		t.Errorf("max_tokens = %#v, want the default the API requires", sent["max_tokens"])
	}
	if value, present := sent["temperature"]; !present || value != float64(0) {
		t.Errorf("temperature = %#v (present %v), want zero sent as zero", value, present)
	}
	messages, _ := sent["messages"].([]any)
	if len(messages) != 1 {
		t.Fatalf("messages = %#v, want the user turn alone (system lifted out)", messages)
	}
	user := messages[0].(map[string]any)
	content, _ := user["content"].([]any)
	if user["role"] != "user" || len(content) != 2 {
		t.Fatalf("user turn = %#v, want text and image blocks", user)
	}
	image := content[1].(map[string]any)
	source, _ := image["source"].(map[string]any)
	if image["type"] != "image" || source["type"] != "base64" || source["media_type"] != "image/png" || source["data"] != "iVBORw0KGgo=" {
		t.Errorf("image block = %#v, want a base64 source", image)
	}
	tools, _ := sent["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("tools = %#v, want one", sent["tools"])
	}
	tool := tools[0].(map[string]any)
	if tool["name"] != "get_weather" || tool["input_schema"] == nil {
		t.Errorf("tool = %#v, want name and input_schema", tool)
	}
}

func TestAnthropicReplaysAToolTurnAsToolUseAndToolResultBlocks(t *testing.T) {
	t.Parallel()

	stub := &anthropicStub{responses: []string{`{
		"type":"message","stop_reason":"end_turn","content":[{"type":"text","text":"Sunny in both."}],
		"usage":{"input_tokens":40,"output_tokens":6}
	}`}}
	server := stub.serve(t)

	thinking := json.RawMessage(`[{"type":"thinking","thinking":"Two cities.","signature":"sig-1"}]`)
	_, err := ai.NewAnthropic(server.Client(), server.URL, "k", ai.AnthropicOptions{}).Complete(context.Background(), ai.ModelRequest{
		Model: "claude-opus-5-5",
		Messages: []ai.Message{
			{Role: ai.RoleUser, Content: "Weather in Utrecht and Delft?"},
			{Role: ai.RoleAssistant, ReasoningBlocks: thinking, ToolCalls: []ai.ToolCall{
				{ID: "toolu_1", Name: "get_weather", Arguments: json.RawMessage(`{"city":"Utrecht"}`)},
				{ID: "toolu_2", Name: "get_weather", Arguments: json.RawMessage(`not json`)},
			}},
			{Role: ai.RoleTool, ToolCallID: "toolu_1", Name: "get_weather", Content: "sunny"},
			{Role: ai.RoleTool, ToolCallID: "toolu_2", Name: "get_weather", Content: "arguments did not parse"},
		},
	})
	if err != nil {
		t.Fatalf("Complete() error = %v", err)
	}
	messages, _ := stub.requests[0]["messages"].([]any)
	if len(messages) != 3 {
		t.Fatalf("messages = %#v, want user, assistant, and one user turn holding both results", messages)
	}
	assistant := messages[1].(map[string]any)
	blocks, _ := assistant["content"].([]any)
	if assistant["role"] != "assistant" || len(blocks) != 3 {
		t.Fatalf("assistant turn = %#v, want the thinking block and two tool_use blocks", assistant)
	}
	if first := blocks[0].(map[string]any); first["type"] != "thinking" || first["signature"] != "sig-1" {
		t.Errorf("first block = %#v, want the thinking block replayed with its signature", first)
	}
	use := blocks[1].(map[string]any)
	if use["type"] != "tool_use" || use["id"] != "toolu_1" || use["name"] != "get_weather" {
		t.Errorf("tool_use = %#v", use)
	}
	if input, _ := use["input"].(map[string]any); input["city"] != "Utrecht" {
		t.Errorf("tool_use input = %#v, want the arguments as an object", use["input"])
	}
	if input, _ := blocks[2].(map[string]any)["input"].(map[string]any); input == nil || len(input) != 0 {
		t.Errorf("unparsed arguments = %#v, want {} replayed", blocks[2])
	}
	results := messages[2].(map[string]any)
	resultBlocks, _ := results["content"].([]any)
	if results["role"] != "user" || len(resultBlocks) != 2 {
		t.Fatalf("results turn = %#v, want both tool_result blocks in one user turn", results)
	}
	for index, id := range []string{"toolu_1", "toolu_2"} {
		block := resultBlocks[index].(map[string]any)
		if block["type"] != "tool_result" || block["tool_use_id"] != id {
			t.Errorf("result %d = %#v, want a tool_result for %s", index, block, id)
		}
	}
}

func TestAnthropicReadsToolUseAndKeepsThinkingForTheNextTurn(t *testing.T) {
	t.Parallel()

	stub := &anthropicStub{responses: []string{`{
		"type":"message","stop_reason":"tool_use",
		"content":[
			{"type":"thinking","thinking":"Need the weather.","signature":"sig-9"},
			{"type":"redacted_thinking","data":"opaque"},
			{"type":"text","text":"Checking."},
			{"type":"tool_use","id":"toolu_9","name":"get_weather","input":{"city":"Utrecht"}}
		],
		"usage":{"input_tokens":20,"output_tokens":12}
	}`}}
	server := stub.serve(t)

	response, err := ai.NewAnthropic(server.Client(), server.URL, "k", ai.AnthropicOptions{}).Complete(context.Background(),
		ai.ModelRequest{Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}})
	if err != nil {
		t.Fatalf("Complete() error = %v", err)
	}
	calls := response.Message.ToolCalls
	if len(calls) != 1 || calls[0].ID != "toolu_9" || calls[0].Name != "get_weather" || string(calls[0].Arguments) != `{"city":"Utrecht"}` {
		t.Fatalf("tool calls = %#v, want the tool_use block", calls)
	}
	if response.Message.Content != "Checking." || response.Message.Reasoning != "Need the weather." {
		t.Errorf("message = %#v, want text as content and thinking as reasoning", response.Message)
	}
	var kept []map[string]any
	if err := json.Unmarshal(response.Message.ReasoningBlocks, &kept); err != nil || len(kept) != 2 {
		t.Fatalf("reasoning blocks = %s, want both thinking blocks verbatim", response.Message.ReasoningBlocks)
	}
	if kept[0]["signature"] != "sig-9" || kept[1]["data"] != "opaque" {
		t.Errorf("reasoning blocks = %#v, want signature and redacted data intact", kept)
	}
}

func TestAnthropicStreamsTextAndAssemblesToolCallsAndUsage(t *testing.T) {
	t.Parallel()

	frames := []string{
		`{"type":"message_start","message":{"usage":{"input_tokens":25,"output_tokens":1}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Weather "}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"first."}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig-s"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Let me "}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"check."}}`,
		`{"type":"content_block_stop","index":1}`,
		`{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_s","name":"get_weather","input":{}}}`,
		`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"city\":"}}`,
		`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"\"Delft\"}"}}`,
		`{"type":"content_block_stop","index":2}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":30}}`,
		`{"type":"message_stop"}`,
	}
	var body strings.Builder
	for _, frame := range frames {
		var event struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal([]byte(frame), &event)
		body.WriteString("event: " + event.Type + "\ndata: " + frame + "\n\n")
	}
	stub := &anthropicStub{stream: true, responses: []string{body.String()}}
	server := stub.serve(t)

	var chunks []string
	response, err := ai.NewAnthropic(server.Client(), server.URL+"/v1", "k", ai.AnthropicOptions{}).Stream(context.Background(),
		ai.ModelRequest{Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}},
		func(chunk string) { chunks = append(chunks, chunk) })
	if err != nil {
		t.Fatalf("Stream() error = %v", err)
	}
	if stub.paths[0] != "/v1/messages" {
		t.Errorf("path = %q, want a base ending in /v1 not to get a second one", stub.paths[0])
	}
	if stub.requests[0]["stream"] != true {
		t.Errorf("stream = %#v, want true", stub.requests[0]["stream"])
	}
	if strings.Join(chunks, "|") != "Let me |check." {
		t.Errorf("chunks = %q, want the text deltas and nothing of the thinking", chunks)
	}
	if response.Message.Content != "Let me check." || response.Message.Reasoning != "Weather first." {
		t.Errorf("message = %#v", response.Message)
	}
	calls := response.Message.ToolCalls
	if len(calls) != 1 || calls[0].ID != "toolu_s" || string(calls[0].Arguments) != `{"city":"Delft"}` {
		t.Errorf("tool calls = %#v, want the streamed input assembled", calls)
	}
	var kept []map[string]any
	_ = json.Unmarshal(response.Message.ReasoningBlocks, &kept)
	if len(kept) != 1 || kept[0]["signature"] != "sig-s" || kept[0]["thinking"] != "Weather first." {
		t.Errorf("reasoning blocks = %s, want the streamed thinking with its signature", response.Message.ReasoningBlocks)
	}
	if want := (ai.Usage{PromptTokens: 25, CompletionTokens: 30, TotalTokens: 55}); response.Usage != want {
		t.Errorf("usage = %#v, want %#v", response.Usage, want)
	}
	if response.FinishReason != "tool_use" {
		t.Errorf("finish reason = %q", response.FinishReason)
	}
}

func TestAnthropicStreamErrorEventFailsTheCall(t *testing.T) {
	t.Parallel()

	stub := &anthropicStub{stream: true, responses: []string{
		"event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"Overloaded\"}}\n\n",
	}}
	server := stub.serve(t)
	_, err := ai.NewAnthropic(server.Client(), server.URL, "k", ai.AnthropicOptions{}).Stream(context.Background(),
		ai.ModelRequest{Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}}, nil)
	if err == nil || !strings.Contains(err.Error(), "overloaded_error") {
		t.Fatalf("Stream() error = %v, want the provider's error named", err)
	}
}

func TestAnthropicThinkingDropsSamplingAndFitsTheBudget(t *testing.T) {
	t.Parallel()

	answer := `{"type":"message","stop_reason":"end_turn","content":[{"type":"text","text":"ok"}],"usage":{}}`
	stub := &anthropicStub{responses: []string{answer, answer, answer}}
	server := stub.serve(t)
	temperature, topP, topK := 0.2, 0.9, 5
	request := ai.ModelRequest{
		Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}},
		Temperature: &temperature, TopP: &topP, MaxTokens: 1000,
	}

	if _, err := ai.NewAnthropic(server.Client(), server.URL, "k", ai.AnthropicOptions{Thinking: true, ThinkingBudget: 2048}).
		Complete(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	budgeted := stub.requests[0]
	thinking, _ := budgeted["thinking"].(map[string]any)
	if thinking["type"] != "enabled" || thinking["budget_tokens"] != float64(2048) {
		t.Errorf("thinking = %#v, want enabled with the budget", budgeted["thinking"])
	}
	if maxTokens, _ := budgeted["max_tokens"].(float64); maxTokens <= 2048 {
		t.Errorf("max_tokens = %v, want it raised above the thinking budget", maxTokens)
	}
	for _, key := range []string{"temperature", "top_p", "top_k"} {
		if _, present := budgeted[key]; present {
			t.Errorf("%s was sent with thinking on, which Anthropic refuses", key)
		}
	}

	if _, err := ai.NewAnthropic(server.Client(), server.URL, "k", ai.AnthropicOptions{Thinking: true}).
		Complete(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if thinking, _ := stub.requests[1]["thinking"].(map[string]any); thinking["type"] != "adaptive" {
		t.Errorf("thinking = %#v, want adaptive when no budget is set", stub.requests[1]["thinking"])
	}

	if _, err := ai.NewAnthropic(server.Client(), server.URL, "k", ai.AnthropicOptions{TopK: &topK}).
		Complete(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	plain := stub.requests[2]
	if plain["top_k"] != float64(5) || plain["top_p"] != 0.9 || plain["temperature"] != 0.2 || plain["max_tokens"] != float64(1000) {
		t.Errorf("request = %#v, want the sampling options sent without thinking", plain)
	}
	if _, present := plain["thinking"]; present {
		t.Errorf("thinking was sent although it is off")
	}
}

func TestAnthropicRefusalStatusIsReported(t *testing.T) {
	t.Parallel()

	stub := &anthropicStub{}
	server := stub.serve(t)
	_, err := ai.NewAnthropic(server.Client(), server.URL, "k", ai.AnthropicOptions{}).Complete(context.Background(),
		ai.ModelRequest{Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}})
	if err == nil || !strings.Contains(err.Error(), "status 400") {
		t.Fatalf("Complete() error = %v, want the status named", err)
	}
}

// The agent's tool loop, end to end over the Messages API: the model asks for
// a tool, the runtime runs it, and the result goes back as a tool_result the
// model answers from. Usage is accumulated across both turns, which is what
// the call log and metering read.
func TestAgentRunsItsToolLoopOverAnthropic(t *testing.T) {
	t.Parallel()

	stub := &anthropicStub{responses: []string{
		`{"type":"message","stop_reason":"tool_use","content":[
			{"type":"tool_use","id":"toolu_a","name":"lookup","input":{"q":"capital of NL"}}
		],"usage":{"input_tokens":30,"output_tokens":10}}`,
		`{"type":"message","stop_reason":"end_turn","content":[{"type":"text","text":"Amsterdam."}],
		"usage":{"input_tokens":50,"output_tokens":3}}`,
	}}
	server := stub.serve(t)
	tool := &fakeTool{name: "lookup", description: "Looks things up", result: "Amsterdam"}

	var completed []ai.Usage
	result, err := ai.NewLoopRuntime().Run(context.Background(), ai.AgentRequest{
		Model: ai.NewAnthropic(server.Client(), server.URL, "k", ai.AnthropicOptions{}), ModelName: "claude-opus-5-5",
		SystemPrompt: "Use tools.", Input: "What is the capital of the Netherlands?",
		Tools: []ai.Tool{tool},
		Calls: ai.NewCallRecorder(nil),
	}, func(event ai.Event) {
		if event.Kind == ai.EventModelCompleted && event.Call != nil && event.Call.Usage != nil {
			completed = append(completed, *event.Call.Usage)
		}
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if result.Output != "Amsterdam." {
		t.Errorf("output = %q", result.Output)
	}
	if len(tool.calls) != 1 || tool.calls[0] != `{"q":"capital of NL"}` {
		t.Errorf("tool calls = %q", tool.calls)
	}
	if want := (ai.Usage{PromptTokens: 80, CompletionTokens: 13, TotalTokens: 93}); result.Usage != want {
		t.Errorf("run usage = %#v, want %#v", result.Usage, want)
	}
	if len(completed) != 2 || completed[0].TotalTokens != 40 || completed[1].TotalTokens != 53 {
		t.Errorf("call log usage = %#v, want each model call's tokens recorded", completed)
	}

	second := stub.requests[1]
	if second["system"] != "Use tools." {
		t.Errorf("system = %#v", second["system"])
	}
	messages, _ := second["messages"].([]any)
	if len(messages) != 3 {
		t.Fatalf("second request messages = %#v, want user, tool_use, tool_result", messages)
	}
	result0 := messages[2].(map[string]any)["content"].([]any)[0].(map[string]any)
	if result0["type"] != "tool_result" || result0["tool_use_id"] != "toolu_a" || result0["content"] != "Amsterdam" {
		t.Errorf("tool result = %#v", result0)
	}
}

func TestAzureOpenAIAddressesTheDeploymentWithTheAPIKeyHeader(t *testing.T) {
	t.Parallel()

	var path, query, apiKey, authorization string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, query = r.URL.Path, r.URL.RawQuery
		apiKey, authorization = r.Header.Get("api-key"), r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],
			"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}`))
	}))
	defer server.Close()

	response, err := ai.NewAzureOpenAI(server.Client(), server.URL+"/", "gpt-4o prod", "2024-10-21", "az-key").
		Complete(context.Background(), ai.ModelRequest{Model: "gpt-4o prod", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}})
	if err != nil {
		t.Fatalf("Complete() error = %v", err)
	}
	if response.Message.Content != "hi" || response.Usage.TotalTokens != 4 {
		t.Errorf("response = %#v", response)
	}
	if path != "/openai/deployments/gpt-4o prod/chat/completions" || query != "api-version=2024-10-21" {
		t.Errorf("path = %q query = %q, want the deployment path and api-version", path, query)
	}
	if apiKey != "az-key" || authorization != "" {
		t.Errorf("api-key = %q Authorization = %q, want the key in api-key only", apiKey, authorization)
	}
}

func TestAzureOpenAIEndpointPrefersTheCredentialsOwnEndpoint(t *testing.T) {
	t.Parallel()
	if got := ai.AzureOpenAIEndpoint("contoso", ""); got != "https://contoso.openai.azure.com" {
		t.Errorf("resource endpoint = %q", got)
	}
	if got := ai.AzureOpenAIEndpoint("contoso", "https://gw.example.com/"); got != "https://gw.example.com" {
		t.Errorf("explicit endpoint = %q", got)
	}
	if got := ai.AzureOpenAIEndpoint("", ""); got != "" {
		t.Errorf("no endpoint = %q, want empty", got)
	}
	// The resource name becomes a host label, so nothing that would move the
	// host off openai.azure.com is spliced in.
	for _, name := range []string{"evil.example#", "evil.example/", "a.b", "x@evil.example", "-lead", "trail-", "with space", strings.Repeat("a", 64)} {
		if got := ai.AzureOpenAIEndpoint(name, ""); got != "" {
			t.Errorf("resource %q = %q, want no endpoint", name, got)
		}
	}
	if got := ai.AzureOpenAIEndpoint(" my-Res-01 ", ""); got != "https://my-Res-01.openai.azure.com" {
		t.Errorf("hyphenated resource = %q", got)
	}
}

// anthropicSSE frames Messages API stream events the way the API sends them.
func anthropicSSE(frames ...string) string {
	var body strings.Builder
	for _, frame := range frames {
		var event struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal([]byte(frame), &event)
		body.WriteString("event: " + event.Type + "\ndata: " + frame + "\n\n")
	}
	return body.String()
}

// A stream whose connection closes cleanly before the model said why it
// stopped is cut off, not finished: here mid-way through a tool call's input,
// which must not reach the agent as a call to run.
func TestAnthropicStreamCutOffBeforeItsStopIsAnError(t *testing.T) {
	t.Parallel()

	stub := &anthropicStub{stream: true, responses: []string{
		anthropicSSE(
			`{"type":"message_start","message":{"usage":{"input_tokens":5,"output_tokens":1}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_x","name":"delete_rows","input":{}}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"where\":"}}`,
		),
		"",
	}}
	server := stub.serve(t)
	model := ai.NewAnthropic(server.Client(), server.URL, "k", ai.AnthropicOptions{})
	request := ai.ModelRequest{Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}}

	response, err := model.Stream(context.Background(), request, nil)
	if err == nil || !strings.Contains(err.Error(), "ended before the answer was complete") {
		t.Fatalf("Stream() = %#v, %v; want the cut-off stream reported", response.Message, err)
	}
	// An empty 200 body is the same failure, not an empty answer.
	if _, err := model.Stream(context.Background(), request, nil); err == nil {
		t.Fatal("Stream() over an empty body succeeded, want an error")
	}
}

// A stream that ends on message_delta's stop reason without a message_stop
// frame, as some gateways send it, is complete.
func TestAnthropicStreamEndingOnItsStopReasonIsComplete(t *testing.T) {
	t.Parallel()

	stub := &anthropicStub{stream: true, responses: []string{anthropicSSE(
		`{"type":"message_start","message":{"usage":{"input_tokens":3,"output_tokens":1}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"done"}}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}`,
	)}}
	server := stub.serve(t)
	response, err := ai.NewAnthropic(server.Client(), server.URL, "k", ai.AnthropicOptions{}).Stream(context.Background(),
		ai.ModelRequest{Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}}, nil)
	if err != nil || response.Message.Content != "done" || response.FinishReason != "end_turn" {
		t.Fatalf("Stream() = %#v, %v; want the answer", response, err)
	}
}

// A refusal arrives as HTTP 200 with stop_reason "refusal" and, usually, no
// text. Returned as an answer, the next node received an empty reply; it is
// an error naming the classifier's category, streamed or not.
func TestAnthropicRefusalStopReasonFailsTheCall(t *testing.T) {
	t.Parallel()

	stub := &anthropicStub{responses: []string{
		`{"type":"message","stop_reason":"refusal","stop_details":{"type":"refusal","category":"cyber","explanation":"x"},
		  "content":[],"usage":{"input_tokens":4,"output_tokens":0}}`,
		`{"type":"message","stop_reason":"refusal","stop_details":null,"content":[{"type":"text","text":"I"}],"usage":{}}`,
	}}
	server := stub.serve(t)
	model := ai.NewAnthropic(server.Client(), server.URL, "k", ai.AnthropicOptions{})
	request := ai.ModelRequest{Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}}
	_, err := model.Complete(context.Background(), request)
	if err == nil || !strings.Contains(err.Error(), "declined") || !strings.Contains(err.Error(), "cyber") {
		t.Fatalf("Complete() error = %v, want the refusal and its category", err)
	}
	if _, err := model.Complete(context.Background(), request); err == nil || !strings.Contains(err.Error(), "refusal") {
		t.Fatalf("Complete() error = %v, want a refusal without details reported too", err)
	}

	streamed := &anthropicStub{stream: true, responses: []string{anthropicSSE(
		`{"type":"message_start","message":{"usage":{"input_tokens":3,"output_tokens":1}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Sure, "}}`,
		`{"type":"message_delta","delta":{"stop_reason":"refusal","stop_details":{"type":"refusal","category":"bio"}},"usage":{"output_tokens":2}}`,
		`{"type":"message_stop"}`,
	)}}
	streamServer := streamed.serve(t)
	_, err = ai.NewAnthropic(streamServer.Client(), streamServer.URL, "k", ai.AnthropicOptions{}).Stream(context.Background(), request, nil)
	if err == nil || !strings.Contains(err.Error(), "bio") {
		t.Fatalf("Stream() error = %v, want the streamed refusal and its category", err)
	}
}

// A turn cut off by max_tokens while writing a tool call carries that call's
// input cut off with it, which the agent must not run, and one cut off while
// still thinking carries no answer. A text answer cut off the same way is
// still an answer, marked partial by its finish reason.
func TestAnthropicMaxTokensInsideAToolCallFailsTheCall(t *testing.T) {
	t.Parallel()

	stub := &anthropicStub{responses: []string{
		`{"type":"message","stop_reason":"max_tokens","content":[{"type":"text","text":"Deleting."},
		  {"type":"tool_use","id":"toolu_1","name":"delete_rows","input":{}}],"usage":{"input_tokens":4,"output_tokens":16}}`,
		`{"type":"message","stop_reason":"max_tokens","content":[{"type":"text","text":"A long answ"}],"usage":{"input_tokens":4,"output_tokens":16}}`,
		`{"type":"message","stop_reason":"max_tokens","content":[{"type":"thinking","thinking":"","signature":"s"}],"usage":{"input_tokens":4,"output_tokens":16}}`,
	}}
	server := stub.serve(t)
	model := ai.NewAnthropic(server.Client(), server.URL, "k", ai.AnthropicOptions{})
	request := ai.ModelRequest{Model: "m", MaxTokens: 16, Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}}
	if _, err := model.Complete(context.Background(), request); err == nil || !strings.Contains(err.Error(), "Maximum Number of Tokens") {
		t.Fatalf("Complete() error = %v, want the truncated tool call refused with the option to raise", err)
	}
	response, err := model.Complete(context.Background(), request)
	if err != nil || response.Message.Content != "A long answ" || response.FinishReason != "max_tokens" {
		t.Fatalf("Complete() = %#v, %v; want the partial text returned with its finish reason", response, err)
	}
	// The whole limit spent on thinking: no answer, which is not a short one.
	if _, err := model.Complete(context.Background(), request); err == nil || !strings.Contains(err.Error(), "before it began to answer") {
		t.Fatalf("Complete() error = %v, want a turn with no text refused", err)
	}
}

// Anthropic's overloaded answer is 529, a status no other provider uses: it is
// retried like any server fault, while a request the API refused as wrong is
// sent once.
func TestAnthropicRetriesAnOverloadedAnswerButNotABadRequest(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	statuses := []int{529, http.StatusOK}
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		status := http.StatusBadRequest
		if calls < len(statuses) {
			status = statuses[calls]
		}
		calls++
		w.Header().Set("Content-Type", "application/json")
		switch status {
		case http.StatusOK:
			_, _ = w.Write([]byte(`{"type":"message","stop_reason":"end_turn","content":[{"type":"text","text":"ok"}],"usage":{}}`))
		case 529:
			w.WriteHeader(529)
			_, _ = w.Write([]byte(`{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`))
		default:
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"type":"error","error":{"type":"invalid_request_error","message":"bad"}}`))
		}
	}))
	t.Cleanup(server.Close)

	model := ai.NewAnthropic(server.Client(), server.URL, "k", ai.AnthropicOptions{})
	request := ai.ModelRequest{Model: "m", MaxRetries: 2, Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}}
	response, err := model.Complete(context.Background(), request)
	if err != nil || response.Message.Content != "ok" {
		t.Fatalf("Complete() = %#v, %v; want the retry after the 529 answered", response, err)
	}
	mu.Lock()
	afterOverload := calls
	mu.Unlock()
	if afterOverload != 2 {
		t.Fatalf("calls = %d, want the 529 and one retry", afterOverload)
	}

	_, err = model.Complete(context.Background(), request)
	mu.Lock()
	defer mu.Unlock()
	if err == nil || !strings.Contains(err.Error(), "status 400") || calls != 3 {
		t.Fatalf("Complete() error = %v after %d calls, want the 400 reported after one attempt", err, calls-afterOverload)
	}
}
