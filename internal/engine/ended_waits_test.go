package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// wholeWaits is how many waits of a run still hold its data.
func wholeWaits(t *testing.T, db *database.DB, executionID string) int {
	t.Helper()
	var whole int
	if err := db.Raw("SELECT COUNT(*) FROM execution_waits WHERE execution_id = ? AND (LENGTH(checkpoint) > 4096 OR LENGTH(resume_output) > 4096)", executionID).Scan(&whole).Error; err != nil {
		t.Fatal(err)
	}
	return whole
}

// However a run ends, its last wait holds none of its data afterwards, and the link of a
// wait that serves a page still shows it.
func TestARunThatIsOverLeavesNoCopyInItsLastWait(t *testing.T) {
	type run struct {
		service, other *engine.Service
		store          *repository.GORMExecutionStore
		clock          *waitClock
		db             *database.DB
		id, token      string
		stop           context.CancelFunc
	}
	answer := func(t *testing.T, run *run) {
		t.Helper()
		large := map[string]any{"text": strings.Repeat("an answer. ", 1000)}
		if _, _, err := run.service.ResumeCall(t.Context(), "", run.token, engine.WebhookCall{Body: large}, false); err != nil {
			t.Fatalf("ResumeCall() error = %v", err)
		}
	}
	step := func(t *testing.T, run *run) {
		t.Helper()
		if worked, err := run.service.RunOnce(t.Context()); err != nil || !worked {
			t.Fatalf("RunOnce() = (%v, %v), want (true, nil)", worked, err)
		}
	}
	// abandon has a worker take the run and die.
	abandon := func(t *testing.T, run *run) {
		t.Helper()
		if _, _, claimed, err := run.store.ClaimNext(t.Context(), "killed", time.Now().UTC().Add(time.Minute)); err != nil || !claimed {
			t.Fatalf("ClaimNext() = (%v, %v), want the run", claimed, err)
		}
		if err := run.db.Exec("UPDATE executions SET lease_expires_at = ? WHERE id = ?", time.Now().UTC().Add(-time.Hour), run.id).Error; err != nil {
			t.Fatal(err)
		}
	}
	cancel := func(t *testing.T, run *run) {
		t.Helper()
		if _, err := run.service.Cancel(t.Context(), repository.TenantScope{ID: "tenant-wait"}, run.id); err != nil {
			t.Fatalf("Cancel() error = %v", err)
		}
	}
	for name, end := range map[string]struct {
		how  func(*testing.T, *run)
		want execution.Status
		last func(context.Context, *run) error
	}{
		"done": {how: func(t *testing.T, run *run) { answer(t, run); step(t, run) }, want: execution.StatusSucceeded},
		"failed": {how: func(t *testing.T, run *run) { answer(t, run); step(t, run) }, want: execution.StatusFailed,
			last: func(context.Context, *run) error { return errors.New("the last step fails") }},
		"cancelled in its last step": {how: func(t *testing.T, run *run) { answer(t, run); step(t, run) }, want: execution.StatusCancelled,
			last: func(ctx context.Context, run *run) error {
				_, err := run.other.Cancel(context.WithoutCancel(ctx), repository.TenantScope{ID: "tenant-wait"}, run.id)
				return err
			}},
		"cancelled while it waits":     {how: cancel, want: execution.StatusCancelled},
		"cancelled before it goes on":  {how: func(t *testing.T, run *run) { answer(t, run); cancel(t, run) }, want: execution.StatusCancelled},
		"cancelled by a dead worker's": {how: func(t *testing.T, run *run) { answer(t, run); abandon(t, run); cancel(t, run); step(t, run) }, want: execution.StatusCancelled},
		"crashed": {how: func(t *testing.T, run *run) {
			answer(t, run)
			for range repository.MaxExecutionReclaims + 1 {
				abandon(t, run)
			}
			if _, err := run.service.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce() error = %v", err)
			}
		}, want: execution.StatusFailed},
		"cut off by the end of its server": {how: func(t *testing.T, run *run) {
			answer(t, run)
			var ctx context.Context
			ctx, run.stop = context.WithCancel(t.Context())
			if _, err := run.service.RunOnce(ctx); err != nil {
				t.Fatalf("RunOnce() error = %v", err)
			}
			time.Sleep(50 * time.Millisecond) // for whoever would empty it now
			if state, _, err := run.store.ExecutionState(t.Context(), repository.TenantScope{ID: "tenant-wait"}, run.id); err != nil || state != execution.StatusQueued || wholeWaits(t, run.db, run.id) != 1 {
				t.Fatalf("the run is %s (%v), and %d waits hold its data, want it queued and 1", state, err, wholeWaits(t, run.db, run.id))
			}
			run.stop = nil
			if worked, err := run.other.RunOnce(t.Context()); err != nil || !worked {
				t.Fatalf("RunOnce() elsewhere = (%v, %v), want (true, nil)", worked, err)
			}
		}, want: execution.StatusSucceeded, last: func(ctx context.Context, run *run) error {
			if run.stop == nil {
				return nil
			}
			run.stop()
			<-ctx.Done()
			return ctx.Err()
		}},
		"expired": {how: func(t *testing.T, run *run) {
			run.clock.Advance(2 * time.Hour)
			if settled, err := run.service.SweepWaits(t.Context()); err != nil || settled != 1 {
				t.Fatalf("SweepWaits() = (%d, %v), want (1, nil)", settled, err)
			}
		}, want: execution.StatusFailed},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, db, store, catalog, executors, tenant := waitTestSetup(t)
			run := &run{store: store, db: db, clock: newWaitClock()}
			rows := workflow.NodeOutput{{{JSON: map[string]any{"text": strings.Repeat("a long note. ", 4000)}}}}
			done := engine.ExecutorFunc(func(ctx context.Context, step workflow.IRNode, _ workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
				if step.ID == "done" && end.last != nil {
					return rows, end.last(ctx, run)
				}
				return rows, nil
			})
			hold := engine.ExecutorFunc(func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
				return nil, &engine.SuspendError{Mode: engine.WaitModeWebhook, ExpiresAt: run.clock.Now().Add(time.Hour), Page: json.RawMessage(`{"title":"Go on?"}`)}
			})
			if err := errors.Join(executors.Register("test.hold", hold), executors.Register("test.passthrough", done)); err != nil {
				t.Fatal(err)
			}
			saved, err := repository.NewWorkflowStore(db.DB).SaveDraft(ctx, tenant, waitTestWorkflow())
			if err != nil {
				t.Fatalf("SaveDraft() error = %v", err)
			}
			queued, err := store.QueueManualLatest(ctx, tenant, saved.ID, catalog, "", json.RawMessage(`{}`))
			if err != nil {
				t.Fatalf("QueueManualLatest() error = %v", err)
			}
			run.id = queued.ID
			run.service = waitTestServiceWithClock(t, store, catalog, executors, "worker-1", run.clock, &waitTimerStub{})
			run.other = waitTestService(t, store, catalog, executors, "worker-2")
			step(t, run)
			wait, err := store.FindActiveWait(ctx, tenant, queued.ID)
			if err != nil {
				t.Fatalf("FindActiveWait() error = %v", err)
			}
			run.token = wait.ResumeToken
			if whole := wholeWaits(t, db, queued.ID); whole != 1 {
				t.Fatalf("%d waits hold the run while it waits, want 1", whole)
			}

			end.how(t, run)

			ended, err := store.Get(ctx, tenant, queued.ID)
			if err != nil || ended.Status != end.want || ended.FinishedAt == nil {
				t.Fatalf("the run is %s, finished %v (%v), want %s; %s", ended.Status, ended.FinishedAt, err, end.want, ended.Error)
			}
			for deadline := time.Now().Add(5 * time.Second); wholeWaits(t, db, queued.ID) != 0; time.Sleep(5 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("the wait still holds the run")
				}
			}
			shown, err := run.service.WaitInfo(ctx, tenant.ID, run.token)
			if err != nil {
				t.Fatalf("WaitInfo() error = %v", err)
			}
			if page, serves := engine.FormPageOf(shown); !serves || string(page) != `{"title":"Go on?"}` || shown.ConsumedAt == nil {
				t.Errorf("its link shows (%s, %v), answered %v, want the page", page, serves, shown.ConsumedAt)
			}
		})
	}
}

type unreadableWaits struct{ *repository.GORMExecutionStore }

func (unreadableWaits) FindEndedWait(context.Context, repository.TenantScope, string) (repository.Wait, error) {
	return repository.Wait{}, errors.New("the database is away")
}

// A copy that stays because the wait could not be read is said in the log.
func TestACopyThatStaysIsLogged(t *testing.T) {
	ctx, db, store, catalog, executors, tenant := waitTestSetup(t)
	if err := errors.Join(
		executors.Register("test.passthrough", engine.ExecutorFunc(func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
			return workflow.NodeOutput{{{JSON: map[string]any{"n": 1.0}}}}, nil
		})),
		executors.Register("test.hold", engine.ExecutorFunc(func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
			return nil, &engine.SuspendError{Mode: engine.WaitModeWebhook, ExpiresAt: time.Now().Add(time.Hour)}
		}))); err != nil {
		t.Fatal(err)
	}
	var logs lockedBuffer
	service, err := engine.NewService(engine.ServiceDeps{
		Executions: unreadableWaits{store}, Catalog: catalog, Runner: engine.NewRunner(executors), WorkerID: "worker-1",
		DefaultTimeout: 30 * time.Second, Logger: slog.New(slog.NewTextHandler(&logs, nil)),
	})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	saved, err := repository.NewWorkflowStore(db.DB).SaveDraft(ctx, tenant, waitTestWorkflow())
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	queued, err := store.QueueManualLatest(ctx, tenant, saved.ID, catalog, "", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("QueueManualLatest() error = %v", err)
	}
	if worked, err := service.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("RunOnce() = (%v, %v), want (true, nil)", worked, err)
	}
	if _, err := service.Cancel(ctx, tenant, queued.ID); err != nil {
		t.Fatalf("Cancel() error = %v", err)
	}
	for deadline := time.Now().Add(5 * time.Second); !strings.Contains(logs.String(), "the database is away"); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("nothing says that the copy stays: %s", logs.String())
		}
	}
}
