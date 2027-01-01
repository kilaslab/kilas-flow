package nodes_test

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/ai/openaitest"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// answeredForEachOrder runs an agent over the two items of a step named Orders,
// with a tool that the model calls once for each, and returns what the tool
// answered and the schema the model was offered.
func answeredForEachOrder(t *testing.T, descriptor map[string]any, arguments string, workflows engine.WorkflowInvoker) ([]string, map[string]any) {
	t.Helper()
	orders := []map[string]any{{"phone": "0811"}, {"phone": "0822"}}
	var script []string
	var items []workflow.Item
	for index, order := range orders {
		quoted, _ := json.Marshal(arguments)
		script = append(script, assistantToolCalls(`{"name":"probe","arguments":`+string(quoted)+`}`), assistantAnswer("done"))
		items = append(items, workflow.Item{JSON: order, Paired: &workflow.PairedItem{SourceNodeID: "orders", SourcePort: "main", ItemIndex: index}})
	}
	model := newRecordingModel(t, script...)
	_, err := nodes.NewAgentExecutor(ai.NewLoopRuntime(), localPolicy(), nil).Execute(context.Background(), agentIR(t, map[string]any{"prompt": "Look it up."}), workflow.NodeInput{
		"main": items, "model": {modelItem(model.server.URL)}, "tools": {toolItem(descriptor)},
	}, engine.Request{
		Credentials: agentCredentials(), Workflows: workflows, Execution: agentExecution(),
		NodeItems: map[string]expression.NodeItem{"Orders": {
			JSON: orders[0], Items: orders, ItemOrigins: []string{"", ""}, NodeID: "orders", PortOffsets: map[string]int{"main": 0}, PortLengths: map[string]int{"main": 2},
		}},
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	var answers []string
	var offered struct {
		Tools []struct {
			Function struct {
				Parameters map[string]any `json:"parameters"`
			} `json:"function"`
		} `json:"tools"`
	}
	for _, request := range model.requests {
		if err := json.Unmarshal([]byte(request), &offered); err != nil {
			t.Fatal(err)
		}
		var sent struct {
			Messages []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal([]byte(request), &sent)
		for _, message := range sent.Messages {
			if message.Role == "tool" {
				answers = append(answers, message.Content.(string))
			}
		}
	}
	return answers, offered.Tools[0].Function.Parameters
}

// Every tool finds the item of an earlier step that its agent's item came from,
// and `$json` is the agent's item in a tool that says so, as in n8n.
func TestAToolKnowsWhichItemItsAgentAnswers(t *testing.T) {
	t.Parallel()
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"asked": r.URL.Query().Get("q")})
	}))
	t.Cleanup(echo.Close)
	request := func(query string, parameters map[string]any) map[string]any {
		parameters["method"], parameters["url"] = "GET", expr(echo.URL+"/?q="+query)
		return map[string]any{"kind": "tool", "name": "probe", "description": "d", "nodeName": "Probe", "parameters": parameters, "credentials": map[string]any{}}
	}
	workflowTool := func(input map[string]any, parameters map[string]any) map[string]any {
		parameters["workflowInputs"] = input
		return map[string]any{"kind": "workflow", "name": "probe", "description": "d", "nodeName": "Probe", "workflowId": "wf_child", "parameters": parameters}
	}
	agents := func() map[string]any { return map[string]any{nodes.ToolItemSourceKey: nodes.ToolItemSourceAgent} }
	for name, try := range map[string]struct {
		tool      map[string]any
		arguments string
		want      [2]string
		offered   []string
	}{
		"HTTP, an earlier step":         {request("{{ $('Orders').item.json.phone }}", map[string]any{}), `{}`, [2]string{"0811", "0822"}, []string{"input"}},
		"HTTP, the model's":             {request("{{ $json.phone }}", map[string]any{}), `{"phone":"0899"}`, [2]string{"0899", "0899"}, []string{"input"}},
		"HTTP, the agent's item":        {request("{{ $json.phone }}", agents()), `{"phone":"0899"}`, [2]string{"0811", "0822"}, nil},
		"HTTP, the agent's and $fromAI": {request("{{ $json.phone }}-{{ $fromAI('kind') }}", agents()), `{"kind":"x"}`, [2]string{"0811-x", "0822-x"}, []string{"kind"}},
		"workflow, the agent's item":    {workflowTool(map[string]any{"a": expr("{{ $json.phone }}")}, agents()), `{}`, [2]string{`"a":"0811"`, `"a":"0822"`}, []string{"input"}},
		"workflow, an earlier step":     {workflowTool(map[string]any{"a": expr("{{ $('Orders').item.json.phone }}")}, map[string]any{}), `{}`, [2]string{`"a":"0811"`, `"a":"0822"`}, []string{"input"}},
		"code, an earlier step":         {map[string]any{"kind": "code", "name": "probe", "description": "d", "nodeName": "Probe", "jsCode": "return $('Orders').item.json.phone + query"}, `{"query":"!"}`, [2]string{"0811!", "0822!"}, []string{"query"}},
	} {
		answers, offered := answeredForEachOrder(t, try.tool, try.arguments, &echoWorkflows{})
		if len(answers) != 2 || !strings.Contains(answers[0], try.want[0]) || !strings.Contains(answers[1], try.want[1]) {
			t.Errorf("%s: the tool answered %q, want %q", name, answers, try.want)
		}
		properties, _ := offered["properties"].(map[string]any)
		var names []string
		for key := range properties {
			names = append(names, key)
		}
		if !reflect.DeepEqual(names, try.offered) {
			t.Errorf("%s: the model was offered %v, want %v", name, names, try.offered)
		}
	}
}

// echoWorkflows answers a sub-workflow call with the input it was given.
type echoWorkflows struct{ engine.WorkflowInvoker }

func (*echoWorkflows) InvokeWorkflow(_ context.Context, _ engine.ExecutionContext, call engine.WorkflowCall) (engine.WorkflowCallResult, error) {
	return engine.WorkflowCallResult{Items: call.Items}, nil
}

// Every kind of tool reads the item its agent is answering, its place among the
// agent's items, and the earlier items it came from: also where a step in between
// left items out or changed their order.
func TestAToolReadsTheItemOfItsAgentInARun(t *testing.T) {
	t.Parallel()
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/feed" {
			_, _ = fmt.Fprintf(w, `<rss version="2.0"><channel><title>x</title><item><title>%s</title></item></channel></rss>`, r.URL.Query().Get("q"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"asked": r.URL.Query().Get("q")})
	}))
	t.Cleanup(echo.Close)

	const reads = "[$itemIndex, $('Each').item.json.plan, $('Each').all()[$itemIndex].json.plan, $json.plan].join('-')"
	agents := func(parameters map[string]any) map[string]any {
		parameters[nodes.ToolItemSourceKey] = nodes.ToolItemSourceAgent
		return parameters
	}
	tools := map[string]workflow.Node{
		"HTTP Request": {Type: nodes.HTTPToolNodeType, Parameters: agents(map[string]any{"method": "GET", "url": expr(echo.URL + "/?q={{ " + reads + " }}")})},
		"RSS, an ordinary node as a tool": {Type: nodes.RssFeedReadToolNodeType,
			Parameters: map[string]any{"url": expr(echo.URL + "/feed?q={{ " + reads + " }}")}},
		"workflow": {Type: nodes.WorkflowToolNodeType, Parameters: agents(map[string]any{"workflowId": "wf_child", "workflowInputs": map[string]any{"a": expr("{{ " + reads + " }}")}})},
		"code":     {Type: nodes.CodeToolNodeType, Parameters: map[string]any{"jsCode": "return " + reads}},
		"agent":    {Type: nodes.AgentToolNodeType, Parameters: map[string]any{"prompt": expr("{{ " + reads + " }}")}},
	}
	wire := func(id, from, port, to, input string) workflow.Connection {
		return workflow.Connection{ID: id, Kind: workflow.ConnectionMain, Source: workflow.Endpoint{NodeID: from, Port: port}, Target: workflow.Endpoint{NodeID: to, Port: input}}
	}
	plan := func(operator, value string) map[string]any {
		return map[string]any{"conditions": []any{map[string]any{"field": "plan", "operator": operator, "value": value}}}
	}
	between := map[string]struct {
		nodes       []workflow.Node
		connections []workflow.Connection
		want        []string
	}{
		"nothing": {nil, []workflow.Connection{wire("b1", "each", "main", "agent", "main")}, []string{"0-a-a-a", "1-b-b-b", "2-c-c-c"}},
		"a filter": {
			[]workflow.Node{{ID: "filter", Name: "Filter", Type: nodes.FilterNodeType, TypeVersion: workflow.V(1), Parameters: plan("notEquals", "a")}},
			[]workflow.Connection{wire("b1", "each", "main", "filter", "main"), wire("b2", "filter", "main", "agent", "main")},
			[]string{"0-b-a-b", "1-c-b-c"},
		},
		"two branches that meet": {
			[]workflow.Node{
				{ID: "if", Name: "IF", Type: "kilasflow.if", TypeVersion: workflow.V(1), Parameters: plan("equals", "b")},
				{ID: "merge", Name: "Merge", Type: "kilasflow.merge", TypeVersion: workflow.V(1), Parameters: map[string]any{"mode": "append"}},
			},
			[]workflow.Connection{wire("b1", "each", "main", "if", "main"), wire("b2", "if", "true", "merge", "input1"), wire("b3", "if", "false", "merge", "input2"), wire("b4", "merge", "main", "agent", "main")},
			[]string{"0-b-a-b", "1-a-b-a", "2-c-c-c"},
		},
	}
	for kind, tool := range tools {
		for way, step := range between {
			t.Run(kind+" after "+way, func(t *testing.T) {
				t.Parallel()
				// The model calls the tool once for each item, and answers with what it said.
				server := openaitest.NewFunc(t, func(request openaitest.Request) openaitest.Reply {
					switch {
					case len(request.Tools) == 0:
						return openaitest.Text(request.Last().Text())
					case len(request.Results()) == 0:
						return openaitest.Calls(openaitest.Call{Name: "probe", Arguments: `{}`})
					}
					return openaitest.Text(request.Results()[0])
				})
				node := tool
				node.ID, node.Name = "tool", "Probe"
				node.Parameters = maps.Clone(tool.Parameters)
				node.Parameters["toolName"], node.Parameters["toolDescription"] = "probe", "d"
				graph := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Look it up."}).customers("a", "b", "c").
					model("model", "gpt-test", server).attach(node, workflow.ConnectionTool, "tool", "tools")
				if kind == "agent" {
					graph.attachTo("tool", workflow.Node{
						ID: "second", Name: "Second", Type: nodes.ChatModelNodeType,
						Parameters:  map[string]any{"model": "second", "baseUrl": server.BaseURL(), "stream": false},
						Credentials: map[string]string{"httpBearerAuth": "cred-key"},
					}, workflow.ConnectionLanguageModel, "model", "model")
				}
				graph.workflows = &echoWorkflows{}
				graph.document.Nodes = append(graph.document.Nodes, step.nodes...)
				graph.document.Connections = append(slices.DeleteFunc(graph.document.Connections, func(connection workflow.Connection) bool { return connection.ID == "c-root" }), step.connections...)
				run := graph.run(t)
				if run.err != nil {
					t.Fatalf("Run() error = %v", run.err)
				}
				answers := run.result.Output["agent"][0]
				if len(answers) != len(step.want) {
					t.Fatalf("the agent answered %d items, want %d", len(answers), len(step.want))
				}
				for index, want := range step.want {
					if answer, _ := json.Marshal(answers[index].JSON["output"]); !strings.Contains(string(answer), want) {
						t.Errorf("item %d: the tool read %s, want %s", index, answer, want)
					}
				}
			})
		}
	}
}

// What tells an item of an earlier step from its neighbours may be its place alone.
func TestAToolPairsByThePlaceOfItsItem(t *testing.T) {
	t.Parallel()
	request := engine.Request{ToolItemIndex: 1, NodeItems: map[string]expression.NodeItem{"Orders": {
		Items: []map[string]any{{"phone": "0811"}, {"phone": "0822"}}, ItemOrigins: []string{"", ""}, LineageReason: "unknown",
	}}}
	context := request.ExpressionContext(workflow.Item{JSON: map[string]any{"n": 1.0}}, workflow.NodeInput{"main": {{JSON: map[string]any{"n": 1.0}}}}, 0)
	got, err := expression.Evaluate("{{ [$node['Orders'].json.phone, $item($itemIndex).$json.n, $item(0).$json.n].join() }}", context)
	if err != nil || got != "0822,1,1" {
		t.Errorf("the tool of the second item read %v (%v), want the second order and its own item", got, err)
	}
}

// Code that reads its query through `$json`, as it had to before 0.2.0, still does,
// also where the agent's item has a field of that name.
func TestACodeToolsItemHoldsItsQuery(t *testing.T) {
	t.Parallel()
	answers, _ := answeredForEachOrder(t, map[string]any{"kind": "code", "name": "probe", "description": "d", "nodeName": "Probe",
		"jsCode": "const first = $input.first().json\nreturn [query, $json.query, first.query, items.length, $json.phone, $('Orders').itemMatching($itemIndex).json.phone, $('Orders').itemMatching(0).json.phone].join()"},
		`{"query":"!"}`, nil)
	if want := []string{"!,!,!,1,0811,0811,0811", "!,!,!,1,0822,0822,0822"}; !reflect.DeepEqual(answers, want) {
		t.Errorf("the code answered %q, want %q", answers, want)
	}
}
