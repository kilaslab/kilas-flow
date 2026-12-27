package handlers

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/events"
)

// Every name the engine or an executor publishes must reach an EventSource
// by name. A name missing from the schema map goes out as an unnamed
// `message` frame that listeners by name never see, and huma prints a stack
// trace for each one — the canvas chat could not stream an agent's tokens
// because every ai.* event was lost this way.
func TestEveryPublishedEventNameIsRegistered(t *testing.T) {
	published := []events.Type{
		events.ExecutionStarted,
		events.ExecutionCompleted,
		events.ExecutionFailed,
		events.ExecutionCancelled,
		engine.EventExecutionWaiting,
		events.NodeStarted,
		events.NodeOutput,
		events.NodeCompleted,
		events.NodeFailed,
		events.WorkflowSaved,
		events.Type(engine.ResponseEventName),
		events.Type(engine.ConsoleEventName),
		events.Type(ai.EventModelStarted),
		events.Type(ai.EventModelDelta),
		events.Type(ai.EventModelCompleted),
		events.Type(ai.EventModelFailed),
		events.Type(ai.EventToolStarted),
		events.Type(ai.EventToolCompleted),
		events.Type(ai.EventToolFailed),
		events.Type(ai.EventToolWaiting),
		events.Type(ai.EventToolProgress),
		events.Type(ai.EventAgentCompleted),
		events.Type(ai.EventAgentFailed),
	}
	schemas := executionEventSchemas()
	for _, name := range published {
		schema, ok := schemas[string(name)]
		if !ok {
			t.Errorf("event %q has no SSE schema entry", name)
			continue
		}
		typed := typedEvent(ExecutionEvent{ExecutionID: "exec_1"}, name)
		if reflect.TypeOf(typed) != reflect.TypeOf(schema) {
			t.Errorf("typedEvent(%q) = %T, want %T", name, typed, schema)
		}
	}
}

// A name nobody registered yet still leaves as a named frame, so a client can
// listen for it and huma never logs an "unknown event type" trace.
func TestAnUnregisteredEventNameFallsBackToANamedFrame(t *testing.T) {
	typed := typedEvent(ExecutionEvent{ExecutionID: "exec_1"}, events.Type("something.new"))
	schema, ok := executionEventSchemas()[OtherEventName]
	if !ok {
		t.Fatalf("the fallback name %q has no schema entry", OtherEventName)
	}
	if reflect.TypeOf(typed) != reflect.TypeOf(schema) {
		t.Fatalf("typedEvent(unknown) = %T, want the fallback %T", typed, schema)
	}
}

// The answer to a webhook's caller is published as the caller gets it. A reader
// of the live feed is not that caller.
func TestTheLiveFeedWithholdsWhatACallerWasHanded(t *testing.T) {
	broker := events.NewBroker(events.BrokerOptions{})
	subscription := broker.Subscribe("tenant", "exec_1", 0)
	defer subscription.Close()
	broker.Publish(events.Event{
		TenantID: "tenant", ExecutionID: "exec_1", Type: events.WebhookResponse,
		Data: json.RawMessage(`{"body":"{\"token\":\"s3cret\"}","headers":{"Set-Cookie":"s3cret"}}`),
	})
	published := <-subscription.Events()
	if strings.Count(string(published.Data), "s3cret") != 2 {
		t.Errorf("published %s, want the caller's answer as it is", published.Data)
	}
	if shown := executionEventResource(published); strings.Contains(string(shown.Data), "s3cret") {
		t.Errorf("the feed shows %s", shown.Data)
	}
}

// The first run of a node is run 0, which a field left out when it is zero
// would not say. An event about no run says nothing of one.
func TestANodesEventNamesItsRun(t *testing.T) {
	for name, test := range map[string]struct {
		event events.Event
		want  string
	}{
		"the first run":  {events.Event{Type: events.NodeCompleted}, `"runIndex":0`},
		"a failed try":   {events.Event{Type: events.NodeFailed, RunIndex: 2}, `"runIndex":2`},
		"a node's start": {events.Event{Type: events.NodeStarted}, ""},
		"the run's end":  {events.Event{Type: events.ExecutionCompleted}, ""},
	} {
		encoded, err := json.Marshal(typedEvent(executionEventResource(test.event), test.event.Type))
		if err != nil {
			t.Fatalf("%s: Marshal() error = %v", name, err)
		}
		if test.want == "" && strings.Contains(string(encoded), "runIndex") || !strings.Contains(string(encoded), test.want) {
			t.Errorf("%s is sent as %s, want %q", name, encoded, test.want)
		}
	}
}

// A client can tell a step whose data was left out from one that had none.
func TestAnEventSaysThatItsDataWasLeftOut(t *testing.T) {
	for want, event := range map[string]events.Event{
		`"dataOmitted":true`: {Type: events.NodeCompleted, DataOmitted: true},
		`"runIndex":0,`:      {Type: events.NodeCompleted},
	} {
		encoded, err := json.Marshal(typedEvent(executionEventResource(event), event.Type))
		if err != nil || !strings.Contains(string(encoded), want) || strings.Contains(string(encoded), "dataOmitted") != event.DataOmitted {
			t.Errorf("sent as %s, %v, want %s", encoded, err, want)
		}
	}
}
