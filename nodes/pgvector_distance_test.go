package nodes_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// pgvectorOperators are pgvector's three distance operators; a statement
// built for one strategy must carry its own and neither of the others.
var pgvectorOperators = []string{"<=>", "<#>", "<->"}

func pgvectorGetMany(parameters map[string]any) workflow.IRNode {
	merged := map[string]any{"mode": "getMany", "tableName": "kb"}
	for key, value := range parameters {
		merged[key] = value
	}
	return workflow.IRNode{
		ID: "vs", Name: "PGVector", Type: nodes.VectorStorePGVectorNodeType, TypeVersion: workflow.V(1),
		Parameters: merged, Credentials: map[string]string{"postgres": "cred-pg"},
	}
}

func TestPGVectorGetManyRanksByTheDistanceStrategysOperator(t *testing.T) {
	t.Parallel()

	columns := map[string]any{
		"idColumn": "doc_id", "contentColumn": "body", "metadataColumn": "meta", "embeddingColumn": "vec",
	}
	for _, test := range []struct {
		name     string
		strategy any
		operator string
	}{
		{name: "absent is cosine", operator: "<=>"},
		{name: "empty is cosine", strategy: "", operator: "<=>"},
		{name: "cosine", strategy: "cosine", operator: "<=>"},
		{name: "inner product", strategy: "innerProduct", operator: "<#>"},
		{name: "euclidean", strategy: "euclidean", operator: "<->"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			parameters := map[string]any{"topK": 3.0}
			for key, value := range columns {
				parameters[key] = value
			}
			if test.strategy != nil {
				parameters["distanceStrategy"] = test.strategy
			}
			statement, args, err := nodes.PGVectorGetManyStatementForTest(pgvectorGetMany(parameters), []float64{1, 0.5})
			if err != nil {
				t.Fatalf("statement error = %v", err)
			}
			// The distance reported and the order the rows come back in are
			// the same expression, so the first row is the smallest distance.
			want := `SELECT "doc_id", "body", "meta"::text, ("vec" ` + test.operator + ` $1::vector) AS distance FROM "kb" ` +
				`ORDER BY "vec" ` + test.operator + ` $1::vector LIMIT $2`
			if statement != want {
				t.Errorf("statement =\n%s\nwant\n%s", statement, want)
			}
			for _, other := range pgvectorOperators {
				if other != test.operator && strings.Contains(statement, other) {
					t.Errorf("statement for %v carries %s too: %s", test.strategy, other, statement)
				}
			}
			if !reflect.DeepEqual(args, []any{"[1,0.5]", 3}) {
				t.Errorf("args = %#v, want the vector literal and the limit as placeholders", args)
			}
		})
	}
}

func TestPGVectorGetManyFiltersACollectionWithTheStrategysOperator(t *testing.T) {
	t.Parallel()

	statement, args, err := nodes.PGVectorGetManyStatementForTest(pgvectorGetMany(map[string]any{
		"distanceStrategy": "innerProduct", "collection": "handbook",
	}), []float64{0.25})
	if err != nil {
		t.Fatalf("statement error = %v", err)
	}
	want := `SELECT "id", "text", "metadata"::text, ("embedding" <#> $1::vector) AS distance FROM "kb" ` +
		`WHERE "metadata"->>'collection' = $2 ORDER BY "embedding" <#> $1::vector LIMIT $3`
	if statement != want {
		t.Errorf("statement =\n%s\nwant\n%s", statement, want)
	}
	if !reflect.DeepEqual(args, []any{"[0.25]", "handbook", nodes.DefaultVectorTopK}) {
		t.Errorf("args = %#v, want the vector, the collection and the default limit, in placeholder order", args)
	}
}

func TestPGVectorRefusesAnUnknownDistanceStrategy(t *testing.T) {
	t.Parallel()

	definition, found := aiRegistry(t).Get(nodes.VectorStorePGVectorNodeType, workflow.V(1))
	if !found {
		t.Fatal("the PGVector store is not registered")
	}
	node := func(strategy any) workflow.Node {
		parameters := map[string]any{"mode": "getMany", "tableName": "kb"}
		if strategy != nil {
			parameters["distanceStrategy"] = strategy
		}
		return workflow.Node{Parameters: parameters, Credentials: map[string]string{"postgres": "cred-pg"}}
	}
	for _, accepted := range []any{nil, "", "cosine", "innerProduct", "euclidean",
		map[string]any{"mode": "expression", "value": "{{ $json.strategy }}"}} {
		if err := definition.Validate(node(accepted)); err != nil {
			t.Errorf("Validate(distanceStrategy %#v) = %v, want nil", accepted, err)
		}
	}
	// n8n's values are exact; a near miss would otherwise rank by cosine.
	for _, refused := range []string{"manhattan", "Cosine", "inner_product", "l2", "ip"} {
		err := definition.Validate(node(refused))
		if err == nil || !strings.Contains(err.Error(), "distanceStrategy") || !strings.Contains(err.Error(), refused) {
			t.Errorf("Validate(distanceStrategy %q) = %v, want a refusal naming the field and the value", refused, err)
		}
	}

	// At run time the node refuses before it reaches the database: there is
	// no credential resolver here, so any attempt to connect would fail on
	// credentials instead.
	executor := nodes.NewVectorStorePGVectorExecutor(nil, sqlnode.Guard{Policy: safehttp.DefaultPolicy()})
	for _, mode := range []string{"getMany", "retrieve", "retrieve-as-tool"} {
		ir := pgvectorGetMany(map[string]any{"mode": mode, "distanceStrategy": "dot"})
		_, err := executor.Execute(context.Background(), ir, workflow.NodeInput{
			"main":      {{JSON: map[string]any{"text": "q"}}},
			"embedding": {{JSON: map[string]any{"$ai": map[string]any{"kind": "embeddings"}}}},
		}, engine.Request{})
		if err == nil || !strings.Contains(err.Error(), `not "dot"`) {
			t.Errorf("Execute(%s, distanceStrategy dot) = %v, want the strategy refused, not silent cosine", mode, err)
		}
	}
}

func TestPGVectorToolSearchesByTheStoresDistanceStrategy(t *testing.T) {
	t.Parallel()

	embeddings := map[string]any{"kind": "embeddings", "model": "text-embedding-3-small", "credentialId": "cred-emb"}
	output, err := nodes.NewVectorStorePGVectorExecutor(nil, sqlnode.Guard{}).Execute(context.Background(),
		pgvectorGetMany(map[string]any{
			"mode": "retrieve-as-tool", "distanceStrategy": "euclidean",
			"idColumn": "doc_id", "contentColumn": "body", "metadataColumn": "meta", "embeddingColumn": "vec",
		}),
		workflow.NodeInput{"embedding": {{JSON: map[string]any{"$ai": embeddings}}}}, engine.Request{})
	if err != nil {
		t.Fatalf("Execute = %v", err)
	}
	descriptor, _ := output[0][0].JSON["$ai"].(map[string]any)
	if descriptor["distanceStrategy"] != "euclidean" {
		t.Fatalf("descriptor distanceStrategy = %#v, want euclidean", descriptor["distanceStrategy"])
	}

	agent := nodes.NewAgentExecutor(nil, safehttp.DefaultPolicy(), nil)
	tool, err := nodes.VectorStoreToolFromForTest(agent, workflow.IRNode{Name: "Agent"}, descriptor, engine.Request{})
	if err != nil {
		t.Fatalf("toolFrom = %v", err)
	}
	statement, _, err := nodes.PGVectorToolStatementForTest(tool, []float64{1})
	if err != nil {
		t.Fatalf("statement error = %v", err)
	}
	want := `SELECT "doc_id", "body", "meta"::text, ("vec" <-> $1::vector) AS distance FROM "kb" ORDER BY "vec" <-> $1::vector LIMIT $2`
	if statement != want {
		t.Errorf("tool statement =\n%s\nwant\n%s", statement, want)
	}

	// A descriptor saved before the strategy existed carries none, and
	// searches as it always did, by cosine.
	delete(descriptor, "distanceStrategy")
	tool, err = nodes.VectorStoreToolFromForTest(agent, workflow.IRNode{Name: "Agent"}, descriptor, engine.Request{})
	if err != nil {
		t.Fatalf("toolFrom = %v", err)
	}
	if statement, _, err = nodes.PGVectorToolStatementForTest(tool, []float64{1}); err != nil || !strings.Contains(statement, `"vec" <=> $1::vector LIMIT`) {
		t.Errorf("statement without a strategy = %q, %v, want cosine", statement, err)
	}

	descriptor["distanceStrategy"] = "hamming"
	tool, err = nodes.VectorStoreToolFromForTest(agent, workflow.IRNode{Name: "Agent"}, descriptor, engine.Request{})
	if err != nil {
		t.Fatalf("toolFrom = %v", err)
	}
	if _, _, err = nodes.PGVectorToolStatementForTest(tool, []float64{1}); err == nil || !strings.Contains(err.Error(), "hamming") {
		t.Errorf("statement for an unknown strategy = %v, want it refused", err)
	}
}

// TestPGVectorSearchRefusesAColumnThatIsNotAnIdentifier covers the tool path,
// whose columns come from a descriptor rather than from the node's own
// validation: the statement builder checks every identifier again before it
// quotes it.
func TestPGVectorSearchRefusesAColumnThatIsNotAnIdentifier(t *testing.T) {
	t.Parallel()

	agent := nodes.NewAgentExecutor(nil, safehttp.DefaultPolicy(), nil)
	for _, field := range []string{"tableName", "idColumn", "contentColumn", "metadataColumn", "embeddingColumn"} {
		descriptor := map[string]any{
			"kind": "vectorStore", "name": "search", "backend": "postgres", "tableName": "kb",
			"credentialId": "cred-pg", "embeddings": map[string]any{"kind": "embeddings"},
		}
		descriptor[field] = `vec"; DROP TABLE kb; --`
		tool, err := nodes.VectorStoreToolFromForTest(agent, workflow.IRNode{Name: "Agent"}, descriptor, engine.Request{})
		if err != nil {
			t.Fatalf("toolFrom = %v", err)
		}
		statement, _, err := nodes.PGVectorToolStatementForTest(tool, []float64{1})
		if err == nil || !strings.Contains(err.Error(), field) {
			t.Errorf("%s with a quote: statement %q, error %v, want the identifier refused", field, statement, err)
		}
	}
}
