package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// looping runs a workflow with loops, written as "source.port>target.port", and answers
// what one step reads for each item, a run at a time. A node is what its ID begins with:
// start gives the items 1, 2, 3 …, loop is a Loop Over Items, two makes two items of
// each, odd sends the odd ones to yes and the others to no, drop lets only the first item
// through and tail the last, pause suspends the run, which goes on from its stored checkpoint, and any other
// writes who it is and its run, as in step#0.
//
// Every read is asked of the stored run too, as the editor's preview asks it, both at the
// step and behind the one before it, and has to come to the same.
func looping(t *testing.T, items int, parameters map[string]map[string]any, reader, template string, wires ...string) string {
	t.Helper()
	main := workflow.Port{Name: "main", Kind: workflow.ConnectionMain}
	odd := stepType("test.odd", "Odd")
	odd.Outputs = []workflow.Port{{Name: "yes", Kind: workflow.ConnectionMain}, {Name: "no", Kind: workflow.ConnectionMain}}
	catalog := testCatalog(t, startType("test.start", "Start"), stepType("test.step", "Step"), odd, stepType("test.two", "Two"),
		stepType("test.drop", "Drop"), stepType("test.tail", "Tail"), stepType("test.pause", "Pause"))
	kinds := map[string]string{"start": "test.start", "loop": nodes.LoopNodeType, "odd": "test.odd", "two": "test.two", "drop": "test.drop", "tail": "test.tail",
		"pause": "test.pause", "merge": "kilasflow.merge"}
	document := workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_rounds", Name: "Rounds", Settings: map[string]any{}}
	placed := map[string]bool{}
	end := func(text string) workflow.Endpoint {
		id, port, named := strings.Cut(text, ".")
		if !named {
			port = main.Name
		}
		if !placed[id] {
			placed[id] = true
			kind := "test.step"
			for prefix, known := range kinds {
				if strings.HasPrefix(id, prefix) {
					kind = known
				}
			}
			document.Nodes = append(document.Nodes, workflow.Node{ID: id, Name: id, Type: kind, TypeVersion: workflow.V(1), Parameters: parameters[id],
				Position: workflow.Position{X: float64(100 * len(placed)), Y: float64(10 * len(placed))}})
		}
		return workflow.Endpoint{NodeID: id, Port: port}
	}
	for index, wire := range wires {
		source, target, _ := strings.Cut(wire, ">")
		document.Connections = append(document.Connections, workflow.Connection{ID: fmt.Sprint("c", index), Kind: workflow.ConnectionMain, Source: end(source), Target: end(target)})
	}
	ir := compileDoc(t, catalog, document)

	type read struct {
		run, item int
		from      workflow.ItemRef
		gave      string
	}
	var reads []read
	answer := func(value any, err error) string {
		if err != nil {
			return "refused: " + strings.TrimPrefix(err.Error(), `parameter "read": `)
		}
		encoded, _ := json.Marshal(value)
		return strings.Trim(string(encoded), `"`)
	}
	each := func(made func(ir workflow.IRNode, run int, item workflow.Item) []workflow.Item) engine.ExecutorFunc {
		return func(_ context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
			var output []workflow.Item
			for index, item := range input["main"] {
				if ir.ID == reader {
					resolved, err := expression.Resolve(map[string]any{"read": map[string]any{"mode": "expression", "value": template}}, request.ExpressionContext(item, input, index))
					reads = append(reads, read{request.RunIndex, index, item.Paired.From[0], answer(resolved["read"], err)})
				}
				output = append(output, made(ir, request.RunIndex, item)...)
			}
			return workflow.NodeOutput{output}, nil
		}
	}
	executors := withExecutors(t, map[string]engine.ExecutorFunc{
		"test.start": func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
			var output []workflow.Item
			for n := range items {
				output = append(output, workflow.Item{JSON: map[string]any{"n": float64(n + 1)}})
			}
			return workflow.NodeOutput{output}, nil
		},
		"test.step": each(func(ir workflow.IRNode, run int, item workflow.Item) []workflow.Item {
			return []workflow.Item{{JSON: map[string]any{"n": item.JSON["n"], "by": fmt.Sprintf("%s#%d", ir.ID, run)}}}
		}),
		"test.two": each(func(_ workflow.IRNode, run int, item workflow.Item) []workflow.Item {
			n, _ := item.JSON["n"].(float64)
			return []workflow.Item{{JSON: map[string]any{"n": n * 10, "by": fmt.Sprintf("two#%d", run)}}, {JSON: map[string]any{"n": n*10 + 1, "by": fmt.Sprintf("two#%d", run)}}}
		}),
		"test.odd": func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			output := workflow.NodeOutput{{}, {}}
			for _, item := range input["main"] {
				n, _ := item.JSON["n"].(float64)
				output[(int(n)+1)%2] = append(output[(int(n)+1)%2], item)
			}
			return output, nil
		},
		"test.drop": func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			return workflow.NodeOutput{input["main"][:1]}, nil
		},
		"test.tail": func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			return workflow.NodeOutput{input["main"][len(input["main"])-1:]}, nil
		},
		"test.pause": func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
			return nil, &engine.SuspendError{Mode: engine.WaitModeApproval}
		},
	})
	runner, request := engine.NewRunner(executors), engine.Request{Input: workflow.Item{JSON: map[string]any{}}}
	result, err := runner.Run(t.Context(), ir, request)
	rows := result.NodeRuns
	for suspended := (*engine.SuspendError)(nil); errors.As(err, &suspended); {
		var checkpoint engine.Checkpoint
		if err := json.Unmarshal(suspended.Checkpoint, &checkpoint); err != nil {
			t.Fatal(err)
		}
		result, err = runner.Resume(t.Context(), ir, request, checkpoint, workflow.NodeOutput{checkpoint.Input["main"]})
		rows = append(rows, result.NodeRuns...)
	}
	if err != nil {
		t.Fatalf("the run failed: %v", err)
	}

	record := storedTrace(t, "exec_1", rows)
	service := engine.NewEvaluationServiceForTest(time.Minute, "UTC", nil)
	service.SetCatalogForTest(catalog)
	var gave []string
	for index, read := range reads {
		separator := " "
		if index > 0 && reads[index-1].run != read.run {
			separator = " | "
		}
		gave = append(gave, separator, read.gave)
		at := []engine.ExpressionTarget{{NodeID: reader, Run: &read.run, Item: &read.item}}
		if !placed["odd"] && reader != "beside" {
			// A target counts real runs, and a hop the skipped ones too. A step beside a
			// loop may run after it.
			at = append(at, engine.ExpressionTarget{NodeID: read.from.NodeID, Run: &read.from.Run, Item: &read.from.Index, Output: &read.from.Output})
		}
		for _, target := range at {
			shown, err := service.EvaluateExpression(t.Context(), record, document, template, target)
			if preview := answer(shown.Value, err); preview != read.gave {
				t.Errorf("run %d, item %d: the preview at %s says %q, and the run read %q", read.run, read.item, target.NodeID, preview, read.gave)
			}
		}
	}
	return strings.TrimSpace(strings.Join(gave, ""))
}

func ofBatch(size int) map[string]map[string]any {
	return map[string]map[string]any{"loop": {"batchSize": float64(size)}}
}

// What other steps read of how far a loop is, with n8n's names and values.
func TestStepsReadTheContextOfALoop(t *testing.T) {
	t.Parallel()
	const all = `{{ [$('loop').context.currentRunIndex, $node["loop"].context['maxRunIndex'], $('loop').context.noItemsLeft, $('loop')["context"].done].join() }}`
	again := map[string]map[string]any{"loop": {"batchSize": 1.0, "reset": map[string]any{"mode": "expression", "value": "{{ $json.by === 'less#1' }}"}}}
	nested := map[string]map[string]any{"loop": {"batchSize": 1.0}, "loop2": {"batchSize": 1.0}}
	for name, test := range map[string]struct {
		items      int
		parameters map[string]map[string]any
		reader     string
		template   string
		wires      []string
		want       string
	}{
		"in the loop":             {5, ofBatch(2), "step", all, []string{"start>loop", "loop.loop>step", "step>loop"}, "0,3,false,false 0,3,false,false | 1,3,false,false 1,3,false,false | 2,3,true,false"},
		"one batch":               {2, ofBatch(5), "step", all, []string{"start>loop", "loop.loop>step", "step>loop"}, "0,1,true,false 0,1,true,false"},
		"after it":                {3, ofBatch(2), "after", all, []string{"start>loop", "loop.loop>step", "step>loop", "loop.done>after"}, "2,2,true,true 2,2,true,true 2,2,true,true"},
		"after a pause":           {3, ofBatch(1), "step", all, []string{"start>loop", "loop.loop>pause", "pause>step", "step>loop"}, "0,3,false,false | 1,3,false,false | 2,3,true,false"},
		"in a loop in a loop":     {2, nested, "step", strings.ReplaceAll(all, `loop`, `loop2`), []string{"start>loop", "loop.loop>two", "two>loop2", "loop2.loop>step", "step>loop2", "loop2.done>loop"}, "0,2,false,false | 1,2,true,false | 0,2,false,false | 1,2,true,false"},
		"the loop around it":      {2, nested, "step", all, []string{"start>loop", "loop.loop>two", "two>loop2", "loop2.loop>step", "step>loop2", "loop2.done>loop"}, "0,2,false,false | 0,2,false,false | 1,2,true,false | 1,2,true,false"},
		"when it starts again":    {3, again, "step", all, []string{"start>loop", "loop.loop>step", "step>less", "less>loop"}, "0,3,false,false | 1,3,false,false | 0,1,true,false"},
		"of a step that is none":  {1, ofBatch(1), "step", `{{ JSON.stringify($('start').context) + $('start').context.noItemsLeft }}`, []string{"start>loop", "loop.loop>step", "step>loop"}, "{}undefined"},
		"a name that it has not":  {1, ofBatch(1), "step", `{{ $('loop').context.items === undefined }}`, []string{"start>loop", "loop.loop>step", "step>loop"}, "true"},
		"before the loop has run": {1, ofBatch(1), "first", `{{ $('loop').context.noItemsLeft }}`, []string{"start>first", "first>loop", "loop.loop>step", "step>loop"}, `refused: $('loop'): node "loop" did not run before this one in this execution, so it has no output to read`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := looping(t, test.items, test.parameters, test.reader, test.template, test.wires...); got != test.want {
				t.Errorf("read  %s\n want %s", got, test.want)
			}
		})
	}
}

// A step behind a loop reads what a later one gave in the round before, where one item came
// back then. n8n's "previous answer" works like this with a batch size of one.
func TestDollarItemFindsTheLastRoundOfALoop(t *testing.T) {
	t.Parallel()
	const last = "{{ $('last').isExecuted ? $('last').item.json.by : 'none' }}"
	passed := `refused: the item being processed did not pass through node "last", so no item of it is paired with this one; use .all(), .first() or .last()`
	several := func(count int) string {
		return fmt.Sprintf(`refused: %d items came back into the loop from its last round, so no single item of node "last" belongs to this one; use .all(), .first() or .last(), or a batch size of 1`, count)
	}
	nested := map[string]map[string]any{"loop": {"batchSize": 1.0}, "loop2": {"batchSize": 1.0}}
	withMerge := map[string]map[string]any{"loop": {"batchSize": 1.0}, "merge": {"mode": "combineByPosition"}}
	for name, test := range map[string]struct {
		items      int
		parameters map[string]map[string]any
		wires      []string
		want       string
	}{
		"each round":                {3, ofBatch(1), []string{"start>loop", "loop.loop>step", "step>last", "last>loop"}, "none | last#0 | last#1"},
		"from a step further on":    {3, ofBatch(1), []string{"start>loop", "loop.loop>step", "step>last", "last>more", "more>loop"}, "none | last#0 | last#1"},
		"behind a pause":            {3, ofBatch(1), []string{"start>loop", "loop.loop>step", "step>last", "last>pause", "pause>loop"}, "none | last#0 | last#1"},
		"several in a batch":        {3, ofBatch(2), []string{"start>loop", "loop.loop>step", "step>last", "last>loop"}, "none none | " + several(2)},
		"one that came back of two": {4, ofBatch(2), []string{"start>loop", "loop.loop>step", "step>last", "last>drop", "drop>loop"}, "none none | last#0 last#0"},
		"one made of two":           {2, ofBatch(1), []string{"start>loop", "loop.loop>step", "step>two", "two>last", "last>loop"}, "none | " + several(2)},
		"both arms of a branch":     {3, ofBatch(1), []string{"start>loop", "loop.loop>step", "step>odd", "odd.yes>last", "odd.no>other", "last>loop", "other>loop"}, "none | last#0 | " + passed},
		"a Merge that closes it":    {3, withMerge, []string{"start>loop", "loop.loop>step", "step>last", "step>other", "last>merge.input1", "other>merge.input2", "merge>loop"}, "none | last#0 | last#1"},
		// The outer loop got an item of last#0 back, and only the latest run is kept.
		"a loop in a loop": {2, nested, []string{"start>loop", "loop.loop>two", "two>loop2", "loop2.loop>step", "step>last", "last>loop2", "loop2.done>drop", "drop>loop"}, "none | last#0 | " + passed + " | last#2"},
		"the outer loop":   {2, nested, []string{"start>loop", "loop.loop>step", "step>two", "two>loop2", "loop2.loop>more", "more>loop2", "loop2.done>drop", "drop>last", "last>loop"}, "none | last#0"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := looping(t, test.items, test.parameters, "step", last, test.wires...); got != test.want {
				t.Errorf("read  %s\n want %s", got, test.want)
			}
		})
	}
	// The other form goes by position where no item is paired, and still does.
	if got := looping(t, 2, ofBatch(1), "step", `{{ $('last').isExecuted ? $('last').item.json.n + ' ' + $node['last'].json.n : 'none' }}`,
		"start>loop", "loop.loop>step", "step>two", "two>last", "last>tail", "tail>loop"); got != "none | 11 10" {
		t.Errorf("the item of the last round and the one at the same position: %s", got)
	}
	// Not for an item that the loop did not hand out.
	if got := looping(t, 2, ofBatch(1), "beside", last, "start>loop", "loop.loop>step", "step>last", "last>loop", "start>beside"); got !=
		`refused: no item of node "last" descends from the item being processed; use .all(), .first() or .last() last#1` {
		t.Errorf("a step beside the loop read %s", got)
	}
}

// A stored run may lack the input of a loop, such as one that is no longer kept whole.
func TestThePreviewSaysWhenItDoesNotKnowTheContextOfALoop(t *testing.T) {
	t.Parallel()
	document := workflow.Document{ID: "wf", Name: "P", Nodes: []workflow.Node{
		{ID: "loop", Name: "Each order", Type: nodes.LoopNodeType, TypeVersion: workflow.V(1)},
		{ID: "step", Name: "Step", Type: nodes.NoOpNodeType, TypeVersion: workflow.V(1)},
	}}
	record := storedTrace(t, "exec_1", []engine.NodeRun{
		{NodeID: "loop", Output: workflow.NodeOutput{{}, {{JSON: map[string]any{"n": 1.0}}}}},
		{NodeID: "step", Input: workflow.NodeInput{"main": {{JSON: map[string]any{"n": 1.0}}}}, Output: workflow.NodeOutput{{{JSON: map[string]any{"n": 1.0}}}}},
	})
	service := engine.NewEvaluationServiceForTest(time.Minute, "UTC", nil)
	service.SetCatalogForTest(testCatalog(t))
	const want = `the record of this run does not say how far loop "Each order" was; run the workflow again`
	for _, target := range []engine.ExpressionTarget{{NodeID: "step"}, {}} {
		if _, err := service.EvaluateExpression(t.Context(), record, document, "{{ $('Each order').context.noItemsLeft }}", target); err == nil || err.Error() != want {
			t.Errorf("at %q: %v", target.NodeID, err)
		}
		if got, err := service.EvaluateExpression(t.Context(), record, document, "{{ $('Each order').first(1).json.n }}", target); err != nil || string(got.Value) != "1" {
			t.Errorf("at %q: the loop's item reads %s, %v", target.NodeID, got.Value, err)
		}
	}
}

// A step that is run alone starts its loop again, so the loop says how far it is.
func TestAStepRunAloneReadsTheContextOfItsLoop(t *testing.T) {
	t.Parallel()
	catalog := testCatalog(t, startType("test.start", "Start"), stepType("test.read", "Read"))
	document := workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf", Name: "Alone", Settings: map[string]any{}, Nodes: []workflow.Node{
		{ID: "start", Name: "start", Type: "test.start", TypeVersion: workflow.V(1)},
		{ID: "loop", Name: "loop", Type: nodes.LoopNodeType, TypeVersion: workflow.V(1), Parameters: map[string]any{"batchSize": 2.0}},
		{ID: "read", Name: "read", Type: "test.read", TypeVersion: workflow.V(1)},
	}, Connections: []workflow.Connection{mainEdge("1", "start", "main", "loop"), mainEdge("2", "loop", "loop", "read")}}
	record := storedTrace(t, "exec_1", []engine.NodeRun{
		{NodeID: "start", Output: workflow.NodeOutput{{{JSON: map[string]any{"n": 1.0}}, {JSON: map[string]any{"n": 2.0}}}}},
		{NodeID: "loop", Output: workflow.NodeOutput{{}, {{JSON: map[string]any{"n": 1.0}}, {JSON: map[string]any{"n": 2.0}}}}},
	})
	reused := engine.ReusableOutputsForTest(document, document, record.NodeRuns, true)
	if _, kept := reused["loop"]; kept || len(reused) != 1 {
		t.Fatalf("kept %v, want the start alone", reused)
	}
	var seen []string
	executors := withExecutors(t, map[string]engine.ExecutorFunc{
		"test.start": func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
			return nil, errors.New("its output is kept")
		},
		"test.read": readsEvery("{{ $('loop').context.noItemsLeft }}", &seen),
	})
	if _, err := engine.NewRunner(executors).Run(t.Context(), compileDoc(t, catalog, document), engine.Request{
		Input: workflow.Item{JSON: map[string]any{}}, Partial: &engine.Partial{DestinationNodeID: "read", Reused: reused},
	}); err != nil || fmt.Sprint(seen) != "[true true]" {
		t.Errorf("read %v, %v", seen, err)
	}
}
