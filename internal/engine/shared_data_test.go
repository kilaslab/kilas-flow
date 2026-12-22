package engine_test

import (
	"context"
	"encoding/json"
	"runtime"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// sharedDataRun runs a document whose test.scribble nodes write into
// everything they are handed.
func sharedDataRun(t *testing.T, document workflow.Document, input map[string]any) engine.Result {
	t.Helper()
	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatal(err)
	}
	main := []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}}
	if err := catalog.Register(node.Definition{Type: "test.scribble", Version: workflow.V(1), DisplayName: "Scribble", Category: "Test", Group: []node.NodeGroup{node.GroupTransform}, Inputs: main, Outputs: main, ExecutorID: "test.scribble"}); err != nil {
		t.Fatal(err)
	}
	document.SchemaVersion, document.Settings = workflow.CurrentSchemaVersion, map[string]any{}
	ir, err := workflow.Compile(document, catalog)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, safehttp.DefaultPolicy(), sqlnode.Guard{}, ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatal(err)
	}
	scribble := func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
		for _, item := range input["main"] {
			item.JSON["scribbled"] = true
			if deep, ok := item.JSON["deep"].(map[string]any); ok {
				deep["value"] = "scribbled"
				if list, ok := deep["list"].([]any); ok {
					list[0] = "scribbled"
				}
			}
		}
		return workflow.NodeOutput{input["main"]}, nil
	}
	if err := executors.Register("test.scribble", engine.ExecutorFunc(scribble)); err != nil {
		t.Fatal(err)
	}
	result, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{Input: workflow.Item{JSON: input}})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	return result
}

func asJSON(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

// Nodes read the data of the ones before them where it is, so an executor that
// writes into its input must be writing into a copy: neither the recorded
// trace nor a sibling on the same output may see it.
func TestAnExecutorCannotChangeWhatAnotherNodeRecorded(t *testing.T) {
	result := sharedDataRun(t, workflow.Document{
		ID: "wf_shared", Name: "Shared data",
		Nodes: []workflow.Node{
			{ID: "manual", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "first", Name: "First", Type: "test.scribble", TypeVersion: workflow.V(1)},
			{ID: "set", Name: "Set", Type: "kilasflow.set", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"assignments": map[string]any{"deep.value": "dotted"}}},
			{ID: "second", Name: "Second", Type: "test.scribble", TypeVersion: workflow.V(1)},
			{ID: "sibling", Name: "Sibling", Type: "kilasflow.set", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"assignments": map[string]any{"seen": map[string]any{"mode": "expression", "value": "{{ $('Manual Trigger').item.json.deep.value }}"}}}},
		},
		Connections: []workflow.Connection{mainEdge("manual-first", "manual", "main", "first"), mainEdge("manual-set", "manual", "main", "set"), mainEdge("set-second", "set", "main", "second"), mainEdge("manual-sibling", "manual", "main", "sibling")},
	}, map[string]any{"deep": map[string]any{"value": "original", "list": []any{"original"}}})

	const original = `{"deep":{"list":["original"],"value":"original"}}`
	runs := map[string]engine.NodeRun{}
	for _, run := range result.NodeRuns {
		runs[run.NodeID] = run
	}
	for name, got := range map[string]any{
		"the trigger's output": runs["manual"].Output[0][0].JSON,
		"first's input":        runs["first"].Input["main"][0].JSON,
		"set's input":          runs["set"].Input["main"][0].JSON,
		"sibling's input":      runs["sibling"].Input["main"][0].JSON,
	} {
		if text := asJSON(t, got); text != original {
			t.Errorf("%s = %s, want %s", name, text, original)
		}
	}
	const dotted = `{"deep":{"list":["original"],"value":"dotted"}}`
	if got := asJSON(t, runs["set"].Output[0][0].JSON); got != dotted {
		t.Errorf("set's output = %s, want %s", got, dotted)
	}
	if got := asJSON(t, runs["second"].Input["main"][0].JSON); got != dotted {
		t.Errorf("second's input = %s, want %s", got, dotted)
	}
	if got := runs["sibling"].Output[0][0].JSON["seen"]; got != "original" {
		t.Errorf("an expression read %v from the trigger, want original", got)
	}
}

// A loop's cost grows with its length and not with the square of it. Counted
// in bytes allocated, which a busy machine does not change.
func TestALongLoopCostsItsLength(t *testing.T) {
	allocated := func(count int) uint64 {
		items := make([]any, count)
		for index := range items {
			items[index] = map[string]any{"n": float64(index), "text": "a customer record of ordinary size"}
		}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		result := sharedDataRun(t, workflow.Document{
			ID: "wf_long_loop", Name: "Long loop",
			Nodes: []workflow.Node{
				{ID: "manual", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
				{ID: "split", Name: "Split Out", Type: nodes.SplitOutNodeType, TypeVersion: workflow.V(1),
					Parameters: map[string]any{"fieldToSplitOut": "items"}},
				{ID: "loop", Name: "Loop Over Items", Type: nodes.LoopNodeType, TypeVersion: workflow.V(1),
					Parameters: map[string]any{"batchSize": 1.0, "maxIterations": 5000.0}},
				{ID: "set", Name: "Set", Type: "kilasflow.set", TypeVersion: workflow.V(1),
					Parameters: map[string]any{"assignments": map[string]any{"done": true}}},
				{ID: "after", Name: "After", Type: "kilasflow.set", TypeVersion: workflow.V(1),
					Parameters: map[string]any{"assignments": map[string]any{"after": true}}},
			},
			Connections: []workflow.Connection{mainEdge("manual-split", "manual", "main", "split"), mainEdge("split-loop", "split", "main", "loop"),
				mainEdge("body", "loop", "loop", "set"),
				mainEdge("set-loop", "set", "main", "loop"), mainEdge("done", "loop", "done", "after")},
		}, map[string]any{"items": items})
		runtime.ReadMemStats(&after)
		if got := len(result.Output["after"][0]); got != count {
			t.Fatalf("the loop returned %d items, want %d", got, count)
		}
		return after.TotalAlloc - before.TotalAlloc
	}
	allocated(10)
	short, long := allocated(250), allocated(1000)
	if ratio := float64(long) / float64(short); ratio > 6 {
		t.Errorf("a loop 4 times as long allocated %.1f times as much (%d against %d bytes)", ratio, long, short)
	}
}

// So does a node that reads an expression for each of its items.
func TestAnExpressionPerItemCostsTheItems(t *testing.T) {
	allocated := func(count int) uint64 {
		items := make([]any, count)
		for index := range items {
			items[index] = map[string]any{"n": float64(index)}
		}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		result := sharedDataRun(t, workflow.Document{
			ID: "wf_many_items", Name: "Many items",
			Nodes: []workflow.Node{
				{ID: "manual", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
				{ID: "split", Name: "Split Out", Type: nodes.SplitOutNodeType, TypeVersion: workflow.V(1),
					Parameters: map[string]any{"fieldToSplitOut": "items"}},
				{ID: "set", Name: "Set", Type: "kilasflow.set", TypeVersion: workflow.V(1),
					Parameters: map[string]any{"assignments": map[string]any{
						"next":   map[string]any{"mode": "expression", "value": "{{ $json.n + 1 }}"},
						"of":     map[string]any{"mode": "expression", "value": "{{ $input.last().json.n + 1 }}"},
						"first":  map[string]any{"mode": "expression", "value": "{{ $('Split Out').first().json.n }}"},
						"paired": map[string]any{"mode": "expression", "value": "{{ $('Split Out').item.json.n }}"},
						"named":  map[string]any{"mode": "expression", "value": "{{ $node['Split Out'].json.n }}"},
					}}},
			},
			Connections: []workflow.Connection{mainEdge("manual-split", "manual", "main", "split"), mainEdge("split-set", "split", "main", "set")},
		}, map[string]any{"items": items})
		runtime.ReadMemStats(&after)
		last := result.Output["set"][0][count-1].JSON
		if last["next"] != float64(count) || last["of"] != float64(count) ||
			last["first"] != 0.0 || last["paired"] != float64(count-1) || last["named"] != float64(count-1) {
			t.Fatalf("the last item of %d = %v", count, last)
		}
		return after.TotalAlloc - before.TotalAlloc
	}
	allocated(10)
	short, long := allocated(500), allocated(5000)
	if ratio := float64(long) / float64(short); ratio > 15 {
		t.Errorf("ten times the items allocated %.1f times as much (%d against %d bytes)", ratio, long, short)
	}
}
