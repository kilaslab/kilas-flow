package nodes

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/property"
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

// What a model writes, and what it asks for, is in the workflow's zone as in the step.
func TestADataTableToolReadsADateInTheWorkflowsZone(t *testing.T) {
	store := &asked{}
	tool := &datastoreTool{name: "visits", datastoreID: "visits", datastoreName: "Visits", operation: DatastoreOperationGet, store: store, columns: []datastoreToolColumn{{Name: "at", Type: "date"}}}
	tool.request.Workflow.Timezone, tool.request.Execution.TenantID = "Asia/Jakarta", "tenant-a"
	read := func() any {
		if _, err := tool.Invoke(context.Background(), []byte(`{"conditions": [{"columnName": "at", "condition": "gte", "value": "2026-02-01"}]}`)); err != nil {
			t.Fatal(err)
		}
		value := store.query.Filter.Conditions[0].Value
		if at, isTime := value.(time.Time); isTime {
			return at.UTC().Format(time.RFC3339)
		}
		return value
	}
	if got := read(); got != "2026-01-31T17:00:00Z" || !strings.Contains(tool.Definition().Description, "time zone Asia/Jakarta") {
		t.Errorf("the tool asks for %v and says %q", got, tool.Definition().Description)
	}
	write := func() any {
		tool.operation, tool.parameters = DatastoreOperationInsert, map[string]any{"columns": property.WriteMapping(property.Mapping{
			Mode: property.MappingManual, Values: map[string]any{"at": map[string]any{"mode": "expression", "value": "{{ $fromAI('at') }}"}}})}
		if _, err := tool.Invoke(context.Background(), []byte(`{"at": "2026-02-01 08:00"}`)); err != nil {
			t.Fatal(err)
		}
		if at, isTime := store.values["at"].(time.Time); isTime {
			return at.UTC().Format(time.RFC3339)
		}
		return store.values["at"]
	}
	if got := write(); got != "2026-02-01T01:00:00Z" {
		t.Errorf("the tool writes %v", got)
	}

	// One from before hands the table what it got.
	tool.oldDates, tool.operation = true, DatastoreOperationGet
	if got := read(); got != "2026-02-01" || strings.Contains(tool.Definition().Description, "Jakarta") {
		t.Errorf("a tool from before asks for %v and says %q", got, tool.Definition().Description)
	}
	if got := write(); got != "2026-02-01 08:00" {
		t.Errorf("a tool from before writes %v", got)
	}
}

// asked is a store that keeps what it was asked last.
type asked struct {
	DatastoreStore
	query  datastore.RowQuery
	values map[string]any
}

func (store *asked) GetDatastore(context.Context, string, string) (*datastore.Datastore, error) {
	return &datastore.Datastore{ID: "visits", Columns: []datastore.ColumnDef{{Name: "at", Type: datastore.ColumnDate}}}, nil
}

func (store *asked) List(_ context.Context, _, _ string, query datastore.RowQuery) (datastore.RowPage, error) {
	store.query = query
	return datastore.RowPage{}, nil
}

func (store *asked) Insert(_ context.Context, _, _ string, values map[string]any) (datastore.Row, error) {
	store.values = values
	return datastore.Row{}, nil
}
