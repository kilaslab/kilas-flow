package nodes_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/binary"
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
		"Content-Type: multipart/mixed;", "Content-Disposition: attachment; filename=report.pdf\r\n",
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

// A mail may not hold a line of more than 998 bytes (RFC 5322, 2.1.1): a longer
// body goes out as base64, and a longer header is folded.
func TestGmailSendsNoLineThatIsTooLong(t *testing.T) {
	addresses := make([]string, 60)
	for index := range addresses {
		addresses[index] = fmt.Sprintf("person%d.of.the.team@example.com", index)
	}
	body := "<p>" + strings.Repeat("Halo dunia ", 300) + "</p>"
	for _, separator := range []string{",", ", "} {
		fake := newFakeGmail(t, map[string]string{"POST /users/me/messages/send": `{"id":"s1"}`})
		fake.run(t, map[string]any{
			"operation": "send", "to": strings.Join(addresses, separator), "subject": "Hi", "message": body, "emailType": "html",
		}, workflow.Item{}, nil)
		raw := decodedRaw(t, fake.last(t, http.MethodPost, "/users/me/messages/send").body)
		for line := range strings.SplitSeq(raw, "\r\n") {
			if len(line) > 998 {
				t.Errorf("a line has %d bytes: %.80s", len(line), line)
			}
		}
		message, err := mail.ReadMessage(strings.NewReader(raw))
		if err != nil {
			t.Fatalf("the mail cannot be read: %v", err)
		}
		if list, err := message.Header.AddressList("To"); err != nil || len(list) != len(addresses) || list[59].Address != addresses[59] {
			t.Errorf("To = %v, %v; want all %d addresses", list, err, len(addresses))
		}
		if got, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, message.Body)); err != nil || string(got) != body ||
			message.Header.Get("Content-Transfer-Encoding") != "base64" {
			t.Errorf("the body came out as %.60q (%v)", got, err)
		}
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

// An expression or a model may give several addresses as a list.
func TestGmailSendsToAListOfAddresses(t *testing.T) {
	fake := newFakeGmail(t, map[string]string{"POST /users/me/messages/send": `{"id":"s1"}`})
	fake.run(t, map[string]any{
		"operation": "send", "to": []any{"ada@example.com", "bob@example.com"}, "subject": "Hi", "message": "x",
		"options": map[string]any{"ccList": []any{"cleo@example.com"}},
	}, workflow.Item{}, nil)
	raw := decodedRaw(t, fake.last(t, http.MethodPost, "/users/me/messages/send").body)
	if !strings.Contains(raw, "To: ada@example.com, bob@example.com\r\nCc: cleo@example.com\r\n") {
		t.Errorf("the mail does not go to each address:\n%s", raw)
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

// Somebody who tries a workflow with one mailbox answers mail from themselves.
func TestGmailRepliesToMailTheMailboxSentItself(t *testing.T) {
	fake := newFakeGmail(t, map[string]string{
		"GET /users/me/messages/m1": `{"id":"m1","threadId":"t1","payload":{"headers":[
		  {"name":"From","value":"Me <me@example.com>"},{"name":"To","value":"me@example.com"},{"name":"Subject","value":"Test"}]}}`,
		"GET /users/me/profile":        `{"emailAddress":"me@example.com"}`,
		"POST /users/me/messages/send": `{"id":"r1","threadId":"t1"}`,
	})
	fake.run(t, map[string]any{"operation": "reply", "messageId": "m1", "message": "Works"}, workflow.Item{}, nil)
	if raw := decodedRaw(t, fake.last(t, http.MethodPost, "/users/me/messages/send").body); !strings.Contains(raw, "To: \"Me\" <me@example.com>\r\n") {
		t.Errorf("the reply does not go to the sender:\n%s", raw)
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
		{"addLabels", `["Label_1", "Label_2"]`, "addLabelIds", []any{"Label_1", "Label_2"}},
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

// Deleting for good needs a scope that Connect does not ask for.
func TestGmailSaysWhatDeletingNeeds(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"error":{"code":403,"message":"Request had insufficient authentication scopes.","status":"PERMISSION_DENIED"}}`)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(nodes.SetGoogleAPIRootsForTest("", server.URL+"/gmail/v1"))
	fake := &fakeGmail{t: t, server: server}
	for resource, needs := range map[string]bool{"message": true, "thread": true, "draft": false} {
		_, err := fake.try(map[string]any{"resource": resource, "operation": "delete", "messageId": "x", "threadId": "x"}, workflow.Item{}, nil)
		if err == nil || !strings.Contains(err.Error(), "(403): Request had insufficient authentication scopes. ") ||
			strings.Contains(err.Error(), "https://mail.google.com/") != needs {
			t.Errorf("deleting a %s: %v", resource, err)
		}
	}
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

func TestGmailSearchesByWhatTheFormWrites(t *testing.T) {
	fake := newFakeGmail(t, map[string]string{"GET /users/me/messages": `{"messages":[]}`})
	fake.run(t, map[string]any{
		"operation": "getAll", "q": "has:attachment",
		// What the date picker gives has no seconds and no offset.
		"filters": map[string]any{"labelIds": "Paid Invoices, INBOX", "readStatus": "unread", "receivedAfter": "2026-01-02T09:30"},
	}, workflow.Item{JSON: map[string]any{}}, nil)
	query, err := url.ParseQuery(fake.requests[0].query)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := query.Get("q"), "has:attachment label:Paid-Invoices is:unread after:1767346200"; got != want {
		t.Errorf("searched for %q, want %q", got, want)
	}
	if got := query["labelIds"]; !reflect.DeepEqual(got, []string{"INBOX"}) {
		t.Errorf("asked for the labels %q, want INBOX", got)
	}
}

// A date that cannot be read left the filter out, and the steps that follow got
// all mail. A day may be written as Gmail's own search box writes it.
func TestGmailRefusesAFilterDateItCannotRead(t *testing.T) {
	for _, resource := range []string{"message", "thread"} {
		fake := newFakeGmail(t, map[string]string{"GET /users/me/messages": `{}`, "GET /users/me/threads": `{}`})
		for _, test := range []struct {
			after any
			want  string
		}{
			{"2026/01/02", "after:1767312000"}, {"2026-01-02", "after:1767312000"}, {1767312000.0, "after:1767312000"}, {"", ""}, {nil, ""},
		} {
			fake.run(t, map[string]any{"resource": resource, "operation": "getAll", "filters": map[string]any{"receivedAfter": test.after}}, workflow.Item{}, nil)
			query, _ := url.ParseQuery(fake.requests[len(fake.requests)-1].query)
			if got := query.Get("q"); got != test.want {
				t.Errorf("%s, received after %v: searched for %q, want %q", resource, test.after, got, test.want)
			}
		}
		asked := len(fake.requests)
		for _, key := range []string{"receivedAfter", "receivedBefore"} {
			_, err := fake.try(map[string]any{"resource": resource, "operation": "getAll", "filters": map[string]any{key: "yesterday"}}, workflow.Item{}, nil)
			if err == nil || !strings.Contains(err.Error(), `"yesterday" is not a date`) || len(fake.requests) != asked {
				t.Errorf("%s, %s: error %v after %d calls, want it refused before any", resource, key, err, len(fake.requests)-asked)
			}
		}
	}
}

// The form shows an imported list of label IDs as text and stores text once it
// is edited. An ID in it stays one: Gmail's search knows labels by name only.
func TestGmailLabelIDsStayIDsInText(t *testing.T) {
	for _, test := range []struct {
		filters map[string]any
		ids     []string
		q       string
	}{
		{map[string]any{"labelIds": []any{"INBOX", "Label_123"}}, []string{"INBOX", "Label_123"}, ""},
		{map[string]any{"labelIds": "INBOX,Label_123"}, []string{"INBOX", "Label_123"}, ""},
		{map[string]any{"labelIds": "Label_123, Paid Invoices ,CATEGORY_PROMOTIONS,"}, []string{"Label_123", "CATEGORY_PROMOTIONS"}, "label:Paid-Invoices"},
		{map[string]any{"labelIds": "Inbox, Label_copy, Sent"}, nil, "label:Inbox label:Label_copy label:Sent"},
	} {
		parameters := map[string]any{"filters": test.filters}
		listed := newFakeGmail(t, map[string]string{"GET /users/me/messages": `{"messages":[]}`})
		listed.run(t, map[string]any{"operation": "getAll", "filters": test.filters}, workflow.Item{JSON: map[string]any{}}, nil)
		polled := newFakeGmail(t, map[string]string{"GET /users/me/messages": `{"messages":[]}`, "GET /users/me/profile": `{}`})
		if _, _, err := nodes.NewGmailPoller(allowing(polled.server)).Poll(context.Background(), gmailTriggerClaim(polled, parameters)); err != nil {
			t.Fatal(err)
		}
		for name, fake := range map[string]*fakeGmail{"Get many": listed, "the trigger": polled} {
			query, err := url.ParseQuery(fake.last(t, "GET", "/users/me/messages").query)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(query["labelIds"], test.ids) || query.Get("q") != test.q {
				t.Errorf("%s with %v asked for labels %q and searched %q, want %q and %q", name, test.filters, query["labelIds"], query.Get("q"), test.ids, test.q)
			}
		}
	}
}

func TestGmailSearchesForASenderOfSeveralWords(t *testing.T) {
	for sender, want := range map[string]string{
		"ada@example.com": "from:ada@example.com", "Ada Lovelace": "from:(Ada Lovelace)", "{ada bob}": "from:{ada bob}",
		"ada has:attachment": "from:(ada has:attachment)",
	} {
		fake := newFakeGmail(t, map[string]string{"GET /users/me/messages": `{}`})
		fake.run(t, map[string]any{"operation": "getAll", "filters": map[string]any{"sender": sender}}, workflow.Item{}, nil)
		query, _ := url.ParseQuery(fake.requests[0].query)
		if got := query.Get("q"); got != want {
			t.Errorf("sender %q: searched for %q, want %q", sender, got, want)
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
		"POST /users/me/drafts": `{"id":"d1","message":{"id":"m9","threadId":"t9"}}`,
		"GET /users/me/threads/t9": `{"id":"t9","messages":[
		  {"id":"m1","payload":{"headers":[{"name":"Message-ID","value":"<one@example.com>"}]}},
		  {"id":"m2","payload":{"headers":[{"name":"Message-Id","value":"<two@example.com>"},{"name":"References","value":"<zero@example.com>\r\n <one@example.com>"}]}},
		  {"id":"m3","labelIds":["DRAFT"],"payload":{"headers":[{"name":"Message-ID","value":"<draft@example.com>"}]}}]}`,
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
	// Gmail files a draft in a thread when it also names the mail it answers.
	if raw := decodedRaw(t, message); !strings.Contains(raw, "\r\nIn-Reply-To: <two@example.com>\r\n") ||
		!strings.Contains(raw, "\r\nReferences: <zero@example.com> <one@example.com> <two@example.com>\r\n") {
		t.Errorf("the draft does not answer the last mail of its thread:\n%s", raw)
	}
	fake.run(t, map[string]any{"resource": "draft", "operation": "create", "subject": "Draft", "message": "to nobody yet"}, item, nil)
	message, _ = fake.last(t, http.MethodPost, "/users/me/drafts").body["message"].(map[string]any)
	if raw := decodedRaw(t, message); strings.Contains(raw, "To:") {
		t.Errorf("a draft without a recipient has an empty To:\n%s", raw)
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

// The text of a mail that has only HTML is what its reader sees.
func TestGmailTextOfAnHTMLMailHasNoStyleSheet(t *testing.T) {
	page := `<html><head><title>News</title><style>p{color:red}</style></head><body><!-- [if mso]><p>old</p><![endif]-->` +
		`<STYLE type="text/css">.a > .b{x:y}</STYLE ><header>Hi&nbsp;Ada</header><script>track("x")</script><p>Three &amp; four</p></body></html>`
	fake := newFakeGmail(t, map[string]string{"GET /users/me/messages/m1": `{"id":"m1","payload":{"mimeType":"text/html","body":{"data":"` +
		base64.RawURLEncoding.EncodeToString([]byte(page)) + `"}}}`})
	got := fake.run(t, map[string]any{"operation": "get", "messageId": "m1"}, workflow.Item{}, nil)[0][0].JSON
	if got["text"] != "Hi Ada Three & four" || got["html"] != page {
		t.Errorf("text = %q, want what the mail shows", got["text"])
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

// Gmail hands long headers of the message being answered back folded. A
// reply reads them as one line each instead of refusing the line break as a
// header injection; the References chain stays whole.
func TestGmailReplyUnfoldsTheOriginalsHeaders(t *testing.T) {
	fake := newFakeGmail(t, map[string]string{
		"GET /users/me/messages/m1": `{"id":"m1","threadId":"t1","payload":{"headers":[
		  {"name":"From","value":"Alice <alice@example.com>"},
		  {"name":"To","value":"me@example.com,\r\n bob@example.com,\r\n\tcarol@example.com"},
		  {"name":"Subject","value":"A subject long enough\r\n to be folded"},
		  {"name":"Message-ID","value":"\r\n <orig@example.com>"},
		  {"name":"References","value":"<first@example.com>\r\n <second@example.com>\r\n  <third@example.com>"}]}}`,
		"GET /users/me/profile":        `{"emailAddress":"me@example.com"}`,
		"POST /users/me/messages/send": `{"id":"r1","threadId":"t1"}`,
	})
	fake.run(t, map[string]any{"operation": "reply", "messageId": "m1", "message": "ok"}, workflow.Item{JSON: map[string]any{}}, nil)
	raw := decodedRaw(t, fake.last(t, http.MethodPost, "/users/me/messages/send").body)
	head, _, _ := strings.Cut(raw, "\r\n\r\n")
	for _, line := range strings.Split(head, "\r\n") {
		if strings.ContainsAny(line, "\r\n") || strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			t.Errorf("header block has a folded or broken line %q:\n%s", line, head)
		}
	}
	for _, want := range []string{
		"Subject: Re: A subject long enough to be folded\r\n",
		"In-Reply-To: <orig@example.com>\r\n",
		"References: <first@example.com> <second@example.com> <third@example.com> <orig@example.com>\r\n",
	} {
		if !strings.Contains(head, want) {
			t.Errorf("reply lacks %q:\n%s", want, head)
		}
	}
	toLine := ""
	for _, line := range strings.Split(head, "\r\n") {
		if strings.HasPrefix(line, "To: ") {
			toLine = line
		}
	}
	for _, want := range []string{"alice@example.com", "bob@example.com", "carol@example.com"} {
		if !strings.Contains(toLine, want) {
			t.Errorf("To %q lacks %s", toLine, want)
		}
	}
	if strings.Contains(toLine, "me@example.com,") || strings.Contains(toLine, "<me@example.com>") {
		t.Errorf("To %q names this mailbox", toLine)
	}
}

// Non-ASCII subjects, display names and file names are encoded the way mail
// clients decode them, and a file name cannot start a header of its own.
func TestGmailEncodesNonASCIIHeadersAndAttachmentNames(t *testing.T) {
	fake := newFakeGmail(t, map[string]string{
		"GET /users/me/profile":        `{"emailAddress":"me@example.com"}`,
		"POST /users/me/messages/send": `{"id":"sent-1"}`,
	})
	store := binaryStore(t)
	accented, err := store.Put(`résumé "v2".pdf`, "application/pdf; charset=binary", strings.NewReader("%PDF"))
	if err != nil {
		t.Fatal(err)
	}
	hostile, err := store.Put("evil\r\nBcc: outsider@example.com\r\n.txt", "text/plain\r\nBcc: outsider@example.com", strings.NewReader("x"))
	if err != nil {
		t.Fatal(err)
	}
	item := workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"cv": accented, "bad": hostile}}
	fake.run(t, map[string]any{
		"operation": "send", "to": "José Ñúñez <jose@example.com>, plain@example.com", "subject": "Résumé ✓ für dich",
		"message": "Hallo", "options": map[string]any{
			"senderName":    "Dévi",
			"attachmentsUi": map[string]any{"attachmentsBinary": []any{map[string]any{"property": "cv, bad"}}},
		},
	}, item, store)
	raw := decodedRaw(t, fake.last(t, http.MethodPost, "/users/me/messages/send").body)

	message, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("the raw message does not parse: %v\n%s", err, raw)
	}
	if bcc := message.Header.Get("Bcc"); bcc != "" {
		t.Fatalf("a file name or type wrote a Bcc header %q:\n%s", bcc, raw)
	}
	for name, value := range message.Header {
		for _, entry := range value {
			for _, character := range entry {
				if character > 0x7e {
					t.Errorf("header %s carries a raw non-ASCII value %q", name, entry)
					break
				}
			}
		}
	}
	decoder := new(mime.WordDecoder)
	if subject, err := decoder.DecodeHeader(message.Header.Get("Subject")); err != nil || subject != "Résumé ✓ für dich" {
		t.Errorf("Subject decodes to %q (%v)", subject, err)
	}
	to, err := message.Header.AddressList("To")
	if err != nil || len(to) != 2 || to[0].Name != "José Ñúñez" || to[0].Address != "jose@example.com" || to[1].Address != "plain@example.com" {
		t.Errorf("To = %#v (%v)", to, err)
	}
	from, err := message.Header.AddressList("From")
	if err != nil || len(from) != 1 || from[0].Name != "Dévi" || from[0].Address != "me@example.com" {
		t.Errorf("From = %#v (%v)", from, err)
	}

	_, params, err := mime.ParseMediaType(message.Header.Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	reader := multipart.NewReader(message.Body, params["boundary"])
	var names, types []string
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("multipart: %v", err)
		}
		if part.FileName() != "" {
			names = append(names, part.FileName())
			mediaType, _, _ := mime.ParseMediaType(part.Header.Get("Content-Type"))
			types = append(types, mediaType)
		}
	}
	if len(names) != 2 || names[0] != `résumé "v2".pdf` || names[1] != "evil\r\nBcc: outsider@example.com\r\n.txt" {
		t.Errorf("attachment names decode to %q", names)
	}
	if len(types) != 2 || types[0] != "application/pdf" || types[1] != "application/octet-stream" {
		t.Errorf("attachment types = %q, want the parsed type and octet-stream for a malformed one", types)
	}
}

// Each attachment is read into memory and encoded twice more, so what one
// message attaches in all is bounded, and nothing is sent past it.
func TestGmailRefusesAttachmentsPastGmailsTotal(t *testing.T) {
	fake := newFakeGmail(t, map[string]string{})
	backing, err := binary.NewFileStore(t.TempDir(), 16<<20)
	if err != nil {
		t.Fatal(err)
	}
	store := binary.For(backing, "tenant-a", "exec-1")
	binaries := map[string]workflow.BinaryRef{}
	chunk := strings.Repeat("a", 9<<20)
	for _, name := range []string{"one", "two", "three"} {
		reference, err := store.Put(name+".bin", "application/octet-stream", strings.NewReader(chunk))
		if err != nil {
			t.Fatal(err)
		}
		binaries[name] = reference
	}
	_, err = fake.try(map[string]any{
		"operation": "send", "to": "ops@example.com", "subject": "big",
		"options": map[string]any{"attachmentsUi": map[string]any{"attachmentsBinary": []any{map[string]any{"property": "one,two,three"}}}},
	}, workflow.Item{JSON: map[string]any{}, Binary: binaries}, store)
	if err == nil || !strings.Contains(err.Error(), "25 MiB") {
		t.Fatalf("error = %v, want the 25 MiB total named", err)
	}
	if len(fake.requests) != 0 {
		t.Fatalf("Gmail was called: %#v", fake.requests)
	}
}

// An ID of "." or ".." escapes to itself, and a server resolving it would act
// on the collection above the named resource. It is refused before any call.
func TestGmailRefusesADotSegmentAsAnID(t *testing.T) {
	fake := newFakeGmail(t, map[string]string{})
	item := workflow.Item{JSON: map[string]any{}}
	for _, parameters := range []map[string]any{
		{"operation": "delete", "messageId": ".."},
		{"resource": "label", "operation": "delete", "labelId": "."},
		{"resource": "thread", "operation": "trash", "threadId": ".."},
	} {
		if _, err := fake.try(parameters, item, nil); err == nil || !strings.Contains(err.Error(), "not a valid ID") {
			t.Errorf("%v: error = %v", parameters, err)
		}
	}
	if len(fake.requests) != 0 {
		t.Fatalf("Gmail was called: %#v", fake.requests)
	}
}
