package engine_test

import (
	"context"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// A database driver answers with int64. Expressions and conditions on the next
// node have to read it as the number the trace shows.
func TestAWholeNumberFromADatabaseIsANumberToTheNextNode(t *testing.T) {
	t.Parallel()

	const beyondFloat = int64(1<<53 + 1) // as a float64 it would be 2^53
	expression := func(value string) map[string]any {
		return map[string]any{"mode": "expression", "value": value}
	}
	for name, probe := range map[string]struct {
		expression string
		want       any
	}{
		"greater than":            {"{{ $json.id > 0 }}", true},
		"times":                   {"{{ $json.qty * $json.price }}", float64(300)},
		"plus":                    {"{{ $json.qty + 1 }}", float64(4)},
		"minus":                   {"{{ $json.price - $json.qty }}", float64(97)},
		"strictly equal":          {"{{ $json.qty === 3 }}", true},
		"loosely equal to text":   {"{{ $json.qty == '3' }}", true},
		"zero is false":           {"{{ $json.none ? 'some' : 'none' }}", "none"},
		"beside text":             {"{{ 'order ' + $json.qty }}", "order 3"},
		"inside a list":           {"{{ $json.list[0] + $json.list[1] }}", float64(3)},
		"by the node's name":      {"{{ $('Rows').first().json.qty + 1 }}", float64(4)},
		"a large ID compared":     {"{{ $json.large > 5 }}", true},
		"a large ID passed along": {"{{ $json.large }}", beyondFloat},
		"a large ID in text":      {"{{ 'id ' + $json.large }}", "id 9007199254740993"},
		"a large ID equals":       {"{{ $json.large === $json.large }}", true},
		"a large ID is true":      {"{{ $json.large ? 'yes' : 'no' }}", "yes"},
		"a large ID plus one":     {"{{ $json.large + 1 > $json.qty }}", true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			result := runAfterRows(t, beyondFloat, workflow.Node{
				ID: "next", Name: "Next", Type: "kilasflow.set", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"assignments": map[string]any{"out": expression(probe.expression)}},
			})
			if got := nodeRun(t, result, "next").Output[0][0].JSON["out"]; got != probe.want {
				t.Errorf("%s = %#v, want %#v", probe.expression, got, probe.want)
			}
		})
	}

	for _, probe := range []struct {
		left string
		want int // the IF output the item leaves through
	}{{"{{ $json.qty }}", 0}, {"{{ $json.none }}", 1}, {"{{ $json.large }}", 0}} {
		result := runAfterRows(t, beyondFloat, workflow.Node{
			ID: "next", Name: "Next", Type: "kilasflow.if", TypeVersion: workflow.V(1),
			Parameters: map[string]any{"conditions": map[string]any{
				"combinator": "and", "options": map[string]any{"typeValidation": "strict"},
				"conditions": []any{map[string]any{
					"leftValue": expression(probe.left), "rightValue": float64(0),
					"operator": map[string]any{"type": "number", "operation": "gt"},
				}},
			}},
		})
		if output := nodeRun(t, result, "next").Output; len(output[probe.want]) != 1 {
			t.Errorf("IF %s > 0 sent the item to the other output: %v", probe.left, output)
		}
	}
}

// runAfterRows runs one node after a stand-in for a database node.
func runAfterRows(t *testing.T, large int64, next workflow.Node) engine.Result {
	t.Helper()
	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatal(err)
	}
	main := []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}}
	if err := catalog.Register(node.Definition{Type: "test.rows", Version: workflow.V(1), DisplayName: "Rows", Category: "Test", Group: []node.NodeGroup{node.GroupInput}, Inputs: main, Outputs: main, ExecutorID: "test.rows"}); err != nil {
		t.Fatal(err)
	}
	ir, err := workflow.Compile(workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_rows", Name: "Rows", Settings: map[string]any{},
		Nodes: []workflow.Node{
			{ID: "manual", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "rows", Name: "Rows", Type: "test.rows", TypeVersion: workflow.V(1)},
			next,
		},
		Connections: []workflow.Connection{
			{ID: "c1", Kind: workflow.ConnectionMain, Source: workflow.Endpoint{NodeID: "manual", Port: "main"}, Target: workflow.Endpoint{NodeID: "rows", Port: "main"}},
			{ID: "c2", Kind: workflow.ConnectionMain, Source: workflow.Endpoint{NodeID: "rows", Port: "main"}, Target: workflow.Endpoint{NodeID: next.ID, Port: "main"}},
		},
	}, catalog)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, safehttp.DefaultPolicy(), sqlnode.Guard{}, ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatal(err)
	}
	rows := func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
		return workflow.NodeOutput{{{JSON: map[string]any{
			"id": int64(1), "qty": int64(3), "price": int32(100), "none": int64(0), "large": large,
			"list": []any{int64(1), int(2)},
		}}}}, nil
	}
	if err := executors.Register("test.rows", engine.ExecutorFunc(rows)); err != nil {
		t.Fatal(err)
	}
	result, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{Input: workflow.Item{JSON: map[string]any{}}})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	return result
}
