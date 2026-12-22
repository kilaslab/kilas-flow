package repository

import (
	"context"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
)

// openClaimPostgres opens and migrates the PostgreSQL named by
// KILASFLOW_TEST_POSTGRES_DSN. Row locks are only real there: the SQLite
// driver drops FOR UPDATE SKIP LOCKED.
func openClaimPostgres(t *testing.T) *database.DB {
	t.Helper()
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
	return db
}

// claimRow is one execution seedClaimRows writes, started startedAgo before
// now; a run in progress holds a lease that has run out when leaseExpired.
type claimRow struct {
	id, tenant, status string
	startedAgo         time.Duration
	leaseExpired       bool
}

// seedClaimRows writes one workflow per tenant and one execution per row, and
// removes every row of a tenant under prefix afterwards.
func seedClaimRows(t *testing.T, db *gorm.DB, prefix string, rows []claimRow) {
	t.Helper()
	cleanup := func() {
		db.Exec(`DELETE FROM executions WHERE tenant_id LIKE ?`, prefix+"%")
		db.Exec(`DELETE FROM workflow_versions WHERE tenant_id LIKE ?`, prefix+"%")
		db.Exec(`DELETE FROM workflows WHERE tenant_id LIKE ?`, prefix+"%")
	}
	cleanup()
	t.Cleanup(cleanup)
	seen := map[string]bool{}
	now := time.Now().UTC()
	for _, row := range rows {
		if !seen[row.tenant] {
			seen[row.tenant] = true
			for _, statement := range []string{
				`INSERT INTO workflows (id, tenant_id, name, active, latest_revision, active_version_id, created_at, updated_at)
				 VALUES (? || '_wf', ?, 'Claim order', false, 1, '', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`,
				`INSERT INTO workflow_versions (id, tenant_id, workflow_id, revision, schema_version, definition, created_at)
				 VALUES (? || '_ver', ?, ? || '_wf', 1, 1, '\x7b7d'::bytea, CURRENT_TIMESTAMP)`,
			} {
				args := []any{row.tenant, row.tenant}
				if len(args) < countPlaceholders(statement) {
					args = append(args, row.tenant)
				}
				if err := db.Exec(statement, args...).Error; err != nil {
					t.Fatalf("seed the workflow of %s: %v", row.tenant, err)
				}
			}
		}
		var lease any
		leaseOwner := ""
		if row.status != "queued" {
			leaseOwner = "dead-worker/lease"
			lease = now.Add(time.Minute)
			if row.leaseExpired {
				lease = now.Add(-time.Minute)
			}
		}
		if err := db.Exec(`INSERT INTO executions (id, tenant_id, workflow_id, workflow_version_id, status, trigger,
			trigger_node_id, parent_execution_id, input, output, error, started_at, finished_at,
			lease_owner, lease_expires_at, cancellation_requested_at)
			VALUES (?, ?, ? || '_wf', ? || '_ver', ?, 'manual', 'manual', '',
			'\x7b7d'::bytea, '\x7b7d'::bytea, '\x7b7d'::bytea, ?, NULL, ?, ?, NULL)`,
			row.id, row.tenant, row.tenant, row.tenant, row.status, now.Add(-row.startedAgo), leaseOwner, lease).Error; err != nil {
			t.Fatalf("seed %s: %v", row.id, err)
		}
	}
}

func countPlaceholders(statement string) int {
	count := 0
	for _, r := range statement {
		if r == '?' {
			count++
		}
	}
	return count
}

// pickCandidate runs nextClaimCandidate in a transaction it leaves open, so the
// caller decides how long its lock is held.
func pickCandidate(t *testing.T, db *gorm.DB, preferred string, fair bool) (executionModel, *gorm.DB) {
	t.Helper()
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatalf("begin: %v", tx.Error)
	}
	t.Cleanup(func() { tx.Rollback() })
	candidate, ok, err := nextClaimCandidate(tx, preferred, fair, nil, time.Now().UTC())
	if err != nil || !ok {
		t.Fatalf("nextClaimCandidate = (%s, %v, %v)", candidate.ID, ok, err)
	}
	return candidate, tx
}

// A claim locks only the row it takes. Reclaiming an expired lease used to
// lock the tenant's queued run beside it until the claim committed, so a
// second worker found every row locked and came back empty with a run waiting.
func TestAClaimLocksOnlyTheRowItTakes(t *testing.T) {
	db := openClaimPostgres(t)
	seedClaimRows(t, db.DB, "drv-lock-", []claimRow{
		{id: "drv_lock_expired", tenant: "drv-lock-a", status: "running", startedAgo: 10 * time.Minute, leaseExpired: true},
		{id: "drv_lock_queued", tenant: "drv-lock-a", status: "queued", startedAgo: time.Minute},
	})

	first, held := pickCandidate(t, db.DB, "drv-lock-a", true)
	if first.ID != "drv_lock_expired" {
		t.Fatalf("first candidate = %s, want the older expired lease", first.ID)
	}

	// While the first claim is still open, a second worker gets the queued run.
	store := NewExecutionStore(db.DB)
	record, _, found, err := store.ClaimNext(context.Background(), "second-worker", time.Now().Add(time.Minute))
	if err != nil {
		t.Fatalf("ClaimNext: %v", err)
	}
	if !found || record.ID != "drv_lock_queued" {
		t.Fatalf("second claim = (%s, %v), want drv_lock_queued while the first claim holds only its own row", record.ID, found)
	}
	held.Rollback()
}

// Claim order is the single query's: the older of the preferred tenant's
// queued run and an expired lease, and any tenant's queued run only when
// neither is free.
func TestTheClaimCandidateKeepsTheClaimOrder(t *testing.T) {
	db := openClaimPostgres(t)
	seedClaimRows(t, db.DB, "drv-order-", []claimRow{
		{id: "drv_order_other_queued", tenant: "drv-order-other", status: "queued", startedAgo: 9 * time.Minute},
		{id: "drv_order_preferred_queued", tenant: "drv-order-preferred", status: "queued", startedAgo: 5 * time.Minute},
		{id: "drv_order_expired", tenant: "drv-order-other", status: "running", startedAgo: 4 * time.Minute, leaseExpired: true},
	})

	cases := []struct {
		name      string
		preferred string
		fair      bool
		lock      []string
		want      string
	}{
		{"the preferred tenant's run, older than the expired lease", "drv-order-preferred", true, nil, "drv_order_preferred_queued"},
		{"the expired lease when the preferred run is taken, not another tenant's queued run", "drv-order-preferred", true,
			[]string{"drv_order_preferred_queued"}, "drv_order_expired"},
		{"any tenant's queued run when nothing else is free", "drv-order-preferred", true,
			[]string{"drv_order_preferred_queued", "drv_order_expired"}, "drv_order_other_queued"},
		{"the oldest of all without fair claiming", "", false, nil, "drv_order_other_queued"},
		{"the next oldest when the oldest queued run is taken", "", false,
			[]string{"drv_order_other_queued"}, "drv_order_preferred_queued"},
		{"the expired lease when both older queued runs are taken", "", false,
			[]string{"drv_order_other_queued", "drv_order_preferred_queued"}, "drv_order_expired"},
		{"a newer queued run when the expired lease is taken", "", false,
			[]string{"drv_order_other_queued", "drv_order_expired"}, "drv_order_preferred_queued"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			holder := db.DB.Begin()
			defer holder.Rollback()
			for _, id := range c.lock {
				var locked []string
				if err := holder.Raw(`SELECT id FROM executions WHERE id = ? FOR UPDATE`, id).Scan(&locked).Error; err != nil || len(locked) != 1 {
					t.Fatalf("lock %s: %v (%d rows)", id, err, len(locked))
				}
			}
			got, tx := pickCandidate(t, db.DB, c.preferred, c.fair)
			tx.Rollback()
			if got.ID != c.want {
				t.Errorf("candidate = %s, want %s", got.ID, c.want)
			}
		})
	}
}
