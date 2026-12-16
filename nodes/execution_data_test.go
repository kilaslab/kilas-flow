package nodes_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func executionDataRows(pairs ...string) map[string]any {
	rows := []any{}
	for index := 0; index+1 < len(pairs); index += 2 {
		rows = append(rows, map[string]any{"key": pairs[index], "value": pairs[index+1]})
	}
	return map[string]any{"dataToSave": map[string]any{"values": rows}}
}

func executionDataDefinition(t *testing.T) node.Definition {
	t.Helper()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, found := registry.Get(nodes.ExecutionDataNodeType, workflow.V(1))
	if !found {
		t.Fatalf("%s is not registered", nodes.ExecutionDataNodeType)
	}
	return definition
}

func executionDataRequest(store engine.CustomDataStore) engine.Request {
	return engine.Request{
		Execution:  engine.ExecutionContext{ID: "exec-1", TenantID: "tenant-a", WorkflowID: "wf-1"},
		CustomData: store,
	}
}

// The node is registered with one input and one output, under the executor
// that saves the pairs, so it sits in the middle of a flow like n8n's.
func TestExecutionDataNodeIsRegisteredAndBound(t *testing.T) {
	t.Parallel()

	definition := executionDataDefinition(t)
	if len(definition.Inputs) != 1 || len(definition.Outputs) != 1 {
		t.Errorf("ports = %d in / %d out, want one of each", len(definition.Inputs), len(definition.Outputs))
	}
	flowExecutor(t, nodes.ExecutionDataExecutorID)
}

// What can be judged before a run is: the number of rows, and every key and
// value written as plain text. An expression waits for the run.
func TestExecutionDataValidatesWhatItCanBeforeARun(t *testing.T) {
	t.Parallel()

	definition := executionDataDefinition(t)
	eleven := []string{}
	ten := []string{}
	for index := range 11 {
		key := "k" + string(rune('a'+index))
		eleven = append(eleven, key, "v")
		if index < 10 {
			ten = append(ten, key, "v")
		}
	}
	cases := []struct {
		name       string
		parameters map[string]any
		wantErr    string
	}{
		{"one pair", executionDataRows("orderId", "A-1"), ""},
		{"no rows", map[string]any{}, ""},
		{"ten pairs", executionDataRows(ten...), ""},
		{"eleven pairs", executionDataRows(eleven...), "at most 10"},
		{"empty key", executionDataRows("", "A-1"), "the key is empty"},
		{"long key", executionDataRows(strings.Repeat("k", 51), "A-1"), "longer than 50"},
		{"key with a space", executionDataRows("order id", "A-1"), "may only use"},
		{"long literal value", executionDataRows("orderId", strings.Repeat("v", 256)), "longer than 255"},
		{"value of 255", executionDataRows("orderId", strings.Repeat("v", 255)), ""},
		{"expression key", executionDataRows("={{ $json.field }}", "A-1"), ""},
		{"template key", executionDataRows("{{ $json.field }}", "A-1"), ""},
		{"long expression value", executionDataRows("orderId", "={{ '"+strings.Repeat("v", 300)+"' }}"), ""},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			err := definition.Validate(workflow.Node{Type: nodes.ExecutionDataNodeType, Parameters: test.parameters})
			switch {
			case test.wantErr == "" && err != nil:
				t.Errorf("Validate() error = %v, want none", err)
			case test.wantErr != "" && (err == nil || !strings.Contains(err.Error(), test.wantErr)):
				t.Errorf("Validate() error = %v, want one naming %q", err, test.wantErr)
			}
		})
	}
}

// Each item sets every row, the last item's value wins, and the items go on
// unchanged — n8n's behaviour.
func TestExecutionDataSavesThePairsAndPassesTheItemsOn(t *testing.T) {
	t.Parallel()

	store := engine.NewMemoryCustomDataStore()
	executor := flowExecutor(t, nodes.ExecutionDataExecutorID)
	input := workflow.NodeInput{"main": {
		{JSON: map[string]any{"order": "A-1", "total": 12.5, "paid": true}},
		{JSON: map[string]any{"order": "A-2", "total": 7, "paid": false}},
	}}
	parameters := executionDataRows(
		"orderId", "={{ $json.order }}",
		"customer", "acme",
		"total", "{{ $json.total }}",
		"paid", "={{ $json.paid }}",
		"missing", "={{ $json.nothing }}",
	)

	output, err := executor.Execute(context.Background(), flowNode(t, nodes.ExecutionDataNodeType, parameters), input, executionDataRequest(store))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(output) != 1 || len(output[0]) != 2 || output[0][0].JSON["order"] != "A-1" || output[0][1].JSON["order"] != "A-2" {
		t.Errorf("output = %#v, want the two items unchanged", output)
	}
	got := store.CustomData("tenant-a", "exec-1")
	want := map[string]string{"orderId": "A-2", "customer": "acme", "total": "7", "paid": "false", "missing": ""}
	if len(got) != len(want) {
		t.Fatalf("saved = %v, want %v", got, want)
	}
	for key, value := range want {
		if got[key] != value {
			t.Errorf("saved[%q] = %q, want %q", key, got[key], value)
		}
	}
}

// A value longer than 255 characters is cut, as n8n cuts it; a key that is
// not valid once resolved fails the node, where n8n cut it.
func TestExecutionDataTruncatesValuesAndRefusesBadKeys(t *testing.T) {
	t.Parallel()

	executor := flowExecutor(t, nodes.ExecutionDataExecutorID)
	input := workflow.NodeInput{"main": {{JSON: map[string]any{
		"long": strings.Repeat("é", 300), "badKey": "order id", "object": map[string]any{"a": 1},
	}}}}

	store := engine.NewMemoryCustomDataStore()
	if _, err := executor.Execute(context.Background(), flowNode(t, nodes.ExecutionDataNodeType,
		executionDataRows("note", "={{ $json.long }}")), input, executionDataRequest(store)); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := store.CustomData("tenant-a", "exec-1")["note"]; got != strings.Repeat("é", execution.MaxCustomDataValueLength) {
		t.Errorf("saved note has %d characters, want %d", len([]rune(got)), execution.MaxCustomDataValueLength)
	}

	for name, parameters := range map[string]map[string]any{
		"resolved key with a space": executionDataRows("={{ $json.badKey }}", "x"),
		"resolved empty key":        executionDataRows("={{ $json.nothing }}", "x"),
		"object value":              executionDataRows("data", "={{ $json.object }}"),
	} {
		store := engine.NewMemoryCustomDataStore()
		_, err := executor.Execute(context.Background(), flowNode(t, nodes.ExecutionDataNodeType, parameters), input, executionDataRequest(store))
		if err == nil {
			t.Errorf("%s: Execute() succeeded, want a failure", name)
		}
		if saved := store.CustomData("tenant-a", "exec-1"); len(saved) != 0 {
			t.Errorf("%s: saved %v, want nothing saved from a failed node", name, saved)
		}
	}
}

// An execution holds ten keys across every Execution Data node in the run:
// the node that would add an eleventh fails, where n8n dropped it silently.
// Setting a key that is already saved again is not a new key.
func TestExecutionDataRefusesAnEleventhKeyAcrossNodes(t *testing.T) {
	t.Parallel()

	store := engine.NewMemoryCustomDataStore()
	executor := flowExecutor(t, nodes.ExecutionDataExecutorID)
	input := workflow.NodeInput{"main": {{JSON: map[string]any{}}}}
	first := []string{}
	for index := range 10 {
		first = append(first, "key"+string(rune('a'+index)), "v")
	}
	if _, err := executor.Execute(context.Background(), flowNode(t, nodes.ExecutionDataNodeType, executionDataRows(first...)), input, executionDataRequest(store)); err != nil {
		t.Fatalf("first node error = %v", err)
	}
	if _, err := executor.Execute(context.Background(), flowNode(t, nodes.ExecutionDataNodeType, executionDataRows("keya", "again")), input, executionDataRequest(store)); err != nil {
		t.Fatalf("setting a saved key again error = %v", err)
	}
	_, err := executor.Execute(context.Background(), flowNode(t, nodes.ExecutionDataNodeType, executionDataRows("eleventh", "v")), input, executionDataRequest(store))
	if err == nil || !errors.Is(err, execution.ErrCustomDataLimit) {
		t.Fatalf("eleventh key error = %v, want the limit", err)
	}
	saved := store.CustomData("tenant-a", "exec-1")
	if len(saved) != 10 || saved["keya"] != "again" {
		t.Errorf("saved = %v, want the ten first keys with keya updated", saved)
	}

	// One node whose items set eleven different keys fails before saving.
	fresh := engine.NewMemoryCustomDataStore()
	items := []workflow.Item{}
	for index := range 11 {
		items = append(items, workflow.Item{JSON: map[string]any{"key": "item" + string(rune('a'+index))}})
	}
	_, err = executor.Execute(context.Background(), flowNode(t, nodes.ExecutionDataNodeType, executionDataRows("={{ $json.key }}", "v")),
		workflow.NodeInput{"main": items}, executionDataRequest(fresh))
	if err == nil || !strings.Contains(err.Error(), "at most 10") {
		t.Errorf("eleven keys from items error = %v, want the limit", err)
	}
	if saved := fresh.CustomData("tenant-a", "exec-1"); len(saved) != 0 {
		t.Errorf("saved %v, want nothing", saved)
	}
}

// With nowhere to save, the node fails rather than pretend; with no items it
// has nothing to save and passes nothing on.
func TestExecutionDataWithoutAStoreOrItems(t *testing.T) {
	t.Parallel()

	executor := flowExecutor(t, nodes.ExecutionDataExecutorID)
	parameters := executionDataRows("orderId", "A-1")
	input := workflow.NodeInput{"main": {{JSON: map[string]any{}}}}
	if _, err := executor.Execute(context.Background(), flowNode(t, nodes.ExecutionDataNodeType, parameters), input, executionDataRequest(nil)); err == nil {
		t.Error("Execute() without a store succeeded, want a failure")
	}

	store := engine.NewMemoryCustomDataStore()
	output, err := executor.Execute(context.Background(), flowNode(t, nodes.ExecutionDataNodeType, parameters), workflow.NodeInput{"main": nil}, executionDataRequest(store))
	if err != nil {
		t.Fatalf("Execute() with no items error = %v", err)
	}
	if len(output) != 1 || len(output[0]) != 0 {
		t.Errorf("output = %#v, want one empty output", output)
	}
	if saved := store.CustomData("tenant-a", "exec-1"); len(saved) != 0 {
		t.Errorf("saved %v with no items, want nothing", saved)
	}
}
