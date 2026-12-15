package webhook

import (
	"context"
	"strconv"
	"testing"
	"time"
)

// Each tenant's per-caller buckets are its own: a flood of addresses that
// fills one tenant's store admits that tenant's new callers untracked and
// leaves every other tenant's limit working. A tenant's key buckets, a
// security limit, refuse when full instead, and hold every key a tenant may
// have.
func TestEachTenantsCallerLimitsAreItsOwn(t *testing.T) {
	handler := &Handler{}
	ctx := context.Background()
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	spend := func(tenant, bucket string) bool {
		allowed, _, err := handler.callerLimitStore(tenant).Spend(ctx, tenant, bucket, 1, 1.0/60.0, now)
		if err != nil {
			t.Fatalf("Spend() error = %v", err)
		}
		return allowed
	}

	for caller := 0; caller < callerBucketsPerTenant; caller++ {
		if !spend("flooded", "ep:"+strconv.Itoa(caller)) {
			t.Fatalf("caller %d refused before the ceiling", caller)
		}
	}
	// Untracked, a new caller is admitted every time, even past its own limit.
	for attempt := range 2 {
		if !spend("flooded", "ep:one-more") {
			t.Errorf("attempt %d: past its ceiling the flooded tenant refused a new caller; it should admit it untracked", attempt+1)
		}
	}
	if spend("flooded", "ep:0") {
		t.Error("a caller the flooded tenant tracks was admitted after spending its allowance")
	}

	if !spend("quiet", "ep:caller") {
		t.Fatal("another tenant's first caller was refused")
	}
	if spend("quiet", "ep:caller") {
		t.Error("another tenant's limit stopped working while the first tenant was flooded")
	}

	keys := handler.keyLimitStore("quiet")
	if keys == handler.callerLimitStore("quiet") {
		t.Fatal("key buckets share the per-caller store")
	}
	for key := 0; key < keyBucketsPerTenant; key++ {
		if allowed, _, _ := keys.Spend(ctx, "quiet", "key:"+strconv.Itoa(key), 1, 1.0/60.0, now); !allowed {
			t.Fatalf("key bucket %d refused before the ceiling", key)
		}
	}
	if allowed, _, _ := keys.Spend(ctx, "quiet", "key:past", 1, 1.0/60.0, now); allowed {
		t.Error("a full key store admitted a new key; it should refuse")
	}
}
