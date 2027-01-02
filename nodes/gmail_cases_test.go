package nodes_test

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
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
