package datastore

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
)

// InsertAll lands a batch whole or not at all: a clash on its third row
// leaves none of the first two behind, and the error names the row.
func TestInsertAllIsAllOrNothing(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			_, eng := drv.open(t, "")
			ctx := context.Background()
			ds, err := eng.Create(ctx, "tenant-1", "people", []ColumnInput{
				{Name: "email", Type: "string", Unique: true},
				{Name: "score", Type: "number"},
			})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			if _, err := eng.Insert(ctx, "tenant-1", ds.ID, map[string]any{"email": "held@example.com", "score": 1.0}); err != nil {
				t.Fatalf("Insert: %v", err)
			}

			_, err = eng.InsertAll(ctx, "tenant-1", ds.ID, []map[string]any{
				{"email": "a@example.com", "score": 2.0},
				{"email": "b@example.com", "score": 3.0},
				{"email": "held@example.com", "score": 4.0},
			})
			var rowErr *BatchRowError
			if !errors.As(err, &rowErr) || rowErr.Index != 2 {
				t.Fatalf("InsertAll with a clash on row 3 = %v, want a BatchRowError at index 2", err)
			}
			var violation *UniqueViolationError
			if !errors.As(err, &violation) || violation.Column != "email" {
				t.Errorf("InsertAll error = %v, want it to carry the unique violation on email", err)
			}
			page, err := eng.List(ctx, "tenant-1", ds.ID, RowQuery{ReturnAll: true})
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			if len(page.Rows) != 1 {
				t.Fatalf("rows after the refused batch = %d, want only the 1 held before it", len(page.Rows))
			}

			written, err := eng.InsertAll(ctx, "tenant-1", ds.ID, []map[string]any{
				{"email": "a@example.com", "score": 2.0},
				{"email": "b@example.com", "score": 3.0},
			})
			if err != nil || written != 2 {
				t.Fatalf("InsertAll clean batch = %d, %v, want 2 rows written", written, err)
			}
			page, err = eng.List(ctx, "tenant-1", ds.ID, RowQuery{ReturnAll: true})
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			if len(page.Rows) != 3 {
				t.Errorf("rows after the clean batch = %d, want 3", len(page.Rows))
			}
		})
	}
}

// A batch that would cross the row ceiling is refused before any row is
// written, even when the first rows would still have fit.
func TestInsertAllChecksTheRowCeilingForTheWholeBatch(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			_, eng := drv.open(t, "")
			ctx := context.Background()
			if err := eng.SetLimits(Limits{
				MaxDatastoresPerTenant: 10,
				MaxColumnsPerDatastore: 10,
				MaxRowsPerDatastore:    3,
				MaxValueBytes:          1 << 20,
			}); err != nil {
				t.Fatalf("SetLimits: %v", err)
			}
			ds, err := eng.Create(ctx, "tenant-1", "capped", []ColumnInput{{Name: "n", Type: "number"}})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			if _, err := eng.Insert(ctx, "tenant-1", ds.ID, map[string]any{"n": 1.0}); err != nil {
				t.Fatalf("Insert: %v", err)
			}
			_, err = eng.InsertAll(ctx, "tenant-1", ds.ID, []map[string]any{{"n": 2.0}, {"n": 3.0}, {"n": 4.0}})
			if err == nil || !strings.Contains(err.Error(), "maximum 3") {
				t.Fatalf("InsertAll past the ceiling = %v, want the refusal naming the limit", err)
			}
			page, err := eng.List(ctx, "tenant-1", ds.ID, RowQuery{ReturnAll: true})
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			if len(page.Rows) != 1 {
				t.Fatalf("rows after the refused batch = %d, want only the 1 held before it", len(page.Rows))
			}
			if written, err := eng.InsertAll(ctx, "tenant-1", ds.ID, []map[string]any{{"n": 2.0}, {"n": 3.0}}); err != nil || written != 2 {
				t.Fatalf("InsertAll up to the ceiling = %d, %v, want 2 rows written", written, err)
			}
			if _, err := eng.InsertAll(ctx, "tenant-1", ds.ID, []map[string]any{{"n": 5.0}}); err == nil {
				t.Fatal("InsertAll at the ceiling succeeded, want a refusal")
			}
		})
	}
}

// A value the column cannot hold is refused before the transaction opens,
// with the row it sits on named.
func TestInsertAllNamesTheRowWithABadValue(t *testing.T) {
	_, eng := testDrivers()[0].open(t, "")
	ctx := context.Background()
	ds, err := eng.Create(ctx, "tenant-1", "typed", []ColumnInput{{Name: "n", Type: "number"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	_, err = eng.InsertAll(ctx, "tenant-1", ds.ID, []map[string]any{{"n": 1.0}, {"missing": 2.0}})
	var rowErr *BatchRowError
	if !errors.As(err, &rowErr) || rowErr.Index != 1 {
		t.Fatalf("InsertAll with an unknown column on row 2 = %v, want a BatchRowError at index 1", err)
	}
	if written, err := eng.InsertAll(ctx, "tenant-1", ds.ID, nil); err != nil || written != 0 {
		t.Errorf("InsertAll(nil) = %d, %v, want 0 and no error", written, err)
	}
}

// UpsertAllOnUnique counts inserts and updates, and a batch that crosses the
// row ceiling part way rolls back the rows it had already written, updates
// included.
func TestUpsertAllOnUniqueIsAllOrNothing(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			_, eng := drv.open(t, "")
			ctx := context.Background()
			if err := eng.SetLimits(Limits{
				MaxDatastoresPerTenant: 10,
				MaxColumnsPerDatastore: 10,
				MaxRowsPerDatastore:    3,
				MaxValueBytes:          1 << 20,
			}); err != nil {
				t.Fatalf("SetLimits: %v", err)
			}
			ds, err := eng.Create(ctx, "tenant-1", "contacts", []ColumnInput{
				{Name: "ref", Type: "string", Unique: true},
				{Name: "name", Type: "string"},
			})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			count, err := eng.UpsertAllOnUnique(ctx, "tenant-1", ds.ID, "ref", []map[string]any{
				{"ref": "c-1", "name": "Ada"},
				{"ref": "c-2", "name": "Bo"},
			})
			if err != nil || count.Inserted != 2 || count.Updated != 0 {
				t.Fatalf("first batch = %+v, %v, want 2 inserted", count, err)
			}

			// c-1 updates, c-3 inserts (the third row), c-4 would be the fourth.
			_, err = eng.UpsertAllOnUnique(ctx, "tenant-1", ds.ID, "ref", []map[string]any{
				{"ref": "c-1", "name": "Ada Changed"},
				{"ref": "c-3", "name": "Cy"},
				{"ref": "c-4", "name": "Di"},
			})
			var rowErr *BatchRowError
			if !errors.As(err, &rowErr) || rowErr.Index != 2 || !strings.Contains(err.Error(), "maximum 3") {
				t.Fatalf("batch past the ceiling = %v, want a BatchRowError at index 2 naming the limit", err)
			}
			page, err := eng.List(ctx, "tenant-1", ds.ID, RowQuery{ReturnAll: true})
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			if len(page.Rows) != 2 {
				t.Fatalf("rows after the refused batch = %d, want the 2 held before it", len(page.Rows))
			}
			for _, row := range page.Rows {
				if row["ref"] == "c-1" && row["name"] != "Ada" {
					t.Errorf("c-1 name = %v, want the update rolled back to Ada", row["name"])
				}
			}

			count, err = eng.UpsertAllOnUnique(ctx, "tenant-1", ds.ID, "ref", []map[string]any{
				{"ref": "c-1", "name": "Ada Changed"},
				{"ref": "c-3", "name": "Cy"},
			})
			if err != nil || count.Inserted != 1 || count.Updated != 1 {
				t.Fatalf("batch within the ceiling = %+v, %v, want 1 inserted and 1 updated", count, err)
			}

			if _, err := eng.UpsertAllOnUnique(ctx, "tenant-1", ds.ID, "name", []map[string]any{{"name": "x"}}); err == nil {
				t.Error("UpsertAllOnUnique on a column that is not unique succeeded, want a refusal")
			}
			_, err = eng.UpsertAllOnUnique(ctx, "tenant-1", ds.ID, "ref", []map[string]any{{"name": "no key"}})
			if !errors.As(err, &rowErr) || rowErr.Index != 0 {
				t.Errorf("row without a key = %v, want a BatchRowError at index 0", err)
			}
		})
	}
}

// A batch whose rows are made one at a time is never in memory whole, neither
// while it is checked nor while it is written.
func TestALargeBatchIsNotHeldInMemory(t *testing.T) {
	const rows, bytes = 4000, 10_000
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			_, eng := drv.open(t, "")
			ds, err := eng.Create(t.Context(), "tenant-1", "notes", []ColumnInput{{Name: "ref", Type: "integer", Unique: true}, {Name: "note", Type: "string"}})
			if err != nil {
				t.Fatal(err)
			}
			heap := func() int64 {
				var stats runtime.MemStats
				runtime.GC()
				runtime.ReadMemStats(&stats)
				return int64(stats.HeapAlloc)
			}
			before, most := heap(), int64(0)
			batch := func(yield func(map[string]any) bool) {
				for index := range rows {
					if index%1000 == 999 {
						most = max(most, heap()-before)
					}
					if !yield(map[string]any{"ref": int64(index), "note": strings.Repeat(string(rune('a'+index%26)), bytes)}) {
						return
					}
				}
			}
			if written, err := eng.InsertEach(t.Context(), "tenant-1", ds.ID, batch); err != nil || written != rows {
				t.Fatalf("InsertEach = %d, %v", written, err)
			}
			if count, err := eng.UpsertEachOnUnique(t.Context(), "tenant-1", ds.ID, "ref", batch); err != nil || count.Updated != rows {
				t.Fatalf("UpsertEachOnUnique = %+v, %v", count, err)
			}
			if most > rows*bytes/4 {
				t.Errorf("a batch of %d MB took %d MB of memory", rows*bytes>>20, most>>20)
			}
		})
	}
}

// Text that PostgreSQL can't store is refused as the row's, by both batch writers.
func TestABatchNamesTheRowWithTextTheDatabaseCannotStore(t *testing.T) {
	for _, drv := range testDrivers() {
		if drv.name != "postgres" {
			continue
		}
		t.Run(drv.name, func(t *testing.T) {
			_, eng := drv.open(t, "")
			ds, err := eng.Create(t.Context(), "tenant-1", "notes", []ColumnInput{{Name: "ref", Type: "integer", Unique: true}, {Name: "note", Type: "string"}})
			if err != nil {
				t.Fatal(err)
			}
			rows := []map[string]any{{"ref": int64(1), "note": "fine"}, {"ref": int64(2), "note": "a\x00b"}}
			_, inserted := eng.InsertAll(t.Context(), "tenant-1", ds.ID, rows)
			_, upserted := eng.UpsertAllOnUnique(t.Context(), "tenant-1", ds.ID, "ref", rows)
			for name, err := range map[string]error{"insert": inserted, "upsert": upserted} {
				var refused *BatchRowError
				if !errors.As(err, &refused) || refused.Index != 1 || !strings.Contains(err.Error(), "NUL character") {
					t.Errorf("%s = %v, want the second row refused for its NUL character", name, err)
				}
			}
		})
	}
}
