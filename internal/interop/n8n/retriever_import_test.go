package n8n_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// qaRetrieverFixture is the shape n8n's question-and-answer templates share: a
// chat trigger feeds a Question and Answer Chain, which has a chat model and a
// Vector Store Retriever; the retriever reads a store saved in retrieve mode,
// and the store has its embeddings. STORE_NODE and RETRIEVER_PARAMETERS are
// filled in per test.
const qaRetrieverFixture = `{
  "name": "Ask the handbook",
  "nodes": [
    {"id": "t", "name": "When chat message received", "type": "@n8n/n8n-nodes-langchain.chatTrigger", "typeVersion": 1.1, "position": [0, 0],
     "webhookId": "5f0c2a8e-1111-4b7e-9d0a-0d6c2f1e9a01", "parameters": {"options": {}}},
    {"id": "q", "name": "Question and Answer Chain", "type": "@n8n/n8n-nodes-langchain.chainRetrievalQa", "typeVersion": 1.4, "position": [220, 0],
     "parameters": {"options": {}}},
    {"id": "c", "name": "OpenAI Chat Model", "type": "@n8n/n8n-nodes-langchain.lmChatOpenAi", "typeVersion": 1.1, "position": [200, 200], "parameters": {"options": {}}},
    {"id": "r", "name": "Vector Store Retriever", "type": "@n8n/n8n-nodes-langchain.retrieverVectorStore", "typeVersion": 1, "position": [400, 200],
     "parameters": RETRIEVER_PARAMETERS},
    STORE_NODE,
    {"id": "e", "name": "Embeddings OpenAI", "type": "@n8n/n8n-nodes-langchain.embeddingsOpenAi", "typeVersion": 1.2, "position": [400, 600], "parameters": {"options": {}}}
  ],
  "connections": {
    "When chat message received": {"main": [[{"node": "Question and Answer Chain", "type": "main", "index": 0}]]},
    "OpenAI Chat Model": {"ai_languageModel": [[{"node": "Question and Answer Chain", "type": "ai_languageModel", "index": 0}]]},
    "Vector Store Retriever": {"ai_retriever": [[{"node": "Question and Answer Chain", "type": "ai_retriever", "index": 0}]]},
    "Store": {"ai_vectorStore": [[{"node": "Vector Store Retriever", "type": "ai_vectorStore", "index": 0}]]},
    "Embeddings OpenAI": {"ai_embedding": [[{"node": "Store", "type": "ai_embedding", "index": 0}]]}
  }
}`

// qaRetrieverStores are the stores the templates put under the retriever, each
// saved with no mode, which n8n reads as retrieve.
var qaRetrieverStores = []struct {
	name, node, kilasType string
}{
	{"simple", `{"id": "s", "name": "Store", "type": "@n8n/n8n-nodes-langchain.vectorStoreInMemory", "typeVersion": 1.1, "position": [400, 400],
     "parameters": {"memoryKey": "handbook"}}`, nodes.VectorStoreNodeType},
	{"pgvector", `{"id": "s", "name": "Store", "type": "@n8n/n8n-nodes-langchain.vectorStorePGVector", "typeVersion": 1, "position": [400, 400],
     "parameters": {"options": {}}}`, nodes.VectorStorePGVectorNodeType},
	{"qdrant", `{"id": "s", "name": "Store", "type": "@n8n/n8n-nodes-langchain.vectorStoreQdrant", "typeVersion": 1.1, "position": [400, 400],
     "parameters": {"qdrantCollection": {"__rl": true, "mode": "list", "value": "handbook"}, "options": {}}}`, nodes.VectorStoreQdrantNodeType},
}

func qaRetrieverWorkflow(store, retrieverParameters string) string {
	return strings.NewReplacer("STORE_NODE", store, "RETRIEVER_PARAMETERS", retrieverParameters).Replace(qaRetrieverFixture)
}

func TestQAChainWithAVectorStoreRetrieverImportsWhole(t *testing.T) {
	t.Parallel()

	for _, store := range qaRetrieverStores {
		t.Run(store.name, func(t *testing.T) {
			t.Parallel()

			result := importFixture(t, qaRetrieverWorkflow(store.node, `{"topK": 6}`))
			for name, want := range map[string]string{
				"Question and Answer Chain": n8n.ChainRetrievalQaType,
				"Vector Store Retriever":    nodes.RetrieverVectorStoreNodeType,
				"Store":                     store.kilasType,
				"Embeddings OpenAI":         nodes.EmbeddingsNodeType,
			} {
				if got := nodeByName(result.Document, name).Type; got != want {
					t.Errorf("%s imported as %q, want %q", name, got, want)
				}
			}
			if retriever := nodeByName(result.Document, "Vector Store Retriever"); retriever.Parameters["topK"] != float64(6) {
				t.Errorf("retriever parameters = %#v, want topK 6 carried", retriever.Parameters)
			}
			if mode := nodeByName(result.Document, "Store").Parameters["mode"]; mode != nodes.VectorModeRetrieve {
				t.Errorf("store mode = %#v, want retrieve: the store feeds the retriever", mode)
			}
			for _, issue := range result.Unsupported {
				if strings.Contains(issue.Reason, "held back") {
					t.Errorf("an edge was held back: %s", issue.Reason)
				}
				if issue.Severity == n8n.SeverityBlocking && issue.Field != "credentials" {
					t.Errorf("blocking issue on %s: %s", issue.NodeName, issue.Reason)
				}
			}
			edges := "," + edgesOf(result.Document) + ","
			for _, edge := range []string{
				"When chat message received.main->Question and Answer Chain.main",
				"OpenAI Chat Model.model->Question and Answer Chain.model",
				"Vector Store Retriever.retriever->Question and Answer Chain.retriever",
				"Store.vectorStore->Vector Store Retriever.vectorStore",
				"Embeddings OpenAI.embedding->Store.embedding",
			} {
				if !strings.Contains(edges, ","+edge+",") {
					t.Errorf("edges = %s, want %s among them", edges, edge)
				}
			}

			document := result.Document
			document.ID = "wf_qa_retriever"
			bindRAGCredentials(&document)
			if _, err := workflow.Compile(document, registry(t)); err != nil {
				t.Fatalf("Compile() error = %v", err)
			}
		})
	}
}

func TestVectorStoreRetrieverImportReportsALimitItCannotUse(t *testing.T) {
	t.Parallel()

	store := qaRetrieverStores[0].node
	defaulted := importFixture(t, qaRetrieverWorkflow(store, `{}`))
	if retriever := nodeByName(defaulted.Document, "Vector Store Retriever"); retriever.Parameters["topK"] != float64(nodes.DefaultVectorTopK) {
		t.Errorf("no topK imported as %#v, want n8n's default %d", retriever.Parameters["topK"], nodes.DefaultVectorTopK)
	}
	for _, issue := range defaulted.Unsupported {
		if issue.Field == "topK" {
			t.Errorf("an absent topK was reported: %+v", issue)
		}
	}

	for _, topK := range []string{"2.5", "0", "-1", "101", `"={{ $json.k }}"`} {
		result := importFixture(t, qaRetrieverWorkflow(store, `{"topK": `+topK+`}`))
		if retriever := nodeByName(result.Document, "Vector Store Retriever"); retriever.Parameters["topK"] != float64(nodes.DefaultVectorTopK) {
			t.Errorf("topK %s imported as %#v, want the default %d rather than a clamp", topK, retriever.Parameters["topK"], nodes.DefaultVectorTopK)
		}
		reported := false
		for _, issue := range result.Unsupported {
			if issue.NodeName == "Vector Store Retriever" && issue.Field == "topK" && issue.Severity == n8n.SeverityLossy &&
				strings.Contains(issue.Reason, "retriever") {
				reported = true
			}
		}
		if !reported {
			t.Errorf("topK %s: issues = %+v, want a lossy note naming topK", topK, result.Unsupported)
		}
	}
}

// TestQAChainRetrieverShapesThatCannotRunAreReported: a shape this server does
// not run arrives visibly broken, never as a graph that runs differently.
func TestQAChainRetrieverShapesThatCannotRunAreReported(t *testing.T) {
	t.Parallel()

	store := qaRetrieverStores[0].node

	// Another retriever type is a placeholder, still wired to the chain, so
	// the chain is blocked by it instead of answering without documents.
	multiQuery := strings.Replace(qaRetrieverWorkflow(store, `{}`),
		`"type": "@n8n/n8n-nodes-langchain.retrieverVectorStore"`, `"type": "@n8n/n8n-nodes-langchain.retrieverMultiQuery"`, 1)
	result := importFixture(t, multiQuery)
	if got := nodeByName(result.Document, "Vector Store Retriever").Type; got != n8n.UnsupportedNodeType {
		t.Errorf("a multi-query retriever imported as %q, want the placeholder", got)
	}
	if !strings.Contains(","+edgesOf(result.Document)+",", "->Question and Answer Chain.retriever,") {
		t.Errorf("edges = %s, want the placeholder still on the chain's retriever port", edgesOf(result.Document))
	}
	if !hasBlockingIssueOn(result.Unsupported, "Vector Store Retriever") {
		t.Errorf("issues = %+v, want the placeholder reported as blocking", result.Unsupported)
	}

	// A store in insert mode has no retriever-facing output: the edge is held
	// back and named, and the retriever is left without its required store.
	insert := strings.Replace(qaRetrieverWorkflow(store, `{}`), `"parameters": {"memoryKey": "handbook"}`, `"parameters": {"mode": "insert", "memoryKey": "handbook"}`, 1)
	result = importFixture(t, insert)
	if !hasHeldBack(result.Unsupported, "ai_vectorStore", "Vector Store Retriever") {
		t.Errorf("issues = %+v, want the insert store's ai_vectorStore edge held back and named", result.Unsupported)
	}

	// A retriever wired to a node with no retriever port is held back and
	// named rather than attached somewhere else.
	toAgent := strings.NewReplacer(
		`{"id": "q", "name": "Question and Answer Chain", "type": "@n8n/n8n-nodes-langchain.chainRetrievalQa", "typeVersion": 1.4, "position": [220, 0],
     "parameters": {"options": {}}}`,
		`{"id": "q", "name": "Question and Answer Chain", "type": "@n8n/n8n-nodes-langchain.agent", "typeVersion": 1.7, "position": [220, 0],
     "parameters": {"promptType": "define", "text": "hi"}}`,
	).Replace(qaRetrieverWorkflow(store, `{}`))
	result = importFixture(t, toAgent)
	if got := nodeByName(result.Document, "Question and Answer Chain").Type; got != "kilasflow.agent" {
		t.Fatalf("the stand-in agent imported as %q", got)
	}
	if !hasHeldBack(result.Unsupported, "ai_retriever", "Question and Answer Chain") {
		t.Errorf("issues = %+v, want the ai_retriever edge into the agent held back and named", result.Unsupported)
	}
}

func hasBlockingIssueOn(issues []n8n.Unsupported, nodeName string) bool {
	for _, issue := range issues {
		if issue.NodeName == nodeName && issue.Severity == n8n.SeverityBlocking {
			return true
		}
	}
	return false
}

func hasHeldBack(issues []n8n.Unsupported, kind, target string) bool {
	for _, issue := range issues {
		if strings.Contains(issue.Reason, "held back") && strings.Contains(issue.Reason, `"`+kind+`"`) &&
			strings.Contains(issue.Reason, `"`+target+`"`) {
			return true
		}
	}
	return false
}

// TestQAChainWithAVectorStoreRetrieverRoundTrips exports the imported cluster
// back to n8n and imports that again: the retriever goes out as
// retrieverVectorStore version 1 with its limit, both of its edges go with it,
// and the second import is the first one.
func TestQAChainWithAVectorStoreRetrieverRoundTrips(t *testing.T) {
	t.Parallel()

	imported := importFixture(t, qaRetrieverWorkflow(qaRetrieverStores[1].node, `{"topK": 6}`))
	exported, err := n8n.Export(imported.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	byName := map[string]n8n.Node{}
	for _, exportedNode := range exported.Document.Nodes {
		byName[exportedNode.Name] = exportedNode
	}
	retriever := byName["Vector Store Retriever"]
	if retriever.Type != "@n8n/n8n-nodes-langchain.retrieverVectorStore" || retriever.TypeVersion != 1 {
		t.Fatalf("retriever exported as %s@%v, want retrieverVectorStore at version 1", retriever.Type, retriever.TypeVersion)
	}
	if retriever.Parameters["topK"] != float64(6) || len(retriever.Parameters) != 1 {
		t.Errorf("retriever parameters = %#v, want only topK 6", retriever.Parameters)
	}
	if chain := byName["Question and Answer Chain"]; chain.Type != "@n8n/n8n-nodes-langchain.chainRetrievalQa" {
		t.Errorf("chain exported as %s", chain.Type)
	}
	for source, want := range map[string]struct{ kind, target string }{
		"Store":                  {"ai_vectorStore", "Vector Store Retriever"},
		"Vector Store Retriever": {"ai_retriever", "Question and Answer Chain"},
	} {
		slots := exported.Document.Connections[source][want.kind]
		if len(slots) != 1 || len(slots[0]) != 1 || slots[0][0].Node != want.target || slots[0][0].Type != want.kind {
			t.Errorf("%s %s = %+v, want one edge to %s", source, want.kind, slots, want.target)
		}
	}
	for _, lossy := range exported.Lossy {
		if lossy.NodeName == "Vector Store Retriever" {
			t.Errorf("the retriever lost something on export: %+v", lossy)
		}
	}

	payload, err := json.Marshal(exported.Document)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	again := importFixture(t, string(payload))
	if edgesOf(again.Document) != edgesOf(imported.Document) {
		t.Errorf("edges after the round trip = %s, want %s", edgesOf(again.Document), edgesOf(imported.Document))
	}
	for _, name := range []string{"Question and Answer Chain", "Vector Store Retriever", "Store", "Embeddings OpenAI"} {
		first, second := nodeByName(imported.Document, name), nodeByName(again.Document, name)
		if first.Type != second.Type {
			t.Errorf("%s came back as %s, want %s", name, second.Type, first.Type)
		}
	}
	if topK := nodeByName(again.Document, "Vector Store Retriever").Parameters["topK"]; topK != float64(6) {
		t.Errorf("topK after the round trip = %#v, want 6", topK)
	}
}
