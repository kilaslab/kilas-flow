package repository_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// An Outlook credential refreshes at its tenant's token endpoint with its own
// app, never the Google platform client, and keeps the refresh token
// Microsoft rotates in.
func TestRefreshingCredentialStoreRefreshesAnOutlookTokenAtItsTenant(t *testing.T) {
	t.Parallel()
	var path string
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		if err := r.ParseForm(); err != nil {
			t.Errorf("ParseForm: %v", err)
		}
		if r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != "M.old" ||
			r.Form.Get("client_id") != "entra-app" || r.Form.Get("client_secret") != "entra-secret" {
			t.Errorf("token form = %v, want the credential's own app and refresh token", r.Form)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "eyJ.new", "refresh_token": "M.rotated", "expires_in": 3600, "token_type": "Bearer",
			// Microsoft names the scope without offline_access.
			"scope": "openid User.Read Mail.ReadWrite Mail.Send",
		})
	}))
	t.Cleanup(tokenServer.Close)

	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := database.Open(context.Background(), config.Database{
		Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "refresh.db"),
	}, quiet)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, quiet); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	key := make([]byte, credentials.KeySize)
	for index := range key {
		key[index] = byte(index + 11)
	}
	cipher, err := credentials.NewCipher(key)
	if err != nil {
		t.Fatalf("NewCipher() error = %v", err)
	}
	inner := repository.NewCredentialStore(db.DB, cipher)
	// The Google token URL is a server that must not be called.
	store := repository.NewRefreshingCredentialStore(inner, tokenServer.Client(), "https://google.invalid/token", "platform-cid", "platform-csec")
	store.(*repository.RefreshingCredentialStore).MicrosoftTokenURL = func(tenant string) string {
		return tokenServer.URL + "/" + tenant + "/oauth2/v2.0/token"
	}
	tenant := repository.TenantScope{ID: "default"}
	created, err := inner.Create(context.Background(), tenant, credentials.Record{
		Name: "Outlook", Type: credentials.MicrosoftOutlookOAuthType, AllowedDomains: credentials.MicrosoftDefaultDomains,
		Fields: map[string]string{
			"clientId": "entra-app", "clientSecret": "entra-secret", "tenantId": "organizations",
			"refresh_token": "M.old", "access_token": "eyJ.old", "scope": credentials.MicrosoftDefaultScope,
			"expiry": time.Now().UTC().Add(time.Minute).Format(time.RFC3339),
		},
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	_, fields, err := store.Resolve(context.Background(), tenant, created.ID)
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if path != "/organizations/oauth2/v2.0/token" {
		t.Fatalf("refreshed at %q, want the tenant's token endpoint", path)
	}
	if fields["access_token"] != "eyJ.new" || fields["refresh_token"] != "M.rotated" {
		t.Fatalf("fields after refresh = %v, want the new access token and the rotated refresh token", fields)
	}
	// The scope Connect asked for stays: stored as Microsoft named it, it
	// would lose offline_access and the next Connect would get no refresh
	// token.
	if _, stored, err := inner.Resolve(context.Background(), tenant, created.ID); err != nil || stored["scope"] != credentials.MicrosoftDefaultScope {
		t.Fatalf("stored scope = %q (%v), want %q kept", stored["scope"], err, credentials.MicrosoftDefaultScope)
	}
	// The credential's allowlist is Graph's alone, and the refresh, sent to
	// the sign-in host, is not held to it.
	if !reflect.DeepEqual(created.AllowedDomains, []string{"graph.microsoft.com"}) {
		t.Fatalf("allowed domains = %v, want Microsoft Graph alone", created.AllowedDomains)
	}
}
