package repository_test

import (
	"context"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// A test run is marked on the run itself, and the mark follows it everywhere a
// host would otherwise see real traffic: the read back, the claim a worker
// runs, a retry of either kind, and a sub-workflow run it calls (FEAT-mh4e8g).
func TestATestRunStaysATestRunThroughClaimRetryAndChild(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := limitedTenant(t, db, "drv-test-runs", "")
		flow := limitsWorkflow(t, db, tenant, "drv_test_runs_wf")
		executions := repository.NewExecutionStore(db.DB)

		ordinary, err := executions.QueueManualRun(ctx, tenant, driverCatalog(), repository.ManualRun{WorkflowID: flow.ID})
		if err != nil {
			t.Fatalf("QueueManualRun() error = %v", err)
		}
		if ordinary.Test {
			t.Fatal("an ordinary manual run reads as a test run")
		}
		finish(t, executions, tenant, mustClaim(t, executions, ordinary.ID))

		trial, err := executions.QueueManualRun(ctx, tenant, driverCatalog(), repository.ManualRun{WorkflowID: flow.ID, Test: true})
		if err != nil {
			t.Fatalf("QueueManualRun(test) error = %v", err)
		}
		if !trial.Test {
			t.Fatal("the queued test run does not read as one")
		}
		stored, err := executions.Get(ctx, tenant, trial.ID)
		if err != nil {
			t.Fatalf("Get() error = %v", err)
		}
		if !stored.Test {
			t.Fatal("the test run read back is not marked as one")
		}
		claimed := mustClaim(t, executions, trial.ID)
		if !claimed.Test {
			t.Fatal("the claimed test run lost its mark, so its node requests would read as real")
		}

		child, _, err := executions.StartChild(ctx, tenant, repository.ChildExecution{
			WorkflowID: flow.ID, ParentExecutionID: claimed.ID, LatestRevision: true,
			LeaseOwner: "w-test", LeaseUntil: time.Now().Add(time.Minute), Test: claimed.Test,
		})
		if err != nil {
			t.Fatalf("StartChild() error = %v", err)
		}
		if !child.Test {
			t.Fatal("the sub-workflow run of a test run is not a test run")
		}
		if storedChild, err := executions.Get(ctx, tenant, child.ID); err != nil || !storedChild.Test {
			t.Fatalf("the child read back: test = %v, err = %v, want a test run", storedChild.Test, err)
		}
		finish(t, executions, tenant, child)
		finish(t, executions, tenant, claimed)

		for _, options := range []repository.RetryOptions{{}, {CurrentRevision: true}} {
			retry, err := executions.QueueRetry(ctx, tenant, stored, options, driverCatalog())
			if err != nil {
				t.Fatalf("QueueRetry(%+v) error = %v", options, err)
			}
			if !retry.Test {
				t.Fatalf("a retry (%+v) of a test run is not a test run", options)
			}
			finish(t, executions, tenant, mustClaim(t, executions, retry.ID))
		}

		ordinaryRetry, err := executions.QueueRetry(ctx, tenant, ordinary, repository.RetryOptions{}, driverCatalog())
		if err != nil {
			t.Fatalf("QueueRetry(ordinary) error = %v", err)
		}
		if ordinaryRetry.Test {
			t.Fatal("a retry of an ordinary run became a test run")
		}
	})
}

// mustClaim claims the next queued run and checks it is the one expected.
func mustClaim(t *testing.T, executions *repository.GORMExecutionStore, id string) execution.Record {
	t.Helper()
	record, ok := claim(t, executions, "w-test")
	if !ok || record.ID != id {
		t.Fatalf("claim = (%s, %v), want %s", record.ID, ok, id)
	}
	return record
}

// A run started in the background under an ID that is stored already is that
// run, also after it finished, and its test mark is not written twice.
func TestQueueingABackgroundRunTwiceStoresItOnce(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := limitedTenant(t, db, "drv-background", "")
		flow := limitsWorkflow(t, db, tenant, "drv_background_wf")
		executions := repository.NewExecutionStore(db.DB)
		call := repository.ChildExecution{
			ExecutionID: "exec_named", WorkflowID: flow.ID, ParentExecutionID: "exec_caller", ParentWorkflowID: flow.ID,
			LatestRevision: true, Queued: true, Test: true,
		}
		for pass := range 3 {
			run, _, err := executions.StartChild(ctx, tenant, call)
			if err != nil || run.ID != "exec_named" {
				t.Fatalf("pass %d: StartChild() = %q, %v", pass, run.ID, err)
			}
			if pass == 1 {
				finish(t, executions, tenant, mustClaim(t, executions, "exec_named"))
			}
		}
		page, err := executions.List(ctx, tenant, repository.ExecutionFilter{WorkflowID: flow.ID})
		if err != nil || len(page.Records) != 1 || page.Records[0].Status != execution.StatusSucceeded {
			t.Fatalf("stored runs = %+v, %v, want the finished one", page.Records, err)
		}
	})
}
