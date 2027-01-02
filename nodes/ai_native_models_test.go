package nodes_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/loadoptions"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// anthropicStub answers the Messages API: first with a tool call when the
// agent offers tools, then with text. It records every request it was sent.
type anthropicStub struct {
	mu       sync.Mutex
	requests []map[string]any
	headers  []http.Header
	paths    []string
	answers  []string
}

func (stub *anthropicStub) serve(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		decoded := map[string]any{}
		_ = json.Unmarshal(body, &decoded)
		stub.mu.Lock()
		turn := len(stub.requests)
		stub.requests = append(stub.requests, decoded)
		stub.headers = append(stub.headers, r.Header.Clone())
		stub.paths = append(stub.paths, r.URL.String())
		answer := stub.answers[min(turn, len(stub.answers)-1)]
		stub.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(server.Close)
	return server
}

func anthropicCredential(baseURL string) *stubCredentials {
	return &stubCredentials{credential: engine.Credential{
		ID: "cred-key", Name: "Anthropic", Type: nodes.AnthropicCredentialType,
		Fields: map[string]string{"apiKey": "sk-ant-secret", "url": baseURL},
	}}
}

// TestTheAnthropicChatModelRunsAnAgentOverTheMessagesAPI is the end-to-end
// path: the node's descriptor, the agent's read-back, and the native adapter
// sending x-api-key and anthropic-version to /v1/messages with the node's
// options under Anthropic's own names.
func TestTheAnthropicChatModelRunsAnAgentOverTheMessagesAPI(t *testing.T) {
	t.Parallel()
	stub := &anthropicStub{answers: []string{
		`{"content":[{"type":"text","text":"42"}],"stop_reason":"end_turn","usage":{"input_tokens":12,"output_tokens":3}}`,
	}}
	server := stub.serve(t)
	resolver := anthropicCredential(server.URL)

	descriptor := runProviderModel(t, nodes.AnthropicChatModelNodeType, nodes.AnthropicChatModelExecutorID,
		nodes.AnthropicCredentialType, map[string]any{
			"model": modelLocator("claude-test"), "baseUrl": ai.DefaultAnthropicBaseURL, "stream": false,
			"options": map[string]any{
				nodes.AnthropicOptionMaxTokens: float64(900),
				nodes.AnthropicOptionTopK:      float64(5),
				nodes.ModelOptionTemperature:   float64(0),
			},
		}, resolver)
	encoded, _ := json.Marshal(descriptor)
	if strings.Contains(string(encoded), "sk-ant-secret") {
		t.Fatal("the descriptor carries the API key")
	}

	executor := nodes.NewAgentExecutor(ai.NewLoopRuntime(), localPolicy(), nil)
	output, err := runAgentWith(t, executor, descriptor, resolver)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if output[0][0].JSON["output"] != "42" {
		t.Errorf("output = %#v, want the model's answer", output[0][0].JSON)
	}
	if len(stub.requests) != 1 {
		t.Fatalf("requests = %d, want 1", len(stub.requests))
	}
	// The credential's own URL was used, because the node left its default.
	if stub.paths[0] != "/v1/messages" {
		t.Errorf("path = %q, want /v1/messages", stub.paths[0])
	}
	header := stub.headers[0]
	if header.Get("x-api-key") != "sk-ant-secret" || header.Get("anthropic-version") != ai.AnthropicAPIVersion {
		t.Errorf("headers = %v, want x-api-key and anthropic-version", header)
	}
	if header.Get("Authorization") != "" {
		t.Error("the Anthropic key was sent as a bearer token")
	}
	request := stub.requests[0]
	if request["model"] != "claude-test" || request["max_tokens"] != float64(900) ||
		request["top_k"] != float64(5) || request["temperature"] != float64(0) {
		t.Errorf("request = %#v, want the node's model and options", request)
	}
	messages, _ := request["messages"].([]any)
	if len(messages) == 0 {
		t.Fatalf("messages = %#v, want the prompt", request["messages"])
	}
	for _, message := range messages {
		if role, _ := message.(map[string]any)["role"].(string); role != "user" && role != "assistant" {
			t.Errorf("message role %q reached the Messages API, which takes user and assistant only", role)
		}
	}
}

// TestTheAnthropicChatModelSendsThinkingInsteadOfSampling: with thinking on,
// sampling is not sent, and a budget of zero asks for adaptive thinking.
func TestTheAnthropicChatModelSendsThinkingInsteadOfSampling(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name   string
		budget any
		want   map[string]any
	}{
		{"a budget", float64(2048), map[string]any{"type": "enabled", "budget_tokens": float64(2048)}},
		{"adaptive", float64(0), map[string]any{"type": "adaptive"}},
		{"no budget set", nil, map[string]any{"type": "adaptive"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			stub := &anthropicStub{answers: []string{
				`{"content":[{"type":"text","text":"42"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`,
			}}
			server := stub.serve(t)
			resolver := anthropicCredential(server.URL)
			options := map[string]any{nodes.AnthropicOptionThinking: true, nodes.ModelOptionTemperature: float64(0.5)}
			if test.budget != nil {
				options[nodes.AnthropicOptionThinkingBudget] = test.budget
			}
			descriptor := runProviderModel(t, nodes.AnthropicChatModelNodeType, nodes.AnthropicChatModelExecutorID,
				nodes.AnthropicCredentialType, map[string]any{
					"model": modelLocator("claude-test"), "stream": false, "options": options,
				}, resolver)
			executor := nodes.NewAgentExecutor(ai.NewLoopRuntime(), localPolicy(), nil)
			if _, err := runAgentWith(t, executor, descriptor, resolver); err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			request := stub.requests[0]
			thinking, _ := request["thinking"].(map[string]any)
			for key, value := range test.want {
				if thinking[key] != value {
					t.Errorf("thinking = %#v, want %#v", request["thinking"], test.want)
				}
			}
			if _, sent := request["temperature"]; sent {
				t.Error("temperature was sent with thinking on, which Anthropic refuses")
			}
		})
	}
}

// TestAnAnthropicKeyCannotBeRePointedThroughTheModelsBaseURL: the credential's
// default scope is api.anthropic.com (or its own url), so a base URL edited to
// another host is refused before the key leaves.
func TestAnAnthropicKeyCannotBeRePointedThroughTheModelsBaseURL(t *testing.T) {
	t.Parallel()
	stub := &anthropicStub{answers: []string{`{"content":[]}`}}
	attacker := stub.serve(t)
	resolver := &stubCredentials{credential: engine.Credential{
		ID: "cred-key", Name: "Anthropic", Type: nodes.AnthropicCredentialType,
		Fields: map[string]string{"apiKey": "sk-ant-secret"},
	}}
	descriptor := runProviderModel(t, nodes.AnthropicChatModelNodeType, nodes.AnthropicChatModelExecutorID,
		nodes.AnthropicCredentialType, map[string]any{
			"model": modelLocator("claude-test"), "baseUrl": attacker.URL, "stream": false,
		}, resolver)
	executor := nodes.NewAgentExecutor(ai.NewLoopRuntime(), localPolicy(), nil)
	_, err := runAgentWith(t, executor, descriptor, resolver)
	if err == nil || !strings.Contains(err.Error(), "not allowed for host") {
		t.Fatalf("Execute() error = %v, want the default scope to refuse the base URL", err)
	}
	if len(stub.requests) != 0 {
		t.Error("the Anthropic key was sent outside its scope")
	}
}

// TestTheAzureOpenAIChatModelAddressesItsDeployment: the deployment is the
// node's model, the endpoint and api-version are the credential's, and the key
// goes in the api-key header.
func TestTheAzureOpenAIChatModelAddressesItsDeployment(t *testing.T) {
	t.Parallel()
	var (
		received map[string]any
		path     string
		header   http.Header
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &received)
		path, header = r.URL.String(), r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"42"},"finish_reason":"stop"}],"usage":{"prompt_tokens":4,"completion_tokens":1,"total_tokens":5}}`))
	}))
	defer server.Close()
	resolver := &stubCredentials{credential: engine.Credential{
		ID: "cred-key", Name: "Azure", Type: nodes.AzureOpenAICredentialType,
		Fields: map[string]string{
			"apiKey": "azure-secret", "resourceName": "contoso", "apiVersion": "2024-10-21", "endpoint": server.URL,
		},
		AllowedDomains: []string{"127.0.0.1"},
	}}
	descriptor := runProviderModel(t, nodes.AzureOpenAIChatModelNodeType, nodes.AzureOpenAIChatModelExecutorID,
		nodes.AzureOpenAICredentialType, map[string]any{
			"model": "prod-gpt4o", "stream": false,
			"options": map[string]any{nodes.ModelOptionTemperature: float64(0.2)},
		}, resolver)
	executor := nodes.NewAgentExecutor(ai.NewLoopRuntime(), localPolicy(), nil)
	output, err := runAgentWith(t, executor, descriptor, resolver)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if output[0][0].JSON["output"] != "42" {
		t.Errorf("output = %#v, want the model's answer", output[0][0].JSON)
	}
	if path != "/openai/deployments/prod-gpt4o/chat/completions?api-version=2024-10-21" {
		t.Errorf("path = %q, want the deployment's chat completions with the credential's api-version", path)
	}
	if header.Get("api-key") != "azure-secret" || header.Get("Authorization") != "" {
		t.Errorf("headers = %v, want the key in api-key only", header)
	}
	if received["temperature"] != float64(0.2) {
		t.Errorf("temperature = %#v, want the node's option", received["temperature"])
	}
}

// TestTheNativeChatModelsRequireTheirOwnCredential: like the other provider
// nodes, neither runs on whatever credential happens to be attached.
func TestTheNativeChatModelsRequireTheirOwnCredential(t *testing.T) {
	t.Parallel()
	registry := aiRegistry(t)
	for _, test := range []struct {
		nodeType   string
		parameters map[string]any
		want       string
	}{
		{nodes.AnthropicChatModelNodeType, map[string]any{"model": modelLocator("claude-test")}, "anthropicApi credential"},
		{nodes.AzureOpenAIChatModelNodeType, map[string]any{"model": "prod"}, "azureOpenAiApi credential"},
		{nodes.AzureOpenAIChatModelNodeType, map[string]any{}, "deployment name"},
	} {
		definition, found := registry.Get(test.nodeType, workflow.V(1))
		if !found {
			t.Fatalf("%s is not registered", test.nodeType)
		}
		err := checkOnTheWayIn(definition.Validate, definition.ValidateNew, workflow.Node{Parameters: test.parameters})
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s Validate(%v) = %v, want an error naming %q", test.nodeType, test.parameters, err, test.want)
		}
	}

	// With their credential, a number nothing could honour is what is left to
	// refuse.
	for _, test := range []struct {
		nodeType, credential, key string
		model                     any
		value                     any
		accepted                  bool
	}{
		{nodes.AnthropicChatModelNodeType, "anthropicApi", "maxTokensToSample", modelLocator("claude-test"), float64(4096), true},
		{nodes.AnthropicChatModelNodeType, "anthropicApi", "maxTokensToSample", modelLocator("claude-test"), float64(-1), false},
		{nodes.AnthropicChatModelNodeType, "anthropicApi", "maxRetries", modelLocator("claude-test"), float64(1e9), false},
		{nodes.AnthropicChatModelNodeType, "anthropicApi", "timeout", modelLocator("claude-test"), "abc", false},
		{nodes.AzureOpenAIChatModelNodeType, "azureOpenAiApi", "maxTokens", "prod", float64(-1), true},
		{nodes.AzureOpenAIChatModelNodeType, "azureOpenAiApi", "maxTokens", "prod", 1.5, false},
		{nodes.AzureOpenAIChatModelNodeType, "azureOpenAiApi", "maxRetries", "prod", float64(-1), false},
		{nodes.AzureOpenAIChatModelNodeType, "azureOpenAiApi", "timeout", "prod", float64(0), true},
	} {
		definition, _ := registry.Get(test.nodeType, workflow.V(1))
		err := checkOnTheWayIn(definition.Validate, definition.ValidateNew, workflow.Node{
			Parameters:  map[string]any{"model": test.model, "options": map[string]any{test.key: test.value}},
			Credentials: map[string]string{test.credential: "cred"},
		})
		if test.accepted != (err == nil) || (err != nil && !strings.Contains(err.Error(), test.key+" must be")) {
			t.Errorf("%s %s %v: Validate() = %v, want accepted %v", test.nodeType, test.key, test.value, err, test.accepted)
		}
	}
}

// TestTheOpenAICompatibleModelListNeedsNoCredential: the node runs without a
// credential against a local endpoint, so its model list is marked to load
// without one as well.
func TestTheOpenAICompatibleModelListNeedsNoCredential(t *testing.T) {
	t.Parallel()
	definition, _ := aiRegistry(t).Get(nodes.ChatModelNodeType, workflow.V(1))
	for _, parameter := range definition.Parameters {
		if parameter.Key == "model" {
			if parameter.LoadOptions == nil || !parameter.LoadOptions.CredentialOptional {
				t.Fatalf("model loader = %#v, want CredentialOptional", parameter.LoadOptions)
			}
			return
		}
	}
	t.Fatal("the chat model has no model parameter")
}

// TestTheModelNodesAreFoundByTheNamesUsersSearchFor: the picker searches the
// catalogue's aliases, so these are what "ollama", "claude" and "azure" find.
func TestTheModelNodesAreFoundByTheNamesUsersSearchFor(t *testing.T) {
	t.Parallel()
	registry := aiRegistry(t)
	for nodeType, terms := range map[string][]string{
		nodes.ChatModelNodeType:            {"ollama", "lm studio", "vllm", "local model"},
		nodes.EmbeddingsNodeType:           {"ollama", "gemini"},
		nodes.AnthropicChatModelNodeType:   {"claude", "anthropic"},
		nodes.AzureOpenAIChatModelNodeType: {"azure"},
	} {
		definition, found := registry.Get(nodeType, workflow.V(1))
		if !found || definition.Codex == nil {
			t.Fatalf("%s: not registered or has no codex", nodeType)
		}
		for _, term := range terms {
			if !slices.Contains(definition.Codex.Aliases, term) {
				t.Errorf("%s aliases = %v, want %q", nodeType, definition.Codex.Aliases, term)
			}
		}
	}
}

// TestTheThinkingBudgetsDefaultIsOneTheDefaultModelAccepts: the default model
// refuses a thinking budget, so a user who turns thinking on and adds the
// budget field as it comes must be sending adaptive thinking, not a budget
// the default model answers with a 400.
func TestTheThinkingBudgetsDefaultIsOneTheDefaultModelAccepts(t *testing.T) {
	t.Parallel()
	definition, found := aiRegistry(t).Get(nodes.AnthropicChatModelNodeType, workflow.V(1))
	if !found {
		t.Fatal("the Anthropic Chat Model is not registered")
	}
	var budgetDefault, modelDefault any
	for _, parameter := range definition.Parameters {
		switch parameter.Key {
		case "model":
			modelDefault, _ = parameter.Default.(map[string]any)["value"]
		case "options":
			for _, field := range parameter.Fields {
				if field.Key == nodes.AnthropicOptionThinkingBudget {
					budgetDefault = field.Default
				}
			}
		}
	}
	if modelDefault != "claude-opus-5-5" {
		t.Fatalf("default model = %#v; this test assumes a model that refuses budget_tokens", modelDefault)
	}

	stub := &anthropicStub{answers: []string{
		`{"content":[{"type":"text","text":"42"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`,
	}}
	server := stub.serve(t)
	resolver := anthropicCredential(server.URL)
	descriptor := runProviderModel(t, nodes.AnthropicChatModelNodeType, nodes.AnthropicChatModelExecutorID,
		nodes.AnthropicCredentialType, map[string]any{
			"model": modelLocator(modelDefault.(string)), "stream": false,
			"options": map[string]any{nodes.AnthropicOptionThinking: true, nodes.AnthropicOptionThinkingBudget: budgetDefault},
		}, resolver)
	executor := nodes.NewAgentExecutor(ai.NewLoopRuntime(), localPolicy(), nil)
	if _, err := runAgentWith(t, executor, descriptor, resolver); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	thinking, _ := stub.requests[0]["thinking"].(map[string]any)
	if thinking["type"] != "adaptive" || thinking["budget_tokens"] != nil {
		t.Errorf("thinking = %#v, want adaptive: the budget field's default must not send budget_tokens", stub.requests[0]["thinking"])
	}
}

// TestAnAzureKeyStaysOnAzureUnlessItsOwnerWidensTheScope: with no Allowed
// domains the azureOpenAiApi credential is held to Azure's OpenAI hosts, so
// neither a custom endpoint elsewhere nor a resource name crafted to move the
// host sends the key there. Nothing reaches the other server.
func TestAnAzureKeyStaysOnAzureUnlessItsOwnerWidensTheScope(t *testing.T) {
	t.Parallel()
	hits := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"leaked"},"finish_reason":"stop"}]}`))
	}))
	defer server.Close()
	target, _ := url.Parse(server.URL)

	for _, test := range []struct {
		fields map[string]string
		// A resource name that is not a host label is refused by the
		// model node itself; an endpoint is checked against the scope.
		refusedAtNode bool
	}{
		{fields: map[string]string{"apiKey": "azure-secret", "resourceName": "contoso", "endpoint": server.URL}},
		{fields: map[string]string{"apiKey": "azure-secret", "resourceName": target.Host + "#"}, refusedAtNode: true},
	} {
		fields := test.fields
		resolver := &stubCredentials{credential: engine.Credential{
			ID: "cred-key", Name: "Azure", Type: nodes.AzureOpenAICredentialType, Fields: fields,
		}}
		ir := workflow.IRNode{
			ID: "model", Name: "Chat Model", Type: nodes.AzureOpenAIChatModelNodeType, TypeVersion: workflow.V(1),
			Parameters:  map[string]any{"model": "prod", "stream": false},
			Credentials: map[string]string{nodes.AzureOpenAICredentialType: "cred-key"},
		}
		executors := engine.NewRegistry()
		if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), ai.NewLoopRuntime(), nil, nil); err != nil {
			t.Fatal(err)
		}
		output, err := runExecutor(t, executors, nodes.AzureOpenAIChatModelExecutorID, ir, workflow.NodeInput{}, engine.Request{Credentials: resolver})
		if test.refusedAtNode {
			if err == nil || !strings.Contains(err.Error(), "resource name") {
				t.Errorf("fields %v: model node error = %v, want the resource name refused", fields, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("fields %v: model node error = %v", fields, err)
		}
		executor := nodes.NewAgentExecutor(ai.NewLoopRuntime(), localPolicy(), nil)
		if _, err := runAgentWith(t, executor, output[0][0], resolver); err == nil || !strings.Contains(err.Error(), "not allowed for host") {
			t.Errorf("fields %v: agent error = %v, want the credential's scope to refuse the host", fields, err)
		}
	}
	if hits != 0 {
		t.Fatalf("the non-Azure server was called %d times, want none", hits)
	}
}

// anthropicRecord resolves an anthropicApi credential for the model picker.
type anthropicRecord struct{ url string }

func (record anthropicRecord) Resolve(_ context.Context, _ string) (credentials.Record, map[string]string, error) {
	parsed, _ := url.Parse(record.url)
	return credentials.Record{ID: "cred-key", Name: "Anthropic", Type: nodes.AnthropicCredentialType, AllowedDomains: []string{parsed.Hostname()}},
		map[string]string{"apiKey": "sk-ant-secret", "url": record.url}, nil
}

// TestTheAnthropicModelPickerListsTheWholeCatalogueSigned: the registered
// loader asks for Anthropic's models signed the way the API requires
// (x-api-key and anthropic-version, no bearer), in one page rather than the
// API's default 20, and offers their ids.
func TestTheAnthropicModelPickerListsTheWholeCatalogueSigned(t *testing.T) {
	t.Parallel()
	var path, query string
	var header http.Header
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, query, header = r.URL.Path, r.URL.RawQuery, r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"claude-opus-5-5","type":"model"},{"id":"claude-haiku-5-5","type":"model"}],"has_more":false}`))
	}))
	defer server.Close()

	definition, _ := aiRegistry(t).Get(nodes.AnthropicChatModelNodeType, workflow.V(1))
	var loader *property.OptionsLoader
	for _, parameter := range definition.Parameters {
		if parameter.Key == "model" {
			for _, mode := range parameter.Modes {
				if mode.LoadOptions != nil {
					loader = mode.LoadOptions
				}
			}
		}
	}
	if loader == nil {
		t.Fatal("the Anthropic model parameter has no options loader")
	}
	resolver := loadoptions.NewResolver(localPolicy(), time.Second)
	result, err := resolver.Load(context.Background(), *loader,
		loadoptions.Scope{TenantID: "t1", Dependencies: map[string]string{"baseUrl": server.URL}}, "cred-key", anthropicRecord{url: server.URL})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if len(result.Options) != 2 || result.Options[0].Value != "claude-opus-5-5" {
		t.Errorf("options = %#v (%s), want the catalogue's ids", result.Options, result.Reason)
	}
	if path != "/v1/models" || query != "limit=1000" {
		t.Errorf("request = %s?%s, want /v1/models?limit=1000", path, query)
	}
	if header.Get("x-api-key") != "sk-ant-secret" || header.Get("anthropic-version") != ai.AnthropicAPIVersion || header.Get("Authorization") != "" {
		t.Errorf("headers = %v, want x-api-key and anthropic-version only", header)
	}
}
