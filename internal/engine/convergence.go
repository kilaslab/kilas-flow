package engine

import (
	"fmt"
	"maps"
	"slices"
	"sort"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A node that several branches meet in, such as a Merge or a store with two
// loaders, needs what each of them delivered at once. The stack cannot carry
// that: an invocation on it holds what one branch delivered. So these nodes are
// not pushed. They start from here, when everything that feeds them has ended,
// or when nothing that could still end is left to run.
//
// In a Loop Over Items each batch is a round of its own: such a node runs once
// for every batch, on what that batch delivered.

// roundsOf is what the scheduler asks about branches that meet and loops, worked
// out once for a graph.
type roundsOf struct {
	// meets holds the nodes that several branches meet in.
	meets map[string]bool
	// scopes maps each Loop Over Items to the nodes that run once for each of
	// its batches: those its loop output leads to, whether or not they lead
	// back. A node that cannot do without what comes after the loop is not among
	// them, nor is what follows from it. It waits for the loop to end.
	scopes map[string]map[string]bool
	// returns maps each Loop Over Items to those of its scope that lead back to
	// it.
	returns map[string]map[string]bool
	// joins holds the loops with a node in their scope that branches meet in.
	joins map[string]bool
	// innermost is the loops whose scope each node of meets is in, without those
	// around another of them. Two are there for a node beside two loops.
	innermost map[string][]string
}

func (graph preparedGraph) rounds() roundsOf {
	rounds := roundsOf{}
	var loops []string
	for nodeID, node := range graph.nodes {
		if node.Definition.LoopEntry && !node.Definition.Transaction {
			loops = append(loops, nodeID)
		}
		if itemInputPorts(node) > 1 || graph.collects(nodeID) {
			if rounds.meets == nil {
				rounds.meets = map[string]bool{}
			}
			rounds.meets[nodeID] = true
		}
	}
	if len(loops) == 0 {
		return rounds
	}
	var starts []string
	for nodeID := range graph.nodes {
		if !graph.fed(nodeID) {
			starts = append(starts, nodeID)
		}
	}
	// A loop is inside another when the run gets to it only through that one.
	around := make(map[string]map[string]bool, len(loops))
	for _, loop := range loops {
		around[loop] = map[string]bool{loop: true}
	}
	if len(loops) > 1 {
		sure := graph.certain(rounds.meets, starts, "")
		for _, outer := range loops {
			reached, certain := graph.forward(starts, nil, map[string]bool{outer: true}), graph.certain(rounds.meets, starts, outer)
			for _, inner := range loops {
				if !reached[inner] || sure[inner] && !certain[inner] {
					around[inner][outer] = true
				}
			}
		}
	}
	rounds.scopes = make(map[string]map[string]bool, len(loops))
	rounds.returns = make(map[string]map[string]bool, len(loops))
	rounds.joins = make(map[string]bool, len(loops))
	rounds.innermost = map[string][]string{}
	sort.Strings(loops)
	for _, loop := range loops {
		batch := func(edge workflow.IREdge) bool { return edge.Source.NodeID != loop || edge.Source.Port == loopPortName }
		// What the run gets to before the loop has ended even once. A node that
		// branches meet in and that misses one of them there waits for the end,
		// and so does all that only it leads to.
		stop := graph.waits(rounds.meets, starts, batch)
		maps.Copy(stop, around[loop])
		// The steps of a transaction go no further than to it.
		for transaction, steps := range graph.steps {
			if steps[loop] {
				stop[transaction] = true
			}
		}
		var first []string
		for _, edge := range graph.outgoing[loop] {
			if edge.Source.Port == loopPortName && graph.delivers(edge) {
				first = append(first, edge.Target.NodeID)
			}
		}
		scope := graph.forward(first, nil, stop)
		rounds.scopes[loop] = scope
		rounds.returns[loop] = graph.backward(loop, func(nodeID string) bool { return !scope[nodeID] })
		for nodeID := range scope {
			if rounds.meets[nodeID] {
				rounds.joins[loop] = true
			}
		}
	}
	for nodeID := range rounds.meets {
		var in []string
		for _, loop := range loops {
			if rounds.scopes[loop][nodeID] {
				in = append(in, loop)
			}
		}
		rounds.innermost[nodeID] = slices.DeleteFunc(slices.Clone(in), func(loop string) bool {
			return slices.ContainsFunc(in, func(inner string) bool { return rounds.scopes[loop][inner] && !around[loop][inner] })
		})
	}
	return rounds
}

// waits is the nodes that branches meet in and that miss one of them, when items
// go from the ones given over the edges that follow allows.
func (graph preparedGraph) waits(meets map[string]bool, from []string, follow func(workflow.IREdge) bool) map[string]bool {
	waits := map[string]bool{}
	for {
		reached, found := graph.forward(from, follow, waits), false
		for nodeID := range meets {
			if reached[nodeID] && slices.ContainsFunc(graph.incoming[nodeID], func(edge workflow.IREdge) bool {
				return graph.delivers(edge) && (!reached[edge.Source.NodeID] || !follow(edge))
			}) {
				waits[nodeID], found = true, true
			}
		}
		if !found {
			return waits
		}
	}
}

// certain is every node the run gets to from the ones given without going
// through stop, a node that branches meet in only once all of them got there
// before it.
func (graph preparedGraph) certain(meets map[string]bool, from []string, stop string) map[string]bool {
	stops := maps.Clone(meets)
	if stops == nil {
		stops = map[string]bool{}
	}
	stops[stop] = true
	for {
		reached, found := graph.forward(from, nil, stops), false
		for nodeID := range meets {
			if nodeID != stop && stops[nodeID] && !slices.ContainsFunc(graph.incoming[nodeID], func(edge workflow.IREdge) bool {
				return graph.delivers(edge) && !reached[edge.Source.NodeID]
			}) {
				delete(stops, nodeID)
				found = true
			}
		}
		if !found {
			return reached
		}
	}
}

// forward is every node that items get to from the ones given, those included,
// without going through one of stop, over the edges that follow allows.
func (graph preparedGraph) forward(from []string, follow func(workflow.IREdge) bool, stop map[string]bool) map[string]bool {
	reached := make(map[string]bool, len(from))
	var queue []string
	visit := func(nodeID string) {
		if !stop[nodeID] && !reached[nodeID] {
			reached[nodeID] = true
			queue = append(queue, nodeID)
		}
	}
	for _, nodeID := range from {
		visit(nodeID)
	}
	for len(queue) > 0 {
		current := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		for _, edge := range graph.outgoing[current] {
			if graph.delivers(edge) && (follow == nil || follow(edge)) {
				visit(edge.Target.NodeID)
			}
		}
	}
	return reached
}

// backward is every node whose items get to the one given, without going
// through one that stop names. The node itself is not among them.
func (graph preparedGraph) backward(to string, stop func(string) bool) map[string]bool {
	reached := map[string]bool{}
	queue := []string{to}
	for len(queue) > 0 {
		current := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		for _, edge := range graph.incoming[current] {
			source := edge.Source.NodeID
			if source != to && !reached[source] && graph.delivers(edge) && !stop(source) {
				reached[source] = true
				queue = append(queue, source)
			}
		}
	}
	return reached
}

// fed reports whether items start the node, rather than the graph.
func (graph preparedGraph) fed(nodeID string) bool {
	return slices.ContainsFunc(graph.incoming[nodeID], graph.delivers)
}

// turnBatch notes where every node of the loop stands when a batch begins, or
// the last one has ended: what they produced so far belongs to the batches
// before.
//
// Not when the loop begins. What a branch from outside brought to a node of its
// scope by then is there for the first batch.
func (state *runState) turnBatch(graph preparedGraph, loop string) {
	if state.batches == nil {
		state.batches = make(map[string]map[string]int, len(graph.joins))
	}
	turned := state.batches[loop]
	if turned == nil {
		turned = make(map[string]int, len(graph.scopes[loop]))
		state.batches[loop] = turned
	}
	for nodeID := range graph.scopes[loop] {
		turned[nodeID] = len(state.runs[nodeID])
	}
}

// beginBatch notes where the stack stands when a loop hands out a batch.
//
// Where branches meet in the loop, what is there from before is of the first
// batch too: it may be on its way to one of them.
func (state *runState) beginBatch(graph preparedGraph, loop string, first bool) {
	if state.floors == nil {
		state.floors = make(map[string]int, len(graph.scopes))
	}
	state.floors[loop] = len(state.pending)
	if first && graph.joins[loop] {
		state.floors[loop] = 0
	}
}

// beginAnew readies a loop that is on a batch for items that did not come back
// from it. That batch never will: a step dropped its items, or an error output led
// them out of the loop. Taken for what it gave back, the new items went out by done
// without having been through the loop, and the old ones after them.
func (state *runState) beginAnew(graph preparedGraph, loop workflow.IRNode, request *Request) {
	if _, began := state.floors[loop.ID]; !began {
		// A checkpoint from before floors does not say what came back.
		return
	}
	// In place: an execution holds the map itself.
	clear(request.NodeState[loop.ID])
	if graph.joins[loop.ID] {
		state.turnBatch(graph, loop.ID)
	}
	state.completed[loop.ID] = make(workflow.NodeOutput, len(loop.Definition.Outputs))
}

// before is how many runs of source belong to batches that are over for target:
// those of every loop both are in.
func (state *runState) before(graph preparedGraph, source, target string) int {
	runs := 0
	for loop, scope := range graph.scopes {
		if scope[source] && scope[target] {
			runs = max(runs, state.batches[loop][source])
		}
	}
	return runs
}

// converged reports whether the node had its run, in this batch when it is in a
// loop.
func (state *runState) converged(graph preparedGraph, nodeID string) bool {
	_, done := state.completed[nodeID]
	return done && len(state.runs[nodeID]) > state.before(graph, nodeID, nodeID)
}

// arrived reports whether the source of an edge has ended, run or skipped, as
// far as the node the edge leads to is concerned.
func (state *runState) arrived(graph preparedGraph, edge workflow.IREdge) bool {
	source := edge.Source.NodeID
	output, done := state.completed[source]
	if !done || len(state.runs[source]) <= state.before(graph, source, edge.Target.NodeID) {
		return false
	}
	// A loop that has just handed out a batch has not ended for the nodes after
	// it.
	return !unfinished(graph.nodes[source], output, edge.Source.Port)
}

// unfinished reports whether a loop entry's output is a batch, and the port one
// that says something only when the loop is over.
func unfinished(node workflow.IRNode, output workflow.NodeOutput, port string) bool {
	if !node.Definition.LoopEntry || !portHasItems(node, output, loopPortName) {
		return false
	}
	return port == donePortName || node.Definition.Transaction && port == errorPortName
}

// latest is what the edge delivers to its target: the last run of the source
// that executed, and which run that was. In a loop, only a run of this batch
// counts, and a source the batch did not get to delivers nothing.
func (state *runState) latest(graph preparedGraph, edge workflow.IREdge) ([]workflow.Item, int, error) {
	source := edge.Source.NodeID
	output := state.completed[source]
	if edge.SourceOutputIndex < 0 || edge.SourceOutputIndex >= len(output) {
		return nil, 0, fmt.Errorf("source node %q did not return output port %q", source, edge.Source.Port)
	}
	run, executed := state.lastRun[source]
	if !executed {
		return output[edge.SourceOutputIndex], len(state.runs[source]) - 1, nil
	}
	if run < state.before(graph, source, edge.Target.NodeID) {
		return nil, run, nil
	}
	return output[edge.SourceOutputIndex], run, nil
}

// supplied reports whether what has arrived is enough to run the node on: items
// on one input, or on each one its definition cannot do without. Some of them
// have to be of the batch that one of the loops is on, unless there are none. A
// Merge that adds the same settings to every batch has nothing to do for one whose items
// were all filtered out.
func (state *runState) supplied(graph preparedGraph, nodeID string, loops []string) bool {
	received := state.received(graph, nodeID, loops)
	node := graph.nodes[nodeID]
	return len(received) > 0 && (node.Disabled || requiredInputsReceived(node, received))
}

// received is the inputs of the node that items have arrived on, none when
// nothing of it is of a batch that one of the loops is on.
func (state *runState) received(graph preparedGraph, nodeID string, loops []string) map[string]bool {
	var received map[string]bool
	fresh := len(loops) == 0
	for _, edge := range graph.incoming[nodeID] {
		if !graph.delivers(edge) || !state.arrived(graph, edge) {
			continue
		}
		items, _, err := state.latest(graph, edge)
		if err != nil || len(items) == 0 {
			continue
		}
		if received == nil {
			received = make(map[string]bool, 2)
		}
		received[edge.Target.Port] = true
		fresh = fresh || slices.ContainsFunc(loops, func(loop string) bool {
			return edge.Source.NodeID == loop || graph.scopes[loop][edge.Source.NodeID]
		})
	}
	if !fresh {
		return nil
	}
	return received
}

// gather is the input of a node that several branches meet in, from those that
// have arrived. The others leave their port empty.
func (state *runState) gather(graph preparedGraph, nodeID string) (workflow.NodeInput, error) {
	input := make(workflow.NodeInput)
	for _, edge := range graph.incoming[nodeID] {
		if graph.delivers(edge) && !state.arrived(graph, edge) {
			if input[edge.Target.Port] == nil {
				input[edge.Target.Port] = []workflow.Item{}
			}
			continue
		}
		items, run, err := state.latest(graph, edge)
		if err != nil {
			return nil, err
		}
		input[edge.Target.Port] = append(input[edge.Target.Port], deliveredItems(edge, run, items)...)
	}
	return input, nil
}

// startable is the node to start when the stack has nothing to offer, empty for
// none: one the graph starts, such as a model, or one that branches meet in. All
// branches of that one may have arrived, or it is short of one that nothing in
// sight can still bring: the arm an IF did not take. The node then runs on what
// the others delivered.
//
// only narrows the choice, nil for none. With starved, a node may also be one
// that cannot run on what it has, unless starved says not to look at it again:
// what it misses can then be looked for elsewhere.
func (state *runState) startable(graph preparedGraph, only func(nodeID string) bool, starved map[string]bool) (nodeID string, short bool) {
	var started, ready, waiting []string
	for nodeID, node := range graph.nodes {
		if annotation(node) || only != nil && !only(nodeID) || !state.mayStart(graph, nodeID) {
			continue
		}
		if !graph.meets[nodeID] {
			if _, done := state.completed[nodeID]; !done && !node.Disabled && dependenciesComplete(graph.incoming[nodeID], state.completed) &&
				delivered(graph, nodeID, state.completed) {
				started = append(started, nodeID)
			}
			continue
		}
		if state.converged(graph, nodeID) || !state.configReady(graph, nodeID) {
			continue
		}
		loops := graph.innermost[nodeID]
		if !state.supplied(graph, nodeID, loops) && (starved == nil || starved[nodeID] || len(state.received(graph, nodeID, loops)) == 0) {
			continue
		}
		if !slices.ContainsFunc(graph.incoming[nodeID], func(edge workflow.IREdge) bool {
			return graph.delivers(edge) && !state.arrived(graph, edge)
		}) {
			if starved != nil && !state.supplied(graph, nodeID, loops) {
				continue
			}
			ready = append(ready, nodeID)
		} else if !graph.collects(nodeID) && state.loopCutShort(graph, nodeID) {
			continue
		}
		waiting = append(waiting, nodeID)
	}
	if len(started) > 0 {
		return slices.Min(started), false
	}
	if len(waiting) == 0 {
		return "", false
	}
	first := waiting
	if len(ready) > 0 {
		first = ready
	}
	nodeID = graph.upstream(waiting, slices.Min(first))
	return nodeID, !slices.Contains(ready, nodeID)
}

// upstream is the first along the way to the node chosen of all that wait. One
// of them may be what another waits for, or bring more to one that has something
// from each of its branches.
//
// The way does not go through a loop that the node is in, except to what came
// before the loop: a way back through it is a way into the next batch.
func (graph preparedGraph) upstream(waiting []string, chosen string) string {
	if len(waiting) == 0 || len(waiting) == 1 && waiting[0] == chosen {
		return chosen
	}
	among := make(map[string]bool, len(waiting))
	for _, nodeID := range waiting {
		among[nodeID] = true
	}
	seen := map[string]bool{chosen: true}
	queue := []string{chosen}
	for len(queue) > 0 {
		current := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		scope, loops := graph.scopes[current]
		if !loops {
			scope = graph.steps[current]
		}
		for _, edge := range graph.incoming[current] {
			source := edge.Source.NodeID
			if seen[source] || !graph.delivers(edge) || scope[chosen] && scope[source] {
				continue
			}
			seen[source] = true
			if among[source] {
				chosen, queue = source, []string{source}
				break
			}
			queue = append(queue, source)
		}
	}
	return chosen
}

// leftOver is the nodes beside a loop that none of its batches had anything for,
// such as a Merge of the whole list with what the batches reported as wrong,
// when nothing was. Such a node runs once, on what came from outside the loop,
// or once for every batch of a loop around that one. around is the loop whose
// batch is being finished, empty for the run itself.
//
// Not one that would start a loop: its own, which is over, or another that is.
func (state *runState) leftOver(graph preparedGraph, around string) []string {
	var left []string
	for nodeID := range graph.meets {
		inner := graph.innermost[nodeID]
		if len(inner) == 0 || slices.Contains(inner, around) || around != "" && !graph.scopes[around][nodeID] || !state.mayStart(graph, nodeID) {
			continue
		}
		var on []string
		began, starts := 0, false
		for loop, scope := range graph.scopes {
			if !scope[nodeID] {
				continue
			}
			running := state.onBatch(graph, loop) && !slices.Contains(inner, loop)
			if running {
				on = append(on, loop)
				began = max(began, state.batches[loop][nodeID])
			}
			starts = starts || !running && graph.returns[loop][nodeID]
		}
		if starts || len(state.runs[nodeID]) > began || !state.configReady(graph, nodeID) || state.loopCutShort(graph, nodeID) {
			continue
		}
		// Of the loops it is still in, the ones inside the others.
		on = slices.DeleteFunc(slices.Clone(on), func(loop string) bool {
			return slices.ContainsFunc(on, func(other string) bool {
				return other != loop && graph.scopes[loop][other] && !graph.scopes[other][loop]
			})
		})
		if state.supplied(graph, nodeID, on) {
			left = append(left, nodeID)
		}
	}
	return left
}

// onBatch reports whether a loop has handed out a batch and nothing since.
func (state *runState) onBatch(graph preparedGraph, loop string) bool {
	return portHasItems(graph.nodes[loop], state.completed[loop], loopPortName)
}

// mayStart reports whether the node may start outside the stack. A step of a
// transaction runs in it or not at all: what one that failed left undone is not
// caught up with after it.
func (state *runState) mayStart(graph preparedGraph, nodeID string) bool {
	if state.transaction == "" {
		return !stepOfAny(graph.steps, nodeID)
	}
	return graph.attached[state.transaction][nodeID]
}

// loopCutShort reports whether the node waits for the end of a Loop Over Items
// that never came: a batch did not lead back to it, and nothing more will.
func (state *runState) loopCutShort(graph preparedGraph, nodeID string) bool {
	if len(graph.scopes) == 0 {
		return false
	}
	seen := map[string]bool{}
	for queue := []string{nodeID}; len(queue) > 0; {
		current := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		for _, edge := range graph.incoming[current] {
			source := edge.Source.NodeID
			if !graph.delivers(edge) {
				continue
			}
			entry := graph.nodes[source].Definition.LoopEntry
			if edge.Source.Port == donePortName && entry && state.lastRun[source] >= state.before(graph, source, nodeID) && state.stalled(graph, source) {
				return true
			}
			// A loop that has handed out a batch had what is before it.
			_, ran := state.completed[source]
			if !seen[source] && !(edge.Source.Port == loopPortName && entry && ran) {
				seen[source] = true
				queue = append(queue, source)
			}
		}
	}
	return false
}

// stalled reports whether a loop is on a batch that will not come back to it.
func (state *runState) stalled(graph preparedGraph, loop string) bool {
	if !state.onBatch(graph, loop) {
		return false
	}
	returns := graph.returns[loop]
	if slices.ContainsFunc(state.pending, func(invocation pendingInvocation) bool {
		return !invocation.skipped && (invocation.nodeID == loop || returns[invocation.nodeID])
	}) {
		return false
	}
	// Two loops that wait for each other both are.
	if state.asked[loop] {
		return true
	}
	if state.asked == nil {
		state.asked = map[string]bool{}
	}
	state.asked[loop] = true
	defer delete(state.asked, loop)
	next, _ := state.startable(graph, func(nodeID string) bool { return returns[nodeID] || graph.equips(nodeID, returns) }, nil)
	return next == ""
}

// feeders is every node outside the loops of the one given that leads to it.
func (graph preparedGraph) feeders(nodeID string) map[string]bool {
	found := graph.backward(nodeID, func(source string) bool { return graph.scopes[source][nodeID] })
	maps.DeleteFunc(found, func(source string, _ bool) bool {
		return slices.ContainsFunc(graph.innermost[nodeID], func(loop string) bool { return graph.scopes[loop][source] })
	})
	return found
}

// fetch is what can still bring a node in a loop the branch it is short of from
// outside the loop, where it has yet to have its turn.
func (state *runState) fetch(graph preparedGraph, nodeID string) (pendingInvocation, bool, error) {
	feeders := graph.feeders(nodeID)
	for index := len(state.pending) - 1; index >= 0; index-- {
		candidate := state.pending[index]
		if feeders[candidate.nodeID] && (state.transaction == "" || candidate.within == state.transaction) {
			if invocation, found, err := state.offer(graph, index); found || err != nil {
				return invocation, found, err
			}
		}
	}
	start, _ := state.startable(graph, func(nodeID string) bool { return feeders[nodeID] || graph.equips(nodeID, feeders) }, nil)
	return state.start(graph, start)
}

// beforeIt is the node to start before one that is short of a branch, or before
// a loop goes on when none is given: one that no batch had anything for and that
// leads there, or else the node itself.
func (state *runState) beforeIt(graph preparedGraph, loop, nodeID string) string {
	left := state.leftOver(graph, loop)
	if nodeID == "" {
		if len(left) == 0 {
			return ""
		}
		nodeID = slices.Min(left)
	}
	return graph.upstream(left, nodeID)
}

// finishBatch is what is still to run of the batch a loop is on, and when
// nothing is, the loop itself with all that came back to it.
func (state *runState) finishBatch(graph preparedGraph, loop string) (pendingInvocation, bool, error) {
	// Two loops may each wait for the other.
	if state.finishing[loop] {
		return pendingInvocation{}, false, nil
	}
	if state.finishing == nil {
		state.finishing = map[string]bool{}
	}
	state.finishing[loop] = true
	defer delete(state.finishing, loop)

	if invocation, found, err := state.topmost(graph, loop); found || err != nil {
		return invocation, found, err
	}
	scope, starved := graph.scopes[loop], map[string]bool{}
	for {
		nodeID, short := state.startable(graph, func(nodeID string) bool { return scope[nodeID] || graph.equips(nodeID, scope) }, starved)
		if nodeID != "" && !short {
			return state.start(graph, nodeID)
		}
		if nodeID == "" {
			short = false
			if nodeID = state.beforeIt(graph, loop, ""); nodeID == "" {
				break
			}
		}
		if invocation, found, err := state.fetch(graph, nodeID); found || err != nil {
			return invocation, found, err
		}
		if short && !state.supplied(graph, nodeID, graph.innermost[nodeID]) {
			starved[nodeID] = true
			continue
		}
		if short {
			nodeID = state.beforeIt(graph, loop, nodeID)
		}
		return state.start(graph, nodeID)
	}
	invocation, found := state.handBack(loop)
	if !found {
		return pendingInvocation{}, false, nil
	}
	return invocation, true, state.mergeConfigInputs(graph, &invocation)
}

// equips reports whether a node the graph starts, such as a model, is there for
// one of the nodes given.
func (graph preparedGraph) equips(nodeID string, within map[string]bool) bool {
	if graph.fed(nodeID) {
		return false
	}
	seen := map[string]bool{nodeID: true}
	queue := []string{nodeID}
	for len(queue) > 0 {
		current := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		for _, edge := range graph.outgoing[current] {
			target := edge.Target.NodeID
			if graph.delivers(edge) || seen[target] {
				continue
			}
			if within[target] {
				return true
			}
			seen[target] = true
			queue = append(queue, target)
		}
	}
	return false
}

// holds reports whether an invocation of a loop has to wait, because more of the
// batch the loop is on is on its way: another branch that leads back, or
// anything at all where branches meet, since the next batch would take the place
// of what a Merge has yet to see.
func (state *runState) holds(graph preparedGraph, invocation pendingInvocation) bool {
	loop := invocation.nodeID
	if invocation.skipped || !invocation.back && !graph.joins[loop] {
		return false
	}
	if graph.joins[loop] {
		return invocation.back || state.onBatch(graph, loop)
	}
	came := 0
	for _, other := range state.pending[state.floors[loop]:] {
		if other.nodeID == loop && other.back && !other.skipped {
			came++
		}
		if came > 1 || graph.returns[loop][other.nodeID] {
			return true
		}
	}
	return false
}

// comesBack reports whether an edge hands a batch back to the loop it came from.
// The same edge starts a loop that is not on a batch.
func (state *runState) comesBack(graph preparedGraph, edge workflow.IREdge) bool {
	loop := edge.Target.NodeID
	scope, loops := graph.scopes[loop]
	return loops && (scope[edge.Source.NodeID] || edge.Source.NodeID == loop) && state.onBatch(graph, loop)
}

// handBack is all that a batch handed back to its loop, as one invocation. Taken
// one by one, each would have the loop hand out another batch, and those left
// over when the last was out would start it again. found is false when nothing
// came back: the invocation that has waited then starts the loop anew.
func (state *runState) handBack(loop string) (whole pendingInvocation, found bool) {
	joined := workflow.NodeInput{}
	for index := 0; index < len(state.pending); {
		invocation := state.pending[index]
		if invocation.nodeID != loop || !invocation.back || invocation.skipped {
			index++
			continue
		}
		// The oldest is at the bottom of the stack.
		if !found {
			whole, found = invocation, true
		}
		for port, items := range invocation.input {
			joined[port] = append(joined[port], items...)
		}
		state.unstack(index)
	}
	if found {
		whole.input = joined
		return whole, true
	}
	for index := len(state.pending) - 1; index >= 0; index-- {
		if state.pending[index].nodeID == loop && !state.pending[index].skipped {
			whole = state.pending[index]
			state.unstack(index)
			return whole, true
		}
	}
	return whole, false
}

// unstack takes one invocation from the stack.
func (state *runState) unstack(index int) {
	state.pending = append(state.pending[:index], state.pending[index+1:]...)
	for loop, floor := range state.floors {
		if index < floor {
			state.floors[loop] = floor - 1
		}
	}
}
