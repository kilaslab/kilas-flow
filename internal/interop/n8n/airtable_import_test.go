package n8n_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func TestAirtableTypeMatchesTheNodePack(t *testing.T) {
	t.Parallel()
	if n8n.AirtableNodeType != nodes.AirtableNodeType {
		t.Errorf("adapter has %q, node pack has %q", n8n.AirtableNodeType, nodes.AirtableNodeType)
	}
}

const airtableLocators = `"base":{"__rl":true,"value":"appTESTBASE000001","mode":"list","cachedResultName":"CRM"},
	"table":{"__rl":true,"value":"tblTESTTABLE00001","mode":"list","cachedResultName":"Contacts"}`

// airtableNodeJSON is one n8n Airtable node with a token credential.
func airtableNodeJSON(name string, version any, parameters string) string {
	return airtableNodeWith(name, version, parameters, `{"airtableTokenApi":{"id":"1","name":"Airtable token"}}`)
}

func airtableNodeWith(name string, version any, parameters, credentials string) string {
	if parameters != "" {
		parameters = "," + parameters
	}
	return fmt.Sprintf(`{"id":"%s","name":"%s","type":"n8n-nodes-base.airtable","typeVersion":%v,"position":[220,0],
	  "parameters":{%s%s},"credentials":%s}`,
		strings.ToLower(strings.ReplaceAll(name, " ", "-")), name, version, airtableLocators, parameters, credentials)
}

// airtableIssues lists a node's issues as "severity field", sorted.
func airtableIssues(result n8n.ImportResult, name string) []string {
	issues := []string{}
	for _, issue := range result.Unsupported {
		if issue.NodeName == name {
			issues = append(issues, string(issue.Severity)+" "+issue.Field)
		}
	}
	sort.Strings(issues)
	return issues
}

func airtableReason(result n8n.ImportResult, name, field string) string {
	for _, issue := range result.Unsupported {
		if issue.NodeName == name && issue.Field == field {
			return issue.Reason
		}
	}
	return ""
}

func expressionMarker(template string) map[string]any {
	return map[string]any{"mode": "expression", "value": template}
}

func TestAirtableVersion2ImportsAsItIs(t *testing.T) {
	t.Parallel()
	mapper := `"columns":{"mappingMode":"defineBelow","value":{"id":"={{ $json.id }}","Name":"={{ $json.name }}","Plain":"x"},
	  "matchingColumns":["id"],"schema":[{"id":"id","displayName":"id","type":"string","readOnly":true,"removed":false},
	  {"id":"=Name","displayName":"=Name","type":"string"}],"attemptToConvertTypes":false,"convertFieldsToString":false}`
	result := importFixture(t, sheetsWorkflow(
		airtableNodeJSON("Create", 2.2, `"operation":"create","columns":{"mappingMode":"autoMapInputData","value":{},"matchingColumns":[],"schema":[]},"options":{"typecast":true,"ignoreFields":"tmp"}`),
		airtableNodeJSON("Update", 2.1, `"operation":"update",`+mapper+`,"options":{"updateAllMatches":true}`),
		airtableNodeJSON("Upsert", 2, `"operation":"upsert",`+mapper),
		airtableNodeJSON("Search", 2.1, `"operation":"search","filterByFormula":"={Email}='{{ $json.email }}'","returnAll":false,"limit":5,
		  "sort":{"property":[{"field":"Name","direction":"desc"}]},"options":{"fields":["Name","Email"],"view":{"__rl":true,"value":"viwTESTVIEW000001","mode":"id"}}`),
		airtableNodeJSON("Old Search", 2, `"operation":"search"`),
		airtableNodeJSON("Get", 2.2, `"operation":"get","id":"={{ $json.recordId }}","options":{}`),
		airtableNodeJSON("Default", 2.1, `"id":"rec00000000000001"`),
		airtableNodeJSON("Delete", 2, `"operation":"deleteRecord","id":"rec00000000000001"`),
	))

	for name, want := range map[string]struct {
		operation string
		layout    any
		once      bool
	}{
		"Create": {"create", nil, false}, "Update": {"update", nil, false}, "Upsert": {"upsert", nil, false},
		"Search": {"search", "flattened", false}, "Old Search": {"search", "flattened", true},
		"Get": {"get", nil, false}, "Default": {"get", "flattened", false}, "Delete": {"deleteRecord", nil, false},
	} {
		node := nodeByName(result.Document, name)
		if node.Type != n8n.AirtableNodeType {
			t.Fatalf("%s imported as %q", name, node.Type)
		}
		// The one thing to do is attach the token.
		if issues := airtableIssues(result, name); !reflect.DeepEqual(issues, []string{"blocking credentials"}) {
			t.Errorf("%s issues = %v, want only the credential to attach", name, issues)
		}
		if node.Parameters["operation"] != want.operation || node.Parameters["outputLayout"] != want.layout ||
			node.Parameters["authentication"] != "airtableTokenApi" {
			t.Errorf("%s parameters = %#v, want operation %s and layout %v", name, node.Parameters, want.operation, want.layout)
		}
		if once, _ := node.Settings["executeOnce"].(bool); once != want.once {
			t.Errorf("%s executeOnce = %v, want %v: version 2.0 searched once for the whole input", name, once, want.once)
		}
		if base, ok := property.ReadLocator(node.Parameters["base"]); !ok || base.Value != "appTESTBASE000001" || base.CachedResultName != "CRM" {
			t.Errorf("%s base = %#v", name, node.Parameters["base"])
		}
	}

	update := nodeByName(result.Document, "Update").Parameters
	columns := update["columns"].(map[string]any)
	values := columns["value"].(map[string]any)
	if !reflect.DeepEqual(values["Name"], expressionMarker("{{ $json.name }}")) || values["Plain"] != "x" {
		t.Errorf("columns.value = %#v, want the expressions marked", values)
	}
	// The schema is data: a column named "=Name" is not an expression.
	if schema := columns["schema"].([]any)[1].(map[string]any); schema["id"] != "=Name" {
		t.Errorf("schema = %#v, want the column names untouched", schema)
	}
	search := nodeByName(result.Document, "Search").Parameters
	if !reflect.DeepEqual(search["filterByFormula"], expressionMarker("{Email}='{{ $json.email }}'")) || search["limit"] != 5.0 {
		t.Errorf("search = %#v", search)
	}
	if get := nodeByName(result.Document, "Get").Parameters; !reflect.DeepEqual(get["id"], expressionMarker("{{ $json.recordId }}")) {
		t.Errorf("get id = %#v", get["id"])
	}
}

func TestAirtableVersion1ImportsOntoTheVersion2Names(t *testing.T) {
	t.Parallel()
	v1Locators := `"application":{"__rl":true,"value":"https://airtable.com/appTESTBASE000001/tblTESTTABLE00001","mode":"url"},
	  "table":{"__rl":true,"value":"Contacts","mode":"id"}`
	v1 := func(name, parameters string) string {
		return fmt.Sprintf(`{"id":"%s","name":"%s","type":"n8n-nodes-base.airtable","typeVersion":1,"position":[220,0],
		  "parameters":{"authentication":"airtableTokenApi",%s,%s},"credentials":{"airtableTokenApi":{"id":"1","name":"t"}}}`,
			strings.ToLower(strings.ReplaceAll(name, " ", "-")), name, v1Locators, parameters)
	}
	result := importFixture(t, sheetsWorkflow(
		v1("Append All", `"operation":"append","options":{"typecast":true,"bulkSize":10}`),
		v1("Append Some", `"operation":"append","addAllFields":false,"fields":["Name","Email"]`),
		v1("Update All", `"operation":"update","id":"={{$json[\"id\"]}}","options":{"ignoreFields":"tmp"}`),
		v1("Update Some", `"operation":"update","id":"={{ $json.recordId }}","updateAllFields":false,"fields":["Status"]`),
		v1("Update Fixed", `"operation":"update","id":"rec00000000000001"`),
		v1("List", `"operation":"list","returnAll":false,"limit":20,"additionalOptions":{"fields":["Name"],"filterByFormula":"{Status}='open'","view":"Grid view","sort":{"property":[{"field":"Name","direction":"asc"}]}}`),
		v1("Read", `"operation":"read","id":"={{ $json.id }}"`),
		v1("Delete", `"operation":"delete","id":"rec00000000000001","options":{"bulkSize":5}`),
		v1("Download", `"operation":"list","downloadAttachments":true,"downloadFieldNames":"Photo"`),
	))

	want := map[string][]string{
		"Append All":   {"blocking credentials", "dropped options.bulkSize"},
		"Append Some":  {"blocking credentials"},
		"Update All":   {"blocking credentials"},
		"Update Some":  {"blocking credentials"},
		"Update Fixed": {"blocking credentials", "blocking id"},
		"List":         {"blocking credentials"},
		"Read":         {"blocking credentials"},
		"Delete":       {"blocking credentials", "dropped options.bulkSize"},
		"Download":     {"blocking credentials", "blocking downloadAttachments"},
	}
	for name, issues := range want {
		if got := airtableIssues(result, name); !reflect.DeepEqual(got, issues) {
			t.Errorf("%s issues = %v, want %v", name, got, issues)
		}
		node := nodeByName(result.Document, name)
		if base, ok := property.ReadLocator(node.Parameters["base"]); !ok || base.Mode != "url" {
			t.Errorf("%s base = %#v, want the application locator", name, node.Parameters["base"])
		}
		if node.Parameters["outputLayout"] != "nested" || node.Parameters["application"] != nil {
			t.Errorf("%s parameters = %#v, want version 1's nested records and no application key", name, node.Parameters)
		}
	}
	if !strings.Contains(airtableReason(result, "Update Fixed", "id"), `"rec00000000000001"`) {
		t.Errorf("the id issue does not name the record: %q", airtableReason(result, "Update Fixed", "id"))
	}

	columnsOf := func(name string) map[string]any {
		return nodeByName(result.Document, name).Parameters["columns"].(map[string]any)
	}
	if appended := nodeByName(result.Document, "Append All").Parameters; appended["operation"] != "create" ||
		columnsOf("Append All")["mappingMode"] != "autoMapInputData" || !reflect.DeepEqual(appended["options"], map[string]any{"typecast": true}) {
		t.Errorf("Append All = %#v", appended)
	}
	if some := columnsOf("Append Some"); some["mappingMode"] != "defineBelow" ||
		!reflect.DeepEqual(some["value"], map[string]any{"Name": expressionMarker(`{{ $json["Name"] }}`), "Email": expressionMarker(`{{ $json["Email"] }}`)}) {
		t.Errorf("Append Some columns = %#v", some)
	}
	if all := columnsOf("Update All"); all["mappingMode"] != "autoMapInputData" || !reflect.DeepEqual(all["matchingColumns"], []any{"id"}) {
		t.Errorf("Update All columns = %#v", all)
	}
	if some := columnsOf("Update Some"); some["mappingMode"] != "defineBelow" || !reflect.DeepEqual(some["matchingColumns"], []any{"id"}) ||
		!reflect.DeepEqual(some["value"], map[string]any{"Status": expressionMarker(`{{ $json["Status"] }}`), "id": expressionMarker("{{ $json.recordId }}")}) {
		t.Errorf("Update Some columns = %#v", some)
	}
	list := nodeByName(result.Document, "List")
	if list.Parameters["operation"] != "search" || list.Parameters["returnAll"] != false || list.Parameters["limit"] != 20.0 ||
		list.Parameters["filterByFormula"] != "{Status}='open'" || list.Settings["executeOnce"] != true {
		t.Errorf("List = %#v %#v", list.Parameters, list.Settings)
	}
	if view, ok := property.ReadLocator(list.Parameters["options"].(map[string]any)["view"]); !ok || view.Value != "Grid view" {
		t.Errorf("List view = %#v, want a locator", list.Parameters["options"])
	}
	if read := nodeByName(result.Document, "Read").Parameters; read["operation"] != "get" {
		t.Errorf("Read = %#v", read)
	}
	if remove := nodeByName(result.Document, "Delete").Parameters; remove["operation"] != "deleteRecord" || remove["id"] != "rec00000000000001" {
		t.Errorf("Delete = %#v", remove)
	}
}

func TestAirtableSignInsAndFeaturesThisServerLacksAreBlockingWithAdvice(t *testing.T) {
	t.Parallel()
	result := importFixture(t, sheetsWorkflow(
		airtableNodeWith("OAuth", 2.1, `"authentication":"airtableOAuth2Api","operation":"get","id":"rec00000000000001"`,
			`{"airtableOAuth2Api":{"id":"1","name":"o"}}`),
		airtableNodeWith("Legacy", 1, `"operation":"read","id":"rec00000000000001"`, `{"airtableApi":{"id":"1","name":"k"}}`),
		airtableNodeJSON("Bases", 2.1, `"resource":"base","operation":"getMany"`),
		airtableNodeJSON("Attachments", 2.2, `"operation":"get","id":"rec00000000000001","options":{"downloadFields":["Photo"]}`),
		airtableNodeJSON("Unknown", 2.2, `"operation":"merge"`),
	))
	for name, want := range map[string][]string{
		"OAuth":       {"blocking authentication", "blocking credentials", "blocking credentials"},
		"Legacy":      {"blocking authentication", "blocking credentials", "blocking credentials"},
		"Bases":       {"blocking credentials", "blocking operation", "blocking resource"},
		"Attachments": {"blocking credentials", "blocking options.downloadFields"},
		"Unknown":     {"blocking credentials", "blocking operation"},
	} {
		if got := airtableIssues(result, name); !reflect.DeepEqual(got, want) {
			t.Errorf("%s issues = %v, want %v", name, got, want)
		}
	}
	if reason := airtableReason(result, "OAuth", "authentication"); !strings.Contains(reason, "personal access token") {
		t.Errorf("the OAuth2 issue gives no advice: %q", reason)
	}
	if reason := airtableReason(result, "Legacy", "authentication"); !strings.Contains(reason, "retired") {
		t.Errorf("the API key issue gives no advice: %q", reason)
	}
	// Both arrive set to the token, so attaching one is what is left.
	for _, name := range []string{"OAuth", "Legacy"} {
		if got := nodeByName(result.Document, name).Parameters["authentication"]; got != "airtableTokenApi" {
			t.Errorf("%s authentication = %#v", name, got)
		}
	}
}

// The template-shaped fixture imports with nothing to do but attach the token
// credential every Airtable node names, which is what the template scoreboard
// counts as ready.
func TestAirtableTemplateFixtureImportsReadyToAttachACredential(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join("testdata", "n8n_airtable_template.json"))
	if err != nil {
		t.Fatal(err)
	}
	catalog := registry(t)
	result, err := n8n.Import(raw, catalog)
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	airtableNodes := 0
	for _, node := range result.Document.Nodes {
		if node.Type != n8n.AirtableNodeType {
			continue
		}
		airtableNodes++
		definition, found := catalog.Lookup(node.Type, node.TypeVersion)
		if !found || !containsAll(definition.RequiredCredentials, "airtableTokenApi") {
			t.Errorf("%s does not take an airtableTokenApi credential: %#v", node.Name, definition.RequiredCredentials)
		}
	}
	if airtableNodes != 4 {
		t.Fatalf("imported %d Airtable nodes, want 4", airtableNodes)
	}
	if _, known := credentials.Default().Get("airtableTokenApi"); !known {
		t.Fatal("airtableTokenApi is not a registered credential type")
	}
	for _, issue := range result.Unsupported {
		if issue.Severity == n8n.SeverityBlocking && issue.Field == "credentials" && strings.Contains(issue.Reason, "airtableTokenApi") {
			continue
		}
		t.Errorf("issue on %s: %s %s: %s", issue.NodeName, issue.Severity, issue.Field, issue.Reason)
	}
	// Compiles once a credential is bound.
	document := result.Document
	document.ID = "wf_airtable"
	for index := range document.Nodes {
		if document.Nodes[index].Type == n8n.AirtableNodeType {
			document.Nodes[index].Credentials = map[string]string{"airtableTokenApi": "cred"}
		}
	}
	if _, err := workflow.Compile(document, catalog); err != nil {
		t.Errorf("Compile() error = %v", err)
	}
}

func containsAll(list []string, wanted ...string) bool {
	for _, want := range wanted {
		found := false
		for _, entry := range list {
			if entry == want {
				found = true
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// A read's record layout is a version difference in n8n, so the export writes
// the version whose layout the node uses, and never the native parameter.
func TestAirtableExportWritesTheVersionItsLayoutNeeds(t *testing.T) {
	t.Parallel()
	imported := importFixture(t, sheetsWorkflow(
		airtableNodeJSON("Search", 2.1, `"operation":"search","filterByFormula":"={Email}='{{ $json.email }}'"`),
		airtableNodeJSON("Nested Search", 2.1, `"operation":"search"`),
		airtableNodeJSON("Old Search", 2, `"operation":"search"`),
		airtableNodeJSON("Update", 2.1, `"operation":"update","columns":{"mappingMode":"autoMapInputData","value":{},"matchingColumns":["id"],"schema":[]}`),
		airtableNodeJSON("Get", 2.2, `"operation":"get","id":"rec00000000000001"`),
		airtableNodeWith("Read", 1, `"authentication":"airtableTokenApi","operation":"read","id":"rec00000000000001"`, `{}`),
	))
	document := imported.Document
	for index := range document.Nodes {
		if document.Nodes[index].Name == "Nested Search" {
			document.Nodes[index].Parameters["outputLayout"] = "nested"
		}
	}
	// Authored here: the registered version, flattened.
	document.Nodes = append(document.Nodes, workflow.Node{
		ID: "native", Name: "Native", Type: n8n.AirtableNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"operation": "search", "outputLayout": "flattened",
			"base":  map[string]any{"__rl": true, "mode": "id", "value": "appTESTBASE000001"},
			"table": map[string]any{"__rl": true, "mode": "id", "value": "Contacts"}},
	})
	exported, err := n8n.Export(document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	for name, version := range map[string]float64{
		"Search": 2.1, "Nested Search": 2.2, "Old Search": 2, "Update": 2.1, "Get": 2.2, "Read": 2.2, "Native": 2.1,
	} {
		node := exportedNode(t, exported.Document, name)
		if node.Type != "n8n-nodes-base.airtable" || node.TypeVersion != version {
			t.Errorf("%s exported as %s %v, want version %v", name, node.Type, node.TypeVersion, version)
		}
		if _, present := node.Parameters["outputLayout"]; present {
			t.Errorf("%s exported the native outputLayout parameter", name)
		}
	}
	if old := exportedNode(t, exported.Document, "Old Search"); !old.ExecuteOnce {
		t.Error("the 2.0 search lost executeOnce on export")
	}
	encoded, _ := json.Marshal(exported.Document)
	if !strings.Contains(string(encoded), `"={Email}='{{ $json.email }}'"`) || strings.Contains(string(encoded), `"mode":"expression"`) {
		t.Errorf("the export does not restore the formula expression: %s", encoded)
	}

	// And it imports back as it was.
	again := importFixture(t, string(encoded))
	for _, name := range []string{"Search", "Nested Search", "Native"} {
		before := nodeByName(document, name).Parameters["outputLayout"]
		if after := nodeByName(again.Document, name).Parameters["outputLayout"]; (before == "flattened") != (after == "flattened") {
			t.Errorf("%s outputLayout went %v → %v across a round trip", name, before, after)
		}
	}
}

// An operation given as an expression may read, so the import set it to the
// layout of the version it came from, and the export follows that layout,
// whichever way the expression is stored.
func TestAirtableAnExpressionOperationKeepsItsLayoutAcrossARoundTrip(t *testing.T) {
	t.Parallel()
	imported := importFixture(t, sheetsWorkflow(
		airtableNodeJSON("Flat", 2.1, `"operation":"={{ $json.op }}"`),
		airtableNodeJSON("Nested", 2.2, `"operation":"={{ $json.op }}"`),
	))
	document := imported.Document
	if layout := nodeByName(document, "Flat").Parameters["outputLayout"]; layout != "flattened" {
		t.Fatalf("Flat imported with layout %v, want flattened", layout)
	}
	// Authored here: the operation as expression text, the layout flattened.
	document.Nodes = append(document.Nodes, workflow.Node{
		ID: "native", Name: "Native", Type: n8n.AirtableNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"operation": "={{ $json.op }}", "outputLayout": "flattened",
			"base":  map[string]any{"__rl": true, "mode": "id", "value": "appTESTBASE000001"},
			"table": map[string]any{"__rl": true, "mode": "id", "value": "Contacts"}},
	})
	exported, err := n8n.Export(document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	for name, version := range map[string]float64{"Flat": 2.1, "Nested": 2.2, "Native": 2.1} {
		if node := exportedNode(t, exported.Document, name); node.TypeVersion != version {
			t.Errorf("%s exported at %v, want %v", name, node.TypeVersion, version)
		}
	}
	encoded, _ := json.Marshal(exported.Document)
	again := importFixture(t, string(encoded))
	for name, want := range map[string]any{"Flat": "flattened", "Nested": nil, "Native": "flattened"} {
		if layout := nodeByName(again.Document, name).Parameters["outputLayout"]; layout != want {
			t.Errorf("%s came back with layout %v, want %v", name, layout, want)
		}
	}
}
