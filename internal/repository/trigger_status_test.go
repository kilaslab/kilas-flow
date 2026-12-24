package repository_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// triggerStatusOf reads the one trigger of a workflow, and whether the list marks it.
func triggerStatusOf(t *testing.T, store *repository.GORMPollCursorStore, tenant repository.TenantScope, workflowID string) (repository.TriggerStatus, bool) {
	t.Helper()
	statuses, err := store.TriggerStatuses(context.Background(), tenant, workflowID)
	if err != nil || len(statuses) != 1 {
		t.Fatalf("TriggerStatuses() = %+v, %v, want one trigger", statuses, err)
	}
	failing, err := store.FailingTriggers(context.Background(), tenant, []string{workflowID, "wf_other"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	return statuses[0], failing[workflowID] == 1
}

func TestAConsumersStateBelongsToItsLease(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-consumer-state"}
		active := consuming(t, db, tenant)
		store := repository.NewPollCursorStore(db.DB)

		if status, marked := triggerStatusOf(t, store, tenant, active.ID); !status.Consumes || status.Live || status.Place != 1 || status.NodeID != "in" || marked {
			t.Errorf("before anybody consumes: %+v, marked %v", status, marked)
		}
		rows, _, err := store.ClaimConsumers(ctx, "first", time.Minute, anyTrigger, 10, 10)
		if err != nil || len(rows) != 1 {
			t.Fatalf("ClaimConsumers() = %v, %v", rows, err)
		}
		report := func(owner string, state repository.ConsumerState) {
			t.Helper()
			if err := store.ReportConsumer(ctx, owner, rows[0].ID, state); err != nil {
				t.Fatalf("ReportConsumer(%s, %+v) error = %v", owner, state, err)
			}
		}
		report("first", repository.ConsumerState{})
		if status, marked := triggerStatusOf(t, store, tenant, active.ID); !status.Live || status.Problem != "" || status.ConnectedAt != nil || marked {
			t.Errorf("just begun: %+v, marked %v", status, marked)
		}

		report("first", repository.ConsumerState{Problem: triggerproblem.LoginRefused})
		failed, marked := triggerStatusOf(t, store, tenant, active.ID)
		if failed.Problem != triggerproblem.LoginRefused || failed.ProblemSince == nil || failed.ConnectedAt != nil || !marked {
			t.Fatalf("refused: %+v, marked %v", failed, marked)
		}
		time.Sleep(5 * time.Millisecond)
		report("first", repository.ConsumerState{Problem: triggerproblem.LoginRefused})
		if again, _ := triggerStatusOf(t, store, tenant, active.ID); again.ProblemSince == nil || !again.ProblemSince.Equal(*failed.ProblemSince) {
			t.Errorf("the same problem again began at %v, want %v", again.ProblemSince, failed.ProblemSince)
		}
		report("first", repository.ConsumerState{Problem: triggerproblem.Unreachable})
		if other, _ := triggerStatusOf(t, store, tenant, active.ID); other.Problem != triggerproblem.Unreachable || !other.ProblemSince.After(*failed.ProblemSince) {
			t.Errorf("another problem: %+v, want it to begin later than %v", other, failed.ProblemSince)
		}

		// A topic that is read while one of its partitions is offline.
		report("first", repository.ConsumerState{Connected: true})
		connected, marked := triggerStatusOf(t, store, tenant, active.ID)
		if connected.Problem != "" || connected.ProblemSince != nil || connected.ConnectedAt == nil || marked {
			t.Fatalf("connected: %+v, marked %v", connected, marked)
		}
		time.Sleep(5 * time.Millisecond)
		report("first", repository.ConsumerState{Connected: true, Problem: triggerproblem.PartitionOffline})
		if partly, marked := triggerStatusOf(t, store, tenant, active.ID); partly.Problem != triggerproblem.PartitionOffline || partly.ConnectedAt == nil || !partly.ConnectedAt.Equal(*connected.ConnectedAt) || marked {
			t.Errorf("connected in part: %+v, marked %v, want the time it connected kept and no mark", partly, marked)
		}

		if err := store.ReportConsumer(ctx, "second", rows[0].ID, repository.ConsumerState{}); !errors.Is(err, repository.ErrLeaseLost) {
			t.Errorf("a report from another process: error = %v, want ErrLeaseLost", err)
		}

		// Renewing is not a change of state. Giving the lease back is, and so is
		// taking over one that ran out: what the row says is then about nobody.
		if _, err := store.RenewConsumers(ctx, "first", time.Minute); err != nil {
			t.Fatal(err)
		}
		if renewed, _ := triggerStatusOf(t, store, tenant, active.ID); renewed.Problem != triggerproblem.PartitionOffline || !renewed.Live {
			t.Errorf("after a renewal: %+v, want the state kept", renewed)
		}
		if err := store.ReleaseConsumers(ctx, "first", []string{rows[0].ID}); err != nil {
			t.Fatal(err)
		}
		if released, marked := triggerStatusOf(t, store, tenant, active.ID); released.Live || released.Problem != "" || released.ConnectedAt != nil || marked {
			t.Errorf("released: %+v, marked %v", released, marked)
		}
		if rows, _, err = store.ClaimConsumers(ctx, "second", time.Millisecond, anyTrigger, 10, 10); err != nil || len(rows) != 1 {
			t.Fatalf("ClaimConsumers() = %v, %v", rows, err)
		}
		report("second", repository.ConsumerState{Problem: triggerproblem.TLS})
		time.Sleep(20 * time.Millisecond)
		if dead, marked := triggerStatusOf(t, store, tenant, active.ID); dead.Live || marked {
			t.Errorf("after its process died: %+v, marked %v", dead, marked)
		}
		if rows, _, err = store.ClaimConsumers(ctx, "third", time.Minute, anyTrigger, 10, 10); err != nil || len(rows) != 1 {
			t.Fatalf("ClaimConsumers() = %v, %v", rows, err)
		}
		if taken, marked := triggerStatusOf(t, store, tenant, active.ID); !taken.Live || taken.Problem != "" || marked {
			t.Errorf("taken over: %+v, marked %v", taken, marked)
		}

		// Over what the workspace may have, one that no server holds gets none.
		if failing, err := store.FailingTriggers(ctx, tenant, []string{active.ID}, 0); err != nil || len(failing) != 0 {
			t.Errorf("held and well: FailingTriggers() = %v, %v, want none", failing, err)
		}
		second := consumingAs(t, db, tenant, "wf_consuming_second")
		if failing, err := store.FailingTriggers(ctx, tenant, []string{active.ID, second.ID}, 1); err != nil || len(failing) != 1 || failing[second.ID] != 1 {
			t.Errorf("one over the limit: FailingTriggers() = %v, %v, want the second", failing, err)
		}
		if failing, err := store.FailingTriggers(ctx, tenant, []string{active.ID, second.ID}, 2); err != nil || len(failing) != 0 {
			t.Errorf("room for both: FailingTriggers() = %v, %v, want none", failing, err)
		}

		if others, err := store.TriggerStatuses(ctx, repository.TenantScope{ID: "drv-somebody-else"}, active.ID); err != nil || len(others) != 0 {
			t.Errorf("another workspace reads %+v, %v, want nothing", others, err)
		}
	})
}

func TestAFailedPollSaysWhyUntilOneSucceeds(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-poll-state"}
		seedCredentialRow(t, db, tenant, "cred-gmail", nodes.GmailCredentialType)
		catalogue := node.NewRegistry()
		if err := nodes.RegisterAll(catalogue); err != nil {
			t.Fatal(err)
		}
		workflows := repository.NewWorkflowStore(db.DB).WithPolls(nodes.ExtractPolls)
		saved, err := workflows.SaveDraft(ctx, tenant, workflow.Document{
			SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_poll_state", Name: "Mail", Settings: map[string]any{}, Connections: []workflow.Connection{},
			Nodes: []workflow.Node{{
				ID: "gmail", Name: "Gmail Trigger", Type: nodes.GmailTriggerNodeType, TypeVersion: workflow.V(1),
				Credentials: map[string]string{nodes.GmailCredentialType: "cred-gmail"},
				Parameters:  map[string]any{"pollTimes": map[string]any{"item": []any{map[string]any{"mode": "everyDay", "hour": 9.0}}}},
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		publish := func() {
			t.Helper()
			if _, err := workflows.Activate(ctx, tenant, saved.ID, catalogue); err != nil {
				t.Fatal(err)
			}
		}
		store := repository.NewPollCursorStore(db.DB)
		claim := func() repository.DuePoll {
			t.Helper()
			due, err := store.ClaimDue(ctx, time.Now().Add(time.Second), "worker", time.Minute)
			if err != nil || len(due) != 1 {
				t.Fatalf("ClaimDue() = %+v, %v, want the poll", due, err)
			}
			return due[0]
		}
		publish()
		later := time.Now().Add(4 * time.Hour).UTC()

		if err := store.Complete(ctx, claim(), `{"historyId":"1"}`, time.Now(), "worker"); err != nil {
			t.Fatal(err)
		}
		if fine, marked := triggerStatusOf(t, store, tenant, saved.ID); fine.Consumes || fine.Problem != "" || fine.LastPollAt == nil || fine.NextPollAt == nil || marked {
			t.Errorf("polled: %+v, marked %v", fine, marked)
		}
		if err := store.Postpone(ctx, claim(), later, "worker", triggerproblem.LoginRefused); err != nil {
			t.Fatal(err)
		}
		if failed, marked := triggerStatusOf(t, store, tenant, saved.ID); failed.Problem != triggerproblem.LoginRefused || failed.ProblemSince == nil || failed.LastPollAt == nil || !marked {
			t.Errorf("refused: %+v, marked %v", failed, marked)
		}

		// Its next try is hours away. A credential a person changed makes it due, one
		// of another workspace does not, nor does one whose token was renewed.
		waits := func(when string) {
			t.Helper()
			if due, err := store.ClaimDue(ctx, time.Now(), "worker", time.Minute); err != nil || len(due) != 0 {
				t.Fatalf("%s: ClaimDue() = %+v, %v, want nothing due", when, due, err)
			}
		}
		changed := func(scope repository.TenantScope) {
			t.Helper()
			if err := store.RetryRepaired(ctx, scope); err != nil {
				t.Fatal(err)
			}
		}
		if err := db.Exec("UPDATE credentials SET updated_at = ? WHERE id = ?", time.Now().UTC(), "cred-gmail").Error; err != nil {
			t.Fatal(err)
		}
		waits("a token was renewed")
		changed(repository.TenantScope{ID: "drv-poll-state-other"})
		waits("another workspace's credential changed")
		changed(tenant)

		// The poll that is running read the old credential: it goes again at once
		// when it fails, and only once.
		running := claim()
		changed(tenant)
		if err := store.Postpone(ctx, running, later, "worker", triggerproblem.LoginRefused); err != nil {
			t.Fatal(err)
		}
		if err := store.Postpone(ctx, claim(), later, "worker", triggerproblem.LoginRefused); err != nil {
			t.Fatal(err)
		}
		waits("the new credential was refused too")

		changed(tenant)
		running = claim()
		changed(tenant)
		if err := store.Postpone(ctx, running, later, "worker", triggerproblem.RateLimited); err != nil {
			t.Fatal(err)
		}
		waits("the service asks to be called less often")
		changed(tenant)
		waits("it still does")

		// Publishing the repaired workflow does not wait for its next try either.
		publish()
		if err := store.Complete(ctx, claim(), `{"historyId":"2"}`, later, "worker"); err != nil {
			t.Fatal(err)
		}
		if repaired, marked := triggerStatusOf(t, store, tenant, saved.ID); repaired.Problem != "" || repaired.ProblemSince != nil || marked {
			t.Errorf("repaired: %+v, marked %v", repaired, marked)
		}

		if _, err := workflows.Deactivate(ctx, tenant, saved.ID); err != nil {
			t.Fatal(err)
		}
		if statuses, err := store.TriggerStatuses(ctx, tenant, saved.ID); err != nil || len(statuses) != 0 {
			t.Errorf("inactive: %+v, %v, want nothing", statuses, err)
		}
	})
}
