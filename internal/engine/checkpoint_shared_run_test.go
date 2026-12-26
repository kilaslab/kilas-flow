package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// A large checkpoint names the same data in many places, and a node may change
// what it is handed. A run must not see the difference: the same workflow over
// little data, whose checkpoints hold a copy for each place, has the same trace.
func TestARunWithLargeCheckpointsIsTheRunItWas(t *testing.T) {
	const large = 100 << 10
	little, littleWaits, littleShared := traceOfAPausingRun(t, 10)
	much, muchWaits, muchShared := traceOfAPausingRun(t, large)
	if littleWaits != muchWaits || littleWaits != 5 {
		t.Fatalf("the runs paused %d and %d times, want 5 times each", littleWaits, muchWaits)
	}
	if littleShared != 0 || muchShared != muchWaits {
		t.Fatalf("%d and %d checkpoints were large, want none and all", littleShared, muchShared)
	}
	much = strings.ReplaceAll(much, strings.Repeat("x", large), strings.Repeat("x", 10))
	if little != much {
		t.Errorf("with little data:\n%s\nwith much:\n%s", little, much)
	}
	// Start's own items, read at the end, past every node that changed what it
	// was handed.
	if want := `"start":[{"id":0,"seen":{"by":["start"]}`; !strings.Contains(little, want) {
		t.Errorf("the last node does not read what Start produced: %s", little)
	}
}

// traceOfAPausingRun runs two branches: one pauses twice in a row and then in
// each batch of a loop, the other once. Every node between changes its input in
// place, at the top and below. It answers what each node run took and produced.
func traceOfAPausingRun(t *testing.T, size int) (trace string, waits, shared int) {
	t.Helper()
	executors := engine.NewRegistry()
	register := func(typeID string, execute engine.ExecutorFunc) {
		if err := executors.Register(typeID, execute); err != nil {
			t.Fatalf("Register(%s) error = %v", typeID, err)
		}
	}
	register("test.start", func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
		items := make([]workflow.Item, 4)
		for index := range items {
			items[index].JSON = map[string]any{"id": float64(index), "text": strings.Repeat("x", size), "seen": map[string]any{"by": []any{"start"}}}
		}
		return workflow.NodeOutput{items}, nil
	})
	register("test.hold", func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
		return nil, &engine.SuspendError{Mode: engine.WaitModeInterval}
	})
	register("test.change", func(_ context.Context, node workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
		for _, item := range input["main"] {
			seen := item.JSON["seen"].(map[string]any)
			seen["by"].([]any)[0] = "changed"
			seen["by"] = append(seen["by"].([]any), node.ID)
			item.JSON["last"] = node.ID
		}
		return workflow.NodeOutput{input["main"]}, nil
	})
	register("test.end", func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
		read, err := expression.Resolve(map[string]any{
			"start": map[string]any{"mode": "expression", "value": `{{ $('Start').all().map(i => i.json) }}`},
			"first": map[string]any{"mode": "expression", "value": `{{ $('First').all().map(i => i.json) }}`},
			"twice": map[string]any{"mode": "expression", "value": `{{ $('Between').all().map(i => i.json) }}`},
		}, request.ExpressionContext(input["main"][0], input, 0))
		if err != nil {
			return nil, err
		}
		return workflow.NodeOutput{append(input["main"], workflow.Item{JSON: read})}, nil
	})
	if err := nodes.RegisterExecutors(executors, safehttp.DefaultPolicy(), sqlnode.Guard{}, ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	catalog := testCatalog(t, startType("test.start", "Start"), stepType("test.hold", "Hold"), stepType("test.change", "Change"), stepType("test.end", "End"))
	step := func(id, name, typeID string) workflow.Node {
		return workflow.Node{ID: id, Name: name, Type: typeID, TypeVersion: workflow.V(1)}
	}
	link := func(source, port, target string) workflow.Connection {
		return workflow.Connection{ID: source + port + target, Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: source, Port: port}, Target: workflow.Endpoint{NodeID: target, Port: "main"}}
	}
	loop := step("loop", "Loop", nodes.LoopNodeType)
	loop.Parameters = map[string]any{"batchSize": 2.0, "maxIterations": 10.0}
	ir := compileDoc(t, catalog, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_shared", Name: "Pauses",
		Nodes: []workflow.Node{
			step("start", "Start", "test.start"),
			step("first", "First", "test.change"), step("hold1", "Hold1", "test.hold"), step("hold2", "Hold2", "test.hold"),
			step("between", "Between", "test.change"), loop, step("holdEach", "HoldEach", "test.hold"), step("each", "Each", "test.change"),
			step("end", "End", "test.end"),
			step("other", "Other", "test.change"), step("holdOther", "HoldOther", "test.hold"), step("otherEnd", "OtherEnd", "test.change"),
		},
		Connections: []workflow.Connection{
			link("start", "main", "first"), link("first", "main", "hold1"), link("hold1", "main", "hold2"), link("hold2", "main", "between"),
			link("between", "main", "loop"), link("loop", "loop", "holdEach"), link("holdEach", "main", "each"), link("each", "main", "loop"),
			link("loop", "done", "end"),
			link("start", "main", "other"), link("other", "main", "holdOther"), link("holdOther", "main", "otherEnd"),
		},
		Settings: map[string]any{},
	})

	var rows strings.Builder
	record := func(result engine.Result) {
		for _, run := range result.NodeRuns {
			input, _ := json.Marshal(run.Input)
			output, _ := json.Marshal(run.Output)
			fmt.Fprintf(&rows, "%s %d %s -> %s %v\n", run.NodeID, run.RunIndex, input, output, run.Error)
		}
	}
	runner := engine.NewRunner(executors)
	request := engine.Request{Input: workflow.Item{JSON: map[string]any{}}}
	result, err := runner.Run(context.Background(), ir, request)
	for {
		record(result)
		var suspended *engine.SuspendError
		if !errors.As(err, &suspended) {
			break
		}
		if waits++; waits > 20 {
			t.Fatal("the run was still pausing after 20 pauses")
		}
		if strings.HasPrefix(string(suspended.Checkpoint), `{"shared":[`) {
			shared++
			// Four items each from Start and the five nodes that change them,
			// and twelve of their texts again in what End read.
			if most := 37 * size; len(suspended.Checkpoint) > most {
				t.Errorf("pause %d takes %d bytes, want fewer than %d", waits, len(suspended.Checkpoint), most)
			}
		}
		checkpoint, decodeErr := engine.UnmarshalCheckpointForTest(suspended.Checkpoint)
		if decodeErr != nil {
			t.Fatalf("read checkpoint: %v", decodeErr)
		}
		result, err = runner.Resume(context.Background(), ir, request, checkpoint, workflow.NodeOutput{checkpoint.Input["main"]})
	}
	if err != nil {
		t.Fatalf("run error = %v", err)
	}
	output, _ := json.Marshal(result.Output)
	fmt.Fprintf(&rows, "result %s\n", output)
	return rows.String(), waits, shared
}
