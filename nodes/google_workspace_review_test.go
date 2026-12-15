package nodes_test

// Review fixes for the Google Calendar trigger, the Calendar node and the Docs
// node (FEAT-2m24nh): behaviour n8n templates rely on and edge cases of the
// trigger's window and memory.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/poller"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func calendarBaseline(event string, since time.Time) string {
	encoded, _ := json.Marshal(map[string]any{"v": 1, "cal": "primary", "on": event, "since": since.Format(time.RFC3339Nano)})
	return string(encoded)
}

type decodedCalendarCursor struct {
	Since string   `json:"since"`
	Seen  []string `json:"seen"`
}

func decodeCalendarCursor(t *testing.T, cursor string) decodedCalendarCursor {
	t.Helper()
	var decoded decodedCalendarCursor
	if err := json.Unmarshal([]byte(cursor), &decoded); err != nil {
		t.Fatalf("cursor %q: %v", cursor, err)
	}
	return decoded
}

func TestGoogleCalendarTriggerReadsASeriesOnceForChangesAndExpandsItForStarts(t *testing.T) {
	fake := newFakeCalendar(t)
	var singleEvents []string
	fake.on("GET /calendar/v3/calendars/primary/events", func(call fakeGoogleCall) (int, any) {
		singleEvents = append(singleEvents, call.Query.Get("orderBy")+"="+call.Query.Get("singleEvents"))
		return http.StatusOK, map[string]any{"items": []any{}}
	})
	start := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	for _, event := range []string{"eventCreated", "eventUpdated", "eventCancelled", "eventStarted", "eventEnded"} {
		pollCalendar(t, fake, map[string]any{"calendarId": "primary", "triggerOn": event}, calendarBaseline(event, start), start.Add(time.Minute))
	}
	// A new weekly meeting is one created event, not one per occurrence:
	// only started and ended expand series, as n8n reads them.
	want := []string{"updated=", "updated=", "updated=", "startTime=true", "startTime=true"}
	if fmt.Sprint(singleEvents) != fmt.Sprint(want) {
		t.Errorf("orderBy=singleEvents per event = %v, want %v", singleEvents, want)
	}
}

func TestGoogleCalendarTriggerReportsAnEditMadeSoonAfterCreation(t *testing.T) {
	fake := newFakeCalendar(t)
	fake.on("GET /calendar/v3/calendars/primary/events", func(call fakeGoogleCall) (int, any) {
		return http.StatusOK, map[string]any{"items": []any{
			// Made and edited within the same window: n8n reports the edit.
			map[string]any{"id": "quick", "created": "2026-12-15T10:00:10Z", "updated": "2026-12-15T10:00:40Z"},
			// Google stamps a new event's update a moment after its creation,
			// inside the same second: that is the creation only.
			map[string]any{"id": "new", "created": "2026-12-15T10:00:20.100Z", "updated": "2026-12-15T10:00:20.900Z"},
			// An update stamped before the window is not this tick's change.
			map[string]any{"id": "stale", "created": "2026-12-01T00:00:00Z", "updated": "2026-12-15T09:58:00Z"},
		}}
	})
	start := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	items, _ := pollCalendar(t, fake, map[string]any{"calendarId": "primary", "triggerOn": "eventUpdated"}, calendarBaseline("eventUpdated", start), start.Add(time.Minute))
	if got := idsOf(items); fmt.Sprint(got) != "[quick]" {
		t.Errorf("updated = %v, want [quick]", got)
	}
}

func TestGoogleCalendarTriggerReadsAnAllDayEventInTheCalendarsZone(t *testing.T) {
	fake := newFakeCalendar(t)
	fake.on("GET /calendar/v3/calendars/primary/events", func(call fakeGoogleCall) (int, any) {
		return http.StatusOK, map[string]any{"timeZone": "Asia/Jakarta", "items": []any{
			// The 16th begins at 17:00 UTC on the 15th in Jakarta, and the
			// one-day event ends when the 17th begins there.
			map[string]any{"id": "holiday", "start": map[string]any{"date": "2026-12-16"}, "end": map[string]any{"date": "2026-12-17"}},
		}}
	})
	cases := []struct {
		event string
		at    time.Time
	}{
		{"eventStarted", time.Date(2026, 12, 15, 17, 0, 0, 0, time.UTC)},
		{"eventEnded", time.Date(2026, 12, 16, 17, 0, 0, 0, time.UTC)},
	}
	for _, c := range cases {
		parameters := map[string]any{"calendarId": "primary", "triggerOn": c.event}
		items, _ := pollCalendar(t, fake, parameters, calendarBaseline(c.event, c.at.Add(-30*time.Second)), c.at.Add(30*time.Second))
		if got := idsOf(items); fmt.Sprint(got) != "[holiday]" {
			t.Errorf("%s around %s = %v, want the all-day event at midnight in Jakarta", c.event, c.at, got)
		}
		// Midnight UTC, the workflow's zone, is not when it starts or ends.
		utcMidnight := time.Date(c.at.Year(), c.at.Month(), c.at.Day()+1, 0, 0, 0, 0, time.UTC)
		items, _ = pollCalendar(t, fake, parameters, calendarBaseline(c.event, utcMidnight.Add(-30*time.Second)), utcMidnight.Add(30*time.Second))
		if len(items) != 0 {
			t.Errorf("%s around UTC midnight = %v, want nothing", c.event, idsOf(items))
		}
	}
}

func TestGoogleCalendarTriggerForgetsWhatTheNextReadCannotReturn(t *testing.T) {
	fake := newFakeCalendar(t)
	events := []any{}
	fake.on("GET /calendar/v3/calendars/primary/events", func(call fakeGoogleCall) (int, any) {
		return http.StatusOK, map[string]any{"items": events}
	})
	parameters := map[string]any{"calendarId": "primary", "triggerOn": "eventCreated"}
	start := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	for index := 0; index < 3; index++ {
		stamp := start.Add(50 * time.Second).Format(time.RFC3339)
		events = append(events, map[string]any{"id": fmt.Sprintf("e%d", index), "created": stamp, "updated": stamp})
	}
	items, cursor := pollCalendar(t, fake, parameters, calendarBaseline("eventCreated", start), start.Add(time.Minute))
	if len(items) != 3 || len(decodeCalendarCursor(t, cursor).Seen) != 3 {
		t.Fatalf("first tick = %v, seen = %v", idsOf(items), decodeCalendarCursor(t, cursor).Seen)
	}
	// Still inside the overlap: remembered, not reported again.
	items, cursor = pollCalendar(t, fake, parameters, cursor, start.Add(90*time.Second))
	if len(items) != 0 || len(decodeCalendarCursor(t, cursor).Seen) != 3 {
		t.Fatalf("second tick = %v, seen = %v", idsOf(items), decodeCalendarCursor(t, cursor).Seen)
	}
	// Two minutes on, the next read starts after them: they are forgotten,
	// so the cursor does not grow with every event the calendar ever had.
	events = []any{}
	_, cursor = pollCalendar(t, fake, parameters, cursor, start.Add(4*time.Minute))
	if seen := decodeCalendarCursor(t, cursor).Seen; len(seen) != 0 {
		t.Errorf("seen = %v, want it emptied once the window moved past", seen)
	}

	// A burst inside one window is capped.
	events = []any{}
	for index := 0; index < 700; index++ {
		stamp := start.Add(10*time.Minute + time.Duration(index)*time.Millisecond).Format(time.RFC3339Nano)
		events = append(events, map[string]any{"id": fmt.Sprintf("b%d", index), "created": stamp, "updated": stamp})
	}
	items, cursor = pollCalendar(t, fake, parameters, calendarBaseline("eventCreated", start.Add(10*time.Minute-time.Second)), start.Add(11*time.Minute))
	if len(items) != 700 || len(decodeCalendarCursor(t, cursor).Seen) != 500 {
		t.Errorf("burst: emitted %d, kept %d seen, want 700 and the cap of 500", len(items), len(decodeCalendarCursor(t, cursor).Seen))
	}
}

func TestGoogleCalendarTriggerStartsANewBaselineWhenGoogleNoLongerKeepsTheWindow(t *testing.T) {
	fake := newFakeCalendar(t)
	fake.on("GET /calendar/v3/calendars/primary/events", func(call fakeGoogleCall) (int, any) {
		return http.StatusGone, map[string]any{"error": map[string]any{"code": 410, "message": "The requested minimum modification time lies too far in the past."}}
	})
	start := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	now := start.Add(60 * 24 * time.Hour)
	items, cursor := pollCalendar(t, fake, map[string]any{"calendarId": "primary", "triggerOn": "eventCreated"}, calendarBaseline("eventCreated", start), now)
	if len(items) != 0 {
		t.Fatalf("items = %v", idsOf(items))
	}
	if since := decodeCalendarCursor(t, cursor).Since; since != now.Format(time.RFC3339Nano) {
		t.Errorf("since = %q, want a new baseline at %s", since, now.Format(time.RFC3339Nano))
	}
}

func TestGoogleCalendarTriggerAndNodeRefuseADotSegmentID(t *testing.T) {
	fake := newFakeCalendar(t)
	handler := nodes.NewGoogleCalendarPoller(fake.policy())
	_, _, err := handler.Poll(context.Background(), poller.Claim{
		Cursor: repository.PollCursor{Cursor: calendarBaseline("eventCreated", time.Now())},
		Node: workflow.Node{
			ID: "trigger", Name: "Calendar Trigger", Type: nodes.GoogleCalendarTriggerNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{"calendarId": "..", "triggerOn": "eventCreated"},
		},
		Request: fake.request(nodes.GoogleCalendarCredentialType, ""),
		Now:     time.Now(),
	})
	if err == nil || !strings.Contains(err.Error(), "not a calendar ID") {
		t.Errorf("trigger error = %v", err)
	}
	// DELETE /calendars/team/events/.. would be DELETE /calendars/team.
	for _, parameters := range []map[string]any{
		{"operation": "delete", "calendar": "team@example.test", "eventId": ".."},
		{"operation": "get", "calendar": "team@example.test", "eventId": " . "},
		{"operation": "getAll", "calendar": ".."},
	} {
		if _, err := runCalendar(t, fake, "", parameters); err == nil || !strings.Contains(err.Error(), "is not a") {
			t.Errorf("%v: error = %v", parameters, err)
		}
	}
	if calls := fake.recorded(); len(calls) != 0 {
		t.Errorf("calls = %#v, want nothing sent", calls)
	}
}

func TestGoogleCalendarReadsN8nsRepeatAndShowMeAsKeys(t *testing.T) {
	fake := newFakeCalendar(t)
	fake.on("POST /calendar/v3/calendars/primary/events", echoEvent("evt"))
	fake.on("PATCH /calendar/v3/calendars/primary/events/evt", echoEvent("evt"))

	if _, err := runCalendar(t, fake, "", map[string]any{
		"operation": "create", "calendar": "primary", "start": "2026-12-24T09:00:00", "end": "2026-12-24T10:00:00",
		"additionalFields": map[string]any{"repeatFrecuency": "Daily", "repeatUntil": "2027-01-10T00:00:00Z", "showMeAs": "transparent"},
	}); err != nil {
		t.Fatalf("create: %v", err)
	}
	body := fake.recorded()[0].Body
	if recurrence := body["recurrence"].([]any); recurrence[0] != "RRULE:FREQ=DAILY;UNTIL=20270110T000000Z" {
		t.Errorf("recurrence = %#v", recurrence)
	}
	if body["transparency"] != "transparent" {
		t.Errorf("transparency = %#v", body["transparency"])
	}

	// Update: an all-day change with End as written; End on Start is one day.
	if _, err := runCalendar(t, fake, "Asia/Jakarta", map[string]any{
		"operation": "update", "calendar": "primary", "eventId": "evt",
		"updateFields": map[string]any{"allday": "yes", "start": "2026-12-24", "end": "2026-12-24", "showMeAs": "opaque"},
	}); err != nil {
		t.Fatalf("update: %v", err)
	}
	body = fake.recorded()[1].Body
	if body["start"].(map[string]any)["date"] != "2026-12-24" || body["end"].(map[string]any)["date"] != "2026-12-25" || body["transparency"] != "opaque" {
		t.Errorf("update body = %#v", body)
	}

	_, err := runCalendar(t, fake, "", map[string]any{
		"operation": "create", "calendar": "primary", "start": "2026-12-24T09:00:00", "end": "2026-12-24T10:00:00",
		"additionalFields": map[string]any{"showMeAs": "maybe"},
	})
	if err == nil || !strings.Contains(err.Error(), "show me as") {
		t.Errorf("an unknown Show Me As gave %v", err)
	}
}

func TestGoogleCalendarGetManyResolvesN8nsDefaultWindow(t *testing.T) {
	fake := newFakeCalendar(t)
	fake.on("GET /calendar/v3/calendars/primary/events", func(call fakeGoogleCall) (int, any) {
		return http.StatusOK, map[string]any{"items": []any{}}
	})
	before := time.Now()
	// What the importer writes for an n8n 1.3 Get Many left at its defaults.
	if _, err := runCalendar(t, fake, "Asia/Jakarta", map[string]any{
		"operation": "getAll", "calendar": "primary",
		"timeMin": "={{ $now }}", "timeMax": "={{ $now.plus({ week: 1 }) }}",
		"options": map[string]any{"recurringEventHandling": "expand"},
	}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	query := fake.recorded()[0].Query
	timeMin, err := time.Parse(time.RFC3339, query.Get("timeMin"))
	if err != nil {
		t.Fatalf("timeMin = %q: %v", query.Get("timeMin"), err)
	}
	timeMax, err := time.Parse(time.RFC3339, query.Get("timeMax"))
	if err != nil {
		t.Fatalf("timeMax = %q: %v", query.Get("timeMax"), err)
	}
	if timeMin.Before(before.Add(-2*time.Second)) || timeMin.After(time.Now().Add(time.Second)) {
		t.Errorf("timeMin = %s, want now", timeMin)
	}
	if gap := timeMax.Sub(timeMin); gap < 7*24*time.Hour-2*time.Second || gap > 7*24*time.Hour+2*time.Second {
		t.Errorf("timeMax - timeMin = %s, want a week", gap)
	}
	if query.Get("singleEvents") != "true" {
		t.Errorf("singleEvents = %q, want series expanded", query.Get("singleEvents"))
	}
}

func TestGoogleDocsUpdateReadsAnEntryLeftAtN8nsDefaults(t *testing.T) {
	fake := newFakeDocs(t)
	fake.on("POST /v1/documents/doc1:batchUpdate", func(call fakeGoogleCall) (int, any) {
		return http.StatusOK, map[string]any{"documentId": "doc1", "replies": []any{map[string]any{}}}
	})
	if _, err := runDocs(t, fake, map[string]any{
		"operation": "update", "documentURL": "doc1",
		"actionsUi": map[string]any{"actionFields": []any{
			// Object is text and Index is 1 when an export leaves them out.
			map[string]any{"action": "insert", "text": "Hello", "locationChoice": "location"},
			// A segment ID left over beside Body is not sent.
			map[string]any{"action": "insert", "object": "text", "text": "x", "insertSegment": "body", "segmentId": "kix.header"},
			// A header's text starts at index 0.
			map[string]any{"action": "insert", "object": "pageBreak", "insertSegment": "header", "segmentId": "kix.h1", "locationChoice": "location", "index": 0.0},
		}},
	}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	requests := fake.recorded()[0].Body["requests"].([]any)
	first := requests[0].(map[string]any)["insertText"].(map[string]any)
	if first["text"] != "Hello" || first["location"].(map[string]any)["index"] != 1.0 {
		t.Errorf("first = %#v", first)
	}
	second := requests[1].(map[string]any)["insertText"].(map[string]any)
	if second["endOfSegmentLocation"].(map[string]any)["segmentId"] != "" {
		t.Errorf("second = %#v, want the body", second)
	}
	third := requests[2].(map[string]any)["insertPageBreak"].(map[string]any)["location"].(map[string]any)
	if third["segmentId"] != "kix.h1" || third["index"] != 0.0 {
		t.Errorf("third = %#v", third)
	}

	// Index 0 in the body is still refused before any call.
	before := len(fake.recorded())
	_, err := runDocs(t, fake, map[string]any{
		"operation": "update", "documentURL": "doc1",
		"actionsUi": map[string]any{"actionFields": []any{map[string]any{"action": "insert", "text": "x", "locationChoice": "location", "index": 0.0}}},
	})
	if err == nil || !strings.Contains(err.Error(), "starts at 1") || len(fake.recorded()) != before {
		t.Errorf("body index 0 gave %v", err)
	}
}

func TestGoogleDocsUpdateAnswersN8nsSimplifiedReply(t *testing.T) {
	fake := newFakeDocs(t)
	fake.on("POST /v1/documents/doc1:batchUpdate", func(call fakeGoogleCall) (int, any) {
		return http.StatusOK, map[string]any{"documentId": "doc1", "replies": []any{
			map[string]any{"replaceAllText": map[string]any{"occurrencesChanged": 3.0}},
		}}
	})
	parameters := map[string]any{
		"operation": "update", "documentURL": "doc1",
		"actionsUi": map[string]any{"actionFields": []any{map[string]any{"action": "replaceAll", "object": "text", "text": "{{name}}", "replaceText": "Ada"}}},
	}
	items, err := runDocs(t, fake, parameters)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if items[0].JSON["occurrencesChanged"] != 3.0 || items[0].JSON["documentId"] != "doc1" {
		t.Errorf("simplified = %#v, want n8n's unwrapped first reply with the document ID", items[0].JSON)
	}
	parameters["simple"] = false
	items, _ = runDocs(t, fake, parameters)
	if items[0].JSON["replies"] == nil || items[0].JSON["documentId"] != "doc1" {
		t.Errorf("raw = %#v", items[0].JSON)
	}
}

func TestGoogleDocsCreateAnswersTheIDAndNameN8nTemplatesRead(t *testing.T) {
	fake := newFakeDocs(t)
	fake.on("POST /v1/documents", func(call fakeGoogleCall) (int, any) {
		return http.StatusOK, map[string]any{"documentId": "doc1", "title": call.Body["title"]}
	})
	items, err := runDocs(t, fake, map[string]any{"operation": "create", "title": "Minutes"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if items[0].JSON["id"] != "doc1" || items[0].JSON["name"] != "Minutes" || items[0].JSON["documentId"] != "doc1" {
		t.Errorf("created = %#v, want id and name beside documentId and title", items[0].JSON)
	}

	fake.on("POST /drive/v3/files", func(fakeGoogleCall) (int, any) {
		return http.StatusNotFound, map[string]any{"error": map[string]any{"code": 404, "message": "File not found: folder9."}}
	})
	_, err = runDocs(t, fake, map[string]any{"operation": "create", "title": "Minutes", "folderId": "folder9"})
	var refusal *nodes.GoogleAPIError
	if !errors.As(err, &refusal) || refusal.Status != http.StatusNotFound || !strings.Contains(err.Error(), "drive.file") {
		t.Errorf("a folder the credential cannot see gave %v", err)
	}
}
