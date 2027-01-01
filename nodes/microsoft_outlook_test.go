package nodes_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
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

// The Outlook node against a stand-in for Microsoft Graph that records the
// method, the escaped path, the query and the body of every call.

const outlookToken = "eyJ0.graph-token"

type outlookCall struct {
	Method, Path, Authorization string
	Query                       url.Values
	Body                        map[string]any
}

type fakeGraph struct {
	t      *testing.T
	server *httptest.Server
	mu     sync.Mutex
	calls  []outlookCall
	answer func(call outlookCall, root string) (int, any)
}

func newFakeGraph(t *testing.T, answer func(call outlookCall, root string) (int, any)) *fakeGraph {
	t.Helper()
	fake := &fakeGraph{t: t, answer: answer}
	fake.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := outlookCall{Method: r.Method, Path: r.URL.EscapedPath(), Query: r.URL.Query(), Authorization: r.Header.Get("Authorization")}
		if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
			if err := json.Unmarshal(raw, &call.Body); err != nil {
				t.Errorf("the fake received a body that is not a JSON object: %s", raw)
			}
			if r.Header.Get("Content-Type") != "application/json" {
				t.Errorf("%s with a body has Content-Type %q", r.Method, r.Header.Get("Content-Type"))
			}
		}
		fake.mu.Lock()
		fake.calls = append(fake.calls, call)
		fake.mu.Unlock()
		status, body := http.StatusOK, any(map[string]any{})
		if fake.answer != nil {
			status, body = fake.answer(call, fake.server.URL+"/v1.0")
		}
		if text, isText := body.(string); isText {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(text))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if body != nil {
			_ = json.NewEncoder(w).Encode(body)
		}
	}))
	t.Cleanup(fake.server.Close)
	return fake
}

func (fake *fakeGraph) received() []outlookCall {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return append([]outlookCall(nil), fake.calls...)
}

func (fake *fakeGraph) executor(t *testing.T) *nodes.MicrosoftOutlookExecutor {
	return nodes.NewMicrosoftOutlookExecutorAt(sheetsPolicy(t, strings.TrimPrefix(fake.server.URL, "http://")), fake.server.URL+"/v1.0")
}

func (fake *fakeGraph) credential(fields map[string]string, domains ...string) engine.CredentialResolver {
	if fields == nil {
		fields = map[string]string{}
	}
	fields["access_token"] = outlookToken
	if domains == nil {
		domains = []string{httptestHost(fake.server.URL)}
	}
	return chatCredentials{"cred": engine.Credential{
		Name: "Outlook", Type: nodes.MicrosoftOutlookCredentialType, Fields: fields, AllowedDomains: domains,
	}}
}

func (fake *fakeGraph) run(t *testing.T, parameters map[string]any, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	t.Helper()
	if request.Credentials == nil {
		request.Credentials = fake.credential(nil)
	}
	if input == nil {
		input = oneItem()
	}
	return fake.executor(t).Execute(context.Background(),
		chatIR(nodes.MicrosoftOutlookNodeType, nodes.MicrosoftOutlookCredentialType, parameters), input, request)
}

func outlookRL(mode, value string) map[string]any {
	return map[string]any{"__rl": true, "mode": mode, "value": value}
}

// checkOutlookCalls asserts the exact method and escaped path of each call,
// and that each carried the token as a bearer token.
func checkOutlookCalls(t *testing.T, calls []outlookCall, want ...string) {
	t.Helper()
	got := make([]string, 0, len(calls))
	for _, call := range calls {
		got = append(got, call.Method+" "+call.Path)
		if call.Authorization != "Bearer "+outlookToken {
			t.Errorf("%s %s carried Authorization %q, want the access token as a bearer", call.Method, call.Path, call.Authorization)
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("calls = %q, want %q", got, want)
	}
}

func outlookMessage(id string) map[string]any {
	return map[string]any{
		"id": id, "conversationId": "conv", "subject": "Invoice", "bodyPreview": "Hi",
		"from":         map[string]any{"emailAddress": map[string]any{"address": "ada@example.test", "name": "Ada"}},
		"toRecipients": []any{map[string]any{"emailAddress": map[string]any{"address": "me@example.test"}}},
		"categories":   []any{"Blue"}, "hasAttachments": false, "isRead": false,
	}
}

func TestOutlookGetEscapesTheIDAndSimplifies(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(outlookCall, string) (int, any) { return http.StatusOK, outlookMessage("AAMk/x=") })
	output, err := fake.run(t, map[string]any{
		"resource": "message", "operation": "get", "messageId": outlookRL("list", "AAMk/x="),
	}, nil, engine.Request{})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.received()
	checkOutlookCalls(t, calls, "GET /v1.0/me/messages/AAMk%2Fx=")
	if got := calls[0].Query.Get("$select"); got != "id,conversationId,subject,bodyPreview,from,toRecipients,categories,hasAttachments" {
		t.Fatalf("$select = %q, want the simplified fields", got)
	}
	want := map[string]any{
		"id": "AAMk/x=", "conversationId": "conv", "subject": "Invoice", "bodyPreview": "Hi",
		"from": "ada@example.test", "to": []any{"me@example.test"}, "categories": []any{"Blue"}, "hasAttachments": false,
	}
	if !reflect.DeepEqual(output[0][0].JSON, want) {
		t.Fatalf("output = %#v, want the simplified message", output[0][0].JSON)
	}
}

func TestOutlookGetAllBuildsTheFilterAndPagesToTheLimit(t *testing.T) {
	t.Parallel()
	pages := 0
	fake := newFakeGraph(t, func(call outlookCall, root string) (int, any) {
		pages++
		values := make([]any, 0, 100)
		for index := 0; index < 100; index++ {
			values = append(values, outlookMessage("m"))
		}
		return http.StatusOK, map[string]any{"value": values, "@odata.nextLink": root + "/me/messages?$skiptoken=p" + string(rune('0'+pages))}
	})
	output, err := fake.run(t, map[string]any{
		"resource": "message", "operation": "getAll", "limit": float64(150), "output": "raw",
		"filtersUI": map[string]any{"values": map[string]any{"filterBy": "filters", "filters": map[string]any{
			"readStatus": "unread", "receivedAfter": "2024-03-01T10:00:00+02:00", "sender": "O'Brien",
			"foldersToInclude": []any{"inbox", "archive"}, "hasAttachments": true, "custom": "importance eq 'high' or flag/flagStatus eq 'flagged'",
		}}},
	}, nil, engine.Request{})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.received()
	checkOutlookCalls(t, calls, "GET /v1.0/me/messages", "GET /v1.0/me/messages")
	wantFilter := "(parentFolderId eq 'inbox' or parentFolderId eq 'archive') and " +
		"(from/emailAddress/address eq 'O''Brien' or from/emailAddress/name eq 'O''Brien') and hasAttachments eq true and " +
		"isRead eq false and receivedDateTime ge 2024-03-01T08:00:00Z and (importance eq 'high' or flag/flagStatus eq 'flagged')"
	if got := calls[0].Query.Get("$filter"); got != wantFilter {
		t.Fatalf("$filter = %q,\nwant      %q", got, wantFilter)
	}
	if calls[0].Query.Get("$top") != "100" || calls[0].Query.Has("$select") {
		t.Fatalf("first query = %v, want $top=100 and no $select for raw output", calls[0].Query)
	}
	if calls[1].Query.Get("$skiptoken") != "p1" || calls[1].Query.Has("$filter") {
		t.Fatalf("second query = %v, want the next link's own query", calls[1].Query)
	}
	if len(output[0]) != 150 {
		t.Fatalf("produced %d items, want the limit of 150", len(output[0]))
	}
}

// A filter date with no offset is a time in the workflow's zone.
func TestOutlookFilterDatesAreInTheWorkflowsZone(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(outlookCall, string) (int, any) { return http.StatusOK, map[string]any{"value": []any{}} })
	request := engine.Request{}
	request.Workflow.Timezone = "Asia/Jakarta"
	if _, err := fake.run(t, map[string]any{
		"resource": "message", "operation": "getAll",
		"filtersUI": map[string]any{"values": map[string]any{"filterBy": "filters", "filters": map[string]any{
			"receivedAfter": "2026-12-26T07:00:00", "receivedBefore": "2026-12-26T01:00:00Z",
		}}},
	}, nil, request); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	want := "receivedDateTime ge 2026-12-26T00:00:00Z and receivedDateTime le 2026-12-26T01:00:00Z"
	if got := fake.received()[0].Query.Get("$filter"); got != want {
		t.Errorf("$filter = %q, want %q", got, want)
	}
}

// {{ $now }} and {{ $today }} are dates and not text.
func TestOutlookFiltersByADateOfAnExpression(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(outlookCall, string) (int, any) { return http.StatusOK, map[string]any{"value": []any{}} })
	expressionOf := func(template string) any { return map[string]any{"mode": "expression", "value": template} }
	if _, err := fake.run(t, map[string]any{
		"resource": "message", "operation": "getAll",
		"filtersUI": map[string]any{"values": map[string]any{"filterBy": "filters", "filters": map[string]any{
			"receivedAfter": expressionOf("{{ DateTime.fromISO('2026-12-26T07:00:00+07:00') }}"), "receivedBefore": expressionOf("{{ 1798300800000 }}"),
		}}},
	}, nil, engine.Request{}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	want := "receivedDateTime ge 2026-12-26T00:00:00Z and receivedDateTime le 2026-12-26T16:00:00Z"
	if got := fake.received()[0].Query.Get("$filter"); got != want {
		t.Errorf("$filter = %q, want %q", got, want)
	}
}

func TestOutlookReturnAllStopsAtThePageBound(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(call outlookCall, root string) (int, any) {
		return http.StatusOK, map[string]any{"value": []any{outlookMessage("m")}, "@odata.nextLink": root + "/me/messages?$skiptoken=again"}
	})
	_, err := fake.run(t, map[string]any{"resource": "message", "operation": "getAll", "returnAll": true}, nil, engine.Request{})
	if err == nil || !strings.Contains(err.Error(), "pages") {
		t.Fatalf("Execute() error = %v, want the page bound named", err)
	}
	if got := len(fake.received()); got != nodes.OutlookMaxPages {
		t.Fatalf("made %d requests, want the bound of %d", got, nodes.OutlookMaxPages)
	}
}

func TestOutlookDoesNotFollowANextLinkOffGraph(t *testing.T) {
	t.Parallel()
	for name, link := range map[string]string{
		"other host":  "https://attacker.example/v1.0/me/messages?$skiptoken=x",
		"other path":  "/beta/me/messages",
		"with a user": "user:pass@",
	} {
		t.Run(name, func(t *testing.T) {
			fake := newFakeGraph(t, nil)
			fake.answer = func(call outlookCall, root string) (int, any) {
				next := link
				switch name {
				case "other path":
					next = strings.TrimSuffix(root, "/v1.0") + link
				case "with a user":
					next = strings.Replace(root, "http://", "http://"+link, 1) + "/me/messages"
				}
				return http.StatusOK, map[string]any{"value": []any{outlookMessage("m")}, "@odata.nextLink": next}
			}
			_, err := fake.run(t, map[string]any{"resource": "message", "operation": "getAll", "returnAll": true}, nil, engine.Request{})
			if err == nil || !strings.Contains(err.Error(), "outside Microsoft Graph") {
				t.Fatalf("Execute() error = %v, want the link refused", err)
			}
			if got := len(fake.received()); got != 1 {
				t.Fatalf("made %d requests, want only the first", got)
			}
		})
	}
}

func TestOutlookSearchIsQuotedAndRefusesADoubleQuote(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(outlookCall, string) (int, any) { return http.StatusOK, map[string]any{"value": []any{}} })
	search := func(term string) error {
		_, err := fake.run(t, map[string]any{
			"resource": "folderMessage", "operation": "getAll", "folderId": outlookRL("id", "inbox"), "limit": float64(5),
			"filtersUI": map[string]any{"values": map[string]any{"filterBy": "search", "search": term}},
		}, nil, engine.Request{})
		return err
	}
	if err := search("subject:invoice paid"); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.received()
	checkOutlookCalls(t, calls, "GET /v1.0/me/mailFolders/inbox/messages")
	if calls[0].Query.Get("$search") != `"subject:invoice paid"` || calls[0].Query.Get("$top") != "5" || calls[0].Query.Has("$filter") {
		t.Fatalf("query = %v, want the quoted search, $top=5 and no filter", calls[0].Query)
	}
	if err := search(`a" OR "b`); err == nil || !strings.Contains(err.Error(), "double quote") {
		t.Fatalf("Execute() error = %v, want a double quote refused", err)
	}
	if len(fake.received()) != 1 {
		t.Fatal("a refused search was sent")
	}
}

func TestOutlookUpdateMovesThenPatchesTheMovedMessage(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(call outlookCall, _ string) (int, any) {
		if strings.HasSuffix(call.Path, "/move") {
			return http.StatusCreated, map[string]any{"id": "moved-1"}
		}
		return http.StatusOK, map[string]any{"id": "moved-1", "isRead": true}
	})
	output, err := fake.run(t, map[string]any{
		"resource": "message", "operation": "update", "messageId": outlookRL("id", "orig-1"),
		"updateFields": map[string]any{
			"isRead": true, "categories": "Blue, Red", "importance": "High", "flag": "flagged",
			"folderId": outlookRL("url", "https://outlook.office365.com/mail/AQMk%2Ffolder"),
		},
	}, nil, engine.Request{})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.received()
	checkOutlookCalls(t, calls, "POST /v1.0/me/messages/orig-1/move", "PATCH /v1.0/me/messages/moved-1")
	if !reflect.DeepEqual(calls[0].Body, map[string]any{"destinationId": "AQMk/folder"}) {
		t.Fatalf("move body = %#v, want the folder ID from the link, decoded", calls[0].Body)
	}
	want := map[string]any{
		"isRead": true, "categories": []any{"Blue", "Red"}, "importance": "High", "flag": map[string]any{"flagStatus": "flagged"},
	}
	if !reflect.DeepEqual(calls[1].Body, want) {
		t.Fatalf("patch body = %#v, want %#v", calls[1].Body, want)
	}
	if output[0][0].JSON["isRead"] != true {
		t.Fatalf("output = %#v, want the patched message", output[0][0].JSON)
	}
}

func TestOutlookUpdateWithNothingToChangeSendsNothing(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, nil)
	_, err := fake.run(t, map[string]any{"resource": "message", "operation": "update", "messageId": "m1", "updateFields": map[string]any{}}, nil, engine.Request{})
	if err == nil || !strings.Contains(err.Error(), "no fields to update") || len(fake.received()) != 0 {
		t.Fatalf("Execute() error = %v with %d calls, want a refusal and no request", err, len(fake.received()))
	}
}

func TestOutlookMoveAndDeleteAnswerSuccess(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(call outlookCall, _ string) (int, any) {
		if call.Method == http.MethodDelete {
			return http.StatusNoContent, nil
		}
		return http.StatusCreated, map[string]any{"id": "new"}
	})
	moved, err := fake.run(t, map[string]any{
		"resource": "message", "operation": "move", "messageId": outlookRL("id", "m1"), "folderId": outlookRL("list", "archive"),
	}, nil, engine.Request{})
	if err != nil {
		t.Fatalf("move error = %v", err)
	}
	deleted, err := fake.run(t, map[string]any{"resource": "message", "operation": "delete", "messageId": outlookRL("id", "m1")}, nil, engine.Request{})
	if err != nil {
		t.Fatalf("delete error = %v", err)
	}
	calls := fake.received()
	checkOutlookCalls(t, calls, "POST /v1.0/me/messages/m1/move", "DELETE /v1.0/me/messages/m1")
	if !reflect.DeepEqual(calls[0].Body, map[string]any{"destinationId": "archive"}) {
		t.Fatalf("move body = %#v", calls[0].Body)
	}
	for _, output := range []workflow.NodeOutput{moved, deleted} {
		if !reflect.DeepEqual(output[0][0].JSON, map[string]any{"success": true}) {
			t.Fatalf("output = %#v, want success", output[0][0].JSON)
		}
	}
}

func TestOutlookReplyAllSendsAndAReplyToTheSenderCanStayADraft(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(call outlookCall, _ string) (int, any) {
		if strings.HasSuffix(call.Path, "/send") {
			return http.StatusAccepted, nil
		}
		return http.StatusCreated, map[string]any{"id": "reply-1", "isDraft": true}
	})
	output, err := fake.run(t, map[string]any{
		"resource": "message", "operation": "reply", "messageId": outlookRL("id", "m1"), "message": "Thanks!",
	}, nil, engine.Request{})
	if err != nil {
		t.Fatalf("reply all error = %v", err)
	}
	_, err = fake.run(t, map[string]any{
		"resource": "message", "operation": "reply", "messageId": outlookRL("id", "m2"), "message": "<p>Only you</p>",
		"replyToSenderOnly": true, "options": map[string]any{"saveAsDraft": true},
		"additionalFields": map[string]any{"ccRecipients": "boss@example.test", "bodyContentType": "html"},
	}, nil, engine.Request{})
	if err != nil {
		t.Fatalf("reply error = %v", err)
	}
	calls := fake.received()
	checkOutlookCalls(t, calls,
		"POST /v1.0/me/messages/m1/createReplyAll", "POST /v1.0/me/messages/reply-1/send",
		"POST /v1.0/me/messages/m2/createReply")
	if !reflect.DeepEqual(calls[0].Body, map[string]any{"comment": "Thanks!"}) {
		t.Fatalf("reply all body = %#v, want the message as the comment", calls[0].Body)
	}
	wantReply := map[string]any{"message": map[string]any{
		"body":         map[string]any{"content": "<p>Only you</p>", "contentType": "html"},
		"ccRecipients": []any{map[string]any{"emailAddress": map[string]any{"address": "boss@example.test"}}},
	}}
	if !reflect.DeepEqual(calls[2].Body, wantReply) {
		t.Fatalf("reply body = %#v, want %#v", calls[2].Body, wantReply)
	}
	if output[0][0].JSON["id"] != "reply-1" {
		t.Fatalf("output = %#v, want the created reply", output[0][0].JSON)
	}
}

func TestOutlookSendBuildsTheMessageWithAttachments(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(outlookCall, string) (int, any) { return http.StatusAccepted, nil })
	store := binaryStore(t)
	reference, err := store.Put("report.pdf", "application/pdf", bytes.NewReader([]byte("%PDF-1")))
	if err != nil {
		t.Fatal(err)
	}
	input := workflow.NodeInput{"main": {{JSON: map[string]any{"to": "ada@example.test"}, Binary: map[string]workflow.BinaryRef{"data": reference}}}}
	output, err := fake.run(t, map[string]any{
		"resource": "message", "operation": "send",
		"toRecipients": map[string]any{"mode": "expression", "value": "{{ $json.to }}, grace@example.test"},
		"subject":      "Report", "bodyContent": "See attached",
		"additionalFields": map[string]any{
			"bccRecipients": "audit@example.test", "bodyContentType": "Text", "saveToSentItems": false,
			"attachments":            map[string]any{"attachments": []any{map[string]any{"binaryPropertyName": "data"}}},
			"internetMessageHeaders": map[string]any{"headers": []any{map[string]any{"name": "X-Run", "value": "42"}}},
		},
	}, input, engine.Request{Binaries: store})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.received()
	checkOutlookCalls(t, calls, "POST /v1.0/me/sendMail")
	recipient := func(address string) any { return map[string]any{"emailAddress": map[string]any{"address": address}} }
	want := map[string]any{
		"saveToSentItems": false,
		"message": map[string]any{
			"subject":                "Report",
			"body":                   map[string]any{"content": "See attached", "contentType": "Text"},
			"toRecipients":           []any{recipient("ada@example.test"), recipient("grace@example.test")},
			"bccRecipients":          []any{recipient("audit@example.test")},
			"internetMessageHeaders": []any{map[string]any{"name": "X-Run", "value": "42"}},
			"attachments": []any{map[string]any{
				"@odata.type": "#microsoft.graph.fileAttachment", "name": "report.pdf", "contentType": "application/pdf",
				"contentBytes": base64.StdEncoding.EncodeToString([]byte("%PDF-1")),
			}},
		},
	}
	if !reflect.DeepEqual(calls[0].Body, want) {
		got, _ := json.MarshalIndent(calls[0].Body, "", " ")
		t.Fatalf("sendMail body = %s", got)
	}
	if !reflect.DeepEqual(output[0][0].JSON, map[string]any{"success": true}) {
		t.Fatalf("output = %#v", output[0][0].JSON)
	}

	if _, err := fake.run(t, map[string]any{"resource": "message", "operation": "send", "toRecipients": " , "}, nil, engine.Request{}); err == nil ||
		!strings.Contains(err.Error(), "toRecipients") || len(fake.received()) != 1 {
		t.Fatalf("send to no one: error = %v, want a refusal before any request", err)
	}
}

func TestOutlookDraftCreateThenSendWithNewRecipients(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(call outlookCall, _ string) (int, any) {
		if call.Method == http.MethodPost && call.Path == "/v1.0/me/messages" {
			return http.StatusCreated, map[string]any{"id": "draft-1", "isDraft": true}
		}
		return http.StatusAccepted, map[string]any{}
	})
	created, err := fake.run(t, map[string]any{
		"resource": "draft", "operation": "create", "subject": "Hello",
		"additionalFields": map[string]any{"toRecipients": "ada@example.test", "importance": "Low"},
	}, nil, engine.Request{})
	if err != nil {
		t.Fatalf("create error = %v", err)
	}
	if _, err := fake.run(t, map[string]any{
		"resource": "draft", "operation": "send", "draftId": outlookRL("id", "draft-1"), "to": "grace@example.test, ",
	}, nil, engine.Request{}); err != nil {
		t.Fatalf("send error = %v", err)
	}
	calls := fake.received()
	checkOutlookCalls(t, calls, "POST /v1.0/me/messages", "PATCH /v1.0/me/messages/draft-1", "POST /v1.0/me/messages/draft-1/send")
	wantDraft := map[string]any{
		"subject": "Hello", "importance": "Low", "body": map[string]any{"content": " "},
		"toRecipients": []any{map[string]any{"emailAddress": map[string]any{"address": "ada@example.test"}}},
	}
	if !reflect.DeepEqual(calls[0].Body, wantDraft) {
		t.Fatalf("draft body = %#v, want %#v", calls[0].Body, wantDraft)
	}
	if !reflect.DeepEqual(calls[1].Body, map[string]any{"toRecipients": []any{map[string]any{"emailAddress": map[string]any{"address": "grace@example.test"}}}}) {
		t.Fatalf("recipients patch = %#v", calls[1].Body)
	}
	if created[0][0].JSON["id"] != "draft-1" {
		t.Fatalf("create output = %#v", created[0][0].JSON)
	}
}

func TestOutlookFolderGetAllUnderAParent(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(outlookCall, string) (int, any) {
		return http.StatusOK, map[string]any{"value": []any{map[string]any{"id": "f1", "displayName": "Invoices"}}}
	})
	output, err := fake.run(t, map[string]any{
		"resource": "folder", "operation": "getAll", "limit": float64(10),
		"filters": map[string]any{"filter": "displayName eq 'Invoices'"},
		"options": map[string]any{"fields": []any{"displayName", "totalItemCount"}, "folderId": outlookRL("id", "inbox")},
	}, nil, engine.Request{})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.received()
	checkOutlookCalls(t, calls, "GET /v1.0/me/mailFolders/inbox/childFolders")
	if q := calls[0].Query; q.Get("$select") != "displayName,totalItemCount" || q.Get("$filter") != "displayName eq 'Invoices'" || q.Get("$top") != "10" {
		t.Fatalf("query = %v", q)
	}
	if len(output[0]) != 1 || output[0][0].JSON["displayName"] != "Invoices" {
		t.Fatalf("output = %#v", output[0])
	}
	if _, err := fake.run(t, map[string]any{"resource": "folder", "operation": "getAll", "options": map[string]any{"includeChildFolders": true}}, nil, engine.Request{}); err == nil ||
		!strings.Contains(err.Error(), "includeChildFolders") {
		t.Fatalf("includeChildFolders: error = %v, want it refused", err)
	}
}

func TestOutlookNamesGraphsErrorWithTheTokenScrubbed(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(call outlookCall, _ string) (int, any) {
		if strings.Contains(call.Path, "expired") {
			return http.StatusUnauthorized, map[string]any{"error": map[string]any{"code": "InvalidAuthenticationToken", "message": "Lifetime validation failed"}}
		}
		return http.StatusNotFound, map[string]any{"error": map[string]any{
			"code": "ErrorItemNotFound", "message": "The specified object was not found. token " + outlookToken,
		}}
	})
	_, err := fake.run(t, map[string]any{"resource": "message", "operation": "delete", "messageId": "gone"}, nil, engine.Request{})
	if err == nil || !strings.Contains(err.Error(), "answered 404 to deleting the message") || !strings.Contains(err.Error(), "(ErrorItemNotFound)") {
		t.Fatalf("Execute() error = %v, want the status, the action and Graph's code", err)
	}
	if strings.Contains(err.Error(), outlookToken) {
		t.Fatalf("error leaked the token: %v", err)
	}
	_, err = fake.run(t, map[string]any{"resource": "message", "operation": "get", "messageId": "expired"}, nil, engine.Request{})
	if err == nil || !strings.Contains(err.Error(), "press Connect again") {
		t.Fatalf("Execute() error = %v, want the reconnect hint on a 401", err)
	}
}

func TestOutlookDoesNotFollowARedirectOnAWrite(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, nil)
	fake.answer = func(call outlookCall, root string) (int, any) {
		if call.Method == http.MethodPatch {
			return http.StatusFound, map[string]any{}
		}
		return http.StatusOK, outlookMessage("m1")
	}
	_, err := fake.run(t, map[string]any{"resource": "message", "operation": "update", "messageId": "m1", "updateFields": map[string]any{"isRead": true}}, nil, engine.Request{})
	if err == nil || !strings.Contains(err.Error(), "302") {
		t.Fatalf("Execute() error = %v, want the redirect reported", err)
	}
	if calls := fake.received(); len(calls) != 1 {
		t.Fatalf("made %d requests, want the PATCH alone", len(calls))
	}
}

func TestOutlookHoldsTheTokenToTheCredentialsHosts(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, nil)
	_, err := fake.run(t, map[string]any{"resource": "message", "operation": "delete", "messageId": "m1"}, nil,
		engine.Request{Credentials: fake.credential(nil, "graph.microsoft.com", "login.microsoftonline.com")})
	if err == nil || !strings.Contains(err.Error(), "not allowed for host") {
		t.Fatalf("Execute() error = %v, want the host refused", err)
	}
	if len(fake.received()) != 0 {
		t.Fatal("a request reached a host the credential does not allow")
	}
}

func TestOutlookSharedMailboxAddressesTheUser(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(outlookCall, string) (int, any) { return http.StatusNoContent, nil })
	if _, err := fake.run(t, map[string]any{"resource": "message", "operation": "delete", "messageId": "m1"}, nil,
		engine.Request{Credentials: fake.credential(map[string]string{"useShared": "true", "userPrincipalName": "sales@example.test"})}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	checkOutlookCalls(t, fake.received(), "DELETE /v1.0/users/sales@example.test/messages/m1")
	for _, principal := range []string{"", "../me", "sales@example.test/messages", "a%2Fb"} {
		_, err := fake.run(t, map[string]any{"resource": "message", "operation": "delete", "messageId": "m1"}, nil,
			engine.Request{Credentials: fake.credential(map[string]string{"useShared": "true", "userPrincipalName": principal})})
		if err == nil || !strings.Contains(err.Error(), "user principal name") {
			t.Fatalf("principal %q: error = %v, want it refused", principal, err)
		}
	}
	if len(fake.received()) != 1 {
		t.Fatal("a refused shared mailbox was addressed")
	}
}

func TestOutlookResolvesTheMessageIDPerItem(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(outlookCall, string) (int, any) { return http.StatusNoContent, nil })
	input := workflow.NodeInput{"main": {
		{JSON: map[string]any{"id": "first"}, Paired: &workflow.PairedItem{ItemIndex: 0}},
		{JSON: map[string]any{"id": "second"}, Paired: &workflow.PairedItem{ItemIndex: 1}},
	}}
	output, err := fake.run(t, map[string]any{
		"resource": "message", "operation": "delete", "messageId": outlookRL("id", "={{ $json.id }}"),
	}, input, engine.Request{})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	checkOutlookCalls(t, fake.received(), "DELETE /v1.0/me/messages/first", "DELETE /v1.0/me/messages/second")
	if len(output[0]) != 2 || output[0][1].Paired == nil || output[0][1].Paired.ItemIndex != 1 {
		t.Fatalf("output = %#v, want one item per input, paired", output[0])
	}
}

// outlookAttachmentGraph answers like Graph: the attachment listing carries
// each file's bytes inline unless $select leaves contentBytes out, and a file
// attachment's $value is its bytes.
func outlookAttachmentGraph(files map[string]string) func(call outlookCall, _ string) (int, any) {
	return func(call outlookCall, _ string) (int, any) {
		switch {
		case strings.HasSuffix(call.Path, "/$value"):
			id := strings.TrimSuffix(strings.TrimPrefix(call.Path, "/v1.0/me/messages/m1/attachments/"), "/$value")
			contents, found := files[id]
			if !found {
				return http.StatusNotFound, map[string]any{"error": map[string]any{"code": "ErrorItemNotFound"}}
			}
			return http.StatusOK, contents
		case strings.HasSuffix(call.Path, "/attachments"):
			inline := !strings.Contains(call.Query.Get("$select"), "id")
			value := []any{}
			for _, id := range []string{"a1", "a2"} {
				if contents, found := files[id]; found {
					entry := map[string]any{"@odata.type": "#microsoft.graph.fileAttachment", "id": id, "name": id + ".txt",
						"contentType": "text/plain", "size": len(contents)}
					if inline {
						entry["contentBytes"] = base64.StdEncoding.EncodeToString([]byte(contents))
					}
					value = append(value, entry)
				}
			}
			value = append(value,
				map[string]any{"@odata.type": "#microsoft.graph.itemAttachment", "id": "i1", "name": "Meeting", "contentType": "message/rfc822"},
				map[string]any{"@odata.type": "#microsoft.graph.referenceAttachment", "id": "r1", "name": "Plan.docx"})
			return http.StatusOK, map[string]any{"value": value}
		}
		message := outlookMessage("m1")
		message["hasAttachments"] = true
		return http.StatusOK, message
	}
}

func TestOutlookDownloadsAttachmentsIntoTheBinaryStore(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, outlookAttachmentGraph(map[string]string{"a1": "hello", "a2": "world"}))
	store := binaryStore(t)
	output, err := fake.run(t, map[string]any{
		"resource": "message", "operation": "get", "messageId": "m1", "output": "fields", "fields": []any{"subject"},
		"options": map[string]any{"downloadAttachments": true, "attachmentsPrefix": "file_"},
	}, nil, engine.Request{Binaries: store})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.received()
	checkOutlookCalls(t, calls, "GET /v1.0/me/messages/m1", "GET /v1.0/me/messages/m1/attachments",
		"GET /v1.0/me/messages/m1/attachments/a1/$value", "GET /v1.0/me/messages/m1/attachments/a2/$value")
	if calls[0].Query.Get("$select") != "subject,hasAttachments" {
		t.Fatalf("$select = %q, want hasAttachments added", calls[0].Query.Get("$select"))
	}
	if got := calls[1].Query.Get("$select"); got != "id,name,contentType,size" {
		t.Fatalf("attachment listing $select = %q, want the files named without their bytes", got)
	}
	binaries := output[0][0].Binary
	if len(binaries) != 2 {
		t.Fatalf("binaries = %#v, want the two files alone", binaries)
	}
	for key, want := range map[string]string{"file_0": "hello", "file_1": "world"} {
		reference, present := binaries[key]
		if !present {
			t.Fatalf("binaries = %#v, want %s", binaries, key)
		}
		body, _, err := store.Get(reference.ID)
		if err != nil {
			t.Fatal(err)
		}
		contents, _ := io.ReadAll(body)
		_ = body.Close()
		if string(contents) != want {
			t.Fatalf("%s = %q, want %q", key, contents, want)
		}
	}
	skipped, _ := output[0][0].JSON["skippedAttachments"].([]any)
	if len(skipped) != 2 || mapOf(skipped[0])["name"] != "Meeting" || mapOf(skipped[1])["name"] != "Plan.docx" ||
		!strings.Contains(textOf(mapOf(skipped[0])["reason"]), "not a file") {
		t.Fatalf("skippedAttachments = %#v, want the item and the reference attachment named with why", output[0][0].JSON["skippedAttachments"])
	}
}

// An attachment larger than the response limit a JSON answer is read under is
// still downloaded, a file at a time into the binary store; one larger than
// the store takes fails naming binary.max_bytes.
func TestOutlookDownloadsAnAttachmentPastTheResponseLimit(t *testing.T) {
	t.Parallel()
	large := strings.Repeat("x", 64<<10)
	fake := newFakeGraph(t, outlookAttachmentGraph(map[string]string{"a1": large}))
	policy := sheetsPolicy(t, strings.TrimPrefix(fake.server.URL, "http://"))
	policy.MaxResponseBytes = 8 << 10
	executor := nodes.NewMicrosoftOutlookExecutorAt(policy, fake.server.URL+"/v1.0")
	run := func(store engine.BinaryStore) (workflow.NodeOutput, error) {
		return executor.Execute(context.Background(), chatIR(nodes.MicrosoftOutlookNodeType, nodes.MicrosoftOutlookCredentialType, map[string]any{
			"resource": "message", "operation": "get", "messageId": "m1", "output": "raw",
			"options": map[string]any{"downloadAttachments": true},
		}), oneItem(), engine.Request{Credentials: fake.credential(nil), Binaries: store})
	}
	store := binaryStore(t)
	output, err := run(store)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	reference := output[0][0].Binary["attachment_0"]
	body, _, err := store.Get(reference.ID)
	if err != nil {
		t.Fatal(err)
	}
	contents, _ := io.ReadAll(body)
	_ = body.Close()
	if string(contents) != large {
		t.Fatalf("stored %d bytes, want the attachment's %d", len(contents), len(large))
	}

	small, err := binary.NewFileStore(t.TempDir(), 16<<10)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := run(binary.For(small, "tenant-a", "exec-1")); err == nil || !strings.Contains(err.Error(), "binary.max_bytes") {
		t.Fatalf("Execute() error = %v, want the per-file bound named", err)
	}
}

func TestOutlookRefusesAnUnsupportedOperationAtRunTime(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, nil)
	for _, parameters := range []map[string]any{
		{"resource": "event", "operation": "create"},
		{"resource": "message", "operation": "sendAndWait"},
		{"resource": "draft", "operation": "delete"},
	} {
		if _, err := fake.run(t, parameters, nil, engine.Request{}); err == nil || !strings.Contains(err.Error(), "does not implement") {
			t.Fatalf("%v: error = %v, want a refusal", parameters, err)
		}
	}
	if len(fake.received()) != 0 {
		t.Fatal("an unsupported operation sent a request")
	}
}

// A field the update refuses fails before the move, so the message is not
// left in its new folder with the rest unapplied.
func TestOutlookUpdateRefusesABadFieldBeforeMoving(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(outlookCall, string) (int, any) { return http.StatusCreated, map[string]any{"id": "moved-1"} })
	_, err := fake.run(t, map[string]any{
		"resource": "message", "operation": "update", "messageId": "m1",
		"updateFields": map[string]any{"folderId": outlookRL("id", "archive"), "importance": "Urgent"},
	}, nil, engine.Request{})
	if err == nil || !strings.Contains(err.Error(), "importance") {
		t.Fatalf("Execute() error = %v, want the importance refused", err)
	}
	if calls := fake.received(); len(calls) != 0 {
		t.Fatalf("made %d requests, want none before the fields were checked", len(calls))
	}
}

// A reply to everyone takes its attachments and other fields like a reply to
// the sender: the fields ride in createReplyAll's message beside the comment,
// and each file is added to the draft before it is sent.
func TestOutlookReplyAllCarriesAttachmentsAndFields(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(call outlookCall, _ string) (int, any) {
		if strings.HasSuffix(call.Path, "/send") {
			return http.StatusAccepted, nil
		}
		return http.StatusCreated, map[string]any{"id": "reply-1", "isDraft": true}
	})
	store := binaryStore(t)
	reference, err := store.Put("notes.txt", "text/plain", bytes.NewReader([]byte("minutes")))
	if err != nil {
		t.Fatal(err)
	}
	input := workflow.NodeInput{"main": {{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": reference}}}}
	if _, err := fake.run(t, map[string]any{
		"resource": "message", "operation": "reply", "messageId": outlookRL("id", "m1"), "message": "See attached",
		"additionalFields": map[string]any{
			"ccRecipients": "boss@example.test",
			"attachments":  map[string]any{"attachments": []any{map[string]any{"binaryPropertyName": "data"}}},
		},
	}, input, engine.Request{Binaries: store}); err != nil {
		t.Fatalf("reply all error = %v", err)
	}
	calls := fake.received()
	checkOutlookCalls(t, calls, "POST /v1.0/me/messages/m1/createReplyAll",
		"POST /v1.0/me/messages/reply-1/attachments", "POST /v1.0/me/messages/reply-1/send")
	wantReply := map[string]any{"comment": "See attached", "message": map[string]any{
		"ccRecipients": []any{map[string]any{"emailAddress": map[string]any{"address": "boss@example.test"}}},
	}}
	if !reflect.DeepEqual(calls[0].Body, wantReply) {
		t.Fatalf("createReplyAll body = %#v, want %#v", calls[0].Body, wantReply)
	}
	wantAttachment := map[string]any{
		"@odata.type": "#microsoft.graph.fileAttachment", "name": "notes.txt", "contentType": "text/plain",
		"contentBytes": base64.StdEncoding.EncodeToString([]byte("minutes")),
	}
	if !reflect.DeepEqual(calls[1].Body, wantAttachment) {
		t.Fatalf("attachment body = %#v, want %#v", calls[1].Body, wantAttachment)
	}

	// Graph takes no body beside the comment, so one given is refused.
	_, err = fake.run(t, map[string]any{
		"resource": "message", "operation": "reply", "messageId": "m1", "message": "Hi",
		"additionalFields": map[string]any{"bodyContent": "Other"},
	}, nil, engine.Request{})
	if err == nil || !strings.Contains(err.Error(), "bodyContent") || len(fake.received()) != 3 {
		t.Fatalf("reply all with a body: error = %v, want it refused before any request", err)
	}
}
