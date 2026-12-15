package repository_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// suspendRaceWait parks a fresh execution on a wait with its own token, so the
// PostgreSQL half never meets another test's token on the shared server.
func suspendRaceWait(t *testing.T, db *database.DB, tenantID, workflowID, token string) (*repository.GORMExecutionStore, repository.Wait) {
	t.Helper()
	tenant, store, record := queueAndClaimWaitFixture(t, db, tenantID, workflowID)
	wait, suspended, err := store.SuspendExecution(context.Background(), tenant, repository.SuspendWaitParams{
		ExecutionID: record.ID, LeaseOwner: record.LeaseOwner, WorkflowID: record.WorkflowID,
		NodeID: "approve", Mode: "approval",
		TokenHash: repository.HashWaitToken(token), ResumeToken: token,
		Checkpoint: append([]byte(nil), waitCheckpointFixture...), RunCount: 2, ExpiresAt: time.Now().UTC().Add(time.Hour),
	})
	if err != nil || suspended.Status != execution.StatusWaiting {
		t.Fatalf("SuspendExecution() = (%q, %v), want a waiting execution", suspended.Status, err)
	}
	return store, wait
}

// answerBetweenReadAndWrite makes another answer take the wait at the moment
// the next consume of it is about to be written, after its checks read it
// unconsumed: what a second POST committing in between does on PostgreSQL.
// The write is made through the consuming transaction itself, the only
// connection SQLite has, so it is undone with it if that call refuses.
func answerBetweenReadAndWrite(t *testing.T, db *gorm.DB, waitID uint) {
	t.Helper()
	var once sync.Once
	if err := db.Callback().Update().Before("gorm:update").Register("test:answer_in_between", func(tx *gorm.DB) {
		if tx.Statement.Table != "execution_waits" {
			return
		}
		once.Do(func() {
			if err := tx.Session(&gorm.Session{NewDB: true}).
				Exec("UPDATE execution_waits SET consumed_at = ?, outcome = ? WHERE id = ?", time.Now().UTC(), repository.WaitOutcomeResumed, waitID).Error; err != nil {
				t.Errorf("the answer in between: %v", err)
			}
		})
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}
	t.Cleanup(func() { _ = db.Callback().Update().Remove("test:answer_in_between") })
}

// An answer that loses the race to another is told the wait was already
// answered, not that it was recorded: its conditional write took nothing.
func TestResumeWaitThatLosesTheRaceIsRefusedAsAnswered(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		store, wait := suspendRaceWait(t, db, "drv-wait-race-late", "drv_wait_race_late", "drv-wait-race-late-token-000001")
		answerBetweenReadAndWrite(t, db.DB, wait.ID)
		_, _, err := store.ResumeWait(context.Background(), "", repository.HashWaitToken("drv-wait-race-late-token-000001"),
			json.RawMessage(`{"approved":false}`), time.Now().UTC())
		if !errors.Is(err, repository.ErrWaitConsumed) {
			t.Fatalf("ResumeWait() after another answer took the wait = %v, want ErrWaitConsumed", err)
		}
	})
}

// Two answers posted at once: exactly one resumes the run, and the other is
// told it was already answered.
func TestConcurrentResumesOfOneWaitGiveOneSuccess(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		const token = "drv-wait-race-both-token-000001"
		store, _ := suspendRaceWait(t, db, "drv-wait-race-both", "drv_wait_race_both", token)
		const answers = 8
		var (
			start  sync.WaitGroup
			done   sync.WaitGroup
			mu     sync.Mutex
			won    int
			others []error
		)
		start.Add(1)
		for range answers {
			done.Add(1)
			go func() {
				defer done.Done()
				start.Wait()
				_, _, err := store.ResumeWait(context.Background(), "", repository.HashWaitToken(token), json.RawMessage(`{"approved":true}`), time.Now().UTC())
				mu.Lock()
				defer mu.Unlock()
				if err == nil {
					won++
				} else {
					others = append(others, err)
				}
			}()
		}
		start.Done()
		done.Wait()
		if won != 1 {
			t.Fatalf("%d of %d concurrent answers resumed the wait, want exactly one", won, answers)
		}
		for _, err := range others {
			if !errors.Is(err, repository.ErrWaitConsumed) {
				t.Errorf("a losing answer = %v, want ErrWaitConsumed", err)
			}
		}
	})
}
