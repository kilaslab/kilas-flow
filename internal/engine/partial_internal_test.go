package engine

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// What the runs of a loop are fed comes around to its first node again, so a node in
// one is below what changed whichever of the connections the document has first.
func TestNothingInALoopBelowAChangeIsReused(t *testing.T) {
	edge := func(source, port, target string) workflow.Connection {
		return workflow.Connection{ID: source + port + target, Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: source, Port: port}, Target: workflow.Endpoint{NodeID: target, Port: "main"}}
	}
	document := workflow.Document{Nodes: []workflow.Node{{ID: "start"}, {ID: "loop"}, {ID: "body"}, {ID: "side"}, {ID: "after"}, {ID: "pinned", Name: "Pinned"}, {ID: "last"}},
		PinData: map[string][]workflow.Item{"Pinned": {{JSON: map[string]any{"x": 1}}}}}
	var runs []execution.NodeRun
	var all []string
	for _, node := range document.Nodes {
		runs = append(runs, execution.NodeRun{NodeID: node.ID, Status: execution.StatusSucceeded, Output: json.RawMessage(`[[{"json":{"x":1}}]]`)})
		if node.ID != "pinned" {
			all = append(all, node.ID)
		}
	}
	slices.Sort(all)
	in, back := edge("start", "main", "loop"), edge("body", "main", "loop")
	for name, first := range map[string][]workflow.Connection{"the way in": {in, back}, "the way back": {back, in}} {
		document.Connections = append(first, edge("loop", "loop", "body"), edge("body", "main", "side"), edge("loop", "done", "after"),
			edge("after", "main", "pinned"), edge("pinned", "main", "last"))
		edited := document
		edited.Nodes = slices.Clone(document.Nodes)
		edited.Nodes[0].Parameters = map[string]any{"changed": true}
		edited.Nodes[0].Type = "kilasflow.webhook"
		for _, run := range []struct {
			what      string
			current   workflow.Document
			sameStart bool
			want      []string
		}{
			{"the same input", document, true, all},
			{"another input", document, false, []string{"last"}},
			{"another first node", edited, true, []string{"last"}},
		} {
			var reused []string
			for id := range reusableOutputs(run.current, document, runs, run.sameStart) {
				reused = append(reused, id)
			}
			slices.Sort(reused)
			if !slices.Equal(reused, run.want) {
				t.Errorf("with %s of the loop drawn first, %s reuses %v, want %v", name, run.what, reused, run.want)
			}
		}
	}
}
