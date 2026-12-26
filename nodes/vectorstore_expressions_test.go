package nodes_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func embeddedTexts(provider *embeddingsServer) []any {
	var texts []any
	for _, call := range provider.recorded() {
		for _, key := range []string{"input", "texts"} {
			sent, _ := call.body[key].([]any)
			texts = append(texts, sent...)
		}
	}
	return texts
}

// The question of a search is what its expression says for the item. Every
// store embedded the expression's own source and answered with whatever lay
// closest to that.
func TestGetManySearchesForWhatTheQuerySaysOfEachItem(t *testing.T) {
	t.Parallel()
	items := []workflow.Item{{JSON: map[string]any{"q": "leave?"}}, {JSON: map[string]any{"q": "{{ 1 + 1 }}"}}}
	for name, search := range map[string]func(t *testing.T, provider *embeddingsServer, query any) (workflow.NodeOutput, error){
		"built-in": func(t *testing.T, provider *embeddingsServer, query any) (workflow.NodeOutput, error) {
			store := &recordingVectorStore{matches: []nodes.VectorMatch{{ID: "1", Content: "Paid leave."}}}
			return nodes.NewVectorStoreExecutor(store).WithEmbedder(nodes.NewEmbeddingsExecutor(provider.policy, availableVectorStub{})).
				Execute(context.Background(), vectorRequest(nodes.VectorStoreNodeType, map[string]any{"mode": "load", "collection": "docs", "query": query}, nil),
					workflow.NodeInput{"main": items, "embedding": {qdrantEmbeddingsItem(provider.server.URL)}}, vectorTenantRequest(newQdrantCredentials("")))
		},
		"Qdrant": func(t *testing.T, provider *embeddingsServer, query any) (workflow.NodeOutput, error) {
			fake := newFakeQdrant(t)
			policy := qdrantPolicy(t, fake.server.URL, provider.server.URL)
			return qdrantExecutor(policy).Execute(context.Background(), qdrantNode(map[string]any{"mode": "load", "prompt": query}),
				workflow.NodeInput{"main": items, "embedding": {qdrantEmbeddingsItem(provider.server.URL)}}, qdrantRequest(newQdrantCredentials(fake.server.URL)))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			provider := newEmbeddingsServer(t, openAIShapedAnswer)
			output, err := search(t, provider, map[string]any{"mode": "expression", "value": "About {{ $json.q }}"})
			if err != nil {
				t.Fatalf("Execute() = %v", err)
			}
			// What an item holds is text to look for, never read again.
			if texts, want := embeddedTexts(provider), []any{"About leave?", "About {{ 1 + 1 }}"}; !reflect.DeepEqual(texts, want) {
				t.Errorf("searched for %q, want %q", texts, want)
			}
			if len(output[0]) != 2 {
				t.Errorf("answered %d items, want one for each question", len(output[0]))
			}

			// A fixed question is the same for every item, and asked once.
			fixed := newEmbeddingsServer(t, openAIShapedAnswer)
			if output, err = search(t, fixed, "leave?"); err != nil || len(output[0]) != 1 || len(fixed.recorded()) != 1 {
				t.Errorf("a fixed question: %d items after %d calls, %v", len(output[0]), len(fixed.recorded()), err)
			}
		})
	}
}

// A store that is written to is one store, whatever the number of documents.
func TestAStoresOwnNameMayBeAnExpression(t *testing.T) {
	t.Parallel()
	provider := newEmbeddingsServer(t, openAIShapedAnswer)
	store := &recordingVectorStore{}
	output, err := nodes.NewVectorStoreExecutor(store).WithEmbedder(nodes.NewEmbeddingsExecutor(provider.policy, availableVectorStub{})).
		Execute(context.Background(), vectorRequest(nodes.VectorStoreNodeType, map[string]any{
			"mode": "insert", "collection": map[string]any{"mode": "expression", "value": "docs-{{ 'a' + 'b' }}"},
		}, nil), workflow.NodeInput{
			"document":  {{JSON: map[string]any{"pageContent": "one"}}, {JSON: map[string]any{"pageContent": "two"}}},
			"embedding": {qdrantEmbeddingsItem(provider.server.URL)},
		}, vectorTenantRequest(newQdrantCredentials("")))
	if err != nil {
		t.Fatalf("Execute() = %v", err)
	}
	if len(output[0]) != 2 || output[0][0].JSON["collection"] != "docs-ab" {
		t.Errorf("output = %+v, want two documents in docs-ab", output[0])
	}
}

// Documents of items that name different stores are not put into one of them.
func TestDocumentsForDifferentStoresAreRefused(t *testing.T) {
	t.Parallel()
	insert := func(names ...any) (*recordingVectorStore, error) {
		provider := newEmbeddingsServer(t, openAIShapedAnswer)
		store := &recordingVectorStore{}
		items := make([]workflow.Item, len(names))
		for index, name := range names {
			items[index].JSON = map[string]any{"customer": name, "q": index, "text": "a"}
		}
		_, err := nodes.NewVectorStoreExecutor(store).WithEmbedder(nodes.NewEmbeddingsExecutor(provider.policy, availableVectorStub{})).
			Execute(context.Background(), vectorRequest(nodes.VectorStoreNodeType, map[string]any{
				"mode": "insert", "collection": map[string]any{"mode": "expression", "value": "docs-{{ $json.customer }}"},
				// Left over from another mode, and not read in this one.
				"query": map[string]any{"mode": "expression", "value": "{{ $json.q }}"},
			}, nil), workflow.NodeInput{"main": items, "embedding": {qdrantEmbeddingsItem(provider.server.URL)}}, vectorTenantRequest(newQdrantCredentials("")))
		return store, err
	}
	if _, err := insert("a", "a"); err != nil {
		t.Errorf("one store: %v", err)
	}
	store, err := insert("a", "b")
	if err == nil || !strings.Contains(err.Error(), "collection") || len(store.inserted) != 0 {
		t.Errorf("two stores: %v with %d documents stored, want it refused", err, len(store.inserted))
	}
}

// A question goes to Cohere as a question on every store: some sent it as a
// document to be stored, which finds worse matches.
func TestEveryStoreEmbedsTheQuestionAsAQuestion(t *testing.T) {
	t.Parallel()
	provider := newEmbeddingsServer(t, cohereAnswer)
	descriptor := providerDescriptor(t, nodes.CohereEmbeddingsNodeType, nil, map[string]string{nodes.CohereCredentialType: "cred-1"})
	embedding := []workflow.Item{{JSON: map[string]any{"$ai": descriptor}}}
	cohere := engine.Credential{
		Name: "Cohere", Type: nodes.CohereCredentialType, AllowedDomains: []string{"127.0.0.1"},
		Fields: map[string]string{"apiKey": "k", "url": provider.server.URL},
	}

	fake := newFakeQdrant(t)
	resolver := newQdrantCredentials(fake.server.URL)
	resolver.byID["cred-1"] = cohere
	if _, err := qdrantExecutor(qdrantPolicy(t, fake.server.URL, provider.server.URL)).Execute(context.Background(),
		qdrantNode(map[string]any{"mode": "load", "prompt": "which one?"}), workflow.NodeInput{"embedding": embedding}, qdrantRequest(resolver)); err != nil {
		t.Fatalf("Qdrant: %v", err)
	}
	supa := newSupaStub(t, func(supaCall) (int, string) { return 200, `[]` })
	request := supaRequest(supa.URL, supaSecret)
	request.Credentials = eitherCredential{id: "cred-1", credential: cohere, others: request.Credentials}
	if _, err := supaExecutor(t, supa.URL, provider.server.URL).Execute(context.Background(), supaIR(map[string]any{
		"mode": "load", "tableName": supaTableLocator("docs"), "query": "which one?",
	}), workflow.NodeInput{"embedding": embedding}, request); err != nil {
		t.Fatalf("Supabase: %v", err)
	}
	calls := provider.recorded()
	if len(calls) != 2 || calls[0].body["input_type"] != "search_query" || calls[1].body["input_type"] != "search_query" {
		t.Errorf("calls = %+v, want two questions", calls)
	}
}

type eitherCredential struct {
	id         string
	credential engine.Credential
	others     engine.CredentialResolver
}

func (resolver eitherCredential) ResolveCredential(ctx context.Context, id string) (engine.Credential, error) {
	if id == resolver.id {
		return resolver.credential, nil
	}
	return resolver.others.ResolveCredential(ctx, id)
}
