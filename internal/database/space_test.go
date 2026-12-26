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

func TestRefusedIsOnlyWhatIsSurelyNotWritten(t *testing.T) {
	_, unconnected := pgconn.Connect(t.Context(), "postgres://nobody@127.0.0.1:1/none?sslmode=disable&connect_timeout=2")
	for name, test := range map[string]struct {
		err  error
		want bool
	}{
		"no connection":         {fmt.Errorf("queue: %w", unconnected), true},
		"a standby":             {&pgconn.PgError{Code: "25006"}, true},
		"a full disk":           {&pgconn.PgError{Code: "53100"}, true},
		"a connection lost":     {io.ErrUnexpectedEOF, false},
		"a server that stops":   {&pgconn.PgError{Code: "57P01"}, false},
		"a write it can't take": {&pgconn.PgError{Code: "22003"}, false},
	} {
		if got := database.Refused(test.err); got != test.want {
			t.Errorf("%s: Refused(%v) = %v, want %v", name, test.err, got, test.want)
		}
	}
}
