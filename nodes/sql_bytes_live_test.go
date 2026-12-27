package nodes_test

import (
	"context"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Bytes that are no text arrive whole, and a later step can write them to
// another row. Those that are text stay the text they were.
func TestALiveServersBytesArriveWholeAndCanBeWrittenBack(t *testing.T) {
	for name, live := range liveV2 {
		t.Run(name, func(t *testing.T) {
			resolver := liveCredential(t, live.env, live.credential)
			executor := newV2Executor(t, live.credential)
			query := func(statement string, bound ...any) map[string]any {
				t.Helper()
				output, err := executor.Execute(context.Background(), v2Node(t, live.nodeType, live.credential, map[string]any{
					"operation": "executeQuery", "query": statement, "queryParameters": bound,
				}), workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, engine.Request{Credentials: resolver})
				if err != nil {
					t.Fatalf("%s: %v", statement, err)
				}
				return output[0][0].JSON
			}
			column, bytes, text, again, shown, want := "BYTEA", `'\x89504e47ff'`, `'\x636166c3a9'`, "$1", "encode(data, 'hex')", `\x89504e47ff`
			if live.driver == sqlnode.DriverMySQL {
				column, bytes, text, again, shown, want = "BLOB", `X'89504E47FF'`, `X'636166C3A9'`, "UNHEX(SUBSTR(?, 3))", "LOWER(HEX(data))", "0x89504e47ff"
			}
			query("DROP TABLE IF EXISTS kf_bytes")
			query("CREATE TABLE kf_bytes (id INT PRIMARY KEY, data " + column + ")")
			t.Cleanup(func() { query("DROP TABLE IF EXISTS kf_bytes") })
			query("INSERT INTO kf_bytes VALUES (1, " + bytes + "), (2, " + text + ")")

			read := query("SELECT data FROM kf_bytes WHERE id = 1")["data"]
			if read != want {
				t.Fatalf("the bytes arrived as %q, want %q", read, want)
			}
			if got := query("SELECT data FROM kf_bytes WHERE id = 2")["data"]; got != "café" {
				t.Errorf("bytes that are text arrived as %q, want the text", got)
			}
			query("INSERT INTO kf_bytes VALUES (3, "+again+")", read)
			if got := query("SELECT " + shown + " AS hex FROM kf_bytes WHERE id = 3")["hex"]; got != "89504e47ff" {
				t.Errorf("written back, the bytes are %v", got)
			}
		})
	}
}
