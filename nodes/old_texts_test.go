package nodes_test

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A workflow saved before 0.2.0 may send or compare the word null.
func TestAWorkflowFromBeforeWritesNullInAText(t *testing.T) {
	t.Parallel()
	for _, old := range []bool{false, true} {
		graph := newAgentGraph("kilasflow.set", map[string]any{"mode": "manual", "include": "none", "assignments": map[string]any{"assignments": []any{
			map[string]any{"id": "a", "name": "text", "type": "string", "value": map[string]any{"mode": "expression", "value": "Hello {{ null }}{{ $json.missing }}!"}},
		}}})
		want := "Hello !"
		if old {
			workflow.KeepOldResults(&graph.document)
			want = "Hello null!"
		}
		if got := graph.run(t).output(t)["text"]; got != want {
			t.Errorf("saved before 0.2.0 = %t: %q, want %q", old, got, want)
		}
	}
}
