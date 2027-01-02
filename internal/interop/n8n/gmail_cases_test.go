package n8n_test

import (
	"reflect"
	"strings"
	"testing"
)

// A draft, and every mail that version 1 reads, comes from n8n as its parts read
// out: from.value, text and html. That is this node with Simplify off.
func TestGmailReadsWithoutSimplifyImportAsTheParsedMail(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		version    float64
		parameters string
		simple     any
	}{
		{2.1, `{"resource":"draft","operation":"get","messageId":"d1"}`, false},
		{2.1, `{"resource":"draft","operation":"getAll"}`, false},
		{1, `{"operation":"get","messageId":"d1"}`, false},
		{1, `{"resource":"message","operation":"get","messageId":"m1"}`, false},
		{1, `{"resource":"message","operation":"getAll","additionalFields":{"format":"resolved"}}`, false},
		{1, `{"resource":"message","operation":"getAll","additionalFields":{"format":"full"}}`, false},
		{2.1, `{"operation":"get","messageId":"m1"}`, nil},
		{2.1, `{"resource":"thread","operation":"get","threadId":"t1"}`, nil},
	} {
		node, result := importNode(t, "n8n-nodes-base.gmail", test.version, test.parameters)
		if node.Parameters["simple"] != test.simple || node.Parameters["messageFields"] != "detailed" {
			t.Errorf("%s at %v: simple = %v and messageFields = %v, want %v and detailed", test.parameters, test.version, node.Parameters["simple"], node.Parameters["messageFields"], test.simple)
		}
		for _, issue := range result.Unsupported {
			if issue.Field != "resource" {
				t.Errorf("%s at %v: reported %+v", test.parameters, test.version, issue)
			}
		}
		if _, written := exportedLegacyNode(t, result).Parameters["simple"]; written && node.Parameters["resource"] == "draft" {
			t.Errorf("%s: exported with a Simplify that n8n's drafts do not have", test.parameters)
		}
	}
	// A model that reads drafts reads them short.
	if node, _ := importNode(t, "n8n-nodes-base.gmailTool", 2.1, `{"resource":"draft","operation":"getAll"}`); node.Parameters["simple"] != nil {
		t.Errorf("the tool's simple = %v, want its default", node.Parameters["simple"])
	}
}

// Version 1 kept the labels of a message in a resource of its own.
func TestGmailVersionOneMessageLabelsImport(t *testing.T) {
	t.Parallel()

	for parameters, operation := range map[string]string{
		`{"resource":"messageLabel","messageId":"m1","labelIds":["Label_4"]}`:                      "addLabels",
		`{"resource":"messageLabel","operation":"remove","messageId":"m1","labelIds":["Label_4"]}`: "removeLabels",
	} {
		node, result := importNode(t, "n8n-nodes-base.gmail", 1, parameters)
		if node.Parameters["resource"] != "message" || node.Parameters["operation"] != operation || node.Parameters["messageId"] != "m1" ||
			!reflect.DeepEqual(node.Parameters["labelIds"], []any{"Label_4"}) || len(result.Unsupported) != 0 {
			t.Errorf("%s imports as %v with %+v, want message %s", parameters, node.Parameters, result.Unsupported, operation)
		}
	}
}

func TestGmailReplyCarriesWhoGetsIt(t *testing.T) {
	t.Parallel()

	node, result := importNode(t, "n8n-nodes-base.gmail", 2.1, `{"resource":"thread","operation":"reply","threadId":"t1","messageId":"m1","message":"x","options":{"replyToRecipientsOnly":true}}`)
	options, _ := node.Parameters["options"].(map[string]any)
	if options["replyToRecipientsOnly"] != true {
		t.Errorf("options = %v, want the sender left out", options)
	}
	for _, issue := range result.Unsupported {
		if strings.Contains(issue.Field, "reply") {
			t.Errorf("reported %+v", issue)
		}
	}
}
