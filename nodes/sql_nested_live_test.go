package nodes_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/sqlbuild"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// rowsText runs a step of PostgreSQL's on the items and answers its items as JSON.
func rowsText(t *testing.T, settings, parameters map[string]any, items ...map[string]any) string {
	t.Helper()
	live := liveV2["postgres"]
	ir := v2Node(t, live.nodeType, live.credential, parameters)
	ir.Settings = settings
	input := make([]workflow.Item, 0, len(items))
	for _, item := range items {
		input = append(input, workflow.Item{JSON: item})
	}
	output, err := newV2Executor(t, live.credential).Execute(context.Background(), ir, workflow.NodeInput{"main": input},
		engine.Request{Credentials: liveCredential(t, live.env, live.credential)})
	if err != nil {
		t.Fatalf("Execute(%v) error = %v", parameters, err)
	}
	rows := make([]any, 0, len(output[0]))
	for _, item := range output[0] {
		rows = append(rows, item.JSON)
	}
	text, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

// What is in a json or an array column can be read as it is, whatever operation
// gives the row and however the statements are sent. A step from before keeps text.
func TestJSONAndArrayColumnsComeOutAsObjectsAndLists(t *testing.T) {
	old := map[string]any{workflow.OldResultsSetting: true}
	query := func(sql string) { rowsText(t, nil, map[string]any{"operation": "executeQuery", "query": sql}) }
	query("DROP TABLE IF EXISTS kf_nested")
	query(`CREATE TABLE kf_nested (id int PRIMARY KEY, meta jsonb, raw json, labels text[], big bigint[], grid int[], note text)`)
	t.Cleanup(func() { query("DROP TABLE IF EXISTS kf_nested") })

	row := map[string]any{
		"id": float64(1), "meta": map[string]any{"name": "Ada", "ref": int64(9007199254740993)}, "raw": []any{float64(1), "two"},
		"labels": []any{"a,b", `say "hi"`, nil, ""}, "big": []any{"9007199254740993"}, "grid": []any{[]any{float64(1), float64(2)}, []any{float64(3), nil}},
		"note": []any{"x", float64(1)},
	}
	const read = `[{"big":["9007199254740993"],"grid":[[1,2],[3,null]],"id":1,"labels":["a,b","say \"hi\"",null,""],"meta":{"name":"Ada","ref":9007199254740993},"note":"[\"x\",1]","raw":[1,"two"]}]`
	const before = `[{"big":"{9007199254740993}","grid":"{{1,2},{3,NULL}}","id":1,"labels":"{\"a,b\",\"say \\\"hi\\\"\",NULL,\"\"}","meta":"{\"ref\": 9007199254740993, \"name\": \"Ada\"}","note":"[\"x\",1]","raw":"[1,\"two\"]"}]`
	schema := defaultSchema(sqlbuild.Postgres)
	columns := map[string]any{"mappingMode": "autoMapInputData", "matchingColumns": []any{"id"}}
	for _, batching := range []string{"single", "independently", "transaction"} {
		options := map[string]any{"queryBatching": batching}
		for _, parameters := range []map[string]any{
			{"operation": "insert", "schema": schema, "table": "kf_nested", "columns": columns},
			{"operation": "update", "schema": schema, "table": "kf_nested", "columns": columns},
			{"operation": "upsert", "schema": schema, "table": "kf_nested", "columns": columns},
			{"operation": "select", "schema": schema, "table": "kf_nested", "returnAll": true},
			{"operation": "executeQuery", "query": "SELECT * FROM kf_nested"},
			{"operation": "executeQuery", "query": "UPDATE kf_nested SET id = id RETURNING *"},
		} {
			parameters["options"] = options
			if got := rowsText(t, nil, parameters, row); got != read {
				t.Errorf("%s, %v:\n got %s\nwant %s", batching, parameters["operation"], got, read)
			}
			if parameters["operation"] == "insert" {
				continue
			}
			if got := rowsText(t, old, parameters, row); got != before {
				t.Errorf("%s, %v of a step from before:\n got %s\nwant %s", batching, parameters["operation"], got, before)
			}
		}
		query("DELETE FROM kf_nested")
	}

	// What comes out goes back in, also through another step's text column.
	rowsText(t, nil, map[string]any{"operation": "insert", "schema": schema, "table": "kf_nested", "columns": columns}, row)
	got := rowsText(t, nil, map[string]any{"operation": "executeQuery", "options": map[string]any{"largeNumbersOutput": "numbers"},
		"query": "SELECT big, NULL::jsonb AS missing, NULL::text[] AS none, '{}'::text[] AS empty, '{}'::jsonb AS object, '[1.5]'::jsonb AS list, ARRAY[1.50, 2]::numeric[] AS prices, meta FROM kf_nested"})
	if want := `[{"big":[9007199254740992],"empty":[],"list":[1.5],"meta":{"name":"Ada","ref":9007199254740993},"missing":null,"none":null,"object":{},"prices":[1.5,2]}]`; got != want {
		t.Errorf("with large numbers as numbers:\n got %s\nwant %s", got, want)
	}
}

// MySQL's driver takes text alone. An object or a list is JSON for it, but a list
// that a query names may be meant for an IN, which would find nothing.
func TestMySQLTakesAnObjectAsJSON(t *testing.T) {
	statement, err := nodes.BuildSQLStatementForTest(sqlbuild.MySQL, map[string]any{
		"operation": "executeQuery", "query": "INSERT INTO t VALUES (?, ?)", "queryParameters": []any{float64(1), map[string]any{"a": []any{float64(1)}}},
	})
	if err != nil || statement.Parameters[1] != `{"a":[1]}` || statement.Parameters[0] != float64(1) {
		t.Errorf("parameters = %#v, %v, want the object as JSON", statement.Parameters, err)
	}
	statement, err = nodes.BuildSQLStatementForTest(sqlbuild.MySQL, map[string]any{
		"operation": "insert", "table": "t", "columns": map[string]any{"mappingMode": "defineBelow", "value": map[string]any{"v": []any{"a"}}},
	})
	if err != nil || len(statement.Parameters) != 1 || statement.Parameters[0] != `["a"]` {
		t.Errorf("parameters = %#v, %v, want the list as JSON", statement.Parameters, err)
	}
	_, err = nodes.BuildSQLStatementForTest(sqlbuild.MySQL, map[string]any{
		"operation": "executeQuery", "query": "SELECT * FROM t WHERE id IN (?)", "queryParameters": []any{[]any{float64(1), float64(2)}},
	})
	if err == nil || !strings.Contains(err.Error(), "query parameter 1 is a list") {
		t.Errorf("error = %v, want the list named", err)
	}
}
