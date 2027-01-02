package nodes

import (
	"errors"
	"fmt"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Google Calendar and Google Docs tools are those nodes offered to an AI
// Agent (tool_form.go has the table rows; there is no tool-specific
// executor). What the model may fill is what the base node calls a value; what
// kind of call the tool makes is the author's.
//
// Calendar. Its resource and operation are the author's, and so is Modify on
// an update. The event ID is the model's, so Modify alone does not bound the
// reach: on a tool call that changes one occurrence (an update left at
// Occurrence, or any delete) the executor reads the event first and refuses
// a series' master, whose change would reach every occurrence. Which
// calendar is the model's: a credential already bounds what the tool
// reaches, and an agent that books into the calendar a person names is the
// usual reason to have the tool. The shape of the call is the author's too:
// Additional Fields, Update Fields and Options are objects the author writes,
// and so are Reminders, Conference Data, the attendee list's add-or-replace
// mode, whether Google sends updates, whether and how the event repeats, its
// visibility and what its guests may do. An update's Attendees field replaces
// the guest list, so on an update the model's guests go through Attendees
// (add or replace) instead. The event's own values (its times,
// title, description, place and the addresses invited) and the window a read
// covers are the model's to supply.
//
// Docs. Its resource and operation are the author's, and on an update so is
// the shape of every edit: the list of actions, each one's kind (insert,
// replace all, delete) and the object it works on, where it goes (the
// segment and how the location is chosen), whether a replacement matches
// case, the text a replace-all looks for, and the span a delete removes. The
// model supplies the words an insert writes, a replacement's new text, and
// the index text or a page break is inserted at.
// Which document is the model's: a link a person pastes is the usual input.
//
// Tasks. Its resource and operation are the author's, and so is which fields
// a call sends: Additional Fields and Update Fields are objects the author
// writes. Each field's value (a title, notes, a due date, whether it is done,
// where it goes) is the model's to fill, and so are the task list and the
// task, as with Calendar's calendar and event.

const (
	// GoogleCalendarToolNodeType is the Google Calendar node as an AI
	// Agent's tool.
	GoogleCalendarToolNodeType = "kilasflow.googleCalendarTool"
	// GoogleDocsToolNodeType is the Google Docs node as an AI Agent's tool.
	GoogleDocsToolNodeType = "kilasflow.googleDocsTool"
	// GoogleTasksToolNodeType is the Google Tasks node as an AI Agent's tool.
	GoogleTasksToolNodeType = "kilasflow.googleTasksTool"
)

// calendarToolStructuralKeys are the Calendar tool's author-only parameters
// besides resource and operation.
var calendarToolStructuralKeys = []string{"authentication", "modifyTarget"}

// docsToolModelActionFields are the only fields of a Docs update action the
// model may supply, through $fromAI or another expression, and text only on
// an insert: a replace-all's text is what it looks for. Every other field of
// an action decides what the edit is.
var docsToolModelActionFields = map[string]bool{"text": true, "replaceText": true, "index": true}

// ToolFormParameterError is a tool form's refusal of one parameter. Key is
// the parameter, dotted and indexed into a nested one.
type ToolFormParameterError struct {
	Key    string
	Reason string
}

func (refusal *ToolFormParameterError) Error() string { return refusal.Reason }

// CheckToolForm runs a tool form's own and generic parameter rules (author-only
// keys, no $fromAI in plain text) over a configuration, as validation and the
// agent do, and answers the first refusal. It answers nil for a type that is
// not a tool form.
func CheckToolForm(toolType string, parameters map[string]any) error {
	if refusals := ToolFormRefusals(toolType, parameters); len(refusals) > 0 {
		return refusals[0]
	}
	return nil
}

// ToolFormRefusals is every refusal CheckToolForm's rules give, one per
// parameter, so the importer can report each. It answers nil for a type that
// is not a tool form.
func ToolFormRefusals(toolType string, parameters map[string]any) []error {
	form, known := toolFormFor(toolType)
	if !known {
		return nil
	}
	return toolFormRefusalList(form, judgedToolParameters(parameters))
}

// ToolFormFromAIRefusal is what activation says of a tool form's $fromAI
// calls: one that cannot build a schema, or one key declared two ways. Nil
// when neither, or for a type that is not a tool form.
func ToolFormFromAIRefusal(toolType string, parameters map[string]any) error {
	if _, known := toolFormFor(toolType); !known {
		return nil
	}
	if err := validateToolFromAI(workflow.Node{Parameters: parameters}); err != nil {
		return err
	}
	return ai.CheckFromAIConsistent(parameters)
}

// judgedToolParameters is a configuration without the tool's own naming,
// which is text for the model and never filled.
func judgedToolParameters(parameters map[string]any) map[string]any {
	judged := make(map[string]any, len(parameters))
	for key, value := range parameters {
		if key != "toolName" && key != "toolDescription" {
			judged[key] = value
		}
	}
	return judged
}

// toolFormMarkerHint is how a model value is written inside an object
// parameter: as the expression marker, since text there, {{ }} included, is
// stored and sent as text.
const toolFormMarkerHint = `{"mode": "expression", "value": "{{ $fromAI('key', 'what it is') }}"}`

// validateGoogleDocsTool is the Docs tool form's own rule: the shape of the
// update's actions is the author's, and so is the text a replace-all looks
// for. It names every field it refuses.
func validateGoogleDocsTool(n workflow.Node) error {
	raw, present := n.Parameters["actionsUi"]
	if !present || raw == nil {
		return nil
	}
	refuse := func(key, what string) error {
		return &ToolFormParameterError{Key: key, Reason: fmt.Sprintf("%s %s, so the workflow author sets it: it cannot call "+
			"$fromAI, be an expression or hold {{ }}. Only an insert's text, a replacement's new text and the index it "+
			"inserts at are the model's: write each of those, inside Actions, as %s", key, what, toolFormMarkerHint)}
	}
	// An object written out, or JSON text an editor stored, with nothing in
	// either that a model or upstream data could choose.
	actions, ok := plainSheetsMap(raw)
	if !ok {
		text, isText := raw.(string)
		if isText && !authorChoiceIsOpen(text) {
			actions, ok = jsonCollection(text).(map[string]any)
		}
		if !ok {
			return refuse("actionsUi", "is the list of edits the tool makes")
		}
	}
	list, present := actions["actionFields"]
	if !present || list == nil {
		return nil
	}
	entries, ok := list.([]any)
	if !ok {
		return refuse("actionsUi.actionFields", "is the list of edits the tool makes")
	}
	var refusals []error
	for index, entry := range entries {
		key := fmt.Sprintf("actionsUi.actionFields[%d]", index)
		fields, ok := plainSheetsMap(entry)
		if !ok {
			refusals = append(refusals, refuse(key, "is one edit the tool makes"))
			continue
		}
		// The executor reads the kind trimmed, as written otherwise.
		replaceAll := strings.TrimSpace(textValue(fields["action"], "")) == "replaceAll"
		for _, field := range sortedParameterKeys(fields) {
			value := fields[field]
			switch {
			case replaceAll && field == "text":
				// A literal such as {{client}} is the usual thing to look for,
				// so only what would be evaluated is refused.
				if docsTextIsEvaluated(value) {
					refusals = append(refusals, refuse(key+"."+field, "is the text a replace-all looks for, which decides what the edit reaches"))
				}
			case !docsToolModelActionFields[field] && authorChoiceIsOpen(value):
				refusals = append(refusals, refuse(key+"."+field, "decides what kind of edit this is or where it goes"))
			}
		}
	}
	return errors.Join(refusals...)
}

// docsTextIsEvaluated reports whether a Docs action's text would be evaluated
// rather than sent as written: an expression marker, n8n's = marker on a
// template (which the Workspace nodes evaluate), or a $fromAI call.
func docsTextIsEvaluated(value any) bool {
	if holdsExpressionMarker(value) || holdsFromAIText(value) {
		return true
	}
	text, isText := value.(string)
	template, marked := strings.CutPrefix(text, "=")
	return isText && marked && strings.Contains(template, "{{")
}

// calendarToolAuthorFields are the fields of an event collection that are the
// author's, with what each decides. The recurrence keys (n8n's misspelt
// repeatFrecuency and the corrected spelling, which the executor reads too)
// would let the model start a series or turn one event into a series; the
// visibility and the guests' permissions decide who sees and changes it.
var calendarToolAuthorFields = []struct{ key, what string }{
	{"rrule", "decides whether the event repeats"},
	{"repeatFrecuency", "decides whether the event repeats"},
	{"repeatFrequency", "decides whether the event repeats"},
	{"repeatHowManyTimes", "decides how often the event repeats"},
	{"repeatUntil", "decides how long the event repeats"},
	{"visibility", "decides who can see the event"},
	{"guestsCanInviteOthers", "decides what the guests may do"},
	{"guestsCanModify", "decides what the guests may do"},
	{"guestsCanSeeOtherGuests", "decides what the guests may do"},
}

// calendarToolCollections are the Calendar tool's object parameters, which
// the author writes as objects. Its keys say which of their fields are the
// author's too.
var calendarToolCollections = []string{"additionalFields", "updateFields", "options"}

// validateGoogleCalendarTool is the Calendar tool form's own rule: the
// collections and nested objects that shape the call are the author's, as are
// the attendee list's add-or-replace mode and whether Google sends updates.
// The model fills leaf values only. It names every field it refuses.
func validateGoogleCalendarTool(n workflow.Node) error {
	var refusals []error
	refuse := func(key, what string) {
		refusals = append(refusals, &ToolFormParameterError{Key: key, Reason: fmt.Sprintf("%s %s, so the workflow author "+
			"writes it: it cannot call $fromAI, be an expression or hold {{ }}. The model fills the event's own values "+
			"(its times, title, description, place and the addresses invited): write each of those as %s", key, what, toolFormMarkerHint)})
	}
	// authorObject is a nested object the author wrote, as an object or as
	// JSON text an editor stored, with nothing in the text a model or
	// upstream data could choose.
	authorObject := func(raw any) (map[string]any, bool) {
		if object, ok := plainSheetsMap(raw); ok {
			return object, true
		}
		if text, isText := raw.(string); isText && !authorChoiceIsOpen(text) {
			object, ok := jsonCollection(text).(map[string]any)
			return object, ok
		}
		return nil, false
	}
	if raw, present := n.Parameters["remindersUi"]; present && raw != nil && authorChoiceIsOpen(raw) {
		refuse("remindersUi", "is the event's reminders")
	}
	for _, collection := range calendarToolCollections {
		raw, present := n.Parameters[collection]
		if !present || raw == nil {
			continue
		}
		fields, ok := plainSheetsMap(raw)
		if !ok {
			refuse(collection, "is the set of fields the call sends")
			continue
		}
		if authorChoiceIsOpen(fields["sendUpdates"]) {
			refuse(collection+".sendUpdates", "decides whether Google mails the guests")
		}
		if value, present := fields["conferenceDataUi"]; present && value != nil && authorChoiceIsOpen(value) {
			refuse(collection+".conferenceDataUi", "decides whether the event gets a conference")
		}
		for _, field := range calendarToolAuthorFields {
			if authorChoiceIsOpen(fields[field.key]) {
				refuse(collection+"."+field.key, field.what)
			}
		}
		// An update sends Attendees as the whole guest list, which replaces
		// the event's guests; the model adds its guests through Attendees
		// (add or replace) left at add.
		if collection == "updateFields" && authorChoiceIsOpen(fields["attendees"]) {
			refuse(collection+".attendees", "replaces the event's whole guest list on an update (to let the model add "+
				"guests, set attendeesUi's mode to add and give the model its attendees)")
		}
		raw, present = fields["attendeesUi"]
		if !present || raw == nil {
			continue
		}
		key := collection + ".attendeesUi"
		attendees, ok := authorObject(raw)
		if !ok {
			refuse(key, "decides whether the guests are added to or replaced")
			continue
		}
		values, present := attendees["values"]
		if !present || values == nil {
			continue
		}
		entry, ok := plainSheetsMap(values)
		if !ok {
			refuse(key+".values", "decides whether the guests are added to or replaced")
			continue
		}
		if authorChoiceIsOpen(entry["mode"]) {
			refuse(key+".values.mode", "decides whether the guests are added to or replaced")
		}
	}
	return errors.Join(refusals...)
}

// tasksToolCollections are the Tasks tool's object parameters, which the
// author writes as objects.
var tasksToolCollections = []string{"additionalFields", "updateFields"}

// validateGoogleTasksTool is the Tasks tool form's own rule: which fields a
// call sends is the author's, so each collection is an object written out,
// and the model fills the values inside it. It names every field it refuses.
func validateGoogleTasksTool(n workflow.Node) error {
	var refusals []error
	for _, collection := range tasksToolCollections {
		raw, present := n.Parameters[collection]
		if !present || raw == nil {
			continue
		}
		if _, ok := plainSheetsMap(raw); ok {
			continue
		}
		refusals = append(refusals, &ToolFormParameterError{Key: collection, Reason: fmt.Sprintf("%s is the set of fields "+
			"the call sends, so the workflow author writes it as an object: it cannot call $fromAI, be an expression or "+
			"hold {{ }}. The model fills each field's value: write each of those, inside %s, as %s", collection, collection, toolFormMarkerHint)})
	}
	return errors.Join(refusals...)
}

// refuseWorkspaceToolRun is the executor's own check of a tool call, made
// before anything is sent to Google: the agent has validated the form
// already, and the executor does not take its word.
func refuseWorkspaceToolRun(toolType string, ir workflow.IRNode) error {
	if err := CheckToolForm(toolType, ir.Parameters); err != nil {
		return fmt.Errorf("node %q: %w", ir.Name, err)
	}
	return nil
}
