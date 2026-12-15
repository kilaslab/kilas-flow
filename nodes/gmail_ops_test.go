package nodes_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// gmailCall is one request the fake Gmail received.
type gmailCall struct {
	Method string
	// Path is the escaped path, so an id with a slash shows as one segment.
	Path  string
	Query url.Values
	// Body is the JSON body re-encoded with sorted keys, "" when there was none.
	Body string
	// Mail is the decoded RFC 822 message of a send or a draft, "" otherwise.
	Mail string
}

// gmailFake answers every request with what its handler returns and keeps
// every call. A handler that returns an empty body answers {}.
type gmailFake struct {
	server *httptest.Server
	mu     sync.Mutex
	calls  []gmailCall
}

func newGmailFake(t *testing.T, handler func(call gmailCall) (int, string)) *gmailFake {
	t.Helper()
	fake := &gmailFake{}
	fake.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		call := gmailCall{Method: r.Method, Path: r.URL.EscapedPath(), Query: r.URL.Query()}
		if len(strings.TrimSpace(string(raw))) > 0 {
			var decoded map[string]any
			if err := json.Unmarshal(raw, &decoded); err != nil {
				t.Errorf("%s %s: body is not JSON: %s", r.Method, call.Path, raw)
			}
			canonical, _ := json.Marshal(decoded)
			call.Body = string(canonical)
			encoded, _ := decoded["raw"].(string)
			if message, ok := decoded["message"].(map[string]any); ok {
				encoded, _ = message["raw"].(string)
			}
			if encoded != "" {
				mail, err := base64.RawURLEncoding.DecodeString(encoded)
				if err != nil {
					t.Errorf("raw is not base64url: %v", err)
				}
				call.Mail = string(mail)
			}
		}
		fake.mu.Lock()
		fake.calls = append(fake.calls, call)
		fake.mu.Unlock()
		status, body := http.StatusOK, ""
		if handler != nil {
			status, body = handler(call)
		}
		if body == "" {
			body = "{}"
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(fake.server.Close)
	t.Cleanup(nodes.SetGoogleAPIRootsForTest("", fake.server.URL+"/gmail/v1"))
	return fake
}

func (fake *gmailFake) recorded() []gmailCall {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return append([]gmailCall(nil), fake.calls...)
}

// only returns the one call made, failing when there were more or none.
func (fake *gmailFake) only(t *testing.T) gmailCall {
	t.Helper()
	calls := fake.recorded()
	if len(calls) != 1 {
		t.Fatalf("Gmail received %d calls, want 1: %+v", len(calls), calls)
	}
	return calls[0]
}

func (fake *gmailFake) run(parameters map[string]any, items ...workflow.Item) ([]workflow.Item, error) {
	executor := nodes.NewGmailExecutor(allowing(fake.server))
	ir := workflow.IRNode{
		ID: "gmail", Name: "Gmail", Type: nodes.GmailNodeType, TypeVersion: workflow.V(1),
		Parameters: parameters, Credentials: map[string]string{nodes.GmailCredentialType: "cred"},
	}
	if len(items) == 0 {
		items = []workflow.Item{{JSON: map[string]any{}}}
	}
	output, err := executor.Execute(context.Background(), ir, workflow.NodeInput{"main": items}, secretRequest(fake.server, nodes.GmailCredentialType))
	if err != nil {
		return nil, err
	}
	return output[0], nil
}

const gmailPrefix = "/gmail/v1/users/me"

// --- Messages -------------------------------------------------------------------

func TestGmailMessageLabelChangesPostTheModifyBody(t *testing.T) {
	for name, testCase := range map[string]struct {
		parameters map[string]any
		body       string
	}{
		"markAsRead":   {map[string]any{"operation": "markAsRead"}, `{"removeLabelIds":["UNREAD"]}`},
		"markAsUnread": {map[string]any{"operation": "markAsUnread"}, `{"addLabelIds":["UNREAD"]}`},
		"addLabels as text": {
			map[string]any{"operation": "addLabels", "labelIds": "Label_1, INBOX"}, `{"addLabelIds":["Label_1","INBOX"]}`,
		},
		"addLabels as a list": {
			map[string]any{"operation": "addLabels", "labelIds": []any{"Label_1", "STARRED"}}, `{"addLabelIds":["Label_1","STARRED"]}`,
		},
		"removeLabels": {
			map[string]any{"resource": "message", "operation": "removeLabels", "labelIds": "INBOX"}, `{"removeLabelIds":["INBOX"]}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			fake := newGmailFake(t, func(gmailCall) (int, string) {
				return http.StatusOK, `{"id":"m1","threadId":"t1","labelIds":["INBOX"]}`
			})
			testCase.parameters["messageId"] = "m1"
			output, err := fake.run(testCase.parameters)
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			call := fake.only(t)
			if call.Method != http.MethodPost || call.Path != gmailPrefix+"/messages/m1/modify" {
				t.Errorf("request = %s %s, want POST %s/messages/m1/modify", call.Method, call.Path, gmailPrefix)
			}
			if call.Body != testCase.body {
				t.Errorf("body = %s, want %s", call.Body, testCase.body)
			}
			if len(output) != 1 || output[0].JSON["id"] != "m1" {
				t.Errorf("output = %#v, want Gmail's answer", output)
			}
		})
	}
}

// A step after a trigger marks the message it was handed.
func TestGmailMarkAsReadFallsBackToTheIncomingMessage(t *testing.T) {
	fake := newGmailFake(t, nil)
	if _, err := fake.run(map[string]any{"operation": "markAsRead"}, workflow.Item{JSON: map[string]any{"id": "from-trigger"}}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if call := fake.only(t); call.Path != gmailPrefix+"/messages/from-trigger/modify" {
		t.Errorf("path = %s, want the incoming item's message", call.Path)
	}
}

func TestGmailAddLabelsNeedsALabel(t *testing.T) {
	fake := newGmailFake(t, nil)
	_, err := fake.run(map[string]any{"operation": "addLabels", "messageId": "m1", "labelIds": " , "})
	if err == nil || !strings.Contains(err.Error(), "labelIds") {
		t.Fatalf("error = %v, want labelIds named", err)
	}
	if calls := fake.recorded(); len(calls) != 0 {
		t.Fatalf("Gmail was called: %+v", calls)
	}
}

// Delete is permanent, so it never takes the id of whatever item came in.
func TestGmailMessageDeleteTakesOnlyTheIDOnTheNode(t *testing.T) {
	fake := newGmailFake(t, nil)
	output, err := fake.run(map[string]any{"operation": "delete", "messageId": "m 1/x"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	call := fake.only(t)
	if call.Method != http.MethodDelete || call.Path != gmailPrefix+"/messages/m%201%2Fx" || call.Body != "" {
		t.Errorf("request = %s %s %s, want DELETE of the one escaped id", call.Method, call.Path, call.Body)
	}
	if output[0].JSON["success"] != true || output[0].JSON["id"] != "m 1/x" {
		t.Errorf("output = %#v", output[0].JSON)
	}

	fake = newGmailFake(t, nil)
	_, err = fake.run(map[string]any{"operation": "delete"}, workflow.Item{JSON: map[string]any{"id": "m2"}})
	if err == nil || !strings.Contains(err.Error(), "messageId is required") {
		t.Fatalf("error = %v, want messageId required", err)
	}
	if calls := fake.recorded(); len(calls) != 0 {
		t.Fatalf("Gmail was called: %+v", calls)
	}
}

func TestGmailDeleteForbiddenNamesTheScopeItNeeds(t *testing.T) {
	for _, parameters := range []map[string]any{
		{"operation": "delete", "messageId": "m1"},
		{"resource": "thread", "operation": "delete", "threadId": "t1"},
	} {
		fake := newGmailFake(t, func(gmailCall) (int, string) {
			return http.StatusForbidden, `{"error":{"code":403,"message":"Insufficient Permission"}}`
		})
		_, err := fake.run(parameters)
		if err == nil || !strings.Contains(err.Error(), "google api status 403") ||
			!strings.Contains(err.Error(), "Insufficient Permission") || !strings.Contains(err.Error(), "https://mail.google.com/") {
			t.Errorf("%v: error = %v, want Gmail's 403 and the scope it needs", parameters, err)
		}
	}
}

// replyFake answers a message reply: the original's metadata, the mailbox's
// profile and the send.
func replyFake(t *testing.T, headers string) *gmailFake {
	return newGmailFake(t, func(call gmailCall) (int, string) {
		switch {
		case call.Method == http.MethodGet && call.Path == gmailPrefix+"/messages/m1":
			return http.StatusOK, `{"id":"m1","threadId":"t1","payload":{"headers":` + headers + `}}`
		case call.Path == gmailPrefix+"/profile":
			return http.StatusOK, `{"emailAddress":"Me@Example.com"}`
		case call.Path == gmailPrefix+"/messages/send":
			return http.StatusOK, `{"id":"r1","threadId":"t1","labelIds":["SENT"]}`
		}
		t.Errorf("unexpected %s %s", call.Method, call.Path)
		return http.StatusNotFound, ""
	})
}

func lastSend(t *testing.T, fake *gmailFake) gmailCall {
	t.Helper()
	calls := fake.recorded()
	if len(calls) == 0 || calls[len(calls)-1].Path != gmailPrefix+"/messages/send" {
		t.Fatalf("the last call is not a send: %+v", calls)
	}
	return calls[len(calls)-1]
}

func TestGmailReplyThreadsTheAnswerUnderTheOriginal(t *testing.T) {
	fake := replyFake(t, `[
	  {"name":"From","value":"Alice <alice@example.com>"},
	  {"name":"To","value":"me@example.com, Bob <bob@example.com>"},
	  {"name":"Cc","value":"carol@example.com, me@example.com"},
	  {"name":"Subject","value":"Quarterly numbers"},
	  {"name":"Message-ID","value":"<orig@mail.example.com>"},
	  {"name":"References","value":"<first@mail.example.com>"}
	]`)
	output, err := fake.run(map[string]any{
		"operation": "reply", "messageId": "m1", "message": "<p>Thanks</p>", "emailType": "html", "bcc": "audit@example.com",
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.recorded()
	metadata := calls[0]
	if metadata.Query.Get("format") != "metadata" ||
		strings.Join(metadata.Query["metadataHeaders"], ",") != "Message-ID,References,Subject,From,Reply-To,To,Cc" {
		t.Errorf("original read with %v, want its metadata headers only", metadata.Query)
	}
	send := lastSend(t, fake)
	want := "To: alice@example.com, bob@example.com\r\n" +
		"Cc: carol@example.com\r\n" +
		"Bcc: audit@example.com\r\n" +
		"Subject: Re: Quarterly numbers\r\n" +
		"In-Reply-To: <orig@mail.example.com>\r\n" +
		"References: <first@mail.example.com> <orig@mail.example.com>\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/html; charset=utf-8\r\n\r\n<p>Thanks</p>"
	if send.Mail != want {
		t.Errorf("reply =\n%q\nwant\n%q", send.Mail, want)
	}
	var body map[string]any
	_ = json.Unmarshal([]byte(send.Body), &body)
	if body["threadId"] != "t1" {
		t.Errorf("send body = %s, want threadId t1", send.Body)
	}
	if output[0].JSON["id"] != "r1" {
		t.Errorf("output = %#v", output[0].JSON)
	}
}

func TestGmailReplyDoesNotDoubleTheRePrefix(t *testing.T) {
	for subject, want := range map[string]string{
		"RE: Quarterly":   "Subject: RE: Quarterly\r\n",
		"re:Quarterly":    "Subject: re:Quarterly\r\n",
		"Regarding plans": "Subject: Re: Regarding plans\r\n",
		"":                "Subject: Re:\r\n",
	} {
		fake := replyFake(t, `[{"name":"From","value":"alice@example.com"},{"name":"Subject","value":"`+subject+`"}]`)
		if _, err := fake.run(map[string]any{"operation": "reply", "messageId": "m1", "message": "ok", "replyToSenderOnly": true}); err != nil {
			t.Fatalf("Execute(%q) error = %v", subject, err)
		}
		if mail := lastSend(t, fake).Mail; !strings.Contains(mail, want) {
			t.Errorf("subject %q replied as:\n%s\nwant %q", subject, mail, want)
		}
	}
}

// Sender only answers the Reply-To address when the original has one, and
// needs no profile lookup.
func TestGmailReplyToSenderOnlyUsesReplyTo(t *testing.T) {
	fake := replyFake(t, `[
	  {"name":"From","value":"alice@example.com"},
	  {"name":"Reply-To","value":"support@example.com"},
	  {"name":"To","value":"me@example.com, bob@example.com"},
	  {"name":"Subject","value":"Ticket"}
	]`)
	if _, err := fake.run(map[string]any{"operation": "reply", "messageId": "m1", "message": "ok", "replyToSenderOnly": true}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	for _, call := range fake.recorded() {
		if call.Path == gmailPrefix+"/profile" {
			t.Error("a sender-only reply read the profile")
		}
	}
	mail := lastSend(t, fake).Mail
	if !strings.HasPrefix(mail, "To: support@example.com\r\nSubject: Re: Ticket\r\n") || strings.Contains(mail, "bob@") {
		t.Errorf("reply =\n%s\nwant it addressed to the Reply-To only", mail)
	}
}

// A message the mailbox sent itself: reply all goes to its recipients.
func TestGmailReplyToOwnMessageAddressesItsRecipients(t *testing.T) {
	fake := replyFake(t, `[
	  {"name":"From","value":"Me <me@example.com>"},
	  {"name":"To","value":"bob@example.com"},
	  {"name":"Subject","value":"Plan"}
	]`)
	if _, err := fake.run(map[string]any{"operation": "reply", "messageId": "m1", "message": "follow-up"}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if mail := lastSend(t, fake).Mail; !strings.HasPrefix(mail, "To: bob@example.com\r\n") {
		t.Errorf("reply =\n%s\nwant it addressed to bob only", mail)
	}
}

// The header block is written by hand, so a line break in any header value
// (a copy, a blind copy, or a header of the message being answered) would
// start a header of the sender's choosing. Each is refused before anything
// is sent.
func TestGmailRefusesALineBreakInCopiesAndReplyHeaders(t *testing.T) {
	for name, testCase := range map[string]struct {
		parameters map[string]any
		headers    string
		field      string
	}{
		"send cc":    {map[string]any{"operation": "send", "to": "a@example.com", "cc": "b@example.com\r\nBcc: evil@example.com"}, "", "cc"},
		"send bcc":   {map[string]any{"operation": "send", "to": "a@example.com", "bcc": "b@example.com\nX-Evil: 1"}, "", "bcc"},
		"draft to":   {map[string]any{"resource": "draft", "operation": "create", "to": "a@example.com\nBcc: evil@example.com"}, "", "to"},
		"draft cc":   {map[string]any{"resource": "draft", "operation": "create", "cc": "b@example.com\rBcc: evil@example.com"}, "", "cc"},
		"reply cc":   {map[string]any{"operation": "reply", "messageId": "m1", "cc": "x@example.com\nBcc: evil@example.com"}, `[{"name":"From","value":"alice@example.com"}]`, "cc"},
		"reply bcc":  {map[string]any{"operation": "reply", "messageId": "m1", "bcc": "x@example.com\nBcc: evil@example.com", "replyToSenderOnly": true}, `[{"name":"From","value":"alice@example.com"}]`, "bcc"},
		"message-id": {map[string]any{"operation": "reply", "messageId": "m1", "replyToSenderOnly": true}, `[{"name":"From","value":"alice@example.com"},{"name":"Message-ID","value":"<a@x>\r\nBcc: evil@example.com"}]`, "In-Reply-To"},
		"subject":    {map[string]any{"operation": "reply", "messageId": "m1", "replyToSenderOnly": true}, `[{"name":"From","value":"alice@example.com"},{"name":"Subject","value":"Hi\nBcc: evil@example.com"}]`, "subject"},
	} {
		t.Run(name, func(t *testing.T) {
			headers := testCase.headers
			if headers == "" {
				headers = "[]"
			}
			fake := replyFake(t, headers)
			testCase.parameters["message"] = "body"
			_, err := fake.run(testCase.parameters)
			if err == nil || !strings.Contains(err.Error(), testCase.field+" contains a line break") {
				t.Fatalf("error = %v, want a refusal naming %s", err, testCase.field)
			}
			for _, call := range fake.recorded() {
				if call.Method == http.MethodPost {
					t.Errorf("Gmail received %s %s after the refusal", call.Method, call.Path)
				}
			}
		})
	}
}

func TestGmailSendCarriesCopies(t *testing.T) {
	fake := newGmailFake(t, func(gmailCall) (int, string) { return http.StatusOK, `{"id":"s1"}` })
	if _, err := fake.run(map[string]any{
		"operation": "send", "to": "a@example.com", "cc": "b@example.com", "bcc": []any{"c@example.com", "d@example.com"},
		"subject": "Hi", "message": "body",
	}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	want := "To: a@example.com\r\nCc: b@example.com\r\nBcc: c@example.com, d@example.com\r\nSubject: Hi\r\n" +
		"MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nbody"
	if mail := fake.only(t).Mail; mail != want {
		t.Errorf("sent =\n%q\nwant\n%q", mail, want)
	}
}

// A message list without a limit lists fifty, as it always did; a limit or
// Return All reads page by page.
func TestGmailMessageGetAllHonoursLimitAndReturnAll(t *testing.T) {
	pages := func(call gmailCall) (int, string) {
		if call.Path == gmailPrefix+"/messages" {
			if call.Query.Get("pageToken") == "" {
				return http.StatusOK, `{"messages":[{"id":"a"},{"id":"b"}],"nextPageToken":"p2"}`
			}
			return http.StatusOK, `{"messages":[{"id":"c"}]}`
		}
		id := strings.TrimPrefix(call.Path, gmailPrefix+"/messages/")
		return http.StatusOK, `{"id":"` + id + `","snippet":"` + id + `"}`
	}
	listCalls := func(fake *gmailFake) []gmailCall {
		var listed []gmailCall
		for _, call := range fake.recorded() {
			if call.Path == gmailPrefix+"/messages" {
				listed = append(listed, call)
			}
		}
		return listed
	}

	fake := newGmailFake(t, pages)
	output, err := fake.run(map[string]any{"operation": "getAll", "q": "from:x"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	listed := listCalls(fake)
	if listed[0].Query.Encode() != "maxResults=50&q=from%3Ax" || len(output) != 3 {
		t.Errorf("default list = %v, %d items; want maxResults 50 and every page under it", listed[0].Query, len(output))
	}

	fake = newGmailFake(t, pages)
	output, err = fake.run(map[string]any{"operation": "getAll", "limit": 2.0})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if listed := listCalls(fake); len(listed) != 1 || listed[0].Query.Get("maxResults") != "2" || len(output) != 2 {
		t.Errorf("limit 2: %d list calls %v, %d items", len(listed), listed, len(output))
	}

	fake = newGmailFake(t, pages)
	output, err = fake.run(map[string]any{"operation": "getAll", "returnAll": true, "limit": 1.0})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	listed = listCalls(fake)
	if len(listed) != 2 || listed[0].Query.Get("maxResults") != "500" || listed[1].Query.Get("pageToken") != "p2" || len(output) != 3 {
		t.Errorf("return all: %v, %d items; want both pages of 500", listed, len(output))
	}
}

// --- Drafts -----------------------------------------------------------------------

func TestGmailDraftCreatePostsTheMessageInItsThread(t *testing.T) {
	fake := newGmailFake(t, func(call gmailCall) (int, string) {
		if call.Method == http.MethodGet {
			return http.StatusOK, `{"id":"t9","messages":[
			  {"id":"m8","labelIds":["INBOX"],"payload":{"headers":[{"name":"Subject","value":"Offer"},
			    {"name":"Message-ID","value":"<eight@x>"}]}}]}`
		}
		return http.StatusOK, `{"id":"d1","message":{"id":"m9","threadId":"t9","labelIds":["DRAFT"]}}`
	})
	output, err := fake.run(map[string]any{
		"resource": "draft", "operation": "create", "to": "a@example.com", "cc": "b@example.com", "bcc": "c@example.com",
		"subject": "Proposal", "message": "<b>draft</b>", "emailType": "html", "draftThreadId": "t9",
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.recorded()
	if len(calls) != 2 {
		t.Fatalf("calls = %+v, want the thread read and the draft", calls)
	}
	call := calls[1]
	if call.Method != http.MethodPost || call.Path != gmailPrefix+"/drafts" {
		t.Errorf("request = %s %s, want POST drafts", call.Method, call.Path)
	}
	var body struct {
		Message map[string]any `json:"message"`
	}
	_ = json.Unmarshal([]byte(call.Body), &body)
	if len(body.Message) != 2 || body.Message["threadId"] != "t9" {
		t.Errorf("body = %s, want message.raw and message.threadId only", call.Body)
	}
	want := "To: a@example.com\r\nCc: b@example.com\r\nBcc: c@example.com\r\nSubject: Proposal\r\n" +
		"In-Reply-To: <eight@x>\r\nReferences: <eight@x>\r\n" +
		"MIME-Version: 1.0\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<b>draft</b>"
	if call.Mail != want {
		t.Errorf("draft =\n%q\nwant\n%q", call.Mail, want)
	}
	if output[0].JSON["id"] != "d1" {
		t.Errorf("output = %#v", output[0].JSON)
	}
}

// A draft may have no recipient yet, and sits in no thread unless named.
func TestGmailDraftCreateWithoutRecipientOrThread(t *testing.T) {
	fake := newGmailFake(t, nil)
	if _, err := fake.run(map[string]any{"resource": "draft", "operation": "create", "subject": "Notes", "message": "todo"}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	call := fake.only(t)
	if strings.Contains(call.Body, "threadId") {
		t.Errorf("body = %s, want no threadId", call.Body)
	}
	if call.Mail != "Subject: Notes\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\ntodo" {
		t.Errorf("draft = %q", call.Mail)
	}
}

func TestGmailDraftGetSimplifiesUnderTheDraftID(t *testing.T) {
	body := base64.RawURLEncoding.EncodeToString([]byte("hello draft"))
	fake := newGmailFake(t, func(gmailCall) (int, string) {
		return http.StatusOK, `{"id":"d1","message":{"id":"m1","threadId":"t1","payload":{"mimeType":"text/plain",
		  "headers":[{"name":"Subject","value":"Plan"}],"body":{"data":"` + body + `"}}}}`
	})
	output, err := fake.run(map[string]any{"resource": "draft", "operation": "get", "draftId": "d1"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	call := fake.only(t)
	if call.Method != http.MethodGet || call.Path != gmailPrefix+"/drafts/d1" || call.Query.Get("format") != "full" {
		t.Errorf("request = %s %s?%s", call.Method, call.Path, call.Query.Encode())
	}
	got := output[0].JSON
	if got["id"] != "d1" || got["messageId"] != "m1" || got["text"] != "hello draft" || got["subject"] != "Plan" {
		t.Errorf("draft = %#v, want the simplified message under the draft's id", got)
	}

	fake = newGmailFake(t, func(gmailCall) (int, string) { return http.StatusOK, `{"id":"d1","message":{"id":"m1"}}` })
	output, err = fake.run(map[string]any{"resource": "draft", "operation": "get", "draftId": "d1", "simple": false})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if message, _ := output[0].JSON["message"].(map[string]any); message["id"] != "m1" {
		t.Errorf("raw draft = %#v, want Gmail's answer", output[0].JSON)
	}
}

func TestGmailDraftGetAllPagesToTheLimit(t *testing.T) {
	handler := func(call gmailCall) (int, string) {
		if call.Path == gmailPrefix+"/drafts" {
			if call.Query.Get("pageToken") == "" {
				return http.StatusOK, `{"drafts":[{"id":"d1"},{"id":"d2"}],"nextPageToken":"next"}`
			}
			return http.StatusOK, `{"drafts":[{"id":"d3"},{"id":"d4"}]}`
		}
		id := strings.TrimPrefix(call.Path, gmailPrefix+"/drafts/")
		return http.StatusOK, `{"id":"` + id + `","message":{"id":"m-` + id + `"}}`
	}
	fake := newGmailFake(t, handler)
	output, err := fake.run(map[string]any{"resource": "draft", "operation": "getAll", "limit": 3.0})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	var lists []string
	for _, call := range fake.recorded() {
		if call.Path == gmailPrefix+"/drafts" {
			lists = append(lists, call.Query.Encode())
		}
	}
	if strings.Join(lists, " | ") != "maxResults=3 | maxResults=1&pageToken=next" {
		t.Errorf("list calls = %v, want 3 then the 1 still missing", lists)
	}
	if len(output) != 3 || output[2].JSON["id"] != "d3" || output[2].JSON["messageId"] != "m-d3" {
		t.Errorf("output = %#v, want d1 to d3", output)
	}

	fake = newGmailFake(t, handler)
	output, err = fake.run(map[string]any{"resource": "draft", "operation": "getAll", "returnAll": true})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(output) != 4 {
		t.Errorf("return all = %d items, want 4", len(output))
	}
}

func TestGmailDraftDeleteNeedsItsID(t *testing.T) {
	fake := newGmailFake(t, nil)
	output, err := fake.run(map[string]any{"resource": "draft", "operation": "delete", "draftId": "d1"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if call := fake.only(t); call.Method != http.MethodDelete || call.Path != gmailPrefix+"/drafts/d1" {
		t.Errorf("request = %s %s", call.Method, call.Path)
	}
	if output[0].JSON["success"] != true {
		t.Errorf("output = %#v", output[0].JSON)
	}
	fake = newGmailFake(t, nil)
	if _, err := fake.run(map[string]any{"resource": "draft", "operation": "delete"}, workflow.Item{JSON: map[string]any{"id": "d2"}}); err == nil ||
		!strings.Contains(err.Error(), "draftId is required") {
		t.Fatalf("error = %v, want draftId required", err)
	}
	if calls := fake.recorded(); len(calls) != 0 {
		t.Fatalf("Gmail was called: %+v", calls)
	}
}

// --- Labels ---------------------------------------------------------------------

func TestGmailLabelCreateSendsNameAndVisibility(t *testing.T) {
	fake := newGmailFake(t, func(gmailCall) (int, string) { return http.StatusOK, `{"id":"Label_7","name":"Invoices"}` })
	output, err := fake.run(map[string]any{
		"resource": "label", "operation": "create", "name": " Invoices ",
		"labelListVisibility": "labelShowIfUnread", "messageListVisibility": "hide",
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	call := fake.only(t)
	if call.Method != http.MethodPost || call.Path != gmailPrefix+"/labels" ||
		call.Body != `{"labelListVisibility":"labelShowIfUnread","messageListVisibility":"hide","name":"Invoices"}` {
		t.Errorf("request = %s %s %s", call.Method, call.Path, call.Body)
	}
	if output[0].JSON["id"] != "Label_7" {
		t.Errorf("output = %#v", output[0].JSON)
	}

	fake = newGmailFake(t, nil)
	if _, err := fake.run(map[string]any{"resource": "label", "operation": "create", "name": "X"}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if body := fake.only(t).Body; body != `{"name":"X"}` {
		t.Errorf("body = %s, want the name alone when no visibility is set", body)
	}

	fake = newGmailFake(t, nil)
	for _, parameters := range []map[string]any{
		{"resource": "label", "operation": "create", "name": ""},
		{"resource": "label", "operation": "create", "name": "X", "messageListVisibility": "sometimes"},
	} {
		if _, err := fake.run(parameters); err == nil {
			t.Errorf("%v ran", parameters)
		}
	}
	if calls := fake.recorded(); len(calls) != 0 {
		t.Fatalf("Gmail was called: %+v", calls)
	}
}

func TestGmailLabelGetAndDelete(t *testing.T) {
	fake := newGmailFake(t, func(call gmailCall) (int, string) {
		if call.Method == http.MethodGet {
			return http.StatusOK, `{"id":"Label_1","name":"Work","messagesTotal":4}`
		}
		return http.StatusNoContent, ""
	})
	output, err := fake.run(map[string]any{"resource": "label", "operation": "get", "labelId": "Label_1"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if output[0].JSON["name"] != "Work" {
		t.Errorf("label = %#v", output[0].JSON)
	}
	if _, err := fake.run(map[string]any{"resource": "label", "operation": "delete", "labelId": "Label_1"}); err != nil {
		t.Fatalf("delete error = %v", err)
	}
	calls := fake.recorded()
	if calls[0].Method != http.MethodGet || calls[0].Path != gmailPrefix+"/labels/Label_1" ||
		calls[1].Method != http.MethodDelete || calls[1].Path != gmailPrefix+"/labels/Label_1" {
		t.Errorf("calls = %+v", calls)
	}
}

func TestGmailLabelGetAllAppliesTheLimit(t *testing.T) {
	fake := newGmailFake(t, func(gmailCall) (int, string) {
		return http.StatusOK, `{"labels":[{"id":"INBOX"},{"id":"SENT"},{"id":"Label_1"}]}`
	})
	output, err := fake.run(map[string]any{"resource": "label", "operation": "getAll", "limit": 2.0})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(output) != 2 || output[1].JSON["id"] != "SENT" {
		t.Errorf("limit 2 = %#v", output)
	}
	output, err = fake.run(map[string]any{"resource": "label", "operation": "getAll", "returnAll": "true", "limit": 1.0})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(output) != 3 {
		t.Errorf("return all = %d labels, want 3", len(output))
	}
	for _, call := range fake.recorded() {
		if call.Path != gmailPrefix+"/labels" || len(call.Query) != 0 {
			t.Errorf("call = %s %s?%s, want the one unpaged list", call.Method, call.Path, call.Query.Encode())
		}
	}
}

// Gmail's own error reaches the run, with its status and message.
func TestGmailSurfacesTheAPIError(t *testing.T) {
	fake := newGmailFake(t, func(gmailCall) (int, string) {
		return http.StatusNotFound, `{"error":{"code":404,"message":"Requested entity was not found."}}`
	})
	_, err := fake.run(map[string]any{"resource": "label", "operation": "get", "labelId": "Label_missing"})
	if err == nil || !strings.Contains(err.Error(), "google api status 404") || !strings.Contains(err.Error(), "Requested entity was not found.") {
		t.Fatalf("error = %v, want Gmail's 404 and its message", err)
	}
	if strings.Contains(err.Error(), "mail.google.com") {
		t.Errorf("a 404 was given the scope hint: %v", err)
	}
}

// --- Threads ----------------------------------------------------------------------

func TestGmailThreadGetAllPassesFiltersAndPages(t *testing.T) {
	fake := newGmailFake(t, func(call gmailCall) (int, string) {
		if call.Query.Get("pageToken") == "" {
			return http.StatusOK, `{"threads":[{"id":"t1","snippet":"one"}],"nextPageToken":"p2"}`
		}
		return http.StatusOK, `{"threads":[{"id":"t2","snippet":"two"}]}`
	})
	after := "2026-01-02T03:04:05Z"
	output, err := fake.run(map[string]any{
		"resource": "thread", "operation": "getAll", "returnAll": true,
		"filters": map[string]any{
			"q": "invoice", "sender": "billing@example.com", "readStatus": "unread",
			"labelIds": []any{"INBOX", "Label_3"}, "includeSpamTrash": true,
			"receivedAfter": after, "receivedBefore": "2026-02-01",
		},
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.recorded()
	if len(calls) != 2 {
		t.Fatalf("calls = %+v, want two pages", calls)
	}
	first := calls[0]
	afterUnix := mustUnix(t, time.RFC3339, after)
	beforeUnix := mustUnix(t, "2006-01-02", "2026-02-01")
	wantQ := "invoice from:billing@example.com is:unread after:" + afterUnix + " before:" + beforeUnix
	if first.Path != gmailPrefix+"/threads" || first.Query.Get("q") != wantQ ||
		strings.Join(first.Query["labelIds"], ",") != "INBOX,Label_3" || first.Query.Get("includeSpamTrash") != "true" ||
		first.Query.Get("maxResults") != "500" {
		t.Errorf("first page = %s?%s, want q %q", first.Path, first.Query.Encode(), wantQ)
	}
	if calls[1].Query.Get("pageToken") != "p2" || calls[1].Query.Get("q") != wantQ {
		t.Errorf("second page = %s", calls[1].Query.Encode())
	}
	if len(output) != 2 || output[1].JSON["id"] != "t2" {
		t.Errorf("output = %#v", output)
	}
}

func mustUnix(t *testing.T, layout, value string) string {
	t.Helper()
	parsed, err := time.Parse(layout, value)
	if err != nil {
		t.Fatal(err)
	}
	return strconv.FormatInt(parsed.Unix(), 10)
}

func TestGmailThreadGetAllRefusesAnUnreadableDate(t *testing.T) {
	fake := newGmailFake(t, nil)
	_, err := fake.run(map[string]any{"resource": "thread", "operation": "getAll", "filters": map[string]any{"receivedAfter": "last tuesday"}})
	if err == nil || !strings.Contains(err.Error(), "receivedAfter") {
		t.Fatalf("error = %v, want receivedAfter named", err)
	}
	if calls := fake.recorded(); len(calls) != 0 {
		t.Fatalf("Gmail was called: %+v", calls)
	}
}

func TestGmailThreadGetReturnsItsMessages(t *testing.T) {
	text := base64.RawURLEncoding.EncodeToString([]byte("first"))
	fake := newGmailFake(t, func(gmailCall) (int, string) {
		return http.StatusOK, `{"id":"t1","historyId":"9","messages":[
		  {"id":"m1","threadId":"t1","payload":{"mimeType":"text/plain","body":{"data":"` + text + `"}}},
		  {"id":"m2","threadId":"t1","snippet":"second"}]}`
	})
	output, err := fake.run(map[string]any{"resource": "thread", "operation": "get", "threadId": "t1"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if call := fake.recorded()[0]; call.Path != gmailPrefix+"/threads/t1" || call.Query.Get("format") != "full" {
		t.Errorf("request = %s?%s", call.Path, call.Query.Encode())
	}
	if len(output) != 2 || output[0].JSON["text"] != "first" || output[1].JSON["text"] != "second" {
		t.Errorf("messages = %#v, want one simplified item each", output)
	}

	output, err = fake.run(map[string]any{"resource": "thread", "operation": "get", "threadId": "t1", "returnOnlyMessages": false})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	messages, _ := output[0].JSON["messages"].([]any)
	if len(output) != 1 || output[0].JSON["historyId"] != "9" || len(messages) != 2 {
		t.Errorf("thread = %#v, want one item holding both messages", output)
	}

	// The thread id falls back to the incoming item's, as a trigger hands it.
	if _, err := fake.run(map[string]any{"resource": "thread", "operation": "get"}, workflow.Item{JSON: map[string]any{"id": "m5", "threadId": "t5"}}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.recorded()
	if last := calls[len(calls)-1]; last.Path != gmailPrefix+"/threads/t5" {
		t.Errorf("path = %s, want the incoming item's thread", last.Path)
	}
}

func TestGmailThreadChangesUseTheThreadCalls(t *testing.T) {
	for name, testCase := range map[string]struct {
		parameters   map[string]any
		method, path string
		body         string
	}{
		"addLabels":    {map[string]any{"operation": "addLabels", "labelIds": "Label_1"}, http.MethodPost, "/threads/t1/modify", `{"addLabelIds":["Label_1"]}`},
		"removeLabels": {map[string]any{"operation": "removeLabels", "labelIds": "INBOX,UNREAD"}, http.MethodPost, "/threads/t1/modify", `{"removeLabelIds":["INBOX","UNREAD"]}`},
		"trash":        {map[string]any{"operation": "trash"}, http.MethodPost, "/threads/t1/trash", ""},
		"untrash":      {map[string]any{"operation": "untrash"}, http.MethodPost, "/threads/t1/untrash", ""},
		"delete":       {map[string]any{"operation": "delete"}, http.MethodDelete, "/threads/t1", ""},
	} {
		t.Run(name, func(t *testing.T) {
			fake := newGmailFake(t, func(gmailCall) (int, string) { return http.StatusOK, `{"id":"t1"}` })
			testCase.parameters["resource"] = "thread"
			testCase.parameters["threadId"] = "t1"
			output, err := fake.run(testCase.parameters)
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			call := fake.only(t)
			if call.Method != testCase.method || call.Path != gmailPrefix+testCase.path || call.Body != testCase.body {
				t.Errorf("request = %s %s %s, want %s %s %s", call.Method, call.Path, call.Body, testCase.method, testCase.path, testCase.body)
			}
			if output[0].JSON["id"] != "t1" {
				t.Errorf("output = %#v", output[0].JSON)
			}
		})
	}
}

func threadReplyFake(t *testing.T) *gmailFake {
	return newGmailFake(t, func(call gmailCall) (int, string) {
		switch call.Path {
		case gmailPrefix + "/threads/t1":
			return http.StatusOK, `{"id":"t1","messages":[
			  {"id":"m1","threadId":"t1","payload":{"headers":[{"name":"From","value":"alice@example.com"},
			    {"name":"Subject","value":"Launch"},{"name":"Message-ID","value":"<one@x>"}]}},
			  {"id":"m2","threadId":"t1","payload":{"headers":[{"name":"From","value":"bob@example.com"},
			    {"name":"Subject","value":"Re: Launch"},{"name":"Message-ID","value":"<two@x>"},{"name":"References","value":"<one@x>"}]}}]}`
		case gmailPrefix + "/messages/send":
			return http.StatusOK, `{"id":"r1","threadId":"t1"}`
		case gmailPrefix + "/profile":
			return http.StatusOK, `{"emailAddress":"me@example.com"}`
		}
		t.Errorf("unexpected %s %s", call.Method, call.Path)
		return http.StatusNotFound, ""
	})
}

func TestGmailThreadReplyAnswersTheLastMessage(t *testing.T) {
	fake := threadReplyFake(t)
	if _, err := fake.run(map[string]any{
		"resource": "thread", "operation": "reply", "threadId": "t1", "message": "Shipped", "replyToSenderOnly": true,
	}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if read := fake.recorded()[0]; read.Query.Get("format") != "metadata" || len(read.Query["metadataHeaders"]) == 0 {
		t.Errorf("thread read with %v, want its metadata", read.Query)
	}
	send := lastSend(t, fake)
	want := "To: bob@example.com\r\nSubject: Re: Launch\r\nIn-Reply-To: <two@x>\r\nReferences: <one@x> <two@x>\r\n"
	if !strings.HasPrefix(send.Mail, want) {
		t.Errorf("reply =\n%s\nwant it to start\n%s", send.Mail, want)
	}
	if !strings.Contains(send.Body, `"threadId":"t1"`) {
		t.Errorf("send body = %s, want threadId t1", send.Body)
	}

	fake = threadReplyFake(t)
	if _, err := fake.run(map[string]any{
		"resource": "thread", "operation": "reply", "threadId": "t1", "replyToMessageId": "m1", "message": "x", "replyToSenderOnly": true,
	}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if mail := lastSend(t, fake).Mail; !strings.HasPrefix(mail, "To: alice@example.com\r\nSubject: Re: Launch\r\nIn-Reply-To: <one@x>\r\nReferences: <one@x>\r\n") {
		t.Errorf("reply to m1 =\n%s", mail)
	}

	fake = threadReplyFake(t)
	_, err := fake.run(map[string]any{"resource": "thread", "operation": "reply", "threadId": "t1", "replyToMessageId": "elsewhere", "message": "x"})
	if err == nil || !strings.Contains(err.Error(), "not in thread") {
		t.Fatalf("error = %v, want the message refused as outside the thread", err)
	}
	for _, call := range fake.recorded() {
		if call.Method == http.MethodPost {
			t.Errorf("Gmail received %s %s", call.Method, call.Path)
		}
	}
}

// --- Configuration ----------------------------------------------------------------

func gmailDefinition(t *testing.T) node.Definition {
	t.Helper()
	definitions := node.NewRegistry()
	if err := nodes.RegisterAll(definitions); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, found := definitions.Get(nodes.GmailNodeType, workflow.V(1))
	if !found {
		t.Fatal("the Gmail node is not registered")
	}
	return definition
}

func TestGmailValidatesItsResourceAndOperation(t *testing.T) {
	definition := gmailDefinition(t)
	for _, parameters := range []map[string]any{
		{},
		{"operation": "getAll"},
		{"operation": "getMany"},
		{"resource": "message", "operation": "send"},
		{"resource": "draft", "operation": "create"},
		{"resource": "label", "operation": "getAll"},
		{"resource": "thread", "operation": "untrash"},
		{"resource": "thread", "operation": map[string]any{"mode": "expression", "value": "{{ $json.op }}"}},
	} {
		if err := definition.Validate(workflow.Node{Parameters: parameters}); err != nil {
			t.Errorf("%v refused: %v", parameters, err)
		}
	}
	for _, parameters := range []map[string]any{
		{"resource": "message", "operation": "sendAndWait"},
		{"resource": "draft", "operation": "send"},
		{"resource": "label", "operation": "trash"},
		{"resource": "calendar", "operation": "get"},
	} {
		if err := definition.Validate(workflow.Node{Parameters: parameters}); err == nil {
			t.Errorf("%v was accepted", parameters)
		}
	}
	if !nodes.GmailSupports("thread", "reply") || nodes.GmailSupports("label", "reply") {
		t.Error("GmailSupports disagrees with the node's operations")
	}
}

// Every property shows for the resource and operation that read it, and a node
// saved before resources existed still shows its fields.
func TestGmailShowsEachFieldWhereItIsRead(t *testing.T) {
	definition := gmailDefinition(t)
	shown := func(key string, parameters map[string]any) bool {
		for _, declared := range definition.Parameters {
			if declared.Key == key {
				return property.VisibleProperty(declared, property.WithDefaults(definition.Parameters, parameters), "1")
			}
		}
		t.Fatalf("no property %q", key)
		return false
	}
	for _, testCase := range []struct {
		key        string
		parameters map[string]any
		want       bool
	}{
		{"messageId", map[string]any{"operation": "get"}, true},
		{"to", map[string]any{"operation": "send"}, true},
		{"emailType", map[string]any{"operation": "send"}, true},
		{"q", map[string]any{"operation": "getAll"}, true},
		{"draftId", map[string]any{"resource": "draft", "operation": "get"}, true},
		{"messageId", map[string]any{"resource": "draft", "operation": "get"}, false},
		{"threadId", map[string]any{"resource": "thread", "operation": "trash"}, true},
		{"threadId", map[string]any{"resource": "thread", "operation": "getAll"}, false},
		{"labelIds", map[string]any{"resource": "thread", "operation": "addLabels"}, true},
		{"name", map[string]any{"resource": "label", "operation": "create"}, true},
		{"subject", map[string]any{"resource": "label", "operation": "create"}, false},
		{"limit", map[string]any{"resource": "label", "operation": "getAll"}, true},
		{"limit", map[string]any{"resource": "label", "operation": "getAll", "returnAll": true}, false},
		{"replyToMessageId", map[string]any{"resource": "thread", "operation": "reply"}, true},
		{"draftThreadId", map[string]any{"resource": "draft", "operation": "create"}, true},
	} {
		if got := shown(testCase.key, testCase.parameters); got != testCase.want {
			t.Errorf("%s shown for %v = %v, want %v", testCase.key, testCase.parameters, got, testCase.want)
		}
	}
}

// An operation the node does not run fails the run by name, before any call.
func TestGmailRefusesAnUnknownOperationAtRunTime(t *testing.T) {
	fake := newGmailFake(t, nil)
	_, err := fake.run(map[string]any{"resource": "label", "operation": "trash", "labelId": "x"})
	if err == nil || !strings.Contains(err.Error(), `"trash"`) {
		t.Fatalf("error = %v, want the operation named", err)
	}
	if calls := fake.recorded(); len(calls) != 0 {
		t.Fatalf("Gmail was called: %+v", calls)
	}
}
