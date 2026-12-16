package api_test

import (
	"encoding/base64"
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

// fakeReddit stands in for Reddit's token endpoint and /api/v1/me. It answers
// a code exchange only for a client that authenticated with HTTP Basic and
// sent the User-Agent Reddit asks for, and records what it was sent.
type fakeReddit struct {
	server *httptest.Server
	mu     sync.Mutex
	forms  []string
	me     []string
}

func newFakeReddit(t *testing.T) *fakeReddit {
	t.Helper()
	fake := &fakeReddit{}
	fake.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("User-Agent") != credentials.RedditUserAgent {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if r.URL.Path == "/api/v1/me" {
			fake.mu.Lock()
			fake.me = append(fake.me, r.Header.Get("Authorization"))
			fake.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"name": "kilas_bot", "total_karma": 1})
			return
		}
		if r.Header.Get("Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte("reddit-app:reddit-secret")) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message": "Unauthorized", "error": 401}`))
			return
		}
		if err := r.ParseForm(); err != nil {
			t.Errorf("ParseForm: %v", err)
		}
		fake.mu.Lock()
		fake.forms = append(fake.forms, r.PostForm.Encode())
		fake.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "reddit-access", "refresh_token": "reddit-refresh", "token_type": "bearer",
			"expires_in": 86400, "scope": "identity read submit",
		})
	}))
	t.Cleanup(fake.server.Close)
	return fake
}

func redditOAuthAPI(t *testing.T, google *fakeGoogle, reddit *fakeReddit) (http.Handler, func(string) map[string]string) {
	t.Helper()
	cfg := config.Default()
	cfg.Server.PublicURL = "https://app.test"
	cfg.Google.ClientID = "platform-client"
	signingKey := make([]byte, 32)
	for index := range signingKey {
		signingKey[index] = byte(index + 5)
	}
	handler, store := credentialAPI(t, api.Deps{
		Config: cfg, OAuthSigningKey: signingKey,
		OAuthTokenURL: google.server.URL, OAuthHTTP: google.server.Client(), OAuthIdentityURL: google.identityURL(),
		RedditTokenURL: reddit.server.URL + "/api/v1/access_token", RedditIdentityURL: reddit.server.URL + "/api/v1/me",
	})
	return handler, func(id string) map[string]string { return storedGoogleTokens(t, store, id) }
}

// The Reddit credential connects through the same popup and browser-bound
// state as the Google and Microsoft types, against Reddit's endpoints with
// the credential's own web app: a permanent grant, the scopes the node needs,
// the client authenticated with HTTP Basic, and the account named u/<name>.
func TestRedditConnectSignsInWithTheCredentialsOwnApp(t *testing.T) {
	google := newFakeGoogle(t)
	reddit := newFakeReddit(t)
	handler, stored := redditOAuthAPI(t, google, reddit)

	created := storeCredential(t, handler, "Reddit", credentials.RedditOAuthType, map[string]string{
		"clientId": "reddit-app", "clientSecret": "reddit-secret",
	})
	start := startConnect(t, handler, google, created.ID)
	if start.authorize.Scheme != "https" || start.authorize.Host != "www.reddit.com" || start.authorize.Path != "/api/v1/authorize" {
		t.Fatalf("authorize URL = %s, want Reddit's", start.authorize)
	}
	query := start.authorize.Query()
	if query.Get("client_id") != "reddit-app" || query.Get("duration") != "permanent" || query.Get("response_type") != "code" {
		t.Fatalf("authorize URL = %s, want the credential's app asking for a permanent code grant", start.authorize)
	}
	if query.Get("scope") != credentials.RedditDefaultScope {
		t.Fatalf("scope = %q, want %q", query.Get("scope"), credentials.RedditDefaultScope)
	}
	if got := query.Get("redirect_uri"); got != "https://app.test"+handlers.OAuthCallbackPath {
		t.Fatalf("redirect_uri = %q", got)
	}
	if query.Has("code_challenge") {
		t.Fatalf("authorize URL = %s, want no PKCE challenge, which Reddit does not take", start.authorize)
	}

	callback := finishConnect(t, handler, start.state(), start.cookies)
	if !connected(callback) {
		t.Fatalf("callback = %s, want connected", callback.Body)
	}
	if google.exchanges.Load() != 0 || google.identityAuth.Load() != nil {
		t.Fatal("the Reddit code went to the Google token endpoint")
	}
	reddit.mu.Lock()
	forms, me := append([]string(nil), reddit.forms...), append([]string(nil), reddit.me...)
	reddit.mu.Unlock()
	if len(forms) != 1 || !strings.Contains(forms[0], "grant_type=authorization_code") || !strings.Contains(forms[0], "code=auth-code") ||
		strings.Contains(forms[0], "reddit-secret") || strings.Contains(forms[0], "code_verifier") {
		t.Fatalf("token forms = %v, want one code exchange with the secret in the Basic header alone", forms)
	}
	if len(me) != 1 || me[0] != "Bearer reddit-access" {
		t.Fatalf("/api/v1/me calls = %v, want one with the fresh token", me)
	}
	fields := stored(created.ID)
	if fields["access_token"] != "reddit-access" || fields["refresh_token"] != "reddit-refresh" || fields["expiry"] == "" {
		t.Fatalf("stored fields = %v, want the exchanged tokens and their expiry", fields)
	}
	listed := requestJSON[credentialResource](t, handler, http.MethodGet, "/api/v1/credentials/"+created.ID, nil, http.StatusOK)
	if listed.Connected == nil || !*listed.Connected || listed.ConnectedAs != "u/kilas_bot" {
		t.Fatalf("listed = connected %v as %q, want connected as u/kilas_bot", listed.Connected, listed.ConnectedAs)
	}
	if listed.Fields["access_token"] != credentials.RedactedValue || strings.Join(listed.AllowedDomains, ",") != "oauth.reddit.com" {
		t.Fatalf("listed = token %q, domains %v; want the token masked and Reddit's API host", listed.Fields["access_token"], listed.AllowedDomains)
	}
}
