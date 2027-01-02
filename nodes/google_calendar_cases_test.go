package nodes_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/poller"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const shopEvents = "/calendar/v3/calendars/toko@example.test/events"

// queryOf is a recorded query with one value a name.
func queryOf(values url.Values) map[string]string {
	out := make(map[string]string, len(values))
	for name := range values {
		out[name] = values.Get(name)
	}
	return out
}

func TestGoogleCalendarGetManySendsEveryOption(t *testing.T) {
	for name, test := range map[string]struct {
		parameters map[string]any
		want       map[string]string
	}{
		"every option": {map[string]any{"returnAll": true, "timeMin": "2026-07-01T00:00:00", "timeMax": "2026-07-08T00:00:00", "options": map[string]any{
			"iCalUID": "arisan-7@example.test", "maxAttendees": 3.0, "orderBy": "startTime", "query": "arisan", "recurringEventHandling": "expand",
			"showDeleted": true, "showHiddenInvitations": true, "updatedMin": "2026-06-20T06:30:00", "timeZone": "Asia/Makassar",
		}}, map[string]string{
			"iCalUID": "arisan-7@example.test", "maxAttendees": "3", "orderBy": "startTime", "q": "arisan", "singleEvents": "true",
			"showDeleted": "true", "showHiddenInvitations": "true", "updatedMin": "2026-06-20T06:30:00+08:00", "timeZone": "Asia/Makassar",
			"timeMin": "2026-07-01T00:00:00+08:00", "timeMax": "2026-07-08T00:00:00+08:00", "maxResults": "250",
		}},
		"each series once": {map[string]any{"limit": 20.0, "timeMin": "2026-07-01T00:00:00Z", "options": map[string]any{"recurringEventHandling": "first"}},
			map[string]string{"timeMin": "2026-07-01T00:00:00Z", "timeZone": "Asia/Jakarta", "maxResults": "20"}},
		"options switched off": {map[string]any{"limit": 20.0, "options": map[string]any{"showDeleted": false, "showHiddenInvitations": false, "query": "", "maxAttendees": 0.0}},
			map[string]string{"timeZone": "Asia/Jakarta", "maxResults": "20"}},
	} {
		t.Run(name, func(t *testing.T) {
			fake := newFakeCalendar(t)
			fake.on("GET "+shopEvents, func(fakeGoogleCall) (int, any) { return http.StatusOK, map[string]any{"kind": "calendar#events"} })
			test.parameters["operation"], test.parameters["calendar"] = "getAll", "toko@example.test"
			items, err := runCalendar(t, fake, "Asia/Jakarta", test.parameters)
			if err != nil || len(items) != 0 {
				t.Fatalf("a calendar without events gave %v, %v", items, err)
			}
			if got := queryOf(fake.recorded()[0].Query); !reflect.DeepEqual(got, test.want) {
				t.Errorf("asked with %v\nwant       %v", got, test.want)
			}
		})
	}
}

// A time keeps the offset it names. One without is a time on the workflow's clock.
func TestGoogleCalendarReadsATimeInAnyShape(t *testing.T) {
	for raw, want := range map[any]string{
		"2026-09-01T12:00:00":           "2026-09-01T12:00:00+07:00",
		"2026-09-01 12:00":              "2026-09-01T12:00:00+07:00",
		"2026-09-01T12:00:00.000Z":      "2026-09-01T12:00:00Z",
		"2026-09-01T12:00:00.000+09:00": "2026-09-01T12:00:00+09:00",
		float64(1788238800000):          "2026-09-01T12:00:00+07:00",
	} {
		fake := newFakeCalendar(t)
		fake.on("GET "+shopEvents, func(fakeGoogleCall) (int, any) { return http.StatusOK, map[string]any{} })
		if _, err := runCalendar(t, fake, "Asia/Jakarta", map[string]any{"operation": "getAll", "calendar": "toko@example.test", "timeMin": raw}); err != nil {
			t.Fatal(err)
		}
		if got := fake.recorded()[0].Query.Get("timeMin"); got != want {
			t.Errorf("%v was sent as %s, want %s", raw, got, want)
		}
	}
}

// Get with Return next occurrence reads the series, then its occurrences from now on.
func TestGoogleCalendarGetsTheNextOccurrence(t *testing.T) {
	get := func(event map[string]any, pages map[string]any) ([]workflow.Item, []fakeGoogleCall) {
		t.Helper()
		fake := newFakeCalendar(t)
		fake.on("GET "+shopEvents+"/senam", func(fakeGoogleCall) (int, any) { return http.StatusOK, event })
		if pages != nil {
			fake.on("GET "+shopEvents+"/senam/instances", func(call fakeGoogleCall) (int, any) { return http.StatusOK, pages[call.Query.Get("pageToken")] })
		}
		items, err := runCalendar(t, fake, "Asia/Jakarta", map[string]any{
			"operation": "get", "calendar": "toko@example.test", "eventId": "senam", "options": map[string]any{"returnNextInstance": true},
		})
		if err != nil || len(items) != 1 {
			t.Fatalf("items = %v, %v", items, err)
		}
		return items, fake.recorded()
	}
	series := map[string]any{"id": "senam", "recurrence": []any{"RRULE:FREQ=WEEKLY"}}
	next := map[string]any{"id": "senam_20270108T000000Z", "recurringEventId": "senam"}

	items, calls := get(series, map[string]any{
		"": map[string]any{"items": []any{}, "nextPageToken": "p2"}, "p2": map[string]any{"items": []any{next}},
	})
	if items[0].JSON["id"] != next["id"] {
		t.Errorf("answered %v, want the next occurrence", items[0].JSON)
	}
	query := queryOf(calls[1].Query)
	if at, err := time.Parse(time.RFC3339, query["timeMin"]); err != nil || time.Since(at).Abs() > time.Minute {
		t.Errorf("timeMin = %q, want now", query["timeMin"])
	}
	delete(query, "timeMin")
	if want := map[string]string{"maxResults": "1", "timeZone": "Asia/Jakarta"}; !reflect.DeepEqual(query, want) {
		t.Errorf("asked for occurrences with %v, want %v", query, want)
	}

	// None left: the event itself. An event that does not repeat: one call.
	if items, _ = get(series, map[string]any{"": map[string]any{}}); items[0].JSON["id"] != "senam" {
		t.Errorf("a series that is over answered %v", items[0].JSON)
	}
	if items, calls = get(map[string]any{"id": "senam"}, nil); items[0].JSON["id"] != "senam" || len(calls) != 1 {
		t.Errorf("a single event answered %v after %d calls", items[0].JSON, len(calls))
	}
}

func TestGoogleCalendarReadsAttendeesInEveryShape(t *testing.T) {
	emails := func(addresses ...string) []any {
		out := make([]any, 0, len(addresses))
		for _, address := range addresses {
			out = append(out, map[string]any{"email": address})
		}
		return out
	}
	for name, test := range map[string]struct {
		attendees any
		want      []any
		refused   string
	}{
		"several in an entry":    {[]any{"sari@example.test, budi@example.test", "wati@example.test"}, emails("sari@example.test", "budi@example.test", "wati@example.test"), ""},
		"one text":               {"sari@example.test,budi@example.test", emails("sari@example.test", "budi@example.test"), ""},
		"none":                   {[]any{}, nil, ""},
		"blank ones":             {[]any{"", " \t", "sari@example.test, ,"}, emails("sari@example.test"), ""},
		"a list from a field":    {[]any{[]any{"sari@example.test", "budi@example.test"}}, emails("sari@example.test", "budi@example.test"), ""},
		"another event's guests": {[]any{map[string]any{"email": "sari@example.test", "responseStatus": "accepted"}}, emails("sari@example.test"), ""},
		"an object without one":  {[]any{map[string]any{"name": "Sari"}}, nil, "without an email"},
		"a name":                 {[]any{"sari@example.test", "Budi"}, nil, `"Budi" is not an email address`},
		"a number":               {[]any{42.0}, nil, "42 is not an email address"},
		"a switch":               {true, nil, "true is not an email address"},
	} {
		for _, operation := range []string{"create", "add", "replace"} {
			fake := newFakeCalendar(t)
			parameters := map[string]any{"calendar": "toko@example.test", "start": "2026-07-18T09:00:00", "end": "2026-07-18T10:00:00"}
			if operation == "create" {
				parameters["operation"], parameters["additionalFields"] = "create", map[string]any{"attendees": test.attendees}
			} else {
				parameters["operation"], parameters["eventId"] = "update", "rapat"
				parameters["updateFields"] = map[string]any{"attendeesUi": map[string]any{"values": map[string]any{"mode": operation, "attendees": test.attendees}}}
			}
			fake.on("POST "+shopEvents, echoEvent("rapat"))
			fake.on("PATCH "+shopEvents+"/rapat", echoEvent("rapat"))
			fake.on("GET "+shopEvents+"/rapat", func(fakeGoogleCall) (int, any) { return http.StatusOK, map[string]any{"id": "rapat"} })
			_, err := runCalendar(t, fake, "Asia/Jakarta", parameters)
			if test.refused != "" {
				if err == nil || !strings.Contains(err.Error(), test.refused) || len(fake.recorded()) != 0 {
					t.Errorf("%s, %s: error = %v after %d calls, want %q before any", name, operation, err, len(fake.recorded()), test.refused)
				}
				continue
			}
			if err != nil {
				t.Errorf("%s, %s: %v", name, operation, err)
				continue
			}
			calls := fake.recorded()
			got, sent := calls[len(calls)-1].Body["attendees"].([]any)
			if len(got) != len(test.want) || len(got) > 0 && !reflect.DeepEqual(got, test.want) {
				t.Errorf("%s, %s: invited %v, want %v", name, operation, got, test.want)
			}
			if operation == "replace" && !sent {
				t.Errorf("%s: replacing the guests sent no list", name)
			}
		}
	}
}

// An update sends what it changes, and neither Start nor End unless it sets them.
func TestGoogleCalendarUpdateSendsOnlyWhatChanges(t *testing.T) {
	fake := newFakeCalendar(t)
	fake.on("PATCH "+shopEvents+"/rapat", echoEvent("rapat"))
	if _, err := runCalendar(t, fake, "Asia/Jakarta", map[string]any{
		"operation": "update", "calendar": "toko@example.test", "eventId": "rapat", "updateFields": map[string]any{"summary": "Rapat stok"},
	}); err != nil {
		t.Fatal(err)
	}
	if got := fake.recorded()[0].Body; !reflect.DeepEqual(got, map[string]any{"summary": "Rapat stok"}) {
		t.Errorf("sent %v, want the title alone", got)
	}
}

// pathsOf answers every request with answer and notes its path as it was sent.
func pathsOf(t *testing.T, answer string) (*httptest.Server, *[]string) {
	t.Helper()
	paths := &[]string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*paths = append(*paths, r.Method+" "+r.URL.EscapedPath())
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(server.Close)
	return server, paths
}

// An ID is one part of the address whatever it holds. A holiday calendar's has a
// #, and one copied from a calendar's link has %40 for its @.
func TestGoogleCalendarTakesACalendarIDHoweverItIsWritten(t *testing.T) {
	server, paths := pathsOf(t, `{"id":"x","calendars":{}}`)
	fake := &fakeGoogle{t: t, server: server}
	t.Cleanup(nodes.SetGoogleWorkspaceAPIRootsForTest(server.URL+"/calendar/v3", ""))
	for id, want := range map[string]string{
		"id.indonesian#holiday@group.v.calendar.google.com":     "id.indonesian%23holiday@group.v.calendar.google.com",
		"toko%40example.test":                                   "toko@example.test",
		"id.indonesian%23holiday%40group.v.calendar.google.com": "id.indonesian%23holiday@group.v.calendar.google.com",
		"jadwal/stok?x=1@example.test":                          "jadwal%2Fstok%3Fx=1@example.test",
		"stok%2Fjadwal@example.test":                            "stok%252Fjadwal@example.test",
		"primary":                                               "primary",
	} {
		*paths = nil
		for _, calendar := range []any{id, map[string]any{"__rl": true, "mode": "list", "value": id}} {
			if _, err := runCalendar(t, fake, "", map[string]any{"operation": "delete", "calendar": calendar, "eventId": "a/b"}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := pollCalendarAt(fake, map[string]any{"calendarId": id, "triggerOn": "eventCreated"}, "", time.Now()); err != nil {
			t.Fatal(err)
		}
		event := "DELETE /calendar/v3/calendars/" + want + "/events/a%2Fb"
		if all := []string{event, event, "GET /calendar/v3/calendars/" + want + "/events"}; !slices.Equal(*paths, all) {
			t.Errorf("%s: called %v\nwant %v", id, *paths, all)
		}
	}
}

func TestGoogleCalendarAvailabilityNamesTheCalendarItself(t *testing.T) {
	fake := newFakeCalendar(t)
	fake.on("POST /calendar/v3/freeBusy", func(fakeGoogleCall) (int, any) {
		return http.StatusOK, map[string]any{"calendars": map[string]any{"toko@example.test": map[string]any{"busy": []any{}}}}
	})
	items, err := runCalendar(t, fake, "Asia/Jakarta", map[string]any{
		"resource": "calendar", "operation": "availability", "calendar": "toko%40example.test", "timeMin": "2026-07-01T00:00:00Z", "timeMax": "2026-07-02T00:00:00Z",
	})
	if err != nil || items[0].JSON["available"] != true {
		t.Fatalf("items = %v, %v", items, err)
	}
	want := map[string]any{"timeZone": "Asia/Jakarta", "timeMin": "2026-07-01T00:00:00Z", "timeMax": "2026-07-02T00:00:00Z",
		"items": []any{map[string]any{"id": "toko@example.test"}}}
	if got := fake.recorded()[0].Body; !reflect.DeepEqual(got, want) {
		t.Errorf("asked with %v, want %v", got, want)
	}
}

// pollCalendarAt polls the trigger once and answers the events' IDs.
func pollCalendarAt(fake *fakeGoogle, parameters map[string]any, cursor string, now time.Time) (calendarTick, error) {
	items, next, err := nodes.NewGoogleCalendarPoller(fake.policy()).Poll(context.Background(), poller.Claim{
		Cursor: repository.PollCursor{Cursor: cursor},
		Node: workflow.Node{
			ID: "trigger", Name: "Calendar Trigger", Type: nodes.GoogleCalendarTriggerNodeType, TypeVersion: workflow.V(1),
			Parameters: parameters, Credentials: map[string]string{nodes.GoogleCalendarCredentialType: "cred"},
		},
		Request: fake.request(nodes.GoogleCalendarCredentialType, ""), Now: now,
	})
	return calendarTick{cursor: next, ids: idsOf(items)}, err
}

type calendarTick struct {
	ids    []string
	cursor string
}

// One tick after another: what each event the trigger watches answers with, and
// what it leaves alone.
func TestGoogleCalendarTriggerPicksWhatItWatches(t *testing.T) {
	start := time.Date(2026, 9, 29, 3, 0, 0, 0, time.UTC)
	stamp := func(minutes int) string { return start.Add(time.Duration(minutes) * time.Minute).Format(time.RFC3339) }
	event := func(id string, fields map[string]any) map[string]any {
		fields["id"] = id
		return fields
	}
	for name, test := range map[string]struct {
		parameters map[string]any
		events     []any
		query      map[string]string
		want       []string
	}{
		"created": {map[string]any{"triggerOn": "eventCreated", "options": map[string]any{"matchTerm": "stok"}}, []any{
			event("new", map[string]any{"created": stamp(10), "updated": stamp(10)}),
			event("edited", map[string]any{"created": stamp(-90), "updated": stamp(12)}),
			event("undated", map[string]any{"summary": "stok"}),
			event("unreadable", map[string]any{"created": "besok", "updated": "besok"}),
		}, map[string]string{"q": "stok", "orderBy": "updated", "showDeleted": ""}, []string{"new"}},
		"updated": {map[string]any{"triggerOn": "eventUpdated"}, []any{
			event("new", map[string]any{"created": stamp(10), "updated": stamp(10)}),
			event("edited", map[string]any{"created": stamp(-90), "updated": stamp(12)}),
		}, map[string]string{"orderBy": "updated", "q": ""}, []string{"edited"}},
		"cancelled": {map[string]any{"triggerOn": "eventCancelled"}, []any{
			event("kept", map[string]any{"status": "confirmed", "created": stamp(-90), "updated": stamp(12)}),
			event("gone", map[string]any{"status": "cancelled", "created": stamp(-90), "updated": stamp(12)}),
		}, map[string]string{"showDeleted": "true"}, []string{"gone"}},
		"started": {map[string]any{"triggerOn": "eventStarted"}, []any{
			event("begun", map[string]any{"start": map[string]any{"dateTime": stamp(20)}, "end": map[string]any{"dateTime": stamp(120)}}),
			event("later", map[string]any{"start": map[string]any{"dateTime": stamp(70)}, "end": map[string]any{"dateTime": stamp(120)}}),
			event("undated", map[string]any{}),
		}, map[string]string{"singleEvents": "true", "orderBy": "startTime"}, []string{"begun"}},
		"ended": {map[string]any{"triggerOn": "eventEnded"}, []any{
			event("over", map[string]any{"start": map[string]any{"dateTime": stamp(-60)}, "end": map[string]any{"dateTime": stamp(20)}}),
			event("going on", map[string]any{"start": map[string]any{"dateTime": stamp(-60)}, "end": map[string]any{"dateTime": stamp(90)}}),
			// The day after the last one: midnight in Jakarta is 17:00 UTC.
			event("yesterday", map[string]any{"start": map[string]any{"date": "2026-09-28"}, "end": map[string]any{"date": "2026-09-29"}}),
		}, map[string]string{"singleEvents": "true"}, []string{"over"}},
		"nothing": {map[string]any{"triggerOn": "eventCreated"}, nil, nil, []string{}},
	} {
		t.Run(name, func(t *testing.T) {
			fake := newFakeCalendar(t)
			test.parameters["calendarId"] = "toko@example.test"
			var events []any
			fake.on("GET "+shopEvents, func(fakeGoogleCall) (int, any) {
				return http.StatusOK, map[string]any{"timeZone": "Asia/Jakarta", "items": events}
			})
			first, err := pollCalendarAt(fake, test.parameters, "", start)
			if err != nil || len(first.ids) != 0 {
				t.Fatalf("the first look gave %v, %v", first.ids, err)
			}
			events = test.events
			second, err := pollCalendarAt(fake, test.parameters, first.cursor, start.Add(time.Hour))
			if err != nil || !slices.Equal(second.ids, test.want) {
				t.Errorf("started with %v, %v, want %v", second.ids, err, test.want)
			}
			calls := fake.recorded()
			for key, want := range test.query {
				if got := calls[len(calls)-1].Query.Get(key); got != want {
					t.Errorf("%s = %q, want %q", key, got, want)
				}
			}
			again, err := pollCalendarAt(fake, test.parameters, second.cursor, start.Add(61*time.Minute))
			if err != nil || len(again.ids) != 0 {
				t.Errorf("the next look gave %v again, %v", again.ids, err)
			}
		})
	}
}

// A look that Google refuses leaves the trigger where it was, so the next one
// still finds what happened in between.
func TestGoogleCalendarTriggerKeepsItsPlaceWhenARefusalComes(t *testing.T) {
	fake := newFakeCalendar(t)
	now := time.Date(2026, 9, 29, 3, 0, 0, 0, time.UTC)
	status := http.StatusOK
	fake.on("GET "+shopEvents, func(fakeGoogleCall) (int, any) {
		if status != http.StatusOK {
			return status, map[string]any{"error": map[string]any{"code": status, "message": "Not Found"}}
		}
		return status, map[string]any{"items": []any{map[string]any{"id": "pesanan", "created": now.Add(time.Minute).Format(time.RFC3339)}}}
	})
	parameters := map[string]any{"calendarId": "toko@example.test", "triggerOn": "eventCreated"}
	first, err := pollCalendarAt(fake, parameters, "", now)
	if err != nil {
		t.Fatal(err)
	}
	status = http.StatusNotFound
	refused, err := pollCalendarAt(fake, parameters, first.cursor, now.Add(5*time.Minute))
	if err == nil || !strings.Contains(err.Error(), "Not Found") || refused.cursor != first.cursor || len(refused.ids) != 0 {
		t.Fatalf("a refusal gave %v, %v, cursor moved: %v", refused.ids, err, refused.cursor != first.cursor)
	}
	status = http.StatusOK
	if after, err := pollCalendarAt(fake, parameters, refused.cursor, now.Add(10*time.Minute)); err != nil || !slices.Equal(after.ids, []string{"pesanan"}) {
		t.Errorf("the look after gave %v, %v", after.ids, err)
	}
}
