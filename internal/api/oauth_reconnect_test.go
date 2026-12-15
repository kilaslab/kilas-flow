package api_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// revokedRefreshServer is a token endpoint whose refresh token has been
// revoked: every refresh is refused with invalid_grant, while a fresh
// authorization code is exchanged for new tokens. It is the state a credential
// is in when its owner presses Connect again.
type revokedRefreshServer struct {
	server    *httptest.Server
	refreshes atomic.Int32
	exchanges atomic.Int32
}

func newRevokedRefreshServer(t *testing.T) *revokedRefreshServer {
	t.Helper()
	fake := &revokedRefreshServer{}
	fake.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/identity" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"user":{"emailAddress":"ada@example.test"}}`))
			return
		}
		if err := r.ParseForm(); err != nil {
			t.Errorf("ParseForm: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.Form.Get("grant_type") {
		case "refresh_token":
			fake.refreshes.Add(1)
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
		case "authorization_code":
			fake.exchanges.Add(1)
			_, _ = w.Write([]byte(`{"access_token":"fresh-access","refresh_token":"fresh-refresh","expires_in":3600,"token_type":"Bearer"}`))
		default:
			t.Errorf("unexpected grant %q", r.Form.Get("grant_type"))
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(fake.server.Close)
	return fake
}

// refreshingOAuthAPI is oauthAPI with the credential store wrapped the way the
// server wraps it, so a Resolve refreshes an expiring token. The plain store
// is returned for seeding and reading rows directly.
func refreshingOAuthAPI(t *testing.T, fake *revokedRefreshServer) (http.Handler, *repository.GORMCredentialStore) {
	t.Helper()
	db, err := database.Open(context.Background(), config.Database{
		Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "credentials.db"),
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
		key[index] = byte(index + 1)
	}
	cipher, err := credentials.NewCipher(key)
	if err != nil {
		t.Fatalf("NewCipher() error = %v", err)
	}
	store := repository.NewCredentialStore(db.DB, cipher)
	cfg := config.Default()
	cfg.Server.PublicURL = "https://app.test"
	signingKey := make([]byte, 32)
	for index := range signingKey {
		signingKey[index] = byte(index + 3)
	}
	return newTestServer(t, api.Deps{
		Config: cfg, DB: db,
		Credentials:      repository.NewRefreshingCredentialStore(store, fake.server.Client(), fake.server.URL, "", ""),
		OAuthSigningKey:  signingKey,
		OAuthTokenURL:    fake.server.URL,
		OAuthHTTP:        fake.server.Client(),
		OAuthIdentityURL: fake.server.URL + "/identity",
	}), store
}

// Connecting again is what a person does once a refresh token stops working.
// Connect used to read the credential through the refreshing store, so the
// revoked refresh token was tried first and its refusal was Connect's answer:
// the credential could not be reconnected until it was edited into forgetting
// its tokens. Both halves of Connect now read the credential as stored.
func TestConnectAgainWorksWhileTheStoredRefreshTokenIsRevoked(t *testing.T) {
	for _, tc := range []struct {
		name   string
		typeID string
		fields func(tokenURL string) map[string]string
	}{
		{
			name: "generic OAuth2", typeID: credentials.OAuth2Type,
			fields: func(tokenURL string) map[string]string {
				return map[string]string{
					"authUrl": "https://id.example.test/authorize", "accessTokenUrl": tokenURL,
					"clientId": "cid", "clientSecret": "csec",
				}
			},
		},
		{
			name: "Google", typeID: credentials.GoogleDriveOAuthType,
			fields: func(string) map[string]string {
				return map[string]string{"clientId": "cid", "clientSecret": "csec"}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := newRevokedRefreshServer(t)
			handler, store := refreshingOAuthAPI(t, fake)
			created := storeCredential(t, handler, "Reconnect me", tc.typeID, tc.fields(fake.server.URL))

			// An expired token and a refresh token the provider has revoked.
			tenant := repository.TenantScope{ID: repository.DefaultTenantID}
			if _, err := store.Update(t.Context(), tenant, created.ID, credentials.Record{
				Name: created.Name, Type: tc.typeID, Fields: map[string]string{
					"access_token": "stale-access", "refresh_token": "revoked-refresh",
					"expiry": time.Now().Add(-time.Hour).UTC().Format(time.RFC3339),
				},
			}); err != nil {
				t.Fatalf("seed tokens: %v", err)
			}

			start := startConnect(t, handler, &fakeGoogle{challenges: map[string]bool{}}, created.ID)
			callback := finishConnect(t, handler, start.state(), start.cookies)
			if !connected(callback) {
				t.Fatalf("callback = %s, want the reconnect to succeed", callback.Body)
			}
			if got := fake.refreshes.Load(); got != 0 {
				t.Fatalf("Connect tried the revoked refresh token %d times, want 0", got)
			}
			if got := fake.exchanges.Load(); got != 1 {
				t.Fatalf("code exchanges = %d, want 1", got)
			}
			stored := storedGoogleTokens(t, store, created.ID)
			if stored["access_token"] != "fresh-access" || stored["refresh_token"] != "fresh-refresh" {
				t.Fatalf("stored tokens = %q / %q, want the ones Connect was given", stored["access_token"], stored["refresh_token"])
			}
		})
	}
}
