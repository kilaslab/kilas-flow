package repository_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// Microsoft rotates refresh tokens, so an Outlook credential has the same
// two-replica hazard a rotating generic OAuth2 provider has. Its refresh used
// to be guarded by the process lock only. These pin that it now spends its
// refresh token under the cross-replica lease too.

func microsoftReplica(inner repository.CredentialRepository, provider *rotatingProvider, options ...repository.RefreshOption) repository.CredentialRepository {
	store := repository.NewRefreshingCredentialStore(inner, provider.server.Client(), "https://google.invalid/token", "", "", options...)
	store.(*repository.RefreshingCredentialStore).MicrosoftTokenURL = func(tenant string) string {
		return provider.server.URL + "/" + tenant + "/oauth2/v2.0/token"
	}
	return store
}

func seedOutlook(t *testing.T, inner repository.CredentialRepository, tenant repository.TenantScope) credentials.Record {
	t.Helper()
	created, err := inner.Create(context.Background(), tenant, credentials.Record{
		Name: "Outlook", Type: credentials.MicrosoftOutlookOAuthType, AllowedDomains: credentials.MicrosoftDefaultDomains,
		Fields: map[string]string{
			"clientId": "entra-app", "clientSecret": "entra-secret", "tenantId": "organizations",
			"refresh_token": "old-refresh", "access_token": "old-access", "scope": credentials.MicrosoftDefaultScope,
			"expiry": time.Now().UTC().Add(-time.Minute).Format(time.RFC3339),
		},
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	return created
}

func TestTwoReplicasSpendAnOutlookRefreshTokenOnce(t *testing.T) {
	t.Parallel()
	provider := newRotatingProvider(t, 700*time.Millisecond)
	inner, db := leasedStore(t)
	leases := repository.NewIdempotencyStore(db)
	replicaA := microsoftReplica(inner, provider, repository.WithRenewalLease(leases))
	replicaB := microsoftReplica(inner, provider, repository.WithRenewalLease(leases))
	repository.SetRenewalLeaseTiming(replicaB, 2*time.Minute, 20*time.Millisecond)
	tenant := repository.TenantScope{ID: "default"}
	created := seedOutlook(t, inner, tenant)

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
	if fields["scope"] != credentials.MicrosoftDefaultScope {
		t.Fatalf("stored scope = %q; the scope Connect recorded must stay", fields["scope"])
	}
	// The lease was given up once the answer was stored.
	claim, err := leases.Claim(context.Background(), repository.IdempotencyClaim{
		Tenant: tenant, Key: repository.RenewalLeaseKey(created.ID, "old-refresh"), Operation: "oauth2-refresh",
		RequestHash: strings.Repeat("0", 64), Token: "probe", Now: time.Now().UTC(), InFlightUntil: time.Now().UTC().Add(time.Minute),
	})
	if err != nil || !claim.Acquired {
		t.Fatalf("the lease on the spent token is still held: %+v, %v", claim, err)
	}
}

// Without the lease the same race spends the refresh token twice, and
// Microsoft refuses the retired one: the defect the lease closes.
func TestWithoutTheLeaseTwoReplicasSpendTheSameOutlookRefreshToken(t *testing.T) {
	t.Parallel()
	provider := newRotatingProvider(t, 2*time.Second)
	inner, _ := leasedStore(t)
	replicaA := microsoftReplica(inner, provider)
	replicaB := microsoftReplica(inner, provider)
	tenant := repository.TenantScope{ID: "default"}
	created := seedOutlook(t, inner, tenant)

	// The replica that was refused may still go on with the token the other one
	// stored, if that was quick enough. The provider has seen the retired token
	// all the same, and one with reuse detection revokes the grant for it.
	raceTwoReplicas(t, provider, replicaA, replicaB, tenant, created.ID)
	if got := provider.requests.Load(); got != 2 {
		t.Fatalf("token requests = %d, want the retired token sent twice", got)
	}
}

// A replica that died holding the lease on an Outlook refresh token holds the
// credential only until the lease expires; the next run then refreshes.
func TestAnOutlookRenewalLeaseWhoseHolderDiedExpires(t *testing.T) {
	t.Parallel()
	provider := newRotatingProvider(t, 0)
	inner, db := leasedStore(t)
	leases := repository.NewIdempotencyStore(db)
	store := microsoftReplica(inner, provider, repository.WithRenewalLease(leases))
	repository.SetRenewalLeaseTiming(store, 300*time.Millisecond, 20*time.Millisecond)
	tenant := repository.TenantScope{ID: "default"}
	created := seedOutlook(t, inner, tenant)

	claim, err := leases.Claim(context.Background(), repository.IdempotencyClaim{
		Tenant: tenant, Key: repository.RenewalLeaseKey(created.ID, "old-refresh"), Operation: "oauth2-refresh",
		RequestHash: strings.Repeat("0", 64), Token: "dead-holder",
		Now: time.Now().UTC(), InFlightUntil: time.Now().UTC().Add(150 * time.Millisecond),
	})
	if err != nil || !claim.Acquired {
		t.Fatalf("seeding the dead holder's lease: %+v, %v", claim, err)
	}
	_, fields, err := store.Resolve(context.Background(), tenant, created.ID)
	if err != nil || fields["access_token"] != "new-access" {
		t.Fatalf("Resolve() = %q, %v; want a refresh once the dead lease expired", fields["access_token"], err)
	}
	if got := provider.requests.Load(); got != 1 {
		t.Fatalf("token requests = %d, want 1", got)
	}
}

// Microsoft has retired the old refresh token the moment it answers, so a run
// stopped mid-refresh must still store the rotated one.
func TestAnOutlookRefreshKeepsTheRotatedTokenWhenTheRunIsCancelled(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	provider := &rotatingProvider{}
	provider.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		provider.requests.Add(1)
		cancel()
		time.Sleep(50 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"new-access","refresh_token":"new-refresh","expires_in":3600,"token_type":"Bearer"}`))
	}))
	t.Cleanup(provider.server.Close)
	inner, db := leasedStore(t)
	store := microsoftReplica(inner, provider, repository.WithRenewalLease(repository.NewIdempotencyStore(db)))
	tenant := repository.TenantScope{ID: "default"}
	created := seedOutlook(t, inner, tenant)

	_, _, _ = store.Resolve(ctx, tenant, created.ID)
	_, fields, err := inner.Resolve(context.Background(), tenant, created.ID)
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if fields["refresh_token"] != "new-refresh" || fields["access_token"] != "new-access" {
		t.Fatalf("stored tokens = %q / %q, want the rotated pair kept", fields["access_token"], fields["refresh_token"])
	}
}
