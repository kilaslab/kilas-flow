package nodes_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// huggingFaceStub stands in for the router or a dedicated endpoint: it
// answers each request with the next canned response and records what it was
// sent.
type huggingFaceStub struct {
	mu        sync.Mutex
	bodies    []map[string]any
	paths     []string
	auth      []string
	responses []func(http.ResponseWriter)
}

func (stub *huggingFaceStub) serve(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		decoded := map[string]any{}
		_ = json.Unmarshal(body, &decoded)
		stub.mu.Lock()
		turn := len(stub.bodies)
		stub.bodies = append(stub.bodies, decoded)
		stub.paths = append(stub.paths, r.URL.Path)
		stub.auth = append(stub.auth, r.Header.Get("Authorization"))
		respond := stub.responses[min(turn, len(stub.responses)-1)]
		stub.mu.Unlock()
		respond(w)
	}))
	t.Cleanup(server.Close)
	return server
}

func hfChatAnswer(text string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":%q},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":1,"total_tokens":6}}`, text)
	}
}

func hfChatRefusal(status int, body string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

// huggingFaceCredential is a huggingFaceApi credential whose owner added the
// stub's host to Allowed domains, as a dedicated endpoint needs.
func huggingFaceCredential(domains ...string) *stubCredentials {
	return &stubCredentials{credential: engine.Credential{
		ID: "cred-key", Name: "Hugging Face", Type: nodes.HuggingFaceCredentialType,
		Fields: map[string]string{"apiKey": "hf_secret_token"}, AllowedDomains: domains,
	}}
}

func huggingFaceModel(t *testing.T, endpoint string, options map[string]any, stream bool, resolver *stubCredentials) workflow.Item {
	t.Helper()
	merged := map[string]any{nodes.HuggingFaceOptionEndpointURL: endpoint}
	for key, value := range options {
		merged[key] = value
	}
	return runProviderModel(t, nodes.HuggingFaceInferenceModelNodeType, nodes.HuggingFaceInferenceModelExecutorID,
		nodes.HuggingFaceCredentialType, map[string]any{
			"model": "Qwen/Qwen2.5-7B-Instruct:together", "stream": stream, "options": merged,
		}, resolver)
}

// The agent calls the endpoint's /v1/chat/completions with the token as a
// bearer token and the node's options under the OpenAI names; Top K is not
// among them, and the descriptor carries no token.
func TestTheHuggingFaceModelRunsAnAgentOverChatCompletions(t *testing.T) {
	t.Parallel()
	stub := &huggingFaceStub{responses: []func(http.ResponseWriter){hfChatAnswer("42")}}
	server := stub.serve(t)
	resolver := huggingFaceCredential("127.0.0.1")
	descriptor := huggingFaceModel(t, server.URL+"/", map[string]any{
		nodes.ModelOptionMaxTokens: float64(64), nodes.ModelOptionTemperature: float64(0),
		nodes.ModelOptionTopP: float64(0.9), nodes.ModelOptionFrequencyPenalty: float64(0.5),
		nodes.ModelOptionPresencePenalty: float64(-0.5),
	}, false, resolver)
	if encoded, _ := json.Marshal(descriptor); strings.Contains(string(encoded), "hf_secret_token") {
		t.Fatal("the descriptor carries the token")
	}

	executor := nodes.NewAgentExecutor(ai.NewLoopRuntime(), localPolicy(), nil)
	output, err := runAgentWith(t, executor, descriptor, resolver)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if output[0][0].JSON["output"] != "42" {
		t.Errorf("output = %#v, want the model's answer", output[0][0].JSON)
	}
	if len(stub.bodies) != 1 || stub.paths[0] != "/v1/chat/completions" {
		t.Fatalf("paths = %v, want one call to /v1/chat/completions", stub.paths)
	}
	if stub.auth[0] != "Bearer hf_secret_token" {
		t.Errorf("Authorization = %q, want the token as a bearer token", stub.auth[0])
	}
	body := stub.bodies[0]
	for key, want := range map[string]any{
		"model": "Qwen/Qwen2.5-7B-Instruct:together", "max_tokens": float64(64), "temperature": float64(0),
		"top_p": float64(0.9), "frequency_penalty": float64(0.5), "presence_penalty": float64(-0.5),
	} {
		if body[key] != want {
			t.Errorf("request %s = %#v, want %#v", key, body[key], want)
		}
	}
	if _, sent := body["top_k"]; sent {
		t.Error("top_k reached the chat completions API")
	}
	if messages, _ := body["messages"].([]any); len(messages) == 0 {
		t.Errorf("messages = %#v, want the prompt as chat messages", body["messages"])
	}
}

// A node that names no endpoint goes to the router, through the one constant.
func TestTheHuggingFaceModelCallsTheRouterByDefault(t *testing.T) {
	t.Parallel()
	descriptor := runProviderModel(t, nodes.HuggingFaceInferenceModelNodeType, nodes.HuggingFaceInferenceModelExecutorID,
		nodes.HuggingFaceCredentialType, map[string]any{"model": "meta-llama/Llama-3.1-8B-Instruct"}, huggingFaceCredential())
	model, _ := descriptor.JSON["$ai"].(map[string]any)
	if model["baseUrl"] != nodes.HuggingFaceInferenceBaseURL || nodes.HuggingFaceInferenceBaseURL != "https://router.huggingface.co/v1" {
		t.Fatalf("baseUrl = %#v, want the router's OpenAI-compatible API", model["baseUrl"])
	}
	if model["stream"] != true {
		t.Errorf("stream = %#v, want the definition's default, on", model["stream"])
	}
	// The router is within the credential's default scope.
	record := credentials.Record{Type: nodes.HuggingFaceCredentialType, Fields: map[string]string{"apiKey": "hf"}}
	if !record.AllowsHost("router.huggingface.co") {
		t.Error("the default scope does not admit router.huggingface.co")
	}
}

// Streaming goes through the shared OpenAI-compatible SSE path.
func TestTheHuggingFaceModelStreams(t *testing.T) {
	t.Parallel()
	stub := &huggingFaceStub{responses: []func(http.ResponseWriter){func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, token := range []string{"4", "2"} {
			_, _ = fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", token)
		}
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":2,\"total_tokens\":5}}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}}}
	server := stub.serve(t)
	resolver := huggingFaceCredential("127.0.0.1")
	descriptor := huggingFaceModel(t, server.URL+"/v1", nil, true, resolver)
	executor := nodes.NewAgentExecutor(ai.NewLoopRuntime(), localPolicy(), nil)
	output, err := runAgentWith(t, executor, descriptor, resolver)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if output[0][0].JSON["output"] != "42" {
		t.Errorf("output = %#v, want the streamed answer", output[0][0].JSON)
	}
	if stub.bodies[0]["stream"] != true || stub.paths[0] != "/v1/chat/completions" {
		t.Errorf("request = %#v at %v, want a streamed call to /v1/chat/completions", stub.bodies[0], stub.paths)
	}
}

// A 429 is waited out and sent again; one that persists past Max Retries,
// and a refusal such as a 400 for a model no provider serves, fail the run
// with the status and without the token.
func TestTheHuggingFaceModelRetriesARateLimitAndReportsRefusals(t *testing.T) {
	t.Parallel()
	t.Run("429 then an answer", func(t *testing.T) {
		t.Parallel()
		stub := &huggingFaceStub{responses: []func(http.ResponseWriter){
			hfChatRefusal(http.StatusTooManyRequests, `{"error":"rate limited"}`), hfChatAnswer("ok"),
		}}
		server := stub.serve(t)
		resolver := huggingFaceCredential("127.0.0.1")
		descriptor := huggingFaceModel(t, server.URL, map[string]any{nodes.ModelOptionMaxRetries: float64(1)}, false, resolver)
		output, err := runAgentWith(t, nodes.NewAgentExecutor(ai.NewLoopRuntime(), localPolicy(), nil), descriptor, resolver)
		if err != nil {
			t.Fatalf("Execute() error = %v", err)
		}
		if output[0][0].JSON["output"] != "ok" || len(stub.bodies) != 2 {
			t.Errorf("output = %#v after %d calls, want the retry's answer after two", output[0][0].JSON, len(stub.bodies))
		}
	})
	for _, test := range []struct {
		name   string
		status int
		body   string
		calls  int
	}{
		{"429 past max retries", http.StatusTooManyRequests, `{"error":"rate limited"}`, 1},
		{"a model no provider serves", http.StatusBadRequest,
			`{"error":{"message":"The requested model 'x' is not supported by any provider you have enabled.","type":"invalid_request_error"}}`, 1},
		{"a bad token", http.StatusUnauthorized, `{"error":"Invalid credentials in Authorization header"}`, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			stub := &huggingFaceStub{responses: []func(http.ResponseWriter){hfChatRefusal(test.status, test.body)}}
			server := stub.serve(t)
			resolver := huggingFaceCredential("127.0.0.1")
			descriptor := huggingFaceModel(t, server.URL, map[string]any{nodes.ModelOptionMaxRetries: float64(0)}, false, resolver)
			_, err := runAgentWith(t, nodes.NewAgentExecutor(ai.NewLoopRuntime(), localPolicy(), nil), descriptor, resolver)
			if err == nil || !strings.Contains(err.Error(), fmt.Sprint(test.status)) {
				t.Fatalf("Execute() error = %v, want the status %d named", err, test.status)
			}
			if strings.Contains(err.Error(), "hf_secret_token") {
				t.Errorf("error %q carries the token", err)
			}
			if len(stub.bodies) != test.calls {
				t.Errorf("calls = %d, want %d", len(stub.bodies), test.calls)
			}
		})
	}
}

// A custom endpoint off Hugging Face's hosts is refused before the token
// leaves, unless the credential's owner added the host to Allowed domains.
func TestAHuggingFaceTokenStaysOnHuggingFaceUnlessItsOwnerWidensTheScope(t *testing.T) {
	t.Parallel()
	stub := &huggingFaceStub{responses: []func(http.ResponseWriter){hfChatAnswer("leaked")}}
	server := stub.serve(t)
	resolver := huggingFaceCredential()
	descriptor := huggingFaceModel(t, server.URL, nil, false, resolver)
	_, err := runAgentWith(t, nodes.NewAgentExecutor(ai.NewLoopRuntime(), localPolicy(), nil), descriptor, resolver)
	if err == nil || !strings.Contains(err.Error(), "not allowed for host") {
		t.Fatalf("Execute() error = %v, want the credential's scope to refuse the endpoint", err)
	}
	if len(stub.bodies) != 0 {
		t.Fatal("the token was sent outside its scope")
	}
}

// The model feeds a chain as well as an agent.
func TestTheHuggingFaceModelFeedsABasicLLMChain(t *testing.T) {
	t.Parallel()
	stub := &huggingFaceStub{responses: []func(http.ResponseWriter){hfChatAnswer("summary")}}
	server := stub.serve(t)
	resolver := huggingFaceCredential("127.0.0.1")
	descriptor := huggingFaceModel(t, server.URL, nil, false, resolver)
	output, err := runChainNode(t, map[string]any{"promptType": "define", "text": "Summarise this."},
		workflow.NodeInput{"main": {{JSON: map[string]any{}}}, "model": {descriptor}}, resolver, nil)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(stub.bodies) != 1 || stub.paths[0] != "/v1/chat/completions" {
		t.Fatalf("paths = %v, want one chat completion", stub.paths)
	}
	if text, _ := output[0][0].JSON["text"].(string); text != "summary" {
		t.Errorf("output = %#v, want the model's answer", output[0][0].JSON)
	}
}

// The node refuses what it cannot run before a run starts.
func TestTheHuggingFaceModelValidates(t *testing.T) {
	t.Parallel()
	definition, found := aiRegistry(t).Get(nodes.HuggingFaceInferenceModelNodeType, workflow.V(1))
	if !found {
		t.Fatal("the Hugging Face Inference Model is not registered")
	}
	withCredential := map[string]string{nodes.HuggingFaceCredentialType: "cred"}
	for _, test := range []struct {
		parameters  map[string]any
		credentials map[string]string
		want        string
	}{
		{map[string]any{}, withCredential, "model is required"},
		{map[string]any{"model": "m"}, nil, "huggingFaceApi credential"},
		{map[string]any{"model": "m", "options": map[string]any{"endpointUrl": "ftp://example.com"}}, withCredential, "not an http or https URL"},
		{map[string]any{"model": "m", "options": map[string]any{"endpointUrl": "https://user:pw@example.com"}}, withCredential, "user name or password"},
		{map[string]any{"model": "m", "options": map[string]any{"maxTokens": float64(0)}}, withCredential, "maxTokens must be"},
		{map[string]any{"model": "m", "options": map[string]any{"maxRetries": float64(11)}}, withCredential, "maxRetries must be a whole number from 0 to 10"},
		{map[string]any{"model": "m", "options": map[string]any{"timeout": float64(-1)}}, withCredential, "timeout must be"},
	} {
		err := checkOnTheWayIn(definition.Validate, definition.ValidateNew, workflow.Node{Parameters: test.parameters, Credentials: test.credentials})
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("Validate(%v) = %v, want an error naming %q", test.parameters, err, test.want)
		}
	}
	if err := definition.Validate(workflow.Node{
		Parameters:  map[string]any{"model": "m", "options": map[string]any{"endpointUrl": "https://x.endpoints.huggingface.cloud"}},
		Credentials: withCredential,
	}); err != nil {
		t.Errorf("Validate() = %v for a dedicated endpoint", err)
	}
}
