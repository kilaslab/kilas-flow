package database

import (
	"fmt"
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/kilaslab/kilas-flow/migrations"
)

// Two changes can take their numbers in one order and be merged in the other. A
// database that has the higher one already still gets the lower.
func TestAMigrationWithALowerNumberStillRunsOnSQLite(t *testing.T) {
	assertLateMigration(t, freshSQLite(t))
}

func TestAMigrationWithALowerNumberStillRunsOnPostgres(t *testing.T) {
	assertLateMigration(t, openPostgres(t))
}

func assertLateMigration(t *testing.T, db *DB) {
	// The next run on the same PostgreSQL finds none of them.
	tables := []any{"came_first", "came_late"}
	must(t, db.Migrator().DropTable(tables...))
	t.Cleanup(func() { _ = db.Migrator().DropTable(tables...) })
	dialect := db.Dialector.Name()
	shipped, err := loadMigrations(migrations.FS, dialect)
	must(t, err)
	late := shipped[len(shipped)-1].version + 1
	files := func(version int64, table string) fstest.MapFS {
		name := fmt.Sprintf("%s/%06d_%s", dialect, version, table)
		quoted := quoteIdentifier(dialect, table)
		return fstest.MapFS{
			name + ".up.sql":   {Data: []byte("CREATE TABLE " + quoted + " (" + quoteIdentifier(dialect, "id") + " text);\n")},
			name + ".down.sql": {Data: []byte("DROP TABLE " + quoted + ";\n")},
		}
	}
	first := together{migrations.FS, files(late+1, "came_first")}
	both := together{first, files(late, "came_late")}

	must(t, migrateFS(db, first, discardLogger()))
	if db.Migrator().HasTable("came_late") || !db.Migrator().HasTable("came_first") {
		t.Fatal("the first build did not make its own table alone")
	}
	must(t, migrateFS(db, both, discardLogger()))
	applied, err := appliedVersions(db)
	must(t, err)
	if len(applied) != len(shipped)+2 || !db.Migrator().HasTable("came_late") {
		t.Fatalf("%d of %d migrations applied", len(applied), len(shipped)+2)
	}
	// A build without the lower one goes on with a database that has both.
	must(t, migrateFS(db, first, discardLogger()))
}

// together is the files of two sets.
type together struct{ one, other fs.FS }

func (set together) Open(name string) (fs.File, error) {
	if file, err := set.one.Open(name); err == nil {
		return file, nil
	}
	return set.other.Open(name)
}

func (set together) ReadDir(name string) ([]fs.DirEntry, error) {
	entries, err := fs.ReadDir(set.one, name)
	if err != nil {
		return nil, err
	}
	others, err := fs.ReadDir(set.other, name)
	return append(entries, others...), err
}
