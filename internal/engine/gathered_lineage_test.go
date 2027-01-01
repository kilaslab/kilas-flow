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
