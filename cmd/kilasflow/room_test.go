package main

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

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
			lookAndSweep(t, keeper)
			if keeper.Full() || strings.Contains(log.String(), "the disk runs low") {
				t.Errorf("an empty disk counts as full or low: %s", &log)
			}
			disk.Free = 10 << 20
			lookAndSweep(t, keeper)
			lookAndSweep(t, keeper)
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
	lookAndSweep(t, keeper)
	lookAndSweep(t, keeper)
	if keeper.Full() {
		t.Error("a quiet server with 200 MB left takes nothing")
	}
	for range 2 {
		disk.Free -= 25 << 20
		lookAndSweep(t, keeper)
	}
	if !keeper.Full() {
		t.Error("150 MB are left, 100 MB a second come in, and the server still takes more")
	}
	// The flood is still there when nothing more is written because nothing is taken.
	for range 2 * roomMemory {
		lookAndSweep(t, keeper)
	}
	if !keeper.Full() {
		t.Error("the server takes more after it has taken nothing for a while, and made no room meanwhile")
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
	lookAndSweep(t, keeper)
	if keeper.Full() {
		t.Error("the database has 400 MB of unused pages and the server still takes nothing")
	}
}

// Room inside the database file does not help where nothing can be written beside it.
func TestTheJournalNeedsRoomOfItsOwn(t *testing.T) {
	var log bytes.Buffer
	keeper, disk := testRoomKeeper(t, config.On, true, &log)
	disk.Free = 200 << 20
	lookAndSweep(t, keeper)
	keeper.unused.Store(5 << 30)
	disk.Free = 40 << 20
	if keeper.Full() {
		t.Error("40 MB are free beside 5 GB inside the file, and the server takes nothing")
	}
	disk.Free = 20 << 20
	if !keeper.Full() {
		t.Error("20 MB are free, and the server takes more, which its journal cannot hold")
	}
	lookAndSweep(t, keeper)
	if !strings.Contains(log.String(), "the disk runs low") {
		t.Errorf("webhooks are turned away and the log does not say why: %s", &log)
	}
}

// Where the newest runs are what fills the disk, they go too, down to one of each
// tenant. Where it is something else, they stay.
func TestTheNewestRunsGoWhenTheyFillTheDisk(t *testing.T) {
	for name, test := range map[string]struct {
		size int
		shut bool
	}{
		"runs fill it":           {13 << 20, false},
		"something else does it": {1 << 20, true},
	} {
		t.Run(name, func(t *testing.T) {
			var log bytes.Buffer
			keeper, disk := testRoomKeeper(t, config.On, true, &log)
			if err := keeper.db.Connection(func(tx *gorm.DB) error {
				for _, statement := range []string{"PRAGMA foreign_keys = OFF",
					fmt.Sprintf(`WITH RECURSIVE runs(n) AS (SELECT 10 UNION ALL SELECT n + 1 FROM runs WHERE n < 21)
						INSERT INTO executions (id, tenant_id, workflow_id, workflow_version_id, status, trigger, input, output, error, started_at, finished_at)
						SELECT 'run' || n, 'default', 'wf', 'v', 'succeeded', 'webhook', '', zeroblob(%d), '', '2026-01-01 00:00:' || n || '+00:00', '2026-01-01 00:00:' || n || '+00:00' FROM runs`, test.size),
					"PRAGMA foreign_keys = ON"} {
					if err := tx.Exec(statement).Error; err != nil {
						return err
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if err := keeper.db.Exec("PRAGMA wal_checkpoint(TRUNCATE)").Error; err != nil {
				t.Fatal(err)
			}
			disk.Free = 50 << 20
			if _, err := keeper.enough(t.Context()); err != nil {
				t.Fatal(err)
			}
			if !keeper.Full() {
				t.Fatal("the disk does not count as full")
			}
			// The newest hundred stay while the disk may be full for a moment only.
			if pruned, err := keeper.sweep(t.Context()); err != nil || pruned > 0 {
				t.Fatalf("sweep() = %d, %v at once", pruned, err)
			}
			keeper.shut.Store(roomShut + 1)
			if _, err := keeper.sweep(t.Context()); err != nil {
				t.Fatal(err)
			}
			var left []string
			if err := keeper.db.Raw("SELECT id FROM executions ORDER BY started_at").Scan(&left).Error; err != nil {
				t.Fatal(err)
			}
			for range stuckTries {
				if _, err := keeper.sweep(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			if said := strings.Contains(log.String(), "does not help"); said != test.shut {
				t.Errorf("the log says that something else fills the disk = %v: %s", said, &log)
			}
			if keeper.Full() != test.shut || test.shut && len(left) != 12 || len(left) < 1 || left[len(left)-1] != "run21" {
				t.Errorf("full = %v with the runs %v", keeper.Full(), left)
			}
		})
	}
}

// Some network disks report no room at all and take everything.
func TestADiskThatOnlySaysItIsFullIsNotBelieved(t *testing.T) {
	folder := t.TempDir()
	if !writable(folder) {
		t.Error("a folder on a disk with room is not writable")
	}
	if left, err := os.ReadDir(folder); err != nil || len(left) != 0 {
		t.Errorf("the try left %v behind", left)
	}
	if writable(filepath.Join(folder, "none")) {
		t.Error("a folder that is not there is writable")
	}
}

// lookAndSweep waits for the sweep that a look begins.
func lookAndSweep(t *testing.T, keeper *roomKeeper) {
	t.Helper()
	keeper.look(t.Context())
	for keeper.sweeping.Load() {
		time.Sleep(time.Millisecond)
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
