package ai_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
)

func TestOpenAICompatibleSendsTheConversationAndReadsTheAnswer(t *testing.T) {
	t.Parallel()

	var received map[string]any
	var authorization string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authorization = r.Header.Get("Authorization")
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &received)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"choices":[{"message":{"role":"assistant","content":"Hello, Ada."},"finish_reason":"stop"}],
			"usage":{"prompt_tokens":11,"completion_tokens":4,"total_tokens":15}
		}`))
	}))
	defer server.Close()

	model := ai.NewOpenAICompatible(server.Client(), server.URL, "sk-test")
	response, err := model.Complete(context.Background(), ai.ModelRequest{
		Model:    "gpt-test",
		Messages: []ai.Message{{Role: ai.RoleUser, Content: "Say hello"}},
		Tools:    []ai.ToolDefinition{{Name: "get_weather", Description: "Weather"}},
	})
	if err != nil {
		t.Fatalf("Complete() error = %v", err)
	}
	if response.Message.Content != "Hello, Ada." || response.FinishReason != "stop" {
		t.Fatalf("response = %#v, want the provider's answer", response)
	}
	if response.Usage.TotalTokens != 15 {
		t.Errorf("usage = %#v, want the provider's tokens", response.Usage)
	}
	if authorization != "Bearer sk-test" {
		t.Errorf("Authorization = %q, want the credential applied", authorization)
	}
	if received["model"] != "gpt-test" {
		t.Errorf("request model = %#v, want gpt-test", received["model"])
	}
	tools, _ := received["tools"].([]any)
	if len(tools) != 1 {
		t.Errorf("request tools = %#v, want the tool definition sent", received["tools"])
	}
}

func TestOpenAICompatibleReadsToolCalls(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"choices":[{"message":{"role":"assistant","tool_calls":[
				{"id":"call-9","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"Utrecht\"}"}}
			]},"finish_reason":"tool_calls"}]
		}`))
	}))
	defer server.Close()

	response, err := ai.NewOpenAICompatible(server.Client(), server.URL, "sk-test").
		Complete(context.Background(), ai.ModelRequest{Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}})
	if err != nil {
		t.Fatalf("Complete() error = %v", err)
	}
	if len(response.Message.ToolCalls) != 1 {
		t.Fatalf("tool calls = %#v, want one", response.Message.ToolCalls)
	}
	call := response.Message.ToolCalls[0]
	if call.ID != "call-9" || call.Name != "get_weather" || !strings.Contains(string(call.Arguments), "Utrecht") {
		t.Fatalf("tool call = %#v, want the provider's call", call)
	}
}

func TestOpenAICompatibleAssemblesAStream(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, frame := range []string{
			`{"choices":[{"delta":{"content":"Hello, "}}]}`,
			`{"choices":[{"delta":{"content":"Ada."}}]}`,
			// A malformed frame mid-stream must not fail a run that is
			// otherwise producing output.
			`not json`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"total_tokens":7}}`,
		} {
			_, _ = w.Write([]byte("data: " + frame + "\n\n"))
		}
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer server.Close()

	var chunks []string
	response, err := ai.NewOpenAICompatible(server.Client(), server.URL, "sk-test").
		Stream(context.Background(), ai.ModelRequest{Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}},
			func(delta string) { chunks = append(chunks, delta) })
	if err != nil {
		t.Fatalf("Stream() error = %v", err)
	}
	if strings.Join(chunks, "") != "Hello, Ada." || response.Message.Content != "Hello, Ada." {
		t.Fatalf("stream = %v / %q, want the assembled content", chunks, response.Message.Content)
	}
	if response.FinishReason != "stop" || response.Usage.TotalTokens != 7 {
		t.Errorf("response = %#v, want the trailing finish reason and usage", response)
	}
}

func TestOpenAICompatibleAssemblesStreamedToolCallFragments(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		// Providers split one tool call across frames, keyed by index.
		for _, frame := range []string{
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","function":{"name":"get_weather","arguments":"{\"ci"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"ty\":\"Utrecht\"}"}}]}}]}`,
		} {
			_, _ = w.Write([]byte("data: " + frame + "\n\n"))
		}
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer server.Close()

	response, err := ai.NewOpenAICompatible(server.Client(), server.URL, "sk-test").
		Stream(context.Background(), ai.ModelRequest{Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}}, nil)
	if err != nil {
		t.Fatalf("Stream() error = %v", err)
	}
	if len(response.Message.ToolCalls) != 1 {
		t.Fatalf("tool calls = %#v, want one assembled call", response.Message.ToolCalls)
	}
	call := response.Message.ToolCalls[0]
	if call.Name != "get_weather" || string(call.Arguments) != `{"city":"Utrecht"}` {
		t.Fatalf("assembled call = %#v, want the fragments joined", call)
	}
}

func TestOpenAICompatibleKeepsMalformedToolArgumentsRatherThanSubstitutingEmptyOnes(t *testing.T) {
	t.Parallel()

	// The provider truncated the arguments mid-object. Replacing them with {}
	// ran the tool with no input and hid what the model had sent.
	const raw = `{"expression": "12*(3+`
	encodedRaw, _ := json.Marshal(raw)

	t.Run("complete", func(t *testing.T) {
		t.Parallel()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","tool_calls":[
				{"id":"c1","type":"function","function":{"name":"calculator","arguments":` + string(encodedRaw) + `}},
				{"id":"c2","type":"function","function":{"name":"now","arguments":""}}
			]},"finish_reason":"tool_calls"}]}`))
		}))
		defer server.Close()

		response, err := ai.NewOpenAICompatible(server.Client(), server.URL, "sk-test").
			Complete(context.Background(), ai.ModelRequest{Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}})
		if err != nil {
			t.Fatalf("Complete() error = %v", err)
		}
		calls := response.Message.ToolCalls
		if len(calls) != 2 || string(calls[0].Arguments) != raw {
			t.Fatalf("tool calls = %#v, want the raw arguments kept", calls)
		}
		if string(calls[1].Arguments) != `{}` {
			t.Errorf("parameterless call arguments = %q, want {}", calls[1].Arguments)
		}
	})

	t.Run("stream", func(t *testing.T) {
		t.Parallel()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: " + `{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","function":{"name":"calculator","arguments":` + string(encodedRaw) + `}}]}}]}` + "\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
		}))
		defer server.Close()

		response, err := ai.NewOpenAICompatible(server.Client(), server.URL, "sk-test").
			Stream(context.Background(), ai.ModelRequest{Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}}, nil)
		if err != nil {
			t.Fatalf("Stream() error = %v", err)
		}
		if calls := response.Message.ToolCalls; len(calls) != 1 || string(calls[0].Arguments) != raw {
			t.Fatalf("tool calls = %#v, want the raw arguments kept", calls)
		}
	})
}

func TestOpenAICompatibleReplaysAMalformedToolCallWithValidArguments(t *testing.T) {
	t.Parallel()

	// Ollama refuses a conversation whose assistant turn carries tool-call
	// arguments it cannot parse, so the retry turn must not resend them. The
	// tool result that follows already quotes them to the model.
	var received map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &received)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
	}))
	defer server.Close()

	_, err := ai.NewOpenAICompatible(server.Client(), server.URL, "sk-test").
		Complete(context.Background(), ai.ModelRequest{Model: "m", Messages: []ai.Message{
			{Role: ai.RoleUser, Content: "x"},
			{Role: ai.RoleAssistant, ToolCalls: []ai.ToolCall{{ID: "c1", Name: "calculator", Arguments: json.RawMessage(`{"expression": "12*(3+`)}}},
			{Role: ai.RoleTool, ToolCallID: "c1", Name: "calculator", Content: "arguments were not valid JSON"},
		}})
	if err != nil {
		t.Fatalf("Complete() error = %v", err)
	}
	messages, _ := received["messages"].([]any)
	if len(messages) != 3 {
		t.Fatalf("messages = %#v, want the three turns sent", received["messages"])
	}
	assistant, _ := messages[1].(map[string]any)
	calls, _ := assistant["tool_calls"].([]any)
	call, _ := calls[0].(map[string]any)
	function, _ := call["function"].(map[string]any)
	if arguments, _ := function["arguments"].(string); arguments != "{}" {
		t.Fatalf("replayed arguments = %#v, want a valid {} in place of the malformed text", function["arguments"])
	}
}

func TestOpenAICompatibleReportsAProviderErrorWithoutEchoingTheRequest(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid api key"}}`))
	}))
	defer server.Close()

	_, err := ai.NewOpenAICompatible(server.Client(), server.URL, "sk-secret-key").
		Complete(context.Background(), ai.ModelRequest{
			Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "confidential prompt"}},
		})
	if err == nil {
		t.Fatal("a 401 reported success")
	}
	if !strings.Contains(err.Error(), "401") {
		t.Errorf("error = %v, want the status reported", err)
	}
	// Echoing the request would put the key and the conversation into an
	// execution record and the live event feed.
	for _, secret := range []string{"sk-secret-key", "confidential prompt"} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("provider error leaked %q: %v", secret, err)
		}
	}
}

// TestAStreamedRequestAsksForTokenUsageAndAPlainOneDoesNot is the fix for a
// streamed run reporting zero tokens. A provider emits the usage object on a
// stream only when `stream_options.include_usage` asks for it, and streaming is
// on by default — so every cost figure built on that number was zero. It must
// not go on a plain request: several OpenAI-compatible endpoints reject
// `stream_options` outright when `stream` is absent.
func TestAStreamedRequestAsksForTokenUsageAndAPlainOneDoesNot(t *testing.T) {
	t.Parallel()

	var received map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		received = nil
		_ = json.Unmarshal(body, &received)
		if streamed, _ := received["stream"].(bool); streamed {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: " + `{"choices":[{"delta":{"content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":9,"completion_tokens":3,"total_tokens":12}}` + "\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"total_tokens":4}}`))
	}))
	defer server.Close()

	model := ai.NewOpenAICompatible(server.Client(), server.URL, "sk-test")
	request := ai.ModelRequest{Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}}

	response, err := model.Stream(context.Background(), request, nil)
	if err != nil {
		t.Fatalf("Stream() error = %v", err)
	}
	options, ok := received["stream_options"].(map[string]any)
	if !ok {
		t.Fatalf("streamed request = %#v, want stream_options asking for usage", received)
	}
	if include, _ := options["include_usage"].(bool); !include {
		t.Errorf("stream_options = %#v, want include_usage true", options)
	}
	if response.Usage.TotalTokens != 12 || response.Usage.PromptTokens != 9 {
		t.Errorf("streamed usage = %#v, want the provider's own figures", response.Usage)
	}

	if _, err := model.Complete(context.Background(), request); err != nil {
		t.Fatalf("Complete() error = %v", err)
	}
	if _, present := received["stream_options"]; present {
		t.Errorf("plain request = %#v, want no stream_options at all", received)
	}
}

// TestASamplingOptionTheCallerLeftUnsetIsNotSentAtAll is the difference between
// absent and zero. A provider applies its own default for a field it does not
// receive, so sending `temperature: 0` on behalf of a caller who never chose
// one would silently make every completion deterministic.
func TestASamplingOptionTheCallerLeftUnsetIsNotSentAtAll(t *testing.T) {
	t.Parallel()

	var received map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		received = nil
		_ = json.Unmarshal(body, &received)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
	}))
	defer server.Close()

	model := ai.NewOpenAICompatible(server.Client(), server.URL, "sk-test")
	base := ai.ModelRequest{Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}}

	if _, err := model.Complete(context.Background(), base); err != nil {
		t.Fatalf("Complete() error = %v", err)
	}
	for _, unwanted := range []string{"temperature", "top_p", "frequency_penalty", "presence_penalty", "max_tokens"} {
		if _, present := received[unwanted]; present {
			t.Errorf("request carries %q = %#v, want it omitted entirely", unwanted, received[unwanted])
		}
	}

	zero, one := 0.0, 1.0
	set := base
	set.Temperature, set.TopP, set.FrequencyPenalty, set.PresencePenalty = &zero, &one, &zero, &zero
	if _, err := model.Complete(context.Background(), set); err != nil {
		t.Fatalf("Complete() error = %v", err)
	}
	// Zero is a value a user chooses — it is what deterministic extraction asks
	// for — so it has to survive the wire rather than be dropped as empty.
	for key, want := range map[string]float64{
		"temperature": 0, "top_p": 1, "frequency_penalty": 0, "presence_penalty": 0,
	} {
		got, present := received[key].(float64)
		if !present || got != want {
			t.Errorf("request %q = %#v, want %v", key, received[key], want)
		}
	}
}

// TestARateLimitedModelRequestIsSentAgainUpToTheRetryBound covers the transport
// half of n8n's `maxRetries`. Retrying happens before anything is consumed: a
// stream that has already handed chunks to the caller cannot be replayed, so a
// retry loop above this layer would duplicate half an answer.
func TestARateLimitedModelRequestIsSentAgainUpToTheRetryBound(t *testing.T) {
	t.Parallel()

	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempts++
		if attempts < 3 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":"slow down"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
	}))
	defer server.Close()

	response, err := ai.NewOpenAICompatible(server.Client(), server.URL, "sk-test").
		Complete(context.Background(), ai.ModelRequest{
			Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}, MaxRetries: 2,
		})
	if err != nil {
		t.Fatalf("Complete() error = %v", err)
	}
	if response.Message.Content != "ok" || attempts != 3 {
		t.Fatalf("attempts = %d, content = %q, want three attempts and the answer", attempts, response.Message.Content)
	}
}

// TestARejectedModelRequestIsNotSentAgain pins the other half: re-sending a
// request the provider called malformed only spends the user's quota to receive
// the same answer.
func TestARejectedModelRequestIsNotSentAgain(t *testing.T) {
	t.Parallel()

	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempts++
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"unknown model"}`))
	}))
	defer server.Close()

	_, err := ai.NewOpenAICompatible(server.Client(), server.URL, "sk-test").
		Complete(context.Background(), ai.ModelRequest{
			Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}, MaxRetries: 4,
		})
	if err == nil {
		t.Fatal("Complete() succeeded on a rejected request")
	}
	if attempts != 1 {
		t.Errorf("attempts = %d, want the request sent once", attempts)
	}
}

// A mistyped retry count must not keep a run at a provider that is down. Beside
// the tests around it, which all count a number within the bound.
func TestRetriesStopAtTheCap(t *testing.T) {
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempts++
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer server.Close()
	defer ai.SkipRetryWaitsForTest()()

	_, err := ai.NewOpenAICompatible(server.Client(), server.URL, "sk-test").
		Complete(context.Background(), ai.ModelRequest{
			Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}, MaxRetries: 1_000_000_000,
		})
	if err == nil {
		t.Fatal("Complete() succeeded against a provider that is down")
	}
	if attempts != ai.MaxModelRetries+1 {
		t.Errorf("attempts = %d, want %d", attempts, ai.MaxModelRetries+1)
	}
}

// TestARetryWaitsBeforeSendingAgain pins the pacing half of the retry
// contract: a refusal answered immediately is the same rate limit again, so
// the second attempt waits — and honours the delay the provider asked for.
func TestARetryWaitsBeforeSendingAgain(t *testing.T) {
	t.Parallel()

	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempts++
		if attempts == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":"slow down"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
	}))
	defer server.Close()

	start := time.Now()
	_, err := ai.NewOpenAICompatible(server.Client(), server.URL, "sk-test").
		Complete(context.Background(), ai.ModelRequest{
			Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}, MaxRetries: 1,
		})
	if err != nil {
		t.Fatalf("Complete() error = %v", err)
	}
	if elapsed := time.Since(start); elapsed < 900*time.Millisecond {
		t.Errorf("retried after %s, want the provider's Retry-After of one second honoured", elapsed)
	}
}

// TestRetriesBackOffRatherThanLooping pins the other half: with no hint from
// the provider each retry waits longer than the one before.
func TestRetriesBackOffRatherThanLooping(t *testing.T) {
	t.Parallel()

	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempts++
		if attempts < 3 {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"error":"upstream"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
	}))
	defer server.Close()

	start := time.Now()
	_, err := ai.NewOpenAICompatible(server.Client(), server.URL, "sk-test").
		Complete(context.Background(), ai.ModelRequest{
			Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}, MaxRetries: 2,
		})
	if err != nil {
		t.Fatalf("Complete() error = %v", err)
	}
	// Two waits, the second twice the first: the run takes at least the
	// base delay plus double it.
	if elapsed := time.Since(start); elapsed < 600*time.Millisecond {
		t.Errorf("two retries took %s, want a delay before each", elapsed)
	}
}

// TestAModelRequestTimeoutNamesTheSetting: a slow endpoint must fail with the
// option that would allow it to be slower, rather than a bare context error.
func TestAModelRequestTimeoutNamesTheSetting(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Long enough for the client's own 50ms deadline to expire, short
		// enough not to hold the suite.
		time.Sleep(300 * time.Millisecond)
	}))
	defer server.Close()

	_, err := ai.NewOpenAICompatible(server.Client(), server.URL, "sk-test").
		Complete(context.Background(), ai.ModelRequest{
			Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}, Timeout: 50 * time.Millisecond,
		})
	if err == nil {
		t.Fatal("Complete() succeeded past its request timeout")
	}
	if !strings.Contains(err.Error(), "Timeout option") {
		t.Errorf("error = %v, want it to name the setting that raises the bound", err)
	}
}

// TestAnImageOnTheUserTurnIsSentAsAContentPart: a model that supports vision
// receives the picture as the part list the API expects, not as a dropped
// attachment the answer then ignores.
func TestAnImageOnTheUserTurnIsSentAsAContentPart(t *testing.T) {
	t.Parallel()

	var received map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &received)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"742"},"finish_reason":"stop"}]}`))
	}))
	defer server.Close()

	if _, err := ai.NewOpenAICompatible(server.Client(), server.URL, "sk-test").
		Complete(context.Background(), ai.ModelRequest{
			Model: "m",
			Messages: []ai.Message{{
				Role: ai.RoleUser, Content: "what number is on the plate",
				Images: []string{"data:image/png;base64,iVBORw0KGgo="},
			}},
		}); err != nil {
		t.Fatalf("Complete() error = %v", err)
	}

	messages, _ := received["messages"].([]any)
	if len(messages) != 1 {
		t.Fatalf("messages = %#v, want one turn", received["messages"])
	}
	wire, _ := messages[0].(map[string]any)
	parts, ok := wire["content"].([]any)
	if !ok {
		t.Fatalf("content = %#v, want the part list a vision turn needs", wire["content"])
	}
	kinds := make([]string, 0, len(parts))
	for _, part := range parts {
		entry, _ := part.(map[string]any)
		kinds = append(kinds, textValue(entry["type"]))
	}
	if len(parts) != 2 || kinds[0] != "text" || kinds[1] != "image_url" {
		t.Fatalf("parts = %#v, want the prompt and the image", parts)
	}
	image, _ := parts[1].(map[string]any)["image_url"].(map[string]any)
	if image["url"] != "data:image/png;base64,iVBORw0KGgo=" {
		t.Errorf("image_url = %#v, want the data URI the caller supplied", image)
	}
}

func textValue(value any) string {
	text, _ := value.(string)
	return text
}

// TestAStreamThatKeepsTalkingOutlivesItsRequestTimeout: a reasoning model
// streams for a long time before its answer — gemma4 on Ollama sends its first
// frame in half a second and its first content after eighty. The request
// timeout bounds silence, not length, so a stream that keeps sending frames is
// never cut off mid-answer.
func TestAStreamThatKeepsTalkingOutlivesItsRequestTimeout(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		// Six frames 40ms apart: 240ms in all, against a 100ms timeout.
		for range 5 {
			_, _ = w.Write([]byte(`data: {"choices":[{"delta":{"reasoning":"hmm"}}]}` + "\n\n"))
			flusher.Flush()
			time.Sleep(40 * time.Millisecond)
		}
		_, _ = w.Write([]byte(`data: {"choices":[{"delta":{"content":"done"},"finish_reason":"stop"}]}` + "\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer server.Close()

	response, err := ai.NewOpenAICompatible(server.Client(), server.URL, "sk-test").
		Stream(context.Background(), ai.ModelRequest{
			Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}, Timeout: 100 * time.Millisecond,
		}, func(string) {})
	if err != nil {
		t.Fatalf("Stream() error = %v, want a stream that kept sending frames to finish", err)
	}
	if response.Message.Content != "done" {
		t.Fatalf("content = %q, want the answer that followed the long reasoning", response.Message.Content)
	}
}

// TestAStreamThatGoesSilentFailsNamingTheSetting: silence past the timeout
// still ends the request, and says which option allows a longer pause.
func TestAStreamThatGoesSilentFailsNamingTheSetting(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(`data: {"choices":[{"delta":{"content":"par"}}]}` + "\n\n"))
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	}))
	defer server.Close()

	start := time.Now()
	_, err := ai.NewOpenAICompatible(server.Client(), server.URL, "sk-test").
		Stream(context.Background(), ai.ModelRequest{
			Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}, Timeout: 100 * time.Millisecond,
		}, func(string) {})
	if err == nil {
		t.Fatal("Stream() succeeded although the stream went silent past its timeout")
	}
	if !strings.Contains(err.Error(), "Timeout option") {
		t.Errorf("error = %v, want it to name the setting that allows a longer pause", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("a silent stream took %s to fail, want about its 100ms timeout", elapsed)
	}
}
