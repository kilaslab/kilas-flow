package nodes_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/ai/openaitest"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// AI Agent Tool: an agent that another agent gives a task to.

// specialist adds an AI Agent Tool, with a model of its own, to an agent.
func (graph *agentGraph) specialist(target, name string, server *openaitest.Server, parameters map[string]any) *agentGraph {
	merged := map[string]any{
		"toolName": name, "toolDescription": "Looks things up in the " + name + " archive.",
		"prompt":        map[string]any{"mode": "expression", "value": "{{ $fromAI('task', 'What to look up') }}"},
		"systemMessage": "You are the " + name + ".",
	}
	for key, value := range parameters {
		merged[key] = value
	}
	graph.attachTo(target, workflow.Node{ID: name, Name: "The " + name, Type: nodes.AgentToolNodeType, Parameters: merged}, workflow.ConnectionTool, "tool", "tools")
	return graph.attachTo(name, workflow.Node{
		ID: name + "-model", Name: name + " model", Type: nodes.ChatModelNodeType,
		Parameters:  map[string]any{"model": name + "-mini", "baseUrl": server.BaseURL(), "stream": false, "options": map[string]any{"maxRetries": float64(0)}},
		Credentials: map[string]string{"httpBearerAuth": "cred-key"},
	}, workflow.ConnectionLanguageModel, "model", "model")
}

func delegate(name, task string) openaitest.Call {
	arguments, _ := json.Marshal(map[string]any{"task": task})
	return openaitest.Call{ID: "ask-" + name, Name: name, Arguments: string(arguments)}
}

func bossGraph(server *openaitest.Server, parameters map[string]any) *agentGraph {
	merged := map[string]any{"prompt": "What did we sell?", "systemMessage": "You are the boss."}
	for key, value := range parameters {
		merged[key] = value
	}
	return newAgentGraph(nodes.AgentNodeType, merged).model("model", "boss-large", server)
}

// shape is a call log as its rows read: what was called, inside what.
func shape(log ai.CallLog) []string {
	names := map[string]string{}
	rows := make([]string, len(log.Entries))
	for index, entry := range log.Entries {
		names[entry.ID] = string(entry.Kind) + " " + entry.Name
		rows[index] = names[entry.ID] + " " + string(entry.Status)
		if entry.ParentID != "" {
			rows[index] += " in " + names[entry.ParentID]
		}
	}
	return rows
}

func TestAnAgentGivesATaskToAnother(t *testing.T) {
	t.Parallel()
	boss := openaitest.New(t, openaitest.Calls(delegate("librarian", "Sales of May")), openaitest.Text("We sold 12 kettles."))
	librarian := openaitest.New(t, openaitest.Calls(openaitest.Call{ID: "l1", Name: "lookup", Arguments: `{"amount":5}`}), openaitest.Text("12 kettles in May."))
	service := newLedger(t)
	graph := bossGraph(boss, nil).specialist("agent", "librarian", librarian, nil)
	graph.attachTo("librarian", ledgerTool("lookup", service), workflow.ConnectionTool, "tool", "tools")
	run := graph.run(t)

	output := run.output(t)
	if output["output"] != "We sold 12 kettles." || output["toolCalls"] != float64(1) || output["iterations"] != float64(2) {
		t.Errorf("output = %v", output)
	}
	// The specialist has its own instructions and sees the task alone.
	first := librarian.Requests()[0]
	if first.Model != "librarian-mini" || first.Messages[0].Text() != "You are the librarian." || first.Last().Text() != "Sales of May" || len(first.Messages) != 2 {
		t.Errorf("the specialist was sent %+v", first)
	}
	if names := first.ToolNames(); !slices.Equal(names, []string{"lookup"}) {
		t.Errorf("the specialist has the tools %v", names)
	}
	// The boss sees the specialist as one tool and reads its answer alone.
	if names := boss.Requests()[0].ToolNames(); !slices.Equal(names, []string{"librarian"}) {
		t.Errorf("the boss has the tools %v", names)
	}
	if results := boss.Requests()[1].Results(); !slices.Equal(results, []string{"12 kettles in May."}) {
		t.Errorf("the boss was told %q", results)
	}

	log := run.log(t)
	if got, want := shape(log), []string{
		"model boss-large completed", "tool librarian completed in model boss-large",
		"model librarian-mini completed in tool librarian", "tool lookup completed in model librarian-mini", "model librarian-mini completed in tool librarian",
		"model boss-large completed",
	}; !slices.Equal(got, want) {
		t.Errorf("log = %q, want %q", got, want)
	}
	if source := log.Entries[3].Source; source != "Tool lookup" {
		t.Errorf("the specialist's tool is filed under %q", source)
	}
	// Every call's tokens are counted, and once.
	spent := 0
	for _, entry := range log.Entries {
		if entry.Usage != nil {
			spent += entry.Usage.TotalTokens
		}
	}
	usage, _ := output["usage"].(map[string]any)
	if spent == 0 || usage["totalTokens"] != float64(spent) {
		t.Errorf("usage = %v, the calls came to %d", usage, spent)
	}
	run.assertNoSecret(t)
}

// While a specialist works its calls are shown as the tool's progress. Its own
// text and turns are not the calling agent's, so nothing else is said of them:
// a chat that streams the boss would show the specialist's words as the answer.
func TestASpecialistsWorkIsShownAsProgress(t *testing.T) {
	t.Parallel()
	boss := openaitest.New(t, openaitest.Calls(delegate("librarian", "Sales")), openaitest.Text("Twelve."))
	librarian := openaitest.New(t, openaitest.Text("secret working notes"))
	run := bossGraph(boss, map[string]any{"enableStreaming": true}).specialist("agent", "librarian", librarian, nil).run(t)
	run.output(t)
	started, progress := 0, 0
	for _, event := range run.events {
		var detail ai.Event
		_ = json.Unmarshal(event.Detail, &detail)
		switch event.Name {
		case string(ai.EventModelStarted):
			started++
		case string(ai.EventToolProgress):
			progress++
			if detail.Tool != "librarian" || len(detail.Nested) != 1 || detail.Nested[0].ParentID == "" {
				t.Errorf("progress = %+v", detail)
			}
		case string(ai.EventModelDelta):
			if strings.Contains(detail.Delta, "secret") {
				t.Errorf("the specialist's text was streamed as the agent's: %q", detail.Delta)
			}
		}
	}
	if started != 2 || progress != 2 {
		t.Errorf("%d model calls and %d steps of progress told, want 2 and 2", started, progress)
	}
	if librarian.Requests()[0].Stream {
		t.Error("the specialist streams an answer nobody is shown")
	}
}

// Two specialists asked in one step work at the same time and stay apart.
func TestSpecialistsWorkSideBySide(t *testing.T) {
	t.Parallel()
	var together sync.WaitGroup
	together.Add(2)
	waitForBoth := func(answer string) func(openaitest.Request) openaitest.Reply {
		return func(openaitest.Request) openaitest.Reply {
			together.Done()
			met := make(chan struct{})
			go func() { together.Wait(); close(met) }()
			select {
			case <-met:
				return openaitest.Text(answer)
			case <-time.After(5 * time.Second):
				return openaitest.Text("alone")
			}
		}
	}
	boss := openaitest.New(t, openaitest.Calls(delegate("librarian", "May"), delegate("accountant", "June")), openaitest.Text("Done."))
	graph := bossGraph(boss, map[string]any{"options": map[string]any{"toolConcurrency": float64(2)}}).
		specialist("agent", "librarian", openaitest.NewFunc(t, waitForBoth("kettles")), nil).
		specialist("agent", "accountant", openaitest.NewFunc(t, waitForBoth("money")), nil)
	run := graph.run(t)
	run.output(t)
	if results := boss.Requests()[1].Results(); !slices.Equal(results, []string{"kettles", "money"}) {
		t.Errorf("the boss was told %q", results)
	}
	rows := shape(run.log(t))
	for _, want := range []string{"model librarian-mini completed in tool librarian", "model accountant-mini completed in tool accountant"} {
		if !slices.Contains(rows, want) {
			t.Errorf("log = %q, want %q", rows, want)
		}
	}
}

func TestASpecialistsFailureIsTheToolsFailure(t *testing.T) {
	t.Parallel()
	boss := openaitest.New(t, openaitest.Calls(delegate("librarian", "May")), openaitest.Text("I could not look it up."))
	librarian := openaitest.New(t, openaitest.Fail(500, "the archive is on fire"))
	run := bossGraph(boss, nil).specialist("agent", "librarian", librarian, nil).run(t)
	if output := run.output(t); output["output"] != "I could not look it up." {
		t.Errorf("output = %v", output)
	}
	if results := boss.Requests()[1].Results(); len(results) != 1 || !strings.Contains(results[0], "tool failed") || !strings.Contains(results[0], "on fire") {
		t.Errorf("the boss was told %q", results)
	}
	if rows := shape(run.log(t)); !slices.Contains(rows, "tool librarian failed in model boss-large") || !slices.Contains(rows, "model librarian-mini failed in tool librarian") {
		t.Errorf("log = %q", rows)
	}
}

// A specialist may have a fallback, a parser and a specialist of its own.
func TestASpecialistHasEverythingAnAgentHas(t *testing.T) {
	t.Parallel()
	boss := openaitest.New(t, openaitest.Calls(delegate("librarian", "May")), openaitest.Text("Done."))
	broken := openaitest.New(t, openaitest.Fail(500, "down"))
	spare := openaitest.New(t, openaitest.Calls(delegate("clerk", "Count the kettles")), openaitest.Calls(openaitest.Call{ID: "f", Name: ai.FormatFinalJSONResponse, Arguments: `{"sold":12}`}))
	clerk := openaitest.New(t, openaitest.Text("twelve"))
	graph := bossGraph(boss, nil).specialist("agent", "librarian", broken, map[string]any{"needsFallback": true}).specialist("librarian", "clerk", clerk, nil)
	graph.attachTo("librarian", workflow.Node{
		ID: "spare", Name: "Spare", Type: nodes.ChatModelNodeType,
		Parameters:  map[string]any{"model": "spare", "baseUrl": spare.BaseURL(), "stream": false},
		Credentials: map[string]string{"httpBearerAuth": "cred-key"},
	}, workflow.ConnectionLanguageModel, "model", "fallbackModel")
	graph.attachTo("librarian", workflow.Node{
		ID: "shape", Name: "Shape", Type: nodes.OutputParserNodeType,
		Parameters: map[string]any{"jsonSchema": `{"type":"object","properties":{"sold":{"type":"number"}},"required":["sold"]}`},
	}, workflow.ConnectionOutputParser, "parser", "outputParser")
	run := graph.run(t)
	run.output(t)
	if results := boss.Requests()[1].Results(); !slices.Equal(results, []string{`{"sold":12}`}) {
		t.Errorf("the boss was told %q", results)
	}
	if results := spare.Requests()[1].Results(); !slices.Equal(results, []string{"twelve"}) {
		t.Errorf("the librarian was told %q", results)
	}
	if rows := shape(run.log(t)); !slices.Contains(rows, "model clerk-mini completed in tool clerk") || !slices.Contains(rows, "tool clerk completed in model spare") {
		t.Errorf("log = %q", rows)
	}
}

// A person's yes that a specialist's tool needs parks the whole run. When it
// comes both agents go on where they were, and nothing is asked or paid twice.
func TestASpecialistsToolWaitsForAPerson(t *testing.T) {
	for name, test := range map[string]struct {
		answer map[string]any
		calls  []string
	}{
		"approved": {approved(), []string{"refund?amount=40"}},
		"rejected": {rejected("not today"), nil},
	} {
		t.Run(name, func(t *testing.T) {
			boss := openaitest.New(t, openaitest.Calls(delegate("cashier", "Refund 1042")), openaitest.Text("All done."))
			cashier := openaitest.New(t, refund(40), openaitest.Text("Handled."))
			service := newLedger(t)
			graph := bossGraph(boss, nil).specialist("agent", "cashier", cashier, nil)
			graph.attachTo("cashier", workflow.Node{ID: "review", Name: "Ask the boss", Type: nodes.HumanReviewNodeType, Parameters: map[string]any{}}, workflow.ConnectionTool, "tool", "tools")
			graph.attachTo("review", ledgerTool("refund", service), workflow.ConnectionTool, "tool", "tools")

			run := startReview(t, graph, nil).mustAsk(t)
			if calls := service.made(); len(calls) != 0 {
				t.Fatalf("the tool ran before anyone said yes: %v", calls)
			}
			if run.asked.NodeID != "agent" || !strings.Contains(run.question.SendAndWait.Message, `{"amount":40}`) {
				t.Errorf("asked by %q: %+v", run.asked.NodeID, run.question.SendAndWait)
			}
			run.answer(t, test.answer)
			output := run.output(t)[0]
			if output["output"] != "All done." {
				t.Errorf("output = %v", output)
			}
			if calls := service.made(); !slices.Equal(calls, test.calls) {
				t.Errorf("calls = %v, want %v", calls, test.calls)
			}
			if len(boss.Requests()) != 2 || len(cashier.Requests()) != 2 {
				t.Errorf("%d and %d model calls, want 2 of each", len(boss.Requests()), len(cashier.Requests()))
			}
			if name == "rejected" && !strings.Contains(cashier.Requests()[1].Results()[0], "not today") {
				t.Errorf("the cashier was told %q", cashier.Requests()[1].Results())
			}

			var log ai.CallLog
			for _, row := range run.rows {
				if row.NodeID == "agent" {
					if err := json.Unmarshal(row.AILog, &log); err != nil {
						t.Fatal(err)
					}
				}
			}
			if got, want := shape(log), []string{
				"model boss-large completed", "tool cashier completed in model boss-large",
				"model cashier-mini completed in tool cashier", "tool refund completed in model cashier-mini", "model cashier-mini completed in tool cashier",
				"model boss-large completed",
			}; !slices.Equal(got, want) {
				t.Errorf("log = %q, want %q", got, want)
			}
			spent := 0
			for _, entry := range log.Entries {
				if entry.Usage != nil {
					spent += entry.Usage.TotalTokens
				}
			}
			if usage, _ := output["usage"].(map[string]any); usage["totalTokens"] != float64(spent) {
				t.Errorf("usage = %v, the calls came to %d", usage, spent)
			}
		})
	}
}

// A specialist's own specialist waits the same way: the answer finds its way
// back through both of them.
func TestASpecialistOfASpecialistWaitsForAPerson(t *testing.T) {
	boss := openaitest.New(t, openaitest.Calls(delegate("clerk", "Refund 1042")), openaitest.Text("All done."))
	clerk := openaitest.New(t, openaitest.Calls(delegate("cashier", "Pay back 1042")), openaitest.Text("The cashier did it."))
	cashier := openaitest.New(t, refund(40), openaitest.Text("Handled."))
	service := newLedger(t)
	graph := bossGraph(boss, nil).specialist("agent", "clerk", clerk, nil).specialist("clerk", "cashier", cashier, nil)
	graph.attachTo("cashier", workflow.Node{ID: "review", Name: "Ask the boss", Type: nodes.HumanReviewNodeType, Parameters: map[string]any{}}, workflow.ConnectionTool, "tool", "tools")
	graph.attachTo("review", ledgerTool("refund", service), workflow.ConnectionTool, "tool", "tools")

	run := startReview(t, graph, nil).mustAsk(t)
	if calls := service.made(); len(calls) != 0 {
		t.Fatalf("the tool ran before anyone said yes: %v", calls)
	}
	run.answer(t, approved())
	if output := run.output(t)[0]; output["output"] != "All done." {
		t.Errorf("output = %v", output)
	}
	if calls := service.made(); !slices.Equal(calls, []string{"refund?amount=40"}) {
		t.Errorf("calls = %v", calls)
	}
	for name, model := range map[string]*openaitest.Server{"boss": boss, "clerk": clerk, "cashier": cashier} {
		if asked := len(model.Requests()); asked != 2 {
			t.Errorf("the %s model was asked %d times, want 2", name, asked)
		}
	}
	if results := clerk.Requests()[1].Results(); !slices.Equal(results, []string{"Handled."}) {
		t.Errorf("the clerk was told %q", results)
	}
}

// An MCP client can give an agent work too. What the agent does for it is in
// the trigger run's log, which is what usage is counted from.
func TestAnMCPClientGivesASpecialistATask(t *testing.T) {
	librarian := openaitest.New(t, openaitest.Calls(openaitest.Call{Name: "calculator", Arguments: `{"expression":"6*7"}`}), openaitest.Text("Forty-two."))
	graph := newAgentGraph(nodes.MCPTriggerNodeType, map[string]any{"path": "tools", "authentication": "none"}).
		specialist("agent", "librarian", librarian, nil)
	graph.document.Nodes, graph.document.Connections = graph.document.Nodes[1:], graph.document.Connections[1:]
	graph.attachTo("librarian", workflow.Node{ID: "calc", Name: "Calculator", Type: nodes.CalculatorToolNodeType,
		Parameters: map[string]any{"toolName": "calculator", "toolDescription": "Does arithmetic."}}, workflow.ConnectionTool, "tool", "tools")
	ir, err := workflow.Compile(graph.document, aiRegistry(t))
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	result, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{
		TriggerNodeID: "agent", Credentials: bearerResolver(),
		Input: workflow.Item{JSON: map[string]any{webhook.MCPRequestKey: map[string]any{
			"method": webhook.MCPMethodCall, "name": "librarian", "arguments": map[string]any{"task": "What is six times seven?"},
		}}},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	for _, run := range result.NodeRuns {
		if run.NodeID != "agent" {
			continue
		}
		if !strings.Contains(string(run.Response), "Forty-two.") {
			t.Errorf("the client was answered %s", run.Response)
		}
		var log ai.CallLog
		if err := json.Unmarshal(run.AILog, &log); err != nil {
			t.Fatal(err)
		}
		if got, want := shape(log), []string{
			"tool librarian completed", "model librarian-mini completed in tool librarian",
			"tool calculator completed in model librarian-mini", "model librarian-mini completed in tool librarian",
		}; !slices.Equal(got, want) {
			t.Errorf("log = %q, want %q", got, want)
		}
		return
	}
	t.Fatal("the trigger did not run")
}

// A model asked for a specialist is not trusted with what it writes: its task
// is text, whatever it looks like.
func TestATaskIsNeverEvaluated(t *testing.T) {
	t.Parallel()
	boss := openaitest.New(t, openaitest.Calls(delegate("librarian", "{{ $json.chatInput }}")), openaitest.Text("Done."))
	librarian := openaitest.New(t, openaitest.Text("ok"))
	bossGraph(boss, nil).specialist("agent", "librarian", librarian, nil).run(t).output(t)
	if task := librarian.Requests()[0].Last().Text(); task != "{{ $json.chatInput }}" {
		t.Errorf("the task arrived as %q", task)
	}
}

func TestASpecialistThatCannotWorkIsRefusedBeforeTheModelIsAsked(t *testing.T) {
	t.Parallel()
	boss := openaitest.New(t, openaitest.Text("never"))
	cashier := openaitest.New(t, openaitest.Text("never"))
	graph := bossGraph(boss, nil).specialist("agent", "cashier", cashier, nil)
	// Nobody chats with a manual run, so nobody could say yes.
	graph.attachTo("cashier", workflow.Node{ID: "review", Name: "Ask in the chat", Type: nodes.HumanReviewNodeType, Parameters: map[string]any{"channel": "chat"}}, workflow.ConnectionTool, "tool", "tools")
	graph.attachTo("review", ledgerTool("refund", newLedger(t)), workflow.ConnectionTool, "tool", "tools")
	run := graph.run(t)
	if run.err == nil || !strings.Contains(run.err.Error(), "Ask in the chat") {
		t.Errorf("error = %v, want one that names the node nobody can answer", run.err)
	}
	if len(boss.Requests()) != 0 {
		t.Error("the boss's model was asked")
	}
}

func TestAnAgentToolIsConfigured(t *testing.T) {
	t.Parallel()
	server := openaitest.New(t, openaitest.Text("never"))
	for name, change := range map[string]map[string]any{
		"a name no model takes": {"toolName": "no good!"},
		"no description":        {"toolDescription": ""},
		"no task":               {"prompt": ""},
		"an option too small":   {"options": map[string]any{"maxToolCalls": float64(0)}},
		"no iterations":         {"maxIterations": float64(0)},
		"one key in two types":  {"systemMessage": map[string]any{"mode": "expression", "value": "{{ $fromAI('task', 'x', 'number') }}"}},
	} {
		if _, err := workflow.Compile(bossGraph(server, nil).specialist("agent", "librarian", server, change).document, aiRegistry(t)); err == nil {
			t.Errorf("%s: compiled", name)
		}
	}
	graph := bossGraph(server, nil).specialist("agent", "librarian", server, nil)
	if _, err := workflow.Compile(graph.document, aiRegistry(t)); err != nil {
		t.Errorf("Compile() error = %v", err)
	}
	// Without a model it does not compile, as an agent does not.
	graph.document.Connections = slices.DeleteFunc(graph.document.Connections, func(connection workflow.Connection) bool { return connection.ID == "c-librarian-model" })
	if _, err := workflow.Compile(graph.document, aiRegistry(t)); err == nil {
		t.Error("compiled without a model")
	}
}
