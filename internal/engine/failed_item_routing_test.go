package engine_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// TestAnItemAnIfOrFilterFailsOnGoesWhereN8NSendsIt covers the real If and
// Filter nodes under continueRegularOutput. An item whose value cannot be read
// as a number fails the strict condition. n8n's If sends that item, as it came
// in, to its false branch and its Filter discards it. Before, the runner laid an
// error item on the first output: the item passed the Filter, or took the true
// branch, with none of its fields. The closest test,
// TestAWholeBatchNodeReportingItemOutcomesContinuesPastTheFailedItem, runs a
// test node, whose first output is where the error item belongs.
func TestAnItemAnIfOrFilterFailsOnGoesWhereN8NSendsIt(t *testing.T) {
	conditions := map[string]any{
		"combinator": "and",
		"options":    map[string]any{"typeValidation": "strict"},
		"conditions": []any{map[string]any{
			"leftValue":  map[string]any{"mode": "expression", "value": "{{ $json.v }}"},
			"operator":   map[string]any{"type": "number", "operation": "gt"},
			"rightValue": float64(0),
		}},
	}
	for _, test := range []struct {
		nodeType string
		onError  string
		want     string
	}{
		{"kilasflow.if", "continueRegularOutput", "1,4 | 2,3"},
		{nodes.FilterNodeType, "continueRegularOutput", "1,4"},
		// An error output still takes the failed item with its fields.
		{"kilasflow.if", "continueErrorOutput", "1,4 | 3 | 2"},
		{nodes.FilterNodeType, "continueErrorOutput", "1,4 | 2"},
	} {
		catalog := testCatalog(t, startType("test.items", "Items"))
		ir := compileDoc(t, catalog, workflow.Document{
			SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_failed_item", Name: "Failed item",
			Nodes: []workflow.Node{
				{ID: "items", Name: "Items", Type: "test.items", TypeVersion: workflow.V(1)},
				{ID: "check", Name: "Check", Type: test.nodeType, TypeVersion: workflow.V(1),
					Parameters: map[string]any{"conditions": conditions},
					Settings:   map[string]any{"onError": test.onError}},
			},
			Connections: []workflow.Connection{mainEdge("c1", "items", "main", "check")},
			Settings:    map[string]any{},
		})
		executors := withExecutors(t, map[string]engine.ExecutorFunc{
			"test.items": func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
				return workflow.NodeOutput{{
					{JSON: map[string]any{"id": float64(1), "v": float64(5)}},
					{JSON: map[string]any{"id": float64(2), "v": "abc"}},
					{JSON: map[string]any{"id": float64(3), "v": float64(-1)}},
					{JSON: map[string]any{"id": float64(4), "v": float64(9)}},
				}}, nil
			},
		})
		result, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{Input: workflow.Item{JSON: map[string]any{}}})
		if err != nil {
			t.Fatalf("%s %s: Run() error = %v", test.nodeType, test.onError, err)
		}
		var ports []string
		for _, run := range nodeRuns(result, "check") {
			for _, port := range run.Output {
				var ids []string
				for _, item := range port {
					ids = append(ids, fmt.Sprint(item.JSON["id"]))
				}
				ports = append(ports, strings.Join(ids, ","))
			}
		}
		if got := strings.Join(ports, " | "); got != test.want {
			t.Errorf("%s %s: ports %q, want %q", test.nodeType, test.onError, got, test.want)
		}
	}
}
