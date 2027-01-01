package api_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/api/handlers"
	"github.com/kilaslab/kilas-flow/internal/credentials"
)

// The generic OAuth2 credential's Connect (FEAT-c81kp3) runs on the Google
// popup's machinery: the signed, browser-bound state, the PKCE verifier and the
// callback. Its endpoints are the credential's own, so the token endpoint here
// is the httptest fake and the authorize URL is never fetched.
func TestGenericOAuth2ConnectExchangesACodeAtTheCredentialsOwnTokenURL(t *testing.T) {
	fake := newFakeGoogle(t)
	handler, store := oauthAPI(t, "https://app.test", fake)

	created := storeCredential(t, handler, "Reports", credentials.OAuth2Type, map[string]string{
		"grantType": credentials.OAuth2GrantAuthorizationCode,
		"authUrl":   "https://id.example.test/authorize", "accessTokenUrl": fake.server.URL + "/token",
		"clientId": "own-cid", "clientSecret": "own-csec", "scope": "reports.read",
		"authQueryParameters": "prompt=consent",
	})
	if created.Connected == nil || *created.Connected {
		t.Fatalf("connected = %v before Connect, want false", created.Connected)
	}
	if len(created.AllowedDomains) != 0 {
		t.Fatalf("allowedDomains = %v, want none assumed", created.AllowedDomains)
	}

	start := startConnect(t, handler, fake, created.ID)
	query := start.authorize.Query()
	if start.authorize.Host != "id.example.test" || query.Get("client_id") != "own-cid" ||
		query.Get("scope") != "reports.read" || query.Get("prompt") != "consent" ||
		query.Get("redirect_uri") != "https://app.test"+handlers.OAuthCallbackPath ||
		query.Get("code_challenge_method") != "S256" || query.Get("state") == "" {
		t.Fatalf("authorize URL = %s", start.authorize)
	}
	if query.Get("access_type") != "" {
		t.Fatal("Google's own parameters must not leak into another provider's authorize URL")
	}

	callback := finishConnect(t, handler, start.state(), start.cookies)
	if !connected(callback) || strings.Contains(callback.Body.String(), "ya29.secret") {
		t.Fatalf("callback html = %s", callback.Body)
	}
	if fake.exchanges.Load() != 1 {
		t.Fatalf("token exchanges = %d", fake.exchanges.Load())
	}
	if fake.identityAuth.Load() != nil {
		t.Fatal("a generic provider has no account call; the token must not be sent anywhere else")
	}
	stored := storedGoogleTokens(t, store, created.ID)
	if stored["access_token"] != "ya29.secret" || stored["refresh_token"] != "1//refresh" || stored["clientId"] != "own-cid" {
		t.Fatalf("stored = %v", stored)
	}

	listed := requestJSON[credentialResource](t, handler, http.MethodGet, "/api/v1/credentials/"+created.ID, nil, http.StatusOK)
	if listed.Connected == nil || !*listed.Connected {
		t.Fatalf("connected = %v after Connect", listed.Connected)
	}
	for _, field := range []string{"access_token", "refresh_token", "clientSecret"} {
		if listed.Fields[field] != credentials.RedactedValue {
			t.Fatalf("listed %s = %q, want the redaction marker", field, listed.Fields[field])
		}
	}
}

// A generic provider names no account, so a reconnect that brings no refresh
// token cannot be known to be the same account's: the stored refresh token is
// dropped, as the Google and Microsoft types drop it for another account, and
// the new access token is kept.
func TestGenericOAuth2ReconnectWithoutARefreshTokenDropsTheStoredOne(t *testing.T) {
	fake := newFakeGoogle(t)
	handler, store := oauthAPI(t, "https://app.test", fake)
	created := storeCredential(t, handler, "Reports", credentials.OAuth2Type, map[string]string{
		"grantType": credentials.OAuth2GrantAuthorizationCode,
		"authUrl":   "https://id.example.test/authorize", "accessTokenUrl": fake.server.URL + "/token",
		"clientId": "own-cid", "clientSecret": "own-csec",
	})
	first := startConnect(t, handler, fake, created.ID)
	finishConnect(t, handler, first.state(), first.cookies)
	if stored := storedGoogleTokens(t, store, created.ID); stored["refresh_token"] != "1//refresh" {
		t.Fatalf("first connect stored refresh %q", stored["refresh_token"])
	}

	fake.noRefresh.Store(true)
	second := startConnect(t, handler, fake, created.ID)
	if callback := finishConnect(t, handler, second.state(), second.cookies); !connected(callback) {
		t.Fatalf("callback = %s, want connected", callback.Body)
	}
	stored := storedGoogleTokens(t, store, created.ID)
	if stored["access_token"] != "ya29.second" || stored["refresh_token"] != "" {
		t.Fatalf("stored = access %q, refresh %q; want the new access token and no refresh token", stored["access_token"], stored["refresh_token"])
	}
}

func TestGenericOAuth2ConnectRefusesAClientCredentialsCredentialAndABadAuthURL(t *testing.T) {
	fake := newFakeGoogle(t)
	handler, _ := oauthAPI(t, "https://app.test", fake)

	machine := storeCredential(t, handler, "Machine", credentials.OAuth2Type, map[string]string{
		"grantType": credentials.OAuth2GrantClientCredentials, "accessTokenUrl": fake.server.URL,
		"clientId": "cid", "clientSecret": "csec",
	})
	if machine.Connected != nil && *machine.Connected {
		t.Fatal("a client-credentials credential is never 'connected' by a sign-in")
	}
	if status := startStatus(handler, machine.ID); status != http.StatusUnprocessableEntity {
		t.Fatalf("Connect on a client-credentials credential = %d, want 422", status)
	}

	scripted := storeCredential(t, handler, "Scripted", credentials.OAuth2Type, map[string]string{
		"authUrl": "javascript:alert(document.cookie)//", "accessTokenUrl": fake.server.URL,
		"clientId": "cid", "clientSecret": "csec",
	})
	if status := startStatus(handler, scripted.ID); status < 400 {
		t.Fatalf("Connect with a javascript: authorization URL = %d, want it refused", status)
	}
}

func startStatus(handler http.Handler, credentialID string) int {
	request := httptest.NewRequest(http.MethodPost, "/api/v1/credentials/"+credentialID+"/oauth/start", nil)
	request.Header.Set("Origin", "https://editor.example")
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder.Code
}

// Whoever presses Cancel at the provider comes back with an error and the
// state. The popup closes itself, so the editor has to be told why.
func TestARefusalAtTheProviderReachesTheEditor(t *testing.T) {
	fake := newFakeGoogle(t)
	handler, _ := oauthAPI(t, "https://app.test", fake)
	created := storeCredential(t, handler, "Drive", credentials.GoogleDriveOAuthType, map[string]string{
		"clientId": "tenant-cid", "clientSecret": "tenant-csec",
	})
	start := startConnect(t, handler, fake, created.ID)

	refused := func(state string) string {
		request := httptest.NewRequest(http.MethodGet, handlers.OAuthCallbackPath+"?error=access_denied&state="+url.QueryEscape(state), nil)
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder.Body.String()
	}
	page := refused(start.state())
	if !strings.Contains(page, `postMessage(payload, "https://editor.example")`) || !strings.Contains(page, `"ok":false`) {
		t.Errorf("page = %s, want the editor told that it failed", page)
	}
	if !strings.Contains(page, "the sign-in was cancelled") {
		t.Errorf("page = %s, want it to say that the sign-in was cancelled", page)
	}
	if page := refused("not-a-state"); strings.Contains(page, "postMessage") || !strings.Contains(page, "the sign-in was cancelled") {
		t.Errorf("page = %s, want nobody told on a state this server did not sign", page)
	}
}
