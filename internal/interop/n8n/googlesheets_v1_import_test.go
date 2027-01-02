package n8n_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const sheetsV1Type = "n8n-nodes-base.googleSheets"

// importSheetsV1 imports one version 1 or 2 Google Sheets step.
func importSheetsV1(t *testing.T, version float64, parameters string) (workflow.Node, n8n.ImportResult) {
	t.Helper()
	imported, result := importNode(t, sheetsV1Type, version, parameters)
	if imported.Type != n8n.GoogleSheetsNodeType {
		t.Fatalf("imported as %q, want the native Google Sheets node; issues %#v", imported.Type, result.Unsupported)
	}
	return imported, result
}

// sheetsIssues are the issues of one severity on the Legacy step, by field.
func sheetsIssues(result n8n.ImportResult, severity n8n.IssueSeverity) map[string]string {
	found := map[string]string{}
	for _, issue := range result.Unsupported {
		if issue.NodeName == "Legacy" && issue.Severity == severity {
			found[issue.Field] += issue.Reason + " | "
		}
	}
	return found
}

// asJSON compares parameter trees by their JSON, so a float64 and an int
// written by hand in a test read the same.
func asJSON(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func wantParameter(t *testing.T, parameters map[string]any, key string, want any) {
	t.Helper()
	if got, wanted := asJSON(t, parameters[key]), asJSON(t, want); got != wanted {
		t.Errorf("%s = %s, want %s", key, got, wanted)
	}
}

// validatesAsSheets runs the native node's own checks on what the import
// made, with a credential bound, as activation would: a step that reports
// nothing blocking but which the node then refuses would be a template counted
// ready that is not.
func validatesAsSheets(t *testing.T, imported workflow.Node) {
	t.Helper()
	definition, found := registry(t).Lookup(n8n.GoogleSheetsNodeType, imported.TypeVersion)
	if !found {
		t.Fatal("the Google Sheets node is not registered")
	}
	for _, key := range definition.RequiredFor(imported.Parameters, imported.TypeVersion) {
		if value, present := imported.Parameters[key]; !present || value == nil || value == "" {
			t.Fatalf("the imported step lacks %s, which it requires", key)
		}
	}
	resolved, ok := registry(t).Resolve(n8n.GoogleSheetsNodeType, imported.TypeVersion)
	if !ok {
		t.Fatal("the Google Sheets node does not resolve")
	}
	credentialType := nodes.GoogleSheetsCredentialType
	if imported.Parameters["authentication"] == nodes.SheetsAuthServiceAccount {
		credentialType = credentials.GoogleServiceAccountType
	}
	if err := resolved.Validate(workflow.Node{
		Parameters:  imported.Parameters,
		Credentials: map[string]string{credentialType: "cred"},
	}); err != nil {
		t.Fatalf("Validate() = %v, want the imported step accepted", err)
	}
}

// The shape every version 1 template in the corpus uses: OAuth2, an append to
// a range with no tab, and the spreadsheet by its ID.
func TestAVersion1AppendLandsOnTheNativeNode(t *testing.T) {
	t.Parallel()
	imported, result := importSheetsV1(t, 1,
		`{"authentication":"oAuth2","operation":"append","range":"A:B","sheetId":"1AbCdEf","options":{}}`)

	if blocking := sheetsIssues(result, n8n.SeverityBlocking); len(blocking) != 0 {
		t.Fatalf("blocking issues = %v, want none", blocking)
	}
	wantParameter(t, imported.Parameters, "authentication", "oAuth2")
	wantParameter(t, imported.Parameters, "operation", "append")
	wantParameter(t, imported.Parameters, "documentId", map[string]any{"__rl": true, "mode": "id", "value": "1AbCdEf"})
	wantParameter(t, imported.Parameters, "sheetName", map[string]any{"__rl": true, "mode": "id", "value": "0"})
	wantParameter(t, imported.Parameters, "columns", map[string]any{
		"mappingMode": "autoMapInputData", "value": map[string]any{}, "matchingColumns": []any{}, "schema": []any{},
	})
	wantParameter(t, imported.Parameters, "options", map[string]any{
		"cellFormat": "RAW", "handlingExtraData": "ignoreIt", "useAppend": true,
	})
	for _, gone := range []string{"range", "sheetId", "keyRow", "dataStartRow"} {
		if _, present := imported.Parameters[gone]; present {
			t.Errorf("%s was carried, want it rewritten into the native shape", gone)
		}
	}
	lossy := sheetsIssues(result, n8n.SeverityLossy)
	if !strings.Contains(lossy["sheetName"], "first tab") {
		t.Errorf("lossy issues = %v, want the first-tab guess named", lossy)
	}
	if !strings.Contains(lossy["range"], "columns A to B") {
		t.Errorf("lossy issues = %v, want the column range named", lossy)
	}
	validatesAsSheets(t, imported)
}

// Each version left its default sign-in out of the file: version 1 a service
// account and version 2 OAuth2. Both are sign-ins this server offers, so each
// imports with the one it read and nothing blocking.
func TestEachVersionsDefaultSignInIsTheOneRead(t *testing.T) {
	t.Parallel()
	parameters := `{"operation":"append","range":"Log!A:C","sheetId":"1AbCdEf"}`

	v1, result := importSheetsV1(t, 1, parameters)
	if blocking := sheetsIssues(result, n8n.SeverityBlocking); len(blocking) != 0 {
		t.Errorf("blocking issues = %v, want none for version 1's service account default", blocking)
	}
	wantParameter(t, v1.Parameters, "authentication", "serviceAccount")
	validatesAsSheets(t, v1)

	v2, result := importSheetsV1(t, 2, parameters)
	if blocking := sheetsIssues(result, n8n.SeverityBlocking); len(blocking) != 0 {
		t.Errorf("blocking issues = %v, want none for version 2's OAuth2 default", blocking)
	}
	wantParameter(t, v2.Parameters, "authentication", "oAuth2")
	wantParameter(t, v2.Parameters, "sheetName", map[string]any{"__rl": true, "mode": "name", "value": "Log"})
	if lossy := sheetsIssues(result, n8n.SeverityLossy); strings.Contains(lossy["sheetName"], "first tab") {
		t.Errorf("lossy issues = %v, want no first-tab guess when the range names its tab", lossy)
	}
	validatesAsSheets(t, v2)

	v2, result = importSheetsV1(t, 2, `{"authentication":"serviceAccount","range":"A:B","sheetId":"x"}`)
	if blocking := sheetsIssues(result, n8n.SeverityBlocking); len(blocking) != 0 {
		t.Errorf("blocking issues = %v, want none for a version 2 service account", blocking)
	}
	wantParameter(t, v2.Parameters, "authentication", "serviceAccount")
}

// A read keeps its cells and its header row where version 1 found them.
func TestAVersion1ReadKeepsItsTableWhereItWas(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		parameters string
		tab        any
		location   map[string]any
		columnNote bool
	}{
		"the default range, with no operation key": {
			`{"authentication":"oAuth2","sheetId":"d"}`,
			map[string]any{"__rl": true, "mode": "id", "value": "0"},
			map[string]any{"rangeDefinition": "specifyRangeA1", "range": "A:F"},
			false,
		},
		"a quoted tab with a quote in its title": {
			`{"authentication":"oAuth2","operation":"read","sheetId":"d","range":"'Q1 ''24'!B3:D"}`,
			map[string]any{"__rl": true, "mode": "name", "value": "Q1 '24"},
			map[string]any{"rangeDefinition": "specifyRangeA1", "range": "B3:D"},
			false,
		},
		"column names two rows down": {
			`{"authentication":"oAuth2","operation":"read","sheetId":"d","range":"A:F","keyRow":2,"dataStartRow":3}`,
			map[string]any{"__rl": true, "mode": "id", "value": "0"},
			map[string]any{"rangeDefinition": "specifyRangeA1", "range": "A3:F"},
			false,
		},
		"column names one row into a bounded range": {
			`{"authentication":"oAuth2","operation":"read","sheetId":"d","range":"Sheet1!B2:D9","keyRow":1,"dataStartRow":2}`,
			map[string]any{"__rl": true, "mode": "name", "value": "Sheet1"},
			map[string]any{"rangeDefinition": "specifyRangeA1", "range": "B3:D9"},
			false,
		},
		"a gap between the column names and the data": {
			`{"authentication":"oAuth2","operation":"read","sheetId":"d","range":"Data!A2:C","keyRow":0,"dataStartRow":3}`,
			map[string]any{"__rl": true, "mode": "name", "value": "Data"},
			map[string]any{"rangeDefinition": "specifyRange", "headerRow": 2, "firstDataRow": 5},
			true,
		},
		"a whole tab named alone": {
			`{"authentication":"oAuth2","operation":"read","sheetId":"d","range":"Contacts"}`,
			map[string]any{"__rl": true, "mode": "name", "value": "Contacts"},
			map[string]any{"rangeDefinition": "specifyRangeA1", "range": ""},
			false,
		},
		"a whole tab with its column names further down": {
			`{"authentication":"oAuth2","operation":"read","sheetId":"d","range":"Contacts","keyRow":1,"dataStartRow":2}`,
			map[string]any{"__rl": true, "mode": "name", "value": "Contacts"},
			map[string]any{"rangeDefinition": "specifyRange", "headerRow": 2, "firstDataRow": 3},
			false,
		},
		"numbers written as text": {
			`{"authentication":"oAuth2","operation":"read","sheetId":"d","range":"A1:C","keyRow":"1","dataStartRow":"2"}`,
			map[string]any{"__rl": true, "mode": "id", "value": "0"},
			map[string]any{"rangeDefinition": "specifyRangeA1", "range": "A2:C"},
			false,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			imported, result := importSheetsV1(t, 1, test.parameters)
			if blocking := sheetsIssues(result, n8n.SeverityBlocking); len(blocking) != 0 {
				t.Fatalf("blocking issues = %v, want none", blocking)
			}
			wantParameter(t, imported.Parameters, "operation", "read")
			wantParameter(t, imported.Parameters, "combineFilters", "AND")
			wantParameter(t, imported.Parameters, "sheetName", test.tab)
			wantParameter(t, imported.Parameters, "options", map[string]any{
				"dataLocationOnSheet": map[string]any{"values": test.location},
				"outputFormatting":    map[string]any{"values": map[string]any{"general": "UNFORMATTED_VALUE", "date": "SERIAL_NUMBER"}},
			})
			lossy := sheetsIssues(result, n8n.SeverityLossy)
			if !strings.Contains(lossy["operation"], "empty value for an empty cell") {
				t.Errorf("lossy issues = %v, want the row-shape difference named", lossy)
			}
			// Version 1 read the range once, whatever number of items came in.
			if imported.Settings["executeOnce"] != true {
				t.Errorf("settings = %v, want the read to run once", imported.Settings)
			}
			if _, named := lossy["range"]; named != test.columnNote {
				t.Errorf("lossy issues = %v, want a column-range note: %v", lossy, test.columnNote)
			}
			validatesAsSheets(t, imported)
		})
	}
}

// The render mode crosses; a step that already runs once, or already passes an
// empty item on, is not told to.
func TestAVersion1ReadsOptionsCrossOrAreAlreadyMet(t *testing.T) {
	t.Parallel()
	imported, result := importSheetsV1(t, 1,
		`{"authentication":"oAuth2","sheetId":"d","options":{"valueRenderMode":"FORMATTED_VALUE","continue":true}}`)
	options, _ := imported.Parameters["options"].(map[string]any)
	wantParameter(t, options, "outputFormatting", map[string]any{"values": map[string]any{"general": "FORMATTED_VALUE", "date": "SERIAL_NUMBER"}})
	if lossy := sheetsIssues(result, n8n.SeverityLossy); !strings.Contains(lossy["options.continue"], "Always output data") {
		t.Errorf("lossy issues = %v, want the empty-item option named", lossy)
	}

	fixture := `{"name":"Settled","nodes":[
	  {"id":"a","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	  {"id":"b","name":"Legacy","type":"n8n-nodes-base.googleSheets","typeVersion":1,"position":[220,0],"executeOnce":true,"alwaysOutputData":true,
	   "parameters":{"authentication":"oAuth2","sheetId":"d","options":{"continue":true}}}],
	  "connections":{"Manual":{"main":[[{"node":"Legacy","type":"main","index":0}]]}}}`
	result = importFixture(t, fixture)
	lossy := sheetsIssues(result, n8n.SeverityLossy)
	if strings.Contains(lossy["operation"], "Execute once") || lossy["options.continue"] != "" {
		t.Errorf("lossy issues = %v, want nothing said of settings the step already has", lossy)
	}
	settings := nodeByName(result.Document, "Legacy").Settings
	if settings["executeOnce"] != true || settings["alwaysOutputData"] != true {
		t.Errorf("settings = %v, want the step's own settings kept", settings)
	}
}

// A lookup is a read with one filter, and stops at the first match unless it
// asked for them all.
func TestAVersion1LookupIsAFilteredRead(t *testing.T) {
	t.Parallel()
	imported, result := importSheetsV1(t, 1,
		`{"authentication":"oAuth2","operation":"lookup","sheetId":"={{ $json.doc }}","range":"People!A:D","lookupColumn":"email","lookupValue":"={{ $json.email }}"}`)
	if blocking := sheetsIssues(result, n8n.SeverityBlocking); len(blocking) != 0 {
		t.Fatalf("blocking issues = %v, want none", blocking)
	}
	wantParameter(t, imported.Parameters, "operation", "read")
	documentID, _ := imported.Parameters["documentId"].(map[string]any)
	if body := expressionBody(documentID["value"]); body != "{{ $json.doc }}" {
		t.Errorf("documentId = %#v, want the spreadsheet ID kept as an expression", documentID)
	}
	filters, _ := imported.Parameters["filtersUI"].(map[string]any)
	values, _ := filters["values"].([]any)
	if len(values) != 1 {
		t.Fatalf("filtersUI = %#v, want one filter", filters)
	}
	filter, _ := values[0].(map[string]any)
	if filter["lookupColumn"] != "email" || expressionBody(filter["lookupValue"]) != "{{ $json.email }}" {
		t.Errorf("filter = %#v, want the email column matched against the item's email", filter)
	}
	options, _ := imported.Parameters["options"].(map[string]any)
	if options["returnFirstMatch"] != true {
		t.Errorf("options = %#v, want the first match only, version 1's default", options)
	}
	if lossy := sheetsIssues(result, n8n.SeverityLossy); !strings.Contains(lossy["options.returnAllMatches"], "empty item") {
		t.Errorf("lossy issues = %v, want the empty item for a missed value named", lossy)
	}
	validatesAsSheets(t, imported)

	imported, result = importSheetsV1(t, 1,
		`{"authentication":"oAuth2","operation":"lookup","sheetId":"d","lookupColumn":"email","lookupValue":"a@b.c","options":{"returnAllMatches":true}}`)
	options, _ = imported.Parameters["options"].(map[string]any)
	if options["returnFirstMatch"] != false {
		t.Errorf("options = %#v, want every match", options)
	}
	if lossy := sheetsIssues(result, n8n.SeverityLossy); lossy["options.returnAllMatches"] != "" {
		t.Errorf("lossy issues = %v, want no empty-item note when every match is returned", lossy)
	}
}

// Update and upsert match rows on the key column, with the table where
// version 1 found it.
func TestAVersion1UpdateAndUpsertMatchOnTheirKey(t *testing.T) {
	t.Parallel()
	imported, result := importSheetsV1(t, 1,
		`{"authentication":"oAuth2","operation":"update","sheetId":"d","range":"Leads!A:Z","key":"email","keyRow":1,"dataStartRow":2,"options":{"valueInputMode":"USER_ENTERED"}}`)
	if blocking := sheetsIssues(result, n8n.SeverityBlocking); len(blocking) != 0 {
		t.Fatalf("blocking issues = %v, want none", blocking)
	}
	wantParameter(t, imported.Parameters, "operation", "update")
	wantParameter(t, imported.Parameters, "columns", map[string]any{
		"mappingMode": "autoMapInputData", "value": map[string]any{}, "matchingColumns": []any{"email"}, "schema": []any{},
	})
	wantParameter(t, imported.Parameters, "options", map[string]any{
		"cellFormat": "USER_ENTERED", "handlingExtraData": "ignoreIt",
		"locationDefine": map[string]any{"values": map[string]any{"headerRow": 2, "firstDataRow": 3}},
	})
	validatesAsSheets(t, imported)

	imported, result = importSheetsV1(t, 1,
		`{"authentication":"oAuth2","operation":"upsert","sheetId":"d","range":"A:C","options":{"valueRenderMode":"FORMULA"}}`)
	if blocking := sheetsIssues(result, n8n.SeverityBlocking); len(blocking) != 0 {
		t.Fatalf("blocking issues = %v, want none", blocking)
	}
	wantParameter(t, imported.Parameters, "operation", "appendOrUpdate")
	wantParameter(t, imported.Parameters, "columns", map[string]any{
		"mappingMode": "autoMapInputData", "value": map[string]any{}, "matchingColumns": []any{"id"}, "schema": []any{},
	})
	wantParameter(t, imported.Parameters, "options", map[string]any{"cellFormat": "RAW", "handlingExtraData": "ignoreIt", "useAppend": true})
	if lossy := sheetsIssues(result, n8n.SeverityLossy); !strings.Contains(lossy["options.valueRenderMode"], "FORMULA") {
		t.Errorf("lossy issues = %v, want the key comparison named", lossy)
	}
	validatesAsSheets(t, imported)
}

func TestAVersion1ClearClearsItsRange(t *testing.T) {
	t.Parallel()
	imported, _ := importSheetsV1(t, 1, `{"authentication":"oAuth2","operation":"clear","sheetId":"d","range":"Log!A2:C"}`)
	wantParameter(t, imported.Parameters, "operation", "clear")
	wantParameter(t, imported.Parameters, "clear", "specificRange")
	wantParameter(t, imported.Parameters, "range", "A2:C")
	validatesAsSheets(t, imported)

	imported, _ = importSheetsV1(t, 1, `{"authentication":"oAuth2","operation":"clear","sheetId":"d","range":"Log"}`)
	wantParameter(t, imported.Parameters, "clear", "wholeSheet")
	if _, present := imported.Parameters["range"]; present {
		t.Errorf("range = %#v, want none when the whole tab is cleared", imported.Parameters["range"])
	}
}

func TestAVersion1StepNamesWhatItCannotCarry(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		parameters string
		field      string
		want       string
	}{
		"raw rows":                 {`{"rawData":true,"dataProperty":"rows"}`, "rawData", "raw lists"},
		"raw rows to update":       {`{"operation":"update","rawData":true}`, "rawData", "raw lists"},
		"nested paths":             {`{"operation":"append","options":{"usePathForKeyRow":true}}`, "options.usePathForKeyRow", "dotted"},
		"a computed range":         {`{"range":"={{ $json.tab }}!A:C"}`, "range", "expression"},
		"a named range":            {`{"range":"Sheet1!Totals"}`, "range", "A1 notation"},
		"a computed header row":    {`{"keyRow":"={{ 1 }}"}`, "keyRow", "whole number"},
		"data above its header":    {`{"keyRow":2,"dataStartRow":1}`, "dataStartRow", "below the column names"},
		"update data above header": {`{"operation":"update","keyRow":2,"dataStartRow":2}`, "dataStartRow", "below the column names"},
		"a computed lookup column": {`{"operation":"lookup","lookupColumn":"={{ $json.c }}","lookupValue":"x"}`, "lookupColumn", "column"},
		"a computed key":           {`{"operation":"upsert","key":"={{ $json.k }}"}`, "key", "matched rows on"},
		"the old delete":           {`{"operation":"delete","toDelete":{"rows":[{"sheetId":0,"startIndex":1,"amount":1}]}}`, "operation", "Delete"},
		"creating a sheet":         {`{"operation":"create","title":"New"}`, "operation", "whole tab"},
		"removing a sheet":         {`{"operation":"remove"}`, "operation", "whole tab"},
		"the spreadsheet resource": {`{"resource":"spreadsheet","operation":"create"}`, "resource", "spreadsheet"},
		"an unknown operation":     {`{"operation":"archive"}`, "operation", "archive"},
		"a computed operation":     {`{"operation":"={{ $json.op }}"}`, "operation", "$json.op"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			parameters := strings.Replace(test.parameters, "{", `{"authentication":"oAuth2","sheetId":"d",`, 1)
			imported, result := importSheetsV1(t, 1, parameters)
			blocking := sheetsIssues(result, n8n.SeverityBlocking)
			if !strings.Contains(blocking[test.field], test.want) {
				t.Fatalf("blocking issues = %v, want one on %s mentioning %q", blocking, test.field, test.want)
			}
			if len(blocking) != 1 {
				t.Errorf("blocking issues = %v, want only the one", blocking)
			}
			if imported.Parameters["documentId"] == nil && test.field != "resource" && !strings.Contains(test.field, "operation") {
				t.Errorf("parameters = %#v, want the spreadsheet kept so the author can fix the step", imported.Parameters)
			}
		})
	}
}

func TestAVersion1StepNamesWhatItLeavesOut(t *testing.T) {
	t.Parallel()
	_, result := importSheetsV1(t, 1,
		`{"authentication":"oAuth2","sheetId":"d","range":"A:B","colour":"red","options":{"locale":"de"}}`)
	dropped := sheetsIssues(result, n8n.SeverityDropped)
	if dropped["colour"] == "" || dropped["options.locale"] == "" {
		t.Errorf("dropped issues = %v, want the unknown parameter and option named", dropped)
	}
}

// The step goes back out at version 4.7, in the shape it now has, and comes
// back in unchanged: an export cannot write version 1, whose shape the native
// parameters no longer are.
func TestAVersion1StepRoundTripsThroughVersion4(t *testing.T) {
	t.Parallel()
	for name, parameters := range map[string]string{
		"append": `{"authentication":"oAuth2","operation":"append","range":"Log!A:B","sheetId":"1AbCdEf","keyRow":1}`,
		"read":   `{"authentication":"oAuth2","sheetId":"={{ $json.doc }}","range":"Data!A2:C","keyRow":0,"dataStartRow":3}`,
		"lookup": `{"authentication":"oAuth2","operation":"lookup","sheetId":"d","lookupColumn":"id","lookupValue":"={{ $json.id }}"}`,
		"upsert": `{"authentication":"oAuth2","operation":"upsert","sheetId":"d","key":"email","range":"A:F"}`,
		"clear":  `{"authentication":"oAuth2","operation":"clear","sheetId":"d","range":"Log!A2:C"}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			imported, result := importSheetsV1(t, 1, parameters)
			exported := exportedLegacyNode(t, result)
			if exported.TypeVersion != 4.7 {
				t.Fatalf("exported at %v, want 4.7", exported.TypeVersion)
			}
			encoded, err := json.Marshal(exported.Parameters)
			if err != nil {
				t.Fatal(err)
			}
			again, result := importNode(t, sheetsV1Type, 4.7, string(encoded))
			if blocking := sheetsIssues(result, n8n.SeverityBlocking); len(blocking) != 0 {
				t.Fatalf("re-import blocking issues = %v, want none", blocking)
			}
			if !reflect.DeepEqual(again.Parameters, imported.Parameters) {
				t.Errorf("re-imported parameters\n got %s\nwant %s", asJSON(t, again.Parameters), asJSON(t, imported.Parameters))
			}
		})
	}
}

// Version 1 read the key column unformatted unless told otherwise, and the
// native node compares keys as the sheet shows them: said, unless the step
// already read them formatted.
func TestAVersion1KeyComparisonIsNamedUnlessItWasAlreadyFormatted(t *testing.T) {
	t.Parallel()
	_, result := importSheetsV1(t, 1, `{"authentication":"oAuth2","operation":"update","sheetId":"d","key":"sku"}`)
	if lossy := sheetsIssues(result, n8n.SeverityLossy); !strings.Contains(lossy["options.valueRenderMode"], "UNFORMATTED_VALUE") {
		t.Errorf("lossy issues = %v, want the default unformatted comparison named", lossy)
	}
	_, result = importSheetsV1(t, 1,
		`{"authentication":"oAuth2","operation":"update","sheetId":"d","key":"sku","options":{"valueRenderMode":"FORMATTED_VALUE"}}`)
	if lossy := sheetsIssues(result, n8n.SeverityLossy); lossy["options.valueRenderMode"] != "" {
		t.Errorf("lossy issues = %v, want nothing said when the step already compared formatted cells", lossy)
	}
	_, result = importSheetsV1(t, 1, `{"authentication":"oAuth2","operation":"append","sheetId":"d"}`)
	if lossy := sheetsIssues(result, n8n.SeverityLossy); lossy["options.valueRenderMode"] != "" {
		t.Errorf("lossy issues = %v, want nothing said of an append, which matches no key", lossy)
	}
}

// The range's spelling, read the way Google reads it.
func TestAVersion1RangeIsReadAsGoogleReadsIt(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		rangeText string
		tab       string
		region    string
		bareNote  bool
	}{
		"a quoted tab alone":       {`'My Tab'`, "My Tab", "", true},
		"a quoted tab with quotes": {`'Bob''s'`, "Bob's", "", true},
		"one word":                 {`Contacts`, "Contacts", "", true},
		"a three-letter word":      {`Log`, "Log", "", true},
		"absolute references":      {`Data!$A$2:$C`, "Data", "$A$2:$C", false},
		"lowercase cells":          {`Data!b:d`, "Data", "b:d", false},
		"one cell":                 {`Data!C3`, "Data", "C3", false},
		"a tab with an exclaim":    {`'a!b'!A:B`, "a!b", "A:B", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			raw, _ := json.Marshal(test.rangeText)
			imported, result := importSheetsV1(t, 1, `{"authentication":"oAuth2","sheetId":"d","range":`+string(raw)+`}`)
			if blocking := sheetsIssues(result, n8n.SeverityBlocking); len(blocking) != 0 {
				t.Fatalf("blocking issues = %v, want none", blocking)
			}
			wantParameter(t, imported.Parameters, "sheetName", map[string]any{"__rl": true, "mode": "name", "value": test.tab})
			options, _ := imported.Parameters["options"].(map[string]any)
			location, _ := options["dataLocationOnSheet"].(map[string]any)
			values, _ := location["values"].(map[string]any)
			if values["range"] != test.region {
				t.Errorf("data location = %#v, want the cells %q", values, test.region)
			}
			lossy := sheetsIssues(result, n8n.SeverityLossy)
			if strings.Contains(lossy["sheetName"], "named range") != test.bareNote {
				t.Errorf("lossy issues = %v, want a named-range note: %v", lossy, test.bareNote)
			}
		})
	}
}

// A read rewritten to rows of the whole tab says which rows and columns the
// range had cut it to; a range that ends before its data read nothing.
func TestAVersion1BoundedReadsSayWhatTheyCut(t *testing.T) {
	t.Parallel()
	_, result := importSheetsV1(t, 1,
		`{"authentication":"oAuth2","sheetId":"d","range":"Data!A5:F20","keyRow":0,"dataStartRow":2}`)
	if lossy := sheetsIssues(result, n8n.SeverityLossy); !strings.Contains(lossy["range"], "row 20") ||
		!strings.Contains(lossy["range"], "columns A to F") {
		t.Errorf("lossy issues = %v, want the last row and the columns named", lossy)
	}
	_, result = importSheetsV1(t, 1,
		`{"authentication":"oAuth2","sheetId":"d","range":"Data!5:20","keyRow":0,"dataStartRow":2}`)
	if lossy := sheetsIssues(result, n8n.SeverityLossy); !strings.Contains(lossy["range"], "row 20") || strings.Contains(lossy["range"], "only column") {
		t.Errorf("lossy issues = %v, want only the last row named", lossy)
	}
	for _, parameters := range []string{
		`{"authentication":"oAuth2","sheetId":"d","range":"A1:B2","keyRow":5,"dataStartRow":6}`,
		`{"authentication":"oAuth2","sheetId":"d","range":"Tab!1:1","keyRow":0,"dataStartRow":1}`,
	} {
		_, result = importSheetsV1(t, 1, parameters)
		if blocking := sheetsIssues(result, n8n.SeverityBlocking); !strings.Contains(blocking["keyRow"], "ends before") {
			t.Errorf("%s: blocking issues = %v, want the empty read refused", parameters, blocking)
		}
	}
}

// A step with no spreadsheet cannot run, whatever else it carries.
func TestAVersion1StepWithNoSpreadsheetIsBlocked(t *testing.T) {
	t.Parallel()
	for _, parameters := range []string{
		`{"authentication":"oAuth2","range":"A:A"}`,
		`{"authentication":"oAuth2","range":"A:A","sheetId":""}`,
	} {
		_, result := importSheetsV1(t, 1, parameters)
		if blocking := sheetsIssues(result, n8n.SeverityBlocking); !strings.Contains(blocking["sheetId"], "no spreadsheet") {
			t.Errorf("%s: blocking issues = %v, want the missing spreadsheet named", parameters, blocking)
		}
	}
}

// Google's append call puts the cells at the left edge of the table it finds,
// and the native node lays a row out from column A, so for a table that starts
// further right the rows are written at their place instead.
func TestAVersion1AppendUsesGooglesCallOnlyFromColumnA(t *testing.T) {
	t.Parallel()
	for rangeText, want := range map[string]bool{"Log!A:C": true, "Log": true, "Log!A3:C": true, "Log!B:D": false, "Log!$C$1:E": false} {
		imported, _ := importSheetsV1(t, 1, `{"authentication":"oAuth2","operation":"append","sheetId":"d","range":"`+rangeText+`"}`)
		options, _ := imported.Parameters["options"].(map[string]any)
		if got := options["useAppend"] == true; got != want {
			t.Errorf("%s: options = %#v, want useAppend %v", rangeText, options, want)
		}
	}
	imported, _ := importSheetsV1(t, 1, `{"authentication":"oAuth2","operation":"update","sheetId":"d","range":"A:C"}`)
	if options, _ := imported.Parameters["options"].(map[string]any); options["useAppend"] != nil {
		t.Errorf("options = %#v, want no useAppend on an update, which adds no rows", options)
	}
}
