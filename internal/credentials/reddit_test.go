package credentials_test

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/credentials"
)

// Reddit's sign-in against a stand-in for its token and identity endpoints.
// The client ID, secret, codes and tokens are this file's own.

func TestRedditIsAConnectTypeWithItsOwnScopeAndHost(t *testing.T) {
	t.Parallel()
	if !credentials.IsConnectOAuth(credentials.RedditOAuthType) || !credentials.IsRedditOAuth(credentials.RedditOAuthType) {
		t.Fatal("the Reddit type does not connect through the Connect popup")
	}
	if credentials.IsGoogleOAuth(credentials.RedditOAuthType) || credentials.IsMicrosoftOAuth(credentials.RedditOAuthType) {
		t.Fatal("the Reddit type is read as Google's or Microsoft's")
	}
	if got := credentials.ConnectDefaultScope(credentials.RedditOAuthType); got != credentials.RedditDefaultScope {
		t.Fatalf("ConnectDefaultScope() = %q, want %q", got, credentials.RedditDefaultScope)
	}
	for _, scope := range []string{"identity", "read", "submit", "edit", "history", "mysubreddits"} {
		if !strings.Contains(" "+credentials.RedditDefaultScope+" ", " "+scope+" ") {
			t.Errorf("the default scope lacks %q, which the node needs", scope)
		}
	}
	record := credentials.Record{Type: credentials.RedditOAuthType}
	credentials.ApplyDefaultDomains(&record)
	if strings.Join(record.AllowedDomains, ",") != "oauth.reddit.com" {
		t.Fatalf("default domains = %v, want Reddit's API host alone", record.AllowedDomains)
	}
	connected, isOAuth := credentials.OAuthConnected(credentials.Record{Type: credentials.RedditOAuthType, SetSecrets: []string{"clientSecret", "refresh_token"}})
	if !connected || !isOAuth {
		t.Fatalf("OAuthConnected() = (%v, %v), want a connected OAuth credential", connected, isOAuth)
	}
	// The User-Agent contains nothing about whoever runs the instance.
	if strings.ContainsAny(credentials.RedditUserAgent, "@") || !strings.HasPrefix(credentials.RedditUserAgent, "server:kilasflow-reddit:") {
		t.Fatalf("User-Agent = %q", credentials.RedditUserAgent)
	}
}

func TestRedditAuthorizeURLAsksForAPermanentGrant(t *testing.T) {
	t.Parallel()
	raw := credentials.RedditAuthorizeURL("reddit-client", "https://flows.example.test/oauth/callback", credentials.RedditDefaultScope, "signed-state")
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed.Scheme != "https" || parsed.Host != "www.reddit.com" || parsed.Path != "/api/v1/authorize" {
		t.Fatalf("authorize URL = %s, want Reddit's", raw)
	}
	query := parsed.Query()
	want := map[string]string{
		"client_id": "reddit-client", "response_type": "code", "state": "signed-state",
		"redirect_uri": "https://flows.example.test/oauth/callback", "duration": "permanent", "scope": credentials.RedditDefaultScope,
	}
	for key, value := range want {
		if query.Get(key) != value {
			t.Errorf("%s = %q, want %q", key, query.Get(key), value)
		}
	}
	if len(query) != len(want) {
		t.Errorf("query = %v, want only %v", query, want)
	}
}

// The code exchange and the refresh authenticate the client with HTTP Basic
// and carry the User-Agent; the secret is never in the form.
func TestRedditTokenRequestsUseBasicAuthAndTheUserAgent(t *testing.T) {
	t.Parallel()
	var forms []url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s", r.Method)
		}
		if got, want := r.Header.Get("Authorization"), "Basic "+base64.StdEncoding.EncodeToString([]byte("reddit-client:reddit-secret")); got != want {
			t.Errorf("Authorization = %q, want %q", got, want)
		}
		if got := r.Header.Get("User-Agent"); got != credentials.RedditUserAgent {
			t.Errorf("User-Agent = %q", got)
		}
		if err := r.ParseForm(); err != nil {
			t.Errorf("ParseForm: %v", err)
		}
		forms = append(forms, r.PostForm)
		answer := map[string]any{"access_token": "reddit-access", "token_type": "bearer", "expires_in": 86400, "scope": "identity read"}
		if r.PostForm.Get("grant_type") == "authorization_code" {
			answer["refresh_token"] = "reddit-refresh"
		}
		_ = json.NewEncoder(w).Encode(answer)
	}))
	t.Cleanup(server.Close)

	fields, err := credentials.ExchangeRedditCode(t.Context(), server.Client(), server.URL, "reddit-client", "reddit-secret",
		"https://flows.example.test/oauth/callback", "reddit-code")
	if err != nil {
		t.Fatalf("ExchangeRedditCode() error = %v", err)
	}
	if fields["access_token"] != "reddit-access" || fields["refresh_token"] != "reddit-refresh" || fields["scope"] != "identity read" {
		t.Fatalf("fields = %#v", fields)
	}
	expiry, err := time.Parse(time.RFC3339, fields["expiry"])
	if err != nil || time.Until(expiry) < 23*time.Hour {
		t.Fatalf("expiry = %q, want about a day ahead", fields["expiry"])
	}
	fields, err = credentials.RefreshRedditToken(t.Context(), server.Client(), server.URL, "reddit-client", "reddit-secret", "reddit-refresh")
	if err != nil {
		t.Fatalf("RefreshRedditToken() error = %v", err)
	}
	if fields["access_token"] != "reddit-access" || fields["refresh_token"] != "" {
		t.Fatalf("refreshed fields = %#v, want a new access token and the stored refresh token left alone", fields)
	}
	want := []url.Values{
		{"grant_type": {"authorization_code"}, "code": {"reddit-code"}, "redirect_uri": {"https://flows.example.test/oauth/callback"}},
		{"grant_type": {"refresh_token"}, "refresh_token": {"reddit-refresh"}},
	}
	if len(forms) != 2 {
		t.Fatalf("token requests = %d, want 2", len(forms))
	}
	for index := range want {
		if forms[index].Encode() != want[index].Encode() {
			t.Errorf("token form %d = %v, want %v", index, forms[index], want[index])
		}
	}
}

func TestRedditTokenRefusalsNameNoSecret(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message": "Unauthorized", "error": 401}`))
	}))
	t.Cleanup(server.Close)
	_, err := credentials.RefreshRedditToken(t.Context(), server.Client(), server.URL, "reddit-client", "reddit-secret", "reddit-refresh")
	if err == nil {
		t.Fatal("a refused refresh succeeded")
	}
	if strings.Contains(err.Error(), "reddit-secret") || strings.Contains(err.Error(), "reddit-refresh") {
		t.Fatalf("error %q carries a secret", err)
	}
}

// The account is read from /api/v1/me's name and recorded as u/name.
func TestRedditAccountIsTheSignedInUsername(t *testing.T) {
	t.Parallel()
	for name, testCase := range map[string]struct {
		status  int
		body    string
		account string
	}{
		"a user":         {http.StatusOK, `{"name": "kilas_bot", "total_karma": 3}`, "u/kilas_bot"},
		"no name":        {http.StatusOK, `{"total_karma": 3}`, ""},
		"not a username": {http.StatusOK, `{"name": "<script>"}`, ""},
		"refused":        {http.StatusForbidden, `{"message": "Forbidden"}`, ""},
	} {
		identity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer reddit-access" || r.Header.Get("User-Agent") != credentials.RedditUserAgent {
				t.Errorf("%s: identity call carried Authorization %q, User-Agent %q", name, r.Header.Get("Authorization"), r.Header.Get("User-Agent"))
			}
			w.WriteHeader(testCase.status)
			_, _ = w.Write([]byte(testCase.body))
		}))
		account, err := credentials.FetchOAuthAccount(t.Context(), identity.Client(), credentials.RedditOAuthType, identity.URL, "reddit-access")
		identity.Close()
		if account != testCase.account || (err == nil) != (testCase.account != "") {
			t.Errorf("%s: FetchOAuthAccount() = %q, %v, want %q", name, account, err, testCase.account)
		}
	}
}

// An HTTP Request signed with the credential gets the User-Agent Reddit asks
// for when it names none, and keeps one it names.
func TestRedditCredentialAddsTheUserAgent(t *testing.T) {
	t.Parallel()
	fields := map[string]string{"access_token": "reddit-access"}
	request, _ := http.NewRequest(http.MethodGet, "https://oauth.reddit.com/api/v1/me", nil)
	if err := credentials.Apply(request, credentials.RedditOAuthType, fields); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if request.Header.Get("Authorization") != "Bearer reddit-access" || request.Header.Get("User-Agent") != credentials.RedditUserAgent {
		t.Fatalf("headers = %v", request.Header)
	}
	request, _ = http.NewRequest(http.MethodGet, "https://oauth.reddit.com/api/v1/me", nil)
	request.Header.Set("User-Agent", "web:my-flow:v2")
	if err := credentials.Apply(request, credentials.RedditOAuthType, fields); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if request.Header.Get("User-Agent") != "web:my-flow:v2" {
		t.Fatalf("User-Agent = %q, want the request's own kept", request.Header.Get("User-Agent"))
	}
}
