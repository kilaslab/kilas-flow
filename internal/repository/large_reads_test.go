package repository_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// readBytes is about how much memory a call took, garbage included.
func readBytes(call func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	call()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

const largeText = 4 << 20

func largeJSON() json.RawMessage {
	return append(append([]byte(`{"text":"`), bytes.Repeat([]byte("x"), largeText)...), `"}`...)
}

// A page of runs is a page of summaries: what the runs read and wrote stays in
// the database, however much it is.
func TestAPageOfRunsLeavesTheirDataInTheDatabase(t *testing.T) {
	db := openWaitsSQLite(t)
	ctx := context.Background()
	var tenant repository.TenantScope
	var store *repository.GORMExecutionStore
	for index := range 3 {
		var record execution.Record
		tenant, store, record = queueAndClaimWaitFixture(t, db, "large-tenant", fmt.Sprintf("large_wf_%d", index))
		finished := time.Now().UTC()
		record.Status, record.Output, record.FinishedAt = execution.StatusSucceeded, largeJSON(), &finished
		if _, err := store.UpdateRuntime(ctx, tenant, record); err != nil {
			t.Fatalf("UpdateRuntime() error = %v", err)
		}
	}
	var page repository.ExecutionPage
	var err error
	if took := readBytes(func() { page, err = store.List(ctx, tenant, repository.ExecutionFilter{}) }); took > largeText/4 {
		t.Errorf("a page of 3 runs of %d bytes took %d bytes", largeText, took)
	}
	if err != nil || len(page.Records) != 3 {
		t.Fatalf("List() = %d records, %v", len(page.Records), err)
	}
	for _, record := range page.Records {
		if record.Status != execution.StatusSucceeded || record.FinishedAt == nil || record.WorkflowID == "" || record.Input != nil || record.Output != nil {
			t.Errorf("a summary reads %+v", record)
		}
		if whole, err := store.Get(ctx, tenant, record.ID); err != nil || len(whole.Output) < largeText || len(whole.Input) == 0 {
			t.Errorf("the run itself has %d bytes of output, %v", len(whole.Output), err)
		}
	}
}

// Ending a wait needs a few fields of its row. The checkpoint holds all the data
// of the run, and a sweep ends the waits of every tenant.
func TestEndingAWaitLeavesTheCheckpointInTheDatabase(t *testing.T) {
	ctx := context.Background()
	for name, end := range map[string]func(*repository.GORMExecutionStore, string, uint, time.Time) (repository.Wait, execution.Record, error){
		"answered": func(store *repository.GORMExecutionStore, token string, _ uint, _ time.Time) (repository.Wait, execution.Record, error) {
			return store.ResumeWait(ctx, "", repository.HashWaitToken(token), json.RawMessage(`[[{"json":{}}]]`), time.Now().UTC())
		},
		"its timer": func(store *repository.GORMExecutionStore, _ string, id uint, late time.Time) (repository.Wait, execution.Record, error) {
			return store.SettleExpiredWait(ctx, id, repository.ExpiredResolution{Requeue: true, ResumeOutput: json.RawMessage(`[[{"json":{}}]]`)}, late)
		},
		"its deadline": func(store *repository.GORMExecutionStore, _ string, id uint, late time.Time) (repository.Wait, execution.Record, error) {
			return store.SettleExpiredWait(ctx, id, repository.ExpiredResolution{}, late)
		},
	} {
		t.Run(name, func(t *testing.T) {
			db := openWaitsSQLite(t)
			tenant, store, record := queueAndClaimWaitFixture(t, db, "large-wait", "large_wait_wf")
			const token = "test-token-for-a-large-wait-1"
			large := largeJSON()
			expires := time.Now().UTC().Add(time.Hour)
			var parked repository.Wait
			var err error
			if parked, _, err = store.SuspendExecution(ctx, tenant, repository.SuspendWaitParams{
				ExecutionID: record.ID, LeaseOwner: record.LeaseOwner, WorkflowID: record.WorkflowID, NodeID: "approve", Mode: "approval",
				TokenHash: repository.HashWaitToken(token), ResumeToken: token, Checkpoint: large, RunCount: 2, ExpiresAt: expires,
			}); err != nil {
				t.Fatalf("SuspendExecution() error = %v", err)
			}
			late := expires.Add(time.Minute)
			var due []repository.Wait
			took := readBytes(func() {
				if due, err = store.ListExpiredWaits(ctx, late, repository.Wait{}, 0); err == nil {
					_, _, err = end(store, token, parked.ID, late)
				}
			})
			if err != nil || len(due) != 1 {
				t.Fatalf("%d waits due, %v", len(due), err)
			}
			if took > largeText/4 {
				t.Errorf("it took %d bytes, with a checkpoint of %d", took, len(large))
			}
			if due[0].ID != parked.ID || due[0].ExecutionID != record.ID || due[0].NodeID != "approve" || due[0].Mode != "approval" || due[0].Checkpoint != nil {
				t.Errorf("the wait due reads %+v", due[0])
			}
			if stored, err := store.WaitCheckpoint(ctx, parked.ID); err != nil || !bytes.Equal(stored, large) {
				t.Errorf("its checkpoint has %d bytes, %v; want the %d stored", len(stored), err, len(large))
			}
		})
	}
	store := repository.NewExecutionStore(openWaitsSQLite(t).DB)
	if _, err := store.WaitCheckpoint(ctx, 99); err != repository.ErrWaitNotFound {
		t.Errorf("no such wait: %v", err)
	}
}
