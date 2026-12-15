package n8n

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Google Calendar node and its agent-tool form, mirrored from
// nodes.GoogleCalendarNodeType and nodes.GoogleCalendarToolNodeType for the
// same reason every other type here is.
const (
	GoogleCalendarNodeType     = "kilasflow.googleCalendar"
	GoogleCalendarToolNodeType = "kilasflow.googleCalendarTool"
)

// googleCalendarPublishedVersions are the versions whose parameters the
// export writes: version 1.3's shape, which 1.4 reads unchanged. The one
// thing 1.4 does differently is use the calendar ID of an event operation as
// written, where 1.3 decoded percent escapes in it first.
var googleCalendarPublishedVersions = []float64{1.3, 1.4}

// The n8n window defaults of version 1.3, which an export leaves out of the
// file when the author kept them. They are written here as the expressions n8n
// evaluates, so the imported node lists the same window.
const (
	calendarDefaultNow        = "{{ $now }}"
	calendarDefaultHourAhead  = "{{ $now.plus(1, 'hour') }}"
	calendarDefaultWeekAhead  = "{{ $now.plus({ week: 1 }) }}"
	calendarWindowVersion     = 1.3
	calendarRawPathIDsVersion = 1.4
)

// The event fields this server's node writes, per collection. A key outside
// these is reported, not carried.
var (
	calendarCreateFields = map[string]bool{
		"allday": true, "attendees": true, "color": true, "conferenceDataUi": true, "description": true,
		"guestsCanInviteOthers": true, "guestsCanModify": true, "guestsCanSeeOtherGuests": true, "id": true,
		"location": true, "maxAttendees": true, "repeatFrecuency": true, "repeatHowManyTimes": true,
		"repeatUntil": true, "rrule": true, "sendUpdates": true, "showMeAs": true, "summary": true,
		"timezone": true, "visibility": true,
	}
	calendarUpdateFields = func() map[string]bool {
		fields := map[string]bool{"start": true, "end": true, "attendeesUi": true}
		for key := range calendarCreateFields {
			fields[key] = true
		}
		return fields
	}()
	calendarOptions = map[string]map[string]bool{
		"get": {"maxAttendees": true, "timeZone": true},
		"getAll": {
			"iCalUID": true, "maxAttendees": true, "orderBy": true, "query": true, "showDeleted": true,
			"showHiddenInvitations": true, "singleEvents": true, "timeZone": true, "updatedMin": true,
		},
		"delete":       {"sendUpdates": true},
		"availability": {"outputFormat": true, "timezone": true},
	}
)

// googleCalendarToKilas maps n8n's Google Calendar node, every version of it,
// onto this server's node, whose parameters are version 1.3's.
func googleCalendarToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	version := node.TypeVersion
	parameters := make(map[string]any, len(node.Parameters)+4)
	for key, value := range node.Parameters {
		if key == "useN8nTimeZone" {
			// A notice in n8n's form, not a setting.
			continue
		}
		parameters[key] = fromN8NTree(value)
	}

	resource := stringParameter(node.Parameters, "resource")
	if resource == "" {
		resource = "event"
	}
	operation := stringParameter(node.Parameters, "operation")
	if operation == "" {
		operation = "create"
		if resource == "calendar" {
			operation = "availability"
		}
	}
	parameters["resource"] = resource
	parameters["operation"] = operation
	switch {
	case resource != "event" && resource != "calendar":
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "resource",
			Reason: fmt.Sprintf("this node works on the %q resource; this server's Google Calendar node works on events "+
				"and on a calendar's availability. Replace the node before activating.", resource),
		})
		return parameters, issues
	case !calendarOperationSupported(resource, operation):
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "operation",
			Reason: fmt.Sprintf("this server's Google Calendar node has no %q operation on the %s resource. "+
				"Replace the node, or rebuild the call as an HTTP Request, before activating.", operation, resource),
		})
		return parameters, issues
	}

	// n8n's availability check decodes the calendar ID at every version; the
	// event operations do before 1.4.
	decodeVersion := version
	if operation == "availability" {
		decodeVersion = calendarAlwaysDecoded
	}
	parameters["calendar"] = calendarLocatorToKilas(node.Parameters["calendar"], decodeVersion)
	if calendarIDDecoded(decodeVersion) && calendarLocatorIsExpression(node.Parameters["calendar"]) {
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "calendar",
			Reason: "n8n decoded percent escapes (such as %40 for @) in the calendar ID this expression gives, at this " +
				"version and operation; this server's node uses the ID as written, so an encoded ID names another calendar",
		})
	}
	if options, isMap := parameters["options"].(map[string]any); isMap {
		// The zone pickers are locators too; this node names a zone by its name.
		for _, key := range []string{"timeZone", "timezone"} {
			if zone, present := options[key]; present {
				options[key] = calendarLocatorToKilas(zone, calendarRawPathIDsVersion)
			}
		}
	}

	defaultWindow := version == 0 || version >= calendarWindowVersion
	if !defaultWindow {
		// Before 1.3 n8n had no Modify setting and ignored one left in the
		// file: an update changed the event named.
		delete(parameters, "modifyTarget")
	}
	switch operation {
	case "create":
		if defaultWindow {
			setCalendarDefault(parameters, "start", calendarDefaultNow)
			setCalendarDefault(parameters, "end", calendarDefaultHourAhead)
		}
		issues = append(issues, calendarGuestFlagIssues(parameters, "additionalFields")...)
		issues = append(issues, calendarCollectionIssues(parameters, "additionalFields", calendarCreateFields)...)
	case "update":
		updateFields, _ := parameters["updateFields"].(map[string]any)
		if legacy, present := updateFields["attendees"]; present {
			// Versions 1 and 1.1 set the attendee list outright; the later form
			// says so with the replace mode.
			copied := make(map[string]any, len(updateFields))
			for key, value := range updateFields {
				copied[key] = value
			}
			delete(copied, "attendees")
			copied["attendeesUi"] = map[string]any{"values": map[string]any{"mode": "replace", "attendees": legacy}}
			parameters["updateFields"] = copied
		}
		issues = append(issues, calendarGuestFlagIssues(parameters, "updateFields")...)
		issues = append(issues, calendarOneSidedAllDayIssues(parameters)...)
		issues = append(issues, calendarCollectionIssues(parameters, "updateFields", calendarUpdateFields)...)
	case "getAll":
		options := calendarOptionsCopy(parameters)
		if defaultWindow {
			setCalendarDefault(parameters, "timeMin", calendarDefaultNow)
			setCalendarDefault(parameters, "timeMax", calendarDefaultWeekAhead)
			// Version 1.3 moved the window to the top and hides these.
			delete(options, "timeMin")
			delete(options, "timeMax")
			handling := "expand"
			if text, isText := options["recurringEventHandling"].(string); isText && text != "" {
				handling = text
			}
			delete(options, "recurringEventHandling")
			delete(options, "singleEvents")
			switch handling {
			case "expand":
				options["singleEvents"] = true
			case "first":
				options["singleEvents"] = false
				issues = append(issues, Unsupported{
					Severity: SeverityLossy, Field: "options.recurringEventHandling",
					Reason: "n8n also left out a recurring series created before After or after Before; this server's node lists " +
						"every series with an event in the window, whenever it was created",
				})
			default:
				issues = append(issues, Unsupported{
					Severity: SeverityBlocking, Field: "options.recurringEventHandling",
					Reason: fmt.Sprintf("this node returned the %q occurrence of each recurring event; this server's node lists "+
						"every occurrence in the window (expand) or each series once (first). Choose one before activating.", handling),
				})
			}
		} else {
			for _, key := range []string{"timeMin", "timeMax"} {
				if value, present := options[key]; present {
					parameters[key] = value
					delete(options, key)
				}
			}
			if _, present := options["singleEvents"]; !present {
				// Before 1.3 n8n listed each series once unless told to expand.
				options["singleEvents"] = false
			}
			issues = append(issues, calendarNextOccurrenceIssue())
		}
		if _, present := options["fields"]; present {
			delete(options, "fields")
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: "options.fields",
				Reason: "this node asked Google for only some fields of each event; this server's node returns whole events, " +
					"so each item carries more fields than before",
			})
		}
		parameters["options"] = options
		issues = append(issues, calendarCollectionIssues(parameters, "options", calendarOptions["getAll"])...)
	case "get":
		options := calendarOptionsCopy(parameters)
		next, _ := options["returnNextInstance"].(bool)
		// Before 1.3 n8n had no such option and ignored one left in the file.
		next = next && defaultWindow
		if !next {
			issues = append(issues, calendarNextOccurrenceIssue())
		}
		if next {
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: "options.returnNextInstance",
				Reason: "this node returned the next occurrence of a recurring event instead of the event itself, which this " +
					"server's node does not do; list the occurrences with Get Many and a time window instead, before activating",
			})
		}
		delete(options, "returnNextInstance")
		parameters["options"] = options
		issues = append(issues, calendarCollectionIssues(parameters, "options", calendarOptions["get"])...)
	case "delete":
		options := calendarOptionsCopy(parameters)
		if _, present := options["sendUpdates"]; present {
			delete(options, "sendUpdates")
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "options.sendUpdates",
				Reason: "n8n's Google Calendar never sent this setting with a delete, so Google decided who was emailed; it was not " +
					"carried, so this server's node deletes the same way. Set Send Updates again here to choose who is emailed",
			})
		}
		parameters["options"] = options
		issues = append(issues, calendarCollectionIssues(parameters, "options", calendarOptions["delete"])...)
	case "availability":
		if defaultWindow {
			setCalendarDefault(parameters, "timeMin", calendarDefaultNow)
			setCalendarDefault(parameters, "timeMax", calendarDefaultHourAhead)
		}
		issues = append(issues, calendarCollectionIssues(parameters, "options", calendarOptions["availability"])...)
	}
	return parameters, issues
}

func calendarOperationSupported(resource, operation string) bool {
	switch resource {
	case "event":
		switch operation {
		case "create", "get", "getAll", "update", "delete":
			return true
		}
	case "calendar":
		return operation == "availability"
	}
	return false
}

// calendarLocatorToKilas reads the calendar however a version stored it (a
// locator in any of n8n's modes, or a bare ID) as this node's By ID locator.
// Where n8n decoded the ID once before using it (calendarIDDecoded), because
// older versions saved it encoded, a fixed ID is decoded here.
func calendarLocatorToKilas(raw any, version float64) any {
	locator := map[string]any{"__rl": true, "mode": "id", "value": ""}
	switch typed := raw.(type) {
	case nil:
		return locator
	case string:
		locator["value"] = fromN8NValue(typed)
	case map[string]any:
		locator["value"] = fromN8NTree(typed["value"])
		if name, _ := typed["cachedResultName"].(string); name != "" {
			locator["cachedResultName"] = name
		}
	default:
		return fromN8NTree(raw)
	}
	if text, isText := locator["value"].(string); isText && calendarIDDecoded(version) && strings.Contains(text, "%") {
		if decoded, err := url.PathUnescape(text); err == nil {
			locator["value"] = decoded
		}
	}
	return locator
}

// setCalendarDefault writes n8n's default for a window bound the export left
// out. Only an absent key takes the default: n8n reads a bound saved as an
// empty string as no bound at all, and so does this server's node.
func setCalendarDefault(parameters map[string]any, key, template string) {
	if _, present := parameters[key]; present {
		return
	}
	parameters[key] = map[string]any{"mode": "expression", "value": template}
}

// calendarAlwaysDecoded stands for "decode at every version" where a version
// is expected: n8n's availability check decodes the calendar ID whatever its
// version.
const calendarAlwaysDecoded = -1

// calendarIDDecoded reports whether n8n decoded percent escapes in the
// calendar ID at this version (or calendarAlwaysDecoded).
func calendarIDDecoded(version float64) bool {
	return version == calendarAlwaysDecoded || (version > 0 && version < calendarRawPathIDsVersion)
}

func calendarLocatorIsExpression(raw any) bool {
	if locator, isMap := raw.(map[string]any); isMap {
		raw = locator["value"]
	}
	text, isText := raw.(string)
	return isText && strings.HasPrefix(text, "=")
}

// calendarNextOccurrenceIssue names the field n8n adds to a recurring event
// that this server's node does not.
func calendarNextOccurrenceIssue() Unsupported {
	return Unsupported{
		Severity: SeverityLossy, Field: "operation",
		Reason: "n8n added a nextOccurrence field to each recurring event it returned here, worked out from the event's " +
			"rule; this server's node returns events as Google sends them, so a later node reading nextOccurrence finds nothing",
	}
}

var calendarGuestFlags = []string{"guestsCanInviteOthers", "guestsCanModify", "guestsCanSeeOtherGuests"}

// calendarGuestFlagIssues drops a guest permission set to false. n8n sends
// these only when they are on, so off left Google's default (on a new event)
// or the event's own setting (on an update) in place; this server's node
// would send the false.
func calendarGuestFlagIssues(parameters map[string]any, collection string) []Unsupported {
	fields, _ := parameters[collection].(map[string]any)
	var issues []Unsupported
	var kept map[string]any
	for _, flag := range calendarGuestFlags {
		if value, isBool := fields[flag].(bool); !isBool || value {
			continue
		}
		if kept == nil {
			kept = make(map[string]any, len(fields))
			for key, value := range fields {
				kept[key] = value
			}
		}
		delete(kept, flag)
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: collection + "." + flag,
			Reason: "n8n sent this permission only when it was on, so off left Google's default or the event's own " +
				"setting in place; it was not carried, so this server's node does the same. Set it here to send it",
		})
	}
	if kept != nil {
		parameters[collection] = kept
	}
	return issues
}

// calendarOneSidedAllDayIssues names an all-day update that sets only one of
// start and end. n8n ignored All Day then and sent that time as a timed one;
// this server's node refuses the update.
func calendarOneSidedAllDayIssues(parameters map[string]any) []Unsupported {
	fields, _ := parameters["updateFields"].(map[string]any)
	if allDay, _ := fields["allday"].(string); allDay != "yes" {
		return nil
	}
	if isBlankText(fields["start"]) == isBlankText(fields["end"]) {
		return nil
	}
	return []Unsupported{{
		Severity: SeverityLossy, Field: "updateFields.allday",
		Reason: "with only one of Start and End set, n8n ignored All Day and moved that time as a timed one; this server's " +
			"node refuses an all-day update without both, so each run fails. Set both, or turn All Day off, before activating",
	}}
}

func calendarOptionsCopy(parameters map[string]any) map[string]any {
	options, _ := parameters["options"].(map[string]any)
	copied := make(map[string]any, len(options)+1)
	for key, value := range options {
		copied[key] = value
	}
	return copied
}

// calendarCollectionIssues names, and removes, every key of a collection this
// server's node does not read.
func calendarCollectionIssues(parameters map[string]any, collection string, supported map[string]bool) []Unsupported {
	values, _ := parameters[collection].(map[string]any)
	if len(values) == 0 {
		return nil
	}
	kept := make(map[string]any, len(values))
	var issues []Unsupported
	for _, key := range sortedKeys(values) {
		if supported[key] {
			kept[key] = values[key]
			continue
		}
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: collection + "." + key,
			Reason: fmt.Sprintf("the n8n Google Calendar setting %q has no equivalent in this server's Google Calendar node and was not carried", key),
		})
	}
	parameters[collection] = kept
	return issues
}

// googleCalendarToN8N writes the node in n8n's version 1.3 shape.
func googleCalendarToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters, _ := deepToN8NValue(node.Parameters).(map[string]any)
	if parameters == nil {
		parameters = map[string]any{}
	}
	var lossy []Lossy
	resource := stringParameter(node.Parameters, "resource")
	if resource == "" {
		resource = "event"
	}
	operation := stringParameter(node.Parameters, "operation")
	if operation == "" {
		operation = "create"
		if resource == "calendar" {
			operation = "availability"
		}
	}
	parameters["resource"] = resource
	parameters["operation"] = operation

	if calendar, present := node.Parameters["calendar"]; present {
		parameters["calendar"] = calendarLocatorToN8N(calendar)
	}

	switch operation {
	case "getAll":
		options, _ := parameters["options"].(map[string]any)
		copied := make(map[string]any, len(options)+1)
		for key, value := range options {
			copied[key] = value
		}
		expand := true
		if raw, present := copied["singleEvents"]; present {
			if flag, isBool := raw.(bool); isBool {
				expand = flag
			}
		}
		delete(copied, "singleEvents")
		copied["recurringEventHandling"] = "expand"
		if !expand {
			copied["recurringEventHandling"] = "first"
		}
		parameters["options"] = copied
		calendarOpenWindowToN8N(node.Parameters, parameters)
	case "availability":
		calendarOpenWindowToN8N(node.Parameters, parameters)
		// n8n decodes the ID here at every version, so a percent sign is
		// written escaped to arrive as itself.
		if locator, isMap := parameters["calendar"].(map[string]any); isMap {
			if text, isText := locator["value"].(string); isText && !strings.HasPrefix(text, "=") {
				locator["value"] = strings.ReplaceAll(text, "%", "%25")
			}
		}
	case "delete":
		if options, _ := node.Parameters["options"].(map[string]any); !isBlankText(options["sendUpdates"]) {
			lossy = append(lossy, Lossy{
				Severity: SeverityLossy, Field: "options.sendUpdates",
				Reason: "n8n's Google Calendar does not send this setting with a delete, so Google decides who is emailed there",
			})
		}
	case "create", "update":
		collection := "additionalFields"
		if operation == "update" {
			collection = "updateFields"
		}
		fields, _ := node.Parameters[collection].(map[string]any)
		for _, flag := range calendarGuestFlags {
			if value, isBool := fields[flag].(bool); isBool && !value {
				lossy = append(lossy, Lossy{
					Severity: SeverityLossy, Field: collection + "." + flag,
					Reason: "off is sent to Google here; n8n sends this permission only when it is on, so there off leaves " +
						"Google's default or the event's own setting in place",
				})
			}
		}
	}
	return parameters, lossy
}

// calendarOpenWindowToN8N writes a window bound left unset here as an empty
// string. n8n reads a present empty bound as no bound, as this server's node
// does, and fills only an absent one with its default.
func calendarOpenWindowToN8N(source, parameters map[string]any) {
	for _, key := range []string{"timeMin", "timeMax"} {
		if isBlankText(source[key]) {
			parameters[key] = ""
		}
	}
}

// googleCalendarMinimumExportVersion raises an event operation whose calendar
// ID holds a percent sign to 1.4, the version that uses the ID as written:
// 1.3 would decode it into another ID. (The availability check decodes at
// every version, and is written escaped instead.)
func googleCalendarMinimumExportVersion(node workflow.Node) float64 {
	operation := stringParameter(node.Parameters, "operation")
	if operation == "availability" || (operation == "" && stringParameter(node.Parameters, "resource") == "calendar") {
		return 0
	}
	value := node.Parameters["calendar"]
	if locator, isMap := value.(map[string]any); isMap {
		if expression.IsExpression(locator) {
			return 0
		}
		value = locator["value"]
	}
	if text, isText := value.(string); isText && strings.Contains(text, "%") {
		return calendarRawPathIDsVersion
	}
	return 0
}

// calendarLocatorToN8N writes the calendar as n8n's locator in its By ID mode.
func calendarLocatorToN8N(raw any) any {
	locator := map[string]any{"__rl": true, "mode": "id", "value": ""}
	switch typed := raw.(type) {
	case string:
		locator["value"] = typed
	case map[string]any:
		if expression.IsExpression(typed) {
			locator["value"] = toN8NValue(typed)
			return locator
		}
		locator["value"] = deepToN8NValue(typed["value"])
		if name, _ := typed["cachedResultName"].(string); name != "" {
			locator["cachedResultName"] = name
		}
	}
	return locator
}
