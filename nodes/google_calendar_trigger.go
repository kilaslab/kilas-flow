package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/poller"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Trigger events, using n8n's value strings.
const (
	CalendarEventCreated   = "eventCreated"
	CalendarEventUpdated   = "eventUpdated"
	CalendarEventCancelled = "eventCancelled"
	CalendarEventStarted   = "eventStarted"
	CalendarEventEnded     = "eventEnded"
)

const (
	// calendarTriggerOverlap is how far before the last tick each read starts,
	// so an event Google stamps a moment late is still seen. The cursor's seen
	// list keeps an event in the overlap from firing twice.
	calendarTriggerOverlap = time.Minute
	// calendarTriggerSeenCap bounds the seen list the cursor keeps. Entries
	// leave it as soon as the next read can no longer return them (see
	// pruneCalendarSeen); the cap is only a backstop for a burst of changes
	// inside one overlap window.
	calendarTriggerSeenCap = 500
	// calendarTriggerMaxPages bounds the pages of calendarPageSize events one
	// tick reads. Fewer and larger ones would pass the limit on an answer's size
	// in a calendar with long descriptions.
	calendarTriggerMaxPages = 200
)

// calendarRecentReads are how far back a tick asks for changes once Google has
// refused the moment it wanted, furthest first. How long Google keeps them is
// not documented: users report weeks, and hours for some calendars.
var calendarRecentReads = []time.Duration{14 * 24 * time.Hour, 24 * time.Hour, 6 * time.Hour, time.Hour}

// GoogleCalendarTriggerExecutor emits the polled event on a run, the way the
// other poll triggers do.
type GoogleCalendarTriggerExecutor struct{}

func (GoogleCalendarTriggerExecutor) Execute(_ context.Context, _ workflow.IRNode, _ workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	item := request.Input
	if item.JSON == nil {
		item.JSON = map[string]any{}
	}
	return workflow.NodeOutput{{item}}, nil
}

// GoogleCalendarPoller finds the events that changed, started or ended since
// the last tick.
//
// Created, updated and cancelled read events.list by update time (with
// deleted events shown for cancelled), with a recurring series as one entry
// the way n8n reads it: expanding it would report every occurrence of a new
// weekly meeting as a created event. Started and ended read the occurrences
// around the window and keep those whose start or end fell inside it; an
// all-day event starts at midnight in the calendar's own time zone.
type GoogleCalendarPoller struct {
	google *GoogleClient
}

// NewGoogleCalendarPoller builds the trigger's poll handler.
func NewGoogleCalendarPoller(policy safehttp.Policy) *GoogleCalendarPoller {
	return &GoogleCalendarPoller{google: newGooglePollClient(policy)}
}

// calendarPollCursor is what one tick leaves for the next.
type calendarPollCursor struct {
	Version int `json:"v"`
	// Calendar, Event and Match say what was watched: pointing the trigger at
	// another calendar or event starts a new baseline instead of reporting
	// everything as new.
	Calendar string `json:"cal"`
	Event    string `json:"on"`
	Match    string `json:"q,omitempty"`
	// Since is the moment the last tick read up to.
	Since string `json:"since"`
	// Seen holds the changes already emitted that the next read can still
	// return, each as kind:id@moment.
	Seen []string `json:"seen,omitempty"`
}

func (handler *GoogleCalendarPoller) Poll(ctx context.Context, claim poller.Claim) ([]workflow.Item, string, error) {
	items, next, err := handler.poll(ctx, claim)
	if err != nil {
		return nil, claim.Cursor.Cursor, err
	}
	return items, next, nil
}

func (handler *GoogleCalendarPoller) poll(ctx context.Context, claim poller.Claim) ([]workflow.Item, string, error) {
	ir := irFromNode(claim.Node)
	parameters := claim.Node.Parameters
	calendarID := locatorValue(parameters["calendarId"])
	if calendarID == "" {
		calendarID = locatorValue(parameters["calendar"])
	}
	if calendarID == "" {
		return nil, "", fmt.Errorf("node %q: the calendar to watch is required", ir.Name)
	}
	if err := checkGooglePathID("calendar ID", calendarID); err != nil {
		return nil, "", fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if err := handler.google.refusePrimaryCalendar(ctx, claim.Request, ir, calendarID); err != nil {
		return nil, "", err
	}
	event := strings.TrimSpace(textValue(parameters["triggerOn"], CalendarEventCreated))
	switch event {
	case CalendarEventCreated, CalendarEventUpdated, CalendarEventCancelled, CalendarEventStarted, CalendarEventEnded:
	default:
		return nil, "", fmt.Errorf("node %q: the Google Calendar Trigger does not watch %q", ir.Name, event)
	}
	match := strings.TrimSpace(textValue(mapValue(parameters["options"])["matchTerm"], ""))
	now := claim.Now.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}

	var previous calendarPollCursor
	hasBaseline := false
	if strings.TrimSpace(claim.Cursor.Cursor) != "" {
		if json.Unmarshal([]byte(claim.Cursor.Cursor), &previous) == nil && previous.Version == 1 &&
			previous.Calendar == calendarID && previous.Event == event && previous.Match == match {
			if _, err := time.Parse(time.RFC3339Nano, previous.Since); err == nil {
				hasBaseline = true
			}
		}
	}
	current := calendarPollCursor{Version: 1, Calendar: calendarID, Event: event, Match: match, Since: now.Format(time.RFC3339Nano)}
	since := now
	if hasBaseline {
		since, _ = time.Parse(time.RFC3339Nano, previous.Since)
	} else {
		previous = calendarPollCursor{}
	}
	from := since.Add(-calendarTriggerOverlap)

	query := url.Values{}
	if match != "" {
		query.Set("q", match)
	}
	switch event {
	case CalendarEventStarted, CalendarEventEnded:
		// timeMin bounds an event's end and timeMax its start.
		query.Set("singleEvents", "true")
		query.Set("timeMin", from.Format(time.RFC3339))
		query.Set("timeMax", now.Add(time.Second).Format(time.RFC3339))
		query.Set("orderBy", "startTime")
	default:
		query.Set("updatedMin", from.Format(time.RFC3339))
		query.Set("orderBy", "updated")
		if event == CalendarEventCancelled {
			query.Set("showDeleted", "true")
		}
	}
	events, calendarZone, err := handler.listEvents(ctx, claim.Request, ir, calendarID, query, nil)
	if query.Has("updatedMin") && calendarChangesGone(err) {
		events, err = handler.readWholeCalendar(ctx, claim.Request, ir, calendarID, query, event, from, now)
	}
	if err != nil && (hasBaseline || ctx.Err() != nil) {
		return nil, "", err
	}
	// Should the first read fail, the trigger still counts from now: the next
	// one says what is wrong.

	// An all-day event's date is a day in the calendar's own zone, which
	// events.list answers with; the workflow's zone is the fallback.
	location, _, _ := workflowLocation("", textValue(claim.Document.Settings["timezone"], ""))
	if zone := strings.TrimSpace(calendarZone); zone != "" {
		if calendarLocation, zoneErr := time.LoadLocation(zone); zoneErr == nil {
			location = calendarLocation
		}
	}
	seen := map[string]bool{}
	for _, key := range previous.Seen {
		seen[key] = true
	}
	emitted := make([]string, 0)
	items := make([]workflow.Item, 0)
	for _, candidate := range events {
		key, fires := calendarTriggerFires(event, candidate, from, now, location)
		if !fires || seen[key] {
			continue
		}
		seen[key] = true
		emitted = append(emitted, key)
		if event == CalendarEventCancelled && calendarSeenUndated(previous.Seen, candidate) {
			continue
		}
		items = append(items, workflow.Item{JSON: candidate})
	}
	current.Seen = pruneCalendarSeen(append(append([]string{}, previous.Seen...), emitted...), now.Add(-calendarTriggerOverlap))
	if !hasBaseline {
		// The first tick only notes what the next one reads again: nothing that
		// happened before the trigger was switched on starts the workflow.
		items = nil
	}
	encoded, err := json.Marshal(current)
	return items, string(encoded), err
}

// calendarChangesGone is true for Google's 410: updatedMin lies further back
// than it keeps changes for, which is where a trigger that polls once a month
// always asks from.
func calendarChangesGone(err error) bool {
	var refusal *GoogleAPIError
	return errors.As(err, &refusal) && refusal.Status == http.StatusGone
}

// readWholeCalendar finds the changes since from without asking Google to look
// back that far: it reads every event and keeps those whose own created or
// updated time says so.
//
// One cancelled occurrence of a series carries no such time. Those come from a
// second read, of the changes Google does still keep, so one cancelled before
// that is not reported.
func (handler *GoogleCalendarPoller) readWholeCalendar(ctx context.Context, request engine.Request, ir workflow.IRNode, calendarID string, query url.Values, event string, from, now time.Time) ([]map[string]any, error) {
	query.Del("updatedMin")
	events, _, err := handler.listEvents(ctx, request, ir, calendarID, query, func(candidate map[string]any) bool {
		_, fires := calendarTriggerFires(event, candidate, from, now, time.UTC)
		return fires && textValue(candidate["updated"], "") != ""
	})
	if err != nil || event != CalendarEventCancelled {
		return events, err
	}
	for _, back := range calendarRecentReads {
		since := now.Add(-back)
		if !since.After(from) {
			continue
		}
		query.Set("updatedMin", since.Format(time.RFC3339))
		recent, _, err := handler.listEvents(ctx, request, ir, calendarID, query, func(candidate map[string]any) bool {
			return textValue(candidate["updated"], "") == ""
		})
		if calendarChangesGone(err) {
			continue
		}
		return append(events, recent...), err
	}
	return events, nil
}

// calendarSeenUndated is true for a cancelled occurrence without an update time
// that the last tick has met too. Its key holds the moment of the tick, so each
// one gives it another, and the newest keeps it known for as long as a read
// still returns it.
func calendarSeenUndated(seen []string, candidate map[string]any) bool {
	prefix := "x:" + textValue(candidate["id"], "") + "@"
	return textValue(candidate["updated"], "") == "" && slices.ContainsFunc(seen, func(key string) bool {
		return strings.HasPrefix(key, prefix)
	})
}

// pruneCalendarSeen keeps the seen entries the next tick can still meet: that
// tick only reports a change whose moment is after its own window start,
// nextFrom, so an entry at or before it can go. The newest entries are kept
// when more than the cap remain.
func pruneCalendarSeen(keys []string, nextFrom time.Time) []string {
	kept := make([]string, 0, len(keys))
	for _, key := range keys {
		at := strings.LastIndex(key, "@")
		if at < 0 {
			continue
		}
		moment, err := time.Parse(time.RFC3339Nano, key[at+1:])
		if err != nil || !moment.After(nextFrom) {
			continue
		}
		kept = append(kept, key)
	}
	if len(kept) > calendarTriggerSeenCap {
		kept = kept[len(kept)-calendarTriggerSeenCap:]
	}
	return kept
}

// calendarTriggerFires decides whether an event is one this trigger reports in
// the window (from, now], and the key it is remembered by.
func calendarTriggerFires(event string, candidate map[string]any, from, now time.Time, location *time.Location) (string, bool) {
	id := textValue(candidate["id"], "")
	if id == "" {
		return "", false
	}
	cancelled := textValue(candidate["status"], "") == "cancelled"
	created, createdErr := time.Parse(time.RFC3339Nano, textValue(candidate["created"], ""))
	updated, updatedErr := time.Parse(time.RFC3339Nano, textValue(candidate["updated"], ""))
	inWindow := func(moment time.Time) bool {
		return moment.After(from) && !moment.After(now)
	}
	stamp := func(moment time.Time) string { return "@" + moment.UTC().Format(time.RFC3339Nano) }
	switch event {
	case CalendarEventCreated:
		return "c:" + id + stamp(created), !cancelled && createdErr == nil && inWindow(created)
	case CalendarEventUpdated:
		// n8n's test: a change whose update time is not its creation time,
		// to the second. An event edited moments after it was made is still
		// an update; the creation alone is not.
		if updatedErr != nil || cancelled || !inWindow(updated) {
			return "", false
		}
		if createdErr == nil && created.Truncate(time.Second).Equal(updated.Truncate(time.Second)) {
			return "", false
		}
		return "u:" + id + stamp(updated), true
	case CalendarEventCancelled:
		if !cancelled {
			return "", false
		}
		if updatedErr != nil {
			// A cancelled occurrence of a series may come without an update
			// time; it is only returned while its change is inside the read.
			// calendarSeenUndated knows it again.
			return "x:" + id + stamp(now), true
		}
		return "x:" + id + stamp(updated), inWindow(updated)
	case CalendarEventStarted:
		start, ok := calendarEventMoment(candidate["start"], location)
		return "s:" + id + stamp(start), ok && !cancelled && inWindow(start)
	case CalendarEventEnded:
		end, ok := calendarEventMoment(candidate["end"], location)
		return "e:" + id + stamp(end), ok && !cancelled && inWindow(end)
	}
	return "", false
}

// calendarEventMoment reads an event's start or end: its dateTime, or the
// midnight its all-day date begins at in location, the calendar's zone.
func calendarEventMoment(raw any, location *time.Location) (time.Time, bool) {
	edge := mapValue(raw)
	if text := textValue(edge["dateTime"], ""); text != "" {
		moment, err := time.Parse(time.RFC3339Nano, text)
		return moment, err == nil
	}
	if text := textValue(edge["date"], ""); text != "" {
		moment, err := time.ParseInLocation("2006-01-02", text, location)
		return moment, err == nil
	}
	return time.Time{}, false
}

// listEvents reads every page of events.list and answers the events that keep
// wants, or all of them without one, and the calendar's time zone. More pages
// than calendarTriggerMaxPages is an error: the tick then keeps its cursor and
// the log says why, where a list cut short would lose events without a word.
func (handler *GoogleCalendarPoller) listEvents(ctx context.Context, request engine.Request, ir workflow.IRNode, calendarID string, query url.Values, keep func(map[string]any) bool) ([]map[string]any, string, error) {
	events := make([]map[string]any, 0)
	zone := ""
	pageToken := ""
	for page := 0; page < calendarTriggerMaxPages; page++ {
		pageQuery := url.Values{}
		for key, values := range query {
			pageQuery[key] = values
		}
		pageQuery.Set("maxResults", strconv.Itoa(calendarPageSize))
		if pageToken != "" {
			pageQuery.Set("pageToken", pageToken)
		}
		var answer struct {
			Items         []map[string]any `json:"items"`
			NextPageToken string           `json:"nextPageToken"`
			TimeZone      string           `json:"timeZone"`
		}
		if err := googleCalendarAPI.call(ctx, handler.google, request, ir, "events.list", http.MethodGet, eventsURL(calendarID), pageQuery, nil, &answer); err != nil {
			return nil, "", err
		}
		for _, candidate := range answer.Items {
			if keep == nil || keep(candidate) {
				events = append(events, candidate)
			}
		}
		if zone == "" {
			zone = answer.TimeZone
		}
		if answer.NextPageToken == "" {
			return events, zone, nil
		}
		pageToken = answer.NextPageToken
	}
	return nil, "", fmt.Errorf("node %q: the calendar has more events than one poll reads (%d); poll more often, or activate the workflow anew to start from now",
		ir.Name, calendarTriggerMaxPages*calendarPageSize)
}
