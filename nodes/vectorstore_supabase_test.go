package nodes_test

// The Supabase Vector Store against in-process stand-ins: one for a Supabase
// project's REST API (PostgREST), answering inserts with the rows it stored
// and the match function with ranked rows, and one for an OpenAI-compatible
// embeddings endpoint. No Supabase account or key is involved.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// Both keys are made up and open nothing: supaSecret has the shape of a
// new-style secret key (not a JWT), supaJWT the shape of a legacy service_role
// JWT whose signature is the text "signature_test".
const (
	supaSecret = "sb_secret_test_6c1f0e9b"
	supaJWT    = "eyJhbGciOiJIUzI1NiJ9.eyJyb2xlIjoic2VydmljZV9yb2xlIn0.c2lnbmF0dXJlX3Rlc3Q"
)

type supaCall struct {
	Method, Path, RawPath, Query string
	Header                       http.Header
	Body                         []byte
}

type supaStub struct {
	*httptest.Server
	mu     sync.Mutex
	calls  []supaCall
	nextID int
	answer func(call supaCall) (int, string)
}

// newSupaStub answers an insert with one {"id": n} per row, and an rpc call
// with what answer returns (an empty list by default).
func newSupaStub(t *testing.T, answer func(call supaCall) (int, string)) *supaStub {
	t.Helper()
	stub := &supaStub{nextID: 100, answer: answer}
	stub.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		call := supaCall{Method: r.Method, Path: r.URL.Path, RawPath: r.URL.EscapedPath(), Query: r.URL.RawQuery, Header: r.Header.Clone(), Body: body}
		stub.mu.Lock()
		stub.calls = append(stub.calls, call)
		stub.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("apikey") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"message":"No API key found in request"}`)
			return
		}
		if stub.answer != nil {
			if status, text := stub.answer(call); status != 0 {
				w.WriteHeader(status)
				_, _ = io.WriteString(w, text)
				return
			}
		}
		if strings.HasPrefix(r.URL.Path, "/rest/v1/rpc/") {
			_, _ = io.WriteString(w, `[]`)
			return
		}
		var rows []map[string]any
		_ = json.Unmarshal(body, &rows)
		stub.mu.Lock()
		ids := make([]map[string]any, 0, len(rows))
		for range rows {
			stub.nextID++
			ids = append(ids, map[string]any{"id": stub.nextID})
		}
		stub.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		encoded, _ := json.Marshal(ids)
		_, _ = w.Write(encoded)
	}))
	t.Cleanup(stub.Close)
	return stub
}

func (stub *supaStub) received() []supaCall {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	return append([]supaCall(nil), stub.calls...)
}

// supaEmbeddings is an OpenAI-compatible embeddings endpoint that answers
// one vector per input text and records the texts.
type supaEmbeddings struct {
	*httptest.Server
	mu     sync.Mutex
	inputs [][]string
}

func newSupaEmbeddings(t *testing.T) *supaEmbeddings {
	t.Helper()
	stub := &supaEmbeddings{}
	stub.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&request)
		stub.mu.Lock()
		stub.inputs = append(stub.inputs, request.Input)
		stub.mu.Unlock()
		data := make([]map[string]any, 0, len(request.Input))
		for index := range request.Input {
			data = append(data, map[string]any{"index": index, "embedding": []float64{float64(index + 1), 0.5, 0.25}})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(stub.Close)
	return stub
}

func hostPort(t *testing.T, raw string) string {
	t.Helper()
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %q: %v", raw, err)
	}
	return parsed.Host
}

// supaPolicy lets through exactly the given loopback endpoints, never the
// private-network switch.
func supaPolicy(t *testing.T, endpoints ...string) safehttp.Policy {
	t.Helper()
	policy := safehttp.DefaultPolicy()
	if policy.AllowPrivateNetworks {
		t.Fatal("the default policy allows private networks, which would make these tests prove nothing")
	}
	for _, endpoint := range endpoints {
		policy.AllowedPrivateEndpoints = append(policy.AllowedPrivateEndpoints, hostPort(t, endpoint))
	}
	return policy
}

// supaRequest resolves "supa" to a Supabase credential for host, with no
// domains typed (so its scope is the host's own), and "cred-key" to the
// embeddings key.
func supaRequest(host, key string, allowed ...string) engine.Request {
	return engine.Request{Credentials: chatCredentials{
		"supa": {
			Name: "Supabase project", Type: nodes.SupabaseCredentialType,
			Fields: map[string]string{"host": host, "serviceRole": key}, AllowedDomains: allowed,
		},
		"cred-key": {
			Name: "Embeddings", Type: "httpBearerAuth",
			Fields: map[string]string{"token": "sk-embed"}, AllowedDomains: []string{"127.0.0.1"},
		},
	}, Execution: agentExecution()}
}

func supaIR(parameters map[string]any) workflow.IRNode {
	return workflow.IRNode{
		ID: "supa", Name: "Supabase Vector Store", Type: nodes.VectorStoreSupabaseNodeType, TypeVersion: workflow.V(1),
		Parameters: parameters, Credentials: map[string]string{nodes.SupabaseCredentialType: "supa"},
	}
}

func supaEmbeddingDescriptor(baseURL string) []workflow.Item {
	return []workflow.Item{{JSON: map[string]any{"$ai": map[string]any{
		"kind": "embeddings", "nodeName": "Embeddings", "model": "text-embedding-3-small",
		"baseUrl": baseURL, "credentialId": "cred-key",
	}}}}
}

func supaExecutor(t *testing.T, endpoints ...string) *nodes.VectorStoreSupabaseExecutor {
	t.Helper()
	policy := supaPolicy(t, endpoints...)
	return nodes.NewVectorStoreSupabaseExecutor(policy, nodes.NewEmbeddingsExecutor(policy, availableVectorStub{}))
}

func supaTableLocator(name string) map[string]any {
	return map[string]any{"__rl": true, "mode": "id", "value": name}
}

// The cluster insert an n8n template wires: documents from a loader on the
// document port, vectors from the embeddings sub-node, one POST of the rows
// to the table with the key in apikey only.
func TestSupabaseStoreInsertsDocumentsAsRows(t *testing.T) {
	t.Parallel()
	supa, embed := newSupaStub(t, nil), newSupaEmbeddings(t)

	input := workflow.NodeInput{
		"document": {
			{JSON: map[string]any{"pageContent": "Leave is 20 days.", "metadata": map[string]any{"source": "handbook", "page": float64(3)}}},
			{JSON: map[string]any{"pageContent": "Remote work needs approval.", "metadata": map[string]any{"source": "policy"}}},
		},
		"embedding": supaEmbeddingDescriptor(embed.URL),
	}
	output, err := supaExecutor(t, supa.URL, embed.URL).Execute(context.Background(),
		supaIR(map[string]any{"mode": "insert", "tableName": supaTableLocator("hr_docs")}), input, supaRequest(supa.URL, supaSecret))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	calls := supa.received()
	if len(calls) != 1 {
		t.Fatalf("Supabase received %d calls, want one insert", len(calls))
	}
	call := calls[0]
	if call.Method != http.MethodPost || call.Path != "/rest/v1/hr_docs" || call.Query != "select=id" {
		t.Errorf("insert went to %s %s?%s, want POST /rest/v1/hr_docs?select=id", call.Method, call.Path, call.Query)
	}
	if call.Header.Get("apikey") != supaSecret {
		t.Errorf("apikey = %q, want the credential's key", call.Header.Get("apikey"))
	}
	if got := call.Header.Get("Authorization"); got != "" {
		t.Errorf("Authorization = %q, want none: a secret key is not a JWT and Supabase reads it from apikey", got)
	}
	if call.Header.Get("Prefer") != "return=representation" || call.Header.Get("Content-Type") != "application/json" {
		t.Errorf("Prefer/Content-Type = %q/%q, want return=representation and JSON", call.Header.Get("Prefer"), call.Header.Get("Content-Type"))
	}
	var rows []map[string]any
	if err := json.Unmarshal(call.Body, &rows); err != nil {
		t.Fatalf("insert body is not a JSON array: %v (%s)", err, call.Body)
	}
	want := `[{"content":"Leave is 20 days.","embedding":[1,0.5,0.25],"metadata":{"page":3,"source":"handbook"}},` +
		`{"content":"Remote work needs approval.","embedding":[2,0.5,0.25],"metadata":{"source":"policy"}}]`
	if got, _ := json.Marshal(rows); string(got) != want {
		t.Errorf("rows = %s\nwant   %s", got, want)
	}
	if len(embed.inputs) != 1 || strings.Join(embed.inputs[0], "|") != "Leave is 20 days.|Remote work needs approval." {
		t.Errorf("embedded %v, want both documents in one call", embed.inputs)
	}
	items := output[0]
	if len(items) != 2 || items[0].JSON["id"] != "101" || items[1].JSON["id"] != "102" || items[0].JSON["table"] != "hr_docs" {
		t.Errorf("output = %+v, want the ids the table assigned and the table", items)
	}
}

// A legacy service_role key is a JWT, and goes as the bearer token too.
func TestSupabaseStoreSendsALegacyJWTKeyAsBearerToo(t *testing.T) {
	t.Parallel()
	supa := newSupaStub(t, nil)
	input := workflow.NodeInput{"main": {{JSON: map[string]any{"text": "one", "embedding": []any{0.1, 0.2}}}}}
	if _, err := supaExecutor(t, supa.URL).Execute(context.Background(), supaIR(map[string]any{}), input, supaRequest(supa.URL, supaJWT)); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	call := supa.received()[0]
	if call.Header.Get("apikey") != supaJWT || call.Header.Get("Authorization") != "Bearer "+supaJWT {
		t.Errorf("apikey/Authorization = %q/%q, want the JWT in both", call.Header.Get("apikey"), call.Header.Get("Authorization"))
	}
	if call.Path != "/rest/v1/documents" {
		t.Errorf("path = %s, want the default table documents", call.Path)
	}
}

// A native insert reads documents with their vectors on main and writes them
// in batches of SupabaseInsertBatchSize, one output per document.
func TestSupabaseStoreInsertsInBatches(t *testing.T) {
	t.Parallel()
	supa := newSupaStub(t, nil)
	total := nodes.SupabaseInsertBatchSize + 1
	items := make([]workflow.Item, 0, total)
	for index := range total {
		items = append(items, workflow.Item{JSON: map[string]any{"text": fmt.Sprintf("doc %d", index), "embedding": []any{float64(index), 1.0}}})
	}
	output, err := supaExecutor(t, supa.URL).Execute(context.Background(), supaIR(map[string]any{"tableName": "documents"}),
		workflow.NodeInput{"main": items}, supaRequest(supa.URL, supaSecret))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := supa.received()
	if len(calls) != 2 {
		t.Fatalf("Supabase received %d calls, want 2 batches", len(calls))
	}
	for index, wantRows := range []int{nodes.SupabaseInsertBatchSize, 1} {
		var rows []map[string]any
		if err := json.Unmarshal(calls[index].Body, &rows); err != nil || len(rows) != wantRows {
			t.Errorf("batch %d carried %d rows (%v), want %d", index+1, len(rows), err, wantRows)
		}
	}
	if len(output[0]) != total {
		t.Fatalf("output has %d items, want %d", len(output[0]), total)
	}
	if last := output[0][total-1].JSON["id"]; last != fmt.Sprint(100+total) {
		t.Errorf("last output id = %v, want the id the second batch assigned (%d)", last, 100+total)
	}
}

func TestSupabaseStoreInsertRefusesADocumentWithNoVector(t *testing.T) {
	t.Parallel()
	supa := newSupaStub(t, nil)
	_, err := supaExecutor(t, supa.URL).Execute(context.Background(), supaIR(map[string]any{}),
		workflow.NodeInput{"main": {{JSON: map[string]any{"text": "no vector"}}}}, supaRequest(supa.URL, supaSecret))
	if err == nil || !strings.Contains(err.Error(), "no embedding vector") {
		t.Fatalf("Execute() error = %v, want the missing vector named", err)
	}
	if len(supa.received()) != 0 {
		t.Error("Supabase was called for a document with no vector")
	}
}

// Get Many embeds the prompt and calls the match function with the vector,
// the limit and the metadata filter, and reads the ranked rows back.
func TestSupabaseStoreGetManyCallsTheMatchFunction(t *testing.T) {
	t.Parallel()
	supa := newSupaStub(t, func(call supaCall) (int, string) {
		if strings.HasPrefix(call.Path, "/rest/v1/rpc/") {
			return http.StatusOK, `[
				{"id": 9007199254740993, "content": "Leave is 20 days.", "metadata": {"source": "handbook", "page": 12, "sections": [3, {"line": 4}]}, "similarity": 0.91},
				{"id": 7, "content": "Sick leave is separate.", "metadata": {"source": "handbook"}, "similarity": 0.75},
				{"id": 8, "content": "Ignored: past the limit.", "metadata": {}, "similarity": 0.5}
			]`
		}
		return 0, ""
	})
	embed := newSupaEmbeddings(t)
	parameters := map[string]any{
		"mode": "getMany", "tableName": supaTableLocator("hr_docs"), "queryName": "match_hr_docs",
		"query": "How much leave?", "topK": float64(2), "metadataFilter": map[string]any{"source": "handbook"},
	}
	output, err := supaExecutor(t, supa.URL, embed.URL).Execute(context.Background(), supaIR(parameters),
		workflow.NodeInput{"main": {{JSON: map[string]any{}}}, "embedding": supaEmbeddingDescriptor(embed.URL)}, supaRequest(supa.URL, supaSecret))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := supa.received()
	if len(calls) != 1 || calls[0].Path != "/rest/v1/rpc/match_hr_docs" || calls[0].Method != http.MethodPost {
		t.Fatalf("calls = %+v, want one POST /rest/v1/rpc/match_hr_docs", calls)
	}
	var body map[string]any
	if err := json.Unmarshal(calls[0].Body, &body); err != nil {
		t.Fatalf("rpc body is not JSON: %v", err)
	}
	if got, _ := json.Marshal(body); string(got) != `{"filter":{"source":"handbook"},"match_count":2,"query_embedding":[1,0.5,0.25]}` {
		t.Errorf("rpc body = %s, want the query vector, the limit and the filter", got)
	}
	if len(embed.inputs) != 1 || embed.inputs[0][0] != "How much leave?" {
		t.Errorf("embedded %v, want the prompt", embed.inputs)
	}
	result := output[0][0].JSON
	matches, _ := result["matches"].([]any)
	if result["table"] != "hr_docs" || len(matches) != 2 {
		t.Fatalf("output = %+v, want two matches from hr_docs (the limit, though the function answered three)", result)
	}
	first, _ := matches[0].(map[string]any)
	if first["id"] != "9007199254740993" || first["text"] != "Leave is 20 days." || first["similarity"] != 0.91 {
		t.Errorf("first match = %+v, want the bigint id whole, the content as text and the similarity", first)
	}
	if distance, _ := first["distance"].(float64); distance < 0.0899 || distance > 0.0901 {
		t.Errorf("distance = %v, want 1 - similarity", first["distance"])
	}
	metadata, _ := first["metadata"].(map[string]any)
	if metadata["source"] != "handbook" {
		t.Errorf("metadata = %v, want the row's metadata", first["metadata"])
	}
	// A number in metadata is a plain float64, as in any decoded JSON, so an
	// expression can add to it; only the id keeps every digit as text.
	if page, ok := metadata["page"].(float64); !ok || page != 12 {
		t.Errorf("metadata.page = %#v (%T), want the float64 12", metadata["page"], metadata["page"])
	}
	sections, _ := metadata["sections"].([]any)
	if len(sections) != 2 || sections[0] != 3.0 || sections[1].(map[string]any)["line"] != 4.0 {
		t.Errorf("metadata.sections = %#v, want nested numbers as float64", metadata["sections"])
	}
}

// With includeDocumentMetadata off, no match carries metadata; with no
// filter set, the function still gets an empty object, which matches every
// row; and no rows is an empty list, not an error.
func TestSupabaseStoreGetManyOptions(t *testing.T) {
	t.Parallel()
	answer := `[{"id": 1, "content": "a", "metadata": {"secret": "x"}, "similarity": 0.5}]`
	supa := newSupaStub(t, func(call supaCall) (int, string) {
		if strings.Contains(string(call.Body), `"match_count":4`) && answer != "" {
			return http.StatusOK, answer
		}
		return http.StatusOK, `[]`
	})
	embed := newSupaEmbeddings(t)
	executor := supaExecutor(t, supa.URL, embed.URL)
	input := workflow.NodeInput{"main": {{JSON: map[string]any{"text": "from the item"}}}, "embedding": supaEmbeddingDescriptor(embed.URL)}

	output, err := executor.Execute(context.Background(), supaIR(map[string]any{"mode": "load", "includeDocumentMetadata": false}), input, supaRequest(supa.URL, supaSecret))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	matches, _ := output[0][0].JSON["matches"].([]any)
	match, _ := matches[0].(map[string]any)
	if _, has := match["metadata"]; has || len(matches) != 1 {
		t.Errorf("matches = %+v, want one match without metadata", matches)
	}
	var body map[string]any
	_ = json.Unmarshal(supa.received()[0].Body, &body)
	if filter, ok := body["filter"].(map[string]any); !ok || len(filter) != 0 || body["match_count"] != float64(nodes.DefaultVectorTopK) {
		t.Errorf("rpc body = %v, want an empty filter object and the default limit", body)
	}
	if supa.received()[0].Path != "/rest/v1/rpc/match_documents" {
		t.Errorf("path = %s, want the default function match_documents", supa.received()[0].Path)
	}
	if embed.inputs[0][0] != "from the item" {
		t.Errorf("embedded %v, want the first item's text when no prompt is set", embed.inputs)
	}

	output, err = executor.Execute(context.Background(), supaIR(map[string]any{"mode": "getMany", "topK": float64(3)}), input, supaRequest(supa.URL, supaSecret))
	if err != nil {
		t.Fatalf("Execute() with no rows error = %v", err)
	}
	if matches, ok := output[0][0].JSON["matches"].([]any); !ok || len(matches) != 0 {
		t.Errorf("matches = %#v, want an empty list", output[0][0].JSON["matches"])
	}
}

// A refusal names the status and PostgREST's message, with the key taken
// out even when the message echoes it.
func TestSupabaseStoreReportsARefusalWithoutTheKey(t *testing.T) {
	t.Parallel()
	for _, key := range []string{supaSecret, supaJWT} {
		supa := newSupaStub(t, func(call supaCall) (int, string) {
			return http.StatusNotFound, `{"code":"PGRST202","message":"Could not find the function public.match_documents for key ` +
				call.Header.Get("apikey") + `","hint":"Perhaps you meant public.match_docs"}`
		})
		embed := newSupaEmbeddings(t)
		_, err := supaExecutor(t, supa.URL, embed.URL).Execute(context.Background(), supaIR(map[string]any{"mode": "getMany", "query": "q"}),
			workflow.NodeInput{"embedding": supaEmbeddingDescriptor(embed.URL)}, supaRequest(supa.URL, key))
		if err == nil {
			t.Fatal("Execute() error = nil, want the refusal")
		}
		message := err.Error()
		for _, want := range []string{"404", "Could not find the function", "Perhaps you meant public.match_docs", "[redacted]"} {
			if !strings.Contains(message, want) {
				t.Errorf("error %q does not mention %q", message, want)
			}
		}
		if strings.Contains(message, key) || strings.Contains(message, key[:12]) {
			t.Errorf("error %q carries the key", message)
		}
	}
}

func TestSupabaseStoreRefusesAnAnswerThatIsNotRows(t *testing.T) {
	t.Parallel()
	supa := newSupaStub(t, func(supaCall) (int, string) { return http.StatusOK, `{"rows": []}` })
	embed := newSupaEmbeddings(t)
	_, err := supaExecutor(t, supa.URL, embed.URL).Execute(context.Background(), supaIR(map[string]any{"mode": "getMany", "query": "q"}),
		workflow.NodeInput{"embedding": supaEmbeddingDescriptor(embed.URL)}, supaRequest(supa.URL, supaSecret))
	if err == nil || !strings.Contains(err.Error(), "list of rows") {
		t.Fatalf("Execute() error = %v, want an answer that is not rows refused", err)
	}
}

// The key never leaves for a host outside the credential's scope: the call
// is refused before anything is sent.
func TestSupabaseStoreRefusesAHostOutsideTheCredentialScope(t *testing.T) {
	t.Parallel()
	supa := newSupaStub(t, nil)
	input := workflow.NodeInput{"main": {{JSON: map[string]any{"text": "one", "embedding": []any{0.1}}}}}
	_, err := supaExecutor(t, supa.URL).Execute(context.Background(), supaIR(map[string]any{}), input,
		supaRequest(supa.URL, supaSecret, "project.supabase.co"))
	if err == nil || !strings.Contains(err.Error(), `is not allowed for host "127.0.0.1"`) {
		t.Fatalf("Execute() error = %v, want the host refused by the credential's scope", err)
	}
	if strings.Contains(err.Error(), supaSecret) {
		t.Errorf("error %q carries the key", err)
	}
	if calls := supa.received(); len(calls) != 0 {
		t.Fatalf("Supabase received %d calls, want none: the refusal comes before the request", len(calls))
	}
}

// The outbound policy still gates the project host itself.
func TestSupabaseStoreKeepsTheOutboundPolicy(t *testing.T) {
	t.Parallel()
	supa := newSupaStub(t, nil)
	input := workflow.NodeInput{"main": {{JSON: map[string]any{"text": "one", "embedding": []any{0.1}}}}}
	_, err := supaExecutor(t /* no endpoint allowed */).Execute(context.Background(), supaIR(map[string]any{}), input, supaRequest(supa.URL, supaSecret))
	if err == nil {
		t.Fatal("Execute() error = nil, want the private address refused by the policy")
	}
	if len(supa.received()) != 0 {
		t.Error("Supabase was called past the outbound policy")
	}
}

// A redirect to another host stops the chain: the key does not follow it.
func TestSupabaseStoreDoesNotFollowARedirectOffTheProject(t *testing.T) {
	t.Parallel()
	var foreignCalls sync.Map
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		foreignCalls.Store(r.URL.Path, r.Header.Get("apikey"))
		_, _ = io.WriteString(w, `[]`)
	}))
	t.Cleanup(foreign.Close)
	foreignURL := strings.Replace(foreign.URL, "127.0.0.1", "localhost", 1)
	redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, foreignURL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(redirecting.Close)

	input := workflow.NodeInput{"main": {{JSON: map[string]any{"text": "one", "embedding": []any{0.1}}}}}
	_, err := supaExecutor(t, redirecting.URL, foreignURL).Execute(context.Background(), supaIR(map[string]any{}), input,
		supaRequest(redirecting.URL, supaSecret))
	if err == nil || !strings.Contains(err.Error(), "307") {
		t.Fatalf("Execute() error = %v, want the redirect answered as a refusal", err)
	}
	foreignCalls.Range(func(path, key any) bool {
		t.Errorf("the foreign host received %v with apikey %q", path, key)
		return true
	})
}

// A table or function name goes into the URL path, so anything but a plain
// identifier is refused before a request is built.
func TestSupabaseStoreRefusesNamesThatAreNotIdentifiers(t *testing.T) {
	t.Parallel()
	supa := newSupaStub(t, nil)
	embed := newSupaEmbeddings(t)
	executor := supaExecutor(t, supa.URL, embed.URL)
	for _, bad := range []string{"documents/../rpc/drop", "docs?select=*", "docs#x", "docs%2fx", "public.documents", "1docs", "docs x", strings.Repeat("a", 64)} {
		for _, parameters := range []map[string]any{
			{"mode": "insert", "tableName": supaTableLocator(bad)},
			{"mode": "insert", "tableName": bad},
			{"mode": "getMany", "query": "q", "queryName": bad},
		} {
			input := workflow.NodeInput{
				"document":  {{JSON: map[string]any{"pageContent": "x"}}},
				"embedding": supaEmbeddingDescriptor(embed.URL),
			}
			_, err := executor.Execute(context.Background(), supaIR(parameters), input, supaRequest(supa.URL, supaSecret))
			if err == nil || !strings.Contains(err.Error(), "plain table or function name") {
				t.Errorf("%v: Execute() error = %v, want the name refused", parameters, err)
			}
			definition := supaDefinition(t)
			stored := workflow.Node{Name: "S", Parameters: parameters, Credentials: map[string]string{nodes.SupabaseCredentialType: "supa"}}
			if err := definition.Validate(stored); err == nil {
				t.Errorf("%v: Validate() = nil, want the name refused at save time", parameters)
			}
		}
	}
	if calls := supa.received(); len(calls) != 0 {
		t.Errorf("Supabase received %d calls for bad names, want none", len(calls))
	}
}

// The credential's host is the project URL alone.
func TestSupabaseStoreRefusesAHostThatIsNotAProjectURL(t *testing.T) {
	t.Parallel()
	supa := newSupaStub(t, nil)
	input := workflow.NodeInput{"main": {{JSON: map[string]any{"text": "one", "embedding": []any{0.1}}}}}
	for _, host := range []string{"", supa.URL + "/rest/v1", supa.URL + "?x=1", "ftp://example.test", "not a url", "http://user@" + strings.TrimPrefix(supa.URL, "http://")} {
		_, err := supaExecutor(t, supa.URL).Execute(context.Background(), supaIR(map[string]any{}), input, supaRequest(host, supaSecret, "127.0.0.1"))
		if err == nil {
			t.Errorf("host %q: Execute() error = nil, want it refused", host)
		}
	}
	// A trailing slash is the same project.
	if _, err := supaExecutor(t, supa.URL).Execute(context.Background(), supaIR(map[string]any{}), input, supaRequest(supa.URL+"/", supaSecret)); err != nil {
		t.Errorf("a trailing slash on the host: Execute() error = %v", err)
	}
	if calls := supa.received(); len(calls) != 1 || calls[0].Path != "/rest/v1/documents" {
		t.Errorf("calls = %+v, want only the trailing-slash insert to reach /rest/v1/documents", calls)
	}
}

func supaDefinition(t *testing.T) node.Definition {
	t.Helper()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, ok := registry.Get(nodes.VectorStoreSupabaseNodeType, workflow.V(1))
	if !ok {
		t.Fatal("the Supabase Vector Store is not registered")
	}
	return definition
}

func TestSupabaseStoreValidation(t *testing.T) {
	t.Parallel()
	definition := supaDefinition(t)
	attached := map[string]string{nodes.SupabaseCredentialType: "supa"}
	for name, test := range map[string]struct {
		parameters  map[string]any
		credentials map[string]string
		wantErr     string
	}{
		"defaults":               {map[string]any{}, attached, ""},
		"n8n retrieve":           {map[string]any{"mode": "retrieve", "tableName": supaTableLocator("docs")}, attached, ""},
		"expression table":       {map[string]any{"tableName": supaTableLocator("={{ $json.table }}")}, attached, ""},
		"no credential":          {map[string]any{}, nil, "Supabase credential"},
		"delete mode":            {map[string]any{"mode": "delete"}, attached, "mode must be"},
		"update mode":            {map[string]any{"mode": "update"}, attached, "mode must be"},
		"limit zero":             {map[string]any{"topK": float64(0)}, attached, "topK"},
		"limit fractional":       {map[string]any{"topK": 2.5}, attached, "topK"},
		"limit over the maximum": {map[string]any{"topK": float64(nodes.MaxVectorTopK + 1)}, attached, "topK"},
		"filter not an object":   {map[string]any{"metadataFilter": "[1]"}, attached, "metadataFilter"},
	} {
		err := definition.Validate(workflow.Node{Name: "S", Parameters: test.parameters, Credentials: test.credentials})
		switch {
		case test.wantErr == "" && err != nil:
			t.Errorf("%s: Validate() = %v, want nil", name, err)
		case test.wantErr != "" && (err == nil || !strings.Contains(err.Error(), test.wantErr)):
			t.Errorf("%s: Validate() = %v, want an error naming %q", name, err, test.wantErr)
		}
	}
	for _, key := range []string{"mode", "tableName", "queryName", "metadataFilter", "topK", "query", "includeDocumentMetadata", "toolName", "toolDescription"} {
		found := false
		for _, parameter := range definition.Parameters {
			found = found || parameter.Key == key
		}
		if !found {
			t.Errorf("parameter %q is not declared", key)
		}
	}
}

// Retrieve and retrieve-as-tool hand the store over as a descriptor: table,
// function, filter and the credential by id, never the key, and nothing is
// called until a query arrives.
func TestSupabaseStoreDescriptorsCarryNoKey(t *testing.T) {
	t.Parallel()
	supa, embed := newSupaStub(t, nil), newSupaEmbeddings(t)
	executor := supaExecutor(t, supa.URL, embed.URL)
	input := workflow.NodeInput{"embedding": supaEmbeddingDescriptor(embed.URL)}
	parameters := map[string]any{
		"tableName": supaTableLocator("hr_docs"), "queryName": "match_hr_docs", "topK": float64(3),
		"metadataFilter": `{"source":"handbook"}`, "includeDocumentMetadata": false,
		"toolName": "hr_lookup", "toolDescription": "HR policies",
	}
	for mode, kind := range map[string]string{"retrieve": "vectorStoreSource", "retrieve-as-tool": "vectorStore"} {
		withMode := map[string]any{"mode": mode}
		for key, value := range parameters {
			withMode[key] = value
		}
		output, err := executor.Execute(context.Background(), supaIR(withMode), input, supaRequest(supa.URL, supaSecret))
		if err != nil {
			t.Fatalf("%s: Execute() error = %v", mode, err)
		}
		descriptor, _ := output[0][0].JSON["$ai"].(map[string]any)
		if descriptor["kind"] != kind || descriptor["backend"] != "supabase" || descriptor["tableName"] != "hr_docs" ||
			descriptor["queryName"] != "match_hr_docs" || descriptor["credentialId"] != "supa" || descriptor["includeDocumentMetadata"] != false {
			t.Errorf("%s descriptor = %+v", mode, descriptor)
		}
		if filter, _ := descriptor["metadataFilter"].(map[string]any); filter["source"] != "handbook" {
			t.Errorf("%s filter = %v, want the parsed filter", mode, descriptor["metadataFilter"])
		}
		encoded, _ := json.Marshal(output)
		if strings.Contains(string(encoded), supaSecret) || strings.Contains(string(encoded), "serviceRole") {
			t.Errorf("%s output carries the key: %s", mode, encoded)
		}
		if mode == "retrieve-as-tool" && (descriptor["name"] != "hr_lookup" || descriptor["description"] != "HR policies" || descriptor["topK"] != 3) {
			t.Errorf("tool descriptor = %+v, want the tool's name, description and limit", descriptor)
		}

		// Without embeddings, there is nothing to query with.
		if _, err := executor.Execute(context.Background(), supaIR(withMode), workflow.NodeInput{}, supaRequest(supa.URL, supaSecret)); err == nil ||
			!strings.Contains(err.Error(), "Embeddings") {
			t.Errorf("%s with no embeddings: error = %v, want the missing sub-node named", mode, err)
		}
	}
	if len(supa.received()) != 0 {
		t.Error("Supabase was called while emitting descriptors")
	}
}

// The tool path: the store's retrieve-as-tool descriptor becomes an agent
// tool, and a call embeds the question and searches the table.
func TestSupabaseStoreRetrieveAsToolSearchesWhenCalled(t *testing.T) {
	t.Parallel()
	supa := newSupaStub(t, func(call supaCall) (int, string) {
		return http.StatusOK, `[{"id": 3, "content": "Leave is 20 days.", "metadata": {"source": "handbook"}, "similarity": 0.8}]`
	})
	embed := newSupaEmbeddings(t)
	policy := supaPolicy(t, supa.URL, embed.URL)
	request := supaRequest(supa.URL, supaSecret)
	store := nodes.NewVectorStoreSupabaseExecutor(policy, nodes.NewEmbeddingsExecutor(policy, availableVectorStub{}))
	output, err := store.Execute(context.Background(), supaIR(map[string]any{
		"mode": "retrieve-as-tool", "tableName": supaTableLocator("hr_docs"), "topK": float64(2),
		"metadataFilter": map[string]any{"lang": "en"}, "toolName": "hr_lookup",
	}), workflow.NodeInput{"embedding": supaEmbeddingDescriptor(embed.URL)}, request)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	descriptor, _ := output[0][0].JSON["$ai"].(map[string]any)

	agent := nodes.NewAgentExecutor(nil, policy, nil, nodes.WithAgentVectorStore(nil, nodes.NewEmbeddingsExecutor(policy, availableVectorStub{})))
	tool, err := nodes.VectorStoreAnswerToolFromForTest(context.Background(), agent, workflow.IRNode{Name: "AI Agent"}, descriptor, request)
	if err != nil {
		t.Fatalf("toolFrom() error = %v", err)
	}
	if tool.Definition().Name != "hr_lookup" {
		t.Errorf("tool name = %q", tool.Definition().Name)
	}
	result, err := tool.Invoke(context.Background(), json.RawMessage(`{"query":"How much leave?"}`))
	if err != nil {
		t.Fatalf("Invoke() error = %v", err)
	}
	if result != `{"matches":[{"distance":0.19999999999999996,"id":"3","metadata":{"source":"handbook"},"similarity":0.8,"text":"Leave is 20 days."}]}` {
		t.Errorf("tool result = %s", result)
	}
	calls := supa.received()
	if len(calls) != 1 || calls[0].Path != "/rest/v1/rpc/match_documents" || calls[0].Header.Get("apikey") != supaSecret {
		t.Fatalf("calls = %+v, want one keyed rpc call", calls)
	}
	if got := string(calls[0].Body); got != `{"filter":{"lang":"en"},"match_count":2,"query_embedding":[1,0.5,0.25]}` {
		t.Errorf("rpc body = %s", got)
	}

	// The same descriptor aimed at a credential scoped elsewhere is refused
	// on the call, before anything reaches the host.
	scoped := supaRequest(supa.URL, supaSecret, "project.supabase.co")
	elsewhere, err := nodes.VectorStoreAnswerToolFromForTest(context.Background(), agent, workflow.IRNode{Name: "AI Agent"}, descriptor, scoped)
	if err != nil {
		t.Fatalf("toolFrom() error = %v", err)
	}
	if _, err := elsewhere.Invoke(context.Background(), json.RawMessage(`{"query":"q"}`)); err == nil || !strings.Contains(err.Error(), "not allowed for host") {
		t.Errorf("Invoke() with a foreign-scoped credential = %v, want it refused", err)
	}
	if len(supa.received()) != 1 {
		t.Error("the foreign-scoped call reached Supabase")
	}
}

// The Vector Store Tool over a Supabase store in retrieve mode: the agent's
// question is embedded, the table searched, and the tool's own model answers
// from the rows.
func TestVectorStoreToolAnswersFromASupabaseStore(t *testing.T) {
	t.Parallel()
	supa := newSupaStub(t, func(call supaCall) (int, string) {
		return http.StatusOK, `[{"id": 3, "content": "Leave is 20 days a year.", "metadata": {}, "similarity": 0.8}]`
	})
	provider := newAnswerToolProvider(t, []string{assistantAnswer("You get 20 days.")})
	policy := supaPolicy(t, supa.URL, provider.server.URL)
	request := supaRequest(supa.URL, supaSecret)
	store := nodes.NewVectorStoreSupabaseExecutor(policy, nodes.NewEmbeddingsExecutor(policy, availableVectorStub{}))
	stored, err := store.Execute(context.Background(), supaIR(map[string]any{"mode": "retrieve", "tableName": supaTableLocator("hr_docs")}),
		workflow.NodeInput{"embedding": supaEmbeddingDescriptor(provider.server.URL)}, request)
	if err != nil {
		t.Fatalf("store Execute() error = %v", err)
	}
	toolNode := workflow.IRNode{Name: "Answer", Parameters: map[string]any{"toolName": "hr_answers", "toolDescription": "HR", "topK": float64(1)}}
	emitted, err := nodes.ExecuteVectorStoreToolForTest(context.Background(), toolNode,
		workflow.NodeInput{"vectorStore": stored[0], "model": {modelItem(provider.server.URL)}}, request)
	if err != nil {
		t.Fatalf("Vector Store Tool error = %v", err)
	}
	descriptor, _ := emitted[0][0].JSON["$ai"].(map[string]any)
	agent := nodes.NewAgentExecutor(nil, policy, nil, nodes.WithAgentVectorStore(nil, nodes.NewEmbeddingsExecutor(policy, availableVectorStub{})))
	tool, err := nodes.VectorStoreAnswerToolFromForTest(context.Background(), agent, workflow.IRNode{Name: "AI Agent"}, descriptor, request)
	if err != nil {
		t.Fatalf("toolFrom() error = %v", err)
	}
	answer, err := tool.Invoke(context.Background(), json.RawMessage(`{"query":"How much leave?"}`))
	if err != nil {
		t.Fatalf("Invoke() error = %v", err)
	}
	if answer != "You get 20 days." {
		t.Errorf("answer = %q", answer)
	}
	calls := supa.received()
	if len(calls) != 1 || !strings.Contains(string(calls[0].Body), `"match_count":1`) || calls[0].Path != "/rest/v1/rpc/match_documents" {
		t.Errorf("calls = %+v, want one search for the tool's one document", calls)
	}
	chats := provider.recordedChats()
	if len(chats) != 1 || !strings.Contains(chats[0], "Leave is 20 days a year.") {
		t.Errorf("chats = %v, want the row passed to the tool's model", chats)
	}
}

// The key is never sent over plain http to a host off this machine: the
// credential refuses to sign before anything is sent, as it does for an
// HTTP Request.
func TestSupabaseStoreRefusesPlainHTTPOffThisMachine(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	input := workflow.NodeInput{"main": {{JSON: map[string]any{"text": "one", "embedding": []any{0.1, 0.2}}}}}
	_, err := supaExecutor(t).Execute(ctx, supaIR(map[string]any{}), input, supaRequest("http://93.184.215.14", supaJWT))
	if err == nil || !strings.Contains(err.Error(), "only over https://") {
		t.Fatalf("Execute() = %v, want the key refused over plain http", err)
	}
	if strings.Contains(err.Error(), supaJWT) {
		t.Fatal("the error carries the key")
	}
}
