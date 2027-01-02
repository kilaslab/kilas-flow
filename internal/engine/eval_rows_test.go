package engine_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// readsEvery notes what an expression gives for each item.
func readsEvery(text string, seen *[]string) engine.ExecutorFunc {
	return func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
		for index, item := range input["main"] {
			resolved, err := expression.Resolve(map[string]any{"read": map[string]any{"mode": "expression", "value": text}}, request.ExpressionContext(item, input, index))
			if err != nil {
				*seen = append(*seen, "refused: "+err.Error())
				continue
			}
			*seen = append(*seen, fmt.Sprint(resolved["read"]))
		}
		return workflow.NodeOutput{input["main"]}, nil
	}
}

// Code makes its items from scratch, a query gives rows for each, a filter drops the first row.
// Which row of the query an item is stays known: the query's rows are its own.
func TestThePreviewFindsTheRowThatTheRunRead(t *testing.T) {
	catalog := testCatalog(t, startType("test.start", "Start"), stepType("test.code", "Code"), stepType("test.query", "Query"), stepType("test.filter", "Filter"), stepType("test.probe", "Probe"))
	document := workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf", Name: "P", Settings: map[string]any{}, Nodes: []workflow.Node{
		{ID: "customers", Name: "Customers", Type: "test.start", TypeVersion: workflow.V(1)},
		{ID: "code", Name: "Code", Type: "test.code", TypeVersion: workflow.V(1)},
		{ID: "rows", Name: "Rows", Type: "test.query", TypeVersion: workflow.V(1)},
		{ID: "filter", Name: "Filter", Type: "test.filter", TypeVersion: workflow.V(1)},
		{ID: "probe", Name: "Probe", Type: "test.probe", TypeVersion: workflow.V(1), Parameters: map[string]any{"read": map[string]any{"mode": "expression", "value": "{{ $('Rows').item.json.row }}"}}},
	}, Connections: []workflow.Connection{mainEdge("1", "customers", "main", "code"), mainEdge("2", "code", "main", "rows"), mainEdge("3", "rows", "main", "filter"), mainEdge("4", "filter", "main", "probe")}}
	ir := compileDoc(t, catalog, document)
	var seen []string
	executors := withExecutors(t, map[string]engine.ExecutorFunc{
		"test.start": func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
			return workflow.NodeOutput{{{JSON: map[string]any{"c": 1}}, {JSON: map[string]any{"c": 2}}, {JSON: map[string]any{"c": 3}}}}, nil
		},
		"test.code": func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
			return workflow.NodeOutput{{{JSON: map[string]any{"k": 1}}, {JSON: map[string]any{"k": 2}}}}, nil
		},
		"test.query": func(_ context.Context, ir workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			made := []workflow.Item{{JSON: map[string]any{"row": "a"}}, {JSON: map[string]any{"row": "b"}}, {JSON: map[string]any{"row": "c"}}}
			workflow.PairMade(ir.ID, input["main"], made, []int{1, 3})
			return workflow.NodeOutput{made}, nil
		},
		"test.filter": func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			return workflow.NodeOutput{input["main"][1:]}, nil
		},
		"test.probe": readsEvery("{{ $('Rows').item.json.row }}", &seen),
	})
	request := engine.Request{Input: workflow.Item{JSON: map[string]any{}}}
	result, err := engine.NewRunner(executors).Run(t.Context(), ir, request)
	if err != nil {
		t.Fatal(err)
	}
	record := execution.Record{ID: "exec_1", Trigger: execution.TriggerManual}
	for _, run := range result.NodeRuns {
		in, _ := json.Marshal(run.Input)
		out, _ := json.Marshal(run.Output)
		record.NodeRuns = append(record.NodeRuns, execution.NodeRun{NodeID: run.NodeID, Status: execution.StatusSucceeded, Input: in, Output: out})
	}
	service := engine.NewEvaluationServiceForTest(time.Minute, "UTC", nil)
	var shown []string
	for item := range 2 {
		got, err := service.EvaluateExpression(t.Context(), record, document, "{{ $('Rows').item.json.row }}", engine.ExpressionTarget{NodeID: "probe", Item: &item})
		if err != nil {
			shown = append(shown, err.Error())
			continue
		}
		shown = append(shown, string(got.Value))
	}
	if fmt.Sprint(shown) != `["b" "c"]` {
		t.Errorf("the preview says %q, the run read %q", shown, seen)
	}
}
