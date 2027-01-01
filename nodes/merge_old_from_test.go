package nodes_test

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// 0.1.0 stored n8n's choice of an input at the import and never read it. A step from then
// goes on giving the items of both.
func TestASavedMergeGoesOnWithBothInputs(t *testing.T) {
	t.Parallel()
	input := workflow.NodeInput{
		"input1": {{JSON: map[string]any{"id": 1.0, "a": "x"}}, {JSON: map[string]any{"id": 2.0}}},
		"input2": {{JSON: map[string]any{"id": 1.0, "b": "y"}}, {JSON: map[string]any{"id": 3.0}}},
	}
	for join, want := range map[string]struct{ saved, now int }{"keepNonMatches": {2, 1}, "keepMatches": {2, 1}} {
		for _, settings := range []map[string]any{keepsOld, nil} {
			ir := flowNode(t, "kilasflow.merge", map[string]any{"mode": nodes.MergeByFields, "fieldsToMatch": "id", "joinMode": join, "outputDataFrom": "input1"})
			ir.Settings = settings
			output, err := flowExecutor(t, ir.Definition.ExecutorID).Execute(t.Context(), ir, input, engine.Request{})
			if err != nil {
				t.Fatal(err)
			}
			fields := 0
			for _, item := range output[0] {
				if item.JSON["a"] != nil || item.JSON["id"] != 1.0 {
					fields++
				}
				if item.JSON["b"] != nil {
					fields++
				}
			}
			expected := want.now
			if settings != nil {
				expected = want.saved
			}
			if fields != expected {
				t.Errorf("%s, saved = %v: %v", join, settings != nil, output[0])
			}
		}
	}
}
