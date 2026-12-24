package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// A person signs in for the credential as it was when they pressed Connect. A
// public client has no secret that would have to be sent again to move it, so
// somebody else could point it at a server or at hosts of their own while the
// person is at the provider, and be handed the code or the tokens.
func TestACredentialMovedDuringTheSignInIsNotConnected(t *testing.T) {
	for name, move := range map[string]map[string]any{
		"another token URL": {"fields": map[string]string{"accessTokenUrl": "https://evil.test/token"}},
		"another client":    {"fields": map[string]string{"clientId": "other"}},
		"more hosts":        {"allowedDomains": []string{"api.example.com", "evil.test"}, "fields": map[string]string{}},
	} {
		t.Run(name, func(t *testing.T) {
			fake := newFakeGoogle(t)
			handler, store := oauthAPI(t, "https://app.test", fake)
			created := requestJSON[credentialResource](t, handler, http.MethodPost, "/api/v1/credentials", map[string]any{
				"name": "Reports", "type": credentials.OAuth2Type, "allowedDomains": []string{"api.example.com"},
				"fields": map[string]string{
					"grantType": credentials.OAuth2GrantPKCE, "authUrl": "https://id.example.test/authorize",
					"accessTokenUrl": fake.server.URL + "/token", "clientId": "public",
				},
			}, http.StatusCreated)
			start := startConnect(t, handler, fake, created.ID)
			move["name"], move["type"] = "Reports", credentials.OAuth2Type
			requestJSON[credentialResource](t, handler, http.MethodPut, "/api/v1/credentials/"+created.ID, move, http.StatusOK)

			callback := finishConnect(t, handler, start.state(), start.cookies)
			if connected(callback) || !strings.Contains(callback.Body.String(), "changed while you were signing in") {
				t.Fatalf("callback = %s, want the sign-in refused", callback.Body)
			}
			if got := fake.exchanges.Load(); got != 0 {
				t.Fatalf("the code was sent out %d times, want none", got)
			}
			if stored := storedGoogleTokens(t, store, created.ID); stored["access_token"] != "" || stored["refresh_token"] != "" {
				t.Fatalf("stored = %v, want no token", stored)
			}
		})
	}
}

// A rename moves nothing, and stays.
func TestACredentialRenamedDuringTheSignInIsConnected(t *testing.T) {
	fake := newFakeGoogle(t)
	handler, _ := oauthAPI(t, "https://app.test", fake)
	created := storeCredential(t, handler, "Reports", credentials.OAuth2Type, map[string]string{
		"grantType": credentials.OAuth2GrantPKCE, "authUrl": "https://id.example.test/authorize",
		"accessTokenUrl": fake.server.URL + "/token", "clientId": "public",
	})
	start := startConnect(t, handler, fake, created.ID)
	requestJSON[credentialResource](t, handler, http.MethodPut, "/api/v1/credentials/"+created.ID,
		map[string]any{"name": "Renamed", "type": credentials.OAuth2Type, "fields": map[string]string{}}, http.StatusOK)
	if callback := finishConnect(t, handler, start.state(), start.cookies); !connected(callback) {
		t.Fatalf("callback = %s, want connected", callback.Body)
	}
	listed := requestJSON[credentialResource](t, handler, http.MethodGet, "/api/v1/credentials/"+created.ID, nil, http.StatusOK)
	if listed.Name != "Renamed" {
		t.Fatalf("name = %q, want the edited one", listed.Name)
	}
}

type contendedCredentialStore struct {
	repository.CredentialRepository
}

func (contendedCredentialStore) Update(context.Context, repository.TenantScope, string, credentials.Record) (credentials.Record, error) {
	return credentials.Record{}, repository.ErrCredentialContention
}

func TestACredentialThatKeepsChangingIsAConflict(t *testing.T) {
	_, store := credentialAPI(t, api.Deps{})
	created, err := store.Create(t.Context(), repository.TenantScope{ID: repository.DefaultTenantID}, credentials.Record{
		Name: "Reports", Type: credentials.OAuth2Type, Fields: map[string]string{
			"grantType": credentials.OAuth2GrantPKCE, "authUrl": "https://id.example.test/authorize", "accessTokenUrl": "https://id.example.test/token", "clientId": "public",
		},
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	handler := newTestServer(t, api.Deps{Credentials: contendedCredentialStore{store}})
	requestJSON[map[string]any](t, handler, http.MethodPut, "/api/v1/credentials/"+created.ID,
		map[string]any{"name": "Renamed", "type": credentials.OAuth2Type, "fields": map[string]string{}}, http.StatusConflict)
}
