package repository_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The checkpoint must survive suspension byte-identical, including values
// whose keys look sensitive. Anything matching isSensitiveKey or
// looksLikeCredential would come back "[redacted]" if the checkpoint ever
// travelled the redacting payload() path.
var waitCheckpointFixture = json.RawMessage(`{"upstream":{"apiKey":"hunter2-secret","nested":{"password":"x"}},"items":[1,2]}`)

func openWaitsSQLite(t *testing.T) *database.DB {
	t.Helper()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := database.Open(context.Background(), config.Database{
		Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "kilasflow.db"),
	}, quiet)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, quiet); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	return db
}

func queueAndClaimWaitFixture(t *testing.T, db *database.DB, tenantID, workflowID string) (repository.TenantScope, *repository.GORMExecutionStore, execution.Record) {
	t.Helper()
	ctx := context.Background()
	tenant := repository.TenantScope{ID: tenantID}
	saved, err := repository.NewWorkflowStore(db.DB).SaveDraft(ctx, tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            workflowID, Name: "Waiting workflow",
		Nodes: []workflow.Node{{
			ID: "manual", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1),
		}},
		Connections: []workflow.Connection{}, Settings: map[string]any{},
	})
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	store := repository.NewExecutionStore(db.DB)
	if _, err := store.QueueManualLatest(ctx, tenant, saved.ID, driverCatalog(), "", json.RawMessage(`{"start":"here"}`)); err != nil {
		t.Fatalf("QueueManualLatest() error = %v", err)
	}
	record, _, claimed, err := store.ClaimNext(ctx, "worker-1", time.Now().UTC().Add(time.Minute))
	if err != nil || !claimed {
		t.Fatalf("ClaimNext() = (%v, %v), want a claim", claimed, err)
	}
	// The service persists completed runs before suspending, so the fixture
	// does too: the suspended RunCount below is truthful, not illustrative.
	for sequence, nodeID := range []string{"manual", "set"} {
		if _, err := store.CreateNodeRun(ctx, tenant, execution.NodeRun{
			TenantID: tenant.ID, ExecutionID: record.ID, NodeID: nodeID,
			Attempt: 1, Sequence: sequence + 1, Status: execution.StatusSucceeded,
			Input: json.RawMessage(`{}`), Output: json.RawMessage(`{}`),
			StartedAt: time.Now().UTC(), LeaseOwner: record.LeaseOwner,
		}); err != nil {
			t.Fatalf("CreateNodeRun(%q) error = %v", nodeID, err)
		}
	}
	return tenant, store, record
}

func suspendWaitFixture(t *testing.T, store *repository.GORMExecutionStore, tenant repository.TenantScope, record execution.Record, expiresAt time.Time) (string, repository.Wait) {
	t.Helper()
	const token = "test-token-for-wait-fixture-01"
	wait, suspended, err := store.SuspendExecution(context.Background(), tenant, repository.SuspendWaitParams{
		ExecutionID: record.ID, LeaseOwner: record.LeaseOwner, WorkflowID: record.WorkflowID,
		NodeID: "approve", Mode: "approval",
		TokenHash: repository.HashWaitToken(token), ResumeToken: token,
		Checkpoint: append([]byte(nil), waitCheckpointFixture...), RunCount: 2, ExpiresAt: expiresAt,
	})
	if err != nil {
		t.Fatalf("SuspendExecution() error = %v", err)
	}
	if suspended.Status != execution.StatusWaiting {
		t.Fatalf("suspended status = %q, want waiting", suspended.Status)
	}
	return token, wait
}

// A suspension that asks to keep the claims naming its execution lengthens
// those of its own tenant and execution, and only lengthens them.
func TestSuspendKeepsTheClaimsThatNameTheExecution(t *testing.T) {
	db := openWaitsSQLite(t)
	ctx := context.Background()
	tenant, store, record := queueAndClaimWaitFixture(t, db, "wait-tenant-claims", "wait_wf_claims")
	deliveries := repository.NewWorkflowStore(db.DB)
	now := time.Now().UTC()
	until := now.Add(48 * time.Hour)
	claims := map[string]struct {
		tenant, execution string
		window, want      time.Duration
	}{
		"short":     {tenant.ID, record.ID, time.Hour, 48 * time.Hour},
		"longer":    {tenant.ID, record.ID, 72 * time.Hour, 72 * time.Hour},
		"other run": {tenant.ID, "exec-other", time.Hour, time.Hour},
		"other":     {"wait-tenant-other", record.ID, time.Hour, time.Hour},
	}
	for id, claim := range claims {
		if _, _, err := deliveries.ClaimDeliveryRecord(ctx, claim.tenant, "route-claims", id, claim.execution, claim.window); err != nil {
			t.Fatalf("ClaimDeliveryRecord(%s) error = %v", id, err)
		}
	}
	const token = "test-token-for-wait-claims-01"
	if _, _, err := store.SuspendExecution(ctx, tenant, repository.SuspendWaitParams{
		ExecutionID: record.ID, LeaseOwner: record.LeaseOwner, WorkflowID: record.WorkflowID,
		NodeID: "ask", Mode: "chat", TokenHash: repository.HashWaitToken(token), ResumeToken: token,
		Checkpoint: []byte(`{}`), RunCount: 2, ExpiresAt: until, KeepDeliveriesUntil: until,
	}); err != nil {
		t.Fatalf("SuspendExecution() error = %v", err)
	}
	for id, claim := range claims {
		found, _, err := deliveries.ClaimDeliveryRecord(ctx, claim.tenant, "route-claims", id, "", time.Hour)
		if err != nil {
			t.Fatalf("ClaimDeliveryRecord(%s) error = %v", id, err)
		}
		if got := found.ExpiresAt.Sub(now); (got - claim.want).Abs() > 5*time.Second {
			t.Errorf("claim %q lasts %v, want %v", id, got, claim.want)
		}
	}
}

func TestSuspendReleasesLeaseAndCheckpointsVerbatim(t *testing.T) {
	db := openWaitsSQLite(t)
	tenant, store, record := queueAndClaimWaitFixture(t, db, "wait-tenant-a", "wait_wf_a")
	if record.LeaseOwner == "" {
		t.Fatal("claimed record carries no lease to release")
	}

	token, wait := suspendWaitFixture(t, store, tenant, record, time.Now().UTC().Add(time.Hour))
	if wait.TokenHash != repository.HashWaitToken(token) {
		t.Error("wait stores something other than the token hash")
	}
	loaded, err := store.FindWaitByToken(context.Background(), repository.HashWaitToken(token))
	if err != nil {
		t.Fatalf("FindWaitByToken() error = %v", err)
	}
	if loaded.ResumeToken != token {
		t.Error("the live wait keeps no retrievable token, so no approval URL can be composed")
	}
	if loaded.RunCount != 2 {
		t.Errorf("wait run count = %d, want the two persisted runs", loaded.RunCount)
	}

	// A suspended run must not read as a crashed one: the reclaim predicate
	// cannot select it, so nothing is claimed.
	if _, _, claimed, err := store.ClaimNext(context.Background(), "worker-2", time.Now().UTC().Add(time.Minute)); err != nil || claimed {
		t.Errorf("ClaimNext() = (%v, %v), want nothing claimed while the only execution waits", claimed, err)
	}

	// The same loaded row carries the checkpoint: one lookup proves both.
	if string(loaded.Checkpoint) != string(waitCheckpointFixture) {
		t.Errorf("checkpoint = %s, want it byte-identical (redaction would corrupt it)", loaded.Checkpoint)
	}
	if loaded.Mode != "approval" || loaded.NodeID != "approve" {
		t.Errorf("wait = %+v, want the suspending node and mode", loaded)
	}
}

func TestResumeTokenIsSingleUseWithDistinctRefusals(t *testing.T) {
	db := openWaitsSQLite(t)
	tenant, store, record := queueAndClaimWaitFixture(t, db, "wait-tenant-b", "wait_wf_b")
	token, _ := suspendWaitFixture(t, store, tenant, record, time.Now().UTC().Add(time.Hour))
	ctx := context.Background()
	hash := repository.HashWaitToken(token)

	resumed, queued, err := store.ResumeWait(ctx, "", hash, json.RawMessage(`{"approved":true}`), time.Now().UTC())
	if err != nil {
		t.Fatalf("ResumeWait() error = %v", err)
	}
	if resumed.Outcome != repository.WaitOutcomeResumed || resumed.ConsumedAt == nil {
		t.Errorf("resumed wait = %+v, want it consumed as resumed", resumed)
	}
	if queued.Status != execution.StatusQueued {
		t.Errorf("execution status = %q, want queued for re-claim", queued.Status)
	}
	if string(resumed.ResumeOutput) != `{"approved":true}` {
		t.Errorf("resume output = %s, want the decision stored for the continued run", resumed.ResumeOutput)
	}

	// A second call on the same token is refused as already answered, not as
	// unknown: single-use must be observable, not just documented.
	if _, _, err := store.ResumeWait(ctx, "", hash, json.RawMessage(`{}`), time.Now().UTC()); !errors.Is(err, repository.ErrWaitConsumed) {
		t.Errorf("second ResumeWait() = %v, want ErrWaitConsumed", err)
	}
	// Whoever has the link may ask again and again, and an answer can be large.
	if again, err := store.FindWaitByToken(ctx, hash); err != nil || again.ConsumedAt == nil || len(again.ResumeOutput) != 0 {
		t.Errorf("FindWaitByToken() after the answer = %+v, %v; want it consumed, and its answer left in the database", again, err)
	}

	if _, err := store.FindWaitByToken(ctx, repository.HashWaitToken("no-such-token")); !errors.Is(err, repository.ErrWaitNotFound) {
		t.Errorf("unknown token = %v, want ErrWaitNotFound", err)
	}

	// A token looked up under another tenant answers exactly like an unknown
	// one, so tokens cannot oracle other tenants' executions.
	if _, _, err := store.ResumeWait(ctx, "wait-tenant-other", hash, json.RawMessage(`{}`), time.Now().UTC()); !errors.Is(err, repository.ErrWaitNotFound) {
		t.Errorf("wrong-tenant ResumeWait() = %v, want ErrWaitNotFound", err)
	}
}

func TestResumePastTheDeadlineIsRefusedStably(t *testing.T) {
	db := openWaitsSQLite(t)
	tenant, store, record := queueAndClaimWaitFixture(t, db, "wait-tenant-c", "wait_wf_c")
	deadline := time.Now().UTC().Add(time.Hour)
	token, _ := suspendWaitFixture(t, store, tenant, record, deadline)
	ctx := context.Background()
	hash := repository.HashWaitToken(token)

	past := deadline.Add(time.Minute)
	if _, _, err := store.ResumeWait(ctx, "", hash, json.RawMessage(`{}`), past); !errors.Is(err, repository.ErrWaitExpired) {
		t.Fatalf("late ResumeWait() = %v, want ErrWaitExpired", err)
	}
	// Refusals never consume: asking again gets the same answer, and the
	// execution is still waiting for the sweeper rather than half-resumed.
	if _, _, err := store.ResumeWait(ctx, "", hash, json.RawMessage(`{}`), past); !errors.Is(err, repository.ErrWaitExpired) {
		t.Errorf("repeated late ResumeWait() = %v, want ErrWaitExpired again", err)
	}
	parked, err := store.Get(ctx, tenant, record.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if parked.Status != execution.StatusWaiting {
		t.Errorf("execution status = %q, want it still waiting", parked.Status)
	}
}

func TestSettleExpiredWaitFailsByName(t *testing.T) {
	db := openWaitsSQLite(t)
	tenant, store, record := queueAndClaimWaitFixture(t, db, "wait-tenant-d", "wait_wf_d")
	deadline := time.Now().UTC().Add(time.Hour)
	token, wait := suspendWaitFixture(t, store, tenant, record, deadline)
	ctx := context.Background()

	settled, failed, err := store.SettleExpiredWait(ctx, wait.ID, repository.ExpiredResolution{}, deadline.Add(time.Minute))
	if err != nil {
		t.Fatalf("SettleExpiredWait() error = %v", err)
	}
	if settled.Outcome != repository.WaitOutcomeExpired {
		t.Errorf("outcome = %q, want expired", settled.Outcome)
	}
	if failed.Status != execution.StatusFailed || failed.FinishedAt == nil {
		t.Errorf("execution = %+v, want a finished failure", failed)
	}
	var failure struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(failed.Error, &failure); err != nil {
		t.Fatalf("decode failure: %v (%s)", err, failed.Error)
	}
	if failure.Code != repository.WaitExpiredCode {
		t.Errorf("failure code = %q, want %q", failure.Code, repository.WaitExpiredCode)
	}

	if _, _, err := store.SettleExpiredWait(ctx, wait.ID, repository.ExpiredResolution{}, deadline.Add(2*time.Minute)); !errors.Is(err, repository.ErrWaitConsumed) {
		t.Errorf("second settle = %v, want ErrWaitConsumed", err)
	}
	refusedAsExpired(t, store, token, deadline.Add(2*time.Minute))
}

func TestSettleExpiredWaitRequeuesTimers(t *testing.T) {
	db := openWaitsSQLite(t)
	tenant, store, record := queueAndClaimWaitFixture(t, db, "wait-tenant-e", "wait_wf_e")
	deadline := time.Now().UTC().Add(time.Hour)
	token, wait := suspendWaitFixture(t, store, tenant, record, deadline)
	ctx := context.Background()

	expired, err := store.ListExpiredWaits(ctx, deadline.Add(time.Minute), repository.Wait{}, 10)
	if err != nil {
		t.Fatalf("ListExpiredWaits() error = %v", err)
	}
	if len(expired) != 1 || expired[0].ID != wait.ID {
		t.Fatalf("expired waits = %+v, want the one suspension", expired)
	}

	settled, queued, err := store.SettleExpiredWait(ctx, wait.ID, repository.ExpiredResolution{
		Requeue: true, ResumeOutput: json.RawMessage(`{"timer":"fired"}`),
	}, deadline.Add(time.Minute))
	if err != nil {
		t.Fatalf("SettleExpiredWait() error = %v", err)
	}
	if settled.Outcome != repository.WaitOutcomeResumed || queued.Status != execution.StatusQueued {
		t.Errorf("settled = %+v status %q, want resumed and queued", settled, queued.Status)
	}
	resume, err := store.LoadResumeState(ctx, tenant, record.ID)
	if err != nil {
		t.Fatalf("LoadResumeState() error = %v", err)
	}
	if string(resume.ResumeOutput) != `{"timer":"fired"}` {
		t.Errorf("resume output = %s, want the timer payload", resume.ResumeOutput)
	}
	refusedAsExpired(t, store, token, deadline.Add(2*time.Minute))
}

// refusedAsExpired answers a wait that was over at its limit. Nobody had answered it,
// so whoever comes late hears of the limit.
func refusedAsExpired(t *testing.T, store *repository.GORMExecutionStore, token string, now time.Time) {
	t.Helper()
	if _, _, err := store.ResumeWait(t.Context(), "", repository.HashWaitToken(token), json.RawMessage(`{}`), now); !errors.Is(err, repository.ErrWaitExpired) {
		t.Errorf("ResumeWait() after the limit was settled = %v, want ErrWaitExpired", err)
	}
	if wait, err := store.FindWaitByToken(t.Context(), repository.HashWaitToken(token)); err != nil || !wait.TimedOut() {
		t.Errorf("TimedOut() = %v, %v, want true", wait.TimedOut(), err)
	}
}

func TestCancelWaitingCompletesItAtOnce(t *testing.T) {
	db := openWaitsSQLite(t)
	tenant, store, record := queueAndClaimWaitFixture(t, db, "wait-tenant-f", "wait_wf_f")
	suspendWaitFixture(t, store, tenant, record, time.Now().UTC().Add(time.Hour))

	cancelled, err := store.Cancel(context.Background(), tenant, record.ID)
	if err != nil {
		t.Fatalf("Cancel() error = %v", err)
	}
	if cancelled.Status != execution.StatusCancelled || cancelled.FinishedAt == nil {
		t.Errorf("cancelled = %+v, want a finished cancellation without a worker to observe it", cancelled)
	}
}

// The node a run was suspended on is where the cancellation landed, so the
// trace says so. Without the row the reloaded inspector had nothing for the
// wait node and read it as "Not reached" beside a cancelled execution.
func TestCancelWaitingRecordsTheSuspendedNodeAsCancelled(t *testing.T) {
	db := openWaitsSQLite(t)
	ctx := context.Background()
	tenant, store, record := queueAndClaimWaitFixture(t, db, "wait-tenant-f2", "wait_wf_f2")
	token, _ := suspendWaitFixture(t, store, tenant, record, time.Now().UTC().Add(time.Hour))

	if _, err := store.Cancel(ctx, tenant, record.ID); err != nil {
		t.Fatalf("Cancel() error = %v", err)
	}
	// A fresh read is the reload: the row has to be durable, not an event.
	reloaded, err := store.Get(ctx, tenant, record.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if got := len(reloaded.NodeRuns); got != 3 {
		t.Fatalf("node runs = %d, want the two before the wait plus the cancelled wait", got)
	}
	last := reloaded.NodeRuns[2]
	if last.NodeID != "approve" || last.Status != execution.StatusCancelled {
		t.Errorf("last node run = %s/%s, want approve/cancelled", last.NodeID, last.Status)
	}
	if last.Sequence != 3 || last.Attempt != 1 {
		t.Errorf("last node run sequence/attempt = %d/%d, want 3/1 after the persisted segment", last.Sequence, last.Attempt)
	}
	if last.FinishedAt == nil {
		t.Error("cancelled node run carries no finish time")
	}
	var failure struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(last.Error, &failure); err != nil || failure.Code != "execution.cancelled" {
		t.Errorf("cancelled node run error = %s, want code execution.cancelled", last.Error)
	}

	// The wait is settled with the run: nothing still holds the execution,
	// the token is spent, and the sweeper never visits it again.
	if _, err := store.FindActiveWait(ctx, tenant, record.ID); !errors.Is(err, repository.ErrNotFound) {
		t.Errorf("FindActiveWait() after cancel = %v, want ErrNotFound", err)
	}
	if _, _, err := store.ResumeWait(ctx, "", repository.HashWaitToken(token), json.RawMessage(`{}`), time.Now().UTC()); !errors.Is(err, repository.ErrWaitCancelled) || !errors.Is(err, repository.ErrWaitConsumed) {
		t.Errorf("ResumeWait() after cancel = %v, want ErrWaitCancelled", err)
	}
	expired, err := store.ListExpiredWaits(ctx, time.Now().UTC().Add(2*time.Hour), repository.Wait{}, 0)
	if err != nil {
		t.Fatalf("ListExpiredWaits() error = %v", err)
	}
	for _, wait := range expired {
		if wait.ExecutionID == record.ID {
			t.Errorf("the cancelled execution's wait is still listed for the sweeper: %+v", wait)
		}
	}

	// Cancelling again changes nothing: no second row.
	if _, err := store.Cancel(ctx, tenant, record.ID); err != nil {
		t.Fatalf("second Cancel() error = %v", err)
	}
	again, err := store.Get(ctx, tenant, record.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if got := len(again.NodeRuns); got != 3 {
		t.Errorf("node runs after a second cancel = %d, want 3", got)
	}
}

// A wait that a failed try went before is the next try of that run, not a run
// of its own, which is what the page of the execution would count.
func TestCancelWaitingRecordsTheNextTryOfItsRun(t *testing.T) {
	type row struct{ attempt, run int }
	for name, test := range map[string]struct {
		checkpoint string
		before     []row
		want       row
	}{
		"after two failed tries":            {`{"suspendRun":0}`, []row{{1, 0}, {2, 0}}, row{3, 0}},
		"in a loop, after a failed try":     {`{"suspendRun":1}`, []row{{1, 0}, {2, 0}, {1, 1}}, row{2, 1}},
		"in a loop, at the first try":       {`{"suspendRun":2}`, []row{{1, 0}, {1, 1}}, row{1, 2}},
		"a checkpoint that does not say so": {`{}`, []row{{1, 0}, {1, 1}}, row{1, 2}},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			tenant, store, record := queueAndClaimWaitFixture(t, openWaitsSQLite(t), "wait-tenant-tries", "wait_wf_tries")
			for index, before := range test.before {
				if _, err := store.CreateNodeRun(ctx, tenant, execution.NodeRun{
					TenantID: tenant.ID, ExecutionID: record.ID, NodeID: "approve", Attempt: before.attempt, RunIndex: before.run, Sequence: 3 + index,
					Status: execution.StatusFailed, StartedAt: time.Now().UTC(), LeaseOwner: record.LeaseOwner,
				}); err != nil {
					t.Fatalf("CreateNodeRun() error = %v", err)
				}
			}
			const token = "test-token-for-wait-tries-01"
			if _, _, err := store.SuspendExecution(ctx, tenant, repository.SuspendWaitParams{
				ExecutionID: record.ID, LeaseOwner: record.LeaseOwner, WorkflowID: record.WorkflowID,
				NodeID: "approve", Mode: "approval", TokenHash: repository.HashWaitToken(token), ResumeToken: token,
				Checkpoint: []byte(test.checkpoint), RunCount: 2 + len(test.before), ExpiresAt: time.Now().UTC().Add(time.Hour),
			}); err != nil {
				t.Fatalf("SuspendExecution() error = %v", err)
			}
			if _, err := store.Cancel(ctx, tenant, record.ID); err != nil {
				t.Fatalf("Cancel() error = %v", err)
			}
			reloaded, err := store.Get(ctx, tenant, record.ID)
			if err != nil {
				t.Fatalf("Get() error = %v", err)
			}
			last := reloaded.NodeRuns[len(reloaded.NodeRuns)-1]
			if got := (row{last.Attempt, last.RunIndex}); last.Status != execution.StatusCancelled || got != test.want {
				t.Errorf("the cancelled row is %s, try and run %v, want %v", last.Status, got, test.want)
			}
		})
	}
}

func TestSuspendedWaitSurvivesARestart(t *testing.T) {
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	path := filepath.Join(t.TempDir(), "kilasflow.db")
	open := func() *database.DB {
		db, err := database.Open(context.Background(), config.Database{Driver: "sqlite", DSN: path}, quiet)
		if err != nil {
			t.Fatalf("Open() error = %v", err)
		}
		if err := database.Migrate(db, quiet); err != nil {
			t.Fatalf("Migrate() error = %v", err)
		}
		return db
	}
	db := open()
	tenant, store, record := queueAndClaimWaitFixture(t, db, "wait-tenant-g", "wait_wf_g")
	token, _ := suspendWaitFixture(t, store, tenant, record, time.Now().UTC().Add(time.Hour))
	executionID := record.ID
	if err := db.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	// A new process on the same file: nothing in memory survives, so the
	// resume below proves the wait is durable state, not a goroutine.
	db = open()
	t.Cleanup(func() { _ = db.Close() })
	store = repository.NewExecutionStore(db.DB)
	hash := repository.HashWaitToken(token)
	if _, err := store.FindWaitByToken(context.Background(), hash); err != nil {
		t.Fatalf("FindWaitByToken() after restart = %v", err)
	}
	if _, queued, err := store.ResumeWait(context.Background(), "", hash, json.RawMessage(`{}`), time.Now().UTC()); err != nil {
		t.Fatalf("ResumeWait() after restart = %v", err)
	} else if queued.Status != execution.StatusQueued || queued.ID != executionID {
		t.Errorf("queued = %+v, want the same execution re-queued", queued)
	}
}
