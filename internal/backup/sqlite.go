package backup

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"

	"github.com/glebarez/sqlite"

	"github.com/kilaslab/kilas-flow/internal/database"
)

// openSQLite opens a file without changing anything about it.
func openSQLite(path string, pragmas ...string) (*sql.DB, error) {
	query := url.Values{}
	for _, pragma := range append([]string{"busy_timeout(30000)", "trusted_schema(0)"}, pragmas...) {
		query.Add("_pragma", pragma)
	}
	db, err := sql.Open(sqlite.DriverName, "file:"+(&url.URL{Path: path}).EscapedPath()+"?"+query.Encode())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// copySQLite writes what a SQLite file holds at this moment into a new one, while
// others go on using it. A plain copy of a file in use can be broken, and lacks what
// is still in its log.
func copySQLite(ctx context.Context, from, to string) (err error) {
	db, err := openSQLite(from)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	// Made beforehand, for nobody else to read: SQLite takes an empty file.
	file, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", to); err != nil {
		_ = os.Remove(to)
		return err
	}
	return nil
}

// checkSQLite reports what is wrong with a file, and which schema version it has.
func checkSQLite(ctx context.Context, path string) (version int64, err error) {
	db, err := openSQLite(path)
	if err != nil {
		return 0, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	var answer string
	if err := db.QueryRowContext(ctx, "PRAGMA quick_check(1)").Scan(&answer); err != nil {
		return 0, fmt.Errorf("the database in the backup is damaged: %w", err)
	}
	if answer != "ok" {
		return 0, fmt.Errorf("the database in the backup is damaged: %s", answer)
	}
	_, versions, err := database.Tables("sqlite")
	if err != nil {
		return 0, err
	}
	if err := db.QueryRowContext(ctx, "SELECT coalesce(max(version), 0) FROM "+versions).Scan(&version); err != nil {
		return 0, fmt.Errorf("the database in the backup is not one of kilasflow: %w", err)
	}
	return version, nil
}

// errInUse is a server that still runs.
var errInUse = errors.New("a server still uses the database: stop every kilasflow process first, then restore")

// settleSQLite makes sure that nobody has the file open, and that all of it is in
// the file and nothing in a log beside it.
func settleSQLite(ctx context.Context, path string) (err error) {
	db, err := openSQLite(path, "busy_timeout(0)")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	// Leaving the log needs the file for oneself, and folds it in.
	var mode string
	if err := db.QueryRowContext(ctx, "PRAGMA journal_mode=DELETE").Scan(&mode); err != nil {
		if database.Locked(err) {
			return errInUse
		}
		return fmt.Errorf("the present database cannot be read (%w): move %s away by hand if it is broken", err, path)
	}
	return nil
}
