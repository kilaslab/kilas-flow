package engine

import (
	"context"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// What a run in memory may do before it is stored.
//
// An inline run starts in memory, and a crash forgets it. Until it does
// something outside itself that costs its caller a second request and nothing
// else, so storing it is put off to that point. Two things end the freedom: a
// node that may have an effect, and an answer that leaves such a node to run,
// because a caller that was told all is well does not ask again. Where a failed
// run starts an error workflow, any node that is left may bring that about.

// Effects is what a node that is marked to ask first (NodeDefinition.AsksFirst)
// calls before it sends a request, writes to a database or stores a file. The
// run is stored here if it was not yet, so a crash after this point is
// recovered as any queued run is. An error means it could not be stored, and
// the effect must not happen.
func (request *Request) Effects(ctx context.Context) error {
	if request.BeforeEffects == nil {
		return nil
	}
	return request.BeforeEffects(ctx)
}

func harmless(node workflow.IRNode) bool {
	return node.Definition.Harmless != nil && node.Definition.Harmless(node.Parameters)
}

// acts is whether a node may have an effect.
func (graph preparedGraph) acts(node workflow.IRNode) bool {
	if graph.acting != nil {
		return graph.acting[node.ID]
	}
	return !harmless(node)
}

// mustBeStored reports whether the run has to be stored before node runs.
func (state *runState) mustBeStored(graph preparedGraph, node workflow.IRNode, reportsFailure bool) bool {
	if graph.acts(node) && !node.Definition.AsksFirst {
		return true
	}
	return node.Definition.Answers && state.mayStillAct(graph, node.ID, reportsFailure)
}

// mayStillAct reports whether a node that may have an effect can still run
// after the one that is about to. With anyNode every node counts as one.
func (state *runState) mayStillAct(graph preparedGraph, current string, anyNode bool) bool {
	if !anyNode && graph.acting != nil && len(graph.acting) == 0 {
		return false
	}
	seen := make(map[string]bool, len(graph.nodes))
	queue := make([]string, 0, len(graph.nodes))
	reach := func(nodeID string) {
		if !seen[nodeID] {
			seen[nodeID] = true
			queue = append(queue, nodeID)
		}
	}
	for _, edge := range graph.outgoing[current] {
		reach(edge.Target.NodeID)
	}
	for _, pending := range state.pending {
		if !pending.skipped {
			reach(pending.nodeID)
		}
	}
	// What is not on the stack: a node several branches meet in, and one the
	// graph starts by itself.
	for nodeID, node := range graph.nodes {
		if nodeID == current || annotation(node) {
			continue
		}
		if graph.meets[nodeID] {
			if !state.converged(graph, nodeID) && state.supplied(graph, nodeID, nil) {
				reach(nodeID)
			}
		} else if _, done := state.completed[nodeID]; !done && delivered(graph, nodeID, state.completed) {
			reach(nodeID)
		}
	}
	for len(queue) > 0 {
		nodeID := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		if node := graph.nodes[nodeID]; !node.Disabled && (anyNode || graph.acts(node)) {
			return true
		}
		for _, edge := range graph.outgoing[nodeID] {
			reach(edge.Target.NodeID)
		}
	}
	return false
}
