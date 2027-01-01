package nodes_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// embeddingsRecorder answers an embeddings call and keeps what it was asked.
func embeddingsRecorder(t *testing.T, path *string, body *map[string]any) (string, safehttp.Policy) {
	t.Helper()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent, _ := io.ReadAll(r.Body)
		*path, *body = r.URL.Path, map[string]any{}
		_ = json.Unmarshal(sent, body)
		_, _ = io.WriteString(w, `{"data":[{"index":0,"embedding":[0.5,1]}]}`)
	}))
	t.Cleanup(provider.Close)
	target, _ := url.Parse(provider.URL)
	policy := safehttp.DefaultPolicy()
	policy.AllowedPrivateEndpoints = []string{target.Host}
	return provider.URL, policy
}

// A credential that holds a gateway's address sends the embeddings there, as it
// sends the chat models: the node's own address is OpenAI's until it is changed.
func TestEmbeddingsGoToTheAddressOfTheirCredential(t *testing.T) {
	t.Parallel()
	path, body := "", map[string]any{}
	address, policy := embeddingsRecorder(t, &path, &body)
	executor := nodes.NewEmbeddingsExecutor(policy, availableVectorStub{})
	resolver := &stubCredentials{credential: engine.Credential{
		ID: "c", Name: "Gateway", Type: nodes.OpenAICredentialType,
		Fields: map[string]string{"apiKey": "k", "url": address + "/gateway/v1"}, AllowedDomains: []string{"127.0.0.1"},
	}}
	for name, baseURL := range map[string]any{"unset": nil, "the default": nodes.DefaultEmbeddingsBaseURL} {
		path = ""
		ir := vectorRequest(nodes.EmbeddingsNodeType, map[string]any{"model": "m", "baseUrl": baseURL},
			map[string]string{nodes.OpenAICredentialType: "c"})
		output, err := executor.Execute(context.Background(), ir, workflow.NodeInput{"main": {{JSON: map[string]any{"text": "a"}}}}, vectorTenantRequest(resolver))
		if err != nil || path != "/gateway/v1/embeddings" {
			t.Fatalf("%s: sent to %q, %v; want the credential's address", name, path, err)
		}
		path = ""
		descriptor := output[1][0].JSON["$ai"].(map[string]any)
		if _, err := executor.EmbedFromDescriptor(context.Background(), "E", descriptor, vectorTenantRequest(resolver), []string{"a"}); err != nil || path != "/gateway/v1/embeddings" {
			t.Fatalf("%s: a vector store's texts went to %q, %v; want the credential's address", name, path, err)
		}
	}

	ir := vectorRequest(nodes.EmbeddingsNodeType, map[string]any{"model": "m", "baseUrl": address + "/own/v1"},
		map[string]string{nodes.OpenAICredentialType: "c"})
	if _, err := executor.Execute(context.Background(), ir, workflow.NodeInput{"main": {{JSON: map[string]any{"text": "a"}}}}, vectorTenantRequest(resolver)); err != nil || path != "/own/v1/embeddings" {
		t.Errorf("sent to %q, %v; want the node's own address first", path, err)
	}
}

func TestEmbeddingsAskForTheSizeTheNodeNames(t *testing.T) {
	t.Parallel()
	path, body := "", map[string]any{}
	address, policy := embeddingsRecorder(t, &path, &body)
	executor := nodes.NewEmbeddingsExecutor(policy, availableVectorStub{})
	run := func(size any) error {
		parameters := map[string]any{"model": "m", "baseUrl": address + "/v1"}
		if size != nil {
			parameters[nodes.EmbeddingsDimensionsKey] = size
		}
		output, err := executor.Execute(context.Background(), vectorRequest(nodes.EmbeddingsNodeType, parameters, nil),
			workflow.NodeInput{"main": {{JSON: map[string]any{"text": "a"}}}}, vectorTenantRequest(nil))
		if err != nil {
			return err
		}
		sent := body["dimensions"]
		_, err = executor.EmbedFromDescriptor(context.Background(), "E", output[1][0].JSON["$ai"].(map[string]any), engine.Request{}, []string{"a"})
		if body["dimensions"] != sent {
			t.Errorf("a vector store asked for %v dimensions, the step for %v", body["dimensions"], sent)
		}
		return err
	}
	if err := run(float64(512)); err != nil || body["dimensions"] != float64(512) {
		t.Errorf("asked for %v dimensions, %v; want 512", body["dimensions"], err)
	}
	if err := run(nil); err != nil || body["dimensions"] != nil {
		t.Errorf("asked for %v dimensions, %v; want the model's own size", body["dimensions"], err)
	}
	if err := run(float64(0.5)); err == nil {
		t.Error("half a dimension was accepted")
	}
}
