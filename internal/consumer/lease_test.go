package consumer_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"reflect"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/consumer"
	"github.com/kilaslab/kilas-flow/internal/consumer/consumertest"
	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/tenantpurge"
)

// endlessBroker always has another message.
type endlessBroker struct {
	sent atomic.Int64
	// failed counts the messages that could not be stored, and consuming the
	// subscriptions that stand.
	failed, consuming atomic.Int64
}

func (broker *endlessBroker) Consume(ctx context.Context, claim consumer.Claim, deliver consumer.Deliver) error {
	broker.consuming.Add(1)
	defer broker.consuming.Add(-1)
	claim.Connected()
	for ctx.Err() == nil {
		number := strconv.FormatInt(broker.sent.Add(1), 10)
		if err := deliver(ctx, consumer.Message{Key: number, JSON: map[string]any{"content": number}}); err != nil {
			broker.failed.Add(1)
			return err
		}
	}
	return nil
}

type noDatastores struct{}

func (noDatastores) PurgeTenant(context.Context, string) (datastore.PurgeResult, error) {
	return datastore.PurgeResult{}, nil
}

// A tenant is deleted while its triggers have more messages than they can
// store. Each step of the purge has its own transaction, so a run stored after
// the runs were deleted kept the definitions from being deleted.
func TestATenantIsPurgedWhileItsTriggersAreBusy(t *testing.T) {
	consumertest.EachDriver(t, func(t *testing.T, fixture *consumertest.Fixture) {
		quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
		purge, err := tenantpurge.New(tenantpurge.Deps{
			Runs: fixture.Executions, Rows: repository.NewTenantPurger(fixture.DB.DB), Datastores: noDatastores{}, Logger: quiet,
		})
		if err != nil {
			t.Fatal(err)
		}
		broker := &endlessBroker{}
		fixture.Start(map[string]consumer.Handler{consumedType: broker})
		for round := range 5 {
			tenant := repository.TenantScope{ID: "leaving-" + strconv.Itoa(round)}
			credential := fixture.Credential(tenant, rabbitCredential("a")).ID
			for number := range 4 {
				fixture.Publish(tenant, "", trigger("in", "q"+strconv.Itoa(number), credential))
			}
			fixture.WaitFor("some runs", func() bool { return fixture.Count(tenant) > 20 })
			if _, err := purge.Purge(context.Background(), tenant.ID); err != nil {
				t.Errorf("Purge() error = %v", err)
			}
			fixture.WaitFor("what was on its way to end", func() bool { return broker.consuming.Load() == 0 })
			time.Sleep(200 * time.Millisecond)
			for _, table := range []string{"executions", "webhook_deliveries", "poll_cursors", "workflow_versions", "workflows"} {
				var left int64
				if err := fixture.DB.DB.Table(table).Where("tenant_id = ?", tenant.ID).Count(&left).Error; err != nil || left != 0 {
					t.Errorf("round %d: %d rows of %s were left behind (%v)", round, left, table, err)
				}
			}
		}
	})
}

// stallingQueue is a process that stands still at one place, for longer than
// its lease, while it has a message in hand.
type stallingQueue struct {
	consumer.Queue
	where   string
	armed   atomic.Bool
	stalled chan struct{}
	resume  chan struct{}
}

func (queue *stallingQueue) stall(where string) {
	if where == queue.where && queue.armed.Swap(false) {
		close(queue.stalled)
		<-queue.resume
	}
}

func (queue *stallingQueue) AdmitWebhook(ctx context.Context, tenantID string) error {
	queue.stall("waiting for room")
	return queue.Queue.AdmitWebhook(ctx, tenantID)
}

func (queue *stallingQueue) QueueConsumed(_ context.Context, tenant repository.TenantScope, claim repository.QueuedClaim, executionID, workflowID, versionID, triggerNodeID string, payload json.RawMessage) (execution.Record, error) {
	queue.stall("storing")
	// A process that stood still finds its own clock where it left it, so
	// the time it had for storing is not over.
	return queue.Queue.QueueConsumed(context.Background(), tenant, claim, executionID, workflowID, versionID, triggerNodeID, payload)
}

// A process stands still past its lease with a message in hand. Its connection
// is gone meanwhile, so the broker hands the message to the process that took
// over, and the first one must not store it when it goes on.
func TestAProcessThatStoodStillStoresNothingOfAnothersTrigger(t *testing.T) {
	// A message without a name, too, which nothing else would stop.
	for where, key := range map[string]string{"waiting for room": "1", "storing": ""} {
		t.Run(where, func(t *testing.T) {
			consumertest.EachDriver(t, func(t *testing.T, fixture *consumertest.Fixture) {
				left, right := newMemoryBroker(), newMemoryBroker()
				queue := &stallingQueue{Queue: fixture.Engine, where: where, stalled: make(chan struct{}), resume: make(chan struct{})}
				store := &unreliableStore{ConsumerStore: repository.NewPollCursorStore(fixture.DB.DB)}
				fixture.Publish(fixture.Tenant, "", trigger("in", "orders", fixture.Credential(fixture.Tenant, rabbitCredential("a")).ID))
				first := fixture.Start(left.handlers(), func(options *consumer.Options) {
					options.Queue, options.Store, options.AskQueueEvery = queue, store, time.Nanosecond
				})
				fixture.WaitFor("the first process to consume", func() bool { return left.consumers("orders") == 1 })
				// The first message of a connection does not wait for room.
				left.publish("orders", consumer.Message{Key: "0", JSON: map[string]any{"content": "zero"}})
				fixture.WaitFor("a first run", func() bool { return len(left.acknowledged()) == 1 })
				queue.armed.Store(true)
				left.publish("orders", consumer.Message{Key: key, JSON: map[string]any{"content": "one"}})
				<-queue.stalled
				store.cut.Store(true)

				fixture.Start(right.handlers())
				fixture.WaitFor("the second process to take over", func() bool { return right.consumers("orders") == 1 })
				right.publish("orders", consumer.Message{Key: key, Repeat: true, JSON: map[string]any{"content": "one"}})
				fixture.WaitFor("its run", func() bool { return len(right.acknowledged()) == 1 })

				close(queue.resume)
				first.Close()
				if got := fixture.Contents(fixture.Tenant); !reflect.DeepEqual(got, []string{"zero", "one"}) || len(left.acknowledged()) != 1 {
					t.Errorf("runs = %v, and the process that stood still acknowledged %v; want each once, and only the first", got, left.acknowledged())
				}
			})
		})
	}
}
