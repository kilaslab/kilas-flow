package nodes_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// At 00:30 in Jakarta a `new Date()` is still yesterday in UTC, and a DATE column got that
// day. Everywhere else the date is the text that it was.
func TestALiveDateColumnGetsTheWorkflowsDay(t *testing.T) {
	for name, live := range liveV2 {
		t.Run(name, func(t *testing.T) {
			resolver := liveCredential(t, live.env, live.credential)
			executor := newV2Executor(t, live.credential)
			var settings map[string]any
			run := func(parameters map[string]any) ([]workflow.Item, error) {
				if parameters["query"] == nil {
					parameters["table"] = "kf_js_date"
					if name == "postgres" {
						parameters["schema"] = "public"
					}
				}
				ir := v2Node(t, live.nodeType, live.credential, parameters)
				ir.Settings = settings
				output, err := executor.Execute(context.Background(), ir, workflow.NodeInput{"main": {{JSON: map[string]any{}}}},
					engine.Request{Credentials: resolver, Workflow: expression.WorkflowContext{Timezone: "Asia/Jakarta"}})
				if err != nil {
					return nil, err
				}
				return output[0], nil
			}
			query := func(statement string) []workflow.Item {
				t.Helper()
				rows, err := run(map[string]any{"operation": "executeQuery", "query": statement})
				if err != nil {
					t.Fatalf("%s: %v", statement, err)
				}
				return rows
			}
			query("DROP TABLE IF EXISTS kf_js_date")
			t.Cleanup(func() { query("DROP TABLE IF EXISTS kf_js_date") })
			query("CREATE TABLE kf_js_date (id INT PRIMARY KEY, due DATE, seen TIMESTAMP NULL, note " + live.text + ")")
			char := map[string]string{"postgres": "TEXT", "mysql": "CHAR"}[name]
			holds := func(id int) string {
				t.Helper()
				row := query(fmt.Sprintf("SELECT CAST(due AS %s) AS due, CAST(seen AS %s) AS seen, note FROM kf_js_date WHERE id = %d", char, char, id))[0].JSON
				return fmt.Sprint(row["due"], " | ", row["seen"], " | ", row["note"])
			}

			const night = "new Date('2026-12-31T17:30:00Z')"
			values := map[string]any{"id": 1.0, "due": asExpression("{{ " + night + " }}"), "seen": asExpression("{{ " + night + " }}"), "note": asExpression("{{ " + night + " }}")}
			insert := func(values map[string]any) error {
				_, err := run(map[string]any{"operation": "insert", "columns": map[string]any{"mappingMode": "defineBelow", "value": values}})
				return err
			}
			if err := insert(values); err != nil {
				t.Fatal(err)
			}
			if got := holds(1); got != "2027-01-01 | 2026-12-31 17:30:00 | 2026-12-31T17:30:00.000Z" {
				t.Errorf("1 January in Jakarta is stored as %s", got)
			}
			if err := insert(map[string]any{"id": 2.0, "due": "2026-12-31"}); err != nil {
				t.Fatal(err)
			}
			for operator, want := range map[string]string{"equals": " 1", "lt": " 2"} {
				if operator == "equals" && name == "mysql" {
					// Compared with a moment there, a day is its midnight.
					want = ""
				}
				if operator == "lt" && name == "mysql" {
					want = " 1 2"
				}
				rows, err := run(map[string]any{"operation": "select", "returnAll": true, "where": []any{
					map[string]any{"field": "due", "operator": operator, "value": asExpression("{{ " + night + " }}")}}})
				ids := ""
				for _, row := range rows {
					if row.JSON["id"] != nil {
						ids += fmt.Sprint(" ", row.JSON["id"])
					}
				}
				if err != nil || ids != want {
					t.Errorf("due %s: rows%s, %v, want%s", operator, ids, err, want)
				}
			}
			// In a list that the step sends as it is, a date has no column.
			if rows, err := run(map[string]any{"operation": "executeQuery", "query": "SELECT CAST(" + map[string]string{"postgres": "$1", "mysql": "?"}[name] + " AS " + char + ") AS sent",
				"queryParameters": asExpression("{{ [" + night + "] }}")}); err != nil || rows[0].JSON["sent"] != "2026-12-31T17:30:00.000Z" {
				t.Errorf("as a parameter: %v %v", rows, err)
			}

			settings = map[string]any{workflow.OldResultsSetting: true}
			values["id"] = 3.0
			err := insert(values)
			settings = nil
			if name == "mysql" {
				if err == nil || !strings.Contains(err.Error(), "Incorrect date") {
					t.Errorf("a saved step: %v, want MySQL to refuse it as before", err)
				}
			} else if got := holds(3); err != nil || got != "2026-12-31 | 2026-12-31 17:30:00 | 2026-12-31T17:30:00.000Z" {
				t.Errorf("a saved step stored %s, %v", got, err)
			}

			// MariaDB takes no offset, and the same moment as a date was stored.
			for index, moment := range []string{"{{ $json.at ?? '2027-01-01T05:30:00.250+07:00' }}", "{{ DateTime.fromISO('2027-01-01T05:30:00.250').toISO() }}"} {
				if err := insert(map[string]any{"id": float64(10 + index), "seen": asExpression(moment), "note": asExpression(moment)}); err != nil {
					t.Fatalf("%s: %v", moment, err)
				}
				want := map[string]string{"postgres": "<nil> | 2027-01-01 05:30:00.25 | ", "mysql": "<nil> | 2026-12-31 22:30:00 | "}[name] + "2027-01-01T05:30:00.250+07:00"
				if got := holds(10 + index); got != want {
					t.Errorf("%s is stored as %s, want %s", moment, got, want)
				}
			}
		})
	}
}
