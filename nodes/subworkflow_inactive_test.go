package nodes_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// A called workflow that is switched off or gone is told in words its author
// can act on. One that ran, and failed because it could not find something
// itself, keeps its own error.
func TestASubworkflowThatIsNotActiveSaysSo(t *testing.T) {
	t.Parallel()
	executor := flowExecutor(t, nodes.ExecuteWorkflowExecutorID)
	ir := workflow.IRNode{ID: "call", Name: "Call", Type: nodes.ExecuteWorkflowNodeType,
		Parameters: map[string]any{"workflowId": map[string]any{"__rl": true, "mode": "id", "value": "wf_off"}}}
	input := workflow.NodeInput{"main": {{JSON: map[string]any{"n": float64(1)}}}}
	call := func(failure error) string {
		t.Helper()
		_, err := executor.Execute(context.Background(), ir, input, engine.Request{Workflows: &stubWorkflows{err: failure}})
		if err == nil {
			t.Fatal("Execute() succeeded, want the call's failure")
		}
		return err.Error()
	}

	missing := fmt.Errorf("%w: active workflow", repository.ErrNotFound)
	if got := call(missing); !strings.Contains(got, `the sub-workflow "wf_off" is not active, or it no longer exists`) || strings.Contains(got, "record") {
		t.Errorf("error = %q, want it to say the workflow is not active", got)
	}
	ran := &engine.SubworkflowError{WorkflowID: "wf_off", Err: errors.Join(errors.New("no such order"), missing)}
	if got := call(ran); !strings.Contains(got, "no such order") || strings.Contains(got, "not active") {
		t.Errorf("error = %q, want the sub-workflow's own error", got)
	}
}
