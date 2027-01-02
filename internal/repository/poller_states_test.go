package repository_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// A trigger that asks its service from within the process has its state beside its
// route, and the same readers find it.
func TestAPollersStateIsATriggersState(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: fmt.Sprintf("drv-poller-%d", time.Now().UnixNano())}
		seedCredentialRow(t, db, tenant, "cred-telegram", nodes.TelegramCredentialType)
		catalogue := node.NewRegistry()
		if err := nodes.RegisterAll(catalogue); err != nil {
			t.Fatal(err)
		}
		workflows := repository.NewWorkflowStore(db.DB).WithWebhooks(func(document workflow.Document) []repository.WebhookTrigger {
			return []repository.WebhookTrigger{{NodeID: "in", NodeType: nodes.TelegramTriggerNodeType, Method: "POST", Path: "bot", Parameters: document.Nodes[0].Parameters}}
		})
		saved, err := workflows.SaveDraft(ctx, tenant, workflow.Document{
			SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_polling_" + tenant.ID, Name: "Polling", Settings: map[string]any{}, Connections: []workflow.Connection{},
			Nodes: []workflow.Node{{
				ID: "in", Name: "In", Type: nodes.TelegramTriggerNodeType, TypeVersion: workflow.V(1),
				Parameters:  map[string]any{"path": "bot", "delivery": "polling", "updates": []any{"message"}},
				Credentials: map[string]string{nodes.TelegramCredentialType: "cred-telegram"},
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := workflows.Activate(ctx, tenant, saved.ID, catalogue); err != nil {
			t.Fatal(err)
		}
		routes, err := workflows.WebhookRoutes(ctx, tenant, saved.ID)
		if err != nil || len(routes) != 1 {
			t.Fatalf("WebhookRoutes() = %+v, %v", routes, err)
		}
		report := func(state repository.ConsumerState) {
			t.Helper()
			if err := workflows.ReportPoller(ctx, tenant.ID, routes[0].Route, state); err != nil {
				t.Fatal(err)
			}
		}
		store := repository.NewPollCursorStore(db.DB)
		none := func(when string) {
			t.Helper()
			if statuses, err := store.TriggerStatuses(ctx, tenant, saved.ID); err != nil || len(statuses) != 0 {
				t.Errorf("%s: %+v, %v, want no trigger", when, statuses, err)
			}
		}
		none("before it began")

		report(repository.ConsumerState{})
		if status, marked := triggerStatusOf(t, store, tenant, saved.ID); !status.Live || !status.Consumes || status.NodeID != "in" ||
			status.NodeType != nodes.TelegramTriggerNodeType || status.Problem != "" || status.ConnectedAt != nil || marked {
			t.Errorf("just begun: %+v, marked %v", status, marked)
		}
		report(repository.ConsumerState{Problem: triggerproblem.LoginRefused})
		failed, marked := triggerStatusOf(t, store, tenant, saved.ID)
		if failed.Problem != triggerproblem.LoginRefused || failed.ProblemSince == nil || !marked {
			t.Fatalf("refused: %+v, marked %v", failed, marked)
		}
		time.Sleep(5 * time.Millisecond)
		report(repository.ConsumerState{Problem: triggerproblem.LoginRefused})
		if again, _ := triggerStatusOf(t, store, tenant, saved.ID); !again.ProblemSince.Equal(*failed.ProblemSince) {
			t.Errorf("the same problem again began at %v, want %v", again.ProblemSince, failed.ProblemSince)
		}
		report(repository.ConsumerState{Connected: true})
		if status, marked := triggerStatusOf(t, store, tenant, saved.ID); status.Problem != "" || status.ConnectedAt == nil || !status.ConnectedAt.After(*failed.ProblemSince) || marked {
			t.Errorf("connected: %+v, marked %v", status, marked)
		}
		if statuses, err := store.TriggerStatuses(ctx, repository.TenantScope{ID: "drv-somebody-else"}, saved.ID); err != nil || len(statuses) != 0 {
			t.Errorf("another workspace reads %+v, %v", statuses, err)
		}

		if err := workflows.ForgetPoller(ctx, tenant.ID, routes[0].Route); err != nil {
			t.Fatal(err)
		}
		none("after it ended")
		report(repository.ConsumerState{Problem: triggerproblem.InUse})
		if _, err := workflows.Deactivate(ctx, tenant, saved.ID); err != nil {
			t.Fatal(err)
		}
		none("after the workflow was turned off")
	})
}
