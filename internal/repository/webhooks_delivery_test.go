package repository_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// The drv- tenant prefix is what eachDriver's PostgreSQL cleanup deletes from
// webhook_deliveries, so a run on the shared server leaves nothing behind.

// deliveryRow reads one delivery straight off the table, bypassing the store
// under test.
func deliveryRow(t *testing.T, db *database.DB, route, deliveryID string) (tenantID, executionID string) {
	t.Helper()
	err := db.Raw(`SELECT tenant_id, execution_id FROM webhook_deliveries WHERE route = ? AND delivery_id = ?`, route, deliveryID).
		Row().Scan(&tenantID, &executionID)
	if err != nil {
		t.Fatalf("read the delivery %s/%s: %v", route, deliveryID, err)
	}
	return tenantID, executionID
}

// A claim is stamped with the tenant that owns the route it arrived on, which
// is the only thing a tenant purge can later delete it by.
func TestClaimDeliveryRecordsTheTenantThatOwnsTheRoute(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		store := repository.NewWorkflowStore(db.DB)

		owner, claimed, err := store.ClaimDelivery(ctx, "drv-claim-a", "drv-claim-route", "delivery-1", "", time.Minute)
		if err != nil || !claimed || owner != "" {
			t.Fatalf("ClaimDelivery() = (%q, %v, %v), want the first claim to win with no execution yet", owner, claimed, err)
		}

		tenantID, _ := deliveryRow(t, db, "drv-claim-route", "delivery-1")
		if tenantID != "drv-claim-a" {
			t.Errorf("the claim was stamped with tenant %q, want %q", tenantID, "drv-claim-a")
		}
	})
}

// A retry is answered with the execution the first delivery queued.
func TestClaimDeliveryAnswersARetryFromTheSameTenantWithTheOriginalExecution(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		store := repository.NewWorkflowStore(db.DB)

		if _, claimed, err := store.ClaimDelivery(ctx, "drv-retry-a", "drv-retry-route", "delivery-1", "exec-1", time.Minute); err != nil || !claimed {
			t.Fatalf("first ClaimDelivery() = (%v, %v), want it to win", claimed, err)
		}
		owner, claimed, err := store.ClaimDelivery(ctx, "drv-retry-a", "drv-retry-route", "delivery-1", "", time.Minute)
		if err != nil || claimed || owner != "exec-1" {
			t.Errorf("second ClaimDelivery() = (%q, %v, %v), want the original execution and a lost claim", owner, claimed, err)
		}
	})
}

// A delivery is never attributed to nobody. An empty tenant is exactly the row a
// purge could never reach, and the schema keeps an empty-string DEFAULT on both
// dialects, so this refusal is the guard.
func TestClaimDeliveryRefusesAnEmptyTenant(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		store := repository.NewWorkflowStore(db.DB)

		if _, _, err := store.ClaimDelivery(ctx, "", "drv-empty-route", "delivery-1", "", time.Minute); err == nil {
			t.Error("ClaimDelivery(empty tenant) = nil, want an error")
		}
		var rows int64
		if err := db.Raw(`SELECT COUNT(*) FROM webhook_deliveries WHERE route = ?`, "drv-empty-route").Scan(&rows).Error; err != nil {
			t.Fatalf("count deliveries: %v", err)
		}
		if rows != 0 {
			t.Errorf("a refused claim left %d rows behind", rows)
		}

		// With no delivery id there is nothing to dedupe on, so the claim is a
		// no-op that never looks at the tenant. The webhook handler already
		// skips the call in that case; this pins the order the check runs in.
		owner, claimed, err := store.ClaimDelivery(ctx, "", "drv-empty-route", "", "", time.Minute)
		if err != nil || !claimed || owner != "" {
			t.Errorf("ClaimDelivery(no delivery id) = (%q, %v, %v), want the no-op that always wins", owner, claimed, err)
		}
	})
}

// Two tenants that ever share a route label collide on the unique index. The
// loser must fail open — an error, so the handler runs the delivery anyway —
// and never be answered with the winner's execution.
func TestClaimDeliveryNeverReturnsAnotherTenantsExecution(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		store := repository.NewWorkflowStore(db.DB)

		if _, claimed, err := store.ClaimDelivery(ctx, "drv-cross-a", "drv-cross-route", "delivery-1", "exec-a", time.Minute); err != nil || !claimed {
			t.Fatalf("tenant A's ClaimDelivery() = (%v, %v), want it to win", claimed, err)
		}

		owner, claimed, err := store.ClaimDelivery(ctx, "drv-cross-b", "drv-cross-route", "delivery-1", "", time.Minute)
		if err == nil {
			t.Fatalf("tenant B's ClaimDelivery() = (%q, %v, nil), want an error: the row it conflicts with is not its own", owner, claimed)
		}
		if owner == "exec-a" {
			t.Errorf("tenant B was handed tenant A's execution %q", owner)
		}

		tenantID, executionID := deliveryRow(t, db, "drv-cross-route", "delivery-1")
		if tenantID != "drv-cross-a" || executionID != "exec-a" {
			t.Errorf("the surviving claim = (%q, %q), want tenant A's, untouched", tenantID, executionID)
		}
	})
}

// Attaching the execution to a claim is scoped by tenant as well as by route and
// delivery id, so another tenant's call cannot rewrite the claim.
func TestRecordDeliveryExecutionIsTenantScoped(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		store := repository.NewWorkflowStore(db.DB)

		if _, claimed, err := store.ClaimDelivery(ctx, "drv-record-a", "drv-record-route", "delivery-1", "", time.Minute); err != nil || !claimed {
			t.Fatalf("ClaimDelivery() = (%v, %v), want it to win", claimed, err)
		}

		if err := store.RecordDeliveryExecution(ctx, "drv-record-b", "drv-record-route", "delivery-1", "exec-b"); err != nil {
			t.Fatalf("RecordDeliveryExecution(other tenant) error = %v", err)
		}
		if _, executionID := deliveryRow(t, db, "drv-record-route", "delivery-1"); executionID != "" {
			t.Errorf("another tenant rewrote the claim's execution to %q, want it unchanged", executionID)
		}

		if err := store.RecordDeliveryExecution(ctx, "drv-record-a", "drv-record-route", "delivery-1", "exec-a"); err != nil {
			t.Fatalf("RecordDeliveryExecution(owner) error = %v", err)
		}
		if _, executionID := deliveryRow(t, db, "drv-record-route", "delivery-1"); executionID != "exec-a" {
			t.Errorf("the owner's execution = %q, want exec-a", executionID)
		}

		if err := store.RecordDeliveryExecution(ctx, "", "drv-record-route", "delivery-1", "exec-x"); err == nil {
			t.Error("RecordDeliveryExecution(empty tenant) = nil, want an error")
		}
	})
}

func deliveryCount(t *testing.T, db *database.DB, route, deliveryID string) int64 {
	t.Helper()
	var count int64
	if err := db.Raw(`SELECT COUNT(*) FROM webhook_deliveries WHERE route = ? AND delivery_id = ?`, route, deliveryID).Row().Scan(&count); err != nil {
		t.Fatalf("count the delivery %s/%s: %v", route, deliveryID, err)
	}
	return count
}

// A claim whose execution never got queued is released so the sender's retry
// runs, but only the owning tenant's claim, and never one that has since been
// given an execution.
func TestReleaseDeliveryDropsOnlyTheOwnersUnfinishedClaim(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		store := repository.NewWorkflowStore(db.DB)

		if _, claimed, err := store.ClaimDelivery(ctx, "drv-release-a", "drv-release-route", "delivery-1", "", time.Minute); err != nil || !claimed {
			t.Fatalf("ClaimDelivery() = (%v, %v), want it to win", claimed, err)
		}
		if err := store.ReleaseDelivery(ctx, "drv-release-b", "drv-release-route", "delivery-1"); err != nil {
			t.Fatalf("ReleaseDelivery(other tenant) error = %v", err)
		}
		if deliveryCount(t, db, "drv-release-route", "delivery-1") != 1 {
			t.Fatal("another tenant released the claim")
		}
		if err := store.ReleaseDelivery(ctx, "", "drv-release-route", "delivery-1"); err == nil {
			t.Error("ReleaseDelivery(empty tenant) = nil, want an error")
		}
		if err := store.ReleaseDelivery(ctx, "drv-release-a", "drv-release-route", "delivery-1"); err != nil {
			t.Fatalf("ReleaseDelivery(owner) error = %v", err)
		}
		if deliveryCount(t, db, "drv-release-route", "delivery-1") != 0 {
			t.Fatal("the owner's unfinished claim is still there")
		}
		if _, claimed, err := store.ClaimDelivery(ctx, "drv-release-a", "drv-release-route", "delivery-1", "", time.Minute); err != nil || !claimed {
			t.Errorf("ClaimDelivery() after release = (%v, %v), want the retry to win", claimed, err)
		}

		if _, claimed, err := store.ClaimDelivery(ctx, "drv-release-a", "drv-release-route", "delivery-2", "exec-2", time.Minute); err != nil || !claimed {
			t.Fatalf("ClaimDelivery(delivery-2) = (%v, %v), want it to win", claimed, err)
		}
		if err := store.ReleaseDelivery(ctx, "drv-release-a", "drv-release-route", "delivery-2"); err != nil {
			t.Fatalf("ReleaseDelivery(finished) error = %v", err)
		}
		if _, executionID := deliveryRow(t, db, "drv-release-route", "delivery-2"); executionID != "exec-2" {
			t.Errorf("a claim with an execution was released (execution now %q)", executionID)
		}
	})
}

// Expired claims are swept in batches; live ones stay, whoever owns them.
func TestPruneExpiredDeliveriesKeepsLiveClaims(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		store := repository.NewWorkflowStore(db.DB)

		for _, claim := range []struct{ tenant, id string }{
			{"drv-prune-a", "old-1"}, {"drv-prune-a", "old-2"}, {"drv-prune-b", "old-3"},
			{"drv-prune-a", "live-1"}, {"drv-prune-b", "live-2"},
		} {
			if _, claimed, err := store.ClaimDelivery(ctx, claim.tenant, "drv-prune-route", claim.id, "", time.Hour); err != nil || !claimed {
				t.Fatalf("ClaimDelivery(%s) = (%v, %v), want it to win", claim.id, claimed, err)
			}
		}
		past := time.Now().UTC().Add(-time.Minute)
		if err := db.Exec(`UPDATE webhook_deliveries SET expires_at = ? WHERE route = ? AND delivery_id LIKE ?`, past, "drv-prune-route", "old-%").Error; err != nil {
			t.Fatalf("age the claims: %v", err)
		}

		// A batch of one makes the loop take several turns.
		pruned, err := store.PruneExpiredDeliveries(ctx, time.Now(), 1)
		if err != nil {
			t.Fatalf("PruneExpiredDeliveries() error = %v", err)
		}
		if pruned < 3 {
			t.Errorf("pruned %d claims, want at least the 3 expired ones", pruned)
		}
		for _, id := range []string{"old-1", "old-2", "old-3"} {
			if deliveryCount(t, db, "drv-prune-route", id) != 0 {
				t.Errorf("the expired claim %s is still there", id)
			}
		}
		for _, id := range []string{"live-1", "live-2"} {
			if deliveryCount(t, db, "drv-prune-route", id) != 1 {
				t.Errorf("the live claim %s was pruned", id)
			}
		}
		if again, err := store.PruneExpiredDeliveries(ctx, time.Now(), 100); err != nil {
			t.Errorf("a second PruneExpiredDeliveries() error = %v", err)
		} else if deliveryCount(t, db, "drv-prune-route", "live-1") != 1 {
			t.Errorf("a second sweep (%d pruned) took a live claim", again)
		}
	})
}

// Renewing a claim points it at the newest execution and keeps it for the
// window from now, for the owning tenant only.
func TestRenewDeliveryMovesTheClaimAndItsExpiry(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		store := repository.NewWorkflowStore(db.DB)
		// The longest key a chat session claims under: a fixed prefix and a
		// SHA-256 in hex, well inside delivery_id's 128 characters.
		key := "chat-session:" + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

		if _, claimed, err := store.ClaimDelivery(ctx, "drv-renew-a", "drv-renew-route", key, "", time.Minute); err != nil || !claimed {
			t.Fatalf("ClaimDelivery() = (%v, %v), want it to win", claimed, err)
		}
		expiry := func() time.Time {
			var expires time.Time
			if err := db.Raw(`SELECT expires_at FROM webhook_deliveries WHERE route = ? AND delivery_id = ?`, "drv-renew-route", key).
				Row().Scan(&expires); err != nil {
				t.Fatalf("read the expiry: %v", err)
			}
			return expires
		}
		before := expiry()

		if err := store.RenewDelivery(ctx, "drv-renew-b", "drv-renew-route", key, "exec-b", 48*time.Hour); !errors.Is(err, repository.ErrNotFound) {
			t.Fatalf("RenewDelivery(other tenant) error = %v, want ErrNotFound: it found no row of its own", err)
		}
		if _, executionID := deliveryRow(t, db, "drv-renew-route", key); executionID != "" {
			t.Errorf("another tenant renewed the claim to %q", executionID)
		}
		if unchanged := expiry(); !unchanged.Equal(before) {
			t.Errorf("another tenant's renewal moved the expiry from %v to %v", before, unchanged)
		}
		if err := store.RenewDelivery(ctx, "drv-renew-a", "drv-renew-route", "chat-session:missing", "exec-m", time.Hour); !errors.Is(err, repository.ErrNotFound) {
			t.Errorf("RenewDelivery(missing claim) error = %v, want ErrNotFound", err)
		}
		if err := store.RenewDelivery(ctx, "drv-renew-a", "drv-renew-route", key, "exec-2", 48*time.Hour); err != nil {
			t.Fatalf("RenewDelivery(owner) error = %v", err)
		}
		if _, executionID := deliveryRow(t, db, "drv-renew-route", key); executionID != "exec-2" {
			t.Errorf("the renewed claim's execution = %q, want exec-2", executionID)
		}
		if after := expiry(); !after.After(before.Add(47 * time.Hour)) {
			t.Errorf("the renewed claim expires at %v, want about 48 hours from now (was %v)", after, before)
		}
		if err := store.RenewDelivery(ctx, "", "drv-renew-route", key, "exec-x", time.Hour); err == nil {
			t.Error("RenewDelivery(empty tenant) = nil, want an error")
		}
	})
}

// ClaimDeliveryRecord answers the claim's expiry with its execution, as it
// wrote it when it wins and as it found it when it loses; ExtendDelivery only
// ever lengthens a claim that still names its execution, for its own tenant.
func TestClaimDeliveryRecordAnswersTheExpiryAndExtendOnlyLengthens(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		store := repository.NewWorkflowStore(db.DB)
		key := "chat-session:extend"

		won, claimed, err := store.ClaimDeliveryRecord(ctx, "drv-extend-a", "drv-extend-route", key, "", time.Hour)
		if err != nil || !claimed {
			t.Fatalf("ClaimDeliveryRecord() = (%v, %v), want it to win", claimed, err)
		}
		if until := time.Until(won.ExpiresAt); until < 59*time.Minute || until > time.Hour+time.Second {
			t.Errorf("the won claim expires in %v, want an hour", until)
		}
		if err := store.RenewDelivery(ctx, "drv-extend-a", "drv-extend-route", key, "exec-1", time.Hour); err != nil {
			t.Fatalf("RenewDelivery() error = %v", err)
		}
		found, claimed, err := store.ClaimDeliveryRecord(ctx, "drv-extend-a", "drv-extend-route", key, "", time.Hour)
		if err != nil || claimed || found.ExecutionID != "exec-1" {
			t.Fatalf("ClaimDeliveryRecord(again) = (%+v, %v, %v), want the renewed claim", found, claimed, err)
		}
		if found.ExpiresAt.Before(won.ExpiresAt.Add(-time.Second)) {
			t.Errorf("the found claim expires at %v, before the first claim's %v", found.ExpiresAt, won.ExpiresAt)
		}

		later := time.Now().Add(30 * time.Hour)
		for name, call := range map[string]func() error{
			"another tenant": func() error {
				return store.ExtendDelivery(ctx, "drv-extend-b", "drv-extend-route", key, "exec-1", later)
			},
			"another execution": func() error {
				return store.ExtendDelivery(ctx, "drv-extend-a", "drv-extend-route", key, "exec-0", later)
			},
			"an earlier instant": func() error {
				return store.ExtendDelivery(ctx, "drv-extend-a", "drv-extend-route", key, "exec-1", time.Now())
			},
		} {
			if err := call(); err != nil {
				t.Fatalf("ExtendDelivery(%s) error = %v", name, err)
			}
			again, _, _ := store.ClaimDeliveryRecord(ctx, "drv-extend-a", "drv-extend-route", key, "", time.Hour)
			if again.ExpiresAt.Sub(found.ExpiresAt).Abs() > time.Second {
				t.Errorf("ExtendDelivery(%s) moved the expiry from %v to %v", name, found.ExpiresAt, again.ExpiresAt)
			}
		}
		if err := store.ExtendDelivery(ctx, "drv-extend-a", "drv-extend-route", key, "exec-1", later); err != nil {
			t.Fatalf("ExtendDelivery() error = %v", err)
		}
		extended, _, _ := store.ClaimDeliveryRecord(ctx, "drv-extend-a", "drv-extend-route", key, "", time.Hour)
		if extended.ExpiresAt.Sub(later).Abs() > time.Second {
			t.Errorf("the extended claim expires at %v, want %v", extended.ExpiresAt, later)
		}
	})
}

// Asking after a claim takes none, and an expired one or another tenant's is none.
func TestDeliveryClaimedOnlyLooks(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		store := repository.NewWorkflowStore(db.DB)
		claimed := func(tenantID, deliveryID string) bool {
			t.Helper()
			found, err := store.DeliveryClaimed(ctx, tenantID, "drv-look-route", deliveryID)
			if err != nil {
				t.Fatal(err)
			}
			return found
		}
		if claimed("drv-look-a", "d-1") || claimed("drv-look-a", "d-1") {
			t.Error("a delivery nobody claimed is claimed")
		}
		for id, window := range map[string]time.Duration{"d-1": time.Minute, "d-old": time.Nanosecond} {
			if _, first, err := store.ClaimDelivery(ctx, "drv-look-a", "drv-look-route", id, "exec-1", window); err != nil || !first {
				t.Fatalf("ClaimDelivery() = %v, %v", first, err)
			}
		}
		time.Sleep(2 * time.Millisecond)
		if !claimed("drv-look-a", "d-1") {
			t.Error("the claimed delivery is not found")
		}
		if claimed("drv-look-a", "d-old") || claimed("drv-look-b", "d-1") {
			t.Error("an expired claim, or another tenant's, is found")
		}
	})
}
