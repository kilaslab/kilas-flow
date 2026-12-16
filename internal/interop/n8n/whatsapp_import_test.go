package n8n_test

// n8n's WhatsApp node (n8n-nodes-base.whatsApp) in the shapes n8n's own
// templates write it: the Media resource's Download (mediaUrlGet), which most
// of them use to read a voice note or a picture a customer sent, Upload,
// Delete, and Send with media from binary data. The rest of the node's import
// is in chatops_import_test.go beside the other chat nodes'.

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func TestWhatsAppMediaAndBinarySendsImportAsTheNode(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name       string
		version    float64
		parameters string
		want       map[string]any
		absent     []string
	}{
		{
			name:       "get a received voice note's URL",
			version:    1,
			parameters: `{"resource":"media","operation":"mediaUrlGet","mediaGetId":"={{ $json.messages[0].audio.id }}","requestOptions":{}}`,
			want:       map[string]any{"resource": "media", "operation": "mediaUrlGet"},
			absent:     []string{"requestOptions"},
		},
		{
			name:       "upload with n8n's default operation",
			version:    1,
			parameters: `{"resource":"media","phoneNumberId":"106540352242922","mediaPropertyName":"data","additionalFields":{"mediaFileName":"receipt.pdf"}}`,
			want:       map[string]any{"resource": "media", "operation": "mediaUpload", "phoneNumberId": "106540352242922", "mediaPropertyName": "data"},
		},
		{
			name:       "delete media",
			version:    1.1,
			parameters: `{"resource":"media","operation":"mediaUrlDelete","mediaDeleteId":"={{ $json.id }}"}`,
			want:       map[string]any{"resource": "media", "operation": "mediaUrlDelete"},
		},
		{
			name:    "reply with a voice note from binary data",
			version: 1,
			parameters: `{"operation":"send","phoneNumberId":"477115632141067",
				"recipientPhoneNumber":"={{ $('WhatsApp Trigger').item.json.messages[0].from }}",
				"messageType":"audio","mediaPath":"useMedian8n","additionalFields":{},"requestOptions":{}}`,
			want:   map[string]any{"resource": "message", "operation": "send", "messageType": "audio", "mediaPath": "useMedian8n"},
			absent: []string{"requestOptions"},
		},
		{
			name:    "a text reply",
			version: 1,
			parameters: `{"operation":"send","phoneNumberId":"477115632141067",
				"recipientPhoneNumber":"={{ $('WhatsApp Trigger').item.json.contacts[0].wa_id }}",
				"textBody":"={{ $json.output }}","additionalFields":{"previewUrl":true}}`,
			want: map[string]any{"resource": "message", "operation": "send", "textBody": "={{ $json.output }}"},
		},
		{
			name:    "a template with a body variable",
			version: 1,
			parameters: `{"phoneNumberId":"477115632141067","recipientPhoneNumber":"={{ $json.phone }}","template":"order_update|en_US",
				"components":{"component":[{"bodyParameters":{"parameter":[{"text":"={{ $json.order }}"}]}}]}}`,
			want: map[string]any{"resource": "message", "operation": "sendTemplate", "template": "order_update|en_US"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			imported, result := importNode(t, "n8n-nodes-base.whatsApp", test.version, test.parameters)
			if imported.Type != nodes.WhatsAppNodeType {
				t.Fatalf("imported as %q with %#v, want the WhatsApp node", imported.Type, result.Unsupported)
			}
			if blocking := blockingFor(result, "Legacy"); len(blocking) != 0 {
				t.Errorf("blocking = %#v, want none", blocking)
			}
			for _, issue := range result.Unsupported {
				if issue.NodeName == "Legacy" {
					t.Errorf("issue %s %s: %s, want none for this shape", issue.Severity, issue.Field, issue.Reason)
				}
			}
			for key, want := range test.want {
				if got := imported.Parameters[key]; !whatsAppSame(got, want) {
					t.Errorf("%s = %#v, want %#v", key, got, want)
				}
			}
			for _, key := range test.absent {
				if _, kept := imported.Parameters[key]; kept {
					t.Errorf("%s was carried; the node has no such parameter", key)
				}
			}
		})
	}
}

// whatsAppSame compares a carried parameter with a wanted plain value; an
// expression is compared by its text.
func whatsAppSame(got, want any) bool {
	if expression, isObject := got.(map[string]any); isObject {
		got = expression["value"]
		if text, isText := want.(string); isText {
			want = strings.TrimPrefix(text, "=")
		}
	}
	return got == want
}

// n8n writes Request Options on every node it routes declaratively. Left at
// nothing it is dropped without a word; a setting in it is named, and the node
// still imports runnable.
func TestWhatsAppRequestOptionsAreNamedWhenSet(t *testing.T) {
	t.Parallel()
	imported, result := importNode(t, "n8n-nodes-base.whatsApp", 1, `{"resource":"media","operation":"mediaUrlGet","mediaGetId":"1",
		"requestOptions":{"batching":{"batch":{"batchSize":5,"batchInterval":1000}},"allowUnauthorizedCerts":true,"proxy":"","timeout":10000}}`)
	if imported.Type != nodes.WhatsAppNodeType || len(blockingFor(result, "Legacy")) != 0 {
		t.Fatalf("imported as %q with %#v", imported.Type, result.Unsupported)
	}
	if _, kept := imported.Parameters["requestOptions"]; kept {
		t.Error("requestOptions was carried; the node has no such parameter")
	}
	named := map[string]bool{}
	for _, issue := range result.Unsupported {
		if issue.NodeName == "Legacy" && issue.Severity == n8n.SeverityDropped {
			named[issue.Field] = true
		}
	}
	for _, field := range []string{"requestOptions.batching", "requestOptions.allowUnauthorizedCerts", "requestOptions.timeout"} {
		if !named[field] {
			t.Errorf("dropped = %v, want %s named", named, field)
		}
	}
	if named["requestOptions.proxy"] {
		t.Error("an empty proxy was named; it was never set")
	}
}

// The node goes back to n8n as written; Download Media, which n8n's node does
// not have, goes back as its Download and the export says what was lost.
func TestWhatsAppMediaExportsBack(t *testing.T) {
	t.Parallel()
	_, result := importNode(t, "n8n-nodes-base.whatsApp", 1, `{"resource":"media","operation":"mediaUrlGet","mediaGetId":"={{ $json.id }}"}`)
	back := exportedLegacyNode(t, result)
	if back.Type != "n8n-nodes-base.whatsApp" || back.TypeVersion != 1 ||
		back.Parameters["operation"] != "mediaUrlGet" || back.Parameters["mediaGetId"] != "={{ $json.id }}" {
		t.Errorf("exported %s %v %#v, want Download as it was imported", back.Type, back.TypeVersion, back.Parameters)
	}

	document := workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_wa", Name: "WhatsApp",
		Nodes: []workflow.Node{{
			ID: "wa", Name: "Fetch voice note", Type: nodes.WhatsAppNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{
				"resource": "media", "operation": nodes.WhatsAppOperationMediaDownload, "mediaGetId": "9", "mediaPropertyName": "voice",
			},
		}},
		Settings: map[string]any{},
	}
	exported, err := n8n.Export(document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	node := exported.Document.Nodes[0]
	if node.Parameters["operation"] != "mediaUrlGet" || node.Parameters["mediaGetId"] != "9" {
		t.Errorf("exported parameters = %#v, want n8n's Download of the same media", node.Parameters)
	}
	if _, kept := node.Parameters["mediaPropertyName"]; kept {
		t.Error("the binary field was written, and n8n's Download writes no file")
	}
	said := false
	for _, issue := range exported.Lossy {
		said = said || (issue.Field == "operation" && strings.Contains(issue.Reason, "HTTP Request"))
	}
	if !said {
		t.Errorf("export issues = %#v, want the missing download named", exported.Lossy)
	}
}

// A template-shaped flow: a WhatsApp Trigger, Download of the voice note it
// carried, an HTTP Request fetching the file with the WhatsApp credential, and
// a text reply. Every WhatsApp node imports runnable and asks only for its
// credential, and the HTTP Request can sign with the same credential on the
// host Meta's media URL names.
func TestAWhatsAppVoiceNoteFlowImportsReadyToAttachACredential(t *testing.T) {
	t.Parallel()
	catalog := registry(t)
	result, err := n8n.Import([]byte(`{
	  "name": "WhatsApp voice assistant",
	  "nodes": [
	    {"id":"a","name":"WhatsApp Trigger","type":"n8n-nodes-base.whatsAppTrigger","typeVersion":1,"position":[0,0],
	     "webhookId":"8f3c","parameters":{"updates":["messages"]},
	     "credentials":{"whatsAppTriggerApi":{"id":"1","name":"WhatsApp OAuth account"}}},
	    {"id":"b","name":"Get Audio URL","type":"n8n-nodes-base.whatsApp","typeVersion":1,"position":[220,0],
	     "parameters":{"resource":"media","operation":"mediaUrlGet","mediaGetId":"={{ $json.messages[0].audio.id }}","requestOptions":{}},
	     "credentials":{"whatsAppApi":{"id":"2","name":"WhatsApp account"}}},
	    {"id":"c","name":"Download Audio","type":"n8n-nodes-base.httpRequest","typeVersion":4.2,"position":[440,0],
	     "parameters":{"url":"={{ $json.url }}","authentication":"predefinedCredentialType","nodeCredentialType":"whatsAppApi",
	       "options":{"response":{"response":{"responseFormat":"file"}}}},
	     "credentials":{"whatsAppApi":{"id":"2","name":"WhatsApp account"}}},
	    {"id":"d","name":"Reply","type":"n8n-nodes-base.whatsApp","typeVersion":1,"position":[660,0],
	     "parameters":{"operation":"send","phoneNumberId":"477115632141067",
	       "recipientPhoneNumber":"={{ $('WhatsApp Trigger').item.json.messages[0].from }}",
	       "textBody":"Got your voice note.","additionalFields":{},"requestOptions":{}},
	     "credentials":{"whatsAppApi":{"id":"2","name":"WhatsApp account"}}}
	  ],
	  "connections": {
	    "WhatsApp Trigger": {"main": [[{"node":"Get Audio URL","type":"main","index":0}]]},
	    "Get Audio URL": {"main": [[{"node":"Download Audio","type":"main","index":0}]]},
	    "Download Audio": {"main": [[{"node":"Reply","type":"main","index":0}]]}
	  }
	}`), catalog)
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	whatsApp := 0
	for _, node := range result.Document.Nodes {
		if node.Type == nodes.WhatsAppNodeType {
			whatsApp++
		}
	}
	if whatsApp != 2 {
		t.Fatalf("imported %d WhatsApp nodes, want 2", whatsApp)
	}
	for _, issue := range result.Unsupported {
		if issue.NodeName != "Get Audio URL" && issue.NodeName != "Reply" {
			continue
		}
		if issue.Severity == n8n.SeverityBlocking && issue.Field == "credentials" && strings.Contains(issue.Reason, nodes.WhatsAppCredentialType) {
			continue
		}
		t.Errorf("issue on %s: %s %s: %s", issue.NodeName, issue.Severity, issue.Field, issue.Reason)
	}

	// The HTTP Request reads the URL Meta returned, on Meta's media host, and
	// a whatsAppApi credential saved with no allowlist may go there.
	media := credentials.Record{Type: nodes.WhatsAppCredentialType, Fields: map[string]string{"accessToken": "t"}}
	if !media.AllowsHost(credentials.WhatsAppMediaHost) {
		t.Errorf("a whatsAppApi credential may not reach %s, so the Download Audio step could not sign", credentials.WhatsAppMediaHost)
	}

	document := result.Document
	document.ID = "wf_whatsapp"
	for index := range document.Nodes {
		switch document.Nodes[index].Type {
		case nodes.WhatsAppNodeType, "kilasflow.httpRequest":
			document.Nodes[index].Credentials = map[string]string{nodes.WhatsAppCredentialType: "cred"}
		case nodes.WhatsAppTriggerNodeType:
			document.Nodes[index].Credentials = map[string]string{nodes.WhatsAppTriggerCredentialType: "trigger"}
		}
	}
	if _, err := workflow.Compile(document, catalog); err != nil {
		t.Errorf("Compile() error = %v", err)
	}
}
