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

// pineconeWorkflowFixture is a synthetic workflow in n8n's shape that uses the
// Pinecone store in each of the four modes the most-viewed templates use:
// insert on an ingest path, load (Get Many) on a main path, retrieve-as-tool
// under an agent, and retrieve (no mode written, n8n's default) under the
// vector-store tool.
const pineconeWorkflowFixture = `{
  "name": "Pinecone modes",
  "nodes": [
    {"id": "m", "name": "Manual", "type": "n8n-nodes-base.manualTrigger", "typeVersion": 1, "position": [0, 0]},
    {"id": "x", "name": "Extract", "type": "n8n-nodes-base.extractFromFile", "typeVersion": 1, "position": [200, 0], "parameters": {"operation": "text"}},
    {"id": "i", "name": "Pinecone Insert", "type": "@n8n/n8n-nodes-langchain.vectorStorePinecone", "typeVersion": 1, "position": [400, 0],
     "parameters": {"mode": "insert", "pineconeIndex": {"__rl": true, "mode": "list", "value": "handbook", "cachedResultName": "handbook"},
       "options": {"pineconeNamespace": "policies", "clearNamespace": true}},
     "credentials": {"pineconeApi": {"id": "pc", "name": "Pinecone account"}}},
    {"id": "l", "name": "Loader", "type": "@n8n/n8n-nodes-langchain.documentDefaultDataLoader", "typeVersion": 1, "position": [500, 200], "parameters": {"options": {}}},
    {"id": "e1", "name": "Embed Insert", "type": "@n8n/n8n-nodes-langchain.embeddingsOpenAi", "typeVersion": 1.2, "position": [300, 200], "parameters": {"model": "text-embedding-3-small", "options": {}}, "credentials": {"openAiApi": {"id": "o", "name": "OpenAI"}}},
    {"id": "g", "name": "Pinecone Load", "type": "@n8n/n8n-nodes-langchain.vectorStorePinecone", "typeVersion": 1, "position": [600, 0],
     "parameters": {"mode": "load", "pineconeIndex": {"__rl": true, "mode": "id", "value": "handbook"}, "prompt": "={{ $json.question }}", "topK": 6,
       "options": {"pineconeNamespace": "policies", "metadata": {"metadataValues": [{"name": "team", "value": "hr"}]}}},
     "credentials": {"pineconeApi": {"id": "pc", "name": "Pinecone account"}}},
    {"id": "e2", "name": "Embed Load", "type": "@n8n/n8n-nodes-langchain.embeddingsOpenAi", "typeVersion": 1.2, "position": [600, 200], "parameters": {"model": "text-embedding-3-small"}, "credentials": {"openAiApi": {"id": "o", "name": "OpenAI"}}},
    {"id": "c", "name": "Chat", "type": "@n8n/n8n-nodes-langchain.chatTrigger", "typeVersion": 1.1, "position": [0, 400], "parameters": {}},
    {"id": "a", "name": "Agent", "type": "@n8n/n8n-nodes-langchain.agent", "typeVersion": 1.7, "position": [400, 400], "parameters": {"options": {}}},
    {"id": "lm", "name": "Model", "type": "@n8n/n8n-nodes-langchain.lmChatOpenAi", "typeVersion": 1.2, "position": [300, 600], "parameters": {"model": "gpt-4.1-mini"}, "credentials": {"openAiApi": {"id": "o", "name": "OpenAI"}}},
    {"id": "t", "name": "Pinecone Tool", "type": "@n8n/n8n-nodes-langchain.vectorStorePinecone", "typeVersion": 1, "position": [500, 600],
     "parameters": {"mode": "retrieve-as-tool", "toolName": "handbook", "toolDescription": "Answers questions about the handbook", "topK": 3,
       "pineconeIndex": {"__rl": true, "mode": "list", "value": "handbook"}},
     "credentials": {"pineconeApi": {"id": "pc", "name": "Pinecone account"}}},
    {"id": "e3", "name": "Embed Tool", "type": "@n8n/n8n-nodes-langchain.embeddingsOpenAi", "typeVersion": 1.2, "position": [500, 800], "parameters": {"model": "text-embedding-3-small"}, "credentials": {"openAiApi": {"id": "o", "name": "OpenAI"}}},
    {"id": "r", "name": "Pinecone Retrieve", "type": "@n8n/n8n-nodes-langchain.vectorStorePinecone", "typeVersion": 1, "position": [700, 800],
     "parameters": {"pineconeIndex": {"__rl": true, "mode": "list", "value": "handbook"}, "options": {"pineconeNamespace": "policies"}},
     "credentials": {"pineconeApi": {"id": "pc", "name": "Pinecone account"}}},
    {"id": "e4", "name": "Embed Retrieve", "type": "@n8n/n8n-nodes-langchain.embeddingsOpenAi", "typeVersion": 1.2, "position": [700, 1000], "parameters": {"model": "text-embedding-3-small"}, "credentials": {"openAiApi": {"id": "o", "name": "OpenAI"}}},
    {"id": "vt", "name": "Vector Tool", "type": "@n8n/n8n-nodes-langchain.toolVectorStore", "typeVersion": 1, "position": [700, 600], "parameters": {"name": "policies", "description": "HR policies"}},
    {"id": "lm2", "name": "Tool Model", "type": "@n8n/n8n-nodes-langchain.lmChatOpenAi", "typeVersion": 1.2, "position": [900, 800], "parameters": {"model": "gpt-4.1-mini"}, "credentials": {"openAiApi": {"id": "o", "name": "OpenAI"}}}
  ],
  "connections": {
    "Manual": {"main": [[{"node": "Extract", "type": "main", "index": 0}]]},
    "Extract": {"main": [[{"node": "Pinecone Insert", "type": "main", "index": 0}]]},
    "Loader": {"ai_document": [[{"node": "Pinecone Insert", "type": "ai_document", "index": 0}]]},
    "Embed Insert": {"ai_embedding": [[{"node": "Pinecone Insert", "type": "ai_embedding", "index": 0}]]},
    "Pinecone Insert": {"main": [[{"node": "Pinecone Load", "type": "main", "index": 0}]]},
    "Embed Load": {"ai_embedding": [[{"node": "Pinecone Load", "type": "ai_embedding", "index": 0}]]},
    "Chat": {"main": [[{"node": "Agent", "type": "main", "index": 0}]]},
    "Model": {"ai_languageModel": [[{"node": "Agent", "type": "ai_languageModel", "index": 0}]]},
    "Pinecone Tool": {"ai_tool": [[{"node": "Agent", "type": "ai_tool", "index": 0}]]},
    "Embed Tool": {"ai_embedding": [[{"node": "Pinecone Tool", "type": "ai_embedding", "index": 0}]]},
    "Pinecone Retrieve": {"ai_vectorStore": [[{"node": "Vector Tool", "type": "ai_vectorStore", "index": 0}]]},
    "Embed Retrieve": {"ai_embedding": [[{"node": "Pinecone Retrieve", "type": "ai_embedding", "index": 0}]]},
    "Tool Model": {"ai_languageModel": [[{"node": "Vector Tool", "type": "ai_languageModel", "index": 0}]]},
    "Vector Tool": {"ai_tool": [[{"node": "Agent", "type": "ai_tool", "index": 0}]]}
  }
}`

func TestPineconeStoresImportInEveryModeAndCompile(t *testing.T) {
	t.Parallel()

	result := importFixture(t, pineconeWorkflowFixture)
	want := map[string]map[string]any{
		"Pinecone Insert": {"mode": nodes.VectorModeInsert, "pineconeIndex": "handbook", "pineconeNamespace": "policies", "clearNamespace": true},
		"Pinecone Load": {
			"mode": nodes.VectorModeGetMany, "pineconeIndex": "handbook", "pineconeNamespace": "policies", "topK": float64(6),
			"query":          map[string]any{"mode": "expression", "value": "{{ $json.question }}"},
			"metadataFilter": map[string]any{"team": "hr"},
		},
		"Pinecone Tool": {
			"mode": nodes.VectorModeRetrieveAsTool, "pineconeIndex": "handbook", "topK": float64(3),
			"toolName": "handbook", "toolDescription": "Answers questions about the handbook",
		},
		// No mode in n8n is retrieve, where an absent mode here would insert.
		"Pinecone Retrieve": {"mode": nodes.VectorModeRetrieve, "pineconeIndex": "handbook", "pineconeNamespace": "policies"},
	}
	for name, parameters := range want {
		store := nodeByName(result.Document, name)
		if store.Type != nodes.VectorStorePineconeNodeType {
			t.Errorf("%s imported as %q, want %s", name, store.Type, nodes.VectorStorePineconeNodeType)
			continue
		}
		if !reflect.DeepEqual(store.Parameters, parameters) {
			t.Errorf("%s parameters = %#v\nwant %#v", name, store.Parameters, parameters)
		}
		if store.TypeVersion != workflow.V(1) {
			t.Errorf("%s type version = %v, want 1", name, store.TypeVersion)
		}
	}
	for _, issue := range result.Unsupported {
		// The ingest edge moving onto the data loader is how every insert-mode
		// store imports (the PGVector one too), not a Pinecone issue.
		loaderEdge := strings.Contains(issue.Reason, "data loader")
		if strings.HasPrefix(issue.NodeName, "Pinecone") && issue.Field != "credentials" && !loaderEdge {
			t.Errorf("unexpected issue on %s: %+v", issue.NodeName, issue)
		}
		if strings.Contains(issue.Reason, "held back") {
			t.Errorf("an edge was held back: %s", issue.Reason)
		}
	}

	document := result.Document
	document.ID = "wf_pinecone"
	for index, imported := range document.Nodes {
		switch imported.Type {
		case nodes.VectorStorePineconeNodeType:
			document.Nodes[index].Credentials = map[string]string{"pineconeApi": "cred-pc"}
		case "kilasflow.lmChatOpenAi", nodes.EmbeddingsNodeType:
			document.Nodes[index].Credentials = map[string]string{"openAiApi": "cred-openai"}
		}
	}
	if _, err := workflow.Compile(document, registry(t)); err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
}

func pineconeStoreFixture(parameters string) string {
	return `{
  "name": "Pinecone options",
  "nodes": [
    {"id": "s", "name": "Store", "type": "@n8n/n8n-nodes-langchain.vectorStorePinecone", "typeVersion": 1, "position": [0, 0],
     "parameters": ` + parameters + `,
     "credentials": {"pineconeApi": {"id": "pc", "name": "Pinecone"}}}
  ],
  "connections": {}
}`
}

func importedPinecone(t *testing.T, parameters string) (workflow.Node, []n8n.Unsupported) {
	t.Helper()
	result := importFixture(t, pineconeStoreFixture(parameters))
	store := nodeByName(result.Document, "Store")
	var issues []n8n.Unsupported
	for _, issue := range result.Unsupported {
		if issue.NodeName == "Store" && issue.Field != "credentials" && issue.Field != "topology" {
			issues = append(issues, issue)
		}
	}
	return store, issues
}

func pineconeIssueOn(issues []n8n.Unsupported, field string) (n8n.Unsupported, bool) {
	for _, issue := range issues {
		if issue.Field == field {
			return issue, true
		}
	}
	return n8n.Unsupported{}, false
}

func validatePinecone(t *testing.T, store workflow.Node) error {
	t.Helper()
	definition, found := registry(t).Get(nodes.VectorStorePineconeNodeType, workflow.V(1))
	if !found {
		t.Fatal("the Pinecone store is not registered")
	}
	store.Credentials = map[string]string{"pineconeApi": "local-pc"}
	return definition.Validate(store)
}

func TestPineconeOptionsWithNoCounterpartAreNamed(t *testing.T) {
	t.Parallel()

	store, issues := importedPinecone(t, `{"mode": "load", "pineconeIndex": {"__rl": true, "mode": "id", "value": "kb"}, "prompt": "leave",
		"useReranker": true, "includeDocumentMetadata": false,
		"options": {"textField": "body", "pineconeNamespace": "", "searchFilterJson": "{\"year\": {\"$gte\": 2024}}",
			"metadata": {"metadataValues": [{"name": "team", "value": "hr"}]}}}`)
	if store.Type != nodes.VectorStorePineconeNodeType {
		t.Fatalf("store imported as %q", store.Type)
	}
	for _, field := range []string{"useReranker", "options.textField"} {
		issue, found := pineconeIssueOn(issues, field)
		if !found {
			t.Errorf("no issue names %s: %+v", field, issues)
			continue
		}
		if issue.Severity != n8n.SeverityDropped {
			t.Errorf("%s severity = %s, want dropped", field, issue.Severity)
		}
	}
	if len(issues) != 2 {
		t.Errorf("issues = %+v, want exactly the reranker and the text field", issues)
	}
	// Both filter spellings meet in one Pinecone filter.
	wantFilter := map[string]any{"team": "hr", "year": map[string]any{"$gte": float64(2024)}}
	if !reflect.DeepEqual(store.Parameters["metadataFilter"], wantFilter) {
		t.Errorf("metadataFilter = %#v, want %#v", store.Parameters["metadataFilter"], wantFilter)
	}
	if store.Parameters["includeDocumentMetadata"] != false {
		t.Errorf("includeDocumentMetadata = %#v, want false carried", store.Parameters["includeDocumentMetadata"])
	}
	if err := validatePinecone(t, store); err != nil {
		t.Errorf("Validate() = %v, want the imported store accepted", err)
	}

	// A reranker left off, and an unknown parameter, are told apart.
	_, issues = importedPinecone(t, `{"mode": "insert", "pineconeIndex": "kb", "useReranker": false, "somethingNew": 3}`)
	if _, found := pineconeIssueOn(issues, "useReranker"); found {
		t.Errorf("a reranker that was off is reported: %+v", issues)
	}
	if _, found := pineconeIssueOn(issues, "somethingNew"); !found {
		t.Errorf("an unknown parameter is not named: %+v", issues)
	}
}

func TestPineconeUpdateModeImportsAsAPlaceholder(t *testing.T) {
	t.Parallel()

	result := importFixture(t, pineconeStoreFixture(`{"mode": "update", "pineconeIndex": "kb"}`))
	store := nodeByName(result.Document, "Store")
	if store.Type != n8n.UnsupportedNodeType {
		t.Fatalf("an update-mode store imported as %q, want the unsupported placeholder", store.Type)
	}
	found := false
	for _, issue := range result.Unsupported {
		if issue.NodeName == "Store" && strings.Contains(issue.Reason, "update mode") {
			found = true
		}
	}
	if !found {
		t.Errorf("no issue says why: %+v", result.Unsupported)
	}
}

func TestPineconeImportRefusesWhatWouldRunWrong(t *testing.T) {
	t.Parallel()

	// No index is blocking: there is nothing to run against.
	_, issues := importedPinecone(t, `{"mode": "insert", "pineconeIndex": {"__rl": true, "mode": "list", "value": ""}}`)
	if issue, found := pineconeIssueOn(issues, "pineconeIndex"); !found || issue.Severity != n8n.SeverityBlocking {
		t.Errorf("an empty index is not blocking: %+v", issues)
	}

	// clearNamespace with no namespace did nothing in n8n, so nothing is cleared here.
	store, issues := importedPinecone(t, `{"mode": "insert", "pineconeIndex": "kb", "options": {"clearNamespace": true}}`)
	if _, carried := store.Parameters["clearNamespace"]; carried {
		t.Errorf("clearNamespace was carried with no namespace: %#v", store.Parameters)
	}
	if _, found := pineconeIssueOn(issues, "options.clearNamespace"); !found {
		t.Errorf("the dropped clearNamespace is not named: %+v", issues)
	}
	if err := validatePinecone(t, store); err != nil {
		t.Errorf("Validate() = %v", err)
	}

	// A namespace written as an expression keeps the clear; it is checked when it resolves.
	store, _ = importedPinecone(t, `{"mode": "insert", "pineconeIndex": "kb", "options": {"clearNamespace": true, "pineconeNamespace": "={{ $json.ns }}"}}`)
	if store.Parameters["clearNamespace"] != true {
		t.Errorf("clearNamespace with an expression namespace was dropped: %#v", store.Parameters)
	}

	// A metadata row written as an expression cannot become a fixed filter.
	_, issues = importedPinecone(t, `{"mode": "load", "pineconeIndex": "kb", "options": {"metadata": {"metadataValues": [{"name": "team", "value": "={{ $json.team }}"}]}}}`)
	if issue, found := pineconeIssueOn(issues, "options.metadata"); !found || issue.Severity != n8n.SeverityBlocking {
		t.Errorf("an expression filter row is not blocking: %+v", issues)
	}

	// A filter that is not an object is blocking.
	_, issues = importedPinecone(t, `{"mode": "load", "pineconeIndex": "kb", "options": {"searchFilterJson": "[1, 2]"}}`)
	if issue, found := pineconeIssueOn(issues, "options.searchFilterJson"); !found || issue.Severity != n8n.SeverityBlocking {
		t.Errorf("a non-object filter is not blocking: %+v", issues)
	}

	// A limit beyond the cap is named and replaced, never clamped silently.
	for parameters, want := range map[string]float64{
		`{"mode": "load", "pineconeIndex": "kb", "topK": 500}`: float64(nodes.MaxVectorTopK),
		`{"mode": "load", "pineconeIndex": "kb", "topK": 0}`:   float64(nodes.DefaultVectorTopK),
		`{"mode": "load", "pineconeIndex": "kb", "topK": 2.5}`: float64(nodes.DefaultVectorTopK),
	} {
		store, issues := importedPinecone(t, parameters)
		if store.Parameters["topK"] != want {
			t.Errorf("%s: topK = %#v, want %v", parameters, store.Parameters["topK"], want)
		}
		if issue, found := pineconeIssueOn(issues, "topK"); !found || issue.Severity != n8n.SeverityLossy {
			t.Errorf("%s: the replaced limit is not named: %+v", parameters, issues)
		}
		if err := validatePinecone(t, store); err != nil {
			t.Errorf("%s: Validate() = %v", parameters, err)
		}
	}
}

func exportPinecone(t *testing.T, parameters map[string]any) (n8n.Node, []n8n.Lossy) {
	t.Helper()
	exported, err := n8n.Export(workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            "wf_pinecone_export",
		Name:          "Pinecone export",
		Nodes: []workflow.Node{{
			ID: "s", Name: "Store", Type: nodes.VectorStorePineconeNodeType, TypeVersion: workflow.V(1),
			Parameters: parameters, Credentials: map[string]string{"pineconeApi": "pc"},
		}},
		Settings: map[string]any{},
	}, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	var issues []n8n.Lossy
	for _, issue := range exported.Lossy {
		if issue.NodeName == "Store" && issue.Field != "credentials" {
			issues = append(issues, issue)
		}
	}
	for _, node := range exported.Document.Nodes {
		if node.Name == "Store" {
			return node, issues
		}
	}
	t.Fatal("the export has no store")
	return n8n.Node{}, nil
}

func TestPineconeStoresGoBackToN8NAndImportTheSame(t *testing.T) {
	t.Parallel()

	original := map[string]any{
		"mode": nodes.VectorModeGetMany, "pineconeIndex": "handbook", "pineconeNamespace": "policies",
		"query": "leave", "topK": float64(5), "metadataFilter": map[string]any{"team": "hr"},
	}
	exported, issues := exportPinecone(t, original)
	if exported.Type != "@n8n/n8n-nodes-langchain.vectorStorePinecone" || exported.TypeVersion != 1 {
		t.Errorf("exported as %s v%v", exported.Type, exported.TypeVersion)
	}
	if exported.Parameters["mode"] != "load" || exported.Parameters["prompt"] != "leave" {
		t.Errorf("exported parameters = %#v, want load with the query as its prompt", exported.Parameters)
	}
	if len(issues) != 0 {
		t.Errorf("issues = %+v, want none", issues)
	}
	raw, err := json.Marshal(exported.Parameters)
	if err != nil {
		t.Fatal(err)
	}
	back, reimportIssues := importedPinecone(t, string(raw))
	if !reflect.DeepEqual(back.Parameters, original) {
		t.Errorf("round trip = %#v\nwant %#v", back.Parameters, original)
	}
	if len(reimportIssues) != 0 {
		t.Errorf("re-import issues = %+v", reimportIssues)
	}

	// A filter n8n's rows cannot say is named, not written.
	_, issues = exportPinecone(t, map[string]any{
		"mode": nodes.VectorModeGetMany, "pineconeIndex": "kb", "metadataFilter": map[string]any{"year": map[string]any{"$gte": float64(2024)}},
	})
	if len(issues) != 1 || issues[0].Field != "metadataFilter" {
		t.Errorf("issues = %+v, want the operator filter named", issues)
	}

	// An insert with a namespace to clear keeps both.
	exported, _ = exportPinecone(t, map[string]any{"mode": nodes.VectorModeInsert, "pineconeIndex": "kb", "pineconeNamespace": "faq", "clearNamespace": true})
	options, _ := exported.Parameters["options"].(map[string]any)
	if options["pineconeNamespace"] != "faq" || options["clearNamespace"] != true {
		t.Errorf("options = %#v, want the namespace and the clear", options)
	}
}
