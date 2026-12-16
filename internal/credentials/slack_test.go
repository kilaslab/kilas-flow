package credentials_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/credentials"
)

// Slack's OAuth v2 sign-in against a stand-in for oauth.v2.access and
// auth.test. The client ID, secret, codes and tokens are this file's own.

func TestSlackOAuthIsAConnectTypeWithItsOwnScopesAndHost(t *testing.T) {
	t.Parallel()
	if !credentials.IsConnectOAuth(credentials.SlackOAuthType) || !credentials.IsSlackOAuth(credentials.SlackOAuthType) {
		t.Fatal("the Slack OAuth type does not connect through the Connect popup")
	}
	if credentials.IsGoogleOAuth(credentials.SlackOAuthType) || credentials.IsMicrosoftOAuth(credentials.SlackOAuthType) {
		t.Fatal("the Slack OAuth type is read as Google's or Microsoft's")
	}
	if got := credentials.ConnectDefaultScope(credentials.SlackOAuthType); got != credentials.SlackDefaultScope {
		t.Fatalf("ConnectDefaultScope() = %q, want %q", got, credentials.SlackDefaultScope)
	}
	for _, scope := range []string{"chat:write", "channels:history", "users:read", "users.profile:read"} {
		if !strings.Contains(" "+credentials.SlackDefaultScope+" ", " "+scope+" ") {
			t.Errorf("the default bot scope lacks %q, which the node needs", scope)
		}
	}
	if got := credentials.SlackUserScope(map[string]string{}); got != "search:read" {
		t.Errorf("SlackUserScope(unsaved) = %q, want search:read", got)
	}
	if got := credentials.SlackUserScope(map[string]string{"userScope": " "}); got != "" {
		t.Errorf("SlackUserScope(cleared) = %q, want none: the bot alone", got)
	}
	record := credentials.Record{Type: credentials.SlackOAuthType}
	credentials.ApplyDefaultDomains(&record)
	if strings.Join(record.AllowedDomains, ",") != "slack.com" {
		t.Fatalf("default domains = %v, want Slack's API host alone", record.AllowedDomains)
	}
	// An app without token rotation issues no refresh token: the bot token
	// is what makes the credential connected.
	for _, test := range []struct {
		secrets []string
		want    bool
	}{
		{[]string{"clientSecret", "access_token"}, true},
		{[]string{"clientSecret", "access_token", "refresh_token"}, true},
		{[]string{"clientSecret"}, false},
	} {
		connected, isOAuth := credentials.OAuthConnected(credentials.Record{Type: credentials.SlackOAuthType, SetSecrets: test.secrets})
		if connected != test.want || !isOAuth {
			t.Errorf("OAuthConnected(%v) = (%v, %v), want (%v, true)", test.secrets, connected, isOAuth, test.want)
		}
	}
	// Saving the credential again keeps the account while a bot token is
	// held, rotating or not.
	merged := map[string]string{"clientId": "c", "access_token": "xoxb-1", "account": "Acme (deploy)"}
	credentials.ForgetStaleGoogleAccount(credentials.SlackOAuthType, map[string]string{"clientId": "c"}, merged)
	if merged["account"] != "Acme (deploy)" {
		t.Errorf("the account was forgotten for a connected credential without a refresh token: %v", merged)
	}
}

func TestSlackAuthorizeURLAsksForBotAndUserScopesWithoutPKCE(t *testing.T) {
	t.Parallel()
	raw := credentials.SlackAuthorizeURL("slack-client", "https://flows.example.test/oauth/callback",
		"chat:write  users:read", "search:read,users:read", "signed-state")
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed.Scheme != "https" || parsed.Host != "slack.com" || parsed.Path != "/oauth/v2/authorize" {
		t.Fatalf("authorize URL = %s, want Slack's", raw)
	}
	query := parsed.Query()
	want := map[string]string{
		"client_id": "slack-client", "scope": "chat:write,users:read", "user_scope": "search:read,users:read",
		"redirect_uri": "https://flows.example.test/oauth/callback", "state": "signed-state",
	}
	for key, value := range want {
		if query.Get(key) != value {
			t.Errorf("%s = %q, want %q", key, query.Get(key), value)
		}
	}
	if len(query) != len(want) {
		t.Errorf("query = %v, want only %v (no PKCE: Slack offers it to public clients only)", query, want)
	}
	if bot := credentials.SlackAuthorizeURL("c", "https://r.test/cb", "chat:write", "", "s"); strings.Contains(bot, "user_scope") {
		t.Errorf("authorize URL with no user scope = %s, want no user_scope", bot)
	}
}

// slackTokenStub is oauth.v2.access: the code exchange issues both tokens,
// rotating when rotate is set; a refresh hands out the next generation of
// whichever token's refresh token it was given.
type slackTokenStub struct {
	*httptest.Server
	mu    sync.Mutex
	forms []url.Values
}

func newSlackTokenStub(t *testing.T, rotate bool, refuse string) *slackTokenStub {
	t.Helper()
	stub := &slackTokenStub{}
	stub.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "" {
			t.Errorf("token request %s with Authorization %q, want a POST with the client in the body", r.Method, r.Header.Get("Authorization"))
		}
		if err := r.ParseForm(); err != nil {
			t.Errorf("ParseForm: %v", err)
		}
		stub.mu.Lock()
		stub.forms = append(stub.forms, r.PostForm)
		stub.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if refuse != "" {
			// Slack answers 200 to a refused request.
			_, _ = w.Write([]byte(`{"ok":false,"error":"` + refuse + `"}`))
			return
		}
		var answer map[string]any
		switch r.PostForm.Get("grant_type") {
		case "refresh_token":
			kind := "bot"
			if strings.HasPrefix(r.PostForm.Get("refresh_token"), "user-") {
				kind = "user"
			}
			answer = map[string]any{"ok": true, "access_token": "xoxe." + kind + "-2", "token_type": kind,
				"refresh_token": kind + "-refresh-2", "expires_in": 43200}
		default:
			answer = map[string]any{"ok": true, "access_token": "xoxb-1", "token_type": "bot", "scope": "chat:write,users:read",
				"bot_user_id": "U0BOT", "team": map[string]any{"id": "T1", "name": "Acme"},
				"authed_user": map[string]any{"id": "U1", "scope": "search:read", "access_token": "xoxp-1", "token_type": "user"}}
			if rotate {
				answer["refresh_token"], answer["expires_in"] = "bot-refresh-1", 43200
				user := answer["authed_user"].(map[string]any)
				user["refresh_token"], user["expires_in"] = "user-refresh-1", 43200
			}
		}
		_ = json.NewEncoder(w).Encode(answer)
	}))
	t.Cleanup(stub.Close)
	return stub
}

func (stub *slackTokenStub) received() []url.Values {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	return append([]url.Values(nil), stub.forms...)
}

func TestSlackCodeExchangeStoresTheBotAndTheUserToken(t *testing.T) {
	t.Parallel()
	for _, rotate := range []bool{false, true} {
		stub := newSlackTokenStub(t, rotate, "")
		fields, err := credentials.ExchangeSlackCode(t.Context(), stub.Client(), stub.URL, "slack-client", "slack-secret",
			"https://flows.example.test/oauth/callback", "slack-code")
		if err != nil {
			t.Fatalf("rotate=%v: ExchangeSlackCode() error = %v", rotate, err)
		}
		form := stub.received()[0]
		for key, want := range map[string]string{
			"client_id": "slack-client", "client_secret": "slack-secret", "code": "slack-code",
			"redirect_uri": "https://flows.example.test/oauth/callback",
		} {
			if form.Get(key) != want {
				t.Errorf("rotate=%v: form %s = %q, want %q", rotate, key, form.Get(key), want)
			}
		}
		if fields["access_token"] != "xoxb-1" || fields["user_access_token"] != "xoxp-1" || fields["scope"] != "chat:write users:read" {
			t.Fatalf("rotate=%v: fields = %#v", rotate, fields)
		}
		for _, key := range []string{"refresh_token", "expiry", "user_refresh_token", "user_expiry"} {
			if _, written := fields[key]; !written {
				t.Errorf("rotate=%v: %s is not written, so a reconnect could keep the previous sign-in's", rotate, key)
			}
			if (fields[key] != "") != rotate {
				t.Errorf("rotate=%v: %s = %q", rotate, key, fields[key])
			}
		}
		if rotate {
			expiry, err := time.Parse(time.RFC3339, fields["expiry"])
			if err != nil || time.Until(expiry) < 11*time.Hour || time.Until(expiry) > 13*time.Hour {
				t.Errorf("expiry = %q, want twelve hours ahead", fields["expiry"])
			}
		}
	}
}

// Slack answers 200 to a refused exchange. The refusal is an error that names
// Slack's code and nothing the request carried.
func TestSlackCodeExchangeRefusalNamesSlacksCodeOnly(t *testing.T) {
	t.Parallel()
	stub := newSlackTokenStub(t, false, "invalid_code")
	_, err := credentials.ExchangeSlackCode(t.Context(), stub.Client(), stub.URL, "slack-client", "slack-secret", "https://r.test/cb", "slack-code")
	if err == nil || !strings.Contains(err.Error(), "invalid_code") {
		t.Fatalf("error = %v, want Slack's code", err)
	}
	if strings.Contains(err.Error(), "slack-secret") || strings.Contains(err.Error(), "slack-code") {
		t.Fatalf("the error carries what was sent: %v", err)
	}
}

// With token rotation on, a refresh renews each token that is close to its
// expiry with its own refresh token, and Slack's new refresh tokens are kept.
func TestSlackRefreshRenewsEachRotatingToken(t *testing.T) {
	t.Parallel()
	stub := newSlackTokenStub(t, true, "")
	now := time.Now().UTC()
	expired := now.Add(-time.Minute).Format(time.RFC3339)
	fields := map[string]string{
		"access_token": "xoxe.xoxb-1", "refresh_token": "bot-refresh-1", "expiry": expired,
		"user_access_token": "xoxe.xoxp-1", "user_refresh_token": "user-refresh-1", "user_expiry": expired,
	}
	if !credentials.SlackTokenNeedsRefresh(fields, now) {
		t.Fatal("an expired rotating token does not need a refresh")
	}
	renewed, err := credentials.RefreshSlackTokens(t.Context(), stub.Client(), stub.URL, "slack-client", "slack-secret", fields, now)
	if err != nil {
		t.Fatalf("RefreshSlackTokens() error = %v", err)
	}
	for key, want := range map[string]string{
		"access_token": "xoxe.bot-2", "refresh_token": "bot-refresh-2",
		"user_access_token": "xoxe.user-2", "user_refresh_token": "user-refresh-2",
	} {
		if renewed[key] != want {
			t.Errorf("renewed %s = %q, want %q", key, renewed[key], want)
		}
	}
	if renewed["expiry"] == "" || renewed["user_expiry"] == "" {
		t.Errorf("renewed = %#v, want both expiries", renewed)
	}
	forms := stub.received()
	if len(forms) != 2 || forms[0].Get("grant_type") != "refresh_token" || forms[0].Get("refresh_token") != "bot-refresh-1" ||
		forms[1].Get("refresh_token") != "user-refresh-1" || forms[0].Get("client_secret") != "slack-secret" {
		t.Fatalf("token requests = %v", forms)
	}

	// A token still fresh is left alone, and an app without rotation is
	// never refreshed.
	fresh := now.Add(time.Hour).Format(time.RFC3339)
	fields["expiry"], fields["user_expiry"] = fresh, expired
	renewed, err = credentials.RefreshSlackTokens(t.Context(), stub.Client(), stub.URL, "slack-client", "slack-secret", fields, now)
	if err != nil || renewed["access_token"] != "" || renewed["user_access_token"] != "xoxe.user-2" {
		t.Fatalf("renewed = %#v, %v, want the user token alone", renewed, err)
	}
	if credentials.SlackTokenNeedsRefresh(map[string]string{"access_token": "xoxb-1", "user_access_token": "xoxp-1"}, now) {
		t.Fatal("a credential without token rotation asks for a refresh")
	}
}

// A refused refresh is an error naming Slack's code; what was renewed before
// it is still handed back, because Slack has retired its old refresh token.
func TestSlackRefreshRefusalKeepsWhatWasRenewed(t *testing.T) {
	t.Parallel()
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_ = r.ParseForm()
		if r.PostForm.Get("refresh_token") == "user-refresh-1" {
			_, _ = w.Write([]byte(`{"ok":false,"error":"invalid_refresh_token"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"access_token":"xoxe.xoxb-2","token_type":"bot","refresh_token":"bot-refresh-2","expires_in":43200}`))
	}))
	t.Cleanup(server.Close)
	now := time.Now().UTC()
	expired := now.Add(-time.Minute).Format(time.RFC3339)
	renewed, err := credentials.RefreshSlackTokens(t.Context(), server.Client(), server.URL, "c", "s", map[string]string{
		"access_token": "a", "refresh_token": "bot-refresh-1", "expiry": expired,
		"user_access_token": "u", "user_refresh_token": "user-refresh-1", "user_expiry": expired,
	}, now)
	if err == nil || !strings.Contains(err.Error(), "invalid_refresh_token") || !strings.Contains(err.Error(), "user token") {
		t.Fatalf("error = %v, want the user token's refusal", err)
	}
	if renewed["refresh_token"] != "bot-refresh-2" || calls != 2 {
		t.Fatalf("renewed = %#v after %d calls, want the bot token's new refresh token kept", renewed, calls)
	}
}

func TestSlackAccountIsTheWorkspaceAndIdentityAuthTestNames(t *testing.T) {
	t.Parallel()
	answer := `{"ok":true,"team":"Acme Corp","user":"deploy-bot","team_id":"T1"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer xoxb-1" {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(server.Close)
	account, err := credentials.FetchOAuthAccount(t.Context(), server.Client(), credentials.SlackOAuthType, server.URL, "xoxb-1")
	if err != nil || account != "Acme Corp (deploy-bot)" {
		t.Fatalf("FetchOAuthAccount() = %q, %v", account, err)
	}
	answer = `{"ok":false,"error":"invalid_auth"}`
	if account, err := credentials.FetchOAuthAccount(t.Context(), server.Client(), credentials.SlackOAuthType, server.URL, "xoxb-1"); err == nil {
		t.Fatalf("FetchOAuthAccount() = %q for a refused token, want an error", account)
	}
}
