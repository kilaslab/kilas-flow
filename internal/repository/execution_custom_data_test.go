package repository_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

func customDataCount(t *testing.T, db *database.DB, executionID string) int64 {
	t.Helper()
	var count int64
	if err := db.Table("execution_custom_data").Where("execution_id = ?", executionID).Count(&count).Error; err != nil {
		t.Fatalf("count custom data: %v", err)
	}
	return count
}

func listIDs(t *testing.T, store *repository.GORMExecutionStore, tenant repository.TenantScope, matches ...repository.CustomDataMatch) []string {
	t.Helper()
	page, err := store.List(context.Background(), tenant, repository.ExecutionFilter{CustomData: matches, Limit: 50})
	if err != nil {
		t.Fatalf("List(%v) error = %v", matches, err)
	}
	ids := []string{}
	for _, record := range page.Records {
		ids = append(ids, record.ID)
	}
	return ids
}

// Saving merges into what the execution already holds, a key set again is
// overwritten, a long value is cut, a secret-looking key is redacted, and an
// eleventh key is refused without saving anything of the call.
func TestMergeCustomDataMergesWithinTheLimits(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		fixture := newRetentionFixture(t, db, "drv_custom_merge")
		queued := fixture.queue(t)
		store := fixture.executions

		merged, err := store.MergeCustomData(ctx, fixture.tenant, queued.ID, map[string]string{
			"orderId": "A-1", "note": strings.Repeat("é", 300), "apiKey": "sk-live",
		})
		if err != nil {
			t.Fatalf("MergeCustomData() error = %v", err)
		}
		if merged["orderId"] != "A-1" || len([]rune(merged["note"])) != execution.MaxCustomDataValueLength || merged["apiKey"] == "sk-live" {
			t.Errorf("merged = %v, want orderId kept, note cut to 255 and apiKey redacted", merged)
		}
		merged, err = store.MergeCustomData(ctx, fixture.tenant, queued.ID, map[string]string{"orderId": "A-2", "customer": "acme"})
		if err != nil {
			t.Fatalf("second MergeCustomData() error = %v", err)
		}
		if len(merged) != 4 || merged["orderId"] != "A-2" || merged["customer"] != "acme" {
			t.Errorf("merged = %v, want four keys with orderId overwritten", merged)
		}

		more := map[string]string{}
		for _, key := range []string{"k1", "k2", "k3", "k4", "k5", "k6", "k7"} {
			more[key] = "v"
		}
		if _, err := store.MergeCustomData(ctx, fixture.tenant, queued.ID, more); !errors.Is(err, execution.ErrCustomDataLimit) {
			t.Errorf("eleventh key error = %v, want ErrCustomDataLimit", err)
		}
		if _, err := store.MergeCustomData(ctx, fixture.tenant, queued.ID, map[string]string{"bad key": "v"}); err == nil {
			t.Error("a key with a space was saved, want a refusal")
		}
		record, err := store.Get(ctx, fixture.tenant, queued.ID)
		if err != nil {
			t.Fatalf("Get() error = %v", err)
		}
		if len(record.CustomData) != 4 {
			t.Errorf("stored custom data = %v, want the four keys and nothing from the refused calls", record.CustomData)
		}

		// Another tenant naming the execution is told it does not exist and
		// writes nothing.
		if _, err := store.MergeCustomData(ctx, repository.TenantScope{ID: "drv-custom-other"}, queued.ID, map[string]string{"x": "y"}); !errors.Is(err, repository.ErrNotFound) {
			t.Errorf("foreign merge error = %v, want ErrNotFound", err)
		}
		if got := customDataCount(t, db, queued.ID); got != 4 {
			t.Errorf("rows = %d, want 4", got)
		}
	})
}

// The history filters by custom data: a key and value, a key with any value,
// several pairs that must all match, and never another tenant's executions.
func TestListFiltersByCustomData(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		fixture := newRetentionFixture(t, db, "drv_custom_list")
		store := fixture.executions
		first, second, untagged := fixture.queue(t), fixture.queue(t), fixture.queue(t)
		if _, err := store.MergeCustomData(ctx, fixture.tenant, first.ID, map[string]string{"orderId": "A-1", "customer": "acme"}); err != nil {
			t.Fatalf("tag first: %v", err)
		}
		if _, err := store.MergeCustomData(ctx, fixture.tenant, second.ID, map[string]string{"orderId": "A-2", "customer": "acme"}); err != nil {
			t.Fatalf("tag second: %v", err)
		}

		other := newRetentionFixtureFor(t, db, "drv-custom-tenant-b", "drv_custom_list_b")
		foreign := other.queue(t)
		if _, err := other.executions.MergeCustomData(ctx, other.tenant, foreign.ID, map[string]string{"orderId": "A-1", "customer": "acme"}); err != nil {
			t.Fatalf("tag foreign: %v", err)
		}

		same := func(got []string, want ...string) bool {
			if len(got) != len(want) {
				return false
			}
			seen := map[string]bool{}
			for _, id := range got {
				seen[id] = true
			}
			for _, id := range want {
				if !seen[id] {
					return false
				}
			}
			return true
		}
		if got := listIDs(t, store, fixture.tenant, repository.CustomDataMatch{Key: "orderId", Value: "A-1"}); !same(got, first.ID) {
			t.Errorf("orderId=A-1 = %v, want only %s", got, first.ID)
		}
		if got := listIDs(t, store, fixture.tenant, repository.CustomDataMatch{Key: "customer", AnyValue: true}); !same(got, first.ID, second.ID) {
			t.Errorf("customer = %v, want both tagged runs", got)
		}
		if got := listIDs(t, store, fixture.tenant,
			repository.CustomDataMatch{Key: "customer", Value: "acme"}, repository.CustomDataMatch{Key: "orderId", Value: "A-2"}); !same(got, second.ID) {
			t.Errorf("customer=acme and orderId=A-2 = %v, want only %s", got, second.ID)
		}
		if got := listIDs(t, store, fixture.tenant, repository.CustomDataMatch{Key: "orderId", Value: "A-9"}); len(got) != 0 {
			t.Errorf("orderId=A-9 = %v, want none", got)
		}
		if got := listIDs(t, store, fixture.tenant); !same(got, first.ID, second.ID, untagged.ID) {
			t.Errorf("unfiltered = %v, want all three", got)
		}
		// A value written to look like SQL is only a value.
		if got := listIDs(t, store, fixture.tenant, repository.CustomDataMatch{Key: "orderId", Value: "' OR 1=1 --"}); len(got) != 0 {
			t.Errorf("injection-shaped value = %v, want none", got)
		}
		if got := listIDs(t, other.executions, other.tenant, repository.CustomDataMatch{Key: "orderId", Value: "A-1"}); !same(got, foreign.ID) {
			t.Errorf("tenant b's filter = %v, want only its own run", got)
		}

		page, err := store.List(ctx, fixture.tenant, repository.ExecutionFilter{
			CustomData: []repository.CustomDataMatch{{Key: "order id", Value: "x"}}, Limit: 10,
		})
		if err == nil || !repository.IsInvalidCustomDataMatch(err) {
			t.Errorf("invalid key filter = (%v, %v), want an invalid-match error", page, err)
		}

		// Read back, a listed record carries its data.
		listed, err := store.List(ctx, fixture.tenant, repository.ExecutionFilter{
			CustomData: []repository.CustomDataMatch{{Key: "orderId", Value: "A-1"}}, Limit: 10,
		})
		if err != nil || len(listed.Records) != 1 || listed.Records[0].CustomData["customer"] != "acme" {
			t.Errorf("listed = (%+v, %v), want the record with its custom data", listed.Records, err)
		}
	})
}

// Deleting, pruning or purging an execution removes its custom data with it.
func TestCustomDataGoesWithItsExecution(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		fixture := newRetentionFixture(t, db, "drv_custom_prune")
		fixture.queue(t)
		finished := fixture.finish(t, "drv-worker")
		if _, err := fixture.executions.MergeCustomData(ctx, fixture.tenant, finished.ID, map[string]string{"orderId": "A-1"}); err != nil {
			t.Fatalf("MergeCustomData() error = %v", err)
		}
		if got := customDataCount(t, db, finished.ID); got != 1 {
			t.Fatalf("rows before the prune = %d, want 1", got)
		}
		if _, err := fixture.executions.PruneExpired(ctx, repository.ExecutionRetention{MaxAge: time.Nanosecond}, nil); err != nil {
			t.Fatalf("PruneExpired() error = %v", err)
		}
		if got := customDataCount(t, db, finished.ID); got != 0 {
			t.Errorf("rows after the prune = %d, want 0", got)
		}

		fixture.queue(t)
		deleted := fixture.finish(t, "drv-worker")
		if _, err := fixture.executions.MergeCustomData(ctx, fixture.tenant, deleted.ID, map[string]string{"orderId": "A-2"}); err != nil {
			t.Fatalf("MergeCustomData() error = %v", err)
		}
		if err := fixture.executions.DeleteFinished(ctx, fixture.tenant, deleted.ID, nil); err != nil {
			t.Fatalf("DeleteFinished() error = %v", err)
		}
		if got := customDataCount(t, db, deleted.ID); got != 0 {
			t.Errorf("rows after the delete = %d, want 0", got)
		}
	})
}

// A retry is about whoever the run it repeats was about, so it starts with what
// the host said about that run. What the workflow saved on the way is its own
// to save again: carried over, it would call a run cancelled that went through.
func TestARetryStartsWithWhatTheHostSaid(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		fixture := newRetentionFixture(t, db, "drv_custom_retry")
		active, err := repository.NewWorkflowStore(db.DB).Activate(context.Background(), fixture.tenant, fixture.workflowID, driverCatalog())
		if err != nil {
			t.Fatalf("Activate() error = %v", err)
		}
		said := repository.WithStartCustomData(context.Background(), map[string]string{"customer": "Sa\x00ri", "channel": "web"})
		queued, err := fixture.executions.QueueTriggered(said, fixture.tenant, active.ID, active.ActiveVersion.ID, execution.TriggerHostEvent, "manual", nil)
		if err != nil {
			t.Fatalf("QueueTriggered() error = %v", err)
		}
		if queued.CustomData["customer"] != "Sari" || len(queued.CustomData) != 2 {
			t.Fatalf("queued with %v, want what the host said", queued.CustomData)
		}
		finished := fixture.finish(t, "drv-worker")
		if _, err := fixture.executions.MergeCustomData(context.Background(), fixture.tenant, finished.ID,
			map[string]string{"outcome": "cancelled", "channel": "webchat"}); err != nil {
			t.Fatalf("MergeCustomData() error = %v", err)
		}

		retried := finished
		for range 2 {
			if retried, err = fixture.executions.QueueRetry(context.Background(), fixture.tenant, retried, repository.RetryOptions{}, driverCatalog()); err != nil {
				t.Fatalf("QueueRetry() error = %v", err)
			}
			stored, err := fixture.executions.Get(context.Background(), fixture.tenant, retried.ID)
			if err != nil {
				t.Fatalf("Get() error = %v", err)
			}
			for name, got := range map[string]map[string]string{"answered": retried.CustomData, "stored": stored.CustomData} {
				if len(got) != 2 || got["customer"] != "Sari" || got["channel"] != "web" {
					t.Errorf("%s retry carries %v, want the customer and channel as the host said them, and not the outcome", name, got)
				}
			}
			retried = fixture.finish(t, "drv-worker")
		}
	})
}
