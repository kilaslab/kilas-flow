package nodes

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/loadoptions"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Google Calendar node and its trigger. Resource, operation and parameter
// names are n8n's own, so an imported workflow keeps meaning what it meant;
// the calls are Google Calendar API v3, made through the guarded Google client.
const (
	GoogleCalendarExecutorID        = "core.googleCalendar"
	GoogleCalendarTriggerExecutorID = "core.googleCalendarTrigger"
	GoogleCalendarNodeType          = "kilasflow.googleCalendar"
	GoogleCalendarTriggerNodeType   = "kilasflow.googleCalendarTrigger"
	// GoogleCalendarCredentialType is n8n's ID; the node and the trigger share it.
	GoogleCalendarCredentialType = "googleCalendarOAuth2Api"

	googleCalendarAPIBase = "https://www.googleapis.com/calendar/v3"
	// calendarPageSize is how many events one events.list call asks for, and
	// calendarMaxPages bounds a Return All read.
	calendarPageSize = 250
	calendarMaxPages = 200
	// calendarNextHorizon is how far a search for the next occurrence of each
	// event goes on through pages of events it has all met. A series without an
	// end fills pages for years, and one that repeats yearly shows within one.
	calendarNextHorizon = 367 * 24 * time.Hour
	// calendarDefaultLimit is n8n's default for Get Many without Return All.
	calendarDefaultLimit = 50
)

// calendarAPIRoot is a variable only so a test can aim it at a stub.
var calendarAPIRoot = googleCalendarAPIBase

var googleCalendarAPI = googleService{name: "Google Calendar", credentialType: GoogleCalendarCredentialType}

// googleCalendarOperations are the resource and operation pairs the node runs.
var googleCalendarOperations = map[string]map[string]bool{
	"event":    {"create": true, "get": true, "getAll": true, "update": true, "delete": true},
	"calendar": {"availability": true},
}

// GoogleCalendarSupports reports whether the node runs a resource and
// operation. The importer's list is kept equal to this one by a test.
func GoogleCalendarSupports(resource, operation string) bool {
	return googleCalendarOperations[resource][operation]
}

func calendarShownFor(operations ...string) []node.VisibilityCondition {
	conditions := make([]node.VisibilityCondition, 0, len(operations))
	for _, operation := range operations {
		conditions = append(conditions, node.VisibilityCondition{Key: "operation", Equals: operation})
	}
	return conditions
}

// calendarLocator is n8n's "which calendar" locator: one of the account's
// calendars, or an ID; "primary" is the signed-in account's own calendar.
func calendarLocator(key string) node.PropertyDefinition {
	return node.PropertyDefinition{
		Key: key, Label: "Calendar", Kind: node.PropertyResourceLocator, Required: true,
		Default:     map[string]any{"__rl": true, "mode": "id", "value": "primary"},
		Description: "The calendar's ID, which is its owner's email address for a personal calendar, or primary for the signed-in account's own.",
		Modes: []node.PropertyMode{
			{
				Name: "list", Label: "From list", Kind: node.PropertyOptions, Placeholder: "Choose…",
				LoadOptions: &node.OptionsLoader{
					Source: property.LoaderInternal, Name: loadoptions.GoogleCalendarsLoader, CredentialType: GoogleCalendarCredentialType,
				},
			},
			{Name: "id", Label: "By ID", Kind: node.PropertyString, Placeholder: "primary or name@example.com"},
		},
	}
}

// calendarEventFields are the event fields Additional Fields and Update Fields
// offer, under n8n's keys.
func calendarEventFields(update bool) []node.PropertyDefinition {
	fields := []node.PropertyDefinition{
		{Key: "summary", Label: "Summary", Kind: node.PropertyString, Description: "The event's title."},
		{Key: "description", Label: "Description", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Rows: 3}},
		{Key: "location", Label: "Location", Kind: node.PropertyString},
		{Key: "allday", Label: "All day", Kind: node.PropertyOptions, Default: "no",
			Options:     []node.PropertyOption{{Label: "Yes", Value: "yes"}, {Label: "No", Value: "no"}},
			Description: "An all-day event spans whole days: only the dates of Start and End are used. End is the day after the last day, as in Google Calendar; an End on or before Start makes a one-day event."},
		{Key: "attendees", Label: "Attendees", Kind: node.PropertyString,
			TypeOptions: &node.TypeOptions{MultipleValues: true},
			Description: "Email addresses of the people to invite; one per entry, or several separated by commas."},
		{Key: "color", Label: "Color ID", Kind: node.PropertyString, Description: "One of Google Calendar's event colour IDs, 1 to 11."},
		{Key: "conferenceDataUi", Label: "Video call", Kind: node.PropertyFixedCollection,
			Description: "Adds a link to a video call to the event.",
			Groups: []node.PropertyGroup{{Key: "conferenceDataValues", Label: "Video call", Fields: []node.PropertyDefinition{
				{Key: "conferenceSolution", Label: "Service", Kind: node.PropertyOptions, Default: "hangoutsMeet",
					Options: []node.PropertyOption{{Label: "Google Meet", Value: "hangoutsMeet"}}},
			}}}},
		{Key: "guestsCanInviteOthers", Label: "Guests can invite others", Kind: node.PropertyBoolean, Default: true},
		{Key: "guestsCanModify", Label: "Guests can modify", Kind: node.PropertyBoolean, Default: false},
		{Key: "guestsCanSeeOtherGuests", Label: "Guests can see other guests", Kind: node.PropertyBoolean, Default: true},
		{Key: "maxAttendees", Label: "Max attendees", Kind: node.PropertyNumber,
			Description: "How many attendees the answer lists at most."},
		// n8n's key, spelling included, so an imported recurring event
		// keeps its rule; repeatFrequency is read too.
		{Key: "repeatFrecuency", Label: "Repeat frequency", Kind: node.PropertyOptions,
			Options: []node.PropertyOption{
				{Label: "Daily", Value: "Daily"}, {Label: "Weekly", Value: "weekly"},
				{Label: "Monthly", Value: "monthly"}, {Label: "Yearly", Value: "yearly"},
			}},
		{Key: "repeatHowManyTimes", Label: "Repeat how many times", Kind: node.PropertyNumber},
		{Key: "repeatUntil", Label: "Repeat until", Kind: node.PropertyDateTime,
			Description: "The last date of the series. A date without a time counts to the end of that day."},
		{Key: "rrule", Label: "RRULE", Kind: node.PropertyString,
			Description: "A recurrence rule such as FREQ=WEEKLY;BYDAY=MO,WE. It wins over the repeat fields."},
		{Key: "sendUpdates", Label: "Send updates", Kind: node.PropertyOptions,
			Options: []node.PropertyOption{
				{Label: "All", Value: "all"}, {Label: "External only", Value: "externalOnly"}, {Label: "None", Value: "none"},
			}},
		{Key: "showMeAs", Label: "Show me as", Kind: node.PropertyOptions,
			Options:     []node.PropertyOption{{Label: "Available", Value: "transparent"}, {Label: "Busy", Value: "opaque"}},
			Description: "Whether the event blocks time on the calendar."},
		{Key: "visibility", Label: "Visibility", Kind: node.PropertyOptions,
			Options: []node.PropertyOption{
				{Label: "Default", Value: "default"}, {Label: "Confidential", Value: "confidential"},
				{Label: "Private", Value: "private"}, {Label: "Public", Value: "public"},
			}},
		{Key: "timezone", Label: "Time zone", Kind: node.PropertyString,
			Description: "The zone Start and End are read in when they carry no offset. Empty uses the workflow's time zone."},
	}
	if update {
		fields = append(fields,
			node.PropertyDefinition{Key: "start", Label: "Start", Kind: node.PropertyDateTime},
			node.PropertyDefinition{Key: "end", Label: "End", Kind: node.PropertyDateTime},
			node.PropertyDefinition{Key: "attendeesUi", Label: "Attendees (add or replace)", Kind: node.PropertyFixedCollection,
				Groups: []node.PropertyGroup{{Key: "values", Label: "Attendees", Fields: []node.PropertyDefinition{
					{Key: "mode", Label: "Mode", Kind: node.PropertyOptions, Default: "add",
						Options: []node.PropertyOption{{Label: "Add to the people invited", Value: "add"}, {Label: "Replace the people invited", Value: "replace"}}},
					{Key: "attendees", Label: "Attendees", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{MultipleValues: true},
						Description: "Email addresses; one per entry, or several separated by commas."},
				}}}},
		)
	} else {
		fields = append(fields, node.PropertyDefinition{Key: "id", Label: "ID", Kind: node.PropertyString,
			Description: "Your own event ID: 5 to 1024 characters of a to v and 0 to 9."})
	}
	return fields
}

func googleCalendarNode() node.Definition {
	return node.Definition{
		Type:        GoogleCalendarNodeType,
		Version:     workflow.V(1),
		DisplayName: "Google Calendar",
		Description: "Creates, reads, updates and deletes Google Calendar events, and checks a calendar's availability.",
		Category:    "Productivity",
		Group:       []node.NodeGroup{node.GroupOutput},
		Icon:        &node.NodeIcon{Light: "builtin:calendar-days"},
		IconColor:   "#4285f4",
		Subtitle:    "{{ $parameter.operation }}: {{ $parameter.resource }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Credentials: googleCredentials(GoogleCalendarCredentialType),
		Parameters: []node.PropertyDefinition{
			googleAuthentication(googleAuthOnCalendars),
			{
				Key: "resource", Label: "Resource", Kind: node.PropertyOptions, Default: "event",
				Options: []node.PropertyOption{{Label: "Event", Value: "event"}, {Label: "Calendar", Value: "calendar"}},
			},
			{
				Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: "create",
				Options: offeredBy(operationLists(googleCalendarOperations), []node.PropertyOption{
					{Label: "Create", Value: "create"},
					{Label: "Delete", Value: "delete"},
					{Label: "Get", Value: "get"},
					{Label: "Get many", Value: "getAll"},
					{Label: "Update", Value: "update"},
					{Label: "Availability", Value: "availability"},
				}),
			},
			calendarLocator("calendar"),
			{
				Key: "eventId", Label: "Event ID", Kind: node.PropertyString, Required: true,
				VisibleWhen: calendarShownFor("get", "update", "delete"),
			},
			{
				Key: "start", Label: "Start", Kind: node.PropertyDateTime, Required: true,
				Description: "When the event starts. A time without an offset is read in the workflow's time zone.",
				VisibleWhen: calendarShownFor("create"),
			},
			{
				Key: "end", Label: "End", Kind: node.PropertyDateTime, Required: true,
				Description: "When the event ends.",
				VisibleWhen: calendarShownFor("create"),
			},
			{
				Key: "useDefaultReminders", Label: "Use default reminders", Kind: node.PropertyBoolean, Default: true,
				VisibleWhen: calendarShownFor("create", "update"),
			},
			{
				Key: "remindersUi", Label: "Reminders", Kind: node.PropertyFixedCollection,
				TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add reminder"},
				Groups: []node.PropertyGroup{{Key: "remindersValues", Label: "Reminder", Fields: []node.PropertyDefinition{
					{Key: "method", Label: "Method", Kind: node.PropertyOptions, Default: "popup",
						Options: []node.PropertyOption{{Label: "Notification", Value: "popup"}, {Label: "Email", Value: "email"}}},
					{Key: "minutes", Label: "Minutes before", Kind: node.PropertyNumber, Default: float64(10)},
				}}},
				VisibleWhen: []node.VisibilityCondition{{Key: "useDefaultReminders", Equals: false}},
			},
			{
				Key: "additionalFields", Label: "Additional fields", Kind: node.PropertyCollection,
				VisibleWhen: calendarShownFor("create"),
				Fields:      calendarEventFields(false),
			},
			{
				Key: "modifyTarget", Label: "Modify", Kind: node.PropertyOptions, Default: "instance",
				Options: []node.PropertyOption{
					{Label: "Occurrence", Value: "instance"}, {Label: "Recurring event", Value: "event"},
				},
				Description: "For an occurrence of a recurring event: change only it, or the whole series.",
				VisibleWhen: calendarShownFor("update"),
			},
			{
				Key: "updateFields", Label: "Update fields", Kind: node.PropertyCollection,
				Description: "Only what is filled in here changes. A field left empty stays as it is.",
				VisibleWhen: calendarShownFor("update"),
				Fields:      calendarEventFields(true),
			},
			{
				Key: "returnAll", Label: "Return all", Kind: node.PropertyBoolean, Default: false,
				VisibleWhen: calendarShownFor("getAll"),
			},
			{
				Key: "limit", Label: "Limit", Kind: node.PropertyNumber, Default: calendarDefaultLimit,
				VisibleWhen: calendarShownFor("getAll"),
			},
			{
				Key: "timeMin", Label: "After", Kind: node.PropertyDateTime,
				Description: "Events that end after this moment. For Availability, the start of the window checked.",
				VisibleWhen: calendarShownFor("getAll", "availability"),
			},
			{
				Key: "timeMax", Label: "Before", Kind: node.PropertyDateTime,
				Description: "Events that start before this moment. For Availability, the end of the window checked.",
				VisibleWhen: calendarShownFor("getAll", "availability"),
			},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				VisibleWhen: calendarShownFor("get", "getAll", "delete", "availability"),
				Fields: []node.PropertyDefinition{
					{Key: "returnNextInstance", Label: "Return next occurrence", Kind: node.PropertyBoolean, Default: false,
						Description: "For Get with the ID of a recurring event: answer its next occurrence, or the event itself when none is left."},
					{Key: "query", Label: "Query", Kind: node.PropertyString, Description: "Free text the events must match."},
					{Key: "singleEvents", Label: "Single events", Kind: node.PropertyBoolean, Default: false,
						Description: "Expand recurring events into their occurrences."},
					{Key: "recurringEventHandling", Label: "Recurring event handling", Kind: node.PropertyOptions,
						Options: []node.PropertyOption{
							{Label: "All occurrences", Value: "expand"},
							{Label: "First occurrence", Value: "first"},
							{Label: "Next occurrence", Value: "next"},
						},
						Description: "Next occurrence lists each series once, at its first date after After, or after now when After is empty."},
					{Key: "orderBy", Label: "Order by", Kind: node.PropertyOptions,
						Options: []node.PropertyOption{{Label: "Start time", Value: "startTime"}, {Label: "Updated", Value: "updated"}}},
					{Key: "showDeleted", Label: "Show deleted", Kind: node.PropertyBoolean, Default: false},
					{Key: "showHiddenInvitations", Label: "Show hidden invitations", Kind: node.PropertyBoolean, Default: false},
					{Key: "iCalUID", Label: "iCalUID", Kind: node.PropertyString},
					{Key: "updatedMin", Label: "Updated min", Kind: node.PropertyDateTime},
					{Key: "maxAttendees", Label: "Max attendees", Kind: node.PropertyNumber},
					{Key: "timeZone", Label: "Time zone", Kind: node.PropertyString,
						Description: "The zone times are answered in. Empty uses the workflow's time zone."},
					{Key: "sendUpdates", Label: "Send updates", Kind: node.PropertyOptions,
						Options: []node.PropertyOption{
							{Label: "All", Value: "all"}, {Label: "External only", Value: "externalOnly"}, {Label: "None", Value: "none"},
						}},
					{Key: "outputFormat", Label: "Output format", Kind: node.PropertyOptions, Default: "availability",
						Options: []node.PropertyOption{
							{Label: "Availability", Value: "availability"},
							{Label: "Booked slots", Value: "bookedSlots"},
							{Label: "RAW", Value: "raw"},
						}},
				},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     GoogleCalendarExecutorID,
		Validate:       validateGoogleCalendar,
	}
}

func googleCalendarTrigger() node.Definition {
	return node.Definition{
		Type:        GoogleCalendarTriggerNodeType,
		Version:     workflow.V(1),
		DisplayName: "Google Calendar Trigger",
		Description: "Starts a workflow when an event in a Google Calendar is created, updated or cancelled, or when one starts or ends. Each event starts the workflow once per change.",
		Category:    "Triggers",
		Group:       []node.NodeGroup{node.GroupTrigger},
		Icon:        &node.NodeIcon{Light: "builtin:calendar-days"},
		IconColor:   "#4285f4",
		Subtitle:    "{{ $parameter.triggerOn }}",
		Outputs:     mainOutput(),
		Credentials: googleCredentials(GoogleCalendarCredentialType),
		Parameters: []node.PropertyDefinition{
			googleAuthentication(googleAuthOnCalendars),
			calendarLocator("calendarId"),
			{
				Key: "triggerOn", Label: "Trigger on", Kind: node.PropertyOptions, Required: true, Default: CalendarEventCreated,
				Options: []node.PropertyOption{
					{Label: "Event cancelled", Value: CalendarEventCancelled},
					{Label: "Event created", Value: CalendarEventCreated},
					{Label: "Event ended", Value: CalendarEventEnded},
					{Label: "Event started", Value: CalendarEventStarted},
					{Label: "Event updated", Value: CalendarEventUpdated},
				},
			},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				Fields: []node.PropertyDefinition{
					{Key: "matchTerm", Label: "Match term", Kind: node.PropertyString,
						Description: "Only events whose text contains this."},
				},
			},
			pollTimesProperty(),
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     GoogleCalendarTriggerExecutorID,
		ValidateNew:    validatePollTimes,
	}
}

func validateGoogleCalendar(n workflow.Node) error {
	if !chatSelectionIsLiteral(n.Parameters, "resource", "operation") {
		return nil
	}
	resource, operation := calendarSelection(n.Parameters)
	if !GoogleCalendarSupports(resource, operation) {
		return fmt.Errorf("the Google Calendar node does not implement %s: %s; it creates, gets, lists, updates and deletes events and checks a calendar's availability", resource, operation)
	}
	return nil
}

// calendarSelection reads the resource and operation with n8n's defaults: an
// event is created, a calendar's availability is checked.
func calendarSelection(parameters map[string]any) (string, string) {
	resource := strings.TrimSpace(textValue(parameters["resource"], "event"))
	fallback := "create"
	if resource == "calendar" {
		fallback = "availability"
	}
	return resource, strings.TrimSpace(textValue(parameters["operation"], fallback))
}

// GoogleCalendarExecutor runs the Google Calendar node.
type GoogleCalendarExecutor struct {
	google *GoogleClient
}

// NewGoogleCalendarExecutor builds the node over the egress policy.
func NewGoogleCalendarExecutor(policy safehttp.Policy) *GoogleCalendarExecutor {
	return &GoogleCalendarExecutor{google: NewGoogleClient(policy)}
}

func (executor *GoogleCalendarExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if request.FromAIArguments != nil {
		// Run as an agent's tool form: refused before anything is sent to Google.
		if err := refuseWorkspaceToolRun(GoogleCalendarToolNodeType, ir); err != nil {
			return nil, err
		}
	}
	return workspaceItems(ctx, withoutALimitOfNothing(ir), input, request, func(resolved workflow.IRNode, item workflow.Item) ([]workflow.Item, error) {
		run := &calendarRun{executor: executor, ctx: ctx, request: request, ir: resolved, item: item}
		produced, err := run.execute()
		if err != nil {
			return nil, err
		}
		for index := range produced {
			produced[index].Paired = item.Paired
		}
		return produced, nil
	})
}

// calendarRun is one item's call.
type calendarRun struct {
	executor *GoogleCalendarExecutor
	ctx      context.Context
	request  engine.Request
	ir       workflow.IRNode
	item     workflow.Item
}

func (run *calendarRun) errorf(format string, args ...any) error {
	return fmt.Errorf("node %q: %s", run.ir.Name, fmt.Sprintf(format, args...))
}

func (run *calendarRun) call(action, method, rawURL string, query url.Values, body any, dest any) error {
	return googleCalendarAPI.call(run.ctx, run.executor.google, run.request, run.ir, action, method, rawURL, query, body, dest)
}

func (run *calendarRun) execute() ([]workflow.Item, error) {
	resource, operation := calendarSelection(run.ir.Parameters)
	if !GoogleCalendarSupports(resource, operation) {
		return nil, unsupportedChatOperation(run.ir, "Google Calendar", resource, operation)
	}
	calendarID := calendarIDFrom(run.ir.Parameters, "calendar", "calendarId")
	if calendarID == "" {
		return nil, run.errorf("the calendar is required: its ID, or primary")
	}
	if err := checkGooglePathID("calendar ID", calendarID); err != nil {
		return nil, run.errorf("%v", err)
	}
	if err := run.executor.google.refusePrimaryCalendar(run.ctx, run.request, run.ir, calendarID); err != nil {
		return nil, err
	}
	switch operation {
	case "create":
		return run.create(calendarID)
	case "get":
		return run.get(calendarID)
	case "getAll":
		return run.list(calendarID)
	case "update":
		return run.update(calendarID)
	case "delete":
		return run.delete(calendarID)
	default:
		return run.availability(calendarID)
	}
}

// calendarIDFrom is the calendar a step names under the first of keys that holds
// one. An ID taken from a link, as n8n kept one from its list, has %40 for its @;
// sent like that Google finds no calendar.
func calendarIDFrom(parameters map[string]any, keys ...string) string {
	for _, key := range keys {
		id := locatorValue(parameters[key])
		if id == "" {
			continue
		}
		if !strings.Contains(id, "@") && strings.Contains(id, "%40") {
			if plain, err := url.PathUnescape(id); err == nil {
				return plain
			}
		}
		return id
	}
	return ""
}

func eventsURL(calendarID string) string {
	return calendarAPIRoot + "/calendars/" + url.PathEscape(calendarID) + "/events"
}

func eventURL(calendarID, eventID string) string {
	return eventsURL(calendarID) + "/" + url.PathEscape(eventID)
}

// zone is the time zone a date without an offset is read in, and the one
// Google answers in: the node's own setting when it names one, otherwise the
// workflow's.
func (run *calendarRun) zone(collection string) (*time.Location, string, error) {
	named := locatorValue(mapValue(run.ir.Parameters[collection])["timezone"])
	if named == "" {
		named = locatorValue(mapValue(run.ir.Parameters[collection])["timeZone"])
	}
	location, name, err := workflowLocation(named, run.request.Workflow.Timezone)
	if err != nil {
		return nil, "", run.errorf("%v", err)
	}
	return location, name, nil
}

func (run *calendarRun) eventID() (string, error) {
	eventID := strings.TrimSpace(textValue(run.ir.Parameters["eventId"], ""))
	if eventID == "" {
		return "", run.errorf("the event ID is required")
	}
	if err := checkGooglePathID("event ID", eventID); err != nil {
		return "", run.errorf("%v", err)
	}
	return eventID, nil
}

// eventTime is the start or end object of an event.
func eventTime(raw any, allDay bool, location *time.Location, zoneName string) (map[string]any, error) {
	moment, present, err := parseGoogleTime(raw, location)
	if err != nil || !present {
		return nil, err
	}
	if allDay {
		return map[string]any{"date": moment.In(location).Format("2006-01-02")}, nil
	}
	return map[string]any{"dateTime": moment.Format(time.RFC3339), "timeZone": zoneName}, nil
}

// allDay reads All day. A model that books a whole day gives two days without a
// time. Unless the author has set All day, that is an all-day event, where
// midnight to midnight would be one of no length for a single day.
func (run *calendarRun) allDay(fields map[string]any, start, end any) bool {
	return boolParameter(fields["allday"], run.asTool() && isPlainDate(start) && isPlainDate(end))
}

// eventBody writes the event fields a collection holds into body, and returns
// the query parameters they ask for: a conference needs conferenceDataVersion=1
// on the call, and Send Updates and Max Attendees are query parameters.
func (run *calendarRun) eventBody(fields map[string]any, body map[string]any, location *time.Location, allDay, creating bool) (url.Values, error) {
	query := url.Values{}
	for _, key := range []string{"summary", "description", "location", "visibility"} {
		if value := textValue(fields[key], ""); value != "" {
			body[key] = value
		}
	}
	if creating {
		if id := strings.TrimSpace(textValue(fields["id"], "")); id != "" {
			body["id"] = id
		}
	}
	if color := strings.TrimSpace(textValue(fields["color"], "")); color != "" {
		body["colorId"] = color
	}
	for _, key := range []string{"guestsCanInviteOthers", "guestsCanModify", "guestsCanSeeOtherGuests"} {
		if value, present := fields[key]; present && value != nil {
			body[key] = boolParameter(value, false)
		}
	}
	switch showAs := strings.TrimSpace(textValue(fields["showMeAs"], "")); showAs {
	case "transparent", "opaque":
		body["transparency"] = showAs
	case "":
	default:
		return nil, run.errorf("show me as %q is not transparent (available) or opaque (busy)", showAs)
	}
	if value, present := fields["showMeAsAvailable"]; present && value != nil && body["transparency"] == nil {
		if boolParameter(value, false) {
			body["transparency"] = "transparent"
		} else {
			body["transparency"] = "opaque"
		}
	}
	attendees, err := calendarAttendees(fields["attendees"])
	if err != nil {
		return nil, run.errorf("%v", err)
	}
	if len(attendees) > 0 {
		body["attendees"] = attendees
	}
	recurrence, err := calendarRecurrence(fields, location, allDay)
	if err != nil {
		return nil, run.errorf("%v", err)
	}
	if recurrence != "" {
		body["recurrence"] = []any{recurrence}
	}
	if conference := calendarConference(fields["conferenceDataUi"]); conference != nil {
		body["conferenceData"] = conference
		query.Set("conferenceDataVersion", "1")
	}
	if sendUpdates := strings.TrimSpace(textValue(fields["sendUpdates"], "")); sendUpdates != "" {
		query.Set("sendUpdates", sendUpdates)
	}
	if maxAttendees := intOr(fields["maxAttendees"], 0); maxAttendees > 0 {
		query.Set("maxAttendees", strconv.Itoa(maxAttendees))
	}
	if !boolParameter(run.ir.Parameters["useDefaultReminders"], true) {
		overrides := make([]any, 0)
		for _, reminder := range collectionEntries(jsonCollection(run.ir.Parameters["remindersUi"]), "remindersValues") {
			method := strings.TrimSpace(textValue(reminder["method"], "popup"))
			overrides = append(overrides, map[string]any{"method": method, "minutes": intOr(reminder["minutes"], 0)})
		}
		body["reminders"] = map[string]any{"useDefault": false, "overrides": overrides}
	} else if _, set := run.ir.Parameters["useDefaultReminders"]; set || creating {
		body["reminders"] = map[string]any{"useDefault": true}
	}
	return query, nil
}

// jsonCollection reads a collection n8n stores as an object and an editor's
// JSON field stores as text.
func jsonCollection(raw any) any {
	if text, isText := raw.(string); isText {
		parsed, err := jsonParameter(text)
		if err != nil {
			return nil
		}
		return parsed
	}
	return raw
}

// calendarAttendees reads n8n's attendee list: entries that may each hold
// several addresses separated by commas. An expression can also give a list, or
// the attendees of another event, which are objects with an email.
func calendarAttendees(raw any) ([]any, error) {
	attendees := make([]any, 0)
	seen := map[string]bool{}
	var read func(entry any) error
	read = func(entry any) error {
		switch typed := entry.(type) {
		case nil:
		case string:
			for _, address := range strings.Split(typed, ",") {
				address = strings.TrimSpace(address)
				if address == "" || seen[strings.ToLower(address)] {
					continue
				}
				if !strings.Contains(address, "@") {
					return fmt.Errorf("attendees: %q is not an email address", truncateUTF8(address, 80))
				}
				seen[strings.ToLower(address)] = true
				attendees = append(attendees, map[string]any{"email": address})
			}
		case []string:
			for _, nested := range typed {
				if err := read(nested); err != nil {
					return err
				}
			}
		case []any:
			for _, nested := range typed {
				if err := read(nested); err != nil {
					return err
				}
			}
		case map[string]any:
			email, isText := typed["email"].(string)
			if !isText {
				return fmt.Errorf("attendees: an entry is an object without an email; give its address, such as {{ $json.email }}")
			}
			return read(email)
		default:
			return fmt.Errorf("attendees: %s is not an email address", truncateUTF8(textValue(entry, ""), 80))
		}
		return nil
	}
	if err := read(raw); err != nil {
		return nil, err
	}
	return attendees, nil
}

// calendarRecurrence is the event's RRULE: the rule as written, or one built
// from the repeat fields.
func calendarRecurrence(fields map[string]any, location *time.Location, allDay bool) (string, error) {
	if rule := strings.TrimSpace(textValue(fields["rrule"], "")); rule != "" {
		if !strings.HasPrefix(strings.ToUpper(rule), "RRULE:") {
			rule = "RRULE:" + rule
		}
		return rule, nil
	}
	frequency := strings.ToUpper(strings.TrimSpace(textValue(fields["repeatFrecuency"], "")))
	if frequency == "" {
		frequency = strings.ToUpper(strings.TrimSpace(textValue(fields["repeatFrequency"], "")))
	}
	if frequency == "" {
		return "", nil
	}
	switch frequency {
	case "DAILY", "WEEKLY", "MONTHLY", "YEARLY":
	default:
		return "", fmt.Errorf("repeat frequency %q is not daily, weekly, monthly or yearly", frequency)
	}
	rule := "RRULE:FREQ=" + frequency
	count := intOr(fields["repeatHowManyTimes"], 0)
	until, hasUntil, err := parseGoogleTime(fields["repeatUntil"], location)
	if err != nil {
		return "", fmt.Errorf("repeat until: %w", err)
	}
	if count > 0 && hasUntil {
		return "", fmt.Errorf("set either Repeat how many times or Repeat until, not both")
	}
	if count > 0 {
		rule += ";COUNT=" + strconv.Itoa(count)
	}
	if hasUntil && allDay {
		// The rule of an event that has days for its start ends on a day too.
		rule += ";UNTIL=" + until.In(location).Format("20060102")
	} else if hasUntil {
		if isPlainDate(fields["repeatUntil"]) {
			// A day without a time is the last one that the event is on, and not
			// the moment that the day begins.
			until = until.AddDate(0, 0, 1).Add(-time.Second)
		}
		rule += ";UNTIL=" + until.UTC().Format("20060102T150405Z")
	}
	return rule, nil
}

// calendarConference is the conference request for n8n's Conference Data:
// a new Google Meet (or legacy Hangout) link, made when the event is saved.
func calendarConference(raw any) map[string]any {
	values := mapValue(mapValue(jsonCollection(raw))["conferenceDataValues"])
	solution := strings.TrimSpace(textValue(values["conferenceSolution"], ""))
	if solution == "" {
		return nil
	}
	return map[string]any{"createRequest": map[string]any{
		"requestId":             conferenceRequestID(),
		"conferenceSolutionKey": map[string]any{"type": solution},
	}}
}

func conferenceRequestID() string {
	buffer := make([]byte, 12)
	_, _ = rand.Read(buffer)
	return hex.EncodeToString(buffer)
}

func (run *calendarRun) create(calendarID string) ([]workflow.Item, error) {
	fields := mapValue(run.ir.Parameters["additionalFields"])
	location, zoneName, err := run.zone("additionalFields")
	if err != nil {
		return nil, err
	}
	allDay := run.allDay(fields, run.ir.Parameters["start"], run.ir.Parameters["end"])
	body := map[string]any{}
	for _, edge := range []string{"start", "end"} {
		value, err := eventTime(run.ir.Parameters[edge], allDay, location, zoneName)
		if err != nil {
			return nil, run.errorf("%s: %v", edge, err)
		}
		if value == nil {
			return nil, run.errorf("the event's %s is required", edge)
		}
		body[edge] = value
	}
	if allDay {
		body["end"] = allDayEnd(body["start"], body["end"])
	}
	query, err := run.eventBody(fields, body, location, allDay, true)
	if err != nil {
		return nil, err
	}
	var created map[string]any
	if err := run.call("events.insert", http.MethodPost, eventsURL(calendarID), query, body, &created); err != nil {
		return nil, err
	}
	return []workflow.Item{{JSON: created}}, nil
}

// allDayEnd is the end of an all-day event. Google's end date is exclusive and
// n8n sends End as written, so an imported event keeps its days; an End on or
// before Start, which Google refuses, is read as a one-day event.
func allDayEnd(start, end any) map[string]any {
	startDate := textValue(mapValue(start)["date"], "")
	endDate := textValue(mapValue(end)["date"], "")
	if endDate <= startDate {
		endDate = nextDay(startDate)
	}
	return map[string]any{"date": endDate}
}

// isPlainDate is true for a day written without a time.
func isPlainDate(raw any) bool {
	_, err := time.Parse("2006-01-02", strings.TrimSpace(textValue(raw, "")))
	return err == nil
}

func nextDay(date string) string {
	parsed, err := time.Parse("2006-01-02", date)
	if err != nil {
		return date
	}
	return parsed.AddDate(0, 0, 1).Format("2006-01-02")
}

func (run *calendarRun) get(calendarID string) ([]workflow.Item, error) {
	eventID, err := run.eventID()
	if err != nil {
		return nil, err
	}
	options := mapValue(run.ir.Parameters["options"])
	_, zoneName, err := run.zone("options")
	if err != nil {
		return nil, err
	}
	query := url.Values{}
	query.Set("timeZone", zoneName)
	if maxAttendees := intOr(options["maxAttendees"], 0); maxAttendees > 0 {
		query.Set("maxAttendees", strconv.Itoa(maxAttendees))
	}
	var event map[string]any
	if err := run.call("events.get", http.MethodGet, eventURL(calendarID, eventID), query, nil, &event); err != nil {
		return nil, err
	}
	if series, _ := event["recurrence"].([]any); len(series) > 0 && boolParameter(options["returnNextInstance"], false) {
		next, err := run.nextInstance(calendarID, eventID, query)
		if err != nil {
			return nil, err
		}
		if next != nil {
			event = next
		}
	}
	return []workflow.Item{{JSON: event}}, nil
}

// nextInstance is the first occurrence of a recurring event that has not ended,
// or nil. A page may hold none although more follow.
func (run *calendarRun) nextInstance(calendarID, eventID string, query url.Values) (map[string]any, error) {
	query.Set("timeMin", time.Now().UTC().Format(time.RFC3339))
	query.Set("maxResults", "1")
	for range calendarMaxPages {
		var answer struct {
			Items         []map[string]any `json:"items"`
			NextPageToken string           `json:"nextPageToken"`
		}
		if err := run.call("events.instances", http.MethodGet, eventURL(calendarID, eventID)+"/instances", query, nil, &answer); err != nil {
			return nil, err
		}
		if len(answer.Items) > 0 {
			return answer.Items[0], nil
		}
		if answer.NextPageToken == "" {
			break
		}
		query.Set("pageToken", answer.NextPageToken)
	}
	return nil, nil
}

// list is Get Many: one events.list call per page until the limit, or every
// page under Return All.
func (run *calendarRun) list(calendarID string) ([]workflow.Item, error) {
	options := mapValue(run.ir.Parameters["options"])
	location, zoneName, err := run.zone("options")
	if err != nil {
		return nil, err
	}
	query := url.Values{}
	query.Set("timeZone", zoneName)
	// n8n moved After and Before out of Options in version 1.3; either place
	// is read, the top-level one first.
	for _, bound := range []string{"timeMin", "timeMax"} {
		raw := run.ir.Parameters[bound]
		if textValue(raw, "") == "" {
			raw = options[bound]
		}
		moment, present, err := parseGoogleTime(raw, location)
		if err != nil {
			return nil, run.errorf("%s: %v", bound, err)
		}
		if present {
			query.Set(bound, moment.Format(time.RFC3339))
		}
	}
	if updatedMin, present, err := parseGoogleTime(options["updatedMin"], location); err != nil {
		return nil, run.errorf("updatedMin: %v", err)
	} else if present {
		query.Set("updatedMin", updatedMin.Format(time.RFC3339))
	}
	if q := strings.TrimSpace(textValue(options["query"], "")); q != "" {
		query.Set("q", q)
	}
	if uid := strings.TrimSpace(textValue(options["iCalUID"], "")); uid != "" {
		query.Set("iCalUID", uid)
	}
	for _, flag := range []string{"showDeleted", "showHiddenInvitations"} {
		if boolParameter(options[flag], false) {
			query.Set(flag, "true")
		}
	}
	if maxAttendees := intOr(options["maxAttendees"], 0); maxAttendees > 0 {
		query.Set("maxAttendees", strconv.Itoa(maxAttendees))
	}
	singleEvents := boolParameter(options["singleEvents"], false)
	handling := strings.TrimSpace(textValue(options["recurringEventHandling"], ""))
	switch handling {
	case "expand", "next":
		singleEvents = true
	case "first":
		singleEvents = false
	}
	orderBy := strings.TrimSpace(textValue(options["orderBy"], ""))
	if orderBy == "startTime" && !singleEvents {
		// Google orders by start time only once a series is expanded, and
		// refuses the call otherwise.
		singleEvents = true
	}
	if singleEvents {
		query.Set("singleEvents", "true")
	}
	if handling == "next" {
		// The next one is the first from now on, unless After says from when.
		// Google lists a series by its own order otherwise.
		if orderBy == "" {
			orderBy = "startTime"
		}
		now := time.Now()
		if before, err := time.Parse(time.RFC3339, query.Get("timeMax")); !query.Has("timeMin") && (err != nil || before.After(now)) {
			query.Set("timeMin", now.In(location).Format(time.RFC3339))
		}
	}
	if orderBy != "" {
		query.Set("orderBy", orderBy)
	}

	returnAll := boolParameter(run.ir.Parameters["returnAll"], false)
	limit, err := googleLimit(run.ir, calendarDefaultLimit)
	if err != nil && !returnAll {
		return nil, err
	}
	events := make([]map[string]any, 0)
	pageToken := ""
	next := handling == "next"
	var first time.Time
	for page := 0; ; page++ {
		if page >= calendarMaxPages {
			return nil, run.errorf("the calendar answered more than %d pages of events; narrow After and Before", calendarMaxPages)
		}
		pageQuery := url.Values{}
		for key, values := range query {
			pageQuery[key] = values
		}
		size := calendarPageSize
		// The limit counts the events that are kept, and the occurrences of one
		// series that are not can fill many pages.
		if !returnAll && !next && limit-len(events) < size {
			size = limit - len(events)
		}
		pageQuery.Set("maxResults", strconv.Itoa(size))
		if pageToken != "" {
			pageQuery.Set("pageToken", pageToken)
		}
		var answer struct {
			Items         []map[string]any `json:"items"`
			NextPageToken string           `json:"nextPageToken"`
		}
		if err := run.call("events.list", http.MethodGet, eventsURL(calendarID), pageQuery, nil, &answer); err != nil {
			return nil, err
		}
		known := len(events)
		events = append(events, answer.Items...)
		if next {
			events = nextOccurrences(events)
			if page == 0 && len(answer.Items) > 0 {
				first, _ = calendarEventMoment(answer.Items[0]["start"], location)
			}
			if len(events) == known && len(answer.Items) > 0 {
				last, _ := calendarEventMoment(answer.Items[len(answer.Items)-1]["start"], location)
				if last.Sub(first) > calendarNextHorizon {
					break
				}
			}
		}
		if answer.NextPageToken == "" || (!returnAll && len(events) >= limit) {
			break
		}
		pageToken = answer.NextPageToken
	}
	if !returnAll && len(events) > limit {
		events = events[:limit]
	}
	items := make([]workflow.Item, 0, len(events))
	for _, event := range events {
		items = append(items, workflow.Item{JSON: event})
	}
	return items, nil
}

// nextOccurrences keeps, of each recurring series, the occurrence that starts
// first; a single event is kept as it is.
func nextOccurrences(events []map[string]any) []map[string]any {
	first := map[string]int{}
	kept := make([]map[string]any, 0, len(events))
	for _, event := range events {
		series := textValue(event["recurringEventId"], "")
		if series == "" {
			kept = append(kept, event)
			continue
		}
		if index, seen := first[series]; seen {
			if eventStartText(event) < eventStartText(kept[index]) {
				kept[index] = event
			}
			continue
		}
		first[series] = len(kept)
		kept = append(kept, event)
	}
	return kept
}

func eventStartText(event map[string]any) string {
	start := mapValue(event["start"])
	return textValue(start["dateTime"], textValue(start["date"], ""))
}

func (run *calendarRun) update(calendarID string) ([]workflow.Item, error) {
	eventID, err := run.eventID()
	if err != nil {
		return nil, err
	}
	fields := mapValue(run.ir.Parameters["updateFields"])
	location, zoneName, err := run.zone("updateFields")
	if err != nil {
		return nil, err
	}
	var existing map[string]any
	fetch := func() (map[string]any, error) {
		if existing != nil {
			return existing, nil
		}
		if err := run.call("events.get", http.MethodGet, eventURL(calendarID, eventID), nil, nil, &existing); err != nil {
			return nil, err
		}
		return existing, nil
	}
	if strings.TrimSpace(textValue(run.ir.Parameters["modifyTarget"], "instance")) == "event" {
		event, err := fetch()
		if err != nil {
			return nil, err
		}
		if series := textValue(event["recurringEventId"], ""); series != "" {
			eventID, existing = series, nil
		}
	} else if run.asTool() {
		event, err := fetch()
		if err != nil {
			return nil, err
		}
		if err := run.refuseSeriesMaster(event, "update"); err != nil {
			return nil, err
		}
	}
	allDay := run.allDay(fields, fields["start"], fields["end"])
	body := map[string]any{}
	for _, edge := range []string{"start", "end"} {
		value, err := eventTime(fields[edge], allDay, location, zoneName)
		if err != nil {
			return nil, run.errorf("%s: %v", edge, err)
		}
		if value != nil {
			body[edge] = value
		}
	}
	if allDay && body["start"] != nil && body["end"] != nil {
		body["end"] = allDayEnd(body["start"], body["end"])
	}
	// A patch keeps what it does not name, and Google refuses a start or end
	// that is a day and a time at once: the one that no longer applies is
	// emptied, so an event can become an all-day one and back.
	for _, edge := range []string{"start", "end"} {
		if value := mapValue(body[edge]); value["date"] != nil {
			value["dateTime"], value["timeZone"] = nil, nil
		} else if value != nil {
			value["date"] = nil
		}
	}
	query, err := run.eventBody(fields, body, location, allDay, false)
	if err != nil {
		return nil, err
	}
	if values := mapValue(mapValue(jsonCollection(fields["attendeesUi"]))["values"]); values != nil {
		attendees, err := calendarAttendees(values["attendees"])
		if err != nil {
			return nil, run.errorf("%v", err)
		}
		if strings.TrimSpace(textValue(values["mode"], "add")) == "add" {
			event, err := fetch()
			if err != nil {
				return nil, err
			}
			current, _ := event["attendees"].([]any)
			attendees = mergeAttendees(current, attendees)
		}
		body["attendees"] = attendees
	}
	var updated map[string]any
	if err := run.call("events.patch", http.MethodPatch, eventURL(calendarID, eventID), query, body, &updated); err != nil {
		return nil, err
	}
	return []workflow.Item{{JSON: updated}}, nil
}

// asTool reports whether this call is an AI Agent's tool call, whose event ID
// the model chose.
func (run *calendarRun) asTool() bool {
	return run.request.FromAIArguments != nil
}

// refuseSeriesMaster refuses a tool call meant for one occurrence that names a
// recurring series itself: the event ID is the model's, and a change to the
// series' master reaches every occurrence, which only the author's Modify:
// Recurring Event may ask for.
func (run *calendarRun) refuseSeriesMaster(event map[string]any, action string) error {
	if recurrence, _ := event["recurrence"].([]any); len(recurrence) > 0 {
		return run.errorf("this tool may %s one occurrence, and the event ID names a recurring series, whose change "+
			"would reach every occurrence: give the ID of one occurrence", action)
	}
	return nil
}

// mergeAttendees adds the new addresses to an event's attendees, keeping each
// existing attendee as Google described it (with its response status).
func mergeAttendees(current, added []any) []any {
	merged := append([]any{}, current...)
	seen := map[string]bool{}
	for _, entry := range current {
		seen[strings.ToLower(textValue(mapValue(entry)["email"], ""))] = true
	}
	for _, entry := range added {
		address := strings.ToLower(textValue(mapValue(entry)["email"], ""))
		if !seen[address] {
			merged = append(merged, entry)
			seen[address] = true
		}
	}
	return merged
}

func (run *calendarRun) delete(calendarID string) ([]workflow.Item, error) {
	eventID, err := run.eventID()
	if err != nil {
		return nil, err
	}
	if run.asTool() {
		var event map[string]any
		if err := run.call("events.get", http.MethodGet, eventURL(calendarID, eventID), nil, nil, &event); err != nil {
			return nil, err
		}
		if err := run.refuseSeriesMaster(event, "delete"); err != nil {
			return nil, err
		}
	}
	query := url.Values{}
	if sendUpdates := strings.TrimSpace(textValue(mapValue(run.ir.Parameters["options"])["sendUpdates"], "")); sendUpdates != "" {
		query.Set("sendUpdates", sendUpdates)
	}
	if err := run.call("events.delete", http.MethodDelete, eventURL(calendarID, eventID), query, nil, nil); err != nil {
		return nil, err
	}
	return []workflow.Item{{JSON: map[string]any{"success": true}}}, nil
}

// availability asks free/busy for the calendar over the window and answers
// in n8n's three shapes: whether it is free, the booked slots, or Google's
// answer as it is.
func (run *calendarRun) availability(calendarID string) ([]workflow.Item, error) {
	options := mapValue(run.ir.Parameters["options"])
	location, zoneName, err := run.zone("options")
	if err != nil {
		return nil, err
	}
	body := map[string]any{"timeZone": zoneName, "items": []any{map[string]any{"id": calendarID}}}
	for _, bound := range []string{"timeMin", "timeMax"} {
		moment, present, err := parseGoogleTime(run.ir.Parameters[bound], location)
		if err != nil {
			return nil, run.errorf("%s: %v", bound, err)
		}
		if !present {
			return nil, run.errorf("%s is required to check availability", bound)
		}
		body[bound] = moment.Format(time.RFC3339)
	}
	var answer map[string]any
	if err := run.call("freebusy.query", http.MethodPost, calendarAPIRoot+"/freeBusy", nil, body, &answer); err != nil {
		return nil, err
	}
	calendars := mapValue(answer["calendars"])
	entry := mapValue(calendars[calendarID])
	if entry == nil && len(calendars) == 1 {
		// Google answers "primary" under the account's address.
		for _, only := range calendars {
			entry = mapValue(only)
		}
	}
	if failures, _ := entry["errors"].([]any); len(failures) > 0 {
		reasons := make([]string, 0, len(failures))
		for _, failure := range failures {
			reasons = append(reasons, textValue(mapValue(failure)["reason"], "unknown"))
		}
		sort.Strings(reasons)
		return nil, run.errorf("Google Calendar could not read the availability of %q: %s", calendarID, strings.Join(reasons, ", "))
	}
	busy, _ := entry["busy"].([]any)
	switch strings.TrimSpace(textValue(options["outputFormat"], "availability")) {
	case "raw":
		return []workflow.Item{{JSON: answer}}, nil
	case "bookedSlots":
		items := make([]workflow.Item, 0, len(busy))
		for _, slot := range busy {
			if object := mapValue(slot); object != nil {
				items = append(items, workflow.Item{JSON: object})
			}
		}
		return items, nil
	default:
		return []workflow.Item{{JSON: map[string]any{"available": len(busy) == 0}}}, nil
	}
}
