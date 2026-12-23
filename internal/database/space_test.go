package database_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
)

func TestOutOfSpaceKnowsAFullDisk(t *testing.T) {
	t.Parallel()
	db, err := database.Open(context.Background(), config.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "full.db")},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Exec("CREATE TABLE filler (id INTEGER PRIMARY KEY, body BLOB)").Error; err != nil {
		t.Fatal(err)
	}
	refused := db.Exec("INSERT INTO filler (id) VALUES (1), (1)").Error
	if refused == nil || database.OutOfSpace(refused) {
		t.Errorf("a duplicate key (%v) was taken for a full disk", refused)
	}
	// SQLite answers a database at its page limit as it answers a full disk.
	if err := db.Exec("PRAGMA max_page_count = 10").Error; err != nil {
		t.Fatal(err)
	}
	full := db.Exec("INSERT INTO filler (body) VALUES (zeroblob(1000000))").Error
	if full == nil || !database.OutOfSpace(fmt.Errorf("record: %w", full)) {
		t.Errorf("error = %v, want one known as a full disk", full)
	}
	for code, want := range map[string]bool{"53100": true, "23505": false} {
		if got := database.OutOfSpace(fmt.Errorf("record: %w", &pgconn.PgError{Code: code})); got != want {
			t.Errorf("OutOfSpace(PostgreSQL %s) = %v, want %v", code, got, want)
		}
	}
	if database.OutOfSpace(nil) || database.OutOfSpace(errors.New("database or disk is full")) {
		t.Error("an error without a code was taken for a full disk")
	}
}
