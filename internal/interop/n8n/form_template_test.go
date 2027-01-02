package n8n_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// form2878Fixture is the hand-authored multi-page form shaped like n8n
// template 2878: a form trigger, two further pages and an ending, with n8n's
// own parameter names and typeVersions. The template itself is never
// committed; formTemplateEnv runs the same checks against the real one.
func form2878Fixture(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "n8n_form_multipage_2878.json"))
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if !strings.Contains(string(raw), "hand-authored KilasFlow fixture") {
		t.Fatal("the fixture must say it is hand-authored")
	}
	return raw
}

// formTemplateEnv names a file holding the real template 2878, fetched by the
// person running the check into a directory outside the repository.
const formTemplateEnv = "KILASFLOW_TEST_FORM_TEMPLATE"

// Template 2878's pages import onto the Form node with nothing blocking and
// nothing left as the placeholder, and the result compiles: the same check a
// run makes.
func TestTheForm2878ShapeImportsWithNoBlockingIssue(t *testing.T) {
	t.Parallel()

	assertFormTemplateImports(t, form2878Fixture(t), 3)
}

// The real template, when the person running the check points at it.
func TestARealMultiPageFormTemplateImportsWithNoBlockingIssue(t *testing.T) {
	path := os.Getenv(formTemplateEnv)
	if path == "" {
		t.Skipf("%s is not set: fetch template 2878 into a scratch directory and point it here to run this check", formTemplateEnv)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%s) error = %v", path, err)
	}
	assertFormTemplateImports(t, raw, -1)
}

func assertFormTemplateImports(t *testing.T, raw []byte, wantForms int) {
	t.Helper()
	result, err := n8n.Import(raw, registry(t))
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	for _, issue := range result.Unsupported {
		t.Logf("%-8s %-30s %-24s %s", issue.Severity, issue.NodeName, issue.Field, issue.Reason)
		if issue.Severity == n8n.SeverityBlocking {
			t.Errorf("blocking issue on %q (%s): %s", issue.NodeName, issue.Field, issue.Reason)
		}
	}
	forms := 0
	for _, node := range result.Document.Nodes {
		if node.Type == n8n.UnsupportedNodeType {
			t.Errorf("node %q imported as the unsupported placeholder", node.Name)
		}
		if node.Type == n8n.FormNodeType {
			forms++
		}
	}
	if wantForms >= 0 && forms != wantForms {
		t.Errorf("Form nodes = %d, want %d", forms, wantForms)
	}
	document := result.Document
	document.ID = "wf_form_template"
	if _, err := workflow.Compile(document, registry(t)); err != nil {
		t.Errorf("Compile() error = %v", err)
	}
}

// Each page keeps what it shows: the fields with their choices reduced to the
// strings this server reads, a hidden field named by its label, the page
// options, and the ending's title and message.
func TestTheForm2878PagesCarryTheirFieldsAndEnding(t *testing.T) {
	t.Parallel()

	result, err := n8n.Import(form2878Fixture(t), registry(t))
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	session := nodeByName(result.Document, "Choose a session")
	if session.Parameters["operation"] != "page" {
		t.Errorf("operation = %#v, want n8n's default page made explicit", session.Parameters["operation"])
	}
	fields := session.Parameters["formFields"].(map[string]any)["values"].([]any)
	if len(fields) != 2 {
		t.Fatalf("fields = %#v, want two", fields)
	}
	dropdown := fields[0].(map[string]any)
	if choices := dropdown["fieldOptions"].(map[string]any)["values"].([]any); len(choices) != 2 || choices[0] != "Morning" {
		t.Errorf("choices = %#v, want the option rows as strings", choices)
	}
	hidden := fields[1].(map[string]any)
	if hidden["fieldLabel"] != "Attendee" || hidden["fieldType"] != "hiddenField" {
		t.Errorf("hidden field = %#v, want n8n's fieldName carried as the label", hidden)
	}
	if _, isExpression := hidden["fieldValue"].(map[string]any); !isExpression {
		t.Errorf("hidden value = %#v, want the expression carried", hidden["fieldValue"])
	}
	if options := session.Parameters["options"].(map[string]any); options["buttonLabel"] != "Next" || options["formTitle"] != "Pick a session" {
		t.Errorf("options = %#v, want the page title and button carried", options)
	}

	ending := nodeByName(result.Document, "Form ending")
	if ending.Parameters["operation"] != "completion" || ending.Parameters["respondWith"] != "text" {
		t.Errorf("ending = %#v, want a completion screen", ending.Parameters)
	}
	if ending.Parameters["completionTitle"] != "All set" {
		t.Errorf("completion title = %#v", ending.Parameters["completionTitle"])
	}
}

// Exported again, the pages go back as n8n's Form node at the version it was
// authored at, with n8n's own field shapes.
func TestTheForm2878ShapeExportsBackToN8N(t *testing.T) {
	t.Parallel()

	result, err := n8n.Import(form2878Fixture(t), registry(t))
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	forms := 0
	for _, node := range exported.Document.Nodes {
		if node.Type != "n8n-nodes-base.form" {
			continue
		}
		forms++
		if node.TypeVersion != 1 {
			t.Errorf("%s exported at v%v, want 1", node.Name, node.TypeVersion)
		}
		switch node.Name {
		case "Choose a session":
			fields := node.Parameters["formFields"].(map[string]any)["values"].([]any)
			dropdown := fields[0].(map[string]any)
			choices := dropdown["fieldOptions"].(map[string]any)["values"].([]any)
			if row, _ := choices[0].(map[string]any); row["option"] != "Morning" {
				t.Errorf("choices = %#v, want n8n's {option} rows", choices)
			}
			hidden := fields[1].(map[string]any)
			if hidden["fieldName"] != "Attendee" || hidden["fieldLabel"] != nil {
				t.Errorf("hidden field = %#v, want the label back under fieldName", hidden)
			}
			if hidden["fieldValue"] != "={{ $json.Name }}" {
				t.Errorf("hidden value = %#v, want n8n's expression text", hidden["fieldValue"])
			}
		case "Form ending":
			if node.Parameters["operation"] != "completion" || node.Parameters["completionTitle"] != "All set" {
				t.Errorf("ending = %#v", node.Parameters)
			}
		}
	}
	if forms != 3 {
		t.Errorf("exported Form nodes = %d, want 3", forms)
	}
	again, err := json.Marshal(exported.Document)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	if _, err := n8n.Import(again, registry(t)); err != nil {
		t.Errorf("re-import of the export error = %v", err)
	}
}

// An ending that answers with a file cannot be served here yet, so it is
// refused at import rather than ending the form on the wrong screen; custom
// CSS is dropped by name; and a block of custom HTML is carried as text only,
// which the import says.
func TestTheFormNodeNamesWhatItCannotCarry(t *testing.T) {
	t.Parallel()

	result, err := n8n.Import([]byte(`{
	  "name": "Form edges",
	  "nodes": [
	    {"id":"a","name":"Trigger","type":"n8n-nodes-base.formTrigger","typeVersion":2.2,"position":[0,0],
	     "parameters":{"formTitle":"T","formFields":{"values":[{"fieldLabel":"A"}]}}},
	    {"id":"b","name":"Page","type":"n8n-nodes-base.form","typeVersion":1,"position":[200,0],
	     "parameters":{"formFields":{"values":[{"fieldType":"html","html":"<b>Hi</b>"},{"fieldLabel":"B"}]},
	                   "options":{"customCss":"body{}"}}},
	    {"id":"c","name":"File ending","type":"n8n-nodes-base.form","typeVersion":1,"position":[400,0],
	     "parameters":{"operation":"completion","respondWith":"returnBinary"}}
	  ],
	  "connections": {
	    "Trigger": {"main": [[{"node":"Page","type":"main","index":0}]]},
	    "Page": {"main": [[{"node":"File ending","type":"main","index":0}]]}
	  }
	}`), registry(t))
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	seen := map[string]n8n.IssueSeverity{}
	for _, issue := range result.Unsupported {
		seen[issue.NodeName+"/"+issue.Field] = issue.Severity
	}
	for key, want := range map[string]n8n.IssueSeverity{
		"File ending/respondWith":        n8n.SeverityBlocking,
		"Page/options.customCss":         n8n.SeverityDropped,
		"Page/formFields.values[0].html": n8n.SeverityLossy,
	} {
		if seen[key] != want {
			t.Errorf("issue %s = %q, want %q (all: %v)", key, seen[key], want, seen)
		}
	}
}

// A form Wait keeps its fields now that it renders them; only a form with no
// fields still names the approval page it falls back to.
func TestAFormWaitCarriesItsFields(t *testing.T) {
	t.Parallel()

	result, err := n8n.Import([]byte(`{
	  "name": "Form wait",
	  "nodes": [
	    {"id":"a","name":"Start","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	    {"id":"b","name":"Ask","type":"n8n-nodes-base.wait","typeVersion":1.1,"position":[200,0],
	     "parameters":{"resume":"form","formTitle":"Confirm","formFields":{"values":[
	       {"fieldLabel":"Choice","fieldType":"radio","fieldOptions":{"values":[{"option":"Yes"},{"option":"No"}]}}]},
	       "options":{"buttonLabel":"Send"}}}
	  ],
	  "connections": {"Start": {"main": [[{"node":"Ask","type":"main","index":0}]]}}
	}`), registry(t))
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	for _, issue := range result.Unsupported {
		t.Errorf("unexpected issue on %q (%s): %s", issue.NodeName, issue.Field, issue.Reason)
	}
	ask := nodeByName(result.Document, "Ask")
	if ask.Parameters["formTitle"] != "Confirm" || ask.Parameters["buttonLabel"] != "Send" {
		t.Errorf("parameters = %#v, want the title and button carried", ask.Parameters)
	}
	fields := ask.Parameters["formFields"].(map[string]any)["values"].([]any)
	if len(fields) != 1 {
		t.Fatalf("fields = %#v", fields)
	}

	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	for _, node := range exported.Document.Nodes {
		if node.Name != "Ask" {
			continue
		}
		if options, _ := node.Parameters["options"].(map[string]any); options["buttonLabel"] != "Send" {
			t.Errorf("options = %#v, want the button label back in n8n's options", node.Parameters["options"])
		}
		if _, has := node.Parameters["formFields"]; !has {
			t.Errorf("parameters = %#v, want the fields exported", node.Parameters)
		}
	}
}

// The ticket's own reproduction: a Form page straight after a manual trigger,
// in template 2878's parameter shape. It imports with nothing blocking; run by
// hand, it parks on its page at $execution.resumeFormUrl.
func TestAFormPageAfterAManualTriggerImportsWithNoBlockingIssue(t *testing.T) {
	t.Parallel()

	assertFormTemplateImports(t, []byte(`{
	  "name": "Manual then form",
	  "nodes": [
	    {"id":"a","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	    {"id":"b","name":"Form","type":"n8n-nodes-base.form","typeVersion":1,"position":[200,0],
	     "parameters":{"formFields":{"values":[{"fieldLabel":"Answer","requiredField":true}]},"options":{"formTitle":"Q"}}}
	  ],
	  "connections": {"Manual": {"main": [[{"node":"Form","type":"main","index":0}]]}}
	}`), 1)
}

// A field row's settings this server does not carry are named, not lost
// quietly. A row with only carried settings names nothing.
func TestAFormFieldsUncarriedSettingsAreNamed(t *testing.T) {
	t.Parallel()

	result, err := n8n.Import([]byte(`{
	  "name": "Form field settings",
	  "nodes": [
	    {"id":"a","name":"Trigger","type":"n8n-nodes-base.formTrigger","typeVersion":2.2,"position":[0,0],
	     "parameters":{"formTitle":"T","formFields":{"values":[
	       {"fieldLabel":"CV","fieldType":"file","acceptFileTypes":".pdf","multipleFiles":false,"requiredField":true},
	       {"fieldLabel":"Name","placeholder":"","requiredField":false}]}}},
	    {"id":"b","name":"Page","type":"n8n-nodes-base.form","typeVersion":1,"position":[200,0],
	     "parameters":{"formFields":{"values":[
	       {"fieldLabel":"Topics","fieldType":"checkbox","limitSelection":"range","fieldOptions":{"values":[{"option":"A"}]}}]}}}
	  ],
	  "connections": {"Trigger": {"main": [[{"node":"Page","type":"main","index":0}]]}}
	}`), registry(t))
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	seen := map[string]n8n.Unsupported{}
	for _, issue := range result.Unsupported {
		seen[issue.NodeName+"/"+issue.Field] = issue
	}
	for _, key := range []string{
		"Page/formFields.values[0].limitSelection",
	} {
		issue, found := seen[key]
		if !found || issue.Severity != n8n.SeverityDropped {
			t.Errorf("issue %s = %+v, want it named as dropped (all: %v)", key, issue, seen)
		}
	}
	fieldIssues := 0
	for key := range seen {
		if strings.Contains(key, "/formFields.") {
			fieldIssues++
		}
	}
	if fieldIssues != 2 {
		t.Errorf("field issues = %d (%v), want the uncarried setting and what a file's details are called", fieldIssues, seen)
	}
	trigger := nodeByName(result.Document, "Trigger")
	fields := trigger.Parameters["formFields"].(map[string]any)["values"].([]any)
	if file := fields[0].(map[string]any); file["fieldType"] != nodes.FormFieldUpload || file["requiredField"] != true ||
		file["multipleFiles"] != false || file["acceptFileTypes"] != ".pdf" {
		t.Errorf("file field = %#v, want it carried whole", file)
	}
}

// From 2.4 n8n puts an answer under the Custom Field Name, which a form here does
// not do, so the report names the expressions to change. Before 2.4 n8n ignores it.
func TestAFormsCustomFieldNamesAreNamed(t *testing.T) {
	t.Parallel()

	const rows = `[{"fieldLabel":"Your email","fieldName":"email"},{"fieldLabel":"Age"},{"fieldType":"hiddenField","fieldName":"ref"}]`
	for _, form := range []struct{ nodeType, field, parameters string }{
		{"n8n-nodes-base.formTrigger", "formFields", `{"formTitle":"T","formFields":{"values":` + rows + `}}`},
		{"n8n-nodes-base.form", "formFields", `{"formFields":{"values":` + rows + `}}`},
		{"n8n-nodes-base.form", "jsonOutput", `{"defineForm":"json","jsonOutput":` + strconv.Quote(rows) + `}`},
	} {
		_, result := importOne(t, form.nodeType, 2.5, form.parameters)
		issue, found := issueOn(result, form.field)
		if !found || issue.Severity != n8n.SeverityLossy || !strings.Contains(issue.Reason, `: "email" is under "Your email". `) {
			t.Errorf("%s %s: issue = %#v, want the one field's name and label", form.nodeType, form.field, issue)
		}
		if _, result = importOne(t, form.nodeType, 2.2, form.parameters); slices.ContainsFunc(result.Unsupported, func(issue n8n.ImportIssue) bool { return issue.Field == form.field }) {
			t.Errorf("%s %s: 2.2 reported %#v, want nothing of the name", form.nodeType, form.field, result.Unsupported)
		}
	}
}

// n8n's file field hands its files over. A listed one takes several unless it
// says otherwise, and one written as JSON takes one.
func TestAFormsFileFieldComesAndGoesWhole(t *testing.T) {
	t.Parallel()

	result, err := n8n.Import([]byte(`{
	  "name": "File fields",
	  "nodes": [
	    {"id":"a","name":"Trigger","type":"n8n-nodes-base.formTrigger","typeVersion":2.2,"position":[0,0],
	     "parameters":{"formTitle":"T","formFields":{"values":[{"fieldLabel":"Photos","fieldType":"file"}]}}},
	    {"id":"b","name":"Page","type":"n8n-nodes-base.form","typeVersion":1,"position":[200,0],
	     "parameters":{"defineForm":"json","jsonOutput":"[{\"fieldLabel\":\"CV\",\"fieldType\":\"file\"},{\"fieldLabel\":\"Age\"}]"}},
	    {"id":"c","name":"Last","type":"n8n-nodes-base.form","typeVersion":1,"position":[400,0],
	     "parameters":{"defineForm":"json","jsonOutput":"={{ [{\"fieldLabel\": $json.CV, \"fieldType\": \"file\"}] }}"}}
	  ],
	  "connections": {"Trigger": {"main": [[{"node":"Page","type":"main","index":0}]]}, "Page": {"main": [[{"node":"Last","type":"main","index":0}]]}}
	}`), registry(t))
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	field := nodeByName(result.Document, "Trigger").Parameters["formFields"].(map[string]any)["values"].([]any)[0].(map[string]any)
	if field["fieldType"] != nodes.FormFieldUpload || field["multipleFiles"] != true {
		t.Errorf("the listed field = %v", field)
	}
	page, _ := nodeByName(result.Document, "Page").Parameters["jsonOutput"].(string)
	if !strings.Contains(page, `"fieldType": "upload"`) || strings.Contains(page, "multipleFiles") || !strings.Contains(page, `"Age"`) {
		t.Errorf("the field written as JSON = %s", page)
	}
	named := 0
	for _, issue := range result.Unsupported {
		if issue.Field == "jsonOutput" {
			named++
			if issue.Severity != n8n.SeverityLossy || strings.Contains(issue.Reason, "base64") != (issue.NodeName == "Last") {
				t.Errorf("issue = %+v", issue)
			}
		}
	}
	if named != 2 {
		t.Errorf("%d issues on the forms' JSON, want what a file's details are called and the expression's", named)
	}

	raw, err := json.Marshal(exportFixture(t, result.Document))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if strings.Contains(text, `upload`) || strings.Count(text, `fieldType`) != 3 || !strings.Contains(text, `"multipleFiles":true`) {
		t.Errorf("the export = %s", text)
	}
}
