package nodes_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// A filter that lacks the item's value would match everybody's documents, and a name that
// lacks a part is everybody's. Both fail for the item, in an agent's store and in Get many.
func TestASearchThatLacksAValueIsNotMade(t *testing.T) {
	t.Parallel()
	const filter, place = "the expression in Metadata filter", "the expression in Collection came to nothing"
	for name, test := range map[string]struct {
		key   string
		value any
		want  string // the error, or else what was searched
	}{
		"an object":               {"metadataFilter", asExpression("{{ { customer: $json.tenant } }}"), filter},
		"an object, or undefined": {"metadataFilter", asExpression("{{ { customer: $json.tenant || undefined } }}"), filter},
		"one of two members":      {"metadataFilter", asExpression("{{ { kind: 'faq', customer: $json.tenant } }}"), filter},
		"an object as text":       {"metadataFilter", asExpression("{{ JSON.stringify({ kind: 'faq', customer: $json.tenant }) }}"), filter},
		"JSON":                    {"metadataFilter", asExpression(`{"customer": "{{ $json.tenant }}"}`), filter},
		"JSON without quotes":     {"metadataFilter", asExpression(`{"customer": {{ JSON.stringify($json.tenant) }}}`), filter},
		"JSON, a part of a value": {"metadataFilter", asExpression(`{"customer": "c-{{ $json.tenant }}"}`), filter},
		"a field of an object":    {"metadataFilter", map[string]any{"kind": "faq", "customer": asExpression("{{ $json.tenant }}")}, filter},
		"an empty object":         {"metadataFilter", asExpression("{{ $json.nobody }}"), filter},
		"an object with a null":   {"metadataFilter", asExpression("{{ $json.unset }}"), filter},
		"an object that is gone":  {"metadataFilter", asExpression("{{ { region: $json.region, ...$json.filter } }}"), filter},
		"empty as JSON":           {"metadataFilter", asExpression("{{ JSON.stringify($json.nobody) }}"), filter},
		"no JSON":                 {"metadataFilter", asExpression(`{"customer": "{{ $json.quote }}"}`), "metadataFilter must be a JSON object"},

		"one of two parts": {"collection", asExpression("docs-{{ $json.region }}-{{ $json.tenant }}"), place},
		"made lower case":  {"collection", asExpression("{{ ('docs-' + $json.region + $json.tenant).toLowerCase() }}"), place},
		"nothing of it":    {"collection", asExpression("docs-{{ $json.tenant || '' }}"), place},
		"two texts":        {"collection", asExpression("{{ 'docs-' + $json.tenant }}"), place},
		"backticks":        {"collection", asExpression("{{ `docs-${$json.tenant}` }}"), place},

		"empty as written":           {"metadataFilter", "{}", "docs {}"},
		"an empty object as written": {"metadataFilter", map[string]any{}, "docs {}"},
		"empty beside an expression": {"metadataFilter", asExpression(`{"region": "{{ $json.region }}", "any": []}`), `docs {"any":[],"region":"eu"}`},
		"a part for some items":      {"collection", asExpression("docs{{ $json.region }}{{ $json.draft ? '-draft' : '' }}"), "docseu null"},
		"something else instead":     {"collection", asExpression("{{ 'docs-' + ($json.tenant || 'none') }}"), "docs-none null"},
		"nothing instead":            {"collection", asExpression("docs-{{ $json.region }}{{ $json.lang || '' }}"), "docs-eu null"},
		"nothing instead, in one":    {"collection", asExpression("{{ 'docs-' + $json.region + ($json.lang ?? '') }}"), "docs-eu null"},
		"nothing instead, by $if":    {"collection", asExpression("docs-{{ $json.region }}{{ $if($json.lang, '-' + $json.lang, '') }}"), "docs-eu null"},
		"only for some items":        {"collection", asExpression("docs{{ $json.draft ? '-draft' : '' }}"), "docs null"},
		"a choice by a text":         {"collection", asExpression("{{ String($json.plan) === 'pro' ? 'docs-pro' : 'docs-free' }}"), "docs-free null"},
		"a filter for some items":    {"metadataFilter", asExpression("{{ $json.lang ? { lang: $json.lang } : {} }}"), "docs {}"},
		"a null as written":          {"metadataFilter", asExpression("{{ { region: $json.region, deletedAt: null } }}"), `docs {"deletedAt":null,"region":"eu"}`},
		"a null as written, JSON":    {"metadataFilter", asExpression(`{"region": "{{ $json.region }}", "deletedAt": null}`), `docs {"deletedAt":null,"region":"eu"}`},
		"an empty list of the item":  {"metadataFilter", asExpression("{{ { region: $json.region, tags: $json.tags } }}"), `docs {"region":"eu","tags":[]}`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			provider, store := newEmbeddingsServer(t, openAIShapedAnswer), &searchLog{}
			item := map[string]any{"region": "eu", "nobody": map[string]any{}, "unset": map[string]any{"customer": nil}, "quote": `a"b`, "tags": []any{}}
			embeddings := workflow.Node{
				ID: "embeddings", Name: "Embeddings", Type: nodes.EmbeddingsNodeType,
				Parameters:  map[string]any{"mode": "cluster", "model": "m", "baseUrl": provider.server.URL},
				Credentials: map[string]string{"httpBearerAuth": "cred-key"},
			}
			parameters := func(mode string) map[string]any {
				written := map[string]any{"mode": mode, "collection": "docs", "toolName": "documents", "toolDescription": "d", "query": "leave"}
				written[test.key] = test.value
				return written
			}
			agent := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).items(item).model("model", "gpt-test", callsFirstTool(t)).
				attach(workflow.Node{ID: "store", Name: "Documents", Type: nodes.VectorStoreNodeType, Parameters: parameters("retrieve-as-tool")}, workflow.ConnectionTool, "tool", "tools").
				attachTo("store", embeddings, workflow.ConnectionEmbedding, "embedding", "embedding")
			step := newAgentGraph(nodes.VectorStoreNodeType, parameters("getMany")).items(item).
				attach(embeddings, workflow.ConnectionEmbedding, "embedding", "embedding")
			for kind, graph := range map[string]*agentGraph{"agent": agent, "step": step} {
				store.asked = nil
				graph.options = []nodes.ExecutorOption{nodes.WithVectorStore(store)}
				run := graph.run(t)
				if strings.HasPrefix(test.want, "docs") {
					if run.err != nil || len(store.asked) != 1 || strings.Replace(strings.TrimPrefix(store.asked[0], "tenant-a/"), "top 4 ", "", 1) != test.want {
						t.Errorf("%s: searched %q, %v, want %q", kind, store.asked, run.err, test.want)
					}
				} else if run.err == nil || !strings.Contains(run.err.Error(), test.want) || len(store.asked) != 0 {
					t.Errorf("%s: searched %q, error %v, want %q", kind, store.asked, run.err, test.want)
				}
			}
		})
	}
}

// loads is a workflow that a data loader fills a store in, with the embeddings at address.
func loads(store workflow.Node, address any, rows ...any) *agentGraph {
	graph := newAgentGraph(nodes.DocumentLoaderNodeType, map[string]any{}).items(rows...)
	graph.document.Nodes = append(graph.document.Nodes, store)
	graph.document.Connections = append(graph.document.Connections, workflow.Connection{
		ID: "c-document", Kind: workflow.ConnectionDocument,
		Source: workflow.Endpoint{NodeID: "agent", Port: "document"}, Target: workflow.Endpoint{NodeID: store.ID, Port: "document"},
	})
	return graph.attachTo(store.ID, workflow.Node{
		ID: "embeddings", Name: "Embeddings", Type: nodes.EmbeddingsNodeType,
		Parameters:  map[string]any{"mode": "cluster", "model": "m", "baseUrl": address},
		Credentials: map[string]string{"httpBearerAuth": "cred-key"},
	}, workflow.ConnectionEmbedding, "embedding", "embedding")
}

// The texts of a run go to one embeddings service, so its items have to name the same one.
func TestDocumentsGoToTheEmbeddingsTheirItemsName(t *testing.T) {
	t.Parallel()
	first, second := newEmbeddingsServer(t, openAIShapedAnswer), newEmbeddingsServer(t, openAIShapedAnswer)
	pinecone := workflow.Node{ID: "store", Name: "Documents", Type: nodes.VectorStorePineconeNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"mode": "insert", "pineconeIndex": "docs"}, Credentials: map[string]string{nodes.PineconeCredentialType: "cred-key"}}
	internal := workflow.Node{ID: "store", Name: "Documents", Type: nodes.VectorStoreNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"mode": "insert", "collection": "docs"}}
	for name, node := range map[string]workflow.Node{"Vector Store": internal, "Pinecone": pinecone} {
		store := &recordingVectorStore{}
		graph := loads(node, asExpression("{{ $json.llm }}"), map[string]any{"text": "one", "llm": first.server.URL}, map[string]any{"text": "two", "llm": second.server.URL})
		graph.options = []nodes.ExecutorOption{nodes.WithVectorStore(store)}
		if run := graph.run(t); run.err == nil || !strings.Contains(run.err.Error(), `the items name different settings in "Embeddings"`) {
			t.Errorf("%s: error = %v", name, run.err)
		}
		if sent := append(embeddedTexts(first), embeddedTexts(second)...); len(sent) != 0 || len(store.inserted) != 0 {
			t.Errorf("%s: sent %q and stored %d documents", name, sent, len(store.inserted))
		}
	}
	store := &recordingVectorStore{}
	graph := loads(internal, asExpression("{{ $json.llm }}"), map[string]any{"text": "one", "llm": second.server.URL}, map[string]any{"text": "two", "llm": second.server.URL})
	graph.options = []nodes.ExecutorOption{nodes.WithVectorStore(store)}
	if run := graph.run(t); run.err != nil || len(embeddedTexts(second)) != 2 || len(store.inserted) != 2 {
		t.Errorf("one service: %v, sent %q", run.err, embeddedTexts(second))
	}
}

// A store that is run alone reads the item its loader was handed, as in the whole workflow.
// Where that is not known, the step says what to do.
func TestAStoreThatRunsAloneReadsTheItemItsLoaderRead(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		collection, address any
	}{
		"its own field":             {asExpression("docs-{{ $json.tenant || 'everyone' }}"), nil},
		"a field of its embeddings": {"docs-acme", asExpression("{{ $json.llm }}")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			provider, store := newEmbeddingsServer(t, openAIShapedAnswer), &recordingVectorStore{}
			if test.address == nil {
				test.address = provider.server.URL
			}
			graph := loads(workflow.Node{ID: "store", Name: "Documents", Type: nodes.VectorStoreNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"mode": "insert", "collection": test.collection},
			}, test.address, map[string]any{"text": "one", "tenant": "acme", "llm": provider.server.URL})
			graph.options = []nodes.ExecutorOption{nodes.WithVectorStore(store)}
			whole := graph.run(t)
			if whole.err != nil {
				t.Fatal(whole.err)
			}
			reused := map[string]workflow.NodeOutput{}
			for _, run := range whole.result.NodeRuns {
				if run.NodeID != "store" {
					reused[run.NodeID] = run.Output
				}
			}
			catalog := aiRegistry(t)
			if err := nodes.RegisterVectorNodes(catalog, ""); err != nil {
				t.Fatal(err)
			}
			executors := engine.NewRegistry()
			if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), ai.NewLoopRuntime(), nil, nil,
				append([]nodes.ExecutorOption{nodes.WithNodeCatalog(catalog)}, graph.options...)...); err != nil {
				t.Fatal(err)
			}
			alone := func() (engine.Result, error) {
				ir, err := workflow.Compile(graph.document, catalog)
				if err != nil {
					t.Fatal(err)
				}
				return engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{
					Input: workflow.Item{JSON: map[string]any{}}, Credentials: bearerResolver(),
					Execution: engine.ExecutionContext{ID: "exec_2", TenantID: "tenant-a", WorkflowID: graph.document.ID},
					Partial:   &engine.Partial{DestinationNodeID: "store", Reused: reused},
				})
			}
			result, err := alone()
			if err != nil || result.Output["store"][0][0].JSON["collection"] != "docs-acme" {
				stored, _ := json.Marshal(result.Output["store"])
				t.Errorf("alone: %s, %v", stored, err)
			}

			inserted := len(store.inserted)
			for _, node := range graph.document.Nodes {
				if node.ID == "agent" {
					graph.document.PinData = map[string][]workflow.Item{node.Name: {{JSON: map[string]any{"pageContent": "one", "metadata": map[string]any{}}}}}
				}
			}
			if _, err := alone(); err == nil || !strings.Contains(err.Error(), "run the whole workflow, without pinned data") || len(store.inserted) != inserted {
				t.Errorf("with a pinned loader: %v, and %d documents more", err, len(store.inserted)-inserted)
			}
		})
	}
}
