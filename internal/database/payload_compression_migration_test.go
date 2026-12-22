package database

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/migrations"
)

const payloadCompressionMigration = "payload_compression"

// The statements are strings inside a DO block, and a table prefix has to
// reach them there as well.
func TestPayloadCompressionFollowsTheTablePrefix(t *testing.T) {
	all, err := loadMigrations(migrations.FS, "postgres")
	if err != nil {
		t.Fatal(err)
	}
	names := definedIdentifiers(all)
	for _, one := range all {
		if one.name != payloadCompressionMigration {
			continue
		}
		for _, statement := range append(one.up, one.down...) {
			prefixed := prefixStatement(statement, "kf_", names)
			for _, table := range []string{"executions", "execution_node_runs", "execution_waits"} {
				if !strings.Contains(prefixed, `ALTER TABLE "kf_`+table+`"`) || strings.Contains(prefixed, `"`+table+`"`) {
					t.Errorf("%s is not prefixed everywhere in:\n%s", table, prefixed)
				}
			}
		}
		return
	}
	t.Fatalf("no migration is named %s", payloadCompressionMigration)
}

// Execution payloads are written with lz4 where the server has it, and with
// its default again after a rollback.
func TestExecutionPayloadsAreCompressedWithLZ4OnPostgres(t *testing.T) {
	db := openPostgres(t)
	var offered bool
	if err := db.Raw(`SELECT COALESCE((SELECT 'lz4' = ANY(enumvals) FROM pg_settings WHERE name = 'default_toast_compression'), false)`).Scan(&offered).Error; err != nil {
		t.Fatal(err)
	}
	if err := Migrate(db, discardLogger()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if !offered {
		t.Skip("this server has no lz4; the migration kept its default and did not fail")
	}
	columns := func() (count int) {
		if err := db.Raw(`SELECT count(*) FROM pg_attribute WHERE attcompression = 'l' AND attrelid IN (?::regclass, ?::regclass, ?::regclass)`,
			quoteIdentifier("postgres", "executions"), quoteIdentifier("postgres", "execution_node_runs"),
			quoteIdentifier("postgres", "execution_waits")).Scan(&count).Error; err != nil {
			t.Fatal(err)
		}
		return count
	}
	if got := columns(); got != 10 {
		t.Errorf("%d columns are written with lz4, want 10", got)
	}
	rollBackBelow(t, db, payloadCompressionMigration)
	if got := columns(); got != 0 {
		t.Errorf("%d columns are written with lz4 after a rollback, want 0", got)
	}
	if err := Migrate(db, discardLogger()); err != nil {
		t.Fatalf("Migrate again: %v", err)
	}
	if got := columns(); got != 10 {
		t.Errorf("%d columns are written with lz4 after migrating again, want 10", got)
	}
}
