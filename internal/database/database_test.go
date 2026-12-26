package database

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/config"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestOpenSQLiteAppliesPragmas(t *testing.T) {
	cfg := config.Database{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "nested", "kilasflow.db"),
	}

	db, err := Open(context.Background(), cfg, discardLogger())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	var journalMode string
	if err := db.Raw("PRAGMA journal_mode").Scan(&journalMode).Error; err != nil {
		t.Fatalf("read journal_mode: %v", err)
	}
	if !strings.EqualFold(journalMode, "wal") {
		t.Errorf("journal_mode = %q, want wal", journalMode)
	}

	var foreignKeys int
	if err := db.Raw("PRAGMA foreign_keys").Scan(&foreignKeys).Error; err != nil {
		t.Fatalf("read foreign_keys: %v", err)
	}
	if foreignKeys != 1 {
		t.Errorf("foreign_keys = %d, want 1", foreignKeys)
	}
}

// Open must create the parent directory, so a first run with the default
// ./data/kilasflow.db works without the user creating anything.
func TestOpenSQLiteCreatesParentDirectory(t *testing.T) {
	cfg := config.Database{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "a", "b", "c", "kilasflow.db"),
	}

	db, err := Open(context.Background(), cfg, discardLogger())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
}

func TestPing(t *testing.T) {
	cfg := config.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "kilasflow.db")}

	db, err := Open(context.Background(), cfg, discardLogger())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	if err := db.Ping(context.Background()); err != nil {
		t.Errorf("Ping on an open database: %v", err)
	}

	if err := db.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := db.Ping(context.Background()); err == nil {
		t.Error("Ping after Close = nil, want error")
	}
}

func TestUnsupportedDriver(t *testing.T) {
	_, err := Open(context.Background(), config.Database{Driver: "mongodb", DSN: "x"}, discardLogger())
	if err == nil {
		t.Fatal("Open with unknown driver = nil, want error")
	}
}

// The pool the configuration describes is the pool the handle actually gets.
//
// SQLite is pinned to one whatever it was told, because the single-writer pin
// and the WAL pragma set are a pair and unpinning one without the other brings
// SQLITE_BUSY straight back.
func TestTheSQLiteHandleHoldsExactlyOneConnection(t *testing.T) {
	cfg := config.Database{
		Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "kilasflow.db"),
		MaxOpenConns: 25, MaxIdleConns: 25,
	}

	db, err := Open(context.Background(), cfg, discardLogger())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	sqlDB, err := db.DB.DB()
	if err != nil {
		t.Fatalf("access the underlying sql.DB: %v", err)
	}
	if got := sqlDB.Stats().MaxOpenConnections; got != 1 {
		t.Errorf("MaxOpenConnections = %d, want the SQLite pin of 1", got)
	}
}

// A pool nobody sized is bounded rather than unlimited.
//
// database/sql reads SetMaxOpenConns(0) as "no limit", so passing an unset
// config.Database straight through — which every caller that builds one by hand
// does — used to leave a PostgreSQL handle willing to open as many backends as
// the server would accept.
func TestAnUnsizedPoolIsBoundedRatherThanUnlimited(t *testing.T) {
	open, idle := config.Database{Driver: "postgres"}.PoolSize(0)
	if open <= 0 {
		t.Errorf("PoolSize() open = %d, which database/sql reads as unlimited", open)
	}
	if idle <= 0 {
		t.Errorf("PoolSize() idle = %d, which keeps no connection at all", idle)
	}
}

// Migration coverage lives in migrate_test.go; the schema is no longer built
// from the models this package is handed.

// SQLite ends a file name at #, so it would fill another file than the one that
// SQLitePath guards, without WAL and without foreign keys.
func TestOpenSQLiteRefusesAPathItWouldCutShort(t *testing.T) {
	dir := t.TempDir()
	_, err := Open(context.Background(), config.Database{Driver: "sqlite", DSN: filepath.Join(dir, "data#1", "kilasflow.db")}, discardLogger())
	if err == nil || !strings.Contains(err.Error(), "contains #") || !strings.Contains(err.Error(), filepath.Join(dir, "data")+`"`) {
		t.Fatalf("Open() error = %v, want the # and the file that was made before", err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Fatalf("Open() left %v behind", left)
	}
}

// A WAL that a large run grew is cut back when SQLite starts it over, so that
// later saves do not write over pages that have to be read first.
func TestTheWALIsCutBackAfterALargeWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kilasflow.db")
	db, err := Open(context.Background(), config.Database{Driver: "sqlite", DSN: path}, discardLogger())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	write := func(statement string) int64 {
		t.Helper()
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
		wal, err := os.Stat(path + "-wal")
		if err != nil {
			t.Fatal(err)
		}
		return wal.Size()
	}
	write("CREATE TABLE texts (text BLOB)")
	if size := write("INSERT INTO texts VALUES (zeroblob(20000000))"); size < 20_000_000 {
		t.Fatalf("the WAL has %d bytes after a write of 20 MB", size)
	}
	if size := write("INSERT INTO texts VALUES ('small')"); size > 8<<20 {
		t.Errorf("the WAL still has %d bytes once it was started over", size)
	}
}

// A transaction that reads before it writes waits for another program's write
// lock as any write does. It used to fail at once.
func TestATransactionWaitsForAnotherProgramsWrite(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "kilasflow.db")
	open := func() *DB {
		db, err := Open(context.Background(), config.Database{Driver: "sqlite", DSN: path}, discardLogger())
		if err != nil {
			t.Fatalf("Open() error = %v", err)
		}
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	ours, other := open(), open()
	if err := ours.Exec("CREATE TABLE counts (n INTEGER); INSERT INTO counts VALUES (1)").Error; err != nil {
		t.Fatal(err)
	}
	add := func() error {
		return ours.Transaction(func(tx *gorm.DB) error {
			var n int
			if err := tx.Raw("SELECT n FROM counts").Scan(&n).Error; err != nil {
				return err
			}
			return tx.Exec("UPDATE counts SET n = ?", n+1).Error
		})
	}
	lock := other.Begin()
	if err := lock.Exec("UPDATE counts SET n = 5").Error; err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(300*time.Millisecond, func() { lock.Commit() })
	if err := add(); err != nil {
		t.Fatalf("the transaction ended with %v, want it to wait", err)
	}
	var n int
	if err := ours.Raw("SELECT n FROM counts").Scan(&n).Error; err != nil || n != 6 {
		t.Errorf("n = %d, %v; want 6, one more than the other program wrote", n, err)
	}

	// One that waits too long is known for what it is.
	if err := ours.Exec("PRAGMA busy_timeout = 20").Error; err != nil {
		t.Fatal(err)
	}
	lock = other.Begin()
	defer lock.Rollback()
	if err := lock.Exec("UPDATE counts SET n = 5").Error; err != nil {
		t.Fatal(err)
	}
	if err := add(); !Locked(fmt.Errorf("add: %w", err)) {
		t.Errorf("error = %v, want one known as a lock", err)
	}
	if err := ours.Exec("no such statement").Error; err == nil || Locked(err) {
		t.Errorf("a syntax error (%v) was taken for a lock", err)
	}
}
