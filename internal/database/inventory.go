package database

import (
	"fmt"
	"log/slog"

	"github.com/kilaslab/kilas-flow/migrations"
)

// Tables names, without the prefix, every table that this build's migrations
// make for a driver, and the one that records them, which never has a prefix.
func Tables(driver string) (prefixed []string, versions string, err error) {
	all, err := loadMigrations(migrations.FS, driver)
	if err != nil {
		return nil, "", err
	}
	seen := map[string]bool{}
	for _, one := range all {
		for _, table := range one.createdTables() {
			if !seen[table] {
				seen[table] = true
				prefixed = append(prefixed, table)
			}
		}
	}
	return prefixed, schemaMigrationsTable, nil
}

// NewestVersion is the schema version that this build brings a database to.
func NewestVersion(driver string) (int64, error) {
	all, err := loadMigrations(migrations.FS, driver)
	if err != nil {
		return 0, err
	}
	if len(all) == 0 {
		return 0, fmt.Errorf("this build of kilasflow carries no %s migrations", driver)
	}
	return all[len(all)-1].version, nil
}

// Versions are the schema version of a database, which is 0 for an empty one, and
// the one that Migrate would bring it to. It writes nothing.
func Versions(db *DB) (now, newest int64, err error) {
	if newest, err = NewestVersion(db.Dialector.Name()); err != nil {
		return 0, 0, err
	}
	if !db.Migrator().HasTable(schemaMigrationsTable) {
		return 0, newest, nil
	}
	applied, err := appliedVersions(db)
	if err != nil {
		return 0, 0, err
	}
	return highestVersion(applied), newest, nil
}

// Quiet is a logger for a command that says itself what it did.
func Quiet() *slog.Logger { return slog.New(slog.DiscardHandler) }
