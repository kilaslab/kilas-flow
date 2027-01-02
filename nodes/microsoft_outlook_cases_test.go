package nodes_test

import (
	"bytes"
	"encoding/base64"
	"maps"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// What a shop does with its mailbox, each request as Microsoft Graph documents it.

func outlookTo(address string) map[string]any {
	return map[string]any{"emailAddress": map[string]any{"address": address}}
}

// The body of each message that is written, with every field that a user can fill in.
func TestOutlookWritesTheMessageGraphDocuments(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		parameters map[string]any
		calls      []string
		body       map[string]any
	}{
		"a mail with a reply address": {
			map[string]any{
				"resource": "message", "operation": "send", "toRecipients": "budi@toko.test", "subject": "Pesanan INV-7", "bodyContent": "Sudah dikirim",
				"additionalFields": map[string]any{"bodyContentType": "Text", "replyTo": "cs@toko.test"},
			},
			[]string{"POST /v1.0/me/sendMail"},
			map[string]any{"saveToSentItems": true, "message": map[string]any{
				"subject": "Pesanan INV-7", "body": map[string]any{"content": "Sudah dikirim", "contentType": "Text"},
				"toRecipients": []any{outlookTo("budi@toko.test")}, "replyTo": []any{outlookTo("cs@toko.test")},
			}},
		},
		"a draft with every field": {
			map[string]any{
				"resource": "draft", "operation": "create", "subject": "Penawaran", "bodyContent": "Halo",
				"additionalFields": map[string]any{
					"toRecipients": "sari@toko.test", "ccRecipients": []any{"gudang@toko.test"}, "bccRecipients": "a@toko.test ,b@toko.test",
					"replyTo": "cs@toko.test", "from": "sales@toko.test", "categories": []any{"Grosir", "Prioritas"}, "importance": "Normal",
					"bodyContentType": "html", "isReadReceiptRequested": true,
					"internetMessageHeaders": map[string]any{"headers": []any{map[string]any{"name": "x-pesanan", "value": "7"}, map[string]any{"name": "", "value": "lost"}}},
				},
			},
			[]string{"POST /v1.0/me/messages"},
			map[string]any{
				"subject": "Penawaran", "body": map[string]any{"content": "Halo", "contentType": "html"},
				"toRecipients": []any{outlookTo("sari@toko.test")}, "ccRecipients": []any{outlookTo("gudang@toko.test")},
				"bccRecipients": []any{outlookTo("a@toko.test"), outlookTo("b@toko.test")}, "replyTo": []any{outlookTo("cs@toko.test")},
				"from": outlookTo("sales@toko.test"), "categories": []any{"Grosir", "Prioritas"}, "importance": "Normal", "isReadReceiptRequested": true,
				"internetMessageHeaders": []any{map[string]any{"name": "x-pesanan", "value": "7"}},
			},
		},
		"a reply to the sender under another subject": {
			map[string]any{
				"resource": "message", "operation": "reply", "messageId": outlookRL("list", "AAMkA1="), "replyToSenderOnly": true, "message": "Siap",
				"additionalFields": map[string]any{"importance": "High", "bodyContentType": "html", "subject": "Re: stok"},
			},
			[]string{"POST /v1.0/me/messages/AAMkA1=/createReply", "POST /v1.0/me/messages/AAMkR1=/send"},
			map[string]any{"message": map[string]any{"subject": "Re: stok", "importance": "High", "body": map[string]any{"content": "Siap", "contentType": "html"}}},
		},
		"a category that is a number": {
			map[string]any{
				"resource": "message", "operation": "update", "messageId": "AAMkA1=",
				"updateFields": map[string]any{"subject": "Laporan", "categories": map[string]any{"mode": "expression", "value": "{{ 2026 }}"}},
			},
			[]string{"PATCH /v1.0/me/messages/AAMkA1="},
			map[string]any{"subject": "Laporan", "categories": []any{"2026"}},
		},
		"a draft sent to the recipients it has": {
			map[string]any{"resource": "draft", "operation": "send", "draftId": outlookRL("id", "AAMkD1="), "to": ""},
			[]string{"POST /v1.0/me/messages/AAMkD1=/send"}, nil,
		},
	} {
		fake := newFakeGraph(t, func(call outlookCall, _ string) (int, any) {
			if strings.HasSuffix(call.Path, "/send") || strings.HasSuffix(call.Path, "/sendMail") {
				return http.StatusAccepted, nil
			}
			return http.StatusCreated, map[string]any{"id": "AAMkR1=", "isDraft": true}
		})
		if _, err := fake.run(t, test.parameters, nil, engine.Request{}); err != nil {
			t.Errorf("%s: Execute() error = %v", name, err)
			continue
		}
		calls := fake.received()
		checkOutlookCalls(t, calls, test.calls...)
		if !reflect.DeepEqual(calls[0].Body, test.body) {
			t.Errorf("%s: body = %#v\nwant %#v", name, calls[0].Body, test.body)
		}
	}
}

// Each item's own files go into its own draft, several at a time, and a file without a
// name is named after its field, since Graph asks for a name.
func TestOutlookDraftsCarryTheFilesOfTheirItem(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(outlookCall, string) (int, any) { return http.StatusCreated, map[string]any{"id": "d"} })
	store := binaryStore(t)
	put := func(name, media, contents string) workflow.BinaryRef {
		t.Helper()
		reference, err := store.Put(name, media, bytes.NewReader([]byte(contents)))
		if err != nil {
			t.Fatal(err)
		}
		return reference
	}
	unnamed := put("x.bin", "application/octet-stream", "tiga")
	unnamed.FileName = ""
	input := workflow.NodeInput{"main": {
		{JSON: map[string]any{"fields": "nota, label"}, Binary: map[string]workflow.BinaryRef{
			"nota": put("nota.txt", "text/plain", "satu"), "label": put("label.pdf", "application/pdf", "dua"),
		}},
		{JSON: map[string]any{"fields": "foto"}, Binary: map[string]workflow.BinaryRef{"foto": unnamed}},
	}}
	if _, err := fake.run(t, map[string]any{
		"resource": "draft", "operation": "create", "subject": "Nota", "bodyContent": "Terlampir",
		"additionalFields": map[string]any{"attachments": map[string]any{"attachments": []any{map[string]any{"binaryPropertyName": "={{ $json.fields }}"}}}},
	}, input, engine.Request{Binaries: store}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	file := func(name, media, contents string) any {
		return map[string]any{"@odata.type": "#microsoft.graph.fileAttachment", "name": name, "contentType": media,
			"contentBytes": base64.StdEncoding.EncodeToString([]byte(contents))}
	}
	calls := fake.received()
	checkOutlookCalls(t, calls, "POST /v1.0/me/messages", "POST /v1.0/me/messages")
	for index, want := range [][]any{
		{file("nota.txt", "text/plain", "satu"), file("label.pdf", "application/pdf", "dua")},
		{file("foto", "application/octet-stream", "tiga")},
	} {
		if got := calls[index].Body["attachments"]; !reflect.DeepEqual(got, want) {
			t.Errorf("draft %d carries %v, want %v", index+1, got, want)
		}
	}
}

// The $filter of each filter, alone: a quote stays inside its text, and what is no date
// or no yes or no is refused instead of reaching the query.
func TestOutlookBuildsEachFilter(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name    string
		filters map[string]any
		want    string
		refused string
	}{
		{"one folder", map[string]any{"foldersToInclude": []any{"AAA="}}, "(parentFolderId eq 'AAA=')", ""},
		{"a quote in a folder", map[string]any{"foldersToInclude": "a'b", "foldersToExclude": []any{"c'd", "e"}},
			"(parentFolderId eq 'a''b') and parentFolderId ne 'c''d' and parentFolderId ne 'e'", ""},
		{"no folder after all", map[string]any{"foldersToInclude": []any{"", " "}}, "", ""},
		{"a date", map[string]any{"receivedAfter": "2026-12-26"}, "receivedDateTime ge 2026-12-26T00:00:00Z", ""},
		{"milliseconds", map[string]any{"receivedAfter": float64(1798300800000)}, "receivedDateTime ge 2026-12-26T16:00:00Z", ""},
		{"more than a date", map[string]any{"receivedBefore": "2026-12-26T00:00:00Z or isRead eq true"}, "", "not a date"},
		{"attachments", map[string]any{"hasAttachments": true}, "hasAttachments eq true", ""},
		{"attachments as text", map[string]any{"hasAttachments": "True"}, "hasAttachments eq true", ""},
		{"no attachments as text", map[string]any{"hasAttachments": "False"}, "hasAttachments eq false", ""},
		{"attachments off", map[string]any{"hasAttachments": false}, "", ""},
		{"attachments as a word", map[string]any{"hasAttachments": "no"}, "", "true or false"},
		{"attachments as a number", map[string]any{"hasAttachments": float64(1)}, "", "true or false"},
		{"more than yes", map[string]any{"hasAttachments": "true or isRead eq true"}, "", "true or false"},
		{"read", map[string]any{"readStatus": "read"}, "isRead eq true", ""},
		{"read or not", map[string]any{"readStatus": "both"}, "", ""},
		{"a query alone", map[string]any{"custom": "isRead eq false or importance eq 'high'"}, "isRead eq false or importance eq 'high'", ""},
	} {
		fake := newFakeGraph(t, func(outlookCall, string) (int, any) { return http.StatusOK, map[string]any{"value": []any{}} })
		output, err := fake.run(t, map[string]any{
			"resource": "message", "operation": "getAll", "filtersUI": map[string]any{"values": map[string]any{"filters": test.filters}},
		}, nil, engine.Request{})
		if test.refused != "" {
			if err == nil || !strings.Contains(err.Error(), test.refused) || len(fake.received()) != 0 {
				t.Errorf("%s: error = %v, want %q and nothing asked", test.name, err, test.refused)
			}
			continue
		}
		if err != nil || len(output[0]) != 0 {
			t.Errorf("%s: %d items, error = %v, want none and no error", test.name, len(output[0]), err)
			continue
		}
		if query := fake.received()[0].Query; query.Get("$filter") != test.want || query.Has("$filter") != (test.want != "") {
			t.Errorf("%s: $filter = %q, want %q", test.name, query.Get("$filter"), test.want)
		}
	}
}

// Graph writes the address of a mailbox into its next link its own way, with %40 for the @,
// and leaves it to the client to follow the link as it came.
func TestOutlookReadsEveryPageOfASharedMailbox(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(call outlookCall, root string) (int, any) {
		if call.Query.Has("$skip") {
			second := outlookMessage("m2")
			delete(second, "from") // a draft has no sender yet
			second["toRecipients"] = []any{}
			return http.StatusOK, map[string]any{"value": []any{second}}
		}
		return http.StatusOK, map[string]any{"value": []any{outlookMessage("m1")},
			"@odata.nextLink": root + "/users/toko%40contoh.test/mailFolders/AAMkF1=/messages?$select=id%2Csubject&$top=100&$skip=100"}
	})
	output, err := fake.run(t, map[string]any{
		"resource": "folderMessage", "operation": "getAll", "folderId": outlookRL("list", "AAMkF1="), "returnAll": true,
	}, nil, engine.Request{Credentials: fake.credential(map[string]string{"useShared": "true", "userPrincipalName": "toko@contoh.test"})})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	checkOutlookCalls(t, fake.received(), "GET /v1.0/users/toko@contoh.test/mailFolders/AAMkF1=/messages", "GET /v1.0/users/toko%40contoh.test/mailFolders/AAMkF1=/messages")
	if len(output[0]) != 2 || output[0][0].JSON["id"] != "m1" || output[0][1].JSON["id"] != "m2" {
		t.Fatalf("output = %v, want both pages in order", output[0])
	}
	if second := output[0][1].JSON; second["from"] != nil || !reflect.DeepEqual(second["to"], []any{}) {
		t.Errorf("the draft is %v, want it without a sender and without recipients", second)
	}
}

// What a listing asks for, and that a page shorter than the limit without a next link ends it.
func TestOutlookListingsAskForWhatTheyShow(t *testing.T) {
	t.Parallel()
	const simple = "id,conversationId,subject,bodyPreview,from,toRecipients,categories,hasAttachments"
	for name, test := range map[string]struct {
		parameters map[string]any
		path, pick string
		top        string
	}{
		"fifty messages":     {map[string]any{"resource": "message", "limit": float64(50), "output": "simple"}, "/v1.0/me/messages", simple, "50"},
		"no limit given":     {map[string]any{"resource": "message"}, "/v1.0/me/messages", simple, "100"},
		"two fields":         {map[string]any{"resource": "folderMessage", "folderId": "AAMkF1=", "returnAll": true, "output": "fields", "fields": []any{"bodyPreview", "subject"}}, "/v1.0/me/mailFolders/AAMkF1=/messages", "bodyPreview,subject", "100"},
		"fields, none named": {map[string]any{"resource": "message", "output": "fields"}, "/v1.0/me/messages", "", "100"},
		"folders at the top": {map[string]any{"resource": "folder", "limit": float64(1)}, "/v1.0/me/mailFolders", "", "1"},
	} {
		fake := newFakeGraph(t, func(outlookCall, string) (int, any) {
			return http.StatusOK, map[string]any{"value": []any{outlookMessage("m1")}}
		})
		parameters := map[string]any{"operation": "getAll"}
		maps.Copy(parameters, test.parameters)
		output, err := fake.run(t, parameters, nil, engine.Request{})
		if err != nil || len(output[0]) != 1 {
			t.Errorf("%s: output = %v, error = %v, want the one result", name, output, err)
			continue
		}
		calls := fake.received()
		checkOutlookCalls(t, calls, "GET "+test.path)
		if query := calls[0].Query; query.Get("$select") != test.pick || query.Get("$top") != test.top {
			t.Errorf("%s: query = %v, want $select=%s and $top=%s", name, query, test.pick, test.top)
		}
	}
}

// The mailboxes that a credential can name. Microsoft's own guest accounts have #EXT# in
// theirs, which Graph takes as %23.
func TestOutlookSharedMailboxNames(t *testing.T) {
	t.Parallel()
	for principal, path := range map[string]string{
		"0b1c2d3e-4f50-4612-8a7b-9c0d1e2f3a4b": "0b1c2d3e-4f50-4612-8a7b-9c0d1e2f3a4b",
		"cs+grosir@toko.test":                  "cs+grosir@toko.test",
		"o'brien@toko.test":                    "o%27brien@toko.test",
		"a!b^c~d@toko.test":                    "a%21b%5Ec~d@toko.test",
		"sari_mail.test#EXT#@toko.test":        "sari_mail.test%23EXT%23@toko.test",
	} {
		fake := newFakeGraph(t, func(outlookCall, string) (int, any) { return http.StatusNoContent, nil })
		if _, err := fake.run(t, map[string]any{"resource": "message", "operation": "delete", "messageId": "m/1?x#y"}, nil,
			engine.Request{Credentials: fake.credential(map[string]string{"useShared": "true", "userPrincipalName": principal})}); err != nil {
			t.Errorf("%s: Execute() error = %v", principal, err)
			continue
		}
		checkOutlookCalls(t, fake.received(), "DELETE /v1.0/users/"+path+"/messages/m%2F1%3Fx%23y")
	}
}

// A next link that is no address, or that only begins like Graph's, gets no token.
func TestOutlookDoesNotFollowANextLinkThatOnlyLooksLikeGraphs(t *testing.T) {
	t.Parallel()
	for _, next := range []func(root string) string{
		func(string) string { return "not a link" },
		func(root string) string {
			return strings.Replace(root, "/v1.0", ".other.example/v1.0", 1) + "/me/messages"
		},
		func(root string) string { return strings.Replace(root, "/v1.0", "/v1.0x", 1) + "/me/messages" },
	} {
		fake := newFakeGraph(t, func(_ outlookCall, root string) (int, any) {
			return http.StatusOK, map[string]any{"value": []any{}, "@odata.nextLink": next(root)}
		})
		_, err := fake.run(t, map[string]any{"resource": "message", "operation": "getAll"}, nil, engine.Request{})
		if err == nil || !strings.Contains(err.Error(), "next page link") || len(fake.received()) != 1 {
			t.Errorf("error = %v after %d requests, want the link refused after the first", err, len(fake.received()))
		}
	}
}
