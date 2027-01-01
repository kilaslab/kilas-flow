package main

import (
	"context"
	"errors"
	"io/fs"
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
	roomSpare = 128 << 20
	// roomWritten is what the journal has to have, whatever the database file has left
	// inside: each change goes there first.
	roomWritten = 24 << 20
	// roomMemory is how many looks a flood is remembered for, and roomShut for how many
	// more while nothing new may begin: its runs can't go at once, and it is still there
	// when the server takes calls again.
	roomMemory = 40
	roomShut   = 240
	// roomWarnAgain is how long the log is spared the same warning.
	roomWarnAgain = time.Hour
	// roomLongestRest is how long a sweep that found nothing to delete is followed by
	// none.
	roomLongestRest = 30 * time.Second
	// stuckTries is after how many sweeps without effect the log says so.
	stuckTries = 20
)

// roomKept is how many of its newest runs each tenant keeps. The later ones count only
// once nothing new could begin for a minute (roomShut), and only where the runs are what
// fills the disk.
var roomKept = []int{100, 10, 1}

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
	// payloads is where files of runs are kept, and files the same when that is on
	// another disk.
	payloads string
	files    string
	// deletes is off where the operator has not chosen it. Then the keeper warns.
	deletes bool
	at      func(path string) (database.Room, bool)

	// unused is how much of the database file held nothing at the last look.
	unused atomic.Int64
	// spare is how much has to be free for something new to begin.
	spare atomic.Int64
	// left is what there was at the last look, and taken how much less each of the
	// last looks found.
	left  int64
	taken [roomMemory]int64
	looks int
	// shut is how many looks in a row found nothing new may begin.
	shut     atomic.Int64
	sweeping atomic.Bool
	// rested is when the next sweep may begin, in Unix nanoseconds.
	rested atomic.Int64
	warned time.Time
	// helpless is how many sweeps in a row could not help. Only sweeps use it and
	// toldStuck, and there is one at a time.
	helpless  int
	toldStuck time.Time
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
	keeper := &roomKeeper{db: db, store: store, log: log, database: filepath.Dir(file), journal: file + "-wal", at: database.RoomAt, payloads: cfg.Binary.Root,
		deletes: cfg.Execution.MakeRoom == config.On || cfg.Execution.MakeRoom == config.Auto && newDefaults(ctx)}
	room, known := keeper.at(keeper.database)
	if !known {
		return nil
	}
	if room.Free == 0 && writable(keeper.database) {
		// Some network disks say so. Believing them would turn every webhook away.
		log.Warn("the disk of the database says that it is full and can be written all the same, so this server does not look after it: set execution.retention_runs",
			"folder", keeper.database)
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
	return slices.ContainsFunc(keeper.folders(), func(folder string) bool {
		missing, _ := keeper.missing(folder)
		return missing > 0
	})
}

// missing is how much room a folder lacks for something new to begin, and whether room
// inside the database file would do.
func (keeper *roomKeeper) missing(folder string) (bytes int64, inside bool) {
	room, known := keeper.room(folder)
	spare := min(max(keeper.spare.Load(), roomSpare), wanted(room)/2)
	switch {
	case !known || room.Free >= spare:
		return 0, false
	case folder != keeper.database:
		return spare - room.Free, false
	}
	// What the file has left inside is filled before it grows, as long as the journal
	// has room. It writes over what it holds.
	journal, _ := keeper.at(folder)
	journal.Free += keeper.journalSize()
	if needed := min(roomWritten, wanted(room)/4); journal.Free < needed {
		return needed - journal.Free, false
	}
	return max(spare-keeper.unused.Load(), 0), true
}

func (keeper *roomKeeper) journalSize() int64 {
	journal, err := os.Stat(keeper.journal)
	if err != nil {
		return 0
	}
	return journal.Size()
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
		room.Free = max(room.Free-keeper.journalSize(), 0)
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
	if enough && !keeper.Full() {
		return
	}
	if time.Since(keeper.warned) >= roomWarnAgain {
		keeper.warned = time.Now()
		keeper.warn()
	}
	if !keeper.deletes || time.Now().UnixNano() < keeper.rested.Load() || !keeper.sweeping.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer keeper.sweeping.Store(false)
		began := time.Now()
		pruned, err := keeper.sweep(ctx)
		if err != nil {
			keeper.failed(ctx, err)
		}
		if pruned > 0 {
			keeper.helpless = 0
			keeper.log.Info("deleted the oldest finished runs to make room", "executions", pruned)
			return
		}
		// A server with nothing to delete does not look for it all the time.
		keeper.rested.Store(time.Now().Add(min(max(20*time.Since(began), time.Second), roomLongestRest)).UnixNano())
	}()
}

// sweep deletes the oldest finished runs until there is room. Where nothing new could
// begin for a while, it goes on to the newer ones.
func (keeper *roomKeeper) sweep(ctx context.Context) (int, error) {
	total := 0
	for index, keep := range roomKept {
		full := keeper.Full()
		if index > 0 && (!full || keeper.shut.Load() <= roomShut) {
			break
		}
		if full {
			if helps, err := keeper.runsFillIt(ctx, index > 0); err != nil || !helps {
				if err == nil && total == 0 {
					keeper.stuck()
				}
				return total, err
			}
		}
		pruned, err := keeper.store.PruneForRoom(ctx, keep, func(ctx context.Context) (bool, error) {
			enough, err := keeper.enough(ctx)
			return enough || index > 0 && !keeper.Full(), err
		}, keeper.discard)
		total += pruned
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

// stuck says in the log why a server takes no webhooks and does nothing about it. Runs
// that ended just now can't go yet, so it waits for a few tries.
func (keeper *roomKeeper) stuck() {
	if keeper.helpless++; keeper.helpless < stuckTries || time.Since(keeper.toldStuck) < roomWarnAgain {
		return
	}
	keeper.toldStuck = time.Now()
	keeper.log.Error("the disk is full and deleting finished runs does not help, so webhooks are answered with 503 until somebody makes room", "folder", keeper.database)
}

// runsFillIt says whether deleting runs helps, and with enough, whether it could make
// all the room that is missing. Where something else has filled the disk, they stay.
func (keeper *roomKeeper) runsFillIt(ctx context.Context, enough bool) (bool, error) {
	for _, folder := range keeper.folders() {
		missing, inside := keeper.missing(folder)
		if missing == 0 {
			continue
		}
		bytes := int64(0)
		if inside && enough {
			var err error
			if bytes, err = keeper.store.PrunableBytes(ctx); err != nil {
				return false, err
			}
		}
		if folder == keeper.files || keeper.files == "" {
			bytes += sizeOf(keeper.payloads)
		}
		if bytes == 0 && !inside || enough && bytes < missing {
			return false, nil
		}
	}
	return true, nil
}

// sizeOf is how much the files under a folder hold.
func sizeOf(folder string) int64 {
	total := int64(0)
	if folder == "" {
		return 0
	}
	_ = filepath.WalkDir(folder, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil // Deleted meanwhile.
		}
		if info, err := entry.Info(); err == nil && info.Mode().IsRegular() {
			total += info.Size()
		}
		return nil
	})
	return total
}

// writable says whether a folder takes a megabyte.
func writable(folder string) bool {
	file, err := os.CreateTemp(folder, ".kilasflow-room-*")
	if err != nil {
		return false
	}
	_, err = file.Write(make([]byte, 1<<20))
	err = errors.Join(err, file.Sync(), file.Close(), os.Remove(file.Name()))
	return err == nil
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
	shut := keeper.shut.Load() + 1
	if !keeper.Full() {
		shut = 0
	}
	keeper.shut.Store(shut)
	if keeper.looks > 0 && (shut == 0 || shut > roomShut || keeper.left-left > slices.Max(keeper.taken[:])) {
		keeper.taken[keeper.looks%roomMemory] = keeper.left - left
		keeper.looks++
	}
	keeper.looks = max(keeper.looks, 1)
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
