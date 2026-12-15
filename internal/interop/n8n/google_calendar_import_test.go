package n8n_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// calendarFixture is a manual trigger feeding one n8n Google Calendar node of
// the given version and parameters.
func calendarFixture(version string, parameters string) string {
	return `{
  "name": "Calendar",
  "nodes": [
    {"id":"a","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
    {"id":"b","name":"Calendar","type":"n8n-nodes-base.googleCalendar","typeVersion":` + version + `,"position":[220,0],
     "credentials":{"googleCalendarOAuth2Api":{"id":"4","name":"Google Calendar account"}},
     "parameters":` + parameters + `}
  ],
  "connections": {"Manual": {"main": [[{"node":"Calendar","type":"main","index":0}]]}}
}`
}

func importCalendar(t *testing.T, version, parameters string) (n8n.ImportResult, workflow.Node) {
	t.Helper()
	result := importFixture(t, calendarFixture(version, parameters))
	calendar := nodeByName(result.Document, "Calendar")
	if calendar.Type != nodes.GoogleCalendarNodeType || calendar.TypeVersion != workflow.MustTypeVersion(version) {
		t.Fatalf("imported as %s v%s, want %s at n8n's version %s", calendar.Type, calendar.TypeVersion, nodes.GoogleCalendarNodeType, version)
	}
	return result, calendar
}

func calendarIssues(result n8n.ImportResult) []n8n.ImportIssue {
	var issues []n8n.ImportIssue
	for _, issue := range result.Unsupported {
		if issue.NodeName == "Calendar" && issue.Field != "credentials" {
			issues = append(issues, issue)
		}
	}
	return issues
}

func sameJSON(t *testing.T, label string, got any, want string) {
	t.Helper()
	var gotTree, wantTree any
	encoded, _ := json.Marshal(got)
	_ = json.Unmarshal(encoded, &gotTree)
	if err := json.Unmarshal([]byte(want), &wantTree); err != nil {
		t.Fatalf("%s: the expected JSON is broken: %v", label, err)
	}
	if !reflect.DeepEqual(gotTree, wantTree) {
		wantText, _ := json.Marshal(wantTree)
		t.Errorf("%s =\n  %s\nwant\n  %s", label, encoded, wantText)
	}
}

func TestACalendarCreateOfVersion13ImportsRunnable(t *testing.T) {
	t.Parallel()

	result, calendar := importCalendar(t, "1.3", `{
	  "calendar": {"__rl": true, "mode": "list", "value": "team@group.calendar.google.com", "cachedResultName": "Team"},
	  "start": "={{ $json.from }}",
	  "end": "={{ $json.to }}",
	  "useDefaultReminders": false,
	  "remindersUi": {"remindersValues": [{"method": "popup", "minutes": 15}]},
	  "additionalFields": {
	    "summary": "={{ $json.title }}",
	    "attendees": ["ana@example.com"],
	    "conferenceDataUi": {"conferenceDataValues": {"conferenceSolution": "hangoutsMeet"}},
	    "repeatFrecuency": "weekly",
	    "repeatHowManyTimes": 4
	  }
	}`)
	if issues := calendarIssues(result); len(issues) != 0 {
		t.Fatalf("issues = %#v, want none for settings the node runs", issues)
	}
	// The resource and operation n8n leaves at their defaults are written out,
	// and the calendar picked from a list is the same calendar by its ID.
	if calendar.Parameters["resource"] != "event" || calendar.Parameters["operation"] != "create" {
		t.Errorf("resource/operation = %v/%v, want event/create", calendar.Parameters["resource"], calendar.Parameters["operation"])
	}
	sameJSON(t, "calendar", calendar.Parameters["calendar"], `{"__rl": true, "mode": "id", "value": "team@group.calendar.google.com", "cachedResultName": "Team"}`)
	if got := expressionTemplate(t, calendar.Parameters["start"]); got != "{{ $json.from }}" {
		t.Errorf("start = %q", got)
	}
	fields, _ := calendar.Parameters["additionalFields"].(map[string]any)
	if got := expressionTemplate(t, fields["summary"]); got != "{{ $json.title }}" {
		t.Errorf("additionalFields.summary = %q, want the nested expression converted", got)
	}
	if fields["repeatFrecuency"] != "weekly" || fields["repeatHowManyTimes"] != float64(4) {
		t.Errorf("additionalFields = %#v, want the recurrence carried", fields)
	}
	if blocking := blockingApartFromCredentials(result); len(blocking) != 0 {
		t.Fatalf("blocking = %#v", blocking)
	}
	compileImported(t, result.Document, registry(t))
}

func TestACalendarCreateWithItsWindowLeftAtTheDefaultsGetsN8nsDefaults(t *testing.T) {
	t.Parallel()

	// n8n's export leaves a parameter out when it holds its default. From 1.3
	// those defaults are expressions on $now, which this server's node has to
	// be told: it has no implicit window.
	_, calendar := importCalendar(t, "1.3", `{"calendar": {"__rl": true, "mode": "id", "value": "primary"}}`)
	if got := expressionTemplate(t, calendar.Parameters["start"]); got != "{{ $now }}" {
		t.Errorf("start = %q, want $now", got)
	}
	if got := expressionTemplate(t, calendar.Parameters["end"]); got != "{{ $now.plus(1, 'hour') }}" {
		t.Errorf("end = %q, want an hour from now", got)
	}

	// Before 1.3 n8n had no default start or end, so none is made up.
	_, older := importCalendar(t, "1.2", `{"calendar": {"__rl": true, "mode": "id", "value": "primary"}, "start": "2026-12-20T09:00:00"}`)
	if older.Parameters["start"] != "2026-12-20T09:00:00" {
		t.Errorf("start = %#v, want the value as written", older.Parameters["start"])
	}
	if _, made := older.Parameters["end"]; made {
		t.Errorf("end = %#v, want none invented for version 1.2", older.Parameters["end"])
	}
}

func TestACalendarGetAllOfEachVersionImportsItsWindow(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, version, parameters string
		timeMin, timeMax          string
		options                   string
	}{
		{
			// Version 1 kept the calendar as a bare string and the window in
			// the options, and listed each series once by default.
			name: "version 1", version: "1",
			parameters: `{"operation": "getAll", "calendar": "primary", "limit": 10,
			  "options": {"timeMin": "2026-12-01T00:00:00", "timeMax": "={{ $json.until }}", "query": "standup"}}`,
			timeMin: "2026-12-01T00:00:00", timeMax: "{{ $json.until }}",
			options: `{"query": "standup", "singleEvents": false}`,
		},
		{
			name: "version 1.2", version: "1.2",
			parameters: `{"operation": "getAll", "calendar": {"__rl": true, "mode": "id", "value": "primary"}, "returnAll": true,
			  "options": {"timeMin": "2026-12-01T00:00:00", "singleEvents": true, "orderBy": "startTime"}}`,
			timeMin: "2026-12-01T00:00:00",
			options: `{"orderBy": "startTime", "singleEvents": true}`,
		},
		{
			// 1.3 moved the window to the top, with defaults an export leaves
			// out, and chose how recurring events are handled by name.
			name: "version 1.3 at its defaults", version: "1.3",
			parameters: `{"operation": "getAll", "calendar": {"__rl": true, "mode": "id", "value": "primary"}}`,
			timeMin:    "{{ $now }}", timeMax: "{{ $now.plus({ week: 1 }) }}",
			options: `{"singleEvents": true}`,
		},
		{
			name: "version 1.3 listing each series once", version: "1.3",
			parameters: `{"operation": "getAll", "calendar": {"__rl": true, "mode": "id", "value": "primary"},
			  "timeMin": "2026-12-01T00:00:00", "timeMax": "2026-12-08T00:00:00",
			  "options": {"recurringEventHandling": "first", "timeZone": {"__rl": true, "mode": "list", "value": "Asia/Jakarta"}}}`,
			timeMin: "2026-12-01T00:00:00", timeMax: "2026-12-08T00:00:00",
			options: `{"singleEvents": false, "timeZone": {"__rl": true, "mode": "id", "value": "Asia/Jakarta"}}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result, calendar := importCalendar(t, tc.version, tc.parameters)
			if issues := calendarIssues(result); len(issues) != 0 {
				t.Fatalf("issues = %#v, want none", issues)
			}
			for key, want := range map[string]string{"timeMin": tc.timeMin, "timeMax": tc.timeMax} {
				got := calendar.Parameters[key]
				switch {
				case want == "":
					if got != nil {
						t.Errorf("%s = %#v, want none", key, got)
					}
				case strings.HasPrefix(want, "{{"):
					if template := expressionTemplate(t, got); template != want {
						t.Errorf("%s = %q, want %q", key, template, want)
					}
				case got != want:
					t.Errorf("%s = %#v, want %q", key, got, want)
				}
			}
			sameJSON(t, "options", calendar.Parameters["options"], tc.options)
			sameJSON(t, "calendar", calendar.Parameters["calendar"], `{"__rl": true, "mode": "id", "value": "primary"}`)
			compileImported(t, result.Document, registry(t))
		})
	}
}

func TestACalendarUpdateOfVersion1SetsTheAttendeesOutright(t *testing.T) {
	t.Parallel()

	result, calendar := importCalendar(t, "1", `{"operation": "update", "calendar": "primary", "eventId": "={{ $json.id }}",
	  "updateFields": {"attendees": ["ana@example.com", "budi@example.com"], "summary": "Renamed"}}`)
	if issues := calendarIssues(result); len(issues) != 0 {
		t.Fatalf("issues = %#v, want none", issues)
	}
	sameJSON(t, "updateFields", calendar.Parameters["updateFields"], `{
	  "summary": "Renamed",
	  "attendeesUi": {"values": {"mode": "replace", "attendees": ["ana@example.com", "budi@example.com"]}}
	}`)

	// From 1.2 the mode is the author's choice and arrives as written.
	_, later := importCalendar(t, "1.2", `{"operation": "update", "calendar": {"__rl": true, "mode": "id", "value": "primary"}, "eventId": "e1",
	  "modifyTarget": "event",
	  "updateFields": {"attendeesUi": {"values": {"mode": "add", "attendees": ["citra@example.com"]}}}}`)
	sameJSON(t, "updateFields", later.Parameters["updateFields"], `{"attendeesUi": {"values": {"mode": "add", "attendees": ["citra@example.com"]}}}`)
	if later.Parameters["modifyTarget"] != "event" {
		t.Errorf("modifyTarget = %#v", later.Parameters["modifyTarget"])
	}
}

func TestAnEncodedCalendarIDIsDecodedOnlyWhereN8nDecodedIt(t *testing.T) {
	t.Parallel()

	const encoded = "en.indonesian%23holiday%40group.v.calendar.google.com"
	for version, want := range map[string]string{
		"1":   "en.indonesian#holiday@group.v.calendar.google.com",
		"1.3": "en.indonesian#holiday@group.v.calendar.google.com",
		// 1.4 uses the ID as written.
		"1.4": encoded,
	} {
		_, calendar := importCalendar(t, version, fmt.Sprintf(`{"operation": "delete", "eventId": "e1",
		  "calendar": {"__rl": true, "mode": "id", "value": %q}}`, encoded))
		sameJSON(t, "v"+version+" calendar", calendar.Parameters["calendar"], fmt.Sprintf(`{"__rl": true, "mode": "id", "value": %q}`, want))
	}
}

func TestCalendarSettingsTheNodeDoesNotRunAreReportedHonestly(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, version, parameters string
		field                     string
		severity                  n8n.IssueSeverity
	}{
		{"an unknown resource", "1.3", `{"resource": "task", "operation": "create"}`, "resource", n8n.SeverityBlocking},
		{"an unknown operation", "1.3", `{"resource": "event", "operation": "move", "calendar": "primary"}`, "operation", n8n.SeverityBlocking},
		{"an event operation on the calendar resource", "1.3", `{"resource": "calendar", "operation": "delete", "calendar": "primary"}`, "operation", n8n.SeverityBlocking},
		// Running would return different events, so it blocks.
		{"the next occurrence of each series", "1.3", `{"operation": "getAll", "calendar": "primary",
		  "options": {"recurringEventHandling": "next"}}`, "options.recurringEventHandling", n8n.SeverityBlocking},
		{"the next instance instead of the event", "1.3", `{"operation": "get", "calendar": "primary", "eventId": "e1",
		  "options": {"returnNextInstance": true}}`, "options.returnNextInstance", n8n.SeverityBlocking},
		// Whole events come back instead of some fields: more, not different.
		{"a field mask", "1.2", `{"operation": "getAll", "calendar": "primary", "options": {"fields": "items(id,summary)"}}`, "options.fields", n8n.SeverityLossy},
		{"an option the node has no use for", "1.3", `{"operation": "get", "calendar": "primary", "eventId": "e1",
		  "options": {"someFutureOption": 1}}`, "options.someFutureOption", n8n.SeverityDropped},
		{"an event field the node does not write", "1.3", `{"calendar": "primary", "additionalFields": {"guestsCanFly": true}}`, "additionalFields.guestsCanFly", n8n.SeverityDropped},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, calendarFixture(tc.version, tc.parameters))
			issue, found := issueOn(result, tc.field)
			if !found || issue.NodeName != "Calendar" || issue.Severity != tc.severity {
				t.Fatalf("issue on %s = %+v (found %v), want %s on Calendar; all: %#v", tc.field, issue, found, tc.severity, result.Unsupported)
			}
			if strings.TrimSpace(issue.Reason) == "" {
				t.Error("the issue gives no reason")
			}
			blocking := len(blockingFor(result, "Calendar")) > 0
			if tc.severity != n8n.SeverityBlocking {
				for _, other := range blockingApartFromCredentials(result) {
					t.Errorf("blocking = %#v, want only a %s note for %s", other, tc.severity, tc.field)
				}
				calendar := nodeByName(result.Document, "Calendar")
				options, _ := calendar.Parameters["options"].(map[string]any)
				fields, _ := calendar.Parameters["additionalFields"].(map[string]any)
				key := tc.field[strings.Index(tc.field, ".")+1:]
				if _, kept := options[key]; kept {
					t.Errorf("options = %#v, want %s removed", options, key)
				}
				if _, kept := fields[key]; kept {
					t.Errorf("additionalFields = %#v, want %s removed", fields, key)
				}
			} else if !blocking {
				t.Error("no blocking issue on the node")
			}
		})
	}
}

func TestTheUseN8nTimeZoneNoticeIsNotCarried(t *testing.T) {
	t.Parallel()

	result, calendar := importCalendar(t, "1.3", `{"operation": "getAll", "calendar": "primary", "useN8nTimeZone": ""}`)
	if _, kept := calendar.Parameters["useN8nTimeZone"]; kept {
		t.Error("the notice crossed as a parameter")
	}
	if issues := calendarIssues(result); len(issues) != 0 {
		t.Errorf("issues = %#v, want none for a notice", issues)
	}
}

func exportedCalendarNode(t *testing.T, document workflow.Document, name string) (n8n.Node, []n8n.Lossy) {
	t.Helper()
	exported, err := n8n.Export(document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	var lossy []n8n.Lossy
	for _, issue := range exported.Lossy {
		if issue.NodeName == name {
			lossy = append(lossy, issue)
		}
	}
	for _, candidate := range exported.Document.Nodes {
		if candidate.Name == name {
			return candidate, lossy
		}
	}
	t.Fatalf("no node %q was exported", name)
	return n8n.Node{}, nil
}

func TestACalendarRoundTripsThroughN8nsVersion13(t *testing.T) {
	t.Parallel()

	for name, parameters := range map[string]string{
		"get many": `{"resource": "event", "operation": "getAll", "calendar": {"__rl": true, "mode": "id", "value": "team@group.calendar.google.com", "cachedResultName": "Team"},
		  "returnAll": false, "limit": 20, "timeMin": "={{ $now }}", "timeMax": "={{ $now.plus({ week: 2 }) }}",
		  "options": {"recurringEventHandling": "first", "query": "review", "orderBy": "updated"}}`,
		"create": `{"resource": "event", "operation": "create", "calendar": {"__rl": true, "mode": "id", "value": "primary"},
		  "start": "={{ $json.from }}", "end": "={{ $json.to }}", "useDefaultReminders": true,
		  "additionalFields": {"summary": "={{ $json.title }}", "allday": "yes", "attendees": ["ana@example.com"]}}`,
		"availability": `{"resource": "calendar", "operation": "availability", "calendar": {"__rl": true, "mode": "id", "value": "primary"},
		  "timeMin": "2026-12-20T09:00:00", "timeMax": "2026-12-20T17:00:00", "options": {"outputFormat": "bookedSlots"}}`,
		"update": `{"resource": "event", "operation": "update", "calendar": {"__rl": true, "mode": "id", "value": "primary"},
		  "eventId": "={{ $json.id }}", "modifyTarget": "instance",
		  "updateFields": {"attendeesUi": {"values": {"mode": "add", "attendees": ["ana@example.com"]}}, "summary": "x"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var original map[string]any
			if err := json.Unmarshal([]byte(parameters), &original); err != nil {
				t.Fatal(err)
			}
			result, _ := importCalendar(t, "1.3", parameters)
			exported, lossy := exportedCalendarNode(t, result.Document, "Calendar")
			if exported.Type != "n8n-nodes-base.googleCalendar" || exported.TypeVersion != 1.3 {
				t.Fatalf("exported as %s v%v, want n8n's Google Calendar at 1.3", exported.Type, exported.TypeVersion)
			}
			if len(lossy) != 0 {
				t.Errorf("lossy = %#v, want none for an unchanged import", lossy)
			}
			sameJSON(t, "parameters", exported.Parameters, parameters)

			// And back in again: the same node as the first import.
			encoded, _ := json.Marshal(exported.Parameters)
			again, calendar := importCalendar(t, "1.3", string(encoded))
			first := nodeByName(result.Document, "Calendar")
			if !reflect.DeepEqual(first.Parameters, calendar.Parameters) {
				t.Errorf("re-imported parameters =\n  %#v\nwant\n  %#v", calendar.Parameters, first.Parameters)
			}
			if issues := calendarIssues(again); len(issues) != 0 {
				t.Errorf("issues on re-import = %#v", issues)
			}
		})
	}
}

func TestAnOlderCalendarExportsInVersion13sShape(t *testing.T) {
	t.Parallel()

	result, _ := importCalendar(t, "1.2", `{"operation": "getAll", "calendar": {"__rl": true, "mode": "id", "value": "primary"}, "limit": 5,
	  "options": {"timeMin": "2026-12-01T00:00:00", "timeMax": "2026-12-08T00:00:00", "singleEvents": true, "query": "x"}}`)
	exported, lossy := exportedCalendarNode(t, result.Document, "Calendar")
	if exported.TypeVersion != 1.3 {
		t.Errorf("exported at v%v, want 1.3, whose shape the parameters are in", exported.TypeVersion)
	}
	// The only note is the version change itself.
	if len(lossy) != 1 || lossy[0].Field != "typeVersion" {
		t.Errorf("lossy = %#v, want only the version change named", lossy)
	}
	sameJSON(t, "parameters", exported.Parameters, `{
	  "resource": "event", "operation": "getAll", "calendar": {"__rl": true, "mode": "id", "value": "primary"}, "limit": 5,
	  "timeMin": "2026-12-01T00:00:00", "timeMax": "2026-12-08T00:00:00",
	  "options": {"recurringEventHandling": "expand", "query": "x"}
	}`)
}

func TestAnOpenCalendarWindowIsNamedOnExport(t *testing.T) {
	t.Parallel()

	// A node built here may leave the window open; n8n would fill it with its
	// defaults instead, so the export says what changes.
	result, _ := importCalendar(t, "1.3", `{"operation": "getAll", "calendar": "primary", "timeMin": "2026-12-01T00:00:00", "timeMax": "2026-12-08T00:00:00"}`)
	for index := range result.Document.Nodes {
		if result.Document.Nodes[index].Name == "Calendar" {
			delete(result.Document.Nodes[index].Parameters, "timeMax")
			result.Document.Nodes[index].Parameters["timeMin"] = "  "
		}
	}
	_, lossy := exportedCalendarNode(t, result.Document, "Calendar")
	named := map[string]string{}
	for _, issue := range lossy {
		named[issue.Field] = issue.Reason
	}
	if !strings.Contains(named["timeMin"], "now") || !strings.Contains(named["timeMax"], "a week ahead") {
		t.Errorf("lossy = %#v, want both open bounds named with n8n's fill", lossy)
	}
}

const calendarToolNode = `{"id":"d","name":"Tool","type":"n8n-nodes-base.googleCalendarTool","typeVersion":1.3,"position":[400,200],
  "credentials":{"googleCalendarOAuth2Api":{"id":"4","name":"Google Calendar account"}},
  "parameters":{
    "descriptionType":"manual",
    "toolDescription":"Book a meeting on the team calendar",
    "calendar":{"__rl":true,"mode":"list","value":"team@group.calendar.google.com","cachedResultName":"Team"},
    "start":"={{ $fromAI('Start', 'when the meeting starts', 'string') }}",
    "end":"={{ /*n8n-auto-generated-fromAI-override*/ $fromAI('End', '', 'string') }}",
    "additionalFields":{"summary":"={{ $fromAI('Title', 'the meeting title', 'string') }}"}
  }}`

func TestAGoogleCalendarToolImportsAsTheCalendarToolForm(t *testing.T) {
	t.Parallel()

	catalogue := registry(t)
	result := importFixture(t, agentWithTool(calendarToolNode))
	tool := nodeByName(result.Document, "Tool")
	if tool.Type != n8n.GoogleCalendarToolNodeType {
		t.Fatalf("googleCalendarTool imported as %s, want %s", tool.Type, n8n.GoogleCalendarToolNodeType)
	}
	if tool.Parameters["toolDescription"] != "Book a meeting on the team calendar" || tool.Parameters["toolName"] != "Tool" {
		t.Errorf("tool naming = %#v / %#v", tool.Parameters["toolName"], tool.Parameters["toolDescription"])
	}
	if _, kept := tool.Parameters["descriptionType"]; kept {
		t.Error("descriptionType crossed as a node parameter")
	}
	if got := expressionTemplate(t, tool.Parameters["start"]); !strings.Contains(got, "$fromAI('Start'") {
		t.Errorf("start = %q, want the model's value", got)
	}
	if got := expressionTemplate(t, tool.Parameters["end"]); strings.Contains(got, "n8n-auto-generated") || !strings.Contains(got, "$fromAI('End'") {
		t.Errorf("end = %q, want the $fromAI call without n8n's override comment", got)
	}
	fields, _ := tool.Parameters["additionalFields"].(map[string]any)
	if got := expressionTemplate(t, fields["summary"]); !strings.Contains(got, "$fromAI('Title'") {
		t.Errorf("additionalFields.summary = %q", got)
	}
	sameJSON(t, "calendar", tool.Parameters["calendar"], `{"__rl": true, "mode": "id", "value": "team@group.calendar.google.com", "cachedResultName": "Team"}`)
	if blocking := blockingApartFromCredentials(result); len(blocking) != 0 {
		t.Fatalf("blocking issues apart from credentials: %#v", blocking)
	}
	compileImported(t, result.Document, catalogue)

	exported, _ := exportedCalendarNode(t, result.Document, "Tool")
	if exported.Type != "n8n-nodes-base.googleCalendarTool" {
		t.Errorf("exported as %s, want n8n's Google Calendar tool", exported.Type)
	}
}
