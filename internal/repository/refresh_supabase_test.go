package repository_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// onBothDatabases runs a test over a store in SQLite and, when a DSN is set,
// one in PostgreSQL. Its tests are not parallel, because others in the package
// drop the tables of the PostgreSQL database.
func onBothDatabases(t *testing.T, run func(t *testing.T, inner repository.CredentialRepository, db *gorm.DB, tenant repository.TenantScope)) {
	t.Run("sqlite", func(t *testing.T) {
		inner, db := leasedStore(t)
		run(t, inner, db, repository.TenantScope{ID: "default"})
	})
	t.Run("postgres", func(t *testing.T) {
		dsn := os.Getenv("KILASFLOW_TEST_POSTGRES_DSN")
		if dsn == "" {
			t.Skip("set KILASFLOW_TEST_POSTGRES_DSN to refresh a credential kept in PostgreSQL")
		}
		quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
		db, err := database.Open(context.Background(), config.Database{Driver: "postgres", DSN: dsn}, quiet)
		if err != nil {
			t.Fatalf("Open() error = %v", err)
		}
		t.Cleanup(func() { _ = db.Close() })
		if err := database.Migrate(db, quiet); err != nil {
			t.Fatalf("Migrate() error = %v", err)
		}
		tenant := repository.TenantScope{ID: fmt.Sprintf("supabase-refresh-%d", time.Now().UnixNano())}
		t.Cleanup(func() {
			db.Exec(`DELETE FROM idempotency_keys WHERE tenant_id = ?`, tenant.ID)
			db.Exec(`DELETE FROM credentials WHERE tenant_id = ?`, tenant.ID)
		})
		key := make([]byte, credentials.KeySize)
		for index := range key {
			key[index] = byte(index + 5)
		}
		cipher, err := credentials.NewCipher(key)
		if err != nil {
			t.Fatalf("NewCipher() error = %v", err)
		}
		run(t, repository.NewCredentialStore(db.DB, cipher), db.DB, tenant)
	})
}

func supabaseReplica(inner repository.CredentialRepository, server *httptest.Server, options ...repository.RefreshOption) repository.CredentialRepository {
	// The Google token URL is a server that must not be called.
	store := repository.NewRefreshingCredentialStore(inner, server.Client(), "https://google.invalid/token", "platform-cid", "platform-csec", options...)
	store.(*repository.RefreshingCredentialStore).SupabaseTokenURL = server.URL
	return store
}

func seedSupabase(t *testing.T, inner repository.CredentialRepository, tenant repository.TenantScope) credentials.Record {
	t.Helper()
	created, err := inner.Create(context.Background(), tenant, credentials.Record{
		Name: "Supabase", Type: credentials.SupabaseOAuthType, AllowedDomains: credentials.SupabaseDefaultDomains,
		Fields: map[string]string{
			"clientId": "supabase-app", "clientSecret": "sba_secret", "access_token": "old-access", "refresh_token": "old-refresh",
			"expiry": time.Now().UTC().Add(time.Minute).Format(time.RFC3339), "account": "organization acme",
		},
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	return created
}

// A Supabase account refreshes at Supabase's token endpoint with the
// credential's own OAuth app in HTTP Basic, and a refresh token Supabase
// replaced is stored even when the run that asked is cancelled before the
// answer comes. A token that is still good is not refreshed.
func TestASupabaseRefreshKeepsTheRotatedTokenWhenTheRunIsCancelled(t *testing.T) {
	onBothDatabases(t, func(t *testing.T, inner repository.CredentialRepository, db *gorm.DB, tenant repository.TenantScope) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var calls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			if r.Header.Get("Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte("supabase-app:sba_secret")) {
				t.Errorf("Authorization = %q, want the credential's own app", r.Header.Get("Authorization"))
			}
			if err := r.ParseForm(); err != nil || r.PostForm.Get("grant_type") != "refresh_token" || r.PostForm.Get("refresh_token") != "old-refresh" || r.PostForm.Has("client_secret") {
				t.Errorf("token form = %v, %v", r.PostForm, err)
			}
			cancel()
			time.Sleep(50 * time.Millisecond)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"new-access","refresh_token":"new-refresh","expires_in":3600,"token_type":"Bearer"}`))
		}))
		t.Cleanup(server.Close)
		store := supabaseReplica(inner, server, repository.WithRenewalLease(repository.NewIdempotencyStore(db)))
		created := seedSupabase(t, inner, tenant)

		_, _, _ = store.Resolve(ctx, tenant, created.ID)
		_, fields, err := inner.Resolve(context.Background(), tenant, created.ID)
		if err != nil {
			t.Fatalf("Resolve() error = %v", err)
		}
		if fields["access_token"] != "new-access" || fields["refresh_token"] != "new-refresh" || fields["clientSecret"] != "sba_secret" || fields["account"] != "organization acme" {
			t.Fatalf("stored = %v, want the rotated pair beside the rest", fields)
		}
		if _, fields, err = store.Resolve(context.Background(), tenant, created.ID); err != nil || fields["access_token"] != "new-access" || calls.Load() != 1 {
			t.Fatalf("the next Resolve() = %q, %v after %d token requests, want the stored token", fields["access_token"], err, calls.Load())
		}
	})
}

// Two servers whose runs find the same token expired spend the refresh token
// once, under the lease the other Connect types renew under.
func TestTwoReplicasSpendASupabaseRefreshTokenOnce(t *testing.T) {
	onBothDatabases(t, func(t *testing.T, inner repository.CredentialRepository, db *gorm.DB, tenant repository.TenantScope) {
		provider := newRotatingProvider(t, 700*time.Millisecond)
		leases := repository.NewIdempotencyStore(db)
		first := supabaseReplica(inner, provider.server, repository.WithRenewalLease(leases))
		second := supabaseReplica(inner, provider.server, repository.WithRenewalLease(leases))
		repository.SetRenewalLeaseTiming(second, 2*time.Minute, 20*time.Millisecond)
		created := seedSupabase(t, inner, tenant)
		a, b := raceTwoReplicas(t, provider, first, second, tenant, created.ID)
		if a.err != nil || a.token != "new-access" || b.err != nil || b.token != "new-access" {
			t.Fatalf("replica A = %q, %v; replica B = %q, %v", a.token, a.err, b.token, b.err)
		}
		if got := provider.requests.Load(); got != 1 {
			t.Fatalf("token requests = %d, want 1", got)
		}
	})
}

// A refresh that cannot be claimed, or that another server holds for too long,
// names the credential as Supabase's.
func TestASupabaseRefreshThatCannotStartNamesTheCredential(t *testing.T) {
	t.Parallel()
	inner, _ := leasedStore(t)
	tenant := repository.TenantScope{ID: "default"}
	created := seedSupabase(t, inner, tenant)
	server := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(server.Close)
	for _, test := range []struct {
		leases repository.RenewalLeases
		want   string
	}{
		{stuckLeases{err: errors.New("the database is away")}, `supabase credential "Supabase": could not claim the token refresh`},
		{stuckLeases{}, `supabase credential "Supabase": another server has been refreshing its token for too long`},
	} {
		store := supabaseReplica(inner, server, repository.WithRenewalLease(test.leases))
		repository.SetRenewalLeaseTiming(store, 20*time.Millisecond, 5*time.Millisecond)
		if _, _, err := store.Resolve(context.Background(), tenant, created.ID); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("Resolve() error = %v, want %q", err, test.want)
		}
	}
}

// stuckLeases never gives a claim out.
type stuckLeases struct {
	repository.RenewalLeases
	err error
}

func (leases stuckLeases) Claim(context.Context, repository.IdempotencyClaim) (repository.IdempotencyClaimResult, error) {
	return repository.IdempotencyClaimResult{}, leases.err
}
