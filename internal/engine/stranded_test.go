package engine_test

import (
	"context"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// TestStrandedDisabledNodesNeverRun is the run-time half of letting an
// imported workflow keep the nodes n8n never ran: a switched-off chain no
// trigger reaches — here one that loops on itself and one that also feeds a
// live Merge — compiles, is never invoked, appears in no run, and does not hold
// up the live Merge it feeds, whether the run is manual or names its trigger.
func TestStrandedDisabledNodesNeverRun(t *testing.T) {
	catalog := testCatalog(t, startType("test.start", "Start"), stepType("test.step", "Step"))
	ir := compileDoc(t, catalog, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            "wf_stranded", Name: "Leftovers beside the flow",
		Nodes: []workflow.Node{
			{ID: "start", Name: "Start", Type: "test.start", TypeVersion: workflow.V(1)},
			{ID: "live", Name: "Live", Type: "test.step", TypeVersion: workflow.V(1)},
			{ID: "merge", Name: "Merge", Type: "kilasflow.merge", TypeVersion: workflow.V(1), Parameters: map[string]any{"mode": "append"}},
			{ID: "orphan", Name: "Orphan", Type: "test.step", TypeVersion: workflow.V(1), Disabled: true},
			{ID: "loop-a", Name: "Loop A", Type: "test.step", TypeVersion: workflow.V(1), Disabled: true},
			{ID: "loop-b", Name: "Loop B", Type: "test.step", TypeVersion: workflow.V(1), Disabled: true},
		},
		Connections: []workflow.Connection{
			mainEdge("c1", "start", "main", "live"),
			{ID: "c2", Kind: workflow.ConnectionMain, Source: workflow.Endpoint{NodeID: "live", Port: "main"}, Target: workflow.Endpoint{NodeID: "merge", Port: "input1"}},
			{ID: "c3", Kind: workflow.ConnectionMain, Source: workflow.Endpoint{NodeID: "orphan", Port: "main"}, Target: workflow.Endpoint{NodeID: "merge", Port: "input2"}},
			mainEdge("c4", "loop-a", "main", "loop-b"),
			mainEdge("c5", "loop-b", "main", "loop-a"),
		},
		Settings: map[string]any{},
	})

	var invoked []string
	executors := engine.NewRegistry()
	if err := executors.Register("test.start", engine.ExecutorFunc(
		func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
			return workflow.NodeOutput{{{JSON: map[string]any{"customer": "Ada"}}}}, nil
		})); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	if err := executors.Register("test.step", engine.ExecutorFunc(
		func(_ context.Context, node workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			invoked = append(invoked, node.Name)
			return workflow.NodeOutput{input["main"]}, nil
		})); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	if err := nodes.RegisterExecutors(executors, safehttp.DefaultPolicy(), sqlnode.Guard{}, ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	runner := engine.NewRunner(executors)

	for _, trigger := range []string{"", "start"} {
		invoked = nil
		result, err := runner.Run(context.Background(), ir, engine.Request{
			Input: workflow.Item{JSON: map[string]any{}}, TriggerNodeID: trigger,
		})
		if err != nil {
			t.Fatalf("Run(trigger %q) error = %v", trigger, err)
		}
		for _, run := range result.NodeRuns {
			switch run.NodeID {
			case "orphan", "loop-a", "loop-b":
				t.Errorf("run (trigger %q) recorded stranded node %q", trigger, run.NodeID)
			}
		}
		for _, name := range invoked {
			if name != "Live" {
				t.Errorf("run (trigger %q) invoked %q, want only Live", trigger, name)
			}
		}
		merge := nodeRun(t, result, "merge")
		if merge.Skipped || len(merge.Output) == 0 || len(merge.Output[0]) != 1 || merge.Output[0][0].JSON["customer"] != "Ada" {
			t.Errorf("run (trigger %q): Merge = %#v, want it to run on Live's one item", trigger, merge)
		}
	}
}
