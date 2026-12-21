package n8n_test

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The Date & Time, Slack and Supabase tools. Every fixture here is a
// synthetic workflow written for these tests, in the shape n8n writes each
// tool: dateTimeTool at version 2, slackTool at 2.3, supabaseTool at 1.

func TestTheDateTimeSlackAndSupabaseToolTypesMatchTheNodePack(t *testing.T) {
	t.Parallel()
	for adapter, pack := range map[string]string{
		n8n.DateTimeToolNodeType: nodes.DateTimeToolNodeType,
		n8n.SlackToolNodeType:    nodes.SlackToolNodeType,
		n8n.SupabaseToolNodeType: nodes.SupabaseToolNodeType,
	} {
		if adapter != pack {
			t.Errorf("adapter has %q, node pack has %q", adapter, pack)
		}
	}
}

// formTool is one n8n tool node named Tool, of the given type and version,
// with the given credentials JSON ("" for none).
func formTool(nodeType string, version float64, parameters, credentials string) string {
	tool := `{"id":"d","name":"Tool","type":"` + nodeType + `","typeVersion":` + jsonNumber(version) +
		`,"position":[400,200],"parameters":` + parameters
	if credentials != "" {
		tool += `,"credentials":` + credentials
	}
	return tool + `}`
}

func importFormTool(t *testing.T, nodeType string, version float64, parameters, credentials string) (workflow.Node, n8n.ImportResult) {
	t.Helper()
	result := importFixture(t, agentWithTool(formTool(nodeType, version, parameters, credentials)))
	return nodeByName(result.Document, "Tool"), result
}

const (
	slackToolCredential    = `{"slackApi":{"id":"5","name":"Slack account"}}`
	supabaseToolCredential = `{"supabaseApi":{"id":"6","name":"Supabase account"}}`
)

// moreToolShape is one tool as n8n writes it, and what it imports as.
type moreToolShape struct {
	name        string
	n8nType     string
	version     float64
	kilasType   string
	params      string
	credentials string
	credential  string // the credential type the import asks to attach, "" for none
	operation   string
	// modelKeys are parameter paths (dot-separated) whose value is the
	// model's, and so an expression after import.
	modelKeys []string
}

var moreToolShapes = []moreToolShape{
	{
		name: "date: format, n8n's template shape", n8nType: "n8n-nodes-base.dateTimeTool", version: 2,
		kilasType: n8n.DateTimeToolNodeType, operation: "formatDate",
		params: `{"operation":"formatDate","date":"={{ $fromAI('date', 'the date to format', 'string') }}",
		  "format":"custom","customFormat":"={{ $fromAI('format', 'Luxon tokens such as yyyy-MM-dd', 'string') }}",
		  "outputFieldName":"formatted","options":{"timezone":"Asia/Jakarta"},
		  "descriptionType":"manual","toolDescription":"Formats a date"}`,
		modelKeys: []string{"date", "format"},
	},
	{
		name: "date: add, auto description", n8nType: "n8n-nodes-base.dateTimeTool", version: 2,
		kilasType: n8n.DateTimeToolNodeType, operation: "addToDate",
		params: `{"operation":"addToDate","magnitude":"={{ $fromAI('date', 'the start date', 'string') }}",
		  "timeUnit":"days","duration":"={{ $fromAI('days', 'how many days', 'number') }}","options":{}}`,
		modelKeys: []string{"date", "duration"},
	},
	{
		name: "date: current date, n8n's default operation", n8nType: "n8n-nodes-base.dateTimeTool", version: 2,
		kilasType: n8n.DateTimeToolNodeType, operation: "getCurrentDate",
		params: `{"options":{"timezone":"UTC"},"descriptionType":"manual","toolDescription":"Tells the time"}`,
	},
	{
		name: "slack: message search", n8nType: "n8n-nodes-base.slackTool", version: 2.3,
		kilasType: n8n.SlackToolNodeType, operation: "search",
		params: `{"resource":"message","operation":"search","authentication":"oAuth2",
		  "query":"={{ $fromAI('query', 'what to search for, in Slack syntax', 'string') }}",
		  "limit":"={{ $fromAI('limit', 'how many matches', 'number') }}","options":{},
		  "descriptionType":"manual","toolDescription":"Searches Slack"}`,
		credentials: `{"slackOAuth2Api":{"id":"5","name":"Slack OAuth2"}}`, credential: "slackOAuth2Api",
		modelKeys: []string{"query", "limit"},
	},
	{
		name: "slack: a member, the user resource's default operation", n8nType: "n8n-nodes-base.slackTool", version: 2.3,
		kilasType: n8n.SlackToolNodeType, operation: "info",
		params: `{"resource":"user","user":{"__rl":true,"mode":"id","value":"={{ $fromAI('user', 'the member ID', 'string') }}"},
		  "descriptionType":"manual","toolDescription":"Looks a member up"}`,
		credentials: slackToolCredential, credential: "slackApi",
		modelKeys: []string{"user.value"},
	},
	{
		name: "slack: send to a channel", n8nType: "n8n-nodes-base.slackTool", version: 2.3,
		kilasType: n8n.SlackToolNodeType, operation: "post",
		params: `{"select":"channel","channelId":{"__rl":true,"mode":"id","value":"={{ $fromAI('channel', 'the channel ID', 'string') }}"},
		  "text":"={{ $fromAI('text', 'the message', 'string') }}","otherOptions":{"includeLinkToWorkflow":false},
		  "descriptionType":"manual","toolDescription":"Posts to Slack"}`,
		credentials: slackToolCredential, credential: "slackApi",
		modelKeys: []string{"channelId.value", "text"},
	},
	{
		name: "supabase: get many", n8nType: "n8n-nodes-base.supabaseTool", version: 1,
		kilasType: n8n.SupabaseToolNodeType, operation: "getAll",
		params: `{"operation":"getAll","tableId":"leads","limit":"={{ $fromAI('limit', 'how many rows', 'number') }}",
		  "descriptionType":"manual","toolDescription":"Lists leads"}`,
		credentials: supabaseToolCredential, credential: "supabaseApi",
		modelKeys: []string{"limit"},
	},
	{
		name: "supabase: get", n8nType: "n8n-nodes-base.supabaseTool", version: 1,
		kilasType: n8n.SupabaseToolNodeType, operation: "get",
		params: `{"operation":"get","tableId":"leads",
		  "filters":{"conditions":[{"keyName":"id","keyValue":"={{ $fromAI('id', 'the lead ID', 'string') }}"}]},
		  "descriptionType":"manual","toolDescription":"Reads a lead"}`,
		credentials: supabaseToolCredential, credential: "supabaseApi",
	},
	{
		name: "supabase: create, n8n's default operation", n8nType: "n8n-nodes-base.supabaseTool", version: 1,
		kilasType: n8n.SupabaseToolNodeType, operation: "create",
		params: `{"tableId":"leads","fieldsUi":{"fieldValues":[
		    {"fieldId":"name","fieldValue":"={{ $fromAI('name', 'the name', 'string') }}"},
		    {"fieldId":"source","fieldValue":"agent"}]},
		  "descriptionType":"manual","toolDescription":"Adds a lead"}`,
		credentials: supabaseToolCredential, credential: "supabaseApi",
	},
	{
		name: "supabase: update", n8nType: "n8n-nodes-base.supabaseTool", version: 1,
		kilasType: n8n.SupabaseToolNodeType, operation: "update",
		params: `{"operation":"update","tableId":"leads","filterType":"manual","matchType":"allFilters",
		  "filters":{"conditions":[{"keyName":"id","condition":"eq","keyValue":"={{ $fromAI('id', 'the lead ID', 'string') }}"}]},
		  "fieldsUi":{"fieldValues":[{"fieldId":"status","fieldValue":"={{ $fromAI('status', 'the new status', 'string') }}"}]},
		  "descriptionType":"manual","toolDescription":"Updates a lead"}`,
		credentials: supabaseToolCredential, credential: "supabaseApi",
	},
	{
		name: "supabase: delete by a string filter", n8nType: "n8n-nodes-base.supabaseTool", version: 1,
		kilasType: n8n.SupabaseToolNodeType, operation: "delete",
		params: `{"operation":"delete","tableId":"leads","filterType":"string","filterString":"id=eq.$1",
		  "filterStringParameters":{"values":[{"value":"={{ $fromAI('id', 'the lead ID', 'string') }}"}]},
		  "descriptionType":"manual","toolDescription":"Removes a lead"}`,
		credentials: supabaseToolCredential, credential: "supabaseApi",
	},
}

// valueAt reads a dot-separated path.
func valueAt(parameters map[string]any, path string) any {
	var current any = parameters
	for _, key := range strings.Split(path, ".") {
		object, _ := current.(map[string]any)
		current = object[key]
	}
	return current
}

func TestTheDateTimeSlackAndSupabaseToolsImportReadyAndCompile(t *testing.T) {
	t.Parallel()

	catalogue := registry(t)
	for _, shape := range moreToolShapes {
		t.Run(shape.name, func(t *testing.T) {
			t.Parallel()
			tool, result := importFormTool(t, shape.n8nType, shape.version, shape.params, shape.credentials)
			// A tool keeps the version n8n wrote, as its base node does.
			if tool.Type != shape.kilasType || tool.TypeVersion != workflow.MustTypeVersion(jsonNumber(shape.version)) {
				t.Fatalf("imported as %s v%s, want %s v%v; issues %#v", tool.Type, tool.TypeVersion, shape.kilasType, shape.version, result.Unsupported)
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
			if shape.credential != "" {
				issue, found := issueOn(result, "credentials")
				if !found || !strings.Contains(issue.Reason, shape.credential) {
					t.Errorf("credential issue = %+v (found %v), want %s to attach", issue, found, shape.credential)
				}
			}
			for _, key := range shape.modelKeys {
				if got := expressionTemplate(t, valueAt(tool.Parameters, key)); !strings.Contains(got, "$fromAI(") {
					t.Errorf("%s = %q, want the model's value", key, got)
				}
			}
			if err := nodes.CheckToolForm(shape.kilasType, tool.Parameters); err != nil {
				t.Errorf("the tool form refuses the import: %v", err)
			}
			compileImported(t, result.Document, catalogue)
		})
	}
}

// Nested model values (a condition's value, a column's value, a string
// filter's parameter) import as expressions; the author's columns stay text.
func TestASupabaseToolsNestedModelValuesImportAsExpressions(t *testing.T) {
	t.Parallel()

	update, _ := importFormTool(t, "n8n-nodes-base.supabaseTool", 1, moreToolShapes[9].params, supabaseToolCredential)
	condition := update.Parameters["filters"].(map[string]any)["conditions"].([]any)[0].(map[string]any)
	if condition["keyName"] != "id" || condition["condition"] != "eq" {
		t.Errorf("condition = %#v, want the author's column and comparison", condition)
	}
	if got := expressionTemplate(t, condition["keyValue"]); !strings.Contains(got, "$fromAI('id'") {
		t.Errorf("keyValue = %q, want the model's value", got)
	}
	field := update.Parameters["fieldsUi"].(map[string]any)["fieldValues"].([]any)[0].(map[string]any)
	if field["fieldId"] != "status" {
		t.Errorf("fieldId = %#v, want the author's column", field["fieldId"])
	}
	if got := expressionTemplate(t, field["fieldValue"]); !strings.Contains(got, "$fromAI('status'") {
		t.Errorf("fieldValue = %q, want the model's value", got)
	}

	remove, _ := importFormTool(t, "n8n-nodes-base.supabaseTool", 1, moreToolShapes[10].params, supabaseToolCredential)
	if remove.Parameters["filterString"] != "id=eq.$1" {
		t.Errorf("filterString = %#v, want the author's text", remove.Parameters["filterString"])
	}
	value := remove.Parameters["filterStringParameters"].(map[string]any)["values"].([]any)[0].(map[string]any)["value"]
	if got := expressionTemplate(t, value); !strings.Contains(got, "$fromAI('id'") {
		t.Errorf("filter parameter = %q, want the model's value", got)
	}
}

func TestTheDateTimeSlackAndSupabaseToolsGoBackOutAsN8NsTools(t *testing.T) {
	t.Parallel()

	for _, shape := range moreToolShapes {
		_, result := importFormTool(t, shape.n8nType, shape.version, shape.params, shape.credentials)
		exported := exportedTool(t, result)
		wantVersion := shape.version
		if exported.Type != shape.n8nType || exported.TypeVersion != wantVersion {
			t.Errorf("%s: exported as %s v%v, want %s v%v", shape.name, exported.Type, exported.TypeVersion, shape.n8nType, wantVersion)
		}
		if exported.Parameters["descriptionType"] != "manual" || exported.Parameters["toolDescription"] == "" {
			t.Errorf("%s: description = %#v / %#v", shape.name, exported.Parameters["descriptionType"], exported.Parameters["toolDescription"])
		}
		if shape.operation != "" && exported.Parameters["operation"] != nil && exported.Parameters["operation"] != shape.operation {
			t.Errorf("%s: operation = %#v, want %q", shape.name, exported.Parameters["operation"], shape.operation)
		}
	}
	_, result := importFormTool(t, "n8n-nodes-base.slackTool", 2.3, moreToolShapes[5].params, slackToolCredential)
	if got, _ := exportedTool(t, result).Parameters["text"].(string); got != "={{ $fromAI('text', 'the message', 'string') }}" {
		t.Errorf("text = %#v, want n8n's expression back", got)
	}
	// A format reads its date under date, and its tokens under Custom Format
	// only when Format is custom.
	_, result = importFormTool(t, "n8n-nodes-base.dateTimeTool", 2, moreToolShapes[0].params, "")
	date := exportedTool(t, result).Parameters
	if got, _ := date["date"].(string); got != "={{ $fromAI('date', 'the date to format', 'string') }}" {
		t.Errorf("date = %#v, want n8n's expression back", date["date"])
	}
	if got, _ := date["customFormat"].(string); date["format"] != "custom" || !strings.Contains(got, "$fromAI('format'") {
		t.Errorf("format = %#v, customFormat = %#v, want custom and the model's tokens", date["format"], date["customFormat"])
	}
	// Arithmetic reads its date under magnitude.
	_, result = importFormTool(t, "n8n-nodes-base.dateTimeTool", 2, moreToolShapes[1].params, "")
	add := exportedTool(t, result).Parameters
	if got, _ := add["magnitude"].(string); !strings.Contains(got, "$fromAI('date'") || add["timeUnit"] != "days" {
		t.Errorf("magnitude = %#v, timeUnit = %#v", add["magnitude"], add["timeUnit"])
	}
	_, result = importFormTool(t, "n8n-nodes-base.supabaseTool", 1, moreToolShapes[9].params, supabaseToolCredential)
	exported := exportedTool(t, result)
	condition := exported.Parameters["filters"].(map[string]any)["conditions"].([]any)[0].(map[string]any)
	if got, _ := condition["keyValue"].(string); got != "={{ $fromAI('id', 'the lead ID', 'string') }}" {
		t.Errorf("keyValue = %#v, want n8n's expression back", condition["keyValue"])
	}
}

// What kind of call each tool makes, and what it reaches, are the author's:
// the model or an upstream expression there is blocked at import, on the key
// it is in, and the node still arrives as the tool form.
func TestADateTimeSlackOrSupabaseToolWhoseModelChoosesWhatItDoesIsBlocked(t *testing.T) {
	t.Parallel()

	cases := []struct {
		field, n8nType string
		version        float64
		params, creds  string
	}{
		{"operation", "n8n-nodes-base.dateTimeTool", 2, `{"operation":"={{ $fromAI('operation', 'what to compute', 'string') }}",
		  "descriptionType":"manual","toolDescription":"Does dates"}`, ""},
		{"operation", "n8n-nodes-base.slackTool", 2.3, `{"resource":"message","operation":"={{ $fromAI('operation') }}",
		  "descriptionType":"manual","toolDescription":"Does Slack"}`, slackToolCredential},
		{"select", "n8n-nodes-base.slackTool", 2.3, `{"select":"={{ $fromAI('where', 'channel or user') }}",
		  "channelId":{"__rl":true,"mode":"id","value":"C0123456789"},"text":"={{ $fromAI('text') }}",
		  "descriptionType":"manual","toolDescription":"Posts"}`, slackToolCredential},
		{"otherOptions.sendAsUser", "n8n-nodes-base.slackTool", 2.3, `{"select":"channel",
		  "channelId":{"__rl":true,"mode":"id","value":"C0123456789"},"text":"={{ $fromAI('text') }}",
		  "otherOptions":{"includeLinkToWorkflow":false,"sendAsUser":"={{ $fromAI('name', 'who to post as') }}"},
		  "descriptionType":"manual","toolDescription":"Posts"}`, slackToolCredential},
		{"tableId", "n8n-nodes-base.supabaseTool", 1, `{"operation":"getAll","tableId":"={{ $fromAI('table', 'the table') }}",
		  "descriptionType":"manual","toolDescription":"Reads any table"}`, supabaseToolCredential},
		{"filters.conditions[0].keyName", "n8n-nodes-base.supabaseTool", 1, `{"operation":"delete","tableId":"leads",
		  "filters":{"conditions":[{"keyName":"={{ $fromAI('column') }}","condition":"eq","keyValue":"={{ $fromAI('value') }}"}]},
		  "descriptionType":"manual","toolDescription":"Removes leads"}`, supabaseToolCredential},
		{"filterString", "n8n-nodes-base.supabaseTool", 1, `{"operation":"update","tableId":"leads","filterType":"string",
		  "filterString":"={{ $fromAI('filter', 'a PostgREST filter') }}",
		  "fieldsUi":{"fieldValues":[{"fieldId":"status","fieldValue":"done"}]},
		  "descriptionType":"manual","toolDescription":"Updates leads"}`, supabaseToolCredential},
		{"dataToSend", "n8n-nodes-base.supabaseTool", 1, `{"operation":"create","tableId":"leads","dataToSend":"autoMapInputData",
		  "descriptionType":"manual","toolDescription":"Adds whatever it is given"}`, supabaseToolCredential},
	}
	for _, c := range cases {
		tool, result := importFormTool(t, c.n8nType, c.version, c.params, c.creds)
		if !strings.HasSuffix(tool.Type, "Tool") || !strings.HasPrefix(tool.Type, "kilasflow.") {
			t.Errorf("%s %s: imported as %q, want the tool form, blocked", c.n8nType, c.field, tool.Type)
			continue
		}
		found := false
		for _, issue := range result.Unsupported {
			if issue.Field == c.field && issue.Severity == n8n.SeverityBlocking {
				found = true
			}
		}
		if !found {
			t.Errorf("%s %s: want a blocking issue on it; all: %#v", c.n8nType, c.field, result.Unsupported)
		}
	}
}

// An operation the base node does not run stays refused, naming it: Slack's
// and Supabase's as the placeholder their own node arrives as, Date & Time's
// as a blocking issue in place of the step node's silent fallback.
func TestADateTimeSlackOrSupabaseToolOperationTheNodeLacksIsRefused(t *testing.T) {
	t.Parallel()

	slack, result := importFormTool(t, "n8n-nodes-base.slackTool", 2.3, `{"resource":"channel","operation":"create",
	  "channelId":"={{ $fromAI('name') }}","descriptionType":"manual","toolDescription":"Makes channels"}`, slackToolCredential)
	if slack.Type != n8n.UnsupportedNodeType {
		t.Fatalf("slack channel create imported as %s, want the placeholder", slack.Type)
	}
	if blocking := blockingFor(result, "Tool"); len(blocking) == 0 || !strings.Contains(blocking[0].Reason, "channel") {
		t.Errorf("blocking = %+v, want the resource named", blocking)
	}

	supabase, result := importFormTool(t, "n8n-nodes-base.supabaseTool", 1, `{"operation":"getAll","tableId":"leads",
	  "filters":{"conditions":[{"keyName":"tags","condition":"cs","keyValue":"={{ $fromAI('tag') }}"}]},
	  "descriptionType":"manual","toolDescription":"Finds leads"}`, supabaseToolCredential)
	if supabase.Type != n8n.UnsupportedNodeType {
		t.Fatalf("supabase cs condition imported as %s, want the placeholder", supabase.Type)
	}
	if blocking := blockingFor(result, "Tool"); len(blocking) == 0 || !strings.Contains(blocking[0].Reason, "cs") {
		t.Errorf("blocking = %+v, want the condition named", blocking)
	}

	date, result := importFormTool(t, "n8n-nodes-base.dateTimeTool", 2, `{"operation":"toUnixMillis",
	  "descriptionType":"manual","toolDescription":"Converts"}`, "")
	if date.Type != n8n.DateTimeToolNodeType {
		t.Fatalf("imported as %s, want the tool form, blocked", date.Type)
	}
	issue, found := issueOn(result, "operation")
	if !found || issue.Severity != n8n.SeverityBlocking || !strings.Contains(issue.Reason, `"toUnixMillis"`) {
		t.Errorf("operation issue = %+v (found %v), want a blocking issue naming it", issue, found)
	}
}

// n8n offers Date & Time and Slack as tools only from version 2. A Date &
// Time tool at version 1 did not come from n8n and is blocked on its version;
// a Slack tool at version 1 is refused by the Slack node's own version-1
// rules, which know no tool parameters. Neither imports ready.
func TestADateTimeOrSlackToolAtAVersionN8NNeverPublishedIsBlocked(t *testing.T) {
	t.Parallel()

	_, result := importFormTool(t, "n8n-nodes-base.dateTimeTool", 1, `{"action":"format","value":"={{ $fromAI('date') }}","toolDescription":"Formats"}`, "")
	if issue, found := issueOn(result, "typeVersion"); !found || issue.Severity != n8n.SeverityBlocking {
		t.Errorf("dateTimeTool v1: typeVersion issue = %+v (found %v), want blocking", issue, found)
	}
	_, result = importFormTool(t, "n8n-nodes-base.slackTool", 1, `{"resource":"user","operation":"info","user":"={{ $fromAI('user') }}","toolDescription":"Looks up"}`, "")
	if blocking := blockingApartFromCredentials(result); len(blocking) == 0 {
		t.Errorf("slackTool v1 imported with no blocking issue: %#v", result.Unsupported)
	}
}
