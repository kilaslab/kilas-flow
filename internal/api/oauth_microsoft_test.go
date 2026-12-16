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

// The Outlook credential connects through the same popup, state binding and
// PKCE as the Google types, with Microsoft's endpoints under its tenant and
// its own app registration.
func TestMicrosoftConnectSignsInUnderTheTenantWithTheCredentialsOwnApp(t *testing.T) {
	fake := newFakeGoogle(t)
	handler, store := oauthAPI(t, "https://app.test", fake)

	created := storeCredential(t, handler, "Outlook", credentials.MicrosoftOutlookOAuthType, map[string]string{
		"clientId": "entra-app", "clientSecret": "entra-secret", "tenantId": "contoso.example",
	})
	start := startConnect(t, handler, fake, created.ID)
	if start.authorize.Scheme != "https" || start.authorize.Host != "login.microsoftonline.com" ||
		start.authorize.Path != "/contoso.example/oauth2/v2.0/authorize" {
		t.Fatalf("authorize URL = %s, want the tenant's v2.0 authorize endpoint on login.microsoftonline.com", start.authorize)
	}
	query := start.authorize.Query()
	if query.Get("client_id") != "entra-app" {
		t.Fatalf("client_id = %q, want the credential's own app, never the Google platform client", query.Get("client_id"))
	}
	if query.Get("scope") != credentials.MicrosoftDefaultScope || !strings.Contains(query.Get("scope"), "offline_access") {
		t.Fatalf("scope = %q, want the default with offline_access", query.Get("scope"))
	}
	if query.Get("code_challenge") == "" || query.Get("code_challenge_method") != "S256" || query.Get("response_type") != "code" {
		t.Fatalf("authorize URL = %s, want a code request with an S256 PKCE challenge", start.authorize)
	}

	callback := finishConnect(t, handler, start.state(), start.cookies)
	if !connected(callback) {
		t.Fatalf("callback = %s, want connected", callback.Body)
	}
	if got := fake.tokenPath.Load(); got != "/contoso.example/oauth2/v2.0/token" {
		t.Fatalf("code exchanged at %v, want the tenant's token endpoint", got)
	}
	if fake.identityAuth.Load() != nil {
		t.Fatal("the Google account call was made with a Microsoft token")
	}
	stored := storedGoogleTokens(t, store, created.ID)
	if stored["access_token"] != "ya29.secret" || stored["refresh_token"] != "1//refresh" || stored["expiry"] == "" {
		t.Fatalf("stored fields = %v, want the exchanged tokens and their expiry", stored)
	}
	listed := requestJSON[credentialResource](t, handler, http.MethodGet, "/api/v1/credentials/"+created.ID, nil, http.StatusOK)
	if listed.Connected == nil || !*listed.Connected || listed.Fields["access_token"] != credentials.RedactedValue {
		t.Fatalf("listed = connected %v, access_token %q; want connected with the token masked", listed.Connected, listed.Fields["access_token"])
	}
}

func TestMicrosoftConnectRefusesATenantThatIsNotOne(t *testing.T) {
	fake := newFakeGoogle(t)
	handler, _ := oauthAPI(t, "https://app.test", fake)
	for name, fields := range map[string]map[string]string{
		"tenant with slash": {"clientId": "a", "clientSecret": "b", "tenantId": "evil.example/x"},
		"tenant with dots":  {"clientId": "a", "clientSecret": "b", "tenantId": "a..b"},
	} {
		created := storeCredential(t, handler, name, credentials.MicrosoftOutlookOAuthType, fields)
		requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/credentials/"+created.ID+"/oauth/start", nil, http.StatusUnprocessableEntity)
	}
}

// Microsoft names a token's scope without offline_access. What Connect asked
// for is recorded instead, offline_access always among it, so a reconnect
// keeps asking for a refresh token.
func TestMicrosoftConnectRecordsTheScopeItAskedForWithOfflineAccess(t *testing.T) {
	fake := newFakeGoogle(t)
	fake.tokenScope.Store("openid User.Read Mail.Read")
	handler, store := oauthAPI(t, "https://app.test", fake)
	created := storeCredential(t, handler, "Outlook", credentials.MicrosoftOutlookOAuthType, map[string]string{
		"clientId": "entra-app", "clientSecret": "entra-secret", "scope": "openid User.Read Mail.Read",
	})
	for round := 0; round < 2; round++ {
		start := startConnect(t, handler, fake, created.ID)
		if got := start.authorize.Query().Get("scope"); got != "openid User.Read Mail.Read offline_access" {
			t.Fatalf("round %d: scope = %q, want the credential's scope with offline_access", round, got)
		}
		if callback := finishConnect(t, handler, start.state(), start.cookies); !connected(callback) {
			t.Fatalf("round %d: callback = %s, want connected", round, callback.Body)
		}
		if stored := storedGoogleTokens(t, store, created.ID); stored["scope"] != "openid User.Read Mail.Read offline_access" {
			t.Fatalf("round %d: stored scope = %q, want what Connect asked for", round, stored["scope"])
		}
	}
	if got := fake.meAuth.Load(); got != "Bearer ya29.secret" {
		t.Fatalf("Graph /me Authorization = %v, want the fresh access token", got)
	}
	listed := requestJSON[credentialResource](t, handler, http.MethodGet, "/api/v1/credentials/"+created.ID, nil, http.StatusOK)
	if listed.ConnectedAs != "ada@example.test" {
		t.Fatalf("connectedAs = %q, want the account Graph named", listed.ConnectedAs)
	}
}

// A reconnect as another account that brings no refresh token must not keep
// the previous account's: the next refresh would switch the credential back
// to it without a word. The new account's token is stored, the old refresh
// token is gone, and the popup says the credential cannot stay connected.
func TestReconnectAsAnotherAccountWithoutARefreshTokenDropsTheOldOne(t *testing.T) {
	for name, test := range map[string]struct {
		typeID string
		fields map[string]string
	}{
		"microsoft": {credentials.MicrosoftOutlookOAuthType, map[string]string{"clientId": "entra-app", "clientSecret": "entra-secret"}},
		"google":    {credentials.GoogleDriveOAuthType, map[string]string{"clientId": "tenant-cid", "clientSecret": "tenant-csec"}},
	} {
		t.Run(name, func(t *testing.T) {
			fake := newFakeGoogle(t)
			handler, store := oauthAPI(t, "https://app.test", fake)
			created := storeCredential(t, handler, "Mail", test.typeID, test.fields)
			first := startConnect(t, handler, fake, created.ID)
			finishConnect(t, handler, first.state(), first.cookies)

			fake.noRefresh.Store(true)
			fake.account.Store("grace@example.test")
			second := startConnect(t, handler, fake, created.ID)
			callback := finishConnect(t, handler, second.state(), second.cookies)
			if connected(callback) || !strings.Contains(callback.Body.String(), "no refresh token") {
				t.Fatalf("callback = %s, want it to say the credential cannot stay connected", callback.Body)
			}
			stored := storedGoogleTokens(t, store, created.ID)
			if stored["access_token"] != "ya29.second" || stored["refresh_token"] != "" {
				t.Fatalf("stored = access %q, refresh %q; want the new account's token and no refresh token", stored["access_token"], stored["refresh_token"])
			}
			listed := requestJSON[credentialResource](t, handler, http.MethodGet, "/api/v1/credentials/"+created.ID, nil, http.StatusOK)
			if listed.Connected == nil || *listed.Connected || listed.ConnectedAs == "ada@example.test" {
				t.Fatalf("connected = %v as %q, want not connected and not the old account", listed.Connected, listed.ConnectedAs)
			}
		})
	}
}

// Google issues a refresh token on the first consent alone, so a reconnect as
// the same account keeps the one it has.
func TestGoogleReconnectAsTheSameAccountKeepsItsRefreshToken(t *testing.T) {
	fake := newFakeGoogle(t)
	handler, store := oauthAPI(t, "https://app.test", fake)
	created := storeCredential(t, handler, "Drive", credentials.GoogleDriveOAuthType, map[string]string{
		"clientId": "tenant-cid", "clientSecret": "tenant-csec",
	})
	first := startConnect(t, handler, fake, created.ID)
	finishConnect(t, handler, first.state(), first.cookies)

	fake.noRefresh.Store(true)
	fake.account.Store("ADA@example.test")
	second := startConnect(t, handler, fake, created.ID)
	if callback := finishConnect(t, handler, second.state(), second.cookies); !connected(callback) {
		t.Fatalf("callback = %s, want connected", callback.Body)
	}
	stored := storedGoogleTokens(t, store, created.ID)
	if stored["access_token"] != "ya29.second" || stored["refresh_token"] != "1//refresh" {
		t.Fatalf("stored = access %q, refresh %q; want the new access token beside the kept refresh token", stored["access_token"], stored["refresh_token"])
	}
	listed := requestJSON[credentialResource](t, handler, http.MethodGet, "/api/v1/credentials/"+created.ID, nil, http.StatusOK)
	if listed.Connected == nil || !*listed.Connected {
		t.Fatalf("connected = %v, want connected", listed.Connected)
	}
}

// The errors Connect gives name no provider it is not talking to.
func TestConnectErrorsDoNotNameGoogleForAnotherProvider(t *testing.T) {
	fake := newFakeGoogle(t)
	handler, _ := oauthAPI(t, "https://app.test", fake)
	bearer := storeCredential(t, handler, "Key", "httpBearerAuth", map[string]string{"token": "abc"})
	refused := requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/credentials/"+bearer.ID+"/oauth/start", nil, http.StatusUnprocessableEntity)
	if detail, _ := refused["detail"].(string); strings.Contains(detail, "Google") || !strings.Contains(detail, "OAuth") {
		t.Fatalf("start on a type without Connect = %v, want an error that names OAuth, not Google", refused)
	}

	outlook := storeCredential(t, handler, "Outlook", credentials.MicrosoftOutlookOAuthType, map[string]string{
		"clientId": "entra-app", "clientSecret": "entra-secret",
	})
	start := startConnect(t, handler, fake, outlook.ID)
	request := httptest.NewRequest(http.MethodGet, handlers.OAuthCallbackPath+"?state="+url.QueryEscape(start.state()), nil)
	for _, cookie := range start.cookies {
		request.AddCookie(cookie)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if body := recorder.Body.String(); connected(recorder) || strings.Contains(strings.ToLower(body), "google") || !strings.Contains(body, "authorization code") {
		t.Fatalf("callback without a code = %s, want a failure that does not name Google", body)
	}
}

// The Excel credential is a Microsoft credential like Outlook's: Connect
// signs in under its tenant with its own app and asks for Files.ReadWrite,
// never the mail scopes.
func TestMicrosoftExcelConnectAsksForFilesUnderTheTenant(t *testing.T) {
	fake := newFakeGoogle(t)
	handler, store := oauthAPI(t, "https://app.test", fake)
	created := storeCredential(t, handler, "Excel", credentials.MicrosoftExcelOAuthType, map[string]string{
		"clientId": "entra-app", "clientSecret": "entra-secret", "tenantId": "contoso.example",
	})
	start := startConnect(t, handler, fake, created.ID)
	if start.authorize.Host != "login.microsoftonline.com" || start.authorize.Path != "/contoso.example/oauth2/v2.0/authorize" {
		t.Fatalf("authorize URL = %s, want the tenant's v2.0 authorize endpoint", start.authorize)
	}
	scope := start.authorize.Query().Get("scope")
	if scope != credentials.MicrosoftExcelDefaultScope || !strings.Contains(scope, "Files.ReadWrite") || strings.Contains(scope, "Mail.") {
		t.Fatalf("scope = %q, want the Excel default with Files.ReadWrite and no mail scope", scope)
	}
	if start.authorize.Query().Get("client_id") != "entra-app" {
		t.Fatalf("client_id = %q, want the credential's own app", start.authorize.Query().Get("client_id"))
	}
	if callback := finishConnect(t, handler, start.state(), start.cookies); !connected(callback) {
		t.Fatalf("callback = %s, want connected", callback.Body)
	}
	if got := fake.tokenPath.Load(); got != "/contoso.example/oauth2/v2.0/token" {
		t.Fatalf("code exchanged at %v, want the tenant's token endpoint", got)
	}
	if stored := storedGoogleTokens(t, store, created.ID); stored["access_token"] != "ya29.secret" || stored["refresh_token"] != "1//refresh" {
		t.Fatalf("stored fields = %v, want the exchanged tokens", stored)
	}
}
