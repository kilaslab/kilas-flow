package nodes_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func calendarToolCredentials(fake *fakeCalendar) credentialMap {
	return credentialMap{
		"cred-key": modelCredential(),
		"cred-calendar": {
			ID: "cred-calendar", Name: "Calendar", Type: nodes.GoogleCalendarCredentialType,
			Fields:         map[string]string{"access_token": "token"},
			AllowedDomains: []string{httptestHost(fake.server.URL)},
		},
	}
}

func TestTheGoogleCalendarToolUpdatesTheEventTheModelNames(t *testing.T) {
	fake := newFakeCalendar(t, func(calendarRequest) (int, any) {
		return http.StatusOK, map[string]any{"id": "evt/1", "htmlLink": "https://calendar.example/evt-1"}
	})
	model := newRecordingModel(t,
		toolCall("Rename_Event", map[string]any{"event": "evt/1", "title": modelTemplate}),
		assistantAnswer("renamed"),
	)
	harness := newFormHarness(t, allowing(model.server, fake.server))
	tool := harness.descriptor(t, nodes.GoogleCalendarToolNodeType, workflow.V(1), "Rename Event", map[string]any{
		"toolDescription": "Renames one event.", "resource": "event", "operation": "update",
		"calendar":     sheetsLocator("id", "primary"),
		"eventId":      formExpression("{{ $fromAI('event', 'the event id') }}"),
		"updateFields": map[string]any{"summary": formExpression("{{ $fromAI('title', 'the new title') }}")},
	}, map[string]string{nodes.GoogleCalendarCredentialType: "cred-calendar"})

	output, err := runFormAgent(t, harness.agent, model, []workflow.Item{tool}, calendarToolCredentials(fake))
	if err != nil {
		t.Fatalf("agent Execute() error = %v", err)
	}
	if output[0][0].JSON["output"] != "renamed" {
		t.Fatalf("agent output = %#v", output[0][0].JSON)
	}
	request := fake.only()
	// The model's ID is one escaped segment, and its title is sent as the
	// characters it wrote, never evaluated as a template.
	if request.String() != "PATCH /calendar/v3/calendars/primary/events/evt%2F1" {
		t.Errorf("request = %s", request)
	}
	if request.Body["summary"] != modelTemplate {
		t.Errorf("summary = %#v, want the model's text as it was", request.Body["summary"])
	}
	if turns := model.toolTurns(t); len(turns) != 1 || !strings.Contains(turns[0], "calendar.example/evt-1") {
		t.Errorf("tool turns = %v, want Google's answer", turns)
	}
}

func TestTheGoogleCalendarToolChecksAvailabilityInTheModelsWindow(t *testing.T) {
	fake := newFakeCalendar(t, func(calendarRequest) (int, any) {
		return http.StatusOK, map[string]any{"calendars": map[string]any{"primary": map[string]any{"busy": []any{}}}}
	})
	model := newRecordingModel(t,
		toolCall("Am_I_Free", map[string]any{"from": "2026-12-20T09:00:00Z", "to": "2026-12-20T10:00:00Z"}),
		assistantAnswer("you are free"),
	)
	harness := newFormHarness(t, allowing(model.server, fake.server))
	tool := harness.descriptor(t, nodes.GoogleCalendarToolNodeType, workflow.V(1), "Am I Free", map[string]any{
		"toolDescription": "Checks whether the calendar is free.", "resource": "calendar", "operation": "availability",
		"calendar": sheetsLocator("id", "primary"),
		"timeMin":  formExpression("{{ $fromAI('from', 'start of the window') }}"),
		"timeMax":  formExpression("{{ $fromAI('to', 'end of the window') }}"),
	}, map[string]string{nodes.GoogleCalendarCredentialType: "cred-calendar"})

	if _, err := runFormAgent(t, harness.agent, model, []workflow.Item{tool}, calendarToolCredentials(fake)); err != nil {
		t.Fatalf("agent Execute() error = %v", err)
	}
	request := fake.only()
	if request.String() != "POST /calendar/v3/freeBusy" || request.Body["timeMin"] != "2026-12-20T09:00:00Z" || request.Body["timeMax"] != "2026-12-20T10:00:00Z" {
		t.Errorf("request = %s %v", request, request.Body)
	}
	if turns := model.toolTurns(t); len(turns) != 1 || !strings.Contains(turns[0], `"available":true`) {
		t.Errorf("tool turns = %v, want the availability", turns)
	}
}

func TestTheGoogleCalendarToolDoesNotFillFieldsFromTheAgentsItem(t *testing.T) {
	fake := newFakeCalendar(t, nil)
	model := newRecordingModel(t,
		toolCall("Read_Event", map[string]any{}),
		assistantAnswer("done"),
	)
	harness := newFormHarness(t, allowing(model.server, fake.server))
	// The author left the event ID unset; the agent's item happens to carry a
	// field of that name. The tool must not take it from there.
	tool := harness.descriptor(t, nodes.GoogleCalendarToolNodeType, workflow.V(1), "Read Event", map[string]any{
		"toolDescription": "Reads one event.", "resource": "event", "operation": "get",
		"calendar": sheetsLocator("id", "primary"),
	}, map[string]string{nodes.GoogleCalendarCredentialType: "cred-calendar"})

	_, err := harness.agent.Execute(context.Background(), agentIR(t, map[string]any{"prompt": "Do."}), workflow.NodeInput{
		"main":  {{JSON: map[string]any{"eventId": "evt-from-item", "calendar": "someone-else@example.com"}}},
		"model": {modelItem(model.server.URL)},
		"tools": {tool},
	}, engine.Request{Credentials: calendarToolCredentials(fake), Execution: agentExecution()})
	if err != nil {
		t.Fatalf("agent Execute() error = %v", err)
	}
	if calls := fake.calls(); len(calls) != 0 {
		t.Fatalf("Google Calendar was called at %v, want the call refused for want of an event ID", calls)
	}
	turns := model.toolTurns(t)
	if len(turns) != 1 || !strings.Contains(turns[0], "tool failed") || !strings.Contains(turns[0], "eventId is required") {
		t.Errorf("tool turns = %v, want the refusal", turns)
	}
}
