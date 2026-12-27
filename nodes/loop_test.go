package nodes_test

import (
	"context"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// passLoop feeds a list through a loop whose body hands every batch back as it
// is, and returns how many batches it handed out before it was done.
func passLoop(t *testing.T, parameters map[string]any, length int) (int, error) {
	t.Helper()
	executor := flowExecutor(t, nodes.LoopExecutorID)
	ir := workflow.IRNode{ID: "loop", Name: "Loop", Type: nodes.LoopNodeType, Parameters: parameters}
	request := engine.Request{NodeState: map[string]map[string]any{"loop": {}}}
	input := make([]workflow.Item, length)
	for index := range input {
		input[index] = workflow.Item{JSON: map[string]any{"n": float64(index)}}
	}
	for batches := 0; ; batches++ {
		output, err := executor.Execute(context.Background(), ir, workflow.NodeInput{"main": input}, request)
		if err != nil {
			return batches, err
		}
		if len(output[1]) == 0 {
			if len(output[0]) != length {
				t.Fatalf("done has %d items, want all %d", len(output[0]), length)
			}
			return batches, nil
		}
		input = output[1]
	}
}

// A list is worked through to its end, however long, when the node sets no
// maximum: a customer list of 101 rows is no runaway loop.
func TestALoopWithoutAMaximumWorksThroughALongList(t *testing.T) {
	t.Parallel()
	batches, err := passLoop(t, map[string]any{"batchSize": float64(1)}, 250)
	if err != nil {
		t.Fatalf("a list of 250 failed after %d batches: %v", batches, err)
	}
	if batches != 250 {
		t.Errorf("handed out %d batches, want 250", batches)
	}
}

func TestALoopPastItsMaximumSaysWhatToChange(t *testing.T) {
	t.Parallel()
	batches, err := passLoop(t, map[string]any{"batchSize": float64(2), "maxIterations": float64(3)}, 7)
	if err == nil || batches != 3 {
		t.Fatalf("handed out %d batches with error %v, want an error after 3", batches, err)
	}
	if !strings.Contains(err.Error(), "maximum of 3 iterations; raise Maximum iterations or the batch size") {
		t.Errorf("error = %q, want it to say what to change", err)
	}
}
