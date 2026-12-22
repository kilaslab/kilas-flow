package repository_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// A run and the claim of the delivery it answers are written together: a claim
// still marked pending is the proof that its delivery never ran.
func TestQueueClaimedSettlesTheClaimWithTheRun(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-queue-claimed"}
		stored := draftWorkflowFixture(t, db, tenant, "wf_queue_claimed")
		workflows, runs := repository.NewWorkflowStore(db.DB), repository.NewExecutionStore(db.DB)
		if _, err := workflows.Activate(ctx, tenant, stored.ID, historyCatalog()); err != nil {
			t.Fatalf("Activate() error = %v", err)
		}
		queue := func(claim repository.QueuedClaim, executionID string) error {
			_, err := runs.QueueClaimed(ctx, tenant, claim, executionID, stored.ID, stored.LatestVersion.ID,
				execution.TriggerManual, "manual", json.RawMessage(`{}`))
			return err
		}
		webhook := func(executionID string) string {
			t.Helper()
			owner, _, err := workflows.ClaimDelivery(ctx, tenant.ID, "claimed-route", "d-1", executionID, time.Minute)
			if err != nil {
				t.Fatalf("ClaimDelivery() error = %v", err)
			}
			return owner
		}
		event := func(executionID string) string {
			t.Helper()
			owner, _, err := workflows.ClaimEventDelivery(ctx, tenant.ID, "evt-1", stored.ID, executionID, time.Minute)
			if err != nil {
				t.Fatalf("ClaimEventDelivery() error = %v", err)
			}
			return owner
		}
		webhook(repository.PendingDelivery("exec_claimed"))
		event(repository.PendingDelivery("exec_event"))

		delivery := repository.QueuedClaim{Route: "claimed-route", DeliveryID: "d-1", Window: time.Hour}
		if err := queue(repository.QueuedClaim{}, "exec_other"); err != nil {
			t.Fatalf("QueueClaimed(no claim) error = %v", err)
		}
		if err := queue(delivery, "exec_other"); err == nil {
			t.Fatal("QueueClaimed() stored a second run under an ID that is taken")
		}
		if err := queue(delivery, "exec_unrelated"); !errors.Is(err, repository.ErrClaimLost) {
			t.Fatalf("QueueClaimed(a claim that names another run) error = %v, want ErrClaimLost", err)
		}
		if _, err := runs.Get(ctx, tenant, "exec_unrelated"); !errors.Is(err, repository.ErrNotFound) {
			t.Errorf("Get(the run whose claim was lost) error = %v, want none stored", err)
		}
		if owner := webhook(""); owner != repository.PendingDelivery("exec_claimed") {
			t.Fatalf("the claim names %q before its run was queued", owner)
		}
		if err := queue(delivery, "exec_claimed"); err != nil {
			t.Fatalf("QueueClaimed(delivery) error = %v", err)
		}
		if owner := webhook(""); owner != "exec_claimed" {
			t.Errorf("the delivery's claim names %q, want exec_claimed", owner)
		}
		if owner := event(""); owner != repository.PendingDelivery("exec_event") {
			t.Errorf("the event's claim names %q, want it left alone", owner)
		}
		if err := queue(repository.QueuedClaim{EventID: "evt-1", Window: time.Hour}, "exec_event"); err != nil {
			t.Fatalf("QueueClaimed(event) error = %v", err)
		}
		if owner := event(""); owner != "exec_event" {
			t.Errorf("the event's claim names %q, want exec_event", owner)
		}
	})
}
