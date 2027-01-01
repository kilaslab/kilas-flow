package engine

import (
	"encoding/json"
	"maps"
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

// A loader's saved output does not say which items it was made from, so the loader runs
// again where the store behind it reads them, itself or in a sub-node.
func TestALoaderInFrontOfAStoreThatReadsItemsRunsAgain(t *testing.T) {
	marker := map[string]any{"mode": "expression", "value": "docs-{{ $json.tenant }}"}
	for name, test := range map[string]struct {
		store, embeddings, first map[string]any
		want                     []string
	}{
		"fixed":                       {nil, map[string]any{"model": "m"}, map[string]any{"text": marker}, []string{"first", "loader"}},
		"the store":                   {map[string]any{"collection": marker}, nil, nil, []string{"first"}},
		"an expression left as text":  {map[string]any{"options": []any{"{{ $json.tenant }}"}}, nil, nil, []string{"first"}},
		"the embeddings of the store": {nil, map[string]any{"options": map[string]any{"baseUrl": marker}}, nil, []string{"first"}},
	} {
		ir := workflow.IR{
			Nodes: []workflow.IRNode{{ID: "first", Parameters: test.first}, {ID: "loader"}, {ID: "embeddings", Parameters: test.embeddings}, {ID: "store", Parameters: test.store}},
			Edges: []workflow.IREdge{
				{Kind: workflow.ConnectionMain, Source: workflow.Endpoint{NodeID: "first"}, Target: workflow.Endpoint{NodeID: "loader"}},
				{Kind: workflow.ConnectionDocument, Source: workflow.Endpoint{NodeID: "loader"}, Target: workflow.Endpoint{NodeID: "store"}},
				{Kind: workflow.ConnectionEmbedding, Source: workflow.Endpoint{NodeID: "embeddings"}, Target: workflow.Endpoint{NodeID: "store"}},
			},
		}
		partial := &Partial{DestinationNodeID: "store", Reused: map[string]workflow.NodeOutput{"first": {}, "loader": {}}}
		if reused := slices.Sorted(maps.Keys(partial.withoutLoaders(ir).Reused)); !slices.Equal(reused, test.want) {
			t.Errorf("%s: reuses %v, want %v", name, reused, test.want)
		}
		if len(partial.Reused) != 2 {
			t.Errorf("%s: the plan itself was changed", name)
		}
	}
}
