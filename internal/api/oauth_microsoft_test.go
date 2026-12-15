package api_test

import (
	"net/http"
	"strings"
	"testing"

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
