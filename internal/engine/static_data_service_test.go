package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// staticSetup is a migrated database, the stores and a service that keeps
// workflow static data, with one active workflow built from Code nodes and,
// where it asks for one, a node that waits for an approval.
type staticSetup struct {
	composition
	static     *repository.GORMStaticDataStore
	watched    *watchedStore
	workflowID string
	versionID  string
}

// watchedStore calls suspended and ended, when they are set, as soon as a wait or
// the end of a run is stored, before whoever stored it goes on. ending comes before
// the end of a run that the server answered itself is stored.
type watchedStore struct {
	*repository.GORMExecutionStore
	suspended     func(repository.Wait)
	ending, ended func()
}

func (store *watchedStore) UpdateRuntime(ctx context.Context, tenant repository.TenantScope, record execution.Record) (execution.Record, error) {
	record, err := store.GORMExecutionStore.UpdateRuntime(ctx, tenant, record)
	if err == nil && store.ended != nil {
		store.ended()
	}
	return record, err
}

func (store *watchedStore) RecordFinished(ctx context.Context, runs []repository.FinishedRun) error {
	if store.ending != nil {
		store.ending()
	}
	err := store.GORMExecutionStore.RecordFinished(ctx, runs)
	if err == nil && store.ended != nil {
		store.ended()
	}
	return err
}

func (store *watchedStore) SuspendExecution(ctx context.Context, tenant repository.TenantScope, params repository.SuspendWaitParams) (repository.Wait, execution.Record, error) {
	wait, record, err := store.GORMExecutionStore.SuspendExecution(ctx, tenant, params)
	if err == nil && store.suspended != nil {
		store.suspended(wait)
	}
	return wait, record, err
}

// holdType is a node that parks its run until an approval resumes it, and
// blockType one that runs until its run is cancelled.
const (
	holdType  = "test.staticHold"
	blockType = "test.staticBlock"
)

// blocked is closed when a blockType node starts running.
var blocked = make(chan struct{}, 1)

func newStaticSetup(t *testing.T, steps ...workflow.Node) staticSetup {
	t.Helper()
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := database.Open(ctx, config.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "static.db")}, logger)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, logger); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	catalog := testCatalog(t, stepType(holdType, "Hold"), stepType(blockType, "Block"))
	executors := withExecutors(t, map[string]engine.ExecutorFunc{
		holdType: func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
			return nil, &engine.SuspendError{Mode: engine.WaitModeApproval, ExpiresAt: time.Now().Add(time.Hour)}
		},
		blockType: func(ctx context.Context, _ workflow.IRNode, _ workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			blocked <- struct{}{}
			<-ctx.Done()
			return nil, ctx.Err()
		},
	})
	executionStore := repository.NewExecutionStore(db.DB)
	watched := &watchedStore{GORMExecutionStore: executionStore}
	static := repository.NewStaticDataStore(db.DB)
	service, err := engine.NewService(engine.ServiceDeps{
		Executions: watched, Catalog: catalog, StaticData: static,
		Runner: engine.NewRunner(executors), WorkerID: "test-worker",
		DefaultTimeout: 30 * time.Second, Logger: logger,
	})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	setup := staticSetup{
		composition: composition{
			executions: executionStore, workflows: repository.NewWorkflowStore(db.DB),
			catalog: catalog, service: service, tenant: repository.TenantScope{ID: "tenant-a"},
		},
		static: static, watched: watched,
	}
	document := workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, Name: "Keeps static data",
		Nodes:    append([]workflow.Node{{ID: "start", Name: "Start", Type: "kilasflow.manual", TypeVersion: workflow.V(1)}}, steps...),
		Settings: map[string]any{},
	}
	for index := range steps {
		document.Connections = append(document.Connections, workflow.Connection{
			ID: document.Nodes[index].ID + "-" + steps[index].ID, Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: document.Nodes[index].ID, Port: "main"},
			Target: workflow.Endpoint{NodeID: steps[index].ID, Port: "main"},
		})
	}
	setup.workflowID = setup.activate(t, setup.tenant, document)
	stored, err := setup.workflows.Get(ctx, setup.tenant, setup.workflowID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	setup.versionID = stored.ActiveVersion.ID
	return setup
}

func codeStep(id, name string, lines ...string) workflow.Node {
	return workflow.Node{ID: id, Name: name, Type: nodes.JSCodeNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"jsCode": strings.Join(lines, "\n")}}
}

// counting is a workflow whose first Code node counts its runs in the static
// data, and whose second fails when the input asks it to, after the first
// has changed the data.
func counting(t *testing.T) staticSetup {
	return newStaticSetup(t,
		codeStep("count", "Count",
			"const global = $getWorkflowStaticData('global')",
			"global.runs = (global.runs || 0) + 1",
			"$getWorkflowStaticData('node').lastMode = $execution.mode",
			"return [{ json: { runs: global.runs, fail: $input.first().json.fail } }]"),
		codeStep("check", "Check",
			"if ($input.first().json.fail) throw new Error('asked to fail')",
			"return $input.all()"),
	)
}

// queue queues one execution with the given trigger and input.
func (setup staticSetup) queue(t *testing.T, trigger execution.Trigger, input string) execution.Record {
	t.Helper()
	ctx := context.Background()
	var queued execution.Record
	var err error
	if trigger == execution.TriggerManual {
		queued, err = setup.executions.QueueManualLatest(ctx, setup.tenant, setup.workflowID, setup.catalog, "", json.RawMessage(input))
	} else {
		queued, err = setup.executions.QueueTriggered(ctx, setup.tenant, setup.workflowID, setup.versionID, trigger, "", json.RawMessage(input))
	}
	if err != nil {
		t.Fatalf("queue a %s run: %v", trigger, err)
	}
	return queued
}

// work runs the queued execution and returns it as it settled.
func (setup staticSetup) work(t *testing.T, queued execution.Record) execution.Record {
	t.Helper()
	ctx := context.Background()
	if worked, err := setup.service.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("RunOnce() = (%v, %v)", worked, err)
	}
	record, err := setup.executions.Get(ctx, setup.tenant, queued.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	return record
}

// run queues and runs one execution, returning the count the Count node saw
// (0 when the run did not succeed) and how it ended.
func (setup staticSetup) run(t *testing.T, trigger execution.Trigger, input string) (float64, execution.Status) {
	t.Helper()
	record := setup.work(t, setup.queue(t, trigger, input))
	var output map[string][][]workflow.Item
	_ = json.Unmarshal(record.Output, &output)
	for _, ports := range output {
		if len(ports) > 0 && len(ports[0]) > 0 {
			runs, _ := ports[0][0].JSON["runs"].(float64)
			return runs, record.Status
		}
	}
	return 0, record.Status
}

func (setup staticSetup) stored(t *testing.T) string {
	t.Helper()
	document, err := setup.static.LoadStaticData(context.Background(), setup.tenant, setup.workflowID)
	if err != nil {
		t.Fatalf("LoadStaticData() error = %v", err)
	}
	return string(document)
}

// Static data outlives every production run that changed it, as in n8n:
// one that succeeds and one that fails after a node changed it. A manual run
// from the editor reads it and changes it for itself, and leaves what is
// stored as it was.
func TestStaticDataIsSavedAfterEveryProductionRunButNotAManualOne(t *testing.T) {
	setup := counting(t)
	for want := 1.0; want <= 2; want++ {
		if runs, status := setup.run(t, execution.TriggerSchedule, `{}`); runs != want || status != execution.StatusSucceeded {
			t.Fatalf("schedule run %v saw runs = %v (%s)", want, runs, status)
		}
	}
	if got := setup.stored(t); got != `{"global":{"runs":2},"node:Count":{"lastMode":"schedule"}}` {
		t.Fatalf("stored after two scheduled runs = %s", got)
	}

	if runs, status := setup.run(t, execution.TriggerManual, `{}`); runs != 3 || status != execution.StatusSucceeded {
		t.Fatalf("the manual run saw runs = %v (%s), want 3", runs, status)
	}
	if got := setup.stored(t); got != `{"global":{"runs":2},"node:Count":{"lastMode":"schedule"}}` {
		t.Fatalf("stored after a manual run = %s, want it unchanged", got)
	}
	if _, status := setup.run(t, execution.TriggerWebhook, `{"fail":true}`); status != execution.StatusFailed {
		t.Fatalf("the failing run ended %s", status)
	}
	if got := setup.stored(t); got != `{"global":{"runs":3},"node:Count":{"lastMode":"webhook"}}` {
		t.Fatalf("stored after a failed webhook run = %s, want what it changed before it failed", got)
	}
	if runs, _ := setup.run(t, execution.TriggerWebhook, `{}`); runs != 4 {
		t.Fatalf("the next production run saw runs = %v, want 4", runs)
	}
}

// A real run retried as a trial keeps its trigger, and still leaves the data
// the next real run reads as it was.
func TestATestRunOfAProductionTriggerKeepsNoStaticData(t *testing.T) {
	setup := counting(t)
	original := setup.work(t, setup.queue(t, execution.TriggerSchedule, `{}`))
	before := setup.stored(t)
	queued, err := setup.executions.QueueRetry(context.Background(), setup.tenant, original, repository.RetryOptions{Test: true}, setup.catalog)
	if err != nil {
		t.Fatalf("QueueRetry() error = %v", err)
	}
	retry := setup.work(t, queued)
	if retry.Status != execution.StatusSucceeded || retry.Trigger != execution.TriggerSchedule || !retry.Test {
		t.Fatalf("the retry = %s, trigger %s, test %v", retry.Status, retry.Trigger, retry.Test)
	}
	if got := setup.stored(t); got != before {
		t.Fatalf("stored after the trial = %s, want %s", got, before)
	}
}

// A run cancelled while it runs keeps nothing, even what a node changed
// before the cancellation.
func TestACancelledRunKeepsNoStaticData(t *testing.T) {
	setup := newStaticSetup(t,
		codeStep("count", "Count", "$getWorkflowStaticData('global').runs = 1", "return $input.all()"),
		workflow.Node{ID: "block", Name: "Block", Type: blockType, TypeVersion: workflow.V(1)},
	)
	queued := setup.queue(t, execution.TriggerWebhook, `{}`)
	go func() {
		<-blocked
		_, _ = setup.service.Cancel(context.Background(), setup.tenant, queued.ID)
	}()
	if record := setup.work(t, queued); record.Status != execution.StatusCancelled {
		t.Fatalf("the run ended %s, want cancelled", record.Status)
	}
	if got := setup.stored(t); got != "" {
		t.Fatalf("stored after a cancelled run = %s, want nothing", got)
	}
}

// The half of a run before a Wait keeps what it changed, and the half that
// resumes reads it: the resumed run loads the stored data afresh, not an
// empty object.
func TestStaticDataChangedBeforeAWaitIsSavedAndSeenAfterIt(t *testing.T) {
	setup := newStaticSetup(t,
		codeStep("before", "Before", "$getWorkflowStaticData('global').before = true", "return $input.all()"),
		workflow.Node{ID: "hold", Name: "Hold", Type: holdType, TypeVersion: workflow.V(1)},
		codeStep("after", "After",
			"const global = $getWorkflowStaticData('global')",
			"const sawBefore = global.before === true",
			"global.after = true",
			"return [{ json: { sawBefore } }]"),
	)
	ctx := context.Background()
	queued := setup.queue(t, execution.TriggerWebhook, `{}`)
	if record := setup.work(t, queued); record.Status != execution.StatusWaiting {
		t.Fatalf("the run ended %s, want waiting", record.Status)
	}
	if got := setup.stored(t); got != `{"global":{"before":true}}` {
		t.Fatalf("stored while waiting = %s, want what the first half changed", got)
	}
	wait, err := setup.executions.FindActiveWait(ctx, setup.tenant, queued.ID)
	if err != nil {
		t.Fatalf("FindActiveWait() error = %v", err)
	}
	if _, _, err := setup.service.ResumeApproval(ctx, setup.tenant.ID, wait.ResumeToken,
		engine.ApprovalDecision{Approved: true, DecidedBy: "tester", RespondedAt: time.Now().UTC()}, false); err != nil {
		t.Fatalf("ResumeApproval() error = %v", err)
	}
	record := setup.work(t, queued)
	if record.Status != execution.StatusSucceeded || !strings.Contains(string(record.Output), `"sawBefore":true`) {
		t.Fatalf("the resumed run ended %s with %s, want it to see the first half's data", record.Status, record.Output)
	}
	if got := setup.stored(t); got != `{"global":{"before":true,"after":true}}` {
		t.Fatalf("stored after the resumed run = %s", got)
	}
}

// A wait can be answered the moment it is stored, and another worker then goes
// on with the run before the first has come back from storing it. The second
// half still finds what the first one changed, and keeps what it changes itself.
func TestStaticDataIsThereForARunThatGoesOnAtOnce(t *testing.T) {
	setup := newStaticSetup(t,
		codeStep("before", "Before", "$getWorkflowStaticData('global').before = true", "return $input.all()"),
		workflow.Node{ID: "hold", Name: "Hold", Type: holdType, TypeVersion: workflow.V(1)},
		codeStep("after", "After",
			"const global = $getWorkflowStaticData('global')",
			"const sawBefore = global.before === true",
			"global.after = true",
			"return [{ json: { sawBefore } }]"),
	)
	ctx := context.Background()
	queued := setup.queue(t, execution.TriggerWebhook, `{}`)
	setup.watched.suspended = func(wait repository.Wait) {
		if _, _, err := setup.service.ResumePassthrough(ctx, setup.tenant.ID, wait.ResumeToken, false); err != nil {
			t.Errorf("ResumePassthrough() error = %v", err)
		}
		if worked, err := setup.service.RunOnce(ctx); err != nil || !worked {
			t.Errorf("the second worker found a run: %v, error = %v", worked, err)
		}
	}
	record := setup.work(t, queued)
	if record.Status != execution.StatusSucceeded || !strings.Contains(string(record.Output), `"sawBefore":true`) {
		t.Errorf("the resumed run ended %s with %s, want it to see the first half's data", record.Status, record.Output)
	}
	if got := setup.stored(t); got != `{"global":{"before":true,"after":true}}` {
		t.Errorf("stored = %s, want what both halves changed", got)
	}
}

// Whoever sees that a run is over, in the history or by a notification, can start
// the next one, which has to find what the run left.
func TestStaticDataIsThereOnceTheRunIsOver(t *testing.T) {
	ctx := context.Background()
	inline := func(t *testing.T, setup staticSetup) {
		if err := setup.service.EnableInline(engine.InlineOptions{Concurrency: 1}); err != nil {
			t.Fatal(err)
		}
		if err := setup.service.Start(t.Context(), 1); err != nil {
			t.Fatal(err)
		}
		<-setup.inline(t).Done()
		if err := setup.service.Drain(ctx); err != nil {
			t.Fatal(err)
		}
	}
	for name, test := range map[string]struct {
		child bool
		run   func(*testing.T, staticSetup)
	}{
		"succeeded":    {run: func(t *testing.T, setup staticSetup) { setup.run(t, execution.TriggerWebhook, `{}`) }},
		"failed":       {run: func(t *testing.T, setup staticSetup) { setup.run(t, execution.TriggerWebhook, `{"fail":true}`) }},
		"inline":       {run: inline},
		"sub-workflow": {child: true, run: func(t *testing.T, setup staticSetup) { setup.run(t, execution.TriggerWebhook, `{}`) }},
	} {
		t.Run(name, func(t *testing.T) {
			setup, counts := counting(t), ""
			if counts = setup.workflowID; test.child {
				setup, counts = calling(t)
			}
			seen := ""
			setup.watched.ended = func() {
				setup.watched.ended = nil
				document, err := setup.static.LoadStaticData(ctx, setup.tenant, counts)
				if err != nil {
					t.Errorf("LoadStaticData() error = %v", err)
				}
				seen = string(document)
			}
			test.run(t, setup)
			if !strings.Contains(seen, `"runs":1`) {
				t.Errorf("stored once the run was over = %q, want its count", seen)
			}
		})
	}
}

// calling is a workflow that calls another one, which counts its runs.
func calling(t *testing.T) (setup staticSetup, counts string) {
	setup = newStaticSetup(t, codeStep("same", "Same", "return $input.all()"))
	counts = setup.activate(t, setup.tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, Name: "Counts", Settings: map[string]any{},
		Nodes: []workflow.Node{
			{ID: "start", Name: "Called", Type: nodes.ExecuteWorkflowTriggerType, TypeVersion: workflow.V(1)},
			codeStep("count", "Count", "const global = $getWorkflowStaticData('global')", "global.runs = (global.runs || 0) + 1", "return [{ json: { runs: global.runs } }]"),
		},
		Connections: []workflow.Connection{{ID: "c", Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: "start", Port: "main"}, Target: workflow.Endpoint{NodeID: "count", Port: "main"}}},
	})
	setup.workflowID = setup.activate(t, setup.tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, Name: "Calls", Settings: map[string]any{},
		Nodes: []workflow.Node{
			{ID: "start", Name: "Start", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "call", Name: "Call", Type: nodes.ExecuteWorkflowNodeType, TypeVersion: workflow.V(1), Parameters: map[string]any{"workflowId": counts}},
		},
		Connections: []workflow.Connection{{ID: "c", Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: "start", Port: "main"}, Target: workflow.Endpoint{NodeID: "call", Port: "main"}}},
	})
	stored, err := setup.workflows.Get(t.Context(), setup.tenant, setup.workflowID)
	if err != nil {
		t.Fatal(err)
	}
	setup.versionID = stored.ActiveVersion.ID
	return setup, counts
}

// inline starts a run that the server answers itself.
func (setup staticSetup) inline(t *testing.T) *engine.FastRun {
	t.Helper()
	run, err := setup.service.StartInline(t.Context(), setup.binding(), engine.Payload{Text: []byte(`{}`)}, false)
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func (setup staticSetup) binding() repository.WebhookBinding {
	return repository.WebhookBinding{TenantID: setup.tenant.ID, WorkflowID: setup.workflowID, WorkflowVersionID: setup.versionID, NodeID: "start"}
}

// On a server that runs one workflow at a time, the next run begins when the
// one before has left what it changed, not while that is still being stored.
func TestTheNextRunWaitsForTheStaticDataOfTheOneBefore(t *testing.T) {
	setup := counting(t)
	storing, store := make(chan struct{}), make(chan struct{})
	setup.watched.ending = func() {
		setup.watched.ending = nil
		close(storing)
		<-store
	}
	if err := setup.service.EnableInline(engine.InlineOptions{Concurrency: 1}); err != nil {
		t.Fatal(err)
	}
	if err := setup.service.Start(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	first := setup.inline(t)
	<-storing
	if run, err := setup.service.StartInline(t.Context(), setup.binding(), engine.Payload{Text: []byte(`{}`)}, false); !errors.Is(err, engine.ErrNotInline) {
		t.Errorf("a run began before the one before it was stored: %v, error = %v", run, err)
	}
	close(store)
	<-first.Done()
	<-setup.inline(t).Done()
	if got := setup.stored(t); !strings.Contains(got, `"runs":2`) {
		t.Errorf("stored after two runs = %s, want both counted", got)
	}
	if err := setup.service.Drain(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// A manual run, and a trial of a real one, keep what they changed for
// themselves: past every Wait, and out of the workflow's data.
func TestAManualRunKeepsItsStaticDataPastEveryWait(t *testing.T) {
	add := func(id string) workflow.Node {
		return codeStep(id, id, "const global = $getWorkflowStaticData('global')", "global.steps = (global.steps || '') + '"+id+"'", "return [{ json: { steps: global.steps } }]")
	}
	hold := func(id string) workflow.Node {
		return workflow.Node{ID: id, Name: id, Type: holdType, TypeVersion: workflow.V(1)}
	}
	setup := newStaticSetup(t, add("a"), hold("hold1"), add("b"), hold("hold2"), add("c"))
	ctx := context.Background()
	through := func(queued execution.Record) execution.Record {
		t.Helper()
		record := setup.work(t, queued)
		for range 2 {
			if record.Status != execution.StatusWaiting {
				t.Fatalf("the run ended %s with %s, want waiting", record.Status, record.Error)
			}
			wait, err := setup.executions.FindActiveWait(ctx, setup.tenant, queued.ID)
			if err != nil {
				t.Fatalf("FindActiveWait() error = %v", err)
			}
			if _, _, err := setup.service.ResumePassthrough(ctx, setup.tenant.ID, wait.ResumeToken, false); err != nil {
				t.Fatalf("ResumePassthrough() error = %v", err)
			}
			record = setup.work(t, queued)
		}
		return record
	}
	if record := through(setup.queue(t, execution.TriggerManual, `{}`)); !strings.Contains(string(record.Output), `"steps":"abc"`) {
		t.Errorf("the manual run ended %s with %s, want the changes of all three steps", record.Status, record.Output)
	}
	if got := setup.stored(t); got != "" {
		t.Errorf("stored after the manual run = %s, want nothing", got)
	}
	original := through(setup.queue(t, execution.TriggerSchedule, `{}`))
	if got := setup.stored(t); got != `{"global":{"steps":"abc"}}` {
		t.Errorf("stored after a scheduled run = %s", got)
	}
	queued, err := setup.executions.QueueRetry(ctx, setup.tenant, original, repository.RetryOptions{Test: true}, setup.catalog)
	if err != nil {
		t.Fatalf("QueueRetry() error = %v", err)
	}
	if record := through(queued); !strings.Contains(string(record.Output), `"steps":"abcabc"`) {
		t.Errorf("the trial ended %s with %s, want its changes on top of the stored ones", record.Status, record.Output)
	}
	if got := setup.stored(t); got != `{"global":{"steps":"abc"}}` {
		t.Errorf("stored after the trial = %s, want it unchanged", got)
	}
}

// An ID of another system goes through the queue and through a Wait with all of
// its digits.
func TestALargeIntegerKeepsItsDigitsPastAWait(t *testing.T) {
	setup := newStaticSetup(t,
		workflow.Node{ID: "hold", Name: "Hold", Type: holdType, TypeVersion: workflow.V(1)},
		workflow.Node{ID: "after", Name: "After", Type: nodes.NoOpNodeType, TypeVersion: workflow.V(1)},
	)
	ctx := context.Background()
	queued := setup.queue(t, execution.TriggerWebhook, `{"id":9007199254740993,"n":2}`)
	if record := setup.work(t, queued); record.Status != execution.StatusWaiting {
		t.Fatalf("the run ended %s, want waiting", record.Status)
	}
	wait, err := setup.executions.FindActiveWait(ctx, setup.tenant, queued.ID)
	if err != nil {
		t.Fatalf("FindActiveWait() error = %v", err)
	}
	if _, _, err := setup.service.ResumePassthrough(ctx, setup.tenant.ID, wait.ResumeToken, false); err != nil {
		t.Fatalf("ResumePassthrough() error = %v", err)
	}
	if record := setup.work(t, queued); !strings.Contains(string(record.Output), `"id":9007199254740993`) {
		t.Errorf("the run ended %s with %s, want the ID as it was", record.Status, record.Output)
	}
}
