package repository_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// consuming publishes a workflow with one trigger that consumes.
func consuming(t *testing.T, db *database.DB, tenant repository.TenantScope) workflow.StoredWorkflow {
	t.Helper()
	seedCredentialRow(t, db, tenant, "cred-rabbit", nodes.RabbitMQCredentialType)
	return consumingAs(t, db, tenant, "wf_consuming")
}

// consumingAs is consuming for one more workflow with the same credential.
func consumingAs(t *testing.T, db *database.DB, tenant repository.TenantScope, id string) workflow.StoredWorkflow {
	t.Helper()
	catalogue := node.NewRegistry()
	if err := nodes.RegisterAll(catalogue); err != nil {
		t.Fatal(err)
	}
	workflows := repository.NewWorkflowStore(db.DB).WithPolls(nodes.ExtractPolls)
	saved, err := workflows.SaveDraft(context.Background(), tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: id, Name: "Consuming", Settings: map[string]any{}, Connections: []workflow.Connection{},
		Nodes: []workflow.Node{{
			ID: "in", Name: "In", Type: nodes.RabbitMQTriggerNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{"queue": "orders"}, Credentials: map[string]string{nodes.RabbitMQCredentialType: "cred-rabbit"},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	active, err := workflows.Activate(context.Background(), tenant, saved.ID, catalogue)
	if err != nil {
		t.Fatal(err)
	}
	return active
}

func anyTrigger(string, string) bool { return true }

func TestAConsumedMessageIsStoredOnlyUnderItsLease(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-consumed"}
		active := consuming(t, db, tenant)
		consumers, executions := repository.NewPollCursorStore(db.DB), repository.NewExecutionStore(db.DB)
		rows, _, err := consumers.ClaimConsumers(ctx, "first", time.Minute, anyTrigger, 10, 10)
		if err != nil || len(rows) != 1 {
			t.Fatalf("ClaimConsumers() = %v, %v", rows, err)
		}
		row := rows[0]
		store := func(owner, message string, repeat bool, window time.Duration) error {
			id, _ := workflow.NewID("exec")
			claim := repository.QueuedClaim{Lease: repository.ConsumerLease{TriggerID: row.ID, Owner: owner}, Repeat: repeat, Window: window}
			if message != "" {
				claim.Route, claim.DeliveryID = row.ID, message
			}
			_, err := executions.QueueClaimed(ctx, tenant, claim, id, active.ID, active.ActiveVersion.ID, execution.TriggerQueue, "in", json.RawMessage(`{}`))
			return err
		}
		for _, step := range []struct {
			name, owner, message string
			repeat               bool
			window               time.Duration
			want                 error
		}{
			{"a new message", "first", "1", false, time.Hour, nil},
			{"the same one again", "first", "1", true, time.Hour, repository.ErrAlreadyQueued},
			{"another one of the same name", "first", "1", false, time.Hour, nil},
			{"one handed out before and never stored", "first", "2", true, time.Nanosecond, nil},
			{"one that was forgotten", "first", "2", true, time.Hour, nil},
			{"one without a name", "first", "", true, time.Hour, nil},
			{"another process's", "second", "3", false, time.Hour, repository.ErrLeaseLost},
			{"one that was refused before", "first", "3", true, time.Hour, nil},
		} {
			if err := store(step.owner, step.message, step.repeat, step.window); !errors.Is(err, step.want) {
				t.Errorf("%s: error = %v, want %v", step.name, err, step.want)
			}
		}
		if queued, err := executions.QueuedFor(ctx, tenant); err != nil || queued != 6 {
			t.Errorf("%d runs (%v), want 6", queued, err)
		}
		if _, err := repository.NewTenantPurger(db.DB).PurgeTriggers(ctx, tenant); err != nil {
			t.Fatal(err)
		}
		if err := store("first", "4", false, time.Hour); !errors.Is(err, repository.ErrLeaseLost) {
			t.Errorf("after a purge: error = %v, want ErrLeaseLost", err)
		}
		var claims int64
		if err := db.DB.Table("webhook_deliveries").Count(&claims).Error; err != nil || claims != 0 {
			t.Errorf("%d claims are left (%v)", claims, err)
		}
	})
}

// What storing a message holds on to must keep others from the trigger, and
// must not keep its own lease from being renewed: a busy trigger stores all the
// time. SQLite runs one transaction after the other.
func TestAMessageBeingStoredKeepsItsTrigger(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		if db.DB.Name() != "postgres" {
			t.Skip("SQLite has one transaction at a time")
		}
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-holding"}
		active := consuming(t, db, tenant)
		consumers, executions := repository.NewPollCursorStore(db.DB), repository.NewExecutionStore(db.DB)
		rows, _, err := consumers.ClaimConsumers(ctx, "first", time.Nanosecond, anyTrigger, 10, 10)
		if err != nil || len(rows) != 1 {
			t.Fatalf("ClaimConsumers() = %v, %v", rows, err)
		}

		// The run waits for its message's claim, which this transaction has.
		storing, stored := make(chan struct{}), make(chan error, 1)
		purged := make(chan error, 1)
		err = db.DB.Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec("INSERT INTO webhook_deliveries (tenant_id, route, delivery_id, execution_id, expires_at, created_at) VALUES (?, ?, 'm', 'x', now(), now())",
				tenant.ID, rows[0].ID).Error; err != nil {
				return err
			}
			go func() {
				close(storing)
				claim := repository.QueuedClaim{Route: rows[0].ID, DeliveryID: "m", Window: time.Hour, Repeat: true,
					Lease: repository.ConsumerLease{TriggerID: rows[0].ID, Owner: "first"}}
				_, err := executions.QueueClaimed(ctx, tenant, claim, "exec_held", active.ID, active.ActiveVersion.ID, execution.TriggerQueue, "in", json.RawMessage(`{}`))
				stored <- err
			}()
			<-storing
			deadline := time.Now().Add(30 * time.Second)
			for {
				var waiting int64
				if err := db.DB.Raw("SELECT COUNT(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'").Scan(&waiting).Error; err != nil {
					return err
				}
				if waiting > 0 {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the run does not wait")
				}
				time.Sleep(10 * time.Millisecond)
			}
			if taken, _, err := consumers.ClaimConsumers(ctx, "second", time.Minute, anyTrigger, 10, 10); err != nil || len(taken) != 0 {
				t.Errorf("another process took %v (%v) while a message was being stored", taken, err)
			}
			if renewed, err := consumers.RenewConsumers(ctx, "first", time.Minute); err != nil || len(renewed) != 1 || !renewed[0].Renewed {
				t.Errorf("RenewConsumers() = %+v (%v), want the lease renewed", renewed, err)
			}
			go func() {
				_, err := repository.NewTenantPurger(db.DB).PurgeTriggers(ctx, tenant)
				purged <- err
			}()
			select {
			case err := <-purged:
				t.Errorf("the trigger was purged (%v) while a message was being stored", err)
			case <-time.After(300 * time.Millisecond):
			}
			return errors.New("give the claim back")
		})
		if err == nil {
			t.Fatal("the transaction was not rolled back")
		}
		if err := <-stored; err != nil {
			t.Errorf("QueueClaimed() error = %v", err)
		}
		if err := <-purged; err != nil {
			t.Errorf("PurgeTriggers() error = %v", err)
		}
	})
}
