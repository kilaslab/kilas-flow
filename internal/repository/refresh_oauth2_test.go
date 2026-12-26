package repository_test

import (
	"context"
	"encoding/json"
	"errors"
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
	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// The generic OAuth2 credential's token lifecycle (FEAT-c81kp3), against an
// httptest token endpoint.

func oauth2Store(t *testing.T) repository.CredentialRepository {
	t.Helper()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := database.Open(context.Background(), config.Database{
		Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "oauth2.db"),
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
		key[index] = byte(index + 3)
	}
	cipher, err := credentials.NewCipher(key)
	if err != nil {
		t.Fatalf("NewCipher() error = %v", err)
	}
	return repository.NewCredentialStore(db.DB, cipher)
}

func TestRefreshingStoreFetchesCachesAndRenewsAClientCredentialsToken(t *testing.T) {
	t.Parallel()
	var issued atomic.Int32
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("grant_type") != "client_credentials" || r.Form.Get("scope") != "reports.read" {
			t.Errorf("token form = %v", r.Form)
		}
		if user, secret, ok := r.BasicAuth(); !ok || user != "cid" || secret != "csec" {
			t.Errorf("client auth = %q/%q/%v", user, secret, ok)
		}
		count := issued.Add(1)
		// The first token is about to expire, so the second resolve renews it.
		lifetime := 60
		if count > 1 {
			lifetime = 3600
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "machine-" + string(rune('0'+count)), "expires_in": lifetime, "token_type": "Bearer",
		})
	}))
	t.Cleanup(tokenServer.Close)

	inner := oauth2Store(t)
	store := repository.NewRefreshingCredentialStore(inner, tokenServer.Client(), "", "", "")
	tenant := repository.TenantScope{ID: "default"}
	created, err := inner.Create(context.Background(), tenant, credentials.Record{
		Name: "Reports API", Type: credentials.OAuth2Type,
		Fields: map[string]string{
			"grantType": credentials.OAuth2GrantClientCredentials, "accessTokenUrl": tokenServer.URL,
			"clientId": "cid", "clientSecret": "csec", "scope": "reports.read",
		},
		AllowedDomains: []string{"reports.example.com"},
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	_, fields, err := store.Resolve(context.Background(), tenant, created.ID)
	if err != nil || fields["access_token"] != "machine-1" {
		t.Fatalf("first Resolve() = %q, %v", fields["access_token"], err)
	}
	_, fields, err = store.Resolve(context.Background(), tenant, created.ID)
	if err != nil || fields["access_token"] != "machine-2" {
		t.Fatalf("an expiring token was not renewed: %q, %v", fields["access_token"], err)
	}
	_, fields, err = store.Resolve(context.Background(), tenant, created.ID)
	if err != nil || fields["access_token"] != "machine-2" || issued.Load() != 2 {
		t.Fatalf("a fresh token was not reused: %q after %d requests, %v", fields["access_token"], issued.Load(), err)
	}
	// The cached token is stored sealed and never listed.
	listed, err := inner.Get(context.Background(), tenant, created.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if strings.HasPrefix(listed.Fields["access_token"], "machine-") || listed.Fields["clientSecret"] == "csec" {
		t.Fatalf("Get leaked a secret: %#v", listed.Fields)
	}

	// Pointing the credential at another token endpoint drops the cached
	// token, so it is never sent where it was not issued.
	if _, err := inner.Update(context.Background(), tenant, created.ID, credentials.Record{
		Name: "Reports API", Type: credentials.OAuth2Type,
		Fields:         map[string]string{"accessTokenUrl": tokenServer.URL + "/v2"},
		AllowedDomains: []string{"reports.example.com"},
	}); err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	_, fields, err = inner.Resolve(context.Background(), tenant, created.ID)
	if err != nil || fields["access_token"] != "" {
		t.Fatalf("a token survived a change of token endpoint: %q, %v", fields["access_token"], err)
	}
}

func TestRefreshingStoreChecksTheTokenURLAgainstTheEgressPolicy(t *testing.T) {
	t.Parallel()
	var called atomic.Bool
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called.Store(true)
		_, _ = w.Write([]byte(`{"access_token":"x"}`))
	}))
	t.Cleanup(tokenServer.Close)

	inner := oauth2Store(t)
	store := repository.NewRefreshingCredentialStore(inner, tokenServer.Client(), "", "", "",
		repository.WithTokenURLPolicy(safehttp.Policy{AllowedHosts: []string{"auth.example.com"}}))
	tenant := repository.TenantScope{ID: "default"}
	created, err := inner.Create(context.Background(), tenant, credentials.Record{
		Name: "Elsewhere", Type: credentials.OAuth2Type,
		Fields: map[string]string{
			"grantType": credentials.OAuth2GrantClientCredentials, "accessTokenUrl": tokenServer.URL,
			"clientId": "cid", "clientSecret": "csec-secret",
		},
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	_, _, err = store.Resolve(context.Background(), tenant, created.ID)
	if !errors.Is(err, safehttp.ErrBlocked) || called.Load() {
		t.Fatalf("Resolve() error = %v, called = %v; want the allowlist to refuse first", err, called.Load())
	}
	if strings.Contains(err.Error(), "csec-secret") {
		t.Fatalf("error %q carries the client secret", err)
	}
}

func TestRefreshingStoreHandsOnAnExpiredTokenItCannotRefresh(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	t.Cleanup(tokenServer.Close)
	inner := oauth2Store(t)
	store := repository.NewRefreshingCredentialStore(inner, tokenServer.Client(), "", "", "")
	tenant := repository.TenantScope{ID: "default"}
	created, err := inner.Create(context.Background(), tenant, credentials.Record{
		Name: "Expired", Type: credentials.OAuth2Type,
		Fields: map[string]string{
			"accessTokenUrl": tokenServer.URL, "authUrl": "https://auth.example.com/authorize",
			"clientId": "cid", "clientSecret": "csec", "access_token": "old",
			"expiry": time.Now().UTC().Add(-time.Hour).Format(time.RFC3339),
		},
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	// Without a refresh token nothing can be renewed: the stale token is
	// handed on and the API's refusal names it, rather than a token request
	// being made that cannot succeed.
	_, fields, err := store.Resolve(context.Background(), tenant, created.ID)
	if err != nil || fields["access_token"] != "old" {
		t.Fatalf("Resolve() = %q, %v; want the stored token handed on", fields["access_token"], err)
	}
	if got := requests.Load(); got != 0 {
		t.Fatalf("token requests = %d, want none without a refresh token", got)
	}
}

// seedAuthorizationCode stores an authorization-code credential holding an
// expired access token and a refresh token, against tokenURL.
func seedAuthorizationCode(t *testing.T, inner repository.CredentialRepository, tenant repository.TenantScope, tokenURL string) credentials.Record {
	t.Helper()
	created, err := inner.Create(context.Background(), tenant, credentials.Record{
		Name: "Rotating", Type: credentials.OAuth2Type,
		Fields: map[string]string{
			"authUrl": "https://id.example.test/authorize", "accessTokenUrl": tokenURL,
			"clientId": "cid", "clientSecret": "csec",
			"access_token": "old-access", "refresh_token": "old-refresh",
			"expiry": time.Now().Add(-time.Hour).UTC().Format(time.RFC3339),
		},
		AllowedDomains: []string{"api.example.com"},
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	return created
}

// A provider that rotates refresh tokens retires the old one as it answers.
// The refresh used to run under the node's own context, so a run stopped
// between the answer and the write threw the new refresh token away and left
// the credential holding one the provider no longer accepts. The renewal now
// finishes, and stores, whatever happens to the run that asked for it.
func TestRefreshingStoreKeepsARotatedRefreshTokenWhenTheRunIsCancelled(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != "old-refresh" {
			t.Errorf("token form = %v", r.Form)
		}
		// The run is stopped while the provider is answering.
		cancel()
		time.Sleep(50 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"new-access","refresh_token":"new-refresh","expires_in":3600,"token_type":"bearer"}`))
	}))
	t.Cleanup(tokenServer.Close)

	inner := oauth2Store(t)
	store := repository.NewRefreshingCredentialStore(inner, tokenServer.Client(), "", "", "")
	tenant := repository.TenantScope{ID: "default"}
	created := seedAuthorizationCode(t, inner, tenant, tokenServer.URL)

	_, _, _ = store.Resolve(ctx, tenant, created.ID)
	_, fields, err := inner.Resolve(context.Background(), tenant, created.ID)
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if fields["refresh_token"] != "new-refresh" || fields["access_token"] != "new-access" {
		t.Fatalf("stored tokens = %q / %q, want the rotated pair kept", fields["access_token"], fields["refresh_token"])
	}
}

// Concurrent runs that find the same token expired fetch one token between
// them: the second waits on the credential's lock and reads the first's.
// A provider that rotates refresh tokens would refuse the second refresh.
func TestRefreshingStoreRenewsAnExpiredOAuth2TokenOnceForConcurrentRuns(t *testing.T) {
	t.Parallel()
	var refreshes atomic.Int32
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if refreshes.Add(1) > 1 || r.Form.Get("refresh_token") != "old-refresh" {
			// What a rotating provider says to a refresh token it retired.
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		time.Sleep(20 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		// No refresh_token in the answer: the stored one is kept.
		_, _ = w.Write([]byte(`{"access_token":"new-access","expires_in":3600}`))
	}))
	t.Cleanup(tokenServer.Close)

	inner := oauth2Store(t)
	store := repository.NewRefreshingCredentialStore(inner, tokenServer.Client(), "", "", "")
	tenant := repository.TenantScope{ID: "default"}
	created := seedAuthorizationCode(t, inner, tenant, tokenServer.URL)

	const runs = 8
	errs := make(chan error, runs)
	tokens := make(chan string, runs)
	for range runs {
		go func() {
			_, fields, err := store.Resolve(context.Background(), tenant, created.ID)
			errs <- err
			tokens <- fields["access_token"]
		}()
	}
	for range runs {
		if err := <-errs; err != nil {
			t.Fatalf("Resolve() error = %v", err)
		}
		if token := <-tokens; token != "new-access" {
			t.Fatalf("access token = %q, want the one renewal's", token)
		}
	}
	if got := refreshes.Load(); got != 1 {
		t.Fatalf("token requests = %d, want 1", got)
	}
	_, fields, err := inner.Resolve(context.Background(), tenant, created.ID)
	if err != nil || fields["refresh_token"] != "old-refresh" {
		t.Fatalf("refresh token = %q, %v; an answer without one must keep the stored one", fields["refresh_token"], err)
	}
}

// Google ends a sign-in after seven days while the app is in Testing, and
// anybody can take one back. The run's error then has to say what helps:
// signing in again does, and does nothing when the endpoint is only down.
func TestARefreshOfASignInThatIsOverSaysToConnectAgain(t *testing.T) {
	t.Parallel()
	for _, answer := range []struct {
		name, body string
		status     int
		connect    bool
	}{
		{"ended", `{"error":"invalid_grant"}`, http.StatusBadRequest, true},
		{"wrong client", `{"error":"invalid_client"}`, http.StatusUnauthorized, false},
		{"down", ``, http.StatusServiceUnavailable, false},
	} {
		t.Run(answer.name, func(t *testing.T) {
			t.Parallel()
			tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(answer.status)
				_, _ = w.Write([]byte(answer.body))
			}))
			t.Cleanup(tokenServer.Close)
			inner := oauth2Store(t)
			store := repository.NewRefreshingCredentialStore(inner, tokenServer.Client(), tokenServer.URL, "cid", "csec")
			tenant := repository.TenantScope{ID: "default"}
			google, err := inner.Create(context.Background(), tenant, credentials.Record{
				Name: "My Gmail", Type: credentials.GmailOAuthType,
				Fields: map[string]string{
					"access_token": "ya29.old", "refresh_token": "1//old",
					"expiry": time.Now().Add(-time.Hour).UTC().Format(time.RFC3339),
				},
			})
			if err != nil {
				t.Fatalf("Create() error = %v", err)
			}
			for _, created := range []credentials.Record{google, seedAuthorizationCode(t, inner, tenant, tokenServer.URL)} {
				_, _, err := store.Resolve(context.Background(), tenant, created.ID)
				if err == nil {
					t.Fatalf("%s: the refresh was refused and Resolve() had no error", created.Type)
				}
				if got := strings.Contains(err.Error(), created.Name) && strings.Contains(err.Error(), "press Connect again"); got != answer.connect {
					t.Errorf("%s: error = %q, asks to connect again = %v, want %v", created.Type, err, got, answer.connect)
				}
			}
		})
	}
}
