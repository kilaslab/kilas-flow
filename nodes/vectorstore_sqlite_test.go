package nodes_test

// The SQLite vector store's own tests. The contract it shares with pgvector
// is vectorStoreRoundTrip in pgvector_test.go; what lives here could not be
// added there because that file's cases need a PostgreSQL server and skip
// without one, while these must run in every `go test`.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// openVectorSQLite migrates a SQLite file the way a default install does,
// under the given table prefix, and hands back the store over it. Opening the
// same path again is a restart.
func openVectorSQLite(t *testing.T, path, prefix string) (*nodes.SQLiteVectorStore, *sql.DB, func()) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	handle, err := database.Open(context.Background(), config.Database{Driver: "sqlite", DSN: path, TablePrefix: prefix}, logger)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := database.Migrate(handle, logger); err != nil {
		t.Fatalf("migrate sqlite: %v", err)
	}
	raw, err := handle.DB.DB()
	if err != nil {
		t.Fatalf("unwrap sql.DB: %v", err)
	}
	closed := false
	closeHandle := func() {
		if !closed {
			closed = true
			_ = handle.Close()
		}
	}
	t.Cleanup(closeHandle)
	return nodes.NewSQLiteVectorStore(raw, prefix), raw, closeHandle
}

// Clear store empties the collection for the documents that follow. When those
// cannot be stored, it keeps what it has. Not part of the run over a whole
// graph below, whose loader gives neither ids nor vectors of two sizes.
func TestClearStoreKeepsTheCollectionWhenTheInsertCannotWork(t *testing.T) {
	t.Parallel()

	store, _, _ := openVectorSQLite(t, t.TempDir()+"/kilasflow.db", "")
	document := func(id string, vector ...any) workflow.Item {
		return workflow.Item{JSON: map[string]any{"id": id, "text": "about " + id, "embedding": vector}}
	}
	insert := func(distance string, documents ...workflow.Item) error {
		_, err := nodes.NewVectorStoreExecutor(store).Execute(t.Context(), vectorRequest(nodes.VectorStoreNodeType,
			map[string]any{"mode": "insert", "collection": "notes", "clearStore": true, "distance": distance}, nil),
			workflow.NodeInput{"main": documents}, vectorTenantRequest(nil))
		return err
	}
	if err := insert("cosine", document("old", 1.0, 0.0)); err != nil {
		t.Fatal(err)
	}
	for want, err := range map[string]error{
		"item 2 carries a 3-dimensional vector": insert("cosine", document("a", 1.0, 0.0), document("b", 1.0, 0.0, 0.0)),
		`items 1 and 2 have the same id, "a"`:   insert("cosine", document("a", 1.0, 0.0), document("a", 0.0, 1.0)),
		"on SQLite searches by cosine distance": insert("l2", document("a", 1.0, 0.0)),
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("insert = %v, want %q", err, want)
		}
	}
	if kept, err := store.Search(t.Context(), "tenant-vector", "notes", []float64{1, 0}, 4, nil); err != nil || len(kept) != 1 || kept[0].ID != "old" {
		t.Errorf("collection = %+v, %v, want the old document", kept, err)
	}
}

func TestVectorStoreRoundTripOnSQLite(t *testing.T) {
	t.Parallel()

	// Under a table prefix, so the contract also proves the store finds the
	// tables database.table_prefix renamed.
	store, _, _ := openVectorSQLite(t, t.TempDir()+"/kilasflow.db", "kv_")
	vectorStoreRoundTrip(t, store)

	// A Top K outside the bound, as an expression may give, is refused rather
	// than answered with another number of matches.
	executor := nodes.NewVectorStoreExecutor(store)
	for _, topK := range []any{float64(0), float64(-1), float64(1.5), "abc", float64(1e9)} {
		for _, mode := range []string{"getMany", "retrieve-as-tool"} {
			ir := vectorRequest(nodes.VectorStoreNodeType, map[string]any{
				"mode": mode, "collection": "docs", "queryVector": []any{float64(1)}, "topK": map[string]any{"mode": "expression", "value": "{{ $json.k }}"},
			}, nil)
			_, err := executor.Execute(context.Background(), ir, workflow.NodeInput{"main": {{JSON: map[string]any{"k": topK}}}}, vectorTenantRequest(nil))
			if err == nil || !strings.Contains(err.Error(), "topK must be a whole number from 1 to 100") {
				t.Errorf("%s with topK %v: error = %v, want the topK range", mode, topK, err)
			}
		}
	}
	// One that a version active since before the check holds runs as it did.
	for topK, want := range map[float64]float64{200: nodes.MaxVectorTopK, 0: nodes.DefaultVectorTopK, 7: 7} {
		output, err := executor.Execute(context.Background(), vectorRequest(nodes.VectorStoreNodeType, map[string]any{
			"mode": "retrieve-as-tool", "collection": "docs", "topK": topK,
		}, nil), workflow.NodeInput{}, vectorTenantRequest(nil))
		if err != nil {
			t.Fatalf("topK %v: %v", topK, err)
		}
		if descriptor, _ := output[0][0].JSON["$ai"].(map[string]any); fmt.Sprint(descriptor["topK"]) != fmt.Sprint(want) {
			t.Errorf("a saved topK %v is searched with as %v, want %v", topK, descriptor["topK"], want)
		}
	}
}

// Two tenants use the same collection name and the same document ids. Neither
// may read, search, delete or clear what the other stored.
func TestSQLiteVectorStoreKeepsTenantsApart(t *testing.T) {
	t.Parallel()

	store, raw, _ := openVectorSQLite(t, t.TempDir()+"/kilasflow.db", "")
	ctx := context.Background()
	const tenantA, tenantB = "tenant-a", "tenant-b"

	// B has no collection yet: A's does not answer for it under any verb.
	if _, err := store.EnsureCollection(ctx, tenantA, "shared", 4, "cosine", "hnsw"); err != nil {
		t.Fatalf("EnsureCollection(A) = %v", err)
	}
	secret := []nodes.VectorDocument{
		{ID: "doc-1", Content: "tenant A's secret", Embedding: []float64{1, 0, 0, 0}, Metadata: map[string]any{"owner": "a"}},
		{ID: "doc-2", Content: "tenant A's other secret", Embedding: []float64{0, 1, 0, 0}, Metadata: map[string]any{"owner": "a"}},
	}
	if err := store.Insert(ctx, tenantA, "shared", secret); err != nil {
		t.Fatalf("Insert(A) = %v", err)
	}
	if _, err := store.Search(ctx, tenantB, "shared", []float64{1, 0, 0, 0}, 4, nil); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("Search(B) before B created the collection = %v, want it not to exist for B", err)
	}
	if err := store.Insert(ctx, tenantB, "shared", []nodes.VectorDocument{{ID: "doc-9", Content: "x", Embedding: []float64{1, 0, 0, 0}}}); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("Insert(B) into a collection only A created = %v, want it not to exist for B", err)
	}
	if _, err := store.Delete(ctx, tenantB, "shared", []string{"doc-1"}); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("Delete(B) before B created the collection = %v, want it not to exist for B", err)
	}

	// B creates its own collection of the same name, at another width, and
	// stores a document under an id A also uses.
	if _, err := store.EnsureCollection(ctx, tenantB, "shared", 3, "cosine", "hnsw"); err != nil {
		t.Fatalf("EnsureCollection(B) at its own width = %v, want the name to be B's own", err)
	}
	if err := store.Insert(ctx, tenantB, "shared", []nodes.VectorDocument{
		{ID: "doc-1", Content: "tenant B's note", Embedding: []float64{1, 0, 0}, Metadata: map[string]any{"owner": "b"}},
	}); err != nil {
		t.Fatalf("Insert(B) under an id A also uses = %v", err)
	}

	found, err := store.Search(ctx, tenantB, "shared", []float64{1, 0, 0}, 10, nil)
	if err != nil {
		t.Fatalf("Search(B) = %v", err)
	}
	if len(found) != 1 || found[0].Content != "tenant B's note" {
		t.Fatalf("Search(B) = %+v, want B's one document and nothing of A's", found)
	}
	// A's width is refused for B rather than answered from A's rows.
	if _, err := store.Search(ctx, tenantB, "shared", []float64{1, 0, 0, 0}, 10, nil); err == nil {
		t.Fatal("Search(B) with A's dimension = nil error, want B's own dimension enforced")
	}
	if filtered, err := store.Search(ctx, tenantB, "shared", []float64{1, 0, 0}, 10, map[string]any{"owner": "a"}); err != nil || len(filtered) != 0 {
		t.Fatalf("Search(B) filtered to A's metadata = %+v, %v, want nothing", filtered, err)
	}

	// B deletes by ids A holds: only B's own row of that id goes.
	deleted, err := store.Delete(ctx, tenantB, "shared", []string{"doc-1", "doc-2"})
	if err != nil || deleted != 1 {
		t.Fatalf("Delete(B) = %d, %v, want 1: B's own doc-1 and none of A's", deleted, err)
	}
	// B clears its collection: A's stays whole.
	if err := store.ClearCollection(ctx, tenantB, "shared"); err != nil {
		t.Fatalf("ClearCollection(B) = %v", err)
	}
	kept, err := store.Search(ctx, tenantA, "shared", []float64{1, 0, 0, 0}, 10, nil)
	if err != nil {
		t.Fatalf("Search(A) after B deleted and cleared = %v", err)
	}
	if len(kept) != 2 || kept[0].ID != "doc-1" || kept[0].Content != "tenant A's secret" || kept[1].ID != "doc-2" {
		t.Fatalf("Search(A) after B deleted and cleared = %+v, want both of A's documents untouched", kept)
	}

	var rows int
	if err := raw.QueryRow(`SELECT COUNT(*) FROM "vector_store_documents" WHERE "tenant_id" = ?`, tenantB).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("B's rows after its clear = %d, %v, want 0", rows, err)
	}
}

// A collection larger than one scan page is ranked exactly, the filter is
// applied before ranking, and a blob of the wrong length fails the search
// instead of being compared.
func TestSQLiteVectorStoreRanksAcrossScanPages(t *testing.T) {
	t.Parallel()

	store, raw, _ := openVectorSQLite(t, t.TempDir()+"/kilasflow.db", "")
	ctx := context.Background()
	const tenant, total = "tenant-pages", 700

	if _, err := store.EnsureCollection(ctx, tenant, "many", 3, "cosine", "hnsw"); err != nil {
		t.Fatalf("EnsureCollection = %v", err)
	}
	// Document n points a little further from the x axis than document n-1,
	// so the nearest to (1,0,0) are the lowest numbers, wherever their ids
	// sort.
	documents := make([]nodes.VectorDocument, 0, total)
	for n := range total {
		parity := "even"
		if n%2 == 1 {
			parity = "odd"
		}
		documents = append(documents, nodes.VectorDocument{
			ID:        fmt.Sprintf("doc-%03d", (n*11)%total),
			Content:   fmt.Sprintf("document %d", n),
			Embedding: []float64{1, float64(n) / 100, 0},
			Metadata:  map[string]any{"parity": parity, "n": n},
		})
	}
	if err := store.Insert(ctx, tenant, "many", documents); err != nil {
		t.Fatalf("Insert = %v", err)
	}

	contents := func(matches []nodes.VectorMatch) []string {
		out := make([]string, 0, len(matches))
		for _, match := range matches {
			out = append(out, match.Content)
		}
		return out
	}
	nearest, err := store.Search(ctx, tenant, "many", []float64{1, 0, 0}, 3, nil)
	if err != nil {
		t.Fatalf("Search = %v", err)
	}
	if got := strings.Join(contents(nearest), ","); got != "document 0,document 1,document 2" {
		t.Fatalf("nearest three = %s, want documents 0, 1 and 2 in that order", got)
	}
	if nearest[0].Distance > 1e-6 || !sort.SliceIsSorted(nearest, func(i, j int) bool { return nearest[i].Distance < nearest[j].Distance }) {
		t.Fatalf("distances = %+v, want 0 first and ascending", nearest)
	}
	odd, err := store.Search(ctx, tenant, "many", []float64{1, 0, 0}, 2, map[string]any{"parity": "odd"})
	if err != nil {
		t.Fatalf("filtered Search = %v", err)
	}
	if got := strings.Join(contents(odd), ","); got != "document 1,document 3" {
		t.Fatalf("nearest two odd = %s, want documents 1 and 3", got)
	}
	// The bound on one search holds whatever is asked for.
	capped, err := store.Search(ctx, tenant, "many", []float64{1, 0, 0}, 100000, nil)
	if err != nil || len(capped) != nodes.MaxVectorTopK {
		t.Fatalf("Search asking for everything = %d matches, %v, want the %d-match bound", len(capped), err, nodes.MaxVectorTopK)
	}

	if _, err := store.Search(ctx, tenant, "many", []float64{1, 0}, 3, nil); err == nil ||
		!strings.Contains(err.Error(), "2-dimensional") || !strings.Contains(err.Error(), "3-dimensional") {
		t.Fatalf("Search with a 2-dimensional query = %v, want both dimensions named", err)
	}
	if err := store.Insert(ctx, tenant, "many", []nodes.VectorDocument{{ID: "inf", Content: "x", Embedding: []float64{1e300, 0, 0}}}); err == nil {
		t.Fatal("Insert of a value float32 cannot hold = nil, want it refused")
	}
	if _, err := raw.Exec(`UPDATE "vector_store_documents" SET "embedding" = ? WHERE "tenant_id" = ? AND "id" = ?`, []byte{1, 2, 3}, tenant, "doc-650"); err != nil {
		t.Fatalf("truncate one blob: %v", err)
	}
	if _, err := store.Search(ctx, tenant, "many", []float64{1, 0, 0}, 3, nil); err == nil || !strings.Contains(err.Error(), "doc-650") {
		t.Fatalf("Search over a truncated blob = %v, want the document named", err)
	}
}

// ragProvider is one OpenAI-compatible endpoint: deterministic embeddings and
// scripted chat turns. An embedding counts four topic words, so texts about
// the same topic are close and the ranking never depends on a model.
type ragProvider struct {
	server *httptest.Server
	mu     sync.Mutex
	turns  []string
	chats  []string
}

var ragTopics = []string{"leave", "expense", "laptop", "parking"}

func ragEmbedding(text string) []float64 {
	lowered := strings.ToLower(text)
	// 384 numbers is the smallest size the store on PostgreSQL has a table for.
	vector := make([]float64, 384)
	for index, topic := range ragTopics {
		vector[index] = 0.01 + float64(strings.Count(lowered, topic))
	}
	return vector
}

func newRAGProvider(t *testing.T) *ragProvider {
	t.Helper()
	provider := &ragProvider{}
	provider.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		body, _ := io.ReadAll(r.Body)
		if strings.HasSuffix(r.URL.Path, "/embeddings") {
			var request struct {
				Input []string `json:"input"`
			}
			_ = json.Unmarshal(body, &request)
			data := make([]map[string]any, 0, len(request.Input))
			for index, text := range request.Input {
				data = append(data, map[string]any{"index": index, "embedding": ragEmbedding(text)})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
			return
		}
		provider.mu.Lock()
		defer provider.mu.Unlock()
		provider.chats = append(provider.chats, string(body))
		if len(provider.turns) == 0 {
			fmt.Fprint(w, assistantAnswer("out of script"))
			return
		}
		fmt.Fprint(w, provider.turns[0])
		provider.turns = provider.turns[1:]
	}))
	t.Cleanup(provider.server.Close)
	return provider
}

// script replaces the chat turns and forgets the recorded requests.
func (provider *ragProvider) script(turns ...string) {
	provider.mu.Lock()
	defer provider.mu.Unlock()
	provider.turns, provider.chats = turns, nil
}

func (provider *ragProvider) recordedChats() []string {
	provider.mu.Lock()
	defer provider.mu.Unlock()
	return append([]string(nil), provider.chats...)
}

func ragEdge(id string, kind workflow.ConnectionKind, source, sourcePort, target, targetPort string) workflow.Connection {
	return workflow.Connection{
		ID: id, Kind: kind,
		Source: workflow.Endpoint{NodeID: source, Port: sourcePort},
		Target: workflow.Endpoint{NodeID: target, Port: targetPort},
	}
}

func ragEmbeddingsNode(providerURL string) workflow.Node {
	return workflow.Node{
		ID: "embeddings", Name: "Embeddings", Type: nodes.EmbeddingsNodeType, TypeVersion: workflow.V(1),
		Parameters:  map[string]any{"mode": "cluster", "model": "nomic-embed-text", "baseUrl": providerURL},
		Credentials: map[string]string{"httpBearerAuth": "cred-key"},
	}
}

// ragDocument is Manual Trigger plus the given nodes, with the embeddings
// sub-node already attached to the node whose id is "store".
func ragDocument(id, providerURL string, extra []workflow.Node, connections ...workflow.Connection) workflow.Document {
	document := workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: id, Name: id,
		Nodes:       []workflow.Node{{ID: "trigger", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1)}, ragEmbeddingsNode(providerURL)},
		Connections: []workflow.Connection{ragEdge("c-embeddings", workflow.ConnectionEmbedding, "embeddings", "embedding", "store", "embedding")},
		Settings:    map[string]any{},
	}
	document.Nodes = append(document.Nodes, extra...)
	document.Connections = append(document.Connections, connections...)
	return document
}

// ragIngestDocument is the n8n insert shape: the trigger's item goes through a
// Default Data Loader into the store's document port.
func ragIngestDocument(providerURL, collection string, clearStore bool) workflow.Document {
	return ragDocument("wf_rag_ingest", providerURL, []workflow.Node{
		{ID: "loader", Name: "Default Data Loader", Type: nodes.DocumentLoaderNodeType, TypeVersion: workflow.V(1)},
		{
			ID: "store", Name: "Simple Vector Store", Type: nodes.VectorStoreNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{"mode": "insert", "collection": collection, "clearStore": clearStore},
		},
	},
		ragEdge("c-main", workflow.ConnectionMain, "trigger", "main", "loader", "main"),
		ragEdge("c-document", workflow.ConnectionDocument, "loader", "document", "store", "document"),
	)
}

// runRAG compiles and runs one document as its own execution over the store.
func runRAG(t *testing.T, store nodes.VectorStore, provider *ragProvider, execution engine.ExecutionContext, document workflow.Document, input map[string]any) (engine.Result, error) {
	t.Helper()
	ir, err := workflow.Compile(document, answerToolRegistry(t))
	if err != nil {
		t.Fatalf("Compile(%s) error = %v", document.ID, err)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, answerToolPolicy(t, provider.server.URL), sqlGuard(), ai.NewLoopRuntime(), nil, nil, nodes.WithVectorStore(store)); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	execution.WorkflowID = document.ID
	return engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{
		Input: workflow.Item{JSON: input}, Credentials: answerToolCredentials(), Execution: execution,
	})
}

func ragMatchTexts(t *testing.T, result engine.Result) []string {
	t.Helper()
	output := result.Output["store"]
	if len(output) == 0 || len(output[0]) != 1 {
		t.Fatalf("store output = %#v, want one item", output)
	}
	matches, _ := output[0][0].JSON["matches"].([]any)
	texts := make([]string, 0, len(matches))
	for _, match := range matches {
		fields, _ := match.(map[string]any)
		texts = append(texts, fmt.Sprint(fields["text"]))
	}
	return texts
}

// The acceptance path on a default install: documents ingested by one
// execution are found by later ones, through Get Many, retrieve-as-tool and
// retrieve with a Vector Store Tool, across a restart, and only by the tenant
// that stored them.
func TestRAGRunsEndToEndOnSQLite(t *testing.T) {
	t.Parallel()

	path := t.TempDir() + "/kilasflow.db"
	store, _, shutDown := openVectorSQLite(t, path, "")
	provider := newRAGProvider(t)
	const leave = "Paid leave is 20 days per calendar year."
	tenant := func(execution string) engine.ExecutionContext {
		return engine.ExecutionContext{ID: execution, TenantID: "tenant-rag"}
	}

	// Three executions ingest one document each.
	for index, text := range []string{leave, "Expense reports are due on the fifth of each month.", "A laptop is replaced every three years."} {
		result, err := runRAG(t, store, provider, tenant(fmt.Sprintf("exec-ingest-%d", index)), ragIngestDocument(provider.server.URL, "hr", false), map[string]any{"text": text})
		if err != nil {
			t.Fatalf("ingest %d: Run() error = %v", index, err)
		}
		if stored := result.Output["store"]; len(stored) == 0 || len(stored[0]) != 1 || stored[0][0].JSON["collection"] != "hr" {
			t.Fatalf("ingest %d: store output = %#v, want one stored document in hr", index, stored)
		}
	}

	// The server restarts: a new handle over the same file.
	shutDown()
	store, _, _ = openVectorSQLite(t, path, "")

	getMany := ragDocument("wf_rag_get_many", provider.server.URL, []workflow.Node{{
		ID: "store", Name: "Simple Vector Store", Type: nodes.VectorStoreNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"mode": "getMany", "collection": "hr", "query": "How much leave do I get?", "topK": float64(2)},
	}}, ragEdge("c-main", workflow.ConnectionMain, "trigger", "main", "store", "main"))
	result, err := runRAG(t, store, provider, tenant("exec-get-many"), getMany, map[string]any{})
	if err != nil {
		t.Fatalf("Get many: Run() error = %v", err)
	}
	if texts := ragMatchTexts(t, result); len(texts) != 2 || texts[0] != leave {
		t.Fatalf("Get many matches = %q, want two with the leave policy first", texts)
	}

	// Another tenant runs the same workflow against the same collection name.
	if _, err := runRAG(t, store, provider, engine.ExecutionContext{ID: "exec-other", TenantID: "tenant-other"}, getMany, map[string]any{}); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("Get many as another tenant: error = %v, want the collection not to exist for it", err)
	}

	// Retrieve-as-tool: the agent calls the store directly.
	chatModel := workflow.Node{
		ID: "model", Name: "Chat Model", Type: nodes.ChatModelNodeType, TypeVersion: workflow.V(1),
		Parameters:  map[string]any{"model": "gpt-test", "baseUrl": provider.server.URL, "stream": false},
		Credentials: map[string]string{"httpBearerAuth": "cred-key"},
	}
	asTool := ragDocument("wf_rag_as_tool", provider.server.URL, []workflow.Node{
		{ID: "agent", Name: "AI Agent", Type: nodes.AgentNodeType, TypeVersion: workflow.V(1), Parameters: map[string]any{"prompt": "How many days of leave do I get?"}},
		chatModel,
		{
			ID: "store", Name: "Simple Vector Store", Type: nodes.VectorStoreNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{"mode": "retrieve-as-tool", "collection": "hr", "toolName": "hr_search", "toolDescription": "HR policies", "topK": float64(1)},
		},
	},
		ragEdge("c-main", workflow.ConnectionMain, "trigger", "main", "agent", "main"),
		ragEdge("c-model", workflow.ConnectionLanguageModel, "model", "model", "agent", "model"),
		ragEdge("c-tool", workflow.ConnectionTool, "store", "tool", "agent", "tools"),
	)
	provider.script(
		assistantToolCalls(`{"name":"hr_search","arguments":"{\"query\":\"days of leave\"}"}`),
		assistantAnswer("You get 20 days."),
	)
	result, err = runRAG(t, store, provider, tenant("exec-as-tool"), asTool, map[string]any{})
	if err != nil {
		t.Fatalf("retrieve-as-tool: Run() error = %v", err)
	}
	if output := result.Output["agent"]; len(output) == 0 || len(output[0]) == 0 || output[0][0].JSON["output"] != "You get 20 days." {
		t.Fatalf("retrieve-as-tool: agent output = %#v", output)
	}
	chats := provider.recordedChats()
	if len(chats) != 2 || !strings.Contains(chats[1], leave) || strings.Contains(chats[1], "laptop") {
		t.Fatalf("retrieve-as-tool: the agent's second turn = %v, want the leave policy alone fed back as the tool result", chats)
	}

	// Retrieve: the store feeds a Vector Store Tool, which answers with its
	// own model. answerToolDocument is that graph, over collection hr.
	provider.script(
		assistantToolCalls(`{"name":"hr_policies","arguments":"{\"query\":\"How many days of leave?\"}"}`),
		assistantAnswer("Twenty days, per the leave policy."),
		assistantAnswer("You get 20 days of paid leave."),
	)
	result, err = runRAG(t, store, provider, tenant("exec-retrieve"), answerToolDocument(provider.server.URL), map[string]any{})
	if err != nil {
		t.Fatalf("retrieve: Run() error = %v", err)
	}
	if output := result.Output["agent"]; len(output) == 0 || len(output[0]) == 0 || output[0][0].JSON["output"] != "You get 20 days of paid leave." {
		t.Fatalf("retrieve: agent output = %#v", output)
	}
	if chats := provider.recordedChats(); len(chats) != 3 || !strings.Contains(chats[1], leave) {
		t.Fatalf("retrieve: the tool model's request = %v, want the retrieved leave policy in it", chats)
	}

	// Clear Store: the next ingest replaces the collection instead of adding.
	if _, err := runRAG(t, store, provider, tenant("exec-clear"), ragIngestDocument(provider.server.URL, "hr", true), map[string]any{"text": "Parking is free for staff."}); err != nil {
		t.Fatalf("ingest with clearStore: Run() error = %v", err)
	}
	result, err = runRAG(t, store, provider, tenant("exec-after-clear"), getMany, map[string]any{})
	if err != nil {
		t.Fatalf("Get many after clearStore: Run() error = %v", err)
	}
	if texts := ragMatchTexts(t, result); len(texts) != 1 || texts[0] != "Parking is free for staff." {
		t.Fatalf("Get many after clearStore = %q, want only the document ingested with it", texts)
	}
}
