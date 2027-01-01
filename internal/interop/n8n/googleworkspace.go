package n8n

import (
	"fmt"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Google Calendar, its trigger and Google Docs (FEAT-2m24nh). The native nodes
// read n8n's own resource, operation and parameter names, so the translators
// carry the parameters across as they are and write down the defaults an
// export leaves out. What a native node does not implement never reaches it:
// an operation, an action or a field outside its list makes the source node
// arrive as the unsupported placeholder with the reason naming it, because an
// event sent without its attendees or a document edited differently is worse
// than one that is not.

// The canonical types, mirrored from the nodes package for the reason every
// other type here is: the adapter must not depend on the node pack.
// TestGoogleWorkspaceImportAgreesWithTheNodes keeps the two in step.
const (
	GoogleCalendarNodeType        = "kilasflow.googleCalendar"
	GoogleCalendarTriggerNodeType = "kilasflow.googleCalendarTrigger"
	GoogleDocsNodeType            = "kilasflow.googleDocs"
	// The two nodes' agent-tool forms (tool_forms.go).
	GoogleCalendarToolNodeType = "kilasflow.googleCalendarTool"
	GoogleDocsToolNodeType     = "kilasflow.googleDocsTool"
)

const googleWorkspaceRefusalTail = "; it was imported as an unsupported placeholder so the workflow does not change a calendar or a document other than how it was written to"

// --- Google Calendar --------------------------------------------------------------

// googleCalendarOperations are the resource and operation pairs the native
// node runs.
var googleCalendarOperations = map[string]map[string]bool{
	"event":    {"create": true, "get": true, "getAll": true, "update": true, "delete": true},
	"calendar": {"availability": true},
}

// n8n's default operation for each Calendar resource.
var googleCalendarDefaultOperation = map[string]string{"event": "create", "calendar": "availability"}

// The fields and options the native node applies, by the collection n8n keeps
// them in.
var (
	googleCalendarEventFields = map[string]bool{
		"summary": true, "description": true, "location": true, "allday": true, "attendees": true,
		"color": true, "conferenceDataUi": true, "guestsCanInviteOthers": true, "guestsCanModify": true,
		"guestsCanSeeOtherGuests": true, "maxAttendees": true, "repeatFrecuency": true,
		"repeatHowManyTimes": true, "repeatUntil": true, "rrule": true, "sendUpdates": true,
		"showMeAs": true, "visibility": true, "timezone": true,
		// The spellings the native node also reads, for a workflow authored
		// here before it took n8n's (repeatFrecuency, showMeAs).
		"repeatFrequency": true, "showMeAsAvailable": true,
	}
	googleCalendarCreateFields = withKeys(googleCalendarEventFields, "id")
	googleCalendarUpdateFields = withKeys(googleCalendarEventFields, "start", "end", "attendeesUi")
	googleCalendarOptions      = map[string]map[string]bool{
		"get": {"maxAttendees": true, "timeZone": true},
		"getAll": {
			"query": true, "singleEvents": true, "recurringEventHandling": true, "orderBy": true,
			"showDeleted": true, "showHiddenInvitations": true, "iCalUID": true, "updatedMin": true,
			"maxAttendees": true, "timeZone": true, "timeMin": true, "timeMax": true, "fields": true,
		},
		"delete":       {"sendUpdates": true},
		"availability": {"outputFormat": true, "timezone": true, "timeZone": true},
	}
)

func withKeys(base map[string]bool, keys ...string) map[string]bool {
	out := make(map[string]bool, len(base)+len(keys))
	for key := range base {
		out[key] = true
	}
	for _, key := range keys {
		out[key] = true
	}
	return out
}

func refuseUnsupportedGoogleCalendar(node Node) string {
	const runs = "it creates, gets, lists, updates and deletes events and checks a calendar's availability"
	resource, resourceIsExpression := chatSelector(node, "resource", "event")
	if resourceIsExpression {
		return ""
	}
	if _, known := googleCalendarOperations[resource]; !known {
		return fmt.Sprintf("this Google Calendar node works on the %s resource, which KilasFlow's Google Calendar node does not: %s", resource, runs) + googleWorkspaceRefusalTail
	}
	operation, operationIsExpression := chatSelector(node, "operation", googleCalendarDefaultOperation[resource])
	if operationIsExpression {
		return ""
	}
	if !googleCalendarOperations[resource][operation] {
		return fmt.Sprintf("this Google Calendar node runs %s: %s, which KilasFlow's Google Calendar node does not: %s", resource, operation, runs) + googleWorkspaceRefusalTail
	}
	var unknown []string
	switch operation {
	case "create":
		unknown = unknownKeys(node.Parameters["additionalFields"], googleCalendarCreateFields)
	case "update":
		unknown = unknownKeys(node.Parameters["updateFields"], googleCalendarUpdateFields)
	}
	for _, key := range unknownKeys(node.Parameters["options"], googleCalendarOptions[operation]) {
		unknown = append(unknown, "options."+key)
	}
	if len(unknown) > 0 {
		return "this Google Calendar node sets " + strings.Join(unknown, ", ") + ", which KilasFlow's Google Calendar node does not implement" + googleWorkspaceRefusalTail
	}
	return ""
}

func googleCalendarToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, _ := packToKilas(node)
	if parameters == nil {
		parameters = map[string]any{}
	}
	// The defaults an export leaves out, written down, so the native node does
	// not depend on having n8n's.
	resource := defaultString(stringParameter(node.Parameters, "resource"), "event")
	if _, present := parameters["resource"]; !present {
		parameters["resource"] = resource
	}
	if _, present := parameters["operation"]; !present {
		if operation, known := googleCalendarDefaultOperation[resource]; known {
			parameters["operation"] = operation
		}
	}
	issues := make([]Unsupported, 0)
	operation, _ := parameters["operation"].(string)
	if resource == "event" && operation == "getAll" && node.TypeVersion >= 1.3 {
		// From 1.3, n8n's Get Many reads After and Before from their own
		// parameters, defaulting to now and a week from now, and expands
		// recurring events unless told otherwise. An export leaves all three
		// out at those defaults; without them the native node would list the
		// calendar from its first event, series unexpanded.
		if _, present := parameters["timeMin"]; !present {
			parameters["timeMin"] = "={{ $now }}"
		}
		if _, present := parameters["timeMax"]; !present {
			parameters["timeMax"] = "={{ $now.plus({ week: 1 }) }}"
		}
		options, _ := parameters["options"].(map[string]any)
		if options == nil {
			options = map[string]any{}
		}
		if _, present := options["recurringEventHandling"]; !present {
			options["recurringEventHandling"] = "expand"
		}
		parameters["options"] = options
	}
	// n8n's Get Many option "fields" narrows Google's answer; the node answers
	// every field, which is more, never less.
	if options, ok := parameters["options"].(map[string]any); ok {
		if _, set := options["fields"]; set {
			kept := make(map[string]any, len(options))
			for key, value := range options {
				if key != "fields" {
					kept[key] = value
				}
			}
			parameters["options"] = kept
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "options.fields",
				Reason: "this server's Google Calendar node answers every field of an event rather than the ones the Fields option named",
			})
		}
	}
	return parameters, issues
}

// googleCalendarToN8N writes n8n's node. A Get Many here with no After or
// Before, or no Recurring Event Handling, means "unbounded" and "as
// Single Events says"; n8n 1.3 and later read the same absence as now, a
// week from now and "expand", so the export writes them down.
func googleCalendarToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters, lossy := packToN8N(node)
	if parameters == nil {
		parameters = map[string]any{}
	}
	resource := defaultString(stringOf(parameters["resource"]), "event")
	operation := defaultString(stringOf(parameters["operation"]), googleCalendarDefaultOperation[resource])
	if googleCalendarOperations[resource][operation] {
		keepRead(parameters, nil, map[string]map[string]bool{"options": googleCalendarOptions[operation]})
	}
	if resource != "event" || operation != "getAll" {
		return parameters, lossy
	}
	for _, bound := range []string{"timeMin", "timeMax"} {
		if _, present := parameters[bound]; !present {
			parameters[bound] = ""
		}
	}
	options, _ := parameters["options"].(map[string]any)
	if options == nil {
		options = map[string]any{}
	}
	if _, present := options["recurringEventHandling"]; !present {
		single, _ := options["singleEvents"].(bool)
		if single || stringOf(options["orderBy"]) == "startTime" {
			options["recurringEventHandling"] = "expand"
		} else {
			// n8n's First Occurrence lists each series once, as the node
			// does, but also drops a series made before After.
			options["recurringEventHandling"] = "first"
			lossy = append(lossy, Lossy{
				Severity: SeverityLossy, Field: "options.recurringEventHandling",
				Reason: "n8n lists each recurring series once only as First occurrence, which also leaves out a series created before After",
			})
		}
	}
	parameters["options"] = options
	return parameters, lossy
}

func stringOf(value any) string {
	text, _ := value.(string)
	return text
}

// googleCalendarTriggerEvents are the events the native trigger watches.
var googleCalendarTriggerEvents = map[string]bool{
	"eventCreated": true, "eventUpdated": true, "eventCancelled": true, "eventStarted": true, "eventEnded": true,
}

func refuseUnsupportedGoogleCalendarTrigger(node Node) string {
	event, expression := chatSelector(node, "triggerOn", "")
	if expression || event == "" {
		return ""
	}
	if !googleCalendarTriggerEvents[event] {
		return fmt.Sprintf("this Google Calendar Trigger fires on %s, which KilasFlow's trigger does not watch", event) + googleWorkspaceRefusalTail
	}
	if unknown := unknownKeys(node.Parameters["options"], map[string]bool{"matchTerm": true}); len(unknown) > 0 {
		return "this Google Calendar Trigger sets options." + strings.Join(unknown, ", options.") + ", which KilasFlow's trigger does not implement" + googleWorkspaceRefusalTail
	}
	return ""
}

// --- Google Docs ------------------------------------------------------------------

var (
	googleDocsOperations = map[string]bool{"create": true, "get": true, "update": true}
	googleDocsActions    = map[string]map[string]bool{
		"insert":     {"text": true, "pageBreak": true},
		"replaceAll": {"text": true},
		"delete":     {"contentRange": true},
	}
)

func refuseUnsupportedGoogleDocs(node Node) string {
	const runs = "it creates, gets and updates documents"
	// An export leaves the selector out at its default, so the service-account
	// credential it names says the same.
	_, serviceAccount := node.Credentials["googleApi"]
	if authentication, expression := chatSelector(node, "authentication", "oAuth2"); serviceAccount || (!expression && authentication == "serviceAccount") {
		return "this Google Docs node signs in with a Google service account, and KilasFlow's Google Docs node signs in with OAuth2 (googleDocsOAuth2Api)" + googleWorkspaceRefusalTail
	}
	resource, resourceIsExpression := chatSelector(node, "resource", "document")
	if resourceIsExpression {
		return ""
	}
	if resource != "document" {
		return fmt.Sprintf("this Google Docs node works on the %s resource, which KilasFlow's Google Docs node does not: %s", resource, runs) + googleWorkspaceRefusalTail
	}
	operation, operationIsExpression := chatSelector(node, "operation", "create")
	if operationIsExpression {
		return ""
	}
	if !googleDocsOperations[operation] {
		return fmt.Sprintf("this Google Docs node runs %s, which KilasFlow's Google Docs node does not: %s", operation, runs) + googleWorkspaceRefusalTail
	}
	if operation != "update" {
		return ""
	}
	actions, _ := node.Parameters["actionsUi"].(map[string]any)
	list, _ := actions["actionFields"].([]any)
	for index, entry := range list {
		action, _ := entry.(map[string]any)
		verb, _ := action["action"].(string)
		object, _ := action["object"].(string)
		if _, present := action["object"]; !present {
			// An export leaves Object out at its default.
			object = "text"
		}
		if strings.HasPrefix(verb, "=") || strings.HasPrefix(object, "=") {
			continue
		}
		if !googleDocsActions[verb][object] {
			return fmt.Sprintf("action %d of this Google Docs node is %s %s, which KilasFlow's Google Docs node does not send: "+
				"it inserts text and page breaks, replaces text and deletes a content range", index+1, verb, object) + googleWorkspaceRefusalTail
		}
	}
	if unknown := unknownKeys(node.Parameters["updateFields"], map[string]bool{"writeControlObject": true}); len(unknown) > 0 {
		return "this Google Docs node sets updateFields." + strings.Join(unknown, ", updateFields.") + ", which KilasFlow's Google Docs node does not implement" + googleWorkspaceRefusalTail
	}
	return ""
}

func googleDocsToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, _ := packToKilas(node)
	if parameters == nil {
		parameters = map[string]any{}
	}
	if _, present := parameters["resource"]; !present {
		parameters["resource"] = "document"
	}
	if _, present := parameters["operation"]; !present {
		parameters["operation"] = "create"
	}
	// One way to sign in here, so the selector has nothing to select.
	delete(parameters, "authentication")
	return parameters, nil
}

// googleDocsToN8N writes n8n's node: the parameters as they are, signed in
// with OAuth2, which is not n8n's default for this node.
func googleDocsToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters, _ := packToN8N(node)
	if parameters == nil {
		parameters = map[string]any{}
	}
	parameters["authentication"] = "oAuth2"
	rowsToN8N(parameters, node.Parameters, map[string]string{"actionsUi": "actionFields", "updateFields": "writeControlObject"})
	var lossy []Lossy
	actions, _ := parameters["actionsUi"].(map[string]any)
	list, _ := actions["actionFields"].([]any)
	for index, entry := range list {
		action, _ := entry.(map[string]any)
		if stringOf(action["action"]) == "delete" && stringOf(action["object"]) == "contentRange" {
			lossy = append(lossy, Lossy{
				Severity: SeverityLossy, Field: fmt.Sprintf("actionsUi.actionFields[%d]", index),
				Reason: "n8n's Google Docs node has no action that deletes a content range; n8n will not send this action",
			})
		}
	}
	return parameters, lossy
}
