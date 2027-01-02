package nodes_test

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/ai/openaitest"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// mcpSite is an MCP server that keeps sessions, and answers only to one it opened and that is
// still open.
type mcpSite struct {
	*httptest.Server
	tools []string

	mu      sync.Mutex
	opened  int
	open    map[string]bool
	most    int // how many were open at once
	methods []string
	// called are the tools that were called, with the session of each call.
	called []string
	auth   []string
	// forget closes every session before the next call of a tool, and gone is what a
	// session that is over is answered with, 404 when it is not set.
	forget bool
	gone   int
}

func newMCPSite(t *testing.T, tools ...string) *mcpSite {
	t.Helper()
	site := &mcpSite{tools: tools, open: map[string]bool{}}
	site.Server = httptest.NewServer(http.HandlerFunc(site.serve))
	t.Cleanup(site.Close)
	return site
}

func (site *mcpSite) serve(w http.ResponseWriter, r *http.Request) {
	site.mu.Lock()
	defer site.mu.Unlock()
	session := r.Header.Get("Mcp-Session-Id")
	site.auth = append(site.auth, r.Header.Get("Authorization"))
	if r.Method == http.MethodDelete {
		site.methods = append(site.methods, "close")
		delete(site.open, session)
		return
	}
	var asked struct {
		ID     any    `json:"id"`
		Method string `json:"method"`
		Params struct {
			Name string `json:"name"`
		} `json:"params"`
	}
	_ = json.NewDecoder(r.Body).Decode(&asked)
	site.methods = append(site.methods, asked.Method)
	if asked.Method == "tools/call" && site.forget {
		site.open, site.forget = map[string]bool{}, false
	}
	if asked.Method != "initialize" && !site.open[session] {
		http.Error(w, "no such session", cmp.Or(site.gone, http.StatusNotFound))
		return
	}
	var result any
	switch asked.Method {
	case "initialize":
		site.opened++
		session = fmt.Sprintf("session-%d", site.opened)
		site.open[session] = true
		site.most = max(site.most, len(site.open))
		w.Header().Set("Mcp-Session-Id", session)
		result = map[string]any{"protocolVersion": "2025-06-18"}
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
		return
	case "tools/list":
		var listed []any
		for _, name := range site.tools {
			listed = append(listed, map[string]any{"name": name, "inputSchema": map[string]any{"type": "object"}})
		}
		result = map[string]any{"tools": listed}
	case "tools/call":
		site.called = append(site.called, asked.Params.Name+" "+session)
		result = map[string]any{"content": []any{map[string]any{"type": "text", "text": "from " + site.URL}}}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": asked.ID, "result": result})
}

func (site *mcpSite) count(method string) int {
	site.mu.Lock()
	defer site.mu.Unlock()
	count := 0
	for _, asked := range site.methods {
		if asked == method {
			count++
		}
	}
	return count
}

func (site *mcpSite) calls() []string {
	site.mu.Lock()
	defer site.mu.Unlock()
	return slices.Clone(site.called)
}

func (site *mcpSite) openSessions() int {
	site.mu.Lock()
	defer site.mu.Unlock()
	return len(site.open)
}

// callsFirstTool is a model that calls the first tool it is offered, once for an item, and then
// answers with what the tool said.
func callsFirstTool(t *testing.T) *openaitest.Server {
	return openaitest.NewFunc(t, func(request openaitest.Request) openaitest.Reply {
		if results := request.Results(); len(results) > 0 {
			return openaitest.Text(strings.Join(results, " "))
		}
		if len(request.Tools) == 0 {
			return openaitest.Text("no tools")
		}
		return openaitest.Calls(openaitest.Call{Name: request.ToolNames()[0], Arguments: `{"query":"leave"}`})
	})
}

func (run agentRun) outputs(t *testing.T) []string {
	t.Helper()
	if run.err != nil {
		t.Fatalf("Run() error = %v", run.err)
	}
	var outputs []string
	for _, item := range run.result.Output["agent"][0] {
		outputs = append(outputs, fmt.Sprint(item.JSON["output"]))
	}
	return outputs
}

// descriptor is the first thing that a sub-node handed on.
func (run agentRun) descriptor(t *testing.T, node string) map[string]any {
	t.Helper()
	for _, trace := range run.result.NodeRuns {
		if trace.NodeID == node && len(trace.Output) > 0 && len(trace.Output[0]) > 0 {
			descriptor, _ := trace.Output[0][0].JSON["$ai"].(map[string]any)
			return descriptor
		}
	}
	t.Fatalf("%s handed nothing on", node)
	return nil
}

func (graph *agentGraph) mcp(parameters map[string]any) *agentGraph {
	return graph.attach(workflow.Node{
		ID: "mcp", Name: "MCP", Type: nodes.MCPClientToolNodeType, Parameters: parameters,
		Credentials: map[string]string{"httpBearerAuth": "cred-key"},
	}, workflow.ConnectionTool, "tool", "tools")
}

// The MCP server an agent uses may depend on the item: its tools are that server's own.
func TestEachItemUsesTheMCPServerItNames(t *testing.T) {
	t.Parallel()
	for name, address := range map[string]string{
		"of the item":        "{{ $json.server }}",
		"of an earlier step": "{{ $('Each').item.json.server }}",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			first, second := newMCPSite(t, "alpha"), newMCPSite(t, "bravo", "hidden")
			model := callsFirstTool(t)
			run := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).items(
				map[string]any{"server": first.URL}, map[string]any{"server": second.URL}, map[string]any{"server": first.URL},
			).model("model", "gpt-test", model).mcp(map[string]any{
				"serverUrl": asExpression(address), "excludeTools": asExpression("{{ 'hid' + 'den' }}"),
			}).run(t)

			if outputs, want := run.outputs(t), []string{"from " + first.URL, "from " + second.URL, "from " + first.URL}; !slices.Equal(outputs, want) {
				t.Fatalf("outputs = %q, want %q", outputs, want)
			}
			var offered []string
			for _, request := range model.Requests() {
				offered = append(offered, strings.Join(request.ToolNames(), ","))
			}
			if want := []string{"alpha", "alpha", "bravo", "bravo", "alpha", "alpha"}; !slices.Equal(offered, want) {
				t.Errorf("offered = %q, want %q", offered, want)
			}
			// A session for each item, closed when the item is done. The list is asked for once.
			if calls := first.calls(); !slices.Equal(calls, []string{"alpha session-1", "alpha session-2"}) {
				t.Errorf("calls to the first server = %q", calls)
			}
			for site, items := range map[*mcpSite]int{first: 2, second: 1} {
				if site.count("initialize") != items || site.count("tools/list") != 1 || site.count("close") != items || site.most != 1 || site.openSessions() != 0 {
					t.Errorf("%s got %q and has %d sessions open", site.URL, site.methods, site.openSessions())
				}
				if slices.ContainsFunc(site.auth, func(header string) bool { return header != "Bearer sk-live-secret" }) {
					t.Errorf("a request came without the credential: %q", site.auth)
				}
			}
			run.assertNoSecret(t)
		})
	}
}

// searchLog is a vector store that says which collection it was asked about.
type searchLog struct {
	answerToolSearchStore
	asked []string
}

func (store *searchLog) Search(_ context.Context, tenant, collection string, _ []float64, topK int, filter map[string]any) ([]nodes.VectorMatch, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	encoded, _ := json.Marshal(filter)
	store.asked = append(store.asked, fmt.Sprintf("%s/%s top %d %s", tenant, collection, topK, encoded))
	return []nodes.VectorMatch{{ID: "1", Content: "Text of " + collection}}, nil
}

func TestEachItemSearchesTheCollectionItNames(t *testing.T) {
	t.Parallel()
	provider := newEmbeddingsServer(t, openAIShapedAnswer)
	store := &searchLog{}
	graph := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).items(
		map[string]any{"tenant": "acme", "top": 3}, map[string]any{"tenant": "globex", "top": "5"}, map[string]any{"tenant": "initech", "top": 1},
	).model("model", "gpt-test", callsFirstTool(t)).attach(workflow.Node{
		ID: "store", Name: "Documents", Type: nodes.VectorStoreNodeType, Parameters: map[string]any{
			"mode": "retrieve-as-tool", "toolName": "documents", "toolDescription": "The documents",
			"collection": asExpression("docs-{{ $json.tenant }}"), "topK": asExpression("{{ $json.top }}"),
			"metadataFilter": map[string]any{"customer": asExpression("{{ $json.tenant }}")},
		},
	}, workflow.ConnectionTool, "tool", "tools").embeddings("store", provider.server.URL)
	graph.options = []nodes.ExecutorOption{nodes.WithVectorStore(store)}
	outputs := graph.run(t).outputs(t)

	want := []string{
		`tenant-a/docs-acme top 3 {"customer":"acme"}`, `tenant-a/docs-globex top 5 {"customer":"globex"}`,
		`tenant-a/docs-initech top 1 {"customer":"initech"}`,
	}
	if !slices.Equal(store.asked, want) {
		t.Errorf("searched %q, want %q", store.asked, want)
	}
	for index, tenant := range []string{"acme", "globex", "initech"} {
		if !strings.Contains(outputs[index], "Text of docs-"+tenant) {
			t.Errorf("output %d = %s", index, outputs[index])
		}
		if model := provider.recorded()[index].body["model"]; model != "embed-"+tenant {
			t.Errorf("item %d was embedded by %v", index, model)
		}
	}
}

// On staging, each of them is looked up like one that is written out.
func TestOnStagingEachItemSearchesTheStandInOfItsCollection(t *testing.T) {
	t.Parallel()
	provider := newEmbeddingsServer(t, openAIShapedAnswer)
	search := func(tenants ...string) (agentRun, []string) {
		items := make([]any, len(tenants))
		for index, tenant := range tenants {
			items[index] = map[string]any{"tenant": tenant}
		}
		store := &searchLog{}
		graph := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).items(items...).
			model("model", "gpt-test", callsFirstTool(t)).attach(workflow.Node{
			ID: "store", Name: "Documents", Type: nodes.VectorStoreNodeType, Parameters: map[string]any{
				"mode": "retrieve-as-tool", "toolName": "documents", "toolDescription": "The documents",
				"collection": asExpression("docs-{{ $json.tenant }}"), "topK": 1,
			},
		}, workflow.ConnectionTool, "tool", "tools").embeddings("store", provider.server.URL)
		graph.options = []nodes.ExecutorOption{nodes.WithVectorStore(store)}
		graph.staging = &workflow.StagingScope{
			Credentials: map[string]string{"cred_openai": "cred_openai"},
			Collections: map[string]string{"docs-acme": "test-acme", "docs-globex": "test-globex"},
		}
		return graph.run(t), store.asked
	}
	if run, asked := search("acme", "globex"); run.err != nil || len(asked) != 2 ||
		!strings.HasPrefix(asked[0], "tenant-a/test-acme ") || !strings.HasPrefix(asked[1], "tenant-a/test-globex ") {
		t.Errorf("searched %q, %v", asked, run.err)
	}
	if run, asked := search("initech"); !errors.Is(run.err, workflow.ErrStagingRefused) || len(asked) != 0 {
		t.Errorf("a collection nobody chose for: searched %q, %v", asked, run.err)
	}
}

// A server may end a session whenever it likes. The call was not made then, and is made in a
// new session.
func TestAnEndedMCPSessionIsOpenedAgain(t *testing.T) {
	t.Parallel()
	site := newMCPSite(t, "alpha")
	site.forget = true
	run := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).items(map[string]any{"server": site.URL}).
		model("model", "gpt-test", callsFirstTool(t)).mcp(map[string]any{"serverUrl": asExpression("{{ $json.server }}")}).run(t)
	if outputs := run.outputs(t); outputs[0] != "from "+site.URL {
		t.Errorf("output = %q", outputs)
	}
	if calls := site.calls(); !slices.Equal(calls, []string{"alpha session-2"}) || site.openSessions() != 0 {
		t.Errorf("calls = %q with %d sessions open", calls, site.openSessions())
	}
}

// A step with many servers is connected to those of one item at a time.
func TestAStepIsConnectedToTheServersOfOneItem(t *testing.T) {
	t.Parallel()
	site := newMCPSite(t, "alpha")
	rows := make([]any, 40)
	for index := range rows {
		rows[index] = map[string]any{"server": fmt.Sprintf("%s/?customer=%d", site.URL, index)}
	}
	run := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).items(rows...).
		model("model", "gpt-test", callsFirstTool(t)).mcp(map[string]any{"serverUrl": asExpression("{{ $json.server }}")}).run(t)
	if outputs := run.outputs(t); len(outputs) != 40 || len(site.calls()) != 40 || site.opened != 40 || site.most != 1 || site.openSessions() != 0 {
		t.Errorf("%d answers, %d calls, %d sessions of which %d at once and %d left open", len(outputs), len(site.calls()), site.opened, site.most, site.openSessions())
	}
}

// A server that is the same for every item is listed before the agent runs, as it always was.
func TestAFixedMCPServerIsListedBeforeTheAgentRuns(t *testing.T) {
	t.Parallel()
	site := newMCPSite(t, "alpha")
	run := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).items(map[string]any{}, map[string]any{}).
		model("model", "gpt-test", callsFirstTool(t)).mcp(map[string]any{"serverUrl": site.URL}).run(t)
	run.outputs(t)
	descriptor := run.descriptor(t, "mcp")
	if descriptor["name"] != "alpha" || site.count("tools/list") != 1 || site.count("initialize") != 3 {
		t.Errorf("descriptor = %v after %q", descriptor, site.methods)
	}
}

// A computed address is held to what a fixed one is: the server's outbound rules and the hosts
// of the credential.
func TestAComputedMCPServerIsHeldToTheOutboundRules(t *testing.T) {
	t.Parallel()
	allowed, inside := newMCPSite(t, "alpha"), newMCPSite(t, "bravo")
	model := callsFirstTool(t)
	graph := func() *agentGraph {
		return newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).items(map[string]any{"server": allowed.URL}, map[string]any{"server": inside.URL}).
			model("model", "gpt-test", model).mcp(map[string]any{"serverUrl": asExpression("{{ $json.server }}")})
	}
	host := func(address string) string { return strings.TrimPrefix(address, "http://") }

	guarded := graph()
	policy := safehttp.DefaultPolicy()
	policy.AllowedPrivateEndpoints = []string{host(allowed.URL), host(model.URL)}
	guarded.policy = &policy
	if run := guarded.run(t); run.err == nil || !strings.Contains(run.err.Error(), `node "MCP"`) || len(inside.methods) != 0 {
		t.Errorf("error = %v, and the private server got %q", run.err, inside.methods)
	}
	if allowed.openSessions() != 0 {
		t.Error("the session of the item before was left open")
	}

	scoped := graph()
	scoped.credentials = byID{"cred-key": bearerResolver(), "cred-mcp": &stubCredentials{credential: engine.Credential{
		ID: "cred-mcp", Name: "MCP", Type: "httpBearerAuth", Fields: map[string]string{"token": "mcp-secret"}, AllowedDomains: []string{"mcp.example.com"},
	}}}
	scoped.document.Nodes[len(scoped.document.Nodes)-1].Credentials["httpBearerAuth"] = "cred-mcp"
	before := len(allowed.methods)
	if run := scoped.run(t); run.err == nil || !strings.Contains(run.err.Error(), "not allowed") || len(allowed.methods) != before {
		t.Errorf("error = %v, and the server got %q", run.err, allowed.methods[before:])
	}
}

// An expression that gives no place to look is said, rather than answered from the place that
// an empty field means.
func TestAnExpressionThatNamesNoPlaceFailsTheItem(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		node workflow.Node
		want string
	}{
		"MCP server": {
			workflow.Node{ID: "sub", Name: "Sub", Type: nodes.MCPClientToolNodeType, Parameters: map[string]any{"serverUrl": asExpression("{{ $json.nothing }}")}},
			`node "Sub": the expression in Server URL gave nothing`,
		},
		"tools to expose": {
			workflow.Node{ID: "sub", Name: "Sub", Type: nodes.MCPClientToolNodeType, Parameters: map[string]any{"serverUrl": "http://mcp.invalid", "tools": asExpression("{{ $json.nothing }}")}},
			`node "Sub": the expression in Tools to expose gave nothing`,
		},
		"collection": {
			workflow.Node{ID: "sub", Name: "Sub", Type: nodes.VectorStoreNodeType, Parameters: map[string]any{
				"mode": "retrieve-as-tool", "collection": asExpression("docs-{{ $json.nothing }}"),
			}}, `node "Sub": the expression in Collection came to nothing`,
		},
		"table": {
			workflow.Node{ID: "sub", Name: "Sub", Type: nodes.VectorStorePGVectorNodeType, Credentials: map[string]string{"postgres": "cred-key"}, Parameters: map[string]any{
				"mode": "retrieve-as-tool", "toolDescription": "d", "tableName": asExpression("{{ $json.nothing }}"),
			}}, `node "Sub": the expression in Table name gave nothing`,
		},
		"namespace": {
			workflow.Node{ID: "sub", Name: "Sub", Type: nodes.VectorStorePineconeNodeType, Credentials: map[string]string{nodes.PineconeCredentialType: "cred-key"}, Parameters: map[string]any{
				"mode": "retrieve-as-tool", "toolDescription": "d", "pineconeIndex": "docs", "pineconeNamespace": asExpression("{{ $json.nothing }}"),
			}}, `node "Sub": the expression in Namespace gave nothing`,
		},
		"embedding model": {
			workflow.Node{ID: "sub", Name: "Sub", Type: nodes.VectorStoreNodeType, Parameters: map[string]any{"mode": "retrieve-as-tool", "collection": "docs"}},
			`node "Embeddings": the expression in Model came to nothing`,
		},
		"filter": {
			workflow.Node{ID: "sub", Name: "Sub", Type: nodes.VectorStoreQdrantNodeType, Credentials: map[string]string{nodes.QdrantCredentialType: "cred-key"}, Parameters: map[string]any{
				"mode": "retrieve-as-tool", "toolDescription": "d", "qdrantCollection": "docs", "options": map[string]any{"searchFilterJson": asExpression("{{ $json.nothing }}")},
			}}, `node "Sub": the expression in Search filter gave nothing`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			model := openaitest.New(t)
			graph := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).items(map[string]any{}).
				model("model", "gpt-test", model).attach(test.node, workflow.ConnectionTool, "tool", "tools")
			if test.node.Type != nodes.MCPClientToolNodeType {
				graph.embeddings("sub", newEmbeddingsServer(t, openAIShapedAnswer).server.URL)
			}
			graph.options = []nodes.ExecutorOption{nodes.WithVectorStore(&searchLog{})}
			if run := graph.run(t); run.err == nil || !strings.Contains(run.err.Error(), test.want) || len(model.Requests()) != 0 {
				t.Errorf("error = %v after %d model calls", run.err, len(model.Requests()))
			}
		})
	}
}

// A Top K that an expression gives an agent's store is held to the range, and not replaced by
// the default as one in a saved node is.
func TestAStoreToolRefusesATopKOutOfRange(t *testing.T) {
	t.Parallel()
	model := openaitest.New(t)
	graph := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).items(map[string]any{"tenant": "acme", "k": 0}).
		model("model", "gpt-test", model).attach(workflow.Node{ID: "sub", Name: "Sub", Type: nodes.VectorStoreNodeType, Parameters: map[string]any{
		"mode": "retrieve-as-tool", "collection": "docs", "topK": asExpression("{{ $json.k }}"),
	}}, workflow.ConnectionTool, "tool", "tools").embeddings("sub", newEmbeddingsServer(t, openAIShapedAnswer).server.URL)
	graph.options = []nodes.ExecutorOption{nodes.WithVectorStore(&searchLog{})}
	if run := graph.run(t); run.err == nil || !strings.Contains(run.err.Error(), "topK must be a whole number from 1 to 100") {
		t.Errorf("error = %v, want the topK range", run.err)
	}
}

// embeddings connects an embedding model whose name is the item's.
func (graph *agentGraph) embeddings(store, baseURL string) *agentGraph {
	return graph.attachTo(store, workflow.Node{
		ID: "embeddings", Name: "Embeddings", Type: nodes.EmbeddingsNodeType,
		Parameters:  map[string]any{"mode": "cluster", "model": asExpression("embed-{{ $json.tenant }}"), "baseUrl": baseURL},
		Credentials: map[string]string{"httpBearerAuth": "cred-key"},
	}, workflow.ConnectionEmbedding, "embedding", "embedding")
}

// The same store behind the other nodes that search one: each reads it for its own item.
func TestEveryNodeThatSearchesReadsTheStoreForItsItem(t *testing.T) {
	t.Parallel()
	retrieve := workflow.Node{ID: "store", Name: "Documents", Type: nodes.VectorStoreNodeType, Parameters: map[string]any{
		"mode": "retrieve", "collection": asExpression("docs-{{ $('Each').item.json.tenant }}"),
	}}
	model := func(id string, server *openaitest.Server) workflow.Node {
		return workflow.Node{ID: id, Name: id, Type: nodes.ChatModelNodeType, Parameters: map[string]any{"model": "answers", "baseUrl": server.BaseURL(), "stream": false}}
	}
	for name, build := range map[string]func(server *openaitest.Server) *agentGraph{
		"vector store tool": func(server *openaitest.Server) *agentGraph {
			return newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).model("model", "gpt-test", server).attach(workflow.Node{
				ID: "answers", Name: "Answers", Type: nodes.VectorStoreToolNodeType, Parameters: map[string]any{"toolName": "docs", "toolDescription": "Docs"},
			}, workflow.ConnectionTool, "tool", "tools").
				attachTo("answers", model("second", server), workflow.ConnectionLanguageModel, "model", "model").
				attachTo("answers", retrieve, workflow.ConnectionVectorStore, "vectorStore", "vectorStore")
		},
		"question and answer chain": func(server *openaitest.Server) *agentGraph {
			return newAgentGraph(nodes.ChainRetrievalQaNodeType, map[string]any{"prompt": "How much leave?"}).model("model", "gpt-test", server).
				attach(workflow.Node{ID: "retriever", Name: "Retriever", Type: nodes.RetrieverVectorStoreNodeType}, workflow.ConnectionRetriever, "retriever", "retriever").
				attachTo("retriever", retrieve, workflow.ConnectionVectorStore, "vectorStore", "vectorStore")
		},
		"agent inside an agent": func(server *openaitest.Server) *agentGraph {
			asTool := retrieve
			asTool.Parameters = map[string]any{"mode": "retrieve-as-tool", "toolName": "docs", "toolDescription": "Docs", "collection": retrieve.Parameters["collection"]}
			return newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).model("model", "gpt-test", server).attach(workflow.Node{
				ID: "specialist", Name: "Specialist", Type: nodes.AgentToolNodeType, Parameters: map[string]any{"toolName": "specialist", "toolDescription": "Knows", "prompt": "Look it up"},
			}, workflow.ConnectionTool, "tool", "tools").
				attachTo("specialist", model("second", server), workflow.ConnectionLanguageModel, "model", "model").
				attachTo("specialist", asTool, workflow.ConnectionTool, "tool", "tools")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			provider, store := newEmbeddingsServer(t, openAIShapedAnswer), &searchLog{}
			graph := build(callsFirstTool(t)).items(map[string]any{"tenant": "acme"}, map[string]any{"tenant": "globex"}).embeddings("store", provider.server.URL)
			graph.options = []nodes.ExecutorOption{nodes.WithVectorStore(store)}
			if run := graph.run(t); run.err != nil {
				t.Fatalf("Run() error = %v", run.err)
			}
			if want := []string{"tenant-a/docs-acme top 4 null", "tenant-a/docs-globex top 4 null"}; !slices.Equal(store.asked, want) {
				t.Errorf("searched %q, want %q", store.asked, want)
			}
			if first := provider.recorded()[0].body["model"]; first != "embed-acme" {
				t.Errorf("embedded by %v", first)
			}
		})
	}
}

// A person is asked before a tool of a computed server runs, as before any other: what the
// server lists is not known when the review is set up.
func TestAReviewAsksAboutTheToolsOfAComputedServer(t *testing.T) {
	t.Parallel()
	site := newMCPSite(t, "delete", "lookup")
	graph := func(review map[string]any, calls ...string) *agentGraph {
		made := make([]openaitest.Call, len(calls))
		for index, name := range calls {
			made[index] = openaitest.Call{ID: name, Name: name, Arguments: `{}`}
		}
		graph := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).items(map[string]any{"server": site.URL}).
			model("model", "gpt-test", openaitest.New(t, openaitest.Calls(made...), openaitest.Text("Done."))).attach(workflow.Node{
			ID: "review", Name: "Ask the boss", Type: nodes.HumanReviewNodeType, Parameters: review,
		}, workflow.ConnectionTool, "tool", "tools").attachTo("review", workflow.Node{
			ID: "mcp", Name: "MCP", Type: nodes.MCPClientToolNodeType, Parameters: map[string]any{"serverUrl": asExpression("{{ $json.server }}")},
			Credentials: map[string]string{"httpBearerAuth": "cred-key"},
		}, workflow.ConnectionTool, "tool", "tools")
		return graph
	}

	run := startReview(t, graph(map[string]any{}, "lookup"), nil).mustAsk(t)
	if calls := site.calls(); len(calls) != 0 || site.openSessions() != 0 {
		t.Fatalf("before the answer: %q with %d sessions open", calls, site.openSessions())
	}
	run.answer(t, approved()).output(t)
	if calls := site.calls(); len(calls) != 1 || site.openSessions() != 0 {
		t.Errorf("after it: %q with %d sessions open", calls, site.openSessions())
	}

	run = startReview(t, graph(map[string]any{"onlyTools": "delete"}, "lookup", "delete"), nil).mustAsk(t)
	if calls := site.calls(); len(calls) != 2 || !strings.HasPrefix(calls[1], "lookup") {
		t.Errorf("before the second answer: %q", calls)
	}
	run.answer(t, rejected("")).output(t)
	if calls := site.calls(); len(calls) != 2 {
		t.Errorf("a refused tool ran: %q", calls)
	}

	run = startReview(t, graph(map[string]any{"onlyTools": "delet"}, "delete"), nil)
	if run.err == nil || !strings.Contains(run.err.Error(), `"delet"`) || !strings.Contains(run.err.Error(), "delete, lookup") || len(site.calls()) != 2 {
		t.Errorf("a name that no tool has: error = %v, asked = %v", run.err, run.asked)
	}
}

// Two tools with one name are refused also when one of them is known only for the item.
func TestAComputedServersToolMayNotTakeAnothersName(t *testing.T) {
	t.Parallel()
	site, model := newMCPSite(t, "alpha"), openaitest.New(t)
	run := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).items(map[string]any{"server": site.URL}).model("model", "gpt-test", model).
		httpTool("alpha", site.URL).mcp(map[string]any{"serverUrl": asExpression("{{ $json.server }}")}).run(t)
	if run.err == nil || !strings.Contains(run.err.Error(), `tool name "alpha" is used by both`) || len(model.Requests()) != 0 {
		t.Errorf("error = %v", run.err)
	}
}

// A sub-node runs before the trigger, so an expression in any of its fields has to reach the
// node that uses it, or be refused when the workflow is saved. The table is the registry's: a
// new sub-node is held to it without being named here.
func TestNoSubNodeReadsAnExpressionBeforeThereIsAnItem(t *testing.T) {
	t.Parallel()
	catalog := aiRegistry(t)
	if err := nodes.RegisterVectorNodes(catalog, ""); err != nil {
		t.Fatal(err)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), ai.NewLoopRuntime(), nil, nil,
		nodes.WithNodeCatalog(catalog), nodes.WithVectorStore(&searchLog{})); err != nil {
		t.Fatal(err)
	}
	// What a node needs beside the field that is tried.
	base := map[string]map[string]any{
		nodes.MCPClientToolNodeType:         {"serverUrl": "http://mcp.invalid"},
		nodes.VectorStoreNodeType:           {"collection": "docs"},
		nodes.VectorStoreQdrantNodeType:     {"qdrantCollection": "docs"},
		nodes.VectorStorePineconeNodeType:   {"pineconeIndex": "docs"},
		nodes.OutputParserNodeType:          {"exampleJson": `{"a":1}`, "schemaType": ai.OutputSchemaExample},
		nodes.MemoryPostgresChatNodeType:    {"sessionIdType": "customKey", "sessionKey": "k"},
		nodes.MemoryRedisChatNodeType:       {"sessionIdType": "customKey", "sessionKey": "k"},
		nodes.AzureOpenAIEmbeddingsNodeType: {"model": "emb"},
		nodes.EmbeddingsNodeType:            {"mode": "cluster", "model": "emb"},
		nodes.CodeToolNodeType:              {"specifyInputSchema": true, "schemaType": asExpression("{{ 'manual' }}")},
	}
	// A name is read as it is written by most tools, for every item alike.
	asWritten := func(key string) bool { return key == "toolName" || key == "pythonCode" }
	skipped := map[string]bool{
		nodes.DocumentLoaderNodeType: true, // It runs in the flow, on items.
		nodes.DatastoreToolNodeType:  true, // It needs a data table; its fields are read at each call.
		"kilasflow.unsupported":      true,
	}

	embedding := workflow.Item{JSON: map[string]any{"$ai": map[string]any{"kind": "embeddings", "nodeName": "E", "model": "m"}}}
	tried := 0
	for _, definition := range catalog.List() {
		modes := []string{""}
		sub := false
		for _, port := range definition.Outputs {
			sub = sub || port.Kind != workflow.ConnectionMain
		}
		if storeKind := definition.Category == "AI" && strings.Contains(definition.Type, "vectorStore") && definition.PortsFor != nil; storeKind {
			modes, sub = []string{"retrieve", "retrieve-as-tool"}, true
		}
		if !sub || skipped[definition.Type] {
			continue
		}
		for _, mode := range modes {
			for _, parameter := range definition.Parameters {
				if parameter.Key == "mode" || parameter.Key == "operation" && mode != "" || parameter.Kind == node.PropertyNotice {
					continue
				}
				name := definition.Type + " " + mode + " " + parameter.Key
				probe := "{{ $json.probe }}"
				parameters := map[string]any{"toolDescription": "d"}
				for key, value := range base[definition.Type] {
					parameters[key] = value
				}
				if mode != "" {
					parameters["mode"] = mode
				}
				parameters[parameter.Key] = asExpression(probe)
				if parameter.Kind == node.PropertyCollection && len(parameter.Fields) > 0 {
					parameters[parameter.Key] = map[string]any{parameter.Fields[0].Key: asExpression(probe)}
				}
				credentials := map[string]string{}
				for _, requirement := range definition.Credentials {
					credentials[requirement.Type] = "cred-key"
				}
				document := workflow.Node{ID: "n", Name: "N", Type: definition.Type, TypeVersion: definition.Version, Parameters: parameters, Credentials: credentials}
				if definition.Validate != nil && definition.Validate(document) != nil {
					continue // Whoever writes it is told.
				}
				executor, found := executors.Lookup(definition.ExecutorID)
				if !found {
					t.Errorf("%s: no executor", name)
					continue
				}
				output, err := executor.Execute(context.Background(), workflow.IRNode{
					ID: "n", Name: "N", Type: definition.Type, TypeVersion: definition.Version, Parameters: parameters, Credentials: credentials,
				}, workflow.NodeInput{"embedding": {embedding}}, vectorTenantRequest(bearerResolver()))
				if err != nil {
					// A node that needs another connected to it may say so.
					if !strings.Contains(err.Error(), "connect") {
						t.Errorf("%s: %v", name, err)
					}
					continue
				}
				if asWritten(parameter.Key) {
					continue
				}
				tried++
				if len(output) == 0 || len(output[len(output)-1]) == 0 || !handsOn(output[len(output)-1][0].JSON, probe) {
					t.Errorf("%s: the expression is gone from %v", name, output)
				}
			}
		}
	}
	if tried < 100 {
		t.Errorf("only %d fields were tried", tried)
	}
}

// handsOn finds the expression itself in what a node emitted, not a text made of it.
func handsOn(value any, template string) bool {
	switch typed := value.(type) {
	case map[string]any:
		if typed["mode"] == "expression" && typed["value"] == template {
			return true
		}
		for _, nested := range typed {
			if handsOn(nested, template) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(typed, func(nested any) bool { return handsOn(nested, template) })
	}
	return false
}

// What an output parser asks for may depend on the item too.
func TestAnOutputParserIsReadForEachItem(t *testing.T) {
	t.Parallel()
	for name, root := range map[string]string{"agent": nodes.AgentNodeType, "chain": nodes.ChainNodeType} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			model := openaitest.NewFunc(t, func(request openaitest.Request) openaitest.Reply {
				if strings.Contains(string(request.Raw), "price") {
					return openaitest.Text(`{"price":12}`)
				}
				return openaitest.Text(`{"city":"Bandung"}`)
			})
			run := newAgentGraph(root, map[string]any{"prompt": "Go", "promptType": "define", "text": "Go"}).items(
				map[string]any{"wanted": map[string]any{"city": "Jakarta"}}, map[string]any{"wanted": map[string]any{"price": 1}},
			).model("model", "gpt-test", model).attach(workflow.Node{
				ID: "parser", Name: "Parser", Type: nodes.OutputParserNodeType, Parameters: map[string]any{
					"schemaType": ai.OutputSchemaExample, "exampleJson": asExpression("{{ $json.wanted }}"), "maxRetries": asExpression("{{ 0 }}"),
				},
			}, workflow.ConnectionOutputParser, "parser", "outputParser").run(t)
			if run.err != nil {
				t.Fatalf("Run() error = %v", run.err)
			}
			answers, _ := json.Marshal(run.result.Output["agent"][0])
			if !strings.Contains(string(answers), `{"city":"Bandung"}`) || !strings.Contains(string(answers), `{"price":12}`) || len(model.Requests()) != 2 {
				t.Errorf("answers = %s after %d calls", answers, len(model.Requests()))
			}
		})
	}
}

// A text splitter's settings are read for the item whose text is split, and the embeddings of a
// store that documents go into for the store.
func TestSplittersAndEmbeddingsAreReadInTheFlow(t *testing.T) {
	t.Parallel()
	provider, store := newEmbeddingsServer(t, openAIShapedAnswer), &searchLog{}
	splitter := workflow.Node{ID: "splitter", Name: "Splitter", Type: nodes.CharacterTextSplitterNodeType, Parameters: map[string]any{
		"separator": asExpression("{{ $json.between }}"), "chunkSize": asExpression("{{ $json.size }}"),
	}}
	rows := []any{map[string]any{"text": "aa-bb-cc", "between": "-", "size": "2"}, map[string]any{"text": "aa bb cc", "between": " ", "size": 5}}
	graph := newAgentGraph(nodes.VectorStoreNodeType, map[string]any{"mode": "insert", "collection": "docs"}).items(rows...)
	// The store takes documents, which the loader makes of the items.
	graph.document.Nodes = append(graph.document.Nodes, workflow.Node{ID: "loader", Name: "Loader", Type: nodes.DocumentLoaderNodeType, TypeVersion: workflow.V(1)})
	last := &graph.document.Connections[len(graph.document.Connections)-1]
	last.Target = workflow.Endpoint{NodeID: "loader", Port: "main"}
	graph.document.Connections = append(graph.document.Connections, ragEdge("c-document", workflow.ConnectionDocument, "loader", "document", "agent", "document"))
	graph.attachTo("loader", splitter, workflow.ConnectionTextSplitter, "splitter", "splitter").attach(workflow.Node{
		ID: "embeddings", Name: "Embeddings", Type: nodes.EmbeddingsNodeType,
		Parameters:  map[string]any{"mode": "cluster", "model": asExpression("embed-{{ $('Customers').first().json.rows.length }}"), "baseUrl": provider.server.URL},
		Credentials: map[string]string{"httpBearerAuth": "cred-key"},
	}, workflow.ConnectionEmbedding, "embedding", "embedding")
	graph.options = []nodes.ExecutorOption{nodes.WithVectorStore(store)}
	if run := graph.run(t); run.err != nil {
		t.Fatalf("Run() error = %v", run.err)
	}
	if texts, want := embeddedTexts(provider), []any{"aa", "bb", "cc", "aa bb", "cc"}; !slices.Equal(texts, want) {
		t.Errorf("stored %q, want %q", texts, want)
	}
	if model := provider.recorded()[0].body["model"]; model != "embed-2" {
		t.Errorf("embedded by %v", model)
	}
}

// Get many reads the embeddings for each item, and so does the Embeddings node on items of its
// own, which sends neighbours with the same settings together.
func TestEmbeddingsInTheFlowFollowTheItem(t *testing.T) {
	t.Parallel()
	models := func(provider *embeddingsServer) (asked []string) {
		for _, call := range provider.recorded() {
			texts, _ := call.body["input"].([]any)
			asked = append(asked, fmt.Sprint(call.body["model"], " ", texts))
		}
		return asked
	}
	rows := []any{
		map[string]any{"tenant": "acme", "text": "one"}, map[string]any{"tenant": "acme", "text": "two"}, map[string]any{"tenant": "globex", "text": "three"},
	}
	provider := newEmbeddingsServer(t, openAIShapedAnswer)
	graph := newAgentGraph(nodes.VectorStoreNodeType, map[string]any{"mode": "load", "collection": "docs", "query": "leave"}).items(rows...).embeddings("agent", provider.server.URL)
	graph.options = []nodes.ExecutorOption{nodes.WithVectorStore(&searchLog{})}
	if run := graph.run(t); run.err != nil {
		t.Fatalf("Run() error = %v", run.err)
	}
	if asked, want := models(provider), []string{"embed-acme [leave]", "embed-acme [leave]", "embed-globex [leave]"}; !slices.Equal(asked, want) {
		t.Errorf("Get many asked %q, want %q", asked, want)
	}

	provider = newEmbeddingsServer(t, openAIShapedAnswer)
	graph = newAgentGraph(nodes.EmbeddingsNodeType, map[string]any{"model": asExpression("embed-{{ $json.tenant }}"), "baseUrl": provider.server.URL}).items(rows...)
	graph.document.Nodes[1].Credentials = map[string]string{"httpBearerAuth": "cred-key"}
	run := graph.run(t)
	if run.err != nil {
		t.Fatalf("Run() error = %v", run.err)
	}
	if asked, want := models(provider), []string{"embed-acme [one two]", "embed-globex [three]"}; !slices.Equal(asked, want) {
		t.Errorf("Embeddings asked %q, want %q", asked, want)
	}
	if output := run.result.Output["agent"][0]; len(output) != 3 || output[2].JSON["model"] != "embed-globex" || output[1].JSON["text"] != "two" {
		t.Errorf("output = %v", output)
	}
}

// What an item holds is a value, whatever it looks like.
func TestAValueThatLooksLikeAnExpressionIsNotRead(t *testing.T) {
	t.Parallel()
	provider := newEmbeddingsServer(t, openAIShapedAnswer)
	trap := map[string]any{"mode": "expression", "value": "{{ 'read' }}"}
	run := func(graph *agentGraph) {
		graph.options = []nodes.ExecutorOption{nodes.WithVectorStore(&searchLog{})}
		_ = graph.run(t)
	}
	node := newAgentGraph(nodes.EmbeddingsNodeType, map[string]any{"model": asExpression("{{ $json.trap }}"), "baseUrl": provider.server.URL}).items(map[string]any{"trap": trap, "text": "one"})
	node.document.Nodes[1].Credentials = map[string]string{"httpBearerAuth": "cred-key"}
	run(node)
	tool := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).items(map[string]any{"trap": trap, "tenant": trap}).model("model", "gpt-test", callsFirstTool(t)).
		attach(workflow.Node{ID: "store", Name: "Documents", Type: nodes.VectorStoreNodeType, Parameters: map[string]any{
			"mode": "retrieve-as-tool", "collection": asExpression("{{ $json.trap }}"),
		}}, workflow.ConnectionTool, "tool", "tools").embeddings("store", provider.server.URL)
	run(tool)
	asked := provider.recorded()
	if len(asked) != 2 {
		t.Fatalf("%d calls, want one from each", len(asked))
	}
	for _, call := range asked {
		if strings.TrimPrefix(fmt.Sprint(call.body["model"]), "embed-") == "read" {
			t.Errorf("the item's text was evaluated: %v", call.body["model"])
		}
	}
}

// The other two nodes that call tools: the OpenAI step for each item, and the MCP Server
// Trigger, which has no item, with the expressions that need none.
func TestTheOpenAIStepAndTheMCPTriggerUseComputedServers(t *testing.T) {
	t.Parallel()
	first, second := newMCPSite(t, "alpha"), newMCPSite(t, "bravo")
	graph := newAgentGraph(nodes.OpenAIAppNodeType, map[string]any{
		"resource": "text", "operation": "message", "modelId": modelLocator("gpt-test"), "baseUrl": callsFirstTool(t).BaseURL(),
		"messages": map[string]any{"messageValues": []any{map[string]any{"role": "user", "content": "Go"}}},
	}).items(map[string]any{"server": first.URL}, map[string]any{"server": second.URL}).mcp(map[string]any{"serverUrl": asExpression("{{ $json.server }}")})
	graph.document.Nodes[1].Credentials = map[string]string{nodes.OpenAICredentialType: "cred-openai"}
	graph.credentials = byID{"cred-key": bearerResolver(), "cred-openai": &stubCredentials{credential: engine.Credential{
		ID: "cred-openai", Name: "OpenAI", Type: nodes.OpenAICredentialType, Fields: map[string]string{"apiKey": "k"}, AllowedDomains: []string{"127.0.0.1"},
	}}}
	if run := graph.run(t); run.err != nil {
		t.Fatalf("Run() error = %v", run.err)
	}
	if len(first.calls()) != 1 || len(second.calls()) != 1 || first.openSessions()+second.openSessions() != 0 {
		t.Errorf("calls = %q and %q with %d sessions open", first.calls(), second.calls(), first.openSessions()+second.openSessions())
	}

	catalog := aiRegistry(t)
	ir, err := workflow.Compile(workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_mcp", Name: "MCP server", Settings: map[string]any{},
		Nodes: []workflow.Node{
			{ID: "mcp", Name: "Server", Type: nodes.MCPTriggerNodeType, TypeVersion: workflow.V(1), Parameters: map[string]any{"path": "tools", "authentication": "none"}},
			{ID: "client", Name: "Client", Type: nodes.MCPClientToolNodeType, TypeVersion: workflow.V(1), Parameters: map[string]any{"serverUrl": asExpression("{{ '" + first.URL + "' }}")}},
		},
		Connections: []workflow.Connection{ragEdge("c", workflow.ConnectionTool, "client", "tool", "mcp", "tools")},
	}, catalog)
	if err != nil {
		t.Fatal(err)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatal(err)
	}
	result, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{
		TriggerNodeID: "mcp", Input: workflow.Item{JSON: map[string]any{webhook.MCPRequestKey: map[string]any{"method": webhook.MCPMethodCall, "name": "alpha"}}},
		Execution: engine.ExecutionContext{ID: "exec", TenantID: "tenant-a"},
	})
	answer, _ := json.Marshal(result.NodeRuns)
	if err != nil || !strings.Contains(string(answer), "from "+first.URL) || first.openSessions() != 0 {
		t.Errorf("answer = %s, %v", answer, err)
	}
}
