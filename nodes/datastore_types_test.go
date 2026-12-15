package nodes

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/datastore"
)

// The column types of FEAT-z90r5a reach the node: the mapper types each one
// in its own vocabulary, a table renders with its constraints, and the tool
// tells the model each column's shape.
func TestDatastoreNodeKnowsTheNewColumnTypes(t *testing.T) {
	for wire, want := range map[string]string{
		"integer": "number", "reference": "number", "decimal": "string", "dateOnly": "string",
		"options": "options", "json": "object", "datetime": "dateTime",
	} {
		if got := datastoreMapperType(wire); got != want {
			t.Errorf("mapper type of %s = %q, want %q", wire, got, want)
		}
	}

	column := datastore.ColumnDef{Name: "stage", Type: datastore.ColumnOptions, Required: true, Default: "todo", Options: []string{"todo", "done"}}
	want := map[string]any{"name": "stage", "type": "options", "required": true, "default": "todo", "options": []any{"todo", "done"}}
	if got := datastoreColumnJSON(column); !reflect.DeepEqual(got, want) {
		t.Errorf("column JSON = %#v, want %#v", got, want)
	}
	if got := datastoreColumnJSON(datastore.ColumnDef{Name: "title", Type: datastore.ColumnString}); len(got) != 2 {
		t.Errorf("a plain column renders extra fields: %#v", got)
	}

	columns := datastoreToolColumns([]any{
		datastoreColumnJSON(column),
		datastoreColumnJSON(datastore.ColumnDef{Name: "price", Type: datastore.ColumnDecimal}),
		datastoreColumnJSON(datastore.ColumnDef{Name: "meta", Type: datastore.ColumnJSON}),
	})
	tool := &datastoreTool{name: "orders", datastoreName: "Orders", columns: columns, operation: DatastoreOperationGet}
	description := tool.Definition().Description
	for _, fragment := range []string{"stage (options: todo | done, required)", `price (decimal, as text such as "12.50")`, "meta (json)"} {
		if !strings.Contains(description, fragment) {
			t.Errorf("description %q lacks %q", description, fragment)
		}
	}
	if got := tool.sortableNames(); !reflect.DeepEqual(got, []string{"stage", "price"}) {
		t.Errorf("sortable columns = %v, want json left out", got)
	}

	// A file column is metadata the model reads and never writes or sorts.
	if got := datastoreMapperType("file"); got != "string" {
		t.Errorf("mapper type of file = %q, want string", got)
	}
	fileTool := &datastoreTool{name: "docs", datastoreName: "Docs", operation: DatastoreOperationGet,
		columns: datastoreToolColumns([]any{datastoreColumnJSON(datastore.ColumnDef{Name: "title", Type: datastore.ColumnString}),
			datastoreColumnJSON(datastore.ColumnDef{Name: "scan", Type: datastore.ColumnFile})})}
	if description := fileTool.Definition().Description; !strings.Contains(description, "scan (file, read-only metadata") || !strings.Contains(description, "isEmpty or isNotEmpty") {
		t.Errorf("description %q does not say the file column is read-only metadata", description)
	}
	if got := fileTool.sortableNames(); !reflect.DeepEqual(got, []string{"title"}) {
		t.Errorf("sortable columns = %v, want the file column left out", got)
	}
}
