package nodes_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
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

// An expression in an embeddings node is read, not sent as it is stored.
func TestEmbeddingsReadTheirExpressions(t *testing.T) {
	t.Parallel()
	path, body := "", map[string]any{}
	address, policy := embeddingsRecorder(t, &path, &body)
	executor := nodes.NewEmbeddingsExecutor(policy, availableVectorStub{})
	said := func(text string) map[string]any { return map[string]any{"mode": "expression", "value": text} }
	run := func(nodeMode string, model any) error {
		output, err := executor.Execute(t.Context(), vectorRequest(nodes.EmbeddingsNodeType,
			map[string]any{"mode": nodeMode, "model": model, "baseUrl": address + "/v1", "dimensions": said("{{ 128 * 2 }}")}, nil),
			workflow.NodeInput{"main": {{JSON: map[string]any{"text": "a", "model": "from-item"}}}}, vectorTenantRequest(nil))
		if err == nil && nodeMode != "" {
			_, err = executor.EmbedFromDescriptor(t.Context(), "Store", output[0][0].JSON["$ai"].(map[string]any), vectorTenantRequest(nil), []string{"a"})
		}
		return err
	}
	for nodeMode, model := range map[string]string{"": "{{ $json.model }}", nodes.EmbeddingsModeCluster: "{{ 'from-' + 'item' }}"} {
		body = nil
		if err := run(nodeMode, said(model)); err != nil || body["model"] != "from-item" || body["dimensions"] != float64(256) {
			t.Errorf("mode %q: asked for %v with %v dimensions, %v", nodeMode, body["model"], body["dimensions"], err)
		}
		if err := run(nodeMode, said("{{ $json.missing }}")); err == nil || !strings.Contains(err.Error(), "the expression in model gave nothing") {
			t.Errorf("mode %q: an empty model: %v", nodeMode, err)
		}
	}
	descriptor := providerDescriptor(t, nodes.MistralCloudEmbeddingsNodeType, map[string]any{
		"model": said("{{ 'mistral-' + 'embed' }}"), "options": map[string]any{"batchSize": said("{{ 7 }}")},
	}, map[string]string{nodes.MistralCloudCredentialType: "c"})
	if descriptor["model"] != "mistral-embed" || descriptor["batchSize"] != float64(7) {
		t.Errorf("descriptor = %v", descriptor)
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

// A request whose time ran out says how much it carried, and names only the
// settings its node has.
func TestAnEmbeddingsTimeoutNamesWhatToChange(t *testing.T) {
	t.Parallel()
	done := make(chan struct{})
	provider := newEmbeddingsServer(t, func(http.ResponseWriter, map[string]any) { <-done })
	t.Cleanup(func() { close(done) })
	azure := resolverFor(nodes.AzureOpenAICredentialType, map[string]string{"apiKey": "k", "resourceName": "contoso", "apiVersion": "2024-10-21"})
	mistral := resolverFor(nodes.MistralCloudCredentialType, map[string]string{"apiKey": "k"})
	for name, test := range map[string]struct {
		executor   *nodes.EmbeddingsExecutor
		descriptor map[string]any
		resolver   *stubCredentials
		texts      int
		want       string
		not        string
	}{
		"Embeddings": {
			nodes.NewEmbeddingsExecutor(provider.policy, availableVectorStub{}), map[string]any{"model": "m", "baseUrl": provider.server.URL},
			nil, 3, "3 texts within 50ms (raise the embeddings node's Timeout, or make the text splitter's Chunk size smaller)", "Batch size",
		},
		"Azure": {
			provider.executorAtRealAddress(), map[string]any{"provider": "azureOpenAi", "model": "m", "credentialId": "cred-1"},
			azure, 2, "2 texts within 50ms (lower the embeddings node's Batch size or raise the embeddings node's Timeout, or", "",
		},
		"Mistral, one question": {
			provider.executorAtRealAddress(), map[string]any{"provider": "mistralCloud", "model": "m", "credentialId": "cred-1"},
			mistral, 1, "one text within 50ms (lower the embeddings node's Batch size)", "Chunk size",
		},
	} {
		test.descriptor["timeout"] = float64(50)
		request := engine.Request{}
		if test.resolver != nil {
			request.Credentials = test.resolver
		}
		_, err := test.executor.EmbedFromDescriptor(t.Context(), "Store", test.descriptor, request, texts(test.texts))
		if err == nil || !strings.Contains(err.Error(), test.want) || (test.not != "" && strings.Contains(err.Error(), test.not)) {
			t.Errorf("%s: %v, want %q", name, err, test.want)
		}
	}
}

// A time limit or a size the run refuses, or replaces by its own, is refused
// where it is written. A version that is active already goes on as it did.
func TestEmbeddingsSettingsAreCheckedWhenSaved(t *testing.T) {
	t.Parallel()
	option := func(key string, value any) map[string]any {
		return map[string]any{"model": "m", "options": map[string]any{key: value}}
	}
	byType := map[string]node.Definition{nodes.EmbeddingsNodeType: nodes.EmbeddingsNode("")}
	for _, definition := range nodes.ProviderEmbeddingsNodes() {
		byType[definition.Type] = definition
	}
	for _, test := range []struct {
		nodeType   string
		parameters map[string]any
		want       string
	}{
		{nodes.EmbeddingsNodeType, map[string]any{"timeout": float64(0)}, "timeout must be a number of milliseconds above 0 and at most 600000, got 0"},
		{nodes.EmbeddingsNodeType, map[string]any{"timeout": float64(600001)}, "at most 600000"},
		{nodes.EmbeddingsNodeType, map[string]any{"timeout": "90000"}, ""},
		{nodes.EmbeddingsNodeType, map[string]any{}, ""},
		{nodes.AzureOpenAIEmbeddingsNodeType, option("timeout", float64(0)), "timeout must be a number of seconds above 0 and at most 600"},
		{nodes.AzureOpenAIEmbeddingsNodeType, option("timeout", float64(-1)), ""},
		{nodes.AzureOpenAIEmbeddingsNodeType, option("dimensions", float64(-5)), "dimensions must be a whole number"},
		{nodes.AzureOpenAIEmbeddingsNodeType, option("batchSize", 2.5), "batch size must be a whole number"},
		{nodes.MistralCloudEmbeddingsNodeType, option("batchSize", float64(513)), "batch size 513 is above 512"},
		{nodes.MistralCloudEmbeddingsNodeType, option("batchSize", map[string]any{"mode": "expression", "value": "{{ 3 }}"}), ""},
		{nodes.AWSBedrockEmbeddingsNodeType, option("timeout", float64(0)), ""},
		{nodes.AWSBedrockEmbeddingsNodeType, option("timeout", float64(-1)), "timeout must be a number of milliseconds"},
		{nodes.AWSBedrockEmbeddingsNodeType, option("maxRetries", float64(11)), "maxRetries must be a whole number from 0 to 10"},
	} {
		err := byType[test.nodeType].ValidateNew(workflow.Node{Parameters: test.parameters})
		if (test.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), test.want)) {
			t.Errorf("%s %v: %v, want %q", test.nodeType, test.parameters, err, test.want)
		}
	}
}
