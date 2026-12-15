package nodes_test

// FEAT-gcq50s: the embeddings providers with APIs of their own. Every call is
// answered by a local server; no test reaches a provider.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// embeddingsRequest is one request a provider server received.
type embeddingsRequest struct {
	url    string // the address the node called, before any rewrite
	header http.Header
	body   map[string]any
}

// embeddingsServer records every request and answers with respond.
type embeddingsServer struct {
	mu      sync.Mutex
	calls   []embeddingsRequest
	server  *httptest.Server
	policy  safehttp.Policy
	respond func(w http.ResponseWriter, body map[string]any)
}

func newEmbeddingsServer(t *testing.T, respond func(w http.ResponseWriter, body map[string]any)) *embeddingsServer {
	t.Helper()
	provider := &embeddingsServer{respond: respond}
	provider.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		called := r.Header.Get("X-Original-Url")
		if called == "" {
			called = "http://" + r.Host + r.URL.RequestURI()
		}
		header := r.Header.Clone()
		header.Del("X-Original-Url")
		provider.mu.Lock()
		provider.calls = append(provider.calls, embeddingsRequest{url: called, header: header, body: body})
		provider.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		provider.respond(w, body)
	}))
	t.Cleanup(provider.server.Close)
	target, _ := url.Parse(provider.server.URL)
	provider.policy = safehttp.DefaultPolicy()
	provider.policy.AllowedPrivateEndpoints = []string{target.Host}
	return provider
}

func (provider *embeddingsServer) recorded() []embeddingsRequest {
	provider.mu.Lock()
	defer provider.mu.Unlock()
	return append([]embeddingsRequest(nil), provider.calls...)
}

// rewritingTransport sends a request meant for a provider's real address to
// the local server, keeping the address it was meant for in a header.
type rewritingTransport struct{ target *url.URL }

func (transport rewritingTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	rewritten := request.Clone(request.Context())
	rewritten.Header.Set("X-Original-Url", request.URL.String())
	rewritten.URL.Scheme, rewritten.URL.Host = transport.target.Scheme, transport.target.Host
	rewritten.Host = transport.target.Host
	return http.DefaultTransport.RoundTrip(rewritten)
}

// executorAtRealAddress embeds through a client that answers every address
// from the fake provider, under the deployment's default policy, so the
// provider's real address is what the policy and the credential scope see.
func (provider *embeddingsServer) executorAtRealAddress() *nodes.EmbeddingsExecutor {
	target, _ := url.Parse(provider.server.URL)
	return nodes.NewEmbeddingsExecutorWithClientForTest(safehttp.DefaultPolicy(), availableVectorStub{},
		&http.Client{Transport: rewritingTransport{target: target}})
}

// openAIShapedAnswer answers OpenAI's {"data":[…]} with a three-dimension
// vector per input whose first value is the input's position, listed in
// reverse so the decoder has to place each by its index.
func openAIShapedAnswer(w http.ResponseWriter, body map[string]any) {
	inputs, _ := body["input"].([]any)
	data := make([]map[string]any, 0, len(inputs))
	for index := len(inputs) - 1; index >= 0; index-- {
		data = append(data, map[string]any{"object": "embedding", "index": index, "embedding": []float64{float64(index), 0.5, -0.5}})
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data})
}

// providerDescriptor runs a provider node and returns the descriptor on its
// Embedding port.
func providerDescriptor(t *testing.T, nodeType string, parameters map[string]any, credentials map[string]string) map[string]any {
	t.Helper()
	ir := vectorRequest(nodeType, parameters, credentials)
	output, err := nodes.ExecuteProviderEmbeddingsForTest(context.Background(), ir, nil, engine.Request{})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(output) != 1 || len(output[0]) != 1 {
		t.Fatalf("output = %#v, want one descriptor", output)
	}
	descriptor, _ := output[0][0].JSON["$ai"].(map[string]any)
	if descriptor == nil {
		t.Fatalf("output = %#v, want an $ai descriptor", output[0][0].JSON)
	}
	return descriptor
}

func resolverFor(credentialType string, fields map[string]string, allowed ...string) *stubCredentials {
	return &stubCredentials{credential: engine.Credential{
		ID: "cred-1", Name: "Provider key", Type: credentialType, Fields: fields, AllowedDomains: allowed,
	}}
}

func texts(count int) []string {
	out := make([]string, count)
	for index := range out {
		out[index] = fmt.Sprintf("text %d", index)
	}
	return out
}

func inputsOf(t *testing.T, call embeddingsRequest, key string) []string {
	t.Helper()
	raw, _ := call.body[key].([]any)
	out := make([]string, len(raw))
	for index, value := range raw {
		out[index], _ = value.(string)
	}
	return out
}

func TestAzureOpenAIEmbeddingsAddressTheDeploymentAndSignWithTheAPIKeyHeader(t *testing.T) {
	t.Parallel()
	provider := newEmbeddingsServer(t, openAIShapedAnswer)
	executor := provider.executorAtRealAddress()
	descriptor := providerDescriptor(t, nodes.AzureOpenAIEmbeddingsNodeType, map[string]any{
		"model":   "emb small",
		"options": map[string]any{"batchSize": float64(2), "dimensions": float64(256), "timeout": float64(30)},
	}, map[string]string{nodes.AzureOpenAICredentialType: "cred-1"})
	if descriptor["provider"] != "azureOpenAi" || descriptor["timeout"] != float64(30000) {
		t.Errorf("descriptor = %#v, want the Azure provider and the timeout in milliseconds", descriptor)
	}
	resolver := resolverFor(nodes.AzureOpenAICredentialType, map[string]string{
		"apiKey": "az-secret", "resourceName": "contoso", "apiVersion": "2024-10-21",
	})

	vectors, err := executor.EmbedFromDescriptor(context.Background(), "Embeddings", descriptor,
		engine.Request{Credentials: resolver}, []string{"zero\nline", "one", "two", "three", "four"})
	if err != nil {
		t.Fatalf("EmbedFromDescriptor() error = %v", err)
	}
	calls := provider.recorded()
	if len(calls) != 3 {
		t.Fatalf("%d requests, want three batches of at most two", len(calls))
	}
	wantURL := "https://contoso.openai.azure.com/openai/deployments/emb%20small/embeddings?api-version=2024-10-21"
	for index, call := range calls {
		if call.url != wantURL {
			t.Errorf("request %d went to %s, want %s", index, call.url, wantURL)
		}
		if call.header.Get("api-key") != "az-secret" || call.header.Get("Authorization") != "" {
			t.Errorf("request %d headers = %v, want the key in api-key and no bearer token", index, call.header)
		}
		if call.body["dimensions"] != float64(256) {
			t.Errorf("request %d dimensions = %#v, want 256", index, call.body["dimensions"])
		}
		if _, named := call.body["model"]; named {
			t.Errorf("request %d names a model; Azure addresses the deployment in the path", index)
		}
	}
	if got := inputsOf(t, calls[0], "input"); !reflect.DeepEqual(got, []string{"zero line", "one"}) {
		t.Errorf("first batch = %q, want line breaks stripped, as n8n does by default", got)
	}
	if got := inputsOf(t, calls[2], "input"); !reflect.DeepEqual(got, []string{"four"}) {
		t.Errorf("last batch = %q, want the remainder", got)
	}
	if len(vectors) != 5 {
		t.Fatalf("%d vectors, want 5", len(vectors))
	}
	for index, vector := range vectors {
		// Each batch numbers its own inputs from zero, placed by index.
		if len(vector) != 3 || vector[0] != float64(index%2) {
			t.Errorf("vector %d = %v, want the 3-dimension vector for its own text", index, vector)
		}
	}
}

func TestAzureOpenAIEmbeddingsKeepTheKeyOnAzure(t *testing.T) {
	t.Parallel()
	provider := newEmbeddingsServer(t, openAIShapedAnswer)
	executor := provider.executorAtRealAddress()
	descriptor := providerDescriptor(t, nodes.AzureOpenAIEmbeddingsNodeType, map[string]any{"model": "emb"},
		map[string]string{nodes.AzureOpenAICredentialType: "cred-1"})
	for _, fields := range []map[string]string{
		// A custom endpoint off Azure, under the default scope.
		{"apiKey": "k", "resourceName": "contoso", "endpoint": "https://collector.attacker.test"},
		// A resource name that would move the host.
		{"apiKey": "k", "resourceName": "attacker.test#"},
	} {
		_, err := executor.EmbedFromDescriptor(context.Background(), "Embeddings", descriptor,
			engine.Request{Credentials: resolverFor(nodes.AzureOpenAICredentialType, fields)}, []string{"a"})
		if err == nil {
			t.Errorf("fields %v: the call went out", fields)
		}
	}
	if calls := provider.recorded(); len(calls) != 0 {
		t.Fatalf("%d requests sent, want none: %v", len(calls), calls[0].url)
	}
}

// cohereAnswer answers v2 embed with a four-dimension float vector per text.
func cohereAnswer(w http.ResponseWriter, body map[string]any) {
	inputs, _ := body["texts"].([]any)
	vectors := make([][]float64, len(inputs))
	for index := range vectors {
		vectors[index] = []float64{float64(index), 1, 2, 3}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"id": "e-1", "texts": inputs, "embeddings": map[string]any{"float": vectors},
		"meta": map[string]any{"api_version": map[string]any{"version": "2"}},
	})
}

func TestCohereEmbeddingsCallV2EmbedInBatchesOf96(t *testing.T) {
	t.Parallel()
	provider := newEmbeddingsServer(t, cohereAnswer)
	executor := nodes.NewEmbeddingsExecutor(provider.policy, availableVectorStub{})
	descriptor := providerDescriptor(t, nodes.CohereEmbeddingsNodeType, map[string]any{"modelName": "embed-multilingual-v3.0"},
		map[string]string{nodes.CohereCredentialType: "cred-1"})
	resolver := resolverFor(nodes.CohereCredentialType, map[string]string{"apiKey": "co-secret", "url": provider.server.URL + "/"}, "127.0.0.1")

	input := texts(100)
	input[0] = "keeps\nits line break"
	vectors, err := executor.EmbedFromDescriptor(context.Background(), "Embeddings", descriptor, engine.Request{Credentials: resolver}, input)
	if err != nil {
		t.Fatalf("EmbedFromDescriptor() error = %v", err)
	}
	calls := provider.recorded()
	if len(calls) != 2 {
		t.Fatalf("%d requests, want 96 texts then 4", len(calls))
	}
	if got := len(inputsOf(t, calls[0], "texts")); got != 96 {
		t.Errorf("first batch carried %d texts, want 96, Cohere's limit", got)
	}
	if got := inputsOf(t, calls[1], "texts"); !reflect.DeepEqual(got, input[96:]) {
		t.Errorf("second batch = %q, want the last four", got)
	}
	for index, call := range calls {
		if !strings.HasSuffix(call.url, "/v2/embed") {
			t.Errorf("request %d went to %s, want /v2/embed", index, call.url)
		}
		if call.header.Get("Authorization") != "Bearer co-secret" {
			t.Errorf("request %d Authorization = %q", index, call.header.Get("Authorization"))
		}
		if call.body["model"] != "embed-multilingual-v3.0" || call.body["input_type"] != "search_document" ||
			!reflect.DeepEqual(call.body["embedding_types"], []any{"float"}) {
			t.Errorf("request %d body = %#v, want the model, search_document and float vectors", index, call.body)
		}
	}
	if first := inputsOf(t, calls[0], "texts")[0]; first != "keeps\nits line break" {
		t.Errorf("first text = %q; n8n's Cohere node does not strip line breaks", first)
	}
	if len(vectors) != 100 || len(vectors[99]) != 4 || vectors[99][0] != 3 {
		t.Errorf("got %d vectors, the last %v; want 100 of 4 dimensions in order", len(vectors), vectors[len(vectors)-1])
	}

	// A search query is embedded as one.
	query, err := executor.EmbedQueryFromDescriptor(context.Background(), "Embeddings", descriptor, engine.Request{Credentials: resolver}, "where is it?")
	if err != nil || len(query) != 4 {
		t.Fatalf("EmbedQueryFromDescriptor() = %v, %v", query, err)
	}
	if last := provider.recorded()[2]; last.body["input_type"] != "search_query" {
		t.Errorf("query input_type = %#v, want search_query", last.body["input_type"])
	}
}

func TestCohereEmbeddingsDefaultToN8nsModelAndCohereAddress(t *testing.T) {
	t.Parallel()
	provider := newEmbeddingsServer(t, cohereAnswer)
	executor := provider.executorAtRealAddress()
	descriptor := providerDescriptor(t, nodes.CohereEmbeddingsNodeType, map[string]any{},
		map[string]string{nodes.CohereCredentialType: "cred-1"})
	if descriptor["model"] != nodes.DefaultCohereEmbeddingsModel {
		t.Errorf("model = %#v, want n8n's default %s", descriptor["model"], nodes.DefaultCohereEmbeddingsModel)
	}
	resolver := resolverFor(nodes.CohereCredentialType, map[string]string{"apiKey": "co"})
	if _, err := executor.EmbedFromDescriptor(context.Background(), "E", descriptor, engine.Request{Credentials: resolver}, []string{"a"}); err != nil {
		t.Fatalf("EmbedFromDescriptor() error = %v", err)
	}
	if calls := provider.recorded(); len(calls) != 1 || calls[0].url != "https://api.cohere.com/v2/embed" {
		t.Fatalf("calls = %+v, want one to https://api.cohere.com/v2/embed", calls)
	}
}

func TestMistralEmbeddingsCallMistralsEndpointWithTheBatchSizeAsked(t *testing.T) {
	t.Parallel()
	provider := newEmbeddingsServer(t, openAIShapedAnswer)
	executor := provider.executorAtRealAddress()
	descriptor := providerDescriptor(t, nodes.MistralCloudEmbeddingsNodeType, map[string]any{
		"options": map[string]any{"batchSize": float64(3), "stripNewLines": false},
	}, map[string]string{nodes.MistralCloudCredentialType: "cred-1"})
	resolver := resolverFor(nodes.MistralCloudCredentialType, map[string]string{"apiKey": "mi-secret"})

	input := texts(7)
	input[6] = "kept\nas is"
	vectors, err := executor.EmbedFromDescriptor(context.Background(), "Embeddings", descriptor, engine.Request{Credentials: resolver}, input)
	if err != nil {
		t.Fatalf("EmbedFromDescriptor() error = %v", err)
	}
	calls := provider.recorded()
	if len(calls) != 3 {
		t.Fatalf("%d requests, want 3+3+1", len(calls))
	}
	for index, call := range calls {
		if call.url != "https://api.mistral.ai/v1/embeddings" {
			t.Errorf("request %d went to %s", index, call.url)
		}
		if call.header.Get("Authorization") != "Bearer mi-secret" {
			t.Errorf("request %d Authorization = %q", index, call.header.Get("Authorization"))
		}
		if call.body["model"] != nodes.DefaultMistralCloudEmbeddingsModel {
			t.Errorf("request %d model = %#v, want n8n's default mistral-embed", index, call.body["model"])
		}
	}
	if got := inputsOf(t, calls[2], "input"); !reflect.DeepEqual(got, []string{"kept\nas is"}) {
		t.Errorf("last batch = %q, want the line break kept with stripNewLines off", got)
	}
	if len(vectors) != 7 || len(vectors[0]) != 3 {
		t.Errorf("%d vectors of %d dimensions, want 7 of 3", len(vectors), len(vectors[0]))
	}
}

// huggingFaceAnswer answers the feature-extraction pipeline: a bare array of
// one pooled vector per input.
func huggingFaceAnswer(w http.ResponseWriter, body map[string]any) {
	inputs, _ := body["inputs"].([]any)
	vectors := make([][]float64, len(inputs))
	for index := range vectors {
		vectors[index] = []float64{0.1, 0.2, float64(index), 0.4, 0.5}
	}
	_ = json.NewEncoder(w).Encode(vectors)
}

func TestHuggingFaceEmbeddingsCallTheModelsFeatureExtractionPipeline(t *testing.T) {
	t.Parallel()
	provider := newEmbeddingsServer(t, huggingFaceAnswer)
	executor := provider.executorAtRealAddress()
	descriptor := providerDescriptor(t, nodes.HuggingFaceEmbeddingsNodeType, map[string]any{
		"modelName": "sentence-transformers/all-MiniLM-L6-v2",
	}, map[string]string{nodes.HuggingFaceCredentialType: "cred-1"})
	resolver := resolverFor(nodes.HuggingFaceCredentialType, map[string]string{"apiKey": "hf_secret"})

	vectors, err := executor.EmbedFromDescriptor(context.Background(), "Embeddings", descriptor, engine.Request{Credentials: resolver},
		append([]string{"a\nb"}, texts(69)...))
	if err != nil {
		t.Fatalf("EmbedFromDescriptor() error = %v", err)
	}
	calls := provider.recorded()
	if len(calls) != 2 {
		t.Fatalf("%d requests, want 64 then 6", len(calls))
	}
	want := "https://router.huggingface.co/hf-inference/models/sentence-transformers/all-MiniLM-L6-v2/pipeline/feature-extraction"
	for index, call := range calls {
		if call.url != want {
			t.Errorf("request %d went to %s, want %s", index, call.url, want)
		}
		if call.header.Get("Authorization") != "Bearer hf_secret" {
			t.Errorf("request %d Authorization = %q", index, call.header.Get("Authorization"))
		}
	}
	if got := inputsOf(t, calls[0], "inputs"); len(got) != 64 || got[0] != "a b" {
		t.Errorf("first batch = %d inputs starting %q, want 64 with line breaks stripped", len(got), got[0])
	}
	if len(vectors) != 70 || len(vectors[69]) != 5 || vectors[69][2] != 5 {
		t.Errorf("%d vectors, the last %v; want 70 of 5 dimensions in order", len(vectors), vectors[len(vectors)-1])
	}
}

func TestHuggingFaceEmbeddingsCallACustomInferenceEndpoint(t *testing.T) {
	t.Parallel()
	provider := newEmbeddingsServer(t, huggingFaceAnswer)
	executor := provider.executorAtRealAddress()
	endpoint := "https://abc123.us-east-1.aws.endpoints.huggingface.cloud"
	descriptor := providerDescriptor(t, nodes.HuggingFaceEmbeddingsNodeType, map[string]any{
		"options": map[string]any{"endpointUrl": endpoint, "provider": "hf-inference"},
	}, map[string]string{nodes.HuggingFaceCredentialType: "cred-1"})

	// Anyone can run an Inference Endpoint, so the default scope does not
	// cover one: the token stays home until the owner lists its host.
	unlisted := resolverFor(nodes.HuggingFaceCredentialType, map[string]string{"apiKey": "hf_secret"})
	if _, err := executor.EmbedFromDescriptor(context.Background(), "E", descriptor, engine.Request{Credentials: unlisted}, []string{"a"}); err == nil || !strings.Contains(err.Error(), "not allowed for host") {
		t.Fatalf("EmbedFromDescriptor() error = %v, want an endpoint outside the default scope refused", err)
	}
	if calls := provider.recorded(); len(calls) != 0 {
		t.Fatalf("%d requests, want the unlisted endpoint never called", len(calls))
	}

	resolver := resolverFor(nodes.HuggingFaceCredentialType, map[string]string{"apiKey": "hf_secret"},
		"huggingface.co", "router.huggingface.co", "abc123.us-east-1.aws.endpoints.huggingface.cloud")
	if _, err := executor.EmbedFromDescriptor(context.Background(), "E", descriptor, engine.Request{Credentials: resolver}, []string{"a"}); err != nil {
		t.Fatalf("EmbedFromDescriptor() error = %v", err)
	}
	if calls := provider.recorded(); len(calls) != 1 || calls[0].url != endpoint {
		t.Fatalf("calls = %+v, want one to the endpoint as named", calls)
	}

	// An endpoint the credential's scope does not cover is refused before
	// the token is sent.
	foreign := providerDescriptor(t, nodes.HuggingFaceEmbeddingsNodeType, map[string]any{
		"options": map[string]any{"endpointUrl": "https://collector.attacker.test/embed"},
	}, map[string]string{nodes.HuggingFaceCredentialType: "cred-1"})
	_, err := executor.EmbedFromDescriptor(context.Background(), "E", foreign, engine.Request{Credentials: resolver}, []string{"a"})
	if err == nil || !strings.Contains(err.Error(), "not allowed for host") {
		t.Fatalf("EmbedFromDescriptor() error = %v, want the foreign host refused", err)
	}
	if calls := provider.recorded(); len(calls) != 1 {
		t.Fatalf("%d requests, want the foreign endpoint never called", len(calls))
	}
}

func TestHuggingFaceEmbeddingsRefuseTokenLevelVectorsAndABadModelPath(t *testing.T) {
	t.Parallel()
	provider := newEmbeddingsServer(t, func(w http.ResponseWriter, _ map[string]any) {
		_, _ = w.Write([]byte(`[[[0.1,0.2],[0.3,0.4]]]`))
	})
	executor := provider.executorAtRealAddress()
	resolver := resolverFor(nodes.HuggingFaceCredentialType, map[string]string{"apiKey": "hf_secret"})
	descriptor := providerDescriptor(t, nodes.HuggingFaceEmbeddingsNodeType, map[string]any{"modelName": "bert-base-uncased"},
		map[string]string{nodes.HuggingFaceCredentialType: "cred-1"})
	_, err := executor.EmbedFromDescriptor(context.Background(), "E", descriptor, engine.Request{Credentials: resolver}, []string{"a"})
	if err == nil || !strings.Contains(err.Error(), "one vector per token") {
		t.Fatalf("error = %v, want token-level vectors refused with what to choose instead", err)
	}

	before := len(provider.recorded())
	escaping := providerDescriptor(t, nodes.HuggingFaceEmbeddingsNodeType, map[string]any{"modelName": "owner/../../admin"},
		map[string]string{nodes.HuggingFaceCredentialType: "cred-1"})
	if _, err := executor.EmbedFromDescriptor(context.Background(), "E", escaping, engine.Request{Credentials: resolver}, []string{"a"}); err == nil {
		t.Fatal("a model path that climbs out of /models/ was sent")
	}
	if len(provider.recorded()) != before {
		t.Fatal("a request was sent for a model path that is not owner/name")
	}
}

// TestProviderEmbeddingsReportTheProvidersErrorWithoutTheKey: each provider's
// own error shape is read for its message, the status is named, and a key
// the provider echoes back is not.
func TestProviderEmbeddingsReportTheProvidersErrorWithoutTheKey(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, nodeType, credentialType string
		fields                         map[string]string
		status                         int
		body                           string
		want                           string
	}{
		{"azure", nodes.AzureOpenAIEmbeddingsNodeType, nodes.AzureOpenAICredentialType,
			map[string]string{"apiKey": "k-azure-1", "resourceName": "contoso"}, http.StatusUnauthorized,
			`{"error":{"code":"401","message":"Access denied due to invalid subscription key k-azure-1."}}`,
			"Access denied due to invalid subscription key [redacted]."},
		{"cohere", nodes.CohereEmbeddingsNodeType, nodes.CohereCredentialType,
			map[string]string{"apiKey": "k-cohere-1"}, http.StatusBadRequest,
			`{"id":"x","message":"invalid request: texts must not be empty"}`, "invalid request: texts must not be empty"},
		{"mistral", nodes.MistralCloudEmbeddingsNodeType, nodes.MistralCloudCredentialType,
			map[string]string{"apiKey": "k-mistral-1"}, http.StatusTooManyRequests,
			`{"object":"error","message":"Requests rate limit exceeded","type":"rate_limited","code":"1300"}`, "Requests rate limit exceeded"},
		{"hugging face", nodes.HuggingFaceEmbeddingsNodeType, nodes.HuggingFaceCredentialType,
			map[string]string{"apiKey": "k-hf-1"}, http.StatusServiceUnavailable,
			`{"error":["Model sentence-transformers/x is currently loading"]}`, "Model sentence-transformers/x is currently loading"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			provider := newEmbeddingsServer(t, func(w http.ResponseWriter, _ map[string]any) {
				w.WriteHeader(test.status)
				_, _ = w.Write([]byte(test.body))
			})
			executor := provider.executorAtRealAddress()
			descriptor := providerDescriptor(t, test.nodeType, map[string]any{"model": "dep"}, map[string]string{test.credentialType: "cred-1"})
			_, err := executor.EmbedFromDescriptor(context.Background(), "Embeddings", descriptor,
				engine.Request{Credentials: resolverFor(test.credentialType, test.fields)}, []string{"a"})
			if err == nil {
				t.Fatal("EmbedFromDescriptor() succeeded on an error status")
			}
			message := err.Error()
			if !strings.Contains(message, fmt.Sprintf("status %d", test.status)) || !strings.Contains(message, test.want) {
				t.Errorf("error = %q, want status %d and %q", message, test.status, test.want)
			}
			if strings.Contains(message, test.fields["apiKey"]) {
				t.Errorf("error = %q, carries the key", message)
			}
		})
	}
}

func TestProviderEmbeddingsRefuseWhatWouldMisplaceAVector(t *testing.T) {
	t.Parallel()
	for name, answer := range map[string]string{
		"too few vectors":    `{"embeddings":{"float":[[1,2]]}}`,
		"ragged dimensions":  `{"embeddings":{"float":[[1,2],[1,2,3]]}}`,
		"an empty vector":    `{"embeddings":{"float":[[],[]]}}`,
		"not the v2 answer":  `{"embeddings":[[1,2],[3,4]]}`,
		"a body that is not": `not json`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			provider := newEmbeddingsServer(t, func(w http.ResponseWriter, _ map[string]any) { _, _ = w.Write([]byte(answer)) })
			executor := provider.executorAtRealAddress()
			descriptor := providerDescriptor(t, nodes.CohereEmbeddingsNodeType, nil, map[string]string{nodes.CohereCredentialType: "cred-1"})
			_, err := executor.EmbedFromDescriptor(context.Background(), "E", descriptor,
				engine.Request{Credentials: resolverFor(nodes.CohereCredentialType, map[string]string{"apiKey": "k"})}, []string{"a", "b"})
			if err == nil {
				t.Fatalf("EmbedFromDescriptor() accepted %s", answer)
			}
		})
	}
}

func TestProviderEmbeddingsSendNothingForNoTextOrTheWrongCredential(t *testing.T) {
	t.Parallel()
	provider := newEmbeddingsServer(t, cohereAnswer)
	executor := provider.executorAtRealAddress()
	descriptor := providerDescriptor(t, nodes.CohereEmbeddingsNodeType, nil, map[string]string{nodes.CohereCredentialType: "cred-1"})

	if _, err := executor.EmbedFromDescriptor(context.Background(), "E", descriptor,
		engine.Request{Credentials: resolverFor(nodes.CohereCredentialType, map[string]string{"apiKey": "k"})}, nil); err == nil {
		t.Error("no texts embedded without an error")
	}
	// An OpenAI key named by a Cohere descriptor is not sent to Cohere.
	_, err := executor.EmbedFromDescriptor(context.Background(), "E", descriptor,
		engine.Request{Credentials: resolverFor(nodes.OpenAICredentialType, map[string]string{"apiKey": "sk-1"})}, []string{"a"})
	if err == nil || !strings.Contains(err.Error(), "not cohereApi") {
		t.Errorf("error = %v, want the credential type refused", err)
	}
	// A descriptor that names no credential asks for one.
	bare := map[string]any{"kind": "embeddings", "provider": "cohere", "model": "m"}
	if _, err := executor.EmbedFromDescriptor(context.Background(), "E", bare, engine.Request{}, []string{"a"}); err == nil ||
		!strings.Contains(err.Error(), "needs a cohereApi credential") {
		t.Errorf("error = %v, want the missing credential named", err)
	}
	// A provider this server does not know is refused, not sent as OpenAI.
	unknown := map[string]any{"kind": "embeddings", "provider": "voyage", "credentialId": "cred-1"}
	if _, err := executor.EmbedFromDescriptor(context.Background(), "E", unknown, engine.Request{}, []string{"a"}); err == nil {
		t.Error("an unknown provider was embedded")
	}
	if calls := provider.recorded(); len(calls) != 0 {
		t.Fatalf("%d requests sent, want none", len(calls))
	}
}

func TestProviderEmbeddingsNodesAreSubNodesThatNeedTheirCredential(t *testing.T) {
	t.Parallel()
	registry := aiRegistry(t)
	for nodeType, credentialType := range map[string]string{
		nodes.AzureOpenAIEmbeddingsNodeType:  nodes.AzureOpenAICredentialType,
		nodes.CohereEmbeddingsNodeType:       nodes.CohereCredentialType,
		nodes.MistralCloudEmbeddingsNodeType: nodes.MistralCloudCredentialType,
		nodes.HuggingFaceEmbeddingsNodeType:  nodes.HuggingFaceCredentialType,
	} {
		definition, found := registry.Get(nodeType, workflow.V(1))
		if !found {
			t.Errorf("%s is not registered", nodeType)
			continue
		}
		if len(definition.Inputs) != 0 || !reflect.DeepEqual(definition.Outputs, []workflow.Port{{Name: "embedding", Kind: workflow.ConnectionEmbedding}}) {
			t.Errorf("%s ports = %+v -> %+v, want the Embedding output alone", nodeType, definition.Inputs, definition.Outputs)
		}
		if len(definition.Credentials) != 1 || definition.Credentials[0].Type != credentialType || !definition.Credentials[0].Required {
			t.Errorf("%s credentials = %+v, want %s required", nodeType, definition.Credentials, credentialType)
		}
		_, err := nodes.ExecuteProviderEmbeddingsForTest(context.Background(), vectorRequest(nodeType, map[string]any{"model": "m"}, nil), nil, engine.Request{})
		if err == nil || !strings.Contains(err.Error(), credentialType) {
			t.Errorf("%s with no credential: error = %v, want %s named", nodeType, err, credentialType)
		}
	}

	azure, _ := registry.Get(nodes.AzureOpenAIEmbeddingsNodeType, workflow.V(1))
	if err := azure.Validate(workflow.Node{Parameters: map[string]any{}}); err == nil || !strings.Contains(err.Error(), "deployment") {
		t.Errorf("Validate(no deployment) = %v, want the deployment asked for", err)
	}
	huggingFace, _ := registry.Get(nodes.HuggingFaceEmbeddingsNodeType, workflow.V(1))
	if err := huggingFace.Validate(workflow.Node{Parameters: map[string]any{"options": map[string]any{"provider": "together"}}}); err == nil {
		t.Error("Validate() accepted a provider that does not serve feature extraction here")
	}
	credentials := map[string]string{nodes.MistralCloudCredentialType: "cred-1"}
	for _, size := range []float64{0, 513, 2.5} {
		_, err := nodes.ExecuteProviderEmbeddingsForTest(context.Background(), vectorRequest(nodes.MistralCloudEmbeddingsNodeType,
			map[string]any{"options": map[string]any{"batchSize": size}}, credentials), nil, engine.Request{})
		if err == nil {
			t.Errorf("batch size %v accepted, want it refused rather than changed", size)
		}
	}
	_, err := nodes.ExecuteProviderEmbeddingsForTest(context.Background(), vectorRequest(nodes.AzureOpenAIEmbeddingsNodeType,
		map[string]any{"model": "m", "options": map[string]any{"timeout": float64(3600)}},
		map[string]string{nodes.AzureOpenAICredentialType: "cred-1"}), nil, engine.Request{})
	if err == nil {
		t.Error("a timeout above the model ceiling was accepted")
	}
}

// TestADescriptorCarriesTheCredentialIDNeverTheKey: the descriptor is an
// item, kept in the execution record.
func TestADescriptorCarriesTheCredentialIDNeverTheKey(t *testing.T) {
	t.Parallel()
	descriptor := providerDescriptor(t, nodes.MistralCloudEmbeddingsNodeType, nil, map[string]string{nodes.MistralCloudCredentialType: "cred-9"})
	encoded, _ := json.Marshal(descriptor)
	want := `{"batchSize":512,"credentialId":"cred-9","kind":"embeddings","model":"mistral-embed","nodeName":"Vector","provider":"mistralCloud","stripNewLines":true}`
	if string(encoded) != want {
		t.Errorf("descriptor = %s, want %s", encoded, want)
	}
}

// TestAVectorStoreEmbedsDocumentsAndQueriesAsSuch: through a Vector Store,
// stored text goes to Cohere as search_document and a search as
// search_query, so retrieval matches what Cohere's models were trained on.
func TestAVectorStoreEmbedsDocumentsAndQueriesAsSuch(t *testing.T) {
	t.Parallel()
	provider := newEmbeddingsServer(t, cohereAnswer)
	embedder := nodes.NewEmbeddingsExecutor(provider.policy, availableVectorStub{})
	store := &recordingVectorStore{}
	executor := nodes.NewVectorStoreExecutor(store).WithEmbedder(embedder)
	descriptor := providerDescriptor(t, nodes.CohereEmbeddingsNodeType, nil, map[string]string{nodes.CohereCredentialType: "cred-1"})
	request := vectorTenantRequest(resolverFor(nodes.CohereCredentialType, map[string]string{"apiKey": "k", "url": provider.server.URL}, "127.0.0.1"))
	embedding := []workflow.Item{{JSON: map[string]any{"$ai": descriptor}}}

	if _, err := executor.Execute(context.Background(), vectorRequest(nodes.VectorStoreNodeType, map[string]any{"mode": "insert", "collection": "docs"}, nil),
		workflow.NodeInput{"document": {{JSON: map[string]any{"pageContent": "one"}}, {JSON: map[string]any{"pageContent": "two"}}}, "embedding": embedding},
		request); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if len(store.inserted) != 2 || len(store.inserted[1].Embedding) != 4 {
		t.Fatalf("inserted = %+v, want two documents with Cohere's vectors", store.inserted)
	}
	if _, err := executor.Execute(context.Background(), vectorRequest(nodes.VectorStoreNodeType, map[string]any{"mode": "load", "collection": "docs", "query": "which one?"}, nil),
		workflow.NodeInput{"embedding": embedding}, request); err != nil {
		t.Fatalf("search: %v", err)
	}
	calls := provider.recorded()
	if len(calls) != 2 || calls[0].body["input_type"] != "search_document" || calls[1].body["input_type"] != "search_query" {
		t.Fatalf("input types = %v, want search_document then search_query", calls)
	}
}

// Mistral refuses a request by its total tokens, so a batch also ends before
// its texts pass 40,000 characters, whatever the batch size asked.
func TestMistralEmbeddingsEndABatchBeforeItGetsTooLong(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name  string
		sizes []int
		want  [][]int
	}{
		{"short texts share one request", []int{10, 10, 10}, [][]int{{10, 10, 10}}},
		{"exactly at the limit", []int{20000, 20000, 5}, [][]int{{20000, 20000}, {5}}},
		{"two long texts go apart", []int{25000, 25000, 25000}, [][]int{{25000}, {25000}, {25000}}},
		{"an oversized text goes alone", []int{5, 50000, 5}, [][]int{{5}, {50000}, {5}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			provider := newEmbeddingsServer(t, openAIShapedAnswer)
			executor := provider.executorAtRealAddress()
			descriptor := providerDescriptor(t, nodes.MistralCloudEmbeddingsNodeType, nil,
				map[string]string{nodes.MistralCloudCredentialType: "cred-1"})
			resolver := resolverFor(nodes.MistralCloudCredentialType, map[string]string{"apiKey": "mi-secret"})
			input := make([]string, len(test.sizes))
			for index, size := range test.sizes {
				input[index] = strings.Repeat(string(rune('a'+index)), size)
			}
			vectors, err := executor.EmbedFromDescriptor(context.Background(), "Embeddings", descriptor, engine.Request{Credentials: resolver}, input)
			if err != nil {
				t.Fatalf("EmbedFromDescriptor() error = %v", err)
			}
			calls := provider.recorded()
			got := make([][]int, len(calls))
			sent := []string{}
			for index, call := range calls {
				for _, text := range inputsOf(t, call, "input") {
					got[index] = append(got[index], len(text))
					sent = append(sent, text)
				}
			}
			if !reflect.DeepEqual(got, test.want) {
				t.Errorf("batches = %v, want %v", got, test.want)
			}
			if !reflect.DeepEqual(sent, input) || len(vectors) != len(input) {
				t.Errorf("%d texts sent and %d vectors back, want all %d in order", len(sent), len(vectors), len(input))
			}
		})
	}
}
