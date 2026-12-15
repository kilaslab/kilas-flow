package n8n_test

// The Microsoft Outlook mapping. Each shape below was written here to match a
// shape n8n saves for its Outlook node; none is copied from a template, and
// the addresses and expressions are this file's own.

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const outlookN8NType = "n8n-nodes-base.microsoftOutlook"

func TestOutlookImportAgreesWithTheNode(t *testing.T) {
	t.Parallel()
	if n8n.MicrosoftOutlookNodeType != nodes.MicrosoftOutlookNodeType {
		t.Errorf("the adapter names %q and the node pack %q", n8n.MicrosoftOutlookNodeType, nodes.MicrosoftOutlookNodeType)
	}
	// Every operation the importer lets through is one the node runs.
	for resource, operations := range map[string][]string{
		"message": {"get", "getAll", "update", "move", "delete", "reply", "send"}, "draft": {"create", "send"},
		"folder": {"getAll"}, "folderMessage": {"getAll"},
	} {
		for _, operation := range operations {
			if !nodes.MicrosoftOutlookSupports(resource, operation) {
				t.Errorf("the importer passes %s.%s, which the node does not run", resource, operation)
			}
		}
	}
}

func outlookValidate(t *testing.T, imported workflow.Node) error {
	t.Helper()
	definition, found := registry(t).Get(nodes.MicrosoftOutlookNodeType, workflow.V(1))
	if !found {
		t.Fatal("the Outlook node is not registered")
	}
	return definition.Validate(imported)
}

func outlookExpression(text string) map[string]any {
	return map[string]any{"mode": "expression", "value": text}
}

// The version 2 shapes the corpus uses import as the native node with nothing
// blocking, carry their expressions, write down the defaults an export left
// out, and go back out as they came.
func TestOutlookVersion2ShapesImportRunnableAndRoundTrip(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, parameters string
		version          float64
		want             map[string]any
	}{
		{
			name:       "send by default",
			version:    2,
			parameters: `{"toRecipients":"={{ $json.email }}","subject":"Weekly report","bodyContent":"={{ $json.html }}","additionalFields":{"bodyContentType":"html","ccRecipients":"lead@example.test"}}`,
			want: map[string]any{
				"resource": "message", "operation": "send", "toRecipients": outlookExpression("{{ $json.email }}"),
				"bodyContent": outlookExpression("{{ $json.html }}"),
			},
		},
		{
			name:       "send with an attachment",
			version:    2.1,
			parameters: `{"toRecipients":"ops@example.test","subject":"Export","bodyContent":"Attached","additionalFields":{"attachments":{"attachments":[{"binaryPropertyName":"data"}]},"saveToSentItems":false}}`,
			want:       map[string]any{"operation": "send", "subject": "Export"},
		},
		{
			name:    "mark as read",
			version: 2,
			parameters: `{"operation":"update","messageId":{"__rl":true,"value":"={{ $json.id }}","mode":"id"},` +
				`"updateFields":{"isRead":true}}`,
			want: map[string]any{
				"operation": "update", "updateFields": map[string]any{"isRead": true},
				"messageId": map[string]any{"__rl": true, "mode": "id", "value": outlookExpression("{{ $json.id }}")},
			},
		},
		{
			name:       "set categories and importance",
			version:    2.1,
			parameters: `{"operation":"update","messageId":{"__rl":true,"value":"AAMk1","mode":"list","cachedResultName":"Invoice"},"updateFields":{"categories":["Blue"],"importance":"High"}}`,
			want:       map[string]any{"updateFields": map[string]any{"categories": []any{"Blue"}, "importance": "High"}},
		},
		{
			name:    "move to a folder",
			version: 2,
			parameters: `{"operation":"move","messageId":{"__rl":true,"value":"={{ $json.id }}","mode":"id"},` +
				`"folderId":{"__rl":true,"value":"AQMkArchive","mode":"list","cachedResultName":"Archive"}}`,
			want: map[string]any{"operation": "move"},
		},
		{
			name:    "list unread mail",
			version: 2,
			parameters: `{"operation":"getAll","limit":20,"output":"raw",` +
				`"filtersUI":{"values":{"filters":{"readStatus":"unread","receivedAfter":"={{ $now.minus(1, 'day') }}"}}},"options":{}}`,
			want: map[string]any{"operation": "getAll", "limit": 20.0, "output": "raw"},
		},
		{
			name:       "list with a search",
			version:    2.1,
			parameters: `{"operation":"getAll","returnAll":true,"filtersUI":{"values":{"filterBy":"search","search":"invoice"}},"options":{"downloadAttachments":true,"attachmentsPrefix":"file_"}}`,
			want:       map[string]any{"returnAll": true},
		},
		{
			name:       "get one with fields",
			version:    2,
			parameters: `{"operation":"get","messageId":{"__rl":true,"value":"={{ $json.id }}","mode":"id"},"output":"fields","fields":["subject","body"],"options":{}}`,
			want:       map[string]any{"output": "fields", "fields": []any{"subject", "body"}},
		},
		{
			name:       "create a draft",
			version:    2,
			parameters: `{"resource":"draft","subject":"={{ $json.subject }}","bodyContent":"Hi","additionalFields":{"toRecipients":"ada@example.test"}}`,
			want:       map[string]any{"resource": "draft", "operation": "create", "subject": outlookExpression("{{ $json.subject }}")},
		},
		{
			name:       "send a draft",
			version:    2,
			parameters: `{"resource":"draft","operation":"send","draftId":{"__rl":true,"value":"={{ $json.id }}","mode":"id"}}`,
			want:       map[string]any{"resource": "draft", "operation": "send"},
		},
		{
			name:       "reply and keep a draft",
			version:    2,
			parameters: `{"operation":"reply","messageId":{"__rl":true,"value":"AAMk2","mode":"id"},"replyToSenderOnly":true,"message":"Thanks","options":{"saveAsDraft":true}}`,
			want:       map[string]any{"operation": "reply", "replyToSenderOnly": true},
		},
		{
			name:       "delete",
			version:    2,
			parameters: `{"operation":"delete","messageId":{"__rl":true,"value":"AAMk3","mode":"id"}}`,
			want:       map[string]any{"operation": "delete"},
		},
		{
			name:       "list folders",
			version:    2,
			parameters: `{"resource":"folder","operation":"getAll","returnAll":true,"filters":{"filter":"displayName eq 'Inbox'"},"options":{"fields":["displayName"]}}`,
			want:       map[string]any{"resource": "folder", "operation": "getAll"},
		},
		{
			name:       "list a folder's messages",
			version:    2,
			parameters: `{"resource":"folderMessage","folderId":{"__rl":true,"value":"inbox","mode":"id"},"limit":5,"options":{}}`,
			want:       map[string]any{"resource": "folderMessage", "operation": "getAll", "limit": 5.0},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			imported, result := importNode(t, outlookN8NType, test.version, test.parameters)
			// The node keeps n8n's version, which resolves down to the
			// native node's one version.
			if imported.Type != nodes.MicrosoftOutlookNodeType || imported.TypeVersion.Float() != test.version {
				t.Fatalf("imported as %s@%v, want %s@%v: %+v", imported.Type, imported.TypeVersion, nodes.MicrosoftOutlookNodeType, test.version, result.Unsupported)
			}
			if blocking := blockingFor(result, "Legacy"); len(blocking) > 0 {
				t.Errorf("blocking issues: %+v", blocking)
			}
			for key, want := range test.want {
				if got := imported.Parameters[key]; !reflect.DeepEqual(got, want) {
					t.Errorf("%s = %#v, want %#v", key, got, want)
				}
			}
			if err := outlookValidate(t, imported); err != nil {
				t.Errorf("the node refuses what was imported: %v", err)
			}
			exported := exportedLegacyNode(t, result)
			if exported.Type != outlookN8NType || exported.TypeVersion != test.version {
				t.Errorf("exported as %s@%v, want @%v", exported.Type, exported.TypeVersion, test.version)
			}
			if want := decodeParameters(t, test.parameters); !reflect.DeepEqual(exported.Parameters, want) {
				t.Errorf("exported parameters = %#v\nwant %#v", exported.Parameters, want)
			}
		})
	}
}

// Version 1 is rewritten into version 2's names where both read the same, and
// goes back out as version 2.1.
func TestOutlookVersion1ImportsAsVersion2(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, parameters string
		want             map[string]any
		absent           []string
	}{
		{
			name:       "send",
			parameters: `{"subject":"Hello","bodyContent":"Body","toRecipients":"ada@example.test","additionalFields":{"importance":"High"}}`,
			want: map[string]any{
				"resource": "message", "operation": "send", "subject": "Hello", "toRecipients": "ada@example.test",
				"additionalFields": map[string]any{"importance": "High"},
			},
		},
		{
			name:       "update",
			parameters: `{"operation":"update","messageId":"={{ $json.id }}","updateFields":{"isRead":true,"categories":"Red"}}`,
			want: map[string]any{
				"operation": "update", "messageId": outlookExpression("{{ $json.id }}"),
				"updateFields": map[string]any{"isRead": true, "categories": "Red"},
			},
		},
		{
			name:       "move",
			parameters: `{"operation":"move","messageId":"AAMk1","folderId":"AQMkArchive"}`,
			want:       map[string]any{"operation": "move", "messageId": "AAMk1", "folderId": "AQMkArchive"},
		},
		{
			name:       "get with fields",
			parameters: `{"operation":"get","messageId":"AAMk1","additionalFields":{"fields":"subject, from"}}`,
			want:       map[string]any{"output": "fields", "fields": []any{"subject", "from"}, "options": map[string]any{}},
			absent:     []string{"additionalFields"},
		},
		{
			name:       "get many with a filter and attachments",
			parameters: `{"operation":"getAll","additionalFields":{"filter":"isRead eq false","dataPropertyAttachmentsPrefixName":"att_"}}`,
			want: map[string]any{
				"output": "raw", "limit": 100.0,
				"filtersUI": map[string]any{"values": map[string]any{"filterBy": "filters", "filters": map[string]any{"custom": "isRead eq false"}}},
				"options":   map[string]any{"downloadAttachments": true, "attachmentsPrefix": "att_"},
			},
		},
		{
			name:       "reply to all without sending",
			parameters: `{"operation":"reply","messageId":"AAMk1","replyType":"replyAll","comment":"={{ $json.text }}","send":false}`,
			want: map[string]any{
				"replyToSenderOnly": false, "message": outlookExpression("{{ $json.text }}"),
				"options": map[string]any{"saveAsDraft": true},
			},
			absent: []string{"replyType", "comment", "send"},
		},
		{
			name:       "reply to all with a file",
			parameters: `{"operation":"reply","messageId":"AAMk1","replyType":"replyAll","comment":"hi","additionalFields":{"attachments":{"attachments":[{"binaryPropertyName":"data"}]}}}`,
			want: map[string]any{
				"replyToSenderOnly": false, "message": "hi",
				"additionalFields": map[string]any{"attachments": map[string]any{"attachments": []any{map[string]any{"binaryPropertyName": "data"}}}},
			},
		},
		{
			name:       "send a draft to new recipients",
			parameters: `{"resource":"draft","operation":"send","messageId":"={{ $json.id }}","additionalFields":{"recipients":"grace@example.test"}}`,
			want:       map[string]any{"draftId": outlookExpression("{{ $json.id }}"), "to": "grace@example.test"},
			absent:     []string{"messageId", "additionalFields"},
		},
		{
			name:       "a folder's messages",
			parameters: `{"resource":"folderMessage","folderId":"inbox","returnAll":true,"additionalFields":{"fields":"subject"}}`,
			want:       map[string]any{"resource": "folderMessage", "operation": "getAll", "folderId": "inbox", "output": "fields"},
			absent:     []string{"limit"},
		},
		{
			name:       "folders",
			parameters: `{"resource":"folder","operation":"getAll","additionalFields":{"fields":"displayName","filter":"childFolderCount gt 0"}}`,
			want: map[string]any{
				"options": map[string]any{"fields": []any{"displayName"}}, "filters": map[string]any{"filter": "childFolderCount gt 0"},
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			imported, result := importNode(t, outlookN8NType, 1, test.parameters)
			if imported.Type != nodes.MicrosoftOutlookNodeType {
				t.Fatalf("imported as %s: %+v", imported.Type, result.Unsupported)
			}
			if blocking := blockingFor(result, "Legacy"); len(blocking) > 0 {
				t.Errorf("blocking issues: %+v", blocking)
			}
			for key, want := range test.want {
				if got := imported.Parameters[key]; !reflect.DeepEqual(got, want) {
					t.Errorf("%s = %#v, want %#v", key, got, want)
				}
			}
			for _, key := range test.absent {
				if _, present := imported.Parameters[key]; present {
					t.Errorf("version 1's %s was carried", key)
				}
			}
			if err := outlookValidate(t, imported); err != nil {
				t.Errorf("the node refuses what was imported: %v", err)
			}
			if exported := exportedLegacyNode(t, result); exported.Type != outlookN8NType || exported.TypeVersion != 2.1 {
				t.Errorf("exported as %s@%v, want version 2.1", exported.Type, exported.TypeVersion)
			}
		})
	}
}

// What the native node does not do arrives as the placeholder, with the reason
// naming it, and goes back out as n8n wrote it.
func TestOutlookRefusesWhatTheNodeDoesNotDo(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		version          float64
		parameters, want string
	}{
		{2, `{"authentication":"microsoftEntraServicePrincipalApi","mailbox":{"__rl":true,"value":"a@example.test","mode":"id"}}`, "signs in with microsoftEntraServicePrincipalApi"},
		{2, `{"authentication":"microsoftOAuth2Api"}`, "signs in with microsoftOAuth2Api"},
		{2.1, `{"authentication":"={{ $json.how }}"}`, "signs in with an expression"},
		{2, `{"resource":"event","operation":"create"}`, "event resource"},
		{2, `{"resource":"calendar"}`, "calendar resource"},
		{2, `{"resource":"contact","operation":"getAll"}`, "contact resource"},
		{2, `{"resource":"messageAttachment","operation":"download"}`, "messageAttachment resource"},
		{2.1, `{"operation":"sendAndWait","toRecipients":"a@example.test"}`, "runs message: sendAndWait"},
		{2, `{"resource":"draft","operation":"update","draftId":"d"}`, "runs draft: update"},
		{2, `{"resource":"draft","operation":"get","draftId":"d"}`, "runs draft: get"},
		{2, `{"resource":"draft","operation":"delete","draftId":"d"}`, "runs draft: delete"},
		{2, `{"resource":"folder"}`, "runs folder: create"},
		{2, `{"resource":"folder","operation":"delete","folderId":"f"}`, "runs folder: delete"},
		{2, `{"operation":"get","messageId":"m","options":{"getMimeContent":{"values":{"binaryPropertyName":"data"}}}}`, "sets getMimeContent"},
		{2, `{"resource":"folder","operation":"getAll","options":{"includeChildFolders":true}}`, "sets includeChildFolders"},
		{2, `{"operation":"getAll","filtersUI":{"values":{"filters":{"importance":"high"}}}}`, "sets importance"},
		{2, `{"subject":"x","additionalFields":{"sensitivity":"private"}}`, "sets sensitivity"},
		{2, `{"operation":"reply","messageId":"m","message":"hi","additionalFields":{"bodyContent":"x"}}`, "sets bodyContent"},
		{1, `{"operation":"getMime","messageId":"m"}`, "runs message: getMime"},
		{1, `{"resource":"messageAttachment","operation":"getAll","messageId":"m"}`, "messageAttachment resource"},
		{1, `{"resource":"folder","operation":"getChildren","folderId":"f"}`, "runs folder: getChildren"},
		{1, `{"operation":"reply","messageId":"m","comment":"hi"}`, "reply to the sender"},
		{1, `{"operation":"reply","messageId":"m","replyType":"replyAll","comment":"hi","additionalFields":{"subject":"Re"}}`, "sets subject"},
		{1, `{"operation":"reply","messageId":"m","replyType":"replyAll","send":"={{ $json.send }}"}`, "send switch is an expression"},
		{1, `{"operation":"get","messageId":"m","additionalFields":{"dataPropertyAttachmentsPrefixName":"a_"}}`, "stops after the first input item"},
		{1, `{"operation":"get","messageId":"m","additionalFields":{"filter":"x"}}`, "sets filter"},
		{1, `{"operation":"getAll","additionalFields":{"fields":"={{ $json.f }}"}}`, "field list is an expression"},
	} {
		imported, result := importNode(t, outlookN8NType, test.version, test.parameters)
		if imported.Type != n8n.UnsupportedNodeType {
			t.Errorf("%s: imported as %s, want the placeholder", test.parameters, imported.Type)
			continue
		}
		blocking := blockingFor(result, "Legacy")
		if len(blocking) == 0 || !strings.Contains(blocking[0].Reason, test.want) {
			t.Errorf("%s: blocking = %+v, want a reason naming %q", test.parameters, blocking, test.want)
		}
		if exported := exportedLegacyNode(t, result); exported.Type != outlookN8NType || exported.TypeVersion != test.version ||
			!reflect.DeepEqual(exported.Parameters, decodeParameters(t, test.parameters)) {
			t.Errorf("%s: exported as %s@%v %#v", test.parameters, exported.Type, exported.TypeVersion, exported.Parameters)
		}
	}
	// A resource or an operation only an item settles passes; the node
	// refuses what it lacks per item.
	for _, parameters := range []string{`{"resource":"={{ $json.kind }}"}`, `{"operation":"={{ $json.op }}","messageId":"m"}`} {
		if imported, _ := importNode(t, outlookN8NType, 2, parameters); imported.Type != nodes.MicrosoftOutlookNodeType {
			t.Errorf("%s imported as %s", parameters, imported.Type)
		}
	}
}

// The default sign-in says nothing and leaves nothing behind; a parameter the
// node does not read is named and dropped.
func TestOutlookDropsWhatItDoesNotRead(t *testing.T) {
	t.Parallel()
	imported, result := importNode(t, outlookN8NType, 2, `{"authentication":"microsoftOutlookOAuth2Api","operation":"delete","messageId":"m","notes":"x"}`)
	if imported.Type != nodes.MicrosoftOutlookNodeType {
		t.Fatalf("imported as %s", imported.Type)
	}
	if _, kept := imported.Parameters["authentication"]; kept {
		t.Error("the default sign-in was carried")
	}
	var dropped []n8n.ImportIssue
	for _, issue := range result.Unsupported {
		if issue.NodeName == "Legacy" && issue.Severity == n8n.SeverityDropped {
			dropped = append(dropped, issue)
		}
	}
	if len(dropped) != 1 || dropped[0].Field != "notes" {
		t.Errorf("dropped = %+v, want notes named", dropped)
	}
}
