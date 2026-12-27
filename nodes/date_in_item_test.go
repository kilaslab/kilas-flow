package nodes_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

var inJakarta = engine.Request{Workflow: expression.WorkflowContext{Timezone: "Asia/Jakarta"}, Execution: engine.ExecutionContext{TenantID: "tenant-a"}}

// dateInAnItem is what an Edit Fields step in JSON mode puts out for
// {{ {at: $json.day.toDateTime()} }}: an item that holds a date.
func dateInAnItem(t *testing.T) []workflow.Item {
	t.Helper()
	output, err := flowExecutor(t, "core.set").Execute(context.Background(), flowNode(t, "kilasflow.set", map[string]any{
		"mode": "raw", "jsonOutput": expr(`{{ {at: '2026-02-01T00:30'.toDateTime()} }}`),
	}), workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, inJakarta)
	if err != nil || len(output) != 1 || len(output[0]) != 1 {
		t.Fatalf("Set = %v, %v", output, err)
	}
	return output[0]
}

const dateAsText = "2026-02-01T00:30:00.000+07:00"

// A step that writes an item's fields into a text writes a date in it as the
// date alone. It carried the quotation marks of its JSON.
func TestADateInAnItemIsWrittenWithoutQuotes(t *testing.T) {
	t.Parallel()
	items := dateInAnItem(t)
	for name, step := range map[string]struct {
		nodeType, executorID, field, want string
		parameters                        map[string]any
	}{
		"XML": {nodes.XMLNodeType, nodes.XMLExecutorID, "data",
			"<?xml version=\"1.0\" encoding=\"UTF-8\" standalone=\"yes\"?>\n<at>" + dateAsText + "</at>", map[string]any{"mode": "jsonToxml"}},
		"HTML table": {nodes.HTMLNodeType, nodes.HTMLExecutorID, "table",
			"<table><thead><tr><th>at</th></tr></thead><tbody><tr><td>" + dateAsText + "</td></tr></tbody></table>", map[string]any{"operation": "convertToHtmlTable"}},
		"Summarize": {nodes.SummarizeNodeType, nodes.SummarizeExecutorID, "concatenated_at", dateAsText,
			map[string]any{"fieldsToSummarize": map[string]any{"values": []any{map[string]any{"aggregation": "concatenate", "field": "at"}}}}},
	} {
		output, err := flowExecutor(t, step.executorID).Execute(context.Background(), flowNode(t, step.nodeType, step.parameters),
			workflow.NodeInput{"main": items}, inJakarta)
		if err != nil {
			t.Errorf("%s: %v", name, err)
		} else if got := output[0][0].JSON[step.field]; got != step.want {
			t.Errorf("%s = %q, want %q", name, got, step.want)
		}
	}
	store := binaryStore(t)
	converted := runConvert(t, store, map[string]any{"operation": "csv"}, items...)
	if file := string(readFile(t, store, converted[0].Binary["data"])); file != "at\n"+dateAsText+"\n" {
		t.Errorf("CSV = %q", file)
	}
}

// A date in a query or header object is its text. The query parameter was
// empty, so a service answered as if nothing had been asked for.
func TestHTTPRequestSendsADateInAJSONQueryAndHeaders(t *testing.T) {
	t.Parallel()
	upstream := newRequestRecorder(t)
	ir := httpNode(map[string]any{
		"method": "GET", "url": upstream.server.URL, "sendQuery": true, "specifyQuery": nodes.HTTPSpecifyJSON,
		"jsonQuery":   expr(`{{ {from: $json.at, days: [$json.at]} }}`),
		"sendHeaders": true, "specifyHeaders": nodes.HTTPSpecifyJSON, "jsonHeaders": expr(`{{ {"X-From": $json.at} }}`),
	})
	if _, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), ir, workflow.NodeInput{"main": dateInAnItem(t)}, inJakarta); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	sent := upstream.sent()[0]
	if sent.query.Get("from") != dateAsText || sent.query.Get("days[0]") != dateAsText || sent.header.Get("X-From") != dateAsText {
		t.Errorf("query = %v, X-From = %q", sent.query, sent.header.Get("X-From"))
	}
}

// Automatic mapping saves the date an item holds, in a column of any type that
// can take it.
func TestADataTableTakesTheDateInAnItem(t *testing.T) {
	t.Parallel()
	store := datastoreEngine(t)
	for column, want := range map[datastore.ColumnType]string{
		datastore.ColumnDate: "2026-01-31T17:30:00Z", datastore.ColumnDateOnly: "2026-02-01", datastore.ColumnString: dateAsText,
	} {
		definition, err := store.Create(context.Background(), "tenant-a", string(column), []datastore.ColumnInput{{Name: "at", Type: string(column)}})
		if err != nil {
			t.Fatal(err)
		}
		ir := datastoreNode(t, datastoreRowParams(definition.ID, "insert", nil), nil)
		output, err := nodes.NewDatastoreExecutor(store).Execute(context.Background(), ir, workflow.NodeInput{"main": dateInAnItem(t)}, inJakarta)
		if err != nil {
			t.Errorf("%s: %v", column, err)
			continue
		}
		if got, ok := output[0][0].JSON["at"].(time.Time); ok {
			output[0][0].JSON["at"] = got.UTC().Format("2006-01-02T15:04:05Z07:00")
		}
		if got := output[0][0].JSON["at"]; got != want {
			t.Errorf("%s column = %v, want %s", column, got, want)
		}
	}
}

// {{ [$now] }} is how the parameters of a statement are written.
func TestASQLiteParameterTakesADate(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "shop.db")
	executor := nodes.NewDatabaseExecutor(sqlnode.DriverSQLite, "sqlite", unconfinedSQLite(), sqlnode.DefaultCeiling())
	ir := databaseNode(t, nodes.SQLiteNodeType, "sqlite", "cred-db", map[string]any{
		"operation": "query", "statement": "SELECT ? AS made, ? AS live",
		"parameters": expr(`{{ ['2026-02-01T00:30'.toDateTime(), $json.at] }}`),
	})
	request := inJakarta
	request.Credentials = sqliteCredential(path)
	output, err := executor.Execute(context.Background(), ir, workflow.NodeInput{"main": dateInAnItem(t)}, request)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if row := output[0][0].JSON; row["made"] != dateAsText || row["live"] != dateAsText {
		t.Errorf("row = %v, want %s twice", row, dateAsText)
	}
}
