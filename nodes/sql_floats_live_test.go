package nodes_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// PostgreSQL's float columns hold NaN and the infinities, which JSON has no
// number for. They come out as text, so that the run can be stored.
func TestFloatsThatAreNoNumberComeOutAsText(t *testing.T) {
	live := liveV2["postgres"]
	resolver := liveCredential(t, live.env, live.credential)
	executor := newV2Executor(t, live.credential)
	for _, option := range []string{"text", "numbers"} {
		ir := v2Node(t, live.nodeType, live.credential, map[string]any{
			"operation": "executeQuery",
			"query":     "SELECT 'NaN'::float8 AS a, 'Infinity'::float4 AS b, '-Infinity'::float8 AS c, 'NaN'::numeric AS d, 1.5::float8 AS e",
			"options":   map[string]any{"largeNumbersOutput": option},
		})
		output, err := executor.Execute(context.Background(), ir, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, engine.Request{Credentials: resolver})
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		encoded, err := json.Marshal(output[0][0].JSON)
		if want := `{"a":"NaN","b":"Infinity","c":"-Infinity","d":"NaN","e":1.5}`; err != nil || string(encoded) != want {
			t.Errorf("%s: row = %s (%v), want %s", option, encoded, err, want)
		}
	}
}
