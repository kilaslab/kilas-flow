package nodes_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The steps after an n8n store read {{ $json.document.pageContent }} of one
// item for each document.
func TestGetManyGivesAnItemForEachDocument(t *testing.T) {
	t.Parallel()
	provider := newEmbeddingsServer(t, openAIShapedAnswer)
	store := &recordingVectorStore{matches: []nodes.VectorMatch{
		{ID: "1", Content: "Paid leave.", Metadata: map[string]any{"page": 3.0}, Distance: 0.25}, {ID: "2", Content: "Sick leave.", Distance: 0.5},
	}}
	search := func(results string) []workflow.Item {
		output, err := nodes.NewVectorStoreExecutor(store).WithEmbedder(nodes.NewEmbeddingsExecutor(provider.policy, availableVectorStub{})).
			Execute(context.Background(), vectorRequest(nodes.VectorStoreNodeType, map[string]any{
				"mode": "getMany", "collection": "docs", "resultsAs": results, "query": map[string]any{"mode": "expression", "value": "{{ $json.q }}"},
			}, nil), workflow.NodeInput{
				"main":      {{JSON: map[string]any{"q": "a"}, Paired: &workflow.PairedItem{SourceNodeID: "q", ItemIndex: 0}}, {JSON: map[string]any{"q": "b"}, Paired: &workflow.PairedItem{SourceNodeID: "q", ItemIndex: 1}}},
				"embedding": {qdrantEmbeddingsItem(provider.server.URL)},
			}, vectorTenantRequest(newQdrantCredentials("")))
		if err != nil {
			t.Fatal(err)
		}
		return output[0]
	}

	found := search(nodes.VectorResultsDocuments)
	if len(found) != 4 {
		t.Fatalf("%d items, want two documents for each of two questions", len(found))
	}
	if want := map[string]any{"document": map[string]any{"pageContent": "Paid leave.", "metadata": map[string]any{"page": 3.0}}, "score": 0.75, "id": "1"}; !reflect.DeepEqual(found[0].JSON, want) {
		t.Errorf("item = %v, want %v", found[0].JSON, want)
	}
	if found[3].Paired == nil || found[3].Paired.ItemIndex != 1 {
		t.Errorf("the last document is paired with %+v, want the second question", found[3].Paired)
	}

	if found = search(nodes.VectorResultsMatches); len(found) != 2 || len(found[0].JSON["matches"].([]any)) != 2 {
		t.Errorf("as matches = %v, want an item for each question with its two matches", found)
	}
}
