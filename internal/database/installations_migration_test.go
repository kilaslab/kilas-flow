package database

import (
	"testing"
	"time"
)

const installationsMigration = "installations"

func TestTheMigrationTellsANewDatabaseFromAUsedOneOnSQLite(t *testing.T) {
	assertInstallationsMigration(t, freshSQLite)
}

func TestTheMigrationTellsANewDatabaseFromAUsedOneOnPostgres(t *testing.T) {
	assertInstallationsMigration(t, openPostgres)
}

// The migration decides once, from what an older server left behind. Every
// server since before 0.1.0 has written the operator tenant when it started,
// so an installation nobody has built anything on yet still counts as used:
// its operator reaches it without a sign-in today and has to tomorrow. One with
// an account, or a key that signed a request in, asked for a sign-in, and goes
// on asking when the setting that said so is lost in the upgrade.
func assertInstallationsMigration(t *testing.T, open func(*testing.T) *DB) {
	now := time.Now().UTC()
	tenant := func(id string) func(*testing.T, *DB) {
		return func(t *testing.T, db *DB) {
			must(t, db.Exec("INSERT INTO tenants (id, name, created_at, updated_at) VALUES (?, ?, ?, ?)", id, id, now, now).Error)
		}
	}
	for _, c := range []struct {
		name  string
		leave func(*testing.T, *DB)
		want  string
	}{
		{"a new database", func(*testing.T, *DB) {}, "setup"},
		{"a server ran here", tenant("operator"), "open"},
		{"an account, from before the operator tenant", func(t *testing.T, db *DB) {
			must(t, db.Exec("INSERT INTO users (id, tenant_id, email, password_hash, name, created_at, updated_at) VALUES ('u1', 'default', 'a@example.com', 'x', '', ?, ?)", now, now).Error)
		}, "required"},
		{"accounts, from a server that asked for a sign-in", func(t *testing.T, db *DB) {
			tenant("operator")(t, db)
			must(t, db.Exec("INSERT INTO users (id, tenant_id, email, password_hash, name, created_at, updated_at) VALUES ('u1', 'default', 'a@example.com', 'x', '', ?, ?)", now, now).Error)
		}, "required"},
		{"an API key that signed a request in", func(t *testing.T, db *DB) {
			tenant("operator")(t, db)
			must(t, db.Exec("INSERT INTO api_keys (id, tenant_id, prefix, secret_hash, label, created_at, last_used_at) VALUES ('k1', 'operator', 'aa', 'x', '', ?, ?)", now, now).Error)
		}, "required"},
		{"an API key nobody has used", func(t *testing.T, db *DB) {
			must(t, db.Exec("INSERT INTO api_keys (id, tenant_id, prefix, secret_hash, label, created_at) VALUES ('k1', 'default', 'aa', 'x', '', ?)", now).Error)
		}, "open"},
		{"a workflow", func(t *testing.T, db *DB) {
			must(t, db.Exec("INSERT INTO workflows (id, tenant_id, name, active, latest_revision, created_at, updated_at) VALUES ('w1', 'default', 'w', ?, 1, ?, ?)", false, now, now).Error)
		}, "open"},
	} {
		t.Run(c.name, func(t *testing.T) {
			db := open(t)
			must(t, Migrate(db, discardLogger()))
			rollBackBelow(t, db, installationsMigration)
			c.leave(t, db)
			must(t, Migrate(db, discardLogger()))

			var states []string
			must(t, db.Raw("SELECT sign_in FROM installations WHERE setup_code = '' AND session_key = ''").Scan(&states).Error)
			if len(states) != 1 || states[0] != c.want {
				t.Fatalf("installations holds %v, want one row in state %q", states, c.want)
			}
		})
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
