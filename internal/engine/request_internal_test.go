package engine

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/eventstream"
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

// Send Event names a channel of the workspace, which listeners of both sides
// know by the same name: which side it goes to is the side of the run that
// started it all.
func TestAnEventGoesToTheSideOfTheRunThatStartedItAll(t *testing.T) {
	t.Parallel()
	hub := eventstream.NewHub()
	service := &Service{eventStreams: hub}
	listen := func(channel string) *eventstream.Listener {
		listener, err := hub.Listen(t.Context(), "tenant", channel)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(listener.Close)
		return listener
	}
	live, staging := listen("orders"), listen(eventstream.StagingChannel("orders"))
	for name, run := range map[string]struct {
		record   execution.Record
		document workflow.Document
		staging  int
	}{
		"production":                {},
		"staging":                   {document: workflow.Document{Staging: &workflow.StagingScope{}}, staging: 1},
		"a workflow staging called": {record: execution.Record{FromStaging: true}, staging: 1},
	} {
		run.record.TenantID = "tenant"
		request := service.newRequest(run.record, run.document, nil, resumeURLs{}, nil)
		if err := request.SendEvents([]eventstream.Event{{Channel: "orders", Name: "made", Data: "1"}}); err != nil {
			t.Fatal(err)
		}
		if got, want := [2]int{len(live.Take()), len(staging.Take())}, [2]int{1 - run.staging, run.staging}; got != want {
			t.Errorf("%s: events heard live and on staging = %v, want %v", name, got, want)
		}
	}
}
