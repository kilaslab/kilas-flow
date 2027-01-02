package nodes_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/ai/openaitest"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The agent's options, run the way a workflow runs them: a document compiled
// against the real catalogue and executed by the engine, with the models
// answered by a server that speaks the OpenAI API (internal/ai/openaitest).

// agentGraph builds a document around one root AI node, so a test states only
// what it is about.
type agentGraph struct {
	document workflow.Document
	// workflows answers the sub-workflows that the graph calls.
	workflows engine.WorkflowInvoker
	// options are the server's own settings, and policy its outbound rules when
	// the test is about them.
	options     []nodes.ExecutorOption
	policy      *safehttp.Policy
	credentials engine.CredentialResolver
	staging     *workflow.StagingScope
}

func newAgentGraph(rootType string, parameters map[string]any) *agentGraph {
	return &agentGraph{document: workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_agent", Name: "Agent",
		Nodes: []workflow.Node{
			{ID: "trigger", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "agent", Name: "AI Agent", Type: rootType, TypeVersion: workflow.V(1), Parameters: parameters},
		},
		Connections: []workflow.Connection{{
			ID: "c-main", Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: "trigger", Port: "main"}, Target: workflow.Endpoint{NodeID: "agent", Port: "main"},
		}},
		Settings: map[string]any{},
	}}
}

// attach adds a sub-node and wires its output into one of the root's inputs.
func (graph *agentGraph) attach(node workflow.Node, kind workflow.ConnectionKind, output, input string) *agentGraph {
	return graph.attachTo("agent", node, kind, output, input)
}

func (graph *agentGraph) attachTo(target string, node workflow.Node, kind workflow.ConnectionKind, output, input string) *agentGraph {
	node.TypeVersion = workflow.V(1)
	graph.document.Nodes = append(graph.document.Nodes, node)
	graph.document.Connections = append(graph.document.Connections, workflow.Connection{
		ID: "c-" + node.ID, Kind: kind,
		Source: workflow.Endpoint{NodeID: node.ID, Port: output}, Target: workflow.Endpoint{NodeID: target, Port: input},
	})
	return graph
}

func (graph *agentGraph) model(input, name string, server *openaitest.Server) *agentGraph {
	return graph.attach(workflow.Node{
		ID: input, Name: name, Type: nodes.ChatModelNodeType,
		Parameters:  map[string]any{"model": name, "baseUrl": server.BaseURL(), "stream": false, "options": map[string]any{"maxRetries": float64(0)}},
		Credentials: map[string]string{"httpBearerAuth": "cred-key"},
	}, workflow.ConnectionLanguageModel, "model", input)
}

func (graph *agentGraph) httpTool(name, url string) *agentGraph {
	return graph.attach(workflow.Node{
		ID: "tool-" + name, Name: "Tool " + name, Type: nodes.HTTPToolNodeType,
		Parameters: map[string]any{"toolName": name, "toolDescription": "does " + name, "method": "GET", "url": url + "/" + name},
	}, workflow.ConnectionTool, "tool", "tools")
}

// agentRun is what one run left behind.
type agentRun struct {
	result engine.Result
	events []engine.NodeEvent
	err    error
}

func (graph *agentGraph) run(t *testing.T) agentRun {
	t.Helper()
	catalog := aiRegistry(t)
	if err := nodes.RegisterVectorNodes(catalog, ""); err != nil {
		t.Fatal(err)
	}
	ir, err := workflow.Compile(graph.document, catalog)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	executors := engine.NewRegistry()
	policy := localPolicy()
	if graph.policy != nil {
		policy = *graph.policy
	}
	if err := nodes.RegisterExecutors(executors, policy, sqlGuard(), ai.NewLoopRuntime(), nil, nil,
		append([]nodes.ExecutorOption{nodes.WithNodeCatalog(catalog)}, graph.options...)...); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	var resolver engine.CredentialResolver = bearerResolver()
	if graph.credentials != nil {
		resolver = graph.credentials
	}
	var run agentRun
	run.result, run.err = engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{
		Input: workflow.Item{JSON: map[string]any{"chatInput": "Do it"}}, Credentials: resolver, Workflows: graph.workflows,
		Execution: engine.ExecutionContext{ID: "exec_1", TenantID: "tenant-a", WorkflowID: graph.document.ID, Staging: graph.staging},
		Events:    func(event engine.NodeEvent) { run.events = append(run.events, event) },
	})
	return run
}

func (run agentRun) output(t *testing.T) map[string]any {
	t.Helper()
	if run.err != nil {
		t.Fatalf("Run() error = %v", run.err)
	}
	return run.result.Output["agent"][0][0].JSON
}

// log is the call log stored with the root's node run.
func (run agentRun) log(t *testing.T) ai.CallLog {
	t.Helper()
	for _, trace := range run.result.NodeRuns {
		if trace.NodeID == "agent" && len(trace.AILog) > 0 {
			var log ai.CallLog
			if err := json.Unmarshal(trace.AILog, &log); err != nil {
				t.Fatal(err)
			}
			return log
		}
	}
	t.Fatal("the agent's node run holds no call log")
	return ai.CallLog{}
}

// assertNoSecret checks that the credential's token is nowhere in what the run
// stores or publishes.
func (run agentRun) assertNoSecret(t *testing.T) {
	t.Helper()
	stored, _ := json.Marshal(run.result)
	published, _ := json.Marshal(run.events)
	if strings.Contains(string(stored)+string(published), "sk-live-secret") {
		t.Error("the model credential's token is in the run's data")
	}
	if run.err != nil && strings.Contains(run.err.Error(), "sk-live-secret") {
		t.Error("the model credential's token is in the run's error")
	}
}

func TestAgentRunsItsToolsAtTheSameTime(t *testing.T) {
	t.Parallel()

	// Each request waits for the other two: served one at a time, none returns.
	var arrived sync.WaitGroup
	arrived.Add(3)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		arrived.Done()
		together := make(chan struct{})
		go func() { arrived.Wait(); close(together) }()
		select {
		case <-together:
		case <-time.After(5 * time.Second):
			w.WriteHeader(http.StatusGatewayTimeout)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"from":%q}`, r.URL.Path)
	}))
	t.Cleanup(api.Close)
	server := openaitest.New(t,
		openaitest.Calls(openaitest.Call{Name: "alpha"}, openaitest.Call{Name: "bravo"}, openaitest.Call{Name: "charlie"}),
		openaitest.Text("all three"),
	)
	run := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go", "options": map[string]any{"toolConcurrency": float64(3)}}).
		model("model", "gpt-test", server).
		httpTool("alpha", api.URL).httpTool("bravo", api.URL).httpTool("charlie", api.URL).run(t)

	if output := run.output(t); output["output"] != "all three" {
		t.Fatalf("output = %v", output)
	}
	results := server.Requests()[1].Results()
	for index, name := range []string{"/alpha", "/bravo", "/charlie"} {
		if !strings.Contains(results[index], name) {
			t.Errorf("result %d = %s, want the one from %s", index, results[index], name)
		}
	}
	log := run.log(t)
	if len(log.Entries) != 5 {
		t.Errorf("the stored log has %d calls, want 5", len(log.Entries))
	}
	run.assertNoSecret(t)
}

func TestAgentAndChainFallBackToTheirSecondModel(t *testing.T) {
	t.Parallel()

	for _, root := range []struct {
		nodeType, answerKey string
		parameters          map[string]any
	}{
		{nodes.AgentNodeType, "output", map[string]any{"prompt": "Hello"}},
		{nodes.ChainNodeType, "text", map[string]any{"promptType": "define", "text": "Hello"}},
	} {
		t.Run(root.nodeType, func(t *testing.T) {
			t.Parallel()
			root.parameters["needsFallback"] = true
			main := openaitest.New(t, openaitest.Fail(http.StatusServiceUnavailable, "down for maintenance"))
			spare := openaitest.New(t, openaitest.Text("from the spare"))
			run := newAgentGraph(root.nodeType, root.parameters).
				model("model", "main-model", main).model("fallbackModel", "spare-model", spare).run(t)
			output := run.output(t)
			if output[root.answerKey] != "from the spare" {
				t.Errorf("output = %v, want the fallback's answer", output)
			}
			if root.nodeType == nodes.AgentNodeType && output["usedFallbackModel"] != true {
				t.Errorf("output = %v, want it to say the fallback answered", output)
			}
			log := run.log(t)
			if len(log.Entries) != 2 || log.Entries[0].Status != ai.CallFailed || log.Entries[1].Name != "spare-model" {
				t.Errorf("log = %+v, want the failure and then the fallback", log.Entries)
			}
			names := make([]string, 0, len(run.events))
			for _, event := range run.events {
				names = append(names, event.Name)
			}
			if !slices.Contains(names, string(ai.EventModelFailed)) || slices.Contains(names, string(ai.EventAgentFailed)) {
				t.Errorf("events = %v, want the model's failure and not the run's", names)
			}
			run.assertNoSecret(t)

			// The same failure without the switch ends the run, as it always has.
			delete(root.parameters, "needsFallback")
			alone := openaitest.New(t, openaitest.Fail(http.StatusServiceUnavailable, "down for maintenance"))
			run = newAgentGraph(root.nodeType, root.parameters).model("model", "main-model", alone).run(t)
			if run.err == nil || !strings.Contains(run.err.Error(), "down for maintenance") {
				t.Errorf("error = %v, want the model's own", run.err)
			}
		})
	}
}

func TestBothModelsFailingFailsTheNodeWithBothReasons(t *testing.T) {
	t.Parallel()

	for nodeType, parameters := range map[string]map[string]any{
		nodes.AgentNodeType: {"prompt": "Hello", "needsFallback": true},
		nodes.ChainNodeType: {"promptType": "define", "text": "Hello", "needsFallback": true},
	} {
		main := openaitest.New(t, openaitest.Fail(http.StatusBadGateway, "first is down"))
		spare := openaitest.New(t, openaitest.Fail(http.StatusUnauthorized, "second has no key"))
		run := newAgentGraph(nodeType, parameters).
			model("model", "main-model", main).model("fallbackModel", "spare-model", spare).run(t)
		if run.err == nil || !strings.Contains(run.err.Error(), "first is down") || !strings.Contains(run.err.Error(), "second has no key") {
			t.Errorf("%s: error = %v, want both failures", nodeType, run.err)
		}
	}
}

// The fallback model is an outbound call with a credential like the first one,
// so the same two rules hold it: no private address, and no host the
// credential is not scoped to.
func TestTheFallbackModelIsHeldToTheOutboundRules(t *testing.T) {
	t.Parallel()

	main := openaitest.New(t)
	spare := openaitest.New(t)
	descriptor := func(base string) []workflow.Item {
		return []workflow.Item{{JSON: map[string]any{"$ai": map[string]any{
			"kind": "model", "model": "m", "baseUrl": base, "credentialId": "cred-key",
		}}}}
	}
	input := workflow.NodeInput{"main": {{JSON: map[string]any{}}}, "model": descriptor(main.BaseURL()), "fallbackModel": descriptor(spare.BaseURL())}
	parameters := map[string]any{"prompt": "Hello", "needsFallback": true}

	scoped := bearerResolver()
	scoped.credential.AllowedDomains = []string{"api.provider.test"}
	input["model"] = descriptor("https://api.provider.test/v1")
	if _, err := runAgentNode(t, parameters, input, scoped, nil); err == nil || !strings.Contains(err.Error(), "not allowed for host") {
		t.Errorf("error = %v, want the credential held to its domain", err)
	}

	policy := localPolicy()
	policy.AllowPrivateNetworks = false
	executor := nodes.NewAgentExecutor(ai.NewLoopRuntime(), policy, nil)
	ir := workflow.IRNode{ID: "agent", Name: "AI Agent", Type: nodes.AgentNodeType, TypeVersion: workflow.V(1), Parameters: parameters}
	input["model"] = descriptor("https://api.openai.com/v1")
	if _, err := executor.Execute(context.Background(), ir, input, engine.Request{Credentials: bearerResolver()}); err == nil {
		t.Error("a fallback model on a private address was accepted")
	}
	if len(spare.Requests()) != 0 {
		t.Error("the fallback was called although the deployment refuses its address")
	}
}

func TestFallbackSwitchNeedsAModel(t *testing.T) {
	t.Parallel()

	server := openaitest.New(t)
	graph := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Hello", "needsFallback": true}).model("model", "m", server)
	if _, err := workflow.Compile(graph.document, aiRegistry(t)); err == nil || !strings.Contains(err.Error(), "Fallback Model") {
		t.Errorf("Compile() error = %v, want the missing fallback model named", err)
	}
	// And a second model without the switch is refused, as before it existed.
	graph = newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Hello"}).model("model", "m", server).model("fallbackModel", "n", server)
	if _, err := workflow.Compile(graph.document, aiRegistry(t)); err == nil {
		t.Error("a fallback model was accepted with the switch off")
	}
}

func TestAgentLimitsAreInItsOutput(t *testing.T) {
	t.Parallel()

	expensive := func() openaitest.Reply {
		reply := openaitest.Calls(openaitest.Call{Name: "calculator", Arguments: `{"expression":"1+1"}`})
		reply.PromptTokens, reply.CompletionTokens = 90_000, 10_000
		return reply
	}
	calculator := workflow.Node{ID: "calc", Name: "calculator", Type: nodes.CalculatorToolNodeType, Parameters: map[string]any{"toolDescription": "Does arithmetic."}}

	server := openaitest.New(t, expensive(), expensive())
	run := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go", "options": map[string]any{
		"maxCost": 0.5, "inputTokenPrice": float64(3), "outputTokenPrice": float64(15),
	}}).model("model", "m", server).attach(calculator, workflow.ConnectionTool, "tool", "tools").run(t)
	output := run.output(t)
	if output["stoppedBy"] != "cost" || output["output"] != ai.CostLimitMessage {
		t.Errorf("output = %v, want the run stopped by its cost", output)
	}
	if cost, _ := output["cost"].(float64); cost < 0.839 || cost > 0.841 {
		t.Errorf("cost = %v, want 0.84", output["cost"])
	}

	// A run stopped by a limit has no answer in the parser's shape, and says so
	// rather than failing on it.
	server = openaitest.New(t, expensive())
	run = newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go", "options": map[string]any{"maxTotalTokens": float64(50_000)}}).
		model("model", "m", server).attach(calculator, workflow.ConnectionTool, "tool", "tools").
		attach(workflow.Node{ID: "parser", Name: "Parser", Type: nodes.OutputParserNodeType, Parameters: map[string]any{
			"schemaType": "jsonSchema", "jsonSchema": `{"type":"object","properties":{"total":{"type":"number"}},"required":["total"]}`,
		}}, workflow.ConnectionOutputParser, "parser", "outputParser").run(t)
	if output := run.output(t); output["stoppedBy"] != "tokens" || output["output"] != ai.TokenLimitMessage {
		t.Errorf("output = %v, want the run stopped by its tokens", output)
	}
}

func TestAgentPlanIsInItsOutput(t *testing.T) {
	t.Parallel()

	server := openaitest.New(t,
		openaitest.Calls(openaitest.Call{Name: ai.PlanToolName, Arguments: `{"steps":[{"step":"Answer","status":"completed"}]}`}),
		openaitest.Text("done"),
	)
	run := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go", "options": map[string]any{"planning": true}}).
		model("model", "m", server).run(t)
	encoded, _ := json.Marshal(run.output(t)["plan"])
	if string(encoded) != `[{"status":"completed","step":"Answer"}]` {
		t.Errorf("plan = %s", encoded)
	}
}

// An agent that sets no option sends what it sent before there were any, and
// answers with the same fields.
func TestAnAgentWithNoOptionsIsUnchanged(t *testing.T) {
	t.Parallel()

	for name, parameters := range map[string]map[string]any{
		"saved before the options":   {"prompt": "Go"},
		"the options left as placed": {"prompt": "Go", "needsFallback": false, "options": map[string]any{}},
	} {
		var active atomic.Int32
		api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if active.Add(1) > 1 {
				t.Errorf("%s: two tools ran at the same time", name)
			}
			time.Sleep(5 * time.Millisecond)
			active.Add(-1)
			_, _ = w.Write([]byte(`{}`))
		}))
		t.Cleanup(api.Close)
		server := openaitest.New(t,
			openaitest.Calls(openaitest.Call{Name: "alpha"}, openaitest.Call{Name: "bravo"}), openaitest.Text("done"))
		output := newAgentGraph(nodes.AgentNodeType, parameters).model("model", "m", server).
			httpTool("alpha", api.URL).httpTool("bravo", api.URL).run(t).output(t)
		keys := make([]string, 0, len(output))
		for key := range output {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		// finishReason is the provider's, beside the answer, on every run
		// whose provider gives one; no option adds or removes it.
		if want := []string{"finishReason", "iterations", "output", "toolCalls", "usage"}; !slices.Equal(keys, want) {
			t.Errorf("%s: output has %v, want %v", name, keys, want)
		}
		for _, sent := range server.Requests() {
			if !slices.Equal(sent.ToolNames(), []string{"alpha", "bravo"}) || len(sent.ToolChoice) != 0 || sent.Messages[0].Role != "user" {
				t.Errorf("%s: sent %s", name, sent.Raw)
			}
		}
	}
}

func TestAgentOptionsAreChecked(t *testing.T) {
	t.Parallel()

	definition, _ := aiRegistry(t).Lookup(nodes.AgentNodeType, workflow.V(1))
	cases := map[string]struct {
		options any
		want    string
	}{
		"nothing set":                {nil, ""},
		"all fixed":                  {map[string]any{"toolConcurrency": float64(4), "maxTotalTokens": float64(1000), "maxCost": 0.5, "outputTokenPrice": float64(2)}, ""},
		"no tools at once":           {map[string]any{"toolConcurrency": float64(0)}, "Tools at once"},
		"a cost with no price":       {map[string]any{"maxCost": float64(1)}, "needs the price"},
		"a cost of nothing":          {map[string]any{"maxCost": float64(0), "inputTokenPrice": float64(1)}, "above zero"},
		"a price in an expression":   {map[string]any{"maxCost": float64(1), "inputTokenPrice": map[string]any{"mode": "expression", "value": "{{ $json.price }}"}}, ""},
		"summaries of a few words":   {map[string]any{"summarizeAboveTokens": float64(10)}, "at least 1000"},
		"options in one expression":  {map[string]any{"mode": "expression", "value": "{{ $json.options }}"}, ""},
		"a limit in an expression":   {map[string]any{"maxTotalTokens": map[string]any{"mode": "expression", "value": "{{ 5 }}"}}, ""},
		"a negative number of calls": {map[string]any{"maxToolCalls": float64(-1)}, "Tool call limit"},
	}
	for value, accepted := range map[any]bool{
		float64(1): true, float64(100): true, "5": true,
		float64(0): false, float64(-1): false, 1.5: false, "abc": false, float64(101): false,
	} {
		err := checkOnTheWayIn(definition.Validate, definition.ValidateNew, workflow.Node{Type: nodes.AgentNodeType, Parameters: map[string]any{"prompt": "Go", "maxIterations": value}})
		if accepted != (err == nil) || (err != nil && !strings.Contains(err.Error(), "maxIterations must be a whole number from 1 to 100")) {
			t.Errorf("maxIterations %v: Validate() = %v, want accepted %v", value, err, accepted)
		}
	}
	// A limit from an expression is checked for each item: one that came to
	// nothing would let the agent spend without any.
	for value, want := range map[any]string{
		nil: "item 1: Token limit must be a number", "abc": "Token limit must be a number", float64(0): "Token limit must be at least 1", float64(-5): "Token limit must be at least 1",
	} {
		_, err := runAgentNode(t, map[string]any{"prompt": "Go", "options": map[string]any{
			"maxTotalTokens": map[string]any{"mode": "expression", "value": "{{ $json.limit }}"},
		}}, workflow.NodeInput{
			"main": {{JSON: map[string]any{"limit": value}}}, "model": {modelItem("http://127.0.0.1:1")},
		}, agentCredentials(), nil)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("a limit of %v: %v, want %q", value, err, want)
		}
	}
	for name, test := range cases {
		parameters := map[string]any{"prompt": "Go"}
		if test.options != nil {
			parameters["options"] = test.options
		}
		err := definition.Validate(workflow.Node{Type: nodes.AgentNodeType, Parameters: parameters})
		if (test.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), test.want)) {
			t.Errorf("%s: Validate() = %v, want %q", name, err, test.want)
		}
	}
}
