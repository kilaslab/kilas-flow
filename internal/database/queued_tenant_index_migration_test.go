package database

import (
	"path/filepath"
	"testing"
)

// The claim names this index on SQLite, where a query fails without it. The first
// migration after v0.1.0 is the usage ledger.
func TestAnInstallOfTheFirstReleaseGetsTheIndexThatTheClaimNames(t *testing.T) {
	for _, prefix := range []string{"", "kf_"} {
		db := openPrefixedSQLite(t, filepath.Join(t.TempDir(), "kilasflow.db"), prefix)
		if err := Migrate(db, discardLogger()); err != nil {
			t.Fatal(err)
		}
		look := func() error {
			return db.Exec("SELECT tenant_id FROM " + prefix + "executions INDEXED BY " + prefix + "idx_executions_queued_tenant WHERE status = 'queued'").Error
		}
		rollBackBelow(t, db, "usage_ledger")
		if look() == nil {
			t.Error("the index was there in the first release already, so this shows nothing")
		}
		if err := Migrate(db, discardLogger()); err != nil {
			t.Fatal(err)
		}
		if err := look(); err != nil {
			t.Errorf("after the upgrade with the prefix %q: %v", prefix, err)
		}
	}
}
