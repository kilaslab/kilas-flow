package workflow

import "testing"

// A run that may be parked is the queue's from the start. What asks a person
// is often not a step of its own, but a tool of the agent that is one.
func TestMayPauseSeesWhatHangsOffANode(t *testing.T) {
	node := func(id string, pauses bool) IRNode {
		return IRNode{ID: id, Definition: NodeDefinition{Pauses: pauses}}
	}
	edge := func(kind ConnectionKind, from, to string) IREdge {
		return IREdge{Kind: kind, Source: Endpoint{NodeID: from}, Target: Endpoint{NodeID: to}}
	}
	graph := func(review IRNode) IR {
		return IR{
			Nodes: []IRNode{node("in", false), node("agent", false), node("out", false), node("gate", false), review, node("apart", true)},
			Edges: []IREdge{
				edge(ConnectionMain, "in", "agent"), edge(ConnectionMain, "agent", "out"),
				edge(ConnectionTool, "gate", "agent"), edge(ConnectionTool, "review", "gate"),
			},
		}
	}
	if !MayPause(graph(node("review", true)), "in") {
		t.Error("a tool behind a tool of the agent may wait, and was not seen")
	}
	disabled := node("review", true)
	disabled.Disabled = true
	if MayPause(graph(disabled), "in") || MayPause(graph(node("review", false)), "in") {
		t.Error("nothing the run can get to waits")
	}
	asks := node("review", false)
	asks.Parameters = map[string]any{"operation": "sendAndWait"}
	if !MayPause(graph(asks), "in") {
		t.Error("a tool that sends and waits was not seen")
	}
}
