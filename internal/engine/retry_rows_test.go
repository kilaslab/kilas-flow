package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// retrying has Hold tried three times for each item.
func (run *perItemSuspendRun) retrying() *perItemSuspendRun {
	for index := range run.ir.Nodes {
		if run.ir.Nodes[index].ID == "hold" {
			settings := run.ir.Nodes[index].Settings
			settings["retryOnFail"], settings["maxTries"], settings["waitBetweenTries"] = true, 3.0, 0.0
		}
	}
	return run
}

// holdRows is each row of Hold as its attempt and the run it is an attempt of.
func holdRows(rows []engine.NodeRun) string {
	var names []string
	for _, row := range rows {
		if row.NodeID == "hold" && !row.Skipped {
			names = append(names, fmt.Sprintf("%d of %d", row.Attempt, row.RunIndex))
		}
	}
	return strings.Join(names, ", ")
}

// A node that continues on failure is run once over its items, however often
// each is tried. Its result was a first attempt again, so the store made it a
// run of its own, and an execution's page and `$runIndex` in the preview
// counted runs the workflow never made.
func TestEveryTryOfAPerItemRunIsAnAttemptOfThatRun(t *testing.T) {
	for name, test := range map[string]struct {
		run  *perItemSuspendRun
		want string
	}{
		"one item":                        {newPerItemSuspendRun(t, "continueRegularOutput", "fail-a"), "1 of 0, 2 of 0, 3 of 0"},
		"nothing failed":                  {newPerItemSuspendRun(t, "continueRegularOutput", "a", "b"), "1 of 0"},
		"several items":                   {newPerItemSuspendRun(t, "continueErrorOutput", "a", "fail-b", "c", "fail-d"), "1 of 0, 2 of 0, 3 of 0, 4 of 0, 5 of 0"},
		"a wait between the ones to fail": {newPerItemSuspendRun(t, "continueRegularOutput", "fail-a", "wait-b", "fail-c"), "1 of 0, 2 of 0, 3 of 0, 4 of 0, 5 of 0"},
		"each batch of a loop":            {newPerItemLoopRun(t, 2, "fail-a", "b", "fail-c"), "1 of 0, 2 of 0, 3 of 0, 1 of 1, 2 of 1, 3 of 1"},
	} {
		t.Run(name, func(t *testing.T) {
			rows := test.run.retrying().resumeAll(t, passItThrough)
			if got := holdRows(rows); got != test.want {
				t.Errorf("attempts of runs = %s, want %s", got, test.want)
			}
		})
	}
}

// flaky is a Hold that fails the first try at an item starting "flaky" and
// every try at one starting "fail". Where the label goes on with "wait" it then
// suspends for an answer that completes the item, and with "ask" for one it is
// run again with, which fails if the label ends in "lost".
type flaky struct {
	tried map[string]bool
	// failing is told of each failed try, before the runner is.
	failing func(label string)
}

func (hold *flaky) Execute(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	label, _ := input["main"][0].JSON["p"].(string)
	fail := func() (workflow.NodeOutput, error) {
		if hold.failing != nil {
			hold.failing(label)
		}
		return nil, errors.New(label + " broke")
	}
	switch {
	case request.Resumed != nil && strings.HasSuffix(label, "lost"):
		return fail()
	case request.Resumed != nil:
		return workflow.NodeOutput{input["main"]}, nil
	case strings.HasPrefix(label, "fail"), strings.HasPrefix(label, "flaky") && !hold.tried[label]:
		hold.tried[label] = true
		return fail()
	case strings.Contains(label, "wait"):
		return nil, &engine.SuspendError{Mode: engine.WaitModeApproval}
	case strings.Contains(label, "ask"):
		return nil, &engine.SuspendError{Mode: engine.WaitModeApproval, Reenter: json.RawMessage(`{}`)}
	}
	return workflow.NodeOutput{input["main"]}, nil
}

// flakily gives the run a flaky Hold, tried three times for each item.
func (run *perItemSuspendRun) flakily(t *testing.T, failing func(string)) *perItemSuspendRun {
	t.Helper()
	executors := engine.NewRegistry()
	for _, id := range run.executors.Registered() {
		executor, _ := run.executors.Lookup(id)
		if id == "test.hold" {
			executor = &flaky{tried: map[string]bool{}, failing: failing}
		}
		if err := executors.Register(id, executor); err != nil {
			t.Fatalf("Register(%s) error = %v", id, err)
		}
	}
	run.executors = executors
	return run.retrying()
}

// stopping has Hold end the run when its tries are used up.
func (run *perItemSuspendRun) stopping() *perItemSuspendRun {
	for index := range run.ir.Nodes {
		if run.ir.Nodes[index].ID == "hold" {
			run.ir.Nodes[index].Settings["onError"] = "stopWorkflow"
		}
	}
	return run
}

// The tries before a wait count on after it, both where the answer completes
// the item and where the node is run again with it.
func TestTriesAreCountedAcrossAWait(t *testing.T) {
	for name, test := range map[string]struct {
		run  *perItemSuspendRun
		want string
	}{
		"among other items, completed":     {newPerItemSuspendRun(t, "continueRegularOutput", "fail-a", "flaky-wait-b", "flaky-c"), "1 of 0, 2 of 0, 3 of 0, 4 of 0, 5 of 0"},
		"among other items, run again":     {newPerItemSuspendRun(t, "continueRegularOutput", "fail-a", "flaky-ask-b", "flaky-c"), "1 of 0, 2 of 0, 3 of 0, 4 of 0, 5 of 0"},
		"run again and failed":             {newPerItemSuspendRun(t, "continueRegularOutput", "fail-a", "flaky-ask-lost", "flaky-c"), "1 of 0, 2 of 0, 3 of 0, 4 of 0, 5 of 0"},
		"alone, completed":                 {newPerItemSuspendRun(t, "continueRegularOutput", "flaky-wait-a"), "1 of 0, 2 of 0"},
		"alone, run again":                 {newPerItemSuspendRun(t, "continueRegularOutput", "flaky-ask-a"), "1 of 0, 2 of 0"},
		"twice":                            {newPerItemSuspendRun(t, "continueRegularOutput", "flaky-wait-a", "flaky-ask-b", "flaky-c"), "1 of 0, 2 of 0, 3 of 0, 4 of 0"},
		"in a loop":                        {newPerItemLoopRun(t, 2, "flaky-wait-a", "flaky-b", "flaky-ask-c", "flaky-d"), "1 of 0, 2 of 0, 3 of 0, 1 of 1, 2 of 1, 3 of 1"},
		"in a loop that stops on an error": {newPerItemLoopRun(t, 1, "flaky-wait-a", "flaky-ask-b").stopping(), "1 of 0, 2 of 0, 1 of 1, 2 of 1"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := holdRows(test.run.flakily(t, nil).resumeAll(t, passItThrough)); got != test.want {
				t.Errorf("attempts of runs = %s, want %s", got, test.want)
			}
		})
	}
}

// A resume that is refused is a row too: the try that waited, of the run it
// belonged to.
func TestARefusedResumeIsTheTryThatWaited(t *testing.T) {
	for name, test := range map[string]struct {
		run  *perItemSuspendRun
		want string
	}{
		"among other items": {newPerItemSuspendRun(t, "continueRegularOutput", "fail-a", "flaky-wait-b", "c"), "1 of 0, 2 of 0, 3 of 0, 4 of 0"},
		"alone":             {newPerItemSuspendRun(t, "continueRegularOutput", "flaky-wait-a"), "1 of 0, 2 of 0"},
		"in a loop":         {newPerItemLoopRun(t, 2, "a", "b", "fail-c", "flaky-wait-d"), "1 of 0, 1 of 1, 2 of 1, 3 of 1, 4 of 1"},
	} {
		t.Run(name, func(t *testing.T) {
			run := test.run.flakily(t, nil)
			runner, request := engine.NewRunner(run.executors), engine.Request{Input: workflow.Item{JSON: map[string]any{}}}
			result, err := runner.Run(t.Context(), run.ir, request)
			var suspended *engine.SuspendError
			if !errors.As(err, &suspended) {
				t.Fatalf("Run() error = %v, want a suspension", err)
			}
			var checkpoint engine.Checkpoint
			if err := json.Unmarshal(suspended.Checkpoint, &checkpoint); err != nil {
				t.Fatalf("decode checkpoint: %v", err)
			}
			rows := result.NodeRuns
			checkpoint.TriggerNodeID = "another"
			result, err = runner.Resume(t.Context(), run.ir, request, checkpoint, passItThrough(checkpoint))
			if err == nil {
				t.Fatal("Resume() with another trigger's checkpoint succeeded")
			}
			if got := holdRows(append(rows, result.NodeRuns...)); got != test.want {
				t.Errorf("attempts of runs = %s, want %s", got, test.want)
			}
		})
	}
}

// A run that ends on a node, by its failure or a cancel between two tries, says
// which run of the node that was. It was always the first.
func TestTheRowARunEndsOnNamesItsRun(t *testing.T) {
	for name, test := range map[string]struct {
		cancelled bool
		want      string
	}{
		"the last try failed":   {false, "1 of 0, 1 of 1, 2 of 1, 3 of 1"},
		"cancelled between two": {true, "1 of 0, 1 of 1, 2 of 1"},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			run := newPerItemLoopRun(t, 1, "a", "fail-b", "c").stopping().flakily(t, func(string) {
				if test.cancelled {
					cancel()
				}
			})
			result, err := engine.NewRunner(run.executors).Run(ctx, run.ir, engine.Request{Input: workflow.Item{JSON: map[string]any{}}})
			if err == nil {
				t.Fatal("Run() succeeded, want the failure")
			}
			if got := holdRows(result.NodeRuns); got != test.want {
				t.Errorf("attempts of runs = %s, want %s", got, test.want)
			}
			if last := result.NodeRuns[len(result.NodeRuns)-1]; last.NodeID != "hold" || (last.ErrorCode == "execution.cancelled") != test.cancelled {
				t.Errorf("the run ends on %s with %q", last.NodeID, last.ErrorCode)
			}
		})
	}
}

// The preview counts what the run counted.
func TestEvaluateExpressionCountsAPerItemRunWithRetriesOnce(t *testing.T) {
	record := storedTrace(t, "exec_retries", newPerItemSuspendRun(t, "continueRegularOutput", "fail-a", "fail-b").retrying().resumeAll(t, passItThrough))
	service := engine.NewEvaluationServiceForTest(time.Minute, "", nil)
	document := workflow.Document{ID: "wf_retries", Nodes: []workflow.Node{{ID: "hold", Name: "Hold"}}, Settings: map[string]any{}}
	evaluated, err := service.EvaluateExpression(t.Context(), record, document, "{{ $runIndex + '/' + $input.all().length }}", evalTarget("hold"))
	if err != nil || string(evaluated.Value) != `"0/2"` {
		t.Errorf("EvaluateExpression() = %s, %v, want run 0 with both items", evaluated.Value, err)
	}
	second := 1
	if _, err := service.EvaluateExpression(t.Context(), record, document, "{{ $runIndex }}", engine.ExpressionTarget{NodeID: "hold", Run: &second}); err == nil {
		t.Error("EvaluateExpression() found a second run, want one")
	}
}
