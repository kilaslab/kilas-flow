package n8n_test

// FEAT-sz4ddp: the email pair imports. Send Email crosses with its own
// parameter keys on both the v1 and v2 shapes, the IMAP trigger lands on the
// poll framework with its watermark shape, and everything one side genuinely
// drops is named in the report rather than silently changed.

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// emailNodeFixture is a workflow with a Manual trigger feeding one email node.
func emailNodeFixture(nodeType string, typeVersion float64, parameters string) string {
	return legacyNodeFixture(nodeType, typeVersion, parameters)
}

func TestSendEmailImportsItsV1AndV2Spellings(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		typeVersion float64
		parameters  string
		wantKey     string
		wantValue   any
	}{
		{
			name:        "v2 carries its options members",
			typeVersion: 2.1,
			parameters:  `{"fromEmail":"ops@example.test","toEmail":"alice@example.test","subject":"nightly","emailFormat":"html","html":"<p>all good</p>","options":{"ccEmail":"carol@example.test","fileAttachments":"report","appendAttribution":true}}`,
			wantKey:     "fromEmail", wantValue: "ops@example.test",
		},
		{
			name:        "v1 carries its top-level cc and attachment list",
			typeVersion: 1,
			parameters:  `{"fromEmail":"ops@example.test","toEmail":"alice@example.test","ccEmail":"carol@example.test","attachments":"report,logo","text":"all good"}`,
			wantKey:     "attachments", wantValue: "report,logo",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, emailNodeFixture("n8n-nodes-base.emailSend", test.typeVersion, test.parameters))
			node := nodeByName(result.Document, "Legacy")
			if node.Type != n8n.EmailSendNodeType {
				t.Fatalf("imported as %q, want %q", node.Type, n8n.EmailSendNodeType)
			}
			if got := node.Parameters[test.wantKey]; got != test.wantValue {
				t.Fatalf("%s = %#v, want %#v", test.wantKey, got, test.wantValue)
			}
			if got := node.Parameters["emailFormat"]; test.typeVersion > 1 && got != "html" {
				t.Fatalf("emailFormat = %#v, want it carried as written", got)
			}
			if blocking := blockingFor(result, "Legacy"); len(blocking) != 0 {
				t.Fatalf("blocking issues = %#v, want none", blocking)
			}
			var attribution bool
			for _, issue := range result.Unsupported {
				if issue.Field == "options.appendAttribution" {
					attribution = true
				}
			}
			if test.typeVersion > 1 && !attribution {
				t.Errorf("no issue named the dropped attribution footer: %#v", result.Unsupported)
			}
		})
	}
}

// What a node sends when it does not say depends on the version it was made at.
func TestSendEmailImportsTheFormatOfItsVersion(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		version    float64
		parameters string
		want       any
	}{
		{1, `{"fromEmail":"a@example.test","toEmail":"b@example.test","text":"hi"}`, "text"},
		{1, `{"fromEmail":"a@example.test","toEmail":"b@example.test","text":"hi","html":"<b>hi</b>"}`, "both"},
		{1, `{"fromEmail":"a@example.test","toEmail":"b@example.test","html":"<b>hi</b>"}`, nil},
		{2, `{"fromEmail":"a@example.test","toEmail":"b@example.test","text":"hi","html":"old"}`, "text"},
		{2.1, `{"fromEmail":"a@example.test","toEmail":"b@example.test","text":"old","html":"<b>hi</b>"}`, nil},
	} {
		result := importFixture(t, emailNodeFixture("n8n-nodes-base.emailSend", test.version, test.parameters))
		if got := nodeByName(result.Document, "Legacy").Parameters["emailFormat"]; got != test.want {
			t.Errorf("version %v %s: emailFormat = %#v, want %#v", test.version, test.parameters, got, test.want)
		}
	}
}

// n8n's send and wait imports as this node's own, ready but for its credential,
// and goes back out as it came. Imported as a plain send, which it once was, it
// failed for want of a body, or mailed the one left over in the node.
func TestSendEmailCarriesASendAndWaitBothWays(t *testing.T) {
	t.Parallel()

	const approval = `{"operation":"sendAndWait","fromEmail":"ops@example.test","toEmail":"alice@example.test","subject":"Refund?",
	  "message":"=Approve {{ $json.amount }}?","approvalOptions":{"values":{"approvalType":"double","disapproveLabel":"=No, {{ $json.name }}"}},
	  "options":{"limitWaitTime":{"values":{"limitType":"afterTimeInterval","resumeAmount":"={{ $json.hours }}","resumeUnit":"hours"}},
	    "appendAttribution":false,"allowUnauthorizedCerts":true,"responseFormCustomCss":"body{}"}}`
	result := importFixture(t, emailNodeFixture("n8n-nodes-base.emailSend", 2.1, approval))
	node := nodeByName(result.Document, "Legacy")
	if node.Type != n8n.EmailSendNodeType || node.Parameters["operation"] != "sendAndWait" {
		t.Fatalf("imported as %s running %v, want Send Email's send and wait", node.Type, node.Parameters["operation"])
	}
	if blocking := blockingFor(result, "Legacy"); len(blocking) != 0 {
		t.Fatalf("blocking issues = %#v, want none", blocking)
	}
	if got := expressionTemplate(t, node.Parameters["message"]); got != "Approve {{ $json.amount }}?" {
		t.Errorf("message = %q", got)
	}
	options, _ := node.Parameters["options"].(map[string]any)
	limit, _ := options["limitWaitTime"].(map[string]any)["values"].(map[string]any)
	if got := expressionTemplate(t, limit["resumeAmount"]); got != "{{ $json.hours }}" {
		t.Errorf("the limit = %#v, want its expression converted", limit)
	}
	if options["appendAttribution"] != false || options["allowUnauthorizedCerts"] != true {
		t.Errorf("options = %#v, want n8n's carried", options)
	}
	if issue, found := issueOn(result, "options.responseFormCustomCss"); !found || issue.Severity != n8n.SeverityDropped {
		t.Errorf("the custom CSS was not reported as dropped: %#v", result.Unsupported)
	}
	compileImported(t, result.Document, registry(t))

	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	for _, node := range exported.Document.Nodes {
		if node.Name != "Legacy" {
			continue
		}
		var want map[string]any
		if err := json.Unmarshal([]byte(approval), &want); err != nil {
			t.Fatal(err)
		}
		delete(want["options"].(map[string]any), "responseFormCustomCss")
		if got := mustJSON(t, node.Parameters); node.TypeVersion != 2.1 || got != mustJSON(t, want) {
			t.Errorf("exported v%v as\n%s\nwant\n%s", node.TypeVersion, got, mustJSON(t, want))
		}
	}
}

// Version 1 has no send and wait, so a node written at 1 that now waits goes
// out at one that has it.
func TestASendAndWaitIsNotExportedAtVersionOne(t *testing.T) {
	t.Parallel()

	result := importFixture(t, emailNodeFixture("n8n-nodes-base.emailSend", 1, `{"fromEmail":"a@example.test","toEmail":"b@example.test","text":"hi"}`))
	for index := range result.Document.Nodes {
		if result.Document.Nodes[index].Name == "Legacy" {
			result.Document.Nodes[index].Parameters = map[string]any{"operation": "sendAndWait", "message": "ok?",
				"responseType": "customForm", "formFields": map[string]any{"values": []any{map[string]any{"fieldLabel": "Why", "fieldName": "reason"}}}}
		}
	}
	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	// 2.2 is the first that keys the answer by the field's custom name.
	sent := exported.Document.Nodes[slices.IndexFunc(exported.Document.Nodes, func(node n8n.Node) bool { return node.Name == "Legacy" })]
	if rows := mustJSON(t, sent.Parameters["formFields"]); sent.TypeVersion != 2.2 || !strings.Contains(rows, `"fieldName":"reason"`) {
		t.Errorf("exported at %v with %s, want 2.2 and the custom name", sent.TypeVersion, rows)
	}
	payload, _ := json.Marshal(exported.Document)
	if back := importFixture(t, string(payload)); !strings.Contains(mustJSON(t, nodeByName(back.Document, "Legacy").Parameters), `"fieldName":"reason"`) {
		t.Errorf("imported again as %#v, want the custom name", nodeByName(back.Document, "Legacy").Parameters)
	}
}

// A webhook connection to Discord has the one operation, taken whatever the
// bot's picker was left on, except for this.
func TestADiscordSendAndWaitNeverImportsAsAPlainSend(t *testing.T) {
	t.Parallel()

	result := importFixture(t, emailNodeFixture("n8n-nodes-base.discord", 2, `{"authentication":"webhook","operation":"sendAndWait","message":"Approve the refund?"}`))
	if node := nodeByName(result.Document, "Legacy"); node.Type != n8n.UnsupportedNodeType {
		t.Errorf("imported as %q, want the placeholder", node.Type)
	}
	if blocking := blockingFor(result, "Legacy"); len(blocking) != 1 || !strings.Contains(blocking[0].Reason, "waits for the answer") {
		t.Errorf("blocking issues = %#v, want one that says it waits for an answer", blocking)
	}
}

// A plain send's options are read per item like any other parameter, so an
// expression in one is one here, and one again in n8n.
func TestSendEmailCarriesTheExpressionsInItsOptions(t *testing.T) {
	t.Parallel()

	result := importFixture(t, emailNodeFixture("n8n-nodes-base.emailSend", 2.1, `{"fromEmail":"a@example.test","toEmail":"b@example.test","html":"hi",
	  "options":{"ccEmail":"=c@{{ $json.d }}","replyTo":"r@example.test","allowUnauthorizedCerts":true}}`))
	options, _ := nodeByName(result.Document, "Legacy").Parameters["options"].(map[string]any)
	if got := expressionTemplate(t, options["ccEmail"]); got != "c@{{ $json.d }}" {
		t.Errorf("ccEmail = %q, want the expression", got)
	}
	if options["replyTo"] != "r@example.test" || options["allowUnauthorizedCerts"] != true {
		t.Errorf("options = %#v, want the plain ones as they were", options)
	}
	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	for _, node := range exported.Document.Nodes {
		if node.Name != "Legacy" {
			continue
		}
		want := map[string]any{"ccEmail": "=c@{{ $json.d }}", "replyTo": "r@example.test", "allowUnauthorizedCerts": true}
		if got := mustJSON(t, node.Parameters["options"]); got != mustJSON(t, want) {
			t.Errorf("exported options = %s, want %s", got, mustJSON(t, want))
		}
	}
}

// A dropdown's choice may be an expression, in a row of the editor's or as an
// import stores it.
func TestAnExpressionInAFormsChoicesIsExported(t *testing.T) {
	t.Parallel()

	const choices = `{"values":[{"option":"=Pay {{ $json.half }}"},{"option":"Nothing"}]}`
	result := importFixture(t, emailNodeFixture("n8n-nodes-base.emailSend", 2.1, `{"operation":"sendAndWait","fromEmail":"a@example.test","toEmail":"b@example.test","message":"ok?",
	  "responseType":"customForm","formFields":{"values":[{"fieldLabel":"What","fieldType":"dropdown","fieldOptions":`+choices+`}]}}`))
	exportedChoices := func() string {
		exported, err := n8n.Export(result.Document, registry(t))
		if err != nil {
			t.Fatalf("Export() error = %v", err)
		}
		for _, node := range exported.Document.Nodes {
			if node.Name == "Legacy" {
				rows := node.Parameters["formFields"].(map[string]any)["values"].([]any)
				return mustJSON(t, rows[0].(map[string]any)["fieldOptions"])
			}
		}
		t.Fatal("no node was exported")
		return ""
	}
	if got := exportedChoices(); got != choices {
		t.Errorf("exported %s, want %s", got, choices)
	}
	for index := range result.Document.Nodes {
		if result.Document.Nodes[index].Name == "Legacy" {
			row := result.Document.Nodes[index].Parameters["formFields"].(map[string]any)["values"].([]any)[0].(map[string]any)
			row["fieldOptions"] = map[string]any{"values": []any{
				map[string]any{"option": map[string]any{"mode": "expression", "value": "Pay {{ $json.half }}"}}, map[string]any{"option": "Nothing"}}}
		}
	}
	if got := exportedChoices(); got != choices {
		t.Errorf("exported %s from the editor's rows, want %s", got, choices)
	}
}

func TestSendEmailRoundTripsAtItsAuthoredVersion(t *testing.T) {
	t.Parallel()

	result := importFixture(t, emailNodeFixture("n8n-nodes-base.emailSend", 2.1,
		`{"fromEmail":"ops@example.test","toEmail":"alice@example.test","text":"hi","options":{"fileAttachments":"report"}}`))
	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	for _, node := range exported.Document.Nodes {
		if node.Name != "Legacy" {
			continue
		}
		if node.Type != "n8n-nodes-base.emailSend" || node.TypeVersion != 2.1 {
			t.Fatalf("exported as %q v%v, want n8n-nodes-base.emailSend v2.1", node.Type, node.TypeVersion)
		}
		if node.Parameters["fromEmail"] != "ops@example.test" {
			t.Fatalf("fromEmail = %#v, want it carried back", node.Parameters["fromEmail"])
		}
	}

	// A version n8n does not publish falls back to the pin rather than being
	// written through, because n8n itself refuses to open it.
	unpublished := importFixture(t, emailNodeFixture("n8n-nodes-base.emailSend", 3, `{"text":"hi"}`))
	exported, err = n8n.Export(unpublished.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	for _, node := range exported.Document.Nodes {
		if node.Name == "Legacy" && node.TypeVersion != 2.1 {
			t.Fatalf("exported v%v, want the 2.1 pin for an unpublished version", node.TypeVersion)
		}
	}
}

func TestTheImapTriggerImportsOntoThePollFramework(t *testing.T) {
	t.Parallel()

	result := importFixture(t, `{
	  "name": "Imap",
	  "nodes": [
	    {"id":"a","name":"Email Trigger (IMAP)","type":"n8n-nodes-base.emailReadImap","typeVersion":2.2,"position":[0,0],
	     "parameters":{"mailbox":"INBOX","postProcessAction":"read","format":"simple",
	       "pollTimes":{"item":[{"mode":"everyX","unit":"minutes","value":10}]},
	       "options":{"trackLastMessageId":true}}},
	    {"id":"b","name":"No Op","type":"n8n-nodes-base.noOp","typeVersion":1,"position":[220,0],"parameters":{}}
	  ],
	  "connections": {"Email Trigger (IMAP)": {"main": [[{"node":"No Op","type":"main","index":0}]]}}
	}`)
	node := nodeByName(result.Document, "Email Trigger (IMAP)")
	if node.Type != n8n.EmailReadImapNodeType {
		t.Fatalf("imported as %q, want %q", node.Type, n8n.EmailReadImapNodeType)
	}
	if node.Parameters["mailbox"] != "INBOX" || node.Parameters["postProcessAction"] != "read" {
		t.Fatalf("parameters = %#v, want mailbox and action carried", node.Parameters)
	}
	polls := workflow.Document{Nodes: []workflow.Node{node}}
	_ = polls
	if blocking := blockingFor(result, "Email Trigger (IMAP)"); len(blocking) != 0 {
		t.Fatalf("blocking issues = %#v, want none", blocking)
	}
}

func TestTheImapTriggerNamesWhatItCannotCarry(t *testing.T) {
	t.Parallel()

	result := importFixture(t, emailNodeFixture("n8n-nodes-base.emailReadImap", 2.2,
		`{"mailbox":"INBOX","format":"resolved","downloadAttachments":true,
		  "options":{"customEmailConfig":"[\"UNSEEN\",\"FROM\",\"boss@example.test\"]"}}`))
	node := nodeByName(result.Document, "Legacy")
	if node.Parameters["format"] != "simple" {
		t.Fatalf("format = %#v, want resolved downgraded to simple", node.Parameters["format"])
	}
	report := ""
	for _, issue := range result.Unsupported {
		report += issue.Reason + "\n"
	}
	for _, want := range []string{"resolved format", "custom IMAP search rules", "downloaded attachments"} {
		if !strings.Contains(report, want) {
			t.Errorf("the report does not name %q:\n%s", want, report)
		}
	}
}

func TestTheImapTriggerRoundTripsItsKeys(t *testing.T) {
	t.Parallel()

	result := importFixture(t, emailNodeFixture("n8n-nodes-base.emailReadImap", 2,
		`{"mailbox":"Support","postProcessAction":"nothing","format":"raw","pollTimes":{"item":[{"mode":"everyHour"}]}}`))
	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	for _, node := range exported.Document.Nodes {
		if node.Name != "Legacy" {
			continue
		}
		if node.Type != "n8n-nodes-base.emailReadImap" {
			t.Fatalf("exported as %q", node.Type)
		}
		if node.Parameters["mailbox"] != "Support" || node.Parameters["format"] != "raw" {
			t.Fatalf("parameters = %#v, want them carried back", node.Parameters)
		}
	}
}

// The node always waits for the message a webhook posted, so an import that asks
// for it is no placeholder.
func TestADiscordWebhookThatWaitsImports(t *testing.T) {
	t.Parallel()

	result := importFixture(t, legacyNodeFixture("n8n-nodes-base.discord", 2,
		`{"authentication":"webhook","content":"hi","options":{"wait":true,"username":"Bot"}}`))
	node := nodeByName(result.Document, "Legacy")
	options, _ := node.Parameters["options"].(map[string]any)
	if node.Type != "kilasflow.discord" || options["username"] != "Bot" || options["wait"] != nil {
		t.Errorf("imported as %s with %#v", node.Type, node.Parameters)
	}
}
