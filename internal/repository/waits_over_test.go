package repository_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// waitAgain is a run on its way from one wait to the next.
type waitAgain struct {
	t      *testing.T
	store  *repository.GORMExecutionStore
	tenant repository.TenantScope
	record execution.Record
	name   string
	round  int
	// left is SuspendWaitParams.EmptyTo.
	left []byte
}

func (run *waitAgain) token() string { return fmt.Sprintf("%s-token-%08d", run.name, run.round) }

// whole is the checkpoint of a round.
func (run *waitAgain) whole(round int) string {
	return fmt.Sprintf(`{"round":%d,"data":%q}`, round, strings.Repeat("row ", 5000))
}

func (run *waitAgain) suspend(empty uint) (repository.Wait, error) {
	run.round++
	wait, _, err := run.store.SuspendExecution(context.Background(), run.tenant, repository.SuspendWaitParams{
		ExecutionID: run.record.ID, LeaseOwner: run.record.LeaseOwner, WorkflowID: run.record.WorkflowID,
		NodeID: "hold", Mode: "approval", TokenHash: repository.HashWaitToken(run.token()), ResumeToken: run.token(),
		Checkpoint: []byte(run.whole(run.round)), RunCount: 2, ExpiresAt: time.Now().UTC().Add(time.Hour), EmptyWait: empty, EmptyTo: run.left,
	})
	return wait, err
}

// goOn answers the wait and has a worker take the run.
func (run *waitAgain) goOn() {
	run.t.Helper()
	ctx := context.Background()
	if _, _, err := run.store.ResumeWait(ctx, "", repository.HashWaitToken(run.token()), json.RawMessage(`[[{"json":{}}]]`), time.Now().UTC()); err != nil {
		run.t.Fatalf("ResumeWait(round %d) error = %v", run.round, err)
	}
	record, _, claimed, err := run.store.ClaimNext(ctx, "worker-1", time.Now().UTC().Add(time.Minute))
	if err != nil || !claimed || record.ID != run.record.ID {
		run.t.Fatalf("ClaimNext() = (%q, %v, %v), want the run that waited", record.ID, claimed, err)
	}
	run.record = record
}

// goesOnFrom checks what a worker that takes the run now would go on from.
func (run *waitAgain) goesOnFrom(round int) {
	run.t.Helper()
	ctx := context.Background()
	wait, err := run.store.LoadResumeState(ctx, run.tenant, run.record.ID)
	if err != nil {
		run.t.Fatalf("LoadResumeState() error = %v", err)
	}
	checkpoint, err := run.store.WaitCheckpoint(ctx, wait.ID)
	if err != nil || string(checkpoint) != run.whole(round) {
		run.t.Fatalf("the run goes on from (%.60s, %v), want all of round %d", checkpoint, err, round)
	}
}

func (run *waitAgain) checkpointOf(wait repository.Wait) string {
	run.t.Helper()
	checkpoint, err := run.store.WaitCheckpoint(context.Background(), wait.ID)
	if err != nil {
		run.t.Fatalf("WaitCheckpoint() error = %v", err)
	}
	return string(checkpoint)
}

func startWaitAgain(t *testing.T, db *database.DB, name string) *waitAgain {
	t.Helper()
	tenant, store, record := queueAndClaimWaitFixture(t, db, "drv-"+name, "drv_"+strings.ReplaceAll(name, "-", "_"))
	return &waitAgain{t: t, store: store, tenant: tenant, record: record, name: name}
}

// A run that waits round after round keeps one whole checkpoint, the one it goes
// on from.
func TestAnAnsweredWaitIsEmptiedByTheNextOne(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		run := startWaitAgain(t, db, "wait-over-rounds")
		var over []repository.Wait
		var before uint
		for round := 1; round <= 4; round++ {
			wait, err := run.suspend(before)
			if err != nil {
				t.Fatalf("SuspendExecution(round %d) error = %v", round, err)
			}
			for _, past := range over {
				var kept struct {
					Checkpoint int
					Outcome    string
					Output     *int
				}
				if err := db.DB.Raw("SELECT LENGTH(checkpoint) AS checkpoint, outcome, LENGTH(resume_output) AS output FROM execution_waits WHERE id = ?", past.ID).Scan(&kept).Error; err != nil {
					t.Fatalf("read the wait before: %v", err)
				}
				if kept.Checkpoint != 0 || kept.Output != nil || kept.Outcome != repository.WaitOutcomeResumed {
					t.Errorf("round %d: an answered wait keeps %+v, want its outcome only", round, kept)
				}
			}
			if got := run.checkpointOf(wait); got != run.whole(round) {
				t.Fatalf("round %d: the open wait holds %.60s, want all of it", round, got)
			}
			run.goOn()
			run.goesOnFrom(round)
			before, over = wait.ID, append(over, wait)
		}
	})
}

// The wait before is emptied in the transaction that stores the next one. When that
// fails at its last step, the run can still go on from where it was.
func TestAWaitThatWasNotStoredLeavesTheOneBeforeWhole(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		run := startWaitAgain(t, db, "wait-over-fails")
		first, err := run.suspend(0)
		if err != nil {
			t.Fatalf("SuspendExecution() error = %v", err)
		}
		run.goOn()
		full := errors.New("database or disk is full")
		for _, table := range []string{"executions", "execution_waits"} {
			for _, hook := range []string{"before", "after"} {
				failing := func(tx *gorm.DB) {
					if tx.Statement.Table == table {
						_ = tx.AddError(full)
					}
				}
				updates := db.DB.Callback().Update()
				if hook == "before" {
					err = updates.Before("gorm:update").Register("test:disk_full", failing)
				} else {
					err = updates.After("gorm:update").Register("test:disk_full", failing)
				}
				if err != nil {
					t.Fatalf("register callback: %v", err)
				}
				_, err = run.suspend(first.ID)
				_ = db.DB.Callback().Update().Remove("test:disk_full")
				if !errors.Is(err, full) {
					t.Fatalf("SuspendExecution() with a full disk %s the write to %s = %v, want that error", hook, table, err)
				}
				run.goesOnFrom(1)
				if open, err := run.store.FindActiveWait(context.Background(), run.tenant, run.record.ID); !errors.Is(err, repository.ErrNotFound) {
					t.Fatalf("FindActiveWait() = (%d, %v), want none", open.ID, err)
				}
			}
		}
		if _, err := run.suspend(first.ID); err != nil {
			t.Fatalf("SuspendExecution() afterwards error = %v", err)
		}
		if got := run.checkpointOf(first); got != "" {
			t.Errorf("the wait before still holds %d bytes", len(got))
		}
	})
}

// A worker whose run was taken over while it stored its wait stores nothing and
// empties nothing: the run goes on from the wait before, at the worker that has it.
func TestAWorkerThatLostItsRunEmptiesNoWait(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		run := startWaitAgain(t, db, "wait-over-lease")
		first, err := run.suspend(0)
		if err != nil {
			t.Fatalf("SuspendExecution() error = %v", err)
		}
		run.goOn()
		var once sync.Once
		if err := db.DB.Callback().Create().Before("gorm:create").Register("test:taken_over", func(tx *gorm.DB) {
			if tx.Statement.Table != "execution_waits" {
				return
			}
			once.Do(func() {
				// After the lease was read. In the same transaction, since SQLite has one
				// connection that writes.
				if err := tx.Session(&gorm.Session{NewDB: true}).Exec("UPDATE executions SET lease_owner = ? WHERE id = ?", "worker-2", run.record.ID).Error; err != nil {
					t.Errorf("take the run over: %v", err)
				}
			})
		}); err != nil {
			t.Fatalf("register callback: %v", err)
		}
		_, err = run.suspend(first.ID)
		_ = db.DB.Callback().Create().Remove("test:taken_over")
		if err == nil || !strings.Contains(err.Error(), "without its lease") {
			t.Fatalf("SuspendExecution() of a run another worker has = %v, want it refused", err)
		}
		run.goesOnFrom(1)
		if open, err := run.store.FindActiveWait(context.Background(), run.tenant, run.record.ID); !errors.Is(err, repository.ErrNotFound) {
			t.Fatalf("FindActiveWait() = (%d, %v), want none", open.ID, err)
		}
	})
}

// Only an answered wait of the same run is ever emptied.
func TestOnlyAnAnsweredWaitOfTheRunIsEmptied(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		other := startWaitAgain(t, db, "wait-over-other")
		foreign, err := other.suspend(0)
		if err != nil {
			t.Fatalf("SuspendExecution(other) error = %v", err)
		}
		other.goOn()
		run := startWaitAgain(t, db, "wait-over-own")
		first, err := run.suspend(foreign.ID)
		if err != nil {
			t.Fatalf("SuspendExecution() error = %v", err)
		}
		other.goesOnFrom(1)
		if _, _, err := other.store.ResumeWait(context.Background(), "", repository.HashWaitToken(other.token()), json.RawMessage(`[[]]`), time.Now().UTC()); !errors.Is(err, repository.ErrWaitConsumed) {
			t.Errorf("a second answer = %v, want ErrWaitConsumed", err)
		}
		run.goOn()
		if _, err := run.suspend(0); err != nil {
			t.Fatalf("SuspendExecution() error = %v", err)
		}
		if got := run.checkpointOf(first); got != run.whole(1) {
			t.Errorf("a wait that keeps its page holds %.60s, want all of it", got)
		}
		// Answered again after it was emptied, it is refused as it always was.
		run.goOn()
		if _, err := run.suspend(first.ID); err != nil {
			t.Fatalf("SuspendExecution() error = %v", err)
		}
		if _, _, err := run.store.ResumeWait(context.Background(), "", repository.HashWaitToken("wait-over-own-token-00000001"), json.RawMessage(`[[]]`), time.Now().UTC()); !errors.Is(err, repository.ErrWaitConsumed) {
			t.Errorf("an answer to the emptied wait = %v, want ErrWaitConsumed", err)
		}
	})
}

// What is to be left of an answered wait takes the place of its checkpoint, and its
// answer stays.
func TestAnAnsweredWaitKeepsWhatItsLinkShows(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		run := startWaitAgain(t, db, "wait-over-left")
		first, err := run.suspend(0)
		if err != nil {
			t.Fatalf("SuspendExecution() error = %v", err)
		}
		run.goOn()
		run.left = []byte(`{"page":"shown"}`)
		if _, err := run.suspend(first.ID); err != nil {
			t.Fatalf("SuspendExecution() error = %v", err)
		}
		if got := run.checkpointOf(first); got != string(run.left) {
			t.Errorf("the wait before holds %.60s, want what is left of it", got)
		}
		var answered int
		if err := db.DB.Raw("SELECT COUNT(*) FROM execution_waits WHERE id = ? AND resume_output IS NOT NULL", first.ID).Scan(&answered).Error; err != nil || answered != 1 {
			t.Errorf("its answer: %d kept (%v), want it", answered, err)
		}
		run.goOn()
		run.goesOnFrom(2)
	})
}

// A run that was cancelled before its wait is stored gets an answer of its own, also when
// the cancel comes between the look at the run and the wait. It stores nothing.
func TestACancelledRunDoesNotWait(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		cancel := func(tx *gorm.DB, run *waitAgain) {
			if err := tx.Exec("UPDATE executions SET status = ? WHERE id = ?", string(execution.StatusCancelling), run.record.ID).Error; err != nil {
				t.Errorf("cancel the run: %v", err)
			}
		}
		for _, late := range []bool{false, true} {
			run := startWaitAgain(t, db, fmt.Sprintf("wait-over-cancel-%t", late))
			if late {
				var once sync.Once
				if err := db.DB.Callback().Create().Before("gorm:create").Register("test:cancelled", func(tx *gorm.DB) {
					if tx.Statement.Table == "execution_waits" {
						once.Do(func() { cancel(tx.Session(&gorm.Session{NewDB: true}), run) })
					}
				}); err != nil {
					t.Fatalf("register callback: %v", err)
				}
			} else {
				cancel(db.DB, run)
			}
			_, err := run.suspend(0)
			_ = db.DB.Callback().Create().Remove("test:cancelled")
			if !errors.Is(err, repository.ErrRunCancelled) {
				t.Errorf("late %t: SuspendExecution() = %v, want ErrRunCancelled", late, err)
			}
			if open, err := run.store.FindActiveWait(context.Background(), run.tenant, run.record.ID); !errors.Is(err, repository.ErrNotFound) {
				t.Errorf("late %t: FindActiveWait() = (%d, %v), want none", late, open.ID, err)
			}
		}
	})
}

// A cancel that finds its run waiting looks again when nothing was there to cancel: the run
// was answered meanwhile, and can wait again by then.
func TestACancelFindsARunThatWaitsAgain(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		if db.DB.Name() == "sqlite" {
			t.Skip("one connection writes, so nothing comes between")
		}
		run := startWaitAgain(t, db, "wait-over-cancel-again")
		first, err := run.suspend(0)
		if err != nil {
			t.Fatalf("SuspendExecution() error = %v", err)
		}
		step := 0
		updates := db.DB.Callback().Update()
		if err := errors.Join(
			updates.Before("gorm:update").Register("test:answered", func(tx *gorm.DB) {
				if tx.Statement.Table == "executions" && step == 0 {
					step = 1
					run.goOn()
					step = 2
				}
			}),
			updates.After("gorm:update").Register("test:waits_again", func(tx *gorm.DB) {
				if tx.Statement.Table == "executions" && tx.RowsAffected == 0 && step == 2 {
					step = 3
					if _, err := run.suspend(first.ID); err != nil {
						t.Errorf("SuspendExecution() error = %v", err)
					}
				}
			})); err != nil {
			t.Fatalf("register callbacks: %v", err)
		}
		got, err := repository.NewExecutionStore(db.DB).Cancel(context.Background(), run.tenant, run.record.ID)
		_ = errors.Join(updates.Remove("test:answered"), updates.Remove("test:waits_again"))
		if err != nil || got.Status != execution.StatusCancelled || step != 3 {
			t.Errorf("Cancel() = (%s, %v) after step %d, want it cancelled", got.Status, err, step)
		}
	})
}

// An answer, or a sweep, and a cancel that come together take the run and its wait in the
// same order, so that neither ends as a deadlock.
func TestACancelAndAnAnswerAtOnce(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		for name, settle := range map[string]func(*waitAgain, repository.Wait) error{
			"answer": func(run *waitAgain, _ repository.Wait) error {
				_, _, err := run.store.ResumeWait(ctx, "", repository.HashWaitToken(run.token()), json.RawMessage(`[[]]`), time.Now().UTC())
				return err
			},
			"timer": func(run *waitAgain, wait repository.Wait) error {
				_, _, err := run.store.SettleExpiredWait(ctx, wait.ID, repository.ExpiredResolution{Requeue: true, ResumeOutput: json.RawMessage(`[[]]`)}, time.Now().UTC().Add(2*time.Hour))
				return err
			},
			"limit": func(run *waitAgain, wait repository.Wait) error {
				_, _, err := run.store.SettleExpiredWait(ctx, wait.ID, repository.ExpiredResolution{FailCode: "wait.expired", FailMessage: "too late"}, time.Now().UTC().Add(2*time.Hour))
				return err
			},
		} {
			run := startWaitAgain(t, db, "wait-over-both-"+name)
			wait, err := run.suspend(0)
			if err != nil {
				t.Fatalf("SuspendExecution() error = %v", err)
			}
			// The cancel starts once the other has written its first row, and has time to
			// write one itself.
			var once sync.Once
			cancelled := make(chan error, 1)
			if err := db.DB.Callback().Update().After("gorm:update").Register("test:cancel", func(tx *gorm.DB) {
				if tx.Statement.Table != "executions" && tx.Statement.Table != "execution_waits" {
					return
				}
				once.Do(func() {
					go func() {
						_, err := repository.NewExecutionStore(db.DB).Cancel(ctx, run.tenant, run.record.ID)
						cancelled <- err
					}()
					time.Sleep(200 * time.Millisecond)
				})
			}); err != nil {
				t.Fatalf("register callback: %v", err)
			}
			settled := settle(run, wait)
			cancel := <-cancelled
			_ = db.DB.Callback().Update().Remove("test:cancel")
			if settled != nil || cancel != nil {
				t.Errorf("%s: it ends with %v, and the cancel with %v, want neither refused", name, settled, cancel)
			}
			if after, err := run.store.Get(ctx, run.tenant, run.record.ID); err != nil || (after.Status != execution.StatusCancelled) != (name == "limit") {
				t.Errorf("%s: the run is %s (%v)", name, after.Status, err)
			}
		}
	})
}

// The end of a run and the deletion of its tenant that come together take the run and its
// wait in the same order, so that neither ends as a deadlock.
func TestTheEndOfARunWhileItsTenantIsDeleted(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		run := startWaitAgain(t, db, "wait-over-purge")
		wait, err := run.suspend(0)
		if err != nil {
			t.Fatalf("SuspendExecution() error = %v", err)
		}
		run.goOn()
		// The deletion starts once the end has written the run, and has time to begin.
		var once sync.Once
		purged := make(chan error, 1)
		if err := db.DB.Callback().Update().After("gorm:update").Register("test:purge", func(tx *gorm.DB) {
			if tx.Statement.Table != "executions" {
				return
			}
			once.Do(func() {
				go func() {
					_, err := repository.NewExecutionStore(db.DB).PurgeTenant(ctx, run.tenant)
					purged <- err
				}()
				time.Sleep(200 * time.Millisecond)
			})
		}); err != nil {
			t.Fatalf("register callback: %v", err)
		}
		now := time.Now().UTC()
		ending := run.record
		ending.Status, ending.Output, ending.Error, ending.FinishedAt = execution.StatusSucceeded, json.RawMessage(`[]`), json.RawMessage("null"), &now
		ending.LastWait = execution.EndedWait{ID: wait.ID}
		_, ended := run.store.UpdateRuntime(ctx, run.tenant, ending)
		purge := <-purged
		_ = db.DB.Callback().Update().Remove("test:purge")
		if ended != nil || purge != nil {
			t.Errorf("the run ends with %v, and the deletion with %v, want neither refused", ended, purge)
		}
		if _, err := run.store.Get(ctx, run.tenant, run.record.ID); !errors.Is(err, repository.ErrNotFound) {
			t.Errorf("Get() after the deletion error = %v, want ErrNotFound", err)
		}
	})
}

// The end of a run takes its data out of the wait that it went on from last, in the same
// transaction. A worker that has lost the run, and an end that is not stored, take nothing.
func TestTheEndOfARunEmptiesItsLastWait(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		for name, left := range map[string][]byte{"nothing": nil, "page": []byte(`{"page":"shown"}`)} {
			run := startWaitAgain(t, db, "wait-over-end-"+name)
			wait, err := run.suspend(0)
			if err != nil {
				t.Fatalf("SuspendExecution() error = %v", err)
			}
			run.goOn()
			now := time.Now().UTC()
			ending := run.record
			ending.Status, ending.Output, ending.Error, ending.FinishedAt = execution.StatusSucceeded, json.RawMessage(`[]`), json.RawMessage("null"), &now
			ending.LastWait = execution.EndedWait{ID: wait.ID, Left: left}

			lost := ending
			lost.LeaseOwner = "somebody-else"
			if _, err := run.store.UpdateRuntime(ctx, run.tenant, lost); !errors.Is(err, repository.ErrNotFound) {
				t.Fatalf("UpdateRuntime(another worker) error = %v, want ErrNotFound", err)
			}
			run.goesOnFrom(1)
			full := errors.New("database or disk is full")
			if err := db.DB.Callback().Update().After("gorm:update").Register("test:disk_full", func(tx *gorm.DB) {
				if tx.Statement.Table == "execution_waits" {
					_ = tx.AddError(full)
				}
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := run.store.UpdateRuntime(ctx, run.tenant, ending); !errors.Is(err, full) {
				t.Fatalf("UpdateRuntime(full) error = %v, want %v", err, full)
			}
			if err := db.DB.Callback().Update().Remove("test:disk_full"); err != nil {
				t.Fatal(err)
			}
			run.goesOnFrom(1)
			if _, err := run.store.FindEndedWait(ctx, run.tenant, run.record.ID); !errors.Is(err, repository.ErrNotFound) {
				t.Errorf("FindEndedWait(a run that goes on) error = %v, want ErrNotFound", err)
			}

			if _, err := run.store.UpdateRuntime(ctx, run.tenant, ending); err != nil {
				t.Fatalf("UpdateRuntime() error = %v", err)
			}
			if got := run.checkpointOf(wait); got != string(left) {
				t.Errorf("the last wait holds %.60q, want %q", got, left)
			}
			ended, err := run.store.FindEndedWait(ctx, run.tenant, run.record.ID)
			if err != nil || ended.ID != wait.ID || ended.CheckpointBytes != int64(len(left)) {
				t.Errorf("FindEndedWait() = (%d, %d bytes, %v), want wait %d", ended.ID, ended.CheckpointBytes, err, wait.ID)
			}
		}
	})
}
