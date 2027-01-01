package nodes_test

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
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
			var fromModel, settings map[string]any
			ctx := context.Background()
			run := func(parameters map[string]any, items ...map[string]any) (workflow.NodeOutput, error) {
				t.Helper()
				said = nil
				input := make([]workflow.Item, 0, len(items))
				for _, item := range items {
					input = append(input, workflow.Item{JSON: item})
				}
				ir := v2Node(t, live.nodeType, live.credential, parameters)
				ir.Settings = settings
				return executor.Execute(ctx, ir, workflow.NodeInput{"main": input},
					engine.Request{Credentials: resolver, FromAIArguments: fromModel, Events: func(event engine.NodeEvent) {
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

			// Each case has a table of its own, because the columns are remembered for a while.
			tables := 0
			later := func(added string, change func(parameters map[string]any, table string), values map[string]any, item map[string]any) (map[string]any, string) {
				t.Helper()
				tables++
				table := fmt.Sprintf("kf_later_%d", tables)
				query("DROP TABLE IF EXISTS " + table)
				t.Cleanup(func() { query("DROP TABLE IF EXISTS " + table) })
				query("CREATE TABLE " + table + " (id INT PRIMARY KEY, tier " + live.text + ")")
				query("ALTER TABLE " + table + " ADD COLUMN " + added)
				columns := map[string]any{"mappingMode": "autoMapInputData", "matchingColumns": []any{"id"}, "schema": kept}
				if values != nil {
					columns["mappingMode"], columns["value"] = "defineBelow", values
				}
				parameters := map[string]any{"operation": "insert", "table": table, "columns": columns}
				if name == "postgres" {
					parameters["schema"] = "public"
				}
				if change != nil {
					change(parameters, table)
				}
				if _, err := run(parameters, item); err != nil {
					t.Fatalf("%s: %v", added, err)
				}
				words := strings.Join(said, "|")
				return query("SELECT * FROM " + table)[0].JSON, words
			}
			phone := map[string]any{"id": 1.0, "phone": "0811"}
			if row, words := later("phone "+live.text, func(parameters map[string]any, _ string) { delete(parameters, "schema") }, nil, phone); row["phone"] != "0811" || words != "" {
				t.Errorf("without a schema: %v %q", row, words)
			}
			if row, words := later("phone "+live.text, func(parameters map[string]any, table string) {
				parameters["table"] = map[string]any{"mode": "expression", "value": "{{ '" + table + "' }}"}
			}, map[string]any{"id": 1.0, "phone": "0811", "fone": "x"}, map[string]any{}); row["phone"] != "0811" || !strings.HasSuffix(words, "this name: fone") {
				t.Errorf("with the table as an expression: %v %q", row, words)
			}
			fromModel = map[string]any{"tel": "0811"}
			row, words := later("phone "+live.text, nil, phone, map[string]any{"sessionId": "s"})
			if fromModel = nil; row["phone"] != "0811" || words != "" {
				t.Errorf("as an agent's tool: %v %q", row, words)
			}
			created := map[string]any{"id": 1.0, "created_at": "2001-02-03 04:05:06"}
			if row, words := later("created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP", nil, nil, created); !strings.HasPrefix(fmt.Sprint(row["created_at"]), "2001-02-03") || words != "" {
				t.Errorf("a column with a default: %v %q", row, words)
			}
			if name == "mysql" {
				// A list that has such a column as one that the database fills, as lists had it.
				asBefore := func(parameters map[string]any, _ string) {
					columns := parameters["columns"].(map[string]any)
					columns["schema"] = append(slices.Clone(kept), map[string]any{"id": "created_at", "readOnly": true})
				}
				if row, words := later("created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP", asBefore, nil, created); !strings.HasPrefix(fmt.Sprint(row["created_at"]), "2001-02-03") || words != "" {
					t.Errorf("a column with a default in an old list: %v %q", row, words)
				}
				if row, words := later("created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP", asBefore, created, map[string]any{}); !strings.HasPrefix(fmt.Sprint(row["created_at"]), "2001-02-03") || words != "" {
					t.Errorf("a column with a default in an old list, mapped by hand: %v %q", row, words)
				}
				// One that the database works out is its own, whatever the list says.
				if row, words := later("created_at INT GENERATED ALWAYS AS (id * 2) STORED", asBefore, nil, created); fmt.Sprint(row["created_at"]) != "2" || words != "" {
					t.Errorf("a computed column in an old list: %v %q", row, words)
				}
				settings = map[string]any{workflow.OldResultsSetting: true}
				row, words := later("created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP", asBefore, nil, created)
				if settings = nil; strings.HasPrefix(fmt.Sprint(row["created_at"]), "2001-02-03") || !strings.HasSuffix(words, "mapping once: created_at") {
					t.Errorf("in a step from before 0.2.0: %v %q", row, words)
				}
			}
			document := "JSONB"
			if name == "mysql" {
				document = "JSON"
			}
			doc := map[string]any{"x": []any{1.0}}
			row, words = later("doc "+document, nil, nil, map[string]any{"id": 1.0, "doc": doc})
			if text, isText := row["doc"].(string); isText && name == "mysql" {
				// MariaDB has no JSON type of its own.
				var stored any
				_ = json.Unmarshal([]byte(text), &stored)
				row = map[string]any{"doc": stored}
			}
			if !reflect.DeepEqual(row["doc"], doc) || words != "" {
				t.Errorf("a JSON column: %v %q", row, words)
			}

			// A step without a list, as one made over the API, writes what it names, an id
			// that the database would have counted up as well.
			serial := "id SERIAL PRIMARY KEY"
			if name == "mysql" {
				serial = "id INT AUTO_INCREMENT PRIMARY KEY"
			}
			for _, mode := range []string{"autoMapInputData", "defineBelow"} {
				query("DROP TABLE IF EXISTS kf_later_counted")
				t.Cleanup(func() { query("DROP TABLE IF EXISTS kf_later_counted") })
				query("CREATE TABLE kf_later_counted (" + serial + ", tier " + live.text + ")")
				for index, operation := range []string{"insert", "upsert", "update"} {
					row := map[string]any{"id": 77.0, "tier": operation}
					if operation == "upsert" {
						row["id"] = 78.0
					}
					parameters := map[string]any{"operation": operation, "table": "kf_later_counted",
						"columns": map[string]any{"mappingMode": mode, "value": row, "matchingColumns": []any{"id"}}}
					if _, err := run(parameters, row); err != nil {
						t.Fatalf("%s without a list, %s: %v", operation, mode, err)
					}
					warned("")
					got := ""
					for _, row := range query("SELECT id, tier FROM kf_later_counted ORDER BY id") {
						got += fmt.Sprint(row.JSON["id"], " ", row.JSON["tier"], "; ")
					}
					if want := []string{"77 insert; ", "77 insert; 78 upsert; ", "77 update; 78 upsert; "}[index]; got != want {
						t.Errorf("%s without a list, %s: the table holds %q, want %q", operation, mode, got, want)
					}
				}
			}

			// What a transaction sees of a table is for nobody else to know.
			if name != "postgres" {
				return
			}
			credential, err := resolver.ResolveCredential(ctx, "cred")
			if err != nil {
				t.Fatal(err)
			}
			shared, err := sqlnode.Begin(ctx, sqlnode.DriverPostgres, credential.Fields, liveGuard(t, live.env), "")
			if err != nil {
				t.Fatal(err)
			}
			query("DROP TABLE IF EXISTS kf_later_undone")
			t.Cleanup(func() { query("DROP TABLE IF EXISTS kf_later_undone") })
			query("CREATE TABLE kf_later_undone (id INT PRIMARY KEY, tier TEXT)")
			undone := map[string]any{"operation": "insert", "schema": "public", "table": "kf_later_undone",
				"columns": map[string]any{"mappingMode": "autoMapInputData", "schema": kept}}
			ctx = shared.Context(ctx)
			query("ALTER TABLE kf_later_undone ADD COLUMN phone TEXT")
			if _, err := run(undone, phone); err != nil || len(said) > 0 {
				t.Errorf("in the transaction: %v %q", err, said)
			}
			if got := query("SELECT phone FROM kf_later_undone")[0].JSON["phone"]; got != "0811" {
				t.Errorf("the transaction holds %v", got)
			}
			ctx = context.Background()
			shared.Rollback()
			if _, err := run(undone, phone); err != nil {
				t.Errorf("after the transaction was undone: %v", err)
			}
			warned("Not saved, because the table has no column with this name: phone")
		})
	}
}
