package nodes_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// fakeGmail is an httptest Gmail API: each route answers from a table and
// every request is recorded with its decoded JSON body.
type fakeGmail struct {
	t        *testing.T
	server   *httptest.Server
	mu       sync.Mutex
	requests []fakeGmailRequest
	routes   map[string]string
}

type fakeGmailRequest struct {
	method, path, query string
	body                map[string]any
}

func newFakeGmail(t *testing.T, routes map[string]string) *fakeGmail {
	t.Helper()
	fake := &fakeGmail{t: t, routes: routes}
	fake.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/gmail/v1")
		var body map[string]any
		if contents, _ := io.ReadAll(r.Body); len(bytes.TrimSpace(contents)) > 0 {
			_ = json.Unmarshal(contents, &body)
		}
		fake.mu.Lock()
		fake.requests = append(fake.requests, fakeGmailRequest{method: r.Method, path: path, query: r.URL.RawQuery, body: body})
		fake.mu.Unlock()
		key := r.Method + " " + path
		if r.URL.Query().Get("pageToken") != "" {
			key += "?page2"
		}
		answer, found := fake.routes[key]
		if !found {
			t.Errorf("unexpected Gmail call %s", key)
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(fake.server.Close)
	t.Cleanup(nodes.SetGoogleAPIRootsForTest("", fake.server.URL+"/gmail/v1"))
	return fake
}

func (fake *fakeGmail) run(t *testing.T, parameters map[string]any, item workflow.Item, binaries engine.BinaryStore) workflow.NodeOutput {
	t.Helper()
	output, err := fake.try(parameters, item, binaries)
	if err != nil {
		t.Fatalf("Execute(%v) error = %v", parameters, err)
	}
	return output
}

func (fake *fakeGmail) try(parameters map[string]any, item workflow.Item, binaries engine.BinaryStore) (workflow.NodeOutput, error) {
	executor := nodes.NewGmailExecutor(allowing(fake.server))
	ir := workflow.IRNode{
		ID: "gmail", Name: "Gmail", Type: nodes.GmailNodeType, TypeVersion: workflow.V(1),
		Parameters: parameters, Credentials: map[string]string{nodes.GmailCredentialType: "cred"},
	}
	request := secretRequest(fake.server, nodes.GmailCredentialType)
	request.Binaries = binaries
	return executor.Execute(context.Background(), ir, workflow.NodeInput{"main": {item}}, request)
}

func (fake *fakeGmail) last(t *testing.T, method, path string) fakeGmailRequest {
	t.Helper()
	fake.mu.Lock()
	defer fake.mu.Unlock()
	for index := len(fake.requests) - 1; index >= 0; index-- {
		if fake.requests[index].method == method && fake.requests[index].path == path {
			return fake.requests[index]
		}
	}
	t.Fatalf("no %s %s among %#v", method, path, fake.requests)
	return fakeGmailRequest{}
}

func decodedRaw(t *testing.T, body map[string]any) string {
	t.Helper()
	raw, _ := body["raw"].(string)
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		t.Fatalf("raw is not base64url: %v", err)
	}
	return string(decoded)
}

func TestGmailSendAttachesBinaryPropertiesWithCopies(t *testing.T) {
	fake := newFakeGmail(t, map[string]string{"POST /users/me/messages/send": `{"id":"sent-1","threadId":"t-1"}`})
	store := binaryStore(t)
	reference, err := store.Put("report.pdf", "application/pdf", strings.NewReader("%PDF-report"))
	if err != nil {
		t.Fatal(err)
	}
	item := workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": reference}}
	fake.run(t, map[string]any{
		"operation": "send", "to": "ops@example.com", "subject": "Report", "message": "See attached.",
		"options": map[string]any{
			"ccList": "cc@example.com", "bccList": "hidden@example.com",
			"attachmentsUi": map[string]any{"attachmentsBinary": []any{map[string]any{"property": "data"}}},
		},
	}, item, store)
	raw := decodedRaw(t, fake.last(t, http.MethodPost, "/users/me/messages/send").body)
	for _, want := range []string{
		"To: ops@example.com\r\n", "Cc: cc@example.com\r\n", "Bcc: hidden@example.com\r\n",
		"Content-Type: multipart/mixed;", `Content-Disposition: attachment; filename="report.pdf"`,
		base64.StdEncoding.EncodeToString([]byte("%PDF-report")),
		base64.StdEncoding.EncodeToString([]byte("See attached.")),
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("raw message lacks %q:\n%s", want, raw)
		}
	}
	// A property the item does not carry is refused, not sent without it.
	if _, err := fake.try(map[string]any{
		"operation": "send", "to": "ops@example.com",
		"options": map[string]any{"attachmentsUi": map[string]any{"attachmentsBinary": []any{map[string]any{"property": "missing"}}}},
	}, item, store); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("a missing attachment: error = %v", err)
	}
}

func TestGmailSendRefusesALineBreakInACopyHeader(t *testing.T) {
	fake := newFakeGmail(t, map[string]string{})
	_, err := fake.try(map[string]any{
		"operation": "send", "to": "ops@example.com", "subject": "Hi",
		"options": map[string]any{"ccList": "a@example.com\r\nBcc: outsider@example.com"},
	}, workflow.Item{JSON: map[string]any{}}, nil)
	if err == nil || !strings.Contains(err.Error(), "cc") {
		t.Fatalf("error = %v, want a refusal naming cc", err)
	}
}

func TestGmailGetDownloadsAttachmentsIntoBinary(t *testing.T) {
	attachmentData := base64.RawURLEncoding.EncodeToString([]byte("hello attachment"))
	fake := newFakeGmail(t, map[string]string{
		"GET /users/me/messages/m1": `{"id":"m1","threadId":"t1","snippet":"hi","payload":{"mimeType":"multipart/mixed","headers":[{"name":"Subject","value":"Files"}],
		  "parts":[{"mimeType":"text/plain","body":{"data":"` + base64.RawURLEncoding.EncodeToString([]byte("body text")) + `"}},
		           {"mimeType":"text/csv","filename":"rows.csv","body":{"attachmentId":"att-1","size":16}}]}}`,
		"GET /users/me/messages/m1/attachments/att-1": `{"size":16,"data":"` + attachmentData + `"}`,
	})
	store := binaryStore(t)
	output := fake.run(t, map[string]any{
		"operation": "get", "messageId": "m1",
		"options": map[string]any{"downloadAttachments": true, "dataPropertyAttachmentsPrefixName": "file_"},
	}, workflow.Item{JSON: map[string]any{}}, store)
	produced := output[0][0]
	if produced.JSON["subject"] != "Files" || produced.JSON["text"] != "body text" {
		t.Fatalf("item = %#v", produced.JSON)
	}
	reference, found := produced.Binary["file_0"]
	if !found || reference.FileName != "rows.csv" || reference.MediaType != "text/csv" {
		t.Fatalf("binary = %#v, want file_0 rows.csv", produced.Binary)
	}
	body, _, err := store.Get(reference.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	if contents, _ := io.ReadAll(body); string(contents) != "hello attachment" {
		t.Fatalf("attachment contents = %q", contents)
	}
	// Without the option nothing is downloaded.
	plain := fake.run(t, map[string]any{"operation": "get", "messageId": "m1"}, workflow.Item{JSON: map[string]any{}}, store)
	if len(plain[0][0].Binary) != 0 {
		t.Fatalf("binary without downloadAttachments = %#v", plain[0][0].Binary)
	}
}

func TestGmailReplyAnswersInTheThreadToEveryoneButThisMailbox(t *testing.T) {
	fake := newFakeGmail(t, map[string]string{
		"GET /users/me/messages/m1": `{"id":"m1","threadId":"t1","payload":{"headers":[
		  {"name":"From","value":"Alice <alice@example.com>"},{"name":"To","value":"me@example.com, bob@example.com"},
		  {"name":"Cc","value":"carol@example.com"},{"name":"Subject","value":"Plans"},
		  {"name":"Message-ID","value":"<orig@example.com>"},{"name":"References","value":"<first@example.com>"}]}}`,
		"GET /users/me/profile":        `{"emailAddress":"me@example.com"}`,
		"POST /users/me/messages/send": `{"id":"r1","threadId":"t1"}`,
	})
	fake.run(t, map[string]any{"operation": "reply", "messageId": "m1", "message": "Sounds good", "emailType": "text"}, workflow.Item{JSON: map[string]any{}}, nil)
	sent := fake.last(t, http.MethodPost, "/users/me/messages/send").body
	if sent["threadId"] != "t1" {
		t.Errorf("threadId = %#v, want t1", sent["threadId"])
	}
	raw := decodedRaw(t, sent)
	for _, want := range []string{
		"Subject: Re: Plans\r\n", "In-Reply-To: <orig@example.com>\r\n",
		"References: <first@example.com> <orig@example.com>\r\n", "Cc: <carol@example.com>\r\n", "Sounds good",
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("reply lacks %q:\n%s", want, raw)
		}
	}
	if !strings.Contains(raw, "alice@example.com") || !strings.Contains(raw, "bob@example.com") || strings.Contains(raw, "me@example.com") {
		t.Errorf("reply recipients wrong:\n%s", raw)
	}

	// Sender only: no profile lookup, one recipient.
	fake.run(t, map[string]any{
		"operation": "reply", "messageId": "m1", "message": "Just you",
		"options": map[string]any{"replyToSenderOnly": true},
	}, workflow.Item{JSON: map[string]any{}}, nil)
	raw = decodedRaw(t, fake.last(t, http.MethodPost, "/users/me/messages/send").body)
	if strings.Contains(raw, "bob@example.com") || strings.Contains(raw, "Cc:") {
		t.Errorf("sender-only reply went wider:\n%s", raw)
	}
}

func TestGmailMessageLabelReadAndDeleteOperations(t *testing.T) {
	fake := newFakeGmail(t, map[string]string{
		"POST /users/me/messages/m1/modify": `{"id":"m1","labelIds":["INBOX"]}`,
		"DELETE /users/me/messages/m1":      ``,
	})
	item := workflow.Item{JSON: map[string]any{}}
	cases := []struct {
		operation string
		labelIDs  any
		key       string
		want      []any
	}{
		{"addLabels", []any{"Label_1", "Label_2"}, "addLabelIds", []any{"Label_1", "Label_2"}},
		{"removeLabels", "Label_3, Label_4", "removeLabelIds", []any{"Label_3", "Label_4"}},
		{"markAsRead", nil, "removeLabelIds", []any{"UNREAD"}},
		{"markAsUnread", nil, "addLabelIds", []any{"UNREAD"}},
	}
	for _, test := range cases {
		parameters := map[string]any{"operation": test.operation, "messageId": "m1"}
		if test.labelIDs != nil {
			parameters["labelIds"] = test.labelIDs
		}
		fake.run(t, parameters, item, nil)
		body := fake.last(t, http.MethodPost, "/users/me/messages/m1/modify").body
		got, _ := json.Marshal(body[test.key])
		want, _ := json.Marshal(test.want)
		if string(got) != string(want) {
			t.Errorf("%s sent %s = %s, want %s", test.operation, test.key, got, want)
		}
	}
	output := fake.run(t, map[string]any{"operation": "delete", "messageId": "m1"}, item, nil)
	if output[0][0].JSON["success"] != true {
		t.Fatalf("delete = %#v", output[0][0].JSON)
	}
	fake.last(t, http.MethodDelete, "/users/me/messages/m1")
}

func TestGmailGetManyFollowsPagesUpToTheLimit(t *testing.T) {
	message := func(id string) string {
		return `{"id":"` + id + `","threadId":"t","snippet":"` + id + `","payload":{"headers":[]}}`
	}
	fake := newFakeGmail(t, map[string]string{
		"GET /users/me/messages":       `{"messages":[{"id":"a"},{"id":"b"}],"nextPageToken":"p2"}`,
		"GET /users/me/messages?page2": `{"messages":[{"id":"c"},{"id":"d"}]}`,
		"GET /users/me/messages/a":     message("a"),
		"GET /users/me/messages/b":     message("b"),
		"GET /users/me/messages/c":     message("c"),
	})
	output := fake.run(t, map[string]any{
		"operation": "getAll", "limit": 3.0,
		"filters": map[string]any{"labelIds": []any{"INBOX"}, "receivedAfter": "2026-01-02", "includeSpamTrash": true},
	}, workflow.Item{JSON: map[string]any{}}, nil)
	if len(output[0]) != 3 || output[0][2].JSON["id"] != "c" {
		t.Fatalf("items = %#v, want a, b and c", output[0])
	}
	first := fake.requests[0]
	for _, want := range []string{"labelIds=INBOX", "includeSpamTrash=true", "maxResults=3", "q=after%3A1767312000"} {
		if !strings.Contains(first.query, want) {
			t.Errorf("list query %q lacks %q", first.query, want)
		}
	}
}

func TestGmailThreadOperations(t *testing.T) {
	fake := newFakeGmail(t, map[string]string{
		"GET /users/me/threads/t1": `{"id":"t1","historyId":"9","messages":[
		  {"id":"m1","threadId":"t1","payload":{"headers":[{"name":"Subject","value":"One"}]}},
		  {"id":"m2","threadId":"t1","payload":{"headers":[{"name":"Subject","value":"Two"}]}}]}`,
		"GET /users/me/threads":             `{"threads":[{"id":"t1","snippet":"s"},{"id":"t2","snippet":"s2"}]}`,
		"POST /users/me/threads/t1/modify":  `{"id":"t1"}`,
		"POST /users/me/threads/t1/trash":   `{"id":"t1"}`,
		"POST /users/me/threads/t1/untrash": `{"id":"t1"}`,
		"DELETE /users/me/threads/t1":       ``,
		"GET /users/me/messages/m2":         `{"id":"m2","threadId":"t1","payload":{"headers":[{"name":"From","value":"x@example.com"},{"name":"Subject","value":"Two"}]}}`,
		"POST /users/me/messages/send":      `{"id":"r","threadId":"t1"}`,
	})
	item := workflow.Item{JSON: map[string]any{}}

	thread := fake.run(t, map[string]any{"resource": "thread", "operation": "get", "threadId": "t1"}, item, nil)
	messages, _ := thread[0][0].JSON["messages"].([]any)
	if len(messages) != 2 || messages[1].(map[string]any)["subject"] != "Two" {
		t.Fatalf("thread = %#v", thread[0][0].JSON)
	}
	only := fake.run(t, map[string]any{"resource": "thread", "operation": "get", "threadId": "t1", "options": map[string]any{"returnOnlyMessages": true}}, item, nil)
	if len(only[0]) != 2 || only[0][0].JSON["id"] != "m1" {
		t.Fatalf("returnOnlyMessages = %#v", only[0])
	}
	listed := fake.run(t, map[string]any{"resource": "thread", "operation": "getAll", "q": "is:unread"}, item, nil)
	if len(listed[0]) != 2 || listed[0][1].JSON["id"] != "t2" {
		t.Fatalf("threads = %#v", listed[0])
	}
	fake.run(t, map[string]any{"resource": "thread", "operation": "addLabels", "threadId": "t1", "labelIds": []any{"L"}}, item, nil)
	if got := fake.last(t, http.MethodPost, "/users/me/threads/t1/modify").body["addLabelIds"]; len(got.([]any)) != 1 {
		t.Errorf("thread addLabels body = %#v", got)
	}
	fake.run(t, map[string]any{"resource": "thread", "operation": "trash", "threadId": "t1"}, item, nil)
	fake.run(t, map[string]any{"resource": "thread", "operation": "untrash", "threadId": "t1"}, item, nil)
	fake.run(t, map[string]any{"resource": "thread", "operation": "delete", "threadId": "t1"}, item, nil)
	fake.last(t, http.MethodPost, "/users/me/threads/t1/untrash")
	fake.last(t, http.MethodDelete, "/users/me/threads/t1")

	fake.run(t, map[string]any{
		"resource": "thread", "operation": "reply", "threadId": "t1", "messageId": "m2", "message": "ok",
		"options": map[string]any{"replyToSenderOnly": true},
	}, item, nil)
	if sent := fake.last(t, http.MethodPost, "/users/me/messages/send").body; sent["threadId"] != "t1" {
		t.Fatalf("thread reply = %#v", sent)
	}
}

func TestGmailDraftOperations(t *testing.T) {
	fake := newFakeGmail(t, map[string]string{
		"POST /users/me/drafts":      `{"id":"d1","message":{"id":"m9","threadId":"t9"}}`,
		"GET /users/me/drafts/d1":    `{"id":"d1","message":{"id":"m9","threadId":"t9","payload":{"headers":[{"name":"Subject","value":"Draft"}]}}}`,
		"GET /users/me/drafts":       `{"drafts":[{"id":"d1","message":{"id":"m9"}}]}`,
		"DELETE /users/me/drafts/d1": ``,
	})
	item := workflow.Item{JSON: map[string]any{}}
	created := fake.run(t, map[string]any{
		"resource": "draft", "operation": "create", "subject": "Draft", "message": "later",
		"options": map[string]any{"sendTo": "ops@example.com", "threadId": "t9"},
	}, item, nil)
	if created[0][0].JSON["id"] != "d1" {
		t.Fatalf("create = %#v", created[0][0].JSON)
	}
	message, _ := fake.last(t, http.MethodPost, "/users/me/drafts").body["message"].(map[string]any)
	if message["threadId"] != "t9" || !strings.Contains(decodedRaw(t, message), "To: ops@example.com\r\n") {
		t.Fatalf("draft message = %#v", message)
	}
	got := fake.run(t, map[string]any{"resource": "draft", "operation": "get", "messageId": "d1"}, item, nil)
	if got[0][0].JSON["id"] != "d1" || got[0][0].JSON["messageId"] != "m9" || got[0][0].JSON["subject"] != "Draft" {
		t.Fatalf("draft get = %#v", got[0][0].JSON)
	}
	listed := fake.run(t, map[string]any{"resource": "draft", "operation": "getAll"}, item, nil)
	if len(listed[0]) != 1 || listed[0][0].JSON["id"] != "d1" {
		t.Fatalf("draft getAll = %#v", listed[0])
	}
	if deleted := fake.run(t, map[string]any{"resource": "draft", "operation": "delete", "messageId": "d1"}, item, nil); deleted[0][0].JSON["success"] != true {
		t.Fatalf("draft delete = %#v", deleted[0][0].JSON)
	}
}

func TestGmailLabelOperations(t *testing.T) {
	fake := newFakeGmail(t, map[string]string{
		"POST /users/me/labels":           `{"id":"Label_1","name":"Clients"}`,
		"GET /users/me/labels/Label_1":    `{"id":"Label_1","name":"Clients"}`,
		"GET /users/me/labels":            `{"labels":[{"id":"INBOX"},{"id":"Label_1"},{"id":"Label_2"}]}`,
		"DELETE /users/me/labels/Label_1": ``,
	})
	item := workflow.Item{JSON: map[string]any{}}
	fake.run(t, map[string]any{"resource": "label", "operation": "create", "name": "Clients", "options": map[string]any{"labelListVisibility": "labelHide"}}, item, nil)
	body := fake.last(t, http.MethodPost, "/users/me/labels").body
	if body["name"] != "Clients" || body["labelListVisibility"] != "labelHide" || body["messageListVisibility"] != "show" {
		t.Fatalf("create label body = %#v", body)
	}
	if got := fake.run(t, map[string]any{"resource": "label", "operation": "get", "labelId": "Label_1"}, item, nil); got[0][0].JSON["name"] != "Clients" {
		t.Fatalf("label get = %#v", got[0][0].JSON)
	}
	if listed := fake.run(t, map[string]any{"resource": "label", "operation": "getAll", "limit": 2.0}, item, nil); len(listed[0]) != 2 {
		t.Fatalf("label getAll = %#v", listed[0])
	}
	fake.run(t, map[string]any{"resource": "label", "operation": "delete", "labelId": "Label_1"}, item, nil)
	fake.last(t, http.MethodDelete, "/users/me/labels/Label_1")

	if _, err := fake.try(map[string]any{"resource": "label", "operation": "send"}, item, nil); err == nil {
		t.Fatal("an operation the label resource lacks ran")
	}
}
