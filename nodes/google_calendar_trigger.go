package nodes

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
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
	// calendarTriggerSeenCap bounds the seen list the cursor keeps.
	calendarTriggerSeenCap = 500
	// calendarTriggerMaxPages bounds the events one tick reads.
	calendarTriggerMaxPages = 20
)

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
// deleted events shown for cancelled); started and ended read the events
// around the window and keep those whose start or end fell inside it.
type GoogleCalendarPoller struct {
	google *GoogleClient
}

// NewGoogleCalendarPoller builds the trigger's poll handler.
func NewGoogleCalendarPoller(policy safehttp.Policy) *GoogleCalendarPoller {
	return &GoogleCalendarPoller{google: NewGoogleClient(policy)}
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
	// Seen holds the changes already emitted inside the overlap window.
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
	if !hasBaseline {
		// The first tick only records where it stands: nothing that happened
		// before the trigger was switched on starts the workflow.
		encoded, err := json.Marshal(current)
		return nil, string(encoded), err
	}
	since, _ := time.Parse(time.RFC3339Nano, previous.Since)
	from := since.Add(-calendarTriggerOverlap)

	query := url.Values{}
	query.Set("singleEvents", "true")
	if match != "" {
		query.Set("q", match)
	}
	switch event {
	case CalendarEventStarted, CalendarEventEnded:
		// timeMin bounds an event's end and timeMax its start.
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
	events, err := handler.listEvents(ctx, claim.Request, ir, calendarID, query)
	if err != nil {
		return nil, "", err
	}

	location, _, _ := workflowLocation("", textValue(claim.Document.Settings["timezone"], ""))
	seen := map[string]bool{}
	for _, key := range previous.Seen {
		seen[key] = true
	}
	current.Seen = append([]string{}, previous.Seen...)
	items := make([]workflow.Item, 0)
	for _, candidate := range events {
		key, fires := calendarTriggerFires(event, candidate, from, now, location)
		if !fires || seen[key] {
			continue
		}
		seen[key] = true
		current.Seen = append(current.Seen, key)
		items = append(items, workflow.Item{JSON: candidate})
	}
	if len(current.Seen) > calendarTriggerSeenCap {
		current.Seen = current.Seen[len(current.Seen)-calendarTriggerSeenCap:]
	}
	encoded, err := json.Marshal(current)
	return items, string(encoded), err
}

// calendarTriggerFires decides whether an event is one this trigger reports in
// the window (from, now], and the key it is remembered by.
func calendarTriggerFires(event string, candidate map[string]any, from, now time.Time, location *time.Location) (string, bool) {
	id := textValue(candidate["id"], "")
	if id == "" {
		return "", false
	}
	cancelled := textValue(candidate["status"], "") == "cancelled"
	created, _ := time.Parse(time.RFC3339Nano, textValue(candidate["created"], ""))
	updated := textValue(candidate["updated"], "")
	inWindow := func(moment time.Time, ok bool) bool {
		return ok && moment.After(from) && !moment.After(now)
	}
	switch event {
	case CalendarEventCreated:
		return "c:" + id, !cancelled && inWindow(created, !created.IsZero())
	case CalendarEventUpdated:
		// An event made in this window is a creation, not an update.
		return "u:" + id + "@" + updated, !cancelled && !created.IsZero() && !created.After(from)
	case CalendarEventCancelled:
		return "x:" + id, cancelled
	case CalendarEventStarted:
		start, ok := calendarEventMoment(candidate["start"], location)
		return "s:" + id + "@" + start.Format(time.RFC3339), !cancelled && inWindow(start, ok)
	case CalendarEventEnded:
		end, ok := calendarEventMoment(candidate["end"], location)
		return "e:" + id + "@" + end.Format(time.RFC3339), !cancelled && inWindow(end, ok)
	}
	return "", false
}

// calendarEventMoment reads an event's start or end: its dateTime, or the
// midnight its all-day date begins at in the workflow's zone.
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

func (handler *GoogleCalendarPoller) listEvents(ctx context.Context, request engine.Request, ir workflow.IRNode, calendarID string, query url.Values) ([]map[string]any, error) {
	events := make([]map[string]any, 0)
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
		}
		if err := googleCalendarAPI.call(ctx, handler.google, request, ir, "events.list", http.MethodGet, eventsURL(calendarID), pageQuery, nil, &answer); err != nil {
			return nil, err
		}
		events = append(events, answer.Items...)
		if answer.NextPageToken == "" {
			break
		}
		pageToken = answer.NextPageToken
	}
	return events, nil
}
