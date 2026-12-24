package nodes_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func ragNode(id, kind string, parameters map[string]any) workflow.Node {
	return workflow.Node{ID: id, Name: id, Type: kind, TypeVersion: workflow.V(1), Parameters: parameters}
}

func ragMain(source, port, target string) workflow.Connection {
	return ragEdge(source+"."+port+">"+target, workflow.ConnectionMain, source, port, target, "main")
}

func ragLoads(loader, store string) workflow.Connection {
	return ragEdge(loader+">"+store, workflow.ConnectionDocument, loader, "document", store, "document")
}

// ragItems makes one item per text.
func ragItems(texts ...string) workflow.Node {
	return ragNode("items", nodes.JSCodeNodeType, map[string]any{"jsCode": "return " + jsonTexts(texts) + ".map((text) => ({ json: { text } }));"})
}

func jsonTexts(texts []string) string {
	quoted := make([]string, len(texts))
	for index, text := range texts {
		quoted[index] = fmt.Sprintf("%q", text)
	}
	return "[" + strings.Join(quoted, ",") + "]"
}

func fromTheTrigger() map[string]any { return map[string]any{"text": "from the trigger"} }

// startedBy compiles a document and runs it from the trigger named, the way
// every run but a manual one starts.
func startedBy(t *testing.T, store nodes.VectorStore, provider *ragProvider, trigger string, input map[string]any, document workflow.Document) engine.Result {
	t.Helper()
	ir, err := workflow.Compile(document, answerToolRegistry(t))
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, answerToolPolicy(t, provider.server.URL), sqlGuard(), ai.NewLoopRuntime(), nil, nil, nodes.WithVectorStore(store)); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	result, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{
		Input: workflow.Item{JSON: input}, Credentials: answerToolCredentials(),
		Execution: engine.ExecutionContext{ID: "exec-" + trigger, TenantID: "tenant-rag", WorkflowID: document.ID}, TriggerNodeID: trigger,
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	return result
}

// ranNodes is every node of a run that did something, in the order it did.
func ranNodes(result engine.Result) []string {
	var ran []string
	for _, run := range result.NodeRuns {
		if !run.Skipped {
			ran = append(ran, run.NodeID)
		}
	}
	return ran
}

// storedTexts is what a collection holds, sorted.
func storedTexts(t *testing.T, store nodes.VectorStore, collection string) []string {
	t.Helper()
	matches, err := store.Search(context.Background(), "tenant-rag", collection, ragEmbedding(""), 50, nil)
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	texts := make([]string, 0, len(matches))
	for _, match := range matches {
		texts = append(texts, match.Content)
	}
	slices.Sort(texts)
	return texts
}

func onEachVectorStore(t *testing.T, test func(t *testing.T, store nodes.VectorStore)) {
	t.Run("sqlite", func(t *testing.T) {
		store, _, _ := openVectorSQLite(t, t.TempDir()+"/kilasflow.db", "")
		test(t, store)
	})
	t.Run("postgres", func(t *testing.T) {
		store, _ := openVectorPostgres(t)
		test(t, store)
	})
}

// A named trigger runs the ingest path to its end, and nothing beside it: not
// the other trigger's branch, and not that branch's agent, model, tool and
// embeddings.
func TestANamedTriggerStoresWhatItsLoaderReads(t *testing.T) {
	onEachVectorStore(t, func(t *testing.T, store nodes.VectorStore) {
		provider := newRAGProvider(t)
		document := ragIngestDocument(provider.server.URL, "hr", false)
		searchEmbeddings := ragEmbeddingsNode(provider.server.URL)
		searchEmbeddings.ID, searchEmbeddings.Name = "search-embeddings", "Search embeddings"
		document.Nodes = append(document.Nodes,
			ragNode("chat", nodes.ChatTriggerNodeType, nil),
			ragNode("agent", nodes.AgentNodeType, map[string]any{"prompt": "How many days of leave do I get?"}),
			workflow.Node{ID: "model", Name: "Model", Type: nodes.ChatModelNodeType, TypeVersion: workflow.V(1),
				Parameters:  map[string]any{"model": "gpt-test", "baseUrl": provider.server.URL, "stream": false},
				Credentials: map[string]string{"httpBearerAuth": "cred-key"}},
			ragNode("search", nodes.VectorStoreNodeType, map[string]any{"mode": "retrieve-as-tool", "collection": "hr", "toolName": "hr_search", "toolDescription": "HR policies"}),
			searchEmbeddings)
		document.Connections = append(document.Connections,
			ragMain("chat", "main", "agent"),
			ragEdge("c-model", workflow.ConnectionLanguageModel, "model", "model", "agent", "model"),
			ragEdge("c-tool", workflow.ConnectionTool, "search", "tool", "agent", "tools"),
			ragEdge("c-search", workflow.ConnectionEmbedding, "search-embeddings", "embedding", "search", "embedding"))

		ran := ranNodes(startedBy(t, store, provider, "trigger", fromTheTrigger(), document))
		slices.Sort(ran)
		if got := strings.Join(ran, " "); got != "embeddings loader store trigger" {
			t.Errorf("nodes that ran = %s, want the ingest path alone", got)
		}
		if texts := storedTexts(t, store, "hr"); !slices.Equal(texts, []string{"from the trigger"}) {
			t.Errorf("stored = %q", texts)
		}

		provider.script(assistantAnswer("Ask HR."))
		ran = ranNodes(startedBy(t, store, provider, "chat", fromTheTrigger(), document))
		slices.Sort(ran)
		if got := strings.Join(ran, " "); got != "agent chat model search search-embeddings" {
			t.Errorf("nodes that ran from the chat = %s, want the agent's side alone", got)
		}
		if texts := storedTexts(t, store, "hr"); len(texts) != 1 {
			t.Errorf("stored after the chat = %q, want nothing added", texts)
		}
	})
}

// A store in a loop runs once for each batch, as n8n's does, whether the run
// names its trigger or not. It used to run for the first batch only.
func TestAStoreInALoopStoresEveryBatch(t *testing.T) {
	for _, trigger := range []string{"trigger", ""} {
		t.Run("trigger "+trigger, func(t *testing.T) {
			onEachVectorStore(t, func(t *testing.T, store nodes.VectorStore) {
				provider := newRAGProvider(t)
				document := ragDocument("wf_rag_loop", provider.server.URL, []workflow.Node{
					ragItems("one", "two", "three", "four", "five"),
					ragNode("loop", nodes.LoopNodeType, map[string]any{"batchSize": float64(2)}),
					ragNode("loader", nodes.DocumentLoaderNodeType, nil),
					ragNode("store", nodes.VectorStoreNodeType, map[string]any{"mode": "insert", "collection": "loop"}),
					ragNode("after", nodes.NoOpNodeType, nil),
				}, ragMain("trigger", "main", "items"), ragMain("items", "main", "loop"), ragMain("loop", "loop", "loader"),
					ragLoads("loader", "store"), ragMain("store", "main", "loop"), ragMain("loop", "done", "after"))
				ran := ranNodes(startedBy(t, store, provider, trigger, fromTheTrigger(), document))
				count := func(id string) int {
					return len(slices.DeleteFunc(slices.Clone(ran), func(ranID string) bool { return ranID != id }))
				}
				if count("store") != 3 || count("after") != 1 {
					t.Errorf("nodes that ran = %v, want the store 3 times and the node after the loop once", ran)
				}
				if texts := storedTexts(t, store, "loop"); !slices.Equal(texts, []string{"five", "four", "one", "three", "two"}) {
					t.Errorf("stored = %q, want all five", texts)
				}
			})
		})
	}
}

// A branch that came up empty does not run the store behind its loader, and
// does not fail the run over it either.
func TestAStoreIsSkippedWhenItsLoaderReadNothing(t *testing.T) {
	for _, trigger := range []string{"trigger", ""} {
		t.Run("trigger "+trigger, func(t *testing.T) {
			store, _, _ := openVectorSQLite(t, t.TempDir()+"/kilasflow.db", "")
			provider := newRAGProvider(t)
			document := ragDocument("wf_rag_empty", provider.server.URL, []workflow.Node{
				ragItems(),
				ragNode("loader", nodes.DocumentLoaderNodeType, nil),
				ragNode("store", nodes.VectorStoreNodeType, map[string]any{"mode": "insert", "collection": "empty", "clearStore": true}),
				ragNode("after", nodes.NoOpNodeType, nil),
			}, ragMain("trigger", "main", "items"), ragMain("items", "main", "loader"), ragLoads("loader", "store"), ragMain("store", "main", "after"))
			ran := ranNodes(startedBy(t, store, provider, trigger, fromTheTrigger(), document))
			for _, idle := range []string{"loader", "store", "after"} {
				if slices.Contains(ran, idle) {
					t.Errorf("nodes that ran = %v, want %s skipped", ran, idle)
				}
			}
		})
	}
}

// Two loaders feed one store. It waits for both and runs once, so clearing it
// first does not drop what the other loader read.
func TestAStoreWaitsForEveryLoaderItHas(t *testing.T) {
	for _, trigger := range []string{"trigger", ""} {
		t.Run("trigger "+trigger, func(t *testing.T) {
			store, _, _ := openVectorSQLite(t, t.TempDir()+"/kilasflow.db", "")
			provider := newRAGProvider(t)
			document := ragDocument("wf_rag_two", provider.server.URL, []workflow.Node{
				ragItems("from the items"),
				ragNode("loader-a", nodes.DocumentLoaderNodeType, nil), ragNode("loader-b", nodes.DocumentLoaderNodeType, nil),
				ragNode("store", nodes.VectorStoreNodeType, map[string]any{"mode": "insert", "collection": "two", "clearStore": true}),
			}, ragMain("trigger", "main", "loader-a"), ragMain("trigger", "main", "items"), ragMain("items", "main", "loader-b"),
				ragLoads("loader-a", "store"), ragLoads("loader-b", "store"))
			startedBy(t, store, provider, trigger, fromTheTrigger(), document)
			if texts := storedTexts(t, store, "two"); !slices.Equal(texts, []string{"from the items", "from the trigger"}) {
				t.Errorf("stored = %q, want what both loaders read", texts)
			}
		})
	}
}

// A store with two loaders is not left out when one of them can't run any more:
// it sits further down the arm an IF did not take, or behind a trigger that is
// switched off, or is switched off itself.
func TestAStoreDoesNotWaitForALoaderThatCannotRun(t *testing.T) {
	loaders := []workflow.Node{
		ragNode("loader-a", nodes.DocumentLoaderNodeType, nil), ragNode("loader-b", nodes.DocumentLoaderNodeType, nil),
		ragNode("store", nodes.VectorStoreNodeType, map[string]any{"mode": "insert", "collection": "late"}), ragNode("after", nodes.NoOpNodeType, nil),
	}
	fed := []workflow.Connection{ragLoads("loader-a", "store"), ragLoads("loader-b", "store"), ragMain("store", "main", "after")}
	off := func(node workflow.Node) workflow.Node { node.Disabled = true; return node }
	for name, shape := range map[string]struct {
		nodes       []workflow.Node
		connections []workflow.Connection
	}{
		"down the arm not taken": {
			[]workflow.Node{ragNode("if", "kilasflow.if", map[string]any{"conditions": map[string]any{"combinator": "and", "conditions": []any{map[string]any{
				"leftValue": map[string]any{"mode": "expression", "value": "{{ $json.text }}"}, "rightValue": "from the trigger", "operator": map[string]any{"type": "string", "operation": "equals"}}}}}),
				ragNode("step", nodes.NoOpNodeType, nil), ragNode("step-2", nodes.NoOpNodeType, nil)},
			[]workflow.Connection{ragMain("trigger", "main", "if"), ragMain("if", "true", "loader-a"), ragMain("if", "false", "step"),
				ragMain("step", "main", "step-2"), ragMain("step-2", "main", "loader-b")},
		},
		"behind a trigger that is off": {
			[]workflow.Node{off(ragNode("chat", nodes.ChatTriggerNodeType, nil))},
			[]workflow.Connection{ragMain("trigger", "main", "loader-a"), ragMain("chat", "main", "loader-b")},
		},
		"behind another trigger that is on": {
			[]workflow.Node{ragNode("chat", nodes.ChatTriggerNodeType, nil)},
			[]workflow.Connection{ragMain("trigger", "main", "loader-a"), ragMain("chat", "main", "loader-b")},
		},
	} {
		for _, trigger := range []string{"trigger", ""} {
			if trigger == "" && name == "behind another trigger that is on" {
				continue // a manual run starts both
			}
			t.Run(name+"/"+trigger, func(t *testing.T) {
				store, _, _ := openVectorSQLite(t, t.TempDir()+"/kilasflow.db", "")
				provider := newRAGProvider(t)
				document := ragDocument("wf_late", provider.server.URL, append(slices.Clone(loaders), shape.nodes...), append(slices.Clone(fed), shape.connections...)...)
				ran := ranNodes(startedBy(t, store, provider, trigger, fromTheTrigger(), document))
				if texts := storedTexts(t, store, "late"); !slices.Equal(texts, []string{"from the trigger"}) || !slices.Contains(ran, "after") || slices.Contains(ran, "loader-b") {
					t.Errorf("stored = %q after %v, want what loader-a read, and the run to go on", texts, ran)
				}
			})
		}
	}
}

// Another trigger's loader on the same store is not part of this trigger's
// loop, so the store still runs for every batch.
func TestAnotherTriggersLoaderDoesNotEndALoop(t *testing.T) {
	store, _, _ := openVectorSQLite(t, t.TempDir()+"/kilasflow.db", "")
	provider := newRAGProvider(t)
	document := ragDocument("wf_rag_loop_two", provider.server.URL, []workflow.Node{
		ragItems("one", "two", "three"), ragNode("loop", nodes.LoopNodeType, map[string]any{"batchSize": float64(1)}),
		ragNode("loader", nodes.DocumentLoaderNodeType, nil), ragNode("store", nodes.VectorStoreNodeType, map[string]any{"mode": "insert", "collection": "loop"}),
		ragNode("after", nodes.NoOpNodeType, nil), ragNode("chat", nodes.ChatTriggerNodeType, nil), ragNode("other", nodes.DocumentLoaderNodeType, nil),
	}, ragMain("trigger", "main", "items"), ragMain("items", "main", "loop"), ragMain("loop", "loop", "loader"), ragLoads("loader", "store"),
		ragMain("store", "main", "loop"), ragMain("loop", "done", "after"), ragMain("chat", "main", "other"), ragLoads("other", "store"))
	ran := ranNodes(startedBy(t, store, provider, "trigger", fromTheTrigger(), document))
	if texts := storedTexts(t, store, "loop"); !slices.Equal(texts, []string{"one", "three", "two"}) || !slices.Contains(ran, "after") || slices.Contains(ran, "other") {
		t.Errorf("stored = %q after %v, want all three, the loop finished and the other loader idle", texts, ran)
	}
}

// A loader that is switched off hands over nothing, so the store stays idle
// instead of taking the raw items.
func TestASwitchedOffLoaderStoresNothing(t *testing.T) {
	for _, trigger := range []string{"trigger", ""} {
		store, _, _ := openVectorSQLite(t, t.TempDir()+"/kilasflow.db", "")
		provider := newRAGProvider(t)
		document := ragIngestDocument(provider.server.URL, "off", false)
		for index := range document.Nodes {
			document.Nodes[index].Disabled = document.Nodes[index].ID == "loader"
		}
		if ran := ranNodes(startedBy(t, store, provider, trigger, fromTheTrigger(), document)); slices.Contains(ran, "store") {
			t.Errorf("trigger %q: nodes that ran = %v, want the store idle", trigger, ran)
		}
	}
}

// An Embeddings node that is a step of its own and also attached to a store has
// nothing for the store, so its run leaves the store alone.
func TestAnEmbeddingsStepDoesNotStartTheStoreItIsAttachedTo(t *testing.T) {
	store, _, _ := openVectorSQLite(t, t.TempDir()+"/kilasflow.db", "")
	provider := newRAGProvider(t)
	document := ragIngestDocument(provider.server.URL, "step", false)
	for index := range document.Nodes {
		if document.Nodes[index].ID == "embeddings" {
			delete(document.Nodes[index].Parameters, "mode")
		}
	}
	document.Nodes = append(document.Nodes, ragNode("chat", nodes.ChatTriggerNodeType, nil), ragNode("after", nodes.NoOpNodeType, nil))
	document.Connections = append(document.Connections, ragMain("chat", "main", "embeddings"), ragMain("embeddings", "main", "after"))
	if ran := ranNodes(startedBy(t, store, provider, "chat", fromTheTrigger(), document)); !slices.Equal(ran, []string{"chat", "embeddings", "after"}) {
		t.Errorf("nodes that ran = %v, want the chat, the embeddings and the step after them", ran)
	}
}

// An Embeddings node dragged from the palette has both of its shapes: a step
// with items through it, and the attachment a store reads. Attached, it is
// configuration, so it never starts the store.
func TestAnAttachedEmbeddingsNodeNeverStartsTheStore(t *testing.T) {
	store, _, _ := openVectorSQLite(t, t.TempDir()+"/kilasflow.db", "")
	provider := newRAGProvider(t)
	document := ragIngestDocument(provider.server.URL, "palette", false)
	for index := range document.Nodes {
		if document.Nodes[index].ID == "embeddings" {
			delete(document.Nodes[index].Parameters, "mode")
		}
	}
	ran := ranNodes(startedBy(t, store, provider, "trigger", fromTheTrigger(), document))
	if texts := storedTexts(t, store, "palette"); !slices.Equal(texts, []string{"from the trigger"}) {
		t.Errorf("stored = %q after %v", texts, ran)
	}
}

// Every shipped store that inserts what a loader reads is reached the same way.
// Their own tests cover what each sends; this one covers that the engine starts
// them at all, with their real definitions and a stand-in for the call out.
func TestEveryInsertModeStoreIsStartedByItsLoader(t *testing.T) {
	for _, test := range []struct {
		kind, credential string
		parameters       map[string]any
	}{
		{nodes.VectorStoreNodeType, "", map[string]any{"mode": "insert", "collection": "docs"}},
		{nodes.VectorStorePineconeNodeType, "pineconeApi", map[string]any{"mode": "insert", "pineconeIndex": "docs"}},
		{nodes.VectorStoreQdrantNodeType, "qdrantApi", map[string]any{"mode": "insert", "qdrantCollection": map[string]any{"__rl": true, "mode": "id", "value": "docs"}}},
		{nodes.VectorStoreSupabaseNodeType, "supabaseApi", map[string]any{"mode": "insert", "tableName": map[string]any{"__rl": true, "mode": "id", "value": "documents"}}},
		{nodes.VectorStorePGVectorNodeType, "postgres", map[string]any{"mode": "insert", "tableName": "documents"}},
	} {
		t.Run(test.kind, func(t *testing.T) {
			provider := newRAGProvider(t)
			registry := answerToolRegistry(t)
			store := ragNode("store", test.kind, test.parameters)
			if test.credential != "" {
				store.Credentials = map[string]string{test.credential: "cred-store"}
			}
			ir, err := workflow.Compile(ragDocument("wf_insert", provider.server.URL, []workflow.Node{ragNode("loader", nodes.DocumentLoaderNodeType, nil), store},
				ragMain("trigger", "main", "loader"), ragLoads("loader", "store")), registry)
			if err != nil {
				t.Fatalf("Compile() error = %v", err)
			}
			definition, _ := registry.Lookup(test.kind, workflow.V(1))
			executors := engine.NewRegistry()
			var handed []any
			register := func(id string, do engine.ExecutorFunc) {
				if err := executors.Register(id, do); err != nil {
					t.Fatalf("Register(%s) error = %v", id, err)
				}
			}
			registered := map[string]bool{}
			for _, node := range ir.Nodes {
				if node.ID == "store" || registered[node.Definition.ExecutorID] {
					continue
				}
				registered[node.Definition.ExecutorID] = true
				register(node.Definition.ExecutorID, func(_ context.Context, node workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
					items := input["main"]
					if node.ID == "trigger" {
						items = []workflow.Item{request.Input}
					}
					output := make(workflow.NodeOutput, len(node.Definition.Outputs))
					for index := range output {
						output[index] = items
					}
					return output, nil
				})
			}
			register(definition.ExecutorID, func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
				for _, document := range input["document"] {
					handed = append(handed, document.JSON["text"])
				}
				return workflow.NodeOutput{input["document"]}, nil
			})
			if _, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{
				Input: workflow.Item{JSON: map[string]any{"text": "a page"}}, TriggerNodeID: "trigger",
			}); err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			if fmt.Sprint(handed) != "[a page]" {
				t.Errorf("the store was handed %v, want the loader's document once", handed)
			}
		})
	}
}

// Two loaders on a store in a loop hand it both of their documents in every
// batch, and the loop goes on to its end.
func TestAStoreInALoopWaitsForItsLoadersInEveryBatch(t *testing.T) {
	store, _, _ := openVectorSQLite(t, t.TempDir()+"/kilasflow.db", "")
	provider := newRAGProvider(t)
	document := ragDocument("wf_loop_two", provider.server.URL, []workflow.Node{
		ragItems("one", "two", "three"), ragNode("loop", nodes.LoopNodeType, map[string]any{"batchSize": float64(1)}),
		ragNode("a", nodes.DocumentLoaderNodeType, nil), ragNode("b", nodes.DocumentLoaderNodeType, nil),
		ragNode("store", nodes.VectorStoreNodeType, map[string]any{"mode": "insert", "collection": "two"}), ragNode("after", nodes.NoOpNodeType, nil),
	}, ragMain("trigger", "main", "items"), ragMain("items", "main", "loop"), ragMain("loop", "loop", "a"), ragMain("loop", "loop", "b"),
		ragLoads("a", "store"), ragLoads("b", "store"), ragMain("store", "main", "loop"), ragMain("loop", "done", "after"))
	ran := ranNodes(startedBy(t, store, provider, "trigger", fromTheTrigger(), document))
	if got, want := strings.Join(ran, " "), "embeddings trigger items loop a b store loop a b store loop a b store loop after"; got != want {
		t.Errorf("nodes that ran = %s, want %s", got, want)
	}
	if texts := storedTexts(t, store, "two"); !slices.Equal(texts, []string{"one", "one", "three", "three", "two", "two"}) {
		t.Errorf("stored = %q", texts)
	}
}

// Two stores that each miss a loader, the first of which feeds the second: the
// second waits for what the first hands on, whatever they are called.
func TestAStoreWaitsForTheStoreBeforeIt(t *testing.T) {
	for _, names := range [][2]string{{"first", "second"}, {"z", "a"}} {
		store, _, _ := openVectorSQLite(t, t.TempDir()+"/kilasflow.db", "")
		provider := newRAGProvider(t)
		first, second := names[0], names[1]
		document := ragDocument("wf_two_stores", provider.server.URL, []workflow.Node{
			ragNode("if", "kilasflow.if", map[string]any{"conditions": []any{map[string]any{"field": "text", "operator": "exists"}}}),
			ragNode("idle", nodes.NoOpNodeType, nil),
			ragNode("note", nodes.JSCodeNodeType, map[string]any{"jsCode": "return [{ json: { text: 'the first is stored' } }];"}),
			ragNode("loader-1", nodes.DocumentLoaderNodeType, nil), ragNode("loader-1-idle", nodes.DocumentLoaderNodeType, nil),
			ragNode("loader-2", nodes.DocumentLoaderNodeType, nil), ragNode("loader-2-own", nodes.DocumentLoaderNodeType, nil),
			ragNode(first, nodes.VectorStoreNodeType, map[string]any{"mode": "insert", "collection": "first"}),
			ragNode(second, nodes.VectorStoreNodeType, map[string]any{"mode": "insert", "collection": "second"}),
		}, ragMain("trigger", "main", "if"), ragMain("if", "true", "loader-1"), ragMain("if", "false", "idle"), ragMain("idle", "main", "loader-1-idle"),
			ragMain("if", "true", "loader-2-own"), ragLoads("loader-1", first), ragLoads("loader-1-idle", first),
			ragMain(first, "main", "note"), ragMain("note", "main", "loader-2"), ragLoads("loader-2", second), ragLoads("loader-2-own", second))
		document.Connections = document.Connections[1:] // to a node called store
		for _, id := range []string{first, second} {
			document.Connections = append(document.Connections, ragEdge("embeds-"+id, workflow.ConnectionEmbedding, "embeddings", "embedding", id, "embedding"))
		}
		ran := ranNodes(startedBy(t, store, provider, "trigger", fromTheTrigger(), document))
		if texts := storedTexts(t, store, "second"); !slices.Equal(texts, []string{"from the trigger", "the first is stored"}) {
			t.Errorf("stored in the second = %q after %v", texts, ran)
		}
		at := func(id string) int { return slices.Index(ran, id) }
		if at(first) < 0 || at(first) > at("loader-2") || at("loader-2") > at(second) {
			t.Errorf("nodes that ran = %v, want %s, then loader-2, then %s", ran, first, second)
		}
	}
}
