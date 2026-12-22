package database_test

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
)

// The database is the file its path names, whatever characters the folder's
// name has: the path is opened as a URI, where # and % mean something. And
// SQLitePath, which keeps a workflow's credential away from this file, names
// the same one.
func TestASQLiteDatabaseIsTheFileItsPathNames(t *testing.T) {
	t.Parallel()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, folder := range []string{"plain", "c#", "100%", "%41", "a b&c", "é"} {
		root := t.TempDir()
		path := filepath.Join(root, folder, "kilasflow.db")
		escaped := strings.NewReplacer("%", "%25", "#", "%23").Replace(path)
		for _, dsn := range []string{path, "file:" + escaped + "?_pragma=busy_timeout(5000)"} {
			named, err := database.SQLitePath(dsn)
			if err != nil || named != path {
				t.Errorf("SQLitePath(%q) = (%q, %v), want %q", dsn, named, err, path)
			}
			db, err := database.Open(context.Background(), config.Database{Driver: "sqlite", DSN: dsn}, quiet)
			if err != nil {
				t.Errorf("Open(%q) error = %v", dsn, err)
				continue
			}
			if err := db.DB.Exec("CREATE TABLE IF NOT EXISTS probe (id INTEGER)").Error; err != nil {
				t.Errorf("write to %q: %v", dsn, err)
			}
			_ = db.Close()
			if info, err := os.Stat(path); err != nil || info.Size() == 0 {
				t.Errorf("%q did not write %s: %v", dsn, path, err)
			}
		}
		entries, err := os.ReadDir(root)
		if err != nil || len(entries) != 1 {
			t.Errorf("a database in %q left %v beside it (%v)", folder, entries, err)
		}
	}
	if _, err := database.SQLitePath("file:/data/%zz.db"); err == nil {
		t.Error("SQLitePath read a name out of a broken escape")
	}
}
