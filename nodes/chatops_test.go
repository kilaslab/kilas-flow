package nodes_test

// The Slack, Discord and WhatsApp nodes against in-process stand-ins
// (FEAT-wzfz3d). A file of its own: the closest existing tests are
// google_test.go's, whose stub and credential are Google's and which reach
// the stub by allowing every private network. These grant the one endpoint.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// chatCall is one request a stand-in received.
type chatCall struct {
	Method        string
	Path          string
	Query         url.Values
	Authorization string
	Body          map[string]any
}

// chatStub is a vendor API stand-in that records what it was sent.
type chatStub struct {
	*httptest.Server
	mu    sync.Mutex
	calls []chatCall
}

// newChatStub answers every request with what answer returns for it.
func newChatStub(t *testing.T, answer func(call chatCall) (int, string)) *chatStub {
	t.Helper()
	stub := &chatStub{}
	stub.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := chatCall{Method: r.Method, Path: r.URL.Path, Query: r.URL.Query(), Authorization: r.Header.Get("Authorization")}
		if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
			_ = json.Unmarshal(raw, &call.Body)
		}
		stub.mu.Lock()
		stub.calls = append(stub.calls, call)
		stub.mu.Unlock()
		status, body := answer(call)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(stub.Close)
	return stub
}

func (stub *chatStub) received() []chatCall {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	return append([]chatCall(nil), stub.calls...)
}

// policy is the default egress policy with this one stand-in granted, never
// allow_private_networks.
func (stub *chatStub) policy(t *testing.T) safehttp.Policy {
	t.Helper()
	policy := safehttp.DefaultPolicy()
	if policy.AllowPrivateNetworks {
		t.Fatal("the default policy allows private networks, which would make these tests prove nothing")
	}
	policy.AllowedPrivateEndpoints = []string{strings.TrimPrefix(stub.URL, "http://")}
	return policy
}

// chatCredentials resolves credentials by ID. A credential with no domains of
// its own carries its type's default scope, as a stored one does.
type chatCredentials map[string]engine.Credential

func (credentials chatCredentials) ResolveCredential(_ context.Context, id string) (engine.Credential, error) {
	credential := credentials[id]
	credential.ID = id
	return credential, nil
}

// scopedTo is a credential allowed to reach the stand-in.
func scopedTo(stub *chatStub, credentialType string, fields map[string]string) engine.Credential {
	return engine.Credential{Name: credentialType, Type: credentialType, Fields: fields, AllowedDomains: []string{httptestHost(stub.URL)}}
}

func chatIR(nodeType, credentialType string, parameters map[string]any) workflow.IRNode {
	return workflow.IRNode{
		ID: "chat", Name: "Chat", Type: nodeType, TypeVersion: workflow.V(1),
		Parameters: parameters, Credentials: map[string]string{credentialType: "cred"},
	}
}

func oneItem() workflow.NodeInput {
	return workflow.NodeInput{"main": {{JSON: map[string]any{"name": "Ada"}}}}
}

func slackOK(chatCall) (int, string) {
	return http.StatusOK, `{"ok":true,"channel":"C0123456789","ts":"1663233118.856619","message":{"text":"hi"}}`
}

// The imported shape of a Slack post: n8n's channel locator, its options
// collection and an expression nested inside the locator.
func TestSlackPostsTheMessageAnImportedNodeDescribes(t *testing.T) {
	t.Parallel()
	stub := newChatStub(t, slackOK)
	executor := nodes.NewSlackExecutorAt(stub.policy(t), stub.URL+"/api")

	output, err := executor.Execute(context.Background(), chatIR(nodes.SlackNodeType, nodes.SlackCredentialType, map[string]any{
		"resource": "message", "operation": "post", "select": "channel",
		"channelId":   map[string]any{"__rl": true, "mode": "name", "value": "=#{{ $json.name }}-alerts"},
		"messageType": "text",
		"text":        map[string]any{"mode": "expression", "value": "Hello {{ $json.name }}"},
		"otherOptions": map[string]any{
			"mrkdwn": true, "unfurl_links": false, "sendAsUser": "Deploy Bot",
			"thread_ts":  map[string]any{"replyValues": map[string]any{"thread_ts": 1663233118.856619, "reply_broadcast": true}},
			"botProfile": map[string]any{"imageValues": map[string]any{"profilePhotoType": "emoji", "icon_emoji": ":rocket:"}},
		},
	}), oneItem(), engine.Request{Credentials: chatCredentials{"cred": scopedTo(stub, nodes.SlackCredentialType, map[string]string{"accessToken": "xoxb-1"})}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	calls := stub.received()
	if len(calls) != 1 {
		t.Fatalf("the stand-in received %d calls, want 1", len(calls))
	}
	call := calls[0]
	if call.Method != http.MethodPost || call.Path != "/api/chat.postMessage" {
		t.Errorf("called %s %s, want POST /api/chat.postMessage", call.Method, call.Path)
	}
	if call.Authorization != "Bearer xoxb-1" {
		t.Errorf("Authorization = %q, want the bot token as a bearer token", call.Authorization)
	}
	for key, want := range map[string]any{
		"channel": "#Ada-alerts", "text": "Hello Ada", "mrkdwn": true, "unfurl_links": false,
		"username": "Deploy Bot", "icon_emoji": ":rocket:",
		"thread_ts": "1663233118.856619", "reply_broadcast": true,
	} {
		if call.Body[key] != want {
			t.Errorf("body[%q] = %#v, want %#v", key, call.Body[key], want)
		}
	}
	if got := output[0][0].JSON["ts"]; got != "1663233118.856619" {
		t.Errorf("the item is %#v, want Slack's answer", output[0][0].JSON)
	}
}

// Slack answers 200 to a post it refused. The node fails, with Slack's
// reason, rather than passing the refusal on as a result.
func TestSlackFailsWhenSlackAnswersNotOK(t *testing.T) {
	t.Parallel()
	stub := newChatStub(t, func(chatCall) (int, string) {
		return http.StatusOK, `{"ok":false,"error":"missing_scope","needed":"chat:write"}`
	})
	executor := nodes.NewSlackExecutorAt(stub.policy(t), stub.URL)

	_, err := executor.Execute(context.Background(), chatIR(nodes.SlackNodeType, nodes.SlackCredentialType, map[string]any{
		"channelId": map[string]any{"__rl": true, "mode": "id", "value": "C0123456789"}, "text": "hi",
	}), oneItem(), engine.Request{Credentials: chatCredentials{"cred": scopedTo(stub, nodes.SlackCredentialType, map[string]string{"accessToken": "xoxb-1"})}})
	if err == nil || !strings.Contains(err.Error(), "missing_scope") || !strings.Contains(err.Error(), "chat:write") {
		t.Fatalf("Execute() error = %v, want Slack's refusal and the scope it names", err)
	}
	if strings.Contains(err.Error(), "xoxb-1") {
		t.Errorf("the error carries the token: %v", err)
	}
}

func TestSlackUpdatesAMessageAndReadsAChannelByURL(t *testing.T) {
	t.Parallel()
	stub := newChatStub(t, slackOK)
	executor := nodes.NewSlackExecutorAt(stub.policy(t), stub.URL)

	_, err := executor.Execute(context.Background(), chatIR(nodes.SlackNodeType, nodes.SlackCredentialType, map[string]any{
		"resource": "message", "operation": "update",
		"channelId":    map[string]any{"__rl": true, "mode": "url", "value": "https://app.slack.com/client/T0123456789/C0123456789"},
		"ts":           "1663233118.856619",
		"text":         "edited",
		"updateFields": map[string]any{"link_names": true, "parse": "full"},
	}), oneItem(), engine.Request{Credentials: chatCredentials{"cred": scopedTo(stub, nodes.SlackCredentialType, map[string]string{"accessToken": "xoxb-1"})}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	call := stub.received()[0]
	if call.Path != "/chat.update" {
		t.Fatalf("called %s, want /chat.update", call.Path)
	}
	for key, want := range map[string]any{"channel": "C0123456789", "ts": "1663233118.856619", "text": "edited", "link_names": true, "parse": "full"} {
		if call.Body[key] != want {
			t.Errorf("body[%q] = %#v, want %#v", key, call.Body[key], want)
		}
	}
}

// History follows Slack's cursor and stops at the limit, one item a message.
func TestSlackHistoryFollowsTheCursorUpToTheLimit(t *testing.T) {
	t.Parallel()
	stub := newChatStub(t, func(call chatCall) (int, string) {
		if call.Query.Get("cursor") == "" {
			return http.StatusOK, `{"ok":true,"messages":[{"ts":"3","text":"c"},{"ts":"2","text":"b"}],"response_metadata":{"next_cursor":"page-2"}}`
		}
		return http.StatusOK, `{"ok":true,"messages":[{"ts":"1","text":"a"},{"ts":"0","text":"z"}],"response_metadata":{"next_cursor":""}}`
	})
	executor := nodes.NewSlackExecutorAt(stub.policy(t), stub.URL)
	request := engine.Request{Credentials: chatCredentials{"cred": scopedTo(stub, nodes.SlackCredentialType, map[string]string{"accessToken": "xoxb-1"})}}
	parameters := func(extra map[string]any) map[string]any {
		base := map[string]any{
			"resource": "channel", "operation": "history",
			"channelId": map[string]any{"__rl": true, "mode": "id", "value": "C0123456789"},
			"filters":   map[string]any{"oldest": "2026-01-02T03:04:05Z", "inclusive": true},
		}
		for key, value := range extra {
			base[key] = value
		}
		return base
	}

	limited, err := executor.Execute(context.Background(), chatIR(nodes.SlackNodeType, nodes.SlackCredentialType, parameters(map[string]any{"limit": 3.0})), oneItem(), request)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(limited[0]) != 3 || limited[0][2].JSON["text"] != "a" {
		t.Fatalf("limited history = %#v, want the three newest messages", limited[0])
	}
	calls := stub.received()
	if len(calls) != 2 || calls[0].Method != http.MethodGet || calls[0].Path != "/conversations.history" {
		t.Fatalf("calls = %#v, want two reads of conversations.history", calls)
	}
	if calls[0].Query.Get("channel") != "C0123456789" || calls[0].Query.Get("limit") != "3" ||
		calls[0].Query.Get("oldest") != "1767323045.000000" || calls[0].Query.Get("inclusive") != "true" {
		t.Errorf("first query = %v, want the channel, the limit and the oldest bound as seconds", calls[0].Query)
	}
	if calls[1].Query.Get("cursor") != "page-2" || calls[1].Query.Get("limit") != "1" {
		t.Errorf("second query = %v, want the cursor and the one message still wanted", calls[1].Query)
	}

	all, err := executor.Execute(context.Background(), chatIR(nodes.SlackNodeType, nodes.SlackCredentialType, parameters(map[string]any{"returnAll": true})), oneItem(), request)
	if err != nil {
		t.Fatalf("Execute() with Return all error = %v", err)
	}
	if len(all[0]) != 4 {
		t.Fatalf("Return all gave %d messages, want all 4", len(all[0]))
	}
}

// The token goes to Slack's host and to nothing else. A credential saved with
// no domains carries the type's own scope, so an executor aimed elsewhere is
// refused before a request exists; and an address the egress policy was not
// granted is refused even for a credential that names it.
func TestSlackTokenIsConfinedToItsHostAndTheGrantedEndpoint(t *testing.T) {
	t.Parallel()
	granted := newChatStub(t, slackOK)
	other := newChatStub(t, slackOK)
	parameters := map[string]any{"channelId": map[string]any{"__rl": true, "mode": "id", "value": "C0123456789"}, "text": "hi"}

	// The type's default scope (slack.com) does not admit the stand-in.
	unscoped := engine.Request{Credentials: chatCredentials{"cred": {Name: "Slack", Type: nodes.SlackCredentialType, Fields: map[string]string{"accessToken": "xoxb-1"}}}}
	_, err := nodes.NewSlackExecutorAt(granted.policy(t), granted.URL).Execute(context.Background(),
		chatIR(nodes.SlackNodeType, nodes.SlackCredentialType, parameters), oneItem(), unscoped)
	if err == nil || !strings.Contains(err.Error(), "not allowed for host") {
		t.Fatalf("Execute() error = %v, want the credential's own scope to refuse another host", err)
	}

	// Another loopback address is not the granted one.
	_, err = nodes.NewSlackExecutorAt(granted.policy(t), other.URL).Execute(context.Background(),
		chatIR(nodes.SlackNodeType, nodes.SlackCredentialType, parameters), oneItem(),
		engine.Request{Credentials: chatCredentials{"cred": scopedTo(other, nodes.SlackCredentialType, map[string]string{"accessToken": "xoxb-1"})}})
	if err == nil {
		t.Fatal("a loopback address the policy was not granted was reached")
	}
	if strings.Contains(err.Error(), "xoxb-1") {
		t.Errorf("the refusal carries the token: %v", err)
	}
	if calls := len(granted.received()) + len(other.received()); calls != 0 {
		t.Fatalf("%d request(s) left the process, want none", calls)
	}
}

// A resource or operation the node does not implement fails the run by name
// and sends nothing.
func TestAnUnsupportedChatOperationFailsByNameAndSendsNothing(t *testing.T) {
	t.Parallel()
	stub := newChatStub(t, slackOK)
	policy := stub.policy(t)
	for name, test := range map[string]struct {
		executor   engine.Executor
		nodeType   string
		credential string
		parameters map[string]any
		want       string
	}{
		"slack file upload":      {nodes.NewSlackExecutorAt(policy, stub.URL), nodes.SlackNodeType, nodes.SlackCredentialType, map[string]any{"resource": "file", "operation": "upload"}, "file: upload"},
		"slack channel create":   {nodes.NewSlackExecutorAt(policy, stub.URL), nodes.SlackNodeType, nodes.SlackCredentialType, map[string]any{"resource": "channel", "operation": "create"}, "channel: create"},
		"discord member roles":   {nodes.NewDiscordExecutorAt(policy, stub.URL, "http"), nodes.DiscordNodeType, nodes.DiscordBotCredentialType, map[string]any{"resource": "member", "operation": "roleAdd"}, "member: roleAdd"},
		"whatsapp send and wait": {nodes.NewWhatsAppExecutorAt(policy, stub.URL), nodes.WhatsAppNodeType, nodes.WhatsAppCredentialType, map[string]any{"resource": "message", "operation": "sendAndWait"}, "message: sendAndWait"},
		"whatsapp contacts": {nodes.NewWhatsAppExecutorAt(policy, stub.URL), nodes.WhatsAppNodeType, nodes.WhatsAppCredentialType,
			map[string]any{"operation": "send", "phoneNumberId": "1", "recipientPhoneNumber": "2", "messageType": "contacts"}, "contacts"},
		"whatsapp media from elsewhere": {nodes.NewWhatsAppExecutorAt(policy, stub.URL), nodes.WhatsAppNodeType, nodes.WhatsAppCredentialType,
			map[string]any{"operation": "send", "phoneNumberId": "1", "recipientPhoneNumber": "2", "messageType": "image", "mediaPath": "useMediaFtp"}, "useMediaFtp"},
		"whatsapp button component": {nodes.NewWhatsAppExecutorAt(policy, stub.URL), nodes.WhatsAppNodeType, nodes.WhatsAppCredentialType,
			map[string]any{"operation": "sendTemplate", "phoneNumberId": "1", "recipientPhoneNumber": "2", "template": "t|en",
				"components": map[string]any{"component": []any{map[string]any{"type": "button"}}}}, "button component"},
	} {
		_, err := test.executor.Execute(context.Background(), chatIR(test.nodeType, test.credential, test.parameters), oneItem(),
			engine.Request{Credentials: chatCredentials{"cred": scopedTo(stub, test.credential, map[string]string{"accessToken": "t", "botToken": "t"})}})
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: Execute() error = %v, want a refusal naming %q", name, err, test.want)
		}
	}
	if calls := stub.received(); len(calls) != 0 {
		t.Fatalf("an unsupported operation sent %d request(s), want none", len(calls))
	}
}

// Embeds were a JSON box before they were rows: their object, and its text,
// send the same cards.
func TestDiscordSendsTheSameEmbedsHoweverTheyAreStored(t *testing.T) {
	t.Parallel()
	stored := `{"values":[
		{"title":"Release","color":"#00ff00","thumbnail":"https://example.test/b.png","timestamp":"2026-12-24T09:00:00Z"},
		{"inputMethod":"fields","description":"by number","color":65280},
		{"inputMethod":"json","json":{"title":"One"}},
		{"inputMethod":"json","json":"[{\"title\":\"Two\"},{\"title\":\"Three\"}]"},
		{}]}`
	var rows map[string]any
	if err := json.Unmarshal([]byte(stored), &rows); err != nil {
		t.Fatal(err)
	}
	want := []any{
		map[string]any{"title": "Release", "color": float64(0x00ff00), "thumbnail": map[string]any{"url": "https://example.test/b.png"}, "timestamp": "2026-12-24T09:00:00Z"},
		map[string]any{"description": "by number", "color": float64(0x00ff00)},
		map[string]any{"title": "One"}, map[string]any{"title": "Two"}, map[string]any{"title": "Three"},
	}
	for name, embeds := range map[string]any{"rows": rows, "text": stored} {
		stub := newChatStub(t, func(chatCall) (int, string) { return http.StatusOK, `{"id":"900"}` })
		executor := nodes.NewDiscordExecutorAt(stub.policy(t), stub.URL, "http")
		request := engine.Request{Credentials: chatCredentials{"cred": scopedTo(stub, nodes.DiscordBotCredentialType, map[string]string{"botToken": "bot-token"})}}
		if _, err := executor.Execute(context.Background(), chatIR(nodes.DiscordNodeType, nodes.DiscordBotCredentialType, map[string]any{
			"channelId": "2", "content": "hi", "embeds": embeds,
		}), oneItem(), request); err != nil {
			t.Fatalf("%s: Execute() error = %v", name, err)
		}
		if got := stub.received()[0].Body["embeds"]; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: embeds = %#v, want %#v", name, got, want)
		}
	}
}

// A list on its own is the embeds too, and one written as Discord documents it
// goes out as it is. The form shows such an entry as JSON.
func TestDiscordSendsABareListOfEmbeds(t *testing.T) {
	t.Parallel()
	stored := `[
		{"title":"R","author":"CI"},
		{"title":"API","color":255,"author":{"name":"Ada","url":"https://example.test"},"image":{"url":"https://example.test/a.png"},
		 "thumbnail":{"url":"https://example.test/b.png"},"footer":{"text":"v2"},"fields":[{"name":"A","value":"1","inline":true}]}]`
	var list []any
	if err := json.Unmarshal([]byte(stored), &list); err != nil {
		t.Fatal(err)
	}
	want := []any{map[string]any{"title": "R", "author": map[string]any{"name": "CI"}}, list[1]}
	for name, embeds := range map[string]any{"list": list, "text": stored, "rows": map[string]any{"values": list}} {
		stub := newChatStub(t, func(chatCall) (int, string) { return http.StatusOK, `{"id":"900"}` })
		executor := nodes.NewDiscordExecutorAt(stub.policy(t), stub.URL, "http")
		request := engine.Request{Credentials: chatCredentials{"cred": scopedTo(stub, nodes.DiscordBotCredentialType, map[string]string{"botToken": "bot-token"})}}
		if _, err := executor.Execute(context.Background(), chatIR(nodes.DiscordNodeType, nodes.DiscordBotCredentialType, map[string]any{
			"channelId": "2", "embeds": embeds,
		}), oneItem(), request); err != nil {
			t.Fatalf("%s: Execute() error = %v", name, err)
		}
		if got := stub.received()[0].Body["embeds"]; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: embeds = %#v, want %#v", name, got, want)
		}
	}
}

func TestDiscordBotSendsToAChannelAndToAUser(t *testing.T) {
	t.Parallel()
	stub := newChatStub(t, func(call chatCall) (int, string) {
		if call.Path == "/users/@me/channels" {
			return http.StatusOK, `{"id":"555","type":1}`
		}
		return http.StatusOK, `{"id":"900","channel_id":"` + strings.Split(call.Path, "/")[2] + `"}`
	})
	executor := nodes.NewDiscordExecutorAt(stub.policy(t), stub.URL, "http")
	request := engine.Request{Credentials: chatCredentials{"cred": scopedTo(stub, nodes.DiscordBotCredentialType, map[string]string{"botToken": "bot-token"})}}

	output, err := executor.Execute(context.Background(), chatIR(nodes.DiscordNodeType, nodes.DiscordBotCredentialType, map[string]any{
		"authentication": "botToken", "resource": "message", "operation": "send",
		"guildId":   map[string]any{"__rl": true, "mode": "id", "value": "1"},
		"channelId": map[string]any{"__rl": true, "mode": "id", "value": "1168516240332034067"},
		"content":   "=Deployed by {{ $json.name }}",
		"options":   map[string]any{"tts": true, "flags": []any{"SUPPRESS_EMBEDS", "SUPPRESS_NOTIFICATIONS"}, "message_reference": "42"},
		"embeds": map[string]any{"values": []any{
			map[string]any{"title": "Release", "description": "v2", "color": "#00ff00", "image": "https://example.test/a.png", "author": "CI"},
			map[string]any{"inputMethod": "json", "json": `{"title":"Raw"}`},
		}},
	}), oneItem(), request)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	call := stub.received()[0]
	if call.Method != http.MethodPost || call.Path != "/channels/1168516240332034067/messages" {
		t.Fatalf("called %s %s, want POST /channels/<id>/messages", call.Method, call.Path)
	}
	if call.Authorization != "Bot bot-token" {
		t.Errorf("Authorization = %q, want Discord's Bot scheme", call.Authorization)
	}
	if call.Body["content"] != "Deployed by Ada" || call.Body["tts"] != true || call.Body["flags"] != float64(4+4096) {
		t.Errorf("body = %#v, want the text, tts and both flags", call.Body)
	}
	if reference, _ := call.Body["message_reference"].(map[string]any); reference["message_id"] != "42" {
		t.Errorf("message_reference = %#v, want the message replied to", call.Body["message_reference"])
	}
	embeds, _ := call.Body["embeds"].([]any)
	if len(embeds) != 2 {
		t.Fatalf("embeds = %#v, want two", call.Body["embeds"])
	}
	first, _ := embeds[0].(map[string]any)
	if first["title"] != "Release" || first["color"] != float64(0x00ff00) || first["image"].(map[string]any)["url"] != "https://example.test/a.png" ||
		first["author"].(map[string]any)["name"] != "CI" {
		t.Errorf("first embed = %#v", first)
	}
	if second, _ := embeds[1].(map[string]any); second["title"] != "Raw" {
		t.Errorf("second embed = %#v, want the JSON embed as written", embeds[1])
	}
	if output[0][0].JSON["id"] != "900" {
		t.Errorf("item = %#v, want Discord's message", output[0][0].JSON)
	}

	_, err = executor.Execute(context.Background(), chatIR(nodes.DiscordNodeType, nodes.DiscordBotCredentialType, map[string]any{
		"resource": "message", "operation": "send", "sendTo": "user",
		"userId": map[string]any{"__rl": true, "mode": "id", "value": "777"}, "content": "psst",
	}), oneItem(), request)
	if err != nil {
		t.Fatalf("Execute() direct message error = %v", err)
	}
	calls := stub.received()
	if len(calls) != 3 || calls[1].Path != "/users/@me/channels" || calls[1].Body["recipient_id"] != "777" || calls[2].Path != "/channels/555/messages" {
		t.Fatalf("direct message calls = %#v, want the channel opened and the message sent to it", calls[1:])
	}
}

func TestDiscordWebhookPostsToTheCredentialsURL(t *testing.T) {
	t.Parallel()
	stub := newChatStub(t, func(chatCall) (int, string) { return http.StatusOK, `{"id":"901"}` })
	executor := nodes.NewDiscordExecutorAt(stub.policy(t), stub.URL, "http", httptestHost(stub.URL))
	credential := scopedTo(stub, nodes.DiscordWebhookCredentialType, map[string]string{"webhookUri": stub.URL + "/api/webhooks/123/hook-token"})

	output, err := executor.Execute(context.Background(), chatIR(nodes.DiscordNodeType, nodes.DiscordWebhookCredentialType, map[string]any{
		"authentication": "webhook", "operation": "sendLegacy", "content": "from the hook",
		"options": map[string]any{"username": "Notifier", "avatar_url": "https://example.test/a.png"},
	}), oneItem(), engine.Request{Credentials: chatCredentials{"cred": credential}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	call := stub.received()[0]
	if call.Method != http.MethodPost || call.Path != "/api/webhooks/123/hook-token" || call.Query.Get("wait") != "true" {
		t.Fatalf("called %s %s?%s, want a waiting POST to the webhook", call.Method, call.Path, call.Query.Encode())
	}
	if call.Authorization != "" {
		t.Errorf("Authorization = %q, want none: the URL is what authenticates a webhook", call.Authorization)
	}
	if call.Body["content"] != "from the hook" || call.Body["username"] != "Notifier" || call.Body["avatar_url"] != "https://example.test/a.png" {
		t.Errorf("body = %#v", call.Body)
	}
	if output[0][0].JSON["id"] != "901" {
		t.Errorf("item = %#v, want the message Discord created", output[0][0].JSON)
	}
}

// The webhook URL is a credential's field, so a credential edited to name
// another address must not turn the node into a request to it. Each of these
// is refused by the node as composition builds it, sends nothing, and keeps
// the URL's secret out of the error.
func TestDiscordWebhookRefusesAnAddressThatIsNotADiscordWebhook(t *testing.T) {
	t.Parallel()
	stub := newChatStub(t, func(chatCall) (int, string) { return http.StatusOK, `{}` })
	policy := stub.policy(t)
	for name, address := range map[string]string{
		"another host":                "https://hooks.example.test/api/webhooks/123/hook-token",
		"a lookalike host":            "https://discord.com.example.test/api/webhooks/123/hook-token",
		"the stand-in":                stub.URL + "/api/webhooks/123/hook-token",
		"plain http":                  "http://discord.com/api/webhooks/123/hook-token",
		"a userinfo host":             "https://discord.com@hooks.example.test/api/webhooks/123/hook-token",
		"a path that is no webhook":   "https://discord.com/api/v10/users/@me?x=hook-token",
		"a webhook path with a child": "https://discord.com/api/webhooks/123/hook-token/slack",
		"not a URL":                   "hook-token",
	} {
		credential := engine.Credential{
			Name: "Hook", Type: nodes.DiscordWebhookCredentialType, Fields: map[string]string{"webhookUri": address},
			// Wide open on purpose: the node's own check is what is under test.
			AllowedDomains: []string{"*.test", "discord.com", httptestHost(stub.URL)},
		}
		_, err := nodes.NewDiscordExecutor(policy).Execute(context.Background(), chatIR(nodes.DiscordNodeType, nodes.DiscordWebhookCredentialType, map[string]any{
			"authentication": "webhook", "content": "hi",
		}), oneItem(), engine.Request{Credentials: chatCredentials{"cred": credential}})
		if err == nil {
			t.Errorf("%s: the webhook was posted to", name)
			continue
		}
		if strings.Contains(err.Error(), "hook-token") {
			t.Errorf("%s: the error carries the webhook's secret: %v", name, err)
		}
	}
	if calls := stub.received(); len(calls) != 0 {
		t.Fatalf("%d request(s) were sent, want none", len(calls))
	}
}

func TestWhatsAppSendsTextMediaLocationAndATemplate(t *testing.T) {
	t.Parallel()
	stub := newChatStub(t, func(chatCall) (int, string) {
		return http.StatusOK, `{"messaging_product":"whatsapp","messages":[{"id":"wamid.1"}]}`
	})
	executor := nodes.NewWhatsAppExecutorAt(stub.policy(t), stub.URL+"/v21.0")
	request := engine.Request{Credentials: chatCredentials{"cred": scopedTo(stub, nodes.WhatsAppCredentialType, map[string]string{"accessToken": "meta-token", "businessAccountId": "9"})}}
	send := func(t *testing.T, parameters map[string]any) chatCall {
		t.Helper()
		before := len(stub.received())
		output, err := executor.Execute(context.Background(), chatIR(nodes.WhatsAppNodeType, nodes.WhatsAppCredentialType, parameters), oneItem(), request)
		if err != nil {
			t.Fatalf("Execute() error = %v", err)
		}
		if messages, _ := output[0][0].JSON["messages"].([]any); len(messages) != 1 {
			t.Fatalf("item = %#v, want Meta's answer", output[0][0].JSON)
		}
		return stub.received()[before]
	}

	text := send(t, map[string]any{
		"resource": "message", "operation": "send", "phoneNumberId": "106540352242922",
		"recipientPhoneNumber": "+62 (812) 3456-789", "messageType": "text", "textBody": "=Hi {{ $json.name }}",
		"additionalFields": map[string]any{"previewUrl": true},
	})
	if text.Method != http.MethodPost || text.Path != "/v21.0/106540352242922/messages" || text.Authorization != "Bearer meta-token" {
		t.Fatalf("called %s %s with %q", text.Method, text.Path, text.Authorization)
	}
	if text.Body["messaging_product"] != "whatsapp" || text.Body["to"] != "628123456789" || text.Body["type"] != "text" {
		t.Errorf("body = %#v, want a text message to the bare number", text.Body)
	}
	if body, _ := text.Body["text"].(map[string]any); body["body"] != "Hi Ada" || body["preview_url"] != true {
		t.Errorf("text = %#v", text.Body["text"])
	}

	document := send(t, map[string]any{
		"operation": "send", "phoneNumberId": "1", "recipientPhoneNumber": "628", "messageType": "document",
		"mediaPath": "useMediaLink", "mediaLink": "https://example.test/invoice.pdf",
		"additionalFields": map[string]any{"mediaCaption": "Your invoice", "mediaFilename": "invoice.pdf"},
	})
	if media, _ := document.Body["document"].(map[string]any); document.Body["type"] != "document" ||
		media["link"] != "https://example.test/invoice.pdf" || media["caption"] != "Your invoice" || media["filename"] != "invoice.pdf" {
		t.Errorf("document body = %#v", document.Body)
	}

	location := send(t, map[string]any{
		"operation": "send", "phoneNumberId": "1", "recipientPhoneNumber": "628", "messageType": "location",
		"latitude": -6.2, "longitude": 106.8, "additionalFields": map[string]any{"nameAndAddress": map[string]any{"name": "Office", "address": "Jakarta"}},
	})
	if place, _ := location.Body["location"].(map[string]any); place["latitude"] != -6.2 || place["longitude"] != 106.8 || place["name"] != "Office" {
		t.Errorf("location body = %#v", location.Body)
	}

	// n8n's default operation, with the template's variables as it stores them.
	template := send(t, map[string]any{
		"phoneNumberId": "1", "recipientPhoneNumber": "628", "template": "viewing_slots|en_GB",
		"components": map[string]any{"component": []any{
			map[string]any{"type": "body", "bodyParameters": map[string]any{"parameter": []any{
				map[string]any{"type": "text", "text": "={{ $json.name }}"}, map[string]any{"type": "text", "text": "Monday 10:00"},
			}}},
			map[string]any{"type": "header", "headerParameters": map[string]any{"parameter": []any{
				map[string]any{"type": "image", "imageLink": "https://example.test/house.jpg"},
			}}},
		}},
	})
	sent, _ := template.Body["template"].(map[string]any)
	if template.Body["type"] != "template" || sent["name"] != "viewing_slots" || sent["language"].(map[string]any)["code"] != "en_GB" {
		t.Fatalf("template body = %#v", template.Body)
	}
	components, _ := sent["components"].([]any)
	if len(components) != 2 {
		t.Fatalf("components = %#v, want the body and the header", sent["components"])
	}
	body, _ := components[0].(map[string]any)
	variables, _ := body["parameters"].([]any)
	if body["type"] != "body" || len(variables) != 2 || variables[0].(map[string]any)["text"] != "Ada" || variables[1].(map[string]any)["text"] != "Monday 10:00" {
		t.Errorf("body component = %#v, want both variables in order", body)
	}
	header, _ := components[1].(map[string]any)
	if image, _ := header["parameters"].([]any); len(image) != 1 || image[0].(map[string]any)["image"].(map[string]any)["link"] != "https://example.test/house.jpg" {
		t.Errorf("header component = %#v", header)
	}
}

// Meta's refusal fails the run with Meta's own explanation.
func TestWhatsAppFailsWithMetasExplanation(t *testing.T) {
	t.Parallel()
	stub := newChatStub(t, func(chatCall) (int, string) {
		return http.StatusBadRequest, `{"error":{"message":"(#131030) Recipient phone number not in allowed list","code":131030}}`
	})
	executor := nodes.NewWhatsAppExecutorAt(stub.policy(t), stub.URL)
	_, err := executor.Execute(context.Background(), chatIR(nodes.WhatsAppNodeType, nodes.WhatsAppCredentialType, map[string]any{
		"operation": "send", "phoneNumberId": "1", "recipientPhoneNumber": "628", "textBody": "hi",
	}), oneItem(), engine.Request{Credentials: chatCredentials{"cred": scopedTo(stub, nodes.WhatsAppCredentialType, map[string]string{"accessToken": "meta-token"})}})
	if err == nil || !strings.Contains(err.Error(), "131030") || strings.Contains(err.Error(), "meta-token") {
		t.Fatalf("Execute() error = %v, want Meta's code and no token", err)
	}
}

// The triggers put the vendor's event on the item, in the shape an imported
// workflow reads.
func TestTheChatTriggersEmitTheEventAsTheItem(t *testing.T) {
	t.Parallel()

	slack, err := nodes.SlackTriggerExecutor{}.Execute(context.Background(), workflow.IRNode{}, nil, engine.Request{Input: workflow.Item{JSON: map[string]any{
		"type": "event_callback", "team_id": "T1",
		"event": map[string]any{"type": "message", "channel": "C1", "text": "hello"},
	}}})
	if err != nil {
		t.Fatalf("Slack trigger Execute() error = %v", err)
	}
	if got := slack[0][0].JSON; got["text"] != "hello" || got["channel"] != "C1" {
		t.Errorf("Slack item = %#v, want the event itself", got)
	}

	whatsApp, err := nodes.WhatsAppTriggerExecutor{}.Execute(context.Background(),
		workflow.IRNode{Parameters: map[string]any{"updates": []any{"messages"}}}, nil,
		engine.Request{Input: workflow.Item{JSON: map[string]any{
			"object": "whatsapp_business_account",
			"entry": []any{map[string]any{"id": "1", "changes": []any{
				map[string]any{"field": "messages", "value": map[string]any{"messages": []any{map[string]any{"from": "62812"}}}},
				map[string]any{"field": "security", "value": map[string]any{"event": "PIN_CHANGED"}},
				map[string]any{"field": "messages", "value": map[string]any{"statuses": []any{map[string]any{"status": "read"}}}},
			}}},
		}}})
	if err != nil {
		t.Fatalf("WhatsApp trigger Execute() error = %v", err)
	}
	if len(whatsApp[0]) != 1 {
		t.Fatalf("WhatsApp items = %#v, want the message, and not what became of one it sent", whatsApp[0])
	}
	if first := whatsApp[0][0].JSON; first["field"] != "messages" || first["messages"] == nil {
		t.Errorf("first WhatsApp item = %#v, want the change's value with its field", first)
	}
}

// A Discord node is asked at compile time for the credential of the
// connection it is set to: a webhook node compiles with its webhook alone,
// and a bot node, Discord's default, still needs its bot token.
func TestDiscordCompilesWithTheCredentialOfItsConnection(t *testing.T) {
	t.Parallel()

	registry := sheetsRegistry(t)
	document := func(parameters map[string]any, credentials map[string]string) workflow.Document {
		return workflow.Document{
			SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_discord", Name: "Discord",
			Nodes: []workflow.Node{
				{ID: "manual", Name: "Manual", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
				{ID: "discord", Name: "Discord", Type: nodes.DiscordNodeType, TypeVersion: workflow.V(2),
					Parameters: parameters, Credentials: credentials},
			},
			Connections: []workflow.Connection{{
				ID: "c1", Kind: workflow.ConnectionMain,
				Source: workflow.Endpoint{NodeID: "manual", Port: "main"},
				Target: workflow.Endpoint{NodeID: "discord", Port: "main"},
			}},
			Settings: map[string]any{},
		}
	}
	webhook := map[string]any{"authentication": "webhook", "operation": "sendLegacy", "content": "hi"}
	if _, err := workflow.Compile(document(webhook, map[string]string{nodes.DiscordWebhookCredentialType: "hook"}), registry); err != nil {
		t.Errorf("Compile(webhook node, webhook credential) = %v, want accepted", err)
	}
	_, err := workflow.Compile(document(map[string]any{"content": "hi"}, map[string]string{nodes.DiscordWebhookCredentialType: "hook"}), registry)
	if err == nil || !strings.Contains(err.Error(), "requires a "+nodes.DiscordBotCredentialType+" credential") {
		t.Errorf("Compile(bot node, webhook credential) = %v, want the bot credential asked for", err)
	}
}
