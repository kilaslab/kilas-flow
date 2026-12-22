package webhook_test

// Tools run end to end here rather than in internal/tools: this package's
// harness is the one that holds a real store, engine and event broker.

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/tools"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// toolCallDocument is a tool taking a receipt number, followed by a chain.
func toolCallDocument(chain ...workflow.Node) workflow.Document {
	document := webhookDocument("Check status", nil, chain...)
	document.Nodes[0] = workflow.Node{
		ID: "trigger", Name: "Tool Trigger", Type: nodes.ToolTriggerNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{
			"name": "check_status", "description": "Looks up a repair.",
			"inputs": map[string]any{"values": []any{map[string]any{"name": "receipt", "type": "string"}}},
		},
	}
	return document
}

func setNode(id string, fields map[string]any) workflow.Node {
	return workflow.Node{ID: id, Name: id, Type: "kilasflow.set", TypeVersion: workflow.V(1),
		Parameters: map[string]any{"assignments": fields, "include": "none"}}
}

func respondJSON(id, body string) workflow.Node {
	return workflow.Node{ID: id, Name: id, Type: nodes.RespondNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"respondWith": "json", "responseBodyJSON": body}}
}

// toolHarness is the harness with its workflows publishing tools.
func toolHarness(t *testing.T, broker bool, timeout time.Duration, configure func(*engine.ServiceDeps)) (harness, *tools.Service) {
	t.Helper()
	h := newHarnessWith(t, configure)
	h.workflows.WithTools(nodes.ExtractTools)
	var stream *events.Broker
	if broker {
		stream = h.broker
	}
	return h, tools.NewService(h.workflows, h.runtime, webhook.NewAnswers(h.runtime, stream), timeout)
}

func TestCallingAToolRunsItsWorkflowAndReturnsTheAnswer(t *testing.T) {
	call := tools.Call{
		Input:   map[string]any{"receipt": "SRV-0012"},
		Context: map[string]any{"contact": map[string]any{"name": "Budi"}},
	}
	for name, test := range map[string]struct {
		chain  []workflow.Node
		result any
	}{
		"the last node's first item": {
			[]workflow.Node{setNode("answer", map[string]any{
				"text": map[string]any{"mode": "expression", "value": "{{ $json.input.receipt }} for {{ $json.context.contact.name }}"}})},
			map[string]any{"text": "SRV-0012 for Budi"},
		},
		"a Respond node's JSON": {
			[]workflow.Node{respondJSON("respond", `{"reply":"Ready","end_turn":true}`), setNode("after", map[string]any{"text": "ignored"})},
			map[string]any{"reply": "Ready", "end_turn": true},
		},
		"a Respond node's text": {
			[]workflow.Node{{ID: "respond", Name: "respond", Type: nodes.RespondNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"respondWith": "text", "responseBody": "Ready on Friday"}}},
			"Ready on Friday",
		},
		// What the trigger emits is the caller's own data, not an answer.
		"nothing after the trigger": {nil, nil},
	} {
		for _, broker := range []bool{true, false} {
			t.Run(name, func(t *testing.T) {
				h, service := toolHarness(t, broker, 5*time.Second, nil)
				h.activate(t, toolCallDocument(test.chain...))
				defer h.working(t)()

				outcome, err := service.Call(context.Background(), h.tenant, "check_status", call)
				if err != nil {
					t.Fatalf("Call() error = %v", err)
				}
				if outcome.Status != tools.StatusSucceeded || outcome.ExecutionID == "" || !reflect.DeepEqual(outcome.Result, test.result) {
					t.Fatalf("Call() = %+v, want %v", outcome, test.result)
				}
				awaitToolRun(t, h, outcome.ExecutionID, execution.StatusSucceeded)
				record, err := h.runtime.Get(context.Background(), h.tenant, outcome.ExecutionID)
				if err != nil || record.Trigger != execution.TriggerTool || record.TriggerNodeID != "trigger" {
					t.Fatalf("the run is %s from %q (%v), want a tool run from its trigger", record.Trigger, record.TriggerNodeID, err)
				}
				again, err := service.Outcome(context.Background(), h.tenant, outcome.ExecutionID)
				if err != nil || !reflect.DeepEqual(again, outcome) {
					t.Fatalf("Outcome() = %+v (%v), want the same answer read back", again, err)
				}
			})
		}
	}
}

func awaitToolRun(t *testing.T, h harness, executionID string, want execution.Status) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		status, _, err := h.runtime.ExecutionState(context.Background(), h.tenant, executionID)
		if err == nil && status == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the run is %s (%v), want %s", status, err, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Input the schema refuses, and a tool that is not there, queue nothing.
func TestAToolCallThatIsRefusedRunsNothing(t *testing.T) {
	h, service := toolHarness(t, true, time.Second, nil)
	active := h.activate(t, toolCallDocument())
	ctx := context.Background()

	var invalid *tools.InputError
	_, err := service.Call(ctx, h.tenant, "check_status", tools.Call{Input: map[string]any{"receipt": 12.0, "other": true}})
	if !errors.As(err, &invalid) || len(invalid.Fields) != 2 {
		t.Fatalf("Call(wrong input) error = %v, want both fields refused", err)
	}
	locations := map[string]bool{}
	for _, field := range invalid.Fields {
		locations[field.Location] = true
	}
	if !locations["body.input.receipt"] || !locations["body.input.other"] {
		t.Errorf("fields = %+v, want them located under body.input", invalid.Fields)
	}
	if _, err := service.Call(ctx, h.tenant, "check_status", tools.Call{}); !errors.As(err, &invalid) {
		t.Errorf("Call(no input) error = %v, want the missing receipt refused", err)
	}
	input := tools.Call{Input: map[string]any{"receipt": "SRV-1"}}
	if _, err := service.Call(ctx, h.tenant, "unknown", input); !errors.Is(err, repository.ErrNotFound) {
		t.Errorf("Call(unknown) error = %v, want ErrNotFound", err)
	}
	if _, err := service.Call(ctx, repository.TenantScope{ID: "another"}, "check_status", input); !errors.Is(err, repository.ErrNotFound) {
		t.Errorf("Call(another tenant) error = %v, want ErrNotFound", err)
	}
	if _, err := h.workflows.Deactivate(ctx, h.tenant, active.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Call(ctx, h.tenant, "check_status", input); !errors.Is(err, repository.ErrNotFound) {
		t.Errorf("Call(deactivated) error = %v, want ErrNotFound", err)
	}
	if worked, err := h.runtime.RunOnce(ctx); worked || err != nil {
		t.Fatalf("a refused call queued a run (%v)", err)
	}
}

func TestAToolWhoseWorkflowFailsSaysSoWithoutTheReason(t *testing.T) {
	for _, broker := range []bool{true, false} {
		h, service := toolHarness(t, broker, 5*time.Second, nil)
		h.activate(t, toolCallDocument(workflow.Node{
			ID: "stop", Name: "stop", Type: "kilasflow.stopAndError", TypeVersion: workflow.V(1),
			Parameters: map[string]any{"errorType": "errorMessage", "errorMessage": "the password is hunter2"},
		}))
		stop := h.working(t)
		outcome, err := service.Call(context.Background(), h.tenant, "check_status", tools.Call{Input: map[string]any{"receipt": "SRV-1"}})
		stop()
		if err != nil || outcome.Status != tools.StatusFailed || outcome.ExecutionID == "" || outcome.Result != nil {
			t.Fatalf("Call() = %+v (%v), want a failed call", outcome, err)
		}
		if outcome.Error != "the workflow failed before it answered" {
			t.Errorf("error = %q", outcome.Error)
		}
	}
}

// A run that outlives the wait is reported as running, and its answer is there
// to be read once it has one. So is a run whose caller went away: an error
// would invite a second run.
func TestASlowToolIsReportedAsRunning(t *testing.T) {
	h, service := toolHarness(t, true, 60*time.Millisecond, nil)
	h.activate(t, toolCallDocument(setNode("answer", map[string]any{"text": "done"})))
	call := tools.Call{Input: map[string]any{"receipt": "SRV-1"}}

	outcome, err := service.Call(context.Background(), h.tenant, "check_status", call)
	if err != nil || outcome.Status != tools.StatusRunning || outcome.ExecutionID == "" {
		t.Fatalf("Call() = %+v (%v), want it running", outcome, err)
	}
	h.drain(t)
	later, err := service.Outcome(context.Background(), h.tenant, outcome.ExecutionID)
	if err != nil || later.Status != tools.StatusSucceeded || !reflect.DeepEqual(later.Result, map[string]any{"text": "done"}) {
		t.Fatalf("Outcome() = %+v (%v), want the finished answer", later, err)
	}
	if _, err := service.Outcome(context.Background(), repository.TenantScope{ID: "another"}, outcome.ExecutionID); !errors.Is(err, repository.ErrNotFound) {
		t.Errorf("Outcome(another tenant) error = %v, want ErrNotFound", err)
	}

	patient := tools.NewService(h.workflows, h.runtime, webhook.NewAnswers(h.runtime, h.broker), time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	abandoned, err := patient.Call(ctx, h.tenant, "check_status", call)
	if err != nil || abandoned.Status != tools.StatusRunning || abandoned.ExecutionID == "" {
		t.Fatalf("Call(caller gone) = %+v (%v), want the run named and still running", abandoned, err)
	}
}

// A workflow that answers and then waits (for a person, for a customer) has
// answered: the caller is not held for the wait, in this process or another.
func TestAToolThatAnswersAndThenWaitsHasAnswered(t *testing.T) {
	for _, broker := range []bool{true, false} {
		h, service := toolHarness(t, broker, 5*time.Second, nil)
		h.activate(t, toolCallDocument(
			respondJSON("respond", `{"end_turn":true}`),
			workflow.Node{ID: "wait", Name: "wait", Type: "kilasflow.wait", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"resume": "webhook"}},
		))
		stop := h.working(t)
		outcome, err := service.Call(context.Background(), h.tenant, "check_status", tools.Call{Input: map[string]any{"receipt": "SRV-1"}})
		if err != nil || outcome.Status != tools.StatusSucceeded || !reflect.DeepEqual(outcome.Result, map[string]any{"end_turn": true}) {
			stop()
			t.Fatalf("Call(broker %v) = %+v (%v), want the answer", broker, outcome, err)
		}
		awaitToolRun(t, h, outcome.ExecutionID, execution.StatusWaiting)
		stop()
	}
}

func TestAToolCallIsRefusedOverTheTenantsQueueBound(t *testing.T) {
	h, service := toolHarness(t, true, 30*time.Millisecond, func(deps *engine.ServiceDeps) { deps.MaxQueuedPerTenant = 1 })
	h.activate(t, toolCallDocument())
	call := tools.Call{Input: map[string]any{"receipt": "SRV-1"}}
	if _, err := service.Call(context.Background(), h.tenant, "check_status", call); err != nil {
		t.Fatalf("Call(first) error = %v", err)
	}
	if _, err := service.Call(context.Background(), h.tenant, "check_status", call); !tools.IsQueueFull(err) {
		t.Fatalf("Call(second) error = %v, want the queue full", err)
	}
}

// The editor's Execute sends whatever the person typed, or nothing. The two
// keys every expression reads are there either way.
func TestAManualRunOfAToolTriggerHasBothKeys(t *testing.T) {
	h, _ := toolHarness(t, true, time.Second, nil)
	stored, err := h.workflows.SaveDraft(context.Background(), h.tenant, toolCallDocument())
	if err != nil {
		t.Fatal(err)
	}
	executions := repository.NewExecutionStore(h.db.DB)
	record, err := executions.QueueManualLatest(context.Background(), h.tenant, stored.ID, h.registry, "", nil)
	if err != nil {
		t.Fatalf("QueueManual() error = %v", err)
	}
	h.drain(t)
	finished, err := h.runtime.Get(context.Background(), h.tenant, record.ID)
	if err != nil || len(finished.NodeRuns) != 1 {
		t.Fatalf("Get() = %+v (%v)", finished, err)
	}
	var ports [][]workflow.Item
	if err := json.Unmarshal(finished.NodeRuns[0].Output, &ports); err != nil {
		t.Fatal(err)
	}
	if want := map[string]any{"input": map[string]any{}, "context": map[string]any{}}; !reflect.DeepEqual(ports[0][0].JSON, want) {
		t.Fatalf("the trigger emitted %v, want %v", ports[0][0].JSON, want)
	}
}
