package engine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A transaction is a loop entry whose loop runs once. Its loop output hands the
// items to the steps, and when the last step has handed its own back, what the
// steps did in the database is saved and the items leave on done. A step that
// fails takes all of it back, and is the transaction's failure: it stops the
// run, or goes where the node's On Error setting sends it.
//
// Nothing of an open transaction outlives the process. The database takes the
// changes of a client that has gone away back, and the run starts again from
// its beginning, as every run does whose worker died.

// Transaction is work in a database that is saved as a whole or not at all.
type Transaction interface {
	// Context is ctx for the steps, whose nodes find the transaction in it.
	Context(ctx context.Context) context.Context
	// TimeLimit bounds how long the steps may take together. While they run
	// the database keeps others waiting for the rows they changed.
	TimeLimit() time.Duration
	Commit() error
	// Rollback takes everything back. After Commit it does nothing.
	Rollback()
}

// runTransaction executes a transaction's node and all of its steps.
func (runner *Runner) runTransaction(ctx context.Context, graph preparedGraph, request *Request, state *runState, node workflow.IRNode, input workflow.NodeInput, policy retry, started time.Time) error {
	var transaction Transaction
	// Whichever way this ends. A panic is the run's, which goes on to say so.
	defer func() {
		if transaction != nil {
			transaction.Rollback()
		}
	}()
	request.OpenTransaction = func(opened Transaction) { transaction = opened }
	capture := &responseCapture{}
	output, cause, code, attempt, suspended, err := runner.invoke(ctx, graph, node, input, request, state, policy, capture)
	request.OpenTransaction = nil
	switch {
	case err != nil:
		return err
	case suspended != nil:
		cause, code = errors.New("a transaction cannot wait"), "node.failed"
	case cause == nil && transaction == nil:
		cause, code = errors.New("the node did not start a transaction"), "node.failed"
	}
	if cause != nil {
		return state.failTransaction(ctx, graph, request, node, input, cause, code, attempt, policy, started)
	}

	output = withErrorPort(node, shareOutput(output))
	state.stampProvenance(node, graph.incoming[node.ID], input, output)
	steps := graph.steps[node.ID]
	state.beginSteps(graph, request, steps)
	state.transaction = node.ID
	defer func() { state.transaction = "" }()
	if err := state.complete(graph, node, input, output, NodeRun{NodeID: node.ID, Input: input, Attempt: attempt, StartedAt: started}, request); err != nil {
		return err
	}

	limited, cancel := context.WithTimeout(transaction.Context(ctx), transaction.TimeLimit())
	defer cancel()
	limited = withStepsLimit(limited, transaction.TimeLimit())
	returned, came, err := runner.runSteps(limited, graph, request, state, node)
	state.transaction = ""
	returnedInput := workflow.NodeInput{mainPortName: returned}
	settled := request.clock()
	fail := func(cause error) error {
		state.leaveTransaction(node.ID)
		return state.failTransaction(ctx, graph, request, node, input, cause, "node.failed", attempt, policy, settled)
	}
	switch {
	case ctx.Err() != nil:
		// The run was stopped, which no error output is asked about.
		state.leaveTransaction(node.ID)
		return overRunLimit(ctx, ctx.Err())
	case limited.Err() != nil:
		return fail(fmt.Errorf("the steps took longer than %s, so the transaction was rolled back", transaction.TimeLimit()))
	case err != nil:
		return fail(fmt.Errorf("the transaction was rolled back: %w", err))
	case !came && request.Partial != nil && steps[request.Partial.DestinationNodeID]:
		// The run was asked to stop at one of the steps. Nothing is saved, and
		// nothing is wrong.
		return nil
	case !came:
		return fail(errors.New("the transaction was rolled back, because its steps did not come back to it. " +
			"The last step has to lead back to it, and a step that puts out no items ends its branch, unless its Always output data is on"))
	}
	if err := transaction.Commit(); err != nil {
		return fail(err)
	}

	output = make(workflow.NodeOutput, len(node.Definition.Outputs))
	for index := range output {
		output[index] = []workflow.Item{}
	}
	output[0] = shareItems(returned)
	state.stampProvenance(node, graph.incoming[node.ID], returnedInput, output)
	return state.complete(graph, node, returnedInput, output, NodeRun{NodeID: node.ID, Input: returnedInput, Attempt: attempt, StartedAt: settled}, request)
}

// runSteps runs an open transaction until nothing of it is left to do, and
// returns the items its steps handed back and whether any came.
func (runner *Runner) runSteps(ctx context.Context, graph preparedGraph, request *Request, state *runState, transaction workflow.IRNode) (returned []workflow.Item, came bool, err error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		invocation, found, err := state.next(graph)
		if err != nil || !found {
			return returned, came, err
		}
		if invocation.nodeID == transaction.ID {
			if !invocation.skipped {
				returned, came = append(returned, invocation.input[mainPortName]...), true
			}
			continue
		}
		suspended, err := runner.runNode(ctx, graph, request, state, invocation)
		if err == nil && suspended != nil {
			// Also a sub-workflow or a tool of an agent, which the compiler
			// does not look into.
			err = fmt.Errorf("node %q wants to pause the run, and a transaction cannot be held open meanwhile", graph.nodes[invocation.nodeID].Name)
		}
		if err != nil {
			state.stopped(graph.nodes[invocation.nodeID])
			return nil, false, err
		}
	}
}

// stopped notes that a step ran and failed. A node that fails ends the run
// everywhere else; here the run may go on, and must not take the step for one
// that is still to run or was never reached.
func (state *runState) stopped(step workflow.IRNode) {
	empty := make(workflow.NodeOutput, len(step.Definition.Outputs))
	for index := range empty {
		empty[index] = []workflow.Item{}
	}
	state.runs[step.ID] = append(state.runs[step.ID], empty)
	if _, done := state.completed[step.ID]; !done {
		state.completed[step.ID] = empty
	}
}

// beginSteps makes the steps new to the run. What an earlier transaction of
// the same node left in them, the place a loop among them had come to or one
// side of a Merge, may never have been saved.
func (state *runState) beginSteps(graph preparedGraph, request *Request, steps map[string]bool) {
	for nodeID := range steps {
		// In place: an execution holds the map itself.
		clear(request.NodeState[nodeID])
		delete(state.completed, nodeID)
		delete(state.passes, nodeID)
	}
}

// countTransaction caps how often a transaction runs in one execution, as the
// passes of every other loop without batches are. Connected back to itself, one
// that fails for good would otherwise try again for as long as the run may
// take, and one that succeeds would save the same thing over and over.
func (state *runState) countTransaction(node workflow.IRNode, invocation pendingInvocation, request *Request) error {
	if state.passes[node.ID] >= maxPollPasses {
		cause := fmt.Errorf("ran %d times in one execution, the most a transaction may outside a Loop Over Items; "+
			"check the condition that should end the loop it is in, or process the items with Loop Over Items", maxPollPasses)
		state.record(NodeRun{NodeID: node.ID, Input: invocation.input, Error: cause, ErrorCode: "node.failed",
			RunIndex: len(state.runs[node.ID]), StartedAt: request.clock()}, request)
		return nodeFailure(node, cause)
	}
	state.passes[node.ID]++
	return nil
}

// leaveTransaction drops what a transaction that failed had left to do.
func (state *runState) leaveTransaction(nodeID string) {
	for index := len(state.pending) - 1; index >= 0; index-- {
		if state.pending[index].within == nodeID {
			state.unstack(index)
		}
	}
}

// failTransaction ends a transaction's node with a failure, which stops the run
// or leaves on the output its settings name, with the items it was given.
func (state *runState) failTransaction(ctx context.Context, graph preparedGraph, request *Request, node workflow.IRNode, input workflow.NodeInput, cause error, code string, attempt int, policy retry, started time.Time) error {
	run := NodeRun{NodeID: node.ID, Input: input, Error: cause, ErrorCode: code, Attempt: attempt, StartedAt: started}
	var output workflow.NodeOutput
	stop := !policy.goesOn(cause)
	if !stop {
		var err error
		if output, err = state.memory.keepFailed(ctx, input, state.otherEnds(graph, node.ID), func(withInput bool) madeSize {
			return failedItems(node, input[mainPortName], cause, withInput && policy.onError == errorBranch)
		}, func(withInput bool) workflow.NodeOutput {
			return toleratedOutput(node, input, cause, policy.onError, withInput)
		}); err != nil {
			run.Error, cause, stop = err, err, true
		}
	}
	if stop {
		run.RunIndex = len(state.runs[node.ID])
		state.record(run, request)
		return nodeFailure(node, cause)
	}
	state.stampProvenance(node, graph.incoming[node.ID], input, output)
	return state.complete(graph, node, input, output, run, request)
}

// withoutSteps is a partial run that replays no transaction and no step of one.
// What they returned in an earlier run may have been taken back, and a run that
// starts at a step would work outside of the transaction.
func (partial *Partial) withoutSteps(transactions map[string]map[string]bool) *Partial {
	if partial == nil || len(transactions) == 0 || len(partial.Reused) == 0 {
		return partial
	}
	narrowed := *partial
	narrowed.Reused = make(map[string]workflow.NodeOutput, len(partial.Reused))
	for nodeID, output := range partial.Reused {
		if transactions[nodeID] == nil && !stepOfAny(transactions, nodeID) {
			narrowed.Reused[nodeID] = output
		}
	}
	return &narrowed
}

func stepOfAny(transactions map[string]map[string]bool, nodeID string) bool {
	for _, steps := range transactions {
		if steps[nodeID] {
			return true
		}
	}
	return false
}
