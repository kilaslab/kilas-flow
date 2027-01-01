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

// holdSQLite takes a file for itself until release, with all of it in the file and
// nothing in a log beside it. Whoever opens it meanwhile finds it locked.
//
// The system drops such a lock when this process opens the file a second time and
// closes it again, so nothing else here may do that.
func holdSQLite(ctx context.Context, path string) (release func(), err error) {
	db, err := openSQLite(path, "busy_timeout(0)", "locking_mode(EXCLUSIVE)")
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = db.Close()
			if database.Locked(err) {
				err = errInUse
			}
		}
	}()
	// Leaving the log needs the file for oneself, and folds it in.
	var mode string
	if err := db.QueryRowContext(ctx, "PRAGMA journal_mode=DELETE").Scan(&mode); err != nil {
		return nil, err
	}
	// For its one connection, which is kept: see openSQLite.
	if _, err := db.ExecContext(context.WithoutCancel(ctx), "BEGIN EXCLUSIVE"); err != nil {
		return nil, err
	}
	if err := db.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err != nil {
		return nil, err
	}
	if mode != "delete" {
		return nil, errInUse
	}
	return func() { _ = db.Close() }, nil
}

// sqliteLogs are what SQLite names the files that belong to a database.
var sqliteLogs = []string{"-wal", "-shm", "-journal"}

// credentialsSQLite reads the newest credentials, still sealed.
func credentialsSQLite(ctx context.Context, path, prefix string) (found sealedCredentials, err error) {
	db, err := openSQLite(path)
	if err != nil {
		return found, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	if err := db.QueryRowContext(ctx, found.count(prefix)).Scan(&found.total); err != nil {
		return found, err
	}
	rows, err := db.QueryContext(ctx, found.newest(prefix))
	if err != nil {
		return found, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var one sealedCredential
		if err := rows.Scan(&one.ID, &one.Tenant, &one.Type, &one.Payload); err != nil {
			return found, err
		}
		found.some = append(found.some, one)
	}
	return found, rows.Err()
}
