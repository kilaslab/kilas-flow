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

	customForm := importFixture(t, gmailFixture("2.1", `{"operation":"sendAndWait","sendTo":"a@example.com","message":"Fill",
	  "responseType":"customForm","formFields":{"values":[{"fieldLabel":"Name"}]}}`))
	blocked := false
	for _, issue := range customForm.Unsupported {
		blocked = blocked || (issue.Severity == n8n.SeverityBlocking && issue.Field == "responseType")
	}
	if !blocked {
		t.Errorf("a custom form imported with no blocking issue: %#v", customForm.Unsupported)
	}

	tool := strings.Replace(gmailToolNode, `"sendTo":`, `"operation":"sendAndWait","sendTo":`, 1)
	asTool := importFixture(t, agentWithTool(tool))
	blocked = false
	for _, issue := range asTool.Unsupported {
		blocked = blocked || (issue.Severity == n8n.SeverityBlocking && issue.Field == "operation" && issue.NodeName == "Tool")
	}
	if !blocked {
		t.Errorf("a send and wait as an agent's tool imported with no blocking issue: %#v", asTool.Unsupported)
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
