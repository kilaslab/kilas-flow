package engine_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// `$prevNode` is the node, the output and the run that handed the item over, and
// `$item(i)` reads another item of the same input with what it descends from.
//
// Gate sends a and b out of true and c out of false. One hangs off false, and
// Last behind it. Both takes the two outputs into one input.
func TestPrevNodeAndItemReadWhereAnItemCameFrom(t *testing.T) {
	gate := stepType("test.gate", "Gate")
	gate.Outputs = []workflow.Port{{Name: "true", Kind: workflow.ConnectionMain}, {Name: "false", Kind: workflow.ConnectionMain}}
	catalog := testCatalog(t, startType("test.start", "Start"), stepType("test.step", "Step"), gate)
	node := func(id, name, typeID string, x float64) workflow.Node {
		return workflow.Node{ID: id, Name: name, Type: typeID, TypeVersion: workflow.V(1), Position: workflow.Position{X: x}}
	}
	ir := compileDoc(t, catalog, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_prev_node", Name: "Where an item came from",
		Nodes: []workflow.Node{
			node("start", "Start", "test.start", 0), node("gate", "Gate", "test.gate", 100),
			node("one", "One", "test.step", 200), node("last", "Last", "test.step", 300), node("both", "Both", "test.step", 200),
		},
		Connections: []workflow.Connection{
			mainEdge("c1", "start", "main", "gate"), mainEdge("c2", "gate", "false", "one"), mainEdge("c3", "one", "main", "last"),
			mainEdge("c4", "gate", "true", "both"), mainEdge("c5", "gate", "false", "both"),
		},
		Settings: map[string]any{},
	})
	read := map[string][]string{}
	executors := withExecutors(t, map[string]engine.ExecutorFunc{
		"test.start": func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
			return workflow.NodeOutput{{{JSON: map[string]any{}}}}, nil
		},
		"test.gate": func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
			item := func(v string) workflow.Item { return workflow.Item{JSON: map[string]any{"v": v}} }
			return workflow.NodeOutput{{item("a"), item("b")}, {item("c")}}, nil
		},
		"test.step": func(_ context.Context, node workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
			output := make([]workflow.Item, 0, len(input["main"]))
			for index, item := range input["main"] {
				value, err := expression.Evaluate("{{ [$prevNode.name, $prevNode.outputIndex, $prevNode.runIndex,"+
					" $item(0).$json.v, $item($itemIndex).$node['Gate'].json.v, $item(0).$node.Gate.json.v] }}", request.ExpressionContext(item, input, index))
				if err != nil {
					return nil, err
				}
				text, err := json.Marshal(value)
				if err != nil {
					return nil, err
				}
				read[node.Name] = append(read[node.Name], string(text))
				output = append(output, workflow.Item{JSON: item.JSON, Paired: item.Paired})
			}
			return workflow.NodeOutput{output}, nil
		},
	})
	if _, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{Input: workflow.Item{JSON: map[string]any{}}}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	for name, want := range map[string][]string{
		"One":  {`["Gate",1,0,"c","c","c"]`},
		"Last": {`["One",0,0,"c","c","c"]`},
		"Both": {`["Gate",0,0,"a","a","a"]`, `["Gate",0,0,"a","b","a"]`, `["Gate",1,0,"a","c","a"]`},
	} {
		if got := read[name]; len(got) != len(want) {
			t.Errorf("%s read %v, want %v", name, got, want)
			continue
		}
		for index := range want {
			if read[name][index] != want[index] {
				t.Errorf("%s item %d read %s, want %s", name, index, read[name][index], want[index])
			}
		}
	}
}
