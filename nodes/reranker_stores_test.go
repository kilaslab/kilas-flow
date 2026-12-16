package nodes_test

// FEAT-gt1dor review: Get Many reranks on every store path, a match with no
// text is sent as a single space so indexes stay aligned, and the agent's
// Supabase retriever reranks what it finds.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// rerankCandidates are what every store finds for the query, in its own
// order: a short match, one with no text, and the longest. Reranked by
// length with a top N of 2, the longest comes first and the empty one goes.
var rerankCandidates = []string{"Leave.", "", "Paid leave is 20 days a year."}

// rerankSent is what Cohere is sent for them: the empty one as one space.
var rerankSent = []any{"Leave.", " ", "Paid leave is 20 days a year."}

const rerankQuery = "How much leave?"

// rerankedText is a store's match's text, whatever shape the store gives it.
func rerankedText(match map[string]any) string {
	if text, ok := match["text"].(string); ok {
		return text
	}
	document, _ := match["document"].(map[string]any)
	text, _ := document["pageContent"].(string)
	return text
}

// matchesOf is a Get Many's matches, whether the store answers one item
// holding the list or one item per match.
func matchesOf(t *testing.T, output workflow.NodeOutput) []map[string]any {
	t.Helper()
	if len(output) == 0 || len(output[0]) == 0 {
		t.Fatalf("output = %#v, want items", output)
	}
	if list, ok := output[0][0].JSON["matches"].([]any); ok {
		matches := make([]map[string]any, 0, len(list))
		for _, raw := range list {
			match, _ := raw.(map[string]any)
			matches = append(matches, match)
		}
		return matches
	}
	matches := make([]map[string]any, 0, len(output[0]))
	for _, item := range output[0] {
		matches = append(matches, item.JSON)
	}
	return matches
}

// rerankCredentials adds the Cohere credential to a store's resolver.
type rerankCredentials struct {
	store  engine.CredentialResolver
	cohere engine.Credential
}

func (resolver rerankCredentials) ResolveCredential(ctx context.Context, id string) (engine.Credential, error) {
	if id == "cred-co" {
		return resolver.cohere, nil
	}
	return resolver.store.ResolveCredential(ctx, id)
}

func TestGetManyReranksOnEveryStore(t *testing.T) {
	t.Parallel()
	for _, store := range []struct {
		name string
		// parallel is false for a store whose fixture is one shared database.
		parallel bool
		run      func(t *testing.T, reranker *embeddingsServer) workflow.NodeOutput
	}{
		{"in-memory (simple)", true, func(t *testing.T, reranker *embeddingsServer) workflow.NodeOutput {
			vectors, _, _ := openVectorSQLite(t, t.TempDir()+"/kilasflow.db", "")
			return runInternalStoreGetMany(t, vectors, reranker)
		}},
		{"internal PGVector", false, func(t *testing.T, reranker *embeddingsServer) workflow.NodeOutput {
			vectors, _ := openVectorPostgres(t)
			return runInternalStoreGetMany(t, vectors, reranker)
		}},
		{"customer PGVector", true, runCustomerPGVectorGetMany},
		{"Supabase", true, func(t *testing.T, reranker *embeddingsServer) workflow.NodeOutput {
			supa := newSupaStub(t, func(call supaCall) (int, string) {
				return http.StatusOK, `[
					{"id": 1, "content": "Leave.", "metadata": {}, "similarity": 0.9},
					{"id": 2, "content": "", "metadata": {}, "similarity": 0.8},
					{"id": 3, "content": "Paid leave is 20 days a year.", "metadata": {}, "similarity": 0.7}
				]`
			})
			embed := newSupaEmbeddings(t)
			request := supaRequest(supa.URL, supaSecret)
			request.Credentials = rerankCredentials{store: request.Credentials, cohere: cohereCredential(reranker.server.URL)}
			output, err := supaExecutor(t, supa.URL, embed.URL, reranker.server.URL).Execute(context.Background(), supaIR(map[string]any{
				"mode": "load", "tableName": supaTableLocator("hr_docs"), "query": rerankQuery, "topK": float64(3), "useReranker": true,
			}), workflow.NodeInput{
				"main": {{JSON: map[string]any{}}}, "embedding": supaEmbeddingDescriptor(embed.URL), "reranker": {rerankerItem()},
			}, request)
			if err != nil {
				t.Fatalf("Execute() = %v", err)
			}
			return output
		}},
		{"Qdrant", true, func(t *testing.T, reranker *embeddingsServer) workflow.NodeOutput {
			fake := newFakeQdrant(t)
			for index, text := range rerankCandidates {
				fake.searchHits = append(fake.searchHits, map[string]any{
					"id": index + 1, "score": 0.9 - float64(index)/10, "payload": map[string]any{"content": text, "metadata": map[string]any{}},
				})
			}
			resolver := newQdrantCredentials(fake.server.URL)
			resolver.byID["cred-co"] = cohereCredential(reranker.server.URL)
			output, err := qdrantExecutor(qdrantPolicy(t, fake.server.URL, reranker.server.URL)).Execute(context.Background(), qdrantNode(map[string]any{
				"mode": "load", "prompt": rerankQuery, "topK": float64(3), "useReranker": true,
			}), workflow.NodeInput{
				"embedding": {qdrantEmbeddingsItem(fake.server.URL + "/v1")}, "reranker": {rerankerItem()},
			}, qdrantRequest(resolver))
			if err != nil {
				t.Fatalf("Execute() = %v", err)
			}
			return output
		}},
		{"Pinecone", true, func(t *testing.T, reranker *embeddingsServer) workflow.NodeOutput {
			fake := newFakePinecone(t)
			for index, text := range rerankCandidates {
				fake.matches = append(fake.matches, map[string]any{
					"id": strconv.Itoa(index + 1), "score": 0.9 - float64(index)/10, "metadata": map[string]any{"text": text},
				})
			}
			executor, _ := nodes.NewVectorStorePineconeExecutorAt(qdrantPolicy(t, fake.server.URL, reranker.server.URL), fake.server.URL)
			output, err := executor.Execute(context.Background(), pineconeIR(map[string]any{
				"mode": "load", "pineconeIndex": "docs", "query": rerankQuery, "topK": float64(3), "useReranker": true,
			}), workflow.NodeInput{
				"main": {{JSON: map[string]any{}}}, "embedding": {fake.embeddingsItem()}, "reranker": {rerankerItem()},
			}, engine.Request{Credentials: rerankCredentials{store: fake.credentials(), cohere: cohereCredential(reranker.server.URL)}})
			if err != nil {
				t.Fatalf("Execute() = %v", err)
			}
			return output
		}},
	} {
		t.Run(store.name, func(t *testing.T) {
			if store.parallel {
				t.Parallel()
			}
			reranker := newEmbeddingsServer(t, rerankByLength)
			matches := matchesOf(t, store.run(t, reranker))
			calls := reranker.recorded()
			if len(calls) != 1 {
				t.Fatalf("%d rerank calls, want one", len(calls))
			}
			if calls[0].body["query"] != rerankQuery || calls[0].body["top_n"] != float64(2) ||
				!reflect.DeepEqual(calls[0].body["documents"], rerankSent) {
				t.Errorf("rerank call = %#v, want the query, top N 2 and the candidates in the store's order, the empty one as a space", calls[0].body)
			}
			if len(matches) != 2 {
				t.Fatalf("matches = %#v, want the reranker's top 2", matches)
			}
			for index, want := range []struct {
				text  string
				score float64
			}{{"Paid leave is 20 days a year.", 0.29}, {"Leave.", 0.06}} {
				if got := rerankedText(matches[index]); got != want.text || matches[index]["relevanceScore"] != want.score {
					t.Errorf("match %d = %#v, want %q with relevanceScore %v", index+1, matches[index], want.text, want.score)
				}
			}
		})
	}
}

// runInternalStoreGetMany is Get Many on the install's own store (SQLite for
// the simple store, PostgreSQL for PGVector), through pgvector.go's search.
func runInternalStoreGetMany(t *testing.T, vectors nodes.VectorStore, reranker *embeddingsServer) workflow.NodeOutput {
	t.Helper()
	ctx := context.Background()
	tenant := agentExecution().TenantID
	// 384 is the smallest width the PostgreSQL store keeps a table for; the
	// SQLite store takes any width, so both run the same vectors.
	const width = 384
	if _, err := vectors.EnsureCollection(ctx, tenant, "kb", width, "cosine", "hnsw"); err != nil {
		t.Fatalf("EnsureCollection() = %v", err)
	}
	vector := func(first, second float64) []float64 {
		values := make([]float64, width)
		values[0], values[1] = first, second
		return values
	}
	embeddings := [][]float64{vector(1, 0), vector(1, 0.2), vector(1, 0.5)}
	documents := make([]nodes.VectorDocument, 0, len(rerankCandidates))
	for index, text := range rerankCandidates {
		documents = append(documents, nodes.VectorDocument{ID: fmt.Sprintf("doc-%d", index+1), Content: text, Embedding: embeddings[index]})
	}
	queryVector := make([]any, width)
	for index := range queryVector {
		queryVector[index] = 0.0
	}
	queryVector[0] = 1.0
	if err := vectors.Insert(ctx, tenant, "kb", documents); err != nil {
		t.Fatalf("Insert() = %v", err)
	}
	executor := nodes.NewVectorStoreExecutor(vectors).WithEmbedder(nodes.NewEmbeddingsExecutor(reranker.policy, availableVectorStub{}))
	output, err := executor.Execute(ctx, workflow.IRNode{
		ID: "store", Name: "Vector Store", Type: nodes.VectorStoreNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{
			"mode": "load", "collection": "kb", "query": rerankQuery, "queryVector": queryVector,
			"topK": float64(3), "useReranker": true,
		},
	}, workflow.NodeInput{"reranker": {rerankerItem()}}, engine.Request{
		Credentials: chatCredentials{"cred-co": cohereCredential(reranker.server.URL)}, Execution: agentExecution(),
	})
	if err != nil {
		t.Fatalf("Execute() = %v", err)
	}
	return output
}

// runCustomerPGVectorGetMany is Get Many on a customer's own PostgreSQL
// table, through pgvector_customer.go's search. It needs a live pgvector,
// gated like the store's other live coverage.
func runCustomerPGVectorGetMany(t *testing.T, reranker *embeddingsServer) workflow.NodeOutput {
	t.Helper()
	dsn := os.Getenv("KILASFLOW_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set KILASFLOW_TEST_POSTGRES_DSN to run the customer PGVector coverage")
	}
	parsed, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("ParseConfig() error = %v", err)
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })
	if _, err := admin.Exec(ctx, `CREATE EXTENSION IF NOT EXISTS vector`); err != nil {
		t.Skipf("CREATE EXTENSION vector: %v", err)
	}
	const table = "kf_rerank_customer_docs"
	if _, err := admin.Exec(ctx, `DROP TABLE IF EXISTS `+table); err != nil {
		t.Fatalf("drop table: %v", err)
	}
	if _, err := admin.Exec(ctx, `CREATE TABLE `+table+` (id TEXT PRIMARY KEY, text TEXT, metadata JSONB, embedding VECTOR(2))`); err != nil {
		t.Fatalf("create table: %v", err)
	}
	t.Cleanup(func() { _, _ = admin.Exec(context.Background(), `DROP TABLE IF EXISTS `+table) })
	for index, text := range rerankCandidates {
		vector := []string{"[1,0]", "[1,0.2]", "[1,0.5]"}[index]
		if _, err := admin.Exec(ctx, `INSERT INTO `+table+` (id, text, metadata, embedding) VALUES ($1, $2, '{}', $3::vector)`,
			fmt.Sprintf("doc-%d", index+1), text, vector); err != nil {
			t.Fatalf("insert: %v", err)
		}
	}
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"data":[{"embedding":[1,0],"index":0}]}`)
	}))
	t.Cleanup(provider.Close)
	providerURL, _ := url.Parse(provider.URL)
	rerankerURL, _ := url.Parse(reranker.server.URL)
	policy := safehttp.DefaultPolicy()
	policy.AllowedPrivateEndpoints = []string{parsed.Host + ":" + strconv.Itoa(int(parsed.Port)), providerURL.Host, rerankerURL.Host}
	executor := nodes.NewVectorStorePGVectorExecutor(nodes.NewEmbeddingsExecutor(policy, availableVectorStub{}), sqlnode.Guard{Policy: policy})
	request := engine.Request{
		Credentials: credentialMap{
			"cred-pg": {
				ID: "cred-pg", Name: "Customer Postgres", Type: "postgres",
				Fields: map[string]string{
					"host": parsed.Host, "port": strconv.Itoa(int(parsed.Port)), "database": parsed.Database,
					"user": parsed.User, "password": parsed.Password, "sslMode": "disable",
				},
				AllowedDomains: []string{parsed.Host},
			},
			"cred-emb": {
				ID: "cred-emb", Name: "Embeddings", Type: "openAiApi",
				Fields: map[string]string{"apiKey": "secret-key"}, AllowedDomains: []string{httptestHost(provider.URL)},
			},
			"cred-co": cohereCredential(reranker.server.URL),
		},
		Execution: engine.ExecutionContext{TenantID: "tenant-rag"},
	}
	output, err := executor.Execute(ctx, workflow.IRNode{
		ID: "vs", Name: "PGVector", Type: nodes.VectorStorePGVectorNodeType, TypeVersion: workflow.V(1),
		Parameters:  map[string]any{"mode": "load", "tableName": table, "query": rerankQuery, "topK": float64(3), "useReranker": true},
		Credentials: map[string]string{"postgres": "cred-pg"},
	}, workflow.NodeInput{
		"embedding": {{JSON: map[string]any{"$ai": map[string]any{
			"kind": "embeddings", "model": "text-embedding-3-small", "baseUrl": provider.URL, "credentialId": "cred-emb",
		}}}},
		"reranker": {rerankerItem()},
	}, request)
	if err != nil {
		t.Fatalf("Execute() = %v", err)
	}
	return output
}

// The agent's Supabase retriever (the Vector Store Tool's own Supabase
// branch) reranks the rows the match function answers.
func TestSupabaseRetrieveAsToolReranksWhatTheAgentRetrieves(t *testing.T) {
	t.Parallel()
	supa := newSupaStub(t, func(call supaCall) (int, string) {
		return http.StatusOK, `[
			{"id": 1, "content": "Leave.", "metadata": {}, "similarity": 0.9},
			{"id": 2, "content": "", "metadata": {}, "similarity": 0.8},
			{"id": 3, "content": "Paid leave is 20 days a year.", "metadata": {}, "similarity": 0.7}
		]`
	})
	embed := newSupaEmbeddings(t)
	reranker := newEmbeddingsServer(t, rerankByLength)
	policy := supaPolicy(t, supa.URL, embed.URL, reranker.server.URL)
	request := supaRequest(supa.URL, supaSecret)
	request.Credentials = rerankCredentials{store: request.Credentials, cohere: cohereCredential(reranker.server.URL)}
	store := nodes.NewVectorStoreSupabaseExecutor(policy, nodes.NewEmbeddingsExecutor(policy, availableVectorStub{}))
	output, err := store.Execute(context.Background(), supaIR(map[string]any{
		"mode": "retrieve-as-tool", "tableName": supaTableLocator("hr_docs"), "topK": float64(3), "toolName": "hr_lookup", "useReranker": true,
	}), workflow.NodeInput{"embedding": supaEmbeddingDescriptor(embed.URL), "reranker": {rerankerItem()}}, request)
	if err != nil {
		t.Fatalf("Execute() = %v", err)
	}
	descriptor, _ := output[0][0].JSON["$ai"].(map[string]any)
	agent := nodes.NewAgentExecutor(nil, policy, nil, nodes.WithAgentVectorStore(nil, nodes.NewEmbeddingsExecutor(policy, availableVectorStub{})))
	tool, err := nodes.VectorStoreToolFromForTest(agent, workflow.IRNode{Name: "AI Agent"}, descriptor, request)
	if err != nil {
		t.Fatalf("toolFrom() = %v", err)
	}
	result, err := tool.Invoke(context.Background(), json.RawMessage(`{"query":"How much leave?"}`))
	if err != nil {
		t.Fatalf("Invoke() = %v", err)
	}
	var found struct {
		Matches []map[string]any `json:"matches"`
	}
	if err := json.Unmarshal([]byte(result), &found); err != nil || len(found.Matches) != 2 {
		t.Fatalf("result = %s (%v), want the top 2", result, err)
	}
	if found.Matches[0]["text"] != "Paid leave is 20 days a year." || found.Matches[0]["relevanceScore"] != 0.29 ||
		found.Matches[0]["similarity"] != 0.7 || found.Matches[1]["text"] != "Leave." {
		t.Errorf("matches = %#v, want the reranked rows, most relevant first, with Supabase's similarity kept", found.Matches)
	}
	calls := reranker.recorded()
	if len(calls) != 1 || calls[0].body["query"] != "How much leave?" || !reflect.DeepEqual(calls[0].body["documents"], rerankSent) {
		t.Fatalf("rerank calls = %+v, want the agent's query and the rows, the empty one as a space", calls)
	}
}

// A store descriptor whose reranker field is not a reranker is refused when
// the agent builds the tool, rather than answering unranked.
func TestAgentToolRefusesARerankerOfTheWrongKind(t *testing.T) {
	t.Parallel()
	policy := qdrantPolicy(t)
	agent := nodes.NewAgentExecutor(nil, policy, nil, nodes.WithAgentVectorStore(nil, nodes.NewEmbeddingsExecutor(policy, availableVectorStub{})))
	output, err := qdrantExecutor(policy).Execute(context.Background(), qdrantNode(map[string]any{
		"mode": "retrieve-as-tool", "toolName": "handbook", "toolDescription": "The handbook",
	}), workflow.NodeInput{"embedding": {qdrantEmbeddingsItem("https://api.openai.com/v1")}},
		qdrantRequest(newQdrantCredentials("https://qdrant.example.com:6333")))
	if err != nil {
		t.Fatalf("Execute() = %v", err)
	}
	for _, wrong := range []any{
		map[string]any{"kind": "embeddings", "nodeName": "Embeddings"},
		"reranker",
	} {
		descriptor, _ := output[0][0].JSON["$ai"].(map[string]any)
		copied := map[string]any{}
		for key, value := range descriptor {
			copied[key] = value
		}
		copied["reranker"] = wrong
		if _, err := nodes.VectorStoreToolFromForTest(agent, workflow.IRNode{Name: "AI Agent"}, copied, engine.Request{}); err == nil ||
			!strings.Contains(err.Error(), "reranker") {
			t.Errorf("toolFrom(reranker %#v) = %v, want it refused", wrong, err)
		}
	}
}
