package repository_test

import (
	"context"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// A burst from one tenant does not hold every worker: once each tenant with
// queued work has a run in progress, the next claim goes to the least loaded
// tenant, however much newer its run is (FEAT-rdfjh1, fair claiming). The old
// global oldest-first queue would have handed the second worker the bursting
// tenant's second run.
func TestClaimingGoesToTheLeastLoadedTenantFirst(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		burst := limitedTenant(t, db, "drv-fair-burst", "")
		quiet := limitedTenant(t, db, "drv-fair-quiet", "")
		burstFlow := limitsWorkflow(t, db, burst, "drv_fair_burst_wf")
		quietFlow := limitsWorkflow(t, db, quiet, "drv_fair_quiet_wf")
		executions := repository.NewExecutionStore(db.DB)

		burstRuns := queueRuns(t, executions, burst, burstFlow.ID, 4)
		quietRuns := queueRuns(t, executions, quiet, quietFlow.ID, 1)

		// Both tenants are idle: the oldest queued run goes first.
		first, ok := claim(t, executions, "w1")
		if !ok || first.ID != burstRuns[0] {
			t.Fatalf("first claim = (%s, %v), want the oldest run %s", first.ID, ok, burstRuns[0])
		}
		// The burst tenant now has one run in progress and the quiet tenant
		// none, so the quiet tenant's newer run is next.
		second, ok := claim(t, executions, "w2")
		if !ok || second.ID != quietRuns[0] {
			t.Fatalf("second claim = (%s, %v), want the idle tenant's run %s ahead of the burst", second.ID, ok, quietRuns[0])
		}
		// Only the burst tenant has queued work left: it drains in order.
		for index, want := range burstRuns[1:] {
			next, ok := claim(t, executions, "w3")
			if !ok || next.ID != want {
				t.Fatalf("burst claim %d = (%s, %v), want %s", index+1, next.ID, ok, want)
			}
		}
		if extra, ok := claim(t, executions, "w4"); ok {
			t.Fatalf("an empty queue handed out %s", extra.ID)
		}
	})
}

// Fairness orders queued runs only. A run whose worker died already holds its
// tenant's slot, so reclaiming it is not put behind a less loaded tenant's
// newer queued run.
func TestAReclaimIsNotPutBehindALessLoadedTenant(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		busy := limitedTenant(t, db, "drv-fair-busy", "")
		idle := limitedTenant(t, db, "drv-fair-idle", "")
		busyFlow := limitsWorkflow(t, db, busy, "drv_fair_busy_wf")
		idleFlow := limitsWorkflow(t, db, idle, "drv_fair_idle_wf")
		executions := repository.NewExecutionStore(db.DB)

		busyRuns := queueRuns(t, executions, busy, busyFlow.ID, 2)
		for _, want := range busyRuns {
			if claimed, ok := claim(t, executions, "w1"); !ok || claimed.ID != want {
				t.Fatalf("claim = (%s, %v), want %s", claimed.ID, ok, want)
			}
		}
		idleRuns := queueRuns(t, executions, idle, idleFlow.ID, 1)

		// The busy tenant's first worker dies: its lease runs out.
		expired := time.Now().UTC().Add(-time.Minute)
		if err := db.DB.WithContext(context.Background()).Table(db.DB.NamingStrategy.TableName("executions")).
			Where("id = ?", busyRuns[0]).Update("lease_expires_at", expired).Error; err != nil {
			t.Fatalf("expire the lease: %v", err)
		}

		reclaimed, ok := claim(t, executions, "w2")
		if !ok || reclaimed.ID != busyRuns[0] {
			t.Fatalf("claim = (%s, %v), want the expired run %s reclaimed first", reclaimed.ID, ok, busyRuns[0])
		}
		next, ok := claim(t, executions, "w3")
		if !ok || next.ID != idleRuns[0] {
			t.Fatalf("claim = (%s, %v), want the idle tenant's run %s", next.ID, ok, idleRuns[0])
		}
	})
}
