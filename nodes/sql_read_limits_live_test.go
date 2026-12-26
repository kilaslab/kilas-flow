package nodes_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A read stops at Maximum rows, also with Return all on. The rows it left out
// are said on the node's run, in every batching mode: version 1 adds an item
// for it, and version 2 used to say nothing.
func TestAReadThatIsCutSaysSo(t *testing.T) {
	for name, live := range liveV2 {
		t.Run(name, func(t *testing.T) {
			resolver := liveCredential(t, live.env, live.credential)
			executor := newV2Executor(t, live.credential)
			for _, mode := range []string{"single", "independently", "transaction"} {
				for most, wantWarnings := range map[float64]int{2: 1, 3: 0} {
					var warnings []engine.ConsoleLine
					request := engine.Request{Credentials: resolver, Events: func(event engine.NodeEvent) {
						var detail engine.ConsoleDetail
						if event.Name == engine.ConsoleEventName && json.Unmarshal(event.Detail, &detail) == nil {
							warnings = append(warnings, detail.Lines...)
						}
					}}
					ir := v2Node(t, live.nodeType, live.credential, map[string]any{
						"operation": "executeQuery", "query": "SELECT 1 AS n UNION SELECT 2 UNION SELECT 3",
						"maxRows": most, "options": map[string]any{"queryBatching": mode},
					})
					output, err := executor.Execute(context.Background(), ir, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, request)
					if err != nil {
						t.Fatalf("%s: %v", mode, err)
					}
					if len(output[0]) != int(most) || len(warnings) != wantWarnings {
						t.Errorf("%s with at most %v: %d items, warnings %+v, want %d warnings", mode, most, len(output[0]), warnings, wantWarnings)
					}
					if len(warnings) == 1 && !strings.Contains(warnings[0].Text, "at most 2") {
						t.Errorf("%s: warning = %q, want the number of rows in it", mode, warnings[0].Text)
					}
				}
			}

			// Maximum rows is empty in most workflows: the warning names the
			// number that is then in force.
			var detail engine.ConsoleDetail
			request := engine.Request{Credentials: resolver, Events: func(event engine.NodeEvent) {
				if event.Name == engine.ConsoleEventName {
					_ = json.Unmarshal(event.Detail, &detail)
				}
			}}
			ten := "(SELECT 1 AS n" + strings.Repeat(" UNION ALL SELECT 1", 9) + ")"
			ir := v2Node(t, live.nodeType, live.credential, map[string]any{
				"operation": "executeQuery",
				"query":     fmt.Sprintf("SELECT a.n FROM %[1]s a, %[1]s b, %[1]s c, %[1]s d, (SELECT 1 AS n UNION ALL SELECT 1) e", ten),
			})
			if _, err := executor.Execute(context.Background(), ir, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, request); err != nil {
				t.Fatalf("without Maximum rows: %v", err)
			}
			if len(detail.Lines) != 1 || !strings.Contains(detail.Lines[0].Text, "at most 10000") {
				t.Errorf("without Maximum rows: warnings = %+v, want one that says at most 10000", detail.Lines)
			}
		})
	}
}
