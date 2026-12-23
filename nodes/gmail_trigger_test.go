package nodes_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/poller"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// A whole Gmail message as messages.get answers with format=full: headers,
// a text and an HTML part, and one attachment.
func gmailFullMessage(id string) string {
	encode := func(text string) string { return base64.RawURLEncoding.EncodeToString([]byte(text)) }
	return `{"id":"` + id + `","threadId":"t-` + id + `","labelIds":["INBOX","UNREAD"],"snippet":"Hi there","historyId":"9",
	  "internalDate":"1765800000000","sizeEstimate":1234,
	  "payload":{"mimeType":"multipart/mixed","headers":[
	    {"name":"From","value":"Ada <ada@example.com>"},{"name":"To","value":"ops@example.com"},{"name":"Subject","value":"Invoice 7"}],
	    "parts":[
	      {"mimeType":"multipart/alternative","parts":[
	        {"mimeType":"text/plain","body":{"data":"` + encode("Hi there, see attached.") + `"}},
	        {"mimeType":"text/html","body":{"data":"` + encode("<p>Hi there, see <b>attached</b>.</p>") + `"}}]},
	      {"mimeType":"application/pdf","filename":"invoice.pdf","body":{"attachmentId":"att-1","size":11}}]}}`
}

func gmailTriggerClaim(fake *fakeGmail, parameters map[string]any) poller.Claim {
	cursor, _ := json.Marshal(map[string]any{"seen": []string{"m1"}})
	return poller.Claim{
		Cursor: repository.PollCursor{Cursor: string(cursor)},
		Node: workflow.Node{ID: "gmail", Name: "Gmail Trigger", Type: nodes.GmailTriggerNodeType, TypeVersion: workflow.V(1),
			Parameters: parameters, Credentials: map[string]string{nodes.GmailCredentialType: "cred"}},
		Request: secretRequest(fake.server, nodes.GmailCredentialType),
		Now:     time.Now().UTC(),
	}
}

// The trigger starts a run with the message itself, not only its ids:
// simplified by default, as the Gmail node's Get simplifies, and Gmail's own
// message with every part when Simplify is off.
func TestGmailTriggerEmitsTheWholeMessage(t *testing.T) {
	routes := map[string]string{
		"GET /users/me/messages":    `{"messages":[{"id":"m1","threadId":"t1"},{"id":"m2","threadId":"t-m2"}]}`,
		"GET /users/me/messages/m2": gmailFullMessage("m2"),
		"GET /users/me/profile":     `{"historyId":"9"}`,
	}

	fake := newFakeGmail(t, routes)
	items, _, err := nodes.NewGmailPoller(allowing(fake.server)).Poll(context.Background(), gmailTriggerClaim(fake, nil))
	if err != nil {
		t.Fatalf("Poll() error = %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("items = %#v, want the one new message", items)
	}
	simple := items[0].JSON
	headers, _ := simple["headers"].(map[string]any)
	if simple["id"] != "m2" || simple["threadId"] != "t-m2" || simple["subject"] != "Invoice 7" ||
		simple["text"] != "Hi there, see attached." || simple["html"] != "<p>Hi there, see <b>attached</b>.</p>" ||
		headers["from"] != "Ada <ada@example.com>" {
		t.Errorf("simplified message = %#v", simple)
	}
	if _, raw := simple["payload"]; raw {
		t.Errorf("simplified message carries Gmail's payload: %#v", simple)
	}
	if fetched := fake.last(t, "GET", "/users/me/messages/m2"); !strings.Contains(fetched.query, "format=full") {
		t.Errorf("messages.get query = %q, want format=full", fetched.query)
	}

	fake = newFakeGmail(t, routes)
	items, _, err = nodes.NewGmailPoller(allowing(fake.server)).Poll(context.Background(), gmailTriggerClaim(fake, map[string]any{"simple": false}))
	if err != nil {
		t.Fatalf("Poll() error = %v", err)
	}
	full := items[0].JSON
	payload, _ := full["payload"].(map[string]any)
	parts, _ := payload["parts"].([]any)
	if full["id"] != "m2" || full["snippet"] != "Hi there" || len(parts) != 2 {
		t.Errorf("full message = %#v, want Gmail's message with its parts", full)
	}
}

// A message deleted between the listing and the fetch is skipped and
// remembered; any other failure fails the tick and keeps the cursor, so the
// message is fetched on the next tick rather than lost.
func TestGmailTriggerSkipsAGoneMessageAndRetriesAFailedOne(t *testing.T) {
	status := http.StatusNotFound
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/gmail/v1/users/me/messages":
			_, _ = io.WriteString(w, `{"messages":[{"id":"m2","threadId":"t2"},{"id":"m3","threadId":"t3"}]}`)
		case "/gmail/v1/users/me/messages/m2":
			http.Error(w, `{"error":{"code":`+http.StatusText(status)+`}}`, status)
		default:
			_, _ = io.WriteString(w, gmailFullMessage(strings.TrimPrefix(r.URL.Path, "/gmail/v1/users/me/messages/")))
		}
	}))
	t.Cleanup(server.Close)
	t.Cleanup(nodes.SetGoogleAPIRootsForTest("", server.URL+"/gmail/v1"))
	fake := &fakeGmail{t: t, server: server}
	claim := gmailTriggerClaim(fake, nil)

	items, next, err := nodes.NewGmailPoller(allowing(server)).Poll(context.Background(), claim)
	if err != nil {
		t.Fatalf("Poll() error = %v", err)
	}
	if len(items) != 1 || items[0].JSON["id"] != "m3" {
		t.Fatalf("items = %#v, want m3 alone", items)
	}
	if !strings.Contains(next, `"m2"`) || !strings.Contains(next, `"m3"`) {
		t.Errorf("cursor = %s, want the gone message remembered too", next)
	}

	status = http.StatusInternalServerError
	items, next, err = nodes.NewGmailPoller(allowing(server)).Poll(context.Background(), claim)
	if err == nil {
		t.Fatalf("Poll() = %#v, want the failed fetch to fail the tick", items)
	}
	if next != claim.Cursor.Cursor {
		t.Errorf("cursor = %s, want the old one kept: %s", next, claim.Cursor.Cursor)
	}
}

// Attachments are downloaded when the run starts, into its binary store,
// under n8n's attachment_N names.
func TestGmailTriggerDownloadsAttachmentsIntoTheRun(t *testing.T) {
	fake := newFakeGmail(t, map[string]string{
		"GET /users/me/messages/m2":                   gmailFullMessage("m2"),
		"GET /users/me/messages/m2/attachments/att-1": `{"data":"` + base64.RawURLEncoding.EncodeToString([]byte("%PDF-inv")) + `"}`,
	})
	executor := nodes.NewGmailTriggerExecutor(allowing(fake.server))
	ir := workflow.IRNode{ID: "gmail", Name: "Gmail Trigger", Type: nodes.GmailTriggerNodeType, TypeVersion: workflow.V(1),
		Parameters:  map[string]any{"options": map[string]any{"downloadAttachments": true, "dataPropertyAttachmentsPrefixName": "file_"}},
		Credentials: map[string]string{nodes.GmailCredentialType: "cred"}}
	store := binaryStore(t)
	request := secretRequest(fake.server, nodes.GmailCredentialType)
	request.Binaries = store
	request.Input = workflow.Item{JSON: map[string]any{"id": "m2", "subject": "Invoice 7"}}
	output, err := executor.Execute(context.Background(), ir, workflow.NodeInput{}, request)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	item := output[0][0]
	if item.JSON["subject"] != "Invoice 7" {
		t.Errorf("item = %#v, want the polled message unchanged", item.JSON)
	}
	reference, found := item.Binary["file_0"]
	if !found || len(item.Binary) != 1 {
		t.Fatalf("binary = %#v, want file_0", item.Binary)
	}
	body, _, err := store.Get(reference.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	defer func() { _ = body.Close() }()
	if contents, _ := io.ReadAll(body); string(contents) != "%PDF-inv" || reference.FileName != "invoice.pdf" {
		t.Errorf("attachment = %q named %q", contents, reference.FileName)
	}

	// Without the option, or on a manual run with no polled message, the
	// trigger calls nothing.
	quiet := newFakeGmail(t, map[string]string{})
	idle := nodes.NewGmailTriggerExecutor(allowing(quiet.server))
	for name, run := range map[string]struct {
		parameters map[string]any
		input      workflow.Item
	}{
		"no option":  {nil, workflow.Item{JSON: map[string]any{"id": "m2"}}},
		"manual run": {map[string]any{"options": map[string]any{"downloadAttachments": true}}, workflow.Item{}},
	} {
		request := secretRequest(quiet.server, nodes.GmailCredentialType)
		request.Binaries, request.Input = store, run.input
		ir.Parameters = run.parameters
		output, err := idle.Execute(context.Background(), ir, workflow.NodeInput{}, request)
		if err != nil || len(output[0][0].Binary) != 0 {
			t.Errorf("%s: output = %#v, %v, want the item alone", name, output, err)
		}
	}
}
