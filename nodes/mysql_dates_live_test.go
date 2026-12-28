package nodes_test

import (
	"context"
	"fmt"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// What a Select reads goes back as it was: MySQL refuses the text of a date in UTC, so every
// Update, Insert or Insert or update of a row with a date failed.
func TestALiveMySQLTakesBackTheDatesThatItGave(t *testing.T) {
	for name, env := range map[string]string{"mysql": "KILASFLOW_TEST_MYSQL_DSN", "mariadb": "KILASFLOW_TEST_MARIADB_DSN"} {
		t.Run(name, func(t *testing.T) {
			resolver := liveCredential(t, env, "mysql")
			executor := nodes.NewMySQLV2Executor(liveGuard(t, env), sqlnode.DefaultCeiling())
			try := func(parameters map[string]any, items ...workflow.Item) ([]workflow.Item, error) {
				if len(items) == 0 {
					items = []workflow.Item{{JSON: map[string]any{}}}
				}
				if parameters["query"] == nil {
					parameters["table"] = map[string]any{"__rl": true, "mode": "name", "value": "kf_dates"}
				}
				output, err := executor.Execute(context.Background(), v2Node(t, nodes.MySQLNodeType, "mysql", parameters),
					workflow.NodeInput{"main": items}, engine.Request{Credentials: resolver})
				if err != nil {
					return nil, err
				}
				return output[0], nil
			}
			run := func(parameters map[string]any, items ...workflow.Item) []workflow.Item {
				t.Helper()
				output, err := try(parameters, items...)
				if err != nil {
					t.Fatal(err)
				}
				return output
			}
			query := func(statement string) []workflow.Item {
				t.Helper()
				return run(map[string]any{"operation": "executeQuery", "query": statement})
			}
			// As the server's own text, which no driver has read as a date.
			stored := func() []workflow.Item {
				t.Helper()
				return query("SELECT id, CAST(due AS CHAR) AS due, CAST(paid AS CHAR) AS paid, CAST(exact AS CHAR) AS exact, CAST(seen AS CHAR) AS seen, note FROM kf_dates ORDER BY id")
			}
			columns := func(match ...any) map[string]any {
				return map[string]any{"mappingMode": "autoMapInputData", "matchingColumns": match}
			}

			query("DROP TABLE IF EXISTS kf_dates")
			query("CREATE TABLE kf_dates (id INT PRIMARY KEY, due DATE, paid DATETIME, exact DATETIME(6), seen TIMESTAMP(3) NULL, note VARCHAR(40))")
			t.Cleanup(func() { query("DROP TABLE IF EXISTS kf_dates") })
			query("INSERT INTO kf_dates VALUES " +
				"(1, '2026-12-28', '2026-12-28 07:30:00', '2026-12-28 07:30:00.123456', '2026-12-28 07:30:00.120', '2026-12-28T00:00:00Z'), " +
				"(2, '2026-01-01', '2025-12-31 23:59:59', '2025-12-31 23:59:59.999999', '2025-12-31 23:59:59.999', '2026-01-01'), " +
				"(3, NULL, NULL, NULL, NULL, NULL)")
			before := stored()
			rows := run(map[string]any{"operation": "select", "returnAll": true})
			if len(rows) != 3 || rows[0].JSON["paid"] != "2026-12-28T07:30:00Z" {
				t.Fatalf("read %+v", rows)
			}

			for operation, prepare := range map[string]string{
				"update": "UPDATE kf_dates SET due = '1999-09-09', paid = '1999-09-09', exact = '1999-09-09', seen = '1999-09-09', note = ''",
				"upsert": "UPDATE kf_dates SET due = '1999-09-09', paid = '1999-09-09', exact = '1999-09-09', seen = '1999-09-09', note = ''",
				"insert": "DELETE FROM kf_dates",
			} {
				query(prepare)
				run(map[string]any{"operation": operation, "columns": columns("id")}, rows...)
				if after := stored(); !reflect.DeepEqual(after, before) {
					t.Errorf("%s: %+v, want %+v", operation, after, before)
				}
			}
			for _, column := range []string{"due", "paid", "exact", "seen"} {
				query("UPDATE kf_dates SET note = ''")
				run(map[string]any{"operation": "update", "columns": columns(column)},
					workflow.Item{JSON: map[string]any{column: rows[0].JSON[column], "note": "found"}})
				if found := query("SELECT id FROM kf_dates WHERE note = 'found'"); len(found) != 1 || found[0].JSON["id"] == nil {
					t.Errorf("matched by %s: %+v", column, found)
				}
			}

			// A DATE gets the day that the date says, not the day that it is in UTC then.
			jakarta := map[string]any{"mode": "expression", "value": "{{ DateTime.fromISO('2027-03-01T00:00:00', {zone: 'Asia/Jakarta'}) }}"}
			run(map[string]any{"operation": "insert", "columns": map[string]any{"mappingMode": "defineBelow", "value": map[string]any{"id": 9.0, "due": jakarta}}})
			if found := run(map[string]any{"operation": "select", "returnAll": true, "where": []any{
				map[string]any{"field": "due", "operator": "equals", "value": jakarta},
			}}); len(found) != 1 || found[0].JSON["due"] != "2027-03-01T00:00:00Z" {
				t.Errorf("1 March in Jakarta: %+v", found)
			}

			// At night in Jakarta, the rows of today are before now and not before today.
			query("INSERT INTO kf_dates (id, due) VALUES (10, '2027-03-02'), (11, '2027-03-03')")
			for moment, want := range map[string]string{"00:00:00": " 9", "05:30:00": " 9 10"} {
				found := run(map[string]any{"operation": "select", "returnAll": true, "where": []any{
					map[string]any{"field": "due", "operator": "gt", "value": "2027-01-01"},
					map[string]any{"field": "due", "operator": "lt", "value": map[string]any{"mode": "expression", "value": "{{ DateTime.fromISO('2027-03-02T" + moment + "', {zone: 'Asia/Jakarta'}) }}"}},
				}})
				ids := ""
				for _, row := range found {
					ids += fmt.Sprint(" ", row.JSON["id"])
				}
				if ids != want {
					t.Errorf("before %s on 2 March:%s, want%s", moment, ids, want)
				}
			}
			query("DELETE FROM kf_dates WHERE id IN (10, 11)")

			for _, wrong := range []string{"2026-02-30T00:00:00Z", "0001-01-01T00:00:00Z", "2026-12-28T24:00:00Z", "2026-12-28T00:00Z"} {
				for _, column := range []string{"due", "paid"} {
					if _, err := try(map[string]any{"operation": "insert", "columns": columns()},
						workflow.Item{JSON: map[string]any{"id": 10.0, column: wrong}}); err == nil || !strings.Contains(err.Error(), "Incorrect date") {
						t.Errorf("%s into %s: %v, want MySQL to refuse it", wrong, column, err)
						query("DELETE FROM kf_dates WHERE id = 10")
					}
				}
			}
			if _, err := try(map[string]any{"operation": "insert", "columns": columns()},
				workflow.Item{JSON: map[string]any{"id": 10.0, "due": "2026-12-28T22:30:00Z"}}); err == nil {
				t.Error("22:30 UTC was stored as a day")
			}
		})
	}
}

// The step asks for the columns before it writes a date. A server that does not answer is
// waited for once, as long as the step says.
func TestADateWaitsOnceForAMySQLThatDoesNotAnswer(t *testing.T) {
	t.Parallel()
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	host, port, _ := net.SplitHostPort(silent.Addr().String())
	executor := nodes.NewMySQLV2Executor(sqlnode.Guard{Policy: safehttp.Policy{AllowPrivateNetworks: true}}, sqlnode.DefaultCeiling())
	node := v2Node(t, nodes.MySQLNodeType, "mysql", map[string]any{
		"operation": "insert", "table": map[string]any{"__rl": true, "mode": "name", "value": "invoices"},
		"columns": map[string]any{"mappingMode": "autoMapInputData"}, "options": map[string]any{"connectionTimeout": 1.0},
	})
	began := time.Now()
	_, err = executor.Execute(context.Background(), node, workflow.NodeInput{"main": {{JSON: map[string]any{"due": "2026-12-28T00:00:00Z"}}}},
		engine.Request{Credentials: &stubCredentials{credential: engine.Credential{ID: "cred-db", Type: "mysql", Fields: map[string]string{
			"host": host, "port": port, "database": "d", "user": "u", "password": "p", "sslMode": "false",
		}}}})
	if took := time.Since(began); err == nil || !strings.Contains(err.Error(), "connection failed") || took > 1800*time.Millisecond {
		t.Errorf("after %s: %v, want one wait of a second", took, err)
	}
}
