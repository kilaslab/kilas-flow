package database

import (
	"database/sql"
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// sqliteReaders is how many reads SQLite serves at once, beside the one
// connection that writes.
const sqliteReaders = 4

// readers sends every query that stands alone to connections of its own.
//
// In WAL mode a reader works from the state of the last commit and neither
// waits for the writer nor holds it up. With one connection for everything, a
// page that lists runs waited for every write queued before it, and the other
// way round. Only statements outside a transaction move: one that reads and
// then writes needs both to see the same state, and two connections would
// refuse each other's (SQLITE_BUSY). A read after a write sees it, because the
// write was committed before its call returned.
//
// The connections are read only, so a statement sent here by mistake fails and
// changes nothing.
type readers struct {
	pool   *sql.DB
	writer gorm.ConnPool
}

func (readers) Name() string { return "kilasflow:sqlite_readers" }

func (readers readers) Initialize(db *gorm.DB) error {
	if err := db.Callback().Query().Before("gorm:query").Register("kilasflow:read", readers.route); err != nil {
		return fmt.Errorf("route queries: %w", err)
	}
	if err := db.Callback().Row().Before("gorm:row").Register("kilasflow:read", readers.route); err != nil {
		return fmt.Errorf("route rows: %w", err)
	}
	return nil
}

func (readers readers) route(db *gorm.DB) {
	if db.Error != nil || db.DryRun || db.Statement.ConnPool != readers.writer {
		return
	}
	// Written by hand, it can be anything: UPDATE ... RETURNING is a query too.
	// Built by GORM, it is a SELECT.
	if text := strings.TrimSpace(db.Statement.SQL.String()); text != "" && (len(text) < 7 || !strings.EqualFold(text[:6], "SELECT")) {
		return
	}
	db.Statement.ConnPool = readers.pool
}
