package api_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/api/handlers"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/credentials"
)

// fakeSupabaseAccount stands in for Supabase's token endpoint and its list of
// projects. It exchanges a code only for a client in HTTP Basic whose verifier
// answers the challenge the browser was sent with.
type fakeSupabaseAccount struct {
	server *httptest.Server
	mu     sync.Mutex
	// challenge is the one of the last authorize URL.
	challenge string
	forms     []url.Values
	listed    []string
	noRefresh bool
}

func newFakeSupabaseAccount(t *testing.T) *fakeSupabaseAccount {
	t.Helper()
	fake := &fakeSupabaseAccount{}
	fake.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/projects" {
			fake.listed = append(fake.listed, r.Header.Get("Authorization"))
			_, _ = w.Write([]byte(`[{"ref":"abcdefghijklmnopqrst","name":"Shop","status":"ACTIVE_HEALTHY","organization_slug":"acme"}]`))
			return
		}
		if r.URL.Path != "/v1/oauth/token" || r.Header.Get("Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte("supabase-app:sba_secret")) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if err := r.ParseForm(); err != nil {
			t.Errorf("ParseForm: %v", err)
		}
		fake.forms = append(fake.forms, r.PostForm)
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		if fake.challenge == "" || base64.RawURLEncoding.EncodeToString(sum[:]) != fake.challenge {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		answer := map[string]any{"access_token": "sbp_access", "refresh_token": "sbr_refresh", "token_type": "Bearer", "expires_in": 3600, "project_refs": nil}
		if fake.noRefresh {
			delete(answer, "refresh_token")
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(answer)
	}))
	t.Cleanup(fake.server.Close)
	return fake
}

// connect presses Connect on a credential in one browser and comes back.
func (fake *fakeSupabaseAccount) connect(t *testing.T, handler http.Handler, google *fakeGoogle, credentialID string) (connectStart, *httptest.ResponseRecorder) {
	t.Helper()
	start := startConnect(t, handler, google, credentialID)
	fake.mu.Lock()
	fake.challenge = start.authorize.Query().Get("code_challenge")
	fake.mu.Unlock()
	return start, finishConnect(t, handler, start.state(), start.cookies)
}

func supabaseOAuthAPI(t *testing.T, google *fakeGoogle, supabase *fakeSupabaseAccount) (http.Handler, func(string) map[string]string) {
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
		SupabaseTokenURL: supabase.server.URL + "/v1/oauth/token", SupabaseIdentityURL: supabase.server.URL + "/v1/projects",
	})
	return handler, func(id string) map[string]string { return storedGoogleTokens(t, store, id) }
}

// The Supabase account credential connects through the popup every provider
// uses, with the owner's own OAuth app, PKCE, the client in HTTP Basic, no
// scope asked for or missed, and the organization as its account. Its tokens
// are never listed.
func TestSupabaseConnectSignsInWithTheCredentialsOwnApp(t *testing.T) {
	google, supabase := newFakeGoogle(t), newFakeSupabaseAccount(t)
	handler, stored := supabaseOAuthAPI(t, google, supabase)
	created := storeCredential(t, handler, "Supabase", credentials.SupabaseOAuthType, map[string]string{"clientId": "supabase-app", "clientSecret": "sba_secret"})
	if created.Connected == nil || *created.Connected {
		t.Fatalf("connected = %v before Connect, want false", created.Connected)
	}

	start, callback := supabase.connect(t, handler, google, created.ID)
	query := start.authorize.Query()
	if start.authorize.Scheme != "https" || start.authorize.Host != "api.supabase.com" || start.authorize.Path != "/v1/oauth/authorize" {
		t.Fatalf("authorize URL = %s, want Supabase's", start.authorize)
	}
	if query.Get("client_id") != "supabase-app" || query.Get("response_type") != "code" || query.Get("code_challenge_method") != "S256" ||
		query.Get("redirect_uri") != "https://app.test"+handlers.OAuthCallbackPath || query.Has("scope") {
		t.Fatalf("authorize URL = %s", start.authorize)
	}
	if !connected(callback) {
		t.Fatalf("callback = %s, want connected", callback.Body)
	}
	if google.exchanges.Load() != 0 || google.identityAuth.Load() != nil {
		t.Fatal("the Supabase code or token went to Google")
	}
	supabase.mu.Lock()
	forms, listed := supabase.forms, supabase.listed
	supabase.mu.Unlock()
	if len(forms) != 1 || forms[0].Get("grant_type") != "authorization_code" || forms[0].Get("code") != "auth-code" ||
		forms[0].Get("redirect_uri") != query.Get("redirect_uri") || forms[0].Has("client_secret") {
		t.Fatalf("token forms = %v, want one code exchange with the secret in the Basic header alone", forms)
	}
	if len(listed) != 1 || listed[0] != "Bearer sbp_access" {
		t.Fatalf("project lists = %v, want one with the new token", listed)
	}
	fields := stored(created.ID)
	if fields["access_token"] != "sbp_access" || fields["refresh_token"] != "sbr_refresh" || fields["expiry"] == "" {
		t.Fatalf("stored = %v, want both tokens and the expiry", fields)
	}
	read := requestJSON[credentialResource](t, handler, http.MethodGet, "/api/v1/credentials/"+created.ID, nil, http.StatusOK)
	if read.Connected == nil || !*read.Connected || read.ConnectedAs != "organization acme" ||
		read.Fields["access_token"] != credentials.RedactedValue || read.Fields["refresh_token"] != credentials.RedactedValue ||
		strings.Join(read.AllowedDomains, ",") != "api.supabase.com" {
		t.Fatalf("listed = %+v", read)
	}

	// Another browser cannot finish a sign-in, and a used one cannot be used
	// again.
	if replay := finishConnect(t, handler, start.state(), start.cookies); connected(replay) {
		t.Error("a used callback connected again")
	}
	stolen := startConnect(t, handler, google, created.ID)
	if callback := finishConnect(t, handler, stolen.state(), nil); connected(callback) || len(supabase.forms) != 1 {
		t.Error("a sign-in finished in a browser that did not start it")
	}
}

// A verifier that does not answer the challenge, and a client secret Supabase
// refuses, leave the stored sign-in as it was and name no secret.
func TestSupabaseConnectThatIsRefusedChangesNothing(t *testing.T) {
	google, supabase := newFakeGoogle(t), newFakeSupabaseAccount(t)
	handler, stored := supabaseOAuthAPI(t, google, supabase)
	created := storeCredential(t, handler, "Supabase", credentials.SupabaseOAuthType, map[string]string{"clientId": "supabase-app", "clientSecret": "sba_secret"})
	if _, callback := supabase.connect(t, handler, google, created.ID); !connected(callback) {
		t.Fatalf("callback = %s", callback.Body)
	}
	start := startConnect(t, handler, google, created.ID)
	callback := finishConnect(t, handler, start.state(), start.cookies)
	if connected(callback) || !strings.Contains(callback.Body.String(), "invalid_grant") {
		t.Errorf("a wrong challenge = %s", callback.Body)
	}
	for _, secret := range []string{"sba_secret", "sbp_access", "sbr_refresh"} {
		if strings.Contains(callback.Body.String(), secret) {
			t.Errorf("the page holds %s", secret)
		}
	}
	if fields := stored(created.ID); fields["access_token"] != "sbp_access" || fields["refresh_token"] != "sbr_refresh" {
		t.Errorf("stored = %v, want the earlier sign-in", fields)
	}

	// With no client secret nothing starts.
	bare := storeCredential(t, handler, "Bare", credentials.SupabaseOAuthType, map[string]string{"clientId": "supabase-app", "clientSecret": "x"})
	requestJSON[map[string]any](t, handler, http.MethodPut, "/api/v1/credentials/"+bare.ID, map[string]any{
		"name": "Bare", "type": credentials.SupabaseOAuthType, "fields": map[string]string{"clientId": "", "clientSecret": "x"},
	}, http.StatusUnprocessableEntity)
}

// A sign-in that issues no refresh token drops the earlier one, though both
// name the same organization: two people can share one.
func TestSupabaseConnectNeverKeepsAnotherSignInsRefreshToken(t *testing.T) {
	google, supabase := newFakeGoogle(t), newFakeSupabaseAccount(t)
	handler, stored := supabaseOAuthAPI(t, google, supabase)
	created := storeCredential(t, handler, "Supabase", credentials.SupabaseOAuthType, map[string]string{"clientId": "supabase-app", "clientSecret": "sba_secret"})
	if _, callback := supabase.connect(t, handler, google, created.ID); !connected(callback) {
		t.Fatalf("callback = %s", callback.Body)
	}
	supabase.mu.Lock()
	supabase.noRefresh = true
	supabase.mu.Unlock()
	if _, callback := supabase.connect(t, handler, google, created.ID); connected(callback) || !strings.Contains(callback.Body.String(), "no refresh token was issued") {
		t.Errorf("callback = %s", callback.Body)
	}
	if fields := stored(created.ID); fields["refresh_token"] != "" {
		t.Errorf("refresh token = %q, want none", fields["refresh_token"])
	}
}
