package repository_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// A Reddit credential refreshes at Reddit's token endpoint with its own web
// app, authenticated with HTTP Basic and Reddit's User-Agent, never the
// Google platform client, and keeps its refresh token, which Reddit does not
// send again.
func TestRefreshingCredentialStoreRefreshesARedditToken(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte("reddit-app:reddit-secret")) ||
			r.Header.Get("User-Agent") != credentials.RedditUserAgent {
			t.Errorf("token request carried Authorization %q, User-Agent %q", r.Header.Get("Authorization"), r.Header.Get("User-Agent"))
		}
		if err := r.ParseForm(); err != nil {
			t.Errorf("ParseForm: %v", err)
		}
		if r.PostForm.Get("grant_type") != "refresh_token" || r.PostForm.Get("refresh_token") != "reddit-old-refresh" || r.PostForm.Has("client_secret") {
			t.Errorf("token form = %v, want the refresh token and no secret in the body", r.PostForm)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "reddit-new", "token_type": "bearer", "expires_in": 86400, "scope": credentials.RedditDefaultScope,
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
		key[index] = byte(index + 13)
	}
	cipher, err := credentials.NewCipher(key)
	if err != nil {
		t.Fatalf("NewCipher() error = %v", err)
	}
	inner := repository.NewCredentialStore(db.DB, cipher)
	// The Google token URL is a server that must not be called.
	store := repository.NewRefreshingCredentialStore(inner, tokenServer.Client(), "https://google.invalid/token", "platform-cid", "platform-csec")
	store.(*repository.RefreshingCredentialStore).RedditTokenURL = tokenServer.URL + "/api/v1/access_token"
	tenant := repository.TenantScope{ID: "default"}
	created, err := inner.Create(context.Background(), tenant, credentials.Record{
		Name: "Reddit", Type: credentials.RedditOAuthType, AllowedDomains: credentials.RedditDefaultDomains,
		Fields: map[string]string{
			"clientId": "reddit-app", "clientSecret": "reddit-secret",
			"refresh_token": "reddit-old-refresh", "access_token": "reddit-old", "scope": credentials.RedditDefaultScope,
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
	if calls.Load() != 1 {
		t.Fatalf("token requests = %d, want 1", calls.Load())
	}
	if fields["access_token"] != "reddit-new" || fields["refresh_token"] != "reddit-old-refresh" {
		t.Fatalf("fields after refresh = %v, want the new access token beside the kept refresh token", fields)
	}
	// A token that is not about to expire is not refreshed again.
	if _, fields, err = store.Resolve(context.Background(), tenant, created.ID); err != nil || fields["access_token"] != "reddit-new" || calls.Load() != 1 {
		t.Fatalf("second Resolve() = %v, %v after %d token requests; want the stored token unrefreshed", fields["access_token"], err, calls.Load())
	}
}
