package nodes_test

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// A payment of this year, its time in seconds, is after the start of the year, and a
// stock nobody filled in is not 0. A step saved before 0.2.0 goes on sending both the
// other way.
func TestStepsThatCompareReadUnixSecondsAndOpenFields(t *testing.T) {
	t.Parallel()

	for _, condition := range []map[string]any{{
		"leftValue":  map[string]any{"mode": "expression", "value": "{{ $json.created }}"},
		"operator":   map[string]any{"type": "dateTime", "operation": "after"},
		"rightValue": "2026-01-01",
	}, {
		"leftValue":  map[string]any{"mode": "expression", "value": "{{ $json.stock }}"},
		"operator":   map[string]any{"type": "number", "operation": "notEquals"},
		"rightValue": float64(0),
	}} {
		stepsCompare(t, map[string]any{"combinator": "and", "conditions": []any{condition}})
	}
}

func stepsCompare(t *testing.T, filter map[string]any) {
	t.Helper()
	kind := filter["conditions"].([]any)[0].(map[string]any)["operator"].(map[string]any)["type"].(string)
	for name, step := range map[string]struct {
		nodeType, executor string
		parameters         map[string]any
	}{
		"If":     {"kilasflow.if", "core.if", map[string]any{"conditions": filter}},
		"Filter": {nodes.FilterNodeType, nodes.FilterExecutorID, map[string]any{"conditions": filter}},
		"Switch": {nodes.SwitchNodeType, nodes.SwitchExecutorID, map[string]any{"rules": []any{map[string]any{"conditions": filter}}}},
	} {
		t.Run(name+" "+kind, func(t *testing.T) {
			for _, old := range []bool{false, true} {
				ir := flowNode(t, step.nodeType, step.parameters)
				if old {
					// As a workflow from before is read.
					document := workflow.Document{Nodes: []workflow.Node{{Type: step.nodeType, Parameters: step.parameters}}}
					workflow.KeepOldResults(&document)
					ir.Settings = document.Nodes[0].Settings
				}
				output, err := flowExecutor(t, step.executor).Execute(t.Context(), ir, workflow.NodeInput{"main": {
					{JSON: map[string]any{"created": float64(1785715200), "stock": ""}},
				}}, engine.Request{})
				if err != nil {
					t.Fatalf("Execute() error = %v", err)
				}
				if passed := len(output[0]) == 1; passed == old {
					t.Errorf("saved before 0.2.0 = %t: the item passed = %t", old, passed)
				}
			}
		})
	}
}
