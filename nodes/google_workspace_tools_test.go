package nodes_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The Google Calendar and Google Docs tools: what the author fixes, what the
// model fills, and an agent running each against a stub of Google's API.

func workspaceToolNode(t *testing.T, toolType string) node.Definition {
	t.Helper()
	definitions, _, _ := toolFormCatalogue(t, safehttp.DefaultPolicy())
	definition, found := definitions.Get(toolType, workflow.V(1))
	if !found {
		t.Fatalf("%s is not registered", toolType)
	}
	return definition
}

func calendarToolParams(extra map[string]any) map[string]any {
	parameters := map[string]any{
		"toolDescription": "Looks at the team calendar.", "resource": "event", "operation": "getAll",
		"calendar": map[string]any{"__rl": true, "mode": "id", "value": modelValue("calendar", "the calendar ID")},
		"timeMin":  modelValue("after", "the start of the window"),
		"timeMax":  modelValue("before", "the end of the window"),
	}
	for key, value := range extra {
		parameters[key] = value
	}
	return parameters
}

func docsAction(fields map[string]any) map[string]any {
	return map[string]any{"actionFields": []any{fields}}
}

func docsToolParams(extra map[string]any) map[string]any {
	parameters := map[string]any{
		"toolDescription": "Adds a line to a document.", "resource": "document", "operation": "update",
		"documentURL": modelValue("document", "the document link"),
		"actionsUi": docsAction(map[string]any{
			"action": "insert", "object": "text", "locationChoice": "endOfSegmentLocation",
			"text": modelValue("line", "the line to add"),
		}),
	}
	for key, value := range extra {
		parameters[key] = value
	}
	return parameters
}

func TestTheGoogleCalendarToolKeepsItsKindOfCallTheAuthors(t *testing.T) {
	t.Parallel()

	tool := workspaceToolNode(t, nodes.GoogleCalendarToolNodeType)
	accepted := map[string]map[string]any{
		"a model's calendar, window and limit": calendarToolParams(map[string]any{
			"returnAll": modelValue("all", "whether to list every event"),
			"limit":     modelValue("limit", "how many"),
			"options": map[string]any{
				"query": modelValue("text", "words the events hold"), "orderBy": "startTime",
				"timeZone": modelValue("zone", "the zone to answer in"),
			},
		}),
		"a create the model fills": calendarToolParams(map[string]any{
			"operation": "create", "start": modelValue("start", ""), "end": modelValue("end", ""),
			"useDefaultReminders": formExpression("{{ $fromAI('reminders', '', 'boolean') }}"),
			"additionalFields": map[string]any{
				"summary": modelValue("summary", ""), "attendees": modelValue("guests", ""),
				"sendUpdates": modelValue("notify", ""),
			},
		}),
		"an update of one occurrence": calendarToolParams(map[string]any{
			"operation": "update", "eventId": modelValue("event", ""), "modifyTarget": "instance",
			"updateFields": map[string]any{
				"start": modelValue("start", ""), "description": modelValue("notes", ""),
				"attendeesUi": map[string]any{"values": map[string]any{"mode": "add", "attendees": []any{modelValue("guest", "")}}},
			},
		}),
		"an availability check": calendarToolParams(map[string]any{
			"resource": "calendar", "operation": "availability",
			"options": map[string]any{"timezone": map[string]any{"__rl": true, "mode": "id", "value": modelValue("zone", "")}},
		}),
	}
	for name, parameters := range accepted {
		if err := tool.Validate(workflow.Node{Parameters: parameters}); err != nil {
			t.Errorf("Validate(%s) = %v", name, err)
		}
	}

	for key, value := range map[string]any{
		"operation":    formExpression("{{ $fromAI('operation') }}"),
		"resource":     formExpression("{{ $json.resource }}"),
		"modifyTarget": formExpression("{{ $fromAI('reach', 'one occurrence or the series') }}"),
	} {
		parameters := calendarToolParams(map[string]any{"operation": "update", "eventId": "evt1", key: value})
		err := tool.Validate(workflow.Node{Parameters: parameters})
		if err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("Validate(model in %s) = %v, want a refusal naming it", key, err)
		}
	}
	// $fromAI in plain text is refused wherever it is written, as every
	// tool form's is.
	plain := calendarToolParams(map[string]any{"options": map[string]any{"query": "$fromAI('text')"}})
	if err := tool.Validate(workflow.Node{Parameters: plain}); err == nil || !strings.Contains(err.Error(), "plain text") {
		t.Errorf("Validate(plain $fromAI) = %v, want the plain-text refusal", err)
	}
	// The base node's own rule still applies.
	unknown := calendarToolParams(map[string]any{"operation": "move"})
	if err := tool.Validate(workflow.Node{Parameters: unknown}); err == nil || !strings.Contains(err.Error(), "does not implement") {
		t.Errorf("Validate(move) = %v, want the Calendar node's refusal", err)
	}
}

func TestTheGoogleDocsToolKeepsEachEditsKindTheAuthors(t *testing.T) {
	t.Parallel()

	tool := workspaceToolNode(t, nodes.GoogleDocsToolNodeType)
	accepted := map[string]map[string]any{
		"an insert the model writes": docsToolParams(nil),
		"a replacement and an insert at the model's index": docsToolParams(map[string]any{"actionsUi": map[string]any{"actionFields": []any{
			map[string]any{"action": "replaceAll", "object": "text", "matchCase": true,
				"text": modelValue("find", "what to look for"), "replaceText": modelValue("with", "what to put instead")},
			map[string]any{"action": "insert", "object": "pageBreak", "locationChoice": "location",
				"index": formExpression("{{ $fromAI('at', 'where', 'number') }}")},
		}}}),
		"actions stored as JSON text": docsToolParams(map[string]any{
			"actionsUi": `{"actionFields": [{"action": "insert", "object": "text", "text": "Signed."}]}`,
		}),
		"a read of the model's document": {
			"toolDescription": "Reads a document.", "operation": "get", "documentURL": modelValue("document", ""),
		},
		"a document the model names": {
			"toolDescription": "Writes minutes.", "operation": "create", "title": modelValue("title", ""),
		},
	}
	for name, parameters := range accepted {
		if err := tool.Validate(workflow.Node{Parameters: parameters}); err != nil {
			t.Errorf("Validate(%s) = %v", name, err)
		}
	}

	insert := func(key string, value any) map[string]any {
		fields := map[string]any{"action": "insert", "object": "text", "text": "x"}
		fields[key] = value
		return docsAction(fields)
	}
	refused := map[string]struct {
		actions any
		key     string
	}{
		"the action":                {insert("action", formExpression("{{ $fromAI('kind', 'insert or delete') }}")), "actionsUi.actionFields[0].action"},
		"the object":                {insert("object", formExpression("{{ $json.object }}")), "actionsUi.actionFields[0].object"},
		"where it goes":             {insert("locationChoice", formExpression("{{ $fromAI('where') }}")), "actionsUi.actionFields[0].locationChoice"},
		"the segment":               {insert("segmentId", formExpression("{{ $fromAI('segment') }}")), "actionsUi.actionFields[0].segmentId"},
		"matching case":             {insert("matchCase", formExpression("{{ $fromAI('case', '', 'boolean') }}")), "actionsUi.actionFields[0].matchCase"},
		"a delete's span":           {docsAction(map[string]any{"action": "delete", "object": "contentRange", "startIndex": 1.0, "endIndex": formExpression("{{ $fromAI('end', '', 'number') }}")}), "actionsUi.actionFields[0].endIndex"},
		"a kind written as = text":  {insert("action", "={{ $fromAI('kind') }}"), "actionsUi.actionFields[0].action"},
		"the whole list":            {formExpression("{{ $fromAI('edits', '', 'json') }}"), "actionsUi"},
		"the list as template text": {`{"actionFields": [{"action": "{{ $json.kind }}"}]}`, "actionsUi"},
		"the list of actions":       {map[string]any{"actionFields": formExpression("{{ $fromAI('edits', '', 'json') }}")}, "actionsUi.actionFields"},
		"one action":                {map[string]any{"actionFields": []any{formExpression("{{ $fromAI('edit', '', 'json') }}")}}, "actionsUi.actionFields[0]"},
	}
	for name, test := range refused {
		err := tool.Validate(workflow.Node{Parameters: docsToolParams(map[string]any{"actionsUi": test.actions})})
		var refusal *nodes.ToolFormParameterError
		if !errors.As(err, &refusal) || refusal.Key != test.key {
			t.Errorf("Validate(model chooses %s) = %v, want a refusal on %s", name, err, test.key)
		}
	}
	for key, value := range map[string]any{
		"operation": formExpression("{{ $fromAI('operation') }}"),
		"resource":  "{{ 'document' }}",
	} {
		err := tool.Validate(workflow.Node{Parameters: docsToolParams(map[string]any{key: value})})
		if err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("Validate(model in %s) = %v, want a refusal naming it", key, err)
		}
	}
	plain := docsToolParams(map[string]any{"actionsUi": insert("text", "Note: $fromAI('line')")})
	if err := tool.Validate(workflow.Node{Parameters: plain}); err == nil || !strings.Contains(err.Error(), "plain text") {
		t.Errorf("Validate(plain $fromAI) = %v, want the plain-text refusal", err)
	}
}

// CheckToolForm is what the importer asks; a type that is not a tool form has
// nothing to refuse.
func TestCheckToolFormJudgesOnlyToolForms(t *testing.T) {
	t.Parallel()

	operation := map[string]any{"operation": formExpression("{{ $fromAI('operation') }}")}
	var refusal *nodes.ToolFormParameterError
	if err := nodes.CheckToolForm(nodes.GoogleCalendarToolNodeType, operation); !errors.As(err, &refusal) || refusal.Key != "operation" {
		t.Errorf("CheckToolForm(calendar tool) = %v, want a refusal on operation", err)
	}
	if err := nodes.CheckToolForm(nodes.GoogleCalendarNodeType, operation); err != nil {
		t.Errorf("CheckToolForm(the node itself) = %v, want nil", err)
	}
	named := map[string]any{"toolName": "x", "toolDescription": "Calls $fromAI('nothing') by name.", "operation": "get"}
	if err := nodes.CheckToolForm(nodes.GoogleDocsToolNodeType, named); err != nil {
		t.Errorf("CheckToolForm(tool naming) = %v, want the tool's own text left alone", err)
	}
}

// --- Run through an agent ---------------------------------------------------------

type workspaceAgentRig struct {
	fake    *fakeGoogle
	model   *recordingModel
	harness formHarness
	creds   credentialMap
}

// newWorkspaceAgentRig aims the Calendar and Docs API roots at one stub. Not
// parallel: the roots are package variables.
func newWorkspaceAgentRig(t *testing.T, bodies ...string) *workspaceAgentRig {
	t.Helper()
	fake := newFakeGoogle(t)
	t.Cleanup(nodes.SetGoogleWorkspaceAPIRootsForTest(fake.server.URL+"/calendar/v3", fake.server.URL+"/v1"))
	model := newRecordingModel(t, bodies...)
	host := httptestHost(fake.server.URL)
	credential := func(id, credentialType string) engine.Credential {
		return engine.Credential{
			ID: id, Name: "Google", Type: credentialType,
			Fields: map[string]string{"access_token": "token"}, AllowedDomains: []string{host},
		}
	}
	return &workspaceAgentRig{
		fake: fake, model: model, harness: newFormHarness(t, allowing(model.server, fake.server)),
		creds: credentialMap{
			"cred-key":      modelCredential(),
			"cred-calendar": credential("cred-calendar", nodes.GoogleCalendarCredentialType),
			"cred-docs":     credential("cred-docs", nodes.GoogleDocsCredentialType),
		},
	}
}

func (rig *workspaceAgentRig) calendarTool(t *testing.T, name string, parameters map[string]any) workflow.Item {
	t.Helper()
	return rig.harness.descriptor(t, nodes.GoogleCalendarToolNodeType, workflow.V(1), name, parameters,
		map[string]string{nodes.GoogleCalendarCredentialType: "cred-calendar"})
}

func (rig *workspaceAgentRig) docsTool(t *testing.T, name string, parameters map[string]any) workflow.Item {
	t.Helper()
	return rig.harness.descriptor(t, nodes.GoogleDocsToolNodeType, workflow.V(1), name, parameters,
		map[string]string{nodes.GoogleDocsCredentialType: "cred-docs"})
}

func (rig *workspaceAgentRig) run(t *testing.T, tools ...workflow.Item) {
	t.Helper()
	if _, err := runFormAgent(t, rig.harness.agent, rig.model, tools, rig.creds); err != nil {
		t.Fatalf("agent Execute() error = %v\ncalls: %#v", err, rig.fake.recorded())
	}
}

// offered is every tool the agent's first model turn offered, by name.
func (rig *workspaceAgentRig) offered(t *testing.T) map[string]struct {
	Description string
	Properties  map[string]any
} {
	t.Helper()
	rig.model.mu.Lock()
	defer rig.model.mu.Unlock()
	if len(rig.model.requests) == 0 {
		t.Fatal("the model was never called")
	}
	var request struct {
		Tools []struct {
			Function struct {
				Name        string `json:"name"`
				Description string `json:"description"`
				Parameters  struct {
					Properties map[string]any `json:"properties"`
				} `json:"parameters"`
			} `json:"function"`
		} `json:"tools"`
	}
	if err := json.Unmarshal([]byte(rig.model.requests[0]), &request); err != nil {
		t.Fatalf("decode the model request: %v", err)
	}
	offered := map[string]struct {
		Description string
		Properties  map[string]any
	}{}
	for _, tool := range request.Tools {
		offered[tool.Function.Name] = struct {
			Description string
			Properties  map[string]any
		}{tool.Function.Description, tool.Function.Parameters.Properties}
	}
	return offered
}

// The model's calendar, window and search words reach Google as the values
// they are: in the path, as times, and as search text that is never evaluated.
func TestTheGoogleCalendarToolListsTheEventsTheModelAsksFor(t *testing.T) {
	rig := newWorkspaceAgentRig(t,
		toolCall("Team_Calendar", map[string]any{
			"calendar": "team@example.test", "after": "2027-01-04T09:00:00Z", "before": "2027-01-05T09:00:00Z",
			"text": modelTemplate,
		}),
		assistantAnswer("one meeting"),
	)
	rig.fake.on("GET /calendar/v3/calendars/team@example.test/events", func(fakeGoogleCall) (int, any) {
		return http.StatusOK, map[string]any{"items": []any{map[string]any{"id": "evt1", "summary": "Planning"}}}
	})
	tool := rig.calendarTool(t, "Team Calendar", calendarToolParams(map[string]any{
		"options": map[string]any{"query": modelValue("text", "words the events hold")},
	}))

	rig.run(t, tool)
	offered := rig.offered(t)["Team_Calendar"]
	if offered.Description != "Looks at the team calendar." {
		t.Errorf("description offered = %q", offered.Description)
	}
	for _, key := range []string{"calendar", "after", "before", "text"} {
		if _, named := offered.Properties[key]; !named {
			t.Errorf("the tool offers %v, want %s among them", offered.Properties, key)
		}
	}
	calls := rig.fake.recorded()
	if len(calls) != 1 {
		t.Fatalf("calls = %#v, want one list", calls)
	}
	query := calls[0].Query
	if query.Get("timeMin") != "2027-01-04T09:00:00Z" || query.Get("timeMax") != "2027-01-05T09:00:00Z" {
		t.Errorf("window = %s to %s", query.Get("timeMin"), query.Get("timeMax"))
	}
	if query.Get("q") != modelTemplate || strings.Contains(query.Encode(), secretValue) {
		t.Errorf("q = %q, want the model's text as it was sent", query.Get("q"))
	}
	if turns := rig.model.toolTurns(t); len(turns) != 1 || !strings.Contains(turns[0], "Planning") {
		t.Errorf("tool turns = %v, want the listed event", turns)
	}
}

func TestTheGoogleCalendarToolCreatesTheEventTheModelDescribes(t *testing.T) {
	rig := newWorkspaceAgentRig(t,
		toolCall("Book_Meeting", map[string]any{
			"start": "2027-01-04T09:00:00Z", "end": "2027-01-04T09:30:00Z", "summary": modelTemplate,
			"guests": "ada@example.test",
		}),
		assistantAnswer("booked"),
	)
	rig.fake.on("POST /calendar/v3/calendars/primary/events", echoEvent("new1"))
	tool := rig.calendarTool(t, "Book Meeting", map[string]any{
		"toolDescription": "Books a meeting.", "resource": "event", "operation": "create", "calendar": "primary",
		"start": modelValue("start", "when it starts"), "end": modelValue("end", "when it ends"),
		"additionalFields": map[string]any{
			"summary": modelValue("summary", "the title"), "attendees": modelValue("guests", "who to invite"),
		},
	})

	rig.run(t, tool)
	calls := rig.fake.recorded()
	if len(calls) != 1 {
		t.Fatalf("calls = %#v, want one insert", calls)
	}
	body := calls[0].Body
	if body["summary"] != modelTemplate {
		t.Errorf("summary = %#v, want the model's text as it was sent", body["summary"])
	}
	if start, _ := body["start"].(map[string]any); start["dateTime"] != "2027-01-04T09:00:00Z" {
		t.Errorf("start = %#v", body["start"])
	}
	attendees, _ := body["attendees"].([]any)
	if len(attendees) != 1 || attendees[0].(map[string]any)["email"] != "ada@example.test" {
		t.Errorf("attendees = %#v", body["attendees"])
	}
}

// A calendar ID the model sends is one escaped path segment, and a dot
// segment, which would climb out of the calendar's path, is refused before
// anything is sent.
func TestTheGoogleCalendarToolRefusesADotSegmentCalendarFromTheModel(t *testing.T) {
	rig := newWorkspaceAgentRig(t,
		toolCall("Team_Calendar", map[string]any{
			"calendar": "..", "after": "2027-01-04T09:00:00Z", "before": "2027-01-05T09:00:00Z",
		}),
		assistantAnswer("could not"),
	)
	tool := rig.calendarTool(t, "Team Calendar", calendarToolParams(nil))

	rig.run(t, tool)
	if calls := rig.fake.recorded(); len(calls) != 0 {
		t.Fatalf("Google was called: %#v", calls)
	}
	if turns := rig.model.toolTurns(t); len(turns) != 1 || !strings.Contains(turns[0], "calendar ID") {
		t.Errorf("tool turns = %v, want the refusal the model reads", turns)
	}
}

// The model's document and line reach the batch update as data.
func TestTheGoogleDocsToolInsertsTheTextTheModelWrites(t *testing.T) {
	rig := newWorkspaceAgentRig(t,
		toolCall("Meeting_Notes", map[string]any{
			"document": "https://docs.google.com/document/d/doc_42/edit", "line": modelTemplate,
		}),
		assistantAnswer("added"),
	)
	rig.fake.on("POST /v1/documents/doc_42:batchUpdate", func(fakeGoogleCall) (int, any) {
		return http.StatusOK, map[string]any{"documentId": "doc_42", "replies": []any{map[string]any{}}}
	})
	tool := rig.docsTool(t, "Meeting Notes", docsToolParams(nil))

	rig.run(t, tool)
	if offered, found := rig.offered(t)["Meeting_Notes"]; !found || offered.Description != "Adds a line to a document." {
		t.Errorf("offered = %#v (found %v)", offered, found)
	}
	calls := rig.fake.recorded()
	if len(calls) != 1 {
		t.Fatalf("calls = %#v, want one batch update", calls)
	}
	requests, _ := calls[0].Body["requests"].([]any)
	if len(requests) != 1 {
		t.Fatalf("requests = %#v", calls[0].Body)
	}
	insert, _ := requests[0].(map[string]any)["insertText"].(map[string]any)
	if insert["text"] != modelTemplate || insert["endOfSegmentLocation"] == nil {
		t.Errorf("insert = %#v, want the model's text, at the end of the body", insert)
	}
}

func TestTheGoogleDocsToolReplacesTheTextTheModelNames(t *testing.T) {
	rig := newWorkspaceAgentRig(t,
		toolCall("Fill_Template", map[string]any{"find": "{{client}}", "with": "Ada Ltd"}),
		assistantAnswer("filled"),
	)
	rig.fake.on("POST /v1/documents/doc_7:batchUpdate", func(fakeGoogleCall) (int, any) {
		return http.StatusOK, map[string]any{"documentId": "doc_7", "replies": []any{
			map[string]any{"replaceAllText": map[string]any{"occurrencesChanged": 2.0}},
		}}
	})
	tool := rig.docsTool(t, "Fill Template", docsToolParams(map[string]any{
		"documentURL": "doc_7",
		"actionsUi": docsAction(map[string]any{
			"action": "replaceAll", "object": "text", "matchCase": true,
			"text": modelValue("find", "what to look for"), "replaceText": modelValue("with", "what to put instead"),
		}),
	}))

	rig.run(t, tool)
	calls := rig.fake.recorded()
	if len(calls) != 1 {
		t.Fatalf("calls = %#v", calls)
	}
	replace := calls[0].Body["requests"].([]any)[0].(map[string]any)["replaceAllText"].(map[string]any)
	if replace["replaceText"] != "Ada Ltd" || replace["containsText"].(map[string]any)["text"] != "{{client}}" ||
		replace["containsText"].(map[string]any)["matchCase"] != true {
		t.Errorf("replace = %#v", replace)
	}
	if turns := rig.model.toolTurns(t); len(turns) != 1 || !strings.Contains(turns[0], "occurrencesChanged") {
		t.Errorf("tool turns = %v", turns)
	}
}

// The executors check a tool call themselves, before anything leaves for
// Google, whatever reached them.
func TestTheWorkspaceExecutorsRefuseAToolCallWhoseKindIsNotTheAuthors(t *testing.T) {
	fake := newFakeGoogle(t)
	t.Cleanup(nodes.SetGoogleWorkspaceAPIRootsForTest(fake.server.URL+"/calendar/v3", fake.server.URL+"/v1"))
	asTool := func(credentialType string) engine.Request {
		request := fake.request(credentialType, "UTC")
		request.FromAIArguments = map[string]any{"kind": "delete", "reach": "event"}
		return request
	}
	cases := []struct {
		name     string
		executor engine.Executor
		credType string
		params   map[string]any
		key      string
	}{
		{"calendar operation", nodes.NewGoogleCalendarExecutor(fake.policy()), nodes.GoogleCalendarCredentialType,
			map[string]any{"operation": formExpression("{{ $fromAI('kind') }}"), "calendar": "primary", "eventId": "evt1"}, "operation"},
		{"calendar reach", nodes.NewGoogleCalendarExecutor(fake.policy()), nodes.GoogleCalendarCredentialType,
			map[string]any{"operation": "update", "calendar": "primary", "eventId": "evt1",
				"modifyTarget": formExpression("{{ $fromAI('reach') }}")}, "modifyTarget"},
		{"docs action", nodes.NewGoogleDocsExecutor(fake.policy()), nodes.GoogleDocsCredentialType,
			map[string]any{"operation": "update", "documentURL": "doc1",
				"actionsUi": docsAction(map[string]any{"action": formExpression("{{ $fromAI('kind') }}"), "object": "contentRange",
					"startIndex": 1.0, "endIndex": 400.0})}, "actionsUi.actionFields[0].action"},
	}
	for _, test := range cases {
		_, err := test.executor.Execute(context.Background(), workflow.IRNode{
			ID: "n", Name: "Tool", Parameters: test.params, Credentials: map[string]string{test.credType: "cred"},
		}, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, asTool(test.credType))
		if err == nil || !strings.Contains(err.Error(), test.key) {
			t.Errorf("%s: Execute() error = %v, want a refusal naming %s", test.name, err, test.key)
		}
	}
	if calls := fake.recorded(); len(calls) != 0 {
		t.Fatalf("Google was called before the refusal: %#v", calls)
	}

	// Run as a step, the same node may choose its operation from data.
	fake.on("DELETE /calendar/v3/calendars/primary/events/evt1", func(fakeGoogleCall) (int, any) { return http.StatusNoContent, nil })
	_, err := nodes.NewGoogleCalendarExecutor(fake.policy()).Execute(context.Background(), workflow.IRNode{
		ID: "n", Name: "Step", Parameters: map[string]any{"operation": formExpression("{{ $json.kind }}"), "calendar": "primary", "eventId": "evt1"},
		Credentials: map[string]string{nodes.GoogleCalendarCredentialType: "cred"},
	}, workflow.NodeInput{"main": {{JSON: map[string]any{"kind": "delete"}}}}, fake.request(nodes.GoogleCalendarCredentialType, "UTC"))
	if err != nil {
		t.Fatalf("step Execute() error = %v", err)
	}
}
