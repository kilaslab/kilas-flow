package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/database"
)

func TestASweepSizesItsBatchesByTheTimeTheyTake(t *testing.T) {
	// perRow is what deleting one run costs on some installation.
	for name, perRow := range map[string]time.Duration{
		"small payloads":      20 * time.Microsecond,
		"everyday payloads":   time.Millisecond,
		"large payloads":      20 * time.Millisecond,
		"one row is too much": 300 * time.Millisecond,
	} {
		t.Run(name, func(t *testing.T) {
			pace := newSweepPace(dialect("sqlite"), DefaultExecutionPruneBatch)
			var busy, idle time.Duration
			for round := range 50 {
				elapsed := time.Duration(pace.batch) * perRow
				pause := pace.took(elapsed)
				if pause > sweepLongestRest {
					t.Fatalf("the sweep rests for %s", pause)
				}
				// The first batches find the size.
				if round >= 5 {
					busy, idle = busy+elapsed, idle+pause
				}
			}
			if pace.batch < 1 || pace.batch > DefaultExecutionPruneBatch {
				t.Fatalf("the batch became %d", pace.batch)
			}
			if held := time.Duration(pace.batch) * perRow; held > sweepBatchTime && pace.batch > 1 {
				t.Errorf("a batch of %d holds the database for %s", pace.batch, held)
			}
			if perRow < sweepBatchTime && pace.batch < DefaultExecutionPruneBatch && time.Duration(pace.batch)*perRow < sweepBatchTime/2 {
				t.Errorf("a batch of %d is smaller than it has to be", pace.batch)
			}
			if idle < 3*busy {
				t.Errorf("the sweep was busy for %s and left the database alone for %s", busy, idle)
			}
		})
	}
	if pace := newSweepPace(dialect("sqlite"), 2); pace.batch != 2 || pace.took(0) != 0 || pace.batch != 2 {
		t.Errorf("a sweep limited to 2 takes %d", pace.batch)
	}
}

// On PostgreSQL a batch spends most of its time on the way to the server and
// back, 50 ms and more on some networks and the same for one row as for a
// hundred. Paced by the clock, its batches would shrink to a row each and the
// sweep would never catch up with the runs that come in.
func TestASweepOnPostgresKeepsItsBatchesFull(t *testing.T) {
	pace := newSweepPace(dialect("postgres"), DefaultExecutionPruneBatch)
	for range 20 {
		if pause := pace.took(80 * time.Millisecond); pause != 0 || pace.batch != DefaultExecutionPruneBatch {
			t.Fatalf("the sweep rests for %s and goes on with batches of %d", pause, pace.batch)
		}
	}
}

// dialect is a database of that kind that nothing connects to.
func dialect(name string) *gorm.DB {
	if name == "sqlite" {
		return &gorm.DB{Config: &gorm.Config{Dialector: sqlite.Open("")}}
	}
	return &gorm.DB{Config: &gorm.Config{Dialector: postgres.Open("")}}
}

func TestAShutdownEndsASweepsRest(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := rest(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Errorf("rest() = %v, want it to end with the context", err)
	}
}

// Every hourly sweep goes through sweepRows. On SQLite it leaves the database alone
// between its batches, for three times as long as they took.
func TestASweepRestsBetweenItsBatches(t *testing.T) {
	onHistoryDatabases(t, func(t *testing.T, db *database.DB) {
		left, batches, busy := 100, 0, time.Duration(0)
		began := time.Now()
		removed, err := sweepRows(context.Background(), db.DB, 1000, "rows",
			func(_ *gorm.DB, limit int) ([]int, error) { return make([]int, min(limit, left)), nil },
			func(tx *gorm.DB, keys []int) *gorm.DB {
				batches++
				from := time.Now()
				time.Sleep(time.Duration(len(keys)) * time.Millisecond)
				busy += time.Since(from)
				left -= len(keys)
				return &gorm.DB{RowsAffected: int64(len(keys))}
			})
		if err != nil || removed != 100 || left != 0 {
			t.Fatalf("sweepRows() = (%d, %v), %d rows left", removed, err, left)
		}
		took := time.Since(began)
		if db.Dialector.Name() == "postgres" {
			if batches != 1 {
				t.Errorf("%d batches on PostgreSQL, want a full one", batches)
			}
			return
		}
		// The last batch is followed by no rest.
		if batches < 3 || took < 2*busy {
			t.Errorf("%d batches were busy for %s of %s", batches, busy, took)
		}
	})
}

func TestASweepEndsWhereItsRowsAreGoneOrItIsStopped(t *testing.T) {
	onHistoryDatabases(t, func(t *testing.T, db *database.DB) {
		find := func(_ *gorm.DB, limit int) ([]int, error) { return make([]int, limit), nil }
		calls := 0
		removed, err := sweepRows(context.Background(), db.DB, 10, "rows", find,
			func(*gorm.DB, []int) *gorm.DB { calls++; return &gorm.DB{} })
		if removed != 0 || err != nil || calls != 2 {
			t.Errorf("the same rows were found and not deleted: (%d, %v) after %d statements, want it to end with the second", removed, err, calls)
		}
		ctx, cancel := context.WithCancel(context.Background())
		removed, err = sweepRows(ctx, db.DB, 10, "rows", find,
			func(*gorm.DB, []int) *gorm.DB { cancel(); return &gorm.DB{RowsAffected: 10} })
		if removed != 10 || !errors.Is(err, context.Canceled) {
			t.Errorf("a shutdown in a sweep: (%d, %v), want the batch that went and the end", removed, err)
		}
	})
}

// A sweep reads what has expired and deletes it with a second statement. A row that was
// given more time in between stays. The first goes by the index on the time: every batch
// asks again, and would read all the rows that stay.
func TestASweepLeavesARowThatWasGivenMoreTimeSinceItLooked(t *testing.T) {
	ctx, now := context.Background(), time.Now().UTC()
	old, later := now.Add(-time.Hour), now.Add(time.Hour)
	for table, one := range map[string]struct {
		rows  []any
		sweep func(db *gorm.DB) (int64, error)
	}{
		"webhook_deliveries": {
			[]any{
				&webhookDeliveryModel{TenantID: "sweep-late", Route: "sweep-late", DeliveryID: "a", ExecutionID: "run", ExpiresAt: old, CreatedAt: old},
				&webhookDeliveryModel{TenantID: "sweep-late", Route: "sweep-late", DeliveryID: "b", ExecutionID: "run", ExpiresAt: old, CreatedAt: old},
			},
			func(db *gorm.DB) (int64, error) { return NewWorkflowStore(db).PruneExpiredDeliveries(ctx, now, 0) },
		},
		"idempotency_keys": {
			[]any{
				&idempotencyKeyModel{TenantID: "sweep-late", IdempotencyKey: "a", ExpiresAt: old, CreatedAt: old},
				&idempotencyKeyModel{TenantID: "sweep-late", IdempotencyKey: "b", ExpiresAt: old, CreatedAt: old},
			},
			func(db *gorm.DB) (int64, error) { return NewIdempotencyStore(db).Sweep(ctx, now, 0) },
		},
		"chat_memory_messages": {
			[]any{
				&chatMemoryMessageModel{TenantID: "sweep-late", WorkflowID: "wf", SessionID: "a", Message: "{}", ExpiresAt: old, CreatedAt: old},
				&chatMemoryMessageModel{TenantID: "sweep-late", WorkflowID: "wf", SessionID: "b", Message: "{}", ExpiresAt: old, CreatedAt: old},
			},
			func(db *gorm.DB) (int64, error) {
				store, err := NewChatMemoryStore(db, ai.Retention{}, nil)
				if err != nil {
					return 0, err
				}
				return store.PruneExpired(ctx, 0)
			},
		},
	} {
		t.Run(table, func(t *testing.T) {
			onHistoryDatabases(t, func(t *testing.T, db *database.DB) {
				name := db.NamingStrategy.TableName(table)
				t.Cleanup(func() { db.Exec("DELETE FROM " + name + " WHERE tenant_id = 'sweep-late'") })
				for _, row := range one.rows {
					if err := db.Create(row).Error; err != nil {
						t.Fatalf("create %T: %v", row, err)
					}
				}
				var kept uint
				if err := db.Table(name).Where("tenant_id = 'sweep-late'").Select("MIN(id)").Scan(&kept).Error; err != nil || kept == 0 {
					t.Fatalf("read the row to keep: %d, %v", kept, err)
				}
				looked, asked := false, ""
				if err := db.Callback().Query().After("gorm:query").Register("test:more_time", func(tx *gorm.DB) {
					if looked {
						return
					}
					looked, asked = true, tx.Dialector.Explain(tx.Statement.SQL.String(), tx.Statement.Vars...)
					if err := db.Session(&gorm.Session{NewDB: true}).Exec("UPDATE "+name+" SET expires_at = ? WHERE id = ?", later, kept).Error; err != nil {
						t.Errorf("give it more time: %v", err)
					}
				}); err != nil {
					t.Fatal(err)
				}
				if deleted, err := one.sweep(db.DB); err != nil || deleted < 1 {
					t.Fatalf("the sweep = (%d, %v)", deleted, err)
				}
				var left []uint
				if err := db.Table(name).Where("tenant_id = 'sweep-late'").Pluck("id", &left).Error; err != nil || len(left) != 1 || left[0] != kept {
					t.Errorf("left %v, %v, want only %d", left, err, kept)
				}
				if db.Dialector.Name() == "sqlite" {
					var steps []struct{ Detail string }
					if err := db.Raw("EXPLAIN QUERY PLAN " + asked).Scan(&steps).Error; err != nil || len(steps) != 1 || !strings.Contains(steps[0].Detail, "expires") {
						t.Errorf("%s: %v, %v, want the index on the time", asked, steps, err)
					}
				}
			})
		})
	}
}

// Two sweeps meet at the same rows. The one that comes second removes nothing of that
// batch, and goes on with what is behind it.
func TestASweepGoesOnWhereAnotherWasFirst(t *testing.T) {
	onHistoryDatabases(t, func(t *testing.T, db *database.DB) {
		seed := historySeed{tenant: TenantScope{ID: "meet"}, workflow: "wf_meet", ages: make([]time.Duration, 1)}
		seed.save(t, db)
		for index := range 6 {
			oldRun(t, db, seed, fmt.Sprint("meet", index), func(*executionModel, *executionNodeRunModel) {})
		}
		store, ctx, met := NewExecutionStore(db.DB), context.Background(), false
		pace := store.executionPace(2)
		pace.batch = 2
		swept, err := store.sweepExecutions(ctx, pace, expiredBefore(time.Now().UTC().Add(-time.Hour)), expiredOrder, func(tenantID, id string) error {
			if !met && id == "meet1" {
				met = true
				if _, _, err := store.deleteExecutionRows(ctx, []string{"meet0", "meet1"}, expiredBefore(time.Now().UTC())); err != nil {
					t.Error(err)
				}
			}
			return nil
		}, nil)
		if !met || swept.Executions != 4 || err != nil {
			t.Errorf("the sweep removed (%+v, %v) after another (%t), want the other four", swept, err, met)
		}
	})
}

// What is large goes a few at a time in the other sweeps too, and a batch that was cut short
// is not their end.
func TestBatchesOfLargeRowsAreCutShort(t *testing.T) {
	onHistoryDatabases(t, func(t *testing.T, db *database.DB) {
		ctx, old, now := context.Background(), time.Now().UTC().Add(-time.Hour), time.Now().UTC()
		var batches []int64
		if err := db.Callback().Delete().After("gorm:delete").Register("test:batches", func(tx *gorm.DB) { batches = append(batches, tx.RowsAffected) }); err != nil {
			t.Fatal(err)
		}
		for what, sweep := range map[string]struct {
			row  func(index int) any
			does func() (int64, error)
		}{
			"keys": {func(index int) any {
				return &idempotencyKeyModel{TenantID: "large", IdempotencyKey: fmt.Sprint(index), State: string(IdempotencyCompleted), Response: large(readAheadBytes / 4), CreatedAt: old, ExpiresAt: old}
			}, func() (int64, error) { return NewIdempotencyStore(db.DB).Sweep(ctx, now, 1000) }},
			"answers": {func(index int) any {
				return &endpointAnswerModel{TenantID: "large", KeyHash: fmt.Sprint(index), StatusCode: 200, Body: large(readAheadBytes / 4), CreatedAt: old, ExpiresAt: old}
			}, func() (int64, error) { return NewEndpointAnswerStore(db.DB).PruneExpired(ctx, now, 1000) }},
		} {
			for index := range 12 {
				if err := db.Create(sweep.row(index)).Error; err != nil {
					t.Fatal(err)
				}
			}
			batches = nil
			if removed, err := sweep.does(); removed != 12 || err != nil {
				t.Errorf("%s: the sweep removed (%d, %v), want all 12", what, removed, err)
			}
			if sqlite := db.Dialector.Name() == "sqlite"; sqlite && (batches[0] != 1 || slices.Max(batches) > 4) || !sqlite && len(batches) != 1 {
				t.Errorf("%s: batches of %v rows, want one first and then at most 8 MB", what, batches)
			}
		}
	})
}

// The runs that are over and the keys of a tenant that is deleted go in batches on SQLite,
// and what it counts is the same. A purge that is stopped says what had gone by then.
func TestAPurgeLeavesTheDatabaseToOthersInBetween(t *testing.T) {
	onHistoryDatabases(t, func(t *testing.T, db *database.DB) {
		seed := historySeed{tenant: TenantScope{ID: "purged"}, workflow: "wf_purged", ages: make([]time.Duration, 1)}
		seed.save(t, db)
		const runs = 8
		fill := func() {
			for index := range runs {
				oldRun(t, db, seed, fmt.Sprint("purged", index), func(run *executionModel, node *executionNodeRunModel) {
					node.Output = large(readAheadBytes / 4)
					if index == 0 {
						run.Status, run.FinishedAt = "waiting", nil
					}
				}, &idempotencyKeyModel{TenantID: seed.tenant.ID, IdempotencyKey: fmt.Sprint(index), State: string(IdempotencyCompleted), Response: large(readAheadBytes / 4),
					CreatedAt: time.Now().UTC(), ExpiresAt: time.Now().UTC().Add(time.Hour)})
			}
		}
		fill()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var batches []int64
		stop := 0
		if err := db.Callback().Delete().After("gorm:delete").Register("test:batches", func(tx *gorm.DB) {
			if tx.Statement.Table == db.NamingStrategy.TableName("executions") || tx.Statement.Table == db.NamingStrategy.TableName("idempotency_keys") {
				if batches = append(batches, tx.RowsAffected); len(batches) == stop {
					cancel()
				}
			}
		}); err != nil {
			t.Fatal(err)
		}
		sqlite, store := db.Dialector.Name() == "sqlite", NewExecutionStore(db.DB)
		want := TenantPurgeResult{Executions: runs, NodeRuns: runs, IdempotencyKeys: runs}
		removed, err := store.PurgeTenant(ctx, seed.tenant)
		if err != nil || removed != want {
			t.Errorf("PurgeTenant() = (%+v, %v), want %+v", removed, err, want)
		}
		if sqlite && (batches[0] != 1 || slices.Max(batches) > 4) {
			t.Errorf("batches of %v rows, want at most 8 MB each", batches)
		}
		if !sqlite {
			return
		}
		fill()
		batches, stop = nil, 2
		removed, err = store.PurgeTenant(ctx, seed.tenant)
		// Where database/sql has rolled a cancelled transaction back first, its commit says that.
		stopped := errors.Is(err, context.Canceled) || errors.Is(err, sql.ErrTxDone)
		if !stopped || removed.Executions == 0 || removed.Executions >= runs-1 {
			t.Errorf("a purge that is stopped = (%+v, %v), want what had gone", removed, err)
		}
		rest, err := store.PurgeTenant(context.Background(), seed.tenant)
		if rest.add(removed); err != nil || rest != want {
			t.Errorf("with the purge after it: (%+v, %v), want %+v", rest, err, want)
		}
	})
}
