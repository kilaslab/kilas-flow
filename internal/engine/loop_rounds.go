package engine

import (
	"fmt"
	"maps"
	"slices"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// LoopContextKey is where a loop leaves, in its NodeState, what `$('Loop').context`
// reads: a map that it makes anew each time.
const LoopContextKey = "context"

// loopNodeType is package nodes' LoopNodeType.
const loopNodeType = "kilasflow.loop"

// loopReturn is what came back into a loop as it gave out a batch.
type loopReturn struct {
	// Run is the loop's run that gave the batch out.
	Run int `json:"run"`
	// Items is how many items came back, and From the hops of the only one.
	Items int                `json:"items"`
	From  []workflow.ItemRef `json:"from,omitempty"`
}

// returnInto is what came back with this input, or false for a run that gave out no
// batch or began the loop: the first item of its batch is the first that came in.
func returnInto(node workflow.IRNode, run int, input workflow.NodeInput, output workflow.NodeOutput) (loopReturn, bool) {
	batch, came := portItems(node, output, loopPortName), inputItems(input)
	if len(batch) == 0 || len(came) == 0 || sameHops(batch[0], came[0]) {
		return loopReturn{}, false
	}
	back := loopReturn{Run: run, Items: len(came)}
	if len(came) == 1 && came[0].Paired != nil {
		back.From = came[0].Paired.From
	}
	return back, true
}

func sameHops(one, other workflow.Item) bool {
	return hasHops(one) && hasHops(other) && slices.Equal(one.Paired.From, other.Paired.From)
}

func hasHops(item workflow.Item) bool { return item.Paired != nil && len(item.Paired.From) > 0 }

// portItems is what a node put out on the port with this name.
func portItems(node workflow.IRNode, output workflow.NodeOutput, name string) []workflow.Item {
	for index, port := range node.Definition.Outputs {
		if port.Name == name && index < len(output) {
			return output[index]
		}
	}
	return nil
}

// noteReturn keeps what came back for the batch that the loop is on.
func (state *runState) noteReturn(node workflow.IRNode, run int, input workflow.NodeInput, output workflow.NodeOutput) {
	back, came := returnInto(node, run, input, output)
	if !came {
		delete(state.returned, node.ID)
		return
	}
	if state.returned == nil {
		state.returned = map[string]loopReturn{}
	}
	state.returned[node.ID] = back
}

func (state *runState) returnedInto(loop string) (loopReturn, bool) {
	back, came := state.returned[loop]
	return back, came
}

// lastRound answers `$('name').item` for an item that did not pass through the node in
// this round of a loop, where the node is a step of that loop: with the item of the
// round before, if one item came back then and it was made of one item of the node. n8n
// pairs what comes back with the next batch, place by place. One item has one place;
// of several, the one at the same place can be another customer's. The reason beside a
// position is pairedBefore.
func (view *lineageView) lastRound(name string, node expression.NodeItem, current *workflow.PairedItem) (position int, reason string, decided bool) {
	if view.returned == nil {
		return 0, "", false
	}
	for _, loop := range slices.Sorted(maps.Keys(view.graph.returns)) {
		if !view.graph.returns[loop][node.NodeID] {
			continue
		}
		back, came := view.returned(loop)
		if !came {
			continue
		}
		if batch := view.walk(current.From, loop); batch.found == 0 || !batch.sure() || batch.spread || batch.ref.Run != back.Run || batch.ref.Port != loopPortName {
			continue
		}
		if back.Items > 1 {
			position, decided = -1, true
			reason = fmt.Sprintf("%d items came back into the loop from its last round, so no single item of node %q belongs to this one; use .all(), .first() or .last(), or a batch size of 1", back.Items, name)
			continue
		}
		made := view.walk(back.From, node.NodeID)
		if made.found != 1 || !made.sure() {
			continue
		}
		// At most one loop has one: the node's latest run was in one last round.
		if at, _, _ := positionOf(name, node, made.ref); at >= 0 {
			return at, pairedBefore, true
		}
	}
	return position, reason, decided
}

// pairedBefore is the reason beside an item of the round before. `$node["name"].json` does
// not read that one: without a paired item it is the one at the same position.
const pairedBefore = "the item is of the round before"

// sure reports a walk that left no doubt about what it found.
func (walk lineageWalk) sure() bool { return !walk.lost && !walk.untraced && !walk.exhausted }

// tracedLoops works out, from the rows of a stored run, what its loops remembered.
type tracedLoops struct {
	nodes map[string]workflow.IRNode
	// last is the latest row of each loop that gave something out.
	last map[string]execution.NodeRun
	// back is what returned has read.
	back map[string]loopReturn
	// at is where each loop is that has begun and not ended, nil where its rows do
	// not say.
	at map[string]*tracedLoop
}

// tracedLoop is how far a loop is.
type tracedLoop struct {
	round, batches, left int
	context              map[string]any
}

// tracedLoops are the loops of a document that run as one.
func (service *Service) tracedLoops(document workflow.Document) *tracedLoops {
	loops := &tracedLoops{nodes: map[string]workflow.IRNode{}, last: map[string]execution.NodeRun{}, back: map[string]loopReturn{}, at: map[string]*tracedLoop{}}
	if service.catalog == nil {
		return loops
	}
	for _, node := range document.Nodes {
		if definition, found := service.catalog.Lookup(node.Type, node.TypeVersion); found && definition.LoopEntry && !definition.Transaction && !node.Disabled {
			loops.nodes[node.ID] = workflow.IRNode{ID: node.ID, Name: node.Name, Definition: definition}
		}
	}
	return loops
}

// take reads the next row. The context asks for the input of every row of a loop, so it
// is worked out only for an expression that may read it.
func (loops *tracedLoops) take(row execution.NodeRun, output workflow.NodeOutput, entry *expression.NodeItem, context bool) {
	node, loop := loops.nodes[row.NodeID]
	if !loop || row.Status == execution.StatusPinned || row.Status == execution.StatusSkipped {
		return
	}
	loops.last[row.NodeID] = row
	if !context {
		return
	}
	if at := loops.advance(node, expressionInput(row.Input), output); at != nil {
		entry.Context = at.context
	} else {
		entry.ContextReason = fmt.Sprintf("the record of this run does not say how far loop %q was; run the workflow again", node.Name)
	}
}

// advance is the loop after one more run of it, or nil where its rows do not say.
func (loops *tracedLoops) advance(node workflow.IRNode, input workflow.NodeInput, output workflow.NodeOutput) *tracedLoop {
	at, began := loops.at[node.ID]
	came, batch := inputItems(input), portItems(node, output, loopPortName)
	if len(batch) == 0 {
		delete(loops.at, node.ID)
		if at == nil {
			return nil
		}
		return &tracedLoop{context: LoopContext(at.round+1, at.batches, true, true)}
	}
	next := &tracedLoop{}
	switch {
	case len(came) >= len(batch) && (sameHops(batch[0], came[0]) || !began && !hasHops(batch[0])):
		next.batches, next.left = (len(came)+len(batch)-1)/len(batch), len(came)
	case at != nil:
		next.round, next.batches, next.left = at.round+1, at.batches, at.left
	default:
		loops.at[node.ID] = nil
		return nil
	}
	next.left -= len(batch)
	next.context = LoopContext(next.round, next.batches, next.left <= 0, false)
	loops.at[node.ID] = next
	return next
}

// returned is what came back into a loop for the batch it is on, in its latest row.
func (loops *tracedLoops) returned(loop string) (loopReturn, bool) {
	back, read := loops.back[loop]
	if row, ran := loops.last[loop]; ran && !read {
		output, _ := expressionOutput(row.Output)
		back, _ = returnInto(loops.nodes[loop], row.RunIndex, expressionInput(row.Input), output)
		loops.back[loop] = back
	}
	return back, back.Items > 0
}

// LoopContext is what other steps read as `$('Loop').context`, with n8n's names.
func LoopContext(round, batches int, noItemsLeft, done bool) map[string]any {
	return map[string]any{
		"currentRunIndex": float64(round), "maxRunIndex": float64(batches), "noItemsLeft": noItemsLeft, "done": done,
	}
}
