package database

import (
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/config"
)

// Deleting leaves the file as large as it was, so this is the only sign that there is
// room again. It is asked on a connection of the readers, which must see the last write.
func TestTheUnusedPagesOfADatabaseAreSeenAtOnce(t *testing.T) {
	db, err := Open(t.Context(), config.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "room.db")}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	run := func(statement string) {
		t.Helper()
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	unused := func() int64 {
		t.Helper()
		bytes, err := UnusedPages(t.Context(), db.DB)
		if err != nil {
			t.Fatal(err)
		}
		return bytes
	}
	run("CREATE TABLE filled (bytes BLOB)")
	for range 3 {
		run("INSERT INTO filled VALUES (zeroblob(1000000))")
		if got := unused(); got > 100_000 {
			t.Fatalf("unused after a write = %d", got)
		}
		run("DELETE FROM filled")
		if got := unused(); got < 900_000 {
			t.Fatalf("unused after a delete = %d, want about a megabyte", got)
		}
	}
}

func TestAFolderThatIsNotThereYetSharesTheDiskOfItsParent(t *testing.T) {
	if _, known := RoomAt(t.TempDir()); !known {
		t.Skip("the room of a disk is not known here")
	}
	folder := t.TempDir()
	if !SameDisk(folder, filepath.Join(folder, "files", "deeper")) {
		t.Error("a folder to be made beside the database counts as another disk")
	}
}
