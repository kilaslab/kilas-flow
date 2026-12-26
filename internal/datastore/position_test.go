package datastore

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/fielderr"
)

// A unique index and a foreign key are named after their column's position, so
// a column added after another was deleted needs one that nobody has.
func TestAColumnAddedAfterADeleteCanBeUnique(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			_, eng := drv.open(t, "")
			ctx := context.Background()
			create := func(name string) string {
				t.Helper()
				ds, err := eng.Create(ctx, "tenant-1", name, []ColumnInput{
					{Name: "first", Type: "string"},
					{Name: "email", Type: "string", Unique: true},
				})
				if err != nil {
					t.Fatalf("Create: %v", err)
				}
				if err := eng.DropColumn(ctx, "tenant-1", ds.ID, "first"); err != nil {
					t.Fatalf("DropColumn: %v", err)
				}
				return ds.ID
			}

			id := create("added")
			if err := eng.AddColumn(ctx, "tenant-1", id, ColumnInput{Name: "phone", Type: "string", Unique: true}); err != nil {
				t.Fatalf("AddColumn unique: %v", err)
			}
			refusesRepeats(t, eng, id, "email", "phone")

			// What a table from an earlier version can hold: two columns at one
			// position.
			id = create("shared")
			if err := eng.AddColumn(ctx, "tenant-1", id, ColumnInput{Name: "phone", Type: "string"}); err != nil {
				t.Fatalf("AddColumn: %v", err)
			}
			if err := eng.db.Model(&datastoreColumnModel{}).Where("datastore_id = ?", id).Update("position", 1).Error; err != nil {
				t.Fatalf("share a position: %v", err)
			}
			if err := eng.SetColumnUnique(ctx, "tenant-1", id, "phone", true); err != nil {
				t.Fatalf("SetColumnUnique: %v", err)
			}
			refusesRepeats(t, eng, id, "email", "phone")
		})
	}
}

func refusesRepeats(t *testing.T, eng *Engine, id string, columns ...string) {
	t.Helper()
	ctx := context.Background()
	for _, column := range columns {
		if _, err := eng.Insert(ctx, "tenant-1", id, map[string]any{column: "same"}); err != nil {
			t.Fatalf("Insert %s: %v", column, err)
		}
		_, err := eng.Insert(ctx, "tenant-1", id, map[string]any{column: "same"})
		var violation *UniqueViolationError
		if !errors.As(err, &violation) || violation.Column != column && violation.Column != "" {
			t.Errorf("a repeat in %s = %v, want its unique violation", column, err)
		}
	}
}

// A default fills every row that is there, so a unique column cannot take one
// once the table has two rows. The refusal says so and leaves no column behind.
func TestAUniqueColumnWithADefaultIsRefusedOverRows(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			_, eng := drv.open(t, "")
			ctx := context.Background()
			ds, err := eng.Create(ctx, "tenant-1", "people", []ColumnInput{{Name: "name", Type: "string"}})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			for range 2 {
				if _, err := eng.Insert(ctx, "tenant-1", ds.ID, map[string]any{"name": "a"}); err != nil {
					t.Fatalf("Insert: %v", err)
				}
			}
			err = eng.AddColumn(ctx, "tenant-1", ds.ID, ColumnInput{Name: "code", Type: "string", Unique: true, Default: "x"})
			var refusal *fielderr.Error
			if !errors.As(err, &refusal) || refusal.Field != "default" || !strings.Contains(err.Error(), "code") {
				t.Fatalf("AddColumn = %v, want a refusal of the default that names the column", err)
			}
			if err := eng.AddColumn(ctx, "tenant-1", ds.ID, ColumnInput{Name: "code", Type: "string", Unique: true}); err != nil {
				t.Errorf("AddColumn without the default: %v", err)
			}
		})
	}
}
