package repository_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// Two replicas sharing a database each hold their own process lock, so before
// the renewal lease both could spend one refresh token. These tests model the
// replicas as two RefreshingCredentialStores over one database: each has its
// own lock, and they share only what two processes share, the rows.

// rotatingProvider is a token endpoint that rotates refresh tokens: it accepts
// "old-refresh" once and answers with a new pair, and refuses every other
// refresh token, the retired one included, as a rotating provider does. The
// first refresh is held open until a second token request arrives or hold
// passes, so a second replica gets every chance to overlap it.
type rotatingProvider struct {
	server   *httptest.Server
	requests atomic.Int32
	started  chan struct{}
	second   chan struct{}
}

func newRotatingProvider(t *testing.T, hold time.Duration) *rotatingProvider {
	t.Helper()
	provider := &rotatingProvider{started: make(chan struct{}), second: make(chan struct{})}
	var once, secondOnce sync.Once
	var spent atomic.Bool
	provider.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count := provider.requests.Add(1)
		_ = r.ParseForm()
		if count > 1 {
			secondOnce.Do(func() { close(provider.second) })
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Form.Get("refresh_token") != "old-refresh" || !spent.CompareAndSwap(false, true) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		once.Do(func() { close(provider.started) })
		select {
		case <-provider.second:
		case <-time.After(hold):
		}
		_, _ = w.Write([]byte(`{"access_token":"new-access","refresh_token":"new-refresh","expires_in":3600,"token_type":"Bearer"}`))
	}))
	t.Cleanup(provider.server.Close)
	return provider
}

// leasedStore is oauth2Store with its database handle, for the lease table.
func leasedStore(t *testing.T) (repository.CredentialRepository, *gorm.DB) {
	t.Helper()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := database.Open(context.Background(), config.Database{
		Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "lease.db"),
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
		key[index] = byte(index + 5)
	}
	cipher, err := credentials.NewCipher(key)
	if err != nil {
		t.Fatalf("NewCipher() error = %v", err)
	}
	return repository.NewCredentialStore(db.DB, cipher), db.DB
}

type resolved struct {
	token string
	err   error
}

// raceTwoReplicas resolves the credential on replica a, and on replica b once
// a's refresh is at the provider.
func raceTwoReplicas(t *testing.T, provider *rotatingProvider, a, b repository.CredentialRepository, tenant repository.TenantScope, id string) (resolved, resolved) {
	t.Helper()
	first, second := make(chan resolved, 1), make(chan resolved, 1)
	go func() {
		_, fields, err := a.Resolve(context.Background(), tenant, id)
		first <- resolved{fields["access_token"], err}
	}()
	select {
	case <-provider.started:
	case <-time.After(5 * time.Second):
		t.Fatal("the first replica never reached the provider")
	}
	go func() {
		_, fields, err := b.Resolve(context.Background(), tenant, id)
		second <- resolved{fields["access_token"], err}
	}()
	return <-first, <-second
}

func TestTwoReplicasSpendARotatingRefreshTokenOnce(t *testing.T) {
	t.Parallel()
	provider := newRotatingProvider(t, 700*time.Millisecond)
	inner, db := leasedStore(t)
	leases := repository.NewIdempotencyStore(db)
	replicaA := repository.NewRefreshingCredentialStore(inner, provider.server.Client(), "", "", "", repository.WithRenewalLease(leases))
	replicaB := repository.NewRefreshingCredentialStore(inner, provider.server.Client(), "", "", "", repository.WithRenewalLease(leases))
	repository.SetRenewalLeaseTiming(replicaB, 2*time.Minute, 20*time.Millisecond)
	tenant := repository.TenantScope{ID: "default"}
	created := seedAuthorizationCode(t, inner, tenant, provider.server.URL)

	first, second := raceTwoReplicas(t, provider, replicaA, replicaB, tenant, created.ID)
	if first.err != nil || first.token != "new-access" {
		t.Fatalf("replica A = %q, %v", first.token, first.err)
	}
	if second.err != nil || second.token != "new-access" {
		t.Fatalf("replica B = %q, %v; want the token replica A stored", second.token, second.err)
	}
	if got := provider.requests.Load(); got != 1 {
		t.Fatalf("token requests = %d, want 1 between the two replicas", got)
	}
	_, fields, err := inner.Resolve(context.Background(), tenant, created.ID)
	if err != nil || fields["refresh_token"] != "new-refresh" {
		t.Fatalf("stored refresh token = %q, %v; want the rotated one", fields["refresh_token"], err)
	}
	// The lease was given up once the answer was stored, not left to expire.
	claim, err := leases.Claim(context.Background(), repository.IdempotencyClaim{
		Tenant: tenant, Key: repository.RenewalLeaseKey(created.ID, "old-refresh"), Operation: "oauth2-refresh",
		RequestHash: strings.Repeat("0", 64), Token: "probe", Now: time.Now().UTC(), InFlightUntil: time.Now().UTC().Add(time.Minute),
	})
	if err != nil || !claim.Acquired {
		t.Fatalf("the lease on the spent token is still held: %+v, %v", claim, err)
	}
}

// The same race without the lease is the defect: each replica's own lock
// admits it, both send the one refresh token, and the provider refuses the
// second. It pins that the two stores above really are two replicas.
func TestWithoutTheLeaseTwoReplicasSpendTheSameRefreshToken(t *testing.T) {
	t.Parallel()
	provider := newRotatingProvider(t, 2*time.Second)
	inner, _ := leasedStore(t)
	replicaA := repository.NewRefreshingCredentialStore(inner, provider.server.Client(), "", "", "")
	replicaB := repository.NewRefreshingCredentialStore(inner, provider.server.Client(), "", "", "")
	tenant := repository.TenantScope{ID: "default"}
	created := seedAuthorizationCode(t, inner, tenant, provider.server.URL)

	// The replica that was refused may still go on with the token the other one
	// stored, if that was quick enough. The provider has seen the retired token
	// all the same, and one with reuse detection revokes the grant for it.
	raceTwoReplicas(t, provider, replicaA, replicaB, tenant, created.ID)
	if got := provider.requests.Load(); got != 2 {
		t.Fatalf("token requests = %d, want the retired token sent twice", got)
	}
}

// A replica that died holding the lease does not hold the credential for
// ever: its claim expires and the next run takes it over and refreshes.
func TestARenewalLeaseWhoseHolderDiedExpires(t *testing.T) {
	t.Parallel()
	provider := newRotatingProvider(t, 0)
	inner, db := leasedStore(t)
	leases := repository.NewIdempotencyStore(db)
	store := repository.NewRefreshingCredentialStore(inner, provider.server.Client(), "", "", "", repository.WithRenewalLease(leases))
	repository.SetRenewalLeaseTiming(store, 300*time.Millisecond, 20*time.Millisecond)
	tenant := repository.TenantScope{ID: "default"}
	created := seedAuthorizationCode(t, inner, tenant, provider.server.URL)

	began := time.Now()
	held, err := leases.Claim(context.Background(), repository.IdempotencyClaim{
		Tenant: tenant, Key: repository.RenewalLeaseKey(created.ID, "old-refresh"), Operation: "oauth2-refresh",
		RequestHash: strings.Repeat("0", 64), Token: "dead-holder",
		Now: time.Now().UTC(), InFlightUntil: time.Now().UTC().Add(300 * time.Millisecond),
	})
	if err != nil || !held.Acquired {
		t.Fatalf("Claim() = %+v, %v", held, err)
	}
	_, fields, err := store.Resolve(context.Background(), tenant, created.ID)
	if err != nil || fields["access_token"] != "new-access" || provider.requests.Load() != 1 {
		t.Fatalf("Resolve() = %q, %v after %d requests; want one refresh once the dead lease expired",
			fields["access_token"], err, provider.requests.Load())
	}
	if waited := time.Since(began); waited < 200*time.Millisecond {
		t.Fatalf("refreshed after %s, while the dead holder's lease still stood", waited)
	}
}

// slowLeases answers its first claim late, as a busy database does.
type slowLeases struct {
	repository.RenewalLeases
	delay time.Duration
	once  sync.Once
}

func (leases *slowLeases) Claim(ctx context.Context, claim repository.IdempotencyClaim) (repository.IdempotencyClaimResult, error) {
	result, err := leases.RenewalLeases.Claim(ctx, claim)
	leases.once.Do(func() { time.Sleep(leases.delay) })
	return result, err
}

// A claim refused before the lease ran out says nothing about the time after
// it, however late the database answers.
func TestASlowAnswerDoesNotEndTheWaitForADeadHoldersLease(t *testing.T) {
	t.Parallel()
	provider := newRotatingProvider(t, 0)
	inner, db := leasedStore(t)
	leases := repository.NewIdempotencyStore(db)
	store := repository.NewRefreshingCredentialStore(inner, provider.server.Client(), "", "", "",
		repository.WithRenewalLease(&slowLeases{RenewalLeases: leases, delay: 600 * time.Millisecond}))
	repository.SetRenewalLeaseTiming(store, 300*time.Millisecond, 20*time.Millisecond)
	tenant := repository.TenantScope{ID: "default"}
	created := seedAuthorizationCode(t, inner, tenant, provider.server.URL)
	held, err := leases.Claim(context.Background(), repository.IdempotencyClaim{
		Tenant: tenant, Key: repository.RenewalLeaseKey(created.ID, "old-refresh"), Operation: "oauth2-refresh",
		RequestHash: strings.Repeat("0", 64), Token: "dead-holder",
		Now: time.Now().UTC(), InFlightUntil: time.Now().UTC().Add(300 * time.Millisecond),
	})
	if err != nil || !held.Acquired {
		t.Fatalf("Claim() = %+v, %v", held, err)
	}

	_, fields, err := store.Resolve(context.Background(), tenant, created.ID)
	if err != nil || fields["access_token"] != "new-access" || provider.requests.Load() != 1 {
		t.Fatalf("Resolve() = %q, %v after %d requests; want one refresh once the dead lease expired",
			fields["access_token"], err, provider.requests.Load())
	}
}

// A run waiting on another replica's refresh stops when the run is cancelled,
// and sends nothing.
func TestAWaitOnAnotherReplicasRefreshEndsWithTheRun(t *testing.T) {
	t.Parallel()
	provider := newRotatingProvider(t, 0)
	inner, db := leasedStore(t)
	leases := repository.NewIdempotencyStore(db)
	store := repository.NewRefreshingCredentialStore(inner, provider.server.Client(), "", "", "", repository.WithRenewalLease(leases))
	tenant := repository.TenantScope{ID: "default"}
	created := seedAuthorizationCode(t, inner, tenant, provider.server.URL)
	if held, err := leases.Claim(context.Background(), repository.IdempotencyClaim{
		Tenant: tenant, Key: repository.RenewalLeaseKey(created.ID, "old-refresh"), Operation: "oauth2-refresh",
		RequestHash: strings.Repeat("0", 64), Token: "other-replica",
		Now: time.Now().UTC(), InFlightUntil: time.Now().UTC().Add(time.Minute),
	}); err != nil || !held.Acquired {
		t.Fatalf("Claim() = %+v, %v", held, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	_, _, err := store.Resolve(ctx, tenant, created.ID)
	if !errors.Is(err, context.DeadlineExceeded) || provider.requests.Load() != 0 {
		t.Fatalf("Resolve() error = %v after %d requests; want the run's own deadline and no request", err, provider.requests.Load())
	}
}

// The same race on PostgreSQL, with each replica on its own connection pool as
// two processes would be: the lease is the idempotency table's unique index,
// which decides between two inserts on different connections, and the loser's
// next read is a new statement that sees the winner's committed write.
func TestTwoReplicasSpendARotatingRefreshTokenOnceOnPostgres(t *testing.T) {
	dsn := os.Getenv("KILASFLOW_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set KILASFLOW_TEST_POSTGRES_DSN to race two replicas over PostgreSQL")
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	key := make([]byte, credentials.KeySize)
	for index := range key {
		key[index] = byte(index + 5)
	}
	cipher, err := credentials.NewCipher(key)
	if err != nil {
		t.Fatalf("NewCipher() error = %v", err)
	}
	tenant := repository.TenantScope{ID: fmt.Sprintf("oauth2-lease-%d", time.Now().UnixNano())}
	replica := func() (repository.CredentialRepository, repository.CredentialRepository) {
		db, err := database.Open(context.Background(), config.Database{Driver: "postgres", DSN: dsn}, quiet)
		if err != nil {
			t.Fatalf("Open() error = %v", err)
		}
		t.Cleanup(func() { _ = db.Close() })
		if err := database.Migrate(db, quiet); err != nil {
			t.Fatalf("Migrate() error = %v", err)
		}
		t.Cleanup(func() {
			db.Exec(`DELETE FROM idempotency_keys WHERE tenant_id = ?`, tenant.ID)
			db.Exec(`DELETE FROM credentials WHERE tenant_id = ?`, tenant.ID)
		})
		inner := repository.NewCredentialStore(db.DB, cipher)
		return inner, repository.NewRefreshingCredentialStore(inner, http.DefaultClient, "", "", "",
			repository.WithRenewalLease(repository.NewIdempotencyStore(db.DB)))
	}
	provider := newRotatingProvider(t, 700*time.Millisecond)
	innerA, replicaA := replica()
	_, replicaB := replica()
	repository.SetRenewalLeaseTiming(replicaB, 2*time.Minute, 20*time.Millisecond)
	created := seedAuthorizationCode(t, innerA, tenant, provider.server.URL)

	first, second := raceTwoReplicas(t, provider, replicaA, replicaB, tenant, created.ID)
	if first.err != nil || first.token != "new-access" || second.err != nil || second.token != "new-access" {
		t.Fatalf("replica A = %q, %v; replica B = %q, %v", first.token, first.err, second.token, second.err)
	}
	if got := provider.requests.Load(); got != 1 {
		t.Fatalf("token requests = %d, want 1 between the two replicas", got)
	}
}

// A replica can read the row, lose the processor, and claim the lease only
// after another replica has refreshed, stored the successor token and given
// the lease up. The lease it then holds names the retired token, and spending
// the successor under it would bypass whoever holds the successor's own lease.
// So it reads the row again under the lease, and when the token has moved on
// it starts over with the successor's lease. The successor here is
// short-lived (it still needs renewing), the case only that check catches: a
// fresh token would already end the wait.
func TestALateClaimSpendsTheSuccessorOnlyUnderItsOwnLease(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	var spentMu sync.Mutex
	spent := map[string]bool{}
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count := requests.Add(1)
		_ = r.ParseForm()
		presented := r.Form.Get("refresh_token")
		spentMu.Lock()
		reused := spent[presented]
		spent[presented] = true
		spentMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if reused {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		// Each answer rotates the refresh token. The first access token lives
		// a minute, inside the two-minute renewal margin.
		lifetime := 60
		if count > 1 {
			lifetime = 3600
		}
		_, _ = fmt.Fprintf(w, `{"access_token":"access-%d","refresh_token":"refresh-%d","expires_in":%d}`, count, count, lifetime)
	}))
	t.Cleanup(provider.Close)

	inner, db := leasedStore(t)
	leases := repository.NewIdempotencyStore(db)
	replicaA := repository.NewRefreshingCredentialStore(inner, provider.Client(), "", "", "", repository.WithRenewalLease(leases))
	replicaB := repository.NewRefreshingCredentialStore(inner, provider.Client(), "", "", "", repository.WithRenewalLease(leases))
	repository.SetRenewalLeaseTiming(replicaB, 2*time.Minute, 20*time.Millisecond)
	tenant := repository.TenantScope{ID: "default"}
	created := seedAuthorizationCode(t, inner, tenant, provider.URL)
	successorLease := repository.IdempotencyClaim{
		Tenant: tenant, Key: repository.RenewalLeaseKey(created.ID, "refresh-1"), Operation: "oauth2-refresh",
		RequestHash: strings.Repeat("0", 64), Token: "replica-c",
	}

	var once sync.Once
	repository.SetRenewalClaimHook(replicaB, func() {
		once.Do(func() {
			// Replica A refreshes old-refresh from start to finish while B
			// holds a read of the row that still names it, and a third
			// replica then claims the successor, refresh-1, to spend it.
			if _, fields, err := replicaA.Resolve(context.Background(), tenant, created.ID); err != nil || fields["access_token"] != "access-1" {
				t.Errorf("replica A = %q, %v", fields["access_token"], err)
			}
			claim := successorLease
			claim.Now, claim.InFlightUntil = time.Now().UTC(), time.Now().UTC().Add(time.Minute)
			if held, err := leases.Claim(context.Background(), claim); err != nil || !held.Acquired {
				t.Errorf("replica C's Claim() = %+v, %v", held, err)
			}
		})
	})
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, _, err := replicaB.Resolve(ctx, tenant, created.ID); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("replica B error = %v; want it waiting on replica C's lease until its run's deadline", err)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("token requests = %d, want only replica A's: B must not spend a token another replica holds", got)
	}

	// Replica C gives its lease up without refreshing (its refresh failed, say),
	// and B, asked again, spends the successor under that token's own lease.
	if err := leases.Release(context.Background(), tenant, successorLease.Key, successorLease.Token); err != nil {
		t.Fatalf("Release() error = %v", err)
	}
	_, fields, err := replicaB.Resolve(context.Background(), tenant, created.ID)
	if err != nil || fields["access_token"] != "access-2" || requests.Load() != 2 {
		t.Fatalf("replica B = %q, %v after %d requests; want the successor spent once", fields["access_token"], err, requests.Load())
	}
	_, stored, err := inner.Resolve(context.Background(), tenant, created.ID)
	if err != nil || stored["refresh_token"] != "refresh-2" {
		t.Fatalf("stored refresh token = %q, %v", stored["refresh_token"], err)
	}
}

// interruptedLeases answers as SQLite does when a run's deadline passes in the
// middle of a statement: with its own error, not the context's.
type interruptedLeases struct {
	repository.RenewalLeases
	deadline *passingDeadline
}

func (leases interruptedLeases) Claim(context.Context, repository.IdempotencyClaim) (repository.IdempotencyClaimResult, error) {
	close(leases.deadline.passed)
	return repository.IdempotencyClaimResult{}, errors.New("clear expired idempotency key: interrupted (9)")
}

// passingDeadline is a context whose deadline passes when passed is closed. A
// short time could pass in the queries before the one that matters.
type passingDeadline struct {
	context.Context
	passed chan struct{}
}

func (deadline *passingDeadline) Done() <-chan struct{} { return deadline.passed }

func (deadline *passingDeadline) Err() error {
	select {
	case <-deadline.passed:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

// A run that ran out of time says so, wherever in the wait that was.
func TestADeadlineWhileClaimingIsToldAsOne(t *testing.T) {
	t.Parallel()
	provider := newRotatingProvider(t, 0)
	inner, _ := leasedStore(t)
	ctx := &passingDeadline{Context: context.Background(), passed: make(chan struct{})}
	store := repository.NewRefreshingCredentialStore(inner, provider.server.Client(), "", "", "", repository.WithRenewalLease(interruptedLeases{deadline: ctx}))
	tenant := repository.TenantScope{ID: "default"}
	created := seedAuthorizationCode(t, inner, tenant, provider.server.URL)
	if _, _, err := store.Resolve(ctx, tenant, created.ID); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Resolve() error = %v, want the deadline", err)
	}
}
