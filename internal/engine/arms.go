package engine

import (
	"fmt"
	"slices"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A node that two branches feed on one input runs once for each of them, and so
// does what follows it. A Merge behind it needs all of those runs, and not only
// the last. A node that a loop goes back to also runs again, and there the last
// run takes the place of the one before it. What tells the two apart is the way
// each run was reached.

// step is one run of a node, with the run that led to it.
type step struct {
	node string
	run  int
	// depth is how many runs led to it.
	depth int
	up    *step
}

func (at *step) is(other *step) bool {
	return at == other || at != nil && other != nil && at.node == other.node && at.run == other.run
}

// replaces reports whether the run comes in place of an earlier one of the same
// node. It does when the two ways part at two runs of one node, which a loop
// went back to. When they part at two nodes, each is a branch of its own.
func (at *step) replaces(earlier *step) bool {
	for at.depth > earlier.depth {
		at = at.up
	}
	for earlier.depth > at.depth {
		earlier = earlier.up
	}
	for !at.up.is(earlier.up) {
		at, earlier = at.up, earlier.up
	}
	return at.node == earlier.node
}

// parts reports whether a node that branches meet in may be behind one that runs
// once for each of several branches. Nothing else asks for the way of a run.
func (graph preparedGraph) parts(meets map[string]bool) bool {
	if len(meets) == 0 {
		return false
	}
	for nodeID := range graph.nodes {
		if meets[nodeID] {
			continue
		}
		first := ""
		for _, edge := range graph.incoming[nodeID] {
			if !graph.delivers(edge) {
				continue
			}
			if first != "" && first != edge.Source.NodeID {
				return true
			}
			first = edge.Source.NodeID
		}
	}
	return false
}

// arrive notes the way the run that a node has just ended was reached, and drops
// the runs it comes in place of.
func (state *runState) arrive(graph preparedGraph, nodeID string, run int) {
	if !graph.parted {
		return
	}
	up := state.from
	if graph.meets[nodeID] {
		up = state.meetingOf(graph, nodeID)
	}
	arms := state.arms[nodeID]
	if state.back && len(arms) > 0 {
		// The next batch is the loop's again, whatever way it came back.
		up = arms[len(arms)-1].up
	}
	// Gone back to, a node is where it was before.
	for at := up; at != nil; at = at.up {
		if at.node == nodeID {
			up = at.up
			break
		}
	}
	now := &step{node: nodeID, run: run, up: up}
	if up != nil {
		now.depth = up.depth + 1
	}
	if state.arms == nil {
		state.arms = make(map[string][]*step, len(graph.nodes))
	}
	state.arms[nodeID] = append(slices.DeleteFunc(arms, now.replaces), now)
	state.at = now
}

// meetingOf is the way to a node that branches meet in: that of the branch the
// furthest inside the loops, and of those the longest. One that brought nothing in
// this batch does not count.
func (state *runState) meetingOf(graph preparedGraph, nodeID string) *step {
	var found *step
	most := -1
	for _, edge := range graph.incoming[nodeID] {
		arms := state.arms[edge.Source.NodeID]
		if !graph.delivers(edge) || len(arms) == 0 || arms[len(arms)-1].run < state.before(graph, edge.Source.NodeID, nodeID) {
			continue
		}
		last, loops := arms[len(arms)-1], 0
		for at := last; at != nil; at = at.up {
			if graph.nodes[at.node].Definition.LoopEntry {
				loops++
			}
		}
		if loops > most || loops == most && last.depth > found.depth {
			found, most = last, loops
		}
	}
	return found
}

// delivery is what one run of a node handed on over an edge.
type delivery struct {
	run   int
	items []workflow.Item
}

// deliveries is what the edge delivers to its target: what the last run of the
// source that executed put out, and before it the last run of every other branch
// that led to the source. In a loop, only a run of this batch counts, and a
// source the batch did not get to delivers nothing.
func (state *runState) deliveries(graph preparedGraph, edge workflow.IREdge) ([]delivery, error) {
	source := edge.Source.NodeID
	output := state.completed[source]
	if edge.SourceOutputIndex < 0 || edge.SourceOutputIndex >= len(output) {
		return nil, fmt.Errorf("source node %q did not return output port %q", source, edge.Source.Port)
	}
	last, executed := state.lastRun[source]
	if !executed {
		return []delivery{{run: len(state.runs[source]) - 1, items: output[edge.SourceOutputIndex]}}, nil
	}
	before := state.before(graph, source, edge.Target.NodeID)
	var found []delivery
	for _, arm := range state.arms[source] {
		if arm.run < before || arm.run >= last || edge.SourceOutputIndex >= len(state.runs[source][arm.run]) {
			continue
		}
		found = append(found, delivery{run: arm.run, items: state.runs[source][arm.run][edge.SourceOutputIndex]})
	}
	if last >= before {
		found = append(found, delivery{run: last, items: output[edge.SourceOutputIndex]})
	}
	return found, nil
}

// CheckpointWays is the way each run was reached that a suspended run still asks
// about (see step). A way is the place of its last step in Steps, counted from
// one, and zero for none.
type CheckpointWays struct {
	Steps []CheckpointStep `json:"steps"`
	// Arms is the runs of each node that no later one came in place of.
	Arms map[string][]int `json:"arms"`
	// From is the way to the node that suspended.
	From int `json:"from,omitempty"`
}

// CheckpointStep is one run of a node, and the step before it.
type CheckpointStep struct {
	NodeID string `json:"nodeId"`
	Run    int    `json:"run,omitempty"`
	Up     int    `json:"up,omitempty"`
}

// ways is what a checkpoint keeps of them, nil when the run asks for none.
func (state *runState) ways() (*CheckpointWays, func(*step) int) {
	if len(state.arms) == 0 {
		return nil, func(*step) int { return 0 }
	}
	kept := &CheckpointWays{Arms: make(map[string][]int, len(state.arms))}
	places := map[CheckpointStep]int{}
	var place func(at *step) int
	place = func(at *step) int {
		if at == nil {
			return 0
		}
		key := CheckpointStep{NodeID: at.node, Run: at.run}
		if found := places[key]; found > 0 {
			return found
		}
		up := place(at.up)
		kept.Steps = append(kept.Steps, CheckpointStep{NodeID: at.node, Run: at.run, Up: up})
		places[key] = len(kept.Steps)
		return len(kept.Steps)
	}
	for nodeID, arms := range state.arms {
		for _, arm := range arms {
			kept.Arms[nodeID] = append(kept.Arms[nodeID], place(arm))
		}
	}
	kept.From = place(state.from)
	return kept, place
}

// restoreWays reads them back. One that leads nowhere counts for none, as in a
// checkpoint written before they were kept.
func (state *runState) restoreWays(kept *CheckpointWays) func(int) *step {
	if kept == nil {
		return func(int) *step { return nil }
	}
	steps := make([]*step, 0, len(kept.Steps))
	at := func(place int) *step {
		if place < 1 || place > len(steps) {
			return nil
		}
		return steps[place-1]
	}
	for _, one := range kept.Steps {
		read := &step{node: one.NodeID, run: one.Run, up: at(one.Up)}
		if read.up != nil {
			read.depth = read.up.depth + 1
		}
		steps = append(steps, read)
	}
	state.arms = make(map[string][]*step, len(kept.Arms))
	for nodeID, arms := range kept.Arms {
		for _, place := range arms {
			if arm := at(place); arm != nil && arm.run < len(state.runs[nodeID]) {
				state.arms[nodeID] = append(state.arms[nodeID], arm)
			}
		}
	}
	state.from = at(kept.From)
	return at
}
