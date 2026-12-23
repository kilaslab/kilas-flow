package database_test

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"math/rand/v2"
	"path/filepath"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
)

type entry struct {
	ID   int `gorm:"primaryKey;autoIncrement:false"`
	Name string
}

// ending calls end right before a statement reaches the driver, which is where
// the driver skips one whose context has ended and answers success.
type ending struct {
	gorm.ConnPool
	end func()
}

func (pool ending) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	pool.end()
	return pool.ConnPool.ExecContext(ctx, query, args...)
}

func openEntries(t *testing.T) *database.DB {
	t.Helper()
	db, err := database.Open(context.Background(), config.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "kilasflow.db")}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Exec("CREATE TABLE entries (id INTEGER PRIMARY KEY, name TEXT)").Error; err != nil {
		t.Fatalf("create the table: %v", err)
	}
	return db
}

func storedEntries(t *testing.T, db *database.DB) map[int]bool {
	t.Helper()
	var ids []int
	if err := db.WithContext(context.Background()).Model(&entry{}).Pluck("id", &ids).Error; err != nil {
		t.Fatalf("read the entries: %v", err)
	}
	stored := map[int]bool{}
	for _, id := range ids {
		stored[id] = true
	}
	return stored
}

// A write that has started is finished when its run or request ends, and one
// that has not says so. A run that was cancelled lost the row of a step: the
// step's writer was told that the row is there, so the end of the run did not
// write it again.
func TestAWriteOutlivesItsContextByAMoment(t *testing.T) {
	t.Parallel()

	for name, write := range map[string]func(*gorm.DB) *gorm.DB{
		"create": func(db *gorm.DB) *gorm.DB { return db.Create(&entry{ID: 1}) },
		"update": func(db *gorm.DB) *gorm.DB { return db.Model(&entry{}).Where("id = ?", 7).Update("id", 1) },
		"delete": func(db *gorm.DB) *gorm.DB { return db.Delete(&entry{ID: 7}) },
		"exec":   func(db *gorm.DB) *gorm.DB { return db.Exec("INSERT INTO entries (id) VALUES (1)") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			db := openEntries(t)
			if err := db.Create(&entry{ID: 7}).Error; err != nil {
				t.Fatalf("Create() error = %v", err)
			}
			before := storedEntries(t, db)
			ended, cancel := context.WithCancel(context.Background())
			cancel()
			if result := write(db.WithContext(ended)); !errors.Is(result.Error, context.Canceled) || result.RowsAffected != 0 {
				t.Errorf("a write on an ended context = %d rows, %v, want none and that it was cancelled", result.RowsAffected, result.Error)
			}
			if after := storedEntries(t, db); len(after) != len(before) || !after[7] {
				t.Errorf("a write on an ended context changed the table to %v", after)
			}

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			session := db.WithContext(ctx)
			session.Statement.ConnPool = ending{ConnPool: db.ConnPool, end: cancel}
			result := write(session)
			if result.Error != nil || result.RowsAffected != 1 {
				t.Errorf("a write whose context ends meanwhile = %d rows, %v, want one", result.RowsAffected, result.Error)
			}
			if stored := storedEntries(t, db); stored[1] == (name == "delete") {
				t.Errorf("it left %v", stored)
			}
		})
	}
}

// A write that takes long still stops, and never says that it is stored.
func TestALongWriteStopsAfterItsContextEnded(t *testing.T) {
	t.Parallel()

	db := openEntries(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	started := time.Now()
	result := db.WithContext(ctx).Exec("INSERT INTO entries (id) WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n) SELECT i FROM n LIMIT 2000000000")
	if result.Error == nil || time.Since(started) > 20*time.Second {
		t.Errorf("a write without an end = %d rows, %v after %s, want it cut off", result.RowsAffected, result.Error, time.Since(started))
	}
	if stored := storedEntries(t, db); len(stored) != 0 {
		t.Errorf("it left %d rows", len(stored))
	}
}

// What a write answers is true whenever its context ends, in a transaction and
// out of one.
func TestACancelledWriteAnswersTheTruth(t *testing.T) {
	t.Parallel()

	db := openEntries(t)
	const writes = 1500
	said := map[int]bool{}
	for id := range writes {
		ctx, cancel := context.WithCancel(context.Background())
		timer := time.AfterFunc(time.Duration(rand.IntN(200))*time.Microsecond, cancel)
		var err error
		if id%3 == 0 {
			err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error { return tx.Create(&entry{ID: id}).Error })
		} else {
			err = db.WithContext(ctx).Create(&entry{ID: id}).Error
		}
		said[id] = err == nil
		timer.Stop()
		cancel()
	}
	stored := storedEntries(t, db)
	for id := range writes {
		// A commit whose answer was lost may be either, as on any database.
		if said[id] && !stored[id] || id%3 != 0 && !said[id] && stored[id] {
			t.Errorf("write %d said stored = %t, and it is %t", id, said[id], stored[id])
		}
	}
}
