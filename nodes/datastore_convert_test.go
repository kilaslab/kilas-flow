package nodes_test

import (
	"context"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// A row of a CSV file goes into a table as it is, though all its values are text.
func TestADataTableStepConvertsWhatFitsItsColumn(t *testing.T) {
	t.Parallel()
	store := datastoreEngine(t)
	ctx := context.Background()
	table, err := store.Create(ctx, "tenant-a", "stock", []datastore.ColumnInput{
		{Name: "sku", Type: "string"}, {Name: "price", Type: "number"}, {Name: "stock", Type: "integer"}, {Name: "sold", Type: "boolean"},
		{Name: "due", Type: "date"}, {Name: "size", Type: "options", Options: []string{"38", "39"}}, {Name: "cost", Type: "decimal"},
		{Name: "grade", Type: "number", Required: true, Default: 1.0},
	})
	if err != nil {
		t.Fatal(err)
	}
	execute := func(operation string, more, item map[string]any) ([]workflow.Item, error) {
		parameters := datastoreRowParams(table.ID, operation, more)
		output, err := nodes.NewDatastoreExecutor(store).Execute(ctx, datastoreNode(t, parameters, nil), workflow.NodeInput{"main": {{JSON: item}}}, datastoreRequest())
		if err != nil {
			return nil, err
		}
		return output[0], nil
	}

	rows, err := execute("insert", nil, map[string]any{"sku": 812.0, "price": "12500.50", "Stock": " 2 ", "sold": "TRUE", "due": "", "size": 39.0, "cost": ""})
	if err != nil {
		t.Fatal(err)
	}
	row := rows[0].JSON
	for column, want := range map[string]any{"sku": "812", "price": 12500.5, "stock": int64(2), "sold": true, "due": nil, "size": "39", "cost": nil} {
		if row[column] != want {
			t.Errorf("%s = %#v, want %#v", column, row[column], want)
		}
	}

	// What can be read in two ways, or would come back as another value, is refused as before.
	for column, value := range map[string]any{
		"price": "1.500", "stock": "2.5", "sold": "yes", "sku": []any{1.0}, "size": 40.0, "grade": "", "due": "tomorrow",
	} {
		if _, err := execute("insert", nil, map[string]any{"sku": "x", column: value}); err == nil || !strings.Contains(err.Error(), `"`+column+`"`) {
			t.Errorf("%v in %s = %v, want a refusal that names the column", value, column, err)
		}
	}
	for _, value := range []string{"0812", "12345678901234567890"} {
		if _, err := execute("insert", nil, map[string]any{"price": value}); err == nil {
			t.Errorf("%s in a number column was taken, want it refused", value)
		}
	}

	// A condition on such a value finds the row.
	where := func(column, condition string, value any) map[string]any {
		return map[string]any{"filters": datastoreConditions(map[string]any{"keyName": column, "condition": condition, "keyValue": value})}
	}
	for name, test := range map[string]struct {
		filter map[string]any
		found  int
	}{
		"a number as text": {where("stock", "eq", "2"), 1},
		"a text as number": {where("sku", "eq", 812.0), 1},
		"another number":   {where("stock", "gt", "2"), 0},
		"true as text":     {where("sold", "eq", "true"), 1},
	} {
		if got, err := execute("get", test.filter, map[string]any{}); err != nil || len(got) != test.found {
			t.Errorf("%s: %d rows, %v, want %d", name, len(got), err, test.found)
		}
	}
	if _, err := execute("get", where("due", "eq", ""), map[string]any{}); err == nil {
		t.Error("a condition on an empty text in a date column was taken: it would match every row without a date")
	}
	if got, err := execute("upsert", where("stock", "eq", "2"), map[string]any{"price": "7"}); err != nil || len(got) != 1 || got[0].JSON["price"] != 7.0 || got[0].JSON["sku"] != "812" {
		t.Errorf("upsert = %v, %v, want the row with its new price", got, err)
	}

	// The table itself converts nothing, and neither does the REST API, which writes through it.
	if _, err := store.Insert(ctx, "tenant-a", table.ID, map[string]any{"price": "2"}); err == nil {
		t.Error("the table took a text for a number, want it refused")
	}
}
