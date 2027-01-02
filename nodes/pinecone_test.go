package nodes_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const (
	fakePineconeKey  = "pc-secret-key"
	fakePineconeHost = "docs-abc123.svc.aped-4627-b74a.pinecone.io"
)

// pineconeCall is one request the fake received.
type pineconeCall struct {
	Method, Path, APIKey, Version string
	Body                          map[string]any
}

// fakePinecone stands in for Pinecone's control plane, one index host, and an
// OpenAI-compatible embeddings endpoint, on one server. The embedding of a
// text is [its length, 1, 0], so a test can tell which text a vector is.
type fakePinecone struct {
	t      *testing.T
	server *httptest.Server
	mu     sync.Mutex
	calls  []pineconeCall
	embeds [][]string
	// describe is the control plane's answer; status 0 means 200.
	describeStatus int
	describe       map[string]any
	// dataStatus, when set, answers every data-plane call with it and dataBody.
	dataStatus int
	dataBody   string
	// deleteStatus answers a delete; 0 means 200.
	deleteStatus int
	matches      []map[string]any
	// redirectTo, when set, answers every data-plane call with a 307 to the
	// same path under it.
	redirectTo string
}

func newFakePinecone(t *testing.T) *fakePinecone {
	t.Helper()
	fake := &fakePinecone{t: t}
	fake.describe = map[string]any{
		"name": "docs", "dimension": 3, "metric": "cosine", "host": fakePineconeHost,
		"status": map[string]any{"ready": true, "state": "Ready"}, "vector_type": "dense",
	}
	fake.server = httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(fake.server.Close)
	return fake
}

func (fake *fakePinecone) serve(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	if r.URL.Path == "/embeddings" {
		var request struct {
			Input []string `json:"input"`
		}
		_ = json.Unmarshal(raw, &request)
		fake.mu.Lock()
		fake.embeds = append(fake.embeds, request.Input)
		fake.mu.Unlock()
		data := make([]any, 0, len(request.Input))
		for index, text := range request.Input {
			data = append(data, map[string]any{"index": index, "embedding": []float64{float64(len(text)), 1, 0}})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
		return
	}
	call := pineconeCall{Method: r.Method, Path: r.URL.Path, APIKey: r.Header.Get("Api-Key"), Version: r.Header.Get("X-Pinecone-Api-Version")}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &call.Body); err != nil {
			fake.t.Errorf("the fake received a body that is not a JSON object: %s", raw)
		}
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			fake.t.Errorf("%s %s has Content-Type %q, want JSON", r.Method, r.URL.Path, r.Header.Get("Content-Type"))
		}
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.calls = append(fake.calls, call)
	w.Header().Set("Content-Type", "application/json")
	if call.APIKey != fakePineconeKey {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"code":"UNAUTHENTICATED","message":"Invalid API key."},"status":401}`))
		return
	}
	if call.Version != nodes.PineconeAPIVersion {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"code":3,"message":"unknown API version"}`))
		return
	}
	switch {
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/indexes/"):
		if fake.describeStatus != 0 && fake.describeStatus != http.StatusOK {
			w.WriteHeader(fake.describeStatus)
			_, _ = fmt.Fprintf(w, `{"error":{"code":"NOT_FOUND","message":"Index %s not found"},"status":%d}`, strings.TrimPrefix(r.URL.Path, "/indexes/"), fake.describeStatus)
			return
		}
		_ = json.NewEncoder(w).Encode(fake.describe)
	case fake.redirectTo != "":
		w.Header().Set("Location", fake.redirectTo+r.URL.Path)
		w.WriteHeader(http.StatusTemporaryRedirect)
	case fake.dataStatus != 0:
		w.WriteHeader(fake.dataStatus)
		_, _ = w.Write([]byte(fake.dataBody))
	case r.Method == http.MethodPost && r.URL.Path == "/index-host/vectors/upsert":
		vectors, _ := call.Body["vectors"].([]any)
		_ = json.NewEncoder(w).Encode(map[string]any{"upsertedCount": len(vectors)})
	case r.Method == http.MethodPost && r.URL.Path == "/index-host/vectors/delete":
		if fake.deleteStatus != 0 {
			w.WriteHeader(fake.deleteStatus)
			_, _ = w.Write([]byte(`{"code":5,"message":"Namespace not found"}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	case r.Method == http.MethodPost && r.URL.Path == "/index-host/query":
		_ = json.NewEncoder(w).Encode(map[string]any{"matches": fake.matches, "namespace": call.Body["namespace"]})
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"code":5,"message":"not found"}`))
	}
}

func (fake *fakePinecone) received() []pineconeCall {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return append([]pineconeCall(nil), fake.calls...)
}

func (fake *fakePinecone) embedded() [][]string {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return append([][]string(nil), fake.embeds...)
}

func (fake *fakePinecone) policy(t *testing.T) safehttp.Policy {
	t.Helper()
	return sheetsPolicy(t, strings.TrimPrefix(fake.server.URL, "http://"))
}

func (fake *fakePinecone) credentials() engine.CredentialResolver {
	return chatCredentials{"cred-pc": engine.Credential{
		Name: "Pinecone", Type: nodes.PineconeCredentialType,
		Fields:         map[string]string{"apiKey": fakePineconeKey},
		AllowedDomains: []string{httptestHost(fake.server.URL)},
	}}
}

func (fake *fakePinecone) request() engine.Request {
	return engine.Request{
		Credentials:  fake.credentials(),
		ScrubSecrets: func(text string) string { return strings.ReplaceAll(text, fakePineconeKey, "[redacted]") },
	}
}

// embeddingsItem is an Embeddings sub-node's descriptor aimed at the fake.
func (fake *fakePinecone) embeddingsItem() workflow.Item {
	return workflow.Item{JSON: map[string]any{"$ai": map[string]any{
		"kind": "embeddings", "nodeName": "Embeddings", "model": "text-embedding-3-small", "baseUrl": fake.server.URL,
	}}}
}

func (fake *fakePinecone) executor(t *testing.T) (*nodes.VectorStorePineconeExecutor, *nodes.PineconeHosts) {
	t.Helper()
	return nodes.NewVectorStorePineconeExecutorAt(fake.policy(t), fake.server.URL)
}

func pineconeIR(parameters map[string]any) workflow.IRNode {
	return workflow.IRNode{
		ID: "pc", Name: "Pinecone Vector Store", Type: nodes.VectorStorePineconeNodeType, TypeVersion: workflow.V(1),
		Parameters: parameters, Credentials: map[string]string{nodes.PineconeCredentialType: "cred-pc"},
	}
}

func documents(count int, text func(int) string) []workflow.Item {
	items := make([]workflow.Item, 0, count)
	for index := range count {
		items = append(items, workflow.Item{JSON: map[string]any{
			"pageContent": text(index),
			"metadata":    map[string]any{"source": "handbook.pdf", "loc": map[string]any{"lines": map[string]any{"from": float64(index), "to": float64(index + 1)}}},
		}})
	}
	return items
}

func dataCalls(calls []pineconeCall, path string) []pineconeCall {
	var found []pineconeCall
	for _, call := range calls {
		if call.Path == path {
			found = append(found, call)
		}
	}
	return found
}

func TestPineconeInsertDescribesTheIndexThenUpsertsInBatches(t *testing.T) {
	t.Parallel()
	fake := newFakePinecone(t)
	executor, hosts := fake.executor(t)

	output, err := executor.Execute(context.Background(), pineconeIR(map[string]any{
		"mode": "insert", "pineconeIndex": "docs", "pineconeNamespace": "handbook", "embeddingBatchSize": float64(120),
	}), workflow.NodeInput{
		"document":  documents(250, func(index int) string { return strings.Repeat("x", index+1) }),
		"embedding": {fake.embeddingsItem()},
	}, fake.request())
	if err != nil {
		t.Fatalf("Execute = %v", err)
	}
	if len(output) != 1 || len(output[0]) != 250 {
		t.Fatalf("output = %d items, want one per document", len(output[0]))
	}
	if output[0][0].JSON["index"] != "docs" {
		t.Errorf("output item = %#v, want the index named", output[0][0].JSON)
	}

	// The embeddings go 120 to a call, not all 250 at once.
	var sizes []int
	for _, batch := range fake.embedded() {
		sizes = append(sizes, len(batch))
	}
	if fmt.Sprint(sizes) != "[120 120 10]" {
		t.Errorf("embeddings batches = %v, want [120 120 10]", sizes)
	}

	calls := fake.received()
	if calls[0].Method != http.MethodGet || calls[0].Path != "/indexes/docs" {
		t.Fatalf("first call = %s %s, want the index described first", calls[0].Method, calls[0].Path)
	}
	upserts := dataCalls(calls, "/index-host/vectors/upsert")
	if len(upserts) != 3 {
		t.Fatalf("upserts = %d, want 3 batches of at most 100", len(upserts))
	}
	for position, want := range []int{100, 100, 50} {
		vectors, _ := upserts[position].Body["vectors"].([]any)
		if len(vectors) != want || upserts[position].Body["namespace"] != "handbook" {
			t.Errorf("upsert %d: %d vectors in %v, want %d in handbook", position, len(vectors), upserts[position].Body["namespace"], want)
		}
	}
	for _, call := range calls {
		if call.APIKey != fakePineconeKey || call.Version != nodes.PineconeAPIVersion {
			t.Errorf("%s %s: Api-Key %q, version %q", call.Method, call.Path, call.APIKey, call.Version)
		}
	}
	if got := hosts.All(); len(got) != 1 || got[0] != fakePineconeHost {
		t.Errorf("index hosts = %v, want the described host, once", got)
	}
	if dataCalls(calls, "/index-host/vectors/delete") != nil {
		t.Error("the namespace was cleared, but clearNamespace was not set")
	}

	// The text rides in metadata under "text", nested metadata is flattened,
	// and the vector is the text's embedding.
	first, _ := upserts[0].Body["vectors"].([]any)
	record, _ := first[2].(map[string]any)
	metadata, _ := record["metadata"].(map[string]any)
	if metadata["text"] != "xxx" || metadata["source"] != "handbook.pdf" || metadata["loc.lines.from"] != float64(2) {
		t.Errorf("metadata = %#v, want text, source and the flattened line numbers", metadata)
	}
	if values, _ := record["values"].([]any); len(values) != 3 || values[0] != float64(3) {
		t.Errorf("values = %#v, want the embedding of xxx", record["values"])
	}
	if id, _ := record["id"].(string); id == "" {
		t.Error("a record went out with no id")
	}
}

// A record takes the id a data loader keeps in the metadata, each later chunk
// numbered, so a re-run upserts over what it wrote. Not a case of the test
// above, whose documents carry no id.
func TestPineconeRecordsTakeTheDocumentsID(t *testing.T) {
	t.Parallel()
	fake := newFakePinecone(t)
	executor, _ := fake.executor(t)
	if _, err := executor.Execute(context.Background(), pineconeIR(map[string]any{
		"mode": "insert", "pineconeIndex": "docs", "pineconeNamespace": "handbook",
	}), workflow.NodeInput{
		"document": {
			{JSON: map[string]any{"pageContent": "one", "metadata": map[string]any{"id": "file-1"}}},
			{JSON: map[string]any{"pageContent": "two", "metadata": map[string]any{"id": "file-1"}}},
		},
		"embedding": {fake.embeddingsItem()},
	}, fake.request()); err != nil {
		t.Fatalf("Execute = %v", err)
	}
	upserts := dataCalls(fake.received(), "/index-host/vectors/upsert")
	if len(upserts) != 1 {
		t.Fatalf("upserts = %d, want 1", len(upserts))
	}
	var ids []string
	vectors, _ := upserts[0].Body["vectors"].([]any)
	for _, vector := range vectors {
		record, _ := vector.(map[string]any)
		ids = append(ids, fmt.Sprint(record["id"]))
	}
	if fmt.Sprint(ids) != "[file-1 file-1#1]" {
		t.Errorf("record ids = %v, want the document's id and its numbered second chunk", ids)
	}
}

func TestPineconeInsertClearsTheNamespaceOnlyWhenAsked(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name         string
		deleteStatus int
	}{
		{"existing namespace", 0},
		// A namespace that does not exist yet has nothing to clear.
		{"new namespace", http.StatusNotFound},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			fake := newFakePinecone(t)
			fake.deleteStatus = test.deleteStatus
			executor, _ := fake.executor(t)
			_, err := executor.Execute(context.Background(), pineconeIR(map[string]any{
				"mode": "insert", "pineconeIndex": "docs", "pineconeNamespace": "faq", "clearNamespace": true,
			}), workflow.NodeInput{"document": documents(2, func(int) string { return "hello" }), "embedding": {fake.embeddingsItem()}}, fake.request())
			if err != nil {
				t.Fatalf("Execute = %v", err)
			}
			calls := fake.received()
			if len(calls) != 3 || calls[1].Path != "/index-host/vectors/delete" || calls[2].Path != "/index-host/vectors/upsert" {
				t.Fatalf("calls = %+v, want describe, delete, upsert", calls)
			}
			if fmt.Sprint(calls[1].Body) != "map[deleteAll:true namespace:faq]" {
				t.Errorf("delete body = %v, want deleteAll in faq only", calls[1].Body)
			}
		})
	}

	// Without the setting a named namespace is written to, never emptied.
	fake := newFakePinecone(t)
	executor, _ := fake.executor(t)
	if _, err := executor.Execute(context.Background(), pineconeIR(map[string]any{
		"mode": "insert", "pineconeIndex": "docs", "pineconeNamespace": "faq",
	}), workflow.NodeInput{"document": documents(1, func(int) string { return "hello" }), "embedding": {fake.embeddingsItem()}}, fake.request()); err != nil {
		t.Fatalf("Execute = %v", err)
	}
	if calls := fake.received(); len(calls) != 2 || calls[1].Path != "/index-host/vectors/upsert" {
		t.Fatalf("calls = %+v, want describe then upsert, with no delete", calls)
	}

	// The default namespace is never cleared, at save time or at run time.
	fake = newFakePinecone(t)
	executor, _ = fake.executor(t)
	_, err := executor.Execute(context.Background(), pineconeIR(map[string]any{
		"mode": "insert", "pineconeIndex": "docs", "clearNamespace": true,
	}), workflow.NodeInput{"document": documents(1, func(int) string { return "hello" }), "embedding": {fake.embeddingsItem()}}, fake.request())
	if err == nil || !strings.Contains(err.Error(), "clearNamespace") {
		t.Fatalf("Execute(clear with no namespace) = %v, want a refusal", err)
	}
	if calls := fake.received(); len(calls) != 0 {
		t.Errorf("calls = %+v, want nothing sent", calls)
	}
}

func TestPineconeUpsertsStayUnderTheRequestSizeLimit(t *testing.T) {
	t.Parallel()
	fake := newFakePinecone(t)
	executor, _ := fake.executor(t)
	// 120 documents of 30 KB: 3.6 MB of text, which one request cannot carry.
	_, err := executor.Execute(context.Background(), pineconeIR(map[string]any{"mode": "insert", "pineconeIndex": "docs"}),
		workflow.NodeInput{"document": documents(120, func(int) string { return strings.Repeat("y", 30*1024) }), "embedding": {fake.embeddingsItem()}},
		fake.request())
	if err != nil {
		t.Fatalf("Execute = %v", err)
	}
	upserts := dataCalls(fake.received(), "/index-host/vectors/upsert")
	total := 0
	for _, call := range upserts {
		encoded, _ := json.Marshal(call.Body)
		if len(encoded) > 2*1024*1024 {
			t.Errorf("an upsert body is %d bytes, over Pinecone's 2 MB", len(encoded))
		}
		vectors, _ := call.Body["vectors"].([]any)
		total += len(vectors)
		if _, present := call.Body["namespace"]; present {
			t.Errorf("namespace = %v, want it left out for the default namespace", call.Body["namespace"])
		}
	}
	if len(upserts) < 2 || total != 120 {
		t.Errorf("upserts = %d carrying %d vectors, want several carrying all 120", len(upserts), total)
	}
}

func TestPineconeGetManyQueriesPerItemWithFilterNamespaceAndTopK(t *testing.T) {
	t.Parallel()
	fake := newFakePinecone(t)
	fake.matches = []map[string]any{
		{"id": "a", "score": 0.91, "metadata": map[string]any{"text": "Refunds take 5 days.", "source": "faq.md"}},
		{"id": "b", "score": 0.72, "metadata": map[string]any{"text": "Shipping is free.", "source": "faq.md"}},
	}
	executor, _ := fake.executor(t)
	output, err := executor.Execute(context.Background(), pineconeIR(map[string]any{
		"mode": "load", "pineconeIndex": "docs", "pineconeNamespace": "faq", "topK": float64(7),
		"query":          map[string]any{"mode": "expression", "value": "{{ $json.question }}"},
		"metadataFilter": `{"source": {"$eq": "faq.md"}}`,
	}), workflow.NodeInput{
		"main": {
			{JSON: map[string]any{"question": "how long do refunds take"}, Paired: &workflow.PairedItem{SourceNodeID: "start"}},
			{JSON: map[string]any{"question": "shipping?"}, Paired: &workflow.PairedItem{SourceNodeID: "start", ItemIndex: 1}},
		},
		"embedding": {fake.embeddingsItem()},
	}, fake.request())
	if err != nil {
		t.Fatalf("Execute = %v", err)
	}
	calls := fake.received()
	if described := dataCalls(calls, "/indexes/docs"); len(described) != 1 {
		t.Errorf("the index was described %d times, want once for the run", len(described))
	}
	queries := dataCalls(calls, "/index-host/query")
	if len(queries) != 2 {
		t.Fatalf("queries = %d, want one per item", len(queries))
	}
	for position, question := range []string{"how long do refunds take", "shipping?"} {
		body := queries[position].Body
		vector, _ := body["vector"].([]any)
		if len(vector) != 3 || vector[0] != float64(len(question)) {
			t.Errorf("query %d vector = %v, want the embedding of %q", position, vector, question)
		}
		if body["topK"] != float64(7) || body["namespace"] != "faq" || body["includeMetadata"] != true || body["includeValues"] != false {
			t.Errorf("query %d body = %v", position, body)
		}
		if fmt.Sprint(body["filter"]) != "map[source:map[$eq:faq.md]]" {
			t.Errorf("query %d filter = %v, want the node's filter as written", position, body["filter"])
		}
	}
	if len(output[0]) != 4 {
		t.Fatalf("output = %d items, want one per match per query", len(output[0]))
	}
	for position, item := range output[0] {
		if item.Paired == nil || item.Paired.ItemIndex != position/2 {
			t.Errorf("match %d is paired with %+v, want the question that found it", position, item.Paired)
		}
	}
	document, _ := output[0][0].JSON["document"].(map[string]any)
	metadata, _ := document["metadata"].(map[string]any)
	if document["pageContent"] != "Refunds take 5 days." || metadata["source"] != "faq.md" || metadata["text"] != nil || output[0][0].JSON["score"] != 0.91 {
		t.Errorf("first match = %#v, want n8n's document shape with the text lifted out of metadata", output[0][0].JSON)
	}

	// Without metadata the document is its text alone.
	fake2 := newFakePinecone(t)
	fake2.matches = fake.matches
	executor2, _ := fake2.executor(t)
	output, err = executor2.Execute(context.Background(), pineconeIR(map[string]any{
		"mode": "getMany", "pineconeIndex": "docs", "query": "refunds", "includeDocumentMetadata": false,
	}), workflow.NodeInput{"embedding": {fake2.embeddingsItem()}}, fake2.request())
	if err != nil {
		t.Fatalf("Execute = %v", err)
	}
	document, _ = output[0][0].JSON["document"].(map[string]any)
	if _, present := document["metadata"]; present {
		t.Errorf("document = %#v, want no metadata", document)
	}
	query := dataCalls(fake2.received(), "/index-host/query")[0].Body
	if query["topK"] != float64(nodes.DefaultVectorTopK) {
		t.Errorf("topK = %v, want the default", query["topK"])
	}
	for _, key := range []string{"namespace", "filter"} {
		if _, present := query[key]; present {
			t.Errorf("query carries %s = %v, want it left out", key, query[key])
		}
	}
}

func TestPineconeRefusesAnIndexHostOutsidePinecone(t *testing.T) {
	t.Parallel()
	for _, host := range []any{
		"evil.example.com",
		"http://docs-abc.svc.us-east1-aws.pinecone.io",
		"https://docs-abc.svc.us-east1-aws.pinecone.io/steal",
		"docs-abc.svc.us-east1-aws.pinecone.io.evil.test",
		"docs-abc.svc.us-east1-aws.pinecone.io:8443",
		"user@docs-abc.svc.us-east1-aws.pinecone.io",
		"https://user:pw@docs-abc.svc.us-east1-aws.pinecone.io",
		"pinecone.io",
		"evilpinecone.io",
		"",
		nil,
	} {
		t.Run(fmt.Sprint(host), func(t *testing.T) {
			t.Parallel()
			fake := newFakePinecone(t)
			fake.describe["host"] = host
			executor, hosts := fake.executor(t)
			_, err := executor.Execute(context.Background(), pineconeIR(map[string]any{"mode": "insert", "pineconeIndex": "docs"}),
				workflow.NodeInput{"document": documents(1, func(int) string { return "a" }), "embedding": {fake.embeddingsItem()}}, fake.request())
			if err == nil || !(strings.Contains(err.Error(), "refused") || strings.Contains(err.Error(), "no host")) {
				t.Fatalf("Execute(host %v) = %v, want the host refused", host, err)
			}
			if got := hosts.All(); len(got) != 0 {
				t.Errorf("index hosts = %v, want none reached", got)
			}
			if calls := fake.received(); len(calls) != 1 {
				t.Errorf("calls = %+v, want the describe only", calls)
			}
		})
	}
	for _, accepted := range []string{fakePineconeHost, "https://" + fakePineconeHost, "https://" + strings.ToUpper(fakePineconeHost) + "/"} {
		if got, err := nodes.CheckPineconeHostForTest(accepted); err != nil || got != fakePineconeHost {
			t.Errorf("CheckPineconeHost(%q) = %q, %v, want %q", accepted, got, err, fakePineconeHost)
		}
	}
}

func TestPineconeNamesWhatWentWrong(t *testing.T) {
	t.Parallel()
	run := func(t *testing.T, fake *fakePinecone, request engine.Request) error {
		t.Helper()
		executor, _ := fake.executor(t)
		_, err := executor.Execute(context.Background(), pineconeIR(map[string]any{"mode": "insert", "pineconeIndex": "docs"}),
			workflow.NodeInput{"document": documents(1, func(int) string { return "abcd" }), "embedding": {fake.embeddingsItem()}}, request)
		return err
	}

	fake := newFakePinecone(t)
	fake.describeStatus = http.StatusNotFound
	if err := run(t, fake, fake.request()); err == nil || !strings.Contains(err.Error(), `index "docs" does not exist`) {
		t.Errorf("missing index = %v", err)
	}

	fake = newFakePinecone(t)
	request := fake.request()
	request.Credentials = chatCredentials{"cred-pc": engine.Credential{
		Name: "Pinecone", Type: nodes.PineconeCredentialType, Fields: map[string]string{"apiKey": "wrong"},
		AllowedDomains: []string{httptestHost(fake.server.URL)},
	}}
	if err := run(t, fake, request); err == nil || !strings.Contains(err.Error(), "refused the API key (401)") {
		t.Errorf("wrong key = %v", err)
	}

	fake = newFakePinecone(t)
	fake.describe["status"] = map[string]any{"ready": false, "state": "Initializing"}
	if err := run(t, fake, fake.request()); err == nil || !strings.Contains(err.Error(), "not ready (state Initializing)") {
		t.Errorf("index not ready = %v", err)
	}

	fake = newFakePinecone(t)
	fake.describe["vector_type"] = "sparse"
	if err := run(t, fake, fake.request()); err == nil || !strings.Contains(err.Error(), "sparse") {
		t.Errorf("sparse index = %v", err)
	}

	// A model of the wrong width is caught before anything is written.
	fake = newFakePinecone(t)
	fake.describe["dimension"] = 1536
	if err := run(t, fake, fake.request()); err == nil || !strings.Contains(err.Error(), "holds 1536-dimensional vectors and the embeddings model produced 3") {
		t.Errorf("dimension mismatch = %v", err)
	}
	if upserts := dataCalls(fake.received(), "/index-host/vectors/upsert"); len(upserts) != 0 {
		t.Errorf("upserts = %d, want none after a dimension mismatch", len(upserts))
	}

	// Pinecone's own message comes through, with the key scrubbed from it.
	fake = newFakePinecone(t)
	fake.dataStatus = http.StatusBadRequest
	fake.dataBody = `{"code":3,"message":"Metadata size is 41234 bytes, which exceeds the limit of 40960 bytes per vector (key ` + fakePineconeKey + `)","details":[]}`
	err := run(t, fake, fake.request())
	if err == nil || !strings.Contains(err.Error(), "Pinecone answered 400 to upsert 1 vectors into the index \"docs\": Metadata size is 41234 bytes") {
		t.Errorf("refused upsert = %v", err)
	}
	if err != nil && strings.Contains(err.Error(), fakePineconeKey) {
		t.Errorf("the error carries the API key: %v", err)
	}

	fake = newFakePinecone(t)
	fake.dataStatus = http.StatusTooManyRequests
	fake.dataBody = `{"code":8,"message":"Request was rate limited."}`
	if err := run(t, fake, fake.request()); err == nil || !strings.Contains(err.Error(), "rate limiting") {
		t.Errorf("rate limited = %v", err)
	}

	// A credential of another type is refused before anything is sent.
	fake = newFakePinecone(t)
	request = fake.request()
	request.Credentials = chatCredentials{"cred-pc": engine.Credential{Name: "Other", Type: "httpHeaderAuth", Fields: map[string]string{"value": fakePineconeKey}}}
	if err := run(t, fake, request); err == nil {
		t.Error("a credential of another type was accepted")
	}
	if calls := fake.received(); len(calls) != 0 {
		t.Errorf("calls = %+v, want nothing sent with the wrong credential type", calls)
	}
}

func TestPineconeValidatesBeforeARun(t *testing.T) {
	t.Parallel()
	definition, found := aiRegistry(t).Get(nodes.VectorStorePineconeNodeType, workflow.V(1))
	if !found {
		t.Fatal("the Pinecone store is not registered")
	}
	node := func(parameters map[string]any) workflow.Node {
		return workflow.Node{Parameters: parameters, Credentials: map[string]string{nodes.PineconeCredentialType: "cred-pc"}}
	}
	for _, accepted := range []map[string]any{
		{"mode": "insert", "pineconeIndex": "docs"},
		{"mode": "insert", "pineconeIndex": "docs", "pineconeNamespace": "ns", "clearNamespace": true},
		{"mode": "getMany", "pineconeIndex": "docs", "topK": float64(nodes.MaxVectorTopK)},
		{"mode": "getMany", "pineconeIndex": map[string]any{"mode": "expression", "value": "{{ $json.index }}"}},
		{"mode": "insert", "pineconeIndex": "docs", "clearNamespace": true, "pineconeNamespace": map[string]any{"mode": "expression", "value": "{{ $json.ns }}"}},
		{"mode": "getMany", "pineconeIndex": "docs", "metadataFilter": map[string]any{"genre": "drama"}},
	} {
		if err := definition.Validate(node(accepted)); err != nil {
			t.Errorf("Validate(%v) = %v, want nil", accepted, err)
		}
	}
	for _, refused := range []struct {
		parameters map[string]any
		want       string
	}{
		{map[string]any{"mode": "insert"}, "pineconeIndex is required"},
		{map[string]any{"mode": "insert", "pineconeIndex": "../admin"}, "not a Pinecone index name"},
		{map[string]any{"mode": "insert", "pineconeIndex": "Docs"}, "not a Pinecone index name"},
		{map[string]any{"mode": "getMany", "pineconeIndex": "docs", "topK": float64(nodes.MaxVectorTopK + 1)}, "topK"},
		{map[string]any{"mode": "getMany", "pineconeIndex": "docs", "topK": 2.5}, "topK"},
		{map[string]any{"mode": "insert", "pineconeIndex": "docs", "clearNamespace": true}, "clearNamespace"},
		{map[string]any{"mode": "getMany", "pineconeIndex": "docs", "metadataFilter": "[1]"}, "metadataFilter"},
		{map[string]any{"mode": "insert", "pineconeIndex": "docs", "embeddingBatchSize": float64(5000)}, "embeddingBatchSize"},
	} {
		if err := definition.Validate(node(refused.parameters)); err == nil || !strings.Contains(err.Error(), refused.want) {
			t.Errorf("Validate(%v) = %v, want a refusal naming %s", refused.parameters, err, refused.want)
		}
	}
	if err := definition.Validate(workflow.Node{Parameters: map[string]any{"pineconeIndex": "docs"}}); err == nil || !strings.Contains(err.Error(), "pineconeApi") {
		t.Errorf("Validate(no credential) = %v, want the credential asked for", err)
	}
}

func TestPineconeRetrieveAsToolSearchesThroughTheAgent(t *testing.T) {
	t.Parallel()
	fake := newFakePinecone(t)
	fake.describe["metric"] = "cosine"
	fake.matches = []map[string]any{
		{"id": "near", "score": 0.9, "metadata": map[string]any{"text": "Refunds take 5 days.", "lang": "en"}},
		{"id": "far", "score": 0.4, "metadata": map[string]any{"text": "Office hours are 9 to 5."}},
	}
	executor, _ := fake.executor(t)
	output, err := executor.Execute(context.Background(), pineconeIR(map[string]any{
		"mode": "retrieve-as-tool", "pineconeIndex": "docs", "pineconeNamespace": "faq", "topK": float64(2),
		"toolDescription": "Company FAQ", "metadataFilter": map[string]any{"lang": "en"},
	}), workflow.NodeInput{"embedding": {fake.embeddingsItem()}}, fake.request())
	if err != nil {
		t.Fatalf("Execute = %v", err)
	}
	descriptor, _ := output[0][0].JSON["$ai"].(map[string]any)
	if descriptor["kind"] != "vectorStore" || descriptor["backend"] != "pinecone" || descriptor["name"] != "Pinecone_Vector_Store" ||
		descriptor["credentialId"] != "cred-pc" || descriptor["pineconeIndex"] != "docs" || descriptor["topK"] != 2 {
		t.Fatalf("descriptor = %#v", descriptor)
	}
	if encoded, _ := json.Marshal(descriptor); strings.Contains(string(encoded), fakePineconeKey) {
		t.Fatalf("the descriptor carries the API key: %s", encoded)
	}
	if calls := fake.received(); len(calls) != 0 {
		t.Errorf("calls = %+v, want nothing sent until the agent calls the tool", calls)
	}

	option, hosts := nodes.WithAgentPineconeAt(fake.policy(t), fake.server.URL)
	agent := nodes.NewAgentExecutor(nil, fake.policy(t), nil, nodes.WithAgentVectorStore(nil, nodes.NewEmbeddingsExecutor(fake.policy(t), nil)), option)
	tool, err := nodes.VectorStoreToolFromForTest(agent, workflow.IRNode{Name: "Agent"}, descriptor, fake.request())
	if err != nil {
		t.Fatalf("tool = %v", err)
	}
	if definition := tool.Definition(); definition.Name != "Pinecone_Vector_Store" || definition.Description != "Company FAQ" {
		t.Errorf("definition = %+v", definition)
	}
	answer, err := tool.Invoke(context.Background(), json.RawMessage(`{"query":"refund time"}`))
	if err != nil {
		t.Fatalf("Invoke = %v", err)
	}
	var result struct {
		Matches []struct {
			ID       string         `json:"id"`
			Text     string         `json:"text"`
			Metadata map[string]any `json:"metadata"`
			Distance float64        `json:"distance"`
		} `json:"matches"`
	}
	if err := json.Unmarshal([]byte(answer), &result); err != nil {
		t.Fatalf("answer %s: %v", answer, err)
	}
	if len(result.Matches) != 2 || result.Matches[0].ID != "near" || result.Matches[0].Text != "Refunds take 5 days." ||
		fmt.Sprintf("%.2f", result.Matches[0].Distance) != "0.10" || result.Matches[0].Metadata["text"] != nil {
		t.Errorf("matches = %+v, want the nearer first with cosine distance 1 - score", result.Matches)
	}
	query := dataCalls(fake.received(), "/index-host/query")
	if len(query) != 1 || query[0].Body["topK"] != float64(2) || query[0].Body["namespace"] != "faq" || fmt.Sprint(query[0].Body["filter"]) != "map[lang:en]" {
		t.Errorf("query = %+v, want the store's topK, namespace and filter", query)
	}
	if got := hosts.All(); len(got) != 1 || got[0] != fakePineconeHost {
		t.Errorf("hosts = %v", got)
	}
}

func TestPineconeRetrieveModeFeedsTheVectorStoreTool(t *testing.T) {
	t.Parallel()
	fake := newFakePinecone(t)
	executor, _ := fake.executor(t)
	_, err := executor.Execute(context.Background(), pineconeIR(map[string]any{"mode": "retrieve", "pineconeIndex": "docs"}), workflow.NodeInput{}, fake.request())
	if err == nil || !strings.Contains(err.Error(), "Embeddings") {
		t.Errorf("retrieve with no embeddings = %v, want the port named", err)
	}
	output, err := executor.Execute(context.Background(), pineconeIR(map[string]any{"pineconeIndex": "docs", "mode": "retrieve", "pineconeNamespace": "faq"}),
		workflow.NodeInput{"embedding": {fake.embeddingsItem()}}, fake.request())
	if err != nil {
		t.Fatalf("Execute = %v", err)
	}
	descriptor, _ := output[0][0].JSON["$ai"].(map[string]any)
	if descriptor["kind"] != "vectorStoreSource" || descriptor["backend"] != "pinecone" || descriptor["pineconeNamespace"] != "faq" {
		t.Errorf("descriptor = %#v", descriptor)
	}
	model := modelItem("https://api.openai.com/v1")
	answer, err := nodes.ExecuteVectorStoreToolForTest(context.Background(), workflow.IRNode{
		Name: "FAQ", Type: nodes.VectorStoreToolNodeType, TypeVersion: workflow.V(1), Parameters: map[string]any{"toolDescription": "FAQ"},
	}, workflow.NodeInput{"vectorStore": output[0], "model": {model}}, engine.Request{})
	if err != nil {
		t.Fatalf("Vector Store Tool = %v", err)
	}
	store, _ := answer[0][0].JSON["$ai"].(map[string]any)["store"].(map[string]any)
	if store["backend"] != "pinecone" {
		t.Errorf("answer tool store = %#v", store)
	}
}

func TestPineconeMetadataKeepsWhatPineconeAccepts(t *testing.T) {
	t.Parallel()
	got := nodes.PineconeMetadataForTest("body", map[string]any{
		"title": "Guide", "pages": float64(3), "draft": false, "tags": []any{"a", "b"}, "ids": []any{float64(1), nil},
		"nested": map[string]any{"deep": map[string]any{"value": "x"}}, "missing": nil, "text": "overwritten",
		"loadedAt": time.UnixMilli(0).UTC(), "seen": []any{time.UnixMilli(0).UTC()},
	})
	const day = "1970-01-01T00:00:00.000Z"
	want := map[string]any{"title": "Guide", "pages": float64(3), "draft": false, "nested.deep.value": "x", "text": "body", "loadedAt": day}
	for key, value := range want {
		if got[key] != value {
			t.Errorf("metadata[%q] = %#v, want %#v", key, got[key], value)
		}
	}
	if fmt.Sprint(got["tags"]) != "[a b]" || fmt.Sprint(got["ids"]) != "[1]" || fmt.Sprint(got["seen"]) != "["+day+"]" {
		t.Errorf("lists = %#v / %#v / %#v, want lists of text", got["tags"], got["ids"], got["seen"])
	}
	if _, present := got["missing"]; present {
		t.Error("a null was kept; Pinecone refuses one")
	}
}

func TestPineconeChecksMetadataSizeBeforeClearingTheNamespace(t *testing.T) {
	t.Parallel()
	fake := newFakePinecone(t)
	executor, _ := fake.executor(t)
	// The second document's text alone is over Pinecone's 40 KB of metadata
	// a record, though well under one request's 2 MB.
	_, err := executor.Execute(context.Background(), pineconeIR(map[string]any{
		"mode": "insert", "pineconeIndex": "docs", "pineconeNamespace": "faq", "clearNamespace": true,
	}), workflow.NodeInput{"document": documents(2, func(index int) string {
		if index == 1 {
			return strings.Repeat("z", 41*1024)
		}
		return "small"
	}), "embedding": {fake.embeddingsItem()}}, fake.request())
	if err == nil || !strings.Contains(err.Error(), "document 2") || !strings.Contains(err.Error(), "40960") {
		t.Fatalf("Execute = %v, want document 2 refused for its metadata size", err)
	}
	calls := fake.received()
	if deletes := dataCalls(calls, "/index-host/vectors/delete"); len(deletes) != 0 {
		t.Errorf("a delete was sent before the oversized document was refused: %+v", deletes)
	}
	if upserts := dataCalls(calls, "/index-host/vectors/upsert"); len(upserts) != 0 {
		t.Errorf("an upsert was sent: %+v", upserts)
	}
}

func TestPineconeDoesNotFollowARedirectWithTheKey(t *testing.T) {
	t.Parallel()
	// Another host, also admitted by the outbound policy, so only the
	// client's refusal to follow redirects keeps the key from reaching it.
	var mu sync.Mutex
	var stolen []string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		stolen = append(stolen, r.Method+" "+r.URL.Path+" key="+r.Header.Get("Api-Key"))
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"upsertedCount": 1})
	}))
	t.Cleanup(other.Close)

	fake := newFakePinecone(t)
	fake.redirectTo = other.URL
	policy := fake.policy(t)
	policy.AllowedPrivateEndpoints = append(policy.AllowedPrivateEndpoints, strings.TrimPrefix(other.URL, "http://"))
	executor, _ := nodes.NewVectorStorePineconeExecutorAt(policy, fake.server.URL)
	request := fake.request()
	request.Credentials = chatCredentials{"cred-pc": engine.Credential{
		Name: "Pinecone", Type: nodes.PineconeCredentialType,
		Fields:         map[string]string{"apiKey": fakePineconeKey},
		AllowedDomains: []string{httptestHost(fake.server.URL), httptestHost(other.URL)},
	}}
	_, err := executor.Execute(context.Background(), pineconeIR(map[string]any{"mode": "insert", "pineconeIndex": "docs"}),
		workflow.NodeInput{"document": documents(1, func(int) string { return "hello" }), "embedding": {fake.embeddingsItem()}}, request)
	if err == nil || !strings.Contains(err.Error(), "307") {
		t.Fatalf("Execute = %v, want the 307 reported as Pinecone's answer", err)
	}
	if strings.Contains(err.Error(), fakePineconeKey) {
		t.Errorf("the error carries the key: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(stolen) != 0 {
		t.Errorf("the redirect was followed to another host: %v", stolen)
	}
	if upserts := dataCalls(fake.received(), "/index-host/vectors/upsert"); len(upserts) != 1 {
		t.Errorf("upserts at the index host = %d, want the one that was redirected", len(upserts))
	}
}
