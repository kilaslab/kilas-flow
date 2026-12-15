package nodes_test

import (
	"mime"
	"net/http"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// replyAllHeaders is a message from alice, answered at a support address,
// sent to the mailbox and bob with carol copied.
const replyAllHeaders = `[
  {"name":"From","value":"Alice <alice@example.com>"},
  {"name":"Reply-To","value":"support@example.com"},
  {"name":"To","value":"me@example.com, bob@example.com"},
  {"name":"Cc","value":"carol@example.com"},
  {"name":"Subject","value":"Ticket"}
]`

// A native reply all answers Reply-To and keeps the original's CC copied, as
// a mail client does.
func TestGmailReplyAllCopiesCcAndAnswersReplyToByDefault(t *testing.T) {
	fake := replyFake(t, replyAllHeaders)
	if _, err := fake.run(map[string]any{"operation": "reply", "messageId": "m1", "message": "ok"}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if mail := lastSend(t, fake).Mail; !strings.HasPrefix(mail, "To: support@example.com, bob@example.com\r\nCc: carol@example.com\r\n") {
		t.Errorf("reply =\n%s\nwant Reply-To and bob on To, carol on Cc", mail)
	}
}

// Turned off, as an import from n8n's 2.0 or 2.1 turns them, the reply goes to
// From and the original's To only, which is who n8n's reply addresses.
func TestGmailReplyOptionsCanLeaveCcAndReplyToOut(t *testing.T) {
	fake := replyFake(t, replyAllHeaders)
	if _, err := fake.run(map[string]any{
		"operation": "reply", "messageId": "m1", "message": "ok", "replyCopyCc": false, "replyUseReplyTo": false,
	}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	mail := lastSend(t, fake).Mail
	if !strings.HasPrefix(mail, "To: alice@example.com, bob@example.com\r\nSubject: Re: Ticket\r\n") || strings.Contains(mail, "carol@") {
		t.Errorf("reply =\n%s\nwant From and the original's To, no copy", mail)
	}

	// Reply-To on, copies off: n8n's version 2.2.
	fake = replyFake(t, replyAllHeaders)
	if _, err := fake.run(map[string]any{"operation": "reply", "messageId": "m1", "message": "ok", "replyCopyCc": false}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if mail := lastSend(t, fake).Mail; !strings.HasPrefix(mail, "To: support@example.com, bob@example.com\r\nSubject: ") {
		t.Errorf("reply =\n%s\nwant the Reply-To and bob only", mail)
	}
}

// replyThreadFake answers a thread reply on the thread given.
func replyThreadFake(t *testing.T, thread string) *gmailFake {
	return newGmailFake(t, func(call gmailCall) (int, string) {
		switch call.Path {
		case gmailPrefix + "/threads/t1":
			return http.StatusOK, thread
		case gmailPrefix + "/profile":
			return http.StatusOK, `{"emailAddress":"me@example.com"}`
		case gmailPrefix + "/messages/send":
			return http.StatusOK, `{"id":"r1","threadId":"t1"}`
		}
		t.Errorf("unexpected %s %s", call.Method, call.Path)
		return http.StatusNotFound, ""
	})
}

// alice wrote, the mailbox answered, and an unsent draft sits last.
const threadWithOwnMailAndDraft = `{"id":"t1","messages":[
  {"id":"m1","labelIds":["INBOX"],"payload":{"headers":[{"name":"From","value":"alice@example.com"},
    {"name":"To","value":"me@example.com"},{"name":"Subject","value":"Launch"},{"name":"Message-ID","value":"<one@x>"}]}},
  {"id":"m2","labelIds":["SENT"],"payload":{"headers":[{"name":"From","value":"me@example.com"},
    {"name":"To","value":"alice@example.com, dan@example.com"},{"name":"Subject","value":"Re: Launch"},
    {"name":"Message-ID","value":"<two@x>"},{"name":"References","value":"<one@x>"}]}},
  {"id":"m3","labelIds":["DRAFT"],"payload":{"headers":[{"name":"From","value":"me@example.com"},
    {"name":"To","value":"eve@example.com"},{"name":"Subject","value":"Re: Launch"},{"name":"Message-ID","value":"<draft@x>"}]}}]}`

// A thread reply never answers a draft, and a reply to the sender only skips
// the mailbox's own mail to answer the person who wrote.
func TestGmailThreadReplySkipsDraftsAndTheMailboxsOwnMail(t *testing.T) {
	fake := replyThreadFake(t, threadWithOwnMailAndDraft)
	if _, err := fake.run(map[string]any{
		"resource": "thread", "operation": "reply", "threadId": "t1", "message": "ok", "replyToSenderOnly": true,
	}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if mail := lastSend(t, fake).Mail; !strings.HasPrefix(mail, "To: alice@example.com\r\nSubject: Re: Launch\r\nIn-Reply-To: <one@x>\r\n") {
		t.Errorf("sender-only reply =\n%s\nwant alice's message answered", mail)
	}

	// Reply all answers the last message sent, the mailbox's own, which
	// reaches its recipients.
	fake = replyThreadFake(t, threadWithOwnMailAndDraft)
	if _, err := fake.run(map[string]any{"resource": "thread", "operation": "reply", "threadId": "t1", "message": "ok"}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	mail := lastSend(t, fake).Mail
	if !strings.HasPrefix(mail, "To: alice@example.com, dan@example.com\r\nSubject: Re: Launch\r\nIn-Reply-To: <two@x>\r\n") ||
		strings.Contains(mail, "eve@") || strings.Contains(mail, "draft@x") {
		t.Errorf("reply all =\n%s\nwant the last sent message answered, never the draft", mail)
	}
}

// When the mailbox wrote every message, a reply to the sender only goes to
// the last one's recipients rather than back to the mailbox.
func TestGmailThreadReplyToOwnThreadAnswersItsRecipients(t *testing.T) {
	fake := replyThreadFake(t, `{"id":"t1","messages":[
	  {"id":"m1","labelIds":["SENT"],"payload":{"headers":[{"name":"From","value":"me@example.com"},
	    {"name":"To","value":"bob@example.com"},{"name":"Subject","value":"Plan"},{"name":"Message-ID","value":"<one@x>"}]}}]}`)
	if _, err := fake.run(map[string]any{
		"resource": "thread", "operation": "reply", "threadId": "t1", "message": "nudge", "replyToSenderOnly": true,
	}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if mail := lastSend(t, fake).Mail; !strings.HasPrefix(mail, "To: bob@example.com\r\n") {
		t.Errorf("reply =\n%s\nwant it addressed to bob", mail)
	}

	fake = replyThreadFake(t, `{"id":"t1","messages":[{"id":"m1","labelIds":["DRAFT"],"payload":{"headers":[]}}]}`)
	_, err := fake.run(map[string]any{"resource": "thread", "operation": "reply", "threadId": "t1", "message": "x", "replyToSenderOnly": true})
	if err == nil || !strings.Contains(err.Error(), "only drafts") {
		t.Fatalf("error = %v, want a thread of drafts refused", err)
	}
}

// A draft filed in a thread answers the thread's last message that is not a
// draft, and takes its subject when it has none.
func TestGmailDraftInAThreadAnswersItsLastMessage(t *testing.T) {
	fake := newGmailFake(t, func(call gmailCall) (int, string) {
		if call.Method == http.MethodGet && call.Path == gmailPrefix+"/threads/t1" {
			return http.StatusOK, threadWithOwnMailAndDraft
		}
		return http.StatusOK, `{"id":"d1"}`
	})
	if _, err := fake.run(map[string]any{
		"resource": "draft", "operation": "create", "draftThreadId": "t1", "message": "follow-up",
	}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.recorded()
	if len(calls) != 2 || calls[0].Query.Get("format") != "metadata" {
		t.Fatalf("calls = %+v, want the thread's metadata read before the draft", calls)
	}
	want := "Subject: Re: Launch\r\nIn-Reply-To: <two@x>\r\nReferences: <one@x> <two@x>\r\n"
	if !strings.HasPrefix(calls[1].Mail, want) {
		t.Errorf("draft =\n%s\nwant it to start\n%s", calls[1].Mail, want)
	}
	if !strings.Contains(calls[1].Body, `"threadId":"t1"`) {
		t.Errorf("body = %s, want the thread named", calls[1].Body)
	}

	// A subject the author wrote is kept.
	fake = newGmailFake(t, func(call gmailCall) (int, string) {
		if call.Method == http.MethodGet {
			return http.StatusOK, threadWithOwnMailAndDraft
		}
		return http.StatusOK, `{"id":"d1"}`
	})
	if _, err := fake.run(map[string]any{"resource": "draft", "operation": "create", "draftThreadId": "t1", "subject": "Mine"}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if mail := fake.recorded()[1].Mail; !strings.HasPrefix(mail, "Subject: Mine\r\nIn-Reply-To: <two@x>\r\n") {
		t.Errorf("draft =\n%s", mail)
	}
}

// Return All and a limit above the cap both stop at it.
func TestGmailListsStopAtTheCap(t *testing.T) {
	t.Cleanup(nodes.SetGmailListCapForTest(3))
	pages := func(call gmailCall) (int, string) {
		if call.Path == gmailPrefix+"/messages" {
			if call.Query.Get("pageToken") == "" {
				return http.StatusOK, `{"messages":[{"id":"a"},{"id":"b"}],"nextPageToken":"p2"}`
			}
			return http.StatusOK, `{"messages":[{"id":"c"},{"id":"d"}],"nextPageToken":"p3"}`
		}
		return http.StatusOK, `{"id":"x"}`
	}
	for name, parameters := range map[string]map[string]any{
		"return all":     {"operation": "getAll", "returnAll": true},
		"a larger limit": {"operation": "getAll", "limit": 1000.0},
	} {
		fake := newGmailFake(t, pages)
		output, err := fake.run(parameters)
		if err != nil {
			t.Fatalf("%s: Execute() error = %v", name, err)
		}
		var lists []string
		for _, call := range fake.recorded() {
			if call.Path == gmailPrefix+"/messages" {
				lists = append(lists, call.Query.Get("maxResults")+"/"+call.Query.Get("pageToken"))
			}
		}
		if len(output) != 3 || strings.Join(lists, " ") != "3/ 1/p2" {
			t.Errorf("%s: %d items from lists %v, want 3 items from a page of 3 and one of 1", name, len(output), lists)
		}
	}

	fake := newGmailFake(t, func(gmailCall) (int, string) {
		return http.StatusOK, `{"labels":[{"id":"A"},{"id":"B"},{"id":"C"},{"id":"D"}]}`
	})
	output, err := fake.run(map[string]any{"resource": "label", "operation": "getAll", "returnAll": true})
	if err != nil {
		t.Fatalf("labels: Execute() error = %v", err)
	}
	if len(output) != 3 {
		t.Errorf("labels = %d, want the cap of 3", len(output))
	}
}

// One label ID written as text is sent as Gmail's labelIds like several are,
// with a search set or not.
func TestGmailLabelFilterIsSentWhateverTheSearch(t *testing.T) {
	for name, testCase := range map[string]struct {
		parameters map[string]any
		labels, q  string
	}{
		"one with a search":     {map[string]any{"q": "from:x", "filters": map[string]any{"labelIds": "INBOX"}}, "INBOX", "from:x"},
		"two with a search":     {map[string]any{"q": "from:x", "filters": map[string]any{"labelIds": "INBOX,UNREAD"}}, "INBOX,UNREAD", "from:x"},
		"one without a search":  {map[string]any{"filters": map[string]any{"labelIds": " Label_3 "}}, "Label_3", ""},
		"a list with a search":  {map[string]any{"q": "x", "filters": map[string]any{"labelIds": []any{"INBOX"}}}, "INBOX", "x"},
		"filter search and one": {map[string]any{"filters": map[string]any{"q": "invoice", "labelIds": "INBOX"}}, "INBOX", "invoice"},
	} {
		t.Run(name, func(t *testing.T) {
			fake := newGmailFake(t, nil)
			testCase.parameters["operation"] = "getAll"
			if _, err := fake.run(testCase.parameters); err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			call := fake.recorded()[0]
			if got := strings.Join(call.Query["labelIds"], ","); got != testCase.labels || call.Query.Get("q") != testCase.q {
				t.Errorf("query = %s, want labelIds %s and q %q", call.Query.Encode(), testCase.labels, testCase.q)
			}
		})
	}
}

// A draft list counts spam and trash when asked, from the node's own setting
// or from the filters an n8n version 1 import wrote.
func TestGmailDraftGetAllIncludesSpamAndTrash(t *testing.T) {
	for _, parameters := range []map[string]any{
		{"resource": "draft", "operation": "getAll", "includeSpamTrash": true},
		{"resource": "draft", "operation": "getAll", "filters": map[string]any{"includeSpamTrash": true}},
	} {
		fake := newGmailFake(t, nil)
		if _, err := fake.run(parameters); err != nil {
			t.Fatalf("Execute() error = %v", err)
		}
		if call := fake.recorded()[0]; call.Path != gmailPrefix+"/drafts" || call.Query.Get("includeSpamTrash") != "true" {
			t.Errorf("%v listed with %s, want includeSpamTrash", parameters, call.Query.Encode())
		}
	}
	fake := newGmailFake(t, nil)
	if _, err := fake.run(map[string]any{"resource": "draft", "operation": "getAll"}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if call := fake.recorded()[0]; call.Query.Has("includeSpamTrash") {
		t.Errorf("listed with %s, want no includeSpamTrash", call.Query.Encode())
	}
}

// A reply cannot go to the sender only and leave the sender out at once.
func TestGmailRefusesReplyingToSenderOnlyAndRecipientsOnly(t *testing.T) {
	both := map[string]any{
		"resource": "thread", "operation": "reply", "threadId": "t1", "message": "x",
		"replyToSenderOnly": true, "replyToRecipientsOnly": true,
	}
	err := gmailDefinition(t).Validate(workflow.Node{Parameters: both})
	if err == nil || !strings.Contains(err.Error(), "Reply to Sender Only") || !strings.Contains(err.Error(), "Reply to Recipients Only") {
		t.Fatalf("Validate() = %v, want both options named", err)
	}
	if err := gmailDefinition(t).Validate(workflow.Node{Parameters: map[string]any{
		"resource": "thread", "operation": "reply", "replyToSenderOnly": true,
	}}); err != nil {
		t.Errorf("one option refused: %v", err)
	}
	fake := replyThreadFake(t, threadWithOwnMailAndDraft)
	if _, err := fake.run(both); err == nil || !strings.Contains(err.Error(), "Reply to Sender Only") {
		t.Fatalf("Execute() error = %v, want the run refused", err)
	}
	if calls := fake.recorded(); len(calls) != 0 {
		t.Fatalf("Gmail was called: %+v", calls)
	}
}

// A header that does not parse as a whole is read entry by entry: a quoted
// name with a comma is one entry, an entry that is not an address is left
// out, and so is the mailbox.
func TestGmailReplyReadsTheAddressesOfABrokenHeader(t *testing.T) {
	fake := replyFake(t, `[
	  {"name":"From","value":"alice@example.com"},
	  {"name":"To","value":"\"Doe, John\" <j@x.com>, bad@@x, Me <me@example.com>"},
	  {"name":"Subject","value":"Hi"}
	]`)
	if _, err := fake.run(map[string]any{"operation": "reply", "messageId": "m1", "message": "ok"}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if mail := lastSend(t, fake).Mail; !strings.HasPrefix(mail, "To: alice@example.com, j@x.com\r\nSubject: Re: Hi\r\n") {
		t.Errorf("reply =\n%s\nwant alice and j@x.com only", mail)
	}

	fake = replyFake(t, `[{"name":"From","value":"bad@@x, (nobody)"},{"name":"Subject","value":"Hi"}]`)
	_, err := fake.run(map[string]any{"operation": "reply", "messageId": "m1", "message": "ok", "replyToSenderOnly": true})
	if err == nil || !strings.Contains(err.Error(), "From header") || !strings.Contains(err.Error(), "no address") {
		t.Fatalf("error = %v, want the unreadable From named", err)
	}
	for _, call := range fake.recorded() {
		if call.Path == gmailPrefix+"/messages/send" {
			t.Errorf("a reply was sent to an unreadable header")
		}
	}
}

// A subject beyond ASCII is written as encoded words, which a mail reader
// decodes back; the send and the reply both declare MIME.
func TestGmailEncodesANonASCIISubject(t *testing.T) {
	decoder := new(mime.WordDecoder)
	subjectOf := func(t *testing.T, mail string) string {
		t.Helper()
		for _, line := range strings.Split(mail, "\r\n") {
			if encoded, found := strings.CutPrefix(line, "Subject: "); found {
				if strings.ContainsFunc(encoded, func(r rune) bool { return r > 127 }) {
					t.Errorf("subject line carries raw non-ASCII: %q", line)
				}
				decoded, err := decoder.DecodeHeader(encoded)
				if err != nil {
					t.Fatalf("DecodeHeader(%q) error = %v", encoded, err)
				}
				return decoded
			}
		}
		t.Fatalf("no subject in\n%s", mail)
		return ""
	}

	fake := newGmailFake(t, nil)
	subject := "Résumé für Zoë ✓ — a subject long enough to need more than one encoded word"
	if _, err := fake.run(map[string]any{"operation": "send", "to": "a@example.com", "subject": subject, "message": "body"}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	mail := fake.only(t).Mail
	if got := subjectOf(t, mail); got != subject {
		t.Errorf("send subject decodes to %q, want %q", got, subject)
	}
	if !strings.Contains(mail, "\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nbody") {
		t.Errorf("send =\n%s\nwant MIME-Version before the content type", mail)
	}

	fake = replyFake(t, `[{"name":"From","value":"alice@example.com"},{"name":"Subject","value":"Café ☕"}]`)
	if _, err := fake.run(map[string]any{"operation": "reply", "messageId": "m1", "message": "ok", "replyToSenderOnly": true}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := subjectOf(t, lastSend(t, fake).Mail); got != "Re: Café ☕" {
		t.Errorf("reply subject decodes to %q", got)
	}

	// ASCII is written as it was.
	fake = newGmailFake(t, nil)
	if _, err := fake.run(map[string]any{"operation": "send", "to": "a@example.com", "subject": "Hi", "message": "body"}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if mail := fake.only(t).Mail; mail != "To: a@example.com\r\nSubject: Hi\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nbody" {
		t.Errorf("ASCII send = %q", mail)
	}
}
