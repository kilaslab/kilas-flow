package engine_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// A form, its rows gathered into one report, and a mail to who sent the form:
// $('Form').item was refused behind the Aggregate, and behind a Code step, though
// there is one item of the form and no other.
func TestDollarItemFindsTheOneItemBehindAGatheredOne(t *testing.T) {
	t.Parallel()
	catalog := testCatalog(t, startType("test.start", "Start"), stepType("test.probe", "Probe"))
	into := func(source, target string) workflow.Connection {
		return workflow.Connection{ID: source + target, Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: source, Port: "main"}, Target: workflow.Endpoint{NodeID: target, Port: "main"}}
	}
	for name, test := range map[string]struct {
		forms, rows int
		gather      workflow.Node
		form, rowed string
	}{
		"aggregate":              {1, 3, workflow.Node{Type: nodes.AggregateNodeType, Parameters: map[string]any{"fieldsToAggregate": "r"}}, "f0 refused 0", " refused 1"},
		"aggregate, many rows":   {1, 500, workflow.Node{Type: nodes.AggregateNodeType, Parameters: map[string]any{"fieldsToAggregate": "r"}}, "f0 refused 0", " refused 1"},
		"aggregate, two forms":   {2, 3, workflow.Node{Type: nodes.AggregateNodeType, Parameters: map[string]any{"fieldsToAggregate": "r"}}, " refused 1", " refused 1"},
		"summarize by the form":  {2, 40, workflow.Node{Type: nodes.SummarizeNodeType, Parameters: map[string]any{"fieldsToSummarize": []any{map[string]any{"field": "r"}}, "fieldsToSplitBy": "who"}}, "f0,f1 refused 0", " refused 2"},
		"a code step of its own": {1, 3, workflow.Node{Type: "test.gather"}, "f0 refused 0", " refused 1"},
		"a code step, two forms": {2, 3, workflow.Node{Type: "test.gather"}, " refused 1", " refused 1"},
	} {
		t.Run(name, func(t *testing.T) {
			test.gather.ID, test.gather.Name, test.gather.TypeVersion = "gather", "Gather", workflow.V(1)
			if test.gather.Type == "test.gather" {
				test.gather.Type = "test.probe"
			}
			ir := compileDoc(t, catalog, workflow.Document{
				SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_gathered", Name: "Gathered", Settings: map[string]any{},
				Nodes: []workflow.Node{
					{ID: "form", Name: "Form", Type: "test.start", TypeVersion: workflow.V(1)},
					{ID: "rows", Name: "Rows", Type: nodes.SplitOutNodeType, TypeVersion: workflow.V(1),
						Parameters: map[string]any{"fieldToSplitOut": "r", "include": "allOtherFields"}},
					test.gather,
					{ID: "probe", Name: "Probe", Type: "test.probe", TypeVersion: workflow.V(1)},
				},
				Connections: []workflow.Connection{into("form", "rows"), into("rows", "gather"), into("gather", "probe")},
			})
			tallies := map[string]*pairingTally{}
			next := 0
			probe := readsProbe(map[string]string{"Form": "{{ $('Form').item.json.who }}", "Rows": "{{ $('Rows').item.json.r }}"}, func(name string, _ workflow.Item) string {
				if name == "Rows" || test.form == " refused 1" {
					return ""
				}
				next++
				return fmt.Sprintf("f%d", next-1)
			}, tallies)
			executors := withExecutors(t, map[string]engine.ExecutorFunc{
				"test.start": func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
					var items []workflow.Item
					for form := range test.forms {
						var rows []any
						for row := range test.rows {
							rows = append(rows, float64(row))
						}
						items = append(items, workflow.Item{JSON: map[string]any{"who": fmt.Sprintf("f%d", form), "r": rows}})
					}
					return workflow.NodeOutput{items}, nil
				},
				"test.probe": func(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
					if ir.ID == "gather" {
						return workflow.NodeOutput{{{JSON: map[string]any{"count": float64(len(input["main"]))}}}}, nil
					}
					return probe(ctx, ir, input, request)
				},
			})
			if _, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{Input: workflow.Item{JSON: map[string]any{}}}); err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			checkTallies(t, tallies, map[string]string{"Form": test.form, "Rows": test.rowed})
		})
	}
}

// Behind many rows an item names what the rows were made from, and that several of
// each node on the way went into it: a later Merge doesn't make one of them the only one.
func TestDollarItemRefusesANodeThatGaveSeveralOfManyRows(t *testing.T) {
	t.Parallel()
	catalog := testCatalog(t, startType("test.start", "Start"), stepType("test.probe", "Probe"))
	into := func(source, target, port string) workflow.Connection {
		return workflow.Connection{ID: source + target, Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: source, Port: "main"}, Target: workflow.Endpoint{NodeID: target, Port: port}}
	}
	step := func(id, kind string, parameters map[string]any) workflow.Node {
		return workflow.Node{ID: id, Name: id, Type: kind, TypeVersion: workflow.V(1), Parameters: parameters}
	}
	for name, test := range map[string]struct {
		nodes       []workflow.Node
		connections []workflow.Connection
		reads       string
	}{
		"merged with one of them": {
			[]workflow.Node{step("rows", nodes.SplitOutNodeType, map[string]any{"fieldToSplitOut": "r"}), step("all", nodes.AggregateNodeType, map[string]any{"fieldsToAggregate": "r"}),
				step("one", nodes.LimitNodeType, map[string]any{"maxItems": 1.0}), step("merge", "kilasflow.merge", map[string]any{"mode": "combineByPosition"})},
			[]workflow.Connection{into("start", "rows", "main"), into("rows", "all", "main"), into("rows", "one", "main"), into("all", "merge", "input1"), into("one", "merge", "input2"), into("merge", "probe", "main")},
			"{{ $('rows').item.json.r }}",
		},
		"ways of two lengths": {
			[]workflow.Node{step("look", "test.probe", nil), step("one", nodes.LimitNodeType, map[string]any{"maxItems": 1.0}), step("rows", nodes.SplitOutNodeType, map[string]any{"fieldToSplitOut": "r", "include": "allOtherFields"}),
				step("merge", "kilasflow.merge", map[string]any{"mode": "append"}), step("all", nodes.AggregateNodeType, map[string]any{"fieldsToAggregate": "who"})},
			[]workflow.Connection{into("start", "look", "main"), into("look", "one", "main"), into("one", "rows", "main"), into("rows", "merge", "input1"), into("look", "merge", "input2"), into("merge", "all", "main"), into("all", "probe", "main")},
			"{{ $('look').item.json.who }}",
		},
	} {
		for _, rows := range []int{3, 40} {
			ir := compileDoc(t, catalog, workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_several", Name: "Several", Settings: map[string]any{},
				Nodes:       append([]workflow.Node{step("start", "test.start", nil), step("probe", "test.probe", nil)}, test.nodes...),
				Connections: test.connections})
			tallies := map[string]*pairingTally{}
			probe := readsProbe(map[string]string{"read": test.reads}, func(string, workflow.Item) string { return "" }, tallies)
			executors := withExecutors(t, map[string]engine.ExecutorFunc{
				"test.start": func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
					list := make([]any, rows)
					for row := range list {
						list[row] = float64(row)
					}
					return workflow.NodeOutput{{{JSON: map[string]any{"who": "ann", "r": list}}, {JSON: map[string]any{"who": "bob", "r": list}}}}, nil
				},
				"test.probe": func(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
					if ir.ID != "probe" {
						return workflow.NodeOutput{input["main"]}, nil
					}
					return probe(ctx, ir, input, request)
				},
			})
			if _, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{Input: workflow.Item{JSON: map[string]any{}}}); err != nil {
				t.Fatal(err)
			}
			if tally := tallies["read"]; len(tally.wrong) > 0 || tally.refused == 0 {
				t.Errorf("%s, %d rows: %v", name, rows, tally.wrong)
			}
		}
	}
}

// Rows that one item got, as from a request or a query, are all of that item, though
// the step says nothing of it.
func TestDollarItemFindsTheItemThatGotManyRows(t *testing.T) {
	t.Parallel()
	catalog := testCatalog(t, startType("test.start", "Start"), stepType("test.probe", "Probe"))
	into := func(source, target string) workflow.Connection {
		return workflow.Connection{ID: source + target, Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: source, Port: "main"}, Target: workflow.Endpoint{NodeID: target, Port: "main"}}
	}
	for _, only := range []bool{true, false} {
		between := workflow.Node{ID: "one", Name: "One", Type: nodes.LimitNodeType, TypeVersion: workflow.V(1), Parameters: map[string]any{"maxItems": 1.0, "keep": "lastItems"}}
		if !only {
			between.Parameters["maxItems"] = 2.0
		}
		ir := compileDoc(t, catalog, workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_rows", Name: "Rows", Settings: map[string]any{},
			Nodes: []workflow.Node{{ID: "people", Name: "People", Type: "test.start", TypeVersion: workflow.V(1)}, between,
				{ID: "query", Name: "Query", Type: "test.probe", TypeVersion: workflow.V(1)},
				{ID: "sort", Name: "Sort", Type: nodes.SortNodeType, TypeVersion: workflow.V(1), Parameters: map[string]any{"sortFieldsUI": "row:desc"}},
				{ID: "probe", Name: "Probe", Type: "test.probe", TypeVersion: workflow.V(1)}},
			Connections: []workflow.Connection{into("people", "one"), into("one", "query"), into("query", "sort"), into("sort", "probe")}})
		tallies := map[string]*pairingTally{}
		probe := readsProbe(map[string]string{"People": "{{ $('People').item.json.who }}"}, func(string, workflow.Item) string {
			if only {
				return "cid"
			}
			return ""
		}, tallies)
		executors := withExecutors(t, map[string]engine.ExecutorFunc{
			"test.start": func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
				return workflow.NodeOutput{{{JSON: map[string]any{"who": "ann"}}, {JSON: map[string]any{"who": "bob"}}, {JSON: map[string]any{"who": "cid"}}}}, nil
			},
			"test.probe": func(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
				if ir.ID == "query" {
					return workflow.NodeOutput{{{JSON: map[string]any{"row": 1.0}}, {JSON: map[string]any{"row": 2.0}}, {JSON: map[string]any{"row": 3.0}}}}, nil
				}
				return probe(ctx, ir, input, request)
			},
		})
		if _, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{Input: workflow.Item{JSON: map[string]any{}}}); err != nil {
			t.Fatal(err)
		}
		want := "cid,cid,cid refused 0"
		if !only {
			want = " refused 3"
		}
		checkTallies(t, tallies, map[string]string{"People": want})
	}
}
