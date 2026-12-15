package repository_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/fielderr"
	"github.com/kilaslab/kilas-flow/internal/ratelimit"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// newEndpointKeyStore is the store over one driver, with the test's tenants'
// keys removed afterwards: the PostgreSQL half shares one live database.
func newEndpointKeyStore(t *testing.T, db *database.DB, tenants ...string) *repository.GORMEndpointKeyStore {
	t.Helper()
	t.Cleanup(func() {
		for _, tenant := range tenants {
			db.DB.Exec("DELETE FROM endpoint_keys WHERE tenant_id = ?", tenant)
		}
	})
	return repository.NewEndpointKeyStore(db.DB)
}

func TestEndpointKeyVerifiesOnlyInItsOwnTenant(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		acme, globex := repository.TenantScope{ID: "drv-epk1-acme"}, repository.TenantScope{ID: "drv-epk1-globex"}
		store := newEndpointKeyStore(t, db, acme.ID, globex.ID)

		key, token, err := store.CreateEndpointKey(ctx, acme, repository.EndpointKeySpec{Name: " Partner A ", RateLimitPerMinute: 60})
		if err != nil {
			t.Fatalf("CreateEndpointKey() error = %v", err)
		}
		if !strings.HasPrefix(token, auth.EndpointKeyVersion+"_"+key.Prefix+"_") {
			t.Fatalf("token = %q, want kfk1_<prefix>_<secret> with prefix %q", token, key.Prefix)
		}
		if key.Name != "Partner A" || key.RateLimitPerMinute != 60 || len(key.Endpoints) != 0 {
			t.Fatalf("key = %+v, want the trimmed name, its limit and no scope", key)
		}

		verified, err := store.VerifyEndpointKey(ctx, acme, token)
		if err != nil || verified.ID != key.ID {
			t.Fatalf("VerifyEndpointKey(own tenant) = %+v, %v; want key %s", verified, err, key.ID)
		}
		// The right token in another tenant is simply not found there.
		if _, err := store.VerifyEndpointKey(ctx, globex, token); !errors.Is(err, repository.ErrEndpointKeyRefused) {
			t.Fatalf("VerifyEndpointKey(other tenant) error = %v, want ErrEndpointKeyRefused", err)
		}

		prefix, secret, _ := auth.SplitEndpointKey(token)
		refused := map[string]string{
			"a wrong secret":         auth.EndpointKeyVersion + "_" + prefix + "_" + strings.Repeat("A", len(secret)),
			"a truncated secret":     token[:len(token)-1],
			"a management-key shape": auth.KeyVersion + "_" + prefix + "_" + secret,
			"no secret":              auth.EndpointKeyVersion + "_" + prefix + "_",
			"not a key at all":       "hunter2",
			"empty":                  "",
		}
		for name, presented := range refused {
			if _, err := store.VerifyEndpointKey(ctx, acme, presented); !errors.Is(err, repository.ErrEndpointKeyRefused) {
				t.Errorf("VerifyEndpointKey(%s) error = %v, want ErrEndpointKeyRefused", name, err)
			}
		}

		// Listing shows no secret and only the tenant's own keys.
		listed, err := store.ListEndpointKeys(ctx, acme)
		if err != nil || len(listed) != 1 || listed[0].ID != key.ID {
			t.Fatalf("ListEndpointKeys(acme) = %+v, %v; want the one key", listed, err)
		}
		if others, err := store.ListEndpointKeys(ctx, globex); err != nil || len(others) != 0 {
			t.Fatalf("ListEndpointKeys(globex) = %+v, %v; want none", others, err)
		}

		// Another tenant cannot revoke it; its own tenant can, once.
		if err := store.DeleteEndpointKey(ctx, globex, key.ID); !errors.Is(err, repository.ErrNotFound) {
			t.Fatalf("DeleteEndpointKey(other tenant) error = %v, want ErrNotFound", err)
		}
		if err := store.DeleteEndpointKey(ctx, acme, key.ID); err != nil {
			t.Fatalf("DeleteEndpointKey() error = %v", err)
		}
		if _, err := store.VerifyEndpointKey(ctx, acme, token); !errors.Is(err, repository.ErrEndpointKeyRefused) {
			t.Fatalf("VerifyEndpointKey(revoked) error = %v, want ErrEndpointKeyRefused", err)
		}
		if err := store.DeleteEndpointKey(ctx, acme, key.ID); !errors.Is(err, repository.ErrNotFound) {
			t.Fatalf("DeleteEndpointKey(again) error = %v, want ErrNotFound", err)
		}
		if _, _, err := store.CreateEndpointKey(ctx, repository.TenantScope{}, repository.EndpointKeySpec{Name: "x"}); err == nil {
			t.Fatal("CreateEndpointKey(no tenant) succeeded")
		}
	})
}

func TestEndpointKeyScopeIsNormalisedAndMatchedByShape(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-epk2-acme"}
		store := newEndpointKeyStore(t, db, tenant.ID)

		key, token, err := store.CreateEndpointKey(ctx, tenant, repository.EndpointKeySpec{
			Name:      "reader",
			Endpoints: []string{"get /v1/users/:id/", "GET  /v1/users/:userId", "GET /v1/users/:id", "POST /v1/orders"},
		})
		if err != nil {
			t.Fatalf("CreateEndpointKey() error = %v", err)
		}
		// Upper-cased, re-printed by the router's parser, and one route kept
		// once however its parameter is spelled or named: the first wins.
		want := []string{"GET /v1/users/:id", "POST /v1/orders"}
		if strings.Join(key.Endpoints, "|") != strings.Join(want, "|") {
			t.Fatalf("Endpoints = %q, want %q", key.Endpoints, want)
		}
		verified, err := store.VerifyEndpointKey(ctx, tenant, token)
		if err != nil {
			t.Fatalf("VerifyEndpointKey() error = %v", err)
		}
		for _, check := range []struct {
			method, routeKey string
			want             bool
		}{
			{"GET", "/v1/users/:", true},     // :id or a renamed :userId
			{"POST", "/v1/orders", true},     // a literal path
			{"DELETE", "/v1/users/:", false}, // the same path, another method
			{"GET", "/v1/orders", false},     // the same path, another method
			{"GET", "/v2/users/:", false},    // another version
			{"GET", "/v1/users/:/posts", false},
		} {
			if got := verified.Allows(check.method, check.routeKey); got != check.want {
				t.Errorf("Allows(%s %s) = %v, want %v", check.method, check.routeKey, got, check.want)
			}
		}

		// No scope at all is every endpoint.
		open := repository.EndpointKey{}
		if !open.Allows("DELETE", "/v9/anything/:") {
			t.Fatal("an unscoped key was refused an endpoint")
		}
	})
}

func TestEndpointKeySpecIsRefusedFieldByField(t *testing.T) {
	t.Parallel()
	for name, check := range map[string]struct {
		spec  repository.EndpointKeySpec
		field string
	}{
		"no name":              {repository.EndpointKeySpec{Name: "  "}, "name"},
		"a long name":          {repository.EndpointKeySpec{Name: strings.Repeat("n", 65)}, "name"},
		"a negative limit":     {repository.EndpointKeySpec{Name: "k", RateLimitPerMinute: -1}, "rateLimitPerMinute"},
		"a limit over the cap": {repository.EndpointKeySpec{Name: "k", RateLimitPerMinute: repository.EndpointKeyRateLimitMax + 1}, "rateLimitPerMinute"},
		"no method":            {repository.EndpointKeySpec{Name: "k", Endpoints: []string{"/v1/users"}}, "endpoints"},
		"HEAD, which no node answers": {
			repository.EndpointKeySpec{Name: "k", Endpoints: []string{"HEAD /v1/users"}}, "endpoints",
		},
		"a wildcard path": {repository.EndpointKeySpec{Name: "k", Endpoints: []string{"GET /v1/*"}}, "endpoints"},
		"too many entries": {
			repository.EndpointKeySpec{Name: "k", Endpoints: make([]string, repository.EndpointKeyEndpointsMax+1)}, "endpoints",
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := repository.ValidateEndpointKeySpec(check.spec)
			if !errors.Is(err, repository.ErrEndpointKeyInvalid) {
				t.Fatalf("ValidateEndpointKeySpec() error = %v, want ErrEndpointKeyInvalid", err)
			}
			var field *fielderr.Error
			if !errors.As(err, &field) || field.Field != check.field {
				t.Fatalf("error %v names field %v, want %q", err, field, check.field)
			}
		})
	}
	// Names are counted in characters, not bytes.
	if _, err := repository.ValidateEndpointKeySpec(repository.EndpointKeySpec{Name: strings.Repeat("é", 64)}); err != nil {
		t.Fatalf("a 64-character name was refused: %v", err)
	}
}

func TestEndpointKeysPerTenantAreBounded(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		full, other := repository.TenantScope{ID: "drv-epk3-full"}, repository.TenantScope{ID: "drv-epk3-other"}
		store := newEndpointKeyStore(t, db, full.ID, other.ID)
		for index := 0; index < repository.EndpointKeysPerTenantMax; index++ {
			if _, _, err := store.CreateEndpointKey(ctx, full, repository.EndpointKeySpec{Name: "k"}); err != nil {
				t.Fatalf("CreateEndpointKey(#%d) error = %v", index, err)
			}
		}
		if _, _, err := store.CreateEndpointKey(ctx, full, repository.EndpointKeySpec{Name: "one too many"}); !errors.Is(err, repository.ErrEndpointKeyInvalid) {
			t.Fatalf("CreateEndpointKey(over the cap) error = %v, want ErrEndpointKeyInvalid", err)
		}
		// The cap is per tenant.
		if _, _, err := store.CreateEndpointKey(ctx, other, repository.EndpointKeySpec{Name: "k"}); err != nil {
			t.Fatalf("CreateEndpointKey(other tenant) error = %v", err)
		}
	})
}

// Creates that race for the last places still stop at the cap: each one
// counts the keys and inserts under the tenant's lock.
func TestEndpointKeyCapHoldsUnderConcurrentCreates(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-epk-race"}
		store := newEndpointKeyStore(t, db, tenant.ID)
		const free = 3
		for index := 0; index < repository.EndpointKeysPerTenantMax-free; index++ {
			if _, _, err := store.CreateEndpointKey(ctx, tenant, repository.EndpointKeySpec{Name: "k"}); err != nil {
				t.Fatalf("CreateEndpointKey(#%d) error = %v", index, err)
			}
		}
		const racers = 24
		var wait sync.WaitGroup
		var created, refused atomic.Int32
		start := make(chan struct{})
		for index := 0; index < racers; index++ {
			wait.Add(1)
			go func() {
				defer wait.Done()
				<-start
				_, _, err := store.CreateEndpointKey(ctx, tenant, repository.EndpointKeySpec{Name: "racer"})
				switch {
				case err == nil:
					created.Add(1)
				case errors.Is(err, repository.ErrEndpointKeyInvalid):
					refused.Add(1)
				default:
					t.Errorf("CreateEndpointKey(racer) error = %v", err)
				}
			}()
		}
		close(start)
		wait.Wait()
		if created.Load() != free || refused.Load() != racers-free {
			t.Fatalf("%d created and %d refused, want %d and %d", created.Load(), refused.Load(), free, racers-free)
		}
		keys, err := store.ListEndpointKeys(ctx, tenant)
		if err != nil {
			t.Fatalf("ListEndpointKeys() error = %v", err)
		}
		if len(keys) != repository.EndpointKeysPerTenantMax {
			t.Fatalf("the workspace holds %d keys, want the cap of %d", len(keys), repository.EndpointKeysPerTenantMax)
		}
	})
}

func TestAnUnreadableEndpointKeyScopeAllowsNothing(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-epk4-acme"}
		store := newEndpointKeyStore(t, db, tenant.ID)
		key, token, err := store.CreateEndpointKey(ctx, tenant, repository.EndpointKeySpec{Name: "k"})
		if err != nil {
			t.Fatalf("CreateEndpointKey() error = %v", err)
		}
		if err := db.DB.Exec("UPDATE endpoint_keys SET endpoints = ? WHERE id = ?", "{not json", key.ID).Error; err != nil {
			t.Fatalf("corrupt the scope: %v", err)
		}
		verified, err := store.VerifyEndpointKey(ctx, tenant, token)
		if err != nil {
			t.Fatalf("VerifyEndpointKey() error = %v", err)
		}
		// Read as "every endpoint" it would widen the key; it must narrow it.
		if verified.Allows("GET", "/v1/users/:") {
			t.Fatal("a key whose scope could not be read was allowed an endpoint")
		}
	})
}

// Revoking a key deletes its allowance from the shared rate limit table, which
// nothing else sweeps, and leaves every other bucket, its tenant's included.
func TestRevokingAnEndpointKeyDeletesItsAllowance(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-epk5-acme"}
		store := newEndpointKeyStore(t, db, tenant.ID)
		t.Cleanup(func() { db.DB.Exec("DELETE FROM rate_limit_buckets WHERE tenant_id = ?", tenant.ID) })

		key, _, err := store.CreateEndpointKey(ctx, tenant, repository.EndpointKeySpec{Name: "partner", RateLimitPerMinute: 10})
		if err != nil {
			t.Fatalf("CreateEndpointKey() error = %v", err)
		}
		kept, _, err := store.CreateEndpointKey(ctx, tenant, repository.EndpointKeySpec{Name: "kept", RateLimitPerMinute: 10})
		if err != nil {
			t.Fatalf("CreateEndpointKey() error = %v", err)
		}
		limits := ratelimit.NewGORMStore(db.DB)
		now := time.Now()
		for _, bucket := range []string{repository.EndpointKeyBucket(key.Prefix), repository.EndpointKeyBucket(kept.Prefix), ratelimit.BucketWebhook} {
			if _, _, err := limits.Spend(ctx, tenant.ID, bucket, 10, 1, now); err != nil {
				t.Fatalf("Spend(%s) error = %v", bucket, err)
			}
		}

		if err := store.DeleteEndpointKey(ctx, tenant, key.ID); err != nil {
			t.Fatalf("DeleteEndpointKey() error = %v", err)
		}
		var buckets []string
		db.DB.Model(&ratelimit.BucketModel{}).Where("tenant_id = ?", tenant.ID).Order("bucket").Pluck("bucket", &buckets)
		want := []string{repository.EndpointKeyBucket(kept.Prefix), ratelimit.BucketWebhook}
		if strings.Join(buckets, "|") != strings.Join(want, "|") {
			t.Fatalf("buckets after revoke = %q, want %q", buckets, want)
		}
		if err := store.DeleteEndpointKey(ctx, tenant, key.ID); !errors.Is(err, repository.ErrNotFound) {
			t.Fatalf("revoking twice: error = %v, want ErrNotFound", err)
		}
	})
}
