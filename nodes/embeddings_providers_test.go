package nodes_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// embeddingsProvider answers /embeddings with one vector per input and
// records the Authorization header it was sent.
func embeddingsProvider(t *testing.T, authorization *string, path *string) (*httptest.Server, safehttp.Policy) {
	t.Helper()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*authorization = r.Header.Get("Authorization")
		*path = r.URL.Path
		var body struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		data := make([]map[string]any, len(body.Input))
		for index := range body.Input {
			data[index] = map[string]any{"embedding": []float64{0.5, float64(index)}, "index": index}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(provider.Close)
	target, _ := url.Parse(provider.URL)
	policy := safehttp.DefaultPolicy()
	policy.AllowedPrivateEndpoints = []string{target.Host}
	return provider, policy
}

// TestEmbeddingsRunAgainstALocalEndpointWithNoCredential is the Ollama case:
// the node validates without a credential, so it has to run without one, and
// no Authorization header is invented for it.
func TestEmbeddingsRunAgainstALocalEndpointWithNoCredential(t *testing.T) {
	t.Parallel()
	authorization, path := "unset", ""
	provider, policy := embeddingsProvider(t, &authorization, &path)
	executor := nodes.NewEmbeddingsExecutor(policy, availableVectorStub{})

	ir := vectorRequest(nodes.EmbeddingsNodeType, map[string]any{
		"model": "nomic-embed-text", "baseUrl": provider.URL + "/v1",
	}, nil)
	input := workflow.NodeInput{"main": {{JSON: map[string]any{"text": "hello"}}}}
	output, err := executor.Execute(context.Background(), ir, input, vectorTenantRequest(nil))
	if err != nil {
		t.Fatalf("Execute() error = %v, want a local endpoint embedded with no credential", err)
	}
	if authorization != "" {
		t.Errorf("Authorization = %q, want none sent", authorization)
	}
	if path != "/v1/embeddings" {
		t.Errorf("path = %q, want /v1/embeddings", path)
	}
	if embedding, _ := output[0][0].JSON["embedding"].([]float64); len(embedding) != 2 {
		t.Errorf("embedding = %#v, want the provider's vector", output[0][0].JSON["embedding"])
	}

	// The same holds for a Vector Store embedding through the descriptor.
	descriptor := output[1][0].JSON["$ai"].(map[string]any)
	if descriptor["credentialId"] != "" {
		t.Fatalf("descriptor credentialId = %#v, want none", descriptor["credentialId"])
	}
	vectors, err := executor.EmbedFromDescriptor(context.Background(), "Embeddings", descriptor, engine.Request{}, []string{"a", "b"})
	if err != nil || len(vectors) != 2 {
		t.Fatalf("EmbedFromDescriptor() = %d vectors, %v; want two with no credential", len(vectors), err)
	}
}

// TestEmbeddingsSignWithAGeminiKey: Gemini's key reaches its OpenAI-compatible
// embeddings endpoint as a bearer token, so the googleGeminiApi credential the
// chat side already uses serves embeddings too.
func TestEmbeddingsSignWithAGeminiKey(t *testing.T) {
	t.Parallel()
	authorization, path := "", ""
	provider, policy := embeddingsProvider(t, &authorization, &path)
	executor := nodes.NewEmbeddingsExecutor(policy, availableVectorStub{})

	resolver := &stubCredentials{credential: engine.Credential{
		ID: "cred-gemini", Name: "Gemini", Type: nodes.GoogleGeminiCredentialType,
		Fields: map[string]string{"apiKey": "AIza-secret"}, AllowedDomains: []string{"127.0.0.1"},
	}}
	ir := vectorRequest(nodes.EmbeddingsNodeType, map[string]any{
		"model": "text-embedding-004", "baseUrl": provider.URL + "/v1beta/openai",
	}, map[string]string{nodes.GoogleGeminiCredentialType: "cred-gemini"})
	input := workflow.NodeInput{"main": {{JSON: map[string]any{"text": "hello"}}}}
	if _, err := executor.Execute(context.Background(), ir, input, vectorTenantRequest(resolver)); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if authorization != "Bearer AIza-secret" {
		t.Errorf("Authorization = %q, want the Gemini key as a bearer token", authorization)
	}
	if path != "/v1beta/openai/embeddings" {
		t.Errorf("path = %q, want Gemini's OpenAI-compatible embeddings path", path)
	}

	definition, _ := aiRegistry(t).Get(nodes.EmbeddingsNodeType, workflow.V(1))
	accepted := false
	for _, requirement := range definition.Credentials {
		accepted = accepted || requirement.Type == nodes.GoogleGeminiCredentialType
		if requirement.Required {
			t.Errorf("credential %s is required, want every embeddings credential optional", requirement.Type)
		}
	}
	if !accepted {
		t.Error("the Embeddings node does not accept a googleGeminiApi credential")
	}
}

// TestEmbeddingsRefuseAChatOnlyKey: an Anthropic key signs a chat model, not
// a bearer-token embeddings call, so it is refused rather than sent.
func TestEmbeddingsRefuseAChatOnlyKey(t *testing.T) {
	t.Parallel()
	authorization, path := "", ""
	provider, policy := embeddingsProvider(t, &authorization, &path)
	executor := nodes.NewEmbeddingsExecutor(policy, availableVectorStub{})
	resolver := &stubCredentials{credential: engine.Credential{
		ID: "cred-ant", Name: "Anthropic", Type: nodes.AnthropicCredentialType,
		Fields: map[string]string{"apiKey": "sk-ant"}, AllowedDomains: []string{"127.0.0.1"},
	}}
	descriptor := map[string]any{"model": "m", "baseUrl": provider.URL, "credentialId": "cred-ant"}
	_, err := executor.EmbedFromDescriptor(context.Background(), "Embeddings", descriptor, engine.Request{Credentials: resolver}, []string{"a"})
	if err == nil || !strings.Contains(err.Error(), "no embeddings model can authenticate with") {
		t.Fatalf("EmbedFromDescriptor() error = %v, want the Anthropic key refused", err)
	}
	if path != "" {
		t.Error("the request was sent")
	}
}

// TestEmbeddingsAtAHostedProviderStillAskForItsKey: running without a
// credential is for an endpoint that authenticates nobody. OpenAI's own
// address never answers without a key, so the node says to attach one rather
// than relaying a 401.
func TestEmbeddingsAtAHostedProviderStillAskForItsKey(t *testing.T) {
	t.Parallel()
	executor := nodes.NewEmbeddingsExecutor(safehttp.DefaultPolicy(), availableVectorStub{})
	ir := vectorRequest(nodes.EmbeddingsNodeType, map[string]any{"model": "text-embedding-3-small"}, nil)
	input := workflow.NodeInput{"main": {{JSON: map[string]any{"text": "hello"}}}}
	_, err := executor.Execute(context.Background(), ir, input, vectorTenantRequest(nil))
	if err == nil || !strings.Contains(err.Error(), "api.openai.com needs a credential") {
		t.Fatalf("Execute() error = %v, want the missing key named", err)
	}
}

// TestEmbeddingsWithNoCredentialStillMeetTheOutboundPolicy: dropping the
// credential requirement must not open a way past the private-address guard.
// Under the deployment's default policy a credential-free call to a loopback
// Ollama is refused before anything is sent, on both the step and the
// descriptor path; only an operator's named endpoint opens it (the test above).
func TestEmbeddingsWithNoCredentialStillMeetTheOutboundPolicy(t *testing.T) {
	t.Parallel()
	hits := 0
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"data":[{"embedding":[1],"index":0}]}`))
	}))
	t.Cleanup(provider.Close)
	policy := safehttp.DefaultPolicy()
	if policy.AllowPrivateNetworks || len(policy.AllowedPrivateEndpoints) > 0 {
		t.Fatal("the default policy opens private addresses, which would make this test prove nothing")
	}
	executor := nodes.NewEmbeddingsExecutor(policy, availableVectorStub{})

	ir := vectorRequest(nodes.EmbeddingsNodeType, map[string]any{
		"model": "nomic-embed-text", "baseUrl": provider.URL + "/v1",
	}, nil)
	input := workflow.NodeInput{"main": {{JSON: map[string]any{"text": "hello"}}}}
	if _, err := executor.Execute(context.Background(), ir, input, vectorTenantRequest(nil)); err == nil {
		t.Fatal("Execute() reached a loopback endpoint with no credential under the default policy")
	}
	descriptor := map[string]any{"credentialId": "", "baseUrl": provider.URL + "/v1", "model": "nomic-embed-text"}
	if _, err := executor.EmbedFromDescriptor(context.Background(), "Embeddings", descriptor, engine.Request{}, []string{"a"}); err == nil {
		t.Fatal("EmbedFromDescriptor() reached a loopback endpoint with no credential under the default policy")
	}
	if hits != 0 {
		t.Fatalf("the loopback endpoint was called %d times, want none", hits)
	}
}
