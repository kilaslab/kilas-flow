package repository_test

import (
	"context"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// A credential saved under a key that is lost can be saved again with its secrets
// typed once more. Its id stays, so the workflows that use it go on.
func TestACredentialOfALostKeyIsSavedAgainWithEverySecret(t *testing.T) {
	db, old, _ := newCredentialFixture(t)
	ctx := context.Background()
	tenant := repository.TenantScope{ID: "tenant-a"}
	created, err := old.Create(ctx, tenant, credentials.Record{
		Name: "AWS", Type: "aws", AllowedDomains: []string{"*.amazonaws.com"},
		Fields: map[string]string{"region": "eu-west-1", "accessKeyId": "AKIAOLD", "secretAccessKey": "old-secret", "sessionToken": "old-session"},
	})
	if err != nil {
		t.Fatal(err)
	}
	connected, err := old.Create(ctx, tenant, credentials.Record{
		Name: "Partner", Type: "oAuth2Api", Fields: map[string]string{
			"grantType": "authorizationCode", "authUrl": "https://id.example/auth", "accessTokenUrl": "https://id.example/token",
			"clientId": "app", "clientSecret": "old-secret", "refresh_token": "old-refresh", "access_token": "old-access",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	other := make([]byte, credentials.KeySize)
	other[0] = 1
	cipher, err := credentials.NewCipher(other)
	if err != nil {
		t.Fatal(err)
	}
	store := repository.NewCredentialStore(db.DB, cipher)

	// What is left out is named, and the row stays as it was.
	for name, fields := range map[string]map[string]string{
		"a new name alone":     nil,
		"the mask of a secret": {"accessKeyId": "AKIANEW", "secretAccessKey": "new-secret", "sessionToken": credentials.RedactedValue},
		"one secret too few":   {"accessKeyId": "AKIANEW", "secretAccessKey": "new-secret"},
	} {
		_, err := store.Update(ctx, tenant, created.ID, credentials.Record{Name: "AWS", Fields: fields})
		if err == nil || !strings.Contains(err.Error(), "must be entered again") || !strings.Contains(err.Error(), "another encryption key") {
			t.Errorf("an update with %s: %v, want the secrets asked for", name, err)
		}
	}
	if _, fields, err := old.Resolve(ctx, tenant, created.ID); err != nil || fields["secretAccessKey"] != "old-secret" {
		t.Errorf("the refused updates changed the row: %v, %v", fields, err)
	}
	if _, err := store.Update(ctx, repository.TenantScope{ID: "tenant-b"}, created.ID, credentials.Record{Name: "AWS", Fields: map[string]string{
		"accessKeyId": "a", "secretAccessKey": "b", "sessionToken": "c",
	}}); err == nil {
		t.Error("another tenant saved the credential")
	}

	// Cleared counts as said, and the fields that were not sent are kept.
	updated, err := store.Update(ctx, tenant, created.ID, credentials.Record{Name: "AWS", Fields: map[string]string{
		"accessKeyId": "AKIANEW", "secretAccessKey": "new-secret", "sessionToken": "",
	}})
	if err != nil {
		t.Fatal(err)
	}
	_, fields, err := store.Resolve(ctx, tenant, created.ID)
	if err != nil || updated.ID != created.ID || fields["accessKeyId"] != "AKIANEW" || fields["secretAccessKey"] != "new-secret" ||
		fields["sessionToken"] != "" || fields["region"] != "eu-west-1" {
		t.Errorf("stored %v, %v, want the new secrets and the old region", fields, err)
	}
	if len(updated.AllowedDomains) != 1 || updated.AllowedDomains[0] != "*.amazonaws.com" {
		t.Errorf("allowed domains = %v, want them kept", updated.AllowedDomains)
	}

	// The tokens of a sign-in cannot be typed. They are gone, and nothing says otherwise.
	if _, err := store.Update(ctx, tenant, connected.ID, credentials.Record{Name: "Partner", Fields: map[string]string{"clientSecret": "new-secret"}}); err != nil {
		t.Fatal(err)
	}
	record, fields, err := store.Resolve(ctx, tenant, connected.ID)
	if err != nil || fields["clientSecret"] != "new-secret" || fields["refresh_token"] != "" || fields["access_token"] != "" {
		t.Errorf("stored %v, %v, want the secret and no token", fields, err)
	}
	if connected, _ := credentials.OAuthConnected(record); connected {
		t.Error("the credential says that it is still connected")
	}
}
