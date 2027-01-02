package api_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/api/handlers"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/idempotency"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// fakeGoogle is a token endpoint that holds the exchange to PKCE: it answers
// only a code_verifier whose S256 transform is a challenge an authorize URL
// carried, the way Google does.
type fakeGoogle struct {
	server     *httptest.Server
	mu         sync.Mutex
	challenges map[string]bool
	exchanges  atomic.Int32
	// identityStatus, when set, is the status the account call is refused
	// with; identityAuth is the Authorization header the last one carried.
	identityStatus atomic.Int32
	identityAuth   atomic.Value
	// tokenPath is the path the last code exchange was sent to.
	tokenPath atomic.Value
	// account, when set, is the address the account calls name; noRefresh
	// leaves the refresh token out of the exchange's answer, and tokenScope,
	// when set, is the scope the answer names.
	account    atomic.Value
	noRefresh  atomic.Bool
	tokenScope atomic.Value
	// meAuth is the Authorization header the last Graph /me call carried.
	meAuth atomic.Value
}

func (fake *fakeGoogle) signedIn() string {
	if account, _ := fake.account.Load().(string); account != "" {
		return account
	}
	return "ada@example.test"
}

// identityURL is where the fake answers "which account is this token's?", in
// the shape Drive's about call answers it.
func (fake *fakeGoogle) identityURL() string { return fake.server.URL + "/identity" }

func newFakeGoogle(t *testing.T) *fakeGoogle {
	t.Helper()
	fake := &fakeGoogle{challenges: map[string]bool{}}
	fake.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/identity" {
			fake.identityAuth.Store(r.Header.Get("Authorization"))
			if status := int(fake.identityStatus.Load()); status != 0 {
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`{"error":{"message":"Request had insufficient authentication scopes."}}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"user": map[string]any{"emailAddress": fake.signedIn()}})
			return
		}
		if r.URL.Path == "/me" {
			fake.meAuth.Store(r.Header.Get("Authorization"))
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"mail": nil, "userPrincipalName": fake.signedIn()})
			return
		}
		fake.tokenPath.Store(r.URL.Path)
		if err := r.ParseForm(); err != nil {
			t.Errorf("ParseForm: %v", err)
		}
		if r.Form.Get("code") != "auth-code" || r.Form.Get("grant_type") != "authorization_code" {
			t.Errorf("token form = %v", r.Form)
		}
		fake.exchanges.Add(1)
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		fake.mu.Lock()
		known := fake.challenges[base64.RawURLEncoding.EncodeToString(sum[:])]
		fake.mu.Unlock()
		if !known {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"Missing code verifier."}`))
			return
		}
		answer := map[string]any{"access_token": "ya29.secret", "refresh_token": "1//refresh", "expires_in": 3600, "token_type": "Bearer"}
		if fake.noRefresh.Load() {
			answer["access_token"] = "ya29.second"
			delete(answer, "refresh_token")
		}
		if scope, _ := fake.tokenScope.Load().(string); scope != "" {
			answer["scope"] = scope
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(answer)
	}))
	t.Cleanup(fake.server.Close)
	return fake
}

func (fake *fakeGoogle) saw(challenge string) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.challenges[challenge] = true
}

// oauthAPI is the credential surface with Connect configured against the
// fake token endpoint.
func oauthAPI(t *testing.T, publicURL string, fake *fakeGoogle) (http.Handler, *repository.GORMCredentialStore) {
	t.Helper()
	return oauthAPIWith(t, publicURL, fake, nil)
}

func oauthAPIWith(t *testing.T, publicURL string, fake *fakeGoogle, repairs repository.CredentialRepairs) (http.Handler, *repository.GORMCredentialStore) {
	t.Helper()
	cfg := config.Default()
	cfg.Server.PublicURL = publicURL
	cfg.Google.ClientID = "platform-client"
	signingKey := make([]byte, 32)
	for index := range signingKey {
		signingKey[index] = byte(index + 3)
	}
	return credentialAPI(t, api.Deps{
		Config:            cfg,
		CredentialRepairs: repairs,
		OAuthSigningKey:   signingKey,
		OAuthTokenURL:     fake.server.URL,
		OAuthHTTP:         fake.server.Client(),
		// Without this the account call would go to Google itself.
		OAuthIdentityURL: fake.identityURL(),
		// Microsoft's token endpoint is the same fake, under the tenant.
		MicrosoftTokenURL:    func(tenant string) string { return fake.server.URL + "/" + tenant + "/oauth2/v2.0/token" },
		MicrosoftIdentityURL: fake.server.URL + "/me",
	})
}

// connectStart is one browser pressing Connect: the authorize URL it is sent
// to and the cookies the start response set in it.
type connectStart struct {
	authorize *url.URL
	cookies   []*http.Cookie
}

func (start connectStart) state() string { return start.authorize.Query().Get("state") }

func startConnect(t *testing.T, handler http.Handler, fake *fakeGoogle, credentialID string) connectStart {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/credentials/"+credentialID+"/oauth/start", nil)
	request.Header.Set("Origin", "https://editor.example")
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("oauth start status = %d, want 200 (body: %s)", recorder.Code, recorder.Body)
	}
	var started struct {
		AuthorizeURL string `json:"authorizeUrl"`
	}
	if err := json.NewDecoder(recorder.Body).Decode(&started); err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(started.AuthorizeURL)
	if err != nil {
		t.Fatalf("authorize URL: %v", err)
	}
	fake.saw(parsed.Query().Get("code_challenge"))
	return connectStart{authorize: parsed, cookies: recorder.Result().Cookies()}
}

// finishConnect is Google redirecting a browser holding cookies back to the
// callback with state.
func finishConnect(t *testing.T, handler http.Handler, state string, cookies []*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, handlers.OAuthCallbackPath+"?code=auth-code&state="+url.QueryEscape(state), nil)
	for _, cookie := range cookies {
		request.AddCookie(cookie)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("oauth callback status = %d, want 200 (body: %s)", recorder.Code, recorder.Body)
	}
	return recorder
}

// oauthRedirectURLs lists the catalogue as a request arriving at host and
// returns the redirect URL of every type that carries one.
func oauthRedirectURLs(t *testing.T, handler http.Handler, host string, forwardedProto ...string) map[string]string {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/credential-types", nil)
	request.Host = host
	for _, proto := range forwardedProto {
		request.Header.Set("X-Forwarded-Proto", proto)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("credential types status = %d, want 200 (body: %s)", recorder.Code, recorder.Body)
	}
	var listed []struct {
		ID               string `json:"id"`
		OAuthRedirectURL string `json:"oauthRedirectUrl"`
	}
	if err := json.NewDecoder(recorder.Body).Decode(&listed); err != nil {
		t.Fatal(err)
	}
	urls := map[string]string{}
	for _, entry := range listed {
		if entry.OAuthRedirectURL != "" {
			urls[entry.ID] = entry.OAuthRedirectURL
		}
	}
	return urls
}

func connected(recorder *httptest.ResponseRecorder) bool {
	return strings.Contains(recorder.Body.String(), `"ok":true`)
}

func storedGoogleTokens(t *testing.T, store *repository.GORMCredentialStore, credentialID string) map[string]string {
	t.Helper()
	_, fields, err := store.Resolve(t.Context(), repository.TenantScope{ID: repository.DefaultTenantID}, credentialID)
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	return fields
}

func TestGoogleConnectPopupExchangesACodeAndNeverListsTheToken(t *testing.T) {
	fake := newFakeGoogle(t)
	handler, store := oauthAPI(t, "https://app.test", fake)

	created := storeCredential(t, handler, "Drive", credentials.GoogleDriveOAuthType, map[string]string{
		"clientId": "tenant-cid", "clientSecret": "tenant-csec",
	})
	if len(created.AllowedDomains) == 0 {
		t.Fatal("Google credentials must default to googleapis hosts")
	}
	// FEAT-fqmh01: before Connect the credential says it is not connected, and
	// the tokens it never held read as empty rather than as stored.
	if created.Connected == nil || *created.Connected {
		t.Fatalf("connected = %v before Connect, want false", created.Connected)
	}
	if created.Fields["clientSecret"] != credentials.RedactedValue || created.Fields["access_token"] != "" || created.Fields["refresh_token"] != "" {
		t.Fatalf("fields before Connect = %#v, want only the client secret masked", created.Fields)
	}
	if bearer := storeCredential(t, handler, "Key", "httpBearerAuth", map[string]string{"token": "abc"}); bearer.Connected != nil {
		t.Fatalf("connected = %v on a type that does not sign in through OAuth, want it left out", *bearer.Connected)
	}

	start := startConnect(t, handler, fake, created.ID)
	query := start.authorize.Query()
	if query.Get("client_id") != "tenant-cid" {
		t.Fatalf("client_id = %q", query.Get("client_id"))
	}
	if query.Get("access_type") != "offline" {
		t.Fatal("Connect must request an offline refresh token")
	}
	if got := query.Get("redirect_uri"); got != "https://app.test"+handlers.OAuthCallbackPath {
		t.Fatalf("redirect_uri = %q", got)
	}
	// The catalogue shows the redirect URL Connect sends, for the OAuth types
	// only — the eleven Google ones, the Outlook and Excel types, the Reddit,
	// Slack and Supabase account types and the generic OAuth2 API — so what an owner registers with
	// the provider is what the provider is given.
	if got := oauthRedirectURLs(t, handler, "flow.internal:8080"); len(got) != 17 || got[credentials.SupabaseOAuthType] != query.Get("redirect_uri") ||
		got[credentials.GoogleDriveOAuthType] != query.Get("redirect_uri") || got[credentials.OAuth2Type] != query.Get("redirect_uri") ||
		got[credentials.MicrosoftOutlookOAuthType] != query.Get("redirect_uri") || got[credentials.MicrosoftExcelOAuthType] != query.Get("redirect_uri") ||
		got[credentials.YouTubeOAuthType] != query.Get("redirect_uri") || got[credentials.RedditOAuthType] != query.Get("redirect_uri") ||
		got[credentials.SlackOAuthType] != query.Get("redirect_uri") || got[credentials.GoogleTasksOAuthType] != query.Get("redirect_uri") ||
		got[credentials.GoogleOAuth2Type] != query.Get("redirect_uri") || got[credentials.GoogleAdsOAuthType] != query.Get("redirect_uri") {
		t.Fatalf("catalogue redirect URLs = %v, want %q on the eleven Google types, the Outlook, Excel, Reddit, Slack and Supabase account types and oAuth2Api alone", got, query.Get("redirect_uri"))
	}
	if query.Get("code_challenge") == "" || query.Get("code_challenge_method") != "S256" {
		t.Fatalf("authorize URL = %s, want an S256 PKCE challenge", start.authorize)
	}

	callback := finishConnect(t, handler, start.state(), start.cookies)
	body := callback.Body.String()
	if !strings.Contains(body, `"source":"kilasflow-oauth"`) || !connected(callback) {
		t.Fatalf("callback html = %s", body)
	}
	if !strings.Contains(body, "window.opener.postMessage") {
		t.Fatal("callback must postMessage to the opener, not render tokens")
	}
	if strings.Contains(body, `postMessage(payload, "*")`) {
		t.Fatal("callback must not postMessage to *")
	}
	if !strings.Contains(body, `"https://editor.example"`) {
		t.Fatalf("callback must postMessage to the editor origin, got %s", body)
	}

	listed := requestJSON[credentialResource](t, handler, http.MethodGet, "/api/v1/credentials/"+created.ID, nil, http.StatusOK)
	if listed.Fields["access_token"] != credentials.RedactedValue {
		t.Fatalf("listed access_token = %q, want the redaction marker", listed.Fields["access_token"])
	}
	if strings.Contains(listed.Fields["access_token"], "ya29") || strings.Contains(listed.Fields["refresh_token"], "refresh") {
		t.Fatalf("Get leaked a google token: %#v", listed.Fields)
	}
	if listed.Connected == nil || !*listed.Connected {
		t.Fatalf("connected = %v after Connect, want true", listed.Connected)
	}
	// FEAT-fqmh01: Connect asks Google who signed in, with the token it was
	// just issued, and the credential reads back as connected as that account.
	if got := fake.identityAuth.Load(); got != "Bearer ya29.secret" {
		t.Fatalf("account call Authorization = %v, want the fresh access token as a bearer", got)
	}
	if listed.ConnectedAs != "ada@example.test" || created.ConnectedAs != "" {
		t.Fatalf("connectedAs = %q after Connect (and %q before), want the account Google named and nothing before", listed.ConnectedAs, created.ConnectedAs)
	}
	// Only Connect writes the account: a client that sends one, as a form
	// sending back what it was shown does, changes nothing.
	relabelled := requestJSON[credentialResource](t, handler, http.MethodPut, "/api/v1/credentials/"+created.ID, map[string]any{
		"name": "Drive", "fields": map[string]string{"account": "mallory@example.test"},
	}, http.StatusOK)
	if relabelled.ConnectedAs != "ada@example.test" {
		t.Fatalf("connectedAs = %q after a client sent an account, want it ignored", relabelled.ConnectedAs)
	}
	if forged := storeCredential(t, handler, "Forged", credentials.GmailOAuthType, map[string]string{"account": "mallory@example.test"}); forged.ConnectedAs != "" || forged.Fields["account"] != "" {
		t.Fatalf("a new credential read back as connected as %q (fields %v), want no account", forged.ConnectedAs, forged.Fields)
	}

	// A Connect whose account call fails still connects, and says only
	// "connected": it does not keep the address of the sign-in before it.
	fake.identityStatus.Store(http.StatusForbidden)
	again := startConnect(t, handler, fake, created.ID)
	if callback := finishConnect(t, handler, again.state(), again.cookies); !connected(callback) {
		t.Fatalf("callback after a refused account call = %s, want the connection to succeed", callback.Body)
	}
	unnamed := requestJSON[credentialResource](t, handler, http.MethodGet, "/api/v1/credentials/"+created.ID, nil, http.StatusOK)
	if unnamed.Connected == nil || !*unnamed.Connected || unnamed.ConnectedAs != "" {
		t.Fatalf("after a refused account call: connected = %v, connectedAs = %q, want connected with no account", unnamed.Connected, unnamed.ConnectedAs)
	}
	fake.identityStatus.Store(0)
	named := startConnect(t, handler, fake, created.ID)
	finishConnect(t, handler, named.state(), named.cookies)

	// The account belongs to a sign-in through one OAuth client. Pointing the
	// credential at another client forgets it; so does clearing the refresh
	// token, which is what disconnecting is.
	reclient := requestJSON[credentialResource](t, handler, http.MethodPut, "/api/v1/credentials/"+created.ID, map[string]any{
		"name": "Drive", "fields": map[string]string{"clientId": "tenant-cid-2"},
	}, http.StatusOK)
	if reclient.ConnectedAs != "" || reclient.Fields["account"] != "" {
		t.Fatalf("connectedAs = %q after the client id changed, want it forgotten", reclient.ConnectedAs)
	}
	requestJSON[credentialResource](t, handler, http.MethodPut, "/api/v1/credentials/"+created.ID, map[string]any{
		"name": "Drive", "fields": map[string]string{"clientId": "tenant-cid"},
	}, http.StatusOK)
	renamed := startConnect(t, handler, fake, created.ID)
	finishConnect(t, handler, renamed.state(), renamed.cookies)

	// With no public URL the redirect is the address the request arrived at,
	// which is what the form has to show for the owner to register it.
	local, _ := oauthAPI(t, "", fake)
	if got := oauthRedirectURLs(t, local, "127.0.0.1:18080")[credentials.GmailOAuthType]; got != "http://127.0.0.1:18080"+handlers.OAuthCallbackPath {
		t.Fatalf("redirect URL without a public URL = %q, want the request host", got)
	}
	// Behind a proxy that terminates TLS the scheme is the proxy's.
	if got := oauthRedirectURLs(t, local, "flow.example.test", "https")[credentials.GmailOAuthType]; got != "https://flow.example.test"+handlers.OAuthCallbackPath {
		t.Fatalf("redirect URL behind a TLS proxy = %q, want https", got)
	}
	// Connect sends that same address, port included: the host is read from
	// the request, where the server puts it, and not from a Host header
	// parameter, which is always empty and used to yield http://localhost.
	localDrive := storeCredential(t, local, "Local Drive", credentials.GoogleDriveOAuthType, map[string]string{
		"clientId": "tenant-cid", "clientSecret": "tenant-csec",
	})
	if got := startConnect(t, local, fake, localDrive.ID).authorize.Query().Get("redirect_uri"); got != "http://example.com"+handlers.OAuthCallbackPath {
		t.Fatalf("redirect_uri without a public URL = %q, want the request host", got)
	}

	fields := storedGoogleTokens(t, store, created.ID)
	if fields["access_token"] != "ya29.secret" || fields["refresh_token"] != "1//refresh" {
		t.Fatalf("stored fields = %#v", fields)
	}

	disconnected := requestJSON[credentialResource](t, handler, http.MethodPut, "/api/v1/credentials/"+created.ID, map[string]any{
		"name": "Drive", "fields": map[string]string{"refresh_token": ""},
	}, http.StatusOK)
	if disconnected.Connected == nil || *disconnected.Connected || disconnected.ConnectedAs != "" || disconnected.Fields["account"] != "" {
		t.Fatalf("after the refresh token was cleared: connected = %v, connectedAs = %q, want neither", disconnected.Connected, disconnected.ConnectedAs)
	}
}

// The start response binds the flow to the browser that asked, with a cookie a
// page script cannot read and a cross-site subrequest does not carry.
func TestGoogleConnectSetsAnHttpOnlyLaxNonceCookieScopedToTheCallback(t *testing.T) {
	for name, testCase := range map[string]struct {
		publicURL  string
		wantSecure bool
		wantPath   string
	}{
		"https":            {"https://app.test", true, handlers.OAuthCallbackPath},
		"http":             {"http://localhost:8080", false, handlers.OAuthCallbackPath},
		"https under path": {"https://app.test/flow", true, "/flow" + handlers.OAuthCallbackPath},
	} {
		t.Run(name, func(t *testing.T) {
			fake := newFakeGoogle(t)
			handler, _ := oauthAPI(t, testCase.publicURL, fake)
			created := storeCredential(t, handler, "Drive", credentials.GoogleDriveOAuthType, map[string]string{
				"clientId": "tenant-cid", "clientSecret": "tenant-csec",
			})
			start := startConnect(t, handler, fake, created.ID)
			if len(start.cookies) != 1 {
				t.Fatalf("start set %d cookies, want the one nonce cookie", len(start.cookies))
			}
			cookie := start.cookies[0]
			if !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode {
				t.Errorf("cookie = %+v, want HttpOnly and SameSite=Lax", cookie)
			}
			if cookie.Secure != testCase.wantSecure {
				t.Errorf("cookie Secure = %v, want %v", cookie.Secure, testCase.wantSecure)
			}
			if cookie.Path != testCase.wantPath {
				t.Errorf("cookie Path = %q, want %q", cookie.Path, testCase.wantPath)
			}
			if cookie.MaxAge <= 0 || cookie.MaxAge > int(credentials.OAuthStateTTL.Seconds()) {
				t.Errorf("cookie MaxAge = %d, want it to outlive nothing past the state", cookie.MaxAge)
			}
			if strings.Contains(start.authorize.String(), cookie.Value) {
				t.Error("the nonce itself travels in the authorize URL")
			}
		})
	}
}

// The exploit the binding exists for: someone starts Connect on their own
// credential and sends the authorize URL to a victim. The victim consents, and
// Google redirects the victim's browser — which never pressed Connect and so
// holds no nonce — to the callback.
func TestAGoogleCallbackFromAnotherBrowserIsRefused(t *testing.T) {
	fake := newFakeGoogle(t)
	handler, store := oauthAPI(t, "https://app.test", fake)
	created := storeCredential(t, handler, "Drive", credentials.GoogleDriveOAuthType, map[string]string{
		"clientId": "tenant-cid", "clientSecret": "tenant-csec",
	})
	attacker := startConnect(t, handler, fake, created.ID)

	// The victim's browser: no cookie at all.
	if callback := finishConnect(t, handler, attacker.state(), nil); connected(callback) {
		t.Fatalf("a callback with no nonce cookie connected: %s", callback.Body)
	}
	// The victim's browser having started a Connect of its own: a nonce, but
	// not the one this state was signed with.
	victim := startConnect(t, handler, fake, created.ID)
	foreign := make([]*http.Cookie, 0, len(victim.cookies))
	for _, cookie := range victim.cookies {
		// Presented under the attacker flow's cookie name, as if a
		// sibling-origin page had tossed it in.
		foreign = append(foreign, &http.Cookie{Name: attacker.cookies[0].Name, Value: cookie.Value})
	}
	if callback := finishConnect(t, handler, attacker.state(), foreign); connected(callback) {
		t.Fatalf("a callback with another flow's nonce connected: %s", callback.Body)
	}

	if got := fake.exchanges.Load(); got != 0 {
		t.Fatalf("the refused callbacks exchanged %d codes", got)
	}
	if fields := storedGoogleTokens(t, store, created.ID); fields["access_token"] != "" || fields["refresh_token"] != "" {
		t.Fatalf("tokens were stored from another browser: %#v", fields)
	}
}

// A state is used once. Replaying the callback URL — from history, a log, a
// Referer — with the same browser's cookie does not run a second exchange.
func TestAGoogleCallbackCannotBeReplayed(t *testing.T) {
	fake := newFakeGoogle(t)
	handler, _ := oauthAPI(t, "https://app.test", fake)
	created := storeCredential(t, handler, "Drive", credentials.GoogleDriveOAuthType, map[string]string{
		"clientId": "tenant-cid", "clientSecret": "tenant-csec",
	})
	start := startConnect(t, handler, fake, created.ID)

	first := finishConnect(t, handler, start.state(), start.cookies)
	if !connected(first) {
		t.Fatalf("first callback = %s, want connected", first.Body)
	}
	// The callback clears its cookie, so an honest browser would not even
	// send it again; the replay here is one that kept a copy.
	cleared := false
	for _, cookie := range first.Result().Cookies() {
		if cookie.Name == start.cookies[0].Name && cookie.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Error("the callback did not clear its nonce cookie")
	}
	replay := finishConnect(t, handler, start.state(), start.cookies)
	if connected(replay) {
		t.Fatalf("a replayed callback connected: %s", replay.Body)
	}
	if !strings.Contains(replay.Body.String(), "already") {
		t.Errorf("replay body = %s, want it to say the sign-in was already used", replay.Body)
	}
	if got := fake.exchanges.Load(); got != 1 {
		t.Fatalf("token exchanges = %d, want exactly the first", got)
	}
}

// The token endpoint is held to PKCE, so an exchange without the verifier is
// refused — and the server never makes one, because the verifier comes from
// the browser's nonce, which a callback without the cookie does not have.
func TestAGoogleCodeIsNotExchangedWithoutItsVerifier(t *testing.T) {
	fake := newFakeGoogle(t)
	handler, _ := oauthAPI(t, "https://app.test", fake)
	created := storeCredential(t, handler, "Drive", credentials.GoogleDriveOAuthType, map[string]string{
		"clientId": "tenant-cid", "clientSecret": "tenant-csec",
	})
	start := startConnect(t, handler, fake, created.ID)

	// Proof the fake enforces PKCE: a code sent with no verifier is refused.
	if _, err := credentials.ExchangeGoogleCode(fake.server.Client(), fake.server.URL, "tenant-cid", "tenant-csec",
		"https://app.test"+handlers.OAuthCallbackPath, "auth-code", "not-the-verifier"); err == nil {
		t.Fatal("the token endpoint accepted a verifier that matches no challenge")
	}
	before := fake.exchanges.Load()
	if callback := finishConnect(t, handler, start.state(), nil); connected(callback) {
		t.Fatalf("a callback with no verifier source connected: %s", callback.Body)
	}
	if got := fake.exchanges.Load(); got != before {
		t.Fatal("the callback sent a code to the token endpoint without its verifier")
	}
	// The same callback with the browser's cookie completes.
	if callback := finishConnect(t, handler, start.state(), start.cookies); !connected(callback) {
		t.Fatalf("callback with the nonce = %s, want connected", callback.Body)
	}
}

// Behind a load balancer the replay can reach a different replica from the
// first callback. The used state is recorded in the shared database, so the
// other replica refuses it too.
func TestAGoogleCallbackReplayedOnAnotherReplicaIsRefused(t *testing.T) {
	fake := newFakeGoogle(t)
	db, err := database.Open(context.Background(), config.Database{
		Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "replicas.db"),
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("database.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("database.Migrate() error = %v", err)
	}
	key := make([]byte, credentials.KeySize)
	for index := range key {
		key[index] = byte(index + 3)
	}
	cipher, err := credentials.NewCipher(key)
	if err != nil {
		t.Fatalf("NewCipher() error = %v", err)
	}
	cfg := config.Default()
	cfg.Server.PublicURL = "https://app.test"
	replica := func() http.Handler {
		// Each replica has its own store and its own idempotency service over
		// the one database, as two processes would.
		service, err := idempotency.NewService(repository.NewIdempotencyStore(db.DB), idempotency.Options{Retention: time.Hour})
		if err != nil {
			t.Fatalf("idempotency.NewService() error = %v", err)
		}
		return newTestServer(t, api.Deps{
			Config: cfg, DB: db, Credentials: repository.NewCredentialStore(db.DB, cipher),
			Idempotency: service, OAuthSigningKey: key,
			OAuthTokenURL: fake.server.URL, OAuthHTTP: fake.server.Client(),
			OAuthIdentityURL: fake.identityURL(),
		})
	}
	first, second := replica(), replica()

	created := storeCredential(t, first, "Drive", credentials.GoogleDriveOAuthType, map[string]string{
		"clientId": "tenant-cid", "clientSecret": "tenant-csec",
	})
	start := startConnect(t, first, fake, created.ID)
	if callback := finishConnect(t, first, start.state(), start.cookies); !connected(callback) {
		t.Fatalf("first callback = %s, want connected", callback.Body)
	}
	if callback := finishConnect(t, second, start.state(), start.cookies); connected(callback) {
		t.Fatalf("the replay on another replica connected: %s", callback.Body)
	}
	if got := fake.exchanges.Load(); got != 1 {
		t.Fatalf("token exchanges = %d, want exactly the first", got)
	}
}
