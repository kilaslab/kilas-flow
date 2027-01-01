package datastore

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"
)

func uniqueTestColumns() []ColumnInput {
	return []ColumnInput{
		{Name: "email", Type: "string", Unique: true},
		{Name: "name", Type: "string"},
		{Name: "score", Type: "number"},
	}
}

func emailFilter(email string) *Filter {
	return &Filter{Type: "and", Conditions: []FilterCondition{{Column: "email", Condition: CondEq, Value: email}}}
}

func TestUniqueColumnStatementShape(t *testing.T) {
	cols := []ColumnDef{{Name: "email", Type: ColumnString, Position: 0, Unique: true}, {Name: "score", Type: ColumnNumber, Position: 1}}
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			q := func(name string) string { return quoteIdent(dialect, name) }
			create := createUniqueIndexStatement(dialect, "kf_", "abc", cols[0])
			if create != "CREATE UNIQUE INDEX "+q("kf_dsidx_abc_0")+" ON "+q("kf_ds_abc")+" ("+q("email")+")" {
				t.Errorf("create = %q", create)
			}
			if drop := dropUniqueIndexStatement(dialect, "kf_", "abc", cols[0]); drop != "DROP INDEX "+q("kf_dsidx_abc_0") {
				t.Errorf("drop = %q", drop)
			}
			statement, args := upsertOnUniqueStatement(dialect, "kf_ds_abc", cols, cols[0], map[string]any{"email": "a@x", "score": 2.0}, 10)
			if !strings.Contains(statement, "ON CONFLICT ("+q("email")+") DO UPDATE SET "+q("score")+" = excluded."+q("score")) {
				t.Errorf("statement %q does not conflict on the unique column", statement)
			}
			if strings.Contains(statement, q("email")+" = excluded.") {
				t.Errorf("statement %q rewrites the key it conflicted on", statement)
			}
			if !strings.Contains(statement, "WHERE EXISTS (SELECT 1 FROM") || !strings.Contains(statement, "LIMIT 1 OFFSET ?") {
				t.Errorf("statement %q has no row-limit gate", statement)
			}
			if len(args) != 4 || args[0] != "a@x" || args[1] != 2.0 || args[2] != "a@x" || args[3] != 9 {
				t.Errorf("args = %v, want the values, the probe key and maxRows-1", args)
			}
		})
	}
}

func TestUniqueColumnIsCatalogued(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			eng, ds := mustCreateRowStore(t, drv, "uqcat", uniqueTestColumns())
			ctx := context.Background()
			got, err := eng.GetDatastore(ctx, "tenant-1", ds.ID)
			if err != nil {
				t.Fatalf("GetDatastore: %v", err)
			}
			if !got.Columns[0].Unique || got.Columns[1].Unique || got.Columns[2].Unique {
				t.Errorf("columns = %+v, want only email unique", got.Columns)
			}
			page, err := eng.ListDatastoresPage(ctx, "tenant-1", DatastoreQuery{})
			if err != nil {
				t.Fatalf("ListDatastoresPage: %v", err)
			}
			if len(page.Datastores) != 1 || !page.Datastores[0].Columns[0].Unique {
				t.Errorf("listed = %+v, want email unique in the listing too", page.Datastores)
			}
		})
	}
}

func TestUniqueColumnRefusesARepeat(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			eng, ds := mustCreateRowStore(t, drv, "uqrep", uniqueTestColumns())
			ctx := context.Background()
			mustInsertRow(t, eng, ds, map[string]any{"email": "a@x", "name": "A"})
			second := mustInsertRow(t, eng, ds, map[string]any{"email": "b@x", "name": "B"})

			_, err := eng.Insert(ctx, "tenant-1", ds.ID, map[string]any{"email": "a@x"})
			var violation *UniqueViolationError
			if !errors.As(err, &violation) || violation.Column != "email" || violation.Existing {
				t.Fatalf("repeat insert = %v, want a UniqueViolationError on email", err)
			}
			if strings.Contains(err.Error(), ds.Table) {
				t.Errorf("error %q names the physical table", err)
			}

			_, err = eng.Update(ctx, "tenant-1", ds.ID, &Filter{Type: "and", Conditions: []FilterCondition{{Column: "id", Condition: CondEq, Value: second["id"]}}}, map[string]any{"email": "a@x"}, false)
			if !errors.As(err, &violation) || violation.Column != "email" {
				t.Fatalf("update to a held value = %v, want a UniqueViolationError on email", err)
			}

			// NULL never repeats: any number of rows may leave the key empty.
			mustInsertRow(t, eng, ds, map[string]any{"name": "no email 1"})
			mustInsertRow(t, eng, ds, map[string]any{"name": "no email 2"})
			count, err := eng.countRows(ctx, ds.Table)
			if err != nil || count != 4 {
				t.Errorf("rows = %d (%v), want 4", count, err)
			}
		})
	}
}

func TestUpsertOnAUniqueColumnInsertsThenUpdates(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			eng, ds := mustCreateRowStore(t, drv, "uqups", uniqueTestColumns())
			ctx := context.Background()

			created, err := eng.Upsert(ctx, "tenant-1", ds.ID, emailFilter("a@x"), map[string]any{"name": "A", "score": 1.0}, false)
			if err != nil {
				t.Fatalf("Upsert create: %v", err)
			}
			if !created.Inserted || len(created.Rows) != 1 || created.Rows[0]["email"] != "a@x" || created.Rows[0]["name"] != "A" {
				t.Fatalf("create = %+v, want one inserted row carrying the key", created)
			}
			updated, err := eng.Upsert(ctx, "tenant-1", ds.ID, emailFilter("a@x"), map[string]any{"score": 5.0}, false)
			if err != nil {
				t.Fatalf("Upsert update: %v", err)
			}
			if updated.Inserted || updated.Rows[0]["id"] != created.Rows[0]["id"] {
				t.Fatalf("update = %+v, want the same row updated", updated)
			}
			if updated.Rows[0]["score"] != 5.0 || updated.Rows[0]["name"] != "A" {
				t.Errorf("row = %v, want score 5 and the name left alone", updated.Rows[0])
			}

			dry, err := eng.Upsert(ctx, "tenant-1", ds.ID, emailFilter("new@x"), map[string]any{"name": "N"}, true)
			if err != nil || !dry.Inserted || len(dry.Pairs) != 1 || dry.Pairs[0].After["email"] != "new@x" {
				t.Fatalf("dry run = %+v (%v), want one would-insert pair", dry, err)
			}
			count, _ := eng.countRows(ctx, ds.Table)
			if count != 1 {
				t.Errorf("rows = %d, want 1: the dry run wrote", count)
			}

			_, err = eng.Upsert(ctx, "tenant-1", ds.ID, emailFilter("a@x"), map[string]any{"email": "other@x"}, false)
			if err == nil || !strings.Contains(err.Error(), "different value than the filter addresses") {
				t.Errorf("changing the key in an upsert = %v, want a refusal", err)
			}
		})
	}
}

// The point of the column: writers racing to upsert the same key make one
// row between them, where the read-then-write path made one row each.
func TestConcurrentUpsertOnAUniqueColumnInsertsOnce(t *testing.T) {
	for _, drv := range concurrencyDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			eng, ds := mustCreateRowStore(t, drv, "uqrace", uniqueTestColumns())
			ctx := context.Background()
			const keys, racers = 10, 8
			var group sync.WaitGroup
			var mu sync.Mutex
			inserted := map[string]int{}
			errs := make(chan error, keys*racers)
			for k := 0; k < keys; k++ {
				email := fmt.Sprintf("user-%d@x", k)
				for r := 0; r < racers; r++ {
					group.Add(1)
					go func(email string, r int) {
						defer group.Done()
						res, err := eng.Upsert(ctx, "tenant-1", ds.ID, emailFilter(email), map[string]any{"score": float64(r)}, false)
						if err != nil {
							errs <- err
							return
						}
						if res.Inserted {
							mu.Lock()
							inserted[email]++
							mu.Unlock()
						}
					}(email, r)
				}
			}
			group.Wait()
			close(errs)
			for err := range errs {
				t.Fatalf("racing upsert: %v", err)
			}
			count, err := eng.countRows(ctx, ds.Table)
			if err != nil || count != keys {
				t.Fatalf("rows = %d (%v), want %d: a key was inserted twice", count, err, keys)
			}
			for email, n := range inserted {
				if n != 1 {
					t.Errorf("%s reported Inserted %d times, want once", email, n)
				}
			}
		})
	}
}

// Two imports that update the same rows in another order both land.
func TestBatchesOfUpsertsOnTheSameRowsAllLand(t *testing.T) {
	for _, drv := range concurrencyDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			eng, ds := mustCreateRowStore(t, drv, "uqbatch", uniqueTestColumns())
			const keys, batches = 60, 8
			var group sync.WaitGroup
			for batch := range batches {
				rows := make([]map[string]any, keys)
				for at := range rows {
					key := at
					if batch%2 == 1 {
						key = keys - 1 - at
					}
					rows[at] = map[string]any{"email": fmt.Sprintf("user-%d@x", key), "score": float64(batch)}
				}
				group.Go(func() {
					if count, err := eng.UpsertAllOnUnique(context.Background(), "tenant-1", ds.ID, "email", rows); err != nil || count.Inserted+count.Updated != keys {
						t.Errorf("batch %d: %+v, %v", batch, count, err)
					}
				})
			}
			group.Wait()
			if count, err := eng.countRows(context.Background(), ds.Table); err != nil || count != keys {
				t.Errorf("rows = %d, %v; want %d", count, err, keys)
			}
		})
	}
}

// Imports that wait for a long one keep no connection, so the server can still read.
func TestBatchesThatWaitForTheirTurnKeepNoConnection(t *testing.T) {
	for _, drv := range testDrivers() {
		if drv.name == "sqlite" {
			continue // one connection, one writer
		}
		eng, ds := mustCreateRowStore(t, drv, "uqturns", uniqueTestColumns())
		pool, err := eng.db.DB.DB()
		if err != nil {
			t.Fatal(err)
		}
		const connections = 3
		pool.SetMaxOpenConns(connections)
		begun, end := make(chan struct{}), make(chan struct{})
		var group sync.WaitGroup
		group.Go(func() {
			if err := eng.oneBatchAtATime(context.Background(), ds.Table, func(*gorm.DB) error {
				close(begun)
				<-end
				return nil
			}); err != nil {
				t.Errorf("the long batch: %v", err)
			}
		})
		<-begun
		for batch := range connections {
			group.Go(func() {
				rows := []map[string]any{{"email": fmt.Sprintf("other-%d@x", batch), "score": 1.0}}
				if _, err := eng.UpsertAllOnUnique(context.Background(), "tenant-1", ds.ID, "email", rows); err != nil {
					t.Errorf("batch %d: %v", batch, err)
				}
			})
		}
		time.Sleep(4 * batchTurnWait)
		ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		if _, err := eng.countRows(ctx, ds.Table); err != nil {
			t.Errorf("a read beside the waiting batches: %v", err)
		}
		stop()
		close(end)
		group.Wait()
		if count, err := eng.countRows(context.Background(), ds.Table); err != nil || count != connections {
			t.Errorf("rows = %d, %v; want %d", count, err, connections)
		}
	}
}

func TestSetColumnUnique(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			eng, ds := mustCreateRowStore(t, drv, "uqset", []ColumnInput{{Name: "code", Type: "string"}, {Name: "flag", Type: "boolean"}})
			ctx := context.Background()
			mustInsertRow(t, eng, ds, map[string]any{"code": "a"})
			mustInsertRow(t, eng, ds, map[string]any{"code": "a"})

			err := eng.SetColumnUnique(ctx, "tenant-1", ds.ID, "code", true)
			var violation *UniqueViolationError
			if !errors.As(err, &violation) || !violation.Existing || violation.Column != "code" {
				t.Fatalf("making a repeating column unique = %v, want a refusal naming code", err)
			}
			got, _ := eng.GetDatastore(ctx, "tenant-1", ds.ID)
			if got.Columns[0].Unique {
				t.Fatalf("a refused change was catalogued")
			}

			if _, err := eng.Update(ctx, "tenant-1", ds.ID, &Filter{Type: "and", Conditions: []FilterCondition{{Column: "id", Condition: CondEq, Value: int64(2)}}}, map[string]any{"code": "b"}, false); err != nil {
				t.Fatalf("Update: %v", err)
			}
			if err := eng.SetColumnUnique(ctx, "tenant-1", ds.ID, "code", true); err != nil {
				t.Fatalf("SetColumnUnique(true): %v", err)
			}
			if err := eng.SetColumnUnique(ctx, "tenant-1", ds.ID, "CODE", true); err != nil {
				t.Fatalf("repeating SetColumnUnique(true): %v", err)
			}
			if _, err := eng.Insert(ctx, "tenant-1", ds.ID, map[string]any{"code": "a"}); !errors.As(err, &violation) {
				t.Fatalf("insert of a held code = %v, want a UniqueViolationError", err)
			}

			// A rename keeps the index, and dropping a unique column works on
			// SQLite, which refuses to drop an indexed column.
			if err := eng.RenameColumn(ctx, "tenant-1", ds.ID, "code", "sku"); err != nil {
				t.Fatalf("RenameColumn: %v", err)
			}
			if _, err := eng.Insert(ctx, "tenant-1", ds.ID, map[string]any{"sku": "a"}); !errors.As(err, &violation) || violation.Column != "sku" {
				t.Fatalf("insert after rename = %v, want a UniqueViolationError on sku", err)
			}

			if err := eng.SetColumnUnique(ctx, "tenant-1", ds.ID, "sku", false); err != nil {
				t.Fatalf("SetColumnUnique(false): %v", err)
			}
			mustInsertRow(t, eng, ds, map[string]any{"sku": "a"})
			if err := eng.SetColumnUnique(ctx, "tenant-1", ds.ID, "flag", true); err == nil || !strings.Contains(err.Error(), "boolean") {
				t.Errorf("making a boolean unique = %v, want a refusal", err)
			}
			if err := eng.SetColumnUnique(ctx, "tenant-1", ds.ID, "missing", true); err == nil || !strings.Contains(err.Error(), "unknown column") {
				t.Errorf("unknown column = %v", err)
			}

			if err := eng.SetColumnUnique(ctx, "tenant-1", ds.ID, "flag", false); err != nil {
				t.Fatalf("no-op SetColumnUnique: %v", err)
			}
		})
	}
}

func TestUniqueColumnSurvivesAddAndDrop(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			eng, ds := mustCreateRowStore(t, drv, "uqadd", []ColumnInput{{Name: "name", Type: "string"}})
			ctx := context.Background()
			mustInsertRow(t, eng, ds, map[string]any{"name": "a"})
			mustInsertRow(t, eng, ds, map[string]any{"name": "b"})
			if err := eng.AddColumn(ctx, "tenant-1", ds.ID, ColumnInput{Name: "ref", Type: "number", Unique: true}); err != nil {
				t.Fatalf("AddColumn unique over existing rows: %v", err)
			}
			if _, err := eng.Update(ctx, "tenant-1", ds.ID, &Filter{Type: "and", Conditions: []FilterCondition{{Column: "name", Condition: CondEq, Value: "a"}}}, map[string]any{"ref": 7.0}, false); err != nil {
				t.Fatalf("Update: %v", err)
			}
			var violation *UniqueViolationError
			if _, err := eng.Insert(ctx, "tenant-1", ds.ID, map[string]any{"ref": 7.0}); !errors.As(err, &violation) || violation.Column != "ref" {
				t.Fatalf("repeat of an added unique column = %v", err)
			}
			if _, err := eng.Increment(ctx, "tenant-1", ds.ID, &Filter{Type: "and", Conditions: []FilterCondition{{Column: "name", Condition: CondEq, Value: "b"}}}, "ref", 7); !errors.As(err, &violation) {
				t.Fatalf("increment onto a held value = %v, want a UniqueViolationError", err)
			}
			if err := eng.DropColumn(ctx, "tenant-1", ds.ID, "ref"); err != nil {
				t.Fatalf("DropColumn of a unique column: %v", err)
			}
			// The position is append-only, so a new column never inherits the
			// dropped one's index name.
			if err := eng.AddColumn(ctx, "tenant-1", ds.ID, ColumnInput{Name: "ref2", Type: "string", Unique: true}); err != nil {
				t.Fatalf("AddColumn after drop: %v", err)
			}
		})
	}
}

func TestBooleanColumnCannotBeUnique(t *testing.T) {
	_, err := normalizeColumns([]ColumnInput{{Name: "ok", Type: "boolean", Unique: true}})
	if err == nil || !strings.Contains(err.Error(), "boolean column cannot be unique") {
		t.Fatalf("normalizeColumns = %v, want a refusal", err)
	}
}

// A batch of upserts fills a table up to its last free row and no further, and updates a
// full one. Whether there is room it reads from the table once, not for each row.
func TestABatchOfUpsertsReadsTheRoomOfTheTableOnce(t *testing.T) {
	const maximum, before = 130, 50
	for _, drv := range concurrencyDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			eng, ds := mustCreateRowStore(t, drv, "uqroom", uniqueTestColumns())
			limits := eng.CurrentLimits()
			limits.MaxRowsPerDatastore = maximum
			if err := eng.SetLimits(limits); err != nil {
				t.Fatal(err)
			}
			rows := func(from, to int) (rows []map[string]any) {
				for at := from; at < to; at++ {
					rows = append(rows, map[string]any{"email": fmt.Sprintf("user-%d@x", at), "score": 1.0})
				}
				return rows
			}
			asked := 0
			eng.composeHook = func(statement string) {
				if strings.Contains(statement, "OFFSET ?") || strings.Contains(statement, "COUNT(*)") {
					asked++
				}
			}
			write := func(from, to int, want KeyedUpsertCount, most int, refusal string) {
				t.Helper()
				asked = 0
				count, err := eng.UpsertAllOnUnique(context.Background(), "tenant-1", ds.ID, "email", rows(from, to))
				if refusal != "" {
					if err == nil || !strings.Contains(err.Error(), refusal) {
						t.Fatalf("rows %d to %d: error %v, want %q", from, to, err, refusal)
					}
				} else if err != nil || count != want {
					t.Fatalf("rows %d to %d: %+v, %v; want %+v", from, to, count, err, want)
				}
				if asked > most {
					t.Errorf("rows %d to %d asked %d times for room, want at most %d", from, to, asked, most)
				}
			}
			write(0, before, KeyedUpsertCount{Inserted: before}, countRowsAfter+1, "")
			write(0, maximum+1, KeyedUpsertCount{}, maximum, "table holds 130 rows, at the maximum 130")
			write(0, maximum, KeyedUpsertCount{Inserted: maximum - before, Updated: before}, before+countRowsAfter+1, "")
			write(0, maximum, KeyedUpsertCount{Updated: maximum}, maximum, "")
			write(maximum-1, maximum+1, KeyedUpsertCount{}, 2, "at the maximum 130")
			eng.composeHook = nil
			if count, err := eng.countRows(context.Background(), ds.Table); err != nil || count != maximum {
				t.Errorf("rows = %d, %v; want %d", count, err, maximum)
			}
		})
	}
}
