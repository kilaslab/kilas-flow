package nodes_test

// FEAT-gt1dor: the Cohere reranker and the vector stores that rerank with
// it. Every call is answered by a local server; no test reaches Cohere.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// rerankByLength answers /v2/rerank scoring each document by its length, a
// hundredth per character, most relevant first, cut to top_n.
func rerankByLength(w http.ResponseWriter, body map[string]any) {
	documents, _ := body["documents"].([]any)
	type result struct {
		Index int     `json:"index"`
		Score float64 `json:"relevance_score"`
	}
	results := make([]result, 0, len(documents))
	for index, document := range documents {
		text, _ := document.(string)
		results = append(results, result{Index: index, Score: float64(len(text)) / 100})
	}
	sort.SliceStable(results, func(a, b int) bool { return results[a].Score > results[b].Score })
	if topN, ok := body["top_n"].(float64); ok && int(topN) < len(results) {
		results = results[:int(topN)]
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"id": "rr-1", "results": results, "meta": map[string]any{}})
}

// answerRerank answers with a fixed body and status.
func answerRerank(status int, body string) func(http.ResponseWriter, map[string]any) {
	return func(w http.ResponseWriter, _ map[string]any) {
		w.WriteHeader(status)
		_, _ = fmt.Fprint(w, body)
	}
}

// rerankerDescriptor runs the reranker node and returns its descriptor.
func rerankerDescriptor(t *testing.T, parameters map[string]any) map[string]any {
	t.Helper()
	ir := vectorRequest(nodes.RerankerCohereNodeType, parameters, map[string]string{nodes.CohereCredentialType: "cred-co"})
	ir.Name = "Reranker Cohere"
	output, err := nodes.ExecuteRerankerCohereForTest(context.Background(), ir, nil, engine.Request{})
	if err != nil {
		t.Fatalf("Execute(reranker) error = %v", err)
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

func cohereCredential(url string) engine.Credential {
	return engine.Credential{
		Name: "Cohere", Type: nodes.CohereCredentialType,
		Fields: map[string]string{"apiKey": "co-secret", "url": url}, AllowedDomains: []string{"127.0.0.1"},
	}
}

func TestCohereRerankerCallsV2RerankWithTheCandidates(t *testing.T) {
	t.Parallel()
	provider := newEmbeddingsServer(t, rerankByLength)
	executor := nodes.NewEmbeddingsExecutor(provider.policy, availableVectorStub{})
	descriptor := rerankerDescriptor(t, map[string]any{"modelName": "rerank-multilingual-v3.0", "topN": float64(2)})
	if descriptor["kind"] != "reranker" || descriptor["credentialId"] != "cred-co" || descriptor["topN"] != float64(2) {
		t.Fatalf("descriptor = %#v", descriptor)
	}
	resolver := chatCredentials{"cred-co": cohereCredential(provider.server.URL + "/")}

	ranked, err := executor.RerankFromDescriptor(context.Background(), "Store", descriptor, engine.Request{Credentials: resolver},
		"how long is leave?", []string{"a", "ccc", "bb"})
	if err != nil {
		t.Fatalf("RerankFromDescriptor() error = %v", err)
	}
	if want := []nodes.RerankedIndex{{Index: 1, Score: 0.03}, {Index: 2, Score: 0.02}}; !reflect.DeepEqual(ranked, want) {
		t.Errorf("ranked = %+v, want %+v", ranked, want)
	}
	calls := provider.recorded()
	if len(calls) != 1 {
		t.Fatalf("%d calls, want one", len(calls))
	}
	call := calls[0]
	if !strings.HasSuffix(call.url, "/v2/rerank") || strings.Contains(call.url, "//v2") {
		t.Errorf("call went to %s, want the credential's address and /v2/rerank", call.url)
	}
	if call.header.Get("Authorization") != "Bearer co-secret" {
		t.Errorf("Authorization = %q, want the key as a bearer token", call.header.Get("Authorization"))
	}
	want := map[string]any{
		"model": "rerank-multilingual-v3.0", "query": "how long is leave?",
		"documents": []any{"a", "ccc", "bb"}, "top_n": float64(2),
	}
	if !reflect.DeepEqual(call.body, want) {
		t.Errorf("body = %#v, want %#v", call.body, want)
	}
}

func TestCohereRerankerEdges(t *testing.T) {
	t.Parallel()
	descriptor := rerankerDescriptor(t, map[string]any{"topN": float64(10)})
	if descriptor["model"] != nodes.DefaultCohereRerankModel {
		t.Errorf("model = %#v, want n8n's default %s", descriptor["model"], nodes.DefaultCohereRerankModel)
	}

	t.Run("top N above the candidates asks for them all", func(t *testing.T) {
		t.Parallel()
		provider := newEmbeddingsServer(t, rerankByLength)
		executor := nodes.NewEmbeddingsExecutor(provider.policy, availableVectorStub{})
		ranked, err := executor.RerankFromDescriptor(context.Background(), "Store", descriptor,
			engine.Request{Credentials: chatCredentials{"cred-co": cohereCredential(provider.server.URL)}}, "q", []string{"x", "yy"})
		if err != nil || len(ranked) != 2 || ranked[0].Index != 1 {
			t.Fatalf("ranked = %+v, %v; want both, longest first", ranked, err)
		}
		if got := provider.recorded()[0].body["top_n"]; got != float64(2) {
			t.Errorf("top_n = %#v, want the number of candidates", got)
		}
	})

	t.Run("no candidates makes no call", func(t *testing.T) {
		t.Parallel()
		provider := newEmbeddingsServer(t, rerankByLength)
		executor := nodes.NewEmbeddingsExecutor(provider.policy, availableVectorStub{})
		ranked, err := executor.RerankFromDescriptor(context.Background(), "Store", descriptor,
			engine.Request{Credentials: chatCredentials{"cred-co": cohereCredential(provider.server.URL)}}, "q", nil)
		if err != nil || len(ranked) != 0 {
			t.Fatalf("ranked = %+v, %v; want nothing", ranked, err)
		}
		if calls := provider.recorded(); len(calls) != 0 {
			t.Errorf("%d calls, want none for no candidates", len(calls))
		}
	})

	t.Run("scores out of order are sorted", func(t *testing.T) {
		t.Parallel()
		provider := newEmbeddingsServer(t, answerRerank(http.StatusOK,
			`{"results":[{"index":0,"relevance_score":0.1},{"index":2,"relevance_score":0.9},{"index":1,"relevance_score":0.5}]}`))
		executor := nodes.NewEmbeddingsExecutor(provider.policy, availableVectorStub{})
		ranked, err := executor.RerankFromDescriptor(context.Background(), "Store", descriptor,
			engine.Request{Credentials: chatCredentials{"cred-co": cohereCredential(provider.server.URL)}}, "q", []string{"a", "b", "c"})
		want := []nodes.RerankedIndex{{Index: 2, Score: 0.9}, {Index: 1, Score: 0.5}, {Index: 0, Score: 0.1}}
		if err != nil || !reflect.DeepEqual(ranked, want) {
			t.Fatalf("ranked = %+v, %v; want %+v", ranked, err, want)
		}
	})

	for _, refused := range []struct{ name, body, want string }{
		{"index out of range", `{"results":[{"index":3,"relevance_score":0.9}]}`, "document 3, but 2 were sent"},
		{"negative index", `{"results":[{"index":-1,"relevance_score":0.9}]}`, "document -1"},
		{"repeated index", `{"results":[{"index":1,"relevance_score":0.9},{"index":1,"relevance_score":0.8}]}`, "a second time"},
		{"no score", `{"results":[{"index":0}]}`, "no relevance_score"},
		{"no results", `{"id":"x"}`, "no results"},
	} {
		t.Run(refused.name, func(t *testing.T) {
			t.Parallel()
			provider := newEmbeddingsServer(t, answerRerank(http.StatusOK, refused.body))
			executor := nodes.NewEmbeddingsExecutor(provider.policy, availableVectorStub{})
			_, err := executor.RerankFromDescriptor(context.Background(), "Store", descriptor,
				engine.Request{Credentials: chatCredentials{"cred-co": cohereCredential(provider.server.URL)}}, "q", []string{"a", "b"})
			if err == nil || !strings.Contains(err.Error(), refused.want) {
				t.Fatalf("error = %v, want it to say %q", err, refused.want)
			}
		})
	}

	t.Run("a refusal names the status and Cohere's message, never the key", func(t *testing.T) {
		t.Parallel()
		provider := newEmbeddingsServer(t, answerRerank(http.StatusTooManyRequests,
			`{"message":"trial key co-secret is limited to 10 calls a minute"}`))
		executor := nodes.NewEmbeddingsExecutor(provider.policy, availableVectorStub{})
		_, err := executor.RerankFromDescriptor(context.Background(), "Store", descriptor,
			engine.Request{Credentials: chatCredentials{"cred-co": cohereCredential(provider.server.URL)}}, "q", []string{"a"})
		if err == nil || !strings.Contains(err.Error(), "status 429") || !strings.Contains(err.Error(), "limited to 10 calls a minute") ||
			!strings.Contains(err.Error(), `node "Store"`) {
			t.Fatalf("error = %v, want the node, the status and Cohere's message", err)
		}
		if strings.Contains(err.Error(), "co-secret") {
			t.Errorf("error = %v, carries the key", err)
		}
	})

	t.Run("the key stays on the credential's domains", func(t *testing.T) {
		t.Parallel()
		provider := newEmbeddingsServer(t, rerankByLength)
		executor := nodes.NewEmbeddingsExecutor(provider.policy, availableVectorStub{})
		credential := cohereCredential(provider.server.URL)
		credential.AllowedDomains = []string{"api.cohere.com"}
		_, err := executor.RerankFromDescriptor(context.Background(), "Store", descriptor,
			engine.Request{Credentials: chatCredentials{"cred-co": credential}}, "q", []string{"a"})
		if err == nil || !strings.Contains(err.Error(), "not allowed for host") {
			t.Fatalf("error = %v, want the host refused", err)
		}
		if calls := provider.recorded(); len(calls) != 0 {
			t.Errorf("%d calls went out", len(calls))
		}
	})

	t.Run("a credential of another type is refused", func(t *testing.T) {
		t.Parallel()
		executor := nodes.NewEmbeddingsExecutor(newEmbeddingsServer(t, rerankByLength).policy, availableVectorStub{})
		credential := cohereCredential("https://api.cohere.com")
		credential.Type = "httpBearerAuth"
		_, err := executor.RerankFromDescriptor(context.Background(), "Store", descriptor,
			engine.Request{Credentials: chatCredentials{"cred-co": credential}}, "q", []string{"a"})
		if err == nil || !strings.Contains(err.Error(), "not cohereApi") {
			t.Fatalf("error = %v, want the credential type refused", err)
		}
	})
}

func TestCohereRerankerDefaultsToCoheresAddress(t *testing.T) {
	t.Parallel()
	provider := newEmbeddingsServer(t, rerankByLength)
	executor := provider.executorAtRealAddress()
	descriptor := rerankerDescriptor(t, map[string]any{})
	if descriptor["topN"] != float64(nodes.DefaultRerankerTopN) {
		t.Errorf("topN = %#v, want n8n's default %d", descriptor["topN"], nodes.DefaultRerankerTopN)
	}
	credential := cohereCredential("")
	credential.Fields = map[string]string{"apiKey": "co"}
	credential.AllowedDomains = nil
	if _, err := executor.RerankFromDescriptor(context.Background(), "Store", descriptor,
		engine.Request{Credentials: chatCredentials{"cred-co": credential}}, "q", []string{"a"}); err != nil {
		t.Fatalf("RerankFromDescriptor() error = %v", err)
	}
	if calls := provider.recorded(); len(calls) != 1 || calls[0].url != "https://api.cohere.com/v2/rerank" {
		t.Fatalf("calls = %+v, want one to https://api.cohere.com/v2/rerank", calls)
	}
}

func TestCohereRerankerNodeValidates(t *testing.T) {
	t.Parallel()
	definition, found := aiRegistry(t).Get(nodes.RerankerCohereNodeType, workflow.V(1))
	if !found {
		t.Fatal("the Cohere reranker is not registered")
	}
	if len(definition.Outputs) != 1 || definition.Outputs[0].Kind != workflow.ConnectionReranker {
		t.Errorf("outputs = %+v, want one ai_reranker port", definition.Outputs)
	}
	for _, topN := range []any{float64(0), float64(2.5), float64(nodes.MaxVectorTopK + 1), "three"} {
		if err := definition.Validate(workflow.Node{Parameters: map[string]any{"topN": topN}}); err == nil {
			t.Errorf("Validate(topN %#v) = nil, want it refused", topN)
		}
		ir := vectorRequest(nodes.RerankerCohereNodeType, map[string]any{"topN": topN}, map[string]string{nodes.CohereCredentialType: "c"})
		if _, err := nodes.ExecuteRerankerCohereForTest(context.Background(), ir, nil, engine.Request{}); err == nil {
			t.Errorf("Execute(topN %#v) = nil, want it refused", topN)
		}
	}
	expression := map[string]any{"mode": "expression", "value": "{{ $json.n }}"}
	if err := definition.Validate(workflow.Node{Parameters: map[string]any{"topN": expression}}); err != nil {
		t.Errorf("Validate(topN expression) = %v, want it left to run", err)
	}
	if _, err := nodes.ExecuteRerankerCohereForTest(context.Background(),
		vectorRequest(nodes.RerankerCohereNodeType, map[string]any{}, nil), nil, engine.Request{}); err == nil ||
		!strings.Contains(err.Error(), "cohereApi") {
		t.Errorf("Execute(no credential) = %v, want the cohereApi credential named", err)
	}
}

// Every store takes a required Reranker input in its searching modes once
// Rerank Results is on, and none otherwise.
func TestVectorStoresTakeARerankerOnlyWhenAskedAndOnlyWhenSearching(t *testing.T) {
	t.Parallel()
	registry := answerToolRegistry(t)
	for _, nodeType := range []string{
		nodes.VectorStoreNodeType, nodes.VectorStorePGVectorNodeType, nodes.VectorStorePineconeNodeType,
		nodes.VectorStoreQdrantNodeType, nodes.VectorStoreSupabaseNodeType,
	} {
		definition, found := registry.Get(nodeType, workflow.V(1))
		if !found {
			t.Fatalf("%s is not registered", nodeType)
		}
		offered := false
		for _, parameter := range definition.Parameters {
			offered = offered || parameter.Key == "useReranker"
		}
		if !offered {
			t.Errorf("%s does not offer useReranker", nodeType)
		}
		for _, mode := range []string{"load", "getMany", "retrieve", "retrieve-as-tool", "insert"} {
			for _, on := range []bool{true, false} {
				inputs, _ := definition.PortsFor(map[string]any{"mode": mode, "useReranker": on}, workflow.V(1))
				var reranker *workflow.Port
				for index := range inputs {
					if inputs[index].Kind == workflow.ConnectionReranker {
						reranker = &inputs[index]
					}
				}
				want := on && mode != "insert"
				if (reranker != nil) != want {
					t.Errorf("%s in %s with useReranker %v: reranker port %v, want %v", nodeType, mode, on, reranker != nil, want)
				}
				if reranker != nil && (!reranker.Required || reranker.MaxConnections != 1 || reranker.Name != "reranker") {
					t.Errorf("%s reranker port = %+v, want a required single reranker input", nodeType, *reranker)
				}
			}
		}
	}
}

func rerankerItem() workflow.Item {
	return workflow.Item{JSON: map[string]any{"$ai": map[string]any{
		"kind": "reranker", "provider": "cohere", "nodeName": "Reranker Cohere", "model": "rerank-v3.5",
		"topN": float64(2), "credentialId": "cred-co",
	}}}
}

func TestQdrantGetManyReranksItsMatches(t *testing.T) {
	t.Parallel()
	fake := newFakeQdrant(t)
	fake.searchHits = []map[string]any{
		{"id": 1, "score": 0.92, "payload": map[string]any{"content": "Leave.", "metadata": map[string]any{}}},
		{"id": 2, "score": 0.81, "payload": map[string]any{"content": "Paid leave is 20 days a year.", "metadata": map[string]any{}}},
		{"id": 3, "score": 0.50, "payload": map[string]any{"content": "Leave is 20 days.", "metadata": map[string]any{}}},
	}
	reranker := newEmbeddingsServer(t, rerankByLength)
	policy := qdrantPolicy(t, fake.server.URL, reranker.server.URL)
	resolver := newQdrantCredentials(fake.server.URL)
	co := cohereCredential(reranker.server.URL)
	co.ID = "cred-co"
	resolver.byID["cred-co"] = co

	output, err := qdrantExecutor(policy).Execute(context.Background(), qdrantNode(map[string]any{
		"mode": "load", "prompt": "How much leave?", "topK": float64(3), "useReranker": true,
	}), workflow.NodeInput{
		"embedding": {qdrantEmbeddingsItem(fake.server.URL + "/v1")},
		"reranker":  {rerankerItem()},
	}, qdrantRequest(resolver))
	if err != nil {
		t.Fatalf("Execute(getMany) = %v", err)
	}
	if search := fake.searches[0]; search["limit"] != float64(3) {
		t.Errorf("search limit = %#v, want the store's limit as the candidates", search["limit"])
	}
	calls := reranker.recorded()
	if len(calls) != 1 || calls[0].body["query"] != "How much leave?" ||
		!reflect.DeepEqual(calls[0].body["documents"], []any{"Leave.", "Paid leave is 20 days a year.", "Leave is 20 days."}) {
		t.Fatalf("rerank calls = %+v, want the prompt and the three texts in the store's order", calls)
	}
	matches, _ := output[0][0].JSON["matches"].([]any)
	if len(matches) != 2 {
		t.Fatalf("matches = %#v, want the reranker's top 2", output[0][0].JSON)
	}
	first, _ := matches[0].(map[string]any)
	second, _ := matches[1].(map[string]any)
	if first["id"] != "2" || first["relevanceScore"] != 0.29 || first["score"] != 0.81 {
		t.Errorf("first = %#v, want the longest text with its relevance score and Qdrant's score kept", first)
	}
	if second["id"] != "3" || second["relevanceScore"] != 0.17 {
		t.Errorf("second = %#v", second)
	}

	// Rerank Results on with nothing on the port names the port.
	_, err = qdrantExecutor(policy).Execute(context.Background(), qdrantNode(map[string]any{
		"mode": "load", "prompt": "How much leave?", "useReranker": true,
	}), workflow.NodeInput{"embedding": {qdrantEmbeddingsItem(fake.server.URL + "/v1")}}, qdrantRequest(resolver))
	if err == nil || !strings.Contains(err.Error(), "reranker port") {
		t.Errorf("Execute(no reranker) = %v, want the reranker port named", err)
	}

	// A refusal from Cohere fails the node with Cohere's message.
	refusing := newEmbeddingsServer(t, answerRerank(http.StatusTooManyRequests, `{"message":"rate limited"}`))
	co.Fields = map[string]string{"apiKey": "co-secret", "url": refusing.server.URL}
	resolver.byID["cred-co"] = co
	_, err = qdrantExecutor(qdrantPolicy(t, fake.server.URL, refusing.server.URL)).Execute(context.Background(), qdrantNode(map[string]any{
		"mode": "load", "prompt": "How much leave?", "useReranker": true,
	}), workflow.NodeInput{
		"embedding": {qdrantEmbeddingsItem(fake.server.URL + "/v1")},
		"reranker":  {rerankerItem()},
	}, qdrantRequest(resolver))
	if err == nil || !strings.Contains(err.Error(), "429") || !strings.Contains(err.Error(), "rate limited") {
		t.Errorf("Execute(refused) = %v, want the status and Cohere's message", err)
	}
}

func TestPineconeGetManyReranksEachQuerysMatchesByPageContent(t *testing.T) {
	t.Parallel()
	fake := newFakePinecone(t)
	fake.matches = []map[string]any{
		{"id": "a", "score": 0.91, "metadata": map[string]any{"text": "Short."}},
		{"id": "b", "score": 0.72, "metadata": map[string]any{"text": "Refunds take five working days."}},
	}
	reranker := newEmbeddingsServer(t, rerankByLength)
	policy := qdrantPolicy(t, fake.server.URL, reranker.server.URL)
	executor, _ := nodes.NewVectorStorePineconeExecutorAt(policy, fake.server.URL)
	credentials := fake.credentials().(chatCredentials)
	credentials["cred-co"] = cohereCredential(reranker.server.URL)
	descriptor := rerankerItem()
	descriptor.JSON["$ai"].(map[string]any)["topN"] = float64(1)

	output, err := executor.Execute(context.Background(), pineconeIR(map[string]any{
		"mode": "load", "pineconeIndex": "docs", "useReranker": true,
		"query": map[string]any{"mode": "expression", "value": "{{ $json.question }}"},
	}), workflow.NodeInput{
		"main":      {{JSON: map[string]any{"question": "refunds?"}}, {JSON: map[string]any{"question": "shipping?"}}},
		"embedding": {fake.embeddingsItem()},
		"reranker":  {descriptor},
	}, engine.Request{Credentials: credentials})
	if err != nil {
		t.Fatalf("Execute = %v", err)
	}
	calls := reranker.recorded()
	if len(calls) != 2 || calls[0].body["query"] != "refunds?" || calls[1].body["query"] != "shipping?" {
		t.Fatalf("rerank calls = %+v, want one per item with its own query", calls)
	}
	if !reflect.DeepEqual(calls[0].body["documents"], []any{"Short.", "Refunds take five working days."}) {
		t.Errorf("documents = %#v, want each match's pageContent", calls[0].body["documents"])
	}
	if len(output[0]) != 2 {
		t.Fatalf("output = %d items, want the top 1 for each of two queries", len(output[0]))
	}
	for _, item := range output[0] {
		if item.JSON["id"] != "b" || item.JSON["score"] != 0.72 || item.JSON["relevanceScore"] != 0.31 {
			t.Errorf("item = %#v, want the reranked match with both scores", item.JSON)
		}
	}
}

func TestRetrieveDescriptorsCarryTheRerankerWithoutTheKey(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"retrieve", "retrieve-as-tool"} {
		output, err := qdrantExecutor(qdrantPolicy(t)).Execute(context.Background(),
			qdrantNode(map[string]any{"mode": mode, "useReranker": true}),
			workflow.NodeInput{"embedding": {qdrantEmbeddingsItem("https://api.openai.com/v1")}, "reranker": {rerankerItem()}},
			qdrantRequest(newQdrantCredentials("https://qdrant.example.com:6333")))
		if err != nil {
			t.Fatalf("Execute(%s) = %v", mode, err)
		}
		descriptor, _ := output[0][0].JSON["$ai"].(map[string]any)
		reranker, _ := descriptor["reranker"].(map[string]any)
		if reranker["kind"] != "reranker" || reranker["credentialId"] != "cred-co" {
			t.Errorf("%s descriptor reranker = %#v", mode, descriptor["reranker"])
		}
		encoded, _ := json.Marshal(descriptor)
		if strings.Contains(string(encoded), "co-secret") {
			t.Fatalf("%s descriptor carries the key: %s", mode, encoded)
		}
		// Off, nothing rides along even with a descriptor on the port.
		output, err = qdrantExecutor(qdrantPolicy(t)).Execute(context.Background(),
			qdrantNode(map[string]any{"mode": mode}),
			workflow.NodeInput{"embedding": {qdrantEmbeddingsItem("https://api.openai.com/v1")}, "reranker": {rerankerItem()}},
			qdrantRequest(newQdrantCredentials("https://qdrant.example.com:6333")))
		if err != nil {
			t.Fatalf("Execute(%s, off) = %v", mode, err)
		}
		if descriptor, _ := output[0][0].JSON["$ai"].(map[string]any); descriptor["reranker"] != nil {
			t.Errorf("%s with useReranker off carries a reranker: %#v", mode, descriptor["reranker"])
		}
	}
}

func TestRetrieveAsToolReranksWhatTheAgentRetrieves(t *testing.T) {
	t.Parallel()
	fake := newFakeQdrant(t)
	fake.searchHits = []map[string]any{
		{"id": 1, "score": 0.9, "payload": map[string]any{"content": "Leave.", "metadata": map[string]any{}}},
		{"id": 2, "score": 0.8, "payload": map[string]any{"content": "Paid leave is 20 days.", "metadata": map[string]any{}}},
		{"id": 3, "score": 0.7, "payload": map[string]any{"content": "No.", "metadata": map[string]any{}}},
	}
	reranker := newEmbeddingsServer(t, rerankByLength)
	policy := qdrantPolicy(t, fake.server.URL, reranker.server.URL)
	resolver := newQdrantCredentials(fake.server.URL)
	co := cohereCredential(reranker.server.URL)
	co.ID = "cred-co"
	resolver.byID["cred-co"] = co
	output, err := qdrantExecutor(policy).Execute(context.Background(), qdrantNode(map[string]any{
		"mode": "retrieve-as-tool", "toolName": "handbook", "toolDescription": "The handbook", "topK": float64(3), "useReranker": true,
	}), workflow.NodeInput{"embedding": {qdrantEmbeddingsItem(fake.server.URL + "/v1")}, "reranker": {rerankerItem()}}, qdrantRequest(resolver))
	if err != nil {
		t.Fatalf("Execute(retrieve-as-tool) = %v", err)
	}
	descriptor, _ := output[0][0].JSON["$ai"].(map[string]any)
	agent := nodes.NewAgentExecutor(nil, policy, nil, nodes.WithAgentVectorStore(nil, nodes.NewEmbeddingsExecutor(policy, availableVectorStub{})))
	tool, err := nodes.VectorStoreToolFromForTest(agent, workflow.IRNode{Name: "AI Agent"}, descriptor, qdrantRequest(resolver))
	if err != nil {
		t.Fatalf("toolFrom = %v", err)
	}
	result, err := tool.Invoke(context.Background(), json.RawMessage(`{"query":"How much leave?"}`))
	if err != nil {
		t.Fatalf("Invoke = %v", err)
	}
	var found struct {
		Matches []map[string]any `json:"matches"`
	}
	if err := json.Unmarshal([]byte(result), &found); err != nil || len(found.Matches) != 2 {
		t.Fatalf("result = %s (%v), want the top 2", result, err)
	}
	if found.Matches[0]["id"] != "2" || found.Matches[0]["relevanceScore"] != 0.22 || found.Matches[0]["distance"] == nil {
		t.Errorf("first match = %#v, want the reranked passage with its relevance score and distance", found.Matches[0])
	}
	if calls := reranker.recorded(); len(calls) != 1 || calls[0].body["query"] != "How much leave?" {
		t.Errorf("rerank calls = %+v, want the agent's query", calls)
	}
}

// rerankedAnswerDocument is the Vector Store Tool over a Qdrant store in
// Retrieve mode, with a Cohere reranker wired to the store.
func rerankedAnswerDocument(providerURL string, wired bool) workflow.Document {
	document := qdrantAnswerDocument(providerURL)
	for index := range document.Nodes {
		if document.Nodes[index].ID == "store" {
			document.Nodes[index].Parameters["useReranker"] = true
		}
	}
	document.Nodes = append(document.Nodes, workflow.Node{
		ID: "reranker", Name: "Reranker Cohere", Type: nodes.RerankerCohereNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"modelName": "rerank-v3.5", "topN": float64(1)}, Credentials: map[string]string{nodes.CohereCredentialType: "cred-co"},
	})
	if wired {
		document.Connections = append(document.Connections, workflow.Connection{
			ID: "c-reranker", Kind: workflow.ConnectionReranker,
			Source: workflow.Endpoint{NodeID: "reranker", Port: "reranker"},
			Target: workflow.Endpoint{NodeID: "store", Port: "reranker"},
		})
	}
	return document
}

func TestAgentAnswersFromRerankedPassagesThroughTheEngine(t *testing.T) {
	t.Parallel()
	provider := newAnswerToolProvider(t, []string{
		assistantToolCalls(`{"name":"hr_policies","arguments":"{\"query\":\"How many days of leave?\"}"}`),
		assistantAnswer("Twenty days, per the handbook."),
		assistantAnswer("You get 20 days of paid leave."),
	})
	fake := newFakeQdrant(t)
	fake.searchHits = []map[string]any{
		{"id": 1, "score": 0.9, "payload": map[string]any{"content": "Holidays.", "metadata": map[string]any{}}},
		{"id": 2, "score": 0.8, "payload": map[string]any{"content": "Paid leave is 20 days per calendar year.", "metadata": map[string]any{}}},
	}
	reranker := newEmbeddingsServer(t, rerankByLength)
	registry := answerToolRegistry(t)
	ir, err := workflow.Compile(rerankedAnswerDocument(provider.server.URL, true), registry)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	policy := qdrantPolicy(t, provider.server.URL, fake.server.URL, reranker.server.URL)
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, policy, sqlGuard(), ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	resolver := newQdrantCredentials(fake.server.URL)
	co := cohereCredential(reranker.server.URL)
	co.ID = "cred-co"
	resolver.byID["cred-co"] = co
	result, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{
		Input:       workflow.Item{JSON: map[string]any{}},
		Credentials: resolver,
		Execution:   engine.ExecutionContext{ID: "exec-rerank", TenantID: "tenant-rerank", WorkflowID: "wf_answer_tool"},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	agentOutput := result.Output["agent"]
	if len(agentOutput) == 0 || len(agentOutput[0]) == 0 || agentOutput[0][0].JSON["output"] != "You get 20 days of paid leave." {
		t.Fatalf("agent output = %#v, want the final answer", agentOutput)
	}
	calls := reranker.recorded()
	if len(calls) != 1 || calls[0].body["query"] != "How many days of leave?" || calls[0].body["top_n"] != float64(1) {
		t.Fatalf("rerank calls = %+v, want one for the agent's question with the node's top N", calls)
	}
	chats := provider.recordedChats()
	if len(chats) != 3 || !strings.Contains(chats[1], "Paid leave is 20 days per calendar year.") || strings.Contains(chats[1], "Holidays.") {
		t.Fatalf("chats = %v, want the tool's model to answer from the reranked passage only", chats)
	}
}

func TestStoreWithRerankResultsOnAndNothingWiredDoesNotCompile(t *testing.T) {
	t.Parallel()
	_, err := workflow.Compile(rerankedAnswerDocument("https://api.openai.com/v1", false), answerToolRegistry(t))
	var issues *workflow.ValidationErrors
	if !errors.As(err, &issues) || !strings.Contains(err.Error(), `"Reranker"`) {
		t.Fatalf("Compile(unwired reranker) = %v, want the store's Reranker port named", err)
	}
	// And the store with it off compiles with the reranker left unwired.
	document := rerankedAnswerDocument("https://api.openai.com/v1", false)
	document.Nodes = document.Nodes[:len(document.Nodes)-1]
	for index := range document.Nodes {
		if document.Nodes[index].ID == "store" {
			document.Nodes[index].Parameters = map[string]any{
				"mode": "retrieve", "useReranker": false,
				"qdrantCollection": property.WriteLocator(property.Locator{Mode: "list", Value: "handbook"}),
			}
		}
	}
	if _, err := workflow.Compile(document, answerToolRegistry(t)); err != nil {
		t.Fatalf("Compile(off) = %v", err)
	}
}

// modelName and topN given as expressions resolve when the reranker runs,
// through the engine, rather than failing (topN) or reaching Cohere as the
// expression's marker (modelName).
func TestRerankerExpressionParametersResolveThroughTheEngine(t *testing.T) {
	t.Parallel()
	provider := newAnswerToolProvider(t, []string{
		assistantToolCalls(`{"name":"hr_policies","arguments":"{\"query\":\"How many days of leave?\"}"}`),
		assistantAnswer("Twenty days, per the handbook."),
		assistantAnswer("You get 20 days of paid leave."),
	})
	fake := newFakeQdrant(t)
	fake.searchHits = []map[string]any{
		{"id": 1, "score": 0.9, "payload": map[string]any{"content": "Holidays.", "metadata": map[string]any{}}},
		{"id": 2, "score": 0.8, "payload": map[string]any{"content": "Paid leave is 20 days per calendar year.", "metadata": map[string]any{}}},
		{"id": 3, "score": 0.7, "payload": map[string]any{"content": "No.", "metadata": map[string]any{}}},
	}
	reranker := newEmbeddingsServer(t, rerankByLength)
	document := rerankedAnswerDocument(provider.server.URL, true)
	for index := range document.Nodes {
		if document.Nodes[index].ID == "reranker" {
			document.Nodes[index].Parameters = map[string]any{
				"modelName": map[string]any{"mode": "expression", "value": `{{ "rerank-english-" + "v3.0" }}`},
				"topN":      map[string]any{"mode": "expression", "value": "{{ 2 }}"},
			}
		}
	}
	registry := answerToolRegistry(t)
	ir, err := workflow.Compile(document, registry)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	policy := qdrantPolicy(t, provider.server.URL, fake.server.URL, reranker.server.URL)
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, policy, sqlGuard(), ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	resolver := newQdrantCredentials(fake.server.URL)
	co := cohereCredential(reranker.server.URL)
	co.ID = "cred-co"
	resolver.byID["cred-co"] = co
	result, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{
		Input:       workflow.Item{JSON: map[string]any{}},
		Credentials: resolver,
		Execution:   engine.ExecutionContext{ID: "exec-rerank-expr", TenantID: "tenant-rerank", WorkflowID: "wf_answer_tool"},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if output := result.Output["agent"]; len(output) == 0 || len(output[0]) == 0 || output[0][0].JSON["output"] != "You get 20 days of paid leave." {
		t.Fatalf("agent output = %#v, want the final answer", output)
	}
	calls := reranker.recorded()
	if len(calls) != 1 || calls[0].body["model"] != "rerank-english-v3.0" || calls[0].body["top_n"] != float64(2) {
		t.Fatalf("rerank calls = %+v, want the resolved model and top N 2", calls)
	}
	chats := provider.recordedChats()
	if len(chats) != 3 || !strings.Contains(chats[1], "Paid leave is 20 days per calendar year.") ||
		!strings.Contains(chats[1], "Holidays.") || strings.Contains(chats[1], `"No."`) {
		t.Fatalf("chats = %v, want the tool's model to answer from the top 2 passages", chats)
	}
}

// An expression topN that resolves to something other than a whole number
// in range still fails, naming the node.
func TestRerankerExpressionTopNOutOfRangeFails(t *testing.T) {
	t.Parallel()
	for _, value := range []string{"{{ 0 }}", "{{ 2.5 }}", `{{ "many" }}`} {
		ir := vectorRequest(nodes.RerankerCohereNodeType, map[string]any{
			"topN": map[string]any{"mode": "expression", "value": value},
		}, map[string]string{nodes.CohereCredentialType: "cred-co"})
		ir.Name = "Reranker Cohere"
		if _, err := nodes.ExecuteRerankerCohereForTest(context.Background(), ir, nil, engine.Request{}); err == nil ||
			!strings.Contains(err.Error(), "topN") || !strings.Contains(err.Error(), `"Reranker Cohere"`) {
			t.Errorf("Execute(topN %s) = %v, want the node and topN named", value, err)
		}
	}
	// A number given as text by an expression is the number.
	descriptor := rerankerDescriptor(t, map[string]any{"topN": map[string]any{"mode": "expression", "value": `{{ "4" }}`}})
	if descriptor["topN"] != float64(4) {
		t.Errorf("topN = %#v, want 4", descriptor["topN"])
	}
}

// A reranker wired to a store whose Rerank Results is off, or set by an
// expression, is refused with a message that names the store and the fix,
// not the generic unknown-port one.
func TestARerankerOnAStoreWithRerankResultsOffNamesTheFix(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name        string
		useReranker any
		want        []string
	}{
		{"off", false, []string{`turn on Rerank results on "Handbook store"`, "or remove the reranker connection"}},
		{"expression", map[string]any{"mode": "expression", "value": "{{ true }}"},
			[]string{"cannot be an expression", `turn on Rerank results on "Handbook store"`}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			document := rerankedAnswerDocument("https://api.openai.com/v1", true)
			for index := range document.Nodes {
				if document.Nodes[index].ID == "store" {
					document.Nodes[index].Name = "Handbook store"
					document.Nodes[index].Parameters["useReranker"] = test.useReranker
				}
			}
			_, err := workflow.Compile(document, answerToolRegistry(t))
			var issues *workflow.ValidationErrors
			if !errors.As(err, &issues) {
				t.Fatalf("Compile() = %v, want the dangling reranker refused", err)
			}
			var messages []string
			for _, issue := range issues.Issues {
				messages = append(messages, issue.Message)
			}
			all := strings.Join(messages, "\n")
			for _, want := range test.want {
				if !strings.Contains(all, want) {
					t.Errorf("Compile() issues = %s, want one to say %q", all, want)
				}
			}
			if strings.Contains(all, "connection must reference declared source and target ports") {
				t.Errorf("Compile() issues = %s, want the specific message in place of the generic one", all)
			}
		})
	}
}

// Pinecone's Get Many answers one item per match; a reranked item keeps its
// binary data and paired item.
func TestRerankItemsKeepsBinaryAndPairedItem(t *testing.T) {
	t.Parallel()
	provider := newEmbeddingsServer(t, rerankByLength)
	executor := nodes.NewEmbeddingsExecutor(provider.policy, availableVectorStub{})
	paired := &workflow.PairedItem{SourceNodeID: "pc", RunIndex: 1}
	binary := map[string]workflow.BinaryRef{"data": {FileName: "handbook.pdf"}}
	items := []workflow.Item{
		{JSON: map[string]any{"document": map[string]any{"pageContent": "Short."}}},
		{JSON: map[string]any{"document": map[string]any{"pageContent": "Refunds take five working days."}}, Binary: binary, Paired: paired},
	}
	descriptor := rerankerItem().JSON["$ai"].(map[string]any)
	kept, err := executor.RerankItemsForTest(context.Background(), "Store", descriptor,
		engine.Request{Credentials: chatCredentials{"cred-co": cohereCredential(provider.server.URL)}}, "refunds?", items)
	if err != nil || len(kept) != 2 {
		t.Fatalf("kept = %#v, %v", kept, err)
	}
	if kept[0].Paired != paired || !reflect.DeepEqual(kept[0].Binary, binary) || kept[0].JSON["relevanceScore"] != 0.31 {
		t.Errorf("first = %#v, want the longer match with its binary and paired item", kept[0])
	}
	if items[1].JSON["relevanceScore"] != nil {
		t.Error("the input item was changed in place")
	}
}

// The key is redacted before the message is cut to length, so a key the cut
// would split never shows in part.
func TestCohereRedactsTheKeyBeforeCuttingTheMessage(t *testing.T) {
	t.Parallel()
	// 295 characters and then the key: a cut at 300 falls inside it.
	body := fmt.Sprintf(`{"message":%q}`, strings.Repeat("x", 295)+"co-secret is not valid")
	provider := newEmbeddingsServer(t, answerRerank(http.StatusUnauthorized, body))
	executor := nodes.NewEmbeddingsExecutor(provider.policy, availableVectorStub{})
	_, err := executor.RerankFromDescriptor(context.Background(), "Store", rerankerItem().JSON["$ai"].(map[string]any),
		engine.Request{Credentials: chatCredentials{"cred-co": cohereCredential(provider.server.URL)}}, "q", []string{"a"})
	if err == nil || !strings.Contains(err.Error(), "status 401") {
		t.Fatalf("error = %v, want the refusal", err)
	}
	if strings.Contains(err.Error(), "co-se") {
		t.Errorf("error = %v, shows part of the key", err)
	}

	embeddings := newEmbeddingsServer(t, func(w http.ResponseWriter, _ map[string]any) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprintf(w, `{"message":%q}`, strings.Repeat("x", 293)+"k-cohere-1 is not valid")
	})
	descriptor := providerDescriptor(t, nodes.CohereEmbeddingsNodeType, map[string]any{}, map[string]string{nodes.CohereCredentialType: "cred-1"})
	_, err = embeddings.executorAtRealAddress().EmbedFromDescriptor(context.Background(), "Embeddings", descriptor,
		engine.Request{Credentials: resolverFor(nodes.CohereCredentialType, map[string]string{"apiKey": "k-cohere-1"})}, []string{"a"})
	if err == nil || !strings.Contains(err.Error(), "status 401") {
		t.Fatalf("embeddings error = %v, want the refusal", err)
	}
	if strings.Contains(err.Error(), "k-coh") {
		t.Errorf("embeddings error = %v, shows part of the key", err)
	}
}

// The store's Rerank Results names the store's own limit.
func TestUseRerankerNamesTheStoresOwnLimit(t *testing.T) {
	t.Parallel()
	registry := answerToolRegistry(t)
	for nodeType, label := range map[string]string{
		nodes.VectorStoreNodeType: "Top K", nodes.VectorStorePGVectorNodeType: "Top K", nodes.VectorStorePineconeNodeType: "Top K",
		nodes.VectorStoreQdrantNodeType: "Limit", nodes.VectorStoreSupabaseNodeType: "Limit",
	} {
		definition, _ := registry.Get(nodeType, workflow.V(1))
		for _, parameter := range definition.Parameters {
			if parameter.Key == "useReranker" && !strings.Contains(parameter.Description, label+" is how many candidates") {
				t.Errorf("%s useReranker description = %q, want it to name %s", nodeType, parameter.Description, label)
			}
		}
	}
}
