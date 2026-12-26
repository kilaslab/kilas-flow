package datastore

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// A value that one of the databases cannot store, or that no answer can carry,
// is refused where it is written, naming the column.
func TestValuesThatCannotBeStoredAreRefused(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			_, eng := drv.open(t, "")
			ctx := context.Background()
			ds, err := eng.Create(ctx, "tenant-1", "storable", []ColumnInput{
				{Name: "at", Type: "date"}, {Name: "day", Type: "dateOnly"}, {Name: "note", Type: "string"},
			})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			for _, value := range []any{
				"9999-12-31T23:59:59-05:00", "0000-01-01T00:00:00+07:00",
				time.Date(9999, 12, 31, 23, 0, 0, 0, time.FixedZone("", -7200)),
			} {
				if _, err := eng.Insert(ctx, "tenant-1", ds.ID, map[string]any{"at": value}); err == nil || !strings.Contains(err.Error(), `"at"`) {
					t.Errorf("Insert at=%v = %v, want a refusal that names the column", value, err)
				}
			}
			if _, err := eng.Insert(ctx, "tenant-1", ds.ID, map[string]any{"day": "0000-01-01"}); err == nil || internalToTheDatabase(err) {
				t.Errorf("Insert day=0000-01-01 = %v, want a refusal", err)
			}
			for _, value := range []string{"9999-12-31T23:59:59Z", "0001-01-01T00:00:00+07:00"} {
				if _, err := eng.Insert(ctx, "tenant-1", ds.ID, map[string]any{"at": value}); err != nil {
					t.Errorf("Insert at=%s: %v", value, err)
				}
			}
			// The same dates are bounds people filter with, and match as such.
			for cond, value := range map[Condition]string{CondLte: "9999-12-31T23:59:59-05:00", CondGte: "0000-01-01T00:00:00+07:00"} {
				for _, column := range []string{"at", "createdAt"} {
					if got := matching(t, eng, ds.ID, FilterCondition{Column: column, Condition: cond, Value: value}); got != "[1 2]" {
						t.Errorf("%s %s %s = %s, want both rows", column, cond, value, got)
					}
				}
			}

			// SQLite keeps a NUL character; PostgreSQL has no text with one.
			_, err = eng.Insert(ctx, "tenant-1", ds.ID, map[string]any{"note": "a\x00b"})
			if drv.name == "sqlite" && err != nil {
				t.Errorf("Insert with a NUL character: %v", err)
			}
			if drv.name == "postgres" {
				if err == nil || internalToTheDatabase(err) || !strings.Contains(err.Error(), `"note"`) {
					t.Errorf("Insert with a NUL character = %v, want a refusal that names the column", err)
				}
				_, err = eng.List(ctx, "tenant-1", ds.ID, RowQuery{Filter: &Filter{Type: "and", Conditions: []FilterCondition{{Column: "note", Condition: CondEq, Value: "\x00"}}}})
				if err == nil || internalToTheDatabase(err) {
					t.Errorf("a filter with a NUL character = %v, want a refusal", err)
				}
			}

			for _, name := range []string{strings.Repeat("é", 256), "a\x00b"} {
				if _, err := eng.Create(ctx, "tenant-1", name, nil); err == nil || internalToTheDatabase(err) {
					t.Errorf("Create %.5q = %v, want a refusal", name, err)
				}
				if err := eng.RenameDatastore(ctx, "tenant-1", ds.ID, name); err == nil || internalToTheDatabase(err) {
					t.Errorf("RenameDatastore %.5q = %v, want a refusal", name, err)
				}
			}
			if err := eng.RenameDatastore(ctx, "tenant-1", ds.ID, strings.Repeat("é", 255)); err != nil {
				t.Errorf("RenameDatastore to 255 characters: %v", err)
			}
		})
	}
}

// internalToTheDatabase reports an error the driver gave.
func internalToTheDatabase(err error) bool {
	return strings.Contains(err.Error(), "SQLSTATE") || strings.Contains(err.Error(), "SQL logic error")
}

// A table that holds a date past the year 9999 from an earlier version can
// still be listed: the date is given as text.
func TestADateOutOfRangeLeavesTheTableReadable(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			_, eng := drv.open(t, "")
			ctx := context.Background()
			ds, err := eng.Create(ctx, "tenant-1", "old", []ColumnInput{{Name: "at", Type: "date"}})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			late := time.Date(9999, 12, 31, 23, 59, 59, 0, time.FixedZone("", -5*3600)).UTC()
			if err := eng.db.Exec("INSERT INTO "+quoteIdent(eng.dialect(), ds.Table)+" ("+quoteIdent(eng.dialect(), "at")+") VALUES (?)", late).Error; err != nil {
				t.Fatalf("store a late date: %v", err)
			}
			page, err := eng.List(ctx, "tenant-1", ds.ID, RowQuery{})
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			encoded, err := json.Marshal(page.Rows)
			if err != nil || !strings.Contains(string(encoded), "10000-01-01") {
				t.Errorf("rows = %s (%v), want the date as text", encoded, err)
			}
		})
	}
}
