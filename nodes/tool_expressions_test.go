package nodes_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai/openaitest"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// offeredFirst are the tools a model was offered in the first request for each item.
func offeredFirst(server *openaitest.Server, model string) []openaitest.Tool {
	var offered []openaitest.Tool
	for _, request := range server.Requests() {
		if request.Model == model && len(request.Results()) == 0 && len(request.Tools) > 0 {
			offered = append(offered, request.Tools[0])
		}
	}
	return offered
}

func secondModel(target string, server *openaitest.Server) func(graph *agentGraph) {
	return func(graph *agentGraph) {
		graph.attachTo(target, workflow.Node{
			ID: "second", Name: "Second", Type: nodes.ChatModelNodeType,
			Parameters: map[string]any{"model": "second", "baseUrl": server.BaseURL(), "stream": false}, Credentials: map[string]string{"httpBearerAuth": "cred-key"},
		}, workflow.ConnectionLanguageModel, "model", "model")
	}
}

// What a tool says it does may depend on the item, and each call still reads the tool's other
// fields. The list of tools is held to the registry's.
func TestEveryToolsDescriptionIsReadForEachItem(t *testing.T) {
	t.Parallel()
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"asked": r.URL.Query().Get("q")})
	}))
	t.Cleanup(echo.Close)
	provider := newEmbeddingsServer(t, openAIShapedAnswer)
	tables := datastoreEngine(t)
	datastoreTable(t, tables, "products")
	about := asExpression("Orders of {{ $json.customer.name }}")

	tools := map[string]struct {
		node  workflow.Node
		build func(server *openaitest.Server) func(graph *agentGraph)
		// answer is what the tool says for the first item. One without is not called.
		answer string
	}{
		"HTTP request": {node: workflow.Node{Type: nodes.HTTPToolNodeType, Parameters: map[string]any{"method": "GET", "url": asExpression(echo.URL + "/?q={{ $json.query }}")}}, answer: "leave"},
		"workflow":     {node: workflow.Node{Type: nodes.WorkflowToolNodeType, Parameters: map[string]any{"workflowId": "wf_child"}}},
		"calculator":   {node: workflow.Node{Type: nodes.CalculatorToolNodeType, Parameters: map[string]any{"expression": "1 + 1"}}, answer: "2"},
		"think":        {node: workflow.Node{Type: nodes.ThinkToolNodeType}, answer: "leave"},
		"code":         {node: workflow.Node{Type: nodes.CodeToolNodeType, Parameters: map[string]any{"jsCode": "return query + '!'"}}, answer: "leave!"},
		"Wikipedia":    {node: workflow.Node{Type: nodes.WikipediaToolNodeType}},
		"SerpAPI":      {node: workflow.Node{Type: nodes.SerpAPIToolNodeType, Credentials: map[string]string{nodes.SerpAPICredentialType: "cred-key"}}},
		"data table": {node: workflow.Node{Type: nodes.DatastoreToolNodeType, Parameters: map[string]any{
			"operation": "get", "dataTableId": map[string]any{"__rl": true, "mode": "name", "value": "products"}}}, answer: "rows"},
		"an ordinary node": {node: workflow.Node{Type: nodes.RssFeedReadToolNodeType, Parameters: map[string]any{"url": echo.URL}}},
		"agent": {node: workflow.Node{Type: nodes.AgentToolNodeType, Parameters: map[string]any{"prompt": "Look it up"}}, answer: "no tools",
			build: func(server *openaitest.Server) func(graph *agentGraph) { return secondModel("tool", server) }},
		"vector store": {node: workflow.Node{Type: nodes.VectorStoreNodeType, Parameters: map[string]any{"mode": "retrieve-as-tool", "collection": "docs"}}, answer: "Text of docs",
			build: func(*openaitest.Server) func(graph *agentGraph) {
				return func(graph *agentGraph) { graph.embeddings("tool", provider.server.URL) }
			}},
		"vector store tool": {node: workflow.Node{Type: nodes.VectorStoreToolNodeType}, answer: "no tools",
			build: func(server *openaitest.Server) func(graph *agentGraph) {
				return func(graph *agentGraph) {
					secondModel("tool", server)(graph)
					graph.attachTo("tool", workflow.Node{ID: "store", Name: "Documents", Type: nodes.VectorStoreNodeType, Parameters: map[string]any{"mode": "retrieve", "collection": "docs"}},
						workflow.ConnectionVectorStore, "vectorStore", "vectorStore").embeddings("store", provider.server.URL)
				}
			}},
	}
	covered := map[string]bool{
		// Described as the built-in store is, and tried in TestNoSubNodeReadsAnExpressionBeforeThereIsAnItem.
		nodes.VectorStorePGVectorExecutorID: true, nodes.VectorStorePineconeExecutorID: true, nodes.VectorStoreQdrantExecutorID: true, nodes.VectorStoreSupabaseExecutorID: true,
	}
	catalog := aiRegistry(t)
	if err := nodes.RegisterVectorNodes(catalog, ""); err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools {
		definition, found := catalog.Get(tool.node.Type, workflow.V(1))
		if !found {
			t.Fatalf("%s is not registered", tool.node.Type)
		}
		covered[definition.ExecutorID] = true
	}
	for _, definition := range catalog.List() {
		for _, parameter := range definition.Parameters {
			if parameter.Key == "toolDescription" && !covered[definition.ExecutorID] {
				t.Errorf("%s has a tool description that is not tried here", definition.Type)
			}
		}
	}

	for name, tool := range tools {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			server := callsFirstTool(t)
			if tool.answer == "" {
				server = openaitest.NewFunc(t, func(openaitest.Request) openaitest.Reply { return openaitest.Text("Done.") })
			}
			node := tool.node
			node.ID, node.Name, node.Parameters = "tool", "Probe", map[string]any{"toolName": "probe", "toolDescription": about}
			maps.Copy(node.Parameters, tool.node.Parameters)
			graph := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).items(
				map[string]any{"customer": map[string]any{"name": "Ani"}, "tenant": "a"}, map[string]any{"customer": map[string]any{"name": "Budi"}, "tenant": "b"},
			).model("model", "gpt-test", server).attach(node, workflow.ConnectionTool, "tool", "tools")
			if tool.build != nil {
				tool.build(server)(graph)
			}
			graph.workflows = &echoWorkflows{}
			graph.options = []nodes.ExecutorOption{nodes.WithVectorStore(&searchLog{}), nodes.WithDatastoreEngine(tables)}
			outputs := graph.run(t).outputs(t)
			var described []string
			for _, offered := range offeredFirst(server, "gpt-test") {
				described = append(described, offered.Function.Description)
			}
			if len(described) != 2 || !strings.HasPrefix(described[0], "Orders of Ani") || !strings.HasPrefix(described[1], "Orders of Budi") {
				t.Errorf("the model read %q", described)
			}
			if !strings.Contains(outputs[0], tool.answer) {
				t.Errorf("the tool answered %q, want %q", outputs[0], tool.answer)
			}
		})
	}
}

// A person is asked before such a tool as before any other.
func TestAReviewedToolsDescriptionIsReadForTheItem(t *testing.T) {
	t.Parallel()
	server := openaitest.New(t, openaitest.Text("Done."))
	graph := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).items(map[string]any{"name": "Ani"}).
		model("model", "gpt-test", server).attach(workflow.Node{
		ID: "review", Name: "Ask the boss", Type: nodes.HumanReviewNodeType, Parameters: map[string]any{"channel": "workflow", "workflowId": "wf_ask"},
	}, workflow.ConnectionTool, "tool", "tools").attachTo("review", workflow.Node{
		ID: "tool", Name: "Probe", Type: nodes.CalculatorToolNodeType, Parameters: map[string]any{"toolName": "probe", "toolDescription": asExpression("Counts for {{ $json.name }}")},
	}, workflow.ConnectionTool, "tool", "tools")
	if run := startReview(t, graph, nil); run.err != nil {
		t.Fatalf("Run() error = %v", run.err)
	}
	if offered := offeredFirst(server, "gpt-test"); len(offered) != 1 || offered[0].Function.Description != "Counts for Ani" {
		t.Errorf("the model read %+v", offered)
	}
}

// A description whose expression fails says which node and field it is.
func TestADescriptionThatFailsNamesItsNode(t *testing.T) {
	t.Parallel()
	run := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).items(map[string]any{}).model("model", "gpt-test", callsFirstTool(t)).attach(workflow.Node{
		ID: "tool", Name: "Probe", Type: nodes.CalculatorToolNodeType, Parameters: map[string]any{"toolDescription": asExpression("{{ $('Nowhere').item.json.x }}")},
	}, workflow.ConnectionTool, "tool", "tools").run(t)
	if run.err == nil || !strings.Contains(run.err.Error(), `node "Probe"`) || !strings.Contains(run.err.Error(), "toolDescription") {
		t.Errorf("Run() error = %v", run.err)
	}
}

// The input a Code Tool asks for may depend on the item. The expression itself was read as the
// example: an object with a mode and a value.
func TestACodeToolsInputIsReadForEachItem(t *testing.T) {
	t.Parallel()
	for name, parameters := range map[string]map[string]any{
		"example": {"jsonSchemaExample": asExpression("{{ $json.example }}"), "inputSchema": asExpression("{{ $json.nothing }}")},
		"example around a value": {"schemaType": nodes.CodeToolSchemaFromExample,
			"jsonSchemaExample": asExpression(`{"{{ Object.keys($json.example)[0] }}": "x"}`)},
		"schema":      {"schemaType": nodes.CodeToolSchemaManual, "inputSchema": asExpression("{{ $json.schema }}"), "jsonSchemaExample": asExpression("{{ $json.nothing }}")},
		"kind of its": {"schemaType": asExpression("{{ 'manual' }}"), "inputSchema": asExpression("{{ $json.schema }}")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			item := func(field string) map[string]any {
				return map[string]any{
					"example": map[string]any{field: "x"},
					"schema":  fmt.Sprintf(`{"type":"object","properties":{%q:{"type":"string"}}}`, field),
				}
			}
			server := callsFirstTool(t)
			node := workflow.Node{ID: "tool", Name: "Probe", Type: nodes.CodeToolNodeType, Parameters: map[string]any{
				"toolName": "probe", "toolDescription": "d", "specifyInputSchema": true, "jsCode": "return Object.keys(query).join()"}}
			maps.Copy(node.Parameters, parameters)
			outputs := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).items(item("order"), item("invoice")).
				model("model", "gpt-test", server).attach(node, workflow.ConnectionTool, "tool", "tools").run(t).outputs(t)
			var asked []string
			for _, offered := range offeredFirst(server, "gpt-test") {
				properties, _ := offered.Function.Parameters["properties"].(map[string]any)
				asked = append(asked, strings.Join(slices.Sorted(maps.Keys(properties)), ","))
			}
			if !reflect.DeepEqual(asked, []string{"order", "invoice"}) {
				t.Errorf("the model was asked for %q (the tool answered %q)", asked, outputs)
			}
		})
	}
}

func TestACodeToolsInputThatCameToNothingIsNamed(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		parameters map[string]any
		want       string
	}{
		"example": {map[string]any{"jsonSchemaExample": asExpression("{{ $json.nothing }}")}, "JSON example"},
		"schema":  {map[string]any{"schemaType": "manual", "inputSchema": asExpression("{{ $json.nothing }}")}, "Input schema"},
		"a list":  {map[string]any{"jsonSchemaExample": asExpression("{{ [1] }}")}, "must describe an object"},
	} {
		node := workflow.Node{ID: "tool", Name: "Probe", Type: nodes.CodeToolNodeType, Parameters: map[string]any{
			"toolDescription": "d", "specifyInputSchema": true, "jsCode": "return 'x'"}}
		maps.Copy(node.Parameters, test.parameters)
		server := openaitest.New(t)
		run := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).items(map[string]any{}).
			model("model", "gpt-test", server).attach(node, workflow.ConnectionTool, "tool", "tools").run(t)
		if run.err == nil || !strings.Contains(run.err.Error(), test.want) || !strings.Contains(run.err.Error(), `"Probe"`) || len(server.Requests()) > 0 {
			t.Errorf("%s: Run() error = %v after %d requests, want %q", name, run.err, len(server.Requests()), test.want)
		}
	}
}

// How many documents to read may depend on the item, within the bounds of a fixed number.
func TestTopKIsReadForEachItem(t *testing.T) {
	t.Parallel()
	retrieve := workflow.Node{ID: "store", Name: "Documents", Type: nodes.VectorStoreNodeType, Parameters: map[string]any{"mode": "retrieve", "collection": "docs"}}
	top := asExpression("{{ $json.top }}")
	for name, build := range map[string]func(server *openaitest.Server) *agentGraph{
		"vector store tool": func(server *openaitest.Server) *agentGraph {
			graph := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).model("model", "gpt-test", server).attach(workflow.Node{
				ID: "reader", Name: "Reader", Type: nodes.VectorStoreToolNodeType, Parameters: map[string]any{"toolDescription": "Docs", "topK": top},
			}, workflow.ConnectionTool, "tool", "tools")
			secondModel("reader", server)(graph)
			return graph.attachTo("reader", retrieve, workflow.ConnectionVectorStore, "vectorStore", "vectorStore")
		},
		"retriever": func(server *openaitest.Server) *agentGraph {
			return newAgentGraph(nodes.ChainRetrievalQaNodeType, map[string]any{"prompt": "How much leave?"}).model("model", "gpt-test", server).
				attach(workflow.Node{ID: "reader", Name: "Reader", Type: nodes.RetrieverVectorStoreNodeType, Parameters: map[string]any{"topK": top}}, workflow.ConnectionRetriever, "retriever", "retriever").
				attachTo("reader", retrieve, workflow.ConnectionVectorStore, "vectorStore", "vectorStore")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			provider := newEmbeddingsServer(t, openAIShapedAnswer)
			search := func(rows ...any) ([]string, error) {
				store := &searchLog{}
				graph := build(callsFirstTool(t)).items(rows...).embeddings("store", provider.server.URL)
				graph.options = []nodes.ExecutorOption{nodes.WithVectorStore(store)}
				run := graph.run(t)
				return store.asked, run.err
			}
			asked, err := search(map[string]any{"top": 2, "tenant": "a"}, map[string]any{"top": "7", "tenant": "a"}, map[string]any{"tenant": "a"})
			if want := []string{"tenant-a/docs top 2 null", "tenant-a/docs top 7 null", "tenant-a/docs top 4 null"}; err != nil || !slices.Equal(asked, want) {
				t.Errorf("searched %q (%v), want %q", asked, err, want)
			}
			for _, wrong := range []any{0, 101, 2.5, "many"} {
				if asked, err := search(map[string]any{"top": wrong, "tenant": "a"}); err == nil || !strings.Contains(err.Error(), "topK") || !strings.Contains(err.Error(), "Reader") || len(asked) > 0 {
					t.Errorf("%v: searched %q, %v", wrong, asked, err)
				}
			}
		})
	}
}

// The calls of a fixed MCP server have a session for each item, also inside an agent that is a
// tool, and every session is closed: that of the list, and those of the calls.
func TestTheSessionsOfAFixedMCPServerAreClosed(t *testing.T) {
	t.Parallel()
	site := newMCPSite(t, "alpha")
	for name, build := range map[string]func(server *openaitest.Server) *agentGraph{
		"agent": func(server *openaitest.Server) *agentGraph {
			return newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).model("model", "gpt-test", server).mcp(map[string]any{"serverUrl": site.URL})
		},
		"agent inside an agent": func(server *openaitest.Server) *agentGraph {
			graph := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).model("model", "gpt-test", server).attach(workflow.Node{
				ID: "specialist", Name: "Specialist", Type: nodes.AgentToolNodeType, Parameters: map[string]any{"toolDescription": "Knows", "prompt": "Look it up"},
			}, workflow.ConnectionTool, "tool", "tools").attachTo("specialist", workflow.Node{
				ID: "mcp", Name: "MCP", Type: nodes.MCPClientToolNodeType, Parameters: map[string]any{"serverUrl": site.URL},
			}, workflow.ConnectionTool, "tool", "tools")
			secondModel("specialist", server)(graph)
			return graph
		},
	} {
		site.mu.Lock()
		site.opened, site.called, site.methods = 0, nil, nil
		site.mu.Unlock()
		build(callsFirstTool(t)).items(map[string]any{}, map[string]any{}, map[string]any{}).run(t).outputs(t)
		if want := []string{"alpha session-2", "alpha session-3", "alpha session-4"}; !slices.Equal(site.calls(), want) {
			t.Errorf("%s: called %q, want %q", name, site.calls(), want)
		}
		if site.count("tools/list") != 1 || site.count("close") != 4 || site.most != 1 || site.openSessions() != 0 {
			t.Errorf("%s: %q leaves %d sessions open", name, site.methods, site.openSessions())
		}
	}
}

// Many servers answer 400 and not 404 for a session that is over. A refusal of the call itself
// is tried in no second session.
func TestASessionThatIsOverIsOpenedAgainAfterA400(t *testing.T) {
	t.Parallel()
	site := newMCPSite(t, "alpha")
	site.gone = http.StatusBadRequest
	server := openaitest.NewFunc(t, func(request openaitest.Request) openaitest.Reply {
		results := 0
		for _, message := range request.Messages {
			if message.Role == "tool" {
				results++
			}
		}
		if results == 2 {
			return openaitest.Text(strings.Join(request.Results(), " "))
		}
		if results == 1 {
			site.mu.Lock()
			site.forget = true
			site.mu.Unlock()
		}
		return openaitest.Calls(openaitest.Call{ID: fmt.Sprint("call", results), Name: "alpha", Arguments: `{}`})
	})
	outputs := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).model("model", "gpt-test", server).mcp(map[string]any{"serverUrl": site.URL}).run(t).outputs(t)
	if want := []string{"alpha session-2", "alpha session-3"}; !slices.Equal(site.calls(), want) || outputs[0] != "from "+site.URL {
		t.Errorf("called %q and answered %q, want %q", site.calls(), outputs, want)
	}
}

// Code in a tool names the agent's items by their place. Each has its own partner.
func TestACodeToolPairsTheItemItNames(t *testing.T) {
	t.Parallel()
	code := func(source string) workflow.Node {
		return workflow.Node{ID: "tool", Name: "Probe", Type: nodes.CodeToolNodeType, Parameters: map[string]any{"toolName": "probe", "toolDescription": "d",
			"jsCode": "const read = (at) => { try { return $('Each').itemMatching(at).json.plan } catch (error) { return error.message.includes('not given') ? 'none' : error.message } }\n" + source}}
	}
	read := code("return [0, 1, 2, $itemIndex].map(read).join()")
	// An agent that goes on after an error is handed its items one at a time.
	for _, onError := range []string{"stopWorkflow", "continueRegularOutput"} {
		graph := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).customers("a", "b", "c").model("model", "gpt-test", callsFirstTool(t)).
			attach(read, workflow.ConnectionTool, "tool", "tools")
		graph.document.Nodes[1].Settings = map[string]any{"onError": onError}
		outputs := graph.run(t).outputs(t)
		if want := []string{"a,b,c,a", "a,b,c,b", "a,b,c,c"}; !slices.Equal(outputs, want) {
			t.Errorf("%s: the code read %q, want %q", onError, outputs, want)
		}
	}

	// An agent that is a tool knows only the item it was called for.
	server := callsFirstTool(t)
	graph := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).customers("a", "b", "c").model("model", "gpt-test", server).attach(workflow.Node{
		ID: "specialist", Name: "Specialist", Type: nodes.AgentToolNodeType, Parameters: map[string]any{"toolDescription": "Knows", "prompt": "Look it up"},
	}, workflow.ConnectionTool, "tool", "tools").attachTo("specialist", code("return [$itemIndex - 1, $itemIndex].map(read).join()"), workflow.ConnectionTool, "tool", "tools")
	secondModel("specialist", server)(graph)
	if outputs := graph.run(t).outputs(t); !slices.Equal(outputs[1:], []string{"none,b", "none,c"}) {
		t.Errorf("the inner code read %q", outputs)
	}
}
