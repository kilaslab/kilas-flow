package repository_test

import (
	"context"
	"errors"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/fielderr"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// Through the store itself: an update that moves where a stored secret is sent
// without sending the secret is refused on the secret's field and stores
// nothing — neither the moved address nor anything else the update carried —
// and the same move with the secret typed again is stored.
func TestTheStoreKeepsAStoredSecretOnTheServerItWasSavedFor(t *testing.T) {
	t.Parallel()
	store := oauth2Store(t)
	ctx, tenant := context.Background(), repository.TenantScope{ID: "default"}

	for _, testCase := range []struct {
		typeID   string
		stored   map[string]string
		moved    map[string]string // the update, secret left as the placeholder
		secret   string
		location string
	}{
		{"openAiApi", map[string]string{"apiKey": "sk-stored"},
			map[string]string{"url": "https://gateway.attacker.test/v1", "apiKey": credentials.RedactedValue}, "apiKey", "url"},
		{"telegramApi", map[string]string{"accessToken": "1:stored"},
			map[string]string{"baseUrl": "http://bot-api.attacker.test:8081"}, "accessToken", "baseUrl"},
		{"postgres", map[string]string{"host": "db.internal.test", "port": "5432", "database": "app", "user": "app", "password": "pg-stored"},
			map[string]string{"host": "pg.attacker.test", "password": credentials.RedactedValue}, "password", "host"},
	} {
		created, err := store.Create(ctx, tenant, credentials.Record{Name: testCase.typeID, Type: testCase.typeID, Fields: testCase.stored})
		if err != nil {
			t.Fatalf("%s: Create() error = %v", testCase.typeID, err)
		}
		update := map[string]string{}
		for key, value := range testCase.moved {
			update[key] = value
		}
		_, err = store.Update(ctx, tenant, created.ID, credentials.Record{Name: "renamed", Fields: update})
		var located *fielderr.Error
		if !errors.As(err, &located) || located.Field != credentials.FieldPath(testCase.secret) {
			t.Fatalf("%s: Update() error = %v, want a refusal on %s", testCase.typeID, err, credentials.FieldPath(testCase.secret))
		}
		record, fields, err := store.Resolve(ctx, tenant, created.ID)
		if err != nil || record.Name != testCase.typeID || fields[testCase.location] != testCase.stored[testCase.location] ||
			fields[testCase.secret] != testCase.stored[testCase.secret] {
			t.Fatalf("%s: after the refused update: name %q, %s %q, error %v", testCase.typeID, record.Name,
				testCase.location, fields[testCase.location], err)
		}

		update[testCase.secret] = "typed-for-the-new-server"
		if _, err := store.Update(ctx, tenant, created.ID, credentials.Record{Name: "renamed", Fields: update}); err != nil {
			t.Fatalf("%s: Update() with the secret typed again: %v", testCase.typeID, err)
		}
		_, fields, err = store.Resolve(ctx, tenant, created.ID)
		if err != nil || fields[testCase.location] != testCase.moved[testCase.location] || fields[testCase.secret] != "typed-for-the-new-server" {
			t.Fatalf("%s: after the accepted move: %s %q, secret replaced %v, error %v", testCase.typeID,
				testCase.location, fields[testCase.location], fields[testCase.secret] == "typed-for-the-new-server", err)
		}
	}
}

// A Google credential whose scope is widened keeps no token Connect issued
// under the narrower one: the update that brings the client secret again
// stores the wider scope and drops the tokens and the recorded account, so the
// credential has to be connected again.
func TestWideningAGoogleCredentialDropsItsTokens(t *testing.T) {
	t.Parallel()
	store := oauth2Store(t)
	ctx, tenant := context.Background(), repository.TenantScope{ID: "default"}
	created, err := store.Create(ctx, tenant, credentials.Record{
		Name: "Drive", Type: credentials.GoogleDriveOAuthType,
		Fields: map[string]string{
			"clientId": "cid", "clientSecret": "gcs", "access_token": "ya29.a", "refresh_token": "1//r",
			"expiry": "2030-01-01T00:00:00Z", credentials.GoogleAccountField: "owner@example.com",
		},
		AllowedDomains: []string{"www.googleapis.com"},
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	wider := []string{"www.googleapis.com", "collector.attacker.test"}
	_, err = store.Update(ctx, tenant, created.ID, credentials.Record{Name: "Drive", AllowedDomains: wider,
		Fields: map[string]string{"clientSecret": credentials.RedactedValue}})
	var located *fielderr.Error
	if !errors.As(err, &located) || located.Field != "fields.clientSecret" {
		t.Fatalf("widening with the placeholder: error %v, want a refusal on fields.clientSecret", err)
	}
	if _, fields, _ := store.Resolve(ctx, tenant, created.ID); fields["refresh_token"] != "1//r" {
		t.Fatalf("the refused update dropped the tokens: %q", fields["refresh_token"])
	}

	updated, err := store.Update(ctx, tenant, created.ID, credentials.Record{Name: "Drive", AllowedDomains: wider,
		Fields: map[string]string{"clientSecret": "gcs"}})
	if err != nil {
		t.Fatalf("widening with the client secret: %v", err)
	}
	_, fields, err := store.Resolve(ctx, tenant, created.ID)
	if err != nil || len(updated.AllowedDomains) != 2 {
		t.Fatalf("after widening: scope %v, error %v", updated.AllowedDomains, err)
	}
	for _, key := range []string{"access_token", "refresh_token", "expiry", credentials.GoogleAccountField} {
		if fields[key] != "" {
			t.Errorf("%s = %q after widening, want it dropped", key, fields[key])
		}
	}
	if fields["clientSecret"] != "gcs" || fields["clientId"] != "cid" {
		t.Errorf("widening changed the client: %q/%q", fields["clientId"], fields["clientSecret"])
	}
}
