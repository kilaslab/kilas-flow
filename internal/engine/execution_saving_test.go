package engine_test

// Per-workflow execution saving (FEAT-5xp08w): n8n's saveDataSuccessExecution,
// saveDataErrorExecution, saveManualExecutions and saveExecutionProgress.
//
// A run its settings say not to keep still runs and is stored exactly as any
// other run; it is only scheduled for deletion once it has ended, and deleted
// by the sweep after a grace period. These tests name each reader of a
// finished run and prove it still gets what it needs from a run that is not
// kept, then that the sweep does delete it.

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// savingGrace is the grace period the tests run with: long enough that "now"
// is safely inside it whatever the machine's speed, so the first sweep is a
// real proof that the run is held, not a race.
const savingGrace = time.Hour

// savingDocument is a manual trigger followed by a Set node, under the given
// settings.
func savingDocument(id string, settings map[string]any) workflow.Document {
	return workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: id, Name: "Saving " + id,
		Nodes: []workflow.Node{
			{ID: "manual", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "set", Name: "Stamp", Type: "kilasflow.set", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"assignments": map[string]any{"stamp": "done"}}},
		},
		Connections: []workflow.Connection{{
			ID: "c1", Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: "manual", Port: "main"},
			Target: workflow.Endpoint{NodeID: "set", Port: "main"},
		}},
		Settings: settings,
	}
}

func savingService(t *testing.T, sandbox *engineSandbox, deps engine.ServiceDeps) *engine.Service {
	t.Helper()
	deps.Executions = sandbox.store
	deps.Catalog = sandbox.catalog
	deps.Runner = engine.NewRunner(sandbox.executors)
	if deps.WorkerID == "" {
		deps.WorkerID = "saving-worker"
	}
	deps.DefaultTimeout = 30 * time.Second
	deps.UnsavedGrace = savingGrace
	service, err := engine.NewService(deps)
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	return service
}

func saveDraft(t *testing.T, sandbox *engineSandbox, tenant repository.TenantScope, document workflow.Document) string {
	t.Helper()
	stored, err := repository.NewWorkflowStore(sandbox.db.DB).SaveDraft(sandbox.ctx, tenant, document)
	if err != nil {
		t.Fatalf("SaveDraft(%q) error = %v", document.Name, err)
	}
	return stored.ID
}

func runQueued(t *testing.T, sandbox *engineSandbox, service *engine.Service, tenant repository.TenantScope, queued execution.Record) execution.Record {
	t.Helper()
	if worked, err := service.RunOnce(sandbox.ctx); err != nil || !worked {
		t.Fatalf("RunOnce() = (%v, %v), want the queued execution run", worked, err)
	}
	record, err := sandbox.store.Get(sandbox.ctx, tenant, queued.ID)
	if err != nil {
		t.Fatalf("Get(%s) right after the run error = %v: a run that is not kept must stay readable through its grace period", queued.ID, err)
	}
	return record
}

// sweep runs the unsaved-execution sweep as of now plus offset and returns how
// many runs it deleted.
func sweep(t *testing.T, sandbox *engineSandbox, offset time.Duration) int {
	t.Helper()
	discarded, err := sandbox.store.DiscardUnsaved(sandbox.ctx, time.Now().Add(offset), 0, func(string, string) error { return nil })
	if err != nil {
		t.Fatalf("DiscardUnsaved() error = %v", err)
	}
	return discarded
}

func assertGone(t *testing.T, sandbox *engineSandbox, tenant repository.TenantScope, executionID string) {
	t.Helper()
	if _, err := sandbox.store.Get(sandbox.ctx, tenant, executionID); !errors.Is(err, repository.ErrNotFound) {
		t.Fatalf("Get(%s) after the sweep error = %v, want not found", executionID, err)
	}
}

func assertKept(t *testing.T, sandbox *engineSandbox, tenant repository.TenantScope, executionID string) {
	t.Helper()
	if _, err := sandbox.store.Get(sandbox.ctx, tenant, executionID); err != nil {
		t.Fatalf("Get(%s) after the sweep error = %v, want the run kept", executionID, err)
	}
}

// The reader here is everything that reads a finished run from the API after
// it ends — `kilasflow run --wait`, the editor's run view, a test run's
// page — so the whole record, its trace and its output must still be there
// when the run ends, and gone only once the grace period has passed.
func TestAnUnsavedManualRunIsWholeUntilTheSweepDiscardsIt(t *testing.T) {
	sandbox := newEngineSandbox(t, "kilasflow.db")
	tenant := repository.TenantScope{ID: "tenant-saving-manual"}
	workflowID := saveDraft(t, sandbox, tenant, savingDocument("wf_manual_off", map[string]any{"saveManualExecutions": false}))
	service := savingService(t, sandbox, engine.ServiceDeps{})

	for _, test := range []bool{false, true} {
		queued, err := sandbox.store.QueueManualRun(sandbox.ctx, tenant, sandbox.catalog, repository.ManualRun{WorkflowID: workflowID, Test: test})
		if err != nil {
			t.Fatalf("QueueManualRun(test=%v) error = %v", test, err)
		}
		record := runQueued(t, sandbox, service, tenant, queued)
		if record.Status != execution.StatusSucceeded {
			t.Fatalf("status = %q, want succeeded", record.Status)
		}
		if record.Test != test {
			t.Errorf("test mark = %v, want %v", record.Test, test)
		}
		if got := len(record.NodeRuns); got != 2 {
			t.Errorf("node runs right after the run = %d, want 2: the editor reads the trace after the end event", got)
		}
		var outputs map[string][][]workflow.Item
		if err := json.Unmarshal(record.Output, &outputs); err != nil || len(outputs["set"]) != 1 || outputs["set"][0][0].JSON["stamp"] != "done" {
			t.Errorf("output right after the run = %s (%v), want the Set node's item", record.Output, err)
		}
	}

	if got := sweep(t, sandbox, 0); got != 0 {
		t.Fatalf("sweep inside the grace period deleted %d runs, want none", got)
	}
	if got := sweep(t, sandbox, savingGrace+time.Minute); got != 2 {
		t.Fatalf("sweep after the grace period deleted %d runs, want both (the test run included)", got)
	}
	page, err := sandbox.store.List(sandbox.ctx, tenant, repository.ExecutionFilter{WorkflowID: workflowID})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(page.Records) != 0 {
		t.Errorf("history after the sweep holds %d runs, want none", len(page.Records))
	}
}

// n8n decides a manual run by saveManualExecutions alone, and every other run
// by the success and error settings; absent settings keep everything.
func TestAManualRunFollowsSaveManualExecutionsAlone(t *testing.T) {
	cases := []struct {
		name     string
		settings map[string]any
		kept     bool
	}{
		{"absent settings keep it", map[string]any{}, true},
		{"success none does not touch a manual run", map[string]any{"saveDataSuccessExecution": "none", "saveDataErrorExecution": "none"}, true},
		{"DEFAULT reads as absent", map[string]any{"saveManualExecutions": "DEFAULT"}, true},
		{"manual true wins over success none", map[string]any{"saveManualExecutions": true, "saveDataSuccessExecution": "none"}, true},
		{"manual false wins over success all", map[string]any{"saveManualExecutions": false, "saveDataSuccessExecution": "all"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sandbox := newEngineSandbox(t, "kilasflow.db")
			tenant := repository.TenantScope{ID: "tenant-saving-rules"}
			workflowID := saveDraft(t, sandbox, tenant, savingDocument("wf_rules", tc.settings))
			queued, err := sandbox.store.QueueManualLatest(sandbox.ctx, tenant, workflowID, sandbox.catalog, "", nil)
			if err != nil {
				t.Fatalf("QueueManualLatest() error = %v", err)
			}
			runQueued(t, sandbox, savingService(t, sandbox, engine.ServiceDeps{}), tenant, queued)
			sweep(t, sandbox, savingGrace+time.Minute)
			if tc.kept {
				assertKept(t, sandbox, tenant, queued.ID)
			} else {
				assertGone(t, sandbox, tenant, queued.ID)
			}
		})
	}
}

// Reader: retry. A person retries a run from its page, which reads the
// original record, so a run that is not kept can be retried through its grace
// period. The retry is n8n's "retry" mode, not a manual run, so it follows
// the success and error settings.
func TestAnUnsavedRunCanBeRetriedAndTheRetryFollowsTheSuccessSetting(t *testing.T) {
	for _, tc := range []struct {
		success string
		kept    bool
	}{{"all", true}, {"none", false}} {
		t.Run("success "+tc.success, func(t *testing.T) {
			sandbox := newEngineSandbox(t, "kilasflow.db")
			tenant := repository.TenantScope{ID: "tenant-saving-retry"}
			workflowID := saveDraft(t, sandbox, tenant, savingDocument("wf_retry", map[string]any{
				"saveManualExecutions": false, "saveDataSuccessExecution": tc.success,
			}))
			service := savingService(t, sandbox, engine.ServiceDeps{})
			queued, err := sandbox.store.QueueManualLatest(sandbox.ctx, tenant, workflowID, sandbox.catalog, "", json.RawMessage(`{"n":1}`))
			if err != nil {
				t.Fatalf("QueueManualLatest() error = %v", err)
			}
			original := runQueued(t, sandbox, service, tenant, queued)

			retry, err := sandbox.store.QueueRetry(sandbox.ctx, tenant, original, repository.RetryOptions{}, sandbox.catalog)
			if err != nil {
				t.Fatalf("QueueRetry() of a run that is not kept error = %v, want it retryable through its grace period", err)
			}
			retried := runQueued(t, sandbox, service, tenant, retry)
			if retried.Status != execution.StatusSucceeded || retried.RetryOf != original.ID {
				t.Fatalf("retry = (%s, retryOf %q), want succeeded and retrying %q", retried.Status, retried.RetryOf, original.ID)
			}

			sweep(t, sandbox, savingGrace+time.Minute)
			assertGone(t, sandbox, tenant, original.ID)
			if tc.kept {
				assertKept(t, sandbox, tenant, retried.ID)
			} else {
				assertGone(t, sandbox, tenant, retried.ID)
			}
		})
	}
}

// Reader: a sub-workflow caller. The parent takes the child's items from the
// inline run in memory, so a child its settings say not to keep still hands
// them over, and only the child is deleted.
func TestAnUnsavedSubWorkflowStillReturnsItsItemsToTheCaller(t *testing.T) {
	setup := newComposition(t)
	childDocument := subworkflow("Child", "stamped")
	childDocument.Settings = map[string]any{"saveDataSuccessExecution": "none"}
	child := setup.activate(t, setup.tenant, childDocument)
	parent := setup.activate(t, setup.tenant, caller("Parent", child, nil))

	record := setup.runManual(t, parent, `{"customer":"Ada"}`)
	if record.Status != execution.StatusSucceeded {
		t.Fatalf("parent status = %s, error = %s", record.Status, record.Error)
	}
	var outputs map[string][][]workflow.Item
	if err := json.Unmarshal(record.Output, &outputs); err != nil {
		t.Fatalf("decode parent output: %v", err)
	}
	if items := outputs["call"]; len(items) != 1 || len(items[0]) != 1 || items[0][0].JSON["stamp"] != "stamped" {
		t.Fatalf("parent output = %#v, want the unsaved child's stamped item", outputs)
	}

	page, err := setup.executions.List(context.Background(), setup.tenant, repository.ExecutionFilter{WorkflowID: child})
	if err != nil || len(page.Records) != 1 {
		t.Fatalf("child runs before the sweep = (%d, %v), want one", len(page.Records), err)
	}
	childID := page.Records[0].ID

	discarded, err := setup.executions.DiscardUnsaved(context.Background(), time.Now().Add(engine.DefaultUnsavedGrace+time.Minute), 0, func(string, string) error { return nil })
	if err != nil || discarded != 1 {
		t.Fatalf("DiscardUnsaved() = (%d, %v), want the child alone", discarded, err)
	}
	if _, err := setup.executions.Get(context.Background(), setup.tenant, childID); !errors.Is(err, repository.ErrNotFound) {
		t.Errorf("child after the sweep error = %v, want not found", err)
	}
	if _, err := setup.executions.Get(context.Background(), setup.tenant, record.ID); err != nil {
		t.Errorf("parent after the sweep error = %v, want it kept", err)
	}
}

// Reader: the error workflow trigger. The error workflow is started from the
// failed run in memory, so a failure its settings say not to keep still
// starts it with the whole error payload; the failure itself is deleted and
// the error workflow's own run kept.
func TestAnUnsavedFailureStillStartsItsErrorWorkflow(t *testing.T) {
	sandbox := newEngineSandbox(t, "kilasflow.db")
	tenant := repository.TenantScope{ID: "tenant-saving-error"}
	errorTriggerType, failingType, seen := registerErrorWorkflowNodes(t, sandbox)
	workflows := repository.NewWorkflowStore(sandbox.db.DB)
	if _, err := workflows.SaveDraft(sandbox.ctx, tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_alert", Name: "Alert",
		Nodes: []workflow.Node{
			{ID: "onError", Name: "Error Trigger", Type: errorTriggerType, TypeVersion: workflow.V(1)},
			{ID: "alert", Name: "Alert", Type: "kilasflow.set", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"assignments": map[string]any{"alerted": "yes"}}},
		},
		Connections: []workflow.Connection{{
			ID: "c1", Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: "onError", Port: "main"},
			Target: workflow.Endpoint{NodeID: "alert", Port: "main"},
		}},
		Settings: map[string]any{},
	}); err != nil {
		t.Fatalf("SaveDraft(error workflow) error = %v", err)
	}
	stored, err := workflows.SaveDraft(sandbox.ctx, tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_fragile", Name: "Fragile",
		Nodes: []workflow.Node{
			{ID: "manual", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "failing", Name: "Failing", Type: failingType, TypeVersion: workflow.V(1)},
		},
		Connections: []workflow.Connection{{
			ID: "c1", Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: "manual", Port: "main"},
			Target: workflow.Endpoint{NodeID: "failing", Port: "main"},
		}},
		Settings: map[string]any{"errorWorkflow": "wf_alert", "saveManualExecutions": false},
	})
	if err != nil {
		t.Fatalf("SaveDraft(fragile) error = %v", err)
	}
	queued, err := sandbox.store.QueueManualLatest(sandbox.ctx, tenant, stored.ID, sandbox.catalog, "", nil)
	if err != nil {
		t.Fatalf("QueueManualLatest() error = %v", err)
	}
	service := savingService(t, sandbox, engine.ServiceDeps{ErrorTriggerType: errorTriggerType})
	failed := runQueued(t, sandbox, service, tenant, queued)
	if failed.Status != execution.StatusFailed {
		t.Fatalf("status = %q, want failed", failed.Status)
	}

	select {
	case payload := <-seen:
		executionPayload, _ := payload["execution"].(map[string]any)
		if executionPayload["id"] != queued.ID {
			t.Errorf("error workflow payload execution = %#v, want the unsaved failure %q", executionPayload, queued.ID)
		}
	case <-time.After(time.Second):
		t.Fatal("the error workflow never ran for a failure its settings say not to keep")
	}

	if got := sweep(t, sandbox, savingGrace+time.Minute); got != 1 {
		t.Fatalf("sweep deleted %d runs, want the failure alone", got)
	}
	assertGone(t, sandbox, tenant, queued.ID)
	page, err := sandbox.store.List(sandbox.ctx, tenant, repository.ExecutionFilter{WorkflowID: "wf_alert"})
	if err != nil || len(page.Records) != 1 {
		t.Fatalf("error workflow runs after the sweep = (%d, %v), want its run kept", len(page.Records), err)
	}
}

// A waiting run is never deleted, whatever its settings: its checkpoint is
// what the resume continues from. saveExecutionProgress false does not drop
// that checkpoint either. Once the run is cancelled it has ended, and is then
// scheduled like any other.
func TestAWaitingRunIsNeverDiscardedAndItsCheckpointIsAlwaysWritten(t *testing.T) {
	ctx, db, store, catalog, executors, tenant := waitTestSetup(t)
	hold := &waitSuspender{mode: engine.WaitModeApproval, expiresAt: time.Now().Add(time.Hour)}
	var calls, passCalls int
	var requests []engine.Request
	var passInputs []workflow.NodeInput
	hold.calls, hold.requests = &calls, &requests
	waitRegisterFakes(t, executors, hold, &passCalls, &passInputs)

	document := waitTestWorkflow()
	document.Settings = map[string]any{"saveManualExecutions": false, "saveExecutionProgress": false}
	saved, err := repository.NewWorkflowStore(db.DB).SaveDraft(ctx, tenant, document)
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	queued, err := store.QueueManualLatest(ctx, tenant, saved.ID, catalog, "", nil)
	if err != nil {
		t.Fatalf("QueueManualLatest() error = %v", err)
	}
	service, err := engine.NewService(engine.ServiceDeps{
		Executions: store, Catalog: catalog, Runner: engine.NewRunner(executors),
		WorkerID: "saving-wait", DefaultTimeout: 30 * time.Second, UnsavedGrace: savingGrace,
		PublicBaseURL: "https://flow.example.com",
	})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	if worked, err := service.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("RunOnce() = (%v, %v)", worked, err)
	}
	waiting, err := store.Get(ctx, tenant, queued.ID)
	if err != nil {
		t.Fatalf("Get(waiting) error = %v", err)
	}
	if waiting.Status != execution.StatusWaiting {
		t.Fatalf("status = %q, want waiting", waiting.Status)
	}
	if got := len(waiting.NodeRuns); got != 2 {
		t.Fatalf("checkpoint node runs = %d, want start and mark: saveExecutionProgress false must not drop a wait checkpoint", got)
	}

	discard := func(string, string) error { return nil }
	if got, err := store.DiscardUnsaved(ctx, time.Now().Add(100*savingGrace), 0, discard); err != nil || got != 0 {
		t.Fatalf("sweep of a waiting run = (%d, %v), want nothing deleted", got, err)
	}

	cancelled, err := service.Cancel(ctx, tenant, queued.ID)
	if err != nil || cancelled.Status != execution.StatusCancelled {
		t.Fatalf("Cancel() = (%s, %v), want cancelled", cancelled.Status, err)
	}
	if got, err := store.DiscardUnsaved(ctx, time.Now(), 0, discard); err != nil || got != 0 {
		t.Fatalf("sweep inside the grace period = (%d, %v), want nothing deleted", got, err)
	}
	if got, err := store.DiscardUnsaved(ctx, time.Now().Add(savingGrace+time.Minute), 0, discard); err != nil || got != 1 {
		t.Fatalf("sweep after the grace period = (%d, %v), want the cancelled run deleted", got, err)
	}
}

// A queued run cancelled before any worker claimed it is ended by Cancel, not
// by a worker, so Cancel applies the settings.
func TestACancelledQueuedRunFollowsItsSettings(t *testing.T) {
	sandbox := newEngineSandbox(t, "kilasflow.db")
	tenant := repository.TenantScope{ID: "tenant-saving-cancel"}
	workflowID := saveDraft(t, sandbox, tenant, savingDocument("wf_cancel", map[string]any{"saveManualExecutions": false}))
	queued, err := sandbox.store.QueueManualLatest(sandbox.ctx, tenant, workflowID, sandbox.catalog, "", nil)
	if err != nil {
		t.Fatalf("QueueManualLatest() error = %v", err)
	}
	service := savingService(t, sandbox, engine.ServiceDeps{})
	if record, err := service.Cancel(sandbox.ctx, tenant, queued.ID); err != nil || record.Status != execution.StatusCancelled {
		t.Fatalf("Cancel() = (%s, %v), want cancelled", record.Status, err)
	}
	assertKept(t, sandbox, tenant, queued.ID)
	if got := sweep(t, sandbox, savingGrace+time.Minute); got != 1 {
		t.Fatalf("sweep deleted %d runs, want the cancelled one", got)
	}
}

// saveExecutionProgress false keeps node rows out of storage until the run
// ends, as n8n does; the live view still gets every node as it finishes, once.
// With the cross-process relay on, other processes read those rows, so they
// are written as they happen whatever the setting.
func TestSaveExecutionProgressFalseWritesTheTraceAtTheEnd(t *testing.T) {
	for _, relay := range []bool{false, true} {
		name := "single process"
		if relay {
			name = "with the relay"
		}
		t.Run(name, func(t *testing.T) {
			sandbox := newEngineSandbox(t, "kilasflow.db")
			tenant := repository.TenantScope{ID: "tenant-saving-progress"}
			blocker := newBlockingNode()
			t.Cleanup(blocker.unblock)
			if err := sandbox.executors.Register("test.lease", engine.ExecutorFunc(blocker.execute)); err != nil {
				t.Fatalf("Register() error = %v", err)
			}
			queued := sandbox.queuedLeaseWorkflow(t, tenant, "wf_progress")
			// queuedLeaseWorkflow saves the document with empty settings; save
			// it again with progress off and queue against that revision.
			document := workflow.Document{
				SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_progress", Name: "Lease fixture",
				Nodes: []workflow.Node{
					{ID: "manual", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
					{ID: "slow", Name: "Lease", Type: "kilasflow.test.lease", TypeVersion: workflow.V(1)},
				},
				Connections: []workflow.Connection{{
					ID: "manual-slow", Kind: workflow.ConnectionMain,
					Source: workflow.Endpoint{NodeID: "manual", Port: "main"},
					Target: workflow.Endpoint{NodeID: "slow", Port: "main"},
				}},
				Settings: map[string]any{"saveExecutionProgress": false},
			}
			saveDraft(t, sandbox, tenant, document)
			if _, err := sandbox.store.Cancel(sandbox.ctx, tenant, queued.ID); err != nil {
				t.Fatalf("Cancel(empty-settings run) error = %v", err)
			}
			queued, err := sandbox.store.QueueManualLatest(sandbox.ctx, tenant, "wf_progress", sandbox.catalog, "", nil)
			if err != nil {
				t.Fatalf("QueueManualLatest() error = %v", err)
			}

			broker := events.NewBroker(events.BrokerOptions{SubscriberQueue: 64, BufferPerExecution: 64})
			deps := engine.ServiceDeps{Events: broker}
			if relay {
				deps.RelaySend = func(string, []string) error { return nil }
			}
			service := savingService(t, sandbox, deps)
			subscription := broker.Subscribe(tenant.ID, queued.ID, 0)
			t.Cleanup(subscription.Close)

			done := make(chan error, 1)
			go func() {
				_, err := service.RunOnce(sandbox.ctx)
				done <- err
			}()
			// Polled rather than read from blocker.started, whose send is
			// dropped when the test is not yet listening, which a loaded
			// machine makes likely.
			for deadline := time.Now().Add(10 * time.Second); blocker.callCount() == 0; time.Sleep(5 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("the run never reached its node")
				}
			}
			if !sawNodeEvent(subscription, "manual") {
				t.Error("the finished trigger was not published live: the editor's live view depends on it whatever the setting")
			}
			during, err := sandbox.store.Get(sandbox.ctx, tenant, queued.ID)
			if err != nil {
				t.Fatalf("Get(in flight) error = %v", err)
			}
			if relay && len(during.NodeRuns) == 0 {
				t.Error("no node row is durable mid-run with the relay on: another process's live view reads the rows")
			}
			if !relay && len(during.NodeRuns) != 0 {
				t.Errorf("node rows durable mid-run = %d, want none with saveExecutionProgress false", len(during.NodeRuns))
			}

			blocker.unblock()
			if err := <-done; err != nil {
				t.Fatalf("RunOnce() error = %v", err)
			}
			final, err := sandbox.store.Get(sandbox.ctx, tenant, queued.ID)
			if err != nil {
				t.Fatalf("Get() error = %v", err)
			}
			if final.Status != execution.StatusSucceeded || len(final.NodeRuns) != 2 {
				t.Fatalf("final = (%s, %d node runs), want succeeded with both rows written at the end", final.Status, len(final.NodeRuns))
			}
			replay := broker.Subscribe(tenant.ID, queued.ID, 0)
			t.Cleanup(replay.Close)
			published := map[string]int{}
			for _, event := range drainEvents(replay) {
				if event.NodeID != "" && (event.Type == events.NodeCompleted || event.Type == events.NodeFailed) {
					published[event.NodeID]++
				}
			}
			for _, nodeID := range []string{"manual", "slow"} {
				if published[nodeID] != 1 {
					t.Errorf("node %q published %d times, want once", nodeID, published[nodeID])
				}
			}
		})
	}
}

// Reader: the editor's "Execute step", which builds on the workflow's last
// manual run. Inside the grace period it reuses a run that is not kept like
// any other; once the sweep has deleted that run, the step finds nothing to
// reuse and runs the nodes it needs, as it does after retention.
func TestExecuteStepBuildsOnAnUnsavedRunUntilItIsDeleted(t *testing.T) {
	ctx := context.Background()
	workflows, executions, catalog, service := pinnedRunService(t)
	tenant := repository.TenantScope{ID: "tenant-a"}
	document := setChain("wf_step_unsaved")
	document.Settings = map[string]any{"saveManualExecutions": false}
	stored, err := workflows.SaveDraft(ctx, tenant, document)
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	queue := func() execution.Record {
		t.Helper()
		record, err := executions.QueueManualRun(ctx, tenant, catalog, repository.ManualRun{WorkflowID: stored.ID, DestinationNodeID: "b"})
		if err != nil {
			t.Fatalf("QueueManualRun() error = %v", err)
		}
		return record
	}

	first := queue()
	ranAs(t, service, executions, tenant, first.ID)
	second := queue()
	if second.ReusedExecutionID != first.ID {
		t.Fatalf("second step builds on %q, want the unsaved run %q", second.ReusedExecutionID, first.ID)
	}
	if statuses, _ := ranAs(t, service, executions, tenant, second.ID); statuses["a"] != execution.StatusReused {
		t.Errorf("second step: node a = %q, want it reused from the unsaved run inside its grace period", statuses["a"])
	}

	third := queue()
	if third.ReusedExecutionID != second.ID {
		t.Fatalf("third step builds on %q, want %q", third.ReusedExecutionID, second.ID)
	}
	// The run it was queued against is deleted before it runs; the queued
	// step itself is not finished and is kept.
	if discarded, err := executions.DiscardUnsaved(ctx, time.Now().Add(engine.DefaultUnsavedGrace+time.Minute), 0, func(string, string) error { return nil }); err != nil || discarded != 2 {
		t.Fatalf("DiscardUnsaved() = (%d, %v), want the two finished steps deleted", discarded, err)
	}
	if statuses, _ := ranAs(t, service, executions, tenant, third.ID); statuses["a"] != execution.StatusSucceeded || statuses["b"] != execution.StatusSucceeded {
		t.Errorf("third step after the sweep = %v, want the nodes above the destination run again", statuses)
	}
}

// An approval nobody answered fails at its deadline, settled by the wait sweep
// rather than by a worker; the sweep applies the settings to the run it ends.
func TestAnExpiredWaitIsDiscardedWhenItsSettingsSaySo(t *testing.T) {
	ctx, db, store, catalog, executors, tenant := waitTestSetup(t)
	clock := newWaitClock()
	timers := &waitTimerStub{}
	hold := &waitSuspender{mode: engine.WaitModeApproval, expiresAt: clock.Now().Add(250 * time.Millisecond)}
	var calls int
	var inputs []workflow.NodeInput
	hold.calls, hold.requests = &calls, &[]engine.Request{}
	waitRegisterFakes(t, executors, hold, &calls, &inputs)

	document := waitTestWorkflow()
	document.Settings = map[string]any{"saveManualExecutions": false}
	saved, err := repository.NewWorkflowStore(db.DB).SaveDraft(ctx, tenant, document)
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	queued, err := store.QueueManualLatest(ctx, tenant, saved.ID, catalog, "", nil)
	if err != nil {
		t.Fatalf("QueueManualLatest() error = %v", err)
	}
	service := waitTestServiceWithClock(t, store, catalog, executors, "saving-expiry", clock, timers)
	if worked, err := service.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("RunOnce() = (%v, %v)", worked, err)
	}
	clock.Advance(time.Second)
	if settled, err := service.SweepWaits(ctx); err != nil || settled != 1 {
		t.Fatalf("SweepWaits() = (%d, %v), want the expired approval settled", settled, err)
	}
	failed, err := store.Get(ctx, tenant, queued.ID)
	if err != nil || failed.Status != execution.StatusFailed {
		t.Fatalf("Get(expired) = (%s, %v), want it failed and still readable", failed.Status, err)
	}
	discard := func(string, string) error { return nil }
	if got, err := store.DiscardUnsaved(ctx, time.Now().Add(engine.DefaultUnsavedGrace+time.Hour), 0, discard); err != nil || got != 1 {
		t.Fatalf("DiscardUnsaved() = (%d, %v), want the expired run deleted", got, err)
	}
}

// A run whose worker kept dying is failed as crashed inside the claim, with no
// worker holding it; the crash settlement applies the settings too.
func TestACrashSettledRunFollowsItsSettings(t *testing.T) {
	sandbox := newEngineSandbox(t, "kilasflow.db")
	tenant := repository.TenantScope{ID: "tenant-saving-crash"}
	workflowID := saveDraft(t, sandbox, tenant, savingDocument("wf_crash", map[string]any{"saveManualExecutions": false}))
	queued, err := sandbox.store.QueueManualLatest(sandbox.ctx, tenant, workflowID, sandbox.catalog, "", nil)
	if err != nil {
		t.Fatalf("QueueManualLatest() error = %v", err)
	}
	service := savingService(t, sandbox, engine.ServiceDeps{})
	for claim := 0; claim <= repository.MaxExecutionReclaims; claim++ {
		if _, _, claimed, err := sandbox.store.ClaimNext(sandbox.ctx, "dying-worker", time.Now().UTC().Add(-time.Second)); err != nil || !claimed {
			t.Fatalf("claim %d = (%v, %v), want the expired lease reclaimed", claim, claimed, err)
		}
	}
	if worked, err := service.RunOnce(sandbox.ctx); err != nil || worked {
		t.Fatalf("RunOnce() = (%v, %v), want the crashed run settled and nothing run", worked, err)
	}
	crashed, err := sandbox.store.Get(sandbox.ctx, tenant, queued.ID)
	if err != nil || crashed.Status != execution.StatusFailed {
		t.Fatalf("Get(crashed) = (%s, %v), want it failed and still readable", crashed.Status, err)
	}
	if got := sweep(t, sandbox, savingGrace+time.Minute); got != 1 {
		t.Fatalf("sweep deleted %d runs, want the crashed one", got)
	}
}

// A workflow with a Respond to Chat node saves its progress as it goes
// whatever saveExecutionProgress says: its chat reads the messages from the
// stored node runs while the run works.
func TestARespondToChatWorkflowAlwaysSavesItsProgress(t *testing.T) {
	unsaved := workflow.Document{
		Settings: map[string]any{"saveExecutionProgress": false},
		Nodes:    []workflow.Node{{ID: "manual", Type: "kilasflow.manual"}},
	}
	if engine.ProgressPersisted(unsaved, false) {
		t.Error("a workflow with progress off and no chat node saves its progress")
	}
	if !engine.ProgressPersisted(unsaved, true) {
		t.Error("the relay did not force progress saving")
	}
	if !engine.ProgressPersisted(workflow.Document{}, false) {
		t.Error("progress saving is off by default")
	}
	unsaved.Nodes = append(unsaved.Nodes, workflow.Node{ID: "say", Type: engine.RespondToChatNodeType})
	if !engine.ProgressPersisted(unsaved, false) {
		t.Error("a workflow with a Respond to Chat node does not save its progress with saveExecutionProgress false")
	}
}
