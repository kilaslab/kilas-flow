package nodes_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// availableVectorStub is the VectorAvailability a test wires in when the
// behaviour under test is the HTTP call, not the tier gate.
type availableVectorStub struct{}

func (availableVectorStub) CheckAvailable(_ context.Context) error { return nil }

func vectorRequest(nodeType string, parameters map[string]any, credentials map[string]string) workflow.IRNode {
	return workflow.IRNode{
		ID: "vec-1", Name: "Vector", Type: nodeType, TypeVersion: workflow.V(1),
		Parameters: parameters, Credentials: credentials,
	}
}

func vectorTenantRequest(resolver engine.CredentialResolver) engine.Request {
	return engine.Request{
		Credentials: resolver,
		Execution:   engine.ExecutionContext{TenantID: "tenant-vector"},
	}
}

func TestVectorNodesRefuseWithoutTheTier(t *testing.T) {
	t.Parallel()

	// A driver with no store of its own. SQLite and PostgreSQL both carry
	// one, so neither has a reason to refuse at wiring time.
	reason := nodes.VectorUnavailableReason("mysql")
	if !strings.Contains(reason, "pgvector") {
		t.Fatalf("mysql reason = %q, want the pgvector install message", reason)
	}
	for _, driver := range []string{"postgres", "sqlite"} {
		if got := nodes.VectorUnavailableReason(driver); got != "" {
			t.Fatalf("%s reason = %q, want empty", driver, got)
		}
	}
	// Only the vector store needs the extension: the embeddings node calls an
	// OpenAI-compatible HTTP API and runs on any driver, so a message that said
	// it was unavailable would send an operator to install pgvector for a node
	// that never needed it.
	for _, driver := range []string{"mysql", ""} {
		if got := nodes.VectorUnavailableReason(driver); strings.Contains(got, "embeddings") || !strings.Contains(got, "vector store node") {
			t.Fatalf("reason for driver %q = %q, want a message about the vector store node alone", driver, got)
		}
	}

	// The definitions are built the way the server builds them: with the
	// tier's answer for this install. Validate is pure, so it is asked
	// directly rather than through a registration the wiring owns.
	embeddings := nodes.EmbeddingsNode(reason)
	if err := embeddings.Validate(workflow.Node{Parameters: map[string]any{"model": "text-embedding-3-small"}, Credentials: map[string]string{"openAiApi": "c"}}); err != nil {
		t.Fatalf("embeddings validate without a store = %v, want nil now that embeddings do not need pgvector", err)
	}
	store := nodes.VectorStoreNode(reason)
	if err := store.Validate(workflow.Node{Parameters: map[string]any{"operation": "search", "collection": "docs"}}); err == nil || !strings.Contains(err.Error(), "pgvector") {
		t.Fatalf("vector store validate without a store = %v, want the install message", err)
	}
}

func TestVectorStoreValidateChecksStaticConfiguration(t *testing.T) {
	t.Parallel()

	definition := nodes.VectorStoreNode("")
	cases := map[string]map[string]any{
		"unknown operation":  {"operation": "upsert", "collection": "docs"},
		"missing collection": {"operation": "search"},
		"unknown distance":   {"operation": "insert", "collection": "docs", "distance": "manhattan"},
		"unknown index type": {"operation": "insert", "collection": "docs", "indexType": "flat"},
		"topK zero":          {"operation": "search", "collection": "docs", "topK": float64(0)},
		"topK negative":      {"mode": "getMany", "collection": "docs", "topK": float64(-1)},
		"topK fraction":      {"mode": "getMany", "collection": "docs", "topK": 1.5},
		"topK text":          {"mode": "retrieve-as-tool", "collection": "docs", "topK": "abc"},
		"topK too large":     {"mode": "retrieve-as-tool", "collection": "docs", "topK": 1e9},
	}
	for name, parameters := range cases {
		if err := checkOnTheWayIn(definition.Validate, definition.ValidateNew, workflow.Node{Parameters: parameters}); err == nil {
			t.Errorf("%s: validate = nil, want an error", name)
		}
	}
	// Defaults apply: no operation names insert, so an explicit collection
	// with valid options passes.
	valid := []map[string]any{
		{"collection": "docs"},
		{"operation": "insert", "collection": "docs", "distance": "cosine", "indexType": "hnsw"},
		{"operation": "search", "collection": "docs", "distance": "l2", "indexType": "ivfflat"},
		{"operation": "delete", "collection": "docs", "distance": "ip"},
		{"operation": "search", "collection": "docs", "topK": float64(100)},
		{"operation": "search", "collection": "docs", "topK": map[string]any{"mode": "expression", "value": "{{ $json.k }}"}},
		// An insert does not read Top K, so a value left behind does not block it.
		{"operation": "insert", "collection": "docs", "topK": float64(0)},
	}
	for index, parameters := range valid {
		if err := checkOnTheWayIn(definition.Validate, definition.ValidateNew, workflow.Node{Parameters: parameters}); err != nil {
			t.Errorf("valid[%d]: validate = %v, want nil", index, err)
		}
	}
}

func TestEmbeddingsValidateRequiresAModel(t *testing.T) {
	t.Parallel()

	definition := nodes.EmbeddingsNode("")
	if err := definition.Validate(workflow.Node{Parameters: map[string]any{}}); err == nil {
		t.Fatal("validate without a model = nil, want an error")
	}
	if err := definition.Validate(workflow.Node{Parameters: map[string]any{"model": "text-embedding-3-small"}}); err != nil {
		t.Fatalf("validate = %v, want nil (the credential is checked when the node embeds)", err)
	}
}

func TestDisabledVectorStoreFailsEveryOperationWithTheReason(t *testing.T) {
	t.Parallel()

	store := nodes.NewDisabledVectorStore("install pgvector first")
	ctx := context.Background()
	if err := store.CheckAvailable(ctx); err == nil || !strings.Contains(err.Error(), "pgvector") {
		t.Fatalf("CheckAvailable = %v, want the reason", err)
	}
	if _, err := store.EnsureCollection(ctx, "tenant", "docs", 384, "cosine", "hnsw"); err == nil {
		t.Fatal("EnsureCollection = nil, want the reason")
	}
	if err := store.Insert(ctx, "tenant", "docs", []nodes.VectorDocument{{Content: "hi"}}); err == nil {
		t.Fatal("Insert = nil, want the reason")
	}
	if _, err := store.Search(ctx, "tenant", "docs", []float64{0.1}, 4, nil); err == nil {
		t.Fatal("Search = nil, want the reason")
	}
	if _, err := store.Delete(ctx, "tenant", "docs", []string{"id"}); err == nil {
		t.Fatal("Delete = nil, want the reason")
	}

	executor := nodes.NewVectorStoreExecutor(store)
	ir := vectorRequest(nodes.VectorStoreNodeType, map[string]any{"operation": "search", "collection": "docs"}, nil)
	if _, err := executor.Execute(ctx, ir, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, vectorTenantRequest(nil)); err == nil || !strings.Contains(err.Error(), "pgvector") {
		t.Fatalf("executor on sqlite = %v, want the install message", err)
	}
}

func TestEmbeddingsExecutorCallsTheProviderThroughThePolicy(t *testing.T) {
	t.Parallel()

	var gotAuth, gotModel string
	var gotInputs []any
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		var body struct {
			Model string   `json:"model"`
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		gotModel = body.Model
		for _, text := range body.Input {
			gotInputs = append(gotInputs, text)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"data":[{"embedding":[0.1,0.2,0.3],"index":0},{"embedding":[0.4,0.5,0.6],"index":1}]}`)
	}))
	t.Cleanup(provider.Close)

	target, _ := url.Parse(provider.URL)
	policy := safehttp.DefaultPolicy()
	policy.AllowedPrivateEndpoints = []string{target.Host}
	executor := nodes.NewEmbeddingsExecutor(policy, availableVectorStub{})

	resolver := &stubCredentials{credential: engine.Credential{
		ID: "cred-emb", Name: "Embeddings key", Type: "openAiApi",
		Fields: map[string]string{"apiKey": "secret-key"}, AllowedDomains: []string{"127.0.0.1"},
	}}
	ir := vectorRequest(nodes.EmbeddingsNodeType, map[string]any{
		"model": "text-embedding-3-small", "baseUrl": provider.URL,
	}, map[string]string{"openAiApi": "cred-emb"})
	input := workflow.NodeInput{"main": {
		{JSON: map[string]any{"text": "first"}},
		{JSON: map[string]any{"text": "second", "keep": true}},
	}}
	output, err := executor.Execute(context.Background(), ir, input, vectorTenantRequest(resolver))
	if err != nil {
		t.Fatalf("Execute = %v", err)
	}
	if gotAuth != "Bearer secret-key" {
		t.Errorf("Authorization = %q, want the credential's key", gotAuth)
	}
	if gotModel != "text-embedding-3-small" {
		t.Errorf("model = %q, want text-embedding-3-small", gotModel)
	}
	if len(output) != 2 || len(output[0]) != 2 {
		t.Fatalf("Execute produced %d streams of %d items, want two streams and two main items", len(output), len(output[0]))
	}
	first := output[0][0].JSON["embedding"]
	embedding, ok := first.([]float64)
	if !ok || len(embedding) != 3 || embedding[0] != 0.1 {
		t.Errorf("first embedding = %#v, want the provider's vector", first)
	}
	if output[0][1].JSON["keep"] != true {
		t.Error("the second item lost the fields it arrived with")
	}
}

// A long document has more chunks than one request may carry, and its vectors
// come to more than one answer used to be read for. A provider that is busy is
// asked again.
func TestEmbeddingsOfManyTextsGoOutInBatches(t *testing.T) {
	t.Parallel()

	// Three thousand numbers a vector, laid out as OpenAI lays them out.
	numbers := strings.Repeat("            0.0123456789012345,\n", 3071) + "            0.0123456789012345\n"
	var sizes []int
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		sizes = append(sizes, len(body.Input))
		switch {
		case len(body.Input) > 100:
			http.Error(w, "at most 100 requests can be in one batch", http.StatusBadRequest)
			return
		case len(sizes) == 2:
			w.Header().Set("Retry-After", "3")
			http.Error(w, "slow down", http.StatusTooManyRequests)
			return
		}
		fmt.Fprint(w, `{"data":[`)
		for index, text := range body.Input {
			if index > 0 {
				fmt.Fprint(w, ",")
			}
			fmt.Fprintf(w, `{"index":%d,"embedding":[%s,`, index, strings.TrimPrefix(text, "text "))
			fmt.Fprint(w, numbers, "]}")
		}
		fmt.Fprint(w, `]}`)
	}))
	t.Cleanup(provider.Close)
	target, _ := url.Parse(provider.URL)
	policy := safehttp.DefaultPolicy()
	policy.AllowedPrivateEndpoints = []string{target.Host}
	var waited []time.Duration
	executor := nodes.NewEmbeddingsExecutor(policy, availableVectorStub{}).WithClockForTest(time.Now, func(_ context.Context, wait time.Duration) error {
		waited = append(waited, wait)
		return nil
	})

	texts := make([]string, 120)
	for index := range texts {
		texts[index] = fmt.Sprintf("text %d", index)
	}
	vectors, err := executor.EmbedFromDescriptor(context.Background(), "Store", map[string]any{
		"kind": "embeddings", "model": "gemini-embedding-001", "baseUrl": provider.URL,
	}, vectorTenantRequest(nil), texts)
	if err != nil {
		t.Fatalf("EmbedFromDescriptor() = %v", err)
	}
	if !slices.Equal(sizes, []int{100, 20, 20}) || !slices.Equal(waited, []time.Duration{3 * time.Second}) {
		t.Errorf("requests of %v texts after waits of %v, want 100, then 20 twice with the wait asked for", sizes, waited)
	}
	for index, vector := range vectors {
		if vector[0] != float64(index) {
			t.Fatalf("text %d got the vector of text %v", index, vector[0])
		}
	}
}

// A compatible server may leave the vectors' numbers out. All but the last were
// stored without a vector.
func TestEmbeddingsWithNoNumbersKeepTheirOrder(t *testing.T) {
	t.Parallel()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"data":[{"embedding":[1]},{"embedding":[2]},{"embedding":[3]}]}`)
	}))
	t.Cleanup(provider.Close)
	target, _ := url.Parse(provider.URL)
	policy := safehttp.DefaultPolicy()
	policy.AllowedPrivateEndpoints = []string{target.Host}
	vectors, err := nodes.NewEmbeddingsExecutor(policy, availableVectorStub{}).EmbedFromDescriptor(context.Background(), "Store", map[string]any{
		"kind": "embeddings", "model": "m", "baseUrl": provider.URL,
	}, vectorTenantRequest(nil), []string{"a", "b", "c"})
	if err != nil || !reflect.DeepEqual(vectors, [][]float64{{1}, {2}, {3}}) {
		t.Errorf("vectors = %v, %v, want them in the order of the texts", vectors, err)
	}
}

func TestEmbeddingsExecutorRefusesAPrivateProviderUnderTheDefaultPolicy(t *testing.T) {
	t.Parallel()

	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"data":[]}`)
	}))
	t.Cleanup(provider.Close)

	// The default policy with no private-endpoint grant: the call must fail
	// as a policy refusal before a socket opens, exactly as a chat model
	// pointed at the same address would.
	executor := nodes.NewEmbeddingsExecutor(safehttp.DefaultPolicy(), availableVectorStub{})
	resolver := &stubCredentials{credential: engine.Credential{
		ID: "cred-emb", Name: "Embeddings key", Type: "openAiApi",
		Fields: map[string]string{"apiKey": "secret-key"}, AllowedDomains: []string{"127.0.0.1"},
	}}
	ir := vectorRequest(nodes.EmbeddingsNodeType, map[string]any{
		"model": "text-embedding-3-small", "baseUrl": provider.URL,
	}, map[string]string{"openAiApi": "cred-emb"})
	input := workflow.NodeInput{"main": {{JSON: map[string]any{"text": "hello"}}}}
	if _, err := executor.Execute(context.Background(), ir, input, vectorTenantRequest(resolver)); err == nil {
		t.Fatal("Execute against a private address under the default policy = nil, want a refusal")
	}
}

// openVectorPostgres migrates a throwaway database on the gated server and
// hands back the store bound to its prefix. A fresh database rather than the
// shared one: the migration runner refuses to create a second prefixed schema
// beside bare tables, so reusing the shared database would either fail or
// disturb the packages that own it.
func openVectorPostgres(t *testing.T) (*nodes.PostgresVectorStore, *sql.DB) {
	t.Helper()
	handle, raw := throwawayPostgres(t)
	ctx := context.Background()
	// The extension is per-database, not per-server. The probe above asks
	// pg_available_extensions, which only says the server carries pgvector's
	// binaries; the migration runner gates 000006 on pg_extension, which it
	// asks of the database being migrated — and this one is a fresh clone of
	// template1, so it has none. Without this the migration is recorded as
	// skipped and every table it owns is missing.
	//
	// Installed here rather than in the migration on purpose: the migration
	// keeps failing loudly for a shared database whose owner has not run
	// CREATE EXTENSION vector, because CREATE EXTENSION needs a privilege a
	// shared-database role very often does not have. A test harness owns its
	// throwaway database and can grant itself the extension; an operator's
	// workflow cannot.
	if _, err := raw.ExecContext(ctx, `CREATE EXTENSION IF NOT EXISTS vector`); err != nil {
		t.Fatalf("install pgvector in the throwaway database: %v", err)
	}
	if err := database.Migrate(handle, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("migrate throwaway database: %v", err)
	}
	// The migration files are re-runnable, so migrating the same database a
	// second time is a no-op rather than 42P07 on the tables the first pass
	// created.
	if err := database.Migrate(handle, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("migrate throwaway database again: %v", err)
	}
	return nodes.NewPostgresVectorStore(raw, "kvtest_"), raw
}

// throwawayPostgres is that database before its first migration, without the
// extension, on a server that has it to give.
func throwawayPostgres(t *testing.T) (*database.DB, *sql.DB) {
	t.Helper()
	dsn := os.Getenv("KILASFLOW_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set KILASFLOW_TEST_POSTGRES_DSN to run the pgvector integration coverage")
	}
	parsed, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("%s is not a URL: %v", os.Getenv("KILASFLOW_TEST_POSTGRES_DSN"), err)
	}
	admin, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open admin database: %v", err)
	}
	defer admin.Close()
	var available bool
	if err := admin.QueryRow(`SELECT EXISTS (SELECT 1 FROM pg_available_extensions WHERE name = 'vector')`).Scan(&available); err != nil {
		t.Fatalf("probe pgvector availability: %v", err)
	}
	if !available {
		t.Skip("this PostgreSQL was built without the pgvector extension; install pgvector (for example the pgvector/pgvector:pg17 image) to run this coverage")
	}
	ctx := context.Background()
	if _, err := admin.ExecContext(ctx, `DROP DATABASE IF EXISTS kf_vector_test`); err != nil {
		t.Fatalf("drop throwaway database: %v", err)
	}
	if _, err := admin.ExecContext(ctx, `CREATE DATABASE kf_vector_test`); err != nil {
		t.Fatalf("create throwaway database: %v", err)
	}
	t.Cleanup(func() {
		_, _ = admin.ExecContext(context.Background(), `DROP DATABASE IF EXISTS kf_vector_test`)
	})
	parsed.Path = "/kf_vector_test"
	handle, err := database.Open(ctx, config.Database{Driver: "postgres", DSN: parsed.String(), TablePrefix: "kvtest_"}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("open throwaway database: %v", err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	raw, err := handle.DB.DB()
	if err != nil {
		t.Fatalf("unwrap sql.DB: %v", err)
	}
	return handle, raw
}

// Somebody reads that the store needs pgvector, installs it and restarts, as the
// message says. The tables came with a migration that had been passed over by then,
// so they never did. The closest test, TestVectorSkipRecordsVersionWithoutRunningDDL,
// has no extension to add.
func TestVectorTablesComeWithAnExtensionInstalledLater(t *testing.T) {
	handle, raw := throwawayPostgres(t)
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := database.Migrate(handle, quiet); err != nil {
		t.Fatal(err)
	}
	if handle.Migrator().HasTable("kvtest_vector_collections") {
		t.Fatal("the vector tables are there without the extension")
	}
	if _, err := raw.Exec(`CREATE EXTENSION vector`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := database.Migrate(handle, quiet); err != nil {
			t.Fatal(err)
		}
	}
	vectorStoreRoundTrip(t, nodes.NewPostgresVectorStore(raw, "kvtest_"))
}

func TestVectorStoreRoundTripOnPostgres(t *testing.T) {
	store, _ := openVectorPostgres(t)
	vectorStoreRoundTrip(t, store)
}

// clearableVectorStore is what both shipped stores are: a VectorStore that
// can also empty a collection.
type clearableVectorStore interface {
	nodes.VectorStore
	nodes.VectorCollectionClearer
}

// vectorStoreRoundTrip is the contract both shipped stores keep, run against
// PostgreSQL above and against SQLite in vectorstore_sqlite_test.go.
func vectorStoreRoundTrip(t *testing.T, store clearableVectorStore) {
	t.Helper()
	ctx := context.Background()
	tenant := "tenant-vector"

	collection, err := store.EnsureCollection(ctx, tenant, "handbook", 384, "cosine", "hnsw")
	if err != nil {
		t.Fatalf("EnsureCollection = %v", err)
	}
	if collection.Dimension != 384 || collection.Distance != "cosine" || collection.IndexType != "hnsw" {
		t.Fatalf("EnsureCollection = %+v, want the recorded shape", collection)
	}
	// Creating it again with the same shape is the same collection, not a
	// second one — and the concurrent-create race re-reads rather than
	// failing on the unique index both writers hit.
	again, err := store.EnsureCollection(ctx, tenant, "handbook", 384, "cosine", "hnsw")
	if err != nil {
		t.Fatalf("EnsureCollection again = %v", err)
	}
	if again.ID != collection.ID {
		t.Fatalf("EnsureCollection again returned %q, want %q", again.ID, collection.ID)
	}
	if _, err := store.EnsureCollection(ctx, tenant, "handbook", 768, "cosine", "hnsw"); err == nil ||
		!strings.Contains(err.Error(), "768-dimensional") || !strings.Contains(err.Error(), "384-dimensional") {
		t.Fatalf("EnsureCollection with a new dimension = %v, want both numbers named", err)
	}

	handbook := unitVector(384, 0)
	other := unitVector(384, 1)
	documents := []nodes.VectorDocument{
		{ID: "doc-handbook", Content: "the handbook", Embedding: handbook, Metadata: map[string]any{"source": "handbook"}},
		{ID: "doc-other", Content: "something else", Embedding: other, Metadata: map[string]any{"source": "other"}},
	}
	if err := store.Insert(ctx, tenant, "handbook", documents); err != nil {
		t.Fatalf("Insert = %v", err)
	}
	if err := store.Insert(ctx, tenant, "handbook", []nodes.VectorDocument{
		{ID: "doc-bad", Content: "wrong width", Embedding: unitVector(768, 0)},
	}); err == nil || !strings.Contains(err.Error(), "768") || !strings.Contains(err.Error(), "384") {
		t.Fatalf("Insert of the wrong width = %v, want both dimensions named", err)
	}

	// One that fails takes the others of its insert with it. On PostgreSQL
	// those before it stayed, and the next try stored them again.
	if err := store.Insert(ctx, tenant, "handbook", []nodes.VectorDocument{
		{ID: "doc-new", Content: "new", Embedding: handbook}, {ID: "doc-other", Content: "a repeated id", Embedding: handbook},
	}); err == nil || !strings.Contains(err.Error(), "item 2 could not be inserted") {
		t.Fatalf("Insert of a repeated id = %v, want item 2 named", err)
	}

	matches, err := store.Search(ctx, tenant, "handbook", handbook, 4, nil)
	if err != nil {
		t.Fatalf("Search = %v", err)
	}
	if len(matches) != 2 {
		t.Fatalf("Search returned %d matches, want 2", len(matches))
	}
	if matches[0].ID != "doc-handbook" {
		t.Fatalf("nearest match = %q, want doc-handbook", matches[0].ID)
	}
	filtered, err := store.Search(ctx, tenant, "handbook", handbook, 4, map[string]any{"source": "other"})
	if err != nil {
		t.Fatalf("filtered Search = %v", err)
	}
	if len(filtered) != 1 || filtered[0].ID != "doc-other" {
		t.Fatalf("filtered Search = %+v, want only doc-other", filtered)
	}
	if _, err := store.Search(ctx, tenant, "handbook", unitVector(768, 0), 4, nil); err == nil ||
		!strings.Contains(err.Error(), "768") || !strings.Contains(err.Error(), "384") {
		t.Fatalf("Search with the wrong width = %v, want both dimensions named", err)
	}

	// An ID belongs to its collection. On PostgreSQL a document of that ID in
	// any collection, of any workspace, kept every other from storing one.
	for _, other := range []struct{ tenant, collection string }{{"tenant-other", "handbook"}, {tenant, "second"}} {
		if _, err := store.EnsureCollection(ctx, other.tenant, other.collection, 384, "cosine", "hnsw"); err != nil {
			t.Fatal(err)
		}
		long := strings.Repeat("long-", 40)
		if err := store.Insert(ctx, other.tenant, other.collection, []nodes.VectorDocument{
			{ID: "doc-handbook", Content: "another handbook", Embedding: handbook}, {ID: long, Content: "a long id", Embedding: unitVector(384, 2)},
		}); err != nil {
			t.Fatalf("Insert of the same id into %v = %v", other, err)
		}
		theirs, err := store.Search(ctx, other.tenant, other.collection, handbook, 4, nil)
		if err != nil || len(theirs) != 2 || theirs[0].Content != "another handbook" || theirs[1].ID != long {
			t.Fatalf("Search in %v = %+v, %v, want its own two documents", other, theirs, err)
		}
		if deleted, err := store.Delete(ctx, other.tenant, other.collection, []string{"doc-handbook", "doc-other"}); err != nil || deleted != 1 {
			t.Fatalf("Delete in %v removed %d rows, %v, want its own one", other, deleted, err)
		}
	}
	if ours, err := store.Search(ctx, tenant, "handbook", handbook, 4, nil); err != nil || len(ours) != 2 || ours[0].Content != "the handbook" {
		t.Fatalf("Search after all that = %+v, %v, want the first two documents", ours, err)
	}

	deleted, err := store.Delete(ctx, tenant, "handbook", []string{"doc-other"})
	if err != nil {
		t.Fatalf("Delete = %v", err)
	}
	if deleted != 1 {
		t.Fatalf("Delete removed %d rows, want 1", deleted)
	}
	remaining, err := store.Search(ctx, tenant, "handbook", handbook, 4, nil)
	if err != nil {
		t.Fatalf("Search after delete = %v", err)
	}
	if len(remaining) != 1 || remaining[0].ID != "doc-handbook" {
		t.Fatalf("Search after delete = %+v, want only doc-handbook", remaining)
	}

	// Clearing removes the documents and the recorded shape with them, so the
	// name is free to hold another width.
	if err := store.ClearCollection(ctx, tenant, "handbook"); err != nil {
		t.Fatalf("ClearCollection = %v", err)
	}
	if _, err := store.Search(ctx, tenant, "handbook", handbook, 4, nil); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("Search after clear = %v, want the collection gone", err)
	}
	if _, err := store.EnsureCollection(ctx, tenant, "handbook", 768, "cosine", "hnsw"); err != nil {
		t.Fatalf("EnsureCollection at a new width after clear = %v", err)
	}
	if err := store.ClearCollection(ctx, tenant, "never-created"); err != nil {
		t.Fatalf("ClearCollection of a collection that does not exist = %v, want nil", err)
	}
}

func TestVectorSearchUsesTheANNIndex(t *testing.T) {
	store, raw := openVectorPostgres(t)
	ctx := context.Background()
	tenant := "tenant-vector"

	if _, err := store.EnsureCollection(ctx, tenant, "indexed", 384, "cosine", "hnsw"); err != nil {
		t.Fatalf("EnsureCollection = %v", err)
	}
	// A populated collection, not a toy one: with twenty rows the planner
	// serves the query from the tenant btree plus a sort, which proves
	// nothing about the ANN index. Thousands of rows make the sort cost more
	// than the HNSW scan, so the captured plan shows the index the ticket
	// promises.
	documents := make([]nodes.VectorDocument, 0, 5000)
	for index := range 5000 {
		documents = append(documents, nodes.VectorDocument{
			ID: fmt.Sprintf("doc-%04d", index), Content: fmt.Sprintf("document %d", index),
			Embedding: unitVector(384, index),
		})
	}
	if err := store.Insert(ctx, tenant, "indexed", documents); err != nil {
		t.Fatalf("Insert = %v", err)
	}
	// The planner needs statistics to price the ANN scan against the tenant
	// btree plus a sort: with no ANALYZE it estimates one matching row from
	// the lookup index and serves the query from there, which is what the
	// plan asserted below would then see. Autovacuum would get there
	// eventually; a test cannot wait for it.
	if _, err := raw.ExecContext(ctx, `ANALYZE `+`kvtest_vector_documents_384`); err != nil {
		t.Fatalf("analyze the vector table: %v", err)
	}
	plan, err := store.ExplainSearch(ctx, tenant, "indexed", unitVector(384, 0), 4)
	if err != nil {
		t.Fatalf("ExplainSearch = %v", err)
	}
	joined := strings.Join(plan, "\n")
	// Either ANN index built for the collection's distance counts: the
	// planner owns the choice between the HNSW and IVFFlat indexes the
	// migration created, and both serve the cosine query. The primary key,
	// which begins with the tenant, does not count, which is why the names
	// are matched rather than any index scan.
	if !strings.Contains(joined, "hnsw_cos") && !strings.Contains(joined, "ivf_cos") {
		t.Fatalf("query plan uses no cosine ANN index:\n%s", joined)
	}
	t.Logf("similarity query plan:\n%s", joined)
}

func TestVectorMigrationRerunsOnSQLite(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	handle, err := database.Open(context.Background(), config.Database{
		Driver: "sqlite", DSN: t.TempDir() + "/kilasflow.db",
	}, logger)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	// Re-runnable like the PostgreSQL half: the second Migrate is a no-op
	// rather than an already-exists failure on the catalogue table.
	for pass := range 2 {
		if err := database.Migrate(handle, logger); err != nil {
			t.Fatalf("migrate sqlite (pass %d): %v", pass+1, err)
		}
	}
	if !handle.Migrator().HasTable("vector_collections") {
		t.Fatal("the sqlite migration did not create vector_collections")
	}
}

func TestVectorStoreExecutorOnPostgres(t *testing.T) {
	store, _ := openVectorPostgres(t)
	ctx := context.Background()
	executor := nodes.NewVectorStoreExecutor(store)

	embedding := make([]any, 0, 384)
	for _, value := range unitVector(384, 0) {
		embedding = append(embedding, value)
	}
	insert := vectorRequest(nodes.VectorStoreNodeType, map[string]any{
		"operation": "insert", "collection": "executor",
		"distance": "cosine", "indexType": "hnsw",
	}, nil)
	inserted, err := executor.Execute(ctx, insert, workflow.NodeInput{"main": {
		{JSON: map[string]any{"text": "executor handbook", "embedding": embedding, "metadata": map[string]any{"source": "handbook"}}},
	}}, vectorTenantRequest(nil))
	if err != nil {
		t.Fatalf("insert Execute = %v", err)
	}
	if len(inserted) != 1 || len(inserted[0]) != 1 {
		t.Fatalf("insert Execute produced %+v, want one item", inserted)
	}
	search := vectorRequest(nodes.VectorStoreNodeType, map[string]any{
		"operation": "search", "collection": "executor",
		"queryVector": embedding, "topK": float64(4),
		"metadataFilter": map[string]any{"source": "handbook"},
	}, nil)
	found, err := executor.Execute(ctx, search, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, vectorTenantRequest(nil))
	if err != nil {
		t.Fatalf("search Execute = %v", err)
	}
	matches, _ := found[0][0].JSON["matches"].([]any)
	if len(matches) != 1 {
		t.Fatalf("search Execute matches = %+v, want one", found[0][0].JSON["matches"])
	}
	remove := vectorRequest(nodes.VectorStoreNodeType, map[string]any{
		"operation": "delete", "collection": "executor",
		"ids": []any{inserted[0][0].JSON["id"]},
	}, nil)
	deleted, err := executor.Execute(ctx, remove, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, vectorTenantRequest(nil))
	if err != nil {
		t.Fatalf("delete Execute = %v", err)
	}
	if deleted[0][0].JSON["deleted"] != int64(1) {
		t.Fatalf("delete Execute = %+v, want one row removed", deleted[0][0].JSON)
	}
}

// unitVector builds a deterministic pseudo-embedding: a unit pulse at one
// position plus a shared floor, so cosine ordering between seeds is stable
// without a provider in the loop.
func unitVector(dimension, seed int) []float64 {
	vector := make([]float64, dimension)
	for index := range vector {
		vector[index] = 0.01
	}
	vector[seed%dimension] = 1
	return vector
}
