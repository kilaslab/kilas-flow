package n8n_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

func gmailCustomForm(define string) string {
	return `{"operation":"sendAndWait","sendTo":"a@example.com","message":"Fill","responseType":"customForm",` + define + `}`
}

func gmailIssueOn(issues []n8n.Unsupported, severity n8n.IssueSeverity, field, needle string) bool {
	for _, issue := range issues {
		if issue.NodeName == "Gmail" && issue.Severity == severity && issue.Field == field && strings.Contains(issue.Reason, needle) {
			return true
		}
	}
	return false
}

func jsonRows(t *testing.T, value any) []any {
	t.Helper()
	switch typed := value.(type) {
	case []any:
		return typed
	case string:
		var rows []any
		if err := json.Unmarshal([]byte(typed), &rows); err != nil {
			t.Fatalf("jsonOutput %q: %v", typed, err)
		}
		return rows
	}
	t.Fatalf("jsonOutput = %#v, want literal rows", value)
	return nil
}

// Before Gmail 2.3 n8n keys a JSON-defined form's answer by label and ignores
// fieldName; this server keys by fieldName whenever a row carries one. The
// import drops it below 2.3 (named as lossy), keeps a hidden field's, and
// leaves 2.3 alone, so the answer has n8n's keys at both.
func TestGmailJSONCustomFormKeepsN8NsAnswerKeysAcrossVersions(t *testing.T) {
	t.Parallel()
	const rows = `[{\"fieldLabel\":\"Your email\",\"fieldName\":\"email\",\"fieldType\":\"email\"},` +
		`{\"fieldLabel\":\"Count\",\"fieldType\":\"number\"},` +
		`{\"fieldType\":\"hiddenField\",\"fieldLabel\":\"Ref\",\"fieldName\":\"ref\",\"fieldValue\":\"7\"},` +
		`{\"fieldType\":\"html\",\"fieldLabel\":\"Intro\",\"fieldName\":\"intro\",\"html\":\"<p>Hi & bye</p>\"}]`
	define := `"defineForm":"json","jsonOutput":"` + rows + `"`

	older := importFixture(t, gmailFixture("2.2", gmailCustomForm(define)))
	if !gmailIssueOn(older.Unsupported, n8n.SeverityLossy, "jsonOutput", `"Your email"`) {
		t.Errorf("a 2.2 JSON form with a custom name reported no lossy issue: %#v", older.Unsupported)
	}
	written := nodeByName(older.Document, "Gmail").Parameters["jsonOutput"]
	got := jsonRows(t, written)
	if first, _ := got[0].(map[string]any); first["fieldName"] != nil || first["fieldLabel"] != "Your email" {
		t.Errorf("2.2 first row = %#v, want its custom name dropped", first)
	}
	if hidden, _ := got[2].(map[string]any); hidden["fieldName"] != "ref" {
		t.Errorf("2.2 hidden row = %#v, want its name kept: n8n names a hidden field by it", hidden)
	}
	if html, _ := got[3].(map[string]any); html["fieldName"] != "intro" || html["html"] != "<p>Hi & bye</p>" {
		t.Errorf("2.2 html row = %#v, want it untouched", html)
	}
	if text, _ := written.(string); strings.Contains(text, `\u0026`) {
		t.Errorf("rewritten JSON escapes HTML: %s", text)
	}
	// The exported node goes back at 2.2, keyed by label as it came.
	if out := gmailNodeOf(t, exportFixture(t, older.Document)); out.TypeVersion != 2.2 {
		t.Errorf("2.2 JSON form exported at %v, want 2.2", out.TypeVersion)
	}

	// Without a custom name nothing changes and nothing is reported.
	plain := importFixture(t, gmailFixture("2.1", gmailCustomForm(`"defineForm":"json","jsonOutput":"[{\"fieldLabel\":\"Name\",\"fieldName\":\"\"}]"`)))
	if gmailIssueOn(plain.Unsupported, n8n.SeverityLossy, "jsonOutput", "fieldName") {
		t.Errorf("an unnamed JSON form reported a dropped name: %#v", plain.Unsupported)
	}
	if node := nodeByName(plain.Document, "Gmail"); node.Parameters["jsonOutput"] != `[{"fieldLabel":"Name","fieldName":""}]` {
		t.Errorf("unnamed JSON form rewritten: %#v", node.Parameters["jsonOutput"])
	}

	// A list written in place is stripped in place.
	listed := importFixture(t, gmailFixture("2", gmailCustomForm(`"defineForm":"json","jsonOutput":[{"fieldLabel":"A","fieldName":"a"}]`)))
	if got := jsonRows(t, nodeByName(listed.Document, "Gmail").Parameters["jsonOutput"]); !reflect.DeepEqual(got, []any{map[string]any{"fieldLabel": "A"}}) {
		t.Errorf("2.0 listed rows = %#v, want the name dropped", got)
	}

	// At 2.3 the name is the key in n8n too, so it stays and the export
	// keeps 2.3.
	current := importFixture(t, gmailFixture("2.3", gmailCustomForm(define)))
	if gmailIssueOn(current.Unsupported, n8n.SeverityLossy, "jsonOutput", "fieldName") {
		t.Errorf("a 2.3 JSON form reported a dropped name: %#v", current.Unsupported)
	}
	node := nodeByName(current.Document, "Gmail")
	if first, _ := jsonRows(t, node.Parameters["jsonOutput"])[0].(map[string]any); first["fieldName"] != "email" {
		t.Errorf("2.3 first row = %#v, want its custom name kept", first)
	}
	if out := gmailNodeOf(t, exportFixture(t, current.Document)); out.TypeVersion != 2.3 {
		t.Errorf("2.3 JSON form exported at %v, want 2.3", out.TypeVersion)
	}
}

// A JSON-defined form authored here whose rows carry custom names goes out at
// 2.3, as a fields-defined one does: at an older version n8n would key the
// answer by label.
func TestGmailJSONCustomFormWithNamesExportsAt23(t *testing.T) {
	t.Parallel()
	for name, jsonOutput := range map[string]any{
		"text": `[{"fieldLabel":"Your email","fieldName":"email"}]`,
		"list": []any{map[string]any{"fieldLabel": "Your email", "fieldName": "email"}},
	} {
		document := gmailDocument(map[string]any{
			"resource": "message", "operation": "sendAndWait", "to": "a@example.com", "message": "Fill",
			"responseType": "customForm", "defineForm": "json", "jsonOutput": jsonOutput,
		})
		if out := gmailNodeOf(t, exportFixture(t, document)); out.TypeVersion != 2.3 {
			t.Errorf("%s: named JSON form exported at %v, want 2.3", name, out.TypeVersion)
		}
	}
	unnamed := gmailDocument(map[string]any{
		"resource": "message", "operation": "sendAndWait", "to": "a@example.com", "message": "Fill",
		"responseType": "customForm", "defineForm": "json", "jsonOutput": `[{"fieldLabel":"Your email"},{"fieldType":"hiddenField","fieldName":"ref"}]`,
	})
	if out := gmailNodeOf(t, exportFixture(t, unnamed)); out.TypeVersion != 2.1 {
		t.Errorf("unnamed JSON form exported at %v, want the 2.1 pin", out.TypeVersion)
	}
}

func gmailDocument(parameters map[string]any) workflow.Document {
	return workflow.Document{
		Name: "Mail",
		Nodes: []workflow.Node{
			{ID: "a", Name: "Manual", Type: "kilasflow.manualTrigger", TypeVersion: workflow.V(1), Parameters: map[string]any{}},
			{ID: "b", Name: "Gmail", Type: n8n.GmailNodeType, TypeVersion: workflow.V(1), Parameters: parameters},
		},
	}
}

// n8n publishes Gmail 2.3: a node imported there without custom names goes
// back out at 2.3, not rewritten to the pin.
func TestAGmail23NodeWithoutNamesExportsAt23(t *testing.T) {
	t.Parallel()
	for _, parameters := range []string{
		`{"operation":"send","sendTo":"a@example.com","subject":"Hi","message":"Hello"}`,
		gmailCustomForm(`"formFields":{"values":[{"fieldLabel":"Name"}]}`),
	} {
		imported := importFixture(t, gmailFixture("2.3", parameters))
		if out := gmailNodeOf(t, exportFixture(t, imported.Document)); out.TypeVersion != 2.3 {
			t.Errorf("2.3 node %s exported at %v, want 2.3", parameters, out.TypeVersion)
		}
	}
}

// A JSON-defined form's rows go through the same checks as a fields-defined
// form's: a file field's accepted types and several-files switch, and any
// other setting the hosted form does not read, are named as dropped.
func TestGmailJSONCustomFormNamesDroppedFieldSettings(t *testing.T) {
	t.Parallel()
	result := importFixture(t, gmailFixture("2.3", gmailCustomForm(`"defineForm":"json","jsonOutput":"[`+
		`{\"fieldLabel\":\"Name\"},`+
		`{\"fieldLabel\":\"CV\",\"fieldType\":\"file\",\"multipleFiles\":true,\"acceptFileTypes\":\".pdf\"},`+
		`{\"fieldLabel\":\"Born\",\"fieldType\":\"date\",\"formatDate\":\"yyyy\"}]"`)))
	for _, want := range []struct{ field, needle string }{
		{"jsonOutput[1].acceptFileTypes", ".pdf"},
		{"jsonOutput[1].multipleFiles", "one file"},
		{"jsonOutput[2].formatDate", "formatDate"},
	} {
		if !gmailIssueOn(result.Unsupported, n8n.SeverityDropped, want.field, want.needle) {
			t.Errorf("no dropped issue on %s: %#v", want.field, result.Unsupported)
		}
	}
	if gmailIssueOn(result.Unsupported, n8n.SeverityDropped, "jsonOutput[0].fieldLabel", "") {
		t.Errorf("a carried setting was named as dropped: %#v", result.Unsupported)
	}
}

// A JSON-defined form with no fields would answer with nothing: the import
// blocks it, whether the empty list is written as text or in place.
func TestGmailJSONCustomFormWithNoFieldsBlocks(t *testing.T) {
	t.Parallel()
	for _, jsonOutput := range []string{`"[]"`, `" [ ] "`, `[]`} {
		result := importFixture(t, gmailFixture("2.3", gmailCustomForm(`"defineForm":"json","jsonOutput":`+jsonOutput)))
		if !hasBlocking(result, "jsonOutput", "holds no fields") {
			t.Errorf("jsonOutput %s imported with no blocking issue: %#v", jsonOutput, result.Unsupported)
		}
	}
	// An expression is checked when the node runs, not here.
	expression := importFixture(t, gmailFixture("2.3", gmailCustomForm(`"defineForm":"json","jsonOutput":"={{ $json.fields }}"`)))
	if hasBlocking(expression, "jsonOutput", "") {
		t.Errorf("an expression JSON form blocked at import: %#v", expression.Unsupported)
	}
}

// A custom name written as an expression imports as one, as a label does.
func TestGmailCustomFormFieldNameExpressionImportsAsAnExpression(t *testing.T) {
	t.Parallel()
	result := importFixture(t, gmailFixture("2.3", gmailCustomForm(
		`"formFields":{"values":[{"fieldLabel":"={{ $json.label }}","fieldName":"={{ $json.key }}"}]}`)))
	node := nodeByName(result.Document, "Gmail")
	rows, _ := node.Parameters["formFields"].(map[string]any)["values"].([]any)
	if len(rows) != 1 {
		t.Fatalf("formFields = %#v", node.Parameters["formFields"])
	}
	row, _ := rows[0].(map[string]any)
	if reflect.TypeOf(row["fieldName"]) != reflect.TypeOf(row["fieldLabel"]) {
		t.Errorf("fieldName = %#v, label = %#v, want both converted alike", row["fieldName"], row["fieldLabel"])
	}
	if _, isText := row["fieldName"].(string); isText {
		t.Errorf("fieldName = %#v, want an expression, not n8n's =-prefixed text", row["fieldName"])
	}
	out := gmailNodeOf(t, exportFixture(t, result.Document))
	if out.TypeVersion != 2.3 {
		t.Errorf("exported at %v, want 2.3: the name is an expression but still a name", out.TypeVersion)
	}
	written, _ := out.Parameters["formFields"].(map[string]any)["values"].([]any)
	if first, _ := written[0].(map[string]any); first["fieldName"] != "={{ $json.key }}" {
		t.Errorf("exported fieldName = %#v, want n8n's expression back", first["fieldName"])
	}
}

// A multiple-choice dropdown has no switch in Gmail 2.3's custom form, so an
// export at 2.3 names it as lossy; at an older version it goes out as it is.
func TestGmailCustomFormMultipleChoiceDropdownAt23IsLossy(t *testing.T) {
	t.Parallel()
	rows := func(named bool) map[string]any {
		row := map[string]any{"fieldLabel": "Sizes", "fieldType": "dropdown", "multiselect": true,
			"fieldOptions": map[string]any{"values": []any{"S", "M"}}}
		if named {
			row["fieldName"] = "sizes"
		}
		return map[string]any{
			"resource": "message", "operation": "sendAndWait", "to": "a@example.com", "message": "Fill",
			"responseType": "customForm", "defineForm": "fields", "formFields": map[string]any{"values": []any{row}},
		}
	}
	named, err := n8n.Export(gmailDocument(rows(true)), registry(t))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, issue := range named.Lossy {
		if issue.Field == "formFields.values[0].multiselect" && strings.Contains(issue.Reason, "Sizes") {
			found = true
		}
	}
	if !found {
		t.Errorf("a 2.3 export of a multiple-choice dropdown reported nothing: %#v", named.Lossy)
	}
	unnamed, err := n8n.Export(gmailDocument(rows(false)), registry(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, issue := range unnamed.Lossy {
		if strings.Contains(issue.Field, "multiselect") {
			t.Errorf("a 2.1 export of a multiple-choice dropdown reported %#v", issue)
		}
	}
}
