package n8n_test

// FEAT-gt1dor: n8n's Cohere reranker imports onto the native node of the
// same name, a store's useReranker and its ai_reranker wire carry, and both
// export back to n8n unchanged.

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// rerankedStore is Manual → a store in load mode ← Embeddings OpenAI and a
// Cohere reranker on its ai_reranker input.
func rerankedStore(storeType string, storeVersion float64, storeParameters, storeCredential, rerankerParameters string) string {
	return fmt.Sprintf(`{
  "name": "Reranked store",
  "nodes": [
    {"id": "m", "name": "Manual", "type": "n8n-nodes-base.manualTrigger", "typeVersion": 1, "position": [0, 0], "parameters": {}},
    {"id": "s", "name": "Store", "type": %q, "typeVersion": %v, "position": [200, 0],
     "parameters": %s, "credentials": {%s}},
    {"id": "e", "name": "Embeddings OpenAI", "type": "@n8n/n8n-nodes-langchain.embeddingsOpenAi", "typeVersion": 1.2, "position": [200, 200],
     "parameters": {"model": "text-embedding-3-small", "options": {}}, "credentials": {"openAiApi": {"id": "1", "name": "OpenAI"}}},
    {"id": "r", "name": "Reranker Cohere", "type": "@n8n/n8n-nodes-langchain.rerankerCohere", "typeVersion": 1, "position": [400, 200],
     "parameters": %s, "credentials": {"cohereApi": {"id": "2", "name": "CohereApi account"}}}
  ],
  "connections": {
    "Manual": {"main": [[{"node": "Store", "type": "main", "index": 0}]]},
    "Embeddings OpenAI": {"ai_embedding": [[{"node": "Store", "type": "ai_embedding", "index": 0}]]},
    "Reranker Cohere": {"ai_reranker": [[{"node": "Store", "type": "ai_reranker", "index": 0}]]}
  }
}`, storeType, storeVersion, storeParameters, storeCredential, rerankerParameters)
}

var rerankedStores = []struct {
	n8nType, kilasType string
	version            float64
	parameters         string
	credential         string
}{
	{"@n8n/n8n-nodes-langchain.vectorStoreInMemory", nodes.VectorStoreNodeType, 1.1,
		`{"mode": "load", "memoryKey": "kb", "prompt": "leave", "topK": 10, "useReranker": true}`, ``},
	{"@n8n/n8n-nodes-langchain.vectorStoreQdrant", nodes.VectorStoreQdrantNodeType, 1.1,
		`{"mode": "load", "qdrantCollection": {"__rl": true, "value": "kb", "mode": "list"}, "prompt": "leave", "topK": 10, "useReranker": true}`,
		`"qdrantApi": {"id": "3", "name": "Qdrant"}`},
	{"@n8n/n8n-nodes-langchain.vectorStoreSupabase", nodes.VectorStoreSupabaseNodeType, 1.1,
		`{"mode": "load", "tableName": {"__rl": true, "value": "documents", "mode": "list"}, "prompt": "leave", "topK": 10, "useReranker": true, "options": {}}`,
		`"supabaseApi": {"id": "3", "name": "Supabase"}`},
	{"@n8n/n8n-nodes-langchain.vectorStorePinecone", nodes.VectorStorePineconeNodeType, 1.1,
		`{"mode": "load", "pineconeIndex": {"__rl": true, "value": "kb", "mode": "id"}, "prompt": "leave", "topK": 10, "useReranker": true, "options": {}}`,
		`"pineconeApi": {"id": "3", "name": "Pinecone"}`},
	{"@n8n/n8n-nodes-langchain.vectorStorePGVector", nodes.VectorStorePGVectorNodeType, 1.1,
		`{"mode": "load", "tableName": "documents", "prompt": "leave", "topK": 10, "useReranker": true, "options": {}}`,
		`"postgres": {"id": "3", "name": "Postgres"}`},
}

func TestRerankedStoresImportWithTheirRerankerAndExportBack(t *testing.T) {
	t.Parallel()
	for _, store := range rerankedStores {
		t.Run(store.n8nType, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, rerankedStore(store.n8nType, store.version, store.parameters, store.credential,
				`{"modelName": "rerank-multilingual-v3.0", "topN": 4}`))
			imported := nodeByName(result.Document, "Store")
			if imported.Type != store.kilasType || imported.Parameters["useReranker"] != true {
				t.Fatalf("store = %s %#v, want %s with useReranker carried", imported.Type, imported.Parameters, store.kilasType)
			}
			reranker := nodeByName(result.Document, "Reranker Cohere")
			if reranker.Type != nodes.RerankerCohereNodeType ||
				!reflect.DeepEqual(reranker.Parameters, map[string]any{"modelName": "rerank-multilingual-v3.0", "topN": float64(4)}) {
				t.Fatalf("reranker = %s %#v", reranker.Type, reranker.Parameters)
			}
			wired := false
			for _, connection := range result.Document.Connections {
				if connection.Kind == workflow.ConnectionReranker && connection.Source.NodeID == reranker.ID &&
					connection.Target.NodeID == imported.ID && connection.Target.Port == "reranker" {
					wired = true
				}
			}
			if !wired {
				t.Errorf("connections = %+v, want the reranker on the store's reranker port", result.Document.Connections)
			}
			for _, issue := range result.Unsupported {
				if (issue.NodeName == "Store" || issue.NodeName == "Reranker Cohere") && issue.Field != "credentials" &&
					(issue.Severity == n8n.SeverityBlocking || strings.Contains(strings.ToLower(issue.Reason), "rerank")) {
					t.Errorf("unexpected issue %#v", issue)
				}
			}
			for _, issue := range blockingFor(result, "Reranker Cohere") {
				if !strings.Contains(issue.Reason, "cohereApi") {
					t.Errorf("reranker blocking issue = %#v, want only the cohereApi credential to attach", issue)
				}
			}

			exported, err := n8n.Export(result.Document, registry(t))
			if err != nil {
				t.Fatalf("Export() error = %v", err)
			}
			back := exportedNode(t, exported.Document, "Reranker Cohere")
			if back.Type != "@n8n/n8n-nodes-langchain.rerankerCohere" || back.TypeVersion != 1 ||
				!reflect.DeepEqual(back.Parameters, map[string]any{"modelName": "rerank-multilingual-v3.0", "topN": float64(4)}) {
				t.Errorf("exported reranker = %s v%v %#v", back.Type, back.TypeVersion, back.Parameters)
			}
			if storeBack := exportedNode(t, exported.Document, "Store"); storeBack.Parameters["useReranker"] != true {
				t.Errorf("exported store = %#v, want useReranker true", storeBack.Parameters)
			}
			encoded, err := json.Marshal(exported.Document)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(encoded), `"Reranker Cohere":{"ai_reranker":[[{"node":"Store","type":"ai_reranker","index":0}]]}`) {
				t.Errorf("exported connections = %s, want the ai_reranker wire to the store", encoded)
			}
			again := importFixture(t, string(encoded))
			if store := nodeByName(again.Document, "Store"); store.Parameters["useReranker"] != true {
				t.Errorf("reimported store = %#v", store.Parameters)
			}
			if again := nodeByName(again.Document, "Reranker Cohere"); !reflect.DeepEqual(again.Parameters, reranker.Parameters) {
				t.Errorf("reimported reranker = %#v, want %#v", again.Parameters, reranker.Parameters)
			}
		})
	}
}

func TestRerankerCohereImportDefaultsAndRefusals(t *testing.T) {
	t.Parallel()
	qdrant := rerankedStores[1]
	for _, test := range []struct {
		name, parameters string
		want             map[string]any
		issueField       string
	}{
		{"n8n's defaults", `{}`, map[string]any{"modelName": "rerank-v3.5"}, ""},
		{"a top N out of range", `{"topN": 0}`, map[string]any{"modelName": "rerank-v3.5", "topN": float64(nodes.DefaultRerankerTopN)}, "topN"},
		{"a fractional top N", `{"topN": 2.5}`, map[string]any{"modelName": "rerank-v3.5", "topN": float64(nodes.DefaultRerankerTopN)}, "topN"},
		{"an expression top N", `{"topN": "={{ $json.n }}"}`,
			map[string]any{"modelName": "rerank-v3.5", "topN": map[string]any{"mode": "expression", "value": "{{ $json.n }}"}}, ""},
		{"an unknown setting", `{"modelName": "rerank-english-v3.0", "somethingNew": true}`, map[string]any{"modelName": "rerank-english-v3.0"}, "somethingNew"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, rerankedStore(qdrant.n8nType, qdrant.version, qdrant.parameters, qdrant.credential, test.parameters))
			reranker := nodeByName(result.Document, "Reranker Cohere")
			if !reflect.DeepEqual(reranker.Parameters, test.want) {
				t.Errorf("parameters = %#v, want %#v", reranker.Parameters, test.want)
			}
			named := false
			for _, issue := range result.Unsupported {
				if issue.NodeName == "Reranker Cohere" && issue.Field != "credentials" {
					if issue.Field != test.issueField {
						t.Errorf("unexpected issue %#v", issue)
					}
					named = true
				}
			}
			if named != (test.issueField != "") {
				t.Errorf("issues = %+v, want %q named", result.Unsupported, test.issueField)
			}
		})
	}
}

// A store with useReranker on and nothing wired to it imports with the
// store's required port named, so the run is refused until one is attached.
func TestARerankedStoreWithNoRerankerImportsBlocked(t *testing.T) {
	t.Parallel()
	qdrant := rerankedStores[1]
	fixture := rerankedStore(qdrant.n8nType, qdrant.version, qdrant.parameters, qdrant.credential, `{}`)
	fixture = strings.Replace(fixture, `,
    "Reranker Cohere": {"ai_reranker": [[{"node": "Store", "type": "ai_reranker", "index": 0}]]}`, "", 1)
	result := importFixture(t, fixture)
	blocked := false
	for _, issue := range blockingFor(result, "Store") {
		blocked = blocked || (issue.Field == "topology" && strings.Contains(issue.Reason, `port "Reranker"`))
	}
	if !blocked {
		t.Errorf("issues = %+v, want the store's Reranker port named", result.Unsupported)
	}
}

// A store with Rerank Results off and a reranker still wired to it is one
// n8n never reranked with: the wire is dropped with a lossy issue naming it,
// and the reranker, then fed by nothing, is switched off rather than
// blocking the import as disconnected.
func TestARerankerWiredToAStoreWithRerankResultsOffIsDroppedNotBlocking(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ name, from, to string }{
		{"useReranker false", `"useReranker": true`, `"useReranker": false`},
		{"useReranker absent", `, "useReranker": true`, ``},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			qdrant := rerankedStores[1]
			parameters := strings.Replace(qdrant.parameters, test.from, test.to, 1)
			result := importFixture(t, rerankedStore(qdrant.n8nType, qdrant.version, parameters, qdrant.credential, `{}`))
			for _, name := range []string{"Store", "Reranker Cohere"} {
				for _, issue := range blockingFor(result, name) {
					if issue.Field != "credentials" {
						t.Errorf("blocking issue on %s = %#v, want none but its credential", name, issue)
					}
				}
			}
			for _, connection := range result.Document.Connections {
				if connection.Kind == workflow.ConnectionReranker {
					t.Errorf("connection %+v carried, want the ignored reranker wire dropped", connection)
				}
			}
			named := false
			for _, issue := range result.Unsupported {
				if issue.NodeName == "Reranker Cohere" && issue.Field == "connections" {
					named = issue.Severity != n8n.SeverityBlocking && strings.Contains(issue.Reason, `from "Reranker Cohere" to "Store" was dropped`)
				}
			}
			if !named {
				t.Errorf("issues = %+v, want a non-blocking issue naming the dropped reranker wire", result.Unsupported)
			}
			if reranker := nodeByName(result.Document, "Reranker Cohere"); !reranker.Disabled {
				t.Errorf("reranker = %#v, want it switched off as n8n never ran it", reranker)
			}
		})
	}
}

// A useReranker n8n decided by expression is reported on the store: here it
// decides the store's ports, so it has to be set on or off.
func TestAnExpressionUseRerankerIsReportedOnTheStore(t *testing.T) {
	t.Parallel()
	qdrant := rerankedStores[1]
	parameters := strings.Replace(qdrant.parameters, `"useReranker": true`, `"useReranker": "={{ $json.rerank }}"`, 1)
	result := importFixture(t, rerankedStore(qdrant.n8nType, qdrant.version, parameters, qdrant.credential, `{}`))
	reported := false
	for _, issue := range blockingFor(result, "Store") {
		reported = reported || (issue.Field == "useReranker" && strings.Contains(issue.Reason, "{{ $json.rerank }}") &&
			strings.Contains(issue.Reason, "on or off"))
	}
	if !reported {
		t.Errorf("issues = %+v, want the expression useReranker reported on the store", result.Unsupported)
	}
}
