package n8n_test

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The Airtable tool. Every fixture here is a synthetic workflow written for
// these tests, in the shape n8n 2.1 writes an airtableTool.

func TestAirtableToolTypeMatchesTheNodePack(t *testing.T) {
	t.Parallel()
	if n8n.AirtableToolNodeType != nodes.AirtableToolNodeType {
		t.Errorf("adapter has %q, node pack has %q", n8n.AirtableToolNodeType, nodes.AirtableToolNodeType)
	}
}

// airtableTool is one n8n airtableTool node named Tool with a token
// credential, at the given version.
func airtableTool(version float64, parameters string) string {
	return `{"id":"d","name":"Tool","type":"n8n-nodes-base.airtableTool","typeVersion":` + jsonNumber(version) +
		`,"position":[400,200],"parameters":` + parameters +
		`,"credentials":{"airtableTokenApi":{"id":"7","name":"Airtable Personal Access Token account"}}}`
}

func importAirtableTool(t *testing.T, version float64, parameters string) (workflow.Node, n8n.ImportResult) {
	t.Helper()
	result := importFixture(t, agentWithTool(airtableTool(version, parameters)))
	return nodeByName(result.Document, "Tool"), result
}

// The shapes an Airtable tool arrives in: a search the model filters and
// bounds, a create the model fills column by column, and a get by the
// model's record ID.
var airtableToolShapes = []struct {
	name      string
	operation string
	params    string
}{
	{"search", "search", `{"operation":"search",` + airtableLocators + `,
	  "filterByFormula":"={{ $fromAI('filter', 'an Airtable formula that picks the records', 'string') }}",
	  "returnAll":false,"limit":"={{ $fromAI('limit', 'how many records', 'number') }}",
	  "options":{"fields":["Name","Email","Status"]},
	  "descriptionType":"manual","toolDescription":"Finds contacts in the CRM"}`},
	{"search, every record, auto description", "search", `{"operation":"search",` + airtableLocators + `,
	  "filterByFormula":"={{ /*n8n-auto-generated-fromAI-override*/ $fromAI('Filter_By_Formula', ` + "``" + `, 'string') }}",
	  "options":{}}`},
	{"create", "create", `{"operation":"create",` + airtableLocators + `,
	  "columns":{"mappingMode":"defineBelow","value":{
	    "Name":"={{ $fromAI('name', 'the contact name', 'string') }}",
	    "Email":"={{ $fromAI('email', 'the contact email', 'string') }}",
	    "Source":"Agent"},
	    "matchingColumns":[],"schema":[
	      {"id":"Name","displayName":"Name","required":false,"defaultMatch":false,"canBeUsedToMatch":true,"display":true,"type":"string","readOnly":false,"removed":false},
	      {"id":"Email","displayName":"Email","required":false,"defaultMatch":false,"canBeUsedToMatch":true,"display":true,"type":"string","readOnly":false,"removed":false},
	      {"id":"Source","displayName":"Source","required":false,"defaultMatch":false,"canBeUsedToMatch":true,"display":true,"type":"string","readOnly":false,"removed":false}],
	    "attemptToConvertTypes":false,"convertFieldsToString":false},
	  "options":{"typecast":true},
	  "descriptionType":"manual","toolDescription":"Adds a contact"}`},
	{"get, n8n's default operation", "get", `{` + airtableLocators + `,
	  "id":"={{ $fromAI('record', 'the record ID, which starts with rec', 'string') }}",
	  "options":{},"descriptionType":"manual","toolDescription":"Reads one contact"}`},
}

func TestAnAirtableToolImportsAsTheAirtableToolFormAndCompiles(t *testing.T) {
	t.Parallel()

	catalogue := registry(t)
	for _, shape := range airtableToolShapes {
		t.Run(shape.name, func(t *testing.T) {
			t.Parallel()
			tool, result := importAirtableTool(t, 2.1, shape.params)
			if tool.Type != n8n.AirtableToolNodeType || tool.TypeVersion != workflow.MustTypeVersion("2.1") {
				t.Fatalf("imported as %s v%s, want %s v2.1", tool.Type, tool.TypeVersion, n8n.AirtableToolNodeType)
			}
			if tool.Parameters["operation"] != shape.operation {
				t.Errorf("operation = %#v, want %q written down", tool.Parameters["operation"], shape.operation)
			}
			if tool.Parameters["authentication"] != "airtableTokenApi" {
				t.Errorf("authentication = %#v, want the token", tool.Parameters["authentication"])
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
			credential, found := issueOn(result, "credentials")
			if !found || !strings.Contains(credential.Reason, "airtableTokenApi") {
				t.Errorf("credential issue = %+v (found %v), want the token to attach", credential, found)
			}
			compileImported(t, result.Document, catalogue)
		})
	}
}

// What the model fills arrives as expressions, wherever it sits: the search's
// formula and bound, each column's value, the record's ID. A column the author
// fixed stays fixed.
func TestAnAirtableToolsModelValuesImportAsExpressions(t *testing.T) {
	t.Parallel()

	search, _ := importAirtableTool(t, 2.1, airtableToolShapes[0].params)
	for _, key := range []string{"filterByFormula", "limit"} {
		if got := expressionTemplate(t, search.Parameters[key]); !strings.Contains(got, "$fromAI(") {
			t.Errorf("%s = %q, want the model's value", key, got)
		}
	}
	// Version 2.1 put a read record's fields beside its id, and the import
	// keeps that for whatever reads the tool's answer.
	if search.Parameters["outputLayout"] != "flattened" {
		t.Errorf("outputLayout = %#v, want 2.1's flattened records", search.Parameters["outputLayout"])
	}

	create, _ := importAirtableTool(t, 2.1, airtableToolShapes[2].params)
	columns, _ := create.Parameters["columns"].(map[string]any)
	values, _ := columns["value"].(map[string]any)
	if got := expressionTemplate(t, values["Email"]); !strings.Contains(got, "$fromAI('email'") {
		t.Errorf("Email = %q, want the model's value", got)
	}
	if values["Source"] != "Agent" {
		t.Errorf("Source = %#v, want the author's text", values["Source"])
	}
	if columns["mappingMode"] != "defineBelow" {
		t.Errorf("mappingMode = %#v", columns["mappingMode"])
	}

	get, _ := importAirtableTool(t, 2.1, airtableToolShapes[3].params)
	if got := expressionTemplate(t, get.Parameters["id"]); !strings.Contains(got, "$fromAI('record'") {
		t.Errorf("id = %q, want the model's record ID", got)
	}
}

// n8n generates a description for a tool left at its automatic description;
// this server writes one and says so.
func TestAnAirtableToolWithNoDescriptionGetsOneWritten(t *testing.T) {
	t.Parallel()

	tool, result := importAirtableTool(t, 2.1, airtableToolShapes[1].params)
	if got := tool.Parameters["toolDescription"]; got != `Calls Tool, which runs the "search" operation.` {
		t.Errorf("toolDescription = %#v", got)
	}
	issue, found := issueOn(result, "toolDescription")
	if !found || issue.Severity != n8n.SeverityLossy {
		t.Errorf("toolDescription issue = %+v (found %v), want a lossy note", issue, found)
	}
}

func TestAnAirtableToolGoesBackOutAsN8NsAirtableTool(t *testing.T) {
	t.Parallel()

	for _, shape := range airtableToolShapes {
		_, result := importAirtableTool(t, 2.1, shape.params)
		exported := exportedTool(t, result)
		if exported.Type != "n8n-nodes-base.airtableTool" || exported.TypeVersion != 2.1 {
			t.Errorf("%s: exported as %s v%v, want n8n-nodes-base.airtableTool v2.1", shape.name, exported.Type, exported.TypeVersion)
		}
		if exported.Parameters["descriptionType"] != "manual" || exported.Parameters["toolDescription"] == "" {
			t.Errorf("%s: description = %#v / %#v", shape.name, exported.Parameters["descriptionType"], exported.Parameters["toolDescription"])
		}
	}
	_, result := importAirtableTool(t, 2.1, airtableToolShapes[0].params)
	exported := exportedTool(t, result)
	if got, _ := exported.Parameters["filterByFormula"].(string); got != "={{ $fromAI('filter', 'an Airtable formula that picks the records', 'string') }}" {
		t.Errorf("filterByFormula = %#v, want n8n's expression back", exported.Parameters["filterByFormula"])
	}
}

// What kind of call the tool makes, which base and table it reaches and how a
// write is shaped are the author's: the model, an upstream expression or
// automatic mapping there is blocked at import, on the key it is in.
func TestAnAirtableToolWhoseModelChoosesWhatItReachesIsBlocked(t *testing.T) {
	t.Parallel()

	for field, parameters := range map[string]string{
		"operation": `{"operation":"={{ $fromAI('operation', 'what to do', 'string') }}",` + airtableLocators + `,
		  "id":"recTESTRECORD0001","descriptionType":"manual","toolDescription":"Does anything"}`,
		"base": `{"operation":"search","base":{"__rl":true,"mode":"id","value":"={{ $fromAI('base', 'the base ID') }}"},
		  "table":{"__rl":true,"mode":"id","value":"Contacts"},"descriptionType":"manual","toolDescription":"Searches"}`,
		"table": `{"operation":"search","base":{"__rl":true,"mode":"id","value":"appTESTBASE000001"},
		  "table":{"__rl":true,"mode":"id","value":"={{ $json.table }}"},"descriptionType":"manual","toolDescription":"Searches"}`,
		"columns": `{"operation":"create",` + airtableLocators + `,
		  "columns":{"mappingMode":"autoMapInputData","value":{},"matchingColumns":[],"schema":[]},
		  "descriptionType":"manual","toolDescription":"Adds whatever it is given"}`,
		"options.updateAllMatches": `{"operation":"update",` + airtableLocators + `,
		  "columns":{"mappingMode":"defineBelow","value":{"Email":"={{ $fromAI('email') }}","Status":"={{ $fromAI('status') }}"},
		    "matchingColumns":["Email"],"schema":[]},
		  "options":{"updateAllMatches":"={{ $fromAI('all', 'every match', 'boolean') }}"},
		  "descriptionType":"manual","toolDescription":"Updates a contact"}`,
		"options": `{"operation":"search",` + airtableLocators + `,
		  "options":"={{ $fromAI('options', 'search options', 'json') }}","descriptionType":"manual","toolDescription":"Searches"}`,
	} {
		tool, result := importAirtableTool(t, 2.1, parameters)
		if tool.Type != n8n.AirtableToolNodeType {
			t.Errorf("%s: imported as %q, want the tool form, blocked", field, tool.Type)
			continue
		}
		issue, found := issueOn(result, field)
		if !found || issue.Severity != n8n.SeverityBlocking {
			t.Errorf("%s: issue = %+v (found %v), want a blocking issue on it; all: %#v", field, issue, found, result.Unsupported)
		}
	}
}

// The base node's own refusals come with it: OAuth2 is not how this server's
// Airtable node signs in.
func TestAnAirtableToolKeepsTheAirtableNodesRefusals(t *testing.T) {
	t.Parallel()

	tool, result := importAirtableTool(t, 2.1, `{"authentication":"airtableOAuth2Api","operation":"search",`+airtableLocators+`,
	  "descriptionType":"manual","toolDescription":"Searches"}`)
	if tool.Type != n8n.AirtableToolNodeType || tool.Parameters["authentication"] != "airtableTokenApi" {
		t.Fatalf("imported as %s with authentication %#v", tool.Type, tool.Parameters["authentication"])
	}
	if issue, found := issueOn(result, "authentication"); !found || issue.Severity != n8n.SeverityBlocking {
		t.Errorf("authentication issue = %+v (found %v), want the OAuth2 refusal", issue, found)
	}
}
