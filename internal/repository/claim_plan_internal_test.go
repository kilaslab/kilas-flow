package repository

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
)

// Every statement a claim runs reads an index on PostgreSQL, however long the
// history and however deep one tenant's backlog.
//
// The load test (e2e/loadtest) found the claim getting slower as the queue
// grew: the fair-claiming pick grouped every queued row (a sequential scan of
// the table, 11.9 ms a claim at 2,600 queued runs), and the candidate select,
// one OR across the queued and the expired-lease halves, had PostgreSQL read
// every execution the tenant had ever run. This seeds the shape that showed it
// — a long finished history, one tenant with thousands of queued runs, a few
// quiet tenants with one each, some runs in progress — and checks the plan of
// each statement as the server receives it, spelled by the code that sends it.
func TestThePostgresClaimStatementsReadIndexesNotTheTable(t *testing.T) {
	dsn := os.Getenv("KILASFLOW_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set KILASFLOW_TEST_POSTGRES_DSN to run against PostgreSQL")
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := database.Open(context.Background(), config.Database{Driver: "postgres", DSN: dsn}, quiet)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, quiet); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	seedClaimPlanBacklog(t, db.DB)

	now := time.Now().UTC()
	statements := []struct {
		name  string
		build func(tx *gorm.DB) *gorm.DB
		index string
	}{
		{"fair tenant pick", func(tx *gorm.DB) *gorm.DB {
			var picked []string
			return fairClaimTenantQuery(tx, nil, true).Scan(&picked)
		}, "idx_executions_queued_tenant"},
		{"fair tenant pick with a tenant excluded", func(tx *gorm.DB) *gorm.DB {
			var picked []string
			return fairClaimTenantQuery(tx, []string{"drv-plan-noisy"}, true).Scan(&picked)
		}, "idx_executions_queued_tenant"},
		{"older queued run of another tenant", func(tx *gorm.DB) *gorm.DB {
			var found []string
			return olderElsewhereQuery(tx, []string{"drv-plan-noisy"}, now.Add(-24*time.Hour), ClaimOf{Except: []string{"one"}, NotOf: []string{"two"}}, true).Scan(&found)
		}, "idx_executions_queued_tenant"},
		{"queued run of the picked tenant's other workflows", func(tx *gorm.DB) *gorm.DB {
			var row executionModel
			return ClaimOf{NotOf: []string{"drv-plan-noisy_wf"}, QueuedBy: now}.scope(claimQueuedQuery(tx, "drv-plan-noisy", nil)).First(&row)
		}, "idx_executions_queued_tenant"},
		{"queued run of the picked tenant", func(tx *gorm.DB) *gorm.DB {
			var row executionModel
			return claimQueuedQuery(tx, "drv-plan-noisy", nil).First(&row)
		}, "idx_executions_queued_tenant"},
		{"oldest queued run of any tenant", func(tx *gorm.DB) *gorm.DB {
			var row executionModel
			return claimQueuedQuery(tx, "", nil).First(&row)
		}, ""},
		{"whether there is work at all", func(tx *gorm.DB) *gorm.DB {
			var waiting bool
			return claimWorkWaitingQuery(tx, now).Scan(&waiting)
		}, "idx_executions"},
		{"expired lease", func(tx *gorm.DB) *gorm.DB {
			var row executionModel
			return claimExpiredQuery(tx, nil, now, true, true).First(&row)
		}, ""},
		{"expired lease with other attempts to come", func(tx *gorm.DB) *gorm.DB {
			var row executionModel
			return claimExpiredQuery(tx, nil, now, true, false).First(&row)
		}, ""},
		{"another run's last attempt", func(tx *gorm.DB) *gorm.DB {
			var underWay bool
			return tx.Raw("SELECT EXISTS ("+lastAttemptUnderWay(tx)+")", now, now).Scan(&underWay)
		}, ""},
	}
	for _, statement := range statements {
		t.Run(statement.name, func(t *testing.T) {
			sql := db.DB.ToSQL(statement.build)
			var lines []string
			if err := db.DB.Raw("EXPLAIN " + sql).Scan(&lines).Error; err != nil {
				t.Fatalf("EXPLAIN %s: %v", sql, err)
			}
			plan := strings.Join(lines, "\n")
			if strings.Contains(plan, "Seq Scan on executions") {
				t.Errorf("the plan scans the executions table:\n%s\n%s", sql, plan)
			}
			if statement.index != "" && !strings.Contains(plan, statement.index) {
				t.Errorf("the plan does not use %s:\n%s\n%s", statement.index, sql, plan)
			}
			if !strings.Contains(plan, "Index") {
				t.Errorf("the plan reads no index:\n%s\n%s", sql, plan)
			}
		})
	}

	// And the pick is the one fair claiming promises: the noisy tenant has
	// a run in progress and the quiet ones none, so a quiet tenant is next,
	// the one whose run has waited longest.
	tenant, ok, err := fairClaimTenant(db.DB, nil)
	if err != nil || !ok {
		t.Fatalf("fairClaimTenant = (%q, %v, %v)", tenant, ok, err)
	}
	if tenant != "drv-plan-quiet-1" {
		t.Errorf("fairClaimTenant picked %q, want drv-plan-quiet-1, the idle tenant with the oldest queued run", tenant)
	}
}

func seedClaimPlanBacklog(t *testing.T, db *gorm.DB) {
	t.Helper()
	cleanup := func() {
		db.Exec(`DELETE FROM executions WHERE tenant_id LIKE 'drv-plan-%'`)
		db.Exec(`DELETE FROM workflow_versions WHERE tenant_id LIKE 'drv-plan-%'`)
		db.Exec(`DELETE FROM workflows WHERE tenant_id LIKE 'drv-plan-%'`)
	}
	cleanup()
	t.Cleanup(cleanup)

	tenants := []string{"drv-plan-noisy"}
	for n := 1; n <= 20; n++ {
		tenants = append(tenants, fmt.Sprintf("drv-plan-quiet-%d", n))
	}
	insert := func(id, tenant, status, startedAgo string, finished bool, lease string) string {
		finishedAt := "NULL"
		if finished {
			finishedAt = "now() - " + startedAgo
		}
		return fmt.Sprintf(`INSERT INTO executions (id, tenant_id, workflow_id, workflow_version_id, status, trigger,
       trigger_node_id, parent_execution_id, input, output, error, started_at, finished_at,
       lease_owner, lease_expires_at, cancellation_requested_at)
     SELECT %[1]s, %[2]s, %[2]s || '_wf', %[2]s || '_ver', '%[3]s', 'manual', 'manual', '',
       '\x7b7d'::bytea, '\x7b7d'::bytea, '\x7b7d'::bytea, now() - %[4]s, %[5]s, '', %[6]s, NULL`,
			id, tenant, status, startedAgo, finishedAt, lease)
	}
	statements := []string{}
	for _, tenant := range tenants {
		statements = append(statements,
			fmt.Sprintf(`INSERT INTO workflows (id, tenant_id, name, active, latest_revision, active_version_id, created_at, updated_at)
     VALUES ('%[1]s_wf', '%[1]s', 'Plan', false, 1, '', now(), now())`, tenant),
			fmt.Sprintf(`INSERT INTO workflow_versions (id, tenant_id, workflow_id, revision, schema_version, definition, created_at)
     VALUES ('%[1]s_ver', '%[1]s', '%[1]s_wf', 1, 1, '\x7b7d'::bytea, now())`, tenant),
		)
	}
	statements = append(statements,
		// A long finished history, mostly the noisy tenant's.
		insert(`'drv_plan_done_' || n`, `'drv-plan-noisy'`, "succeeded", `(n || ' seconds')::interval`, true, "NULL")+
			` FROM generate_series(1, 20000) AS n`,
		// Its backlog: thousands of queued runs, all older than the quiet ones'.
		insert(`'drv_plan_backlog_' || n`, `'drv-plan-noisy'`, "queued", `((3000 + n) || ' seconds')::interval`, false, "NULL")+
			` FROM generate_series(1, 3000) AS n`,
		// Runs in progress, all the noisy tenant's, leases still current.
		insert(`'drv_plan_running_' || n`, `'drv-plan-noisy'`, "running", `(n || ' seconds')::interval`, false, "now() + interval '1 minute'")+
			` FROM generate_series(1, 8) AS n`,
		// One queued run per quiet tenant; quiet-1's has waited longest.
		insert(`'drv_plan_quiet_' || n`, `'drv-plan-quiet-' || n`, "queued", `((100 - n) || ' seconds')::interval`, false, "NULL")+
			` FROM generate_series(1, 20) AS n`,
		`ANALYZE executions`,
	)
	for _, statement := range statements {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatalf("seed the backlog: %v\n%s", err, statement)
		}
	}
}
