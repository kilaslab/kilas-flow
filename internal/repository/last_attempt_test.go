package repository_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// killWorkers ends the lease of every run in progress, as a server that died
// ago leaves them.
func killWorkers(t *testing.T, db *database.DB, tenant repository.TenantScope, ago time.Duration) {
	t.Helper()
	if err := db.DB.Table(db.DB.NamingStrategy.TableName("executions")).
		Where("tenant_id = ? AND status IN ('running', 'cancelling')", tenant.ID).
		Update("lease_expires_at", time.Now().UTC().Add(-ago)).Error; err != nil {
		t.Fatalf("expire the leases: %v", err)
	}
}

// claimAll takes everything that is to be had, as a server's workers do.
func claimAll(t *testing.T, executions *repository.GORMExecutionStore) []execution.Record {
	t.Helper()
	var taken []execution.Record
	for {
		record, ok := claim(t, executions, "worker")
		if !ok {
			return taken
		}
		taken = append(taken, record)
	}
}

// One run brings the server down each time. The others were only there when it
// happened, and they end well.
func TestARunIsNotGivenUpForTheCrashesOfAnother(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		tenant := limitedTenant(t, db, "drv-last-attempt", "")
		flow := limitsWorkflow(t, db, tenant, "drv_last_attempt_wf")
		executions := repository.NewExecutionStore(db.DB)
		runs := queueRuns(t, executions, tenant, flow.ID, 4)
		poison := runs[1]

		if taken := claimAll(t, executions); len(taken) != 4 {
			t.Fatalf("the first server took %d runs, want 4", len(taken))
		}
		killWorkers(t, db, tenant, time.Second)
		if taken := claimAll(t, executions); len(taken) != 4 {
			t.Fatalf("the second server took %d runs, want all 4 again", len(taken))
		}
		killWorkers(t, db, tenant, time.Second)

		// The last attempts, one by one. The server dies with the poisoned run
		// and comes back.
		crashes := 0
		for range 10 {
			taken := claimAll(t, executions)
			if len(taken) == 0 {
				break
			}
			if len(taken) != 1 {
				t.Fatalf("%d runs make their last attempt side by side, want one at a time", len(taken))
			}
			if taken[0].ID == poison {
				crashes++
				killWorkers(t, db, tenant, time.Second)
				continue
			}
			finish(t, executions, tenant, taken[0])
		}
		if crashes != 1 {
			t.Errorf("the poisoned run was started %d times after the second crash, want once", crashes)
		}
		for _, id := range runs {
			record, err := executions.Get(context.Background(), tenant, id)
			if err != nil {
				t.Fatalf("Get(%s) error = %v", id, err)
			}
			want := execution.StatusSucceeded
			if id == poison {
				want = execution.StatusFailed
			}
			if record.Status != want {
				t.Errorf("run %s ended %q, want %q", id, record.Status, want)
			}
		}
	})
}

// A last attempt that takes hours keeps nobody waiting for longer than a few
// minutes, and a new run or a cancelled one not at all.
func TestALongLastAttemptDoesNotHoldTheOthersBack(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		tenant := limitedTenant(t, db, "drv-long-attempt", "")
		flow := limitsWorkflow(t, db, tenant, "drv_long_attempt_wf")
		executions := repository.NewExecutionStore(db.DB)
		runs := queueRuns(t, executions, tenant, flow.ID, 3)
		for range 2 {
			if taken := claimAll(t, executions); len(taken) != 3 {
				t.Fatalf("took %d runs, want 3", len(taken))
			}
			killWorkers(t, db, tenant, time.Second)
		}
		if _, err := executions.Cancel(context.Background(), tenant, runs[2]); err != nil {
			t.Fatalf("Cancel() error = %v", err)
		}
		taken := claimAll(t, executions)
		if len(taken) != 2 || taken[0].ID != runs[0] || taken[1].ID != runs[2] {
			t.Fatalf("took %+v, want the oldest run and the cancelled one", taken)
		}
		fresh := queueRuns(t, executions, tenant, flow.ID, 1)
		if taken := claimAll(t, executions); len(taken) != 1 || taken[0].ID != fresh[0] {
			t.Fatalf("took %+v, want the new run %s", taken, fresh[0])
		}
		if err := db.DB.Table(db.DB.NamingStrategy.TableName("executions")).Where("id = ?", runs[1]).
			Update("lease_expires_at", time.Now().UTC().Add(-6*time.Minute)).Error; err != nil {
			t.Fatalf("age the lease: %v", err)
		}
		if taken := claimAll(t, executions); len(taken) != 1 || taken[0].ID != runs[1] {
			t.Fatalf("took %+v, want %s to have waited long enough", taken, runs[1])
		}
	})
}

// A run that waits is stored where it waits. The crashes before the wait do not
// count after it, and what it did before stays in its history when the server
// dies once more.
func TestAWaitStartsTheAttemptsAgainAndKeepsTheHistory(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant, executions, record := queueAndClaimWaitFixture(t, db, "drv-wait-attempts", "drv_wait_attempts_wf")
		executionsTable := func() int64 {
			var count int64
			if err := db.DB.Table(db.DB.NamingStrategy.TableName("executions")).Where("id = ?", record.ID).Pluck("reclaim_count", &count).Error; err != nil {
				t.Fatalf("read the count: %v", err)
			}
			return count
		}
		for range repository.MaxExecutionReclaims {
			killWorkers(t, db, tenant, time.Second)
			var ok bool
			if record, ok = claim(t, executions, "worker"); !ok {
				t.Fatal("the run was not taken over")
			}
		}
		if stored, err := executions.Get(ctx, tenant, record.ID); err != nil || len(stored.NodeRuns) != 0 {
			t.Fatalf("Get() = %d node runs, %v, want those of the dead worker gone", len(stored.NodeRuns), err)
		}
		step := func(node string, sequence int) {
			t.Helper()
			if _, err := executions.CreateNodeRun(ctx, tenant, execution.NodeRun{
				TenantID: tenant.ID, ExecutionID: record.ID, NodeID: node, Attempt: 1, Sequence: sequence, Status: execution.StatusSucceeded,
				Input: json.RawMessage(`{}`), Output: json.RawMessage(`{}`), StartedAt: time.Now().UTC(), LeaseOwner: record.LeaseOwner,
			}); err != nil {
				t.Fatalf("CreateNodeRun(%s) error = %v", node, err)
			}
		}
		step("manual", 1)
		step("set", 2)
		token, _ := suspendWaitFixture(t, executions, tenant, record, time.Now().Add(time.Hour))
		if count := executionsTable(); count != 0 {
			t.Errorf("a waiting run has %d crashes against it, want none", count)
		}
		if _, _, err := executions.ResumeWait(ctx, tenant.ID, repository.HashWaitToken(token), json.RawMessage(`[[]]`), time.Now()); err != nil {
			t.Fatalf("ResumeWait() error = %v", err)
		}
		for attempt := range 1 + repository.MaxExecutionReclaims {
			var ok bool
			if record, ok = claim(t, executions, "worker"); !ok {
				t.Fatalf("attempt %d after the wait was not taken", attempt+1)
			}
			stored, err := executions.Get(ctx, tenant, record.ID)
			if err != nil {
				t.Fatalf("Get() error = %v", err)
			}
			if len(stored.NodeRuns) != 2 || stored.NodeRuns[0].NodeID != "manual" || stored.NodeRuns[1].NodeID != "set" {
				t.Fatalf("attempt %d starts with %d node runs, want the two from before the wait", attempt+1, len(stored.NodeRuns))
			}
			step("approve", 3)
			killWorkers(t, db, tenant, time.Second)
		}
		if _, ok := claim(t, executions, "worker"); ok {
			t.Error("the run was taken once more than allowed")
		}
		if stored, err := executions.Get(ctx, tenant, record.ID); err != nil || stored.Status != execution.StatusFailed || len(stored.NodeRuns) != 3 {
			t.Errorf("Get() = %s with %d node runs, %v, want it failed with its whole history", stored.Status, len(stored.NodeRuns), err)
		}
	})
}
