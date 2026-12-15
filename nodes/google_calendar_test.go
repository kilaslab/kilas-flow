package nodes_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// calendarRequest is one request the fake Calendar API received.
type calendarRequest struct {
	Method string
	// RawPath is the path as sent, with its percent escapes, so a test can
	// tell an escaped slash from a path step.
	RawPath string
	Query   url.Values
	// Body is the decoded JSON body, nil when there was none. A key holding
	// JSON null is present with a nil value.
	Body map[string]any
}

func (request calendarRequest) String() string { return request.Method + " " + request.RawPath }

// fakeCalendar is a stand-in for the Calendar API v3. Each test gives it the
// answer it needs; it records every request for the test to judge.
type fakeCalendar struct {
	t      *testing.T
	server *httptest.Server

	mu       sync.Mutex
	requests []calendarRequest
	answer   func(request calendarRequest) (int, any)
}

// newFakeCalendar starts the fake and aims the node at it for the test.
func newFakeCalendar(t *testing.T, answer func(request calendarRequest) (int, any)) *fakeCalendar {
	t.Helper()
	fake := &fakeCalendar{t: t, answer: answer}
	fake.server = httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(fake.server.Close)
	t.Cleanup(nodes.SetGoogleCalendarAPIRootForTest(fake.server.URL + "/calendar/v3"))
	return fake
}

func (fake *fakeCalendar) serve(w http.ResponseWriter, r *http.Request) {
	if got := r.Header.Get("Authorization"); got != "Bearer token" {
		fake.t.Errorf("%s %s: Authorization = %q, want the credential's bearer token", r.Method, r.URL.EscapedPath(), got)
	}
	recorded := calendarRequest{Method: r.Method, RawPath: r.URL.EscapedPath(), Query: r.URL.Query()}
	raw, _ := io.ReadAll(r.Body)
	if len(raw) > 0 {
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			fake.t.Errorf("%s: Content-Type = %q", recorded, got)
		}
		if err := json.Unmarshal(raw, &recorded.Body); err != nil {
			fake.t.Errorf("%s: body is not a JSON object: %v: %s", recorded, err, raw)
		}
	}
	fake.mu.Lock()
	fake.requests = append(fake.requests, recorded)
	fake.mu.Unlock()

	status, payload := http.StatusOK, any(map[string]any{})
	if fake.answer != nil {
		status, payload = fake.answer(recorded)
	}
	if payload == nil {
		w.WriteHeader(status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func (fake *fakeCalendar) calls() []calendarRequest {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return append([]calendarRequest(nil), fake.requests...)
}

// only is the single request a test expects, failing when there were others.
func (fake *fakeCalendar) only() calendarRequest {
	fake.t.Helper()
	calls := fake.calls()
	if len(calls) != 1 {
		fake.t.Fatalf("requests = %v, want exactly one", calls)
	}
	return calls[0]
}

func (fake *fakeCalendar) endpoint() string {
	return strings.TrimPrefix(fake.server.URL, "http://")
}

// run executes the node once with one input item per entry of items, in the
// workflow time zone Asia/Jakarta (UTC+7, no daylight saving).
func (fake *fakeCalendar) run(parameters map[string]any, items ...map[string]any) (workflow.NodeOutput, error) {
	fake.t.Helper()
	if len(items) == 0 {
		items = []map[string]any{{}}
	}
	input := make([]workflow.Item, 0, len(items))
	for index, item := range items {
		input = append(input, workflow.Item{JSON: item, Paired: &workflow.PairedItem{SourceNodeID: "trigger", ItemIndex: index}})
	}
	executor := nodes.NewGoogleCalendarExecutor(sheetsPolicy(fake.t, fake.endpoint()))
	ir := workflow.IRNode{
		ID: "calendar", Name: "Calendar", Type: nodes.GoogleCalendarNodeType, TypeVersion: workflow.V(1),
		Parameters:  parameters,
		Credentials: map[string]string{nodes.GoogleCalendarCredentialType: "cred"},
	}
	return executor.Execute(context.Background(), ir, workflow.NodeInput{"main": input}, engine.Request{
		Credentials: googleCreds{typ: nodes.GoogleCalendarCredentialType, host: httptestHost(fake.server.URL)},
		Workflow:    expression.WorkflowContext{Timezone: "Asia/Jakarta"},
	})
}

// calendarParams is a node's parameters on the primary calendar.
func calendarParams(resource, operation string, extra map[string]any) map[string]any {
	parameters := map[string]any{
		"resource":  resource,
		"operation": operation,
		"calendar":  sheetsLocator("id", "primary"),
	}
	for key, value := range extra {
		parameters[key] = value
	}
	return parameters
}

func outputJSON(output workflow.NodeOutput) []map[string]any {
	if len(output) == 0 {
		return nil
	}
	items := make([]map[string]any, 0, len(output[0]))
	for _, item := range output[0] {
		items = append(items, item.JSON)
	}
	return items
}

func wantJSON(t *testing.T, label string, got any, want string) {
	t.Helper()
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("%s: %v", label, err)
	}
	var gotTree, wantTree any
	_ = json.Unmarshal(encoded, &gotTree)
	if err := json.Unmarshal([]byte(want), &wantTree); err != nil {
		t.Fatalf("%s: the expected JSON is broken: %v", label, err)
	}
	gotText, _ := json.Marshal(gotTree)
	wantText, _ := json.Marshal(wantTree)
	if string(gotText) != string(wantText) {
		t.Errorf("%s =\n  %s\nwant\n  %s", label, gotText, wantText)
	}
}

func wantError(t *testing.T, err error, fragments ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("error = nil, want one naming %q", fragments)
	}
	for _, fragment := range fragments {
		if !strings.Contains(err.Error(), fragment) {
			t.Errorf("error = %q, want it to contain %q", err, fragment)
		}
	}
}

func TestGoogleCalendarCreatePostsATimedEvent(t *testing.T) {
	fake := newFakeCalendar(t, func(calendarRequest) (int, any) {
		return http.StatusOK, map[string]any{"id": "evt-1", "status": "confirmed"}
	})
	output, err := fake.run(calendarParams("event", "create", map[string]any{
		"start": "2026-12-20T09:00:00",
		"end":   "2026-12-20T10:30:00",
		"additionalFields": map[string]any{
			"summary":               "Design review",
			"description":           "Bring the mocks",
			"location":              "Room 4",
			"attendees":             []any{"ana@example.com, budi@example.com", "Ana@example.com", " citra@example.com "},
			"showMeAs":              "transparent",
			"color":                 "5",
			"visibility":            "private",
			"sendUpdates":           "all",
			"guestsCanModify":       true,
			"guestsCanInviteOthers": false,
		},
	}))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	request := fake.only()
	if request.Method != http.MethodPost || request.RawPath != "/calendar/v3/calendars/primary/events" {
		t.Errorf("request = %s, want POST on the primary calendar's events", request)
	}
	if got := request.Query.Get("sendUpdates"); got != "all" || len(request.Query) != 1 {
		t.Errorf("query = %v, want only sendUpdates=all", request.Query)
	}
	// A wall-clock time is read in the workflow's zone and sent with it; the
	// same address twice (in another case) is one attendee.
	wantJSON(t, "body", request.Body, `{
		"start": {"dateTime": "2026-12-20T09:00:00+07:00", "timeZone": "Asia/Jakarta"},
		"end":   {"dateTime": "2026-12-20T10:30:00+07:00", "timeZone": "Asia/Jakarta"},
		"summary": "Design review",
		"description": "Bring the mocks",
		"location": "Room 4",
		"attendees": [{"email": "ana@example.com"}, {"email": "budi@example.com"}, {"email": "citra@example.com"}],
		"transparency": "transparent",
		"colorId": "5",
		"visibility": "private",
		"guestsCanModify": true,
		"guestsCanInviteOthers": false,
		"reminders": {"useDefault": true}
	}`)
	wantJSON(t, "output", outputJSON(output), `[{"id": "evt-1", "status": "confirmed"}]`)
}

func TestGoogleCalendarCreateSendsDatesForAnAllDayEvent(t *testing.T) {
	fake := newFakeCalendar(t, nil)
	_, err := fake.run(calendarParams("event", "create", map[string]any{
		// 23:30 UTC on the 19th is already the 20th in Jakarta: the date is
		// the one on the calendar's wall, not the one in UTC.
		"start":            "2026-12-19T23:30:00Z",
		"end":              "2026-12-22",
		"additionalFields": map[string]any{"allday": "yes", "summary": "Offsite"},
	}))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	// A new event carries no dateTime or timeZone at all, not even as null.
	wantJSON(t, "body", fake.only().Body, `{
		"start": {"date": "2026-12-20"},
		"end": {"date": "2026-12-22"},
		"summary": "Offsite",
		"reminders": {"useDefault": true}
	}`)
}

func TestGoogleCalendarCreateUsesTheEventsOwnTimeZone(t *testing.T) {
	fake := newFakeCalendar(t, nil)
	_, err := fake.run(calendarParams("event", "create", map[string]any{
		"start":            "2026-12-20T09:00:00",
		"end":              "2026-12-20T10:00:00",
		"additionalFields": map[string]any{"timezone": "Europe/Amsterdam"},
	}))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	body := fake.only().Body
	wantJSON(t, "start", body["start"], `{"dateTime": "2026-12-20T09:00:00+01:00", "timeZone": "Europe/Amsterdam"}`)

	_, err = fake.run(calendarParams("event", "create", map[string]any{
		"start": "2026-12-20T09:00:00", "end": "2026-12-20T10:00:00",
		"additionalFields": map[string]any{"timezone": "Mars/Olympus"},
	}))
	wantError(t, err, `node "Calendar"`, "Mars/Olympus")
}

func TestGoogleCalendarCreateBuildsTheRecurrenceRule(t *testing.T) {
	cases := []struct {
		name   string
		fields map[string]any
		want   string
	}{
		{"a count", map[string]any{"repeatFrecuency": "weekly", "repeatHowManyTimes": 4}, "RRULE:FREQ=WEEKLY;COUNT=4"},
		{"n8n's capitalised daily", map[string]any{"repeatFrecuency": "Daily", "repeatHowManyTimes": "3"}, "RRULE:FREQ=DAILY;COUNT=3"},
		// The end date is read in the workflow's zone and written in UTC.
		{"an end date", map[string]any{"repeatFrecuency": "monthly", "repeatUntil": "2027-06-01T08:00:00"}, "RRULE:FREQ=MONTHLY;UNTIL=20270601T010000Z"},
		// With the event's own zone set, the end date is read in that zone,
		// as its start is: 08:00 summer time in Amsterdam is 06:00 UTC.
		{"an end date in the event's zone", map[string]any{"repeatFrecuency": "weekly", "repeatUntil": "2027-06-01T08:00:00", "timezone": "Europe/Amsterdam"}, "RRULE:FREQ=WEEKLY;UNTIL=20270601T060000Z"},
		{"a rule as written", map[string]any{"rrule": "FREQ=YEARLY;BYMONTH=3", "repeatFrecuency": "weekly"}, "RRULE:FREQ=YEARLY;BYMONTH=3"},
		{"a rule with its prefix", map[string]any{"rrule": "RRULE:FREQ=DAILY;INTERVAL=2"}, "RRULE:FREQ=DAILY;INTERVAL=2"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := newFakeCalendar(t, nil)
			_, err := fake.run(calendarParams("event", "create", map[string]any{
				"start": "2026-12-20T09:00:00", "end": "2026-12-20T10:00:00", "additionalFields": tc.fields,
			}))
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			wantJSON(t, "recurrence", fake.only().Body["recurrence"], `["`+tc.want+`"]`)
		})
	}
}

func TestGoogleCalendarCreateRefusesABrokenRecurrence(t *testing.T) {
	cases := map[string]struct {
		fields map[string]any
		want   string
	}{
		"both a count and an end date": {map[string]any{"repeatFrecuency": "weekly", "repeatHowManyTimes": 2, "repeatUntil": "2027-01-01"}, "not both"},
		"a line break in the rule":     {map[string]any{"rrule": "FREQ=DAILY\nEXDATE:20270101"}, "line break"},
		"an unknown frequency":         {map[string]any{"repeatFrecuency": "hourly"}, "HOURLY"},
		"a count below one":            {map[string]any{"repeatFrecuency": "daily", "repeatHowManyTimes": 0}, "at least 1"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			fake := newFakeCalendar(t, nil)
			_, err := fake.run(calendarParams("event", "create", map[string]any{
				"start": "2026-12-20T09:00:00", "end": "2026-12-20T10:00:00", "additionalFields": tc.fields,
			}))
			wantError(t, err, `node "Calendar"`, tc.want)
			if calls := fake.calls(); len(calls) != 0 {
				t.Errorf("requests = %v, want none sent", calls)
			}
		})
	}
}

func TestGoogleCalendarCreateSendsReminderOverrides(t *testing.T) {
	fake := newFakeCalendar(t, nil)
	_, err := fake.run(calendarParams("event", "create", map[string]any{
		"start": "2026-12-20T09:00:00", "end": "2026-12-20T10:00:00",
		"useDefaultReminders": false,
		"remindersUi": map[string]any{"remindersValues": []any{
			map[string]any{"method": "email", "minutes": 1440},
			map[string]any{"method": "popup", "minutes": "10"},
		}},
	}))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	wantJSON(t, "reminders", fake.only().Body["reminders"], `{"useDefault": false, "overrides": [
		{"method": "email", "minutes": 1440}, {"method": "popup", "minutes": 10}
	]}`)

	_, err = fake.run(calendarParams("event", "create", map[string]any{
		"start": "2026-12-20T09:00:00", "end": "2026-12-20T10:00:00",
		"useDefaultReminders": false,
		"remindersUi":         map[string]any{"remindersValues": []any{map[string]any{"method": "sms", "minutes": 5}}},
	}))
	wantError(t, err, `node "Calendar"`, `"sms"`)
}

func TestGoogleCalendarCreateAsksForAMeetLink(t *testing.T) {
	fake := newFakeCalendar(t, nil)
	_, err := fake.run(calendarParams("event", "create", map[string]any{
		"start": "2026-12-20T09:00:00", "end": "2026-12-20T10:00:00",
		"additionalFields": map[string]any{"conferenceDataUi": map[string]any{
			"conferenceDataValues": map[string]any{"conferenceSolution": "hangoutsMeet"},
		}},
	}))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	request := fake.only()
	// Google ignores conferenceData unless the request says it understands it.
	if got := request.Query.Get("conferenceDataVersion"); got != "1" {
		t.Errorf("conferenceDataVersion = %q, want 1", got)
	}
	create, _ := request.Body["conferenceData"].(map[string]any)["createRequest"].(map[string]any)
	wantJSON(t, "solution", create["conferenceSolutionKey"], `{"type": "hangoutsMeet"}`)
	if id, _ := create["requestId"].(string); !regexp.MustCompile(`^[0-9a-f]{24}$`).MatchString(id) {
		t.Errorf("requestId = %q, want a fresh random key", id)
	}
}

func TestGoogleCalendarCreateNeedsAStartAndAnEnd(t *testing.T) {
	fake := newFakeCalendar(t, nil)
	_, err := fake.run(calendarParams("event", "create", map[string]any{"start": "2026-12-20T09:00:00", "end": " "}))
	wantError(t, err, `node "Calendar"`, "end is required")
	_, err = fake.run(calendarParams("event", "create", map[string]any{"start": "next tuesday-ish", "end": "2026-12-20T10:00:00"}))
	wantError(t, err, `node "Calendar"`, "start")
	if calls := fake.calls(); len(calls) != 0 {
		t.Errorf("requests = %v, want none sent", calls)
	}
}

func TestGoogleCalendarGetReadsOneEvent(t *testing.T) {
	fake := newFakeCalendar(t, func(calendarRequest) (int, any) {
		return http.StatusOK, map[string]any{"id": "evt-1", "summary": "Standup"}
	})
	output, err := fake.run(calendarParams("event", "get", map[string]any{
		"eventId": "evt-1",
		"options": map[string]any{"maxAttendees": 3, "timeZone": sheetsLocator("id", "Europe/London")},
	}))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	request := fake.only()
	if request.String() != "GET /calendar/v3/calendars/primary/events/evt-1" || request.Body != nil {
		t.Errorf("request = %s body %v", request, request.Body)
	}
	wantJSON(t, "query", request.Query, `{"maxAttendees": ["3"], "timeZone": ["Europe/London"]}`)
	wantJSON(t, "output", outputJSON(output), `[{"id": "evt-1", "summary": "Standup"}]`)
}

func TestGoogleCalendarEscapesIDsInThePath(t *testing.T) {
	fake := newFakeCalendar(t, nil)
	// A shared calendar's ID holds '#' and '@'; an event ID that came from
	// somewhere else may hold a slash. Each stays one path segment.
	parameters := calendarParams("event", "get", map[string]any{"eventId": "abc/../def?x=1"})
	parameters["calendar"] = sheetsLocator("id", "en.indonesian#holiday@group.v.calendar.google.com")
	if _, err := fake.run(parameters); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	request := fake.only()
	want := "/calendar/v3/calendars/en.indonesian%23holiday@group.v.calendar.google.com/events/abc%2F..%2Fdef%3Fx=1"
	if request.RawPath != want {
		t.Errorf("path = %s\nwant   %s", request.RawPath, want)
	}
	if len(request.Query) != 1 || request.Query.Get("x") != "" {
		t.Errorf("query = %v, want only the time zone: nothing of the ID may leak into it", request.Query)
	}
}

func TestGoogleCalendarRefusesIDsThatAreNotIDs(t *testing.T) {
	cases := map[string]struct {
		calendar, eventID string
		want              string
	}{
		"a line break in the event":    {"primary", "evt-1\r\nX-Evil: 1", "eventId contains a control character"},
		"a tab in the calendar":        {"pri\tmary", "evt-1", "calendar contains a control character"},
		"a parent step as the event":   {"primary", "..", `eventId ".." is not an ID`},
		"a current step as a calendar": {".", "evt-1", `calendar "." is not an ID`},
		"no event":                     {"primary", "  ", "eventId is required"},
		"no calendar":                  {"", "evt-1", "calendar is required"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			for _, operation := range []string{"get", "update", "delete"} {
				fake := newFakeCalendar(t, nil)
				parameters := calendarParams("event", operation, map[string]any{"eventId": tc.eventID})
				parameters["calendar"] = sheetsLocator("id", tc.calendar)
				_, err := fake.run(parameters)
				wantError(t, err, `node "Calendar"`, tc.want)
				if calls := fake.calls(); len(calls) != 0 {
					t.Errorf("%s: requests = %v, want none sent", operation, calls)
				}
			}
		})
	}
}

func TestGoogleCalendarGetAllFollowsPagesUpToTheLimit(t *testing.T) {
	fake := newFakeCalendar(t, func(request calendarRequest) (int, any) {
		switch request.Query.Get("pageToken") {
		case "":
			return http.StatusOK, map[string]any{"items": []any{map[string]any{"id": "e1"}, map[string]any{"id": "e2"}}, "nextPageToken": "p2"}
		case "p2":
			return http.StatusOK, map[string]any{"items": []any{map[string]any{"id": "e3"}, map[string]any{"id": "e4"}}, "nextPageToken": "p3"}
		default:
			t.Errorf("asked for page %q after the limit was reached", request.Query.Get("pageToken"))
			return http.StatusOK, map[string]any{}
		}
	})
	output, err := fake.run(calendarParams("event", "getAll", map[string]any{
		"returnAll": false,
		"limit":     3,
		"timeMin":   "2026-12-01T00:00:00",
		"timeMax":   "2026-12-31T00:00:00Z",
		"options": map[string]any{
			"query": "review", "orderBy": "startTime", "showDeleted": true,
			"updatedMin": "2026-11-01T00:00:00+00:00",
		},
	}))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	wantJSON(t, "output", outputJSON(output), `[{"id": "e1"}, {"id": "e2"}, {"id": "e3"}]`)
	calls := fake.calls()
	if len(calls) != 2 {
		t.Fatalf("requests = %v, want two pages", calls)
	}
	for _, request := range calls {
		if request.String() != "GET /calendar/v3/calendars/primary/events" {
			t.Errorf("request = %s", request)
		}
	}
	wantJSON(t, "first page query", calls[0].Query, `{
		"maxResults": ["3"],
		"singleEvents": ["true"],
		"timeZone": ["Asia/Jakarta"],
		"timeMin": ["2026-12-01T00:00:00+07:00"],
		"timeMax": ["2026-12-31T00:00:00Z"],
		"updatedMin": ["2026-11-01T00:00:00Z"],
		"q": ["review"],
		"orderBy": ["startTime"],
		"showDeleted": ["true"]
	}`)
	// The second page asks only for what is still missing.
	if calls[1].Query.Get("maxResults") != "1" || calls[1].Query.Get("pageToken") != "p2" || calls[1].Query.Get("q") != "review" {
		t.Errorf("second page query = %v, want maxResults=1, pageToken=p2 and the same filters", calls[1].Query)
	}
}

func TestGoogleCalendarGetAllReturnAllReadsEveryPage(t *testing.T) {
	fake := newFakeCalendar(t, func(request calendarRequest) (int, any) {
		page, _ := strconv.Atoi(strings.TrimPrefix(request.Query.Get("pageToken"), "p"))
		answer := map[string]any{"items": []any{map[string]any{"id": fmt.Sprintf("e%d", page)}}}
		if page < 2 {
			answer["nextPageToken"] = fmt.Sprintf("p%d", page+1)
		}
		return http.StatusOK, answer
	})
	output, err := fake.run(calendarParams("event", "getAll", map[string]any{
		"returnAll": true,
		"limit":     1, // ignored with Return All
		"options":   map[string]any{"singleEvents": false, "timeZone": sheetsLocator("id", "UTC")},
	}))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	wantJSON(t, "output", outputJSON(output), `[{"id": "e0"}, {"id": "e1"}, {"id": "e2"}]`)
	calls := fake.calls()
	if len(calls) != 3 {
		t.Fatalf("requests = %v, want three pages", calls)
	}
	for _, request := range calls {
		if request.Query.Get("maxResults") != "2500" || request.Query.Get("singleEvents") != "false" || request.Query.Get("timeZone") != "UTC" {
			t.Errorf("query = %v, want full pages, recurring events unexpanded, in UTC", request.Query)
		}
		if request.Query.Has("timeMin") || request.Query.Has("timeMax") {
			t.Errorf("query = %v, want no window when none was set", request.Query)
		}
	}
}

func TestGoogleCalendarGetAllRefusesMoreThanReturnAllReads(t *testing.T) {
	served := 0
	fake := newFakeCalendar(t, func(request calendarRequest) (int, any) {
		size, _ := strconv.Atoi(request.Query.Get("maxResults"))
		items := make([]any, size)
		for index := range items {
			items[index] = map[string]any{"id": "e" + strconv.Itoa(served+index)}
		}
		served += size
		return http.StatusOK, map[string]any{"items": items, "nextPageToken": "more"}
	})
	_, err := fake.run(calendarParams("event", "getAll", map[string]any{"returnAll": true}))
	wantError(t, err, `node "Calendar"`, "more than 10000 events match")
	calls := fake.calls()
	// Four full pages make the ceiling exactly; the fifth asks for one more
	// event, only to learn whether there is one.
	if len(calls) != 5 || calls[4].Query.Get("maxResults") != "1" {
		t.Errorf("requests = %d, last maxResults = %q; want 5 with the last asking for 1", len(calls), calls[len(calls)-1].Query.Get("maxResults"))
	}
}

func TestGoogleCalendarGetAllStopsAServerThatNeverStopsPaging(t *testing.T) {
	fake := newFakeCalendar(t, func(calendarRequest) (int, any) {
		return http.StatusOK, map[string]any{"items": []any{}, "nextPageToken": "again"}
	})
	// Return All has no answer to give short of every event, so ten empty
	// pages in a row with yet another to follow is an error.
	_, err := fake.run(calendarParams("event", "getAll", map[string]any{"returnAll": true}))
	wantError(t, err, `node "Calendar"`, "10 pages in a row with no events")
	if calls := fake.calls(); len(calls) != 10 {
		t.Errorf("requests = %d, want the loop stopped after 10 empty pages", len(calls))
	}

	// A limit is at most so many events, so the same server answers nothing.
	output, err := fake.run(calendarParams("event", "getAll", map[string]any{"limit": 5}))
	if err != nil {
		t.Fatalf("Execute() with a limit error = %v", err)
	}
	if len(output[0]) != 0 {
		t.Errorf("output = %v, want no items", outputJSON(output))
	}
	if calls := fake.calls(); len(calls) != 20 {
		t.Errorf("requests = %d, want 10 more for the limited listing", len(calls))
	}
}

// shortPages answers one event a page, as Google may, and ends after last
// pages (never, when last is negative). Every eighth page is empty, which a
// guard against empty pages must not count once events arrive again.
func shortPages(last int) func(calendarRequest) (int, any) {
	return func(request calendarRequest) (int, any) {
		page, _ := strconv.Atoi(strings.TrimPrefix(request.Query.Get("pageToken"), "p"))
		items := []any{map[string]any{"id": fmt.Sprintf("e%d", page)}}
		if page%8 == 7 {
			items = []any{}
		}
		answer := map[string]any{"items": items}
		if last < 0 || page < last {
			answer["nextPageToken"] = fmt.Sprintf("p%d", page+1)
		}
		return http.StatusOK, answer
	}
}

func TestGoogleCalendarGetAllReturnAllFollowsShortPagesToTheEnd(t *testing.T) {
	fake := newFakeCalendar(t, shortPages(119))
	output, err := fake.run(calendarParams("event", "getAll", map[string]any{"returnAll": true}))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	// 120 pages, of which 15 are empty: far past any count of pages, and
	// every event read.
	if got := len(output[0]); got != 105 {
		t.Errorf("events = %d, want 105", got)
	}
	if calls := fake.calls(); len(calls) != 120 {
		t.Errorf("requests = %d, want all 120 pages read", len(calls))
	}
}

func TestGoogleCalendarGetAllWithALimitReturnsWhatShortPagesGave(t *testing.T) {
	fake := newFakeCalendar(t, shortPages(-1))
	output, err := fake.run(calendarParams("event", "getAll", map[string]any{"limit": 100}))
	if err != nil {
		t.Fatalf("Execute() error = %v, want the events read by the page bound", err)
	}
	// 50 pages, 6 of them empty.
	if got := len(output[0]); got != 44 {
		t.Errorf("events = %d, want the 44 read in 50 pages", got)
	}
	if calls := fake.calls(); len(calls) != 50 {
		t.Errorf("requests = %d, want the listing stopped at 50 pages", len(calls))
	}
}

func TestGoogleCalendarGetAllTreatsAnEmptyBoundAsNone(t *testing.T) {
	fake := newFakeCalendar(t, nil)
	// An n8n export keeps a bound its author cleared as an empty string.
	_, err := fake.run(calendarParams("event", "getAll", map[string]any{"timeMin": "", "timeMax": " "}))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if query := fake.only().Query; query.Has("timeMin") || query.Has("timeMax") {
		t.Errorf("query = %v, want no window", query)
	}
}

func TestGoogleCalendarGetAllReadsTheWindowInTheListingsTimeZone(t *testing.T) {
	fake := newFakeCalendar(t, nil)
	_, err := fake.run(calendarParams("event", "getAll", map[string]any{
		"timeMin": "2026-12-01T00:00:00",
		"timeMax": "2026-12-08T00:00:00+07:00",
		"options": map[string]any{
			"timeZone":   sheetsLocator("id", "Europe/Amsterdam"),
			"updatedMin": "2026-11-01T12:00:00",
		},
	}))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	query := fake.only().Query
	// The listing's own zone, not the workflow's Asia/Jakarta; a time with
	// an offset keeps it.
	for key, want := range map[string]string{
		"timeMin":    "2026-12-01T00:00:00+01:00",
		"timeMax":    "2026-12-08T00:00:00+07:00",
		"updatedMin": "2026-11-01T12:00:00+01:00",
		"timeZone":   "Europe/Amsterdam",
	} {
		if got := query.Get(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}

	_, err = fake.run(calendarParams("event", "getAll", map[string]any{
		"timeMin": "2026-12-01T00:00:00",
		"options": map[string]any{"timeZone": sheetsLocator("id", "Mars/Olympus")},
	}))
	wantError(t, err, `node "Calendar"`, "Mars/Olympus")
	if calls := fake.calls(); len(calls) != 1 {
		t.Errorf("requests = %v, want the second listing never sent", calls)
	}
}

func TestGoogleCalendarGetAllRefusesToOrderSeriesByStartTime(t *testing.T) {
	fake := newFakeCalendar(t, nil)
	_, err := fake.run(calendarParams("event", "getAll", map[string]any{
		"options": map[string]any{"orderBy": "startTime", "singleEvents": false},
	}))
	wantError(t, err, `node "Calendar"`, "Order By Start Time needs One Item per Occurrence")
	if calls := fake.calls(); len(calls) != 0 {
		t.Errorf("requests = %v, want none sent: Google answers this with a 400", calls)
	}
	// Ordering by update time needs no expansion.
	if _, err := fake.run(calendarParams("event", "getAll", map[string]any{
		"options": map[string]any{"orderBy": "updated", "singleEvents": false},
	})); err != nil {
		t.Errorf("orderBy updated: Execute() error = %v", err)
	}
}

func TestGoogleCalendarGetAllWithNothingFoundEmitsNoItems(t *testing.T) {
	fake := newFakeCalendar(t, func(calendarRequest) (int, any) {
		return http.StatusOK, map[string]any{"kind": "calendar#events"}
	})
	output, err := fake.run(calendarParams("event", "getAll", nil))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(output) != 1 || len(output[0]) != 0 {
		t.Errorf("output = %#v, want one port with no items", output)
	}
	// Without a limit the node reads n8n's default of 50.
	if got := fake.only().Query.Get("maxResults"); got != "50" {
		t.Errorf("maxResults = %q, want 50", got)
	}
}

func TestGoogleCalendarGetAllRefusesALimitBelowOne(t *testing.T) {
	fake := newFakeCalendar(t, nil)
	_, err := fake.run(calendarParams("event", "getAll", map[string]any{"limit": 0}))
	wantError(t, err, `node "Calendar"`, "limit must be at least 1")
	_, err = fake.run(calendarParams("event", "getAll", map[string]any{"timeMin": "soon"}))
	wantError(t, err, `node "Calendar"`, "timeMin")
	if calls := fake.calls(); len(calls) != 0 {
		t.Errorf("requests = %v, want none sent", calls)
	}
}

func TestGoogleCalendarUpdatePatchesOnlyWhatWasGiven(t *testing.T) {
	fake := newFakeCalendar(t, func(calendarRequest) (int, any) {
		return http.StatusOK, map[string]any{"id": "evt-1", "summary": "Moved"}
	})
	output, err := fake.run(calendarParams("event", "update", map[string]any{
		"eventId": "evt-1",
		"updateFields": map[string]any{
			"summary": "Moved",
			"start":   "2026-12-21T13:00:00",
			"end":     "2026-12-21T14:00:00",
		},
		// With the defaults on, an update leaves the event's reminders alone.
		"useDefaultReminders": true,
	}))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	request := fake.only()
	if request.String() != "PATCH /calendar/v3/calendars/primary/events/evt-1" {
		t.Errorf("request = %s", request)
	}
	// The other form of a time is cleared with null, because a PATCH merges
	// the object and Google refuses one holding both a date and a dateTime.
	wantJSON(t, "body", request.Body, `{
		"summary": "Moved",
		"start": {"dateTime": "2026-12-21T13:00:00+07:00", "timeZone": "Asia/Jakarta", "date": null},
		"end": {"dateTime": "2026-12-21T14:00:00+07:00", "timeZone": "Asia/Jakarta", "date": null}
	}`)
	if _, present := request.Body["start"].(map[string]any)["date"]; !present {
		t.Error("start.date is absent, want an explicit null")
	}
	wantJSON(t, "output", outputJSON(output), `[{"id": "evt-1", "summary": "Moved"}]`)
}

func TestGoogleCalendarUpdateToAllDayClearsTheTimes(t *testing.T) {
	fake := newFakeCalendar(t, nil)
	_, err := fake.run(calendarParams("event", "update", map[string]any{
		"eventId":      "evt-1",
		"updateFields": map[string]any{"allday": "yes", "start": "2026-12-24", "end": "2026-12-26"},
	}))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	wantJSON(t, "body", fake.only().Body, `{
		"start": {"date": "2026-12-24", "dateTime": null, "timeZone": null},
		"end": {"date": "2026-12-26", "dateTime": null, "timeZone": null}
	}`)

	_, err = fake.run(calendarParams("event", "update", map[string]any{
		"eventId":      "evt-1",
		"updateFields": map[string]any{"allday": "yes", "start": "2026-12-24"},
	}))
	wantError(t, err, `node "Calendar"`, "all-day update needs both start and end")
	if calls := fake.calls(); len(calls) != 1 {
		t.Errorf("requests = %v, want the refused update never sent", calls)
	}
}

func TestGoogleCalendarUpdateAddsAttendeesToTheOnesThere(t *testing.T) {
	fake := newFakeCalendar(t, func(request calendarRequest) (int, any) {
		if request.Method == http.MethodGet {
			return http.StatusOK, map[string]any{"id": "evt-1", "attendees": []any{
				map[string]any{"email": "Ana@example.com", "responseStatus": "accepted"},
			}}
		}
		return http.StatusOK, map[string]any{"id": "evt-1"}
	})
	_, err := fake.run(calendarParams("event", "update", map[string]any{
		"eventId": "evt-1",
		"updateFields": map[string]any{"attendeesUi": map[string]any{"values": map[string]any{
			"mode": "add", "attendees": []any{"ana@example.com, budi@example.com"},
		}}},
	}))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.calls()
	if len(calls) != 2 || calls[0].String() != "GET /calendar/v3/calendars/primary/events/evt-1" || calls[1].Method != http.MethodPatch {
		t.Fatalf("requests = %v, want the event read and then patched", calls)
	}
	// The attendee already there keeps their answer; the address that only
	// differs in case is not added twice.
	wantJSON(t, "attendees", calls[1].Body["attendees"], `[
		{"email": "Ana@example.com", "responseStatus": "accepted"},
		{"email": "budi@example.com"}
	]`)
}

func TestGoogleCalendarUpdateReplacesAttendeesWithoutReadingThem(t *testing.T) {
	fake := newFakeCalendar(t, nil)
	_, err := fake.run(calendarParams("event", "update", map[string]any{
		"eventId": "evt-1",
		"updateFields": map[string]any{"attendeesUi": map[string]any{"values": map[string]any{
			"mode": "replace", "attendees": []any{"citra@example.com"},
		}}},
	}))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	request := fake.only()
	if request.Method != http.MethodPatch {
		t.Errorf("request = %s, want only the patch", request)
	}
	wantJSON(t, "attendees", request.Body["attendees"], `[{"email": "citra@example.com"}]`)
}

func TestGoogleCalendarUpdateFlattensAttendeesAnExpressionListed(t *testing.T) {
	fake := newFakeCalendar(t, nil)
	// An expression that resolves to a list arrives as a list in the list.
	_, err := fake.run(calendarParams("event", "update", map[string]any{
		"eventId": "evt-1",
		"updateFields": map[string]any{"attendeesUi": map[string]any{"values": map[string]any{
			"mode": "replace", "attendees": []any{[]any{"ana@example.com", "budi@example.com, citra@example.com"}, "dewi@example.com"},
		}}},
	}))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	wantJSON(t, "attendees", fake.only().Body["attendees"], `[
		{"email": "ana@example.com"}, {"email": "budi@example.com"}, {"email": "citra@example.com"}, {"email": "dewi@example.com"}
	]`)
}

func TestGoogleCalendarUpdateNeverWipesAttendeesItCouldNotRead(t *testing.T) {
	cases := map[string]struct {
		attendees any
		want      string
	}{
		"a number":                   {[]any{"ana@example.com", float64(42)}, "a number"},
		"an object":                  {[]any{[]any{map[string]any{"email": "ana@example.com"}}}, "an object"},
		"a true/false value":         {[]any{true}, "a true/false value"},
		"a null inside the list":     {[]any{nil}, "empty (null)"},
		"no list at all":             {nil, "empty (null)"},
		"entries holding no address": {[]any{"", " , "}, "no email address"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			fake := newFakeCalendar(t, nil)
			_, err := fake.run(calendarParams("event", "update", map[string]any{
				"eventId": "evt-1",
				"updateFields": map[string]any{"sendUpdates": "all", "attendeesUi": map[string]any{"values": map[string]any{
					"mode": "replace", "attendees": tc.attendees,
				}}},
			}))
			wantError(t, err, `node "Calendar"`, tc.want)
			if calls := fake.calls(); len(calls) != 0 {
				t.Errorf("requests = %v, want nothing sent", calls)
			}
		})
	}

	// A list that resolved to no entries is a deliberate empty list.
	fake := newFakeCalendar(t, nil)
	if _, err := fake.run(calendarParams("event", "update", map[string]any{
		"eventId": "evt-1",
		"updateFields": map[string]any{"attendeesUi": map[string]any{"values": map[string]any{
			"mode": "replace", "attendees": []any{[]any{}},
		}}},
	})); err != nil {
		t.Fatalf("an empty list: Execute() error = %v", err)
	}
	wantJSON(t, "attendees", fake.only().Body["attendees"], `[]`)

	// Creating an event reads its attendees the same way.
	_, err := fake.run(calendarParams("event", "create", map[string]any{
		"start": "2026-12-20T09:00:00", "end": "2026-12-20T10:00:00",
		"additionalFields": map[string]any{"attendees": []any{float64(7)}},
	}))
	wantError(t, err, `node "Calendar"`, "a number")
}

func TestGoogleCalendarUpdateOfTheWholeSeriesPatchesTheRecurringEvent(t *testing.T) {
	fake := newFakeCalendar(t, func(request calendarRequest) (int, any) {
		if request.Method == http.MethodGet {
			return http.StatusOK, map[string]any{"id": "series_20261221T060000Z", "recurringEventId": "series/x"}
		}
		return http.StatusOK, map[string]any{"id": "series/x"}
	})
	_, err := fake.run(calendarParams("event", "update", map[string]any{
		"eventId":      "series_20261221T060000Z",
		"modifyTarget": "event",
		"updateFields": map[string]any{"location": "Room 9"},
	}))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.calls()
	if len(calls) != 2 {
		t.Fatalf("requests = %v", calls)
	}
	if calls[0].String() != "GET /calendar/v3/calendars/primary/events/series_20261221T060000Z" {
		t.Errorf("first request = %s, want the occurrence read", calls[0])
	}
	// The series ID Google answered with is escaped like any other.
	if calls[1].String() != "PATCH /calendar/v3/calendars/primary/events/series%2Fx" {
		t.Errorf("second request = %s, want the series patched", calls[1])
	}
	wantJSON(t, "body", calls[1].Body, `{"location": "Room 9"}`)
}

func TestGoogleCalendarUpdateOfAnInstanceDoesNotReadTheSeries(t *testing.T) {
	fake := newFakeCalendar(t, nil)
	_, err := fake.run(calendarParams("event", "update", map[string]any{
		"eventId":      "series_20261221T060000Z",
		"modifyTarget": "instance",
		"updateFields": map[string]any{"description": "Only this one", "sendUpdates": "none"},
	}))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	request := fake.only()
	if request.String() != "PATCH /calendar/v3/calendars/primary/events/series_20261221T060000Z" || request.Query.Get("sendUpdates") != "none" {
		t.Errorf("request = %s?%s", request, request.Query.Encode())
	}
}

func TestGoogleCalendarDeleteRemovesTheEvent(t *testing.T) {
	fake := newFakeCalendar(t, func(calendarRequest) (int, any) {
		return http.StatusNoContent, nil
	})
	output, err := fake.run(calendarParams("event", "delete", map[string]any{
		"eventId": "evt-1",
		"options": map[string]any{"sendUpdates": "externalOnly"},
	}))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	request := fake.only()
	if request.String() != "DELETE /calendar/v3/calendars/primary/events/evt-1" || request.Body != nil {
		t.Errorf("request = %s body %v", request, request.Body)
	}
	wantJSON(t, "query", request.Query, `{"sendUpdates": ["externalOnly"]}`)
	wantJSON(t, "output", outputJSON(output), `[{"success": true}]`)
}

func TestGoogleCalendarErrorsFromGoogleNameTheNode(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusForbidden, http.StatusServiceUnavailable} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			fake := newFakeCalendar(t, func(calendarRequest) (int, any) {
				return status, map[string]any{"error": map[string]any{"code": status, "message": "Not today"}}
			})
			for _, operation := range []string{"create", "get", "getAll", "update", "delete"} {
				_, err := fake.run(calendarParams("event", operation, map[string]any{
					"eventId": "evt-1", "start": "2026-12-20T09:00:00", "end": "2026-12-20T10:00:00",
				}))
				wantError(t, err, `node "Calendar"`, "status "+strconv.Itoa(status), "Not today")
			}
			_, err := fake.run(calendarParams("calendar", "availability", map[string]any{
				"timeMin": "2026-12-20T09:00:00", "timeMax": "2026-12-20T10:00:00",
			}))
			wantError(t, err, `node "Calendar"`, "status "+strconv.Itoa(status))
		})
	}
}

func TestGoogleCalendarPairsEveryOutputWithItsInput(t *testing.T) {
	fake := newFakeCalendar(t, func(request calendarRequest) (int, any) {
		id := request.RawPath[strings.LastIndex(request.RawPath, "/")+1:]
		return http.StatusOK, map[string]any{"id": id}
	})
	output, err := fake.run(calendarParams("event", "get", map[string]any{"eventId": "={{ $json.event }}"}),
		map[string]any{"event": "first"},
		map[string]any{"event": "second"},
	)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(fake.calls()) != 2 {
		t.Fatalf("requests = %v, want one call per item", fake.calls())
	}
	for index, want := range []string{"first", "second"} {
		item := output[0][index]
		if item.JSON["id"] != want || item.Paired == nil || item.Paired.ItemIndex != index {
			t.Errorf("item %d = %v paired %+v, want %s from input item %d", index, item.JSON, item.Paired, want, index)
		}
	}
}

func TestGoogleCalendarAvailabilityAsksFreeBusy(t *testing.T) {
	const holidays = "en.indonesian#holiday@group.v.calendar.google.com"
	busy := []any{
		map[string]any{"start": "2026-12-20T02:00:00Z", "end": "2026-12-20T03:00:00Z"},
		map[string]any{"start": "2026-12-20T05:00:00Z", "end": "2026-12-20T05:30:00Z"},
	}
	answer := map[string]any{
		"kind":      "calendar#freeBusy",
		"calendars": map[string]any{holidays: map[string]any{"busy": busy}},
	}
	cases := []struct {
		format string
		want   string
	}{
		{"", `[{"available": false}]`},
		{"availability", `[{"available": false}]`},
		{"bookedSlots", `[{"start": "2026-12-20T02:00:00Z", "end": "2026-12-20T03:00:00Z"}, {"start": "2026-12-20T05:00:00Z", "end": "2026-12-20T05:30:00Z"}]`},
		{"raw", `[{"kind": "calendar#freeBusy", "calendars": {"` + holidays + `": {"busy": [{"start": "2026-12-20T02:00:00Z", "end": "2026-12-20T03:00:00Z"}, {"start": "2026-12-20T05:00:00Z", "end": "2026-12-20T05:30:00Z"}]}}}]`},
	}
	for _, tc := range cases {
		t.Run("format "+tc.format, func(t *testing.T) {
			fake := newFakeCalendar(t, func(calendarRequest) (int, any) { return http.StatusOK, answer })
			options := map[string]any{"timezone": sheetsLocator("id", "Europe/Berlin")}
			if tc.format != "" {
				options["outputFormat"] = tc.format
			}
			parameters := calendarParams("calendar", "availability", map[string]any{
				"timeMin": "2026-12-20T08:00:00",
				"timeMax": "2026-12-20T17:00:00",
				"options": options,
			})
			parameters["calendar"] = sheetsLocator("id", holidays)
			output, err := fake.run(parameters)
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			request := fake.only()
			if request.String() != "POST /calendar/v3/freeBusy" || len(request.Query) != 0 {
				t.Errorf("request = %s?%s", request, request.Query.Encode())
			}
			// The window is read in the workflow's zone and sent in UTC; the
			// calendar ID goes in the body as it is, unescaped.
			wantJSON(t, "body", request.Body, `{
				"timeMin": "2026-12-20T01:00:00Z",
				"timeMax": "2026-12-20T10:00:00Z",
				"timeZone": "Europe/Berlin",
				"items": [{"id": "`+holidays+`"}]
			}`)
			wantJSON(t, "output", outputJSON(output), tc.want)
		})
	}
}

func TestGoogleCalendarAvailabilityOfAFreeCalendar(t *testing.T) {
	fake := newFakeCalendar(t, func(calendarRequest) (int, any) {
		// Google may answer under the address the alias "primary" stands for.
		return http.StatusOK, map[string]any{"calendars": map[string]any{"me@example.com": map[string]any{"busy": []any{}}}}
	})
	parameters := calendarParams("calendar", "availability", map[string]any{"timeMin": "2026-12-20T08:00:00", "timeMax": "2026-12-20T09:00:00"})
	output, err := fake.run(parameters)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	wantJSON(t, "output", outputJSON(output), `[{"available": true}]`)
	if got := fake.only().Body["timeZone"]; got != "Asia/Jakarta" {
		t.Errorf("timeZone = %v, want the workflow's zone", got)
	}

	parameters["options"] = map[string]any{"outputFormat": "bookedSlots"}
	output, err = fake.run(parameters)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(output[0]) != 0 {
		t.Errorf("booked slots = %v, want none", outputJSON(output))
	}
}

func TestGoogleCalendarAvailabilityReportsWhatGoogleCouldNotRead(t *testing.T) {
	fake := newFakeCalendar(t, func(calendarRequest) (int, any) {
		return http.StatusOK, map[string]any{"calendars": map[string]any{"primary": map[string]any{
			"errors": []any{map[string]any{"domain": "global", "reason": "notFound"}},
			"busy":   []any{},
		}}}
	})
	_, err := fake.run(calendarParams("calendar", "availability", map[string]any{"timeMin": "2026-12-20T08:00:00", "timeMax": "2026-12-20T09:00:00"}))
	wantError(t, err, `node "Calendar"`, "notFound")

	fake = newFakeCalendar(t, func(calendarRequest) (int, any) {
		return http.StatusOK, map[string]any{"calendars": map[string]any{"a": map[string]any{}, "b": map[string]any{}}}
	})
	_, err = fake.run(calendarParams("calendar", "availability", map[string]any{"timeMin": "2026-12-20T08:00:00", "timeMax": "2026-12-20T09:00:00"}))
	wantError(t, err, `node "Calendar"`, `without the calendar "primary"`)
}

func TestGoogleCalendarAvailabilityNeedsAWindow(t *testing.T) {
	fake := newFakeCalendar(t, nil)
	_, err := fake.run(calendarParams("calendar", "availability", map[string]any{"timeMin": "2026-12-20T08:00:00"}))
	wantError(t, err, `node "Calendar"`, "timeMax is required")
	if calls := fake.calls(); len(calls) != 0 {
		t.Errorf("requests = %v, want none sent", calls)
	}
}

func TestGoogleCalendarRefusesAnOperationItDoesNotRun(t *testing.T) {
	fake := newFakeCalendar(t, nil)
	_, err := fake.run(calendarParams("event", "move", nil))
	wantError(t, err, `node "Calendar"`, `"move"`)
	_, err = fake.run(calendarParams("calendar", "create", nil))
	wantError(t, err, `node "Calendar"`, `"create"`)
	if calls := fake.calls(); len(calls) != 0 {
		t.Errorf("requests = %v, want none sent", calls)
	}
}

func TestGoogleCalendarDefinitionValidatesTheSelection(t *testing.T) {
	registry := aiRegistry(t)
	definition, found := registry.Lookup(nodes.GoogleCalendarNodeType, workflow.V(1))
	full, _ := registry.Get(nodes.GoogleCalendarNodeType, workflow.V(1))
	if !found {
		t.Fatal("the Google Calendar node is not registered")
	}
	if len(full.Credentials) != 1 || full.Credentials[0].Type != nodes.GoogleCalendarCredentialType || !full.Credentials[0].Required {
		t.Errorf("credentials = %+v, want googleCalendarOAuth2Api required", full.Credentials)
	}
	primary := sheetsLocator("id", "primary")
	for name, parameters := range map[string]map[string]any{
		"the default operation":         {"calendar": primary},
		"availability":                  {"resource": "calendar", "calendar": primary},
		"a calendar from an expression": {"operation": "getAll", "calendar": "={{ $json.calendar }}"},
	} {
		if err := definition.Validate(workflow.Node{Parameters: parameters}); err != nil {
			t.Errorf("%s: Validate() = %v", name, err)
		}
	}
	for name, parameters := range map[string]map[string]any{
		"no calendar":          {"operation": "get"},
		"an empty calendar":    {"operation": "get", "calendar": sheetsLocator("id", "")},
		"an unknown resource":  {"resource": "task", "calendar": primary},
		"an unknown operation": {"resource": "calendar", "operation": "delete", "calendar": primary},
	} {
		if err := definition.Validate(workflow.Node{Parameters: parameters}); err == nil {
			t.Errorf("%s: Validate() accepted it", name)
		}
	}

	// A bare tool form names its missing description first, as every tool
	// form does, before the calendar its base node needs.
	tool, found := registry.Lookup(nodes.GoogleCalendarToolNodeType, workflow.V(1))
	if !found {
		t.Fatal("the Google Calendar tool is not registered")
	}
	if err := tool.Validate(workflow.Node{Parameters: map[string]any{}}); err == nil || !strings.Contains(err.Error(), "toolDescription is required") {
		t.Errorf("bare tool Validate() = %v, want the description asked for", err)
	}
	if err := tool.Validate(workflow.Node{Parameters: map[string]any{"toolDescription": "Lists events.", "operation": "getAll"}}); err == nil || !strings.Contains(err.Error(), "calendar is required") {
		t.Errorf("tool without a calendar Validate() = %v, want the calendar asked for", err)
	}
}

func TestGoogleCalendarOrderByNamesTheOptionItNeedsByItsLabel(t *testing.T) {
	full, found := aiRegistry(t).Get(nodes.GoogleCalendarNodeType, workflow.V(1))
	if !found {
		t.Fatal("the Google Calendar node is not registered")
	}
	labels, descriptions := map[string]string{}, map[string]string{}
	for _, parameter := range full.Parameters {
		if parameter.Key != "options" {
			continue
		}
		for _, field := range parameter.Fields {
			labels[field.Key], descriptions[field.Key] = field.Label, field.Description
		}
	}
	if label := labels["singleEvents"]; label == "" || !strings.Contains(descriptions["orderBy"], label) {
		t.Errorf("orderBy description = %q, want it to name the option by its label %q", descriptions["orderBy"], label)
	}
}
