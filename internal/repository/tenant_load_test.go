package repository_test

import (
	"context"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// The per-tenant load the metrics read: queued runs and top-level runs in
// progress, each counted per tenant, a tenant with none of either absent.
func TestTheTenantLoadCountsQueuedAndInProgressRunsPerTenant(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		busy := limitedTenant(t, db, "drv-load-busy", "")
		quiet := limitedTenant(t, db, "drv-load-quiet", "")
		busyFlow := limitsWorkflow(t, db, busy, "drv_load_busy_wf")
		quietFlow := limitsWorkflow(t, db, quiet, "drv_load_quiet_wf")
		executions := repository.NewExecutionStore(db.DB)

		queueRuns(t, executions, busy, busyFlow.ID, 3)
		queueRuns(t, executions, quiet, quietFlow.ID, 1)

		// Fair claiming hands the first run to busy (oldest), the second to
		// quiet (idle), so each tenant ends with one run in progress.
		for _, worker := range []string{"w1", "w2"} {
			if _, ok := claim(t, executions, worker); !ok {
				t.Fatalf("claim by %s found nothing", worker)
			}
		}

		queued, err := executions.QueuedByTenant(ctx)
		if err != nil {
			t.Fatalf("QueuedByTenant() error = %v", err)
		}
		if queued[busy.ID] != 2 {
			t.Errorf("queued[%s] = %d, want 2", busy.ID, queued[busy.ID])
		}
		if count, present := queued[quiet.ID]; present {
			t.Errorf("queued[%s] = %d, want the tenant absent once its only run was claimed", quiet.ID, count)
		}

		// QueuedFor reads one tenant's queue: claimed runs and other tenants'
		// runs are not counted, and a tenant with nothing queued is zero.
		for tenant, want := range map[repository.TenantScope]int64{busy: 2, quiet: 0} {
			got, err := executions.QueuedFor(ctx, tenant)
			if err != nil || got != want {
				t.Errorf("QueuedFor(%s) = %d, %v; want %d", tenant.ID, got, err, want)
			}
		}
		if _, err := executions.QueuedFor(ctx, repository.TenantScope{}); err == nil {
			t.Error("QueuedFor() with no tenant must be refused")
		}

		inProgress, err := executions.InProgressByTenant(ctx)
		if err != nil {
			t.Fatalf("InProgressByTenant() error = %v", err)
		}
		if inProgress[busy.ID] != 1 || inProgress[quiet.ID] != 1 {
			t.Errorf("inProgress = %v, want one run each for %s and %s", inProgress, busy.ID, quiet.ID)
		}
	})
}
