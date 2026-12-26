package datastore

import (
	"context"
	"testing"
)

// An update answers with the rows it changed, also when there are more of them
// than a statement takes bound values. It used to write them and then fail.
func TestAnUpdateOfManyRowsAnswers(t *testing.T) {
	const rows = 33_000 // past SQLite's 32,766 bound values
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			_, eng := drv.open(t, "")
			ctx := context.Background()
			ds, err := eng.Create(ctx, "tenant-1", "many", []ColumnInput{{Name: "qty", Type: "integer"}})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			batch := make([]map[string]any, rows)
			for i := range batch {
				batch[i] = map[string]any{"qty": int64(i)}
			}
			if _, err := eng.InsertAll(ctx, "tenant-1", ds.ID, batch); err != nil {
				t.Fatalf("InsertAll: %v", err)
			}
			everyRow := &Filter{Type: "and", Conditions: []FilterCondition{{Column: "id", Condition: CondGt, Value: int64(0)}}}
			result, err := eng.Update(ctx, "tenant-1", ds.ID, everyRow, map[string]any{"qty": int64(7)}, false)
			if err != nil {
				t.Fatalf("Update: %v", err)
			}
			if result.Matched != rows || len(result.Rows) != rows {
				t.Fatalf("Update = %d matched, %d rows, want %d of both", result.Matched, len(result.Rows), rows)
			}
			for i, row := range result.Rows {
				if row["id"] != int64(i+1) || row["qty"] != int64(7) {
					t.Fatalf("row %d = %v, want id %d with the new value", i, row, i+1)
				}
			}
		})
	}
}
