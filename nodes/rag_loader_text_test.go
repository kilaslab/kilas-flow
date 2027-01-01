package nodes_test

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func loaderExpression(template string) map[string]any {
	return map[string]any{"mode": "expression", "value": template}
}

func loadDocuments(parameters map[string]any, items ...map[string]any) ([]workflow.Item, error) {
	input := make([]workflow.Item, 0, len(items))
	for _, fields := range items {
		input = append(input, workflow.Item{JSON: fields})
	}
	output, err := nodes.ExecuteDocumentLoaderForTest(context.Background(), workflow.IRNode{
		ID: "load", Name: "Loader", Type: nodes.DocumentLoaderNodeType, TypeVersion: workflow.V(1), Parameters: parameters,
	}, workflow.NodeInput{"main": input}, engine.Request{})
	if err != nil {
		return nil, err
	}
	return output[0], nil
}

func TestDocumentLoaderEvaluatesItsTextForEachItem(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		text any
		want []string
	}{
		"expression": {loaderExpression("Title: {{ $json.title }}"), []string{"Title: One", "Title: Two"}},
		"object":     {loaderExpression("{{ $json.body }}"), []string{`{"html":"<b>1 & 2</b>"}`, `["a","b"]`}},
		"number":     {loaderExpression("{{ $json.count }}"), []string{"0", "12"}},
		// What n8n's default mode imports as: every field, not only text.
		"whole item": {loaderExpression("{{ $json }}"), []string{
			`{"body":{"html":"<b>1 & 2</b>"},"count":0,"text":"first","title":"One"}`,
			`{"body":["a","b"],"count":12,"text":"second","title":"Two"}`,
		}},
		"fixed":            {"always this", []string{"always this", "always this"}},
		"unset":            {nil, []string{"first", "second"}},
		"blank":            {" ", []string{"first", "second"}},
		"blank expression": {loaderExpression(""), []string{"first", "second"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			documents, err := loadDocuments(map[string]any{"text": test.text},
				map[string]any{"title": "One", "text": "first", "count": 0.0, "body": map[string]any{"html": "<b>1 & 2</b>"}},
				map[string]any{"title": "Two", "text": "second", "count": 12.0, "body": []any{"a", "b"}},
			)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, document := range documents {
				got = append(got, document.JSON["pageContent"].(string))
			}
			if !slices.Equal(got, test.want) {
				t.Errorf("documents = %q, want %q", got, test.want)
			}
		})
	}
}

func TestDocumentLoaderNamesTheItemWhoseTextIsEmpty(t *testing.T) {
	t.Parallel()
	// The second item has a text field, which is not what the node was told to read.
	_, err := loadDocuments(map[string]any{"text": loaderExpression("{{ $json.body }}")},
		map[string]any{"body": "here"}, map[string]any{"text": "elsewhere"})
	if err == nil || !strings.Contains(err.Error(), "item 2 carries no text") {
		t.Errorf("error = %v, want the second item named", err)
	}
	// Under continue-on-error each item is run alone, and is still named by
	// where it stands.
	_, err = nodes.ExecuteDocumentLoaderForTest(context.Background(), workflow.IRNode{
		ID: "load", Name: "Loader", Type: nodes.DocumentLoaderNodeType, TypeVersion: workflow.V(1),
	}, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, engine.Request{ItemOffset: 2})
	if err == nil || !strings.Contains(err.Error(), "item 3 carries no text") {
		t.Errorf("error = %v, want the third item named", err)
	}
}

func TestDocumentLoaderAddsItsMetadataToTheItems(t *testing.T) {
	t.Parallel()
	shared := map[string]any{"source": "item", "kept": true}
	documents, err := loadDocuments(map[string]any{
		"metadata": map[string]any{"values": []any{
			map[string]any{"name": "source", "value": loaderExpression("{{ $json.url }}")},
			map[string]any{"name": "page", "value": loaderExpression("{{ $json.page }}")},
			map[string]any{"name": "missing", "value": loaderExpression("{{ $json.nowhere }}")},
			map[string]any{"name": "", "value": ""},
		}},
		// n8n's own parameters stay on an imported node, and nothing reads them.
		"options": map[string]any{"pointers": loaderExpression("{{ nope( }}")},
	}, map[string]any{"text": "hello", "url": "https://example.com", "page": 3.0, "id": "file-1", "metadata": shared})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"source": "https://example.com", "page": 3.0, "kept": true, "id": "file-1"}
	if got := documents[0].JSON["metadata"]; !reflect.DeepEqual(got, want) {
		t.Errorf("metadata = %#v, want %#v", got, want)
	}
	if shared["source"] != "item" {
		t.Errorf("the item's own metadata changed: %#v", shared)
	}
	if _, err := loadDocuments(map[string]any{"metadata": map[string]any{"values": []any{map[string]any{"value": "x"}}}}, map[string]any{"text": "hello"}); err == nil || !strings.Contains(err.Error(), "no name") {
		t.Errorf("a row without a name: error = %v", err)
	}
}

// n8n's insert shape: the items arrive on the store, and the loader hanging off
// it computes the text and the metadata of each.
const loaderInsertTemplate = `{"name":"Ingest","nodes":[
  {"id":"m","name":"Start","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
  {"id":"o","name":"Split Out","type":"n8n-nodes-base.splitOut","typeVersion":1,"position":[200,0],"parameters":{"fieldToSplitOut":"pages","options":{}}},
  {"id":"s","name":"store","type":"@n8n/n8n-nodes-langchain.vectorStoreInMemory","typeVersion":1.1,"position":[400,0],
   "parameters":{"mode":"insert","memoryKey":{"__rl":true,"mode":"list","value":"handbook"}}},
  {"id":"e","name":"Embeddings","type":"@n8n/n8n-nodes-langchain.embeddingsOpenAi","typeVersion":1.2,"position":[300,200],"parameters":{"model":"text-embedding-3-small","options":{}}},
  {"id":"l","name":"Default Data Loader","type":"@n8n/n8n-nodes-langchain.documentDefaultDataLoader","typeVersion":1,"position":[500,200],
   "parameters":{"jsonMode":"expressionData","jsonData":"={{ $json.body.text }}","options":{"metadata":{"metadataValues":[
     {"name":"source","value":"={{ $json.url }}"},{"name":"batch","value":"={{ $('Start').item.json.batch }}"}]}}}}
],"connections":{
  "Start":{"main":[[{"node":"Split Out","type":"main","index":0}]]},
  "Split Out":{"main":[[{"node":"store","type":"main","index":0}]]},
  "Embeddings":{"ai_embedding":[[{"node":"store","type":"ai_embedding","index":0}]]},
  "Default Data Loader":{"ai_document":[[{"node":"store","type":"ai_document","index":0}]]}
}}`

// Started by hand, and from the trigger a request or a schedule names, which
// has to reach the store through its loader.
func TestAnImportedInsertStoresTheLoadersTextAndMetadata(t *testing.T) {
	t.Parallel()
	const manual = `"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}`
	const webhook = `"n8n-nodes-base.webhook","typeVersion":2,"position":[0,0],"parameters":{"path":"ingest","httpMethod":"POST","options":{}}`
	t.Run("by hand", func(t *testing.T) { storesImportedInsert(t, loaderInsertTemplate, "") })
	t.Run("from its webhook", func(t *testing.T) {
		storesImportedInsert(t, strings.Replace(loaderInsertTemplate, manual, webhook, 1), nodes.WebhookNodeType)
	})
}

func storesImportedInsert(t *testing.T, template, trigger string) {
	t.Helper()
	imported, err := n8n.Import([]byte(template), answerToolRegistry(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, issue := range imported.Unsupported {
		if issue.NodeName == "Default Data Loader" {
			t.Errorf("the loader was reported: %+v", issue)
		}
	}
	provider := newRAGProvider(t)
	document := imported.Document
	document.ID = "wf_import_insert"
	named := ""
	for index, candidate := range document.Nodes {
		if candidate.Type == trigger {
			named = candidate.ID
		}
		if candidate.Type == nodes.EmbeddingsNodeType {
			document.Nodes[index].Parameters["baseUrl"] = provider.server.URL
			document.Nodes[index].Credentials = map[string]string{"httpBearerAuth": "cred-key"}
		}
	}
	store, _, _ := openVectorSQLite(t, t.TempDir()+"/kilasflow.db", "")
	if (trigger == "") != (named == "") {
		t.Fatalf("the import has no %s", trigger)
	}
	input := map[string]any{
		"batch": "december",
		"pages": []any{
			map[string]any{"url": "https://example.com/leave", "body": map[string]any{"text": "Paid leave is 20 days."}},
			map[string]any{"url": "https://example.com/parking", "body": map[string]any{"text": "Parking is free."}},
		},
	}
	if named == "" {
		if _, err := runRAG(t, store, provider, engine.ExecutionContext{ID: "exec-insert", TenantID: "tenant-rag"}, document, input); err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	} else {
		startedBy(t, store, provider, named, input, document)
	}
	for query, want := range map[string]struct{ content, source string }{
		"leave":   {"Paid leave is 20 days.", "https://example.com/leave"},
		"parking": {"Parking is free.", "https://example.com/parking"},
	} {
		matches, err := store.Search(context.Background(), "tenant-rag", "handbook", ragEmbedding(query), 5, nil)
		if err != nil || len(matches) != 2 {
			t.Fatalf("Search(%s) = %d matches, %v, want both documents", query, len(matches), err)
		}
		if matches[0].Content != want.content || matches[0].Metadata["source"] != want.source || matches[0].Metadata["batch"] != "december" {
			t.Errorf("Search(%s) = %q with %#v, want %+v", query, matches[0].Content, matches[0].Metadata, want)
		}
	}
}
