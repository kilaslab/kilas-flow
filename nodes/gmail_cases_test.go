package nodes_test

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// sentHeader is one header of a mail as sent, on one line.
func sentHeader(raw, name string) string {
	head, _, _ := strings.Cut(raw, "\r\n\r\n")
	for _, line := range strings.Split(strings.ReplaceAll(head, "\r\n ", " "), "\r\n") {
		if value, found := strings.CutPrefix(line, name+": "); found {
			return value
		}
	}
	return ""
}

// Who an answer goes to, from the headers that customers' mail programs write.
func TestGmailReplyReadsTheAddressesOfTheMailItAnswers(t *testing.T) {
	const from, to = "Sari <sari@pelanggan.test>", "gudang@toko.test, Kasir <kasir@toko.test>, ME@toko.test"
	senderOnly, othersOnly := map[string]any{"replyToSenderOnly": true}, map[string]any{"replyToRecipientsOnly": true}
	for name, test := range map[string]struct {
		headers map[string]string
		options map[string]any
		want    string
	}{
		"everyone but this mailbox":       {nil, nil, `"Sari" <sari@pelanggan.test>, <gudang@toko.test>, "Kasir" <kasir@toko.test>`},
		"the sender alone":                {nil, senderOnly, `"Sari" <sari@pelanggan.test>`},
		"everyone but the sender":         {nil, othersOnly, `<gudang@toko.test>, "Kasir" <kasir@toko.test>`},
		"an address for answers":          {map[string]string{"Reply-To": "cs@pelanggan.test"}, senderOnly, `<cs@pelanggan.test>`},
		"two of them":                     {map[string]string{"Reply-To": "cs@pelanggan.test, Budi <budi@pelanggan.test>"}, senderOnly, `<cs@pelanggan.test>, "Budi" <budi@pelanggan.test>`},
		"a comma in a name":               {map[string]string{"Reply-To": `"Wijaya, Budi" <budi@pelanggan.test>, cs@pelanggan.test`}, senderOnly, `"Wijaya, Budi" <budi@pelanggan.test>, <cs@pelanggan.test>`},
		"a quote in a name":               {map[string]string{"Reply-To": `"Budi \"Bud\" W" <budi@pelanggan.test>`}, senderOnly, `"Budi \"Bud\" W" <budi@pelanggan.test>`},
		"a comma at the end":              {map[string]string{"Reply-To": "cs@pelanggan.test,"}, senderOnly, `<cs@pelanggan.test>`},
		"a group":                         {map[string]string{"Reply-To": "Tim CS: cs@pelanggan.test, budi@pelanggan.test;"}, senderOnly, `<cs@pelanggan.test>, <budi@pelanggan.test>`},
		"an empty one":                    {map[string]string{"Reply-To": ""}, senderOnly, `"Sari" <sari@pelanggan.test>`},
		"a blank one":                     {map[string]string{"Reply-To": "   "}, senderOnly, `"Sari" <sari@pelanggan.test>`},
		"a name and no address":           {map[string]string{"Reply-To": `"Layanan Pelanggan"`}, senderOnly, `"Sari" <sari@pelanggan.test>`},
		"two senders":                     {map[string]string{"From": "sari@pelanggan.test, budi@pelanggan.test"}, senderOnly, `<sari@pelanggan.test>, <budi@pelanggan.test>`},
		"answers come to this mailbox":    {map[string]string{"Reply-To": "me@toko.test"}, senderOnly, `<me@toko.test>`},
		"the sender wrote to themselves":  {map[string]string{"To": "sari@pelanggan.test, gudang@toko.test"}, othersOnly, `<gudang@toko.test>`},
		"the sender is among the readers": {map[string]string{"To": "sari@pelanggan.test, gudang@toko.test"}, nil, `"Sari" <sari@pelanggan.test>, <gudang@toko.test>`},
	} {
		t.Run(name, func(t *testing.T) {
			headers := map[string]string{"From": from, "To": to, "Subject": "Pesanan 12", "Message-ID": "<12@pelanggan.test>"}
			for header, value := range test.headers {
				headers[header] = value
			}
			list := make([]any, 0, len(headers))
			for header, value := range headers {
				list = append(list, map[string]any{"name": header, "value": value})
			}
			fake := newFakeGmail(t, map[string]string{
				"GET /users/me/messages/m1":    mustJSON(t, map[string]any{"id": "m1", "threadId": "t1", "payload": map[string]any{"headers": list}}),
				"GET /users/me/profile":        `{"emailAddress":"me@toko.test"}`,
				"POST /users/me/messages/send": `{"id":"r1","threadId":"t1"}`,
			})
			fake.run(t, map[string]any{"operation": "reply", "messageId": "m1", "message": "Siap", "options": test.options}, workflow.Item{}, nil)
			raw := decodedRaw(t, fake.last(t, http.MethodPost, "/users/me/messages/send").body)
			if got := sentHeader(raw, "To"); got != test.want {
				t.Errorf("the answer goes to %s, want %s", got, test.want)
			}
		})
	}
}

// A mail to this mailbox alone leaves nobody to answer but its sender, whom the
// node is told to leave out.
func TestGmailReplyToRecipientsOnlyNeedsOne(t *testing.T) {
	fake := newFakeGmail(t, map[string]string{
		"GET /users/me/messages/m1": `{"id":"m1","threadId":"t1","payload":{"headers":[{"name":"From","value":"sari@pelanggan.test"},{"name":"To","value":"me@toko.test"}]}}`,
		"GET /users/me/profile":     `{"emailAddress":"me@toko.test"}`,
	})
	if _, err := fake.try(map[string]any{"operation": "reply", "messageId": "m1", "message": "x", "options": map[string]any{"replyToRecipientsOnly": true}}, workflow.Item{}, nil); err == nil || !strings.Contains(err.Error(), "Reply to recipients only") {
		t.Errorf("error = %v, want it to say which setting to change", err)
	}
}

// Old mail and mail from scripts lacks headers. It is answered all the same.
func TestGmailRepliesToMailThatLacksHeaders(t *testing.T) {
	fake := newFakeGmail(t, map[string]string{
		"GET /users/me/messages/m1":    `{"id":"m1","threadId":"t1","payload":{"headers":[{"name":"From","value":"mesin@toko.test"}]}}`,
		"GET /users/me/profile":        `{"emailAddress":"me@toko.test"}`,
		"POST /users/me/messages/send": `{"id":"r1","threadId":"t1"}`,
	})
	fake.run(t, map[string]any{"operation": "reply", "messageId": "m1", "message": "Siap",
		"options": map[string]any{"senderName": "Toko Maju", "bccList": "arsip@toko.test"}}, workflow.Item{}, nil)
	sent := fake.last(t, http.MethodPost, "/users/me/messages/send").body
	raw := decodedRaw(t, sent)
	if sentHeader(raw, "To") != "<mesin@toko.test>" || sentHeader(raw, "From") != `"Toko Maju" <me@toko.test>` || sentHeader(raw, "Bcc") != "arsip@toko.test" || sent["threadId"] != "t1" {
		t.Errorf("sent %v:\n%s", sent["threadId"], raw)
	}
	if strings.Contains(raw, "In-Reply-To") || strings.Contains(raw, "References") {
		t.Errorf("names a mail that has no Message-ID:\n%s", raw)
	}
}

// What an expression gives is often no text.
func TestGmailSendsWhatAnExpressionGives(t *testing.T) {
	store := binaryStore(t)
	file, err := store.Put("nota.txt", "text/plain", strings.NewReader("lunas"))
	if err != nil {
		t.Fatal(err)
	}
	fake := newFakeGmail(t, map[string]string{"POST /users/me/messages/send": `{"id":"s1"}`})
	for name, test := range map[string]struct {
		parameters map[string]any
		want       []string
	}{
		"a list of addresses": {map[string]any{"to": "={{ $json.to }}", "message": "x"}, []string{"To: a@toko.test, b@toko.test\r\n"}},
		"a number as message": {map[string]any{"to": "a@toko.test", "message": "={{ $json.total }}"}, []string{"\r\n\r\n125000"}},
		"a file named by a number": {map[string]any{"to": "a@toko.test", "message": "x", "options": map[string]any{
			"attachmentsUi": map[string]any{"attachmentsBinary": []any{map[string]any{"property": float64(7)}}}}}, []string{"filename=nota.txt"}},
		// The row as the form shows it, with its default, which a workflow
		// written by hand or by n8n leaves out.
		"a file row left as it comes": {map[string]any{"to": "a@toko.test", "message": "x", "options": map[string]any{
			"attachmentsUi": map[string]any{"attachmentsBinary": []any{map[string]any{}}}}}, []string{"filename=nota.txt"}},
	} {
		parameters := map[string]any{"operation": "send", "subject": "Nota", "emailType": "text"}
		for key, value := range test.parameters {
			parameters[key] = value
		}
		fake.run(t, parameters, workflow.Item{JSON: map[string]any{"to": []any{"a@toko.test", "b@toko.test"}, "total": float64(125000)},
			Binary: map[string]workflow.BinaryRef{"data": file, "7": file}}, store)
		raw := decodedRaw(t, fake.last(t, http.MethodPost, "/users/me/messages/send").body)
		for _, want := range test.want {
			if !strings.Contains(raw, want) {
				t.Errorf("%s: the mail lacks %q:\n%s", name, want, raw)
			}
		}
	}
}

// Received after and Received before take the dates that steps before give.
func TestGmailReadsEveryWayToWriteAMoment(t *testing.T) {
	for _, moment := range []any{"2026-03-01T00:00:00.000Z", "2026-03-01T07:00:00+07:00", float64(1772323200), float64(1772323200000), "1772323200", "1772323200000", "={{ DateTime.fromISO('2026-03-01T00:00:00Z') }}"} {
		fake := newFakeGmail(t, map[string]string{"GET /users/me/threads": `{}`})
		fake.run(t, map[string]any{"resource": "thread", "operation": "getAll", "filters": map[string]any{"receivedAfter": moment, "receivedBefore": moment}}, workflow.Item{}, nil)
		query, _ := url.ParseQuery(fake.last(t, http.MethodGet, "/users/me/threads").query)
		if query.Get("q") != "after:1772323200 before:1772323200" {
			t.Errorf("%v searches for %q", moment, query.Get("q"))
		}
	}
}

func TestGmailSearchesWithEveryFilterAtOnce(t *testing.T) {
	fake := newFakeGmail(t, map[string]string{"GET /users/me/messages": `{}`})
	for name, test := range map[string]struct {
		filters map[string]any
		want    url.Values
	}{
		"all": {map[string]any{"q": "has:attachment", "sender": "sari@pelanggan.test", "readStatus": "read", "labelIds": []any{"INBOX", "Label_4"}, "includeSpamTrash": true},
			url.Values{"q": {"has:attachment from:sari@pelanggan.test is:read"}, "labelIds": {"INBOX", "Label_4"}, "includeSpamTrash": {"true"}, "maxResults": {"2"}}},
		"read and unread, and no label": {map[string]any{"readStatus": "both", "labelIds": ""}, url.Values{"maxResults": {"2"}}},
	} {
		fake.run(t, map[string]any{"operation": "getAll", "limit": float64(2), "filters": test.filters}, workflow.Item{}, nil)
		if got, _ := url.ParseQuery(fake.last(t, http.MethodGet, "/users/me/messages").query); !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s: asked with %v, want %v", name, got, test.want)
		}
	}
}

// A draft in a conversation that holds nothing yet names no mail before it.
func TestGmailDraftInAnEmptyThreadNamesNoMail(t *testing.T) {
	fake := newFakeGmail(t, map[string]string{"GET /users/me/threads/t1": `{"id":"t1"}`, "POST /users/me/drafts": `{"id":"d1"}`})
	fake.run(t, map[string]any{"resource": "draft", "operation": "create", "subject": "Halo", "message": "x", "options": map[string]any{"threadId": "t1", "sendTo": "a@toko.test"}}, workflow.Item{}, nil)
	message, _ := fake.last(t, http.MethodPost, "/users/me/drafts").body["message"].(map[string]any)
	if raw := decodedRaw(t, message); message["threadId"] != "t1" || strings.Contains(raw, "In-Reply-To") || strings.Contains(raw, "References") {
		t.Errorf("draft in %v:\n%s", message["threadId"], raw)
	}
}

// A label's ID is one part of the address, whatever it holds.
func TestGmailKeepsALabelIDToOneSegment(t *testing.T) {
	fake := newFakeGmail(t, map[string]string{"GET /users/me/labels/Toko/Pusat": `{"id":"x"}`})
	fake.run(t, map[string]any{"resource": "label", "operation": "get", "labelId": "Toko/Pusat"}, workflow.Item{}, nil)
	if _, err := fake.try(map[string]any{"resource": "label", "operation": "get", "labelId": ".."}, workflow.Item{}, nil); err == nil || len(fake.requests) != 1 {
		t.Errorf("error = %v after %d requests, want the second refused", err, len(fake.requests))
	}
}

// Mail that somebody set to go out later is in the mailbox already. It has not
// arrived, and nothing to answer.
func TestGmailTriggerLeavesScheduledMailOut(t *testing.T) {
	for name, test := range map[string]struct {
		parameters map[string]any
		want       []string
	}{
		"every new mail":       {nil, []string{"customer"}},
		"a search":             {map[string]any{"q": "pesanan"}, []string{"customer"}},
		"scheduled, asked for": {map[string]any{"q": "in:scheduled"}, []string{"later", "customer"}},
	} {
		t.Run(name, func(t *testing.T) {
			mailbox := newGmailMailbox(t)
			mailbox.add("old", "INBOX")
			claim := gmailTriggerClaim(&fakeGmail{t: t, server: mailbox.server}, test.parameters)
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
					mailbox.add("later", "SCHEDULED")
					mailbox.add("customer", "INBOX", "UNREAD")
				}
			}
			if !slices.Equal(started, test.want) {
				t.Errorf("the workflow ran for %v, want %v", started, test.want)
			}
		})
	}
}

// The clock of a server that ran ahead and was set right leaves a moment in the
// future behind. Mail that comes in the meantime is found.
func TestAFilteredGmailTriggerFindsMailAfterTheClockWasSetBack(t *testing.T) {
	now := time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)
	fake := newFakeGmail(t, map[string]string{"GET /users/me/messages": `{}`})
	claim := gmailTriggerClaim(fake, map[string]any{"q": "pesanan"})
	claim.Cursor.Cursor = fmt.Sprintf(`{"at":%d,"from":%d,"for":"q=pesanan"}`, now.Add(5*time.Hour).Unix(), now.Add(4*time.Hour).Unix())
	claim.Now = now
	if _, _, err := nodes.NewGmailPoller(allowing(fake.server)).Poll(context.Background(), claim); err != nil {
		t.Fatal(err)
	}
	query, _ := url.ParseQuery(fake.last(t, http.MethodGet, "/users/me/messages").query)
	asked := query.Get("q")
	var after int64
	if _, err := fmt.Sscanf(asked, "after:%d", &after); err != nil || !strings.HasSuffix(asked, " -in:scheduled (pesanan)") || after > now.Unix() || after < now.Add(-time.Hour).Unix() {
		t.Errorf("searched with %q at %d, want from shortly before now", asked, now.Unix())
	}
}

// With details, a mail carries its labels by name and its headers as written,
// which a workflow from n8n sorts by. The names are asked for once in a run.
func TestGmailNamesTheLabelsAndHeadersOfAMail(t *testing.T) {
	message := gmailFullMessage("m1")
	fake := newFakeGmail(t, map[string]string{
		"GET /users/me/messages": `{"messages":[{"id":"m1"},{"id":"m2"}]}`, "GET /users/me/messages/m1": message, "GET /users/me/messages/m2": message,
		"GET /users/me/threads/t1": `{"id":"t1","messages":[` + message + `]}`, "GET /users/me/profile": `{}`,
		"GET /users/me/labels": `{"labels":[{"id":"INBOX","name":"INBOX","type":"system"},{"id":"Label_4","name":"Grosir"},{"id":"UNREAD","name":"UNREAD"}]}`,
	})
	asked := func() (count int) {
		for _, request := range fake.requests {
			if request.path == "/users/me/labels" {
				count++
			}
		}
		return count
	}
	want := []any{map[string]any{"id": "INBOX", "name": "INBOX"}, map[string]any{"id": "UNREAD", "name": "UNREAD"}}
	listed := fake.run(t, map[string]any{"operation": "getAll", "messageFields": "detailed"}, workflow.Item{}, nil)[0]
	polled, _, err := nodes.NewGmailPoller(allowing(fake.server)).Poll(context.Background(), gmailTriggerClaim(fake, map[string]any{"messageFields": "detailed"}))
	if err != nil {
		t.Fatal(err)
	}
	thread := fake.run(t, map[string]any{"resource": "thread", "operation": "get", "threadId": "t1", "messageFields": "detailed"}, workflow.Item{}, nil)[0]
	inThread, _ := thread[0].JSON["messages"].([]any)
	for _, message := range []any{listed[0].JSON, listed[1].JSON, polled[0].JSON, inThread[0]} {
		if got := message.(map[string]any)["labels"]; !reflect.DeepEqual(got, want) {
			t.Errorf("labels = %v, want %v", got, want)
		}
	}
	if asked() != 3 {
		t.Errorf("asked for the labels %d times, want once for each of the 3 runs", asked())
	}
	if plain := fake.run(t, map[string]any{"operation": "get", "messageId": "m1"}, workflow.Item{}, nil)[0][0].JSON; plain["labels"] != nil || asked() != 3 {
		t.Errorf("a message without details has the labels %v", plain["labels"])
	}
	whole := fake.run(t, map[string]any{"operation": "get", "messageId": "m1", "simple": false, "messageFields": "detailed"}, workflow.Item{}, nil)[0][0].JSON
	if headers, _ := whole["headers"].(map[string]any); headers["subject"] != "Subject: Invoice 7" || headers["from"] != "From: Ada <ada@example.com>" {
		t.Errorf("headers = %v, want each line as the mail has it", headers)
	}
}
