package datastore

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

const megabyte = 1 << 20

// tableOf makes a data table with a text and a JSON column, and rows of them.
func tableOf(t *testing.T, eng *Engine, rows ...map[string]any) string {
	t.Helper()
	ds, err := eng.Create(t.Context(), "tenant-1", "notes", []ColumnInput{{Name: "note", Type: "string"}, {Name: "list", Type: "json"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := eng.InsertAll(t.Context(), "tenant-1", ds.ID, rows); err != nil {
		t.Fatalf("InsertAll: %v", err)
	}
	return ds.ID
}

func notes(count, bytes int) []map[string]any {
	rows := make([]map[string]any, count)
	for index := range rows {
		rows[index] = map[string]any{"note": strings.Repeat("x", bytes)}
	}
	return rows
}

// A step that reads a table larger than the memory for runs is refused, and one
// that has the room gets every row and has asked for them.
func TestAStepAsksForTheRowsOfATable(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			_, eng := drv.open(t, "")
			id := tableOf(t, eng, notes(3000, 2000)...) // 6 MB of text
			for _, size := range []struct {
				room    int64
				refused bool
			}{{4 * megabyte, true}, {64 * megabyte, false}} {
				account := runmemory.New(size.room, drv.name == "postgres").Account()
				ctx, step := runmemory.Begin(t.Context(), account)
				page, err := eng.List(ctx, "tenant-1", id, RowQuery{ReturnAll: true})
				if runmemory.Refused(err) != size.refused || err != nil && !size.refused {
					t.Fatalf("with room for %d bytes: %d rows, error %v", size.room, len(page.Rows), err)
				}
				if size.refused {
					continue
				}
				if held := account.Data(); len(page.Rows) != 3000 || held < 6*megabyte || held > 12*megabyte {
					t.Errorf("%d rows, and %d bytes asked for them, want 3000 rows and 6 to 12 MB", len(page.Rows), held)
				}
				step.End()
				account.Close()
			}
			// Somebody who is not a step of a counted run reads as before.
			if page, err := eng.List(t.Context(), "tenant-1", id, RowQuery{ReturnAll: true}); err != nil || len(page.Rows) != 3000 {
				t.Errorf("without a run: %d rows, %v", len(page.Rows), err)
			}
		})
	}
}

// Steps that wait for memory hold up no other use of the database, however many
// they are: the run they wait for may need it to end.
func TestStepsThatWaitForMemoryLeaveTheDatabase(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			_, eng := drv.open(t, "")
			id := tableOf(t, eng, notes(3000, 2000)...)
			pool := runmemory.New(16*megabyte, drv.name == "postgres")
			other := pool.Account()
			if err := other.Take(t.Context(), runmemory.Ask{Data: 12 * megabyte}); err != nil {
				t.Fatal(err)
			}
			const steps = 6
			read := make(chan error, steps)
			for range steps {
				go func() {
					account := pool.Account()
					defer account.Close()
					ctx, _ := runmemory.Begin(t.Context(), account)
					page, err := eng.List(ctx, "tenant-1", id, RowQuery{ReturnAll: true})
					if err == nil && len(page.Rows) != 3000 {
						t.Errorf("%d rows, want 3000", len(page.Rows))
					}
					read <- err
				}()
			}
			for !other.Wanted() {
				time.Sleep(time.Millisecond)
			}
			time.Sleep(200 * time.Millisecond) // the others get there too
			using, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			if _, err := eng.Insert(using, "tenant-1", id, map[string]any{"note": "another"}); err != nil {
				t.Errorf("a write while the reads wait: %v", err)
			}
			if _, err := eng.Get(using, "tenant-1", id, 1); err != nil {
				t.Errorf("a read while the reads wait: %v", err)
			}
			if _, err := eng.Delete(using, "tenant-1", id, &Filter{Type: "and", Conditions: []FilterCondition{{Column: "note", Condition: CondEq, Value: "another"}}}, false); err != nil {
				t.Errorf("a delete while the reads wait: %v", err)
			}
			other.Close()
			for range steps {
				if err := <-read; err != nil {
					t.Errorf("a read after the other run ended: %v", err)
				}
			}
		})
	}
}

// Rows that turn out larger than the first ones let expect are asked for as well.
func TestRowsLargerThanTheFirstAreAskedForToo(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			_, eng := drv.open(t, "")
			rows := notes(800, 2000)
			dense := make([]any, 20_000)
			for index := range dense {
				dense[index] = float64(1)
			}
			for range 60 {
				rows = append(rows, map[string]any{"list": dense}) // 40 KB of text, and ten times that in memory
			}
			id := tableOf(t, eng, rows...)
			account := runmemory.New(16*megabyte, drv.name == "postgres").Account()
			defer account.Close()
			ctx, _ := runmemory.Begin(t.Context(), account)
			if page, err := eng.List(ctx, "tenant-1", id, RowQuery{ReturnAll: true}); !runmemory.Refused(err) {
				t.Errorf("%d rows, error %v, want a refusal", len(page.Rows), err)
			}
		})
	}
}
