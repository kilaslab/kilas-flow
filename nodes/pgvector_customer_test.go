package nodes_test

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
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

type credentialMap map[string]engine.Credential

func (creds credentialMap) ResolveCredential(_ context.Context, id string) (engine.Credential, error) {
	credential, found := creds[id]
	if !found {
		return engine.Credential{}, fmt.Errorf("credential %q is not stored", id)
	}
	return credential, nil
}

func TestCustomerPGVectorErrorNamesTheOperatorSQL(t *testing.T) {
	t.Parallel()

	err := nodes.CustomerPGVectorErrorForTest("documents", fmt.Errorf(`pq: relation "documents" does not exist`))
	if err == nil || !strings.Contains(err.Error(), "CREATE EXTENSION IF NOT EXISTS vector") || !strings.Contains(err.Error(), "CREATE TABLE documents") {
		t.Fatalf("error = %v, want the operator SQL and never an auto-migrate", err)
	}
	if strings.Contains(strings.ToLower(err.Error()), "this workflow will run create") {
		t.Fatal("the tenant path must not claim it will run DDL")
	}
}

// The customer table's Top K has the bound the other stores have. Beside
// TestVectorStorePGVectorRefusesAnUnlistedPrivateHost, which runs the node and
// never validates it.
func TestVectorStorePGVectorRefusesATopKOutsideTheBound(t *testing.T) {
	t.Parallel()

	definition, _ := aiRegistry(t).Get(nodes.VectorStorePGVectorNodeType, workflow.V(1))
	for _, topK := range []any{float64(0), float64(-1), 1.5, "abc", float64(101)} {
		err := checkOnTheWayIn(definition.Validate, definition.ValidateNew, workflow.Node{
			Parameters:  map[string]any{"mode": "getMany", "topK": topK},
			Credentials: map[string]string{"postgres": "cred"},
		})
		if err == nil || !strings.Contains(err.Error(), "topK must be a whole number from 1 to 100") {
			t.Errorf("topK %v: Validate() = %v, want it refused", topK, err)
		}
	}
	for _, parameters := range []map[string]any{{"mode": "getMany", "topK": float64(100)}, {"mode": "insert", "topK": float64(0)}} {
		if err := checkOnTheWayIn(definition.Validate, definition.ValidateNew, workflow.Node{Parameters: parameters, Credentials: map[string]string{"postgres": "cred"}}); err != nil {
			t.Errorf("Validate(%v) = %v, want it accepted", parameters, err)
		}
	}
}

func TestVectorStorePGVectorRefusesAnUnlistedPrivateHost(t *testing.T) {
	t.Parallel()

	executor := nodes.NewVectorStorePGVectorExecutor(nil, sqlnode.Guard{Policy: safehttp.DefaultPolicy()})
	_, err := executor.Execute(context.Background(), workflow.IRNode{
		ID: "vs", Name: "PGVector", Type: nodes.VectorStorePGVectorNodeType, TypeVersion: workflow.V(1),
		Parameters:  map[string]any{"mode": "insert", "tableName": "documents"},
		Credentials: map[string]string{"postgres": "cred-pg"},
	}, workflow.NodeInput{
		"document": {{JSON: map[string]any{"pageContent": "hello", "embedding": []any{0.1, 0.2, 0.3, 0.4}}}},
	}, engine.Request{Credentials: credentialMap{
		"cred-pg": {
			ID: "cred-pg", Name: "Customer Postgres", Type: "postgres",
			Fields: map[string]string{
				"host": "127.0.0.1", "port": "5432", "database": "other", "user": "u", "password": "p",
			},
		},
	}})
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "not allowed") && !strings.Contains(strings.ToLower(err.Error()), "private") && !strings.Contains(strings.ToLower(err.Error()), "loopback") {
		t.Fatalf("Execute() error = %v, want the private-host refusal", err)
	}
}

func TestVectorStorePGVectorInsertsAndSearchesOnLivePostgres(t *testing.T) {
	dsn := os.Getenv("KILASFLOW_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set KILASFLOW_TEST_POSTGRES_DSN to run the customer PGVector coverage")
	}
	parsed, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("ParseConfig() error = %v", err)
	}
	table := "kf_rag_customer_docs"
	admin, err := pgx.Connect(context.Background(), dsn)
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })
	if _, err := admin.Exec(context.Background(), `CREATE EXTENSION IF NOT EXISTS vector`); err != nil {
		t.Skipf("CREATE EXTENSION vector: %v", err)
	}
	if _, err := admin.Exec(context.Background(), `DROP TABLE IF EXISTS `+table); err != nil {
		t.Fatalf("drop table: %v", err)
	}
	if _, err := admin.Exec(context.Background(), `CREATE TABLE `+table+` (id TEXT PRIMARY KEY, text TEXT, metadata JSONB, embedding VECTOR(4))`); err != nil {
		t.Fatalf("create table: %v", err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), `DROP TABLE IF EXISTS `+table)
	})

	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"data":[{"embedding":[1,0,0,0],"index":0}]}`)
	}))
	t.Cleanup(provider.Close)
	target, _ := url.Parse(provider.URL)
	hostPort := parsed.Host + ":" + strconv.Itoa(int(parsed.Port))
	policy := safehttp.DefaultPolicy()
	policy.AllowedPrivateEndpoints = []string{hostPort, target.Host}

	embedder := nodes.NewEmbeddingsExecutor(policy, availableVectorStub{})
	executor := nodes.NewVectorStorePGVectorExecutor(embedder, sqlnode.Guard{Policy: policy})
	postgres := engine.Credential{
		ID: "cred-pg", Name: "Customer Postgres", Type: "postgres",
		Fields: map[string]string{
			"host": parsed.Host, "port": strconv.Itoa(int(parsed.Port)),
			"database": parsed.Database, "user": parsed.User,
			"password": parsed.Password, "sslMode": "disable",
		},
		AllowedDomains: []string{parsed.Host},
	}
	openai := engine.Credential{
		ID: "cred-emb", Name: "Embeddings", Type: "openAiApi",
		Fields:         map[string]string{"apiKey": "secret-key"},
		AllowedDomains: []string{httptestHost(provider.URL)},
	}
	request := engine.Request{
		Credentials: credentialMap{"cred-pg": postgres, "cred-emb": openai},
		Execution:   engine.ExecutionContext{TenantID: "tenant-rag"},
	}
	ir := workflow.IRNode{
		ID: "vs", Name: "PGVector", Type: nodes.VectorStorePGVectorNodeType, TypeVersion: workflow.V(1),
		Parameters:  map[string]any{"mode": "insert", "tableName": table, "collection": "handbook"},
		Credentials: map[string]string{"postgres": "cred-pg"},
	}
	inserted, err := executor.Execute(context.Background(), ir, workflow.NodeInput{
		"document": {{JSON: map[string]any{"pageContent": "the handbook"}}},
		"embedding": {{JSON: map[string]any{"$ai": map[string]any{
			"kind": "embeddings", "model": "text-embedding-3-small",
			"baseUrl": provider.URL, "credentialId": "cred-emb",
		}}}},
	}, request)
	if err != nil {
		t.Fatalf("insert = %v", err)
	}
	if inserted[0][0].JSON["id"] == nil {
		t.Fatalf("insert item = %#v", inserted[0][0].JSON)
	}

	// One document that fails takes the others with it. Those before it stayed,
	// and a second try stored them again.
	document := func(id string) workflow.Item {
		return workflow.Item{JSON: map[string]any{"id": id, "pageContent": "a page", "embedding": []any{1.0, 0.0, 0.0, 0.0}}}
	}
	_, err = executor.Execute(context.Background(), ir, workflow.NodeInput{
		"main": {document("page-1"), document("page-2"), document("page-1")},
	}, request)
	if err == nil || !strings.Contains(err.Error(), "item 3 failed") {
		t.Errorf("insert of a repeated id = %v, want item 3 named", err)
	}
	var stored int
	if err := admin.QueryRow(context.Background(), `SELECT count(*) FROM `+table).Scan(&stored); err != nil || stored != 1 {
		t.Errorf("rows after a failed insert = %d, %v, want the one from before", stored, err)
	}

	searchIR := ir
	searchIR.Parameters = map[string]any{"mode": "getMany", "tableName": table, "collection": "handbook", "query": "handbook", "topK": 1.0}
	found, err := executor.Execute(context.Background(), searchIR, workflow.NodeInput{
		"main": {{JSON: map[string]any{"text": "handbook"}}},
		"embedding": {{JSON: map[string]any{"$ai": map[string]any{
			"kind": "embeddings", "model": "text-embedding-3-small",
			"baseUrl": provider.URL, "credentialId": "cred-emb",
		}}}},
	}, request)
	if err != nil {
		t.Fatalf("search = %v", err)
	}
	matches, _ := found[0][0].JSON["matches"].([]any)
	if len(matches) == 0 {
		t.Fatalf("search matches = %#v", found[0][0].JSON)
	}
}

// TestVectorStorePGVectorRanksByEachDistanceStrategyOnLivePostgres runs Get
// Many against real pgvector, on a table with its own column names, once per
// distance strategy. The four vectors are chosen so each strategy ranks them
// in a different order, so a strategy that fell back to cosine, or ranked by
// one operator and reported another, would fail.
func TestVectorStorePGVectorRanksByEachDistanceStrategyOnLivePostgres(t *testing.T) {
	dsn := os.Getenv("KILASFLOW_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set KILASFLOW_TEST_POSTGRES_DSN to run the customer PGVector coverage")
	}
	parsed, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("ParseConfig() error = %v", err)
	}
	table := "kf_rag_distance_docs"
	admin, err := pgx.Connect(context.Background(), dsn)
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })
	if _, err := admin.Exec(context.Background(), `CREATE EXTENSION IF NOT EXISTS vector`); err != nil {
		t.Skipf("CREATE EXTENSION vector: %v", err)
	}
	if _, err := admin.Exec(context.Background(), `DROP TABLE IF EXISTS `+table); err != nil {
		t.Fatalf("drop table: %v", err)
	}
	if _, err := admin.Exec(context.Background(), `CREATE TABLE `+table+` (doc_id TEXT PRIMARY KEY, body TEXT, meta JSONB, vec VECTOR(2))`); err != nil {
		t.Fatalf("create table: %v", err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), `DROP TABLE IF EXISTS `+table)
	})

	// The query is [1,0]. Against it:
	//   cosine distance     a 0, b 0.005, d 0.2, c 0.758   -> a b d c
	//   Euclidean distance  b 0.1, c 2.06, a 9, d 24.2     -> b c a d
	//   negative inner prod d -20, a -10, b -1, c -0.5     -> d a b c
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"data":[{"embedding":[1,0],"index":0}]}`)
	}))
	t.Cleanup(provider.Close)
	target, _ := url.Parse(provider.URL)
	policy := safehttp.DefaultPolicy()
	policy.AllowedPrivateEndpoints = []string{parsed.Host + ":" + strconv.Itoa(int(parsed.Port)), target.Host}
	executor := nodes.NewVectorStorePGVectorExecutor(nodes.NewEmbeddingsExecutor(policy, availableVectorStub{}), sqlnode.Guard{Policy: policy})
	request := engine.Request{
		Credentials: credentialMap{
			"cred-pg": {
				ID: "cred-pg", Name: "Customer Postgres", Type: "postgres",
				Fields: map[string]string{
					"host": parsed.Host, "port": strconv.Itoa(int(parsed.Port)),
					"database": parsed.Database, "user": parsed.User,
					"password": parsed.Password, "sslMode": "disable",
				},
				AllowedDomains: []string{parsed.Host},
			},
			"cred-emb": {
				ID: "cred-emb", Name: "Embeddings", Type: "openAiApi",
				Fields:         map[string]string{"apiKey": "secret-key"},
				AllowedDomains: []string{httptestHost(provider.URL)},
			},
		},
		Execution: engine.ExecutionContext{TenantID: "tenant-rag"},
	}
	columns := map[string]any{
		"tableName": table, "idColumn": "doc_id", "contentColumn": "body", "metadataColumn": "meta", "embeddingColumn": "vec",
	}
	node := func(extra map[string]any) workflow.IRNode {
		parameters := map[string]any{}
		for key, value := range columns {
			parameters[key] = value
		}
		for key, value := range extra {
			parameters[key] = value
		}
		return workflow.IRNode{
			ID: "vs", Name: "PGVector", Type: nodes.VectorStorePGVectorNodeType, TypeVersion: workflow.V(1),
			Parameters: parameters, Credentials: map[string]string{"postgres": "cred-pg"},
		}
	}

	documents := []workflow.Item{}
	for _, document := range []struct {
		id     string
		vector []any
	}{
		{"a", []any{10.0, 0.0}}, {"b", []any{1.0, 0.1}}, {"c", []any{0.5, 2.0}}, {"d", []any{20.0, 15.0}},
	} {
		documents = append(documents, workflow.Item{JSON: map[string]any{
			"id": document.id, "pageContent": "document " + document.id, "embedding": document.vector,
		}})
	}
	if _, err := executor.Execute(context.Background(), node(map[string]any{"mode": "insert"}),
		workflow.NodeInput{"document": documents}, request); err != nil {
		t.Fatalf("insert = %v", err)
	}

	for _, test := range []struct {
		strategy string
		order    []string
		first    float64
	}{
		{"cosine", []string{"a", "b", "d", "c"}, 0},
		{"euclidean", []string{"b", "c", "a", "d"}, 0.1},
		{"innerProduct", []string{"d", "a", "b", "c"}, -20},
	} {
		found, err := executor.Execute(context.Background(),
			node(map[string]any{"mode": "getMany", "query": "q", "topK": 4.0, "distanceStrategy": test.strategy}),
			workflow.NodeInput{"embedding": {{JSON: map[string]any{"$ai": map[string]any{
				"kind": "embeddings", "model": "text-embedding-3-small",
				"baseUrl": provider.URL, "credentialId": "cred-emb",
			}}}}}, request)
		if err != nil {
			t.Fatalf("%s search = %v", test.strategy, err)
		}
		matches, _ := found[0][0].JSON["matches"].([]any)
		order := make([]string, 0, len(matches))
		for _, match := range matches {
			order = append(order, fmt.Sprint(match.(map[string]any)["id"]))
		}
		if strings.Join(order, ",") != strings.Join(test.order, ",") {
			t.Errorf("%s ranked %v, want %v", test.strategy, order, test.order)
			continue
		}
		distance, _ := matches[0].(map[string]any)["distance"].(float64)
		if math.Abs(distance-test.first) > 1e-5 {
			t.Errorf("%s first distance = %v, want %v", test.strategy, distance, test.first)
		}
	}
}
