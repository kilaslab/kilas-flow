package engine

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// keepsRun is n8n's decision table. The engine tests prove each path calls it;
// this pins the table itself, including the cells a whole run is slow to reach
// (a cancelled webhook run, a crash, a retry of a manual run).
func TestKeepsRunFollowsN8NsRules(t *testing.T) {
	keepAll := workflow.ExecutionSaving{Success: true, Error: true, Manual: true, Progress: true}
	successOff := keepAll
	successOff.Success = false
	errorOff := keepAll
	errorOff.Error = false
	manualOff := keepAll
	manualOff.Manual = false

	cases := []struct {
		name   string
		record execution.Record
		saving workflow.ExecutionSaving
		want   bool
	}{
		{"defaults keep a success", execution.Record{Status: execution.StatusSucceeded, Trigger: execution.TriggerWebhook}, keepAll, true},
		{"success none drops a webhook success", execution.Record{Status: execution.StatusSucceeded, Trigger: execution.TriggerWebhook}, successOff, false},
		{"success none keeps a webhook failure", execution.Record{Status: execution.StatusFailed, Trigger: execution.TriggerWebhook}, successOff, true},
		{"error none drops a schedule failure", execution.Record{Status: execution.StatusFailed, Trigger: execution.TriggerSchedule}, errorOff, false},
		{"error none drops a cancelled run", execution.Record{Status: execution.StatusCancelled, Trigger: execution.TriggerPoll}, errorOff, false},
		{"error none keeps a success", execution.Record{Status: execution.StatusSucceeded, Trigger: execution.TriggerSchedule}, errorOff, true},
		{"manual false drops a manual failure", execution.Record{Status: execution.StatusFailed, Trigger: execution.TriggerManual}, manualOff, false},
		{"manual setting ignores error none", execution.Record{Status: execution.StatusFailed, Trigger: execution.TriggerManual}, errorOff, true},
		{"a retry of a manual run follows success", execution.Record{Status: execution.StatusSucceeded, Trigger: execution.TriggerManual, RetryOf: "exec_1"}, successOff, false},
		{"a retry is not decided by the manual setting", execution.Record{Status: execution.StatusSucceeded, Trigger: execution.TriggerManual, RetryOf: "exec_1"}, manualOff, true},
		{"a sub-workflow run follows success", execution.Record{Status: execution.StatusSucceeded, Trigger: execution.TriggerSubworkflow}, successOff, false},
		{"a waiting run is always kept", execution.Record{Status: execution.StatusWaiting, Trigger: execution.TriggerWebhook}, workflow.ExecutionSaving{}, true},
		{"a running run is always kept", execution.Record{Status: execution.StatusRunning, Trigger: execution.TriggerManual}, workflow.ExecutionSaving{}, true},
		{"a queued run is always kept", execution.Record{Status: execution.StatusQueued, Trigger: execution.TriggerManual}, workflow.ExecutionSaving{}, true},
	}
	for _, tc := range cases {
		if got := keepsRun(tc.record, tc.saving); got != tc.want {
			t.Errorf("%s: keepsRun() = %v, want %v", tc.name, got, tc.want)
		}
	}
}
