package repository

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"
)

func usedOn(t *testing.T, db *gorm.DB, tenant, day string) UsageRow {
	t.Helper()
	usage, err := NewUsageStore(db).Usage(context.Background(), TenantScope{ID: tenant}, UsageQuery{From: day, To: day, Granularity: UsageByDay})
	if err != nil {
		t.Fatalf("Usage() error = %v", err)
	}
	if len(usage.Executions) != 1 {
		t.Fatalf("Usage() = %+v, want one row", usage.Executions)
	}
	return usage.Executions[0]
}

// Runs of one tenant that end together do not wait for each other to meter
// themselves, and none is lost or counted twice.
func TestRunsThatEndTogetherMeterThemselvesWithoutWaiting(t *testing.T) {
	db := openClaimPostgres(t).DB
	const tenant, day = "drv-usage-shares", "2026-12-14"
	row := usageDayModel{TenantID: tenant, Day: day, Trigger: "webhook", Status: "succeeded", Executions: 1, DurationMs: 5, NodeRuns: 2}
	cleanup := func() {
		db.Exec(`DELETE FROM usage_days WHERE tenant_id = ?`, tenant)
		db.Exec(`DELETE FROM usage_day_shares WHERE tenant_id = ?`, tenant)
	}
	cleanup()
	t.Cleanup(cleanup)

	// Alone, a run uses the day's own row and leaves no share.
	for range 3 {
		if err := db.Transaction(func(tx *gorm.DB) error { return upsertUsageDay(tx, row) }); err != nil {
			t.Fatal(err)
		}
	}
	shares := func() (count int64) {
		db.Model(&usageDayShareModel{}).Where("tenant_id = ?", tenant).Count(&count)
		return
	}
	if shares() != 0 {
		t.Error("runs that ended one after the other left shares")
	}

	// With the row taken by a run that has not committed, the next ones go on.
	first := db.Begin()
	defer first.Rollback()
	if err := upsertUsageDay(first, row); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for range 2 {
		if err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error { return upsertUsageDay(tx, row) }); err != nil {
			t.Fatalf("a run waited for another one's row: %v", err)
		}
	}
	if err := first.Commit().Error; err != nil {
		t.Fatal(err)
	}
	if got := usedOn(t, db, tenant, day); got.Executions != 6 || got.DurationMs != 30 || got.NodeRuns != 12 || shares() == 0 {
		t.Errorf("after 6 runs the ledger says %+v with %d shares", got, shares())
	}

	// Whatever the interleaving, every run counts once.
	var group sync.WaitGroup
	failed := make(chan error, 400)
	for range 16 {
		group.Go(func() {
			for range 25 {
				failed <- db.Transaction(func(tx *gorm.DB) error {
					if err := upsertUsageDay(tx, row); err != nil {
						return err
					}
					return tx.Exec("SELECT pg_sleep(0.001)").Error
				})
			}
		})
	}
	group.Wait()
	close(failed)
	for err := range failed {
		if err != nil {
			t.Fatal(err)
		}
	}
	if got := usedOn(t, db, tenant, day); got.Executions != 406 || got.DurationMs != 2030 || got.NodeRuns != 812 {
		t.Errorf("after 406 runs the ledger says %+v", got)
	}

	// A run that is rolled back is not metered.
	errStop := fmt.Errorf("the run did not end")
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := upsertUsageDay(tx, row); err != nil {
			return err
		}
		return errStop
	}); err != errStop {
		t.Fatal(err)
	}
	if got := usedOn(t, db, tenant, day); got.Executions != 406 {
		t.Errorf("a rolled back run was metered: %+v", got)
	}

	// Going back to the version before folds the shares into the rows. Run in
	// a transaction that is not kept, because the other tests need the table.
	down, err := os.ReadFile(filepath.Join("..", "..", "migrations", "postgres", "000057_usage_day_shares.down.sql"))
	if err != nil {
		t.Fatal(err)
	}
	back := db.Begin()
	defer back.Rollback()
	for _, statement := range strings.Split(string(down), ";\n") {
		if strings.TrimSpace(statement) == "" {
			continue
		}
		if err := back.Exec(statement).Error; err != nil {
			t.Fatalf("run the down migration: %v", err)
		}
	}
	var kept usageDayModel
	if err := back.Where("tenant_id = ?", tenant).Take(&kept).Error; err != nil || kept.Executions != 406 || kept.DurationMs != 2030 || kept.NodeRuns != 812 {
		t.Errorf("after the down migration usage_days holds %+v (%v)", kept, err)
	}
}
