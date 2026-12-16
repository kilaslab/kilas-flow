package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/api/handlers"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/credentials"
)

// fakeSlack stands in for Slack's oauth.v2.access and auth.test. It answers
// a code exchange only for the credential's own app, with the secret in the
// body as Slack takes it, and answers 200 with ok:false otherwise, as Slack
// does.
type fakeSlack struct {
	server *httptest.Server
	mu     sync.Mutex
	forms  []string
	auth   []string
}

func newFakeSlack(t *testing.T) *fakeSlack {
	t.Helper()
	fake := &fakeSlack{}
	fake.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/auth.test" {
			fake.mu.Lock()
			fake.auth = append(fake.auth, r.Header.Get("Authorization"))
			fake.mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"team":"Acme","user":"deploy-bot","team_id":"T1","user_id":"U0BOT"}`))
			return
		}
		if err := r.ParseForm(); err != nil {
			t.Errorf("ParseForm: %v", err)
		}
		fake.mu.Lock()
		fake.forms = append(fake.forms, r.PostForm.Encode())
		fake.mu.Unlock()
		if r.PostForm.Get("client_id") != "slack-app" || r.PostForm.Get("client_secret") != "slack-secret" {
			_, _ = w.Write([]byte(`{"ok":false,"error":"invalid_client_id"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true, "access_token": "xoxb-bot", "token_type": "bot", "scope": "chat:write,users:read",
			"bot_user_id": "U0BOT", "team": map[string]any{"id": "T1", "name": "Acme"},
			"authed_user": map[string]any{"id": "U1", "scope": "search:read", "access_token": "xoxp-user", "token_type": "user"},
		})
	}))
	t.Cleanup(fake.server.Close)
	return fake
}

func slackOAuthAPI(t *testing.T, google *fakeGoogle, slack *fakeSlack) (http.Handler, func(string) map[string]string) {
	t.Helper()
	cfg := config.Default()
	cfg.Server.PublicURL = "https://app.test"
	cfg.Google.ClientID = "platform-client"
	signingKey := make([]byte, 32)
	for index := range signingKey {
		signingKey[index] = byte(index + 9)
	}
	handler, store := credentialAPI(t, api.Deps{
		Config: cfg, OAuthSigningKey: signingKey,
		OAuthTokenURL: google.server.URL, OAuthHTTP: google.server.Client(), OAuthIdentityURL: google.identityURL(),
		SlackTokenURL: slack.server.URL + "/api/oauth.v2.access", SlackIdentityURL: slack.server.URL + "/api/auth.test",
	})
	return handler, func(id string) map[string]string { return storedGoogleTokens(t, store, id) }
}

// The Slack credential connects through the same popup and browser-bound
// state as the other Connect types, against Slack's install flow with the
// credential's own app: bot scopes and user scopes as Slack lists them, no
// PKCE, the secret in the exchange's body, both tokens stored and the
// workspace named.
func TestSlackConnectStoresTheBotAndUserTokens(t *testing.T) {
	google := newFakeGoogle(t)
	slack := newFakeSlack(t)
	handler, stored := slackOAuthAPI(t, google, slack)

	created := storeCredential(t, handler, "Slack", credentials.SlackOAuthType, map[string]string{
		"clientId": "slack-app", "clientSecret": "slack-secret", "scope": "chat:write users:read", "userScope": "search:read",
	})
	if created.Connected == nil || *created.Connected {
		t.Fatalf("connected = %v before Connect, want false", created.Connected)
	}
	start := startConnect(t, handler, google, created.ID)
	if start.authorize.Scheme != "https" || start.authorize.Host != "slack.com" || start.authorize.Path != "/oauth/v2/authorize" {
		t.Fatalf("authorize URL = %s, want Slack's", start.authorize)
	}
	query := start.authorize.Query()
	if query.Get("client_id") != "slack-app" || query.Get("scope") != "chat:write,users:read" || query.Get("user_scope") != "search:read" {
		t.Fatalf("authorize URL = %s, want the credential's app, bot and user scopes", start.authorize)
	}
	if got := query.Get("redirect_uri"); got != "https://app.test"+handlers.OAuthCallbackPath {
		t.Fatalf("redirect_uri = %q", got)
	}
	if query.Has("code_challenge") {
		t.Fatalf("authorize URL = %s, want no PKCE challenge", start.authorize)
	}

	callback := finishConnect(t, handler, start.state(), start.cookies)
	if !connected(callback) {
		t.Fatalf("callback = %s, want connected", callback.Body)
	}
	if google.exchanges.Load() != 0 {
		t.Fatal("the Slack code went to the Google token endpoint")
	}
	slack.mu.Lock()
	forms, auth := append([]string(nil), slack.forms...), append([]string(nil), slack.auth...)
	slack.mu.Unlock()
	if len(forms) != 1 || !strings.Contains(forms[0], "code=auth-code") || strings.Contains(forms[0], "code_verifier") ||
		!strings.Contains(forms[0], "redirect_uri=") {
		t.Fatalf("token forms = %v, want one code exchange with the redirect and no verifier", forms)
	}
	if len(auth) != 1 || auth[0] != "Bearer xoxb-bot" {
		t.Fatalf("auth.test calls = %v, want one with the bot token", auth)
	}
	fields := stored(created.ID)
	if fields["access_token"] != "xoxb-bot" || fields["user_access_token"] != "xoxp-user" || fields["refresh_token"] != "" {
		t.Fatalf("stored fields = %v, want the bot and user tokens and no refresh token", fields)
	}
	listed := requestJSON[credentialResource](t, handler, http.MethodGet, "/api/v1/credentials/"+created.ID, nil, http.StatusOK)
	if listed.Connected == nil || !*listed.Connected || listed.ConnectedAs != "Acme (deploy-bot)" {
		t.Fatalf("listed = connected %v as %q, want connected as Acme (deploy-bot)", listed.Connected, listed.ConnectedAs)
	}
	if listed.Fields["access_token"] != credentials.RedactedValue || listed.Fields["user_access_token"] != credentials.RedactedValue ||
		strings.Join(listed.AllowedDomains, ",") != "slack.com" {
		t.Fatalf("listed = %v, domains %v; want both tokens masked and Slack's host", listed.Fields, listed.AllowedDomains)
	}

	// Slack refuses an exchange with 200 and ok:false; the popup says so and
	// nothing is stored over the working sign-in.
	refused := storeCredential(t, handler, "Other", credentials.SlackOAuthType, map[string]string{"clientId": "other-app", "clientSecret": "x"})
	start = startConnect(t, handler, google, refused.ID)
	callback = finishConnect(t, handler, start.state(), start.cookies)
	if connected(callback) || !strings.Contains(callback.Body.String(), "invalid_client_id") {
		t.Fatalf("callback = %s, want Slack's refusal", callback.Body)
	}
	if fields := stored(refused.ID); fields["access_token"] != "" {
		t.Fatalf("a refused exchange stored %v", fields)
	}
}
