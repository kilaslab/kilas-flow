package nodes

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/datetime"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Google Calendar: events and free/busy, through the Calendar API v3.
//
// The parameter names, option values and resource/operation names are n8n's
// (a format fact: an imported workflow carries them), at the shape of its
// version 1.3. The importer moves older shapes onto this one. The behaviour is
// written from Google's Calendar API reference.

const (
	GoogleCalendarExecutorID     = "core.googleCalendar"
	GoogleCalendarNodeType       = "kilasflow.googleCalendar"
	GoogleCalendarToolNodeType   = "kilasflow.googleCalendarTool"
	GoogleCalendarCredentialType = "googleCalendarOAuth2Api"

	googleCalendarAPIBase = "https://www.googleapis.com/calendar/v3"

	// calendarPageSize is the largest page events.list serves.
	calendarPageSize = 2500
	// calendarReturnAllCeiling bounds Return All. A calendar window holding
	// more events than this is refused with a reason rather than read into
	// memory, and rather than cut short without a word.
	calendarReturnAllCeiling = 10000
	// calendarMaxPages bounds the page loop of a listing with a limit. Google
	// may answer with short pages, so reaching it is not an error: what was
	// read by then is returned.
	calendarMaxPages = 50
	// calendarMaxEmptyPages bounds the page loop against a server that keeps
	// answering with a next-page token and no events. Only pages in a row
	// count: a page with events in it is progress, and Return All is bounded
	// by calendarReturnAllCeiling however short the pages are.
	calendarMaxEmptyPages = 10
)

var calendarAPIRoot = googleCalendarAPIBase

func googleCalendarNode() node.Definition {
	on := func(operations ...string) []node.VisibilityCondition {
		conditions := make([]node.VisibilityCondition, 0, len(operations))
		for _, operation := range operations {
			conditions = append(conditions, node.VisibilityCondition{Key: "operation", Equals: operation})
		}
		return conditions
	}
	sendUpdates := node.PropertyDefinition{
		Key: "sendUpdates", Label: "Send Updates", Kind: node.PropertyOptions,
		Description: "Who Google emails about the change. Unset leaves it to the calendar's own setting.",
		Options: []node.PropertyOption{
			{Label: "All", Value: "all"},
			{Label: "External Only", Value: "externalOnly"},
			{Label: "None", Value: "none"},
		},
	}
	timeZone := func(key, label string) node.PropertyDefinition {
		return node.PropertyDefinition{
			Key: key, Label: label, Kind: node.PropertyResourceLocator,
			Description: "An IANA zone such as Asia/Jakarta. Unset uses the workflow's time zone.",
			Modes:       []node.PropertyMode{{Name: "id", Label: "By Name", Kind: node.PropertyString, Placeholder: "Asia/Jakarta"}},
		}
	}
	eventFields := func(update bool) []node.PropertyDefinition {
		fields := []node.PropertyDefinition{
			{
				Key: "allday", Label: "All Day", Kind: node.PropertyOptions, Default: "no",
				Description: "An all-day event runs from the start date to the end date, which Google reads as exclusive.",
				Options:     []node.PropertyOption{{Label: "Yes", Value: "yes"}, {Label: "No", Value: "no"}},
			},
		}
		if update {
			fields = append(fields, node.PropertyDefinition{
				Key: "attendeesUi", Label: "Attendees", Kind: node.PropertyFixedCollection,
				Groups: []node.PropertyGroup{{
					Key: "values", Label: "Attendees",
					Fields: []node.PropertyDefinition{
						{
							Key: "mode", Label: "Mode", Kind: node.PropertyOptions, Default: "add",
							Options: []node.PropertyOption{
								{Label: "Add to the event's attendees", Value: "add"},
								{Label: "Replace the event's attendees", Value: "replace"},
							},
						},
						{
							Key: "attendees", Label: "Attendees", Kind: node.PropertyString,
							TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add Attendee"},
							Description: "Email addresses. One entry may hold several, separated by commas.",
						},
					},
				}},
			})
		} else {
			fields = append(fields, node.PropertyDefinition{
				Key: "attendees", Label: "Attendees", Kind: node.PropertyString,
				TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add Attendee"},
				Description: "Email addresses. One entry may hold several, separated by commas.",
			})
		}
		fields = append(fields,
			node.PropertyDefinition{Key: "color", Label: "Color ID", Kind: node.PropertyString,
				Description: "Google's event color number, 1 to 11."},
			node.PropertyDefinition{
				Key: "conferenceDataUi", Label: "Conference", Kind: node.PropertyFixedCollection,
				Description: "Asks Google to create a conference link for the event.",
				Groups: []node.PropertyGroup{{
					Key: "conferenceDataValues", Label: "Video Call",
					Fields: []node.PropertyDefinition{{
						Key: "conferenceSolution", Label: "Type", Kind: node.PropertyOptions,
						Options: []node.PropertyOption{
							{Label: "Google Meet", Value: "hangoutsMeet"},
							{Label: "Hangouts (classic)", Value: "eventHangout"},
							{Label: "Hangouts for Workspace (classic)", Value: "eventNamedHangout"},
						},
					}},
				}},
			},
			node.PropertyDefinition{Key: "description", Label: "Description", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Rows: 3}},
		)
		if update {
			fields = append(fields, node.PropertyDefinition{Key: "end", Label: "End", Kind: node.PropertyDateTime})
		}
		fields = append(fields,
			node.PropertyDefinition{Key: "guestsCanInviteOthers", Label: "Guests Can Invite Others", Kind: node.PropertyBoolean, Default: true},
			node.PropertyDefinition{Key: "guestsCanModify", Label: "Guests Can Modify", Kind: node.PropertyBoolean, Default: false},
			node.PropertyDefinition{Key: "guestsCanSeeOtherGuests", Label: "Guests Can See Other Guests", Kind: node.PropertyBoolean, Default: true},
			node.PropertyDefinition{Key: "id", Label: "Event ID", Kind: node.PropertyString,
				Description: "Your own ID for the event: 5 to 1024 characters, lowercase a to v and digits."},
			node.PropertyDefinition{Key: "location", Label: "Location", Kind: node.PropertyString},
			node.PropertyDefinition{Key: "maxAttendees", Label: "Max Attendees", Kind: node.PropertyNumber,
				Description: "How many attendees Google returns in the answer."},
			node.PropertyDefinition{
				Key: "repeatFrecuency", Label: "Repeat Frequency", Kind: node.PropertyOptions,
				Options: []node.PropertyOption{
					{Label: "Daily", Value: "Daily"},
					{Label: "Weekly", Value: "weekly"},
					{Label: "Monthly", Value: "monthly"},
					{Label: "Yearly", Value: "yearly"},
				},
			},
			node.PropertyDefinition{Key: "repeatHowManyTimes", Label: "Repeat How Many Times", Kind: node.PropertyNumber, Default: 1},
			node.PropertyDefinition{Key: "repeatUntil", Label: "Repeat Until", Kind: node.PropertyDateTime},
			node.PropertyDefinition{Key: "rrule", Label: "RRULE", Kind: node.PropertyString,
				Description: "A recurrence rule such as FREQ=WEEKLY;BYDAY=MO. It takes precedence over the repeat fields."},
			sendUpdates,
			node.PropertyDefinition{
				Key: "showMeAs", Label: "Show Me As", Kind: node.PropertyOptions, Default: "opaque",
				Options: []node.PropertyOption{{Label: "Available", Value: "transparent"}, {Label: "Busy", Value: "opaque"}},
			},
		)
		if update {
			fields = append(fields, node.PropertyDefinition{Key: "start", Label: "Start", Kind: node.PropertyDateTime})
		}
		fields = append(fields,
			node.PropertyDefinition{Key: "summary", Label: "Summary", Kind: node.PropertyString},
			node.PropertyDefinition{Key: "timezone", Label: "Time Zone", Kind: node.PropertyString,
				Description: "The zone a start or end without an offset is read in. Unset uses the workflow's time zone."},
			node.PropertyDefinition{
				Key: "visibility", Label: "Visibility", Kind: node.PropertyOptions, Default: "default",
				Options: []node.PropertyOption{
					{Label: "Confidential", Value: "confidential"},
					{Label: "Default", Value: "default"},
					{Label: "Private", Value: "private"},
					{Label: "Public", Value: "public"},
				},
			},
		)
		return fields
	}

	return node.Definition{
		Type:        GoogleCalendarNodeType,
		Version:     workflow.V(1),
		DisplayName: "Google Calendar",
		Description: "Creates, gets, lists, updates and deletes Google Calendar events, and checks a calendar's availability.",
		Category:    "Productivity",
		Group:       []node.NodeGroup{node.GroupOutput},
		Icon:        &node.NodeIcon{Light: "builtin:calendar-days"},
		IconColor:   "#4285f4",
		Subtitle:    "{{ $parameter.operation }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Credentials: []node.CredentialRequirement{{Type: GoogleCalendarCredentialType, Required: true}},
		Parameters: []node.PropertyDefinition{
			{
				Key: "resource", Label: "Resource", Kind: node.PropertyOptions, Default: "event",
				Options: []node.PropertyOption{{Label: "Calendar", Value: "calendar"}, {Label: "Event", Value: "event"}},
			},
			{
				Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: "create",
				Description: "Availability is the Calendar resource's operation; the others act on events.",
				Options: []node.PropertyOption{
					{Label: "Availability", Value: "availability"},
					{Label: "Create", Value: "create"},
					{Label: "Delete", Value: "delete"},
					{Label: "Get", Value: "get"},
					{Label: "Get Many", Value: "getAll"},
					{Label: "Update", Value: "update"},
				},
			},
			{
				Key: "calendar", Label: "Calendar", Kind: node.PropertyResourceLocator, Required: true,
				Description: "The calendar's ID: primary for the signed-in account's own, or an address such as team@group.calendar.google.com.",
				Modes:       []node.PropertyMode{{Name: "id", Label: "By ID", Kind: node.PropertyString, Placeholder: "primary"}},
			},
			{Key: "eventId", Label: "Event ID", Kind: node.PropertyString, VisibleWhen: on("get", "update", "delete")},
			{
				Key: "modifyTarget", Label: "Modify", Kind: node.PropertyOptions, Default: "instance", VisibleWhen: on("update"),
				Description: "For an occurrence of a recurring event (an ID with an underscore): change that occurrence, or the whole series.",
				Options: []node.PropertyOption{
					{Label: "This Occurrence", Value: "instance"},
					{Label: "Whole Series", Value: "event"},
				},
			},
			{Key: "start", Label: "Start", Kind: node.PropertyDateTime, VisibleWhen: on("create"),
				Description: "When the event starts. A value without an offset is read in the workflow's time zone."},
			{Key: "end", Label: "End", Kind: node.PropertyDateTime, VisibleWhen: on("create")},
			{Key: "useDefaultReminders", Label: "Use Default Reminders", Kind: node.PropertyBoolean, Default: true, VisibleWhen: on("create", "update"),
				Description: "Off sets the reminders below instead. On, an update leaves the event's reminders as they are."},
			{
				Key: "remindersUi", Label: "Reminders", Kind: node.PropertyFixedCollection, VisibleWhen: on("create", "update"),
				TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add Reminder"},
				Groups: []node.PropertyGroup{{
					Key: "remindersValues", Label: "Reminder",
					Fields: []node.PropertyDefinition{
						{
							Key: "method", Label: "Method", Kind: node.PropertyOptions, Default: "popup",
							Options: []node.PropertyOption{{Label: "Email", Value: "email"}, {Label: "Popup", Value: "popup"}},
						},
						{Key: "minutes", Label: "Lead Time (Minutes)", Kind: node.PropertyNumber, Default: 0},
					},
				}},
			},
			{Key: "additionalFields", Label: "Additional Fields", Kind: node.PropertyCollection, VisibleWhen: on("create"), Fields: eventFields(false)},
			{Key: "updateFields", Label: "Update Fields", Kind: node.PropertyCollection, VisibleWhen: on("update"), Fields: eventFields(true)},
			{Key: "returnAll", Label: "Return All", Kind: node.PropertyBoolean, Default: false, VisibleWhen: on("getAll"),
				Description: "Reads every page, up to 10000 events."},
			{Key: "limit", Label: "Limit", Kind: node.PropertyNumber, Default: 50, VisibleWhen: on("getAll")},
			{Key: "timeMin", Label: "After", Kind: node.PropertyDateTime, VisibleWhen: on("getAll", "availability"),
				Description: "Events that end after this time. Unset lists from the beginning."},
			{Key: "timeMax", Label: "Before", Kind: node.PropertyDateTime, VisibleWhen: on("getAll", "availability"),
				Description: "Events that start before this time. Unset lists to the end."},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection, VisibleWhen: on("get", "getAll", "delete", "availability"),
				Fields: []node.PropertyDefinition{
					{Key: "iCalUID", Label: "iCalUID", Kind: node.PropertyString, Description: "Get Many: only the event with this iCalendar ID."},
					{Key: "maxAttendees", Label: "Max Attendees", Kind: node.PropertyNumber, Description: "Get and Get Many: how many attendees each event carries."},
					{
						Key: "orderBy", Label: "Order By", Kind: node.PropertyOptions,
						Description: "Get Many. Start Time needs One Item per Occurrence on; Google refuses to order whole series by start.",
						Options:     []node.PropertyOption{{Label: "Start Time", Value: "startTime"}, {Label: "Updated", Value: "updated"}},
					},
					{
						Key: "outputFormat", Label: "Output Format", Kind: node.PropertyOptions, Default: "availability",
						Description: "Availability: whether the calendar is free, as {available}; booked slots, one item each; or Google's whole answer.",
						Options: []node.PropertyOption{
							{Label: "Availability", Value: "availability"},
							{Label: "Booked Slots", Value: "bookedSlots"},
							{Label: "RAW", Value: "raw"},
						},
					},
					{Key: "query", Label: "Query", Kind: node.PropertyString, Description: "Get Many: free-text search over the events."},
					sendUpdates,
					{Key: "showDeleted", Label: "Show Deleted", Kind: node.PropertyBoolean, Default: false},
					{Key: "showHiddenInvitations", Label: "Show Hidden Invitations", Kind: node.PropertyBoolean, Default: false},
					{Key: "singleEvents", Label: "One Item per Occurrence", Kind: node.PropertyBoolean, Default: true,
						Description: "Get Many: list each occurrence of a recurring event rather than the series itself."},
					timeZone("timeZone", "Time Zone"),
					timeZone("timezone", "Availability Time Zone"),
					{Key: "updatedMin", Label: "Updated Min", Kind: node.PropertyDateTime, Description: "Get Many: only events changed after this time."},
				},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     GoogleCalendarExecutorID,
		Validate:       validateGoogleCalendar,
	}
}

// calendarOperationsByResource are the operations the node runs.
var calendarOperationsByResource = map[string]map[string]bool{
	"event":    {"create": true, "get": true, "getAll": true, "update": true, "delete": true},
	"calendar": {"availability": true},
}

// calendarSelection reads the resource and operation, with the defaults each
// resource has: an event is created, a calendar's availability is checked.
func calendarSelection(parameters map[string]any) (resource, operation string) {
	resource = strings.TrimSpace(textValue(parameters["resource"], "event"))
	operation = strings.TrimSpace(textValue(parameters["operation"], ""))
	if operation == "" {
		operation = "create"
		if resource == "calendar" {
			operation = "availability"
		}
	}
	return resource, operation
}

// GoogleCalendarSupports reports whether the node runs a resource and
// operation. The importer asks it before it maps a node here.
func GoogleCalendarSupports(resource, operation string) bool {
	return calendarOperationsByResource[resource][operation]
}

func validateGoogleCalendar(n workflow.Node) error {
	resource, operation := calendarSelection(n.Parameters)
	operations, known := calendarOperationsByResource[resource]
	if !known {
		return fmt.Errorf("resource %q is not one this node runs: use event or calendar", resource)
	}
	if !operations[operation] {
		return fmt.Errorf("the %s resource has no %q operation", resource, operation)
	}
	if calendar, present := n.Parameters["calendar"]; !present || !(property.LocatorIsSet(calendar) || expression.IsExpression(calendar)) {
		return fmt.Errorf("calendar is required")
	}
	return nil
}

// GoogleCalendarExecutor runs the event operations and the availability check.
type GoogleCalendarExecutor struct {
	google *GoogleClient
}

// NewGoogleCalendarExecutor builds the Google Calendar action node.
func NewGoogleCalendarExecutor(policy safehttp.Policy) *GoogleCalendarExecutor {
	return &GoogleCalendarExecutor{google: NewGoogleClient(policy)}
}

// Execute makes one call (or one paginated listing) per input item, each
// resolved against its own item, and pairs every output item with it.
func (executor *GoogleCalendarExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	items := input["main"]
	if len(items) == 0 {
		items = []workflow.Item{{}}
	}
	output := make([]workflow.Item, 0, len(items))
	for index, item := range items {
		resolved, err := resolveGoogleIR(ir, item, input, request, index)
		if err != nil {
			return nil, err
		}
		produced, err := executor.executeItem(ctx, resolved, request)
		if err != nil {
			return nil, err
		}
		for _, payload := range produced {
			output = append(output, workflow.Item{JSON: payload, Paired: item.Paired})
		}
	}
	return workflow.NodeOutput{output}, nil
}

// calendarCall is one item's resolved call: the node, the request, and the
// zone a time without an offset is read in.
type calendarCall struct {
	ir       workflow.IRNode
	request  engine.Request
	zone     *time.Location
	zoneName string
}

func (executor *GoogleCalendarExecutor) executeItem(ctx context.Context, ir workflow.IRNode, request engine.Request) ([]map[string]any, error) {
	resource, operation := calendarSelection(ir.Parameters)
	if !GoogleCalendarSupports(resource, operation) {
		return nil, fmt.Errorf("node %q: google calendar has no %q operation on the %q resource", ir.Name, operation, resource)
	}
	zoneName := strings.TrimSpace(request.Workflow.Timezone)
	zone, err := datetime.Zone(zoneName)
	if err != nil {
		return nil, fmt.Errorf("node %q: the workflow's %w", ir.Name, err)
	}
	if zoneName == "" {
		zoneName = "UTC"
	}
	call := calendarCall{ir: ir, request: request, zone: zone, zoneName: zoneName}
	calendarID, err := calendarPathSegment(ir, "calendar", locatorValue(ir.Parameters["calendar"]))
	if err != nil {
		return nil, err
	}
	switch operation {
	case "create":
		return executor.create(ctx, call, calendarID)
	case "get":
		return executor.get(ctx, call, calendarID)
	case "getAll":
		return executor.list(ctx, call, calendarID)
	case "update":
		return executor.update(ctx, call, calendarID)
	case "delete":
		return executor.remove(ctx, call, calendarID)
	default:
		return executor.availability(ctx, call, locatorValue(ir.Parameters["calendar"]))
	}
}

// calendarPathSegment checks an ID that goes into the request path and
// escapes it as one segment. A line break or another control character is
// refused rather than escaped: no calendar or event ID holds one, so it can
// only be a value someone else (a webhook body, a model) slipped in. A lone
// dot or two would be read as a path step by anything that normalises the
// path, so they are refused too.
func calendarPathSegment(ir workflow.IRNode, name, value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("node %q: %s is required", ir.Name, name)
	}
	for _, character := range value {
		if character < 0x20 || character == 0x7f {
			return "", fmt.Errorf("node %q: %s contains a control character such as a line break, which no Google Calendar ID holds", ir.Name, name)
		}
	}
	if value == "." || value == ".." {
		return "", fmt.Errorf("node %q: %s %q is not an ID", ir.Name, name, value)
	}
	return url.PathEscape(value), nil
}

func (executor *GoogleCalendarExecutor) eventsURL(calendarID string) string {
	return calendarAPIRoot + "/calendars/" + calendarID + "/events"
}

func (executor *GoogleCalendarExecutor) eventID(call calendarCall) (string, error) {
	return calendarPathSegment(call.ir, "eventId", textValue(call.ir.Parameters["eventId"], ""))
}

func (executor *GoogleCalendarExecutor) create(ctx context.Context, call calendarCall, calendarID string) ([]map[string]any, error) {
	fields := mapValue(call.ir.Parameters["additionalFields"])
	if fields == nil {
		fields = map[string]any{}
	}
	for _, key := range []string{"start", "end"} {
		if calendarBlank(call.ir.Parameters[key]) {
			return nil, fmt.Errorf("node %q: %s is required to create an event", call.ir.Name, key)
		}
	}
	body, query, err := calendarEventBody(call, fields, call.ir.Parameters["start"], call.ir.Parameters["end"], false)
	if err != nil {
		return nil, err
	}
	if err := calendarReminders(call, body, true); err != nil {
		return nil, err
	}
	var created map[string]any
	if err := executor.google.json(ctx, call.request, call.ir, GoogleCalendarCredentialType, http.MethodPost, executor.eventsURL(calendarID), query, body, &created); err != nil {
		return nil, err
	}
	return []map[string]any{created}, nil
}

func (executor *GoogleCalendarExecutor) get(ctx context.Context, call calendarCall, calendarID string) ([]map[string]any, error) {
	eventID, err := executor.eventID(call)
	if err != nil {
		return nil, err
	}
	options := mapValue(call.ir.Parameters["options"])
	query := url.Values{}
	query.Set("timeZone", calendarZoneOption(options, "timeZone", call.zoneName))
	if attendees := calendarNumber(options["maxAttendees"]); attendees > 0 {
		query.Set("maxAttendees", strconv.Itoa(int(attendees)))
	}
	var event map[string]any
	if err := executor.google.json(ctx, call.request, call.ir, GoogleCalendarCredentialType, http.MethodGet, executor.eventsURL(calendarID)+"/"+eventID, query, nil, &event); err != nil {
		return nil, err
	}
	return []map[string]any{event}, nil
}

func (executor *GoogleCalendarExecutor) list(ctx context.Context, call calendarCall, calendarID string) ([]map[string]any, error) {
	parameters := call.ir.Parameters
	options := mapValue(parameters["options"])
	returnAll := calendarBool(parameters["returnAll"], false)
	want := calendarReturnAllCeiling
	if !returnAll {
		limit := 50.0
		if raw, present := parameters["limit"]; present && !calendarBlank(raw) {
			limit = calendarNumber(raw)
		}
		if limit < 1 {
			return nil, fmt.Errorf("node %q: limit must be at least 1", call.ir.Name)
		}
		want = int(limit)
	}

	// A time without an offset is read in the listing's own time zone when
	// one is set, and in the workflow's otherwise.
	zone := call.zone
	if name := locatorValue(options["timeZone"]); name != "" {
		location, err := datetime.Zone(name)
		if err != nil {
			return nil, fmt.Errorf("node %q: options.timeZone: %w", call.ir.Name, err)
		}
		zone = location
	}
	query := url.Values{}
	for _, key := range []string{"timeMin", "timeMax"} {
		if instant, set, err := calendarOptionalTime(call, zone, parameters[key], key); err != nil {
			return nil, err
		} else if set {
			query.Set(key, instant.Format(time.RFC3339))
		}
	}
	if instant, set, err := calendarOptionalTime(call, zone, options["updatedMin"], "options.updatedMin"); err != nil {
		return nil, err
	} else if set {
		query.Set("updatedMin", instant.Format(time.RFC3339))
	}
	singleEvents := calendarBool(options["singleEvents"], true)
	if !singleEvents && strings.TrimSpace(textValue(options["orderBy"], "")) == "startTime" {
		return nil, fmt.Errorf("node %q: Order By Start Time needs One Item per Occurrence on; Google refuses to order whole series by start time", call.ir.Name)
	}
	query.Set("singleEvents", strconv.FormatBool(singleEvents))
	query.Set("timeZone", calendarZoneOption(options, "timeZone", call.zoneName))
	for option, name := range map[string]string{"query": "q", "orderBy": "orderBy", "iCalUID": "iCalUID"} {
		if text := strings.TrimSpace(textValue(options[option], "")); text != "" {
			query.Set(name, text)
		}
	}
	for _, flag := range []string{"showDeleted", "showHiddenInvitations"} {
		if calendarBool(options[flag], false) {
			query.Set(flag, "true")
		}
	}
	if attendees := calendarNumber(options["maxAttendees"]); attendees > 0 {
		query.Set("maxAttendees", strconv.Itoa(int(attendees)))
	}

	events := make([]map[string]any, 0)
	pageToken := ""
	emptyPages := 0
	for page := 0; ; page++ {
		if !returnAll && page == calendarMaxPages {
			// A limit asks for at most so many events, so fewer is an answer.
			return events, nil
		}
		pageQuery := url.Values{}
		for key, values := range query {
			pageQuery[key] = values
		}
		size := min(want-len(events), calendarPageSize)
		if returnAll {
			// One more than the ceiling is asked for in total, so a window
			// holding more than the ceiling is told apart from one that holds
			// exactly as many.
			size = min(want+1-len(events), calendarPageSize)
		}
		pageQuery.Set("maxResults", strconv.Itoa(size))
		if pageToken != "" {
			pageQuery.Set("pageToken", pageToken)
		}
		var listed struct {
			Items         []map[string]any `json:"items"`
			NextPageToken string           `json:"nextPageToken"`
		}
		if err := executor.google.json(ctx, call.request, call.ir, GoogleCalendarCredentialType, http.MethodGet, executor.eventsURL(calendarID), pageQuery, nil, &listed); err != nil {
			return nil, err
		}
		events = append(events, listed.Items...)
		if len(listed.Items) == 0 {
			emptyPages++
		} else {
			emptyPages = 0
		}
		if returnAll && len(events) > want {
			return nil, fmt.Errorf("node %q: more than %d events match, which is as many as Return All reads; narrow the time window or set a limit", call.ir.Name, calendarReturnAllCeiling)
		}
		if !returnAll && len(events) >= want {
			return events[:want], nil
		}
		if listed.NextPageToken == "" {
			return events, nil
		}
		if emptyPages == calendarMaxEmptyPages {
			if !returnAll {
				return events, nil
			}
			return nil, fmt.Errorf("node %q: google calendar answered %d pages in a row with no events and another page to follow; narrow the time window or set a limit", call.ir.Name, calendarMaxEmptyPages)
		}
		pageToken = listed.NextPageToken
	}
}

func (executor *GoogleCalendarExecutor) update(ctx context.Context, call calendarCall, calendarID string) ([]map[string]any, error) {
	eventID, err := executor.eventID(call)
	if err != nil {
		return nil, err
	}
	fields := mapValue(call.ir.Parameters["updateFields"])
	if fields == nil {
		fields = map[string]any{}
	}
	eventURL := func(id string) string { return executor.eventsURL(calendarID) + "/" + id }

	// An occurrence of a recurring event can stand for its whole series: the
	// occurrence names the series it belongs to.
	if textValue(call.ir.Parameters["modifyTarget"], "instance") == "event" {
		var occurrence map[string]any
		if err := executor.google.json(ctx, call.request, call.ir, GoogleCalendarCredentialType, http.MethodGet, eventURL(eventID), nil, nil, &occurrence); err != nil {
			return nil, err
		}
		if series := strings.TrimSpace(textValue(occurrence["recurringEventId"], "")); series != "" {
			if eventID, err = calendarPathSegment(call.ir, "recurringEventId", series); err != nil {
				return nil, err
			}
		}
	}

	body, query, err := calendarEventBody(call, fields, fields["start"], fields["end"], true)
	if err != nil {
		return nil, err
	}
	if err := calendarReminders(call, body, false); err != nil {
		return nil, err
	}
	if attendeesUI := mapValue(mapValue(fields["attendeesUi"])["values"]); attendeesUI != nil {
		replace := textValue(attendeesUI["mode"], "add") == "replace"
		if replace && attendeesUI["attendees"] == nil {
			// Nothing to replace them with is a value that did not resolve,
			// not a wish to remove every guest.
			return nil, fmt.Errorf("node %q: replacing the attendees needs the new list; it is empty (null)", call.ir.Name)
		}
		added, err := calendarAttendees(call.ir, attendeesUI["attendees"])
		if err != nil {
			return nil, err
		}
		attendees := make([]any, 0, len(added))
		if !replace {
			var current map[string]any
			if err := executor.google.json(ctx, call.request, call.ir, GoogleCalendarCredentialType, http.MethodGet, eventURL(eventID), nil, nil, &current); err != nil {
				return nil, err
			}
			existing, _ := current["attendees"].([]any)
			attendees = append(attendees, existing...)
		}
		body["attendees"] = calendarMergeAttendees(attendees, added)
	}
	var updated map[string]any
	if err := executor.google.json(ctx, call.request, call.ir, GoogleCalendarCredentialType, http.MethodPatch, eventURL(eventID), query, body, &updated); err != nil {
		return nil, err
	}
	return []map[string]any{updated}, nil
}

func (executor *GoogleCalendarExecutor) remove(ctx context.Context, call calendarCall, calendarID string) ([]map[string]any, error) {
	eventID, err := executor.eventID(call)
	if err != nil {
		return nil, err
	}
	query := url.Values{}
	if updates := strings.TrimSpace(textValue(mapValue(call.ir.Parameters["options"])["sendUpdates"], "")); updates != "" {
		query.Set("sendUpdates", updates)
	}
	if _, _, err := executor.google.do(ctx, call.request, call.ir, GoogleCalendarCredentialType, http.MethodDelete, executor.eventsURL(calendarID)+"/"+eventID, query, nil); err != nil {
		return nil, err
	}
	return []map[string]any{{"success": true}}, nil
}

// availability asks Google's free/busy query whether the calendar has anything
// booked between the two times.
func (executor *GoogleCalendarExecutor) availability(ctx context.Context, call calendarCall, calendarID string) ([]map[string]any, error) {
	parameters := call.ir.Parameters
	options := mapValue(parameters["options"])
	bounds := map[string]string{}
	for _, key := range []string{"timeMin", "timeMax"} {
		instant, set, err := calendarOptionalTime(call, call.zone, parameters[key], key)
		if err != nil {
			return nil, err
		}
		if !set {
			return nil, fmt.Errorf("node %q: %s is required to check availability", call.ir.Name, key)
		}
		bounds[key] = instant.UTC().Format(time.RFC3339)
	}
	body := map[string]any{
		"timeMin":  bounds["timeMin"],
		"timeMax":  bounds["timeMax"],
		"timeZone": calendarZoneOption(options, "timezone", call.zoneName),
		"items":    []any{map[string]any{"id": calendarID}},
	}
	var answer map[string]any
	if err := executor.google.json(ctx, call.request, call.ir, GoogleCalendarCredentialType, http.MethodPost, calendarAPIRoot+"/freeBusy", nil, body, &answer); err != nil {
		return nil, err
	}
	calendars := mapValue(answer["calendars"])
	entry, found := calendars[calendarID].(map[string]any)
	if !found && len(calendars) == 1 {
		for _, only := range calendars {
			entry, found = only.(map[string]any)
		}
	}
	if !found {
		return nil, fmt.Errorf("node %q: google calendar answered without the calendar %q", call.ir.Name, calendarID)
	}
	if problems, _ := entry["errors"].([]any); len(problems) > 0 {
		reasons := make([]string, 0, len(problems))
		for _, problem := range problems {
			reasons = append(reasons, textValue(mapValue(problem)["reason"], "unknown"))
		}
		return nil, fmt.Errorf("node %q: google calendar could not read the availability of %q: %s", call.ir.Name, calendarID, strings.Join(reasons, ", "))
	}
	busy, _ := entry["busy"].([]any)
	switch textValue(options["outputFormat"], "availability") {
	case "bookedSlots":
		slots := make([]map[string]any, 0, len(busy))
		for _, slot := range busy {
			if typed := mapValue(slot); typed != nil {
				slots = append(slots, typed)
			}
		}
		return slots, nil
	case "raw":
		return []map[string]any{answer}, nil
	default:
		return []map[string]any{{"available": len(busy) == 0}}, nil
	}
}

// calendarEventBody builds an event resource from the event fields, and the
// query parameters some of them are sent as. Only what was given is written,
// so an update (a PATCH) leaves everything else on the event as it is.
func calendarEventBody(call calendarCall, fields map[string]any, start, end any, update bool) (map[string]any, url.Values, error) {
	body := map[string]any{}
	query := url.Values{}
	zone, zoneName := call.zone, call.zoneName
	if override := strings.TrimSpace(textValue(fields["timezone"], "")); override != "" {
		location, err := datetime.Zone(override)
		if err != nil {
			return nil, nil, fmt.Errorf("node %q: %w", call.ir.Name, err)
		}
		zone, zoneName = location, override
	}

	allDay := calendarAllDay(fields["allday"])
	for _, key := range []string{"start", "end"} {
		value := map[string]any{"start": start, "end": end}[key]
		if calendarBlank(value) {
			if allDay && update {
				return nil, nil, fmt.Errorf("node %q: an all-day update needs both start and end", call.ir.Name)
			}
			continue
		}
		instant, err := datetime.Parse(value, zone)
		if err != nil {
			return nil, nil, fmt.Errorf("node %q: %s: %w", call.ir.Name, key, err)
		}
		if allDay {
			// A date and no time. The other form is cleared, because a PATCH
			// merges the object and Google refuses one carrying both.
			body[key] = map[string]any{"date": instant.In(zone).Format("2006-01-02"), "dateTime": nil, "timeZone": nil}
			continue
		}
		body[key] = map[string]any{"dateTime": instant.Format(time.RFC3339), "timeZone": zoneName, "date": nil}
	}
	if !update {
		// A new event has nothing to clear; the nulls only matter to a PATCH.
		for _, key := range []string{"start", "end"} {
			if moment, ok := body[key].(map[string]any); ok {
				for field, value := range moment {
					if value == nil {
						delete(moment, field)
					}
				}
			}
		}
	}

	for field, target := range map[string]string{"summary": "summary", "description": "description", "location": "location", "id": "id", "visibility": "visibility", "showMeAs": "transparency", "color": "colorId"} {
		if text := strings.TrimSpace(textValue(fields[field], "")); text != "" {
			body[target] = text
		}
	}
	for _, flag := range []string{"guestsCanInviteOthers", "guestsCanModify", "guestsCanSeeOtherGuests"} {
		if value, present := fields[flag]; present && !calendarBlank(value) {
			body[flag] = calendarBool(value, false)
		}
	}
	if raw, present := fields["attendees"]; present {
		addresses, err := calendarAttendees(call.ir, raw)
		if err != nil {
			return nil, nil, err
		}
		body["attendees"] = calendarMergeAttendees(nil, addresses)
	}
	if updates := strings.TrimSpace(textValue(fields["sendUpdates"], "")); updates != "" {
		query.Set("sendUpdates", updates)
	}
	if attendees := calendarNumber(fields["maxAttendees"]); attendees > 0 {
		query.Set("maxAttendees", strconv.Itoa(int(attendees)))
	}

	rule, err := calendarRecurrence(call, fields, zone)
	if err != nil {
		return nil, nil, err
	}
	if rule != "" {
		body["recurrence"] = []any{rule}
	}

	if solution := strings.TrimSpace(textValue(mapValue(mapValue(fields["conferenceDataUi"])["conferenceDataValues"])["conferenceSolution"], "")); solution != "" {
		requestID, err := calendarRequestID()
		if err != nil {
			return nil, nil, fmt.Errorf("node %q: %w", call.ir.Name, err)
		}
		body["conferenceData"] = map[string]any{"createRequest": map[string]any{
			"requestId":             requestID,
			"conferenceSolutionKey": map[string]any{"type": solution},
		}}
		// Without this Google ignores conferenceData.
		query.Set("conferenceDataVersion", "1")
	}
	return body, query, nil
}

// calendarRecurrence is the event's recurrence rule: the RRULE as written, or
// one built from the repeat fields.
func calendarRecurrence(call calendarCall, fields map[string]any, zone *time.Location) (string, error) {
	if rule := strings.TrimSpace(textValue(fields["rrule"], "")); rule != "" {
		if strings.ContainsAny(rule, "\r\n") {
			return "", fmt.Errorf("node %q: rrule holds a line break; give one rule", call.ir.Name)
		}
		if !strings.HasPrefix(strings.ToUpper(rule), "RRULE:") {
			rule = "RRULE:" + rule
		}
		return rule, nil
	}
	frequency := strings.ToUpper(strings.TrimSpace(textValue(fields["repeatFrecuency"], "")))
	if frequency == "" {
		return "", nil
	}
	switch frequency {
	case "DAILY", "WEEKLY", "MONTHLY", "YEARLY":
	default:
		return "", fmt.Errorf("node %q: repeat frequency %q is not daily, weekly, monthly or yearly", call.ir.Name, frequency)
	}
	parts := []string{"FREQ=" + frequency}
	_, hasCount := fields["repeatHowManyTimes"]
	// The end date is read in the event's own zone, the one its start is.
	until, hasUntil, err := calendarOptionalTime(call, zone, fields["repeatUntil"], "repeatUntil")
	if err != nil {
		return "", err
	}
	if hasCount && !calendarBlank(fields["repeatHowManyTimes"]) && hasUntil {
		return "", fmt.Errorf("node %q: a recurrence ends after a number of times or on a date, not both; set Repeat How Many Times or Repeat Until", call.ir.Name)
	}
	if hasCount && !calendarBlank(fields["repeatHowManyTimes"]) {
		count := int(calendarNumber(fields["repeatHowManyTimes"]))
		if count < 1 {
			return "", fmt.Errorf("node %q: repeat how many times must be at least 1", call.ir.Name)
		}
		parts = append(parts, "COUNT="+strconv.Itoa(count))
	}
	if hasUntil {
		parts = append(parts, "UNTIL="+until.UTC().Format("20060102T150405Z"))
	}
	return "RRULE:" + strings.Join(parts, ";"), nil
}

// calendarReminders writes the reminders. With the defaults on, a new event
// gets the calendar's defaults and an update leaves the event's own alone.
func calendarReminders(call calendarCall, body map[string]any, creating bool) error {
	if calendarBool(call.ir.Parameters["useDefaultReminders"], true) {
		if creating {
			body["reminders"] = map[string]any{"useDefault": true}
		}
		return nil
	}
	overrides := make([]any, 0)
	rows, _ := mapValue(call.ir.Parameters["remindersUi"])["remindersValues"].([]any)
	if single := mapValue(mapValue(call.ir.Parameters["remindersUi"])["remindersValues"]); single != nil {
		rows = []any{single}
	}
	for _, row := range rows {
		reminder := mapValue(row)
		method := strings.TrimSpace(textValue(reminder["method"], "popup"))
		if method != "email" && method != "popup" {
			return fmt.Errorf("node %q: reminder method %q is not email or popup", call.ir.Name, method)
		}
		overrides = append(overrides, map[string]any{"method": method, "minutes": int(calendarNumber(reminder["minutes"]))})
	}
	body["reminders"] = map[string]any{"useDefault": false, "overrides": overrides}
	return nil
}

// calendarAttendees reads attendee addresses from a string of them separated
// by commas, or from a list of such strings at any depth: an expression that
// resolves to a list arrives as a list inside the list. Any other entry is
// refused rather than skipped, and so are entries that hold no address at
// all, so a value that could not be read never turns into an empty guest
// list. An empty list is read as no addresses.
func calendarAttendees(ir workflow.IRNode, raw any) ([]string, error) {
	addresses := make([]string, 0)
	texts := 0
	var read func(value any, nested bool) error
	read = func(value any, nested bool) error {
		switch typed := value.(type) {
		case nil:
			if nested {
				return fmt.Errorf("node %q: an attendee entry is empty (null); give each attendee as an email address", ir.Name)
			}
		case string:
			texts++
			for _, address := range strings.Split(typed, ",") {
				if trimmed := strings.TrimSpace(address); trimmed != "" {
					addresses = append(addresses, trimmed)
				}
			}
		case []string:
			for _, entry := range typed {
				if err := read(entry, true); err != nil {
					return err
				}
			}
		case []any:
			for _, entry := range typed {
				if err := read(entry, true); err != nil {
					return err
				}
			}
		default:
			return fmt.Errorf("node %q: an attendee entry is %s, not an email address; give each attendee as text, several separated by commas", ir.Name, calendarKindOf(value))
		}
		return nil
	}
	if err := read(raw, false); err != nil {
		return nil, err
	}
	if texts > 0 && len(addresses) == 0 {
		return nil, fmt.Errorf("node %q: the attendees hold no email address", ir.Name)
	}
	return addresses, nil
}

// calendarKindOf names a JSON value's kind for an error message.
func calendarKindOf(value any) string {
	switch value.(type) {
	case bool:
		return "a true/false value"
	case map[string]any:
		return "an object"
	case float64, float32, int, int64, int32, uint, uint64, uint32:
		return "a number"
	default:
		return fmt.Sprintf("a %T", value)
	}
}

// calendarMergeAttendees appends addresses to an attendee list, skipping one
// already on it (Google compares addresses without case).
func calendarMergeAttendees(existing []any, addresses []string) []any {
	seen := map[string]bool{}
	merged := make([]any, 0, len(existing)+len(addresses))
	for _, attendee := range existing {
		if email := strings.ToLower(strings.TrimSpace(textValue(mapValue(attendee)["email"], ""))); email != "" {
			seen[email] = true
		}
		merged = append(merged, attendee)
	}
	for _, address := range addresses {
		if seen[strings.ToLower(address)] {
			continue
		}
		seen[strings.ToLower(address)] = true
		merged = append(merged, map[string]any{"email": address})
	}
	return merged
}

// calendarZoneOption is a time-zone option (a locator or a name), or the
// workflow's zone when it is unset.
func calendarZoneOption(options map[string]any, key, fallback string) string {
	if zone := locatorValue(options[key]); zone != "" {
		return zone
	}
	return fallback
}

// calendarOptionalTime reads a time that may be unset, one without an offset
// in the zone given. A blank value, an empty string included, is unset.
func calendarOptionalTime(call calendarCall, zone *time.Location, value any, name string) (time.Time, bool, error) {
	if calendarBlank(value) {
		return time.Time{}, false, nil
	}
	instant, err := datetime.Parse(value, zone)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("node %q: %s: %w", call.ir.Name, name, err)
	}
	return instant, true, nil
}

func calendarBlank(value any) bool {
	switch typed := value.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(typed) == ""
	default:
		return false
	}
}

func calendarAllDay(value any) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		return strings.EqualFold(strings.TrimSpace(typed), "yes") || strings.EqualFold(strings.TrimSpace(typed), "true")
	default:
		return false
	}
}

func calendarBool(value any, fallback bool) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		switch strings.ToLower(strings.TrimSpace(typed)) {
		case "true":
			return true
		case "false":
			return false
		}
	}
	return fallback
}

func calendarNumber(value any) float64 {
	if text, ok := value.(string); ok {
		parsed, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
		if err != nil {
			return 0
		}
		return parsed
	}
	return numberValue(value)
}

// calendarRequestID is the idempotency key Google asks a conference request
// to carry.
func calendarRequestID() (string, error) {
	buffer := make([]byte, 12)
	if _, err := rand.Read(buffer); err != nil {
		return "", fmt.Errorf("make a conference request id: %w", err)
	}
	return hex.EncodeToString(buffer), nil
}
