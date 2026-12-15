package datastore

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/fielderr"
)

// typedColumns is one column of every type FEAT-z90r5a adds, plus a
// required string with a default and a required one without.
func typedColumns() []ColumnInput {
	return []ColumnInput{
		{Name: "title", Type: "string", Required: true},
		{Name: "qty", Type: "integer", Default: float64(1)},
		{Name: "price", Type: "decimal"},
		{Name: "due", Type: "dateOnly"},
		{Name: "stage", Type: "options", Options: []string{"todo", "doing", "done"}, Default: "todo", Required: true},
		{Name: "meta", Type: "json"},
	}
}

func TestNewColumnTypesStatementShape(t *testing.T) {
	cols, err := normalizeColumns([]ColumnInput{
		{Name: "qty", Type: "integer", Default: float64(3)},
		{Name: "price", Type: "decimal"},
		{Name: "due", Type: "dateOnly"},
		{Name: "stage", Type: "options", Options: []string{"a", "b"}, Default: "a"},
		{Name: "meta", Type: "json"},
		{Name: "owner", Type: "reference", References: "datastore_x"},
		{Name: "parent", Type: "reference", References: "datastore_x", Required: true},
	})
	if err != nil {
		t.Fatalf("normalizeColumns: %v", err)
	}
	referenced := map[string]string{"owner": "ds_target", "parent": "ds_target"}
	for dialect, want := range map[string][]string{
		"sqlite": {
			"`qty` INTEGER DEFAULT 3", "`price` TEXT", "`due` TEXT", "`stage` TEXT DEFAULT 'a'", "`meta` TEXT",
			"`owner` INTEGER CONSTRAINT `dsfk_abc_5` REFERENCES `ds_target` (`id`) ON DELETE SET NULL",
		},
		"postgres": {
			`"qty" BIGINT DEFAULT 3`, `"price" NUMERIC`, `"due" DATE`, `"stage" TEXT DEFAULT 'a'`, `"meta" TEXT`,
			`"owner" BIGINT CONSTRAINT "dsfk_abc_5" REFERENCES "ds_target" ("id") ON DELETE SET NULL`,
		},
	} {
		statement := createTableStatement(dialect, "", "abc", cols, referenced)
		for _, fragment := range want {
			if !strings.Contains(statement, fragment) {
				t.Errorf("%s DDL lacks %q:\n%s", dialect, fragment, statement)
			}
		}
		// A required reference refuses the delete (NO ACTION), so it
		// carries no ON DELETE clause at all.
		parent := statement[strings.Index(statement, quoteIdent(dialect, "parent")):]
		parent = parent[:strings.Index(parent, "\n")]
		if strings.Contains(parent, "ON DELETE") {
			t.Errorf("%s: a required reference carries an ON DELETE action: %s", dialect, parent)
		}
		// Required is the engine's rule, never NOT NULL.
		if strings.Contains(statement, "NOT NULL DEFAULT 'a'") {
			t.Errorf("%s: a required column was made NOT NULL", dialect)
		}
	}
}

func TestColumnTypeDefinitionsAreRefusedByColumn(t *testing.T) {
	cases := []struct {
		name  string
		in    ColumnInput
		field string
		says  string
	}{
		{"options without values", ColumnInput{Name: "s", Type: "options"}, "columns[0].options", "at least one"},
		{"options repeated", ColumnInput{Name: "s", Type: "options", Options: []string{"a", "a"}}, "columns[0].options", "twice"},
		{"options on a string", ColumnInput{Name: "s", Type: "string", Options: []string{"a"}}, "columns[0].options", "only an options column"},
		{"reference without a target", ColumnInput{Name: "r", Type: "reference"}, "columns[0].references", "needs the id"},
		{"reference with a default", ColumnInput{Name: "r", Type: "reference", References: "x", Default: float64(1)}, "columns[0].default", "cannot have a default"},
		{"default outside the options", ColumnInput{Name: "s", Type: "options", Options: []string{"a"}, Default: "b"}, "columns[0].default", "does not fit"},
		{"fractional integer default", ColumnInput{Name: "n", Type: "integer", Default: 1.5}, "columns[0].default", "does not fit"},
		{"unique json", ColumnInput{Name: "j", Type: "json", Unique: true}, "columns[0].unique", "cannot be unique"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := normalizeColumns([]ColumnInput{tc.in})
			if err == nil {
				t.Fatal("accepted")
			}
			field, message := fieldOf(err)
			if field != tc.field || !strings.Contains(message, tc.says) {
				t.Errorf("got field %q message %q, want field %q saying %q", field, message, tc.field, tc.says)
			}
		})
	}
}

// fieldOf splits a fielderr-shaped refusal into its field and message.
func fieldOf(err error) (string, string) {
	var target *fielderr.Error
	if errors.As(err, &target) {
		return target.Field, target.Message
	}
	return "", err.Error()
}

func TestTypedValuesRoundTrip(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			eng, ds := mustCreateRowStore(t, drv, "typed", typedColumns())
			ctx := context.Background()
			got, err := eng.GetDatastore(ctx, "tenant-1", ds.ID)
			if err != nil {
				t.Fatalf("GetDatastore: %v", err)
			}
			stage := got.Columns[4]
			if !stage.Required || stage.Default != "todo" || !reflect.DeepEqual(stage.Options, []string{"todo", "doing", "done"}) {
				t.Errorf("options column read back as %+v", stage)
			}
			if got.Columns[1].Default != int64(1) {
				t.Errorf("integer default read back as %#v", got.Columns[1].Default)
			}

			row := mustInsertRow(t, eng, ds, map[string]any{
				"title": "a", "price": "0012.50", "due": "2026-12-15",
				"meta": map[string]any{"b": 1.0, "a": []any{"x"}},
			})
			want := map[string]any{
				"title": "a", "qty": int64(1), "price": "12.5", "due": "2026-12-15", "stage": "todo",
				"meta": map[string]any{"a": []any{"x"}, "b": 1.0},
			}
			for name, value := range want {
				if !reflect.DeepEqual(row[name], value) {
					t.Errorf("%s = %#v (%T), want %#v", name, row[name], row[name], value)
				}
			}
			read, err := eng.Get(ctx, "tenant-1", ds.ID, row["id"].(int64))
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			for name, value := range want {
				if !reflect.DeepEqual(read[name], value) {
					t.Errorf("read %s = %#v (%T), want %#v", name, read[name], read[name], value)
				}
			}
		})
	}
}

func TestTypedValuesAreRefusedNamingTheColumn(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			eng, ds := mustCreateRowStore(t, drv, "typedbad", typedColumns())
			ctx := context.Background()
			for name, values := range map[string]map[string]any{
				"qty":   {"title": "a", "qty": 1.5},
				"price": {"title": "a", "price": "1e400"},
				"due":   {"title": "a", "due": "2026-02-30"},
				"stage": {"title": "a", "stage": "later"},
			} {
				_, err := eng.Insert(ctx, "tenant-1", ds.ID, values)
				if err == nil || !strings.Contains(err.Error(), `"`+name+`"`) {
					t.Errorf("%s: err = %v, want a refusal naming the column", name, err)
				}
			}
			_, err := eng.Insert(ctx, "tenant-1", ds.ID, map[string]any{"qty": 2.0})
			var required *RequiredValueError
			if !errors.As(err, &required) || required.Column != "title" {
				t.Errorf("missing required: err = %v, want RequiredValueError for title", err)
			}
			_, err = eng.Insert(ctx, "tenant-1", ds.ID, map[string]any{"title": "a", "stage": nil})
			if !errors.As(err, &required) || required.Column != "stage" {
				t.Errorf("explicit null in a required column with a default: err = %v", err)
			}
			mustInsertRow(t, eng, ds, map[string]any{"title": "keep"})
			_, err = eng.Update(ctx, "tenant-1", ds.ID, &Filter{Type: "and", Conditions: []FilterCondition{{Column: "title", Condition: CondEq, Value: "keep"}}},
				map[string]any{"title": nil}, false)
			if !errors.As(err, &required) {
				t.Errorf("update to null: err = %v, want RequiredValueError", err)
			}
			// A batch names the row as well as the column.
			_, err = eng.InsertAll(ctx, "tenant-1", ds.ID, []map[string]any{{"title": "ok"}, {"qty": 1.0}})
			var batch *BatchRowError
			if !errors.As(err, &batch) || batch.Index != 1 || !errors.As(err, &required) {
				t.Errorf("batch: err = %v, want row 1's RequiredValueError", err)
			}
		})
	}
}

func TestDecimalComparesAndSortsAsANumber(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			eng, ds := mustCreateRowStore(t, drv, "decimals", []ColumnInput{{Name: "price", Type: "decimal"}, {Name: "meta", Type: "json"}})
			ctx := context.Background()
			for _, price := range []string{"9", "10", "2.5", "100.01"} {
				mustInsertRow(t, eng, ds, map[string]any{"price": price})
			}
			page, err := eng.List(ctx, "tenant-1", ds.ID, RowQuery{
				Filter: &Filter{Type: "and", Conditions: []FilterCondition{{Column: "price", Condition: CondGt, Value: "9.5"}}},
				Sort:   []SortKey{{Column: "price", Desc: true}}, Limit: 1,
			})
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			if len(page.Rows) != 1 || page.Rows[0]["price"] != "100.01" || page.NextCursor == "" {
				t.Fatalf("first page = %v (cursor %q)", page.Rows, page.NextCursor)
			}
			next, err := eng.List(ctx, "tenant-1", ds.ID, RowQuery{
				Filter: &Filter{Type: "and", Conditions: []FilterCondition{{Column: "price", Condition: CondGt, Value: "9.5"}}},
				Sort:   []SortKey{{Column: "price", Desc: true}}, Limit: 5, Cursor: page.NextCursor,
			})
			if err != nil {
				t.Fatalf("List page 2: %v", err)
			}
			if len(next.Rows) != 1 || next.Rows[0]["price"] != "10" {
				t.Errorf("second page = %v, want only 10", next.Rows)
			}
			if _, err := eng.List(ctx, "tenant-1", ds.ID, RowQuery{
				Filter: &Filter{Type: "and", Conditions: []FilterCondition{{Column: "meta", Condition: CondGt, Value: "x"}}},
			}); err == nil || !strings.Contains(err.Error(), "json column") {
				t.Errorf("json gt: err = %v", err)
			}
			if _, err := eng.List(ctx, "tenant-1", ds.ID, RowQuery{Sort: []SortKey{{Column: "meta"}}}); err == nil || !strings.Contains(err.Error(), "cannot be sorted") {
				t.Errorf("json sort: err = %v", err)
			}
		})
	}
}

func TestReferenceColumns(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			eng, parent := mustCreateRowStore(t, drv, "customers", []ColumnInput{{Name: "name", Type: "string"}})
			ctx := context.Background()
			child, err := eng.Create(ctx, "tenant-1", "orders", []ColumnInput{
				{Name: "customer", Type: "reference", References: parent.ID},
				{Name: "owner", Type: "reference", References: parent.ID, Required: true},
			})
			if err != nil {
				t.Fatalf("Create child: %v", err)
			}
			trackPhysical(t, eng.db, child.Table)
			ann := mustInsertRow(t, eng, parent, map[string]any{"name": "ann"})
			bob := mustInsertRow(t, eng, parent, map[string]any{"name": "bob"})
			annID, bobID := ann["id"].(int64), bob["id"].(int64)

			_, err = eng.Insert(ctx, "tenant-1", child.ID, map[string]any{"customer": float64(annID + 100), "owner": float64(bobID)})
			var refErr *ReferenceError
			if !errors.As(err, &refErr) || refErr.Column != "customer" || refErr.Value != annID+100 || refErr.Table != "customers" {
				t.Fatalf("dangling reference: err = %v", err)
			}
			_, err = eng.InsertAll(ctx, "tenant-1", child.ID, []map[string]any{
				{"customer": float64(annID), "owner": float64(bobID)},
				{"customer": float64(annID), "owner": float64(999)},
			})
			var batch *BatchRowError
			if !errors.As(err, &batch) || batch.Index != 1 || !errors.As(err, &refErr) || refErr.Column != "owner" {
				t.Fatalf("batch dangling reference: err = %v", err)
			}
			row := mustInsertRow(t, eng, child, map[string]any{"customer": float64(annID), "owner": float64(bobID)})
			if row["customer"] != annID {
				t.Errorf("reference read back as %#v", row["customer"])
			}

			// An optional reference is emptied when its row goes.
			byName := func(name string) *Filter {
				return &Filter{Type: "and", Conditions: []FilterCondition{{Column: "name", Condition: CondEq, Value: name}}}
			}
			if _, err := eng.Delete(ctx, "tenant-1", parent.ID, byName("ann"), false); err != nil {
				t.Fatalf("delete ann: %v", err)
			}
			after, err := eng.Get(ctx, "tenant-1", child.ID, row["id"].(int64))
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			if after["customer"] != nil || after["owner"] != bobID {
				t.Errorf("after deleting ann: %v, want customer emptied and owner kept", after)
			}
			// A required one refuses it, and names the column.
			_, err = eng.Delete(ctx, "tenant-1", parent.ID, byName("bob"), false)
			var held *ReferencedRowError
			if !errors.As(err, &held) || len(held.Referrers) != 1 || !strings.Contains(held.Referrers[0], "owner") {
				t.Fatalf("delete bob: err = %v, want ReferencedRowError naming owner", err)
			}
			if _, err := eng.Clear(ctx, "tenant-1", parent.ID); !errors.As(err, &held) {
				t.Errorf("clear: err = %v, want ReferencedRowError", err)
			}
			// The referenced table cannot be dropped while referenced.
			var pinned *ReferencedTableError
			if err := eng.Drop(ctx, "tenant-1", parent.ID); !errors.As(err, &pinned) || len(pinned.Referrers) != 2 {
				t.Fatalf("drop parent: err = %v, want ReferencedTableError naming both columns", err)
			}
			// Another tenant's table is unknown, not reachable.
			if _, err := eng.Create(ctx, "tenant-2", "stolen", []ColumnInput{{Name: "c", Type: "reference", References: parent.ID}}); err == nil ||
				!strings.Contains(err.Error(), "does not have") {
				t.Errorf("cross-tenant reference: err = %v", err)
			}
			// A purge drops tables that reference each other.
			result, err := eng.PurgeTenant(ctx, "tenant-1")
			if err != nil {
				t.Fatalf("PurgeTenant: %v", err)
			}
			if result.Datastores != 2 {
				t.Errorf("purged %d datastores, want 2", result.Datastores)
			}
		})
	}
}

func TestSelfReferenceAndAddColumnConstraints(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			eng, ds := mustCreateRowStore(t, drv, "tree", []ColumnInput{{Name: "name", Type: "string"}})
			ctx := context.Background()
			if err := eng.AddColumn(ctx, "tenant-1", ds.ID, ColumnInput{Name: "parent", Type: "reference", References: ds.ID}); err != nil {
				t.Fatalf("AddColumn self reference: %v", err)
			}
			root := mustInsertRow(t, eng, ds, map[string]any{"name": "root"})
			leaf := mustInsertRow(t, eng, ds, map[string]any{"name": "leaf", "parent": float64(root["id"].(int64))})
			if leaf["parent"] != root["id"] {
				t.Errorf("self reference read back as %#v", leaf["parent"])
			}

			err := eng.AddColumn(ctx, "tenant-1", ds.ID, ColumnInput{Name: "owner", Type: "string", Required: true})
			if err == nil || !strings.Contains(err.Error(), "already holds 2 rows") {
				t.Fatalf("required without default on a filled table: err = %v", err)
			}
			if err := eng.AddColumn(ctx, "tenant-1", ds.ID, ColumnInput{Name: "owner", Type: "string", Required: true, Default: "ops"}); err != nil {
				t.Fatalf("required with default: %v", err)
			}
			got, err := eng.Get(ctx, "tenant-1", ds.ID, root["id"].(int64))
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			if got["owner"] != "ops" {
				t.Errorf("default did not backfill an existing row: %v", got)
			}
			// Renaming a sibling keeps every constraint.
			if err := eng.RenameColumn(ctx, "tenant-1", ds.ID, "owner", "team"); err != nil {
				t.Fatalf("RenameColumn: %v", err)
			}
			def, err := eng.GetDatastore(ctx, "tenant-1", ds.ID)
			if err != nil {
				t.Fatalf("GetDatastore: %v", err)
			}
			team := def.Columns[2]
			if team.Name != "team" || !team.Required || team.Default != "ops" {
				t.Errorf("renamed column lost its constraints: %+v", team)
			}
			// A table that references only itself drops.
			if err := eng.Drop(ctx, "tenant-1", ds.ID); err != nil {
				t.Errorf("Drop self-referencing table: %v", err)
			}
		})
	}
}

func TestUpsertByIDChecksRequiredOnInsert(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			eng, ds := mustCreateRowStore(t, drv, "upreq", []ColumnInput{
				{Name: "title", Type: "string", Required: true},
				{Name: "note", Type: "string"},
			})
			ctx := context.Background()
			_, err := eng.UpsertByID(ctx, "tenant-1", ds.ID, 7, map[string]any{"note": "x"}, false)
			var required *RequiredValueError
			if !errors.As(err, &required) || required.Column != "title" {
				t.Fatalf("UpsertByID insert without required: err = %v", err)
			}
			count, err := eng.countRows(ctx, ds.Table)
			if err != nil {
				t.Fatalf("countRows: %v", err)
			}
			if count != 0 {
				t.Errorf("refused upsert left %d rows", count)
			}
			if _, err := eng.UpsertByID(ctx, "tenant-1", ds.ID, 7, map[string]any{"title": "t"}, false); err != nil {
				t.Fatalf("UpsertByID insert: %v", err)
			}
			// An update of the same row needs no value for title.
			if _, err := eng.UpsertByID(ctx, "tenant-1", ds.ID, 7, map[string]any{"note": "y"}, false); err != nil {
				t.Errorf("UpsertByID update: %v", err)
			}
		})
	}
}

func TestIncrementAnIntegerColumn(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			eng, ds := mustCreateRowStore(t, drv, "counters", []ColumnInput{
				{Name: "name", Type: "string"}, {Name: "hits", Type: "integer"}, {Name: "price", Type: "decimal"},
			})
			ctx := context.Background()
			mustInsertRow(t, eng, ds, map[string]any{"name": "a"})
			filter := &Filter{Type: "and", Conditions: []FilterCondition{{Column: "name", Condition: CondEq, Value: "a"}}}
			for range 3 {
				if _, err := eng.Increment(ctx, "tenant-1", ds.ID, filter, "hits", 2); err != nil {
					t.Fatalf("Increment: %v", err)
				}
			}
			result, err := eng.Increment(ctx, "tenant-1", ds.ID, filter, "hits", -1)
			if err != nil {
				t.Fatalf("Increment: %v", err)
			}
			if got := result.Rows[0]["hits"]; got != int64(5) {
				t.Errorf("hits = %#v, want int64 5", got)
			}
			if _, err := eng.Increment(ctx, "tenant-1", ds.ID, filter, "hits", 0.5); err == nil {
				t.Error("a fractional delta reached an integer counter")
			}
			if _, err := eng.Increment(ctx, "tenant-1", ds.ID, filter, "price", 1); err == nil || !strings.Contains(err.Error(), "number or integer") {
				t.Errorf("decimal increment: err = %v", err)
			}
		})
	}
}

// Every integer, not only a JSON number, must lie in the range a JSON reader
// keeps exactly: the CSV and JSON imports and a node's expressions hand the
// engine Go integers, and a read hands each one back as a JSON number.
func TestIntegerColumnRefusesGoIntegersPastTheExactRange(t *testing.T) {
	col := ColumnDef{Name: "qty", Type: ColumnInteger}
	for _, value := range []any{int64(maxSafeInteger + 1), int64(-maxSafeInteger - 1), uint64(maxSafeInteger + 1), int64(1) << 62} {
		if bound, err := coerceColumnValue(col, value); err == nil || !strings.Contains(err.Error(), "exact range") {
			t.Errorf("coerce %T(%v) = %v, %v; want the exact-range refusal", value, value, bound, err)
		}
	}
	for _, value := range []any{int64(maxSafeInteger), int64(-maxSafeInteger), uint64(maxSafeInteger), 7} {
		if _, err := coerceColumnValue(col, value); err != nil {
			t.Errorf("coerce %T(%v): %v", value, value, err)
		}
	}
	// A reference is a row id, not a counted value, and keeps its own rule.
	if _, err := coerceColumnValue(ColumnDef{Name: "r", Type: ColumnReference}, int64(maxSafeInteger+1)); err != nil {
		t.Errorf("reference id past 2^53: %v", err)
	}
}

// A text default is spelt into DDL. PostgreSQL reads a backslash in a plain
// literal as an escape when standard_conforming_strings is off, so text that
// holds one is written as an escape string meaning the same text either way;
// SQLite never escapes and keeps the plain literal.
func TestTextDefaultLiteralSurvivesBackslashes(t *testing.T) {
	text := `a\'); DROP TABLE x; --`
	if got, want := defaultLiteral("postgres", text), `E'a\\''); DROP TABLE x; --'`; got != want {
		t.Errorf("postgres literal = %s, want %s", got, want)
	}
	if got, want := defaultLiteral("sqlite", text), `'a\''); DROP TABLE x; --'`; got != want {
		t.Errorf("sqlite literal = %s, want %s", got, want)
	}
	if got, want := defaultLiteral("postgres", "it's"), `'it''s'`; got != want {
		t.Errorf("postgres literal without a backslash = %s, want %s", got, want)
	}
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			eng, ds := mustCreateRowStore(t, drv, "defaults", []ColumnInput{{Name: "note", Type: "string", Default: text}, {Name: "n", Type: "integer"}})
			row := mustInsertRow(t, eng, ds, map[string]any{"n": float64(1)})
			if row["note"] != text {
				t.Errorf("defaulted cell = %#v, want %#v", row["note"], text)
			}
		})
	}
}

// like and ilike compile to LIKE, which PostgreSQL refuses on BIGINT,
// NUMERIC and DATE columns as a server error. The new types stored that way
// refuse a pattern by name on both drivers; options and json are text and
// keep it.
func TestPatternConditionsOnTypedColumns(t *testing.T) {
	cols, err := normalizeColumns([]ColumnInput{
		{Name: "qty", Type: "integer"}, {Name: "price", Type: "decimal"}, {Name: "due", Type: "dateOnly"},
		{Name: "owner", Type: "reference", References: "datastore_x"},
		{Name: "stage", Type: "options", Options: []string{"todo"}}, {Name: "meta", Type: "json"},
	})
	if err != nil {
		t.Fatalf("normalizeColumns: %v", err)
	}
	for _, dialect := range []string{"sqlite", "postgres"} {
		for _, cond := range []Condition{CondLike, CondILike} {
			for _, column := range []string{"qty", "price", "due", "owner"} {
				filter := &Filter{Type: "and", Conditions: []FilterCondition{{Column: column, Condition: cond, Value: "1%"}}}
				if _, _, err := buildFilterClause(dialect, cols, filter); err == nil || !strings.Contains(err.Error(), `"`+column+`"`) {
					t.Errorf("%s %s on %s: err = %v, want a refusal naming the column", dialect, cond, column, err)
				}
			}
			for _, column := range []string{"stage", "meta"} {
				filter := &Filter{Type: "and", Conditions: []FilterCondition{{Column: column, Condition: cond, Value: "%o%"}}}
				if _, _, err := buildFilterClause(dialect, cols, filter); err != nil {
					t.Errorf("%s %s on %s: %v", dialect, cond, column, err)
				}
			}
		}
	}
}

// NaN and the infinities bind on both drivers (SQLite turns NaN into NULL),
// but no JSON encoder can write them, so one stored infinity broke every
// listing of its table. CSV import could store one.
func TestNonFiniteNumbersAreRefused(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			eng, ds := mustCreateRowStore(t, drv, "finite", []ColumnInput{{Name: "score", Type: "number"}})
			ctx := context.Background()
			for _, value := range []any{math.Inf(1), math.Inf(-1), math.NaN(), float32(math.Inf(1))} {
				if _, err := eng.Insert(ctx, "tenant-1", ds.ID, map[string]any{"score": value}); err == nil || !strings.Contains(err.Error(), `"score"`) {
					t.Errorf("Insert(%v) err = %v, want a refusal naming the column", value, err)
				}
			}
			if _, err := eng.Insert(ctx, "tenant-1", ds.ID, map[string]any{"score": 2.5}); err != nil {
				t.Fatalf("Insert(2.5) = %v", err)
			}
			if _, err := eng.Update(ctx, "tenant-1", ds.ID, nil, map[string]any{"score": math.Inf(1)}, false); err == nil {
				t.Errorf("Update to +Inf succeeded")
			}
			page, err := eng.List(ctx, "tenant-1", ds.ID, RowQuery{})
			if err != nil || len(page.Rows) != 1 || page.Rows[0]["score"] != 2.5 {
				t.Fatalf("List = %+v, %v; want the one finite row", page.Rows, err)
			}
			if _, err := json.Marshal(page.Rows); err != nil {
				t.Errorf("rows do not encode as JSON: %v", err)
			}
		})
	}
}
