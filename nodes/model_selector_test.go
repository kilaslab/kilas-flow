package nodes_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/ai/openaitest"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// Model Selector: rules that choose which chat model answers each item.

// whenPlanIs is a rule that holds for the items of one plan.
func whenPlanIs(model, plan string) map[string]any {
	return map[string]any{"modelIndex": model, "conditions": map[string]any{
		"combinator": "and",
		"conditions": []any{map[string]any{
			"leftValue": map[string]any{"mode": "expression", "value": "{{ $json.plan }}"},
			"operator":  map[string]any{"type": "string", "operation": "equals"}, "rightValue": plan,
		}},
	}}
}

func selectorParameters(rules ...any) map[string]any {
	return map[string]any{"numberInputs": float64(2), "rules": map[string]any{"rule": rules}}
}

// selector adds a Model Selector to a node's model input, with one model of
// its own for each name.
func (graph *agentGraph) selector(target, port string, parameters map[string]any, server *openaitest.Server, names ...string) *agentGraph {
	id := target + "-" + port + "-selector"
	graph.attachTo(target, workflow.Node{ID: id, Name: "Choose " + port, Type: nodes.ModelSelectorNodeType, Parameters: parameters}, workflow.ConnectionLanguageModel, "model", port)
	for index, name := range names {
		graph.attachTo(id, workflow.Node{
			ID: name, Name: name, Type: nodes.ChatModelNodeType,
			Parameters:  map[string]any{"model": name, "baseUrl": server.BaseURL(), "stream": false, "options": map[string]any{"maxRetries": float64(0)}},
			Credentials: map[string]string{"httpBearerAuth": "cred-key"},
		}, workflow.ConnectionLanguageModel, "model", fmt.Sprintf("model%d", index+1))
	}
	return graph
}

// customers makes the root answer one item for each plan.
func (graph *agentGraph) customers(plans ...string) *agentGraph {
	rows := make([]any, 0, len(plans))
	for _, plan := range plans {
		rows = append(rows, map[string]any{"plan": plan, "chatInput": "I am on " + plan})
	}
	return graph.items(rows...)
}

// items makes the root answer one item for each row.
func (graph *agentGraph) items(rows ...any) *agentGraph {
	raw, _ := json.Marshal(map[string]any{"rows": rows})
	graph.document.Nodes = append(graph.document.Nodes,
		workflow.Node{ID: "customers", Name: "Customers", Type: "kilasflow.set", TypeVersion: workflow.V(1), Parameters: map[string]any{"mode": "raw", "include": "none", "jsonOutput": string(raw)}},
		workflow.Node{ID: "each", Name: "Each", Type: "kilasflow.splitOut", TypeVersion: workflow.V(1), Parameters: map[string]any{"fieldToSplitOut": "rows"}},
	)
	main := func(id, from, to string) workflow.Connection {
		return workflow.Connection{ID: id, Kind: workflow.ConnectionMain, Source: workflow.Endpoint{NodeID: from, Port: "main"}, Target: workflow.Endpoint{NodeID: to, Port: "main"}}
	}
	graph.document.Connections[0] = main("c-main", "trigger", "customers")
	graph.document.Connections = append(graph.document.Connections, main("c-each", "customers", "each"), main("c-root", "each", "agent"))
	return graph
}

func modelsAsked(server *openaitest.Server) []string {
	var names []string
	for _, request := range server.Requests() {
		names = append(names, request.Model)
	}
	return names
}

// Every node that asks a chat model asks the one its selector chooses, item by
// item.
func TestEachItemIsAnsweredByTheModelItsRuleNames(t *testing.T) {
	t.Parallel()
	expression := func(text string) map[string]any { return map[string]any{"mode": "expression", "value": text} }
	question := expression("{{ $json.chatInput }}")
	for name, root := range map[string]struct {
		kind       string
		version    int
		parameters map[string]any
		answer     string
	}{
		"agent":                {nodes.AgentNodeType, 1, map[string]any{"prompt": question}, "fine"},
		"llm chain":            {nodes.ChainNodeType, 1, map[string]any{"prompt": question}, "fine"},
		"extractor":            {nodes.InformationExtractorNodeType, 1, map[string]any{"attributes": map[string]any{"values": []any{map[string]any{"name": "topic", "type": "string"}}}}, `{"topic":"plans"}`},
		"classifier":           {nodes.TextClassifierNodeType, 1, map[string]any{"categories": map[string]any{"values": []any{map[string]any{"category": "sales"}}}}, `{"classification":"sales"}`},
		"summary":              {nodes.ChainSummarizationNodeType, 1, map[string]any{"operationMode": nodes.SummaryModePerItem}, "short"},
		"summary, version 2":   {nodes.ChainSummarizationNodeType, 2, map[string]any{}, "short"},
		"question and answer":  {nodes.ChainRetrievalQaNodeType, 1, map[string]any{"prompt": question}, "fine"},
		"sentiment":            {nodes.SentimentAnalysisNodeType, 1, map[string]any{}, `{"sentiment":"positive","score":0.9,"reason":"kind"}`},
		"sentiment, version 2": {nodes.SentimentAnalysisNodeType, 2, map[string]any{}, `{"sentiment":"Positive"}`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			server := openaitest.NewFunc(t, func(openaitest.Request) openaitest.Reply { return openaitest.Text(root.answer) })
			graph := newAgentGraph(root.kind, root.parameters).customers("free", "paid", "free").
				selector("agent", "model", selectorParameters(whenPlanIs("1", "free"), map[string]any{"modelIndex": "2"}), server, "small", "large")
			graph.document.Nodes[1].TypeVersion = workflow.V(root.version)
			run := graph.run(t)
			if run.err != nil {
				t.Fatalf("Run() error = %v", run.err)
			}
			if asked := modelsAsked(server); !slices.Equal(asked, []string{"small", "large", "small"}) {
				t.Errorf("asked %v", asked)
			}
			// The log, which usage is metered from, names the model that answered.
			var logged []string
			for _, entry := range run.log(t).Entries {
				if entry.Kind == "model" {
					logged = append(logged, entry.Name)
				}
			}
			if !slices.Equal(logged, []string{"small", "large", "small"}) {
				t.Errorf("logged %v", logged)
			}
			run.assertNoSecret(t)
		})
	}
}

// The first rule that matches wins, and the ones after it are not read.
func TestTheFirstMatchingRuleChooses(t *testing.T) {
	t.Parallel()
	server := openaitest.New(t, openaitest.Text("fine"))
	broken := map[string]any{"modelIndex": "1", "conditions": map[string]any{"conditions": []any{map[string]any{
		"leftValue": map[string]any{"mode": "expression", "value": "{{ $('Nowhere').item.json.x }}"},
		"operator":  map[string]any{"type": "string", "operation": "equals"}, "rightValue": "x",
	}}}}
	run := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).customers("paid").
		selector("agent", "model", selectorParameters(whenPlanIs("1", "free"), whenPlanIs("2", "paid"), whenPlanIs("1", "paid"), broken), server, "small", "large").run(t)
	run.output(t)
	if asked := modelsAsked(server); !slices.Equal(asked, []string{"large"}) {
		t.Errorf("asked %v", asked)
	}
}

// A rule may work out the model's number.
func TestARulesModelMayBeAnExpression(t *testing.T) {
	t.Parallel()
	server := openaitest.New(t, openaitest.Text("fine"))
	run := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).customers("paid").
		selector("agent", "model", selectorParameters(map[string]any{"modelIndex": map[string]any{"mode": "expression", "value": "{{ $json.plan === 'paid' ? 2 : 1 }}"}}), server, "small", "large").run(t)
	run.output(t)
	if asked := modelsAsked(server); !slices.Equal(asked, []string{"large"}) {
		t.Errorf("asked %v", asked)
	}
}

func TestAnItemNoRuleMatchesFailsBeforeAModelIsAsked(t *testing.T) {
	t.Parallel()
	server := openaitest.New(t)
	run := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).customers("trial").
		selector("agent", "model", selectorParameters(whenPlanIs("1", "free")), server, "small", "large").run(t)
	if run.err == nil || !strings.Contains(run.err.Error(), `"Choose model"`) || !strings.Contains(run.err.Error(), "no rule matches this item") {
		t.Errorf("error = %v", run.err)
	}
	if asked := modelsAsked(server); len(asked) != 0 {
		t.Errorf("asked %v", asked)
	}
}

// A model nobody may use stops the run even when no item would choose it, so
// the mistake shows on the first run and not weeks later.
func TestEveryModelOfASelectorIsCheckedFirst(t *testing.T) {
	t.Parallel()
	server := openaitest.New(t)
	graph := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).
		selector("agent", "model", selectorParameters(map[string]any{"modelIndex": "1"}), server, "small", "large")
	graph.document.Nodes[len(graph.document.Nodes)-1].Parameters["baseUrl"] = "http://%zz"
	run := graph.run(t)
	if run.err == nil || !strings.Contains(run.err.Error(), "base URL") || len(modelsAsked(server)) != 0 {
		t.Errorf("error = %v after asking %v", run.err, modelsAsked(server))
	}
}

// A selector works on the fallback input too, behind another selector, and for
// an agent that is another agent's tool, whose item is the calling agent's.
func TestASelectorWorksWhereverAModelDoes(t *testing.T) {
	t.Parallel()
	t.Run("fallback", func(t *testing.T) {
		t.Parallel()
		server := openaitest.NewFunc(t, func(request openaitest.Request) openaitest.Reply {
			if request.Model == "main" {
				return openaitest.Fail(503, "down")
			}
			return openaitest.Text("fine")
		})
		run := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go", "needsFallback": true}).customers("paid").
			model("model", "main", server).
			selector("agent", "fallbackModel", selectorParameters(whenPlanIs("1", "free"), whenPlanIs("2", "paid")), server, "small", "large").run(t)
		run.output(t)
		if asked := modelsAsked(server); !slices.Equal(asked, []string{"main", "large"}) {
			t.Errorf("asked %v", asked)
		}
	})
	t.Run("nested", func(t *testing.T) {
		t.Parallel()
		server := openaitest.New(t, openaitest.Text("fine"))
		graph := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).customers("paid").
			selector("agent", "model", selectorParameters(whenPlanIs("2", "paid")), server, "small")
		run := graph.selector("agent-model-selector", "model2", selectorParameters(whenPlanIs("2", "paid")), server, "medium", "large").run(t)
		run.output(t)
		if asked := modelsAsked(server); !slices.Equal(asked, []string{"large"}) {
			t.Errorf("asked %v", asked)
		}
	})
	t.Run("agent tool", func(t *testing.T) {
		t.Parallel()
		boss := openaitest.New(t, openaitest.Calls(delegate("librarian", "Sales")), openaitest.Text("Done."), openaitest.Calls(delegate("librarian", "Sales")), openaitest.Text("Done."))
		helpers := openaitest.New(t, openaitest.Text("12"), openaitest.Text("12"))
		graph := bossGraph(boss, nil).customers("paid", "trial").specialist("agent", "librarian", helpers, nil)
		// Its own model gives way to a selector.
		graph.document.Nodes = graph.document.Nodes[:len(graph.document.Nodes)-1]
		graph.document.Connections = graph.document.Connections[:len(graph.document.Connections)-1]
		run := graph.selector("librarian", "model", selectorParameters(whenPlanIs("2", "paid"),
			map[string]any{"modelIndex": map[string]any{"mode": "expression", "value": "{{ $itemIndex }}"}}), helpers, "small", "large").run(t)
		run.output(t)
		if asked := modelsAsked(helpers); !slices.Equal(asked, []string{"large", "small"}) {
			t.Errorf("asked %v", asked)
		}
	})
}

// The chosen model streams when it is set to, as it would on its own.
func TestAChosenModelKeepsItsOwnSettings(t *testing.T) {
	t.Parallel()
	server := openaitest.New(t, openaitest.Text("fine"), openaitest.Text("fine"))
	graph := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).customers("free", "paid").
		selector("agent", "model", selectorParameters(whenPlanIs("1", "free"), whenPlanIs("2", "paid")), server, "small", "large")
	large := graph.document.Nodes[len(graph.document.Nodes)-1].Parameters
	large["stream"], large["options"] = true, map[string]any{"temperature": 0.1, "maxTokens": float64(50)}
	run := graph.run(t)
	run.output(t)
	first, second := server.Requests()[0], server.Requests()[1]
	if first.Stream || first.Temperature != nil || !second.Stream || second.Temperature == nil || *second.Temperature != 0.1 || second.MaxTokens != 50 {
		t.Errorf("small was asked with %s, large with %s", first.Raw, second.Raw)
	}
	deltas := 0
	for _, event := range run.events {
		if event.Name == string(ai.EventModelDelta) {
			deltas++
		}
	}
	if deltas == 0 {
		t.Error("the streaming model's words were not published")
	}
}

func TestAModelSelectorIsRefusedWhenItCannotChoose(t *testing.T) {
	t.Parallel()
	definition, found := aiRegistry(t).Get(nodes.ModelSelectorNodeType, workflow.V(1))
	if !found {
		t.Fatal("the node is not registered")
	}
	rule := map[string]any{"modelIndex": "1"}
	for name, test := range map[string]struct {
		parameters map[string]any
		want       string
	}{
		"no rules":          {map[string]any{}, "at least one rule"},
		"an empty list":     {selectorParameters(), "at least one rule"},
		"a model it lacks":  {selectorParameters(rule, map[string]any{"modelIndex": "3"}), "rule 2: it names model \"3\", but this node has models 1 to 2"},
		"model zero":        {selectorParameters(map[string]any{"modelIndex": "0"}), "rule 1"},
		"one model":         {map[string]any{"numberInputs": float64(1), "rules": selectorParameters(rule)["rules"]}, "from 2 to 10"},
		"eleven models":     {map[string]any{"numberInputs": float64(11), "rules": selectorParameters(rule)["rules"]}, "from 2 to 10"},
		"a broken filter":   {selectorParameters(map[string]any{"modelIndex": "1", "conditions": "x"}), "rule 1"},
		"good":              {selectorParameters(rule, whenPlanIs("2", "paid")), ""},
		"good, as a number": {selectorParameters(map[string]any{"modelIndex": float64(2)}), ""},
	} {
		err := definition.Validate(workflow.Node{ID: "s", Name: "S", Type: nodes.ModelSelectorNodeType, Parameters: test.parameters})
		if test.want == "" && err != nil || test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)) {
			t.Errorf("%s: error = %v, want %q", name, err, test.want)
		}
	}
}

// A vector store tool answers with a model of its own, which may be a
// selector's: the rules read the item the agent is working on.
func TestAVectorStoreToolAnswersWithTheChosenModel(t *testing.T) {
	t.Parallel()
	provider := newAnswerToolProvider(t, []string{
		assistantToolCalls(`{"name":"hr_policies","arguments":"{\"query\":\"How many days of leave?\"}"}`),
		assistantAnswer("Twenty days."),
		assistantAnswer("You get 20 days."),
	})
	document := answerToolDocument(provider.server.URL)
	graph := &agentGraph{document: document}
	for index, connection := range graph.document.Connections {
		if connection.ID == "c-tool-model" {
			graph.document.Connections[index].Target = workflow.Endpoint{NodeID: "choose", Port: "model2"}
		}
	}
	graph.attachTo("tool", workflow.Node{ID: "choose", Name: "Choose", Type: nodes.ModelSelectorNodeType,
		Parameters: selectorParameters(whenPlanIs("1", "free"), whenPlanIs("2", "paid"))}, workflow.ConnectionLanguageModel, "model", "model")
	graph.attachTo("choose", workflow.Node{ID: "small", Name: "small", Type: nodes.ChatModelNodeType,
		Parameters: map[string]any{"model": "small", "baseUrl": provider.server.URL}}, workflow.ConnectionLanguageModel, "model", "model1")
	for index := range graph.document.Nodes {
		if graph.document.Nodes[index].ID == "tool-model" {
			graph.document.Nodes[index].Parameters["model"] = "large"
		}
	}
	ir, err := workflow.Compile(graph.document, answerToolRegistry(t))
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	executors := engine.NewRegistry()
	store := &answerToolSearchStore{matches: []nodes.VectorMatch{{ID: "doc-1", Content: "Paid leave is 20 days."}}}
	if err := nodes.RegisterExecutors(executors, answerToolPolicy(t, provider.server.URL), sqlGuard(), ai.NewLoopRuntime(), nil, nil, nodes.WithVectorStore(store)); err != nil {
		t.Fatal(err)
	}
	result, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{
		Input: workflow.Item{JSON: map[string]any{"plan": "paid"}}, Credentials: answerToolCredentials(),
		Execution: engine.ExecutionContext{ID: "exec", TenantID: "tenant-answer", WorkflowID: "wf_answer_tool"},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	asked := agentRun{result: result}.log(t)
	if got := shape(asked); len(got) != 4 || got[2] != "model large completed in tool hr_policies" {
		t.Errorf("log = %q", got)
	}
}

// A rule on a date reads Unix seconds, but not in a selector saved before 0.2.0.
func TestASelectorFromBeforeReadsSecondsAsItDid(t *testing.T) {
	t.Parallel()
	recent := map[string]any{"modelIndex": "1", "conditions": map[string]any{"conditions": []any{map[string]any{
		"leftValue":  map[string]any{"mode": "expression", "value": "{{ 1785715200 }}"},
		"operator":   map[string]any{"type": "dateTime", "operation": "after"},
		"rightValue": "2026-01-01",
	}}}}
	for _, old := range []bool{false, true} {
		server := openaitest.New(t, openaitest.Text("fine"))
		graph := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).customers("paid").
			selector("agent", "model", selectorParameters(recent, map[string]any{"modelIndex": "2"}), server, "small", "large")
		want := "small"
		if old {
			workflow.KeepOldResults(&graph.document)
			want = "large"
		}
		graph.run(t).output(t)
		if asked := modelsAsked(server); !slices.Equal(asked, []string{want}) {
			t.Errorf("saved before 0.2.0 = %t: asked %v, want %s", old, asked, want)
		}
	}
}
