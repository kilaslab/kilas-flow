package webhook_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// Which steps run where branches meet does not depend on the way the workflow
// ran: queued, inline or as a fast endpoint.
func TestBranchesMeetAlikeOnEveryPath(t *testing.T) {
	plain := func(id, kind string, parameters map[string]any) workflow.Node {
		return workflow.Node{ID: id, Name: id, Type: kind, TypeVersion: workflow.V(1), Parameters: parameters}
	}
	is := func(value float64) map[string]any {
		return map[string]any{"conditions": []any{map[string]any{"field": "n", "operator": "equals", "value": value}}}
	}
	step := func(id string) workflow.Node { return plain(id, nodes.NoOpNodeType, nil) }
	numbers := plain("numbers", nodes.JSCodeNodeType, map[string]any{"jsCode": "return [1, 2, 3].map((n) => ({ json: { n } }));"})
	loop := plain("loop", nodes.LoopNodeType, map[string]any{"batchSize": 2.0})
	merge := plain("merge", "kilasflow.merge", map[string]any{"mode": nodes.MergeAppend})
	refuse := plain("refuse", nodes.JSCodeNodeType, map[string]any{"mode": "runOnceForEachItem", "jsCode": "if ($json.n === 2) throw new Error('two'); return $input.item;"})
	refuse.Settings = map[string]any{"onError": "continueErrorOutput"}

	for _, test := range []struct {
		name  string
		nodes []workflow.Node
		wires []string
		// want is the steps that ran after numbers, in order.
		want string
	}{
		{"an IF with an arm not taken", []workflow.Node{plain("if", "kilasflow.if", is(9)), step("a"), step("b"), step("c"), merge, step("end")},
			[]string{"numbers>if", "if.true>a", "a>b", "if.false>c", "b>merge.input1", "c>merge.input2", "merge>end"}, "if c merge end"},
		{"a Switch with arms not taken", []workflow.Node{plain("switch", nodes.SwitchNodeType, map[string]any{"rules": []any{is(8), is(9)}, "fallbackOutput": "extra"}),
			step("a"), step("b"), step("c"), merge, step("end")},
			[]string{"numbers>switch", "switch.0>a", "a>b", "switch.2>c", "b>merge.input1", "c>merge.input2", "merge>end"}, "switch c merge end"},
		{"an error output", []workflow.Node{refuse, step("a"), step("b"), step("c"), merge, step("end")},
			[]string{"numbers>refuse", "refuse>a", "refuse.error>b", "b>c", "a>merge.input1", "c>merge.input2", "merge>end"}, "refuse a b c merge end"},
		{"a loop", []workflow.Node{loop, step("a"), step("b"), merge, step("end")},
			[]string{"numbers>loop", "loop.loop>a", "loop.loop>b", "a>merge.input1", "b>merge.input2", "merge>loop", "loop.done>end"},
			"loop a b merge loop a b merge loop end"},
		{"a loop with an IF", []workflow.Node{loop, plain("if", "kilasflow.if", is(2)), step("a"), step("b"), step("end")},
			[]string{"numbers>loop", "loop.loop>if", "if.true>a", "if.false>b", "a>loop", "b>loop", "loop.done>end"},
			"loop if a b loop if b loop end"},
	} {
		t.Run(test.name, func(t *testing.T) {
			onEachDatabase(t, func(t *testing.T, h harness) {
				h, _ = fastHarness(t, h, engine.FastOptions{}, engine.InlineOptions{Concurrency: 4})
				router, base := h.endpointServer(t)
				for _, mode := range []string{"durable", "automatic", "fast"} {
					document := endpointDocument(test.name, withExecution(fastEndpoint("/meet", map[string]any{"responseMode": "lastNode"}), mode),
						append([]workflow.Node{numbers}, test.nodes...)...)
					trigger := document.Nodes[0].ID
					document.Connections = nil
					for index, wire := range append([]string{trigger + ">numbers"}, test.wires...) {
						source, target, _ := strings.Cut(wire, ">")
						end := func(text string) workflow.Endpoint {
							id, port, found := strings.Cut(text, ".")
							if !found {
								port = "main"
							}
							return workflow.Endpoint{NodeID: id, Port: port}
						}
						document.Connections = append(document.Connections, workflow.Connection{ID: fmt.Sprintf("m%d", index),
							Kind: workflow.ConnectionMain, Source: end(source), Target: end(target)})
					}
					for index := range document.Nodes {
						document.Nodes[index].Position = workflow.Position{X: float64(100 * index), Y: float64(10 * index)}
					}
					active := h.activate(t, document)
					if response := call(router, base+"/v1/meet"); response.Code != 200 {
						t.Fatalf("%s: status = %d %s", mode, response.Code, response.Body)
					}
					var ran []string
					for _, run := range h.stored(t, active.ID, 1)[0].NodeRuns {
						if run.Status != execution.StatusSkipped && run.NodeID != trigger && run.NodeID != "numbers" {
							ran = append(ran, run.NodeID)
						}
					}
					if got := strings.Join(ran, " "); got != test.want {
						t.Errorf("%s: ran %s, want %s", mode, got, test.want)
					}
					if _, err := h.workflows.Deactivate(context.Background(), h.tenant, active.ID); err != nil {
						t.Fatal(err)
					}
				}
			})
		})
	}
}
