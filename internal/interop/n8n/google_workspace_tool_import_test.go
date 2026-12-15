package n8n_test

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Google Calendar and Google Docs tools. Every fixture here is a synthetic
// workflow written for these tests.

// workspaceTool is one n8n tool node named Tool, of the given type and
// version, with the parameters given as raw JSON.
func workspaceTool(nodeType string, version float64, parameters string) string {
	return `{"id":"d","name":"Tool","type":"n8n-nodes-base.` + nodeType + `","typeVersion":` + jsonNumber(version) +
		`,"position":[400,200],"parameters":` + parameters + `}`
}

func importWorkspaceTool(t *testing.T, nodeType string, version float64, parameters string) (workflow.Node, n8n.ImportResult) {
	t.Helper()
	result := importFixture(t, agentWithTool(workspaceTool(nodeType, version, parameters)))
	return nodeByName(result.Document, "Tool"), result
}

func exportedTool(t *testing.T, result n8n.ImportResult) n8n.Node {
	t.Helper()
	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	for _, candidate := range exported.Document.Nodes {
		if candidate.Name == "Tool" {
			return candidate
		}
	}
	t.Fatal("the tool is not in the export")
	return n8n.Node{}
}

// The shapes a Calendar tool arrives in: each operation, with the model
// filling what it usually fills, including the calendar.
var calendarToolShapes = []struct {
	name      string
	version   float64
	operation string
	params    string
}{
	{"get many", 1.3, "getAll", `{"operation":"getAll",
	  "calendar":{"__rl":true,"mode":"id","value":"={{ $fromAI('calendar', 'which calendar', 'string') }}"},
	  "returnAll":"={{ $fromAI('all', 'list every event', 'boolean') }}","limit":"={{ $fromAI('limit', 'how many', 'number') }}",
	  "timeMin":"={{ $fromAI('after', 'window start', 'string') }}","timeMax":"={{ $fromAI('before', 'window end', 'string') }}",
	  "options":{"orderBy":"startTime","recurringEventHandling":"expand","timeZone":"Asia/Jakarta"},
	  "descriptionType":"manual","toolDescription":"Lists the events in a window"}`},
	{"create by default", 1.2, "create", `{
	  "calendar":{"__rl":true,"mode":"list","value":"team@example.test","cachedResultName":"Team"},
	  "start":"={{ $fromAI('start', 'when it starts', 'string') }}","end":"={{ $fromAI('end', 'when it ends', 'string') }}",
	  "useDefaultReminders":"={{ $fromAI('reminders', 'keep the default reminders', 'boolean') }}",
	  "additionalFields":{"summary":"={{ $fromAI('title', 'the title', 'string') }}",
	    "attendees":["={{ $fromAI('guest', 'who to invite', 'string') }}"],"sendUpdates":"all"},
	  "descriptionType":"manual","toolDescription":"Books a meeting"}`},
	{"update", 1.1, "update", `{"operation":"update","calendar":"primary",
	  "eventId":"={{ $fromAI('event', 'the event ID', 'string') }}",
	  "updateFields":{"start":"={{ $fromAI('start', '', 'string') }}","end":"={{ $fromAI('end', '', 'string') }}",
	    "summary":"={{ $fromAI('title', '', 'string') }}","description":"={{ $fromAI('notes', '', 'string') }}",
	    "attendeesUi":{"values":{"mode":"add","attendees":["={{ $fromAI('guest', '', 'string') }}"]}},
	    "sendUpdates":"all"},
	  "descriptionType":"manual","toolDescription":"Moves a meeting"}`},
	{"delete", 1.3, "delete", `{"operation":"delete","calendar":"primary",
	  "eventId":"={{ $fromAI('event', 'the event ID', 'string') }}","options":{"sendUpdates":"none"},
	  "descriptionType":"manual","toolDescription":"Cancels a meeting"}`},
	{"get", 1.3, "get", `{"operation":"get","calendar":"primary","eventId":"={{ $fromAI('event', 'the event ID', 'string') }}",
	  "descriptionType":"manual","toolDescription":"Reads a meeting"}`},
	{"availability", 1.3, "availability", `{"resource":"calendar",
	  "calendar":{"__rl":true,"mode":"id","value":"primary"},
	  "timeMin":"={{ $fromAI('after', '', 'string') }}","timeMax":"={{ $fromAI('before', '', 'string') }}",
	  "options":{"timezone":{"__rl":true,"mode":"list","value":"Asia/Jakarta"}},
	  "descriptionType":"manual","toolDescription":"Says whether the calendar is free"}`},
}

func TestAGoogleCalendarToolImportsAsTheCalendarToolFormAndCompiles(t *testing.T) {
	t.Parallel()

	catalogue := registry(t)
	for _, shape := range calendarToolShapes {
		t.Run(shape.name, func(t *testing.T) {
			t.Parallel()
			tool, result := importWorkspaceTool(t, "googleCalendarTool", shape.version, shape.params)
			if tool.Type != n8n.GoogleCalendarToolNodeType || tool.TypeVersion != workflow.MustTypeVersion(jsonNumber(shape.version)) {
				t.Fatalf("imported as %s v%s, want %s v%v", tool.Type, tool.TypeVersion, n8n.GoogleCalendarToolNodeType, shape.version)
			}
			if tool.Parameters["operation"] != shape.operation {
				t.Errorf("operation = %#v, want %q written down", tool.Parameters["operation"], shape.operation)
			}
			if tool.Parameters["toolName"] != "Tool" || tool.Parameters["toolDescription"] == "" {
				t.Errorf("tool naming = %#v / %#v", tool.Parameters["toolName"], tool.Parameters["toolDescription"])
			}
			if _, kept := tool.Parameters["descriptionType"]; kept {
				t.Error("descriptionType is n8n's own and was carried")
			}
			if blocking := blockingApartFromCredentials(result); len(blocking) != 0 {
				t.Fatalf("blocking issues apart from credentials: %#v", blocking)
			}
			compileImported(t, result.Document, catalogue)
		})
	}
}

// What the model fills arrives as expressions, wherever it sits, so the agent
// offers it as arguments and the node reads it as data.
func TestACalendarToolsModelValuesImportAsExpressions(t *testing.T) {
	t.Parallel()

	tool, _ := importWorkspaceTool(t, "googleCalendarTool", 1.3, calendarToolShapes[0].params)
	calendar, _ := tool.Parameters["calendar"].(map[string]any)
	if got := expressionTemplate(t, calendar["value"]); !strings.Contains(got, "$fromAI('calendar'") {
		t.Errorf("calendar = %q", got)
	}
	for _, key := range []string{"returnAll", "limit", "timeMin", "timeMax"} {
		if got := expressionTemplate(t, tool.Parameters[key]); !strings.Contains(got, "$fromAI(") {
			t.Errorf("%s = %q, want the model's value", key, got)
		}
	}

	update, _ := importWorkspaceTool(t, "googleCalendarTool", 1.1, calendarToolShapes[2].params)
	fields, _ := update.Parameters["updateFields"].(map[string]any)
	attendees, _ := fields["attendeesUi"].(map[string]any)["values"].(map[string]any)["attendees"].([]any)
	if len(attendees) != 1 || !strings.Contains(expressionTemplate(t, attendees[0]), "$fromAI('guest'") {
		t.Errorf("attendees = %#v, want the model's guest as an expression", attendees)
	}
}

func TestAGoogleCalendarToolGoesBackOutAsN8NsCalendarTool(t *testing.T) {
	t.Parallel()

	for _, shape := range calendarToolShapes {
		_, result := importWorkspaceTool(t, "googleCalendarTool", shape.version, shape.params)
		exported := exportedTool(t, result)
		if exported.Type != "n8n-nodes-base.googleCalendarTool" || exported.TypeVersion != shape.version {
			t.Errorf("%s: exported as %s v%v, want n8n-nodes-base.googleCalendarTool v%v", shape.name, exported.Type, exported.TypeVersion, shape.version)
		}
		if exported.Parameters["descriptionType"] != "manual" || exported.Parameters["toolDescription"] == "" {
			t.Errorf("%s: description = %#v / %#v", shape.name, exported.Parameters["descriptionType"], exported.Parameters["toolDescription"])
		}
	}
	_, result := importWorkspaceTool(t, "googleCalendarTool", 1.3, calendarToolShapes[0].params)
	exported := exportedTool(t, result)
	if got, _ := exported.Parameters["timeMin"].(string); got != "={{ $fromAI('after', 'window start', 'string') }}" {
		t.Errorf("timeMin = %#v, want n8n's expression back", exported.Parameters["timeMin"])
	}
	calendar, _ := exported.Parameters["calendar"].(map[string]any)
	if got, _ := calendar["value"].(string); !strings.HasPrefix(got, "={{ $fromAI('calendar'") {
		t.Errorf("calendar = %#v, want n8n's expression back", exported.Parameters["calendar"])
	}
}

// The kind of call is the author's: a model, an expression or plain text that
// calls $fromAI there is blocked at import, on the key it is in.
func TestACalendarToolWhoseModelChoosesTheKindOfCallIsBlocked(t *testing.T) {
	t.Parallel()

	for field, parameters := range map[string]string{
		"operation": `{"operation":"={{ $fromAI('operation', 'what to do', 'string') }}","calendar":"primary","eventId":"e1",
		  "descriptionType":"manual","toolDescription":"Does anything"}`,
		"resource": `{"resource":"={{ $json.resource }}","operation":"getAll","calendar":"primary",
		  "descriptionType":"manual","toolDescription":"Reads"}`,
		"modifyTarget": `{"operation":"update","calendar":"primary","eventId":"e1","modifyTarget":"={{ $fromAI('reach') }}",
		  "updateFields":{"summary":"Moved"},"descriptionType":"manual","toolDescription":"Moves"}`,
		// n8n reads text without = as text, so the model fills nothing here,
		// and this server's tool refuses it rather than send the call text.
		"additionalFields": `{"start":"2027-01-04T09:00:00Z","end":"2027-01-04T10:00:00Z","calendar":"primary",
		  "additionalFields":{"summary":"$fromAI('title')"},"descriptionType":"manual","toolDescription":"Books"}`,
		// The shape of the call: a whole collection, the attendee list's
		// add-or-replace mode, and whether Google mails the guests.
		"updateFields": `{"operation":"update","calendar":"primary","eventId":"e1",
		  "updateFields":"={{ $fromAI('fields', 'what to change', 'json') }}","descriptionType":"manual","toolDescription":"Moves"}`,
		"updateFields.attendeesUi.values.mode": `{"operation":"update","calendar":"primary","eventId":"e1",
		  "updateFields":{"attendeesUi":{"values":{"mode":"={{ $fromAI('mode', 'add or replace') }}","attendees":["a@example.test"]}}},
		  "descriptionType":"manual","toolDescription":"Invites"}`,
		"options.sendUpdates": `{"operation":"delete","calendar":"primary","eventId":"e1",
		  "options":{"sendUpdates":"={{ $fromAI('notify') }}"},"descriptionType":"manual","toolDescription":"Cancels"}`,
		// Whether the event repeats, who sees it and what its guests may do.
		"additionalFields.rrule": `{"start":"2027-01-04T09:00:00Z","end":"2027-01-04T10:00:00Z","calendar":"primary",
		  "additionalFields":{"rrule":"={{ $fromAI('rule', 'how it repeats') }}"},"descriptionType":"manual","toolDescription":"Books"}`,
		"updateFields.repeatFrecuency": `{"operation":"update","calendar":"primary","eventId":"e1",
		  "updateFields":{"repeatFrecuency":"={{ $fromAI('every', 'daily or weekly') }}"},"descriptionType":"manual","toolDescription":"Moves"}`,
		"updateFields.repeatUntil": `{"operation":"update","calendar":"primary","eventId":"e1",
		  "updateFields":{"repeatUntil":"={{ $fromAI('until') }}"},"descriptionType":"manual","toolDescription":"Moves"}`,
		"additionalFields.visibility": `{"start":"2027-01-04T09:00:00Z","end":"2027-01-04T10:00:00Z","calendar":"primary",
		  "additionalFields":{"visibility":"={{ $fromAI('who') }}"},"descriptionType":"manual","toolDescription":"Books"}`,
		"updateFields.guestsCanModify": `{"operation":"update","calendar":"primary","eventId":"e1",
		  "updateFields":{"guestsCanModify":"={{ $fromAI('edit', '', 'boolean') }}"},"descriptionType":"manual","toolDescription":"Moves"}`,
		// An update's Attendees replaces the guest list.
		"updateFields.attendees": `{"operation":"update","calendar":"primary","eventId":"e1",
		  "updateFields":{"attendees":["={{ $fromAI('guest') }}"]},"descriptionType":"manual","toolDescription":"Invites"}`,
	} {
		tool, result := importWorkspaceTool(t, "googleCalendarTool", 1.3, parameters)
		if tool.Type != n8n.GoogleCalendarToolNodeType {
			t.Errorf("%s: imported as %q, want the tool form, blocked", field, tool.Type)
			continue
		}
		issue, found := issueOn(result, field)
		if !found || issue.Severity != n8n.SeverityBlocking || !strings.Contains(issue.Reason, field) {
			t.Errorf("%s issue = %+v (found %v), want a blocking issue naming it", field, issue, found)
		}
	}
}

// Every field the tool form would refuse is reported, each on its own key,
// not only the first.
func TestACalendarToolWithTwoRefusedFieldsGetsTwoIssues(t *testing.T) {
	t.Parallel()

	_, result := importWorkspaceTool(t, "googleCalendarTool", 1.3, `{"operation":"update","calendar":"primary","eventId":"e1",
	  "modifyTarget":"={{ $fromAI('reach') }}",
	  "updateFields":{"sendUpdates":"={{ $fromAI('notify') }}","summary":"Moved"},
	  "descriptionType":"manual","toolDescription":"Moves"}`)
	for _, field := range []string{"modifyTarget", "updateFields.sendUpdates"} {
		if issue, found := issueOn(result, field); !found || issue.Severity != n8n.SeverityBlocking {
			t.Errorf("%s issue = %+v (found %v), want a blocking issue", field, issue, found)
		}
	}
}

// A $fromAI key declared two ways is what activation refuses, and the import
// says so too.
func TestACalendarToolWhoseFromAIKeyIsDeclaredTwoWaysIsBlocked(t *testing.T) {
	t.Parallel()

	_, result := importWorkspaceTool(t, "googleCalendarTool", 1.3, `{"operation":"getAll","calendar":"primary",
	  "timeMin":"={{ $fromAI('when', 'the start', 'string') }}","timeMax":"={{ $fromAI('when', 'the end', 'number') }}",
	  "descriptionType":"manual","toolDescription":"Lists"}`)
	if issue, found := issueOn(result, "parameters"); !found || issue.Severity != n8n.SeverityBlocking ||
		!strings.Contains(issue.Reason, "declared more than once") {
		t.Errorf("parameters issue = %+v (found %v), want the activation refusal", issue, found)
	}
}

// What the Calendar node does not run, its tool does not either, and the
// placeholder says so in the node's words.
func TestACalendarToolTheNodeCannotRunArrivesAsThePlaceholderWithTheNodesReason(t *testing.T) {
	t.Parallel()

	for name, parameters := range map[string]string{
		"unknown operation": `{"resource":"calendar","operation":"list"}`,
		"unknown field":     `{"operation":"get","eventId":"e","options":{"returnNextInstance":true}}`,
	} {
		_, base := importNode(t, "n8n-nodes-base.googleCalendar", 1.3, parameters)
		tool, result := importWorkspaceTool(t, "googleCalendarTool", 1.3, parameters)
		if tool.Type != n8n.UnsupportedNodeType {
			t.Errorf("%s: imported as %q, want the placeholder", name, tool.Type)
			continue
		}
		if !sameReasons(base, result, "Google Calendar") {
			t.Errorf("%s: tool issues %#v, want the node's own reason %#v", name, result.Unsupported, base.Unsupported)
		}
	}
}

// sameReasons reports whether the tool's import gives the reason the base
// node's import gives, picked by the text both name.
func sameReasons(base, tool n8n.ImportResult, naming string) bool {
	reason := func(result n8n.ImportResult) string {
		for _, issue := range result.Unsupported {
			if strings.Contains(issue.Reason, naming) {
				return issue.Reason
			}
		}
		return ""
	}
	return reason(base) != "" && reason(base) == reason(tool)
}

// A tool with no description written gets one, and the import says so.
func TestACalendarToolWithAnAutomaticDescriptionIsGivenOneAndTold(t *testing.T) {
	t.Parallel()

	tool, result := importWorkspaceTool(t, "googleCalendarTool", 1.3, `{"operation":"get","calendar":"primary",
	  "eventId":"={{ $fromAI('event', '', 'string') }}","descriptionType":"auto"}`)
	if got, _ := tool.Parameters["toolDescription"].(string); !strings.Contains(got, `"get"`) {
		t.Errorf("toolDescription = %#v, want one written from the operation", tool.Parameters["toolDescription"])
	}
	if issue, found := issueOn(result, "toolDescription"); !found || issue.Severity != n8n.SeverityLossy {
		t.Errorf("toolDescription issue = %+v (found %v), want a lossy note", issue, found)
	}
}

// --- Google Docs ------------------------------------------------------------------

const docsToolGet = `{"operation":"get","documentURL":"={{ $fromAI('document', 'the document link', 'string') }}",
  "descriptionType":"manual","toolDescription":"Reads a document"}`

const docsToolUpdate = `{"operation":"update","documentURL":"={{ $fromAI('document', 'the document link', 'string') }}",
  "actionsUi":{"actionFields":[
    {"action":"insert","text":"={{ $fromAI('line', 'the line to add', 'string') }}"},
    {"action":"replaceAll","text":"{{client}}","replaceText":"={{ $fromAI('with', '', 'string') }}","matchCase":true},
    {"action":"insert","object":"pageBreak","locationChoice":"location","index":"={{ $fromAI('at', '', 'number') }}"}
  ]},"descriptionType":"manual","toolDescription":"Edits a document"}`

func TestAGoogleDocsToolImportsAsTheDocsToolFormAndCompiles(t *testing.T) {
	t.Parallel()

	catalogue := registry(t)
	for name, parameters := range map[string]string{"get": docsToolGet, "update": docsToolUpdate} {
		tool, result := importWorkspaceTool(t, "googleDocsTool", 2, parameters)
		if tool.Type != n8n.GoogleDocsToolNodeType || tool.TypeVersion != workflow.MustTypeVersion("2") {
			t.Fatalf("%s: imported as %s v%s", name, tool.Type, tool.TypeVersion)
		}
		if tool.Parameters["operation"] != name || tool.Parameters["resource"] != "document" {
			t.Errorf("%s: parameters = %#v", name, tool.Parameters)
		}
		if _, kept := tool.Parameters["authentication"]; kept {
			t.Errorf("%s: authentication carried; this server signs in one way", name)
		}
		if got := expressionTemplate(t, tool.Parameters["documentURL"]); !strings.Contains(got, "$fromAI('document'") {
			t.Errorf("%s: documentURL = %q", name, got)
		}
		if blocking := blockingApartFromCredentials(result); len(blocking) != 0 {
			t.Fatalf("%s: blocking issues apart from credentials: %#v", name, blocking)
		}
		compileImported(t, result.Document, catalogue)
	}

	tool, _ := importWorkspaceTool(t, "googleDocsTool", 2, docsToolUpdate)
	actions, _ := tool.Parameters["actionsUi"].(map[string]any)["actionFields"].([]any)
	first, _ := actions[0].(map[string]any)
	if first["action"] != "insert" || !strings.Contains(expressionTemplate(t, first["text"]), "$fromAI('line'") {
		t.Errorf("first action = %#v, want a fixed insert of the model's line", first)
	}
}

func TestAGoogleDocsToolGoesBackOutAsN8NsDocsTool(t *testing.T) {
	t.Parallel()

	_, result := importWorkspaceTool(t, "googleDocsTool", 2, docsToolUpdate)
	exported := exportedTool(t, result)
	if exported.Type != "n8n-nodes-base.googleDocsTool" || exported.TypeVersion != 2 {
		t.Fatalf("exported as %s v%v", exported.Type, exported.TypeVersion)
	}
	if exported.Parameters["descriptionType"] != "manual" || exported.Parameters["toolDescription"] != "Edits a document" ||
		exported.Parameters["authentication"] != "oAuth2" {
		t.Errorf("parameters = %#v", exported.Parameters)
	}
	actions, _ := exported.Parameters["actionsUi"].(map[string]any)["actionFields"].([]any)
	if text, _ := actions[0].(map[string]any)["text"].(string); text != "={{ $fromAI('line', 'the line to add', 'string') }}" {
		t.Errorf("first action's text = %#v, want n8n's expression back", actions[0])
	}
}

// Which edit the tool makes is the author's: a model or an expression in an
// action's kind or place is blocked, on the field it is in.
func TestADocsToolWhoseModelChoosesAnEditsKindIsBlocked(t *testing.T) {
	t.Parallel()

	for field, action := range map[string]string{
		"actionsUi.actionFields[0].action":         `{"action":"={{ $fromAI('kind', 'insert or replaceAll', 'string') }}","text":"x"}`,
		"actionsUi.actionFields[0].object":         `{"action":"insert","object":"={{ $json.object }}"}`,
		"actionsUi.actionFields[0].locationChoice": `{"action":"insert","text":"x","locationChoice":"={{ $fromAI('where') }}"}`,
		"actionsUi.actionFields[0].matchCase":      `{"action":"replaceAll","text":"a","replaceText":"b","matchCase":"={{ $fromAI('exact', '', 'boolean') }}"}`,
		"actionsUi.actionFields[0].text":           `{"action":"replaceAll","text":"={{ $fromAI('find') }}","replaceText":"b"}`,
	} {
		parameters := `{"operation":"update","documentURL":"doc1","actionsUi":{"actionFields":[` + action +
			`]},"descriptionType":"manual","toolDescription":"Edits"}`
		tool, result := importWorkspaceTool(t, "googleDocsTool", 2, parameters)
		if tool.Type != n8n.GoogleDocsToolNodeType {
			t.Errorf("%s: imported as %q, want the tool form, blocked", field, tool.Type)
			continue
		}
		issue, found := issueOn(result, field)
		if !found || issue.Severity != n8n.SeverityBlocking || !strings.Contains(issue.Reason, field) {
			t.Errorf("%s issue = %+v (found %v), want a blocking issue naming it", field, issue, found)
		}
	}
	_, result := importWorkspaceTool(t, "googleDocsTool", 2, `{"operation":"={{ $fromAI('operation') }}","documentURL":"doc1",
	  "descriptionType":"manual","toolDescription":"Anything"}`)
	if issue, found := issueOn(result, "operation"); !found || issue.Severity != n8n.SeverityBlocking {
		t.Errorf("operation issue = %+v (found %v), want a blocking issue", issue, found)
	}
}

// n8n's version-1 Docs node is not usable as a tool, so a googleDocsTool at
// version 1 is a version n8n never published, and the import says so.
func TestAGoogleDocsToolAtVersionOneIsReportedAsAnUnknownVersion(t *testing.T) {
	t.Parallel()

	_, result := importWorkspaceTool(t, "googleDocsTool", 1, docsToolGet)
	issue, found := issueOn(result, "typeVersion")
	if !found || issue.Severity != n8n.SeverityBlocking || !strings.Contains(issue.Reason, "googleDocsTool version 1") {
		t.Errorf("typeVersion issue = %+v (found %v), want a blocking unknown-version issue", issue, found)
	}
	_, current := importWorkspaceTool(t, "googleDocsTool", 2, docsToolGet)
	if issue, found := issueOn(current, "typeVersion"); found {
		t.Errorf("version 2 reported: %+v", issue)
	}
}

func TestADocsToolTheNodeCannotRunArrivesAsThePlaceholderWithTheNodesReason(t *testing.T) {
	t.Parallel()

	for name, parameters := range map[string]string{
		"unknown action":    `{"operation":"update","documentURL":"doc1","actionsUi":{"actionFields":[{"action":"insert","object":"table","rows":2}]}}`,
		"unknown operation": `{"operation":"export","documentURL":"doc1"}`,
	} {
		_, base := importNode(t, "n8n-nodes-base.googleDocs", 2, parameters)
		tool, result := importWorkspaceTool(t, "googleDocsTool", 2, parameters)
		if tool.Type != n8n.UnsupportedNodeType {
			t.Errorf("%s: imported as %q, want the placeholder", name, tool.Type)
			continue
		}
		if !sameReasons(base, result, "Google Docs") {
			t.Errorf("%s: tool issues %#v, want the node's own reason %#v", name, result.Unsupported, base.Unsupported)
		}
	}
}
