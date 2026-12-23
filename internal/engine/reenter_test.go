package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A node that asks to run again after its wait (SuspendError.Reenter) goes on
// from its own state rather than being completed by the answer.

// asker takes one item at a time, or all of them in one execution, and asks
// about every item starting "ask" before it passes it on. It keeps what it
// needs in its state alone.
type asker struct {
	// calls is every execution, as "label" or "label resumed(answer)".
	calls []string
	// broken makes the execution after an answer fail.
	broken bool
}

type askerState struct {
	Item int      `json:"item"`
	Done []string `json:"done"`
}

func (asker *asker) Execute(_ context.Context, node workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	var state askerState
	answered := ""
	if request.Resumed != nil {
		if err := json.Unmarshal(request.Resumed.State, &state); err != nil {
			return nil, err
		}
		answered = fmt.Sprint(request.Resumed.Answer["approved"])
		if request.Resumed.Expired {
			answered = "expired"
		}
		asker.calls = append(asker.calls, fmt.Sprintf("resumed(%s)", answered))
	} else {
		asker.calls = append(asker.calls, "fresh")
	}
	log := func(name string) {
		request.Events.Emit(engine.NodeEvent{NodeID: node.ID, Name: "ai.model.completed", Detail: json.RawMessage(fmt.Sprintf(
			`{"call":{"id":%q,"kind":"model","name":"m","item":%d,"status":"completed","startedAt":"2026-12-03T10:00:00Z","usage":{"promptTokens":3,"completionTokens":2,"totalTokens":5}}}`, name, state.Item))})
	}
	for ; state.Item < len(input["main"]); state.Item++ {
		label, _ := input["main"][state.Item].JSON["p"].(string)
		if strings.HasPrefix(label, "ask") && answered == "" {
			log("ask-" + label)
			encoded, err := json.Marshal(state)
			if err != nil {
				return nil, err
			}
			return nil, &engine.SuspendError{Mode: engine.WaitModeApproval, Reenter: encoded}
		}
		if answered != "" {
			if asker.broken {
				return nil, errors.New("broke after the answer")
			}
			log("done-" + label)
			label, answered = label+"="+answered, ""
		}
		state.Done = append(state.Done, label)
	}
	items := make([]workflow.Item, 0, len(state.Done))
	for _, label := range state.Done {
		items = append(items, workflow.Item{JSON: map[string]any{"p": label}})
	}
	return workflow.NodeOutput{items}, nil
}

// install is executors with the asker in place of its test.hold.
func (asker *asker) install(t *testing.T, executors *engine.Registry) *engine.Registry {
	t.Helper()
	replaced := engine.NewRegistry()
	for _, id := range executors.Registered() {
		executor, _ := executors.Lookup(id)
		if id == "test.hold" {
			executor = asker
		}
		if err := replaced.Register(id, executor); err != nil {
			t.Fatalf("Register(%s) error = %v", id, err)
		}
	}
	return replaced
}

func TestANodeThatRunsAgainGoesOnFromItsState(t *testing.T) {
	for _, onError := range []string{"stopWorkflow", "continueRegularOutput", "continueErrorOutput"} {
		t.Run(onError, func(t *testing.T) {
			run := newPerItemSuspendRun(t, onError, "a", "ask-b", "c", "ask-d", "e")
			asker := &asker{}
			run.executors = asker.install(t, run.executors)
			rows := run.resumeAll(t, approveIt)

			if got, want := run.received("ok"), "a@0 ask-b=true@1 c@2 ask-d=true@3 e@4"; got != want {
				t.Errorf("downstream received %q, want %q", got, want)
			}
			if len(run.deliveries["ok"]) != 1 {
				t.Errorf("downstream ran %d times, want once", len(run.deliveries["ok"]))
			}
			// One row for the node, holding what every leg logged.
			var held []engine.NodeRun
			for _, row := range rows {
				if row.NodeID == "hold" {
					held = append(held, row)
				}
			}
			if len(held) != 1 || held[0].Error != nil || held[0].RunIndex != 0 || len(held[0].Response) != 0 {
				t.Fatalf("hold rows = %+v", held)
			}
			var log struct {
				Entries []struct {
					ID   string `json:"id"`
					Item int    `json:"item"`
				} `json:"entries"`
			}
			if err := json.Unmarshal(held[0].AILog, &log); err != nil {
				t.Fatalf("decode log: %v", err)
			}
			var logged []string
			for _, entry := range log.Entries {
				logged = append(logged, fmt.Sprintf("%s@%d", entry.ID, entry.Item))
			}
			if want := []string{"ask-ask-b@1", "done-ask-b@1", "ask-ask-d@3", "done-ask-d@3"}; !slices.Equal(logged, want) {
				t.Errorf("logged %v, want %v", logged, want)
			}
		})
	}
}

func TestANodeThatRunsAgainInALoop(t *testing.T) {
	run := newPerItemLoopRun(t, 2, "ask-a", "b", "c", "ask-d", "ask-e")
	asker := &asker{}
	run.executors = asker.install(t, run.executors)
	run.resumeAll(t, approveIt)
	if got, want := run.received("side"), "ask-a=true@0 b@1 c@2 ask-d=true@3 ask-e=true@4"; got != want {
		t.Errorf("the loop's body gave %q, want %q", got, want)
	}
	if got := len(run.deliveries["side"]); got != 3 {
		t.Errorf("%d batches, want 3", got)
	}
}

// The answer covers one try. A node set to retry must not act on it twice.
func TestAnAnswerIsNotRetried(t *testing.T) {
	for _, onError := range []string{"stopWorkflow", "continueRegularOutput"} {
		t.Run(onError, func(t *testing.T) {
			run := newPerItemSuspendRun(t, onError, "ask-a")
			for index := range run.ir.Nodes {
				if run.ir.Nodes[index].ID == "hold" {
					run.ir.Nodes[index].Settings["retryOnFail"] = true
					run.ir.Nodes[index].Settings["maxTries"] = float64(3)
					run.ir.Nodes[index].Settings["waitBetweenTries"] = float64(0)
				}
			}
			asker := &asker{broken: true}
			run.executors = asker.install(t, run.executors)
			runner := engine.NewRunner(run.executors)
			request := engine.Request{Input: workflow.Item{JSON: map[string]any{}}}
			_, err := runner.Run(context.Background(), run.ir, request)
			var suspended *engine.SuspendError
			if !errors.As(err, &suspended) {
				t.Fatalf("Run() error = %v", err)
			}
			var checkpoint engine.Checkpoint
			if err := json.Unmarshal(suspended.Checkpoint, &checkpoint); err != nil {
				t.Fatal(err)
			}
			result, err := runner.Resume(context.Background(), run.ir, request, checkpoint, approveIt(checkpoint))
			if (err != nil) != (onError == "stopWorkflow") {
				t.Errorf("Resume() error = %v", err)
			}
			if want := []string{"fresh", "resumed(true)"}; !slices.Equal(asker.calls, want) {
				t.Errorf("executed %v, want %v", asker.calls, want)
			}
			if len(result.NodeRuns) == 0 || result.NodeRuns[0].Error == nil || !strings.Contains(string(result.NodeRuns[0].AILog), "ask-ask-a") {
				t.Errorf("the failed row lost what came before the wait: %+v", result.NodeRuns)
			}
		})
	}
}

func reenterRun(t *testing.T, asker *asker, clock *waitClock, timers *waitTimerStub) (context.Context, *repository.GORMExecutionStore, *engine.Service, repository.TenantScope, string, *repository.GORMUsageStore) {
	t.Helper()
	ctx, db, store, catalog, executors, tenant := waitTestSetup(t)
	var passed int
	waitRegisterFakes(t, executors, nil, &passed, new([]workflow.NodeInput))
	executors = asker.install(t, executors)
	saved, err := repository.NewWorkflowStore(db.DB).SaveDraft(ctx, tenant, waitTestWorkflow())
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	queued, err := store.QueueManualLatest(ctx, tenant, saved.ID, catalog, "", json.RawMessage(`{"p":"ask-a"}`))
	if err != nil {
		t.Fatalf("QueueManualLatest() error = %v", err)
	}
	service := waitTestServiceWithClock(t, store, catalog, executors, "worker-1", clock, timers)
	if worked, err := service.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("RunOnce(suspend) = (%v, %v)", worked, err)
	}
	if record, err := store.Get(ctx, tenant, queued.ID); err != nil || record.Status != execution.StatusWaiting {
		t.Fatalf("status = %q (%v), want waiting", record.Status, err)
	}
	// The process that asked is gone; another one goes on.
	return ctx, store, waitTestServiceWithClock(t, store, catalog, executors, "worker-2", clock, timers), tenant, queued.ID, repository.NewUsageStore(db.DB)
}

func holdRow(t *testing.T, record execution.Record) execution.NodeRun {
	t.Helper()
	for _, row := range record.NodeRuns {
		if row.NodeID == "hold" {
			return row
		}
	}
	t.Fatalf("no row for the node that waited: %+v", record.NodeRuns)
	return execution.NodeRun{}
}

func meteredCalls(t *testing.T, ctx context.Context, usage *repository.GORMUsageStore, tenant repository.TenantScope) (calls int64) {
	t.Helper()
	day := time.Now().UTC()
	summary, err := usage.Usage(ctx, tenant, repository.UsageQuery{
		From: day.AddDate(0, 0, -2).Format(repository.UsageDayLayout), To: day.AddDate(0, 0, 2).Format(repository.UsageDayLayout),
		Granularity: repository.UsageTotal,
	})
	if err != nil {
		t.Fatalf("Usage() error = %v", err)
	}
	for _, model := range summary.Models {
		calls += model.Calls
	}
	return calls
}

func TestANodeThatRunsAgainIsAnsweredThroughTheService(t *testing.T) {
	asker := &asker{}
	ctx, store, service, tenant, id, usage := reenterRun(t, asker, newWaitClock(), &waitTimerStub{})
	links, found := service.WaitingLinks(ctx, tenant, id)
	if !found {
		t.Fatal("no waiting links")
	}
	token := links.ResumeURL[strings.LastIndex(links.ResumeURL, "/")+1:]
	if _, _, err := service.ResumeApproval(ctx, tenant.ID, token, engine.ApprovalDecision{Approved: false}, false); err != nil {
		t.Fatalf("ResumeApproval() error = %v", err)
	}
	if worked, err := service.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("RunOnce(resume) = (%v, %v)", worked, err)
	}
	record, err := store.Get(ctx, tenant, id)
	if err != nil || record.Status != execution.StatusSucceeded {
		t.Fatalf("status = %q (%v)", record.Status, err)
	}
	if want := []string{"fresh", "resumed(false)"}; !slices.Equal(asker.calls, want) {
		t.Errorf("executed %v, want %v", asker.calls, want)
	}
	row := holdRow(t, record)
	if items := waitNodeOutput(t, row.Output); len(items) != 1 || items[0]["p"] != "ask-a=false" {
		t.Errorf("output = %s", row.Output)
	}
	if calls := meteredCalls(t, ctx, usage, tenant); calls != 2 {
		t.Errorf("%d model calls metered, want the one before the wait and the one after", calls)
	}
}

// Nobody answered: the node is told, whatever the wait's mode does otherwise.
func TestANodeThatRunsAgainIsToldNobodyAnswered(t *testing.T) {
	asker, clock, timers := &asker{}, newWaitClock(), &waitTimerStub{}
	ctx, store, service, tenant, id, _ := reenterRun(t, asker, clock, timers)
	clock.Advance(engine.DefaultApprovalTTL + time.Minute)
	if settled, err := service.SweepWaits(ctx); err != nil || settled != 1 {
		t.Fatalf("SweepWaits() = (%d, %v)", settled, err)
	}
	if worked, err := service.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("RunOnce(resume) = (%v, %v)", worked, err)
	}
	record, err := store.Get(ctx, tenant, id)
	if err != nil || record.Status != execution.StatusSucceeded {
		t.Fatalf("status = %q (%v)", record.Status, err)
	}
	if want := []string{"fresh", "resumed(expired)"}; !slices.Equal(asker.calls, want) {
		t.Errorf("executed %v, want %v", asker.calls, want)
	}
}

// A run cancelled while it waits shows and meters the calls it had made.
func TestARunCancelledWhileItWaitsKeepsItsCalls(t *testing.T) {
	ctx, store, service, tenant, id, usage := reenterRun(t, &asker{}, newWaitClock(), &waitTimerStub{})
	if _, err := service.Cancel(ctx, tenant, id); err != nil {
		t.Fatalf("Cancel() error = %v", err)
	}
	record, err := store.Get(ctx, tenant, id)
	if err != nil || record.Status != execution.StatusCancelled {
		t.Fatalf("status = %q (%v)", record.Status, err)
	}
	if row := holdRow(t, record); row.Status != execution.StatusCancelled || !strings.Contains(string(row.AILog), "ask-ask-a") {
		t.Errorf("row = %+v, log %s", row, row.AILog)
	}
	if calls := meteredCalls(t, ctx, usage, tenant); calls != 1 {
		t.Errorf("%d model calls metered, want 1", calls)
	}
}
