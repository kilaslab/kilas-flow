package main

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

const (
	// roomLook is how often the disk is looked at. A flood of large webhooks can
	// write 200 MB a second, and the look asks the system alone.
	roomLook = 250 * time.Millisecond
	// roomMost is the room a large disk is kept to.
	roomMost = 1 << 30
	// roomSpare is what always stays free, as a database on a full disk cannot even
	// delete.
	roomSpare = 64 << 20
	// roomMemory is how many looks a flood is remembered for.
	roomMemory = 40
	// roomWarnAgain is how long the log is spared the same warning.
	roomWarnAgain = time.Hour
)

// roomKeeper keeps the disk of a SQLite database from filling up with runs; see
// execution.make_room.
type roomKeeper struct {
	db      *gorm.DB
	store   *repository.GORMExecutionStore
	discard func(tenantID, executionID string) error
	log     *slog.Logger
	// database is the folder the database file is in, and journal is what SQLite
	// writes beside it first.
	database string
	journal  string
	// files is where payloads are kept, when that is on another disk.
	files string
	// deletes is off where the operator has not chosen it. Then the keeper warns.
	deletes bool
	at      func(path string) (database.Room, bool)

	// unused is how much of the database file held nothing at the last look.
	unused atomic.Int64
	// spare is how much has to be free for something new to begin.
	spare atomic.Int64
	// left is what there was at the last look, and taken how much less each of the
	// last looks found.
	left     int64
	taken    [roomMemory]int64
	looks    int
	sweeping atomic.Bool
	warned   time.Time
}

// newRoomKeeper returns nil where there is no disk to look after: the database is on a
// server, or in memory.
func newRoomKeeper(ctx context.Context, cfg config.Config, newDefaults func(context.Context) bool, db *gorm.DB, store *repository.GORMExecutionStore, log *slog.Logger) *roomKeeper {
	if db.Dialector.Name() != "sqlite" {
		if cfg.Execution.MakeRoom == config.On {
			log.Warn("execution.make_room does nothing with PostgreSQL, whose disk this server cannot see: set execution.retention_runs")
		}
		return nil
	}
	file, err := database.SQLitePath(cfg.Database.DSN)
	if err != nil || file == "" {
		return nil
	}
	keeper := &roomKeeper{db: db, store: store, log: log, database: filepath.Dir(file), journal: file + "-wal", at: database.RoomAt,
		deletes: cfg.Execution.MakeRoom == config.On || cfg.Execution.MakeRoom == config.Auto && newDefaults(ctx)}
	if _, known := keeper.at(keeper.database); !known {
		return nil
	}
	if cfg.Binary.Root != "" && !database.SameDisk(keeper.database, cfg.Binary.Root) {
		keeper.files = cfg.Binary.Root
	}
	if keeper.deletes {
		log.Info("when this disk runs low, the oldest finished runs are deleted to make room; execution.make_room=false keeps them all")
	}
	return keeper
}

// Full says that there is hardly any room left, so that nothing new should begin. It
// looks at the disk each time, which takes a microsecond: what is between two looks of
// the keeper can be the last of the room.
//
// A server that deletes nothing takes whatever it took before.
func (keeper *roomKeeper) Full() bool {
	if keeper == nil || !keeper.deletes {
		return false
	}
	for _, folder := range keeper.folders() {
		room, known := keeper.room(folder)
		spare := min(max(keeper.spare.Load(), roomSpare), wanted(room)/2)
		if !known || room.Free >= spare {
			continue
		}
		if folder != keeper.database || keeper.unused.Load() < spare {
			return true
		}
	}
	return false
}

func (keeper *roomKeeper) folders() []string {
	if keeper.files == "" {
		return []string{keeper.database}
	}
	return []string{keeper.database, keeper.files}
}

// wanted is how much room a disk is kept to.
func wanted(room database.Room) int64 { return min(room.Total*2/5, roomMost) }

// room is how much there is in a folder. What the journal holds is still to be
// written to the database file, which takes as much room again.
func (keeper *roomKeeper) room(folder string) (database.Room, bool) {
	room, known := keeper.at(folder)
	if known && folder == keeper.database {
		if journal, err := os.Stat(keeper.journal); err == nil {
			room.Free = max(room.Free-journal.Size(), 0)
		}
	}
	return room, known
}

// start looks after the disk until ctx ends. discard removes what a run stored beside
// the database.
func (keeper *roomKeeper) start(ctx context.Context, discard func(tenantID, executionID string) error) {
	if keeper == nil {
		return
	}
	keeper.discard = discard
	go func() {
		ticker := time.NewTicker(roomLook)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				keeper.look(ctx)
			}
		}
	}()
}

// look notes how much room there is, and begins to make some where there is too
// little. That goes on beside the looks: in a flood the last of the room is gone
// before one sweep has ended.
func (keeper *roomKeeper) look(ctx context.Context) {
	enough, err := keeper.enough(ctx)
	if err != nil {
		keeper.failed(ctx, err)
		return
	}
	keeper.measure()
	if enough {
		return
	}
	if time.Since(keeper.warned) >= roomWarnAgain {
		keeper.warned = time.Now()
		keeper.warn()
	}
	if !keeper.deletes || !keeper.sweeping.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer keeper.sweeping.Store(false)
		pruned, err := keeper.store.PruneForRoom(ctx, keeper.enough, keeper.discard)
		if err != nil {
			keeper.failed(ctx, err)
		}
		if pruned > 0 {
			keeper.log.Info("deleted the oldest finished runs to make room", "executions", pruned)
		}
	}()
}

// measure works out what has to stay free. A server under a flood has a few hundred
// megabytes on the way to its disk when it stops taking more, and a quiet one next to
// nothing, so it is what the fastest of the last looks would take in three seconds.
func (keeper *roomKeeper) measure() {
	left := keeper.unused.Load()
	for _, folder := range keeper.folders() {
		room, _ := keeper.room(folder)
		left += room.Free
	}
	if keeper.looks > 0 {
		keeper.taken[keeper.looks%roomMemory] = keeper.left - left
	}
	keeper.looks++
	keeper.left = left
	keeper.spare.Store(slices.Max(keeper.taken[:]) * int64(3*time.Second/roomLook))
}

func (keeper *roomKeeper) warn() {
	room, _ := keeper.room(keeper.database)
	if keeper.deletes {
		keeper.log.Warn("the disk runs low, so the oldest finished runs are being deleted; execution.make_room=false keeps them all",
			"folder", keeper.database, "free_bytes", room.Free)
		return
	}
	keeper.log.Warn("the disk runs low. Set execution.make_room=true to have the oldest finished runs deleted when it does, or execution.retention to keep runs for a while only",
		"folder", keeper.database, "free_bytes", room.Free)
}

func (keeper *roomKeeper) failed(ctx context.Context, err error) {
	if ctx.Err() == nil {
		keeper.log.Error("making room on the disk", "error", err)
	}
}

// enough says whether there is room.
func (keeper *roomKeeper) enough(ctx context.Context) (bool, error) {
	for _, folder := range keeper.folders() {
		room, known := keeper.room(folder)
		if !known || room.Free >= wanted(room) {
			continue
		}
		if folder != keeper.database {
			return false, nil
		}
		unused, err := database.UnusedPages(ctx, keeper.db)
		if err != nil {
			return false, err
		}
		keeper.unused.Store(unused)
		if room.Free+unused < wanted(room) {
			return false, nil
		}
	}
	return true, nil
}
