package engine_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// readsPaired reads an expression for each item it gets but the customers, and notes what it gave.
func readsPaired(text string, seen *[]string) engine.ExecutorFunc {
	return func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
		for index, item := range input["main"] {
			if item.JSON["who"] != nil {
				continue // It came from the customers themselves.
			}
			resolved, err := expression.Resolve(map[string]any{"read": map[string]any{"mode": "expression", "value": text}}, request.ExpressionContext(item, input, index))
			if err != nil {
				*seen = append(*seen, "refused")
				continue
			}
			*seen = append(*seen, fmt.Sprint(resolved["read"]))
		}
		return workflow.NodeOutput{input["main"]}, nil
	}
}

// keeping runs a workflow, and then one step of it with the outputs of some others.
func keeping(t *testing.T, ir workflow.IR, executors *engine.Registry, seen *[]string, step string, kept ...string) {
	t.Helper()
	request := engine.Request{Input: workflow.Item{JSON: map[string]any{}}}
	result, err := engine.NewRunner(executors).Run(t.Context(), ir, request)
	if err != nil {
		t.Fatal(err)
	}
	reused := map[string]workflow.NodeOutput{}
	for _, run := range result.NodeRuns {
		for _, id := range kept {
			if run.NodeID == id {
				reused[id] = run.Output
			}
		}
	}
	*seen = nil
	request.Partial = &engine.Partial{DestinationNodeID: step, Reused: reused}
	if _, err := engine.NewRunner(executors).Run(t.Context(), ir, request); err != nil {
		t.Fatal(err)
	}
}

// A Code step drops the first customer and says nothing of it, and a query then gives
// several rows for one. Run alone, the step behind them must not take the customer at the
// row's position.
func TestAStepRunAlonePairsNothingByPosition(t *testing.T) {
	t.Parallel()
	catalog := testCatalog(t, startType("test.start", "Start"), stepType("test.code", "Code"), stepType("test.query", "Query"), stepType("test.probe", "Probe"))
	for name, test := range map[string]struct{ kind, field string }{
		"a query":              {"test.query", ""},
		"a list that is split": {nodes.SplitOutNodeType, "orders"},
	} {
		for _, kept := range [][]string{{"rows"}, {"rows", "customers"}} {
			t.Run(name+", kept "+strings.Join(kept, " and "), func(t *testing.T) {
				t.Parallel()
				parameters := map[string]any{"fieldToSplitOut": test.field}
				ir := compileDoc(t, catalog, workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf", Name: "P", Settings: map[string]any{}, Nodes: []workflow.Node{
					{ID: "customers", Name: "Customers", Type: "test.start", TypeVersion: workflow.V(1)},
					{ID: "code", Name: "Code", Type: "test.code", TypeVersion: workflow.V(1)},
					{ID: "rows", Name: "Rows", Type: test.kind, TypeVersion: workflow.V(1), Parameters: parameters},
					{ID: "probe", Name: "Probe", Type: "test.probe", TypeVersion: workflow.V(1)},
				}, Connections: []workflow.Connection{mainEdge("1", "customers", "main", "code"), mainEdge("2", "code", "main", "rows"), mainEdge("3", "rows", "main", "probe"), mainEdge("4", "customers", "main", "probe")}})
				var seen []string
				keeping(t, ir, withExecutors(t, map[string]engine.ExecutorFunc{
					"test.start": func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
						return workflow.NodeOutput{{{JSON: map[string]any{"who": "ann"}}, {JSON: map[string]any{"who": "bob"}}, {JSON: map[string]any{"who": "cid"}}}}, nil
					},
					"test.code": func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
						return workflow.NodeOutput{{{JSON: map[string]any{"orders": []any{1.0}}}, {JSON: map[string]any{"orders": []any{2.0, 3.0}}}}}, nil
					},
					"test.query": func(_ context.Context, ir workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
						made := make([]workflow.Item, 3)
						workflow.PairMade(ir.ID, input["main"], made, []int{1, 3})
						return workflow.NodeOutput{made}, nil
					},
					"test.probe": readsPaired("{{ $('Customers').item.json.who }}", &seen),
				}), &seen, "probe", kept...)
				for _, read := range seen {
					if read != "refused" {
						t.Errorf("read %q, want every item refused", seen)
						break
					}
				}
				if len(seen) == 0 {
					t.Error("the step got no items")
				}
			})
		}
	}
}

// Merge puts each customer beside a row of the sum of all. With the sum kept from the last
// run, the way through it still leads to every customer.
func TestAKeptStepStillHidesWhatFedIt(t *testing.T) {
	t.Parallel()
	catalog := testCatalog(t, startType("test.start", "Start"), stepType("test.probe", "Probe"))
	into := func(source, target, port string) workflow.Connection {
		return workflow.Connection{ID: source + target + port, Kind: workflow.ConnectionMain, Source: workflow.Endpoint{NodeID: source, Port: "main"}, Target: workflow.Endpoint{NodeID: target, Port: port}}
	}
	ir := compileDoc(t, catalog, workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf", Name: "P", Settings: map[string]any{}, Nodes: []workflow.Node{
		{ID: "customers", Name: "Customers", Type: "test.start", TypeVersion: workflow.V(1)},
		{ID: "sum", Name: "Sum", Type: nodes.AggregateNodeType, TypeVersion: workflow.V(1), Parameters: map[string]any{"fieldsToAggregate": "id"}},
		{ID: "merge", Name: "Merge", Type: "kilasflow.merge", TypeVersion: workflow.V(1), Parameters: map[string]any{"mode": "combineByPosition"}},
		{ID: "probe", Name: "Probe", Type: "test.probe", TypeVersion: workflow.V(1)},
	}, Connections: []workflow.Connection{into("customers", "sum", "main"), into("customers", "merge", "input1"), into("sum", "merge", "input2"), into("merge", "probe", "main")}})
	var seen []string
	keeping(t, ir, withExecutors(t, map[string]engine.ExecutorFunc{
		"test.start": func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
			return workflow.NodeOutput{{{JSON: map[string]any{"id": 1.0}}, {JSON: map[string]any{"id": 2.0}}}}, nil
		},
		"test.probe": readsPaired("{{ $('Customers').item.json.id }}", &seen),
	}), &seen, "probe", "sum")
	if len(seen) != 1 || seen[0] != "refused" {
		t.Errorf("read %q, want one item, refused as in a whole run", seen)
	}
}

// A form's item and the rows made of it meet in a Merge, and Aggregate gathers them: all of
// it comes from the one item the form gave, however many rows there are.
func TestTheOnlyItemOfANodeIsFoundBehindManyRows(t *testing.T) {
	t.Parallel()
	for _, rows := range []int{5, 8, 40} {
		t.Run(fmt.Sprint(rows), func(t *testing.T) {
			t.Parallel()
			catalog := testCatalog(t, startType("test.start", "Start"), stepType("test.probe", "Probe"))
			into := func(source, target, port string) workflow.Connection {
				return workflow.Connection{ID: source + target + port, Kind: workflow.ConnectionMain, Source: workflow.Endpoint{NodeID: source, Port: "main"}, Target: workflow.Endpoint{NodeID: target, Port: port}}
			}
			ir := compileDoc(t, catalog, workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf", Name: "P", Settings: map[string]any{}, Nodes: []workflow.Node{
				{ID: "start", Name: "Start", Type: "test.start", TypeVersion: workflow.V(1)},
				{ID: "form", Name: "Form", Type: "kilasflow.set", TypeVersion: workflow.V(1), Parameters: map[string]any{"assignments": map[string]any{"name": "ann"}}},
				{ID: "rows", Name: "Rows", Type: nodes.SplitOutNodeType, TypeVersion: workflow.V(1), Parameters: map[string]any{"fieldToSplitOut": "r"}},
				{ID: "merge", Name: "Merge", Type: "kilasflow.merge", TypeVersion: workflow.V(1), Parameters: map[string]any{"mode": "append"}},
				{ID: "all", Name: "All", Type: nodes.AggregateNodeType, TypeVersion: workflow.V(1), Parameters: map[string]any{"fieldsToAggregate": "r"}},
				{ID: "probe", Name: "Probe", Type: "test.probe", TypeVersion: workflow.V(1)},
			}, Connections: []workflow.Connection{into("start", "form", "main"), into("form", "rows", "main"), into("rows", "merge", "input1"), into("form", "merge", "input2"), into("merge", "all", "main"), into("all", "probe", "main")}})
			var seen []string
			if _, err := engine.NewRunner(withExecutors(t, map[string]engine.ExecutorFunc{
				"test.start": func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
					return workflow.NodeOutput{{{JSON: map[string]any{"r": make([]any, rows)}}}}, nil
				},
				"test.probe": readsPaired("{{ $('Form').item.json.name }}", &seen),
			})).Run(t.Context(), ir, engine.Request{Input: workflow.Item{JSON: map[string]any{}}}); err != nil {
				t.Fatal(err)
			}
			if len(seen) != 1 || seen[0] != "ann" {
				t.Errorf("read %q, want the form's own item", seen)
			}
		})
	}
}
