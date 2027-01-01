package nodes

import (
	"context"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A field may be written the way an expression names it, as n8n takes it.
func TestSplitOutTakesAFieldAsAnExpressionNamesIt(t *testing.T) {
	t.Parallel()
	output, err := executeSplitOut(context.Background(), workflow.IRNode{ID: "s", Name: "Split", Parameters: map[string]any{
		"fieldToSplitOut": "$json.list",
	}}, workflow.NodeInput{"main": {{JSON: map[string]any{"list": []any{"a", "b"}}}}}, engine.Request{})
	if err != nil || len(output[0]) != 2 || output[0][1].JSON["list"] != "b" {
		t.Errorf("output = %v, %v, want the two elements", output, err)
	}
}
