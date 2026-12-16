package repository_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

func slackRefreshStore(t *testing.T, tokenServer *httptest.Server) (repository.CredentialRepository, repository.CredentialRepository) {
	t.Helper()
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
		key[index] = byte(index + 17)
	}
	cipher, err := credentials.NewCipher(key)
	if err != nil {
		t.Fatalf("NewCipher() error = %v", err)
	}
	inner := repository.NewCredentialStore(db.DB, cipher)
	// The Google token URL is a server that must not be called.
	store := repository.NewRefreshingCredentialStore(inner, tokenServer.Client(), "https://google.invalid/token", "platform-cid", "platform-csec")
	store.(*repository.RefreshingCredentialStore).SlackTokenURL = tokenServer.URL + "/api/oauth.v2.access"
	return inner, store
}

// A Slack app with token rotation on refreshes both its tokens at
// oauth.v2.access with its own client, never the Google platform client, and
// stores the refresh tokens Slack rotated.
func TestRefreshingCredentialStoreRefreshesBothRotatingSlackTokens(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/api/oauth.v2.access" {
			t.Errorf("token request to %s", r.URL.Path)
		}
		if err := r.ParseForm(); err != nil {
			t.Errorf("ParseForm: %v", err)
		}
		if r.PostForm.Get("grant_type") != "refresh_token" || r.PostForm.Get("client_id") != "slack-app" || r.PostForm.Get("client_secret") != "slack-secret" {
			t.Errorf("token form = %v, want a refresh with the credential's own app", r.PostForm)
		}
		kind := "bot"
		if strings.HasPrefix(r.PostForm.Get("refresh_token"), "user-") {
			kind = "user"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true, "access_token": "xoxe." + kind + "-new", "token_type": kind, "refresh_token": kind + "-refresh-new", "expires_in": 43200,
		})
	}))
	t.Cleanup(tokenServer.Close)
	inner, store := slackRefreshStore(t, tokenServer)

	tenant := repository.TenantScope{ID: "default"}
	soon := time.Now().UTC().Add(time.Minute).Format(time.RFC3339)
	created, err := inner.Create(context.Background(), tenant, credentials.Record{
		Name: "Slack", Type: credentials.SlackOAuthType, AllowedDomains: []string{"slack.com"},
		Fields: map[string]string{
			"clientId": "slack-app", "clientSecret": "slack-secret",
			"access_token": "xoxe.bot-old", "refresh_token": "bot-refresh-old", "expiry": soon,
			"user_access_token": "xoxe.user-old", "user_refresh_token": "user-refresh-old", "user_expiry": soon,
		},
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	_, fields, err := store.Resolve(context.Background(), tenant, created.ID)
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("token requests = %d, want one for each token", calls.Load())
	}
	for key, want := range map[string]string{
		"access_token": "xoxe.bot-new", "refresh_token": "bot-refresh-new",
		"user_access_token": "xoxe.user-new", "user_refresh_token": "user-refresh-new",
	} {
		if fields[key] != want {
			t.Errorf("fields[%s] = %q, want %q", key, fields[key], want)
		}
	}
	// What was stored is what the next read finds, and it is not refreshed
	// again while fresh.
	_, stored, err := inner.Resolve(context.Background(), tenant, created.ID)
	if err != nil || stored["refresh_token"] != "bot-refresh-new" || stored["user_refresh_token"] != "user-refresh-new" {
		t.Fatalf("stored = %v, %v, want the rotated refresh tokens", stored, err)
	}
	if _, fields, err = store.Resolve(context.Background(), tenant, created.ID); err != nil || fields["access_token"] != "xoxe.bot-new" || calls.Load() != 2 {
		t.Fatalf("second Resolve() = %v, %v after %d token requests; want the stored token unrefreshed", fields["access_token"], err, calls.Load())
	}
}

// An app without token rotation holds tokens that never expire, and is never
// sent to the token endpoint.
func TestRefreshingCredentialStoreLeavesANonRotatingSlackTokenAlone(t *testing.T) {
	t.Parallel()
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("a non-rotating Slack credential was refreshed")
	}))
	t.Cleanup(tokenServer.Close)
	inner, store := slackRefreshStore(t, tokenServer)
	tenant := repository.TenantScope{ID: "default"}
	created, err := inner.Create(context.Background(), tenant, credentials.Record{
		Name: "Slack", Type: credentials.SlackOAuthType, AllowedDomains: []string{"slack.com"},
		Fields: map[string]string{"clientId": "slack-app", "clientSecret": "slack-secret", "access_token": "xoxb-1", "user_access_token": "xoxp-1"},
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if _, fields, err := store.Resolve(context.Background(), tenant, created.ID); err != nil || fields["access_token"] != "xoxb-1" {
		t.Fatalf("Resolve() = %v, %v", fields, err)
	}
}

// An app whose bot token does not rotate can still hold a rotating user
// token; the user token alone is refreshed, and the renewal ends.
func TestRefreshingCredentialStoreRefreshesARotatingSlackUserTokenAlone(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if err := r.ParseForm(); err != nil || r.PostForm.Get("refresh_token") != "user-refresh-old" {
			t.Errorf("token form = %v, %v, want the user refresh token", r.PostForm, err)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true, "access_token": "xoxe.user-new", "token_type": "user", "refresh_token": "user-refresh-new", "expires_in": 43200,
		})
	}))
	t.Cleanup(tokenServer.Close)
	inner, store := slackRefreshStore(t, tokenServer)
	tenant := repository.TenantScope{ID: "default"}
	soon := time.Now().UTC().Add(time.Minute).Format(time.RFC3339)
	created, err := inner.Create(context.Background(), tenant, credentials.Record{
		Name: "Slack", Type: credentials.SlackOAuthType, AllowedDomains: []string{"slack.com"},
		Fields: map[string]string{
			"clientId": "slack-app", "clientSecret": "slack-secret", "access_token": "xoxb-1",
			"user_access_token": "xoxe.user-old", "user_refresh_token": "user-refresh-old", "user_expiry": soon,
		},
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, fields, err := store.Resolve(ctx, tenant, created.ID)
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if calls.Load() != 1 || fields["access_token"] != "xoxb-1" || fields["user_access_token"] != "xoxe.user-new" || fields["user_refresh_token"] != "user-refresh-new" {
		t.Fatalf("after %d token requests fields = %v, want the user token renewed once and the bot token kept", calls.Load(), fields)
	}
}
