package n8n_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

func exportedGmail(t *testing.T, document workflow.Document) map[string]any {
	t.Helper()
	exported, err := n8n.Export(document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	for _, candidate := range exported.Document.Nodes {
		if candidate.Name == "Gmail" {
			return candidate.Parameters
		}
	}
	t.Fatal("the export has no Gmail node")
	return nil
}

// Every resource and operation n8n's Gmail version 2 offers, except Send and
// Wait, imports with no blocking issue and goes back under the same names.
func TestGmailResourcesAndOperationsImportAndExportUnderN8NsNames(t *testing.T) {
	t.Parallel()

	cases := map[string]string{
		"message reply":         `{"operation":"reply","messageId":"m1","message":"thanks","emailType":"text","options":{"replyToSenderOnly":true,"ccList":"cc@example.com"}}`,
		"message addLabels":     `{"operation":"addLabels","messageId":"m1","labelIds":["Label_1"]}`,
		"message removeLabels":  `{"operation":"removeLabels","messageId":"m1","labelIds":["Label_1"]}`,
		"message markAsRead":    `{"operation":"markAsRead","messageId":"m1"}`,
		"message markAsUnread":  `{"operation":"markAsUnread","messageId":"m1"}`,
		"message delete":        `{"operation":"delete","messageId":"m1"}`,
		"message get":           `{"operation":"get","messageId":"m1","simple":false,"options":{"downloadAttachments":true,"dataPropertyAttachmentsPrefixName":"file_"}}`,
		"thread get":            `{"resource":"thread","operation":"get","threadId":"t1","options":{"returnOnlyMessages":true}}`,
		"thread getAll":         `{"resource":"thread","operation":"getAll","limit":10,"filters":{"q":"is:unread","receivedAfter":"2026-01-01T00:00:00"}}`,
		"thread reply":          `{"resource":"thread","operation":"reply","threadId":"t1","messageId":"m1","message":"ok"}`,
		"thread trash":          `{"resource":"thread","operation":"trash","threadId":"t1"}`,
		"thread untrash":        `{"resource":"thread","operation":"untrash","threadId":"t1"}`,
		"thread addLabels":      `{"resource":"thread","operation":"addLabels","threadId":"t1","labelIds":["L"]}`,
		"thread removeLabels":   `{"resource":"thread","operation":"removeLabels","threadId":"t1","labelIds":["L"]}`,
		"thread delete":         `{"resource":"thread","operation":"delete","threadId":"t1"}`,
		"draft create":          `{"resource":"draft","subject":"Hi","message":"later","options":{"sendTo":"ops@example.com","threadId":"t1"}}`,
		"draft get":             `{"resource":"draft","operation":"get","messageId":"d1"}`,
		"draft getAll":          `{"resource":"draft","operation":"getAll","returnAll":false,"limit":5}`,
		"draft delete":          `{"resource":"draft","operation":"delete","messageId":"d1"}`,
		"label create":          `{"resource":"label","operation":"create","name":"Clients","options":{"labelListVisibility":"labelHide"}}`,
		"label get":             `{"resource":"label","operation":"get","labelId":"Label_1"}`,
		"label getAll":          `{"resource":"label"}`,
		"label delete":          `{"resource":"label","operation":"delete","labelId":"Label_1"}`,
		"send with attachments": `{"sendTo":"ops@example.com","subject":"Hi","message":"x","options":{"attachmentsUi":{"attachmentsBinary":[{"property":"data"}]},"bccList":"b@example.com","senderName":"Ops"}}`,
	}
	for name, parameters := range cases {
		result := importFixture(t, gmailFixture("2.1", parameters))
		for _, issue := range result.Unsupported {
			t.Errorf("%s: import reported %+v", name, issue)
		}
		gmail := nodeByName(result.Document, "Gmail")
		if gmail.Type != n8n.GmailNodeType {
			t.Fatalf("%s: imported as %s", name, gmail.Type)
		}
		exported := exportedGmail(t, result.Document)
		if exported["resource"] != gmail.Parameters["resource"] || exported["operation"] != gmail.Parameters["operation"] {
			t.Errorf("%s: exported %v/%v, imported %v/%v", name, exported["resource"], exported["operation"],
				gmail.Parameters["resource"], gmail.Parameters["operation"])
		}
	}
}

func TestGmailImportCarriesOptionsAndExportsThemBack(t *testing.T) {
	t.Parallel()

	result := importFixture(t, gmailFixture("2.1", `{"operation":"get","messageId":"={{ $json.id }}",
	  "options":{"downloadAttachments":true,"dataPropertyAttachmentsPrefixName":"={{ 'att_' }}"}}`))
	gmail := nodeByName(result.Document, "Gmail")
	options, _ := gmail.Parameters["options"].(map[string]any)
	if options["downloadAttachments"] != true {
		t.Fatalf("options = %#v", options)
	}
	if expressionTemplate(t, options["dataPropertyAttachmentsPrefixName"]) != "{{ 'att_' }}" {
		t.Errorf("a nested n8n expression did not become one: %#v", options["dataPropertyAttachmentsPrefixName"])
	}
	exported := exportedGmail(t, result.Document)
	exportedOptions, _ := exported["options"].(map[string]any)
	if exportedOptions["dataPropertyAttachmentsPrefixName"] != "={{ 'att_' }}" || exportedOptions["downloadAttachments"] != true {
		t.Errorf("exported options = %#v", exportedOptions)
	}
	if _, present := exportedOptions["appendAttribution"]; present {
		t.Error("a get was exported with a send option")
	}

	// A draft's recipient is n8n's options.sendTo; the node reads it there,
	// and an authored `to` goes back there.
	draft := importFixture(t, gmailFixture("2.1", `{"resource":"draft","subject":"Hi","options":{"sendTo":"ops@example.com"}}`))
	exported = exportedGmail(t, draft.Document)
	if _, leaked := exported["sendTo"]; leaked {
		t.Errorf("a draft exported a top-level sendTo: %#v", exported)
	}
	if exportedOptions, _ := exported["options"].(map[string]any); exportedOptions["sendTo"] != "ops@example.com" {
		t.Errorf("draft options = %#v", exported["options"])
	}

	// A reply goes back saying not to append n8n's attribution.
	reply := importFixture(t, gmailFixture("2.1", `{"operation":"reply","messageId":"m1","message":"x"}`))
	exported = exportedGmail(t, reply.Document)
	if exportedOptions, _ := exported["options"].(map[string]any); exportedOptions["appendAttribution"] != false {
		t.Errorf("reply options = %#v", exported["options"])
	}

	// An option the node does not read is named, not dropped quietly.
	unread := importFixture(t, gmailFixture("2.1", `{"resource":"draft","operation":"get","messageId":"d1","options":{"format":"raw"}}`))
	if _, found := issueOn(unread, "options.format"); !found {
		t.Errorf("an unread option was not reported: %#v", unread.Unsupported)
	}
}

func TestGmailVersionOneAdditionalFieldsLandInOptions(t *testing.T) {
	t.Parallel()

	result := importFixture(t, gmailFixture("1", `{"resource":"message","operation":"send","toList":["a@example.com"],"subject":"Hi","message":"x",
	  "additionalFields":{"ccList":["c@example.com","d@example.com"],"attachmentsUi":{"attachmentsBinary":[{"property":"data"}]}}}`))
	for _, issue := range result.Unsupported {
		t.Errorf("import reported %+v", issue)
	}
	options, _ := nodeByName(result.Document, "Gmail").Parameters["options"].(map[string]any)
	if options["ccList"] != "c@example.com, d@example.com" || options["attachmentsUi"] == nil {
		t.Fatalf("options = %#v", options)
	}
}

// Version 1 keeps what a list is filtered by among its additional fields. Left
// out, the node would hand all mail to the steps after it.
func TestGmailVersionOneListKeepsItsFilters(t *testing.T) {
	t.Parallel()

	node, result := importNode(t, "n8n-nodes-base.gmail", 1, `{"resource":"message","operation":"getAll",
	  "additionalFields":{"q":"={{ $json.search }}","labelIds":["INBOX","Label_7"],"includeSpamTrash":true,"format":"full"}}`)
	filters, _ := node.Parameters["filters"].(map[string]any)
	if expressionTemplate(t, filters["q"]) != "{{ $json.search }}" || !reflect.DeepEqual(filters["labelIds"], []any{"INBOX", "Label_7"}) || filters["includeSpamTrash"] != true {
		t.Errorf("filters = %#v, want the search, the labels and the spam", filters)
	}
	for _, issue := range result.Unsupported {
		if strings.HasPrefix(issue.Field, "additionalFields.") && issue.Field != "additionalFields.format" {
			t.Errorf("%s was reported as dropped: %s", issue.Field, issue.Reason)
		}
	}
}

func TestGmailWithAServiceAccountAsksForAnOAuthCredential(t *testing.T) {
	t.Parallel()

	node, result := importNode(t, "n8n-nodes-base.gmail", 2.1, `{"authentication":"serviceAccount","operation":"getAll"}`)
	if _, kept := node.Parameters["authentication"]; kept {
		t.Error("authentication was carried, which the node does not read")
	}
	for _, issue := range blockingApartFromCredentials(result) {
		if issue.Field == "authentication" && strings.Contains(issue.Reason, "gmailOAuth2") {
			return
		}
	}
	t.Errorf("unsupported = %#v, want the sign-in named", result.Unsupported)
}

// A node switched from a service account to OAuth2 can keep the name of the old
// credential in its file.
func TestGmailSignedInWithOAuth2BesideAServiceAccountImports(t *testing.T) {
	t.Parallel()

	result := importFixture(t, `{"name":"w","nodes":[{"id":"a","name":"Gmail","type":"n8n-nodes-base.gmail","typeVersion":2.1,"position":[0,0],
	  "parameters":{"operation":"getAll"},"credentials":{"gmailOAuth2":{"id":"1","name":"mail"},"googleApi":{"id":"2","name":"service"}}}],"connections":{}}`)
	for _, issue := range result.Unsupported {
		if issue.Field == "authentication" {
			t.Errorf("reported %+v for a node that signs in with OAuth2", issue)
		}
	}
}

// What reads mail after an import reads it by n8n's names, and n8n's file has
// no setting for them. A model that reads mail needs no part of it twice.
func TestGmailImportAsksForN8NsNamesOfAMailsParts(t *testing.T) {
	t.Parallel()

	for kind, parameters := range map[string]string{
		"gmail": `{"operation":"getAll"}`, "gmailTrigger": `{}`,
	} {
		node, result := importNode(t, "n8n-nodes-base."+kind, map[string]float64{"gmail": 2.1, "gmailTrigger": 1.2}[kind], parameters)
		if node.Parameters["messageFields"] != "detailed" {
			t.Errorf("%s: messageFields = %v, want detailed", kind, node.Parameters["messageFields"])
		}
		exported, err := n8n.Export(result.Document, registry(t))
		if err != nil {
			t.Fatal(err)
		}
		if _, written := exported.Document.Nodes[0].Parameters["messageFields"]; written || len(exported.Lossy) > 0 {
			t.Errorf("%s: exported %v with %v, want the setting left out without a word", kind, exported.Document.Nodes[0].Parameters, exported.Lossy)
		}
	}
	for kind, parameters := range map[string]string{"gmail": `{"operation":"send","sendTo":"a@example.com"}`, "gmailTool": `{"operation":"getAll"}`} {
		if node, _ := importNode(t, "n8n-nodes-base."+kind, 2.1, parameters); node.Parameters["messageFields"] != nil {
			t.Errorf("%s: messageFields = %v, want none", kind, node.Parameters["messageFields"])
		}
	}
}

// Filters the node applies carry silently; one it does not is named.
func TestGmailImportNamesAFilterTheNodeDoesNotApply(t *testing.T) {
	t.Parallel()

	result := importFixture(t, gmailFixture("2.1", `{"operation":"getAll","filters":{"q":"x","sender":"a@example.com",
	  "labelIds":["INBOX"],"readStatus":"unread","receivedAfter":"2026-01-01","includeSpamTrash":true,"includeDrafts":true}}`))
	if len(result.Unsupported) != 1 {
		t.Fatalf("issues = %#v, want only includeDrafts", result.Unsupported)
	}
	if _, found := issueOn(result, "filters.includeDrafts"); !found {
		t.Fatalf("includeDrafts was not reported: %#v", result.Unsupported)
	}
	filters, _ := nodeByName(result.Document, "Gmail").Parameters["filters"].(map[string]any)
	if filters["sender"] != "a@example.com" || filters["includeSpamTrash"] != true {
		t.Errorf("filters = %#v", filters)
	}
}
