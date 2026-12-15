package nodes

import (
	"fmt"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Google Calendar and Google Docs tools are those nodes offered to an AI
// Agent (tool_form.go has the table rows; there is no tool-specific
// executor). What the model may fill is what the base node calls a value; what
// kind of call the tool makes is the author's.
//
// Calendar. Its resource and operation are the author's, and so is Modify on
// an update: whether a change reaches one occurrence or the whole series is
// the reach of the call, not a value in it. Which calendar is not: a
// credential already bounds what the tool reaches, and an agent that books
// into the calendar a person names is the usual reason to have the tool. The
// event, its times, its text, its attendees and the window a read covers are
// the model's to supply.
//
// Docs. Its resource and operation are the author's, and on an update so is
// the shape of every edit: the list of actions, each one's kind (insert,
// replace all, delete) and the object it works on, where it goes (the
// segment and how the location is chosen), whether a replacement matches
// case, and the span a delete removes. The model supplies the words an edit
// writes or looks for, and the index text or a page break is inserted at.
// Which document is the model's: a link a person pastes is the usual input.

const (
	// GoogleCalendarToolNodeType is the Google Calendar node as an AI
	// Agent's tool.
	GoogleCalendarToolNodeType = "kilasflow.googleCalendarTool"
	// GoogleDocsToolNodeType is the Google Docs node as an AI Agent's tool.
	GoogleDocsToolNodeType = "kilasflow.googleDocsTool"
)

// calendarToolStructuralKeys are the Calendar tool's author-only parameters
// besides resource and operation.
var calendarToolStructuralKeys = []string{"modifyTarget"}

// docsToolModelActionFields are the only fields of a Docs update action the
// model may supply, through $fromAI or another expression. Every other field
// of an action decides what the edit is.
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
// agent do. It answers nil for a type that is not a tool form. The importer
// uses it to report what the node would refuse.
func CheckToolForm(toolType string, parameters map[string]any) error {
	form, known := toolFormFor(toolType)
	if !known {
		return nil
	}
	judged := make(map[string]any, len(parameters))
	for key, value := range parameters {
		if key != "toolName" && key != "toolDescription" {
			judged[key] = value
		}
	}
	return checkToolFormParameters(form, judged)
}

// validateGoogleDocsTool is the Docs tool form's own rule: the shape of the
// update's actions is the author's.
func validateGoogleDocsTool(n workflow.Node) error {
	raw, present := n.Parameters["actionsUi"]
	if !present || raw == nil {
		return nil
	}
	refuse := func(key, what string) error {
		return &ToolFormParameterError{Key: key, Reason: fmt.Sprintf("%s %s, so the workflow author sets it: it cannot call "+
			"$fromAI, be an expression or hold {{ }}. Only an action's text, its replacement text and the index it inserts at "+
			"are the model's: write those as {{ $fromAI('key', 'what it is') }}", key, what)}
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
	for index, entry := range entries {
		key := fmt.Sprintf("actionsUi.actionFields[%d]", index)
		fields, ok := plainSheetsMap(entry)
		if !ok {
			return refuse(key, "is one edit the tool makes")
		}
		for _, field := range sortedParameterKeys(fields) {
			if !docsToolModelActionFields[field] && authorChoiceIsOpen(fields[field]) {
				return refuse(key+"."+field, "decides what kind of edit this is or where it goes")
			}
		}
	}
	return nil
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
