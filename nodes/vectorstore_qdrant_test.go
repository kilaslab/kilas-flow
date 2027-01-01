package nodes_test

// FEAT-bvyc0b: the Qdrant vector store over Qdrant's REST API. Every test
// reaches its httptest Qdrant through the outbound policy's exact
// allowed_private_endpoints entries, never the private-network switch, so the
// dialer's guard stays on for every other address.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// fakeQdrant is just enough of Qdrant's REST API: collection get and create,
// point upsert and search. Embeddings are served from the same listener, so
// one allowed endpoint covers a whole store.
type fakeQdrant struct {
	server *httptest.Server

	mu          sync.Mutex
	collections map[string]map[string]any // name -> creation body
	points      map[string][]map[string]any
	searches    []map[string]any
	requests    []string
	apiKeys     []string
	searchHits  []map[string]any
}

func newFakeQdrant(t *testing.T) *fakeQdrant {
	t.Helper()
	fake := &fakeQdrant{collections: map[string]map[string]any{}, points: map[string][]map[string]any{}}
	fake.server = httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(fake.server.Close)
	return fake
}

func (fake *fakeQdrant) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	body, _ := io.ReadAll(r.Body)
	var decoded map[string]any
	_ = json.Unmarshal(body, &decoded)

	if strings.HasSuffix(r.URL.Path, "/embeddings") {
		var request struct {
			Input []string `json:"input"`
		}
		_ = json.Unmarshal(body, &request)
		data := make([]map[string]any, 0, len(request.Input))
		for index := range request.Input {
			data = append(data, map[string]any{"embedding": []float64{1, float64(index), 0}, "index": index})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
		return
	}

	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.requests = append(fake.requests, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
	fake.apiKeys = append(fake.apiKeys, r.Header.Get("api-key"))
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 2 || parts[0] != "collections" {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"status":{"error":"Not found"}}`)
		return
	}
	name := parts[1]
	switch {
	case len(parts) == 2 && r.Method == http.MethodGet:
		if _, exists := fake.collections[name]; !exists {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprintf(w, `{"status":{"error":"Not found: Collection %s doesn't exist!"}}`, name)
			return
		}
		fmt.Fprint(w, `{"result":{"status":"green"},"status":"ok"}`)
	case len(parts) == 2 && r.Method == http.MethodPut:
		fake.collections[name] = decoded
		fmt.Fprint(w, `{"result":true,"status":"ok"}`)
	case len(parts) == 3 && parts[2] == "points" && r.Method == http.MethodPut:
		if _, exists := fake.collections[name]; !exists {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"status":{"error":"Not found: Collection doesn't exist!"}}`)
			return
		}
		raw, _ := decoded["points"].([]any)
		for _, point := range raw {
			entry, _ := point.(map[string]any)
			fake.points[name] = append(fake.points[name], entry)
		}
		fmt.Fprint(w, `{"result":{"operation_id":1,"status":"completed"},"status":"ok"}`)
	case len(parts) == 4 && parts[2] == "points" && parts[3] == "search" && r.Method == http.MethodPost:
		fake.searches = append(fake.searches, decoded)
		_ = json.NewEncoder(w).Encode(map[string]any{"result": fake.searchHits, "status": "ok"})
	default:
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"status":{"error":"unexpected request"}}`)
	}
}

func (fake *fakeQdrant) snapshot() (requests, apiKeys []string) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return append([]string(nil), fake.requests...), append([]string(nil), fake.apiKeys...)
}

// qdrantPolicy is the default outbound policy with the listed servers' exact
// host:port let through, and nothing else private.
func qdrantPolicy(t *testing.T, servers ...string) safehttp.Policy {
	t.Helper()
	policy := safehttp.DefaultPolicy()
	for _, server := range servers {
		target, err := url.Parse(server)
		if err != nil {
			t.Fatalf("parse %q: %v", server, err)
		}
		policy.AllowedPrivateEndpoints = append(policy.AllowedPrivateEndpoints, target.Host)
	}
	if policy.AllowPrivateNetworks {
		t.Fatal("the private-network switch must stay off")
	}
	return policy
}

// qdrantCredentials resolves the store's qdrantApi credential and the
// provider's bearer key by id.
type qdrantCredentials struct {
	byID map[string]engine.Credential
}

func (resolver qdrantCredentials) ResolveCredential(_ context.Context, id string) (engine.Credential, error) {
	credential, found := resolver.byID[id]
	if !found {
		return engine.Credential{}, fmt.Errorf("credential %q not found", id)
	}
	return credential, nil
}

func newQdrantCredentials(qdrantURL string, allowed ...string) qdrantCredentials {
	return qdrantCredentials{byID: map[string]engine.Credential{
		"cred-qdrant": {
			ID: "cred-qdrant", Name: "Qdrant", Type: nodes.QdrantCredentialType,
			Fields:         map[string]string{"qdrantUrl": qdrantURL, "apiKey": "qd-secret-key"},
			AllowedDomains: allowed,
		},
		"cred-key": {
			ID: "cred-key", Name: "Provider", Type: "httpBearerAuth",
			Fields: map[string]string{"token": "sk-live-secret"}, AllowedDomains: []string{"127.0.0.1"},
		},
	}}
}

func qdrantEmbeddingsItem(providerURL string) workflow.Item {
	return workflow.Item{JSON: map[string]any{"$ai": map[string]any{
		"kind": "embeddings", "model": "text-embedding-3-small", "baseUrl": providerURL, "credentialId": "cred-key",
	}}}
}

func qdrantNode(parameters map[string]any) workflow.IRNode {
	merged := map[string]any{
		"qdrantCollection": property.WriteLocator(property.Locator{Mode: "list", Value: "handbook"}),
	}
	for key, value := range parameters {
		merged[key] = value
	}
	return workflow.IRNode{
		ID: "qdrant", Name: "Qdrant Vector Store", Type: nodes.VectorStoreQdrantNodeType, TypeVersion: workflow.V(1),
		Parameters: merged, Credentials: map[string]string{nodes.QdrantCredentialType: "cred-qdrant"},
	}
}

func qdrantExecutor(policy safehttp.Policy) *nodes.VectorStoreQdrantExecutor {
	return nodes.NewVectorStoreQdrantExecutor(nodes.NewEmbeddingsExecutor(policy, availableVectorStub{}), policy)
}

func qdrantRequest(resolver engine.CredentialResolver) engine.Request {
	return engine.Request{Credentials: resolver, Execution: agentExecution()}
}

func TestQdrantCredentialTypeIsScopedToItsOwnURL(t *testing.T) {
	t.Parallel()

	registry := aiRegistry(t)
	definition, found := registry.Get(nodes.VectorStoreQdrantNodeType, workflow.V(1))
	if !found {
		t.Fatal("the Qdrant vector store is not registered")
	}
	if len(definition.Credentials) != 1 || definition.Credentials[0].Type != nodes.QdrantCredentialType || !definition.Credentials[0].Required {
		t.Errorf("credentials = %+v, want one required qdrantApi", definition.Credentials)
	}
	if err := definition.Validate(workflow.Node{Parameters: map[string]any{}}); err == nil || !strings.Contains(err.Error(), "qdrantCollection") {
		t.Errorf("Validate(no collection) = %v, want qdrantCollection named", err)
	}
	collection := property.WriteLocator(property.Locator{Mode: "id", Value: "handbook"})
	if err := definition.Validate(workflow.Node{Parameters: map[string]any{"qdrantCollection": collection}}); err != nil {
		t.Errorf("Validate(collection only) = %v, want nil", err)
	}
	bad := map[string]any{"qdrantCollection": collection, "options": map[string]any{"searchFilterJson": "{not json"}}
	if err := definition.Validate(workflow.Node{Parameters: bad}); err == nil || !strings.Contains(err.Error(), "searchFilterJson") {
		t.Errorf("Validate(bad filter) = %v, want searchFilterJson named", err)
	}
	update := map[string]any{"qdrantCollection": collection, "mode": "update"}
	if err := definition.Validate(workflow.Node{Parameters: update}); err == nil || !strings.Contains(err.Error(), "update") {
		t.Errorf("Validate(update mode) = %v, want the mode refused", err)
	}
}

func TestQdrantInsertCreatesTheCollectionOnceAndUpsertsPayloads(t *testing.T) {
	t.Parallel()

	fake := newFakeQdrant(t)
	policy := qdrantPolicy(t, fake.server.URL)
	executor := qdrantExecutor(policy)
	resolver := newQdrantCredentials(fake.server.URL)
	input := workflow.NodeInput{
		"embedding": {qdrantEmbeddingsItem(fake.server.URL + "/v1")},
		"document": {
			{JSON: map[string]any{"pageContent": "Paid leave is 20 days.", "metadata": map[string]any{"source": "handbook"}, "id": "doc-a"}},
			{JSON: map[string]any{"pageContent": "Sick leave needs a note."}},
		},
	}
	output, err := executor.Execute(context.Background(), qdrantNode(map[string]any{"mode": "insert"}), input, qdrantRequest(resolver))
	if err != nil {
		t.Fatalf("Execute(insert) = %v", err)
	}
	if len(output) != 1 || len(output[0]) != 2 {
		t.Fatalf("output = %#v, want one item per document", output)
	}

	created := fake.collections["handbook"]
	vectors, _ := created["vectors"].(map[string]any)
	if vectors["size"] != float64(3) || vectors["distance"] != "Cosine" {
		t.Errorf("collection body = %#v, want the embeddings' dimension and cosine", created)
	}
	points := fake.points["handbook"]
	if len(points) != 2 {
		t.Fatalf("points = %#v, want two", points)
	}
	first, _ := points[0]["payload"].(map[string]any)
	if first["content"] != "Paid leave is 20 days." {
		t.Errorf("payload = %#v, want the text under content", first)
	}
	if metadata, _ := first["metadata"].(map[string]any); metadata["source"] != "handbook" {
		t.Errorf("payload = %#v, want the metadata under metadata", first)
	}
	derived := uuid.NewSHA1(uuid.MustParse("6f0c6a1e-2b7e-4f53-9a1d-6b8f0d3c2a41"), []byte("doc-a")).String()
	if points[0]["id"] != derived {
		t.Errorf("point id = %v, want the name-based UUID of doc-a, %s", points[0]["id"], derived)
	}
	if _, err := uuid.Parse(fmt.Sprint(points[1]["id"])); err != nil {
		t.Errorf("point id = %v, want a UUID for a document with no id", points[1]["id"])
	}

	requests, keys := fake.snapshot()
	want := []string{"GET /collections/handbook?", "PUT /collections/handbook?", "PUT /collections/handbook/points?wait=true"}
	if strings.Join(requests, ",") != strings.Join(want, ",") {
		t.Errorf("requests = %v, want %v", requests, want)
	}
	for _, key := range keys {
		if key != "qd-secret-key" {
			t.Errorf("api-key header = %q, want the credential's key on every request", key)
		}
	}

	// A second insert finds the collection and does not create it again.
	if _, err := executor.Execute(context.Background(), qdrantNode(map[string]any{"mode": "insert"}), input, qdrantRequest(resolver)); err != nil {
		t.Fatalf("Execute(second insert) = %v", err)
	}
	requests, _ = fake.snapshot()
	if creates := strings.Count(strings.Join(requests, ","), "PUT /collections/handbook?"); creates != 1 {
		t.Errorf("requests = %v, want the collection created once", requests)
	}
	if len(fake.points["handbook"]) != 4 {
		t.Errorf("points = %d, want both inserts upserted", len(fake.points["handbook"]))
	}
}

func TestQdrantInsertHonoursPayloadKeysAndCollectionConfig(t *testing.T) {
	t.Parallel()

	fake := newFakeQdrant(t)
	policy := qdrantPolicy(t, fake.server.URL)
	parameters := map[string]any{
		"mode": "insert",
		"options": map[string]any{
			"contentPayloadKey":  "text",
			"metadataPayloadKey": "meta",
			"collectionConfig":   `{"vectors":{"size":3,"distance":"Dot"},"on_disk_payload":true}`,
		},
	}
	input := workflow.NodeInput{
		"embedding": {qdrantEmbeddingsItem(fake.server.URL + "/v1")},
		"document":  {{JSON: map[string]any{"pageContent": "hello", "id": "42"}}},
	}
	if _, err := qdrantExecutor(policy).Execute(context.Background(), qdrantNode(parameters), input, qdrantRequest(newQdrantCredentials(fake.server.URL))); err != nil {
		t.Fatalf("Execute = %v", err)
	}
	created := fake.collections["handbook"]
	vectors, _ := created["vectors"].(map[string]any)
	if vectors["distance"] != "Dot" || created["on_disk_payload"] != true {
		t.Errorf("collection body = %#v, want the collectionConfig as written", created)
	}
	point := fake.points["handbook"][0]
	payload, _ := point["payload"].(map[string]any)
	if payload["text"] != "hello" || payload["meta"] == nil || payload["content"] != nil {
		t.Errorf("payload = %#v, want the text under text and the metadata under meta", payload)
	}
	if point["id"] != float64(42) {
		t.Errorf("id = %#v, want an unsigned integer id kept as a number", point["id"])
	}
}

func TestQdrantGetManySearchesWithTheFilter(t *testing.T) {
	t.Parallel()

	fake := newFakeQdrant(t)
	fake.searchHits = []map[string]any{
		{"id": "8b8f2e1c-0000-4000-8000-000000000001", "score": 0.92, "payload": map[string]any{"content": "Paid leave is 20 days.", "metadata": map[string]any{"source": "handbook"}}},
		{"id": 7, "score": 0.5, "payload": map[string]any{"content": "Other.", "metadata": map[string]any{}}},
	}
	policy := qdrantPolicy(t, fake.server.URL)
	parameters := map[string]any{
		"mode": "load", "prompt": "How much leave?", "topK": float64(2),
		"options": map[string]any{"searchFilterJson": `{"must":[{"key":"metadata.source","match":{"value":"handbook"}}]}`},
	}
	output, err := qdrantExecutor(policy).Execute(context.Background(), qdrantNode(parameters), workflow.NodeInput{
		"embedding": {qdrantEmbeddingsItem(fake.server.URL + "/v1")},
	}, qdrantRequest(newQdrantCredentials(fake.server.URL)))
	if err != nil {
		t.Fatalf("Execute(getMany) = %v", err)
	}
	search := fake.searches[0]
	if search["limit"] != float64(2) || search["with_payload"] != true {
		t.Errorf("search = %#v, want the limit and the payload", search)
	}
	filter, _ := search["filter"].(map[string]any)
	if must, _ := filter["must"].([]any); len(must) != 1 {
		t.Errorf("filter = %#v, want the node's Qdrant filter as written", search["filter"])
	}
	matches, _ := output[0][0].JSON["matches"].([]any)
	if len(matches) != 2 {
		t.Fatalf("matches = %#v", output[0][0].JSON)
	}
	first, _ := matches[0].(map[string]any)
	if first["text"] != "Paid leave is 20 days." || first["score"] != 0.92 || first["id"] != "8b8f2e1c-0000-4000-8000-000000000001" {
		t.Errorf("first match = %#v", first)
	}
	if second, _ := matches[1].(map[string]any); second["id"] != "7" {
		t.Errorf("second match id = %#v, want an integer id as text", second["id"])
	}
}

func TestQdrantRetrieveEmitsADescriptorWithoutTheKey(t *testing.T) {
	t.Parallel()

	filter := `{"must":[{"key":"metadata.source","match":{"value":"handbook"}}]}`
	output, err := qdrantExecutor(safehttp.DefaultPolicy()).Execute(context.Background(),
		qdrantNode(map[string]any{"mode": "retrieve", "options": map[string]any{"searchFilterJson": filter}}),
		workflow.NodeInput{"embedding": {qdrantEmbeddingsItem("https://api.openai.com/v1")}},
		qdrantRequest(newQdrantCredentials("https://qdrant.example.com:6333")))
	if err != nil {
		t.Fatalf("Execute(retrieve) = %v", err)
	}
	descriptor, _ := output[0][0].JSON["$ai"].(map[string]any)
	if descriptor["kind"] != "vectorStoreSource" || descriptor["backend"] != "qdrant" || descriptor["collection"] != "handbook" ||
		descriptor["credentialId"] != "cred-qdrant" || descriptor["contentPayloadKey"] != "content" || descriptor["metadataPayloadKey"] != "metadata" {
		t.Errorf("descriptor = %#v", descriptor)
	}
	if descriptor["searchFilter"] == nil {
		t.Errorf("descriptor = %#v, want the search filter carried", descriptor)
	}
	encoded, _ := json.Marshal(descriptor)
	if strings.Contains(string(encoded), "qd-secret-key") || strings.Contains(string(encoded), "qdrant.example.com") {
		t.Fatalf("descriptor carries the credential's key or URL: %s", encoded)
	}

	// Without embeddings the store names the port to fix.
	_, err = qdrantExecutor(safehttp.DefaultPolicy()).Execute(context.Background(), qdrantNode(map[string]any{"mode": "retrieve"}),
		workflow.NodeInput{}, qdrantRequest(newQdrantCredentials("https://qdrant.example.com")))
	if err == nil || !strings.Contains(err.Error(), "Embeddings") {
		t.Errorf("Execute(retrieve, no embeddings) = %v, want the embedding port named", err)
	}
}

func TestQdrantRetrieveAsToolSearchesFromTheAgent(t *testing.T) {
	t.Parallel()

	fake := newFakeQdrant(t)
	fake.searchHits = []map[string]any{
		{"id": 1, "score": 0.9, "payload": map[string]any{"text": "Paid leave is 20 days.", "meta": map[string]any{"page": float64(3)}}},
	}
	policy := qdrantPolicy(t, fake.server.URL)
	resolver := newQdrantCredentials(fake.server.URL)
	output, err := qdrantExecutor(policy).Execute(context.Background(), qdrantNode(map[string]any{
		"mode": "retrieve-as-tool", "toolName": "handbook", "toolDescription": "The employee handbook", "topK": float64(3),
		"options": map[string]any{"contentPayloadKey": "text", "metadataPayloadKey": "meta"},
	}), workflow.NodeInput{"embedding": {qdrantEmbeddingsItem(fake.server.URL + "/v1")}}, qdrantRequest(resolver))
	if err != nil {
		t.Fatalf("Execute(retrieve-as-tool) = %v", err)
	}
	descriptor, _ := output[0][0].JSON["$ai"].(map[string]any)
	if descriptor["kind"] != "vectorStore" || descriptor["name"] != "handbook" || descriptor["topK"] != 3 {
		t.Fatalf("descriptor = %#v", descriptor)
	}

	agent := nodes.NewAgentExecutor(nil, policy, nil, nodes.WithAgentVectorStore(nil, nodes.NewEmbeddingsExecutor(policy, availableVectorStub{})))
	tool, err := nodes.VectorStoreToolFromForTest(agent, workflow.IRNode{Name: "AI Agent"}, descriptor, qdrantRequest(resolver))
	if err != nil {
		t.Fatalf("toolFrom = %v: a Qdrant store needs no internal vector store", err)
	}
	result, err := tool.Invoke(context.Background(), json.RawMessage(`{"query":"How much leave?"}`))
	if err != nil {
		t.Fatalf("Invoke = %v", err)
	}
	var found struct {
		Matches []struct {
			ID       string         `json:"id"`
			Text     string         `json:"text"`
			Metadata map[string]any `json:"metadata"`
		} `json:"matches"`
	}
	if err := json.Unmarshal([]byte(result), &found); err != nil || len(found.Matches) != 1 {
		t.Fatalf("result = %s (%v)", result, err)
	}
	if found.Matches[0].Text != "Paid leave is 20 days." || found.Matches[0].Metadata["page"] != float64(3) || found.Matches[0].ID != "1" {
		t.Errorf("match = %+v, want the payload read through the node's own keys", found.Matches[0])
	}
	if search := fake.searches[0]; search["limit"] != float64(3) {
		t.Errorf("search = %#v, want the tool's limit", search)
	}
}

func TestQdrantRefusesALoopbackPortThePolicyDoesNotList(t *testing.T) {
	t.Parallel()

	allowed := newFakeQdrant(t)
	other := newFakeQdrant(t)
	// Only the allowed stub's exact host:port is let through; the credential
	// names the other stub, on another loopback port.
	policy := qdrantPolicy(t, allowed.server.URL)
	input := workflow.NodeInput{
		"embedding": {qdrantEmbeddingsItem(allowed.server.URL + "/v1")},
		"document":  {{JSON: map[string]any{"pageContent": "hello"}}},
	}
	_, err := qdrantExecutor(policy).Execute(context.Background(), qdrantNode(map[string]any{"mode": "insert"}), input,
		qdrantRequest(newQdrantCredentials(other.server.URL)))
	if err == nil || !strings.Contains(err.Error(), safehttp.ErrBlocked.Error()) {
		t.Fatalf("Execute = %v, want the outbound policy's refusal", err)
	}
	if requests, _ := other.snapshot(); len(requests) != 0 {
		t.Fatalf("the unlisted port was reached: %v", requests)
	}

	// The agent's retriever is held to the same policy.
	agent := nodes.NewAgentExecutor(nil, policy, nil, nodes.WithAgentVectorStore(nil, nodes.NewEmbeddingsExecutor(policy, availableVectorStub{})))
	tool, err := nodes.VectorStoreToolFromForTest(agent, workflow.IRNode{Name: "AI Agent"}, map[string]any{
		"kind": "vectorStore", "name": "handbook", "nodeName": "Qdrant", "backend": "qdrant", "collection": "handbook",
		"credentialId": "cred-qdrant", "embeddings": qdrantEmbeddingsItem(allowed.server.URL + "/v1").JSON["$ai"],
	}, qdrantRequest(newQdrantCredentials(other.server.URL)))
	if err != nil {
		t.Fatalf("toolFrom = %v", err)
	}
	_, err = tool.Invoke(context.Background(), json.RawMessage(`{"query":"anything"}`))
	if err == nil || !strings.Contains(err.Error(), safehttp.ErrBlocked.Error()) {
		t.Fatalf("Invoke = %v, want the outbound policy's refusal", err)
	}
	if requests, _ := other.snapshot(); len(requests) != 0 {
		t.Fatalf("the unlisted port was reached from the agent: %v", requests)
	}
}

func TestQdrantHoldsTheKeyToTheCredentialsDomains(t *testing.T) {
	t.Parallel()

	fake := newFakeQdrant(t)
	policy := qdrantPolicy(t, fake.server.URL)
	_, err := qdrantExecutor(policy).Execute(context.Background(), qdrantNode(map[string]any{"mode": "load", "prompt": "q"}),
		workflow.NodeInput{"embedding": {qdrantEmbeddingsItem(fake.server.URL + "/v1")}},
		qdrantRequest(newQdrantCredentials(fake.server.URL, "qdrant.example.com")))
	if err == nil || !strings.Contains(err.Error(), "not allowed for host") {
		t.Fatalf("Execute = %v, want the credential's domain scope to refuse", err)
	}
	if requests, _ := fake.snapshot(); len(requests) != 0 {
		t.Fatalf("Qdrant was reached outside the credential's scope: %v", requests)
	}
}

func TestQdrantNamesWhatItAnsweredAndNeverTheKey(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/embeddings") {
			fmt.Fprint(w, `{"data":[{"embedding":[1,0,0],"index":0}]}`)
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"status":{"error":"Wrong input: Vector dimension error: expected dim: 4, got 3 (key qd-secret-key)"}}`)
	}))
	t.Cleanup(server.Close)
	_, err := qdrantExecutor(qdrantPolicy(t, server.URL)).Execute(context.Background(), qdrantNode(map[string]any{"mode": "load", "prompt": "q"}),
		workflow.NodeInput{"embedding": {qdrantEmbeddingsItem(server.URL + "/v1")}},
		qdrantRequest(newQdrantCredentials(server.URL)))
	if err == nil || !strings.Contains(err.Error(), "400") || !strings.Contains(err.Error(), "Vector dimension error") {
		t.Fatalf("Execute = %v, want Qdrant's status and reason", err)
	}
	if strings.Contains(err.Error(), "qd-secret-key") {
		t.Fatalf("error carries the key: %v", err)
	}
}

// qdrantAnswerDocument is Manual → AI Agent with a Vector Store Tool whose
// store is a Qdrant store in retrieve mode: the retrieval half of n8n's
// Qdrant RAG templates.
func qdrantAnswerDocument(providerURL string) workflow.Document {
	document := answerToolDocument(providerURL)
	for index := range document.Nodes {
		if document.Nodes[index].ID == "store" {
			document.Nodes[index] = workflow.Node{
				ID: "store", Name: "Qdrant Vector Store", Type: nodes.VectorStoreQdrantNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{
					"mode":             "retrieve",
					"qdrantCollection": property.WriteLocator(property.Locator{Mode: "list", Value: "handbook"}),
				},
				Credentials: map[string]string{nodes.QdrantCredentialType: "cred-qdrant"},
			}
		}
	}
	return document
}

func TestAgentAnswersThroughAVectorStoreToolOverAQdrantStore(t *testing.T) {
	t.Parallel()

	provider := newAnswerToolProvider(t, []string{
		assistantToolCalls(`{"name":"hr_policies","arguments":"{\"query\":\"How many days of leave?\"}"}`),
		assistantAnswer("Twenty days, per the handbook."),
		assistantAnswer("You get 20 days of paid leave."),
	})
	fake := newFakeQdrant(t)
	fake.searchHits = []map[string]any{
		{"id": 1, "score": 0.9, "payload": map[string]any{"content": "Paid leave is 20 days per calendar year.", "metadata": map[string]any{}}},
	}
	registry := aiRegistry(t)
	if err := nodes.RegisterVectorNodes(registry, ""); err != nil {
		t.Fatalf("RegisterVectorNodes() error = %v", err)
	}
	ir, err := workflow.Compile(qdrantAnswerDocument(provider.server.URL), registry)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	policy := qdrantPolicy(t, provider.server.URL, fake.server.URL)
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, policy, sqlGuard(), ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	result, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{
		Input:       workflow.Item{JSON: map[string]any{}},
		Credentials: newQdrantCredentials(fake.server.URL),
		Execution:   engine.ExecutionContext{ID: "exec-qdrant", TenantID: "tenant-qdrant", WorkflowID: "wf_answer_tool"},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	agentOutput := result.Output["agent"]
	if len(agentOutput) == 0 || len(agentOutput[0]) == 0 || agentOutput[0][0].JSON["output"] != "You get 20 days of paid leave." {
		t.Fatalf("agent output = %#v, want the final answer", agentOutput)
	}
	if len(fake.searches) != 1 || fake.searches[0]["limit"] != float64(2) {
		t.Fatalf("searches = %#v, want one search with the tool's topK", fake.searches)
	}
	chats := provider.recordedChats()
	if len(chats) != 3 || !strings.Contains(chats[1], "Paid leave is 20 days per calendar year.") {
		t.Fatalf("chats = %v, want the tool's model to answer from Qdrant's passage", chats)
	}
}

func TestQdrantStoreCompilesOnlyWithItsCredential(t *testing.T) {
	t.Parallel()

	registry := aiRegistry(t)
	document := qdrantAnswerDocument("https://api.openai.com/v1")
	for index := range document.Nodes {
		if document.Nodes[index].ID == "store" {
			document.Nodes[index].Credentials = nil
		}
	}
	_, err := workflow.Compile(document, registry)
	var issues *workflow.ValidationErrors
	if !errors.As(err, &issues) || !strings.Contains(err.Error(), "qdrantApi") {
		t.Fatalf("Compile(no credential) = %v, want the qdrantApi credential named", err)
	}
}

// A collection name is one URL segment, escaped once. Escaped twice, "my docs"
// reached Qdrant as the name "my%20docs": insert made a second collection and
// a collection n8n filled under "my docs" could not be read.
func TestQdrantEscapesTheCollectionNameOnce(t *testing.T) {
	t.Parallel()

	fake := newFakeQdrant(t)
	policy := qdrantPolicy(t, fake.server.URL)
	resolver := newQdrantCredentials(fake.server.URL)
	named := func(mode string) workflow.IRNode {
		return qdrantNode(map[string]any{
			"mode": mode, "prompt": "leave",
			"qdrantCollection": property.WriteLocator(property.Locator{Mode: "id", Value: "my docs"}),
		})
	}
	input := workflow.NodeInput{
		"embedding": {qdrantEmbeddingsItem(fake.server.URL + "/v1")},
		"document":  {{JSON: map[string]any{"pageContent": "Paid leave is 20 days."}}},
	}
	if _, err := qdrantExecutor(policy).Execute(context.Background(), named("insert"), input, qdrantRequest(resolver)); err != nil {
		t.Fatalf("Execute(insert) = %v", err)
	}
	if _, err := qdrantExecutor(policy).Execute(context.Background(), named("load"), input, qdrantRequest(resolver)); err != nil {
		t.Fatalf("Execute(getMany) = %v", err)
	}
	if _, created := fake.collections["my docs"]; !created || len(fake.collections) != 1 {
		t.Fatalf("collections = %v, want exactly %q", fake.collections, "my docs")
	}
	if len(fake.points["my docs"]) != 1 || len(fake.searches) != 1 {
		t.Fatalf("points = %v, searches = %v, want the insert and the search on %q", fake.points, fake.searches, "my docs")
	}

	// Below a path prefix (a Qdrant behind a reverse proxy) and with a
	// character outside ASCII, the wire form is the prefix and one escape.
	var (
		mu   sync.Mutex
		uris []string
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/embeddings") {
			fmt.Fprint(w, `{"data":[{"embedding":[1,0,0],"index":0}]}`)
			return
		}
		mu.Lock()
		uris = append(uris, r.RequestURI)
		mu.Unlock()
		fmt.Fprint(w, `{"result":[],"status":"ok"}`)
	}))
	t.Cleanup(server.Close)
	accented := qdrantNode(map[string]any{
		"mode": "load", "prompt": "leave",
		"qdrantCollection": property.WriteLocator(property.Locator{Mode: "id", Value: "café docs"}),
	})
	if _, err := qdrantExecutor(qdrantPolicy(t, server.URL)).Execute(context.Background(), accented,
		workflow.NodeInput{"embedding": {qdrantEmbeddingsItem(server.URL + "/v1")}},
		qdrantRequest(newQdrantCredentials(server.URL+"/qdrant/"))); err != nil {
		t.Fatalf("Execute(getMany, prefixed) = %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if want := "/qdrant/collections/caf%C3%A9%20docs/points/search"; len(uris) != 1 || uris[0] != want {
		t.Errorf("request URIs = %v, want [%s]", uris, want)
	}
}

func TestQdrantRefusesADotSegmentCollection(t *testing.T) {
	t.Parallel()

	definition, found := aiRegistry(t).Get(nodes.VectorStoreQdrantNodeType, workflow.V(1))
	if !found {
		t.Fatal("the Qdrant vector store is not registered")
	}
	fake := newFakeQdrant(t)
	policy := qdrantPolicy(t, fake.server.URL)
	resolver := newQdrantCredentials(fake.server.URL)
	for _, name := range []string{".", ".."} {
		collection := property.WriteLocator(property.Locator{Mode: "id", Value: name})
		if err := definition.Validate(workflow.Node{Parameters: map[string]any{"qdrantCollection": collection}}); err == nil {
			t.Errorf("Validate(%q) = nil, want the name refused", name)
		}
		_, err := qdrantExecutor(policy).Execute(context.Background(), qdrantNode(map[string]any{"mode": "load", "prompt": "q", "qdrantCollection": collection}),
			workflow.NodeInput{"embedding": {qdrantEmbeddingsItem(fake.server.URL + "/v1")}}, qdrantRequest(resolver))
		if err == nil || !strings.Contains(err.Error(), "not a collection name") {
			t.Errorf("Execute(%q) = %v, want the name refused", name, err)
		}
		// A descriptor that reaches the agent some other way is held to it too.
		agent := nodes.NewAgentExecutor(nil, policy, nil, nodes.WithAgentVectorStore(nil, nodes.NewEmbeddingsExecutor(policy, availableVectorStub{})))
		_, err = nodes.VectorStoreToolFromForTest(agent, workflow.IRNode{Name: "AI Agent"}, map[string]any{
			"kind": "vectorStore", "name": "handbook", "backend": "qdrant", "collection": name, "credentialId": "cred-qdrant",
		}, qdrantRequest(resolver))
		if err == nil || !strings.Contains(err.Error(), "not a collection name") {
			t.Errorf("toolFrom(%q) = %v, want the name refused", name, err)
		}
	}
	if requests, _ := fake.snapshot(); len(requests) != 0 {
		t.Fatalf("Qdrant was reached for a dot-segment collection: %v", requests)
	}
	// Written as an expression, the name is only known at run time.
	expressionName := property.WriteLocator(property.Locator{Mode: "id", Value: "={{ $json.collection }}"})
	if err := definition.Validate(workflow.Node{Parameters: map[string]any{"qdrantCollection": expressionName}}); err != nil {
		t.Errorf("Validate(expression) = %v, want nil", err)
	}
}

// A large ingest is several upserts of at most 100 points, in order, and every
// one carries the key.
func TestQdrantInsertUpsertsInBatches(t *testing.T) {
	t.Parallel()

	fake := newFakeQdrant(t)
	policy := qdrantPolicy(t, fake.server.URL)
	documents := make([]workflow.Item, 0, 250)
	for index := range 250 {
		documents = append(documents, workflow.Item{JSON: map[string]any{"pageContent": fmt.Sprintf("chunk %d", index), "id": fmt.Sprint(index)}})
	}
	output, err := qdrantExecutor(policy).Execute(context.Background(), qdrantNode(map[string]any{"mode": "insert"}),
		workflow.NodeInput{"embedding": {qdrantEmbeddingsItem(fake.server.URL + "/v1")}, "document": documents},
		qdrantRequest(newQdrantCredentials(fake.server.URL)))
	if err != nil {
		t.Fatalf("Execute(insert) = %v", err)
	}
	if len(output[0]) != 250 {
		t.Errorf("output = %d items, want one per document", len(output[0]))
	}
	requests, keys := fake.snapshot()
	upserts := 0
	for _, request := range requests {
		if strings.HasPrefix(request, "PUT /collections/handbook/points") {
			upserts++
		}
	}
	if upserts != 3 {
		t.Errorf("requests = %v, want three upserts (100, 100, 50)", requests)
	}
	points := fake.points["handbook"]
	if len(points) != 250 || points[0]["id"] != float64(0) || points[249]["id"] != float64(249) {
		t.Fatalf("points = %d, want all 250 in order", len(points))
	}
	for _, key := range keys {
		if key != "qd-secret-key" {
			t.Fatalf("api-key header = %q on some request, want it on every one", key)
		}
	}
}

// The collection check tells a missing collection (create it) from any other
// refusal (stop), and a collection another run created first is not an error.
func TestQdrantCollectionCreationEdges(t *testing.T) {
	t.Parallel()

	serve := func(t *testing.T, getStatus, putStatus int) (*httptest.Server, *[]string) {
		t.Helper()
		var (
			mu       sync.Mutex
			requests []string
		)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if strings.HasSuffix(r.URL.Path, "/embeddings") {
				fmt.Fprint(w, `{"data":[{"embedding":[1,0,0],"index":0}]}`)
				return
			}
			mu.Lock()
			requests = append(requests, r.Method+" "+r.URL.Path)
			mu.Unlock()
			switch {
			case r.Method == http.MethodGet:
				w.WriteHeader(getStatus)
				fmt.Fprint(w, `{"status":{"error":"refused"}}`)
			case r.Method == http.MethodPut && !strings.HasSuffix(r.URL.Path, "/points"):
				w.WriteHeader(putStatus)
				fmt.Fprint(w, `{"status":{"error":"Collection handbook already exists!"}}`)
			default:
				fmt.Fprint(w, `{"result":{"status":"completed"},"status":"ok"}`)
			}
		}))
		t.Cleanup(server.Close)
		return server, &requests
	}
	insert := func(server *httptest.Server) error {
		_, err := qdrantExecutor(qdrantPolicy(t, server.URL)).Execute(context.Background(), qdrantNode(map[string]any{"mode": "insert"}),
			workflow.NodeInput{
				"embedding": {qdrantEmbeddingsItem(server.URL + "/v1")},
				"document":  {{JSON: map[string]any{"pageContent": "hello"}}},
			}, qdrantRequest(newQdrantCredentials(server.URL)))
		return err
	}

	raced, racedRequests := serve(t, http.StatusNotFound, http.StatusConflict)
	if err := insert(raced); err != nil {
		t.Fatalf("insert after a create race = %v, want the existing collection used", err)
	}
	if got := strings.Join(*racedRequests, ","); got != "GET /collections/handbook,PUT /collections/handbook,PUT /collections/handbook/points" {
		t.Errorf("requests = %s, want check, create, upsert", got)
	}

	forbidden, forbiddenRequests := serve(t, http.StatusForbidden, http.StatusOK)
	err := insert(forbidden)
	if err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("insert with a refused check = %v, want Qdrant's 403", err)
	}
	if got := strings.Join(*forbiddenRequests, ","); got != "GET /collections/handbook" {
		t.Errorf("requests = %s, want no create or upsert after a 403", got)
	}

	failed, _ := serve(t, http.StatusNotFound, http.StatusBadRequest)
	if err := insert(failed); err == nil || !strings.Contains(err.Error(), "create the Qdrant collection") {
		t.Fatalf("insert with a refused create = %v, want the create named", err)
	}
}

func TestQdrantInsertRefusesMixedOrMissingVectors(t *testing.T) {
	t.Parallel()

	fake := newFakeQdrant(t)
	policy := qdrantPolicy(t, fake.server.URL)
	resolver := newQdrantCredentials(fake.server.URL)
	mixed := workflow.NodeInput{"main": {
		{JSON: map[string]any{"pageContent": "a", "embedding": []any{1.0, 0.0, 0.0}}},
		{JSON: map[string]any{"pageContent": "b", "embedding": []any{1.0, 0.0}}},
	}}
	_, err := qdrantExecutor(policy).Execute(context.Background(), qdrantNode(map[string]any{"mode": "insert"}), mixed, qdrantRequest(resolver))
	if err == nil || !strings.Contains(err.Error(), "2-dimension") {
		t.Errorf("Execute(mixed dimensions) = %v, want the second item named", err)
	}
	bare := workflow.NodeInput{"main": {{JSON: map[string]any{"pageContent": "a"}}}}
	_, err = qdrantExecutor(policy).Execute(context.Background(), qdrantNode(map[string]any{"mode": "insert"}), bare, qdrantRequest(resolver))
	if err == nil || !strings.Contains(err.Error(), "no embedding vector") {
		t.Errorf("Execute(no vectors) = %v, want the Embeddings sub-node asked for", err)
	}
	if requests, _ := fake.snapshot(); len(requests) != 0 {
		t.Fatalf("Qdrant was reached for documents that cannot be stored: %v", requests)
	}
}

// Distinct document ids stay distinct points: a number keeps its own id only
// in its canonical spelling, a UUID is kept in its canonical form, and the
// same text id maps to the same point on every insert.
func TestQdrantPointIDsNeverMergeDistinctDocuments(t *testing.T) {
	t.Parallel()

	fake := newFakeQdrant(t)
	policy := qdrantPolicy(t, fake.server.URL)
	documents := []workflow.Item{
		{JSON: map[string]any{"pageContent": "seven", "id": "7"}},
		{JSON: map[string]any{"pageContent": "double-oh seven", "id": "007"}},
		{JSON: map[string]any{"pageContent": "upper", "id": "8B8F2E1C-0000-4000-8000-000000000001"}},
		{JSON: map[string]any{"pageContent": "too big", "id": "18446744073709551616"}},
	}
	if _, err := qdrantExecutor(policy).Execute(context.Background(), qdrantNode(map[string]any{"mode": "insert"}),
		workflow.NodeInput{"embedding": {qdrantEmbeddingsItem(fake.server.URL + "/v1")}, "document": documents},
		qdrantRequest(newQdrantCredentials(fake.server.URL))); err != nil {
		t.Fatalf("Execute(insert) = %v", err)
	}
	points := fake.points["handbook"]
	if len(points) != 4 {
		t.Fatalf("points = %d, want four", len(points))
	}
	namespace := uuid.MustParse("6f0c6a1e-2b7e-4f53-9a1d-6b8f0d3c2a41")
	want := []any{
		float64(7),
		uuid.NewSHA1(namespace, []byte("007")).String(),
		"8b8f2e1c-0000-4000-8000-000000000001",
		uuid.NewSHA1(namespace, []byte("18446744073709551616")).String(),
	}
	for index, id := range want {
		if points[index]["id"] != id {
			t.Errorf("point %d id = %#v, want %#v", index, points[index]["id"], id)
		}
	}
}

// A re-run replaces the points it wrote. The id a data loader keeps in the
// metadata names them, each later chunk numbered, and a number is an id too.
// Not a case of the test above, which inserts once.
func TestQdrantRerunReplacesTheDocumentsItWrote(t *testing.T) {
	t.Parallel()

	fake := newFakeQdrant(t)
	policy := qdrantPolicy(t, fake.server.URL)
	documents := []workflow.Item{
		{JSON: map[string]any{"pageContent": "one", "metadata": map[string]any{"id": "file-1"}}},
		{JSON: map[string]any{"pageContent": "two", "metadata": map[string]any{"id": "file-1"}}},
		{JSON: map[string]any{"pageContent": "numbered", "id": 7.0}},
	}
	for range 2 {
		if _, err := qdrantExecutor(policy).Execute(context.Background(), qdrantNode(map[string]any{"mode": "insert"}),
			workflow.NodeInput{"embedding": {qdrantEmbeddingsItem(fake.server.URL + "/v1")}, "document": documents},
			qdrantRequest(newQdrantCredentials(fake.server.URL))); err != nil {
			t.Fatalf("Execute(insert) = %v", err)
		}
	}
	points := fake.points["handbook"]
	for index := range documents {
		if points[index]["id"] != points[index+len(documents)]["id"] {
			t.Errorf("point %d id = %v, then %v on the re-run", index, points[index]["id"], points[index+len(documents)]["id"])
		}
	}
	if points[0]["id"] == points[1]["id"] {
		t.Error("two chunks of one document share a point")
	}
}
