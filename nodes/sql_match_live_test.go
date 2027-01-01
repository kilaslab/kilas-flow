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

// A test of its own, because the tables of the other live tests have neither a key that the
// database counts up nor a unique column that may be empty.
func TestALiveWriteChangesOnlyTheRowThatItsItemNames(t *testing.T) {
	const start = "1 a@x A; 2  B; 3 <nil> C; "
	expression := func(template string) any { return map[string]any{"mode": "expression", "value": template} }
	type write struct {
		operation, match, mode string
		values                 map[string]any
		item                   map[string]any
		old                    bool
		holds, fails, warns    string
	}
	id := map[string]any{"id": expression("{{ $json.id }}"), "name": "new"}
	cases := map[string]write{
		// The editor has a serial id as a column that the database fills.
		"update by a serial id":           {"update", "id", "autoMapInputData", nil, map[string]any{"id": 1, "name": "new"}, false, "1 a@x new; 2  B; 3 <nil> C; ", "", ""},
		"update by a serial id, by hand":  {"update", "id", "defineBelow", id, map[string]any{"id": 2}, false, "1 a@x A; 2  new; 3 <nil> C; ", "", ""},
		"upsert by a serial id":           {"upsert", "id", "autoMapInputData", nil, map[string]any{"id": 1, "name": "new"}, false, "1 a@x new; 2  B; 3 <nil> C; ", "", ""},
		"upsert by a serial id, by hand":  {"upsert", "id", "defineBelow", id, map[string]any{"id": 9}, false, start + "9 <nil> new; ", "", ""},
		"upsert by a serial id, old step": {"upsert", "id", "autoMapInputData", nil, map[string]any{"id": 1, "name": "new"}, true, start + "4 <nil> new; ", "", "Rows were added and none updated"},
		"upsert without a serial id":      {"upsert", "id", "defineBelow", id, map[string]any{}, false, start + "4 <nil> new; ", "", ""},
		"upsert with an empty serial id":  {"upsert", "id", "autoMapInputData", nil, map[string]any{"id": "", "name": "new"}, false, start + "4 <nil> new; ", "", ""},

		"upsert by a unique column":       {"upsert", "email", "autoMapInputData", nil, map[string]any{"email": "a@x", "name": "new"}, false, "1 a@x new; 2  B; 3 <nil> C; ", "", ""},
		"upsert by null":                  {"upsert", "email", "autoMapInputData", nil, map[string]any{"email": nil, "name": "new"}, false, start, "no value for it", ""},
		"upsert by a column left out":     {"upsert", "email", "autoMapInputData", nil, map[string]any{"name": "new"}, false, start, "no value for it", ""},
		"upsert by an empty text":         {"upsert", "email", "autoMapInputData", nil, map[string]any{"email": " ", "name": "new"}, false, start, "no value for it", ""},
		"upsert by an empty expression":   {"upsert", "email", "defineBelow", map[string]any{"email": expression("{{ $json.email || '' }}"), "name": "new"}, map[string]any{}, false, start, "no value for it", ""},
		"upsert by a typed empty text":    {"upsert", "email", "defineBelow", map[string]any{"email": "", "name": "new"}, map[string]any{}, false, "1 a@x A; 2  new; 3 <nil> C; ", "", ""},
		"update by an empty text":         {"update", "email", "autoMapInputData", nil, map[string]any{"email": "", "name": "new"}, false, start, "no row is changed", ""},
		"update by null changes no row":   {"update", "email", "autoMapInputData", nil, map[string]any{"email": nil, "name": "new"}, false, start, "", ""},
		"upsert by a column without one":  {"upsert", "name", "autoMapInputData", nil, map[string]any{"email": "z@x", "name": "A"}, false, start, "unique", ""},
		"delete by an empty text":         {"deleteTable", "equals", "", nil, map[string]any{"email": ""}, false, start, "no row is touched", ""},
		"delete all but an empty text":    {"deleteTable", "notEquals", "", nil, map[string]any{"email": ""}, false, start, "no row is touched", ""},
		"delete from an empty text on":    {"deleteTable", "gte", "", nil, map[string]any{"email": ""}, false, start, "no row is touched", ""},
		"delete all but null, as SQL has": {"deleteTable", "notEquals", "", nil, map[string]any{}, false, start, "", ""},
		"delete by a value":               {"deleteTable", "equals", "", nil, map[string]any{"email": "a@x"}, false, "2  B; 3 <nil> C; ", "", ""},
	}
	for name, live := range liveV2 {
		t.Run(name, func(t *testing.T) {
			resolver := liveCredential(t, live.env, live.credential)
			executor := newV2Executor(t, live.credential)
			var said string
			run := func(parameters map[string]any, item map[string]any, old bool) ([]workflow.Item, error) {
				said = ""
				ir := v2Node(t, live.nodeType, live.credential, parameters)
				ir.Settings = map[string]any{workflow.OldResultsSetting: old}
				output, err := executor.Execute(context.Background(), ir, workflow.NodeInput{"main": {{JSON: item}}},
					engine.Request{Credentials: resolver, Events: func(event engine.NodeEvent) {
						var detail engine.ConsoleDetail
						if event.Name == engine.ConsoleEventName && json.Unmarshal(event.Detail, &detail) == nil {
							for _, line := range detail.Lines {
								said += line.Text
							}
						}
					}})
				if err != nil {
					return nil, err
				}
				return output[0], nil
			}
			query := func(statement string) []workflow.Item {
				t.Helper()
				items, err := run(map[string]any{"operation": "executeQuery", "query": statement}, map[string]any{}, true)
				if err != nil {
					t.Fatalf("%s: %v", statement, err)
				}
				return items
			}
			if name == "mysql" {
				cases["upsert by a column without one, old step"] = write{"upsert", "name", "autoMapInputData", nil, map[string]any{"email": "z@x", "name": "A"}, true, start + "4 z@x A; ", "", "no unique index on them: name"}
				defer delete(cases, "upsert by a column without one, old step")
			}
			schema := []any{map[string]any{"id": "id", "readOnly": true, "canBeUsedToMatch": true}, map[string]any{"id": "email"}, map[string]any{"id": "name"}}
			for title, test := range cases {
				query("DROP TABLE IF EXISTS kf_match")
				query("CREATE TABLE kf_match (id " + live.serial + ", email VARCHAR(64) UNIQUE, name VARCHAR(64))")
				query("INSERT INTO kf_match (email, name) VALUES ('a@x', 'A'), ('', 'B'), (NULL, 'C')")
				parameters := map[string]any{"operation": test.operation, "table": "kf_match"}
				if test.operation == "deleteTable" {
					parameters["where"] = []any{map[string]any{"field": "email", "operator": test.match, "value": expression("{{ $json.email }}")}}
				} else {
					parameters["columns"] = map[string]any{"mappingMode": test.mode, "value": test.values, "matchingColumns": []any{test.match}, "schema": schema}
				}
				_, err := run(parameters, test.item, test.old)
				if test.fails == "" && err != nil || test.fails != "" && (err == nil || !strings.Contains(err.Error(), test.fails)) {
					t.Errorf("%s: error = %v, want %q", title, err, test.fails)
				}
				if !strings.Contains(said, test.warns) || test.warns == "" && said != "" {
					t.Errorf("%s: the run says %q, want %q", title, said, test.warns)
				}
				got := ""
				for _, row := range query("SELECT id, email, name FROM kf_match ORDER BY id") {
					got += fmt.Sprint(row.JSON["id"], " ", row.JSON["email"], " ", row.JSON["name"], "; ")
				}
				if got != test.holds {
					t.Errorf("%s: the table holds %q, want %q", title, got, test.holds)
				}
			}
			query("DROP TABLE IF EXISTS kf_match")
		})
	}
}
