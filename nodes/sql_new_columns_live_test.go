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

// A step keeps the columns that its table had when the step was last opened. A field for
// a column that came later was left out, and the run said nothing.
func TestAWriteReachesTheColumnsThatItsTableGotLater(t *testing.T) {
	for name, live := range liveV2 {
		t.Run(name, func(t *testing.T) {
			resolver := liveCredential(t, live.env, live.credential)
			executor := newV2Executor(t, live.credential)
			var said []string
			run := func(parameters map[string]any, items ...map[string]any) (workflow.NodeOutput, error) {
				t.Helper()
				said = nil
				input := make([]workflow.Item, 0, len(items))
				for _, item := range items {
					input = append(input, workflow.Item{JSON: item})
				}
				return executor.Execute(context.Background(), v2Node(t, live.nodeType, live.credential, parameters), workflow.NodeInput{"main": input},
					engine.Request{Credentials: resolver, Events: func(event engine.NodeEvent) {
						var detail engine.ConsoleDetail
						if event.Name == engine.ConsoleEventName && json.Unmarshal(event.Detail, &detail) == nil {
							for _, line := range detail.Lines {
								said = append(said, line.Text)
							}
						}
					}})
			}
			query := func(statement string) []workflow.Item {
				t.Helper()
				output, err := run(map[string]any{"operation": "executeQuery", "query": statement}, map[string]any{})
				if err != nil {
					t.Fatalf("%s: %v", statement, err)
				}
				return output[0]
			}
			query("DROP TABLE IF EXISTS kf_later")
			t.Cleanup(func() { query("DROP TABLE IF EXISTS kf_later") })
			query("CREATE TABLE kf_later (id INT PRIMARY KEY, tier " + live.text + ")")
			kept := []any{map[string]any{"id": "id", "canBeUsedToMatch": true}, map[string]any{"id": "tier"}}
			query("ALTER TABLE kf_later ADD COLUMN phone " + live.text)
			query("ALTER TABLE kf_later ADD COLUMN twice INT GENERATED ALWAYS AS (id * 2) STORED")

			write := func(operation, mode string, values map[string]any, items ...map[string]any) {
				t.Helper()
				parameters := map[string]any{"operation": operation, "table": "kf_later", "columns": map[string]any{
					"mappingMode": mode, "value": values, "matchingColumns": []any{"id"}, "schema": kept}}
				if name == "postgres" {
					parameters["schema"] = "public"
				}
				if _, err := run(parameters, items...); err != nil {
					t.Fatalf("%s, %s: %v", operation, mode, err)
				}
				if len(kept) != 2 {
					t.Error("the step's own list was changed")
				}
			}
			warned := func(want string) {
				t.Helper()
				if got := strings.Join(said, "|"); got != want {
					t.Errorf("the run says %q, want %q", got, want)
				}
			}
			holds := func(want string) {
				t.Helper()
				got := ""
				for _, row := range query("SELECT id, tier, phone FROM kf_later ORDER BY id") {
					got += fmt.Sprint(row.JSON["id"], " ", row.JSON["tier"], " ", row.JSON["phone"], "; ")
				}
				if got != want {
					t.Errorf("the table holds %q, want %q", got, want)
				}
			}

			write("insert", "autoMapInputData", nil, map[string]any{"id": 1.0, "tier": "a"})
			warned("")
			// A column that the database fills stays its own, and what is in no column is named.
			write("insert", "autoMapInputData", nil, map[string]any{"id": 2.0, "tier": "b"}, map[string]any{"id": 3.0, "tier": "c", "phone": "0813", "twice": 1.0, "source": "form"})
			warned("Not saved, because the table has no column with this name: source")
			holds("1 a <nil>; 2 b <nil>; 3 c 0813; ")
			write("update", "autoMapInputData", nil, map[string]any{"id": 1.0, "phone": "0811"})
			write("upsert", "autoMapInputData", nil, map[string]any{"id": 2.0, "tier": "b2", "phone": "0812"}, map[string]any{"id": 4.0, "tier": "d", "phone": "0814"})
			holds("1 a 0811; 2 b2 0812; 3 c 0813; 4 d 0814; ")
			// Mapped by hand, as a step is that was made without opening the editor.
			write("insert", "defineBelow", map[string]any{"id": 5.0, "tier": "e", "phone": map[string]any{"mode": "expression", "value": "{{ $json.tel }}"}, "fone": "x"}, map[string]any{"tel": "0815"})
			warned("Not saved, because the table has no column with this name: fone")
			holds("1 a 0811; 2 b2 0812; 3 c 0813; 4 d 0814; 5 e 0815; ")
		})
	}
}
