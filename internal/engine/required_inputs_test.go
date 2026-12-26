package engine_test

import (
	"context"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// ifIntoMerge is Start → IF, with IF's `true` on Merge's first input and its
// `false` on the second, and Merge feeding After. Start's item has no tier, so
// it always goes to `false`: only the second input ever receives items.
func ifIntoMerge(t *testing.T, mergeParameters map[string]any) workflow.IR {
	t.Helper()
	catalog := testCatalog(t, startType("test.start", "Start"), stepType("test.step", "Step"))
	into := func(id, sourcePort, port string) workflow.Connection {
		return workflow.Connection{ID: id, Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: "if", Port: sourcePort},
			Target: workflow.Endpoint{NodeID: "merge", Port: port}}
	}
	return compileDoc(t, catalog, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            "wf_required_inputs", Name: "IF into a Merge",
		Nodes: []workflow.Node{
			{ID: "start", Name: "Start", Type: "test.start", TypeVersion: workflow.V(1)},
			{ID: "if", Name: "IF", Type: "kilasflow.if", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"conditions": []any{map[string]any{
					"field": "tier", "operator": "equals", "value": "vip",
				}}}},
			{ID: "merge", Name: "Merge", Type: "kilasflow.merge", TypeVersion: workflow.V(1),
				Parameters: mergeParameters, Settings: alwaysOutput},
			{ID: "after", Name: "After", Type: "test.step", TypeVersion: workflow.V(1)},
		},
		Connections: []workflow.Connection{
			mainEdge("c1", "start", "main", "if"),
			into("c2", "true", "input1"),
			into("c3", "false", "input2"),
			mainEdge("c4", "merge", "main", "after"),
		},
		Settings: map[string]any{},
	})
}

// TestMergeChooseBranchDoesNotRunOnOneInput is n8n's rule for its Merge node:
// in `chooseBranch` mode both inputs must have received items before it runs,
// and in every other mode one is enough.
//
// Running it on one side handed that side on as though the author had chosen
// it, and with Always Output Data on, an empty item went on where n8n sends
// nothing at all.
func TestMergeChooseBranchDoesNotRunOnOneInput(t *testing.T) {
	ir := ifIntoMerge(t, map[string]any{"mode": "chooseBranch", "chooseBranch": float64(2)})
	counter := newAlwaysOutputCounter()
	result, err := engine.NewRunner(counter.registry(t, "test.start", "test.step")).Run(context.Background(), ir,
		engine.Request{Input: workflow.Item{JSON: map[string]any{}}})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if skippedRows(result, "merge") != 1 {
		t.Errorf("a chooseBranch Merge with one input delivered has %d skipped rows, want 1: it must not run", skippedRows(result, "merge"))
	}
	for _, run := range result.NodeRuns {
		if run.NodeID == "merge" && !run.Skipped {
			t.Errorf("the chooseBranch Merge ran on one input, with output %v", run.Output)
		}
	}
	if counter.calls["After"] != 0 {
		t.Errorf("After ran %d times below a chooseBranch Merge that got one input, want it not to run", counter.calls["After"])
	}
}

// TestMergeInOtherModesRunsOnOneInput keeps the other half of the rule: an
// append Merge still runs on whichever input received items.
func TestMergeInOtherModesRunsOnOneInput(t *testing.T) {
	ir := ifIntoMerge(t, map[string]any{"mode": "append"})
	counter := newAlwaysOutputCounter()
	result, err := engine.NewRunner(counter.registry(t, "test.start", "test.step")).Run(context.Background(), ir,
		engine.Request{Input: workflow.Item{JSON: map[string]any{}}})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if skippedRows(result, "merge") != 0 {
		t.Errorf("an append Merge with one input delivered has %d skipped rows, want it to run", skippedRows(result, "merge"))
	}
	if counter.calls["After"] != 1 || counter.items["After"] != 1 {
		t.Errorf("below an append Merge, After ran %d times over %d items, want once over the delivered item",
			counter.calls["After"], counter.items["After"])
	}
}

// TestMergeChooseBranchRunsWhenBothInputsDelivered is the case the mode is
// for: both sides arrived, and the chosen one goes on.
func TestMergeChooseBranchRunsWhenBothInputsDelivered(t *testing.T) {
	catalog := testCatalog(t, startType("test.start", "Start"), stepType("test.step", "Step"))
	into := func(id, source, port string) workflow.Connection {
		return workflow.Connection{ID: id, Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: source, Port: "main"},
			Target: workflow.Endpoint{NodeID: "merge", Port: port}}
	}
	ir := compileDoc(t, catalog, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            "wf_required_inputs_both", Name: "Both sides into a chooseBranch Merge",
		Nodes: []workflow.Node{
			{ID: "start", Name: "Start", Type: "test.start", TypeVersion: workflow.V(1)},
			{ID: "left", Name: "Left", Type: "kilasflow.set", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"assignments": map[string]any{"side": "left"}}},
			{ID: "right", Name: "Right", Type: "kilasflow.set", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"assignments": map[string]any{"side": "right"}}},
			{ID: "merge", Name: "Merge", Type: "kilasflow.merge", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"mode": "chooseBranch", "chooseBranch": float64(2)}},
		},
		Connections: []workflow.Connection{
			mainEdge("c1", "start", "main", "left"),
			mainEdge("c2", "start", "main", "right"),
			into("c3", "left", "input1"),
			into("c4", "right", "input2"),
		},
		Settings: map[string]any{},
	})
	counter := newAlwaysOutputCounter()
	result, err := engine.NewRunner(counter.registry(t, "test.start")).Run(context.Background(), ir,
		engine.Request{Input: workflow.Item{JSON: map[string]any{}}})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	output := result.Output["merge"]
	if len(output) != 1 || len(output[0]) != 1 || output[0][0].JSON["side"] != "right" {
		t.Fatalf("chooseBranch Merge output = %#v, want the second input's one item", output)
	}
}

// TestRequiredInputsAreReadFromTheDefinition is the general form: any node
// with several item inputs may name the ones it cannot run without, and the
// scheduler waits for exactly those.
func TestRequiredInputsAreReadFromTheDefinition(t *testing.T) {
	join := node.Definition{
		Group: []node.NodeGroup{node.GroupTransform},
		Type:  "test.join", Version: workflow.V(1), DisplayName: "Join", Category: "Test",
		Inputs: []workflow.Port{
			{Name: "input1", Kind: workflow.ConnectionMain},
			{Name: "input2", Kind: workflow.ConnectionMain},
		},
		Outputs:    []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
		ExecutorID: "test.join",
		RequiredInputsFor: func(map[string]any, workflow.TypeVersion) []string {
			return []string{"input2"}
		},
	}
	catalog := testCatalog(t, startType("test.start", "Start"), stepType("test.step", "Step"), join)
	into := func(id, source, port string) workflow.Connection {
		return workflow.Connection{ID: id, Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: source, Port: "main"},
			Target: workflow.Endpoint{NodeID: "join", Port: port}}
	}
	ir := compileDoc(t, catalog, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            "wf_required_inputs_fixed", Name: "A join that needs its second input",
		Nodes: []workflow.Node{
			{ID: "start", Name: "Start", Type: "test.start", TypeVersion: workflow.V(1)},
			{ID: "left", Name: "Left", Type: "test.step", TypeVersion: workflow.V(1), Position: workflow.Position{X: 200, Y: 0}},
			{ID: "right", Name: "Right", Type: "test.step", TypeVersion: workflow.V(1), Position: workflow.Position{X: 200, Y: 300}},
			{ID: "join", Name: "Join", Type: "test.join", TypeVersion: workflow.V(1)},
		},
		Connections: []workflow.Connection{
			mainEdge("c1", "start", "main", "left"),
			mainEdge("c2", "start", "main", "right"),
			into("c3", "left", "input1"),
			into("c4", "right", "input2"),
		},
		Settings: map[string]any{},
	})

	// Only the first input received items: the second is required, so Join
	// does not run.
	counter := newAlwaysOutputCounter("Right")
	result, err := engine.NewRunner(counter.registry(t, "test.start", "test.step", "test.join")).Run(context.Background(), ir,
		engine.Request{Input: workflow.Item{JSON: map[string]any{}}})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if counter.calls["Join"] != 0 || skippedRows(result, "join") != 1 {
		t.Errorf("without its required input, Join ran %d times with %d skipped rows, want no run and one skipped row",
			counter.calls["Join"], skippedRows(result, "join"))
	}

	// Only the second input received items: that is all it requires.
	counter = newAlwaysOutputCounter("Left")
	if _, err := engine.NewRunner(counter.registry(t, "test.start", "test.step", "test.join")).Run(context.Background(), ir,
		engine.Request{Input: workflow.Item{JSON: map[string]any{}}}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if counter.calls["Join"] != 1 || counter.items["Join"] != 1 {
		t.Errorf("with its required input delivered, Join ran %d times over %d items, want once over that item",
			counter.calls["Join"], counter.items["Join"])
	}
}

// Execute Once is the first item of each input, as in n8n. The tools of an agent come
// in over a port too, and none of them is left out.
func TestExecuteOnceTakesTheFirstItemOfEachInput(t *testing.T) {
	seen := map[string]int{}
	several := func(count int) engine.ExecutorFunc {
		return func(_ context.Context, ir workflow.IRNode, _ workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			items := make([]workflow.Item, count)
			for index := range items {
				items[index].JSON = map[string]any{"from": ir.ID, "index": index}
			}
			return workflow.NodeOutput{items}, nil
		}
	}
	tool := startType("test.tool", "Tool")
	tool.Outputs = []workflow.Port{{Name: "tool", Kind: workflow.ConnectionTool}}
	reader := stepType("test.reader", "Reader")
	reader.Inputs = append(reader.Inputs, workflow.Port{Name: "tool", Kind: workflow.ConnectionTool})
	catalog := testCatalog(t, startType("test.start", "Start"), stepType("test.several", "Several"), tool, reader)
	executors := withExecutors(t, map[string]engine.ExecutorFunc{
		"test.start": several(3), "test.several": several(3), "test.tool": several(1),
		"test.reader": func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			for port, items := range input {
				seen[port] = len(items)
			}
			return workflow.NodeOutput{input["main"]}, nil
		},
	})
	once := map[string]any{"executeOnce": true}
	ir := compileDoc(t, catalog, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_once", Name: "Execute once",
		Nodes: []workflow.Node{
			{ID: "start", Name: "Start", Type: "test.start", TypeVersion: workflow.V(1)},
			{ID: "left", Name: "Left", Type: "test.several", TypeVersion: workflow.V(1)},
			{ID: "right", Name: "Right", Type: "test.several", TypeVersion: workflow.V(1)},
			{ID: "merge", Name: "Merge", Type: "kilasflow.merge", TypeVersion: workflow.V(1), Settings: once},
			{ID: "tool1", Name: "Tool 1", Type: "test.tool", TypeVersion: workflow.V(1)},
			{ID: "tool2", Name: "Tool 2", Type: "test.tool", TypeVersion: workflow.V(1)},
			{ID: "reader", Name: "Reader", Type: "test.reader", TypeVersion: workflow.V(1), Settings: once},
		},
		Connections: []workflow.Connection{
			mainEdge("c1", "start", "main", "left"), mainEdge("c2", "start", "main", "right"),
			{ID: "c3", Kind: workflow.ConnectionMain, Source: workflow.Endpoint{NodeID: "left", Port: "main"}, Target: workflow.Endpoint{NodeID: "merge", Port: "input1"}},
			{ID: "c4", Kind: workflow.ConnectionMain, Source: workflow.Endpoint{NodeID: "right", Port: "main"}, Target: workflow.Endpoint{NodeID: "merge", Port: "input2"}},
			mainEdge("c5", "merge", "main", "reader"),
			{ID: "c6", Kind: workflow.ConnectionTool, Source: workflow.Endpoint{NodeID: "tool1", Port: "tool"}, Target: workflow.Endpoint{NodeID: "reader", Port: "tool"}},
			{ID: "c7", Kind: workflow.ConnectionTool, Source: workflow.Endpoint{NodeID: "tool2", Port: "tool"}, Target: workflow.Endpoint{NodeID: "reader", Port: "tool"}},
		},
		Settings: map[string]any{},
	})
	result, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{Input: workflow.Item{JSON: map[string]any{}}})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	for _, run := range result.NodeRuns {
		if run.NodeID == "merge" && (len(run.Output) != 1 || len(run.Output[0]) != 2) {
			t.Errorf("the Merge hands on %v, want the first item of each input", run.Output)
		}
	}
	if seen["main"] != 1 || seen["tool"] != 2 {
		t.Errorf("the node got %d items and %d tools, want 1 and both", seen["main"], seen["tool"])
	}
}
