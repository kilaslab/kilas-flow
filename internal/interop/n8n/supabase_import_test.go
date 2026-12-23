package n8n_test

// The Supabase mapping. Each shape below was written here to match a shape
// n8n saves for its Supabase node at version 1; none is copied from a
// template, and the expressions are this file's own.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const supabaseN8NType = "n8n-nodes-base.supabase"

func supabaseValidate(t *testing.T, imported workflow.Node) error {
	t.Helper()
	definition, found := registry(t).Get(nodes.SupabaseNodeType, workflow.V(1))
	if !found {
		t.Fatal("the Supabase node is not registered")
	}
	return definition.Validate(imported)
}

// The adapter's type and the operations it maps are the node's.
func TestSupabaseImportAgreesWithTheNode(t *testing.T) {
	t.Parallel()
	if n8n.SupabaseNodeType != nodes.SupabaseNodeType {
		t.Errorf("the adapter names %q and the node pack %q", n8n.SupabaseNodeType, nodes.SupabaseNodeType)
	}
	for _, operation := range []string{"create", "delete", "get", "getAll", "update"} {
		imported, result := importNode(t, supabaseN8NType, 1, `{"operation":"`+operation+`","tableId":"t","filterType":"string","filterString":"id=eq.1",`+
			`"filters":{"conditions":[{"keyName":"id","keyValue":"1"}]}}`)
		if imported.Type != nodes.SupabaseNodeType || len(blockingFor(result, "Legacy")) > 0 {
			t.Errorf("%s imported as %s, blocking %+v", operation, imported.Type, blockingFor(result, "Legacy"))
		}
		if !nodes.SupabaseSupports(nodes.SupabaseSecretKey, "row", operation) {
			t.Errorf("the node does not run row: %s", operation)
		}
	}
}

// Every shape n8n saves imports as the native node with nothing blocking,
// carries its expressions as expressions however deep they sit, writes down
// the defaults the export left out, and goes back out as it came.
func TestSupabaseShapesImportRunnableAndRoundTrip(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name       string
		parameters string
		want       map[string]any
	}{
		{
			name:       "a row created at every default",
			parameters: `{"tableId":"leads","fieldsUi":{"fieldValues":[{"fieldId":"name","fieldValue":"={{ $json.name }}"},{"fieldId":"source","fieldValue":"form"}]}}`,
			want: map[string]any{
				"authentication": "secretKey", "resource": "row", "operation": "create", "dataToSend": "defineBelow", "tableId": "leads",
				"fieldsUi": map[string]any{"fieldValues": []any{
					map[string]any{"fieldId": "name", "fieldValue": ghExpression("{{ $json.name }}")},
					map[string]any{"fieldId": "source", "fieldValue": "form"},
				}},
			},
		},
		{
			name:       "a row created by auto-map in a custom schema",
			parameters: `{"useCustomSchema":true,"schema":"crm","tableId":"={{ $json.table }}","dataToSend":"autoMapInputData","inputsToIgnore":"id, table"}`,
			want: map[string]any{"useCustomSchema": true, "schema": "crm", "tableId": ghExpression("{{ $json.table }}"),
				"dataToSend": "autoMapInputData", "inputsToIgnore": "id, table"},
		},
		{
			name:       "a custom schema left at n8n's default",
			parameters: `{"useCustomSchema":true,"tableId":"t"}`,
			want:       map[string]any{"useCustomSchema": true, "schema": "public"},
		},
		{
			name:       "a row read by its select conditions",
			parameters: `{"operation":"get","tableId":"leads","filters":{"conditions":[{"keyName":"id","keyValue":"={{ $json.id }}"},{"keyName":"org","keyValue":"acme"}]}}`,
			want: map[string]any{"operation": "get", "filters": map[string]any{"conditions": []any{
				map[string]any{"keyName": "id", "keyValue": ghExpression("{{ $json.id }}")},
				map[string]any{"keyName": "org", "keyValue": "acme"},
			}}},
		},
		{
			name: "rows listed by every condition",
			parameters: `{"operation":"getAll","tableId":"leads","returnAll":true,"orderBy":"created_at.desc","matchType":"allFilters",` +
				`"filters":{"conditions":[{"keyName":"status","condition":"neq","keyValue":"lost"},` +
				`{"keyName":"bio","condition":"fullText","searchFunction":"wfts","keyValue":"={{ $json.q }}"},{"keyName":"email","condition":"is","keyValue":"not_null"}]}}`,
			want: map[string]any{"operation": "getAll", "returnAll": true, "filterType": "manual", "matchType": "allFilters", "orderBy": "created_at.desc"},
		},
		{
			name:       "rows listed with no filter at n8n's limit",
			parameters: `{"operation":"getAll","tableId":"leads","filterType":"none"}`,
			want:       map[string]any{"filterType": "none", "returnAll": false, "limit": 50.0},
		},
		{
			name:       "rows listed by a string filter",
			parameters: `{"operation":"getAll","tableId":"leads","filterType":"string","filterString":"status=eq.$1&select=id","filterStringParameters":{"values":[{"value":"={{ $json.s }}"}]},"limit":5}`,
			want: map[string]any{"filterType": "string", "filterString": "status=eq.$1&select=id", "limit": 5.0,
				"filterStringParameters": map[string]any{"values": []any{map[string]any{"value": ghExpression("{{ $json.s }}")}}}},
		},
		{
			name: "rows updated by a built filter",
			parameters: `{"operation":"update","tableId":"leads","filters":{"conditions":[{"keyName":"id","condition":"eq","keyValue":"={{ $json.id }}"}]},` +
				`"fieldsUi":{"fieldValues":[{"fieldId":"status","fieldValue":"won"}]}}`,
			want: map[string]any{"operation": "update", "filterType": "manual", "matchType": "anyFilter", "dataToSend": "defineBelow"},
		},
		{
			name:       "rows updated by a string filter and auto-map",
			parameters: `{"operation":"update","tableId":"leads","filterType":"string","filterString":"id=eq.{{ $json.id }}","dataToSend":"autoMapInputData"}`,
			want:       map[string]any{"filterType": "string", "dataToSend": "autoMapInputData"},
		},
		{
			name:       "rows deleted",
			parameters: `{"operation":"delete","tableId":"leads","filters":{"conditions":[{"keyName":"status","condition":"eq","keyValue":"spam"}]}}`,
			want:       map[string]any{"operation": "delete", "filterType": "manual", "matchType": "anyFilter"},
		},
		{
			name:       "an operation chosen per item",
			parameters: `{"operation":"={{ $json.op }}","tableId":"leads"}`,
			want:       map[string]any{"operation": ghExpression("{{ $json.op }}")},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			imported, result := importNode(t, supabaseN8NType, 1, test.parameters)
			if imported.Type != nodes.SupabaseNodeType || imported.TypeVersion.Float() != 1 {
				t.Fatalf("imported as %s@%v, want %s@1", imported.Type, imported.TypeVersion, nodes.SupabaseNodeType)
			}
			if issues := result.Unsupported; len(issues) > 0 {
				t.Errorf("issues: %+v", issues)
			}
			for key, want := range test.want {
				if got := imported.Parameters[key]; !reflect.DeepEqual(got, want) {
					t.Errorf("%s = %#v, want %#v", key, got, want)
				}
			}
			if _, present := imported.Parameters["limit"]; present && imported.Parameters["returnAll"] == true {
				t.Error("a limit was written for a read that returns all")
			}
			if err := supabaseValidate(t, imported); err != nil {
				t.Errorf("the node refuses what was imported: %v", err)
			}
			exported := exportedLegacyNode(t, result)
			if exported.Type != supabaseN8NType || exported.TypeVersion != 1 {
				t.Errorf("exported as %s@%v", exported.Type, exported.TypeVersion)
			}
			if want := decodeParameters(t, test.parameters); !reflect.DeepEqual(exported.Parameters, want) {
				t.Errorf("exported parameters = %#v\nwant %#v", exported.Parameters, want)
			}
		})
	}
}

// A node signed in with OAuth2 imports as one, on the project it names, with
// nothing to fix but the account to connect, and goes back out as it came.
func TestSupabaseImportsOAuth2WithItsProject(t *testing.T) {
	t.Parallel()
	const ref = "abcdefghijklmnopqrst"
	fixture := func(project string) string {
		return `{
	  "name": "OAuth",
	  "nodes": [
	    {"id":"a","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	    {"id":"b","name":"Legacy","type":"n8n-nodes-base.supabase","typeVersion":1,"position":[220,0],
	     "parameters":{"authentication":"oAuth2",` + project + `"tableId":"leads","dataToSend":"autoMapInputData"},
	     "credentials":{"supabaseOAuth2Api":{"id":"9","name":"Supabase OAuth"}}}
	  ],
	  "connections": {"Manual": {"main": [[{"node":"Legacy","type":"main","index":0}]]}}
	}`
	}
	for _, test := range []struct {
		name, project string
		want          any
		blocking      []string
	}{
		{"a project", `"projectRef":"` + ref + `",`, ref, []string{"credentials"}},
		{"an expression", `"projectRef":"={{ $json.project }}",`, ghExpression("{{ $json.project }}"), []string{"credentials"}},
		{"no project", ``, nil, []string{"credentials", "projectRef"}},
		{"an empty one", `"projectRef":"",`, "", []string{"credentials", "projectRef"}},
		{"one that is no reference", `"projectRef":"evil.example/",`, "evil.example/", []string{"credentials", "projectRef"}},
	} {
		result := importFixture(t, fixture(test.project))
		imported := nodeByName(result.Document, "Legacy")
		if imported.Type != nodes.SupabaseNodeType || imported.Parameters["authentication"] != nodes.SupabaseOAuth2 {
			t.Fatalf("%s: imported as %s with authentication %v", test.name, imported.Type, imported.Parameters["authentication"])
		}
		if got := imported.Parameters["projectRef"]; !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s: projectRef = %#v, want %#v", test.name, got, test.want)
		}
		fields := []string{}
		for _, issue := range blockingFor(result, "Legacy") {
			fields = append(fields, issue.Field)
			if issue.Field == "credentials" && !strings.Contains(issue.Reason, "supabaseOAuth2Api") {
				t.Errorf("%s: the credential to create is not named: %s", test.name, issue.Reason)
			}
		}
		sort.Strings(fields)
		if !reflect.DeepEqual(fields, test.blocking) {
			t.Errorf("%s: blocking on %v, want %v", test.name, fields, test.blocking)
		}
		if err := supabaseValidate(t, imported); (err == nil) != (len(test.blocking) == 1) {
			t.Errorf("%s: Validate() = %v", test.name, err)
		}
		exported := exportedLegacyNode(t, result)
		if want := decodeParameters(t, `{"authentication":"oAuth2",`+test.project+`"tableId":"leads","dataToSend":"autoMapInputData"}`); !reflect.DeepEqual(exported.Parameters, want) {
			t.Errorf("%s: exported %#v, want %#v", test.name, exported.Parameters, want)
		}
	}

	// It compiles once an account is attached, and not with a pasted key.
	document := importFixture(t, fixture(`"projectRef":"`+ref+`",`)).Document
	document.ID = "wf_supabase_oauth"
	for credentialType, runs := range map[string]bool{"supabaseOAuth2Api": true, "supabaseApi": false} {
		for index := range document.Nodes {
			if document.Nodes[index].Type == nodes.SupabaseNodeType {
				document.Nodes[index].Credentials = map[string]string{credentialType: "cred"}
			}
		}
		if _, err := workflow.Compile(document, registry(t)); (err == nil) != runs {
			t.Errorf("Compile() with a %s credential = %v", credentialType, err)
		}
	}

	// A project left behind by a node now set to a key means nothing to it.
	imported, result := importNode(t, supabaseN8NType, 1, `{"projectRef":"`+ref+`","tableId":"leads"}`)
	if _, kept := imported.Parameters["projectRef"]; kept || len(result.Unsupported) > 0 || imported.Parameters["authentication"] != "secretKey" {
		t.Errorf("a leftover project: %v, %+v", imported.Parameters, result.Unsupported)
	}
}

// What the native node does not do arrives as the placeholder, with the
// reason naming it, and goes back out as n8n wrote it.
func TestSupabaseRefusesWhatTheNodeDoesNotDo(t *testing.T) {
	t.Parallel()
	const table = `"tableId":"leads"`
	for _, test := range []struct{ parameters, want string }{
		{`{` + table + `,"authentication":"serviceAccount"}`, "signs in with serviceAccount"},
		{`{` + table + `,"authentication":"={{ $json.how }}"}`, "signs in with an expression"},
		{`{` + table + `,"resource":"bucket"}`, "works on the bucket resource"},
		{`{` + table + `,"operation":"upsert"}`, "runs row: upsert"},
		{`{` + table + `,"operation":"getAll","filterType":"sql"}`, "filters by sql"},
		{`{` + table + `,"operation":"delete","filterType":"none"}`, "delete filters by none"},
		{`{` + table + `,"operation":"getAll","matchType":"someFilters"}`, "matches someFilters"},
		{`{` + table + `,"operation":"getAll","filters":{"conditions":[{"keyName":"id","condition":"in","keyValue":"(1,2)"}]}}`, "compares with in"},
		{`{` + table + `,"operation":"getAll","filters":{"conditions":[{"keyName":"a","condition":"fullText","searchFunction":"soundex","keyValue":"x"}]}}`, "searches full text with soundex"},
		{`{` + table + `,"operation":"getAll","filters":{"conditions":[{"keyName":"a","condition":"eq","keyValue":"x","cast":"int"}]}}`, "sets cast in a condition"},
		{`{` + table + `,"operation":"getAll","filters":{"rules":[]}}`, "sets rules in a condition"},
		{`{` + table + `,"operation":"get","filters":{"conditions":[{"keyName":"a","keyValue":"x","condition":"gt"}]}}`, "sets condition in a select condition"},
		{`{` + table + `,"dataToSend":"json"}`, "sends a row as json"},
		{`{` + table + `,"fieldsUi":{"fieldValues":[{"fieldId":"a","fieldValue":"b","type":"int"}]}}`, "sets type in a column of fieldsUi"},
		{`{` + table + `,"operation":"getAll","filterType":"string","filterStringParameters":{"values":[{"value":"a","name":"x"}]}}`, "sets name in a filter string parameter"},
	} {
		imported, result := importNode(t, supabaseN8NType, 1, test.parameters)
		if imported.Type != n8n.UnsupportedNodeType {
			t.Errorf("%s: imported as %s, want the placeholder", test.parameters, imported.Type)
			continue
		}
		blocking := blockingFor(result, "Legacy")
		if len(blocking) == 0 || !strings.Contains(blocking[0].Reason, test.want) {
			t.Errorf("%s: blocking = %+v, want a reason naming %q", test.parameters, blocking, test.want)
		}
		if exported := exportedLegacyNode(t, result); exported.Type != supabaseN8NType ||
			!reflect.DeepEqual(exported.Parameters, decodeParameters(t, test.parameters)) {
			t.Errorf("%s: exported as %s %#v", test.parameters, exported.Type, exported.Parameters)
		}
	}
	// A condition or a filter mode only an item settles passes; the node
	// refuses one per item.
	for _, parameters := range []string{
		`{` + table + `,"operation":"getAll","filters":{"conditions":[{"keyName":"a","condition":"={{ $json.c }}","keyValue":"x"}]}}`,
		`{` + table + `,"operation":"delete","filterType":"={{ $json.mode }}"}`,
		`{` + table + `,"resource":"={{ $json.kind }}"}`,
	} {
		if imported, _ := importNode(t, supabaseN8NType, 1, parameters); imported.Type != nodes.SupabaseNodeType {
			t.Errorf("%s imported as %s", parameters, imported.Type)
		}
	}
}

// What an operation cannot run without blocks until it is set; nothing is
// invented in its place. A parameter the node does not read is named and
// dropped, except n8n's editor notice, which holds nothing.
func TestSupabaseBlocksOnWhatIsMissingAndDropsWhatItDoesNotRead(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		parameters string
		want       []string
	}{
		{`{}`, []string{"tableId"}},
		{`{"tableId":"= "}`, []string{"tableId"}},
		{`{"operation":"get","tableId":"t"}`, []string{"filters"}},
		{`{"operation":"get","tableId":"t","filters":{"conditions":[{"keyName":"","keyValue":"1"}]}}`, []string{"filters"}},
		{`{"operation":"delete","tableId":"t"}`, []string{"filters"}},
		{`{"operation":"update","tableId":"t","filterType":"string","filterString":""}`, []string{"filterString"}},
		{`{"operation":"delete","tableId":"t","filters":{"conditions":[{"keyName":"a","keyValue":"1"}]}}`, []string{"filters"}},
		{`{"operation":"getAll","tableId":"t","filters":{"conditions":[{"keyName":"a","condition":"fullText","keyValue":"x"}]}}`, []string{"filters"}},
		{`{"tableId":"t","fieldsUi":{"fieldValues":[{"fieldId":"","fieldValue":"x"}]}}`, []string{"fieldsUi"}},
		// Get Many reads every row with no condition, and no mode is judged
		// that only an item settles.
		{`{"operation":"getAll","tableId":"t"}`, nil},
		{`{"operation":"delete","tableId":"t","filterType":"={{ $json.m }}"}`, nil},
		{`{"operation":"delete","tableId":"t","filters":"={{ $json.f }}"}`, nil},
	} {
		imported, result := importNode(t, supabaseN8NType, 1, test.parameters)
		if imported.Type != nodes.SupabaseNodeType {
			t.Errorf("%s: imported as %s", test.parameters, imported.Type)
			continue
		}
		var fields []string
		for _, issue := range blockingFor(result, "Legacy") {
			fields = append(fields, issue.Field)
			if !strings.Contains(issue.Reason, "set it before activating") {
				t.Errorf("%s: %s", test.parameters, issue.Reason)
			}
		}
		sort.Strings(fields)
		if !reflect.DeepEqual(fields, test.want) {
			t.Errorf("%s: blocking on %v, want %v", test.parameters, fields, test.want)
		}
	}

	imported, result := importNode(t, supabaseN8NType, 1, `{"tableId":"t","jsonNotice":"","options":{"queryName":"x"}}`)
	for _, key := range []string{"jsonNotice", "options"} {
		if _, kept := imported.Parameters[key]; kept {
			t.Errorf("%s was kept", key)
		}
	}
	var dropped []n8n.ImportIssue
	for _, issue := range result.Unsupported {
		if issue.NodeName == "Legacy" && issue.Severity == n8n.SeverityDropped {
			dropped = append(dropped, issue)
		}
	}
	if len(dropped) != 1 || dropped[0].Field != "options" {
		t.Errorf("dropped = %+v, want options alone", dropped)
	}
}

// The template-shaped fixture imports with nothing to fix but the credential
// to attach, every Supabase node taking a supabaseApi credential, and
// compiles once one is bound. Each operation and filter mode is in it.
func TestSupabaseTemplateFixtureImportsReadyToAttachACredential(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join("testdata", "n8n_supabase_template.json"))
	if err != nil {
		t.Fatal(err)
	}
	catalog := registry(t)
	result, err := n8n.Import(raw, catalog)
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	seen := map[string]bool{}
	supabaseNodes := 0
	for _, node := range result.Document.Nodes {
		if node.Type != n8n.SupabaseNodeType {
			continue
		}
		supabaseNodes++
		operation, _ := node.Parameters["operation"].(string)
		mode, _ := node.Parameters["filterType"].(string)
		data, _ := node.Parameters["dataToSend"].(string)
		seen[operation+":"+mode+":"+data] = true
		definition, found := catalog.Lookup(node.Type, node.TypeVersion)
		if !found || !containsAll(definition.RequiredCredentials, "supabaseApi") {
			t.Errorf("%s does not take a supabaseApi credential: %#v", node.Name, definition.RequiredCredentials)
		}
		if err := supabaseValidate(t, node); err != nil {
			t.Errorf("%s: %v", node.Name, err)
		}
	}
	if supabaseNodes != 8 {
		t.Fatalf("imported %d Supabase nodes, want 8", supabaseNodes)
	}
	for _, want := range []string{"create::defineBelow", "create::autoMapInputData", "get::", "getAll:manual:", "getAll:string:", "getAll:none:", "update:string:defineBelow", "delete:manual:"} {
		if !seen[want] {
			t.Errorf("the fixture has no %s node; it has %v", want, seen)
		}
	}
	if _, known := credentials.Default().Get("supabaseApi"); !known {
		t.Fatal("supabaseApi is not a registered credential type")
	}
	for _, issue := range result.Unsupported {
		if issue.Severity == n8n.SeverityBlocking && issue.Field == "credentials" && strings.Contains(issue.Reason, "supabaseApi") {
			continue
		}
		t.Errorf("issue on %s: %s %s: %s", issue.NodeName, issue.Severity, issue.Field, issue.Reason)
	}

	exported, err := n8n.Export(result.Document, catalog)
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	var source struct {
		Nodes []n8n.Node `json:"nodes"`
	}
	if err := json.Unmarshal(raw, &source); err != nil {
		t.Fatal(err)
	}
	for _, original := range source.Nodes {
		if original.Type != supabaseN8NType {
			continue
		}
		for _, node := range exported.Document.Nodes {
			if node.Name == original.Name && (node.Type != supabaseN8NType || node.TypeVersion != 1 || !reflect.DeepEqual(node.Parameters, original.Parameters)) {
				t.Errorf("%s went back out as %s@%v %#v\nwant %#v", node.Name, node.Type, node.TypeVersion, node.Parameters, original.Parameters)
			}
		}
	}

	document := result.Document
	document.ID = "wf_supabase"
	for index := range document.Nodes {
		if document.Nodes[index].Type == n8n.SupabaseNodeType {
			document.Nodes[index].Credentials = map[string]string{"supabaseApi": "cred"}
		}
	}
	if _, err := workflow.Compile(document, catalog); err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
}

// A condition without its comparison or a full-text condition without its
// function, which n8n saves by leaving out its empty default, imports blocking
// on filters, is refused by the node by name rather than read as the
// editor's starting value, and exports back as it came, with nothing
// written in.
func TestSupabaseConditionLeftAtN8NsEmptyDefaultRoundTrips(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		parameters, refused string
	}{
		{`{"operation":"delete","tableId":"t","filters":{"conditions":[{"keyName":"id","keyValue":"1"}]}}`, "condition 1 has no condition"},
		{`{"operation":"getAll","tableId":"t","filters":{"conditions":[{"keyName":"bio","condition":"fullText","keyValue":"x"}]}}`,
			"condition 1 is Full-Text but has no search function"},
	} {
		imported, result := importNode(t, supabaseN8NType, 1, test.parameters)
		if issues := blockingFor(result, "Legacy"); len(issues) != 1 || issues[0].Field != "filters" {
			t.Errorf("%s: blocking %+v, want filters", test.parameters, issues)
		}
		row := imported.Parameters["filters"].(map[string]any)["conditions"].([]any)[0].(map[string]any)
		if _, written := row["searchFunction"]; written {
			t.Errorf("%s: a search function was written in", test.parameters)
		}
		if _, written := row["condition"]; written && row["condition"] != "fullText" {
			t.Errorf("%s: a condition was written in", test.parameters)
		}
		if err := supabaseValidate(t, imported); err == nil || !strings.Contains(err.Error(), test.refused) {
			t.Errorf("%s: Validate() = %v, want %q", test.parameters, err, test.refused)
		}
		exported := exportedLegacyNode(t, result)
		if want := decodeParameters(t, test.parameters); !reflect.DeepEqual(exported.Parameters, want) {
			t.Errorf("%s: exported parameters = %#v\nwant %#v", test.parameters, exported.Parameters, want)
		}
	}
}
