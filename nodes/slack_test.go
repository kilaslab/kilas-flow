package nodes_test

// The Slack node's read operations, message search and its OAuth2
// credential, against in-process stand-ins only. The post, update and history
// basics are in chatops_test.go beside the other chat-ops nodes.

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func slackBot(stub *chatStub) engine.Request {
	return engine.Request{Credentials: chatCredentials{"cred": scopedTo(stub, nodes.SlackCredentialType, map[string]string{"accessToken": "xoxb-1"})}}
}

func slackOAuth(stub *chatStub, fields map[string]string) engine.Request {
	return engine.Request{Credentials: chatCredentials{"cred": scopedTo(stub, nodes.SlackOAuthCredentialType, fields)}}
}

func TestSlackReadsAMemberTheirPresenceAndTheirProfile(t *testing.T) {
	t.Parallel()
	stub := newChatStub(t, func(call chatCall) (int, string) {
		switch call.Path {
		case "/users.info":
			return http.StatusOK, `{"ok":true,"user":{"id":"U1","name":"ada"}}`
		case "/users.getPresence":
			return http.StatusOK, `{"ok":true,"presence":"active","online":true}`
		case "/users.profile.get":
			return http.StatusOK, `{"ok":true,"profile":{"real_name":"Ada Lovelace"}}`
		}
		return http.StatusNotFound, `{}`
	})
	executor := nodes.NewSlackExecutorAt(stub.policy(t), stub.URL)
	for operation, want := range map[string]struct {
		path, key, value string
	}{
		"info":        {"/users.info", "name", "ada"},
		"getPresence": {"/users.getPresence", "presence", "active"},
		"getProfile":  {"/users.profile.get", "real_name", "Ada Lovelace"},
	} {
		output, err := executor.Execute(context.Background(), chatIR(nodes.SlackNodeType, nodes.SlackCredentialType, map[string]any{
			"resource": "user", "operation": operation,
			"user":    map[string]any{"__rl": true, "mode": "id", "value": "U1"},
			"options": map[string]any{"include_labels": true},
		}), oneItem(), slackBot(stub))
		if err != nil {
			t.Fatalf("%s: Execute() error = %v", operation, err)
		}
		if got := output[0][0].JSON[want.key]; got != want.value {
			t.Errorf("%s: item = %#v, want %s = %q", operation, output[0][0].JSON, want.key, want.value)
		}
		calls := stub.received()
		call := calls[len(calls)-1]
		if call.Method != http.MethodGet || call.Path != want.path || call.Query.Get("user") != "U1" || call.Authorization != "Bearer xoxb-1" {
			t.Errorf("%s: called %s %s %v with %q", operation, call.Method, call.Path, call.Query, call.Authorization)
		}
		if (call.Query.Get("include_labels") == "true") != (operation == "getProfile") {
			t.Errorf("%s: include_labels = %q, want it on the profile read alone", operation, call.Query.Get("include_labels"))
		}
	}

	// A member is read by ID; a username is refused before anything is sent.
	before := len(stub.received())
	_, err := executor.Execute(context.Background(), chatIR(nodes.SlackNodeType, nodes.SlackCredentialType, map[string]any{
		"resource": "user", "operation": "info", "user": map[string]any{"__rl": true, "mode": "username", "value": "ada"},
	}), oneItem(), slackBot(stub))
	if err == nil || !strings.Contains(err.Error(), "by ID") || len(stub.received()) != before {
		t.Fatalf("Execute(username) error = %v, want a refusal that sends nothing", err)
	}
}

// Get Many follows users.list's cursor up to the limit, and to the end with
// Return All, one item a member.
func TestSlackListsMembersByCursorUpToTheLimit(t *testing.T) {
	t.Parallel()
	stub := newChatStub(t, func(call chatCall) (int, string) {
		if call.Query.Get("cursor") == "" {
			return http.StatusOK, `{"ok":true,"members":[{"id":"U1"},{"id":"U2"}],"response_metadata":{"next_cursor":"dXNlcjpVMg=="}}`
		}
		return http.StatusOK, `{"ok":true,"members":[{"id":"U3"}],"response_metadata":{"next_cursor":""}}`
	})
	executor := nodes.NewSlackExecutorAt(stub.policy(t), stub.URL)

	limited, err := executor.Execute(context.Background(), chatIR(nodes.SlackNodeType, nodes.SlackCredentialType, map[string]any{
		"resource": "user", "operation": "getAll", "limit": 2.0,
	}), oneItem(), slackBot(stub))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(limited[0]) != 2 || len(stub.received()) != 1 {
		t.Fatalf("limited = %d members after %d calls, want 2 after 1", len(limited[0]), len(stub.received()))
	}
	if first := stub.received()[0]; first.Path != "/users.list" || first.Method != http.MethodGet || first.Query.Get("limit") != "2" {
		t.Fatalf("first call = %s %s %v", first.Method, first.Path, first.Query)
	}

	all, err := executor.Execute(context.Background(), chatIR(nodes.SlackNodeType, nodes.SlackCredentialType, map[string]any{
		"resource": "user", "operation": "getAll", "returnAll": true,
	}), oneItem(), slackBot(stub))
	if err != nil {
		t.Fatalf("Execute(returnAll) error = %v", err)
	}
	calls := stub.received()
	if len(all[0]) != 3 || all[0][2].JSON["id"] != "U3" {
		t.Fatalf("all = %#v, want the three members", all[0])
	}
	if last := calls[len(calls)-1]; last.Query.Get("cursor") != "dXNlcjpVMg==" || last.Query.Get("limit") != "200" {
		t.Fatalf("second page query = %v, want Slack's cursor and a full page", last.Query)
	}
}

// Replies reads conversations.replies for the thread's parent timestamp,
// with the filters and the cursor, the parent first.
func TestSlackReadsAThreadsRepliesByCursor(t *testing.T) {
	t.Parallel()
	stub := newChatStub(t, func(call chatCall) (int, string) {
		if call.Query.Get("cursor") == "" {
			return http.StatusOK, `{"ok":true,"messages":[{"ts":"1663233118.856619","text":"parent"},{"ts":"1663233119.000100","text":"one"}],"has_more":true,"response_metadata":{"next_cursor":"bmV4dA=="}}`
		}
		return http.StatusOK, `{"ok":true,"messages":[{"ts":"1663233120.000100","text":"two"}],"has_more":false}`
	})
	executor := nodes.NewSlackExecutorAt(stub.policy(t), stub.URL)
	output, err := executor.Execute(context.Background(), chatIR(nodes.SlackNodeType, nodes.SlackCredentialType, map[string]any{
		"resource": "channel", "operation": "replies",
		"channelId": map[string]any{"__rl": true, "mode": "id", "value": "C0123456789"},
		"ts":        1663233118.856619, "returnAll": true,
		"filters": map[string]any{"oldest": "1663233000.000000", "inclusive": true},
	}), oneItem(), slackBot(stub))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(output[0]) != 3 || output[0][0].JSON["text"] != "parent" || output[0][2].JSON["text"] != "two" {
		t.Fatalf("replies = %#v, want the parent and both replies in order", output[0])
	}
	calls := stub.received()
	if len(calls) != 2 || calls[0].Path != "/conversations.replies" || calls[0].Method != http.MethodGet {
		t.Fatalf("calls = %#v, want two reads of conversations.replies", calls)
	}
	for key, want := range map[string]string{"channel": "C0123456789", "ts": "1663233118.856619", "oldest": "1663233000.000000", "inclusive": "true"} {
		if calls[0].Query.Get(key) != want {
			t.Errorf("query %s = %q, want %q", key, calls[0].Query.Get(key), want)
		}
	}
	if calls[1].Query.Get("cursor") != "bmV4dA==" || calls[1].Query.Get("ts") != "1663233118.856619" {
		t.Errorf("second query = %v, want the cursor beside the thread", calls[1].Query)
	}

	_, err = executor.Execute(context.Background(), chatIR(nodes.SlackNodeType, nodes.SlackCredentialType, map[string]any{
		"resource": "channel", "operation": "replies", "channelId": "C0123456789",
	}), oneItem(), slackBot(stub))
	if err == nil || !strings.Contains(err.Error(), "parent message") {
		t.Fatalf("Execute(no ts) error = %v, want the missing thread timestamp named", err)
	}
}

// A history bound with no offset is a time in the workflow's zone, as in every
// other date the workflow reads.
func TestSlackHistoryBoundsAreInTheWorkflowsZone(t *testing.T) {
	t.Parallel()
	stub := newChatStub(t, func(chatCall) (int, string) { return http.StatusOK, `{"ok":true,"messages":[]}` })
	request := slackBot(stub)
	request.Workflow.Timezone = "Asia/Jakarta"
	_, err := nodes.NewSlackExecutorAt(stub.policy(t), stub.URL).Execute(context.Background(), chatIR(nodes.SlackNodeType, nodes.SlackCredentialType, map[string]any{
		"resource": "channel", "operation": "history", "channelId": "C0123456789",
		"filters": map[string]any{"oldest": "2026-12-26T07:00:00", "latest": "2026-12-26T01:00:00Z"},
	}), oneItem(), request)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	query := stub.received()[0].Query
	if query.Get("oldest") != "1798243200.000000" || query.Get("latest") != "1798246800.000000" {
		t.Errorf("bounds = %s to %s, want midnight and one o'clock UTC", query.Get("oldest"), query.Get("latest"))
	}
}

// Message search goes to search.messages with the OAuth credential's user
// token, never its bot token, pages by Slack's page number up to the limit,
// and writes the channels and the sort the way Slack's search reads them.
func TestSlackSearchSendsTheUserTokenAndPagesToTheLimit(t *testing.T) {
	t.Parallel()
	stub := newChatStub(t, func(call chatCall) (int, string) {
		page := call.Query.Get("page")
		return http.StatusOK, fmt.Sprintf(`{"ok":true,"query":"deploy","messages":{"total":5,"paging":{"count":2,"total":5,"page":%s,"pages":3},`+
			`"matches":[{"ts":"%s.1","text":"a"},{"ts":"%s.2","text":"b"}]}}`, page, page, page)
	})
	executor := nodes.NewSlackExecutorAt(stub.policy(t), stub.URL)
	output, err := executor.Execute(context.Background(), chatIR(nodes.SlackNodeType, nodes.SlackOAuthCredentialType, map[string]any{
		"authentication": "oAuth2", "resource": "message", "operation": "search",
		"query": "deploy", "sort": "asc", "limit": 3.0,
		"options": map[string]any{"searchChannel": []any{"general", "C0123456789"}},
	}), oneItem(), slackOAuth(stub, map[string]string{"access_token": "xoxb-bot", "user_access_token": "xoxp-user"}))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(output[0]) != 3 || output[0][2].JSON["ts"] != "2.1" {
		t.Fatalf("matches = %#v, want the first three", output[0])
	}
	calls := stub.received()
	if len(calls) != 2 {
		t.Fatalf("calls = %d, want two pages", len(calls))
	}
	for index, call := range calls {
		if call.Method != http.MethodGet || call.Path != "/search.messages" || call.Authorization != "Bearer xoxp-user" {
			t.Fatalf("call %d = %s %s with %q, want search.messages with the user token", index, call.Method, call.Path, call.Authorization)
		}
		if call.Query.Get("query") != "deploy in:#general in:<#C0123456789>" || call.Query.Get("sort") != "timestamp" || call.Query.Get("sort_dir") != "asc" {
			t.Fatalf("call %d query = %v", index, call.Query)
		}
	}
	if calls[0].Query.Get("count") != "3" || calls[0].Query.Get("page") != "1" || calls[1].Query.Get("count") != "3" || calls[1].Query.Get("page") != "2" {
		t.Fatalf("paging = %v then %v, want pages of one size, since Slack counts its pages in it", calls[0].Query, calls[1].Query)
	}

	// Relevance is Slack's score sort; Return All stops at the last page.
	all, err := executor.Execute(context.Background(), chatIR(nodes.SlackNodeType, nodes.SlackOAuthCredentialType, map[string]any{
		"authentication": "oAuth2", "resource": "message", "operation": "search", "query": "deploy", "sort": "relevance", "returnAll": true,
	}), oneItem(), slackOAuth(stub, map[string]string{"access_token": "xoxb-bot", "user_access_token": "xoxp-user"}))
	if err != nil {
		t.Fatalf("Execute(returnAll) error = %v", err)
	}
	calls = stub.received()[2:]
	if len(all[0]) != 6 || len(calls) != 3 || calls[0].Query.Get("sort") != "score" || calls[0].Query.Has("sort_dir") || calls[0].Query.Get("count") != "100" {
		t.Fatalf("Return all = %d matches over %d calls (%v), want all three pages sorted by score", len(all[0]), len(calls), calls[0].Query)
	}
}

// Slack refuses a search made with a bot token with not_allowed_token_type,
// and the node says what token search needs. An OAuth credential that holds
// no user token is refused before anything is sent.
func TestSlackSearchExplainsTheTokenItNeeds(t *testing.T) {
	t.Parallel()
	stub := newChatStub(t, func(chatCall) (int, string) {
		return http.StatusOK, `{"ok":false,"error":"not_allowed_token_type"}`
	})
	executor := nodes.NewSlackExecutorAt(stub.policy(t), stub.URL)
	parameters := map[string]any{"resource": "message", "operation": "search", "query": "deploy"}

	_, err := executor.Execute(context.Background(), chatIR(nodes.SlackNodeType, nodes.SlackCredentialType, parameters), oneItem(), slackBot(stub))
	if err == nil || !strings.Contains(err.Error(), "not_allowed_token_type") || !strings.Contains(err.Error(), "user token") ||
		!strings.Contains(err.Error(), "search:read") {
		t.Fatalf("Execute(bot token) error = %v, want Slack's code and the token search needs", err)
	}
	if strings.Contains(err.Error(), "xoxb-1") {
		t.Fatalf("the error carries the token: %v", err)
	}

	before := len(stub.received())
	oauth := map[string]any{"authentication": "oAuth2", "resource": "message", "operation": "search", "query": "deploy"}
	_, err = executor.Execute(context.Background(), chatIR(nodes.SlackNodeType, nodes.SlackOAuthCredentialType, oauth), oneItem(),
		slackOAuth(stub, map[string]string{"access_token": "xoxb-bot"}))
	if err == nil || !strings.Contains(err.Error(), "user token") || !strings.Contains(err.Error(), "User scopes") {
		t.Fatalf("Execute(no user token) error = %v, want the missing user token named", err)
	}
	if len(stub.received()) != before {
		t.Fatal("a search with no user token was sent")
	}
}

// Every other operation sends the OAuth credential's bot token, never its
// user token, and the attachment fields n8n wraps in `item` reach Slack as a
// list.
func TestSlackOAuthPostsWithTheBotTokenAndUnwrapsAttachmentFields(t *testing.T) {
	t.Parallel()
	stub := newChatStub(t, slackOK)
	executor := nodes.NewSlackExecutorAt(stub.policy(t), stub.URL)
	_, err := executor.Execute(context.Background(), chatIR(nodes.SlackNodeType, nodes.SlackOAuthCredentialType, map[string]any{
		"authentication": "oAuth2", "resource": "message", "operation": "post",
		"channelId": map[string]any{"__rl": true, "mode": "id", "value": "C0123456789"}, "messageType": "attachment", "text": "fallback",
		"attachments": []any{map[string]any{"color": "#36a64f", "title": "Build",
			"fields": map[string]any{"item": []any{map[string]any{"title": "Status", "value": "green", "short": true}}}}},
	}), oneItem(), slackOAuth(stub, map[string]string{"access_token": "xoxb-bot", "user_access_token": "xoxp-user"}))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	call := stub.received()[0]
	if call.Path != "/chat.postMessage" || call.Authorization != "Bearer xoxb-bot" {
		t.Fatalf("called %s with %q, want chat.postMessage with the bot token", call.Path, call.Authorization)
	}
	attachments, _ := call.Body["attachments"].([]any)
	first, _ := attachments[0].(map[string]any)
	fields, _ := first["fields"].([]any)
	if len(attachments) != 1 || first["color"] != "#36a64f" || len(fields) != 1 || fields[0].(map[string]any)["value"] != "green" || call.Body["text"] != "fallback" {
		t.Fatalf("body = %#v, want the attachment with its fields as a list and the fallback text", call.Body)
	}
}

// rateLimitedSlack answers 429 with Retry-After the first times it is
// called, then ok.
func rateLimitedSlack(t *testing.T, limited int, retryAfter string) (*chatStub, func() int) {
	t.Helper()
	var mu sync.Mutex
	calls := 0
	stub := &chatStub{}
	stub.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		current := calls
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if current <= limited {
			w.Header().Set("Retry-After", retryAfter)
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"ok":false,"error":"ratelimited"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"user":{"id":"U1"}}`))
	}))
	t.Cleanup(stub.Close)
	return stub, func() int { mu.Lock(); defer mu.Unlock(); return calls }
}

// A call Slack rate limits is sent again after the Retry-After it names, a
// bounded number of times; a wait past the node's bound, or a limit that
// outlasts the retries, fails the run and names the wait.
func TestSlackWaitsOutARateLimit(t *testing.T) {
	t.Parallel()
	parameters := map[string]any{"resource": "user", "operation": "info", "user": "U1"}
	run := func(stub *chatStub) ([]time.Duration, workflow.NodeOutput, error) {
		var waits []time.Duration
		executor := nodes.NewSlackExecutorAt(stub.policy(t), stub.URL).WithSleep(func(_ context.Context, wait time.Duration) error {
			waits = append(waits, wait)
			return nil
		})
		output, err := executor.Execute(context.Background(), chatIR(nodes.SlackNodeType, nodes.SlackCredentialType, parameters), oneItem(), slackBot(stub))
		return waits, output, err
	}

	stub, calls := rateLimitedSlack(t, 2, "7")
	waits, output, err := run(stub)
	if err != nil || output[0][0].JSON["id"] != "U1" {
		t.Fatalf("Execute() = %v, %v, want the answer after the limit passed", output, err)
	}
	if len(waits) != 2 || waits[0] != 7*time.Second || calls() != 3 {
		t.Fatalf("waits = %v over %d calls, want two 7s waits and three calls", waits, calls())
	}

	stub, calls = rateLimitedSlack(t, 10, "1")
	waits, _, err = run(stub)
	if err == nil || !strings.Contains(err.Error(), "rate limiting") || !strings.Contains(err.Error(), "1 seconds") || len(waits) != 3 || calls() != 4 {
		t.Fatalf("Execute() error = %v after %d waits and %d calls, want a failure naming the wait after three retries", err, len(waits), calls())
	}

	stub, calls = rateLimitedSlack(t, 1, "3600")
	waits, _, err = run(stub)
	if err == nil || !strings.Contains(err.Error(), "3600 seconds") || len(waits) != 0 || calls() != 1 {
		t.Fatalf("Execute() error = %v after %d waits, want an hour's wait refused at once", err, len(waits))
	}
}

// A run that is cancelled while it waits out a rate limit stops.
func TestSlackRateLimitWaitEndsWithTheRun(t *testing.T) {
	t.Parallel()
	stub, _ := rateLimitedSlack(t, 5, "30")
	ctx, cancel := context.WithCancel(context.Background())
	executor := nodes.NewSlackExecutorAt(stub.policy(t), stub.URL).WithSleep(func(ctx context.Context, _ time.Duration) error {
		cancel()
		return ctx.Err()
	})
	_, err := executor.Execute(ctx, chatIR(nodes.SlackNodeType, nodes.SlackCredentialType, map[string]any{
		"resource": "user", "operation": "info", "user": "U1",
	}), oneItem(), slackBot(stub))
	if err == nil {
		t.Fatal("a cancelled run went on after a rate limit")
	}
}

// The OAuth credential's tokens go to Slack's host alone, the user token
// included, which the node places itself.
func TestSlackUserTokenIsConfinedToTheCredentialsHost(t *testing.T) {
	t.Parallel()
	stub := newChatStub(t, slackOK)
	unscoped := engine.Request{Credentials: chatCredentials{"cred": {Name: "Slack", Type: nodes.SlackOAuthCredentialType,
		Fields: map[string]string{"access_token": "xoxb-bot", "user_access_token": "xoxp-user"}}}}
	_, err := nodes.NewSlackExecutorAt(stub.policy(t), stub.URL).Execute(context.Background(), chatIR(nodes.SlackNodeType, nodes.SlackOAuthCredentialType, map[string]any{
		"authentication": "oAuth2", "resource": "message", "operation": "search", "query": "deploy",
	}), oneItem(), unscoped)
	if err == nil || !strings.Contains(err.Error(), "not allowed for host") || strings.Contains(err.Error(), "xoxp-user") {
		t.Fatalf("Execute() error = %v, want the credential's slack.com scope to refuse the stand-in", err)
	}
	if len(stub.received()) != 0 {
		t.Fatal("the user token left the process")
	}
}
