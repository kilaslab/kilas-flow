package n8n_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// nativeGmail is a document holding one Gmail node authored on this server.
func nativeGmail(parameters map[string]any) workflow.Document {
	return gmailDocument(workflow.V(1), parameters)
}

func gmailDocument(version workflow.TypeVersion, parameters map[string]any) workflow.Document {
	return workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		Name:          "Mail",
		Nodes: []workflow.Node{
			{ID: "a", Name: "Manual", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "b", Name: "Gmail", Type: n8n.GmailNodeType, TypeVersion: version, Parameters: parameters},
		},
		Connections: []workflow.Connection{
			{ID: "c1", Kind: workflow.ConnectionMain, Source: workflow.Endpoint{NodeID: "a", Port: "main"}, Target: workflow.Endpoint{NodeID: "b", Port: "main"}},
		},
		Settings: map[string]any{},
	}
}

// exportGmail exports a document and returns its Gmail node and the issues
// raised on it.
func exportGmail(t *testing.T, document workflow.Document) (n8n.Node, []n8n.Lossy) {
	t.Helper()
	exported, err := n8n.Export(document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	var issues []n8n.Lossy
	for _, issue := range exported.Lossy {
		if issue.NodeName == "Gmail" {
			issues = append(issues, issue)
		}
	}
	for _, candidate := range exported.Document.Nodes {
		if candidate.Name == "Gmail" {
			return candidate, issues
		}
	}
	t.Fatal("no Gmail node exported")
	return n8n.Node{}, nil
}

func lossyOn(issues []n8n.Lossy, field string) (n8n.Lossy, bool) {
	for _, issue := range issues {
		if issue.Field == field {
			return issue, true
		}
	}
	return n8n.Lossy{}, false
}

// n8n's reply goes to From (Reply-To from 2.2) and the original's To, and
// never copies CC; an import writes that down for each version.
func TestGmailImportSetsTheReplyScopeOfItsN8NVersion(t *testing.T) {
	t.Parallel()

	for _, testCase := range []struct {
		version, parameters string
		replyTo             bool
	}{
		{"2", `{"operation":"reply","messageId":"m1","message":"x"}`, false},
		{"2.1", `{"operation":"reply","messageId":"m1","message":"x"}`, false},
		{"2.2", `{"operation":"reply","messageId":"m1","message":"x"}`, true},
		{"2.1", `{"resource":"thread","operation":"reply","threadId":"t1","messageId":"m1","message":"x"}`, false},
		{"2.2", `{"resource":"thread","operation":"reply","threadId":"t1","messageId":"m1","message":"x"}`, true},
	} {
		result := importFixture(t, gmailFixture(testCase.version, testCase.parameters))
		gmail := nodeByName(result.Document, "Gmail").Parameters
		if gmail["replyCopyCc"] != false || gmail["replyUseReplyTo"] != testCase.replyTo {
			t.Errorf("v%s %s: replyCopyCc %v, replyUseReplyTo %v; want false and %v",
				testCase.version, testCase.parameters, gmail["replyCopyCc"], gmail["replyUseReplyTo"], testCase.replyTo)
		}
	}
	// Not on what is not a reply.
	gmail := nodeByName(importFixture(t, gmailFixture("2.2", `{"operation":"send","sendTo":"a@example.com"}`)).Document, "Gmail").Parameters
	if _, set := gmail["replyCopyCc"]; set {
		t.Errorf("a send was given reply options: %#v", gmail)
	}
}

// n8n refuses a reply with both scope options on when it runs, so the import
// blocks it rather than importing a node that fails.
func TestGmailImportBlocksBothReplyScopes(t *testing.T) {
	t.Parallel()

	for _, parameters := range []string{
		`{"resource":"thread","operation":"reply","threadId":"t1","messageId":"m1","options":{"replyToSenderOnly":true,"replyToRecipientsOnly":true}}`,
		`{"operation":"reply","messageId":"m1","options":{"replyToSenderOnly":true,"replyToRecipientsOnly":true}}`,
	} {
		result := importFixture(t, gmailFixture("2.1", parameters))
		issue, found := issueOn(result, "options")
		if !found || issue.Severity != n8n.SeverityBlocking || !strings.Contains(issue.Reason, "Reply to Sender Only") {
			t.Errorf("%s: %+v, want blocking", parameters, issue)
		}
	}
	result := importFixture(t, gmailFixture("2.1", `{"resource":"thread","operation":"reply","threadId":"t1","messageId":"m1","options":{"replyToRecipientsOnly":true}}`))
	if blocking := blockingApartFromCredentials(result); len(blocking) != 0 {
		t.Errorf("one option blocked: %#v", blocking)
	}
}

// What n8n's reply cannot do is named on export, and a reply answering
// Reply-To is written at 2.2, the first version whose reply does.
func TestGmailExportNamesTheReplyScopeN8NCannotExpress(t *testing.T) {
	t.Parallel()

	// A native reply all: copies CC (n8n cannot) and answers Reply-To (2.2).
	exported, issues := exportGmail(t, nativeGmail(map[string]any{"operation": "reply", "messageId": "m1", "message": "x"}))
	if exported.TypeVersion != 2.2 {
		t.Errorf("typeVersion = %v, want 2.2", exported.TypeVersion)
	}
	if issue, found := lossyOn(issues, "replyCopyCc"); !found || issue.Severity != n8n.SeverityLossy {
		t.Errorf("issues = %+v, want the CC copy named", issues)
	}
	for _, key := range []string{"replyCopyCc", "replyUseReplyTo"} {
		if _, leaked := exported.Parameters[key]; leaked {
			t.Errorf("exported %s: %#v", key, exported.Parameters)
		}
	}

	// To the sender only: CC never applies, and n8n 2.2 answers Reply-To.
	exported, issues = exportGmail(t, nativeGmail(map[string]any{"operation": "reply", "messageId": "m1", "replyToSenderOnly": true}))
	if len(issues) != 0 || exported.TypeVersion != 2.2 {
		t.Errorf("sender only: v%v issues %+v, want 2.2 and none", exported.TypeVersion, issues)
	}

	// Set as n8n 2.1 has it: nothing lost, and written at the pin.
	exported, issues = exportGmail(t, nativeGmail(map[string]any{
		"operation": "reply", "messageId": "m1", "replyCopyCc": false, "replyUseReplyTo": false,
	}))
	if len(issues) != 0 || exported.TypeVersion != 2.1 {
		t.Errorf("n8n's scope: v%v issues %+v, want 2.1 and none", exported.TypeVersion, issues)
	}

	// Imported at 2.2 and then set to answer From: n8n 2.2 cannot.
	_, issues = exportGmail(t, gmailDocument(workflow.MustTypeVersion("2.2"), map[string]any{
		"operation": "reply", "messageId": "m1", "replyCopyCc": false, "replyUseReplyTo": false,
	}))
	if issue, found := lossyOn(issues, "replyUseReplyTo"); !found || issue.Severity != n8n.SeverityLossy {
		t.Errorf("issues = %+v, want answering From at 2.2 named", issues)
	}

	// An import from each version goes back at it, unchanged and with nothing to say.
	for _, version := range []string{"2", "2.1", "2.2"} {
		result := importFixture(t, gmailFixture(version, `{"operation":"reply","messageId":"m1","message":"x"}`))
		exported, issues := exportGmail(t, result.Document)
		if len(issues) != 0 || exported.TypeVersion != workflow.MustTypeVersion(version).Float() {
			t.Errorf("v%s import exported at %v with %+v", version, exported.TypeVersion, issues)
		}
	}
}

// n8n's thread reply needs the message it answers named.
func TestGmailExportNamesAThreadReplyWithoutItsMessage(t *testing.T) {
	t.Parallel()

	_, issues := exportGmail(t, nativeGmail(map[string]any{
		"resource": "thread", "operation": "reply", "threadId": "t1", "message": "x", "replyToSenderOnly": true,
	}))
	if issue, found := lossyOn(issues, "messageId"); !found || issue.Severity != n8n.SeverityLossy || !strings.Contains(issue.Reason, "Message ID") {
		t.Errorf("issues = %+v, want the missing messageId named", issues)
	}
	_, issues = exportGmail(t, nativeGmail(map[string]any{
		"resource": "thread", "operation": "reply", "threadId": "t1", "replyToMessageId": "m2", "replyToSenderOnly": true,
	}))
	if _, found := lossyOn(issues, "messageId"); found {
		t.Errorf("issues = %+v, want none for a named message", issues)
	}
}

// Each rename is for its own operation: a hidden id left from another one
// never takes messageId's place.
func TestGmailExportRenamesOnlyForTheOperationThatReadsIt(t *testing.T) {
	t.Parallel()

	for name, testCase := range map[string]struct {
		parameters map[string]any
		messageID  any
	}{
		"draft get over a leftover message id": {map[string]any{
			"resource": "draft", "operation": "get", "draftId": "d1", "messageId": "m-old", "replyToMessageId": "r-old",
		}, "d1"},
		"thread reply over a leftover draft id": {map[string]any{
			"resource": "thread", "operation": "reply", "threadId": "t1", "replyToMessageId": "m2", "draftId": "d-old", "messageId": "m-old",
		}, "m2"},
		"message get keeps its own id": {map[string]any{
			"operation": "get", "messageId": "m1", "draftId": "d-old", "replyToMessageId": "r-old",
		}, "m1"},
		"thread get drops a leftover": {map[string]any{
			"resource": "thread", "operation": "get", "threadId": "t1", "replyToMessageId": "r-old",
		}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			exported, _ := exportGmail(t, nativeGmail(testCase.parameters))
			if got := exported.Parameters["messageId"]; got != testCase.messageID {
				t.Errorf("messageId = %#v, want %#v (%#v)", got, testCase.messageID, exported.Parameters)
			}
			for _, key := range []string{"draftId", "replyToMessageId"} {
				if _, leaked := exported.Parameters[key]; leaked {
					t.Errorf("exported %s: %#v", key, exported.Parameters)
				}
			}
		})
	}
}

// n8n's version 2 reads a list's search from filters.q and its label IDs as a
// list; importing what is exported lists the same mail.
func TestGmailExportWritesTheSearchAndLabelsAsN8NReadsThem(t *testing.T) {
	t.Parallel()

	exported, issues := exportGmail(t, nativeGmail(map[string]any{
		"operation": "getAll", "q": "from:alice has:attachment",
		"filters": map[string]any{"labelIds": "INBOX, UNREAD", "sender": "bob@example.com", "includeSpamTrash": true},
	}))
	filters, _ := exported.Parameters["filters"].(map[string]any)
	if _, kept := exported.Parameters["q"]; kept {
		t.Errorf("q written at the top, which n8n does not read: %#v", exported.Parameters)
	}
	if filters["q"] != "from:alice has:attachment" || !reflect.DeepEqual(filters["labelIds"], []any{"INBOX", "UNREAD"}) ||
		filters["includeSpamTrash"] != true {
		t.Errorf("filters = %#v, want q, the label list and spam and trash", filters)
	}
	if _, kept := filters["sender"]; kept {
		t.Errorf("a sender the Search replaced was written for n8n to apply: %#v", filters)
	}
	if issue, found := lossyOn(issues, "filters"); !found || issue.Severity != n8n.SeverityDropped || !strings.Contains(issue.Reason, "sender") {
		t.Errorf("issues = %+v, want the unapplied sender named", issues)
	}

	again := importFixture(t, gmailFixture("2.1", mustJSON(t, exported.Parameters)))
	imported := nodeByName(again.Document, "Gmail").Parameters
	importedFilters, _ := imported["filters"].(map[string]any)
	if importedFilters["q"] != "from:alice has:attachment" || !reflect.DeepEqual(importedFilters["labelIds"], []any{"INBOX", "UNREAD"}) ||
		importedFilters["includeSpamTrash"] != true {
		t.Errorf("re-imported filters = %#v", importedFilters)
	}
	exportedAgain, issues := exportGmail(t, again.Document)
	if len(issues) != 0 || !reflect.DeepEqual(exportedAgain.Parameters["filters"], exported.Parameters["filters"]) {
		t.Errorf("second export = %#v with %+v, want the first's filters", exportedAgain.Parameters["filters"], issues)
	}

	// Without a Search the filters go as they are, labels as a list.
	exported, issues = exportGmail(t, nativeGmail(map[string]any{
		"resource": "thread", "operation": "getAll", "filters": map[string]any{"labelIds": "INBOX", "sender": "bob@example.com"},
	}))
	filters, _ = exported.Parameters["filters"].(map[string]any)
	if filters["sender"] != "bob@example.com" || !reflect.DeepEqual(filters["labelIds"], []any{"INBOX"}) || len(issues) != 0 {
		t.Errorf("filters = %#v, issues %+v", filters, issues)
	}
}

// A draft list's spam-and-trash setting is n8n's option, imported from
// either version and written back.
func TestGmailDraftListCarriesSpamAndTrash(t *testing.T) {
	t.Parallel()

	for version, parameters := range map[string]string{
		"1":   `{"resource":"draft","operation":"getAll","additionalFields":{"includeSpamTrash":true}}`,
		"2.1": `{"resource":"draft","operation":"getAll","options":{"includeSpamTrash":true}}`,
	} {
		result := importFixture(t, gmailFixture(version, parameters))
		if issue, found := issueOn(result, "options.includeSpamTrash"); found {
			t.Errorf("v%s: %+v, want it carried", version, issue)
		}
		gmail := nodeByName(result.Document, "Gmail")
		if gmail.Parameters["includeSpamTrash"] != true {
			t.Errorf("v%s imported as %#v", version, gmail.Parameters)
		}
		exported, _ := exportGmail(t, result.Document)
		options, _ := exported.Parameters["options"].(map[string]any)
		if options["includeSpamTrash"] != true || exported.Parameters["includeSpamTrash"] != nil || exported.Parameters["filters"] != nil {
			t.Errorf("v%s exported as %#v, want options.includeSpamTrash only", version, exported.Parameters)
		}
	}
}
