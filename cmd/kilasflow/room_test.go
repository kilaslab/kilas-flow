package main

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// A new server makes room by itself. One whose database was in use before only warns,
// and refuses nothing, unless its operator asks for more.
func TestWhoMakesRoomOnAFullDisk(t *testing.T) {
	for name, test := range map[string]struct {
		mode    config.Automatic
		new     bool
		deletes bool
	}{
		"a new server":                          {config.Auto, true, true},
		"a server that was in use":              {config.Auto, false, false},
		"a server that was in use, switched on": {config.On, false, true},
		"a new server, switched off":            {config.Off, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			var log bytes.Buffer
			keeper, disk := testRoomKeeper(t, test.mode, test.new, &log)
			if said := strings.Contains(log.String(), "execution.make_room=false keeps them all"); said != test.deletes {
				t.Errorf("the log at the start says what happens = %v: %s", said, &log)
			}
			keeper.look(t.Context())
			if keeper.Full() || strings.Contains(log.String(), "the disk runs low") {
				t.Errorf("an empty disk counts as full or low: %s", &log)
			}
			disk.Free = 10 << 20
			keeper.look(t.Context())
			keeper.look(t.Context())
			if keeper.Full() != test.deletes {
				t.Errorf("Full() = %v, want %v", keeper.Full(), test.deletes)
			}
			if count := strings.Count(log.String(), "the disk runs low"); count != 1 || strings.Contains(log.String(), "make_room=true") == test.deletes {
				t.Errorf("the log says: %s", &log)
			}
		})
	}
}

// What has to stay free follows how fast the disk fills, so that a quiet server works
// on with little room and a flood is stopped in time.
func TestAFloodIsStoppedEarlierThanAQuietServer(t *testing.T) {
	keeper, disk := testRoomKeeper(t, config.On, true, &bytes.Buffer{})
	disk.Free = 200 << 20
	keeper.look(t.Context())
	keeper.look(t.Context())
	if keeper.Full() {
		t.Error("a quiet server with 200 MB left takes nothing")
	}
	for range 2 {
		disk.Free -= 25 << 20
		keeper.look(t.Context())
	}
	if !keeper.Full() {
		t.Error("150 MB are left, 100 MB a second come in, and the server still takes more")
	}
	// Once the database file has room of its own, the disk does not matter.
	if err := keeper.db.Exec("CREATE TABLE filled AS SELECT zeroblob(400000000) AS bytes").Error; err != nil {
		t.Fatal(err)
	}
	if err := keeper.db.Exec("DELETE FROM filled").Error; err != nil {
		t.Fatal(err)
	}
	if err := keeper.db.Exec("PRAGMA wal_checkpoint(TRUNCATE)").Error; err != nil {
		t.Fatal(err)
	}
	keeper.look(t.Context())
	if keeper.Full() {
		t.Error("the database has 400 MB of unused pages and the server still takes nothing")
	}
}

func testRoomKeeper(t *testing.T, mode config.Automatic, isNew bool, log *bytes.Buffer) (*roomKeeper, *database.Room) {
	t.Helper()
	cfg := config.Default()
	folder := t.TempDir()
	cfg.Database = config.Database{Driver: "sqlite", DSN: filepath.Join(folder, "kf.db")}
	cfg.Binary.Root = filepath.Join(folder, "files")
	cfg.Execution.MakeRoom = mode
	quiet := slog.New(slog.DiscardHandler)
	db, err := database.Open(t.Context(), cfg.Database, quiet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, quiet); err != nil {
		t.Fatal(err)
	}
	keeper := newRoomKeeper(t.Context(), cfg, func(context.Context) bool { return isNew }, db.DB,
		repository.NewExecutionStore(db.DB), slog.New(slog.NewTextHandler(log, nil)))
	if keeper == nil {
		t.Skip("the room of a disk is not known here")
	}
	disk := &database.Room{Free: 50 << 30, Total: 100 << 30}
	keeper.at = func(string) (database.Room, bool) { return *disk, true }
	return keeper, disk
}
