package engine

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A node learns that its run retries another from the request, which is how
// Respond to Chat refuses to wait in a retry nobody's message can reach.
func TestRequestCarriesTheRunItRetries(t *testing.T) {
	t.Parallel()
	service := &Service{}
	retry := service.newRequest(execution.Record{ID: "exec-2", RetryOf: "exec-1", Trigger: execution.TriggerWebhook},
		workflow.Document{}, nil, resumeURLs{}, nil)
	if retry.Execution.RetryOf != "exec-1" {
		t.Errorf("RetryOf = %q, want the retried run", retry.Execution.RetryOf)
	}
	first := service.newRequest(execution.Record{ID: "exec-1", Trigger: execution.TriggerWebhook},
		workflow.Document{}, nil, resumeURLs{}, nil)
	if first.Execution.RetryOf != "" {
		t.Errorf("RetryOf = %q for a first run, want none", first.Execution.RetryOf)
	}
}
