package datastore

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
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
				room, least, most int64
				refused           bool
			}{
				{room: 4 * megabyte, refused: true},
				// Alone, the rows fit. What it takes to save them is up to the engine.
				{room: 12 * megabyte, least: 6 * megabyte, most: 12 * megabyte},
				{room: 64 * megabyte, least: 3 * 6 * megabyte, most: 40 * megabyte},
			} {
				account := runmemory.New(size.room, drv.name == "postgres").Account()
				ctx, step := runmemory.Begin(t.Context(), account)
				page, err := eng.List(ctx, "tenant-1", id, RowQuery{ReturnAll: true})
				if runmemory.Refused(err) != size.refused || err != nil && !size.refused {
					t.Fatalf("with room for %d bytes: %d rows, error %v", size.room, len(page.Rows), err)
				}
				if size.refused {
					continue
				}
				if held := account.Data(); len(page.Rows) != 3000 || held < size.least || held > size.most {
					t.Errorf("with room for %d bytes: %d rows, and %d bytes asked for them, want 3000 rows and %d to %d", size.room, len(page.Rows), held, size.least, size.most)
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

// Runs that each read a table that fits go on one after another once they have its
// rows. None of them is refused because another has some of what it needs.
func TestRunsThatReadATableThatFitsGoOn(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			_, eng := drv.open(t, "")
			id := tableOf(t, eng, notes(3000, 2000)...)
			pool := runmemory.New(40*megabyte, drv.name == "postgres")
			const runs = 6
			ended := make(chan error, runs)
			for range runs {
				go func() {
					account := pool.Account()
					defer account.Close()
					ctx, step := runmemory.Begin(t.Context(), account)
					page, err := eng.List(ctx, "tenant-1", id, RowQuery{ReturnAll: true})
					if err == nil {
						// What the engine asks for once the step is over.
						data, text := int64(0), int64(0)
						for _, row := range page.Rows {
							data += runmemory.Size(map[string]any(row))
							text += runmemory.TextOf(map[string]any(row)) + 128
						}
						err = account.Need(t.Context(), runmemory.Ask{Data: data, Back: step.Handed(), Save: account.Saving(0, text)})
						time.Sleep(20 * time.Millisecond) // the save, and the next step
					}
					ended <- err
				}()
			}
			for range runs {
				if err := <-ended; err != nil {
					t.Error(err)
				}
			}
		})
	}
}

// A step that had to let go of its rows waits for what all of them take, not for what
// they would take if they were all like the first ones.
func TestTheRowsToReadAgainAreEstimatedByTheirText(t *testing.T) {
	for name, rows := range map[string][]map[string]any{
		"short rows first": append(notes(9000, 10), notes(4000, 2000)...),
		"long rows first":  append(notes(3000, 2000), notes(12000, 10)...),
	} {
		for _, drv := range testDrivers() {
			t.Run(name+" "+drv.name, func(t *testing.T) {
				_, eng := drv.open(t, "")
				id := tableOf(t, eng, rows...)
				pool := runmemory.New(64*megabyte, drv.name == "postgres")
				other := pool.Account()
				if err := other.Take(t.Context(), runmemory.Ask{Data: 58 * megabyte}); err != nil {
					t.Fatal(err)
				}
				go func() {
					for !other.Wanted() {
						time.Sleep(time.Millisecond)
					}
					other.Close()
				}()
				account := pool.Account()
				defer account.Close()
				ctx, _ := runmemory.Begin(t.Context(), account)
				page, err := eng.List(ctx, "tenant-1", id, RowQuery{ReturnAll: true})
				if err != nil || len(page.Rows) != len(rows) {
					t.Errorf("%d of %d rows, error %v", len(page.Rows), len(rows), err)
				}
			})
		}
	}
}

// An update holds the rows it returns, and not the ones from before as well.
func TestAnUpdateCountsItsRowsOnce(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			_, eng := drv.open(t, "")
			id := tableOf(t, eng, notes(3000, 2000)...) // about 8 MB in memory
			account := runmemory.New(12*megabyte, drv.name == "postgres").Account()
			defer account.Close()
			ctx, _ := runmemory.Begin(t.Context(), account)
			updated, err := eng.Update(ctx, "tenant-1", id, nil, map[string]any{"note": strings.Repeat("y", 2000)}, false)
			if err != nil || updated.Matched != 3000 || len(updated.Rows) != 3000 || updated.Rows[0]["note"] != strings.Repeat("y", 2000) {
				t.Errorf("updated %+v, error %v", updated, err)
			}
		})
	}
}

// The zone of the server changes neither what a step asks for its rows nor what the
// engine asks for them once the step is over.
func TestRowsCountTheSameInEveryZone(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip(err)
	}
	before := time.Local
	t.Cleanup(func() { time.Local = before })
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			_, eng := drv.open(t, "")
			id := tableOf(t, eng, notes(2000, 300)...)
			count := func(zone *time.Location) (asked, fresh int64) {
				time.Local = zone
				account := runmemory.New(64*megabyte, false).Account()
				defer account.Close()
				ctx, step := runmemory.Begin(t.Context(), account)
				page, err := eng.List(ctx, "tenant-1", id, RowQuery{ReturnAll: true})
				if err != nil {
					t.Fatal(err)
				}
				items := make([]workflow.Item, len(page.Rows))
				for index, row := range page.Rows {
					items[index].JSON = row
				}
				fresh, _ = new(runmemory.Data).Add(workflow.NodeOutput{items})
				return step.Handed(), fresh
			}
			asked, fresh := count(time.UTC)
			askedThere, freshThere := count(berlin)
			if askedThere != asked || freshThere != fresh {
				t.Errorf("the step counts %d bytes and the engine %d, and in Berlin %d and %d", asked, fresh, askedThere, freshThere)
			}
		})
	}
}
