package handlers

import (
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
)

func TestWorkflowTriggerResourceSaysWhatATriggerDoes(t *testing.T) {
	t.Parallel()
	began, opened, polled, next := time.Unix(100, 0), time.Unix(200, 0), time.Unix(300, 0), time.Unix(400, 0)
	refused := triggerproblem.LoginRefused
	for name, step := range map[string]struct {
		status  repository.TriggerStatus
		state   string
		problem triggerproblem.Code
		since   *time.Time
	}{
		"a poll that is due for the first time": {repository.TriggerStatus{NextPollAt: &next}, "starting", "", nil},
		"a poll that succeeded":                 {repository.TriggerStatus{NextPollAt: &next, LastPollAt: &polled}, "ok", "", nil},
		"a poll that failed":                    {repository.TriggerStatus{NextPollAt: &next, LastPollAt: &polled, Problem: refused, ProblemSince: &began}, "failing", refused, &began},

		"a connection being opened":        {repository.TriggerStatus{Consumes: true, Live: true, Place: 1}, "starting", "", nil},
		"a connection that stands":         {repository.TriggerStatus{Consumes: true, Live: true, Place: 1, ConnectedAt: &opened}, "ok", "", &opened},
		"a connection refused":             {repository.TriggerStatus{Consumes: true, Live: true, Place: 1, Problem: refused, ProblemSince: &began}, "failing", refused, &began},
		"one that reads part of its topic": {repository.TriggerStatus{Consumes: true, Live: true, Place: 1, ConnectedAt: &opened, Problem: triggerproblem.PartitionOffline, ProblemSince: &began}, "ok", triggerproblem.PartitionOffline, &began},
		"one whose server died":            {repository.TriggerStatus{Consumes: true, Place: 1, ConnectedAt: &opened, Problem: refused, ProblemSince: &began}, "waiting", "", nil},
		"one too many":                     {repository.TriggerStatus{Consumes: true, Place: 3}, "waiting", triggerproblem.OverLimit, nil},
	} {
		got := workflowTriggerResource(step.status, 2)
		if got.State != step.state || string(got.Problem) != string(step.problem) || got.Since != step.since {
			t.Errorf("%s: %s, problem %q since %v, want %s, %q, %v", name, got.State, got.Problem, got.Since, step.state, step.problem, step.since)
		}
		if polls := !step.status.Consumes; polls != (got.Kind == "poll") || polls != (got.NextCheck != nil) {
			t.Errorf("%s: kind %s, next check %v", name, got.Kind, got.NextCheck)
		}
	}
}
