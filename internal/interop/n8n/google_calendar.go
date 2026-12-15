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
// export writes: version 1.3's shape, which 1.4 reads unchanged.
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

	parameters["calendar"] = calendarLocatorToKilas(node.Parameters["calendar"], version)
	if options, isMap := parameters["options"].(map[string]any); isMap {
		// The zone pickers are locators too; this node names a zone by its name.
		for _, key := range []string{"timeZone", "timezone"} {
			if zone, present := options[key]; present {
				options[key] = calendarLocatorToKilas(zone, calendarRawPathIDsVersion)
			}
		}
	}

	defaultWindow := version == 0 || version >= calendarWindowVersion
	switch operation {
	case "create":
		if defaultWindow {
			setCalendarDefault(parameters, "start", calendarDefaultNow)
			setCalendarDefault(parameters, "end", calendarDefaultHourAhead)
		}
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
		if next, _ := options["returnNextInstance"].(bool); next {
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
// Before 1.4 n8n decoded the ID once before using it, because older versions
// saved it encoded, so a fixed ID from those versions is decoded here.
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
	if text, isText := locator["value"].(string); isText && version > 0 && version < calendarRawPathIDsVersion && strings.Contains(text, "%") {
		if decoded, err := url.PathUnescape(text); err == nil {
			locator["value"] = decoded
		}
	}
	return locator
}

// setCalendarDefault writes n8n's default for a window bound the export left
// out.
func setCalendarDefault(parameters map[string]any, key, template string) {
	if value, present := parameters[key]; present && value != nil {
		if text, isText := value.(string); !isText || strings.TrimSpace(text) != "" {
			return
		}
	}
	parameters[key] = map[string]any{"mode": "expression", "value": template}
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
		lossy = append(lossy, calendarOpenWindowLossy(node.Parameters, "a week ahead")...)
	case "availability":
		lossy = append(lossy, calendarOpenWindowLossy(node.Parameters, "an hour ahead")...)
	}
	return parameters, lossy
}

// calendarOpenWindowLossy names a window bound left unset. Unset here means no
// bound; n8n's version 1.3 fills an empty one with its default.
func calendarOpenWindowLossy(parameters map[string]any, ahead string) []Lossy {
	var lossy []Lossy
	for _, key := range []string{"timeMin", "timeMax"} {
		if !isBlankText(parameters[key]) {
			continue
		}
		fallback := "now"
		if key == "timeMax" {
			fallback = ahead
		}
		lossy = append(lossy, Lossy{
			Severity: SeverityLossy, Field: key,
			Reason: fmt.Sprintf("unset here, so there is no bound; n8n's Google Calendar fills an empty %s with %s", key, fallback),
		})
	}
	return lossy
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
