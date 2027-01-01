package engine

import (
	"fmt"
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

// tracedLoops works out, from the rows of a stored run, what its loops remembered.
type tracedLoops struct {
	nodes map[string]workflow.IRNode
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
	loops := &tracedLoops{nodes: map[string]workflow.IRNode{}, at: map[string]*tracedLoop{}}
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
	if !loop || !context || row.Status == execution.StatusPinned || row.Status == execution.StatusSkipped {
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

// LoopContext is what other steps read as `$('Loop').context`, with n8n's names.
func LoopContext(round, batches int, noItemsLeft, done bool) map[string]any {
	return map[string]any{
		"currentRunIndex": float64(round), "maxRunIndex": float64(batches), "noItemsLeft": noItemsLeft, "done": done,
	}
}
