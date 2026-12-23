package webhook_test

// The Slack and WhatsApp triggers at the HTTP boundary (FEAT-wzfz3d). A file
// of its own rather than more cases in require_auth_test.go, the closest
// existing test: that one drives the Webhook node's credential modes, and
// these need a signing client, a trigger of another type and a two-method
// route. The harness, its stores and its recording runner are shared.

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// chatTrigger activates a one-node workflow whose trigger carries a stored
// credential of the given type, and returns its public address.
func chatTrigger(t *testing.T, h harness, nodeType, credentialType string, fields map[string]string, parameters map[string]any) string {
	t.Helper()
	credential, err := h.credentials.Create(context.Background(), h.tenant, credentials.Record{
		Name: credentialType, Type: credentialType, Fields: fields,
	})
	if err != nil {
		t.Fatalf("Create() credential error = %v", err)
	}
	active := h.activate(t, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		Name:          nodeType,
		Nodes: []workflow.Node{{
			ID: "trigger", Name: "Trigger", Type: nodeType, TypeVersion: workflow.V(1),
			Parameters:  parameters,
			Credentials: map[string]string{credentialType: credential.ID},
		}},
		Connections: []workflow.Connection{},
		Settings:    map[string]any{},
	})
	return h.url(t, active)
}

// slackSign is a Slack client's signature: HMAC-SHA256 over
// `v0:<timestamp>:<body>`, hex, behind `v0=`.
func slackSign(secret, timestamp, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("v0:" + timestamp + ":" + body))
	return "v0=" + hex.EncodeToString(mac.Sum(nil))
}

func unixAgo(age time.Duration) string {
	return strconv.FormatInt(time.Now().Add(-age).Unix(), 10)
}

// A Slack delivery starts a run only when Slack signed exactly these bytes,
// recently. Everything else is answered 401 and queues nothing.
func TestSlackTriggerRunsOnlyARequestSlackSigned(t *testing.T) {
	const secret = "8f742231b10e8888abcd99yyyzzz85a5"
	// Odd spacing and key order on purpose: the signature is over these bytes,
	// and a body that had been decoded and written back out would not match.
	const event = `{ "type":"event_callback",  "event":{"type":"message","channel":"C0123456789","user":"U1","text":"hi"} }`

	h := newHarness(t)
	address := chatTrigger(t, h, nodes.SlackTriggerNodeType, nodes.SlackCredentialType,
		map[string]string{"accessToken": "xoxb-test", "signatureSecret": secret},
		map[string]any{"path": "slack", "trigger": []any{"message"}, "watchWorkspace": true})

	now := unixAgo(0)
	for _, test := range []struct {
		name      string
		body      string
		timestamp string
		signature string
		status    int
		queued    int
	}{
		{"a signed event", event, now, slackSign(secret, now, event), http.StatusOK, 1},
		{"a signature that is not Slack's", event, now, "v0=" + strings.Repeat("0", 64), http.StatusUnauthorized, 0},
		{"a signature made with another secret", event, now, slackSign("not-the-secret", now, event), http.StatusUnauthorized, 0},
		{"a digest without its version prefix", event, now, strings.TrimPrefix(slackSign(secret, now, event), "v0="), http.StatusUnauthorized, 0},
		{"a body changed after signing", strings.Replace(event, `"hi"`, `"transfer"`, 1), now, slackSign(secret, now, event), http.StatusUnauthorized, 0},
		{"the same JSON with other spacing", strings.ReplaceAll(event, "  ", " "), now, slackSign(secret, now, event), http.StatusUnauthorized, 0},
		{"a timestamp six minutes old", event, unixAgo(6 * time.Minute), slackSign(secret, unixAgo(6*time.Minute), event), http.StatusUnauthorized, 0},
		{"a timestamp six minutes ahead", event, unixAgo(-6 * time.Minute), slackSign(secret, unixAgo(-6*time.Minute), event), http.StatusUnauthorized, 0},
		{"a timestamp that is not a time", event, "soon", slackSign(secret, "soon", event), http.StatusUnauthorized, 0},
		{"no signature header", event, now, "", http.StatusUnauthorized, 0},
		{"no timestamp header", event, "", slackSign(secret, "", event), http.StatusUnauthorized, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			before := h.queuedCount()
			request := httptest.NewRequest(http.MethodPost, address, strings.NewReader(test.body))
			request.Header.Set("Content-Type", "application/json")
			if test.timestamp != "" {
				request.Header.Set(nodes.SlackTimestampHeader, test.timestamp)
			}
			if test.signature != "" {
				request.Header.Set(nodes.SlackSignatureHeader, test.signature)
			}
			recorder := httptest.NewRecorder()
			h.handler.ServeHTTP(recorder, request)

			if recorder.Code != test.status {
				t.Fatalf("status = %d, want %d (body: %s)", recorder.Code, test.status, recorder.Body)
			}
			if queued := h.queuedCount() - before; queued != test.queued {
				t.Fatalf("queued %d execution(s), want %d", queued, test.queued)
			}
		})
	}
}

// Slack's endpoint check is answered with its challenge, and only to a
// request that carries Slack's signature. It never starts a run.
func TestSlackTriggerAnswersTheChallengeOnlyWhenSigned(t *testing.T) {
	const secret = "signing-secret"
	const challenge = `{"type":"url_verification","challenge":"3eZbrw1aBm2rZgRNFdxV2595E9CY3gmdALWMmHkvFXO7tYXAYM8P"}`

	h := newHarness(t)
	address := chatTrigger(t, h, nodes.SlackTriggerNodeType, nodes.SlackCredentialType,
		map[string]string{"accessToken": "xoxb-test", "signatureSecret": secret},
		map[string]any{"path": "slack", "trigger": []any{"message"}, "watchWorkspace": true})

	now := unixAgo(0)
	signed := httptest.NewRequest(http.MethodPost, address, strings.NewReader(challenge))
	signed.Header.Set("Content-Type", "application/json")
	signed.Header.Set(nodes.SlackTimestampHeader, now)
	signed.Header.Set(nodes.SlackSignatureHeader, slackSign(secret, now, challenge))
	answered := httptest.NewRecorder()
	h.handler.ServeHTTP(answered, signed)
	if answered.Code != http.StatusOK || answered.Body.String() != "3eZbrw1aBm2rZgRNFdxV2595E9CY3gmdALWMmHkvFXO7tYXAYM8P" {
		t.Fatalf("signed challenge answered %d %q, want 200 and the challenge", answered.Code, answered.Body)
	}
	if contentType := answered.Header().Get("Content-Type"); !strings.HasPrefix(contentType, "text/plain") {
		t.Errorf("Content-Type = %q, want plain text: the challenge is the caller's own text and must not render", contentType)
	}

	unsigned := httptest.NewRequest(http.MethodPost, address, strings.NewReader(challenge))
	unsigned.Header.Set("Content-Type", "application/json")
	refused := httptest.NewRecorder()
	h.handler.ServeHTTP(refused, unsigned)
	if refused.Code != http.StatusUnauthorized || strings.Contains(refused.Body.String(), "3eZbrw1aBm2") {
		t.Fatalf("unsigned challenge answered %d %q, want 401 and no challenge", refused.Code, refused.Body)
	}

	if queued := h.queuedCount(); queued != 0 {
		t.Errorf("the endpoint check queued %d execution(s), want none", queued)
	}
}

// A trigger whose credential holds no signing secret has nothing to check a
// request against, so it accepts none: not an unsigned one, and not one
// signed with the empty key an attacker would guess first.
func TestSlackTriggerWithoutASigningSecretRefusesEverything(t *testing.T) {
	const event = `{"type":"event_callback","event":{"type":"message","channel":"C1"}}`

	h := newHarness(t)
	address := chatTrigger(t, h, nodes.SlackTriggerNodeType, nodes.SlackCredentialType,
		map[string]string{"accessToken": "xoxb-test"},
		map[string]any{"path": "slack", "trigger": []any{"any_event"}, "watchWorkspace": true})

	now := unixAgo(0)
	for name, signature := range map[string]string{
		"unsigned":                  "",
		"signed with the empty key": slackSign("", now, event),
	} {
		request := httptest.NewRequest(http.MethodPost, address, strings.NewReader(event))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set(nodes.SlackTimestampHeader, now)
		if signature != "" {
			request.Header.Set(nodes.SlackSignatureHeader, signature)
		}
		recorder := httptest.NewRecorder()
		h.handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusUnauthorized {
			t.Errorf("%s: status = %d, want 401 (body: %s)", name, recorder.Code, recorder.Body)
		}
	}
	if queued := h.queuedCount(); queued != 0 {
		t.Errorf("a trigger with no signing secret queued %d execution(s), want none", queued)
	}
}

// A verified event the node did not ask for is acknowledged, so Slack stops
// retrying it, and is not run.
func TestSlackTriggerAcknowledgesAnEventItWasNotSetToActOn(t *testing.T) {
	const secret = "signing-secret"

	h := newHarness(t)
	address := chatTrigger(t, h, nodes.SlackTriggerNodeType, nodes.SlackCredentialType,
		map[string]string{"accessToken": "xoxb-test", "signatureSecret": secret},
		map[string]any{
			"path": "slack", "trigger": []any{"message"}, "watchWorkspace": false,
			"channelId": map[string]any{"__rl": true, "mode": "id", "value": "C0123456789"},
			"options":   map[string]any{"userIds": []any{"UBOT"}},
		})

	for name, test := range map[string]struct {
		body   string
		queued int
	}{
		"the watched channel":  {`{"type":"event_callback","event":{"type":"message","channel":"C0123456789","user":"U1"}}`, 1},
		"another channel":      {`{"type":"event_callback","event":{"type":"message","channel":"C9999999999","user":"U1"}}`, 0},
		"another event type":   {`{"type":"event_callback","event":{"type":"reaction_added","item":{"channel":"C0123456789"}}}`, 0},
		"an ignored user":      {`{"type":"event_callback","event":{"type":"message","channel":"C0123456789","user":"UBOT"}}`, 0},
		"something not events": {`{"type":"app_rate_limited"}`, 0},
	} {
		before := h.queuedCount()
		now := unixAgo(0)
		request := httptest.NewRequest(http.MethodPost, address, strings.NewReader(test.body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set(nodes.SlackTimestampHeader, now)
		request.Header.Set(nodes.SlackSignatureHeader, slackSign(secret, now, test.body))
		recorder := httptest.NewRecorder()
		h.handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusOK {
			t.Errorf("%s: status = %d, want 200 (body: %s)", name, recorder.Code, recorder.Body)
		}
		if queued := h.queuedCount() - before; queued != test.queued {
			t.Errorf("%s: queued %d execution(s), want %d", name, queued, test.queued)
		}
	}
}

// Slack tells an app of the messages it posts itself. A workflow that answers in
// the channel it watches would answer each answer, so they start nothing, unless
// the node asks for them.
func TestSlackTriggerDoesNotStartOnTheAppsOwnEvents(t *testing.T) {
	const secret = "signing-secret"

	h := newHarness(t)
	trigger := func(options map[string]any) string {
		return chatTrigger(t, h, nodes.SlackTriggerNodeType, nodes.SlackCredentialType,
			map[string]string{"accessToken": "xoxb-test", "signatureSecret": secret},
			map[string]any{"path": "slack", "trigger": []any{"any_event"}, "watchWorkspace": true, "options": options})
	}
	careful, open := trigger(map[string]any{}), trigger(map[string]any{"ownEvents": true})

	const envelope = `{"type":"event_callback","api_app_id":"A1","authorizations":[{"user_id":"UBOT","is_bot":true},{"user_id":"UADA","is_bot":false}],"event":`
	for name, test := range map[string]struct {
		event string
		own   bool
	}{
		"a person's message":                  {`{"type":"message","channel":"C1","user":"UADA","text":"hi"}`, false},
		"another app's message":               {`{"type":"message","subtype":"bot_message","channel":"C1","bot_id":"B2","app_id":"A2","text":"build failed"}`, false},
		"a person's edit":                     {`{"type":"message","subtype":"message_changed","channel":"C1","message":{"user":"UADA","text":"hi!"},"previous_message":{"user":"UADA","text":"hi"}}`, false},
		"its own message":                     {`{"type":"message","channel":"C1","user":"UBOT","bot_id":"B1","app_id":"A1","text":"hello"}`, true},
		"its own message under another name":  {`{"type":"message","subtype":"bot_message","channel":"C1","bot_id":"B1","app_id":"A1","username":"Helper","text":"hello"}`, true},
		"its own message, edited":             {`{"type":"message","subtype":"message_changed","channel":"C1","message":{"user":"UBOT","app_id":"A1","text":"hello!"},"previous_message":{"user":"UBOT","app_id":"A1","text":"hello"}}`, true},
		"its own message, deleted":            {`{"type":"message","subtype":"message_deleted","channel":"C1","previous_message":{"user":"UBOT","app_id":"A1","text":"hello"}}`, true},
		"its own message, by its profile":     {`{"type":"message","channel":"C1","bot_id":"B1","bot_profile":{"app_id":"A1"},"text":"hello"}`, true},
		"its own message, with a preview":     {`{"type":"message","subtype":"message_changed","channel":"C1","message":{"user":"UBOT","text":"a link"}}`, true},
		"a file it shared":                    {`{"type":"file_shared","channel_id":"C1","file_id":"F1","user_id":"UBOT"}`, true},
		"a file a person shared":              {`{"type":"file_shared","channel_id":"C1","file_id":"F1","user_id":"UADA"}`, false},
		"a channel it made":                   {`{"type":"channel_created","channel":{"id":"C2","creator":"UBOT"}}`, true},
		"a channel a person made":             {`{"type":"channel_created","channel":{"id":"C2","creator":"UADA"}}`, false},
		"a person who joins":                  {`{"type":"team_join","user":{"id":"UNEW"}}`, false},
		"its own reaction":                    {`{"type":"reaction_added","user":"UBOT","item":{"channel":"C1"}}`, true},
		"a reaction of a person":              {`{"type":"reaction_added","user":"UADA","item":{"channel":"C1"},"item_user":"UBOT"}`, false},
		"a person who mentions it":            {`{"type":"app_mention","channel":"C1","user":"UADA","text":"<@UBOT> help"}`, false},
		"a message with neither app nor user": {`{"type":"message","channel":"C1","text":"hi"}`, false},
	} {
		for address, want := range map[string]int{careful: map[bool]int{true: 0, false: 1}[test.own], open: 1} {
			body, now, before := envelope+test.event+"}", unixAgo(0), h.queuedCount()
			request := httptest.NewRequest(http.MethodPost, address, strings.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set(nodes.SlackTimestampHeader, now)
			request.Header.Set(nodes.SlackSignatureHeader, slackSign(secret, now, body))
			recorder := httptest.NewRecorder()
			h.handler.ServeHTTP(recorder, request)
			if queued := h.queuedCount() - before; recorder.Code != http.StatusOK || queued != want {
				t.Errorf("%s, own events %v: answered %d and queued %d execution(s), want 200 and %d", name, address == open, recorder.Code, queued, want)
			}
		}
	}
}

// Meta reports sent, delivered and read for every message an account sends, under
// the field it reports received ones. A workflow that sends one for each would
// start itself, so a status starts only a node that asks for it.
func TestWhatsAppTriggerStartsOnAStatusOnlyWhenAsked(t *testing.T) {
	const secret = "app-secret"

	h := newHarness(t)
	trigger := func(statuses ...any) string {
		return chatTrigger(t, h, nodes.WhatsAppTriggerNodeType, nodes.WhatsAppTriggerCredentialType,
			map[string]string{"clientSecret": secret, "verifyToken": "token"},
			map[string]any{"path": "whatsapp", "updates": []any{"messages"}, "options": map[string]any{"messageStatusUpdates": statuses}})
	}
	none, read, all := trigger(), trigger("read"), trigger("all")

	for name, test := range map[string]struct {
		value string
		want  map[string]int
	}{
		"a message":              {`{"messages":[{"from":"62812","text":{"body":"hi"}}]}`, map[string]int{none: 1, read: 1, all: 1}},
		"delivered":              {`{"statuses":[{"id":"w1","status":"delivered"}]}`, map[string]int{none: 0, read: 0, all: 1}},
		"read":                   {`{"statuses":[{"id":"w1","status":"read"}]}`, map[string]int{none: 0, read: 1, all: 1}},
		"an error of Meta's own": {`{"errors":[{"code":131051}]}`, map[string]int{none: 1, read: 1, all: 1}},
	} {
		for address, want := range test.want {
			body, before := `{"object":"whatsapp_business_account","entry":[{"id":"1","changes":[{"field":"messages","value":`+test.value+`}]}]}`, h.queuedCount()
			request := httptest.NewRequest(http.MethodPost, address, strings.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set(nodes.WhatsAppSignatureHeader, metaSign(secret, body))
			recorder := httptest.NewRecorder()
			h.handler.ServeHTTP(recorder, request)
			if queued := h.queuedCount() - before; recorder.Code != http.StatusOK || queued != want {
				t.Errorf("%s: answered %d and queued %d execution(s), want 200 and %d", name, recorder.Code, queued, want)
			}
		}
	}
}

// metaSign is Meta's delivery signature: HMAC-SHA256 of the body under the
// app secret, hex, behind `sha256=`.
func metaSign(secret, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// Meta's callback handshake is a GET, and it is answered with the challenge
// only when it carries the verify token. It never starts a run.
func TestWhatsAppTriggerCompletesTheHandshakeOnlyWithTheVerifyToken(t *testing.T) {
	h := newHarness(t)
	address := chatTrigger(t, h, nodes.WhatsAppTriggerNodeType, nodes.WhatsAppTriggerCredentialType,
		map[string]string{"clientSecret": "app-secret", "verifyToken": "chosen-verify-token"},
		map[string]any{"path": "whatsapp", "updates": []any{"messages"}})

	for _, test := range []struct {
		name   string
		query  url.Values
		status int
		body   string
	}{
		{"the right token", url.Values{"hub.mode": {"subscribe"}, "hub.verify_token": {"chosen-verify-token"}, "hub.challenge": {"1158201444"}}, http.StatusOK, "1158201444"},
		{"a wrong token", url.Values{"hub.mode": {"subscribe"}, "hub.verify_token": {"guess"}, "hub.challenge": {"1158201444"}}, http.StatusUnauthorized, ""},
		{"the app secret offered as the token", url.Values{"hub.mode": {"subscribe"}, "hub.verify_token": {"app-secret"}, "hub.challenge": {"1158201444"}}, http.StatusUnauthorized, ""},
		{"no token", url.Values{"hub.mode": {"subscribe"}, "hub.challenge": {"1158201444"}}, http.StatusUnauthorized, ""},
		{"another mode", url.Values{"hub.mode": {"unsubscribe"}, "hub.verify_token": {"chosen-verify-token"}, "hub.challenge": {"1158201444"}}, http.StatusUnauthorized, ""},
		{"no challenge", url.Values{"hub.mode": {"subscribe"}, "hub.verify_token": {"chosen-verify-token"}}, http.StatusUnauthorized, ""},
		{"a bare GET", url.Values{}, http.StatusUnauthorized, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			h.handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, address+"?"+test.query.Encode(), nil))
			if recorder.Code != test.status {
				t.Fatalf("status = %d, want %d (body: %s)", recorder.Code, test.status, recorder.Body)
			}
			if test.status == http.StatusOK && recorder.Body.String() != test.body {
				t.Fatalf("body = %q, want the challenge %q", recorder.Body, test.body)
			}
			if test.status != http.StatusOK && strings.Contains(recorder.Body.String(), "1158201444") {
				t.Fatalf("a refused handshake echoed the challenge: %s", recorder.Body)
			}
		})
	}
	if queued := h.queuedCount(); queued != 0 {
		t.Errorf("the handshake queued %d execution(s), want none", queued)
	}
}

// A WhatsApp delivery starts a run only when it carries Meta's signature over
// exactly these bytes.
func TestWhatsAppTriggerRunsOnlyADeliveryMetaSigned(t *testing.T) {
	const secret = "app-secret"
	const delivery = `{"object":"whatsapp_business_account","entry":[{"id":"1","changes":[{"field":"messages","value":{"messages":[{"from":"62812","text":{"body":"hi"}}]}}]}]}`

	h := newHarness(t)
	address := chatTrigger(t, h, nodes.WhatsAppTriggerNodeType, nodes.WhatsAppTriggerCredentialType,
		map[string]string{"clientSecret": secret, "verifyToken": "chosen-verify-token"},
		map[string]any{"path": "whatsapp", "updates": []any{"messages"}})

	for _, test := range []struct {
		name   string
		body   string
		header string
		value  string
		status int
		queued int
	}{
		{"a signed delivery", delivery, nodes.WhatsAppSignatureHeader, metaSign(secret, delivery), http.StatusOK, 1},
		{"a signature that is not Meta's", delivery, nodes.WhatsAppSignatureHeader, "sha256=" + strings.Repeat("a", 64), http.StatusUnauthorized, 0},
		{"a signature made with the verify token", delivery, nodes.WhatsAppSignatureHeader, metaSign("chosen-verify-token", delivery), http.StatusUnauthorized, 0},
		{"a body changed after signing", strings.Replace(delivery, `"hi"`, `"pay"`, 1), nodes.WhatsAppSignatureHeader, metaSign(secret, delivery), http.StatusUnauthorized, 0},
		{"a digest without its prefix", delivery, nodes.WhatsAppSignatureHeader, strings.TrimPrefix(metaSign(secret, delivery), "sha256="), http.StatusUnauthorized, 0},
		{"only the older SHA-1 header", delivery, "X-Hub-Signature", metaSign(secret, delivery), http.StatusUnauthorized, 0},
		{"no signature header", delivery, "", "", http.StatusUnauthorized, 0},
		{"a signed field the node did not select", strings.Replace(delivery, `"field":"messages"`, `"field":"security"`, 1), nodes.WhatsAppSignatureHeader,
			metaSign(secret, strings.Replace(delivery, `"field":"messages"`, `"field":"security"`, 1)), http.StatusOK, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			before := h.queuedCount()
			request := httptest.NewRequest(http.MethodPost, address, strings.NewReader(test.body))
			request.Header.Set("Content-Type", "application/json")
			if test.header != "" {
				request.Header.Set(test.header, test.value)
			}
			recorder := httptest.NewRecorder()
			h.handler.ServeHTTP(recorder, request)
			if recorder.Code != test.status {
				t.Fatalf("status = %d, want %d (body: %s)", recorder.Code, test.status, recorder.Body)
			}
			if queued := h.queuedCount() - before; queued != test.queued {
				t.Fatalf("queued %d execution(s), want %d", queued, test.queued)
			}
		})
	}

	// A POST dressed as the handshake proves nothing: only a GET is one.
	recorder := httptest.NewRecorder()
	h.handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost,
		address+"?hub.mode=subscribe&hub.verify_token=chosen-verify-token&hub.challenge=7", strings.NewReader(delivery)))
	if recorder.Code != http.StatusUnauthorized {
		t.Errorf("an unsigned POST carrying the verify token answered %d, want 401", recorder.Code)
	}
}
