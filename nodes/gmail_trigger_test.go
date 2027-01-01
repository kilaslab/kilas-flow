package nodes_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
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
	if full["text"] != nil || simple["Subject"] != nil {
		t.Errorf("messages = %#v and %#v, want no field that Message fields did not ask for", simple, full)
	}

	fake = newFakeGmail(t, routes)
	items, _, err = nodes.NewGmailPoller(allowing(fake.server)).Poll(context.Background(), gmailTriggerClaim(fake, map[string]any{"simple": false, "messageFields": "detailed"}))
	if err != nil {
		t.Fatalf("Poll() error = %v", err)
	}
	if full = items[0].JSON; full["text"] != "Hi there, see attached." || full["html"] != "<p>Hi there, see <b>attached</b>.</p>" {
		t.Errorf("full message = %#v, want its text and html read out", full)
	}
}

// An imported workflow reads a mail by the names that n8n gives its parts. A
// workflow made here gets the fields it always got: one more would be a new
// column of the sheet that the next step fills.
func TestGmailNamesThePartsOfAMailAsN8nDoes(t *testing.T) {
	fake := newFakeGmail(t, map[string]string{"GET /users/me/messages/m1": `{"id":"m1","threadId":"t1","payload":{"mimeType":"text/plain","headers":[
	  {"name":"From","value":"Ada Lovelace <ada@example.com>"},{"name":"To","value":"me@example.com,\r\n \"Bob, Jr\" <bob@example.com>"},
	  {"name":"Subject","value":"Hi"},{"name":"Message-ID","value":"<1@example.com>"},{"name":"Date","value":"Tue, 5 Jan 2027 09:30:00 +0700"}],
	  "body":{"data":"` + base64.RawURLEncoding.EncodeToString([]byte("One & two\r\nthree\r\n\r\nFour\r\n")) + `"}}}`})
	get := func(simple bool, fields string) map[string]any {
		return fake.run(t, map[string]any{"operation": "get", "messageId": "m1", "simple": simple, "messageFields": fields}, workflow.Item{}, nil)[0][0].JSON
	}
	for _, simple := range []bool{true, false} {
		if plain := get(simple, "plain"); plain["From"] != nil || plain["from"] != nil || plain["id"] != "m1" {
			t.Errorf("plain message = %#v, want the fields of before", plain)
		}
	}
	simple := get(true, "detailed")
	if simple["From"] != "Ada Lovelace <ada@example.com>" || simple["Subject"] != "Hi" || simple["To"] == nil || simple["Cc"] != nil {
		t.Errorf("simplified message = %#v, want From, To and Subject", simple)
	}
	full := get(false, "detailed")
	address := func(address, name string) any { return map[string]any{"address": address, "name": name} }
	for key, want := range map[string]any{
		"from":    map[string]any{"text": "Ada Lovelace <ada@example.com>", "value": []any{address("ada@example.com", "Ada Lovelace")}},
		"to":      map[string]any{"text": `me@example.com, "Bob, Jr" <bob@example.com>`, "value": []any{address("me@example.com", ""), address("bob@example.com", "Bob, Jr")}},
		"subject": "Hi", "date": "2027-01-05T02:30:00.000Z", "messageId": "<1@example.com>",
		"text": "One & two\r\nthree\r\n\r\nFour\r\n", "textAsHtml": "<p>One &amp; two<br/>three</p><p>Four</p>", "html": nil, "cc": nil,
	} {
		if !reflect.DeepEqual(full[key], want) {
			t.Errorf("%s = %#v, want %#v", key, full[key], want)
		}
	}
	if full["id"] != "m1" || full["payload"] == nil {
		t.Errorf("full message = %#v, want Gmail's own too", full)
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

// gmailMailbox is a mailbox that a workflow both watches and answers from: what is
// sent through it is in its history like anything that arrives, as in Gmail's.
type gmailMailbox struct {
	mu       sync.Mutex
	messages []gmailMailboxMessage
	server   *httptest.Server
}

type gmailMailboxMessage struct {
	id     string
	labels []string
}

func newGmailMailbox(t *testing.T) *gmailMailbox {
	t.Helper()
	mailbox := &gmailMailbox{}
	mailbox.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mailbox.mu.Lock()
		defer mailbox.mu.Unlock()
		path := strings.TrimPrefix(r.URL.Path, "/gmail/v1/users/me/")
		switch {
		case path == "profile":
			_, _ = fmt.Fprintf(w, `{"emailAddress":"ops@example.com","historyId":"%d"}`, len(mailbox.messages))
		case path == "history":
			from, _ := strconv.Atoi(r.URL.Query().Get("startHistoryId"))
			records := make([]map[string]any, 0)
			for index, message := range mailbox.messages[from:] {
				records = append(records, map[string]any{"id": strconv.Itoa(from + index + 1), "messagesAdded": []any{map[string]any{"message": map[string]any{"id": message.id}}}})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"history": records, "historyId": strconv.Itoa(len(mailbox.messages))})
		case path == "messages/send":
			mailbox.messages = append(mailbox.messages, gmailMailboxMessage{id: fmt.Sprintf("sent%d", len(mailbox.messages)), labels: []string{"SENT"}})
			_, _ = io.WriteString(w, `{"id":"sent"}`)
		case path == "messages":
			listed := make([]map[string]any, 0)
			for _, message := range slices.Backward(mailbox.messages) {
				if slices.Contains(message.labels, "SPAM") && r.URL.Query().Get("includeSpamTrash") != "true" {
					continue
				}
				listed = append(listed, map[string]any{"id": message.id, "threadId": "t"})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"messages": listed})
		default:
			id := strings.TrimPrefix(path, "messages/")
			for _, message := range mailbox.messages {
				if message.id == id {
					labels, _ := json.Marshal(message.labels)
					whole := strings.Replace(gmailFullMessage(id), `["INBOX","UNREAD"]`, string(labels), 1)
					if id == "filed" {
						whole = strings.Replace(whole, "ops@example.com", "Me <ADA@example.com>", 1)
					}
					_, _ = io.WriteString(w, whole)
					return
				}
			}
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(mailbox.server.Close)
	t.Cleanup(nodes.SetGoogleAPIRootsForTest("", mailbox.server.URL+"/gmail/v1"))
	return mailbox
}

func (mailbox *gmailMailbox) add(id string, labels ...string) {
	mailbox.mu.Lock()
	defer mailbox.mu.Unlock()
	mailbox.messages = append(mailbox.messages, gmailMailboxMessage{id: id, labels: labels})
}

// A workflow that answers every new mail answers each once. Its own answer is a new
// message in the same mailbox, and at the next poll it would be answered too, to the
// customer again, for as long as the workflow is active.
func TestGmailTriggerDoesNotStartOnTheMailTheWorkflowSends(t *testing.T) {
	for name, parameters := range map[string]map[string]any{
		"every new mail":          {},
		"a search":                {"q": "invoice -in:drafts"},
		"a search that leaves it": {"q": "-in:sent invoice"},
		"this mailbox":            {"filters": map[string]any{"sender": "ada@example.com"}},
		"a label":                 {"filters": map[string]any{"labelIds": "Important, Label_7"}},
	} {
		t.Run(name, func(t *testing.T) {
			mailbox := newGmailMailbox(t)
			mailbox.add("old", "INBOX")
			fake := &fakeGmail{t: t, server: mailbox.server}
			claim := gmailTriggerClaim(fake, parameters)
			claim.Cursor.Cursor = ""
			var started []string
			for round := range 6 {
				switch round {
				case 1:
					mailbox.add("customer", "INBOX", "UNREAD")
				case 3:
					mailbox.add("draft", "DRAFT")
					// Mail somebody sends to themselves is in both.
					mailbox.add("to-self", "SENT", "INBOX", "UNREAD")
				}
				items, next, err := nodes.NewGmailPoller(allowing(mailbox.server)).Poll(context.Background(), claim)
				if err != nil {
					t.Fatalf("poll %d: %v", round, err)
				}
				claim.Cursor.Cursor = next
				for _, item := range items {
					started = append(started, item.JSON["id"].(string))
					fake.run(t, map[string]any{"resource": "message", "operation": "reply", "messageId": item.JSON["id"], "message": "Thank you", "emailType": "text"}, item, nil)
				}
			}
			if !slices.Equal(started, []string{"customer", "to-self"}) {
				t.Errorf("the workflow ran for %v, want once for each mail that arrived", started)
			}
		})
	}
}

// Somebody who asks for sent mail or drafts gets them.
func TestGmailTriggerStartsOnSentMailWhenAsked(t *testing.T) {
	for name, test := range map[string]struct {
		parameters map[string]any
		want       []string
	}{
		"a search for sent mail": {map[string]any{"q": "subject:invoice in:sent"}, []string{"sent"}},
		"a search for my own":    {map[string]any{"filters": map[string]any{"q": "from:me"}}, []string{"sent"}},
		"the label SENT":         {map[string]any{"filters": map[string]any{"labelIds": []any{"SENT"}}}, []string{"sent"}},
		"a search for drafts":    {map[string]any{"q": "in:drafts"}, []string{"draft"}},
		"drafts included":        {map[string]any{"filters": map[string]any{"includeDrafts": true}}, []string{"draft"}},
		"in brackets":            {map[string]any{"q": `in:(sent) OR from:(me)`}, []string{"sent"}},
		"this mailbox as sender": {map[string]any{"filters": map[string]any{"sender": "Ada@example.com"}}, nil},
		"a label of my own":      {map[string]any{"filters": map[string]any{"labelIds": []any{"Label_7"}}}, nil},
		"another sender":         {map[string]any{"q": "from:me@acme.example from:da@example.com -from:ada@example.com"}, nil},
		"a label like it":        {map[string]any{"q": "label:sent-invoices in:draftsman"}, nil},
		"either":                 {map[string]any{"q": "{in:sent in:draft}"}, []string{"sent", "draft"}},
		"a word that has it":     {map[string]any{"q": "presents main:sent"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			mailbox := newGmailMailbox(t)
			mailbox.add("sent", "SENT")
			mailbox.add("draft", "DRAFT")
			// A rule filed this one, from the mailbox to itself, out of the inbox.
			mailbox.add("filed", "SENT", "Label_7")
			test.want = append(test.want, "filed")
			// The search itself is Gmail's; here it finds everything.
			items, _, err := nodes.NewGmailPoller(allowing(mailbox.server)).Poll(context.Background(), gmailTriggerClaim(&fakeGmail{t: t, server: mailbox.server}, test.parameters))
			if err != nil {
				t.Fatalf("Poll() error = %v", err)
			}
			var got []string
			for _, item := range items {
				got = append(got, item.JSON["id"].(string))
			}
			if !slices.Equal(got, test.want) {
				t.Errorf("started for %v, want %v", got, test.want)
			}
		})
	}
}

// Spam starts a workflow only when the trigger includes it, however it finds new
// mail: history lists spam and trash too, and a search does not.
func TestGmailTriggerLeavesSpamOutUnlessIncluded(t *testing.T) {
	for name, test := range map[string]struct {
		filters map[string]any
		want    []string
	}{
		"every new mail":            {nil, []string{"customer"}},
		"every new mail and spam":   {map[string]any{"includeSpamTrash": true}, []string{"junk", "binned", "customer"}},
		"a search":                  {map[string]any{"q": "invoice"}, []string{"customer"}},
		"a search that includes it": {map[string]any{"q": "invoice", "includeSpamTrash": true}, []string{"junk", "binned", "customer"}},
	} {
		t.Run(name, func(t *testing.T) {
			mailbox := newGmailMailbox(t)
			mailbox.add("old", "INBOX")
			claim := gmailTriggerClaim(&fakeGmail{t: t, server: mailbox.server}, map[string]any{"filters": test.filters})
			claim.Cursor.Cursor = ""
			var started []string
			for round := range 2 {
				items, next, err := nodes.NewGmailPoller(allowing(mailbox.server)).Poll(context.Background(), claim)
				if err != nil {
					t.Fatalf("poll %d: %v", round, err)
				}
				claim.Cursor.Cursor = next
				for _, item := range items {
					started = append(started, item.JSON["id"].(string))
				}
				if round == 0 {
					mailbox.add("junk", "SPAM", "UNREAD")
					mailbox.add("binned", "TRASH", "SPAM")
					mailbox.add("customer", "INBOX", "UNREAD")
				}
			}
			if !slices.Equal(started, test.want) {
				t.Errorf("the workflow ran for %v, want %v", started, test.want)
			}
		})
	}
}
