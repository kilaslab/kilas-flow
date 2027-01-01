package n8n_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// supabaseStoreFixture is the shape n8n's RAG templates give the Supabase
// Vector Store, in n8n's own JSON: one store inserting documents from a
// loader, one in load mode with every option set, and one handed to an agent
// as a tool. No credential travels with it.
const supabaseStoreFixture = `{
  "name": "Supabase RAG",
  "nodes": [
    {"id": "m", "name": "Manual", "type": "n8n-nodes-base.manualTrigger", "typeVersion": 1, "position": [0, 0], "parameters": {}},
    {"id": "i", "name": "Insert Store", "type": "@n8n/n8n-nodes-langchain.vectorStoreSupabase", "typeVersion": 1.1, "position": [300, 0],
     "parameters": {"mode": "insert", "tableName": {"__rl": true, "value": "documents", "mode": "list", "cachedResultName": "documents"},
       "options": {"queryName": "match_documents"}, "embeddingBatchSize": 200},
     "credentials": {"supabaseApi": {"id": "7", "name": "Supabase account"}}},
    {"id": "l", "name": "Default Data Loader", "type": "@n8n/n8n-nodes-langchain.documentDefaultDataLoader", "typeVersion": 1, "position": [300, 200], "parameters": {}},
    {"id": "e", "name": "Embeddings OpenAI", "type": "@n8n/n8n-nodes-langchain.embeddingsOpenAi", "typeVersion": 1.2, "position": [100, 200], "parameters": {"options": {}}},
    {"id": "g", "name": "Load Store", "type": "@n8n/n8n-nodes-langchain.vectorStoreSupabase", "typeVersion": 1.3, "position": [600, 0],
     "parameters": {"mode": "load", "tableName": {"__rl": true, "value": "hr_docs", "mode": "id"}, "prompt": "={{ $json.question }}", "topK": 6,
       "includeDocumentMetadata": false,
       "options": {"queryName": "match_hr_docs", "metadata": {"metadataValues": [{"name": "source", "value": "handbook"}, {"name": "lang", "value": "en"}]}}},
     "credentials": {"supabaseApi": {"id": "7", "name": "Supabase account"}}},
    {"id": "a", "name": "AI Agent", "type": "@n8n/n8n-nodes-langchain.agent", "typeVersion": 1.7, "position": [900, 0],
     "parameters": {"promptType": "define", "text": "What is the leave policy?"}},
    {"id": "c", "name": "OpenAI Chat Model", "type": "@n8n/n8n-nodes-langchain.lmChatOpenAi", "typeVersion": 1.1, "position": [800, 200], "parameters": {"options": {}}},
    {"id": "t", "name": "Policies", "type": "@n8n/n8n-nodes-langchain.vectorStoreSupabase", "typeVersion": 1.1, "position": [1000, 200],
     "parameters": {"mode": "retrieve-as-tool", "toolName": "policies", "toolDescription": "HR policies", "tableName": {"__rl": true, "value": "hr_docs", "mode": "list"}, "options": {}},
     "credentials": {"supabaseApi": {"id": "7", "name": "Supabase account"}}},
    {"id": "e2", "name": "Embeddings OpenAI1", "type": "@n8n/n8n-nodes-langchain.embeddingsOpenAi", "typeVersion": 1.2, "position": [1000, 400], "parameters": {"options": {}}}
  ],
  "connections": {
    "Manual": {"main": [[{"node": "Insert Store", "type": "main", "index": 0}, {"node": "AI Agent", "type": "main", "index": 0}]]},
    "Default Data Loader": {"ai_document": [[{"node": "Insert Store", "type": "ai_document", "index": 0}]]},
    "Embeddings OpenAI": {"ai_embedding": [[{"node": "Insert Store", "type": "ai_embedding", "index": 0}, {"node": "Load Store", "type": "ai_embedding", "index": 0}]]},
    "Insert Store": {"main": [[{"node": "Load Store", "type": "main", "index": 0}]]},
    "OpenAI Chat Model": {"ai_languageModel": [[{"node": "AI Agent", "type": "ai_languageModel", "index": 0}]]},
    "Policies": {"ai_tool": [[{"node": "AI Agent", "type": "ai_tool", "index": 0}]]},
    "Embeddings OpenAI1": {"ai_embedding": [[{"node": "Policies", "type": "ai_embedding", "index": 0}]]}
  }
}`

func TestSupabaseVectorStoreImportsInEveryMode(t *testing.T) {
	t.Parallel()
	result := importFixture(t, supabaseStoreFixture)

	want := map[string]map[string]any{
		"Insert Store": {
			"mode":      "insert",
			"tableName": map[string]any{"__rl": true, "mode": "id", "value": "documents"},
			"queryName": "match_documents",
		},
		"Load Store": {
			"mode":                    "getMany",
			"resultsAs":               "documents",
			"tableName":               map[string]any{"__rl": true, "mode": "id", "value": "hr_docs"},
			"queryName":               "match_hr_docs",
			"query":                   map[string]any{"mode": "expression", "value": "{{ $json.question }}"},
			"topK":                    float64(6),
			"includeDocumentMetadata": false,
			"metadataFilter":          map[string]any{"source": "handbook", "lang": "en"},
		},
		"Policies": {
			"mode":            "retrieve-as-tool",
			"tableName":       map[string]any{"__rl": true, "mode": "id", "value": "hr_docs"},
			"toolName":        "policies",
			"toolDescription": "HR policies",
		},
	}
	for name, parameters := range want {
		store := nodeByName(result.Document, name)
		if store.Type != nodes.VectorStoreSupabaseNodeType {
			t.Fatalf("%s imported as %q", name, store.Type)
		}
		if !reflect.DeepEqual(store.Parameters, parameters) {
			t.Errorf("%s parameters = %#v\nwant %#v", name, store.Parameters, parameters)
		}
		if len(store.Credentials) != 0 {
			t.Errorf("%s carried credentials %v, want none: they belong to the instance they came from", name, store.Credentials)
		}
	}

	edges := map[string]bool{}
	byID := map[string]string{}
	for _, node := range result.Document.Nodes {
		byID[node.ID] = node.Name
	}
	for _, connection := range result.Document.Connections {
		edges[byID[connection.Source.NodeID]+"."+connection.Source.Port+"->"+byID[connection.Target.NodeID]+"."+connection.Target.Port] = true
	}
	for _, edge := range []string{
		"Default Data Loader.document->Insert Store.document",
		"Embeddings OpenAI.embedding->Insert Store.embedding",
		"Embeddings OpenAI.embedding->Load Store.embedding",
		"Policies.tool->AI Agent.tools",
		"Embeddings OpenAI1.embedding->Policies.embedding",
	} {
		if !edges[edge] {
			t.Errorf("edge %s missing; have %v", edge, edges)
		}
	}

	attach := false
	for _, issue := range result.Unsupported {
		if issue.NodeName == "Insert Store" && issue.Field == "credentials" && strings.Contains(issue.Reason, "supabaseApi") {
			attach = true
		}
		if strings.Contains(issue.Field, "embeddingBatchSize") || strings.Contains(issue.Field, "queryName") {
			t.Errorf("issue %+v, want the carried options and the batch size silent", issue)
		}
	}
	if !attach {
		t.Errorf("issues = %+v, want the supabaseApi credential named for reattaching", result.Unsupported)
	}
}

// A store saved with no mode and no table reads as n8n reads it: retrieve,
// and the import says which table it will use.
func TestSupabaseVectorStoreDefaultsAndPlaceholders(t *testing.T) {
	t.Parallel()
	bare := strings.Replace(supabaseStoreFixture,
		`"parameters": {"mode": "retrieve-as-tool", "toolName": "policies", "toolDescription": "HR policies", "tableName": {"__rl": true, "value": "hr_docs", "mode": "list"}, "options": {}}`,
		`"parameters": {"useReranker": true, "options": {"unknownOption": 1}}`, 1)
	result := importFixture(t, bare)
	store := nodeByName(result.Document, "Policies")
	if store.Parameters["mode"] != "retrieve" {
		t.Errorf("mode = %#v, want n8n's default, retrieve", store.Parameters["mode"])
	}
	if !reflect.DeepEqual(store.Parameters["tableName"], map[string]any{"__rl": true, "mode": "id", "value": "documents"}) {
		t.Errorf("tableName = %#v, want the documents default written out", store.Parameters["tableName"])
	}
	seen := map[string]bool{}
	for _, issue := range result.Unsupported {
		if issue.NodeName == "Policies" {
			seen[issue.Field] = true
		}
	}
	// useReranker is carried (FEAT-gt1dor); with nothing wired to the
	// Reranker port the store's topology blocks the run instead.
	for _, field := range []string{"tableName", "options.unknownOption", "topology"} {
		if !seen[field] {
			t.Errorf("no issue names %s; have %v", field, seen)
		}
	}
	if seen["useReranker"] || store.Parameters["useReranker"] != true {
		t.Errorf("useReranker = %#v, issues %v; want it carried and not reported", store.Parameters["useReranker"], seen)
	}

	update := strings.Replace(supabaseStoreFixture, `"parameters": {"mode": "load",`, `"parameters": {"mode": "update", "id": "12",`, 1)
	refused := importFixture(t, update)
	if node := nodeByName(refused.Document, "Load Store"); node.Type != n8n.UnsupportedNodeType {
		t.Fatalf("an update-mode store imported as %q, want the placeholder", node.Type)
	}
}

// Import, export and import again: every store comes back with the
// parameters it went out with, and the export is in n8n's shape.
func TestSupabaseVectorStoreRoundTrips(t *testing.T) {
	t.Parallel()
	first := importFixture(t, supabaseStoreFixture)
	exported, err := n8n.Export(first.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	load := exportedNode(t, exported.Document, "Load Store")
	if load.Type != "@n8n/n8n-nodes-langchain.vectorStoreSupabase" || load.TypeVersion != 1.3 {
		t.Errorf("exported as %s v%v, want the Supabase store at its version", load.Type, load.TypeVersion)
	}
	wantLoad := map[string]any{
		"mode":                    "load",
		"tableName":               map[string]any{"__rl": true, "mode": "id", "value": "hr_docs"},
		"prompt":                  "={{ $json.question }}",
		"topK":                    float64(6),
		"includeDocumentMetadata": false,
		"options": map[string]any{
			"queryName": "match_hr_docs",
			"metadata": map[string]any{"metadataValues": []any{
				map[string]any{"name": "lang", "value": "en"},
				map[string]any{"name": "source", "value": "handbook"},
			}},
		},
	}
	if !reflect.DeepEqual(load.Parameters, wantLoad) {
		got, _ := json.Marshal(load.Parameters)
		want, _ := json.Marshal(wantLoad)
		t.Errorf("exported Load Store = %s\nwant %s", got, want)
	}
	if insert := exportedNode(t, exported.Document, "Insert Store"); insert.TypeVersion != 1.1 {
		t.Errorf("Insert Store exported at v%v, want the version it came in at, 1.1", insert.TypeVersion)
	}

	raw, err := json.Marshal(exported.Document)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	second := importFixture(t, string(raw))
	for _, name := range []string{"Insert Store", "Load Store", "Policies"} {
		before, after := nodeByName(first.Document, name), nodeByName(second.Document, name)
		if after.Type != nodes.VectorStoreSupabaseNodeType || !reflect.DeepEqual(before.Parameters, after.Parameters) {
			t.Errorf("%s after a round trip = %s %#v\nwant %#v", name, after.Type, after.Parameters, before.Parameters)
		}
	}
	if len(first.Document.Connections) != len(second.Document.Connections) {
		t.Errorf("connections %d -> %d after a round trip", len(first.Document.Connections), len(second.Document.Connections))
	}
}

// A native store goes out in a mode n8n reads the same way, and a filter
// value n8n cannot hold as text is named.
func TestNativeSupabaseStoreExports(t *testing.T) {
	t.Parallel()
	document := workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_supa", Name: "Native Supabase",
		Nodes: []workflow.Node{
			{ID: "m", Name: "Manual", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "i", Name: "Insert Store", Type: nodes.VectorStoreSupabaseNodeType, TypeVersion: workflow.V(1), Parameters: map[string]any{}},
			{ID: "g", Name: "Search Store", Type: nodes.VectorStoreSupabaseNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"mode": "getMany", "tableName": "kb", "query": "leave", "metadataFilter": `{"year": 2026, "team": "hr"}`}},
		},
		Connections: []workflow.Connection{
			{ID: "c1", Kind: workflow.ConnectionMain, Source: workflow.Endpoint{NodeID: "m", Port: "main"}, Target: workflow.Endpoint{NodeID: "i", Port: "main"}},
		},
		Settings: map[string]any{},
	}
	exported, err := n8n.Export(document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	insert := exportedNode(t, exported.Document, "Insert Store")
	if insert.Parameters["mode"] != "insert" || !reflect.DeepEqual(insert.Parameters["tableName"], map[string]any{"__rl": true, "mode": "id", "value": "documents"}) {
		t.Errorf("native insert exported as %#v", insert.Parameters)
	}
	search := exportedNode(t, exported.Document, "Search Store")
	options, _ := search.Parameters["options"].(map[string]any)
	metadata, _ := options["metadata"].(map[string]any)
	rows, _ := metadata["metadataValues"].([]any)
	if search.Parameters["mode"] != "load" || search.Parameters["prompt"] != "leave" || len(rows) != 2 {
		t.Fatalf("Get many exported as %#v", search.Parameters)
	}
	if first, _ := rows[1].(map[string]any); first["name"] != "year" || first["value"] != "2026" {
		t.Errorf("numeric filter row = %#v, want its text", rows[1])
	}
	notes := map[string]bool{}
	for _, issue := range exported.Lossy {
		notes[issue.NodeName+":"+issue.Field] = true
	}
	if !notes["Insert Store:mode"] || !notes["Search Store:metadataFilter.year"] {
		t.Errorf("lossy notes = %v, want the insert mode and the numeric filter value named", notes)
	}
}
