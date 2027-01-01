package nodes_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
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
