package n8n_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// gmailImportCases are n8n Gmail nodes, in the shapes n8n's versions save
// them, for every operation this server runs, with what each imports as.
var gmailImportCases = []struct {
	name, version, parameters string
	want                      map[string]any
}{
	{"message reply", "2.1", `{"operation":"reply","messageId":"m1","message":"thanks",
	  "options":{"ccList":"c@example.com","bccList":"b@example.com","replyToSenderOnly":true,"appendAttribution":false}}`,
		map[string]any{"resource": "message", "operation": "reply", "messageId": "m1", "cc": "c@example.com",
			"bcc": "b@example.com", "replyToSenderOnly": true, "emailType": "html"}},
	{"message addLabels", "2", `{"operation":"addLabels","messageId":"m1","labelIds":["Label_1","INBOX"]}`,
		map[string]any{"resource": "message", "operation": "addLabels", "labelIds": "Label_1, INBOX"}},
	{"message removeLabels", "2.1", `{"operation":"removeLabels","messageId":"m1","labelIds":["UNREAD"]}`,
		map[string]any{"operation": "removeLabels", "labelIds": "UNREAD"}},
	{"message markAsRead", "2.1", `{"operation":"markAsRead","messageId":"m1"}`, map[string]any{"operation": "markAsRead"}},
	{"message markAsUnread", "2.2", `{"operation":"markAsUnread","messageId":"m1"}`, map[string]any{"operation": "markAsUnread"}},
	{"message delete", "2.1", `{"operation":"delete","messageId":"m1"}`, map[string]any{"operation": "delete", "messageId": "m1"}},
	{"message getAll", "2.1", `{"operation":"getAll","limit":5,"filters":{"labelIds":["INBOX"],"readStatus":"unread",
	  "receivedAfter":"2026-01-01T00:00:00","includeSpamTrash":true}}`,
		map[string]any{"operation": "getAll", "limit": float64(5)}},
	{"draft create", "2.1", `{"resource":"draft","subject":"Plan","message":"body",
	  "options":{"sendTo":"a@example.com","ccList":"c@example.com","bccList":"b@example.com","threadId":"t1"}}`,
		map[string]any{"resource": "draft", "operation": "create", "to": "a@example.com", "cc": "c@example.com",
			"bcc": "b@example.com", "draftThreadId": "t1", "emailType": "text", "subject": "Plan"}},
	{"draft get", "2.1", `{"resource":"draft","operation":"get","messageId":"r-1"}`,
		map[string]any{"resource": "draft", "operation": "get", "draftId": "r-1"}},
	{"draft getAll", "2.1", `{"resource":"draft","operation":"getAll","returnAll":true}`,
		map[string]any{"resource": "draft", "operation": "getAll", "returnAll": true}},
	{"draft delete", "2", `{"resource":"draft","operation":"delete","messageId":"r-1"}`,
		map[string]any{"resource": "draft", "operation": "delete", "draftId": "r-1"}},
	{"label create", "2.1", `{"resource":"label","operation":"create","name":"Invoices",
	  "options":{"labelListVisibility":"labelHide","messageListVisibility":"hide"}}`,
		map[string]any{"resource": "label", "operation": "create", "name": "Invoices",
			"labelListVisibility": "labelHide", "messageListVisibility": "hide"}},
	{"label getAll by default", "2.1", `{"resource":"label","limit":10}`,
		map[string]any{"resource": "label", "operation": "getAll"}},
	{"label get", "2.1", `{"resource":"label","operation":"get","labelId":"Label_1"}`,
		map[string]any{"resource": "label", "operation": "get", "labelId": "Label_1"}},
	{"label delete", "2.1", `{"resource":"label","operation":"delete","labelId":"Label_1"}`,
		map[string]any{"operation": "delete", "labelId": "Label_1"}},
	{"thread get", "2.1", `{"resource":"thread","operation":"get","threadId":"t1","options":{"returnOnlyMessages":false}}`,
		map[string]any{"resource": "thread", "operation": "get", "threadId": "t1", "returnOnlyMessages": false}},
	{"thread getAll by default", "2.1", `{"resource":"thread","returnAll":true,"filters":{"q":"invoice"}}`,
		map[string]any{"resource": "thread", "operation": "getAll", "returnAll": true}},
	{"thread reply", "2.1", `{"resource":"thread","operation":"reply","threadId":"t1","messageId":"m2","message":"ok",
	  "options":{"replyToRecipientsOnly":true}}`,
		map[string]any{"resource": "thread", "operation": "reply", "replyToMessageId": "m2", "replyToRecipientsOnly": true, "emailType": "text"}},
	{"thread addLabels", "2.1", `{"resource":"thread","operation":"addLabels","threadId":"t1","labelIds":["Label_2"]}`,
		map[string]any{"operation": "addLabels", "labelIds": "Label_2"}},
	{"thread removeLabels", "2.1", `{"resource":"thread","operation":"removeLabels","threadId":"t1","labelIds":["INBOX"]}`,
		map[string]any{"operation": "removeLabels"}},
	{"thread trash", "2.1", `{"resource":"thread","operation":"trash","threadId":"t1"}`, map[string]any{"operation": "trash"}},
	{"thread untrash", "2.1", `{"resource":"thread","operation":"untrash","threadId":"t1"}`, map[string]any{"operation": "untrash"}},
	{"thread delete", "2.1", `{"resource":"thread","operation":"delete","threadId":"t1"}`, map[string]any{"operation": "delete"}},
	{"v1 messageLabel add", "1", `{"resource":"messageLabel","messageId":"m1","labelIds":["Label_1"]}`,
		map[string]any{"resource": "message", "operation": "addLabels", "labelIds": "Label_1"}},
	{"v1 messageLabel remove", "1", `{"resource":"messageLabel","operation":"remove","messageId":"m1","labelIds":["Label_1"]}`,
		map[string]any{"resource": "message", "operation": "removeLabels"}},
	{"v1 label create by default", "1", `{"resource":"label","name":"X","labelListVisibility":"labelShowIfUnread"}`,
		map[string]any{"resource": "label", "operation": "create", "labelListVisibility": "labelShowIfUnread"}},
	{"v1 draft getAll lists ten", "1", `{"resource":"draft","operation":"getAll"}`,
		map[string]any{"resource": "draft", "operation": "getAll", "limit": 10}},
	{"v1 message getAll search", "1", `{"resource":"message","operation":"getAll","limit":3,"additionalFields":{"q":"from:x","includeSpamTrash":true}}`,
		map[string]any{"operation": "getAll", "filters": map[string]any{"q": "from:x", "includeSpamTrash": true}}},
	{"v1 draft create", "1", `{"resource":"draft","subject":"S","message":"M","additionalFields":{"toList":["a@example.com","b@example.com"],"ccList":["c@example.com"]}}`,
		map[string]any{"resource": "draft", "operation": "create", "to": "a@example.com, b@example.com", "cc": "c@example.com", "emailType": "text"}},
}

func TestGmailImportsEveryOperationItRuns(t *testing.T) {
	t.Parallel()

	catalogue := registry(t)
	for _, testCase := range gmailImportCases {
		t.Run(testCase.name, func(t *testing.T) {
			result := importFixture(t, gmailFixture(testCase.version, testCase.parameters))
			if blocking := blockingApartFromCredentials(result); len(blocking) != 0 {
				t.Fatalf("blocking issues apart from credentials: %#v", blocking)
			}
			gmail := nodeByName(result.Document, "Gmail")
			if gmail.Type != n8n.GmailNodeType {
				t.Fatalf("imported as %s", gmail.Type)
			}
			for key, want := range testCase.want {
				if got := gmail.Parameters[key]; !reflect.DeepEqual(got, want) {
					t.Errorf("%s = %#v, want %#v (parameters %#v)", key, got, want, gmail.Parameters)
				}
			}
			for _, moved := range []string{"options", "additionalFields", "sendTo", "toList"} {
				if _, kept := gmail.Parameters[moved]; kept {
					t.Errorf("%s was carried as a parameter: %#v", moved, gmail.Parameters)
				}
			}
			compileImported(t, result.Document, catalogue)
		})
	}
}

// What the import carries is reported only where it differs: a filter this
// node applies is not reported, one it does not is, and a permanent delete
// says which scope it needs.
func TestGmailImportReportsOnlyWhatDiffers(t *testing.T) {
	t.Parallel()

	result := importFixture(t, gmailFixture("2.1", `{"operation":"getAll","filters":{"labelIds":["INBOX"],"receivedBefore":"2026-01-01",
	  "includeSpamTrash":false,"readStatus":"both","sender":"a@example.com","q":"x","receivedAfter":"2025-01-01"}}`))
	if issue, found := issueOn(result, "filters"); found {
		t.Errorf("a filter this node applies was reported: %+v", issue)
	}
	if issue, found := issueOn(result, "limit"); found {
		t.Errorf("the list limit was reported, and this node now honours it: %+v", issue)
	}
	result = importFixture(t, gmailFixture("2.1", `{"operation":"getAll","filters":{"q":"x","mystery":"y"}}`))
	if issue, found := issueOn(result, "filters"); !found || issue.Severity != n8n.SeverityDropped || !strings.Contains(issue.Reason, "mystery") {
		t.Errorf("an unknown filter: %+v, want it reported as dropped by name", issue)
	}
	result = importFixture(t, gmailFixture("2.1", `{"operation":"reply","messageId":"m1","message":"x","options":{"senderName":"Bot"}}`))
	if issue, found := issueOn(result, "options.senderName"); !found || issue.Severity != n8n.SeverityDropped {
		t.Errorf("senderName: %+v, want reported as dropped", issue)
	}
	for _, parameters := range []string{`{"operation":"delete","messageId":"m1"}`, `{"resource":"thread","operation":"delete","threadId":"t1"}`} {
		result := importFixture(t, gmailFixture("2.1", parameters))
		issue, found := issueOn(result, "operation")
		if !found || issue.Severity != n8n.SeverityLossy || !strings.Contains(issue.Reason, "https://mail.google.com/") {
			t.Errorf("%s: %+v, want the scope a permanent delete needs", parameters, issue)
		}
	}
	result = importFixture(t, gmailFixture("2.1", `{"resource":"thread","operation":"trash","threadId":"t1"}`))
	if issue, found := issueOn(result, "operation"); found {
		t.Errorf("trash was reported: %+v", issue)
	}
}

func TestGmailStillBlocksWhatItDoesNotRun(t *testing.T) {
	t.Parallel()

	for name, testCase := range map[string]struct {
		version, parameters, field, reason string
	}{
		"send and wait":         {"2.1", `{"operation":"sendAndWait","sendTo":"a@example.com","message":"approve?"}`, "operation", "reply"},
		"version 1 reply":       {"1", `{"resource":"message","operation":"reply","threadId":"t","messageId":"m","toList":["a@example.com"]}`, "operation", "version 1"},
		"an unknown operation":  {"2.1", `{"resource":"thread","operation":"forward","threadId":"t1"}`, "operation", `"forward"`},
		"a version 1 thread":    {"1", `{"resource":"thread","operation":"get"}`, "resource", `"thread"`},
		"an unknown resource":   {"2.1", `{"resource":"calendar","operation":"get"}`, "resource", `"calendar"`},
		"a v2 messageLabel":     {"2.1", `{"resource":"messageLabel","operation":"add"}`, "resource", `"messageLabel"`},
		"an expression operand": {"2.1", `{"resource":"message","operation":"={{ $json.op }}"}`, "operation", "no"},
	} {
		t.Run(name, func(t *testing.T) {
			result := importFixture(t, gmailFixture(testCase.version, testCase.parameters))
			issue, found := issueOn(result, testCase.field)
			if !found || issue.Severity != n8n.SeverityBlocking || !strings.Contains(issue.Reason, testCase.reason) {
				t.Fatalf("issue on %s = %+v (all %#v), want blocking with %q", testCase.field, issue, result.Unsupported, testCase.reason)
			}
		})
	}
	// The tool form refuses the same.
	result := importFixture(t, agentWithTool(`{"id":"d","name":"Tool","type":"n8n-nodes-base.gmailTool","typeVersion":2.1,"position":[400,200],
	  "parameters":{"operation":"sendAndWait","sendTo":"a@example.com","message":"ok?","toolDescription":"Ask"}}`))
	if issue, found := issueOn(result, "operation"); !found || issue.Severity != n8n.SeverityBlocking {
		t.Fatalf("the tool's sendAndWait: %+v, want blocking", issue)
	}
}

// Export writes each operation back in n8n's version 2 shape (a version 1
// node is written as 2.1, a version 2 node keeps its own), and importing
// that gives the same node again.
func TestGmailExportRoundTripsTheNewOperations(t *testing.T) {
	t.Parallel()

	catalogue := registry(t)
	exportedGmail := func(t *testing.T, document workflow.Document) n8n.Node {
		t.Helper()
		exported, err := n8n.Export(document, catalogue)
		if err != nil {
			t.Fatalf("Export() error = %v", err)
		}
		for _, candidate := range exported.Document.Nodes {
			if candidate.Name == "Gmail" {
				if candidate.Type != "n8n-nodes-base.gmail" || candidate.TypeVersion < 2 {
					t.Errorf("exported as %s v%v, want gmail in version 2's shape", candidate.Type, candidate.TypeVersion)
				}
				return candidate
			}
		}
		t.Fatal("no Gmail node exported")
		return n8n.Node{}
	}
	for _, testCase := range gmailImportCases {
		t.Run(testCase.name, func(t *testing.T) {
			first := importFixture(t, gmailFixture(testCase.version, testCase.parameters))
			exported := exportedGmail(t, first.Document)
			for _, key := range []string{"to", "cc", "bcc", "draftId", "replyToMessageId", "draftThreadId", "returnOnlyMessages", "replyToSenderOnly",
				"replyCopyCc", "replyUseReplyTo", "includeSpamTrash", "q"} {
				if _, leaked := exported.Parameters[key]; leaked {
					t.Errorf("exported %s, which n8n does not read: %#v", key, exported.Parameters)
				}
			}
			again := importFixture(t, gmailFixture("2.1", mustJSON(t, exported.Parameters)))
			before := nodeByName(first.Document, "Gmail").Parameters
			after := nodeByName(again.Document, "Gmail").Parameters
			if !reflect.DeepEqual(normalizedNumbers(before), normalizedNumbers(after)) {
				t.Errorf("round trip changed the node:\nbefore %#v\nexport %#v\nafter  %#v", before, exported.Parameters, after)
			}
		})
	}

	// The n8n names, spelled out for the shapes that move.
	checks := map[string]func(t *testing.T, parameters map[string]any){
		`{"operation":"reply","messageId":"m1","message":"x","options":{"ccList":"c@example.com"}}`: func(t *testing.T, parameters map[string]any) {
			options, _ := parameters["options"].(map[string]any)
			if options["ccList"] != "c@example.com" || options["appendAttribution"] != false || parameters["emailType"] != "html" {
				t.Errorf("reply exported as %#v", parameters)
			}
		},
		`{"resource":"draft","operation":"get","messageId":"r-1"}`: func(t *testing.T, parameters map[string]any) {
			if parameters["messageId"] != "r-1" {
				t.Errorf("draft get exported as %#v, want n8n's messageId", parameters)
			}
		},
		`{"resource":"draft","subject":"S","options":{"sendTo":"a@example.com","threadId":"t1"}}`: func(t *testing.T, parameters map[string]any) {
			options, _ := parameters["options"].(map[string]any)
			if options["sendTo"] != "a@example.com" || options["threadId"] != "t1" || parameters["sendTo"] != nil {
				t.Errorf("draft create exported as %#v, want the recipient and thread under options", parameters)
			}
			if _, attributed := options["appendAttribution"]; attributed {
				t.Errorf("a draft was given appendAttribution: %#v", options)
			}
		},
		`{"resource":"thread","operation":"reply","threadId":"t1","messageId":"m2","message":"x"}`: func(t *testing.T, parameters map[string]any) {
			if parameters["messageId"] != "m2" || parameters["threadId"] != "t1" {
				t.Errorf("thread reply exported as %#v", parameters)
			}
		},
		`{"operation":"addLabels","messageId":"m1","labelIds":["Label_1","INBOX"]}`: func(t *testing.T, parameters map[string]any) {
			if !reflect.DeepEqual(parameters["labelIds"], []any{"Label_1", "INBOX"}) {
				t.Errorf("labelIds exported as %#v, want n8n's list", parameters["labelIds"])
			}
		},
		`{"resource":"label","operation":"create","name":"X","options":{"messageListVisibility":"hide"}}`: func(t *testing.T, parameters map[string]any) {
			options, _ := parameters["options"].(map[string]any)
			if options["messageListVisibility"] != "hide" {
				t.Errorf("label create exported as %#v", parameters)
			}
		},
	}
	for fixture, check := range checks {
		result := importFixture(t, gmailFixture("2.1", fixture))
		check(t, exportedGmail(t, result.Document).Parameters)
	}
}

// The Gmail tool form imports the new operations with the model's values as
// expressions, and its tool validates.
func TestGmailToolImportsTheNewOperations(t *testing.T) {
	t.Parallel()

	catalogue := registry(t)
	for name, parameters := range map[string]string{
		"add labels": `{"operation":"addLabels","messageId":"={{ $fromAI('id', 'message id') }}",
		  "labelIds":"={{ $fromAI('labels', 'label ids') }}","toolDescription":"Labels mail"}`,
		"draft": `{"resource":"draft","subject":"={{ $fromAI('subject') }}","message":"={{ $fromAI('body') }}",
		  "options":{"sendTo":"={{ $fromAI('to') }}"},"toolDescription":"Drafts mail"}`,
		"thread reply": `{"resource":"thread","operation":"reply","threadId":"={{ $fromAI('thread') }}",
		  "message":"={{ $fromAI('text') }}","toolDescription":"Answers"}`,
		"delete": `{"operation":"delete","messageId":"={{ $fromAI('id') }}","toolDescription":"Deletes"}`,
		"labels": `{"resource":"label","toolDescription":"Lists labels"}`,
	} {
		t.Run(name, func(t *testing.T) {
			result := importFixture(t, agentWithTool(`{"id":"d","name":"Tool","type":"n8n-nodes-base.gmailTool","typeVersion":2.1,
			  "position":[400,200],"parameters":`+parameters+`}`))
			if blocking := blockingApartFromCredentials(result); len(blocking) != 0 {
				t.Fatalf("blocking issues apart from credentials: %#v", blocking)
			}
			tool := nodeByName(result.Document, "Tool")
			if tool.Type != n8n.GmailToolNodeType {
				t.Fatalf("imported as %s", tool.Type)
			}
			compileImported(t, result.Document, catalogue)
		})
	}
	result := importFixture(t, agentWithTool(`{"id":"d","name":"Tool","type":"n8n-nodes-base.gmailTool","typeVersion":2.1,"position":[400,200],
	  "parameters":{"resource":"draft","options":{"sendTo":"={{ $fromAI('to') }}"},"toolDescription":"Drafts"}}`))
	tool := nodeByName(result.Document, "Tool")
	if got := expressionTemplate(t, tool.Parameters["to"]); !strings.Contains(got, "$fromAI('to')") {
		t.Errorf("draft to = %q, want the model's recipient as an expression", got)
	}
	result = importFixture(t, agentWithTool(`{"id":"d","name":"Tool","type":"n8n-nodes-base.gmailTool","typeVersion":2.1,"position":[400,200],
	  "parameters":{"operation":"addLabels","messageId":"m1","labelIds":["={{ $fromAI('label') }}"],"toolDescription":"Labels"}}`))
	labels, _ := nodeByName(result.Document, "Tool").Parameters["labelIds"].([]any)
	if len(labels) != 1 || !strings.Contains(expressionTemplate(t, labels[0]), "$fromAI('label')") {
		t.Errorf("labelIds = %#v, want the list kept with its expression", nodeByName(result.Document, "Tool").Parameters["labelIds"])
	}
}

// normalizedNumbers reads every number as float64, which is what a document
// decoded from JSON holds, so an int the import wrote compares with it.
func normalizedNumbers(value any) any {
	switch typed := value.(type) {
	case int:
		return float64(typed)
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, nested := range typed {
			out[key] = normalizedNumbers(nested)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for index, nested := range typed {
			out[index] = normalizedNumbers(nested)
		}
		return out
	default:
		return value
	}
}
