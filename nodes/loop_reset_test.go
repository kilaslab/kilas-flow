package nodes_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// Start again is read each time items come in, on the first of them, and only true
// itself starts the loop again with them, as in n8n.
func TestALoopStartsAgain(t *testing.T) {
	t.Parallel()
	given := func(from, to int) (items []workflow.Item) {
		for n := from; n <= to; n++ {
			items = append(items, workflow.Item{JSON: map[string]any{"n": float64(n)}})
		}
		return items
	}
	loop := flowExecutor(t, nodes.LoopExecutorID)
	marked := func(text string) any { return map[string]any{"mode": "expression", "value": text} }
	for name, test := range map[string]struct {
		reset    any
		settings map[string]any
		want     string
	}{
		"not set":            {nil, nil, "1 2 | 3 | done 7 8 9 7"},
		"off":                {false, nil, "1 2 | 3 | done 7 8 9 7"},
		"on":                 {true, nil, "1 2 | 7 8 | 7"},
		"by an expression":   {marked("{{ $input.all().length === 1 }}"), nil, "1 2 | 3 | 7"},
		"by a text":          {marked("{{ 'true' + '' }}"), nil, "1 2 | 3 | done 7 8 9 7"},
		"saved before 0.2.0": {true, map[string]any{workflow.OldResultsSetting: true}, "1 2 | 3 | done 7 8 9 7"},
	} {
		node := flowNode(t, nodes.LoopNodeType, map[string]any{"batchSize": 2.0, "reset": test.reset})
		node.Settings = test.settings
		request := engine.Request{NodeState: map[string]map[string]any{node.ID: {}}}
		var gave []string
		for _, input := range [][]workflow.Item{given(1, 3), given(7, 9), given(7, 7)} {
			output, err := loop.Execute(t.Context(), node, workflow.NodeInput{"main": input}, request)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			text := ""
			if len(output[0]) > 0 {
				text = "done"
			}
			for _, item := range append(output[0], output[1]...) {
				text += fmt.Sprint(" ", item.JSON["n"])
			}
			gave = append(gave, strings.TrimSpace(text))
		}
		if got := strings.Join(gave, " | "); got != test.want {
			t.Errorf("%s: gave %s, want %s", name, got, test.want)
		}
	}

	// One that always starts again ends with a word about it.
	node := flowNode(t, nodes.LoopNodeType, map[string]any{"reset": true})
	request := engine.Request{NodeState: map[string]map[string]any{node.ID: {}}}
	for range workflow.MaxLoopIterations + 1 {
		if _, err := loop.Execute(t.Context(), node, workflow.NodeInput{"main": given(1, 1)}, request); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := loop.Execute(t.Context(), node, workflow.NodeInput{"main": given(1, 1)}, request); err == nil || !strings.Contains(err.Error(), "started again 10000 times; check its Start again setting") {
		t.Errorf("a loop that never ends: %v", err)
	}
}

// Code reads how far a loop is, and the item of the round before, as an expression does.
func TestCodeReadsTheRoundsOfALoop(t *testing.T) {
	t.Parallel()
	bench := newMeeting(t)
	document := bench.graph("start>first", "first>numbers", "numbers>loop", "loop.loop>read", "read>last", "last>only", "only>loop", "loop.done>after")
	code := func(nodeID, source string) {
		for index := range document.Nodes {
			if document.Nodes[index].ID == nodeID {
				document.Nodes[index] = plainNode(nodeID, nodes.JSCodeNodeType, map[string]any{"jsCode": source})
			}
		}
	}
	code("first", `try { return [{ json: { n: [1, 2, 3], by: String($('loop').context.noItemsLeft) } }] } catch (error) { return [{ json: { n: [1, 2, 3], by: error.message } }] }`)
	code("read", `const at = $node['loop'].context
return items.map((item) => ({ json: { n: item.json.n, by: [at['currentRunIndex'], $('loop').context.maxRunIndex, at.noItemsLeft, at.done, $('last').isExecuted ? $('last').item.json.by + $node['last'].json.by : ''].join() } }))`)
	code("last", `return [{ json: { n: 0, by: 'no' } }, { json: { n: items[0].json.n, by: 'last ' + $runIndex } }]`)
	code("only", `return [items[1]]`)
	code("after", `return [{ json: { n: 0, by: JSON.stringify([$('loop').context.currentRunIndex, $('loop').context.done, $('read').context]) } }]`)
	runs := bench.run(document, 0)
	if got, want := outputs(runs, "first", 0), `[[1 2 3]:node "loop" has not run in this execution, or there is no node by that name]`; got != want {
		t.Errorf("before the loop: %s, want %s", got, want)
	}
	if got, want := outputs(runs, "read", 0), "[1:0,3,false,false,] [2:1,3,false,false,last 0no] [3:2,3,true,false,last 1no]"; got != want {
		t.Errorf("in the loop: %s, want %s", got, want)
	}
	if got, want := outputs(runs, "after", 0), "[0:[3,true,{}]]"; got != want {
		t.Errorf("after the loop: %s, want %s", got, want)
	}
}
