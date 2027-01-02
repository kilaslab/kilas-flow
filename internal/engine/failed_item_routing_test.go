package engine_test

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// TestAnItemAStepCouldNotCheckIsNoMatch covers the real nodes that choose among
// items under continueRegularOutput. An item whose value cannot be read
// as a number fails the strict condition. n8n's If sends that item, as it came
// in, to its false branch and its Filter discards it. Before, the runner laid an
// error item on the first output: the item passed the Filter, took the true
// branch or the one of a Switch's first rule, was new to Remove Duplicates or in
// A only, with none of its fields. The closest test,
// TestAWholeBatchNodeReportingItemOutcomesContinuesPastTheFailedItem, runs a
// test node, whose first output is where the error item belongs.
func TestAnItemAStepCouldNotCheckIsNoMatch(t *testing.T) {
	conditions := map[string]any{
		"combinator": "and",
		"options":    map[string]any{"typeValidation": "strict"},
		"conditions": []any{map[string]any{
			"leftValue":  map[string]any{"mode": "expression", "value": "{{ $json.v }}"},
			"operator":   map[string]any{"type": "number", "operation": "gt"},
			"rightValue": float64(0),
		}},
	}
	marked := func(text string) map[string]any { return map[string]any{"mode": "expression", "value": text} }
	check := map[string]any{"conditions": conditions}
	rules := func(fallback string) map[string]any {
		first := maps.Clone(conditions)
		first["conditions"] = []any{map[string]any{
			"leftValue": marked("{{ $json.id }}"), "operator": map[string]any{"type": "number", "operation": "equals"}, "rightValue": float64(4)}}
		return map[string]any{"rules": []any{map[string]any{"conditions": first}, check}, "fallbackOutput": fallback, "fallbackRule": float64(2)}
	}
	highest := map[string]any{"operation": "removeItemsSeenInPreviousExecutions", "logic": "removeItemsUpToStoredIncrementalKey", "incrementalDedupeValue": marked("{{ $json.v }}")}
	keys := map[string]any{"operation": "removeItemsSeenInPreviousExecutions", "dedupeValue": marked("{{ $json.v === 'abc' ? '' : $json.v }}")}
	compared := map[string]any{"resolve": marked("{{ 'neither' }}"),
		"mergeByFields": map[string]any{"values": []any{map[string]any{"field1": "id", "field2": "id"}}}}
	for _, test := range []struct {
		nodeType   string
		parameters map[string]any
		onError    string
		want       string
	}{
		{"kilasflow.if", check, "continueRegularOutput", "1,4 | 2,3"},
		{nodes.FilterNodeType, check, "continueRegularOutput", "1,4"},
		{nodes.SwitchNodeType, rules("none"), "continueRegularOutput", "4 | 1"},
		{nodes.SwitchNodeType, rules("extra"), "continueRegularOutput", "4 | 1 | 2,3"},
		{nodes.SwitchNodeType, rules("rule"), "continueRegularOutput", "4 | 1,2,3"},
		{nodes.RemoveDuplicatesNodeType, highest, "continueRegularOutput", "1,3,4"},
		{nodes.RemoveDuplicatesNodeType, keys, "continueRegularOutput", "1,3,4"},
		// These two fail as a whole.
		{nodes.CompareDatasetsNodeType, compared, "continueRegularOutput", " |  |  | "},
		{nodes.LimitNodeType, map[string]any{"maxItems": marked("{{ $json.nope }}")}, "continueRegularOutput", "error"},
		// An error output still takes the failed item with its fields.
		{"kilasflow.if", check, "continueErrorOutput", "1,4 | 3 | 2"},
		{nodes.FilterNodeType, check, "continueErrorOutput", "1,4 | 2"},
		{nodes.SwitchNodeType, rules("extra"), "continueErrorOutput", "4 | 1 | 3 | 2"},
		{nodes.RemoveDuplicatesNodeType, keys, "continueErrorOutput", "1,3,4 | 2"},
		{nodes.CompareDatasetsNodeType, compared, "continueErrorOutput", " |  |  |  | error"},
	} {
		connections := []workflow.Connection{mainEdge("c1", "items", "main", "check")}
		if test.nodeType == nodes.CompareDatasetsNodeType {
			connections = append(connections, connections[0])
			connections[1].ID = "c2"
			connections[0].Target.Port, connections[1].Target.Port = nodes.CompareInputA, nodes.CompareInputB
		}
		catalog := testCatalog(t, startType("test.items", "Items"))
		ir := compileDoc(t, catalog, workflow.Document{
			SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_failed_item", Name: "Failed item",
			Nodes: []workflow.Node{
				{ID: "items", Name: "Items", Type: "test.items", TypeVersion: workflow.V(1)},
				{ID: "check", Name: "Check", Type: test.nodeType, TypeVersion: workflow.V(1),
					Parameters: test.parameters,
					Settings:   map[string]any{"onError": test.onError}},
			},
			Connections: connections,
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
		result, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{Input: workflow.Item{JSON: map[string]any{}},
			Dedupe: engine.NewMemoryDedupeStore(), Execution: engine.ExecutionContext{TenantID: "tenant-a", WorkflowID: "wf_failed_item"}})
		if err != nil {
			t.Fatalf("%s %s: Run() error = %v", test.nodeType, test.onError, err)
		}
		var ports []string
		for _, run := range nodeRuns(result, "check") {
			if test.nodeType != nodes.CompareDatasetsNodeType && test.nodeType != nodes.LimitNodeType && !strings.Contains(fmt.Sprint(run.Error), "item 2") {
				t.Errorf("%s %s: error = %v, want it to name the second item", test.nodeType, test.onError, run.Error)
			}
			for _, port := range run.Output {
				var ids []string
				for _, item := range port {
					if _, known := item.JSON["id"]; !known && item.JSON["error"] != nil {
						ids = append(ids, "error")
						continue
					}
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
