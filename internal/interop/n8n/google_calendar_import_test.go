package n8n_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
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

	// Before 1.3 n8n added a nextOccurrence to each recurring event; 1.3's
	// "first" also dropped series created outside the window.
	cases := []struct {
		name, version, parameters string
		timeMin, timeMax          string
		options                   string
		lossy                     []string
	}{
		{
			// Version 1 kept the calendar as a bare string and the window in
			// the options, and listed each series once by default.
			name: "version 1", version: "1",
			parameters: `{"operation": "getAll", "calendar": "primary", "limit": 10,
			  "options": {"timeMin": "2026-12-01T00:00:00", "timeMax": "={{ $json.until }}", "query": "standup"}}`,
			timeMin: "2026-12-01T00:00:00", timeMax: "{{ $json.until }}",
			options: `{"query": "standup", "singleEvents": false}`,
			lossy:   []string{"operation"},
		},
		{
			name: "version 1.2", version: "1.2",
			parameters: `{"operation": "getAll", "calendar": {"__rl": true, "mode": "id", "value": "primary"}, "returnAll": true,
			  "options": {"timeMin": "2026-12-01T00:00:00", "singleEvents": true, "orderBy": "startTime"}}`,
			timeMin: "2026-12-01T00:00:00",
			options: `{"orderBy": "startTime", "singleEvents": true}`,
			lossy:   []string{"operation"},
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
			lossy:   []string{"options.recurringEventHandling"},
		},
		{
			// A bound the author cleared is saved as an empty string, which
			// n8n reads as no bound; only an absent one takes the default.
			name: "version 1.3 with a cleared bound", version: "1.3",
			parameters: `{"operation": "getAll", "calendar": {"__rl": true, "mode": "id", "value": "primary"}, "timeMin": "", "timeMax": ""}`,
			timeMin:    "<empty>", timeMax: "<empty>",
			options: `{"singleEvents": true}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result, calendar := importCalendar(t, tc.version, tc.parameters)
			var fields []string
			for _, issue := range calendarIssues(result) {
				fields = append(fields, issue.Field)
				if issue.Severity != n8n.SeverityLossy || strings.TrimSpace(issue.Reason) == "" {
					t.Errorf("issue = %#v, want a lossy note with a reason", issue)
				}
			}
			if !reflect.DeepEqual(fields, tc.lossy) {
				t.Fatalf("issues on %v, want %v; all: %#v", fields, tc.lossy, calendarIssues(result))
			}
			for key, want := range map[string]string{"timeMin": tc.timeMin, "timeMax": tc.timeMax} {
				got := calendar.Parameters[key]
				switch {
				case want == "<empty>":
					if got != "" {
						t.Errorf("%s = %#v, want the empty string kept", key, got)
					}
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

	// From 1.2 the mode is the author's choice and arrives as written. 1.2
	// has no Modify setting: n8n ignores one left in the file and patches the
	// event named, so it is not carried.
	_, later := importCalendar(t, "1.2", `{"operation": "update", "calendar": {"__rl": true, "mode": "id", "value": "primary"}, "eventId": "e1",
	  "modifyTarget": "event",
	  "updateFields": {"attendeesUi": {"values": {"mode": "add", "attendees": ["citra@example.com"]}}}}`)
	sameJSON(t, "updateFields", later.Parameters["updateFields"], `{"attendeesUi": {"values": {"mode": "add", "attendees": ["citra@example.com"]}}}`)
	if target, kept := later.Parameters["modifyTarget"]; kept {
		t.Errorf("modifyTarget = %#v, want it dropped below 1.3", target)
	}

	// From 1.3 it is n8n's setting and is carried.
	_, modern := importCalendar(t, "1.3", `{"operation": "update", "calendar": {"__rl": true, "mode": "id", "value": "primary"}, "eventId": "e1",
	  "modifyTarget": "event", "updateFields": {"summary": "x"}}`)
	if modern.Parameters["modifyTarget"] != "event" {
		t.Errorf("modifyTarget = %#v, want event at 1.3", modern.Parameters["modifyTarget"])
	}
}

func TestACalendarGetBelowVersion13IgnoresReturnNextInstance(t *testing.T) {
	t.Parallel()

	// 1.2 has no such option; n8n ignores it and returns the event, with its
	// nextOccurrence, which this server's node does not add.
	result, calendar := importCalendar(t, "1.2", `{"operation": "get", "calendar": "primary", "eventId": "e1",
	  "options": {"returnNextInstance": true}}`)
	if blocking := blockingApartFromCredentials(result); len(blocking) != 0 {
		t.Errorf("blocking = %#v, want none for an option 1.2 ignores", blocking)
	}
	options, _ := calendar.Parameters["options"].(map[string]any)
	if _, kept := options["returnNextInstance"]; kept {
		t.Errorf("options = %#v, want returnNextInstance dropped", options)
	}
	if issue, found := issueOn(result, "operation"); !found || issue.Severity != n8n.SeverityLossy || !strings.Contains(issue.Reason, "nextOccurrence") {
		t.Errorf("issue on operation = %+v (found %v), want the nextOccurrence note", issue, found)
	}
	compileImported(t, result.Document, registry(t))
}

func TestACalendarGetNamesTheNextOccurrenceN8nAdded(t *testing.T) {
	t.Parallel()

	for _, version := range []string{"1", "1.3", "1.4"} {
		result, _ := importCalendar(t, version, `{"operation": "get", "calendar": "primary", "eventId": "e1"}`)
		issue, found := issueOn(result, "operation")
		if !found || issue.Severity != n8n.SeverityLossy || !strings.Contains(issue.Reason, "nextOccurrence") {
			t.Errorf("v%s: issue on operation = %+v (found %v), want the nextOccurrence note", version, issue, found)
		}
	}
	// Get Many from 1.3 lists occurrences, to which n8n adds nothing.
	result, _ := importCalendar(t, "1.3", `{"operation": "getAll", "calendar": "primary"}`)
	if issues := calendarIssues(result); len(issues) != 0 {
		t.Errorf("1.3 getAll issues = %#v, want none", issues)
	}
}

func TestACalendarDeleteDropsTheUpdatesN8nNeverSent(t *testing.T) {
	t.Parallel()

	result, calendar := importCalendar(t, "1.3", `{"operation": "delete", "calendar": "primary", "eventId": "e1",
	  "options": {"sendUpdates": "all"}}`)
	options, _ := calendar.Parameters["options"].(map[string]any)
	if _, kept := options["sendUpdates"]; kept {
		t.Errorf("options = %#v, want sendUpdates dropped so guests are not emailed where n8n emailed none", options)
	}
	issue, found := issueOn(result, "options.sendUpdates")
	if !found || issue.Severity != n8n.SeverityDropped || !strings.Contains(issue.Reason, "never sent") {
		t.Errorf("issue = %+v (found %v), want a dropped note saying n8n never sent it", issue, found)
	}

	// The other way, a delete built here that emails guests says n8n won't.
	_, lossy := exportedCalendarNode(t, documentWithCalendar(t, map[string]any{
		"resource": "event", "operation": "delete", "calendar": map[string]any{"__rl": true, "mode": "id", "value": "primary"},
		"eventId": "e1", "options": map[string]any{"sendUpdates": "all"},
	}), "Calendar")
	if len(lossy) != 1 || lossy[0].Field != "options.sendUpdates" {
		t.Errorf("lossy = %#v, want the send updates named", lossy)
	}
}

func TestACalendarGuestPermissionTurnedOffIsNotSentAsN8nDidNot(t *testing.T) {
	t.Parallel()

	result, calendar := importCalendar(t, "1.3", `{"operation": "update", "calendar": "primary", "eventId": "e1",
	  "updateFields": {"guestsCanInviteOthers": false, "guestsCanModify": true, "summary": "x"}}`)
	sameJSON(t, "updateFields", calendar.Parameters["updateFields"], `{"guestsCanModify": true, "summary": "x"}`)
	issue, found := issueOn(result, "updateFields.guestsCanInviteOthers")
	if !found || issue.Severity != n8n.SeverityDropped {
		t.Errorf("issue = %+v (found %v), want the dropped permission named", issue, found)
	}

	_, created := importCalendar(t, "1.3", `{"calendar": "primary", "additionalFields": {"guestsCanSeeOtherGuests": false}}`)
	sameJSON(t, "additionalFields", created.Parameters["additionalFields"], `{}`)

	_, lossy := exportedCalendarNode(t, documentWithCalendar(t, map[string]any{
		"resource": "event", "operation": "create", "calendar": map[string]any{"__rl": true, "mode": "id", "value": "primary"},
		"start": "2026-12-20T09:00:00", "end": "2026-12-20T10:00:00",
		"additionalFields": map[string]any{"guestsCanModify": false},
	}), "Calendar")
	if len(lossy) != 1 || lossy[0].Field != "additionalFields.guestsCanModify" {
		t.Errorf("lossy = %#v, want the permission sent off here named", lossy)
	}
}

func TestACalendarAllDayUpdateWithOneSideIsNamed(t *testing.T) {
	t.Parallel()

	result, _ := importCalendar(t, "1.3", `{"operation": "update", "calendar": "primary", "eventId": "e1",
	  "updateFields": {"allday": "yes", "start": "2026-12-24"}}`)
	issue, found := issueOn(result, "updateFields.allday")
	if !found || issue.Severity != n8n.SeverityLossy || !strings.Contains(issue.Reason, "both") {
		t.Errorf("issue = %+v (found %v), want the one-sided all-day update named", issue, found)
	}
	both, _ := importCalendar(t, "1.3", `{"operation": "update", "calendar": "primary", "eventId": "e1",
	  "updateFields": {"allday": "yes", "start": "2026-12-24", "end": "2026-12-26"}}`)
	if _, found := issueOn(both, "updateFields.allday"); found {
		t.Error("an all-day update with both sides was named")
	}
}

// documentWithCalendar is an imported calendar workflow whose node holds the
// parameters given, as if built here.
func documentWithCalendar(t *testing.T, parameters map[string]any) workflow.Document {
	t.Helper()
	result, _ := importCalendar(t, "1.3", `{"calendar": "primary"}`)
	for index := range result.Document.Nodes {
		if result.Document.Nodes[index].Name == "Calendar" {
			result.Document.Nodes[index].Parameters = parameters
		}
	}
	return result.Document
}

func TestAnEncodedCalendarIDIsDecodedOnlyWhereN8nDecodedIt(t *testing.T) {
	t.Parallel()

	const encoded = "en.indonesian%23holiday%40group.v.calendar.google.com"
	const decoded = "en.indonesian#holiday@group.v.calendar.google.com"
	for version, want := range map[string]string{
		"1":   decoded,
		"1.3": decoded,
		// 1.4 uses the ID as written.
		"1.4": encoded,
	} {
		_, calendar := importCalendar(t, version, fmt.Sprintf(`{"operation": "delete", "eventId": "e1",
		  "calendar": {"__rl": true, "mode": "id", "value": %q}}`, encoded))
		sameJSON(t, "v"+version+" calendar", calendar.Parameters["calendar"], fmt.Sprintf(`{"__rl": true, "mode": "id", "value": %q}`, want))
	}

	// The availability check decodes it at every version, 1.4 included.
	_, availability := importCalendar(t, "1.4", fmt.Sprintf(`{"resource": "calendar", "operation": "availability",
	  "timeMin": "2026-12-20T09:00:00", "timeMax": "2026-12-20T10:00:00",
	  "calendar": {"__rl": true, "mode": "id", "value": %q}}`, encoded))
	sameJSON(t, "v1.4 availability calendar", availability.Parameters["calendar"], fmt.Sprintf(`{"__rl": true, "mode": "id", "value": %q}`, decoded))

	// An ID from an expression is decoded by n8n when it runs, which this
	// server's node does not do, so it is named.
	result, _ := importCalendar(t, "1.3", `{"operation": "delete", "eventId": "e1", "calendar": "={{ $json.calendar }}"}`)
	if issue, found := issueOn(result, "calendar"); !found || issue.Severity != n8n.SeverityLossy {
		t.Errorf("issue on calendar = %+v (found %v), want the runtime decoding named", issue, found)
	}
	result, _ = importCalendar(t, "1.4", `{"operation": "delete", "eventId": "e1", "calendar": "={{ $json.calendar }}"}`)
	if _, found := issueOn(result, "calendar"); found {
		t.Error("an expression calendar at 1.4 was named, where n8n uses it as written")
	}
}

func TestACalendarIDWithAPercentSignRoundTripsExactly(t *testing.T) {
	t.Parallel()

	// A literal percent sign in an ID: n8n 1.3 would decode it into another
	// ID, so an event operation goes out at 1.4, and the availability check,
	// which decodes at every version, goes out escaped.
	const id = "odd%41calendar@group.calendar.google.com"
	for name, parameters := range map[string]map[string]any{
		"delete":       {"resource": "event", "operation": "delete", "eventId": "e1"},
		"availability": {"resource": "calendar", "operation": "availability", "timeMin": "2026-12-20T09:00:00", "timeMax": "2026-12-20T10:00:00"},
	} {
		parameters["calendar"] = map[string]any{"__rl": true, "mode": "id", "value": id}
		exported, _ := exportedCalendarNode(t, documentWithCalendar(t, parameters), "Calendar")
		encoded, _ := json.Marshal(exported.Parameters)
		_, again := importCalendar(t, strconv.FormatFloat(exported.TypeVersion, 'f', -1, 64), string(encoded))
		sameJSON(t, name+" calendar after the round trip", again.Parameters["calendar"], fmt.Sprintf(`{"__rl": true, "mode": "id", "value": %q}`, id))
		if name == "delete" && exported.TypeVersion != 1.4 {
			t.Errorf("delete exported at v%v, want 1.4, which uses the ID as written", exported.TypeVersion)
		}
	}

	// Without a percent sign the pin stands.
	exported, _ := exportedCalendarNode(t, documentWithCalendar(t, map[string]any{
		"resource": "event", "operation": "delete", "eventId": "e1",
		"calendar": map[string]any{"__rl": true, "mode": "id", "value": "primary"},
	}), "Calendar")
	if exported.TypeVersion != 1.3 {
		t.Errorf("exported at v%v, want 1.3", exported.TypeVersion)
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
			if before, after := calendarIssues(result), calendarIssues(again); !reflect.DeepEqual(before, after) {
				t.Errorf("issues on re-import = %#v, want the first import's %#v", after, before)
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

func TestAnOpenCalendarWindowExportsAsAnEmptyBound(t *testing.T) {
	t.Parallel()

	// A node built here may leave the window open. n8n fills only an absent
	// bound with its default and reads an empty one as no bound, so the export
	// writes the empty string and the window stays open in n8n too.
	result, _ := importCalendar(t, "1.3", `{"operation": "getAll", "calendar": "primary", "timeMin": "2026-12-01T00:00:00", "timeMax": "2026-12-08T00:00:00"}`)
	for index := range result.Document.Nodes {
		if result.Document.Nodes[index].Name == "Calendar" {
			delete(result.Document.Nodes[index].Parameters, "timeMax")
			result.Document.Nodes[index].Parameters["timeMin"] = "  "
		}
	}
	exported, lossy := exportedCalendarNode(t, result.Document, "Calendar")
	if len(lossy) != 0 {
		t.Errorf("lossy = %#v, want none: the open window is written as n8n reads one", lossy)
	}
	if exported.Parameters["timeMin"] != "" || exported.Parameters["timeMax"] != "" {
		t.Errorf("timeMin/timeMax = %#v/%#v, want both written as the empty string", exported.Parameters["timeMin"], exported.Parameters["timeMax"])
	}
	// And back in, the bounds stay open rather than taking n8n's defaults.
	encoded, _ := json.Marshal(exported.Parameters)
	_, again := importCalendar(t, "1.3", string(encoded))
	if again.Parameters["timeMin"] != "" || again.Parameters["timeMax"] != "" {
		t.Errorf("re-imported timeMin/timeMax = %#v/%#v, want both still open", again.Parameters["timeMin"], again.Parameters["timeMax"])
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
