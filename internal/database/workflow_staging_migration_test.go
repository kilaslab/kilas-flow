package database

import (
	"fmt"
	"testing"
	"time"
)

const workflowStagingMigration = "workflow_staging"

func TestTheStagingMigrationKeepsWhatIsThereOnSQLite(t *testing.T) {
	assertStagingMigration(t, freshSQLite(t))
}

func TestTheStagingMigrationKeepsWhatIsThereOnPostgres(t *testing.T) {
	assertStagingMigration(t, openPostgres(t))
}

// A workflow, its endpoint, its handle and its key are what they were after the
// upgrade, and production's. Going back leaves nothing of staging that answers.
func assertStagingMigration(t *testing.T, db *DB) {
	t.Helper()
	if err := Migrate(db, discardLogger()); err != nil {
		t.Fatal(err)
	}
	rollBackBelow(t, db, workflowStagingMigration)
	now := time.Now().UTC()
	exec := func(sql string, args ...any) error { return db.Exec(sql, args...).Error }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	count := func(where string) int64 {
		t.Helper()
		var rows int64
		must(db.Raw("SELECT count(*) FROM " + where).Row().Scan(&rows))
		return rows
	}
	workflowRow := func(id, more, values string) error {
		return exec(fmt.Sprintf("INSERT INTO workflows (id, tenant_id, name, active, latest_revision, created_at, updated_at%s) VALUES (?, 'mig-st', 'Orders', true, 1, ?, ?%s)", more, values), id, now, now)
	}
	bindingRow := func(id, route, more, values string) error {
		return exec(fmt.Sprintf("INSERT INTO webhook_bindings (tenant_id, workflow_id, workflow_version_id, node_id, method, route, path, parameters, created_at, api_version, api_pattern, api_key%s) VALUES ('mig-st', ?, 'v', 'in', 'GET', ?, '/v1/users', ?, ?, 'v1', '/v1/users', '/v1/users'%s)", more, values), id, route, []byte("{}"), now)
	}
	keyRow := func(id, more, values string) error {
		return exec(fmt.Sprintf("INSERT INTO endpoint_keys (id, tenant_id, name, prefix, hash, created_at%s) VALUES (?, 'mig-st', ?, ?, ?, ?%s)", more, values), id, id, id, id, now)
	}
	must(workflowRow("mig-st-wf", "", ""))
	must(bindingRow("mig-st-wf", "mig-route-1", "", ""))
	must(keyRow("mig-live", "", ""))
	must(exec("INSERT INTO endpoint_handles (tenant_id, handle, created_at) VALUES ('mig-st', 'migsthandl', ?)", now))

	must(Migrate(db, discardLogger()))
	for where, want := range map[string]int64{
		"workflows WHERE tenant_id = 'mig-st' AND staging_of IS NULL AND active":                           1,
		"webhook_bindings WHERE tenant_id = 'mig-st' AND NOT staging":                                      1,
		"endpoint_keys WHERE tenant_id = 'mig-st' AND NOT staging":                                         1,
		"endpoint_handles WHERE tenant_id = 'mig-st' AND handle = 'migsthandl' AND staging_handle IS NULL": 1,
	} {
		if got := count(where); got != want {
			t.Errorf("after the upgrade: %d of %s, want %d", got, where, want)
		}
	}
	// One endpoint for each side, and one staging side for a workflow.
	must(workflowRow("mig-st-wf~staging", ", staging_of, staging_version_id", ", 'mig-st-wf', 'v'"))
	must(bindingRow("mig-st-wf~staging", "mig-route-2", ", staging", ", true"))
	must(keyRow("mig-test", ", staging", ", true"))
	must(exec("UPDATE endpoint_handles SET staging_handle = 'staging-abcdefgh22223333' WHERE tenant_id = 'mig-st'"))
	if bindingRow("mig-st-wf", "mig-route-3", "", "") == nil || bindingRow("mig-st-wf~staging", "mig-route-4", ", staging", ", true") == nil {
		t.Error("one address on one side belongs to two endpoints")
	}
	if workflowRow("mig-st-second", ", staging_of", ", 'mig-st-wf'") == nil {
		t.Error("a workflow has two staging sides")
	}

	rollBackBelow(t, db, workflowStagingMigration)
	for where, want := range map[string]int64{
		"workflows WHERE tenant_id = 'mig-st' AND active AND deleted_at IS NULL": 1,
		"webhook_bindings WHERE tenant_id = 'mig-st'":                            1,
		"endpoint_keys WHERE tenant_id = 'mig-st'":                               1,
		"endpoint_handles WHERE tenant_id = 'mig-st'":                            1,
	} {
		if got := count(where); got != want {
			t.Errorf("after going back: %d of %s, want %d", got, where, want)
		}
	}
	must(Migrate(db, discardLogger()))
}
