package nodes_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/poller"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// fakeGoogle is a stub of a Google API: it records each call and answers with
// the handler a test gives for its "METHOD path".
type fakeGoogle struct {
	t      *testing.T
	server *httptest.Server

	mu     sync.Mutex
	calls  []fakeGoogleCall
	routes map[string]func(call fakeGoogleCall) (int, any)
}

type fakeGoogleCall struct {
	Method string
	Path   string
	Query  url.Values
	Body   map[string]any
	Token  string
}

func newFakeGoogle(t *testing.T) *fakeGoogle {
	t.Helper()
	fake := &fakeGoogle{t: t, routes: map[string]func(fakeGoogleCall) (int, any){}}
	fake.server = httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(fake.server.Close)
	return fake
}

func (fake *fakeGoogle) on(route string, answer func(call fakeGoogleCall) (int, any)) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.routes[route] = answer
}

func (fake *fakeGoogle) serve(w http.ResponseWriter, r *http.Request) {
	call := fakeGoogleCall{Method: r.Method, Path: r.URL.Path, Query: r.URL.Query(), Token: r.Header.Get("Authorization")}
	if payload, _ := io.ReadAll(r.Body); len(payload) > 0 {
		if err := json.Unmarshal(payload, &call.Body); err != nil {
			fake.t.Errorf("%s %s: body is not a JSON object: %s", r.Method, r.URL.Path, payload)
		}
	}
	fake.mu.Lock()
	fake.calls = append(fake.calls, call)
	answer := fake.routes[r.Method+" "+r.URL.Path]
	fake.mu.Unlock()
	if answer == nil {
		fake.t.Errorf("unexpected call %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":{"code":404,"message":"Not Found"}}`)
		return
	}
	status, body := answer(call)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if body != nil {
		_ = json.NewEncoder(w).Encode(body)
	}
}

func (fake *fakeGoogle) recorded() []fakeGoogleCall {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return append([]fakeGoogleCall{}, fake.calls...)
}

func (fake *fakeGoogle) policy() safehttp.Policy {
	policy := safehttp.DefaultPolicy()
	policy.AllowPrivateNetworks = true
	return policy
}

func (fake *fakeGoogle) request(credentialType, zone string) engine.Request {
	return engine.Request{
		Credentials: googleCreds{typ: credentialType, host: httptestHost(fake.server.URL)},
		Workflow:    expression.WorkflowContext{Timezone: zone},
	}
}

func newFakeCalendar(t *testing.T) *fakeGoogle {
	fake := newFakeGoogle(t)
	t.Cleanup(nodes.SetGoogleWorkspaceAPIRootsForTest(fake.server.URL+"/calendar/v3", ""))
	return fake
}

func runCalendar(t *testing.T, fake *fakeGoogle, zone string, parameters map[string]any) ([]workflow.Item, error) {
	t.Helper()
	executor := nodes.NewGoogleCalendarExecutor(fake.policy())
	ir := workflow.IRNode{
		ID: "cal", Name: "Calendar", Type: nodes.GoogleCalendarNodeType, TypeVersion: workflow.V(1),
		Parameters:  parameters,
		Credentials: map[string]string{nodes.GoogleCalendarCredentialType: "cred"},
	}
	output, err := executor.Execute(context.Background(), ir, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, fake.request(nodes.GoogleCalendarCredentialType, zone))
	if err != nil {
		return nil, err
	}
	return output[0], nil
}

func echoEvent(id string) func(call fakeGoogleCall) (int, any) {
	return func(call fakeGoogleCall) (int, any) {
		event := map[string]any{"id": id, "status": "confirmed"}
		for key, value := range call.Body {
			event[key] = value
		}
		return http.StatusOK, event
	}
}

func TestGoogleCalendarCreateReadsATimeWithoutOffsetInTheWorkflowZone(t *testing.T) {
	fake := newFakeCalendar(t)
	fake.on("POST /calendar/v3/calendars/team@example.test/events", echoEvent("evt1"))

	items, err := runCalendar(t, fake, "Asia/Jakarta", map[string]any{
		"resource": "event", "operation": "create",
		"calendar":            map[string]any{"__rl": true, "mode": "id", "value": "team@example.test"},
		"start":               "2026-12-15T09:30:00",
		"end":                 "2026-12-15T10:00:00Z",
		"useDefaultReminders": false,
		"remindersUi":         map[string]any{"remindersValues": []any{map[string]any{"method": "email", "minutes": 30.0}}},
		"additionalFields": map[string]any{
			"summary":           "Standup",
			"attendees":         []any{"ada@example.test, bob@example.test", "ada@example.test"},
			"rrule":             "FREQ=WEEKLY;BYDAY=MO",
			"conferenceDataUi":  map[string]any{"conferenceDataValues": map[string]any{"conferenceSolution": "hangoutsMeet"}},
			"sendUpdates":       "all",
			"showMeAsAvailable": true,
			"color":             "5",
		},
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(items) != 1 || items[0].JSON["id"] != "evt1" {
		t.Fatalf("items = %#v", items)
	}
	calls := fake.recorded()
	if len(calls) != 1 {
		t.Fatalf("calls = %#v", calls)
	}
	call := calls[0]
	if call.Token != "Bearer token" {
		t.Errorf("Authorization = %q", call.Token)
	}
	start := call.Body["start"].(map[string]any)
	if start["dateTime"] != "2026-12-15T09:30:00+07:00" || start["timeZone"] != "Asia/Jakarta" {
		t.Errorf("start = %#v, want 09:30 in Jakarta", start)
	}
	if end := call.Body["end"].(map[string]any); end["dateTime"] != "2026-12-15T10:00:00Z" {
		t.Errorf("end = %#v, want the offset it was given kept", end)
	}
	attendees, _ := call.Body["attendees"].([]any)
	if len(attendees) != 2 || attendees[1].(map[string]any)["email"] != "bob@example.test" {
		t.Errorf("attendees = %#v, want the two distinct addresses", attendees)
	}
	if recurrence, _ := call.Body["recurrence"].([]any); len(recurrence) != 1 || recurrence[0] != "RRULE:FREQ=WEEKLY;BYDAY=MO" {
		t.Errorf("recurrence = %#v", call.Body["recurrence"])
	}
	conference := call.Body["conferenceData"].(map[string]any)["createRequest"].(map[string]any)
	if conference["conferenceSolutionKey"].(map[string]any)["type"] != "hangoutsMeet" || conference["requestId"] == "" {
		t.Errorf("conference = %#v", conference)
	}
	if call.Query.Get("conferenceDataVersion") != "1" || call.Query.Get("sendUpdates") != "all" {
		t.Errorf("query = %v, want conferenceDataVersion=1 and sendUpdates=all", call.Query)
	}
	reminders := call.Body["reminders"].(map[string]any)
	if reminders["useDefault"] != false || len(reminders["overrides"].([]any)) != 1 {
		t.Errorf("reminders = %#v", reminders)
	}
	if call.Body["transparency"] != "transparent" || call.Body["colorId"] != "5" || call.Body["summary"] != "Standup" {
		t.Errorf("body = %#v", call.Body)
	}
}

func TestGoogleCalendarCreatesAnAllDayRepeatingEvent(t *testing.T) {
	fake := newFakeCalendar(t)
	fake.on("POST /calendar/v3/calendars/primary/events", echoEvent("evt2"))

	if _, err := runCalendar(t, fake, "", map[string]any{
		"operation": "create", "calendar": "primary",
		"start": "2026-12-24", "end": "2026-12-26",
		"additionalFields": map[string]any{"allday": "yes", "repeatFrecuency": "weekly", "repeatHowManyTimes": 3.0},
	}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	body := fake.recorded()[0].Body
	// n8n sends End as written and Google's end date is exclusive, so an
	// imported two-day event (24th and 25th) stays two days.
	if body["start"].(map[string]any)["date"] != "2026-12-24" || body["end"].(map[string]any)["date"] != "2026-12-26" {
		t.Errorf("start, end = %#v, %#v; want the 24th to the 26th as written", body["start"], body["end"])
	}
	if recurrence := body["recurrence"].([]any); recurrence[0] != "RRULE:FREQ=WEEKLY;COUNT=3" {
		t.Errorf("recurrence = %#v", recurrence)
	}
	if body["reminders"].(map[string]any)["useDefault"] != true {
		t.Errorf("reminders = %#v, want the calendar's defaults", body["reminders"])
	}
}

// An end date is the last day that a repeating event is on: its rule ends on a
// day when the event has days, and at the end of that day when it has times.
func TestGoogleCalendarRepeatsUntilTheEndOfADay(t *testing.T) {
	for name, test := range map[string]struct {
		fields map[string]any
		want   string
	}{
		"all day":        {map[string]any{"allday": "yes", "repeatUntil": "2027-01-26"}, "RRULE:FREQ=WEEKLY;UNTIL=20270126"},
		"all day, time":  {map[string]any{"allday": "yes", "repeatUntil": "2027-01-26T00:00:00"}, "RRULE:FREQ=WEEKLY;UNTIL=20270126"},
		"a day":          {map[string]any{"repeatUntil": "2027-01-26"}, "RRULE:FREQ=WEEKLY;UNTIL=20270126T165959Z"},
		"a day and time": {map[string]any{"repeatUntil": "2027-01-26T12:00:00"}, "RRULE:FREQ=WEEKLY;UNTIL=20270126T050000Z"},
	} {
		t.Run(name, func(t *testing.T) {
			fake := newFakeCalendar(t)
			fake.on("POST /calendar/v3/calendars/primary/events", echoEvent("evt"))
			test.fields["repeatFrecuency"] = "weekly"
			if _, err := runCalendar(t, fake, "Asia/Jakarta", map[string]any{
				"operation": "create", "calendar": "primary", "start": "2027-01-05T10:00:00", "end": "2027-01-05T11:00:00", "additionalFields": test.fields,
			}); err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			if got := fake.recorded()[0].Body["recurrence"].([]any)[0]; got != test.want {
				t.Errorf("recurrence = %v, want %s", got, test.want)
			}
		})
	}
}

func TestGoogleCalendarRefusesAnUnreadableTimeAndAnUnknownZone(t *testing.T) {
	fake := newFakeCalendar(t)
	_, err := runCalendar(t, fake, "", map[string]any{"operation": "create", "calendar": "primary", "start": "next tuesday", "end": "2026-12-24"})
	if err == nil || !strings.Contains(err.Error(), "not a date and time") {
		t.Errorf("error = %v", err)
	}
	_, err = runCalendar(t, fake, "Mars/Olympus", map[string]any{"operation": "create", "calendar": "primary", "start": "2026-12-24T10:00:00", "end": "2026-12-24T11:00:00"})
	if err == nil || !strings.Contains(err.Error(), "time zone") {
		t.Errorf("error = %v", err)
	}
	if calls := fake.recorded(); len(calls) != 0 {
		t.Errorf("calls = %#v, want nothing sent", calls)
	}
}

func TestGoogleCalendarGetManyPagesUntilEveryEventIsRead(t *testing.T) {
	fake := newFakeCalendar(t)
	fake.on("GET /calendar/v3/calendars/primary/events", func(call fakeGoogleCall) (int, any) {
		if call.Query.Get("pageToken") == "" {
			return http.StatusOK, map[string]any{"items": []any{map[string]any{"id": "a"}, map[string]any{"id": "b"}}, "nextPageToken": "p2"}
		}
		return http.StatusOK, map[string]any{"items": []any{map[string]any{"id": "c"}}}
	})

	items, err := runCalendar(t, fake, "Europe/Berlin", map[string]any{
		"operation": "getAll", "calendar": "primary", "returnAll": true,
		"timeMin": "2026-12-01T00:00:00", "timeMax": "2026-12-31T00:00:00+01:00",
		"options": map[string]any{"query": "standup", "orderBy": "startTime"},
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(items) != 3 || items[2].JSON["id"] != "c" {
		t.Fatalf("items = %#v, want the three events of both pages", items)
	}
	calls := fake.recorded()
	if len(calls) != 2 || calls[1].Query.Get("pageToken") != "p2" {
		t.Fatalf("calls = %#v", calls)
	}
	query := calls[0].Query
	for key, want := range map[string]string{
		"timeMin": "2026-12-01T00:00:00+01:00", "timeMax": "2026-12-31T00:00:00+01:00", "q": "standup",
		"orderBy": "startTime", "singleEvents": "true", "timeZone": "Europe/Berlin", "maxResults": "250",
	} {
		if got := query.Get(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
}

func TestGoogleCalendarGetManyStopsAtTheLimit(t *testing.T) {
	fake := newFakeCalendar(t)
	fake.on("GET /calendar/v3/calendars/primary/events", func(call fakeGoogleCall) (int, any) {
		size, _ := strconv.Atoi(call.Query.Get("maxResults"))
		events := make([]any, 0, size)
		for index := range size {
			events = append(events, map[string]any{"id": "e" + strconv.Itoa(index)})
		}
		return http.StatusOK, map[string]any{"items": events, "nextPageToken": "more"}
	})
	items, err := runCalendar(t, fake, "", map[string]any{
		"operation": "getAll", "calendar": "primary", "limit": 2.0,
		// Version 1.2 and earlier keep After and Before under Options.
		"options": map[string]any{"timeMin": "2026-12-01T00:00:00Z", "singleEvents": true},
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.recorded()
	if len(items) != 2 || len(calls) != 1 || calls[0].Query.Get("maxResults") != "2" {
		t.Fatalf("items = %d, calls = %#v; want one page of two", len(items), calls)
	}
	if calls[0].Query.Get("timeMin") != "2026-12-01T00:00:00Z" || calls[0].Query.Get("singleEvents") != "true" {
		t.Errorf("query = %v", calls[0].Query)
	}
}

// Next occurrence lists each series once. A series that repeats daily filled the
// whole limit with itself, and every other event was missing.
func TestGoogleCalendarNextOccurrenceKeepsEveryEventBesideADailySeries(t *testing.T) {
	first := time.Date(2027, 1, 5, 2, 0, 0, 0, time.UTC)
	all := make([]any, 0, 1000)
	for day := range 1000 {
		at := first.AddDate(0, 0, day)
		add := func(id, series string) {
			event := map[string]any{"id": id, "start": map[string]any{"dateTime": at.Format(time.RFC3339)}}
			if series != "" {
				event["recurringEventId"] = series
			}
			all = append(all, event)
		}
		add(fmt.Sprintf("daily_%d", day), "daily")
		if day == 200 {
			add("single", "")
		}
		if day%365 == 300 {
			add(fmt.Sprintf("yearly_%d", day), "yearly")
		}
	}
	list := func(limit float64) ([]string, []fakeGoogleCall) {
		fake := newFakeCalendar(t)
		fake.on("GET /calendar/v3/calendars/primary/events", func(call fakeGoogleCall) (int, any) {
			from, _ := strconv.Atoi(call.Query.Get("pageToken"))
			size, _ := strconv.Atoi(call.Query.Get("maxResults"))
			end := min(from+size, len(all))
			answer := map[string]any{"items": all[from:end]}
			if end < len(all) {
				answer["nextPageToken"] = strconv.Itoa(end)
			}
			return http.StatusOK, answer
		})
		items, err := runCalendar(t, fake, "", map[string]any{
			"operation": "getAll", "calendar": "primary", "limit": limit, "options": map[string]any{"recurringEventHandling": "next"},
		})
		if err != nil {
			t.Fatalf("Execute() error = %v", err)
		}
		return idsOf(items), fake.recorded()
	}
	got, calls := list(50)
	if want := []string{"daily_0", "single", "yearly_300"}; !slices.Equal(got, want) {
		t.Errorf("events = %v, want %v", got, want)
	}
	// A year and a day of nothing new ends the search, short of the last page.
	if len(calls) != 3 {
		t.Errorf("%d pages were read, want 3", len(calls))
	}
	query := calls[0].Query
	if from, err := time.Parse(time.RFC3339, query.Get("timeMin")); err != nil || time.Since(from) > time.Minute || query.Get("orderBy") != "startTime" {
		t.Errorf("query = %v, want the events from now on in their order", query)
	}
	if got, calls := list(1); !slices.Equal(got, []string{"daily_0"}) || len(calls) != 1 {
		t.Errorf("limit 1 gave %v in %d pages", got, len(calls))
	}
}

func TestGoogleCalendarUpdatesTheWholeSeriesAndAddsAttendees(t *testing.T) {
	fake := newFakeCalendar(t)
	fake.on("GET /calendar/v3/calendars/primary/events/occ_1", func(fakeGoogleCall) (int, any) {
		return http.StatusOK, map[string]any{"id": "occ_1", "recurringEventId": "series"}
	})
	fake.on("GET /calendar/v3/calendars/primary/events/series", func(fakeGoogleCall) (int, any) {
		return http.StatusOK, map[string]any{"id": "series", "attendees": []any{
			map[string]any{"email": "ada@example.test", "responseStatus": "accepted"},
		}}
	})
	fake.on("PATCH /calendar/v3/calendars/primary/events/series", echoEvent("series"))

	items, err := runCalendar(t, fake, "UTC", map[string]any{
		"operation": "update", "calendar": "primary", "eventId": "occ_1", "modifyTarget": "event",
		"updateFields": map[string]any{
			"summary":     "Moved",
			"start":       "2026-12-16T08:00:00",
			"attendeesUi": map[string]any{"values": map[string]any{"mode": "add", "attendees": []any{"bob@example.test", "ADA@example.test"}}},
		},
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if items[0].JSON["id"] != "series" {
		t.Fatalf("items = %#v", items)
	}
	calls := fake.recorded()
	patch := calls[len(calls)-1]
	if patch.Method != http.MethodPatch {
		t.Fatalf("last call = %s %s", patch.Method, patch.Path)
	}
	attendees := patch.Body["attendees"].([]any)
	if len(attendees) != 2 || attendees[0].(map[string]any)["responseStatus"] != "accepted" {
		t.Errorf("attendees = %#v, want Ada kept as she was and Bob added", attendees)
	}
	if patch.Body["summary"] != "Moved" || patch.Body["start"].(map[string]any)["dateTime"] != "2026-12-16T08:00:00Z" {
		t.Errorf("body = %#v", patch.Body)
	}
	if _, sent := patch.Body["end"]; sent {
		t.Errorf("body = %#v, want an end that was not set left alone", patch.Body)
	}
	if _, sent := patch.Body["reminders"]; sent {
		t.Errorf("body = %#v, want reminders left alone when the node does not set them", patch.Body)
	}
}

// Google keeps the parts of start and end that a patch does not name, and refuses
// one that holds a day and a time: the part that no longer applies goes out as null.
func TestGoogleCalendarUpdateTurnsATimedEventIntoAnAllDayOneAndBack(t *testing.T) {
	for name, test := range map[string]struct {
		fields      map[string]any
		start       map[string]any
		wantEndDate any
	}{
		"to all day": {map[string]any{"allday": "yes", "start": "2027-01-08", "end": "2027-01-10"},
			map[string]any{"date": "2027-01-08", "dateTime": nil, "timeZone": nil}, "2027-01-10"},
		"to a time": {map[string]any{"start": "2027-01-08T10:00:00", "end": "2027-01-08T11:00:00"},
			map[string]any{"date": nil, "dateTime": "2027-01-08T10:00:00+07:00", "timeZone": "Asia/Jakarta"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			fake := newFakeCalendar(t)
			fake.on("PATCH /calendar/v3/calendars/primary/events/evt", echoEvent("evt"))
			if _, err := runCalendar(t, fake, "Asia/Jakarta", map[string]any{
				"operation": "update", "calendar": "primary", "eventId": "evt", "updateFields": test.fields,
			}); err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			body := fake.recorded()[0].Body
			if !reflect.DeepEqual(body["start"], test.start) || body["end"].(map[string]any)["date"] != test.wantEndDate {
				t.Errorf("start, end = %v, %v; want %v to %v", body["start"], body["end"], test.start, test.wantEndDate)
			}
		})
	}
}

func TestGoogleCalendarDeletesAnEvent(t *testing.T) {
	fake := newFakeCalendar(t)
	fake.on("DELETE /calendar/v3/calendars/primary/events/evt1", func(fakeGoogleCall) (int, any) { return http.StatusNoContent, nil })
	items, err := runCalendar(t, fake, "", map[string]any{
		"operation": "delete", "calendar": "primary", "eventId": "evt1", "options": map[string]any{"sendUpdates": "none"},
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if items[0].JSON["success"] != true || fake.recorded()[0].Query.Get("sendUpdates") != "none" {
		t.Fatalf("items = %#v, calls = %#v", items, fake.recorded())
	}
}

func TestGoogleCalendarGetsAnEventInTheWorkflowZone(t *testing.T) {
	fake := newFakeCalendar(t)
	fake.on("GET /calendar/v3/calendars/primary/events/evt1", func(fakeGoogleCall) (int, any) {
		return http.StatusOK, map[string]any{"id": "evt1", "summary": "Standup"}
	})
	items, err := runCalendar(t, fake, "Asia/Singapore", map[string]any{"operation": "get", "calendar": "primary", "eventId": "evt1"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if items[0].JSON["summary"] != "Standup" || fake.recorded()[0].Query.Get("timeZone") != "Asia/Singapore" {
		t.Fatalf("items = %#v, calls = %#v", items, fake.recorded())
	}
}

func TestGoogleCalendarAvailabilityAnswersInEachOutputFormat(t *testing.T) {
	fake := newFakeCalendar(t)
	fake.on("POST /calendar/v3/freeBusy", func(call fakeGoogleCall) (int, any) {
		return http.StatusOK, map[string]any{"calendars": map[string]any{"ada@example.test": map[string]any{
			"busy": []any{map[string]any{"start": "2026-12-15T09:00:00Z", "end": "2026-12-15T10:00:00Z"}},
		}}}
	})
	base := map[string]any{
		"resource": "calendar", "calendar": "primary",
		"timeMin": "2026-12-15T08:00:00Z", "timeMax": "2026-12-15T12:00:00Z",
	}
	with := func(format string) map[string]any {
		parameters := map[string]any{}
		for key, value := range base {
			parameters[key] = value
		}
		if format != "" {
			parameters["options"] = map[string]any{"outputFormat": format}
		}
		return parameters
	}
	items, err := runCalendar(t, fake, "", with(""))
	if err != nil || len(items) != 1 || items[0].JSON["available"] != false {
		t.Fatalf("availability = %#v, %v", items, err)
	}
	body := fake.recorded()[0].Body
	if body["timeMin"] != "2026-12-15T08:00:00Z" || body["items"].([]any)[0].(map[string]any)["id"] != "primary" {
		t.Errorf("body = %#v", body)
	}
	items, err = runCalendar(t, fake, "", with("bookedSlots"))
	if err != nil || len(items) != 1 || items[0].JSON["start"] != "2026-12-15T09:00:00Z" {
		t.Fatalf("booked slots = %#v, %v", items, err)
	}
	items, err = runCalendar(t, fake, "", with("raw"))
	if err != nil || items[0].JSON["calendars"] == nil {
		t.Fatalf("raw = %#v, %v", items, err)
	}
	if _, err := runCalendar(t, fake, "", map[string]any{"resource": "calendar", "calendar": "primary", "timeMin": "2026-12-15T08:00:00Z"}); err == nil || !strings.Contains(err.Error(), "timeMax") {
		t.Errorf("a missing window end gave %v", err)
	}
}

func TestGoogleCalendarReportsGooglesRefusalByName(t *testing.T) {
	fake := newFakeCalendar(t)
	fake.on("GET /calendar/v3/calendars/primary/events/gone", func(fakeGoogleCall) (int, any) {
		return http.StatusNotFound, map[string]any{"error": map[string]any{"code": 404, "message": "Not Found"}}
	})
	fake.on("GET /calendar/v3/calendars/primary/events", func(fakeGoogleCall) (int, any) {
		return http.StatusUnauthorized, map[string]any{"error": map[string]any{"code": 401, "message": "Invalid Credentials"}}
	})
	_, err := runCalendar(t, fake, "", map[string]any{"operation": "get", "calendar": "primary", "eventId": "gone"})
	var refusal *nodes.GoogleAPIError
	if !errors.As(err, &refusal) || refusal.Status != 404 || refusal.Action != "events.get" {
		t.Fatalf("error = %#v", err)
	}
	if !strings.Contains(err.Error(), "Not Found") || !strings.Contains(err.Error(), "cannot see it") {
		t.Errorf("error = %q, want Google's message and what to check", err)
	}
	_, err = runCalendar(t, fake, "", map[string]any{"operation": "getAll", "calendar": "primary"})
	if err == nil || !strings.Contains(err.Error(), "Connect again") {
		t.Errorf("a 401 gave %v", err)
	}
}

func TestGoogleCalendarRefusesWhatItDoesNotImplement(t *testing.T) {
	fake := newFakeCalendar(t)
	if _, err := runCalendar(t, fake, "", map[string]any{"resource": "event", "operation": "move", "calendar": "primary"}); err == nil ||
		!strings.Contains(err.Error(), "does not implement event: move") {
		t.Errorf("error = %v", err)
	}
	if !nodes.GoogleCalendarSupports("calendar", "availability") || nodes.GoogleCalendarSupports("event", "availability") {
		t.Error("GoogleCalendarSupports disagrees with the node's operations")
	}
}

// --- Trigger ----------------------------------------------------------------

func pollCalendar(t *testing.T, fake *fakeGoogle, parameters map[string]any, cursor string, now time.Time) ([]workflow.Item, string) {
	t.Helper()
	handler := nodes.NewGoogleCalendarPoller(fake.policy())
	items, next, err := handler.Poll(context.Background(), poller.Claim{
		Cursor: repository.PollCursor{Cursor: cursor},
		Node: workflow.Node{
			ID: "trigger", Name: "Calendar Trigger", Type: nodes.GoogleCalendarTriggerNodeType, TypeVersion: workflow.V(1),
			Parameters: parameters, Credentials: map[string]string{nodes.GoogleCalendarCredentialType: "cred"},
		},
		Request: fake.request(nodes.GoogleCalendarCredentialType, ""),
		Now:     now,
	})
	if err != nil {
		t.Fatalf("Poll() error = %v", err)
	}
	return items, next
}

func idsOf(items []workflow.Item) []string {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, textOf(item.JSON["id"]))
	}
	return ids
}

func textOf(value any) string {
	text, _ := value.(string)
	return text
}

func TestGoogleCalendarTriggerReportsEachCreatedEventOnce(t *testing.T) {
	fake := newFakeCalendar(t)
	fake.on("GET /calendar/v3/calendars/primary/events", func(call fakeGoogleCall) (int, any) {
		if call.Query.Get("updatedMin") == "" || call.Query.Get("orderBy") != "updated" || call.Query.Get("q") != "launch" {
			t.Errorf("query = %v", call.Query)
		}
		return http.StatusOK, map[string]any{"items": []any{
			map[string]any{"id": "old", "created": "2026-12-01T00:00:00Z", "updated": "2026-12-15T10:00:30Z"},
			map[string]any{"id": "new", "created": "2026-12-15T10:00:30Z", "updated": "2026-12-15T10:00:30Z"},
			map[string]any{"id": "gone", "status": "cancelled", "created": "2026-12-15T10:00:40Z", "updated": "2026-12-15T10:00:50Z"},
		}}
	})
	parameters := map[string]any{
		"calendarId": map[string]any{"__rl": true, "mode": "id", "value": "primary"},
		"triggerOn":  "eventCreated", "options": map[string]any{"matchTerm": "launch"},
	}
	start := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	items, cursor := pollCalendar(t, fake, parameters, "", start)
	if len(items) != 0 {
		t.Fatalf("the first tick emitted %v, want a baseline only", idsOf(items))
	}
	items, cursor = pollCalendar(t, fake, parameters, cursor, start.Add(time.Minute))
	if got := idsOf(items); len(got) != 1 || got[0] != "new" {
		t.Fatalf("second tick = %v, want the event created since", got)
	}
	// The next tick reads an overlap that holds the same event: it is not
	// reported again.
	items, _ = pollCalendar(t, fake, parameters, cursor, start.Add(90*time.Second))
	if len(items) != 0 {
		t.Fatalf("third tick = %v, want nothing new", idsOf(items))
	}
	// Watching another event kind starts a new baseline.
	parameters["triggerOn"] = "eventUpdated"
	if items, _ := pollCalendar(t, fake, parameters, cursor, start.Add(2*time.Minute)); len(items) != 0 {
		t.Fatalf("a changed trigger emitted %v, want a new baseline", idsOf(items))
	}
}

// Each tick reads a minute again, for a change that Google stamps a moment late.
// At the first tick that minute lies before the trigger was switched on.
func TestGoogleCalendarTriggerLeavesOutWhatHappenedBeforeItWasOn(t *testing.T) {
	start := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	for triggerOn, query := range map[string]string{"eventCreated": "updatedMin", "eventCancelled": "updatedMin", "eventStarted": "timeMin"} {
		t.Run(triggerOn, func(t *testing.T) {
			fake := newFakeCalendar(t)
			broken := false
			fake.on("GET /calendar/v3/calendars/primary/events", func(call fakeGoogleCall) (int, any) {
				if broken {
					return http.StatusServiceUnavailable, nil
				}
				events := []any{}
				from, err := time.Parse(time.RFC3339, call.Query.Get(query))
				if err != nil {
					t.Errorf("query = %v", call.Query)
				}
				for id, at := range map[string]time.Time{"before": start.Add(-20 * time.Second), "after": start.Add(20 * time.Second)} {
					stamp := at.Format(time.RFC3339)
					event := map[string]any{"id": id, "created": stamp, "updated": stamp, "start": map[string]any{"dateTime": stamp}, "end": map[string]any{"dateTime": stamp}}
					if triggerOn == "eventCancelled" {
						event["status"] = "cancelled"
					}
					if at.After(from) {
						events = append(events, event)
					}
				}
				return http.StatusOK, map[string]any{"items": events}
			})
			parameters := map[string]any{"calendarId": "primary", "triggerOn": triggerOn}
			items, cursor := pollCalendar(t, fake, parameters, "", start)
			if len(items) != 0 {
				t.Fatalf("the first tick emitted %v, want a baseline only", idsOf(items))
			}
			if items, _ = pollCalendar(t, fake, parameters, cursor, start.Add(30*time.Second)); !slices.Equal(idsOf(items), []string{"after"}) {
				t.Errorf("the second tick emitted %v, want what happened since", idsOf(items))
			}
			// Google being down for the first tick does not lose what follows.
			broken = true
			_, cursor = pollCalendar(t, fake, parameters, "", start)
			broken = false
			if items, _ = pollCalendar(t, fake, parameters, cursor, start.Add(30*time.Second)); !slices.Contains(idsOf(items), "after") {
				t.Errorf("after a first tick that failed the second emitted %v, want what happened since", idsOf(items))
			}
		})
	}
}

func TestGoogleCalendarTriggerReportsUpdatesAndCancellations(t *testing.T) {
	fake := newFakeCalendar(t)
	fake.on("GET /calendar/v3/calendars/primary/events", func(call fakeGoogleCall) (int, any) {
		events := []any{
			map[string]any{"id": "edited", "created": "2026-12-01T00:00:00Z", "updated": "2026-12-15T10:00:30Z"},
			map[string]any{"id": "fresh", "created": "2026-12-15T10:00:20Z", "updated": "2026-12-15T10:00:20Z"},
		}
		if call.Query.Get("showDeleted") == "true" {
			events = append(events, map[string]any{"id": "dropped", "status": "cancelled", "updated": "2026-12-15T10:00:40Z"})
		}
		return http.StatusOK, map[string]any{"items": events}
	})
	start := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	baseline, _ := json.Marshal(map[string]any{"v": 1, "cal": "primary", "on": "eventUpdated", "since": start.Format(time.RFC3339Nano)})
	items, _ := pollCalendar(t, fake, map[string]any{"calendarId": "primary", "triggerOn": "eventUpdated"}, string(baseline), start.Add(time.Minute))
	if got := idsOf(items); len(got) != 1 || got[0] != "edited" {
		t.Fatalf("updated = %v, want the edited event and not the one created in the window", got)
	}
	baseline, _ = json.Marshal(map[string]any{"v": 1, "cal": "primary", "on": "eventCancelled", "since": start.Format(time.RFC3339Nano)})
	items, _ = pollCalendar(t, fake, map[string]any{"calendarId": "primary", "triggerOn": "eventCancelled"}, string(baseline), start.Add(time.Minute))
	if got := idsOf(items); len(got) != 1 || got[0] != "dropped" {
		t.Fatalf("cancelled = %v", got)
	}
}

// changedCalendar answers events.list over events by their updated time, and
// refuses to look back further than Google keeps changes for.
func changedCalendar(t *testing.T, now *time.Time, kept time.Duration, events []map[string]any) *fakeGoogle {
	fake := newFakeCalendar(t)
	fake.on("GET /calendar/v3/calendars/primary/events", func(call fakeGoogleCall) (int, any) {
		since := time.Time{}
		if text := call.Query.Get("updatedMin"); text != "" {
			since, _ = time.Parse(time.RFC3339, text)
			if since.Before(now.Add(-kept)) {
				return http.StatusGone, map[string]any{"error": map[string]any{"code": 410,
					"message": "The requested minimum modification time lies too far in the past.",
					"errors":  []any{map[string]any{"reason": "updatedMinTooLongAgo"}}}}
			}
		}
		matching := []any{}
		for _, event := range events {
			// changed is when it happened, where the event itself does not say.
			changed, _ := time.Parse(time.RFC3339, textOf(event["changed"]))
			if changed.IsZero() {
				changed, _ = time.Parse(time.RFC3339, textOf(event["updated"]))
			}
			if changed.After(*now) || changed.Before(since) ||
				(event["status"] == "cancelled" && call.Query.Get("showDeleted") != "true") {
				continue
			}
			answer := map[string]any{}
			for key, value := range event {
				if key != "changed" {
					answer[key] = value
				}
			}
			matching = append(matching, answer)
		}
		size, _ := strconv.Atoi(call.Query.Get("maxResults"))
		skip, _ := strconv.Atoi(call.Query.Get("pageToken"))
		page := matching[min(skip, len(matching)):min(skip+size, len(matching))]
		answer := map[string]any{"items": page}
		if skip+size < len(matching) {
			answer["nextPageToken"] = strconv.Itoa(skip + size)
		}
		return http.StatusOK, answer
	})
	return fake
}

// A trigger that polls once a month asks for changes further back than Google
// keeps them. It used to take that for a long pause and start over, so it never
// reported anything.
func TestAMonthlyGoogleCalendarTriggerReportsTheWholeMonth(t *testing.T) {
	for name, kept := range map[string]time.Duration{"weeks are kept": 20 * 24 * time.Hour, "hours are kept": 11 * time.Hour} {
		for event, want := range map[string][]string{
			"eventCreated":   {"created early", "created late"},
			"eventUpdated":   {"edited early", "edited late"},
			"eventCancelled": {"cancelled early", "cancelled late", "occurrence"},
		} {
			t.Run(event+", "+name, func(t *testing.T) {
				now := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
				calendar := []map[string]any{
					{"id": "before", "created": "2020-01-01T00:00:00Z", "updated": "2026-10-20T00:00:00Z"},
					{"id": "cancelled before", "status": "cancelled", "updated": "2026-10-20T00:00:00Z"},
					{"id": "occurrence before", "status": "cancelled", "changed": "2026-10-20T00:00:00Z"},
					{"id": "created early", "created": "2026-11-02T00:00:00Z", "updated": "2026-11-02T00:00:00Z"},
					{"id": "edited early", "created": "2020-01-01T00:00:00Z", "updated": "2026-11-03T00:00:00Z"},
					{"id": "cancelled early", "status": "cancelled", "updated": "2026-11-04T00:00:00Z"},
					{"id": "created late", "created": "2026-12-01T06:00:00Z", "updated": "2026-12-01T06:00:00Z"},
					{"id": "edited late", "created": "2020-01-01T00:00:00Z", "updated": "2026-12-01T07:00:00Z"},
					{"id": "cancelled late", "status": "cancelled", "updated": "2026-12-01T08:00:00Z"},
					// One cancelled occurrence of a series says no more than this.
					{"id": "occurrence", "status": "cancelled", "changed": "2026-12-01T08:30:00Z"},
				}
				fake := changedCalendar(t, &now, kept, calendar)
				parameters := map[string]any{"calendarId": "primary", "triggerOn": event}
				_, cursor := pollCalendar(t, fake, parameters, "", now)
				now = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
				items, cursor := pollCalendar(t, fake, parameters, cursor, now)
				if got := idsOf(items); !slices.Equal(got, want) {
					t.Fatalf("the monthly poll = %q, want %q", got, want)
				}
				now = now.Add(time.Minute)
				if items, _ := pollCalendar(t, fake, parameters, cursor, now); len(items) != 0 {
					t.Errorf("the poll after it = %q, want nothing twice", idsOf(items))
				}
			})
		}
	}
}

// Reading the whole calendar has a limit. Past it the poll fails, which the log
// shows, and keeps its place.
func TestAGoogleCalendarTooLargeToReadWholeFailsThePoll(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	fake := newFakeCalendar(t)
	fake.on("GET /calendar/v3/calendars/primary/events", func(call fakeGoogleCall) (int, any) {
		if call.Query.Has("updatedMin") {
			return http.StatusGone, map[string]any{"error": map[string]any{"code": 410, "message": "too far"}}
		}
		return http.StatusOK, map[string]any{"items": []any{}, "nextPageToken": "more"}
	})
	baseline := `{"v":1,"cal":"primary","on":"eventCreated","since":"2026-11-01T09:00:00Z"}`
	_, next, err := nodes.NewGoogleCalendarPoller(fake.policy()).Poll(context.Background(), poller.Claim{
		Cursor: repository.PollCursor{Cursor: baseline},
		Node: workflow.Node{ID: "trigger", Name: "Calendar Trigger", Type: nodes.GoogleCalendarTriggerNodeType,
			Parameters:  map[string]any{"calendarId": "primary", "triggerOn": "eventCreated"},
			Credentials: map[string]string{nodes.GoogleCalendarCredentialType: "cred"}},
		Request: fake.request(nodes.GoogleCalendarCredentialType, ""), Now: now,
	})
	if err == nil || !strings.Contains(err.Error(), "more events than one poll reads") || next != baseline {
		t.Errorf("Poll() = %q, %v, want the poll to fail with its cursor kept", next, err)
	}
}

// Long descriptions make a page heavy: one of 2500 events passed the limit on
// an answer's size, and the poll could never succeed again.
func TestAGoogleCalendarWithLongDescriptionsIsReadWhole(t *testing.T) {
	now := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	calendar := make([]map[string]any, 0, 2401)
	for index := range 2400 {
		calendar = append(calendar, map[string]any{"id": "old" + strconv.Itoa(index), "description": strings.Repeat("x", 3600),
			"created": "2020-01-01T00:00:00Z", "updated": "2026-10-20T00:00:00Z"})
	}
	calendar = append(calendar, map[string]any{"id": "new", "created": "2026-11-02T00:00:00Z", "updated": "2026-11-02T00:00:00Z"})
	fake := changedCalendar(t, &now, 20*24*time.Hour, calendar)
	parameters := map[string]any{"calendarId": "primary", "triggerOn": "eventCreated"}
	_, cursor := pollCalendar(t, fake, parameters, "", now)
	now = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	if items, _ := pollCalendar(t, fake, parameters, cursor, now); !slices.Equal(idsOf(items), []string{"new"}) {
		t.Errorf("the monthly poll = %q, want the one new event", idsOf(items))
	}
}

// A poll that runs out of time keeps its place, and the next one starts with
// all of its own time.
func TestAGoogleCalendarPollThatRunsOutOfTimeKeepsItsPlace(t *testing.T) {
	now := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	budget, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	fake := newFakeCalendar(t)
	fake.on("GET /calendar/v3/calendars/primary/events", func(call fakeGoogleCall) (int, any) {
		if calls++; calls == 3 {
			cancel()
		}
		skip, _ := strconv.Atoi(call.Query.Get("pageToken"))
		answer := map[string]any{"items": []any{map[string]any{"id": "e" + strconv.Itoa(skip),
			"created": "2026-11-02T00:00:00Z", "updated": "2026-11-02T00:00:00Z"}}}
		if skip < 4 {
			answer["nextPageToken"] = strconv.Itoa(skip + 1)
		}
		return http.StatusOK, answer
	})
	parameters := map[string]any{"calendarId": "primary", "triggerOn": "eventCreated"}
	_, cursor := pollCalendar(t, fake, parameters, "", now)
	now = now.AddDate(0, 0, 2)
	items, next, err := nodes.NewGoogleCalendarPoller(fake.policy()).Poll(budget, poller.Claim{
		Cursor: repository.PollCursor{Cursor: cursor},
		Node: workflow.Node{ID: "trigger", Name: "Calendar Trigger", Type: nodes.GoogleCalendarTriggerNodeType,
			Parameters: parameters, Credentials: map[string]string{nodes.GoogleCalendarCredentialType: "cred"}},
		Request: fake.request(nodes.GoogleCalendarCredentialType, ""), Now: now,
	})
	if err == nil || len(items) != 0 || next != cursor {
		t.Fatalf("Poll() = %q, %q, %v, want the poll to fail with its cursor kept", idsOf(items), next, err)
	}
	if items, _ := pollCalendar(t, fake, parameters, cursor, now); len(items) != 5 {
		t.Errorf("the next poll = %q, want all 5 events", idsOf(items))
	}
}

// Google may give a cancelled occurrence no time of its change. Every read that
// still holds it is about the same cancellation.
func TestACancelledOccurrenceIsReportedOnce(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	fake := changedCalendar(t, &now, 20*24*time.Hour, []map[string]any{
		// Google's clock is a minute ahead, so three reads hold it.
		{"id": "series_20261216T090000Z", "status": "cancelled", "changed": "2026-12-15T10:01:00Z"},
		{"id": "series_20261217T090000Z", "status": "cancelled", "changed": "2026-12-15T10:02:00Z"},
	})
	parameters := map[string]any{"calendarId": "primary", "triggerOn": "eventCancelled"}
	_, cursor := pollCalendar(t, fake, parameters, "", now)
	reported := []string{}
	for range 6 {
		now = now.Add(time.Minute)
		var items []workflow.Item
		items, cursor = pollCalendar(t, fake, parameters, cursor, now)
		reported = append(reported, idsOf(items)...)
	}
	if want := []string{"series_20261216T090000Z", "series_20261217T090000Z"}; !slices.Equal(reported, want) {
		t.Errorf("reported %q, want each once", reported)
	}
	if strings.Contains(cursor, "series_") {
		t.Errorf("cursor = %s, want nothing remembered once no read holds it", cursor)
	}
}

func TestGoogleCalendarTriggerReportsEventsThatStartedOrEndedInTheWindow(t *testing.T) {
	fake := newFakeCalendar(t)
	fake.on("GET /calendar/v3/calendars/primary/events", func(call fakeGoogleCall) (int, any) {
		if call.Query.Get("singleEvents") != "true" || call.Query.Get("timeMin") == "" || call.Query.Get("timeMax") == "" {
			t.Errorf("query = %v", call.Query)
		}
		return http.StatusOK, map[string]any{"items": []any{
			map[string]any{"id": "running", "start": map[string]any{"dateTime": "2026-12-15T09:00:00Z"}, "end": map[string]any{"dateTime": "2026-12-15T10:00:30Z"}},
			map[string]any{"id": "begun", "start": map[string]any{"dateTime": "2026-12-15T17:00:30+07:00"}, "end": map[string]any{"dateTime": "2026-12-15T18:00:00+07:00"}},
			map[string]any{"id": "later", "start": map[string]any{"dateTime": "2026-12-15T10:05:00Z"}, "end": map[string]any{"dateTime": "2026-12-15T11:00:00Z"}},
		}}
	})
	start := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	for event, want := range map[string]string{"eventStarted": "begun", "eventEnded": "running"} {
		baseline, _ := json.Marshal(map[string]any{"v": 1, "cal": "primary", "on": event, "since": start.Format(time.RFC3339Nano)})
		items, _ := pollCalendar(t, fake, map[string]any{"calendarId": "primary", "triggerOn": event}, string(baseline), start.Add(time.Minute))
		if got := idsOf(items); len(got) != 1 || got[0] != want {
			t.Errorf("%s = %v, want %s", event, got, want)
		}
	}
}

// A shared calendar's ID is long and hidden in Google's settings, and a workflow
// from n8n names its calendar in the list's mode.
func TestACalendarIsChosenFromAList(t *testing.T) {
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatal(err)
	}
	for nodeType, key := range map[string]string{
		nodes.GoogleCalendarNodeType: "calendar", nodes.GoogleCalendarTriggerNodeType: "calendarId", nodes.GoogleCalendarToolNodeType: "calendar",
	} {
		definition, found := registry.Get(nodeType, workflow.V(1))
		if !found {
			t.Fatalf("%s is not registered", nodeType)
		}
		calendar := property.Find(definition.Parameters, key)
		if calendar == nil || len(calendar.Modes) != 2 || calendar.Modes[0].Name != "list" || calendar.Modes[0].LoadOptions == nil || calendar.Modes[1].Name != "id" {
			t.Errorf("%s: %s = %+v, want a list and an ID", nodeType, key, calendar)
		}
	}
}

func TestExtractPollsRecognisesTheCalendarTrigger(t *testing.T) {
	t.Parallel()
	triggers := nodes.ExtractPolls(workflow.Document{Nodes: []workflow.Node{
		{ID: "cal", Type: nodes.GoogleCalendarTriggerNodeType, Parameters: map[string]any{
			"pollTimes": map[string]any{"item": []any{map[string]any{"mode": "everyX", "value": 5.0, "unit": "minutes"}}},
		}},
	}})
	if len(triggers) != 1 || triggers[0].Interval != 5*time.Minute {
		t.Fatalf("ExtractPolls() = %#v", triggers)
	}
}
