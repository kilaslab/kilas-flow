package engine_test

import (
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
