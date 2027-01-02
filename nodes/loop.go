package nodes

import (
	"context"
	"encoding/json"
	"fmt"
	"math"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// LoopExecutorID is the server-owned binding for the batch loop.
const LoopExecutorID = "core.loop"

// LoopNodeType dispatches its input in batches, one batch per iteration.
const LoopNodeType = "kilasflow.loop"

// DefaultLoopMaxIterations is how many batches a loop hands out when its node
// sets no maximum of its own: as many as this server allows. The list a loop
// works through only gets shorter, so it always ends, and a smaller number
// here failed every list that was longer than that.
const DefaultLoopMaxIterations = workflow.MaxLoopIterations

// loopNode dispatches its input a batch at a time.
//
// The `loop` output runs the body; the body's last node wires back into this
// node's input, which is the back edge the compiler allows because this
// definition declares LoopEntry. When the batches run out, the accumulated
// items leave on `done` and the nodes below it run exactly once.
func loopNode() node.Definition {
	return node.Definition{
		Type:        LoopNodeType,
		Version:     workflow.V(1),
		DisplayName: "Loop Over Items",
		Description: "Splits incoming items into batches and runs the connected body once per batch.",
		Category:    "Flow",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:repeat"},
		IconColor:   "#f59e0b",
		LoopEntry:   true,
		Inputs:      mainInput(),
		Outputs: []workflow.Port{
			// `done` first, so it is output index 0 and a workflow that only
			// wires the finished branch behaves like an ordinary node.
			{Name: "done", Kind: workflow.ConnectionMain},
			{Name: "loop", Kind: workflow.ConnectionMain},
		},
		Parameters: []node.PropertyDefinition{
			{Key: "batchSize", Label: "Batch size", Kind: node.PropertyNumber, Default: 1,
				Description: "How many items each iteration receives."},
			{Key: "maxIterations", Label: "Maximum iterations", Kind: node.PropertyNumber, Default: DefaultLoopMaxIterations,
				Description: "A list with more batches than this fails the run. Lower it to stop a list that is longer than you expect."},
			{Key: "reset", Label: "Start again", Kind: node.PropertyBoolean, Default: false,
				Description: "When this is true as items come in, the loop drops what it had left and starts again with them. After its last batch came back, a loop starts again by itself."},
		},
		SharedSettings: settingsSince020("A switch or a number that was written as text is read as it was then, and Start again is not read."),
		ExecutorID:     LoopExecutorID,
		Validate:       validateLoopConfiguration,
		ValidateNew: func(n workflow.Node) error {
			if err := checkWhole(n.Parameters, "batchSize", 1, math.MaxInt32); err != nil {
				return err
			}
			return checkWhole(n.Parameters, "maxIterations", 1, workflow.MaxLoopIterations)
		},
	}
}

func validateLoopConfiguration(n workflow.Node) error {
	if size, ok := numericParameter(n.Parameters, "batchSize"); ok && size < 1 {
		return fmt.Errorf("batchSize must be at least 1")
	}
	if max, ok := numericParameter(n.Parameters, "maxIterations"); ok {
		if max < 1 {
			return fmt.Errorf("maxIterations must be at least 1")
		}
		if max > workflow.MaxLoopIterations {
			return fmt.Errorf("maxIterations must not exceed %d", workflow.MaxLoopIterations)
		}
	}
	return nil
}

// loopState is what a loop node remembers between iterations.
//
// It lives in the runner's per-node state for this execution, not on the items
// the loop dispatches: a body node that builds its output from scratch — an
// HTTP call, a Code node, an aggregate — would drop anything riding on an item
// and the loop would restart on its own output, forever.
type loopState struct {
	// Cursor is how many items have already been dispatched.
	Cursor int
	// Iteration is how many batches have been dispatched, counting from 1.
	Iteration int
	// Pending is the work not yet dispatched.
	Pending []workflow.Item
	// Collected is every item the body has returned so far, which is what
	// leaves on `done`.
	Collected []workflow.Item
	// Resets is how often Start again began the loop anew.
	Resets int
}

// executeLoop dispatches one batch per invocation.
//
// The first call sees the upstream items and takes the whole set as its work.
// Every later call is the body wiring back in, carrying the items the body
// produced. Which of the two it is comes from the runner's node state, never
// from anything on the items: the same input that restarts a lost loop is
// indistinguishable from a body's return if the state rides on the items.
func executeLoop(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	fields := request.NodeState[ir.ID]
	if fields == nil {
		return nil, fmt.Errorf("node %q: loop state is not available in this runtime", ir.Name)
	}
	incoming := input["main"]
	state, returning := decodeLoopState(fields)
	if returning {
		again, err := loopStartsAgain(ir, input, request)
		if err != nil {
			return nil, err
		}
		if again {
			// Nothing else bounds a loop that starts again each time.
			if state.Resets >= workflow.MaxLoopIterations {
				return nil, fmt.Errorf("loop node %q started again %d times; check its Start again setting", ir.Name, state.Resets)
			}
			returning = false
			resets := state.Resets + 1
			resetLoopState(fields)
			fields["resets"] = float64(resets)
		}
	}
	if !returning {
		// First entry: the upstream items are the work.
		state = loopState{Pending: incoming}
		if resets, ok := fields["resets"].(float64); ok {
			state.Resets = int(resets)
		}
	} else {
		// The body came back: everything it produced is this iteration's
		// result.
		state.Collected = append(state.Collected, incoming...)
	}

	batchSize, maxIterations := 1, DefaultLoopMaxIterations
	if len(state.Pending) > 0 {
		var err error
		if batchSize, maxIterations, err = loopLimits(ir, input, request, fields, returning); err != nil {
			return nil, err
		}
	}

	if len(state.Pending) == 0 {
		// Nothing left: the accumulated items leave on `done` and the body is
		// given an empty stream, which the runner prunes. The state is cleared
		// in place so a later dispatch of this node starts a new loop rather
		// than appending to a finished one; the map is the runner's, so the
		// clear is visible to it.
		resetLoopState(fields)
		fields[engine.LoopContextKey] = engine.LoopContext(state.Iteration, state.Iteration, true, true)
		return workflow.NodeOutput{state.Collected, []workflow.Item{}}, nil
	}

	state.Iteration++
	if state.Iteration > maxIterations {
		// Failing beats emitting `done`: a truncated loop that reported success
		// would hand downstream nodes a partial result they cannot tell from a
		// complete one.
		advice := "raise Maximum iterations or the batch size"
		if maxIterations >= workflow.MaxLoopIterations {
			advice = "raise the batch size"
		}
		return nil, fmt.Errorf("loop node %q exceeded its maximum of %d iterations; %s", ir.Name, maxIterations, advice)
	}

	size := batchSize
	if size > len(state.Pending) {
		size = len(state.Pending)
	}
	batch := state.Pending[:size]
	state.Pending = state.Pending[size:]
	state.Cursor += size
	encodeLoopState(fields, state)
	batches := (state.Cursor + len(state.Pending) + batchSize - 1) / batchSize
	fields[engine.LoopContextKey] = engine.LoopContext(state.Iteration-1, batches, len(state.Pending) == 0, false)
	return workflow.NodeOutput{[]workflow.Item{}, passItems(batch)}, nil
}

// loopStartsAgain is the Start again setting, worked out on the first item that came
// in. Only true itself starts the loop again, as in n8n.
func loopStartsAgain(ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (bool, error) {
	if workflow.KeepsOldResults(ir.Settings) {
		return false, nil
	}
	if holdsExpression(ir.Parameters["reset"]) {
		var err error
		if ir, err = batchParameters(ir, input, request, loopNode, "reset"); err != nil {
			return false, err
		}
	}
	again, _ := ir.Parameters["reset"].(bool)
	return again, nil
}

// loopLimits is how many items a batch has, and how many batches there may be. An
// expression for either is worked out as the loop starts, on the first item of its
// work, and kept: the items that come back from the body are others.
func loopLimits(ir workflow.IRNode, input workflow.NodeInput, request engine.Request, fields map[string]any, returning bool) (batchSize, maxIterations int, err error) {
	authored := ir.Parameters
	if holdsExpression(authored["batchSize"]) || holdsExpression(authored["maxIterations"]) {
		if !returning {
			if ir, err = batchParameters(ir, input, request, loopNode, "batchSize", "maxIterations"); err != nil {
				return 0, 0, err
			}
			fields["batchSize"], fields["maxIterations"] = ir.Parameters["batchSize"], ir.Parameters["maxIterations"]
		} else if _, kept := fields["batchSize"]; kept {
			ir.Parameters = map[string]any{"batchSize": fields["batchSize"], "maxIterations": fields["maxIterations"]}
		} else {
			// A loop that was waiting when the server was upgraded goes on as it began.
			return 1, DefaultLoopMaxIterations, nil
		}
	}
	if batchSize, err = countParameter(authored, ir.Parameters, "batchSize", "Batch size", 1, 1); err == nil {
		maxIterations, err = countParameter(authored, ir.Parameters, "maxIterations", "Maximum iterations", 1, DefaultLoopMaxIterations)
	}
	if err == nil {
		err = validateLoopConfiguration(workflow.Node{Parameters: map[string]any{"maxIterations": float64(maxIterations)}})
	}
	if err != nil {
		return 0, 0, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	return batchSize, maxIterations, nil
}

// decodeLoopState reads the state the runner kept for this node. It reports
// false when nothing has been dispatched yet, which is the only thing that
// makes an invocation a first entry.
func decodeLoopState(fields map[string]any) (loopState, bool) {
	raw, present := fields["iteration"]
	if !present {
		return loopState{}, false
	}
	state := loopState{}
	if iteration, ok := raw.(float64); ok {
		state.Iteration = int(iteration)
	}
	if cursor, ok := fields["cursor"].(float64); ok {
		state.Cursor = int(cursor)
	}
	if resets, ok := fields["resets"].(float64); ok {
		state.Resets = int(resets)
	}
	state.Pending = stateItems(fields["pending"])
	state.Collected = stateItems(fields["collected"])
	return state, true
}

// encodeLoopState writes the state back into the runner's map.
//
// The items are stored as workflow.Item values, so binary references and
// paired-item lineage survive a checkpoint round trip — the alternative, a
// JSON-ish projection, is what loses them.
func encodeLoopState(fields map[string]any, state loopState) {
	fields["iteration"] = float64(state.Iteration)
	fields["cursor"] = float64(state.Cursor)
	fields["pending"] = state.Pending
	fields["collected"] = state.Collected
}

// resetLoopState empties the entry in place. Replacing the map outright would
// write to the copy the executor was handed rather than to the runner's own
// entry, and the finished loop would come back on the next dispatch.
func resetLoopState(fields map[string]any) {
	for key := range fields {
		delete(fields, key)
	}
}

// stateItems reads an item list out of node state.
//
// In memory the value is the []workflow.Item that was stored; after a
// checkpoint round trip the same value arrives as decoded JSON, so both shapes
// have to be readable.
func stateItems(raw any) []workflow.Item {
	switch typed := raw.(type) {
	case []workflow.Item:
		// As stored, because a loop reads both its lists on every iteration:
		// copying them made each one cost as much as the whole loop holds. The
		// runner copies them where it matters, into a checkpoint.
		return typed
	case []any:
		items := make([]workflow.Item, len(typed))
		for index, entry := range typed {
			item, ok := entry.(map[string]any)
			if !ok {
				return nil
			}
			// The data as it was read: written out and read again, a large
			// integer would come back rounded.
			items[index].JSON, _ = item["json"].(map[string]any)
			rest, err := json.Marshal(map[string]any{"binary": item["binary"], "pairedItem": item["pairedItem"]})
			if err != nil {
				return nil
			}
			if err := json.Unmarshal(rest, &items[index]); err != nil {
				return nil
			}
		}
		return items
	default:
		return nil
	}
}

// numericParameter coerces a node parameter to a number. Parameters arrive from
// JSON, so an integer is a float64 and a hand-written document may hold either.
func numericParameter(parameters map[string]any, key string) (float64, bool) {
	switch typed := parameters[key].(type) {
	case float64:
		return typed, true
	case float32:
		return float64(typed), true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	default:
		return 0, false
	}
}
