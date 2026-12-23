package n8n_test

// FEAT-bvyc0b: n8n's Qdrant vector store imports onto the native Qdrant store
// instead of a blocking placeholder, with its collection locator, payload
// keys and search filter, and exports back to n8n's node.

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// qdrantRAGFixture is the shape n8n's Qdrant RAG templates share: an ingest
// path into an insert-mode store, an agent with a retrieve-as-tool store, and
// a Vector Store Tool over a store saved with no mode (n8n's retrieve).
const qdrantRAGFixture = `{
  "name": "Qdrant RAG",
  "nodes": [
    {"id": "m", "name": "Manual", "type": "n8n-nodes-base.manualTrigger", "typeVersion": 1, "position": [0, 0], "parameters": {}},
    {"id": "i", "name": "Qdrant Insert", "type": "@n8n/n8n-nodes-langchain.vectorStoreQdrant", "typeVersion": 1.1, "position": [200, 0],
     "credentials": {"qdrantApi": {"id": "9", "name": "QdrantApi account"}},
     "parameters": {"mode": "insert", "qdrantCollection": {"__rl": true, "mode": "list", "value": "handbook", "cachedResultName": "handbook"},
       "options": {"collectionConfig": "{\"vectors\":{\"size\":1536,\"distance\":\"Cosine\"}}", "contentPayloadKey": "text"}}},
    {"id": "l", "name": "Default Data Loader", "type": "@n8n/n8n-nodes-langchain.documentDefaultDataLoader", "typeVersion": 1, "position": [300, 200], "parameters": {"options": {}}},
    {"id": "e1", "name": "Embeddings OpenAI", "type": "@n8n/n8n-nodes-langchain.embeddingsOpenAi", "typeVersion": 1.2, "position": [200, 200], "parameters": {"options": {}}},
    {"id": "a", "name": "AI Agent", "type": "@n8n/n8n-nodes-langchain.agent", "typeVersion": 1.7, "position": [600, 0],
     "parameters": {"promptType": "define", "text": "How many leave days do I get?"}},
    {"id": "c", "name": "OpenAI Chat Model", "type": "@n8n/n8n-nodes-langchain.lmChatOpenAi", "typeVersion": 1.1, "position": [500, 200], "parameters": {"options": {}}},
    {"id": "q", "name": "Qdrant Tool", "type": "@n8n/n8n-nodes-langchain.vectorStoreQdrant", "typeVersion": 1.1, "position": [700, 200],
     "credentials": {"qdrantApi": {"id": "9", "name": "QdrantApi account"}},
     "parameters": {"mode": "retrieve-as-tool", "toolName": "handbook", "toolDescription": "The employee handbook", "topK": 6,
       "qdrantCollection": {"__rl": true, "mode": "id", "value": "handbook"}, "options": {}}},
    {"id": "e2", "name": "Embeddings OpenAI1", "type": "@n8n/n8n-nodes-langchain.embeddingsOpenAi", "typeVersion": 1.2, "position": [700, 400], "parameters": {"options": {}}},
    {"id": "t", "name": "Answer questions", "type": "@n8n/n8n-nodes-langchain.toolVectorStore", "typeVersion": 1.1, "position": [900, 200],
     "parameters": {"description": "Company policies"}},
    {"id": "c1", "name": "OpenAI Chat Model1", "type": "@n8n/n8n-nodes-langchain.lmChatOpenAi", "typeVersion": 1.1, "position": [1100, 400], "parameters": {"options": {}}},
    {"id": "s", "name": "Qdrant Retrieve", "type": "@n8n/n8n-nodes-langchain.vectorStoreQdrant", "typeVersion": 1.1, "position": [900, 400],
     "credentials": {"qdrantApi": {"id": "9", "name": "QdrantApi account"}},
     "parameters": {"qdrantCollection": {"__rl": true, "mode": "list", "value": "policies"},
       "options": {"searchFilterJson": "{\"must\":[{\"key\":\"metadata.team\",\"match\":{\"value\":\"hr\"}}]}", "metadataPayloadKey": "meta"}}},
    {"id": "e3", "name": "Embeddings OpenAI2", "type": "@n8n/n8n-nodes-langchain.embeddingsOpenAi", "typeVersion": 1.2, "position": [900, 600], "parameters": {"options": {}}}
  ],
  "connections": {
    "Manual": {"main": [[{"node": "Qdrant Insert", "type": "main", "index": 0}, {"node": "AI Agent", "type": "main", "index": 0}]]},
    "Default Data Loader": {"ai_document": [[{"node": "Qdrant Insert", "type": "ai_document", "index": 0}]]},
    "Embeddings OpenAI": {"ai_embedding": [[{"node": "Qdrant Insert", "type": "ai_embedding", "index": 0}]]},
    "OpenAI Chat Model": {"ai_languageModel": [[{"node": "AI Agent", "type": "ai_languageModel", "index": 0}]]},
    "Qdrant Tool": {"ai_tool": [[{"node": "AI Agent", "type": "ai_tool", "index": 0}]]},
    "Embeddings OpenAI1": {"ai_embedding": [[{"node": "Qdrant Tool", "type": "ai_embedding", "index": 0}]]},
    "Answer questions": {"ai_tool": [[{"node": "AI Agent", "type": "ai_tool", "index": 0}]]},
    "OpenAI Chat Model1": {"ai_languageModel": [[{"node": "Answer questions", "type": "ai_languageModel", "index": 0}]]},
    "Qdrant Retrieve": {"ai_vectorStore": [[{"node": "Answer questions", "type": "ai_vectorStore", "index": 0}]]},
    "Embeddings OpenAI2": {"ai_embedding": [[{"node": "Qdrant Retrieve", "type": "ai_embedding", "index": 0}]]}
  }
}`

func TestQdrantVectorStoreImportsWithItsLocatorPayloadKeysAndFilter(t *testing.T) {
	t.Parallel()

	result := importFixture(t, qdrantRAGFixture)
	for _, name := range []string{"Qdrant Insert", "Qdrant Tool", "Qdrant Retrieve"} {
		store := nodeByName(result.Document, name)
		if store.Type != nodes.VectorStoreQdrantNodeType {
			t.Fatalf("%s imported as %q, want %s", name, store.Type, nodes.VectorStoreQdrantNodeType)
		}
		// The only blocking issue is the credential every imported node with
		// one gets: it arrives unbound and names what it used.
		for _, issue := range blockingFor(result, name) {
			if issue.Field != "credentials" || !strings.Contains(issue.Reason, `qdrantApi "QdrantApi account"`) {
				t.Errorf("%s: unexpected blocking issue %#v", name, issue)
			}
		}
	}

	insert := nodeByName(result.Document, "Qdrant Insert")
	locator, _ := property.ReadLocator(insert.Parameters["qdrantCollection"])
	if insert.Parameters["mode"] != "insert" || locator.Mode != "list" || locator.Value != "handbook" || locator.CachedResultName != "handbook" {
		t.Errorf("insert = %#v, want the mode and the list locator as n8n saved them", insert.Parameters)
	}
	options, _ := insert.Parameters["options"].(map[string]any)
	if options["contentPayloadKey"] != "text" || !strings.Contains(options["collectionConfig"].(string), `"size":1536`) {
		t.Errorf("insert options = %#v, want the payload key and the collection config", options)
	}

	tool := nodeByName(result.Document, "Qdrant Tool")
	if tool.Parameters["mode"] != "retrieve-as-tool" || tool.Parameters["toolName"] != "handbook" || tool.Parameters["topK"] != float64(6) {
		t.Errorf("tool = %#v", tool.Parameters)
	}

	retrieve := nodeByName(result.Document, "Qdrant Retrieve")
	if retrieve.Parameters["mode"] != nodes.VectorModeRetrieve {
		t.Errorf("mode = %#v, want retrieve: n8n reads a store saved with no mode as its default", retrieve.Parameters["mode"])
	}
	retrieveOptions, _ := retrieve.Parameters["options"].(map[string]any)
	if !strings.Contains(retrieveOptions["searchFilterJson"].(string), "metadata.team") || retrieveOptions["metadataPayloadKey"] != "meta" {
		t.Errorf("retrieve options = %#v, want the filter and the metadata key", retrieveOptions)
	}

	edges := "," + edgesOf(result.Document) + ","
	for _, edge := range []string{
		"Qdrant Retrieve.vectorStore->Answer questions.vectorStore",
		"Embeddings OpenAI2.embedding->Qdrant Retrieve.embedding",
		"Qdrant Tool.tool->AI Agent.tools",
		"Embeddings OpenAI1.embedding->Qdrant Tool.embedding",
		"Default Data Loader.document->Qdrant Insert.document",
		"Embeddings OpenAI.embedding->Qdrant Insert.embedding",
		// n8n feeds an insert store's items on its own main input; the
		// import moves that edge onto the store's Default Data Loader, as it
		// does for every insert store.
		"Manual.main->Default Data Loader.main",
	} {
		if !strings.Contains(edges, ","+edge+",") {
			t.Errorf("edges = %s, want %s among them", edges, edge)
		}
	}

	document := result.Document
	document.ID = "wf_qdrant"
	bindRAGCredentials(&document)
	if _, err := workflow.Compile(document, registry(t)); err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
}

func TestQdrantVectorStoreExportsBackToN8NsNode(t *testing.T) {
	t.Parallel()

	imported := importFixture(t, qdrantRAGFixture)
	exported, err := n8n.Export(imported.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	insert := exportedNode(t, exported.Document, "Qdrant Insert")
	if insert.Type != "@n8n/n8n-nodes-langchain.vectorStoreQdrant" {
		t.Fatalf("exported as %q, want n8n's Qdrant store", insert.Type)
	}
	collection, _ := insert.Parameters["qdrantCollection"].(map[string]any)
	if collection["__rl"] != true || collection["mode"] != "list" || collection["value"] != "handbook" {
		t.Errorf("collection = %#v, want n8n's resource locator back", insert.Parameters["qdrantCollection"])
	}
	if options, _ := insert.Parameters["options"].(map[string]any); options["contentPayloadKey"] != "text" || options["collectionConfig"] == nil {
		t.Errorf("insert options = %#v", insert.Parameters["options"])
	}
	retrieve := exportedNode(t, exported.Document, "Qdrant Retrieve")
	if retrieve.Parameters["mode"] != "retrieve" {
		t.Errorf("mode = %#v, want retrieve written out", retrieve.Parameters["mode"])
	}
	if options, _ := retrieve.Parameters["options"].(map[string]any); !strings.Contains(options["searchFilterJson"].(string), "metadata.team") {
		t.Errorf("retrieve options = %#v, want the filter back", retrieve.Parameters["options"])
	}
	slots := exported.Document.Connections["Qdrant Retrieve"]["ai_vectorStore"]
	if len(slots) != 1 || len(slots[0]) != 1 || slots[0][0].Node != "Answer questions" {
		t.Errorf("Qdrant Retrieve ai_vectorStore = %+v, want the Vector Store Tool", slots)
	}

	// A native Get Many goes out as n8n's load; an expression collection keeps
	// its expression.
	native := workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_native_qdrant", Name: "Native Qdrant",
		Nodes: []workflow.Node{
			{ID: "g", Name: "Search", Type: nodes.VectorStoreQdrantNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{
					"mode": "getMany", "prompt": "leave",
					"qdrantCollection": property.WriteLocator(property.Locator{Mode: "id", Value: map[string]any{"mode": "expression", "value": "{{ $json.collection }}"}}),
				}},
		},
		Settings: map[string]any{},
	}
	out, err := n8n.Export(native, registry(t))
	if err != nil {
		t.Fatalf("Export(native) error = %v", err)
	}
	search := exportedNode(t, out.Document, "Search")
	locator, _ := search.Parameters["qdrantCollection"].(map[string]any)
	if search.Parameters["mode"] != "load" || locator["value"] != "={{ $json.collection }}" {
		t.Errorf("native Get many exported as %#v, want load and the expression in n8n's dialect", search.Parameters)
	}
}

func TestQdrantImportNamesWhatItDoesNotCarryAndHoldsBackUpdateMode(t *testing.T) {
	t.Parallel()

	fixture := strings.Replace(qdrantRAGFixture, `"options": {}}},
    {"id": "e2"`, `"options": {"embeddingBatchSize": 50}, "useReranker": true}},
    {"id": "e2"`, 1)
	result := importFixture(t, fixture)
	named := map[string]bool{}
	reranker := ""
	for _, issue := range result.Unsupported {
		if issue.NodeName == "Qdrant Tool" {
			named[issue.Field] = true
			if issue.Field == "topology" {
				reranker = issue.Reason
			}
		}
	}
	// useReranker is carried (FEAT-gt1dor); with no reranker wired to the
	// store, the store's required Reranker port is what blocks the run.
	if !named["options.embeddingBatchSize"] || named["useReranker"] || !strings.Contains(reranker, `port "Reranker"`) {
		t.Errorf("issues = %#v, want the unknown option and the unconnected Reranker port named", result.Unsupported)
	}
	if store := nodeByName(result.Document, "Qdrant Tool"); store.Parameters["useReranker"] != true {
		t.Errorf("useReranker = %#v, want it carried", store.Parameters["useReranker"])
	}

	update := strings.Replace(qdrantRAGFixture, `"parameters": {"mode": "insert",`, `"parameters": {"mode": "update",`, 1)
	held := importFixture(t, update)
	if store := nodeByName(held.Document, "Qdrant Insert"); store.Type == nodes.VectorStoreQdrantNodeType {
		t.Fatalf("an update-mode store imported as the native store; it must stay a placeholder")
	}
}
