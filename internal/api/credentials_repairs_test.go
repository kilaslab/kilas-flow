package api_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

type countedRepairs struct{ tenants []string }

func (repairs *countedRepairs) RetryRepaired(_ context.Context, tenant repository.TenantScope) error {
	repairs.tenants = append(repairs.tenants, tenant.ID)
	return errors.New("the database is away")
}

// A credential a person edits or connects again makes the failing triggers of
// the workspace try again. That it could not is no failure of the edit.
func TestAPersonsChangeOfACredentialRetriesTheTriggers(t *testing.T) {
	fake, repairs := newFakeGoogle(t), &countedRepairs{}
	handler, store := oauthAPIWith(t, "https://app.test", fake, repairs)
	created := storeCredential(t, handler, "Drive", credentials.GoogleDriveOAuthType, map[string]string{"clientId": "cid", "clientSecret": "csec"})
	generic := storeCredential(t, handler, "Reports", credentials.OAuth2Type, map[string]string{
		"grantType": credentials.OAuth2GrantAuthorizationCode,
		"authUrl":   "https://id.example.test/authorize", "accessTokenUrl": fake.server.URL + "/token",
		"clientId": "own-cid", "clientSecret": "own-csec", "scope": "reports.read",
	})
	want := func(step string, times int) {
		t.Helper()
		if len(repairs.tenants) != times || times > 0 && repairs.tenants[times-1] != repository.DefaultTenantID {
			t.Fatalf("%s: told %v, want %d times", step, repairs.tenants, times)
		}
	}
	want("created", 0)
	requestJSON[credentialResource](t, handler, http.MethodPut, "/api/v1/credentials/"+created.ID, map[string]any{
		"name": "Drive", "fields": map[string]string{"clientId": "cid-2"},
	}, http.StatusOK)
	want("edited", 1)
	for index, id := range []string{created.ID, generic.ID} {
		start := startConnect(t, handler, fake, id)
		if callback := finishConnect(t, handler, start.state(), start.cookies); !connected(callback) {
			t.Fatalf("callback = %s", callback.Body)
		}
		want("connected", index+2)
	}
	// What a renewal does.
	if _, err := store.Update(context.Background(), repository.TenantScope{ID: repository.DefaultTenantID}, created.ID, credentials.Record{
		Name: "Drive", Type: credentials.GoogleDriveOAuthType, Fields: map[string]string{"access_token": "ya29.new"},
	}); err != nil {
		t.Fatal(err)
	}
	want("renewed", 3)
}
