package n8n_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
)

// n8n's Gmail "Send and Wait for Response", as n8n 2.1 stores it.
const gmailSendAndWaitParameters = `{
  "operation": "sendAndWait",
  "sendTo": "={{ $json.approver }}",
  "subject": "Approve order {{ $json.id }}",
  "message": "=Order {{ $json.id }} for {{ $json.total }}",
  "approvalOptions": {"values": {"approvalType": "double", "approveLabel": "Ship it", "disapproveLabel": "Hold"}},
  "options": {
    "limitWaitTime": {"values": {"limitType": "afterTimeInterval", "resumeAmount": 45, "resumeUnit": "minutes"}},
    "appendAttribution": false
  }
}`

func gmailNodeOf(t *testing.T, document n8n.Document) n8n.Node {
	t.Helper()
	for _, candidate := range document.Nodes {
		if candidate.Name == "Gmail" {
			return candidate
		}
	}
	t.Fatalf("no Gmail node in %#v", document.Nodes)
	return n8n.Node{}
}

func TestGmailSendAndWaitImportsExportsAndImportsAgain(t *testing.T) {
	t.Parallel()

	first := importFixture(t, gmailFixture("2.1", gmailSendAndWaitParameters))
	for _, issue := range first.Unsupported {
		if issue.NodeName == "Gmail" {
			t.Errorf("import reported %s %s: %s", issue.Severity, issue.Field, issue.Reason)
		}
	}
	gmail := nodeByName(first.Document, "Gmail")
	if gmail.Parameters["operation"] != "sendAndWait" || gmail.Parameters["resource"] != "message" {
		t.Fatalf("parameters = %#v, want message sendAndWait", gmail.Parameters)
	}
	if to, _ := json.Marshal(gmail.Parameters["to"]); !strings.Contains(string(to), "$json.approver") {
		t.Errorf("to = %s, want the expression under this node's name", to)
	}
	if _, emailType := gmail.Parameters["emailType"]; emailType {
		t.Errorf("emailType = %#v, want none: a send-and-wait mail is always HTML", gmail.Parameters["emailType"])
	}
	approval, _ := gmail.Parameters["approvalOptions"].(map[string]any)
	values, _ := approval["values"].(map[string]any)
	if values["approvalType"] != "double" || values["approveLabel"] != "Ship it" || values["disapproveLabel"] != "Hold" {
		t.Errorf("approvalOptions = %#v", gmail.Parameters["approvalOptions"])
	}
	options, _ := gmail.Parameters["options"].(map[string]any)
	limit, _ := options["limitWaitTime"].(map[string]any)
	if limitValues, _ := limit["values"].(map[string]any); limitValues["resumeAmount"] != float64(45) || limitValues["resumeUnit"] != "minutes" {
		t.Errorf("options = %#v, want the wait limit carried", options)
	}
	if options["appendAttribution"] != false {
		t.Errorf("appendAttribution = %#v, want carried", options["appendAttribution"])
	}

	exported := exportFixture(t, first.Document)
	out := gmailNodeOf(t, exported)
	if out.TypeVersion != 2.1 || out.Parameters["operation"] != "sendAndWait" || out.Parameters["sendTo"] != "={{ $json.approver }}" {
		t.Fatalf("exported = v%v %#v", out.TypeVersion, out.Parameters)
	}
	if _, leaked := out.Parameters["to"]; leaked {
		t.Error("to was written beside sendTo")
	}
	var want map[string]any
	if err := json.Unmarshal([]byte(gmailSendAndWaitParameters), &want); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"approvalOptions", "options", "message"} {
		if !reflect.DeepEqual(out.Parameters[key], want[key]) {
			t.Errorf("exported %s = %#v, want n8n's %#v", key, out.Parameters[key], want[key])
		}
	}

	encoded, err := json.Marshal(exported)
	if err != nil {
		t.Fatal(err)
	}
	second := importFixture(t, string(encoded))
	if again := nodeByName(second.Document, "Gmail"); !reflect.DeepEqual(again.Parameters, gmail.Parameters) {
		t.Errorf("second import = %#v\nfirst import  = %#v", again.Parameters, gmail.Parameters)
	}
}

func TestGmailSendAndWaitImportRefusesWhatTheNodeCannotDo(t *testing.T) {
	t.Parallel()

	freeText := importFixture(t, gmailFixture("2.1", `{"operation":"sendAndWait","sendTo":"a@example.com","message":"Why?",
	  "responseType":"freeText","options":{"messageButtonLabel":"Answer","responseFormCustomCss":"body{}"}}`))
	if !hasReason(freeText.Unsupported, "responseFormCustomCss") {
		t.Errorf("issues = %#v, want the custom CSS reported as not carried", freeText.Unsupported)
	}
	for _, issue := range freeText.Unsupported {
		if issue.Severity == n8n.SeverityBlocking {
			t.Errorf("free text blocked: %s", issue.Reason)
		}
	}
	options, _ := nodeByName(freeText.Document, "Gmail").Parameters["options"].(map[string]any)
	if options["messageButtonLabel"] != "Answer" || options["responseFormCustomCss"] != nil {
		t.Errorf("options = %#v, want the label carried and the CSS not", options)
	}

	// A field the hosted form cannot draw blocks by name; the others import.
	unshown := importFixture(t, gmailFixture("2.1", `{"operation":"sendAndWait","sendTo":"a@example.com","message":"Fill",
	  "responseType":"customForm","formFields":{"values":[{"fieldLabel":"Name"},{"fieldLabel":"When","fieldType":"time"}]}}`))
	var blocking []n8n.Unsupported
	for _, issue := range unshown.Unsupported {
		if issue.Severity == n8n.SeverityBlocking {
			blocking = append(blocking, issue)
		}
	}
	if len(blocking) != 1 || blocking[0].Field != "formFields.values[1].fieldType" || !strings.Contains(blocking[0].Reason, `"When"`) {
		t.Errorf("blocking = %#v, want the time field alone", blocking)
	}
	empty := importFixture(t, gmailFixture("2.1", `{"operation":"sendAndWait","sendTo":"a@example.com","message":"Fill","responseType":"customForm"}`))
	if !hasBlocking(empty, "formFields", "no fields") {
		t.Errorf("a custom form with no fields imported with no blocking issue: %#v", empty.Unsupported)
	}

	tool := strings.Replace(gmailToolNode, `"sendTo":`, `"operation":"sendAndWait","sendTo":`, 1)
	asTool := importFixture(t, agentWithTool(tool))
	blocked := false
	for _, issue := range asTool.Unsupported {
		blocked = blocked || (issue.Severity == n8n.SeverityBlocking && issue.Field == "operation" && issue.NodeName == "Tool")
	}
	if !blocked {
		t.Errorf("a send and wait as an agent's tool imported with no blocking issue: %#v", asTool.Unsupported)
	}
}

// A custom-form send and wait, as n8n 2.3+ stores it, imports with nothing
// blocking, keeps its fields (with their custom names) and options, validates,
// and goes back out in n8n's shape.
func TestGmailSendAndWaitCustomFormImportsReadyAndExportsBack(t *testing.T) {
	t.Parallel()

	const parameters = `{
	  "operation": "sendAndWait",
	  "sendTo": "boss@example.com",
	  "subject": "Order {{ $json.id }}",
	  "message": "Please fill in",
	  "responseType": "customForm",
	  "formFields": {"values": [
	    {"fieldLabel": "Your name", "fieldName": "name", "requiredField": true},
	    {"fieldLabel": "Size", "fieldType": "dropdown", "fieldOptions": {"values": [{"option": "S"}, {"option": "M"}]}},
	    {"fieldLabel": "Count", "fieldType": "number"}
	  ]},
	  "options": {"messageButtonLabel": "Open", "responseFormTitle": "Details", "responseFormButtonLabel": "Send",
	    "limitWaitTime": {"values": {"resumeAmount": 2, "resumeUnit": "hours"}}}
	}`
	first := importFixture(t, gmailFixture("2.3", parameters))
	for _, issue := range first.Unsupported {
		if issue.NodeName == "Gmail" {
			t.Errorf("import reported %s %s: %s", issue.Severity, issue.Field, issue.Reason)
		}
	}
	gmail := nodeByName(first.Document, "Gmail")
	if gmail.Parameters["responseType"] != "customForm" || gmail.Parameters["defineForm"] != "fields" {
		t.Fatalf("parameters = %#v", gmail.Parameters)
	}
	rows, _ := gmail.Parameters["formFields"].(map[string]any)["values"].([]any)
	if len(rows) != 3 {
		t.Fatalf("formFields = %#v, want three rows", gmail.Parameters["formFields"])
	}
	if name, _ := rows[0].(map[string]any); name["fieldName"] != "name" || name["fieldLabel"] != "Your name" || name["requiredField"] != true {
		t.Errorf("first field = %#v, want its label, custom name and required flag", name)
	}
	options, _ := gmail.Parameters["options"].(map[string]any)
	if options["messageButtonLabel"] != "Open" || options["responseFormTitle"] != "Details" || options["limitWaitTime"] == nil {
		t.Errorf("options = %#v", options)
	}
	definition, found := registry(t).Lookup(gmail.Type, gmail.TypeVersion)
	if !found || definition.Validate == nil {
		t.Fatalf("no validated Gmail definition for %s", gmail.Type)
	}
	if err := definition.Validate(gmail); err != nil {
		t.Errorf("the imported node does not validate: %v", err)
	}

	out := gmailNodeOf(t, exportFixture(t, first.Document))
	if out.TypeVersion != 2.3 {
		t.Errorf("exported version = %v, want 2.3, the first whose form keys an answer by its custom names", out.TypeVersion)
	}
	var want map[string]any
	if err := json.Unmarshal([]byte(parameters), &want); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"responseType", "formFields", "options", "message"} {
		if !reflect.DeepEqual(out.Parameters[key], want[key]) {
			t.Errorf("exported %s = %#v\nwant n8n's     %#v", key, out.Parameters[key], want[key])
		}
	}
	encoded, err := json.Marshal(exportFixture(t, first.Document))
	if err != nil {
		t.Fatal(err)
	}
	if again := nodeByName(importFixture(t, string(encoded)).Document, "Gmail"); !reflect.DeepEqual(again.Parameters, gmail.Parameters) {
		t.Errorf("second import = %#v\nfirst import  = %#v", again.Parameters, gmail.Parameters)
	}

	// Before 2.3 n8n keys the answer by label, so no custom name is carried.
	older := nodeByName(importFixture(t, gmailFixture("2.2", parameters)).Document, "Gmail")
	if rows, _ := older.Parameters["formFields"].(map[string]any)["values"].([]any); len(rows) == 0 || rows[0].(map[string]any)["fieldName"] != nil {
		t.Errorf("2.2 fields = %#v, want no custom name", older.Parameters["formFields"])
	}

	// Defined using JSON: the JSON is carried as written.
	asJSON := importFixture(t, gmailFixture("2.3", `{"operation":"sendAndWait","sendTo":"a@example.com","message":"Fill",
	  "responseType":"customForm","defineForm":"json","jsonOutput":"[{\"fieldLabel\":\"Name\"}]"}`))
	for _, issue := range asJSON.Unsupported {
		if issue.Severity == n8n.SeverityBlocking {
			t.Errorf("JSON form blocked: %s %s", issue.Field, issue.Reason)
		}
	}
	if node := nodeByName(asJSON.Document, "Gmail"); node.Parameters["defineForm"] != "json" || node.Parameters["jsonOutput"] != `[{"fieldLabel":"Name"}]` {
		t.Errorf("JSON form = %#v", node.Parameters)
	}
	if out := gmailNodeOf(t, exportFixture(t, asJSON.Document)); out.Parameters["jsonOutput"] != `[{"fieldLabel":"Name"}]` || out.Parameters["defineForm"] != "json" {
		t.Errorf("exported JSON form = %#v", out.Parameters)
	}
	badJSON := importFixture(t, gmailFixture("2.3", `{"operation":"sendAndWait","sendTo":"a@example.com","message":"Fill",
	  "responseType":"customForm","defineForm":"json","jsonOutput":"[{\"fieldLabel\":\"At\",\"fieldType\":\"time\"}]"}`))
	if !hasBlocking(badJSON, "jsonOutput", "At") {
		t.Errorf("a JSON form with a field it cannot show imported with no blocking issue: %#v", badJSON.Unsupported)
	}
}

// The trigger's Simplify and attachment options are read by this server's
// trigger under n8n's names, and go back out as they came.
func TestGmailTriggerCarriesSimplifyAndAttachmentOptions(t *testing.T) {
	t.Parallel()

	fixture := `{"name":"Inbox","nodes":[{"id":"a","name":"Gmail Trigger","type":"n8n-nodes-base.gmailTrigger","typeVersion":1.2,
	  "position":[0,0],"parameters":{"pollTimes":{"item":[{"mode":"everyMinute"}]},"simple":false,"filters":{},
	  "options":{"downloadAttachments":true,"dataPropertyAttachmentsPrefixName":"file_"}}}],"connections":{}}`
	result := importFixture(t, fixture)
	for _, issue := range result.Unsupported {
		t.Errorf("import reported %s %s: %s", issue.Severity, issue.Field, issue.Reason)
	}
	trigger := nodeByName(result.Document, "Gmail Trigger")
	options, _ := trigger.Parameters["options"].(map[string]any)
	if trigger.Parameters["simple"] != false || options["downloadAttachments"] != true || options["dataPropertyAttachmentsPrefixName"] != "file_" {
		t.Errorf("parameters = %#v", trigger.Parameters)
	}
	for _, node := range exportFixture(t, result.Document).Nodes {
		if node.Name == "Gmail Trigger" && (node.Parameters["simple"] != false || !reflect.DeepEqual(node.Parameters["options"], options)) {
			t.Errorf("exported = %#v", node.Parameters)
		}
	}
}
