package consumer_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/consumer"
	"github.com/kilaslab/kilas-flow/internal/consumer/consumertest"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// memoryBroker is a broker with one queue per queue parameter. It hands out one
// message at a time and takes back what was not acknowledged.
type memoryBroker struct {
	mu        sync.Mutex
	waiting   map[string][]consumer.Message
	acked     []string
	claims    []consumer.Claim
	consuming map[string]int
	most      int
	left      int
	// refuse, when set, decides about each new subscription.
	refuse func(claim consumer.Claim) error
	// lost, when set, loses an acknowledgement.
	lost func(message consumer.Message) bool
}

func newMemoryBroker() *memoryBroker {
	return &memoryBroker{waiting: map[string][]consumer.Message{}, consuming: map[string]int{}}
}

func (broker *memoryBroker) handlers() map[string]consumer.Handler {
	return map[string]consumer.Handler{nodes.RabbitMQTriggerNodeType: broker}
}

// consumedType is the node type all triggers here have.
const consumedType = nodes.RabbitMQTriggerNodeType

func queueOf(claim consumer.Claim) string { return claim.Node.Parameters["queue"].(string) }

func (broker *memoryBroker) publish(queue string, messages ...consumer.Message) {
	broker.mu.Lock()
	defer broker.mu.Unlock()
	broker.waiting[queue] = append(broker.waiting[queue], messages...)
}

func (broker *memoryBroker) Consume(ctx context.Context, claim consumer.Claim, deliver consumer.Deliver) error {
	queue := queueOf(claim)
	broker.mu.Lock()
	broker.claims = append(broker.claims, claim)
	refuse := broker.refuse
	broker.mu.Unlock()
	if refuse != nil {
		if err := refuse(claim); err != nil {
			return err
		}
	}
	broker.mu.Lock()
	broker.consuming[queue]++
	broker.most = max(broker.most, broker.consuming[queue])
	broker.mu.Unlock()
	defer func() {
		broker.mu.Lock()
		broker.consuming[queue]--
		broker.left++
		broker.mu.Unlock()
	}()
	claim.Connected()
	for {
		broker.mu.Lock()
		if len(broker.waiting[queue]) == 0 {
			broker.mu.Unlock()
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(5 * time.Millisecond):
			}
			continue
		}
		message := broker.waiting[queue][0]
		broker.waiting[queue] = broker.waiting[queue][1:]
		lost := broker.lost
		broker.mu.Unlock()
		err := deliver(ctx, message)
		if err == nil && lost != nil && lost(message) {
			err = errors.New("the connection was lost")
		}
		broker.mu.Lock()
		if err != nil {
			message.Repeat = true
			broker.waiting[queue] = slices.Insert(broker.waiting[queue], 0, message)
			broker.mu.Unlock()
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		broker.acked = append(broker.acked, fmt.Sprint(message.JSON["content"]))
		broker.mu.Unlock()
	}
}

func (broker *memoryBroker) consumers(queue string) int {
	broker.mu.Lock()
	defer broker.mu.Unlock()
	return broker.consuming[queue]
}

func (broker *memoryBroker) allConsumers() int {
	broker.mu.Lock()
	defer broker.mu.Unlock()
	all := 0
	for _, count := range broker.consuming {
		all += count
	}
	return all
}

func (broker *memoryBroker) subscriptions() []consumer.Claim {
	broker.mu.Lock()
	defer broker.mu.Unlock()
	return slices.Clone(broker.claims)
}

func (broker *memoryBroker) acknowledged() []string {
	broker.mu.Lock()
	defer broker.mu.Unlock()
	return slices.Clone(broker.acked)
}

func trigger(id, queue, credentialID string) workflow.Node {
	return workflow.Node{
		ID: id, Name: "Trigger " + id, Type: nodes.RabbitMQTriggerNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"queue": queue}, Credentials: map[string]string{nodes.RabbitMQCredentialType: credentialID},
	}
}

func rabbitCredential(name string) credentials.Record {
	return credentials.Record{Name: name, Type: nodes.RabbitMQCredentialType,
		Fields: map[string]string{"hostname": "rabbit.example.com", "username": "app", "password": "s3cret-" + name}}
}

func numbered(from, to int) (messages []consumer.Message, contents []string) {
	for number := from; number < to; number++ {
		messages = append(messages, consumer.Message{Key: "m" + strconv.Itoa(number), JSON: map[string]any{"content": strconv.Itoa(number)}})
		contents = append(contents, strconv.Itoa(number))
	}
	return messages, contents
}

func TestEachMessageBecomesOneRunOfTheActiveVersion(t *testing.T) {
	consumertest.EachDriver(t, func(t *testing.T, fixture *consumertest.Fixture) {
		broker := newMemoryBroker()
		credential := fixture.Credential(fixture.Tenant, rabbitCredential("a"))
		active := fixture.Publish(fixture.Tenant, "", trigger("in", "orders", credential.ID))
		messages, contents := numbered(0, 20)
		broker.publish("orders", messages...)
		fixture.Start(broker.handlers())
		fixture.WaitFor("the messages to be acknowledged", func() bool { return len(broker.acknowledged()) == 20 })
		if got := fixture.Contents(fixture.Tenant); !reflect.DeepEqual(got, contents) {
			t.Errorf("runs = %v, want one per message in their order", got)
		}
		run := fixture.Runs(fixture.Tenant)[0]
		if run.Trigger != execution.TriggerQueue || run.TriggerNodeID != "in" || run.WorkflowVersionID != active.ActiveVersion.ID || run.Status != execution.StatusQueued {
			t.Errorf("run = %+v", run)
		}
		claim := broker.subscriptions()[0]
		if claim.TenantID != "acme" || claim.WorkflowID != active.ID || claim.VersionID != active.ActiveVersion.ID || claim.TriggerID == "" {
			t.Errorf("claim = %+v", claim)
		}
		resolved, err := claim.Request.Credentials.ResolveCredential(context.Background(), credential.ID)
		if err != nil || resolved.Fields["password"] != "s3cret-a" {
			t.Errorf("credential = %v, %v", resolved.Name, err)
		}
	})
}

// The connection was lost between storing a run and acknowledging its message,
// so the broker sends it again.
func TestAMessageThatComesAgainRunsOnlyIfNothingNamesIt(t *testing.T) {
	consumertest.EachDriver(t, func(t *testing.T, fixture *consumertest.Fixture) {
		broker := newMemoryBroker()
		lose := map[string]bool{"named": true, "nameless": true}
		broker.lost = func(message consumer.Message) bool {
			content := message.JSON["content"].(string)
			defer delete(lose, content)
			return lose[content]
		}
		fixture.Publish(fixture.Tenant, "", trigger("in", "orders", fixture.Credential(fixture.Tenant, rabbitCredential("a")).ID))
		broker.publish("orders",
			consumer.Message{Key: "1", JSON: map[string]any{"content": "named"}},
			consumer.Message{JSON: map[string]any{"content": "nameless"}},
			// Its publisher gives every message one key. None is a repeat.
			consumer.Message{Key: "1", JSON: map[string]any{"content": "same key"}},
			consumer.Message{Key: strings.Repeat("long", 500), JSON: map[string]any{"content": "long key"}},
			// Handed out by a consumer that never got to it.
			consumer.Message{Key: "2", Repeat: true, JSON: map[string]any{"content": "returned"}},
		)
		fixture.Start(broker.handlers())
		fixture.WaitFor("the messages to be acknowledged", func() bool { return len(broker.acknowledged()) == 5 })
		want := []string{"named", "nameless", "nameless", "same key", "long key", "returned"}
		if got := fixture.Contents(fixture.Tenant); !reflect.DeepEqual(got, want) {
			t.Errorf("runs = %v, want %v", got, want)
		}
	})
}

// failingQueue fails to store runs, before or after they were written.
type failingQueue struct {
	consumer.Queue
	mu            sync.Mutex
	before, after int
	hold          chan struct{}
	held          chan struct{}
}

func (queue *failingQueue) QueueConsumed(ctx context.Context, tenant repository.TenantScope, claim repository.QueuedClaim, executionID, workflowID, versionID, triggerNodeID string, payload json.RawMessage) (execution.Record, error) {
	queue.mu.Lock()
	before, after, hold := queue.before > 0, false, queue.hold
	if before {
		queue.before--
	} else if queue.after > 0 {
		queue.after--
		after = true
	}
	queue.mu.Unlock()
	if hold != nil {
		queue.held <- struct{}{}
		<-hold
	}
	if before {
		return execution.Record{}, errors.New("the database is gone")
	}
	record, err := queue.Queue.QueueConsumed(ctx, tenant, claim, executionID, workflowID, versionID, triggerNodeID, payload)
	if err == nil && after {
		return execution.Record{}, errors.New("the answer of the database was lost")
	}
	return record, err
}

func TestAMessageIsNotAcknowledgedWhenItsRunMayNotBeStored(t *testing.T) {
	consumertest.EachDriver(t, func(t *testing.T, fixture *consumertest.Fixture) {
		broker := newMemoryBroker()
		queue := &failingQueue{Queue: fixture.Engine, before: 1, after: 1}
		fixture.Publish(fixture.Tenant, "", trigger("in", "orders", fixture.Credential(fixture.Tenant, rabbitCredential("a")).ID))
		messages, contents := numbered(0, 3)
		broker.publish("orders", messages...)
		fixture.Start(broker.handlers(), func(options *consumer.Options) { options.Queue = queue })
		fixture.WaitFor("the messages to be acknowledged", func() bool { return len(broker.acknowledged()) == 3 })
		if got := fixture.Contents(fixture.Tenant); !reflect.DeepEqual(got, contents) {
			t.Errorf("runs = %v, want each once: one was claimed and not stored, one stored without an answer", got)
		}
		if log := fixture.Log.String(); !strings.Contains(log, "the database is gone") || !strings.Contains(log, "node=in") {
			t.Errorf("log = %s", log)
		}
	})
}

func TestTheConsumerFollowsTheWorkflow(t *testing.T) {
	consumertest.EachDriver(t, func(t *testing.T, fixture *consumertest.Fixture) {
		broker := newMemoryBroker()
		credential := fixture.Credential(fixture.Tenant, rabbitCredential("a")).ID
		first := fixture.Publish(fixture.Tenant, "wf_follow", trigger("in", "orders", credential), trigger("also", "refunds", credential))
		fixture.Start(broker.handlers())
		fixture.WaitFor("both to consume", func() bool { return broker.consumers("orders") == 1 && broker.consumers("refunds") == 1 })

		second := fixture.Publish(fixture.Tenant, "wf_follow", trigger("in", "invoices", credential))
		fixture.WaitFor("the new version to consume", func() bool {
			return broker.consumers("orders") == 0 && broker.consumers("refunds") == 0 && broker.consumers("invoices") == 1
		})
		broker.publish("invoices", consumer.Message{Key: "1", JSON: map[string]any{"content": "invoice"}})
		fixture.WaitFor("its run", func() bool { return len(broker.acknowledged()) == 1 })
		if run := fixture.Runs(fixture.Tenant)[0]; run.WorkflowVersionID != second.ActiveVersion.ID {
			t.Errorf("the run is of version %s, want the active one", run.WorkflowVersionID)
		}
		var before, after string
		for _, claim := range broker.subscriptions() {
			switch {
			case queueOf(claim) == "orders" && claim.VersionID == first.ActiveVersion.ID:
				before = claim.TriggerID
			case queueOf(claim) == "invoices":
				after = claim.TriggerID
			}
		}
		if before == "" || before != after {
			t.Errorf("trigger ID = %q, then %q: what was stored would be forgotten with a new version", before, after)
		}

		if _, err := fixture.Workflows.Deactivate(context.Background(), fixture.Tenant, "wf_follow"); err != nil {
			t.Fatal(err)
		}
		// Whoever still holds a subscription may not acknowledge it.
		broker.publish("invoices", consumer.Message{Key: "2", JSON: map[string]any{"content": "too late"}})
		fixture.WaitFor("the consumer to leave", func() bool { return broker.allConsumers() == 0 })
		time.Sleep(200 * time.Millisecond)
		if runs, acked := len(fixture.Runs(fixture.Tenant)), len(broker.acknowledged()); runs != 1 || acked != 1 || broker.allConsumers() != 0 {
			t.Errorf("after deactivating: %d runs, %d acknowledged, %d consumers", runs, acked, broker.allConsumers())
		}
	})
}

func TestAMessageForAVersionThatIsReplacedStaysWithTheBroker(t *testing.T) {
	consumertest.EachDriver(t, func(t *testing.T, fixture *consumertest.Fixture) {
		broker := newMemoryBroker()
		credential := fixture.Credential(fixture.Tenant, rabbitCredential("a")).ID
		fixture.Publish(fixture.Tenant, "wf_replace", trigger("in", "orders", credential))
		// A service that looks so rarely that the broker is quicker.
		fixture.Start(broker.handlers(), func(options *consumer.Options) { options.Interval, options.Lease = 10*time.Second, 40*time.Second })
		fixture.WaitFor("the consumer", func() bool { return broker.consumers("orders") == 1 })
		second := fixture.Publish(fixture.Tenant, "wf_replace", trigger("in", "orders", credential))
		started := time.Now()
		broker.publish("orders", consumer.Message{JSON: map[string]any{"content": "one"}})
		fixture.WaitFor("the message to be stored", func() bool { return len(broker.acknowledged()) == 1 })
		if runs := fixture.Runs(fixture.Tenant); len(runs) != 1 || runs[0].WorkflowVersionID != second.ActiveVersion.ID {
			t.Errorf("runs = %+v, want one of the new version", runs)
		}
		if took := time.Since(started); took > 9*time.Second {
			t.Errorf("the new version took over after %s, want at once and not at the next look", took)
		}
	})
}

// unreliableStore is one process's way to the database, which can be cut.
type unreliableStore struct {
	repository.ConsumerStore
	cut atomic.Bool
}

func (store *unreliableStore) RenewConsumers(ctx context.Context, owner string, lease time.Duration) ([]repository.ConsumerRow, error) {
	if store.cut.Load() {
		return nil, errors.New("no way to the database")
	}
	return store.ConsumerStore.RenewConsumers(ctx, owner, lease)
}

func (store *unreliableStore) ReleaseConsumers(ctx context.Context, owner string, ids []string) error {
	if store.cut.Load() {
		return errors.New("no way to the database")
	}
	return store.ConsumerStore.ReleaseConsumers(ctx, owner, ids)
}

// process is one process's way to the broker all of them share.
type process struct {
	*memoryBroker
	active atomic.Int64
}

func (one *process) Consume(ctx context.Context, claim consumer.Claim, deliver consumer.Deliver) error {
	one.active.Add(1)
	defer one.active.Add(-1)
	return one.memoryBroker.Consume(ctx, claim, deliver)
}

func (one *process) handlers() map[string]consumer.Handler {
	return map[string]consumer.Handler{consumedType: one}
}

// Triggers change hands while messages arrive: a second process takes what the
// first may not have, then all of it when the first is cut off from the
// database, and a third one takes over when the second stops in order.
func TestTwoProcessesNeverConsumeForOneTrigger(t *testing.T) {
	const queues = 6
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			t.Parallel()
			fixture := consumertest.New(t, driver)
			broker := newMemoryBroker()
			left, right, third := &process{memoryBroker: broker}, &process{memoryBroker: broker}, &process{memoryBroker: broker}
			credential := fixture.Credential(fixture.Tenant, rabbitCredential("a")).ID
			for number := range queues {
				fixture.Publish(fixture.Tenant, "", trigger("in", "q"+strconv.Itoa(number), credential))
			}
			stop := make(chan struct{})
			var publishing sync.WaitGroup
			published := 0
			publishing.Go(func() {
				for ; ; published++ {
					for number := range queues {
						name := fmt.Sprintf("%d/%d", number, published)
						broker.publish("q"+strconv.Itoa(number), consumer.Message{Key: name, JSON: map[string]any{"content": name}})
					}
					select {
					case <-stop:
						published++
						return
					case <-time.After(20 * time.Millisecond):
					}
				}
			})
			more := func() func() bool {
				before := len(broker.acknowledged())
				return func() bool { return len(broker.acknowledged()) > before+3*queues }
			}

			// The first one leaves 3 seconds before the second may take over,
			// which is long for a machine that is busy as well.
			lease := func(options *consumer.Options) { options.Lease = 9 * time.Second }
			store := &unreliableStore{ConsumerStore: repository.NewPollCursorStore(fixture.DB.DB)}
			first := fixture.Start(left.handlers(), lease, func(options *consumer.Options) { options.Store, options.PerProcess = store, 4 })
			fixture.WaitFor("the first process to take what it may", func() bool { return left.active.Load() == 4 })
			second := fixture.Start(right.handlers(), lease)
			fixture.WaitFor("the second process to take the rest", func() bool { return right.active.Load() == 2 })
			fixture.WaitFor("messages", more())
			if !strings.Contains(fixture.Log.String(), "execution.max_consumers") {
				t.Error("the first process did not say that it is full")
			}

			store.cut.Store(true)
			fixture.WaitFor("the second process to take over", func() bool { return right.active.Load() == queues })
			fixture.WaitFor("messages", more())
			store.cut.Store(false)
			first.Close()

			fixture.Start(third.handlers(), lease)
			second.Close()
			fixture.WaitFor("the third process to take over", func() bool { return third.active.Load() == queues })
			fixture.WaitFor("messages", more())
			close(stop)
			publishing.Wait()
			fixture.WaitFor("the last messages", func() bool { return len(broker.acknowledged()) == queues*published })

			broker.mu.Lock()
			most := broker.most
			broker.mu.Unlock()
			if most != 1 {
				t.Errorf("%d consumers had one queue at the same time", most)
			}
			next := make([]int, queues)
			for _, content := range fixture.Contents(fixture.Tenant) {
				var queue, number int
				if _, err := fmt.Sscanf(content, "%d/%d", &queue, &number); err != nil {
					t.Fatal(err)
				}
				if number != next[queue] {
					t.Fatalf("queue %d: message %d ran after %d messages, want each once and in order", queue, number, next[queue])
				}
				next[queue]++
			}
			for queue, count := range next {
				if count != published {
					t.Errorf("queue %d: %d runs for %d messages", queue, count, published)
				}
			}
		})
	}
}

// A clean stop gives the leases back, so that nobody waits for them to end.
func TestAStoppedProcessIsReplacedAtOnce(t *testing.T) {
	consumertest.EachDriver(t, func(t *testing.T, fixture *consumertest.Fixture) {
		broker := newMemoryBroker()
		fixture.Publish(fixture.Tenant, "", trigger("in", "orders", fixture.Credential(fixture.Tenant, rabbitCredential("a")).ID))
		lease := func(options *consumer.Options) { options.Lease = time.Hour }
		first := fixture.Start(broker.handlers(), lease)
		fixture.WaitFor("the first process to consume", func() bool { return broker.consumers("orders") == 1 })
		first.Close()
		fixture.Start(broker.handlers(), lease)
		fixture.WaitFor("the second process to consume", func() bool { return broker.consumers("orders") == 1 })
	})
}

func TestCloseWaitsForTheMessageThatIsBeingStored(t *testing.T) {
	consumertest.EachDriver(t, func(t *testing.T, fixture *consumertest.Fixture) {
		broker := newMemoryBroker()
		queue := &failingQueue{Queue: fixture.Engine, hold: make(chan struct{}), held: make(chan struct{}, 10)}
		fixture.Publish(fixture.Tenant, "", trigger("in", "orders", fixture.Credential(fixture.Tenant, rabbitCredential("a")).ID))
		messages, _ := numbered(0, 2)
		broker.publish("orders", messages...)
		service := fixture.Start(broker.handlers(), func(options *consumer.Options) { options.Queue = queue })
		<-queue.held
		closed := make(chan struct{})
		go func() { service.Close(); close(closed) }()
		select {
		case <-closed:
			t.Fatal("Close() returned with a message half stored")
		case <-time.After(200 * time.Millisecond):
		}
		close(queue.hold)
		<-closed
		if got := broker.acknowledged(); !reflect.DeepEqual(got, []string{"0"}) || broker.allConsumers() != 0 {
			t.Errorf("acknowledged = %v with %d consumers left, want the one that was being stored", got, broker.allConsumers())
		}
		var leased int64
		if err := fixture.DB.DB.Table("poll_cursors").Where("lease_owner <> ''").Count(&leased).Error; err != nil || leased != 0 {
			t.Errorf("%d leases were kept (%v)", leased, err)
		}
	})
}

func TestAFullQueueKeepsMessagesWithTheBroker(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			fixture := consumertest.New(t, driver, func(deps *engine.ServiceDeps) { deps.MaxQueuedPerTenant = 1 })
			broker := newMemoryBroker()
			other := repository.TenantScope{ID: "globex"}
			fixture.Publish(fixture.Tenant, "", trigger("in", "orders", fixture.Credential(fixture.Tenant, rabbitCredential("a")).ID))
			fixture.Publish(other, "", trigger("in", "others", fixture.Credential(other, rabbitCredential("b")).ID))
			asked := &countingQueue{Queue: fixture.Engine}
			fixture.Start(broker.handlers(), func(options *consumer.Options) {
				options.Queue, options.AskQueueEvery, options.QueuePatience = asked, 100*time.Millisecond, time.Second
			})
			fixture.WaitFor("both to consume", func() bool { return broker.consumers("orders") == 1 && broker.consumers("others") == 1 })
			broker.publish("orders", consumer.Message{JSON: map[string]any{"content": "one"}})
			fixture.WaitFor("the queue to be full", func() bool { return len(broker.acknowledged()) == 1 })
			time.Sleep(150 * time.Millisecond)
			broker.publish("orders", consumer.Message{JSON: map[string]any{"content": "two"}})

			// It waits on the open connection, then leaves the message to the
			// broker, and does not come back for it while the queue is full.
			fixture.WaitFor("the connection to be given up", func() bool { return broker.consumers("orders") == 0 })
			connections := len(broker.subscriptions())
			time.Sleep(1500 * time.Millisecond)
			if got := len(broker.subscriptions()); got != connections {
				t.Errorf("connected %d times more with the queue still full", got-connections)
			}
			if got := broker.acknowledged(); len(got) != 1 || len(fixture.Runs(fixture.Tenant)) != 1 {
				t.Errorf("acknowledged = %v with a full queue", got)
			}
			broker.publish("others", consumer.Message{JSON: map[string]any{"content": "elsewhere"}})
			fixture.WaitFor("the other workspace's run", func() bool { return len(fixture.Runs(other)) == 1 })

			if _, err := fixture.Engine.Cancel(context.Background(), fixture.Tenant, fixture.Runs(fixture.Tenant)[0].ID); err != nil {
				t.Fatal(err)
			}
			fixture.WaitFor("the message to be stored", func() bool { return len(fixture.Runs(fixture.Tenant)) == 2 })
			if log := fixture.Log.String(); !strings.Contains(log, "as many executions waiting") && !strings.Contains(log, execution.ErrTenantQueueFull.Error()) {
				t.Errorf("log = %s", log)
			}
		})
	}
}

// narrowQueue has room whenever nobody consumes, and none as soon as somebody
// does: other runs of the workspace are quicker to take it.
type narrowQueue struct {
	consumer.Queue
	broker *memoryBroker
}

func (queue narrowQueue) AdmitWebhook(context.Context, string) error {
	if queue.broker.allConsumers() > 0 {
		return execution.ErrTenantQueueFull
	}
	return nil
}

// A message that is handed out and given back again and again is dropped by
// some brokers, so each connection has to get one stored.
func TestEveryConnectionStoresAMessageHoweverFullTheQueueIs(t *testing.T) {
	fixture := consumertest.New(t, "sqlite")
	broker := newMemoryBroker()
	fixture.Publish(fixture.Tenant, "", trigger("in", "orders", fixture.Credential(fixture.Tenant, rabbitCredential("a")).ID))
	messages, contents := numbered(0, 5)
	broker.publish("orders", messages...)
	fixture.Start(broker.handlers(), func(options *consumer.Options) {
		options.Queue = narrowQueue{fixture.Engine, broker}
		options.AskQueueEvery, options.QueuePatience = time.Millisecond, 5*time.Millisecond
		options.Retry = consumer.Backoff{First: time.Millisecond, Most: time.Millisecond}
	})
	fixture.WaitFor("the messages to be stored", func() bool { return len(broker.acknowledged()) == len(messages) })
	if got := fixture.Contents(fixture.Tenant); !reflect.DeepEqual(got, contents) {
		t.Errorf("runs = %v, want %v", got, contents)
	}
	if got := len(broker.subscriptions()); got > len(messages)+1 {
		t.Errorf("%d connections for %d messages", got, len(messages))
	}
}

type countingQueue struct {
	consumer.Queue
	asked atomic.Int64
}

func (queue *countingQueue) AdmitWebhook(ctx context.Context, tenantID string) error {
	queue.asked.Add(1)
	return queue.Queue.AdmitWebhook(ctx, tenantID)
}

func TestTheQueueIsNotAskedForEveryMessage(t *testing.T) {
	fixture := consumertest.New(t, "sqlite")
	broker := newMemoryBroker()
	fixture.Publish(fixture.Tenant, "", trigger("in", "orders", fixture.Credential(fixture.Tenant, rabbitCredential("a")).ID))
	messages, _ := numbered(0, 100)
	broker.publish("orders", messages...)
	asked := &countingQueue{Queue: fixture.Engine}
	fixture.Start(broker.handlers(), func(options *consumer.Options) { options.Queue, options.AskQueueEvery = asked, time.Hour })
	fixture.WaitFor("the messages", func() bool { return len(broker.acknowledged()) == 100 })
	if got := asked.asked.Load(); got != 1 {
		t.Errorf("the queue was asked %d times for 100 messages, want once", got)
	}
}

func TestAPanicEndsOnlyItsOwnSubscription(t *testing.T) {
	fixture := consumertest.New(t, "sqlite")
	broker := newMemoryBroker()
	var panicked atomic.Bool
	broker.refuse = func(claim consumer.Claim) error {
		if queueOf(claim) == "bad" && !panicked.Swap(true) {
			panic("password s3cret-a")
		}
		return nil
	}
	broker.lost = func(message consumer.Message) bool {
		if message.JSON["content"] == "poison" {
			panic("password s3cret-a")
		}
		return false
	}
	credential := fixture.Credential(fixture.Tenant, rabbitCredential("a")).ID
	fixture.Publish(fixture.Tenant, "", trigger("bad", "bad", credential), trigger("good", "good", credential))
	fixture.Start(broker.handlers(), func(options *consumer.Options) {
		options.Retry = consumer.Backoff{First: 10 * time.Millisecond, Most: 20 * time.Millisecond}
	})
	fixture.WaitFor("both to consume, the one that panicked again", func() bool { return broker.consumers("bad") == 1 && broker.consumers("good") == 1 })
	good, _ := numbered(0, 50)
	for index, message := range good {
		broker.publish("good", message)
		if index%10 == 0 {
			broker.publish("bad", consumer.Message{JSON: map[string]any{"content": "poison"}})
		}
	}
	broker.publish("bad", consumer.Message{JSON: map[string]any{"content": "sound"}})
	fixture.WaitFor("the messages of both", func() bool { return len(broker.acknowledged()) == 51 })
	if claims := broker.subscriptions(); len(claims) != 2+1+5 {
		t.Errorf("%d subscriptions, want one more for each of 6 panics and none for the other trigger", len(claims))
	}
	if log := fixture.Log.String(); !strings.Contains(log, "consuming panicked") || strings.Contains(log, "s3cret") {
		t.Errorf("log = %s", log)
	}
}

// Most servers have no such trigger, and pay for the feature with one question
// to the database every five seconds.
func TestAServerWithoutSuchTriggersOnlyLooks(t *testing.T) {
	consumertest.EachDriver(t, func(t *testing.T, fixture *consumertest.Fixture) {
		credential := fixture.Credential(fixture.Tenant, rabbitCredential("a")).ID
		// One that polls, and one whose workflow is not active any more.
		fixture.Publish(fixture.Tenant, "", workflow.Node{
			ID: "rss", Name: "RSS", Type: nodes.RssFeedReadTriggerNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{"feedUrl": "https://example.com/feed"},
		})
		inactive := fixture.Publish(fixture.Tenant, "", trigger("in", "orders", credential))
		if _, err := fixture.Workflows.Deactivate(context.Background(), fixture.Tenant, inactive.ID); err != nil {
			t.Fatal(err)
		}

		var writes atomic.Int64
		count := func(*gorm.DB) { writes.Add(1) }
		callbacks := fixture.DB.DB.Callback()
		if err := errors.Join(
			callbacks.Create().Before("*").Register("test:create", count), callbacks.Update().Before("*").Register("test:update", count),
			callbacks.Delete().Before("*").Register("test:delete", count), callbacks.Raw().Before("*").Register("test:raw", count),
		); err != nil {
			t.Fatal(err)
		}
		store := &countedLooks{ConsumerStore: repository.NewPollCursorStore(fixture.DB.DB)}
		broker := newMemoryBroker()
		before := runtime.NumGoroutine()
		fixture.Start(broker.handlers(), func(options *consumer.Options) { options.Store = store })
		fixture.WaitFor("many looks", func() bool { return store.looks.Load() > 20 })
		fixture.WaitFor("one goroutine more than before", func() bool { return runtime.NumGoroutine() <= before+1 })
		if got := len(broker.subscriptions()); got != 0 || writes.Load() != 0 {
			t.Errorf("%d subscriptions and %d writes, want none", got, writes.Load())
		}
		if log := fixture.Log.String(); log != "" {
			t.Errorf("log = %s", log)
		}
	})
}

type countedLooks struct {
	repository.ConsumerStore
	looks atomic.Int64
}

func (store *countedLooks) WaitingConsumers(ctx context.Context, perTenant int) (map[string]int, error) {
	defer store.looks.Add(1)
	return store.ConsumerStore.WaitingConsumers(ctx, perTenant)
}

func TestAnEditedOrDeletedCredentialTakesEffect(t *testing.T) {
	consumertest.EachDriver(t, func(t *testing.T, fixture *consumertest.Fixture) {
		broker := newMemoryBroker()
		var mu sync.Mutex
		var passwords []string
		broker.refuse = func(claim consumer.Claim) error {
			credential, err := claim.Request.Credentials.ResolveCredential(context.Background(), claim.Node.Credentials[nodes.RabbitMQCredentialType])
			if err != nil {
				return err
			}
			mu.Lock()
			defer mu.Unlock()
			passwords = append(passwords, credential.Fields["password"])
			return nil
		}
		edited := fixture.Credential(fixture.Tenant, rabbitCredential("a"))
		untouched := fixture.Credential(fixture.Tenant, rabbitCredential("b"))
		fixture.Publish(fixture.Tenant, "", trigger("in", "orders", edited.ID))
		fixture.Publish(fixture.Tenant, "", trigger("in", "others", untouched.ID))
		fixture.Start(broker.handlers())
		fixture.WaitFor("both to consume", func() bool { return broker.allConsumers() == 2 })

		if _, err := fixture.Credentials.Update(context.Background(), fixture.Tenant, edited.ID, credentials.Record{
			Name: "a", Type: nodes.RabbitMQCredentialType, Fields: map[string]string{"password": "s3cret-new"},
		}); err != nil {
			t.Fatal(err)
		}
		fixture.WaitFor("the new password to be used", func() bool {
			mu.Lock()
			defer mu.Unlock()
			return slices.Contains(passwords, "s3cret-new")
		})
		if err := fixture.Credentials.Delete(context.Background(), fixture.Tenant, edited.ID); err != nil {
			t.Fatal(err)
		}
		fixture.WaitFor("the consumer without a credential to stop", func() bool { return broker.consumers("orders") == 0 })
		time.Sleep(200 * time.Millisecond)
		if broker.consumers("orders") != 0 || broker.consumers("others") != 1 {
			t.Errorf("consumers = %d and %d, want none and one", broker.consumers("orders"), broker.consumers("others"))
		}
		mu.Lock()
		defer mu.Unlock()
		if len(passwords) != 3 {
			t.Errorf("subscriptions = %d, want 3: the other trigger's credential did not change", len(passwords))
		}
		if strings.Contains(fixture.Log.String(), "s3cret") {
			t.Errorf("a password reached the log: %s", fixture.Log)
		}
	})
}

func TestAWorkspaceHasNoMoreConsumersThanItMay(t *testing.T) {
	consumertest.EachDriver(t, func(t *testing.T, fixture *consumertest.Fixture) {
		broker := newMemoryBroker()
		credential := fixture.Credential(fixture.Tenant, rabbitCredential("a")).ID
		var ids []string
		for number := range 4 {
			ids = append(ids, fixture.Publish(fixture.Tenant, "", trigger("in", "q"+strconv.Itoa(number), credential)).ID)
		}
		other := repository.TenantScope{ID: "globex"}
		fixture.Publish(other, "", trigger("in", "other", fixture.Credential(other, rabbitCredential("b")).ID))
		limit := func(options *consumer.Options) { options.PerTenant = 2 }
		// Two processes, which have the limit together.
		fixture.Start(broker.handlers(), limit)
		fixture.Start(broker.handlers(), limit)
		fixture.WaitFor("three consumers", func() bool { return broker.allConsumers() == 3 })
		time.Sleep(300 * time.Millisecond)
		if broker.allConsumers() != 3 || broker.consumers("q0") != 1 || broker.consumers("q1") != 1 || broker.consumers("other") != 1 {
			t.Errorf("consumers = %v, want the two oldest of the workspace and the other workspace's", broker.consuming)
		}
		if got := strings.Count(fixture.Log.String(), "more consuming triggers than it may"); got != 2 {
			t.Errorf("the limit was logged %d times by two processes, want once each", got)
		}
		if _, err := fixture.Workflows.Deactivate(context.Background(), fixture.Tenant, ids[0]); err != nil {
			t.Fatal(err)
		}
		fixture.WaitFor("the next one to take the place", func() bool { return broker.consumers("q2") == 1 })
		if err := fixture.Workflows.Delete(context.Background(), fixture.Tenant, ids[1]); err != nil {
			t.Fatal(err)
		}
		fixture.WaitFor("the last one to take the place", func() bool { return broker.consumers("q3") == 1 })
		fixture.WaitFor("the deleted workflow's consumer to leave", func() bool { return broker.consumers("q1") == 0 })
	})
}

func TestATriggerNobodyHereKnowsIsLeftAlone(t *testing.T) {
	fixture := consumertest.New(t, "sqlite")
	broker := newMemoryBroker()
	fixture.Publish(fixture.Tenant, "", trigger("in", "orders", fixture.Credential(fixture.Tenant, rabbitCredential("a")).ID))
	fixture.Start(map[string]consumer.Handler{"kilasflow.laterTrigger": broker})
	time.Sleep(200 * time.Millisecond)
	if got := len(broker.subscriptions()); got != 0 {
		t.Errorf("subscriptions = %d for a type this process has no handler for", got)
	}
	fixture.Start(broker.handlers())
	fixture.WaitFor("a process that knows it", func() bool { return broker.consumers("orders") == 1 })
}

func TestABrokerThatRefusesIsAskedLessAndLess(t *testing.T) {
	fixture := consumertest.New(t, "sqlite")
	broker := newMemoryBroker()
	var refusing atomic.Bool
	refusing.Store(true)
	broker.refuse = func(consumer.Claim) error {
		if refusing.Load() {
			return errors.New(strings.Repeat("no queue here. ", 200))
		}
		return nil
	}
	fixture.Publish(fixture.Tenant, "", trigger("in", "orders", fixture.Credential(fixture.Tenant, rabbitCredential("a")).ID))
	fixture.Start(broker.handlers())
	fixture.WaitFor("the first try", func() bool { return len(broker.subscriptions()) > 0 })
	time.Sleep(2500 * time.Millisecond)
	if got := len(broker.subscriptions()); got < 2 || got > 4 {
		t.Errorf("tried %d times in 2.5 s, want after about 1 s and 2 s more", got)
	}
	refusing.Store(false)
	fixture.WaitFor("the trigger to consume", func() bool { return broker.consumers("orders") == 1 })
	log := fixture.Log.String()
	if strings.Count(log, "cannot consume") != 1 || strings.Count(log, "consumes again") != 1 || len(log) > 2000 {
		t.Errorf("log = %s, want one line of bounded length for the failures and one for their end", log)
	}
}

// A failure somebody has to act on comes again at each try, and each try has
// the broker take back what it handed out.
func TestAFailureThatLastsIsTriedAgainSlowly(t *testing.T) {
	fixture := consumertest.New(t, "sqlite")
	broker := newMemoryBroker()
	broker.refuse = func(claim consumer.Claim) error {
		if queueOf(claim) == "slow" {
			return fmt.Errorf("consume: %w", consumer.TooLarge(claim.MaxMessageBytes+1, claim.MaxMessageBytes))
		}
		return errors.New("the broker is away")
	}
	tries := func(queue string) (count int) {
		for _, claim := range broker.subscriptions() {
			if queueOf(claim) == queue {
				count++
			}
		}
		return count
	}
	own := fixture.Credential(fixture.Tenant, rabbitCredential("own"))
	fixture.Publish(fixture.Tenant, "", trigger("in", "fast", fixture.Credential(fixture.Tenant, rabbitCredential("a")).ID))
	fixture.Publish(fixture.Tenant, "wf_slow", trigger("in", "slow", own.ID))
	fixture.Start(broker.handlers(), func(options *consumer.Options) {
		options.MaxMessageBytes = 5000
		options.Retry = consumer.Backoff{First: 10 * time.Millisecond, Most: 20 * time.Millisecond}
		options.LastingRetry = consumer.Backoff{First: time.Hour, Most: 2 * time.Hour}
	})
	fixture.WaitFor("many tries of the other one", func() bool { return tries("fast") > 20 })
	if got := tries("slow"); got != 1 {
		t.Errorf("tried %d times, want once in the first hour", got)
	}
	if log := fixture.Log.String(); !strings.Contains(log, "5001 bytes is larger than the 5000") || !strings.Contains(log, "webhook.max_body_bytes") || !strings.Contains(log, "next_try=1h") {
		t.Errorf("log = %s, want the size, the setting and when it is tried again", log)
	}

	// What somebody does about it takes effect at once.
	if _, err := fixture.Credentials.Update(context.Background(), fixture.Tenant, own.ID, credentials.Record{
		Name: "own", Type: nodes.RabbitMQCredentialType, Fields: map[string]string{"password": "s3cret-new"},
	}); err != nil {
		t.Fatal(err)
	}
	fixture.WaitFor("the edited credential to be tried", func() bool { return tries("slow") == 2 })
	fixture.Publish(fixture.Tenant, "wf_slow", trigger("in", "slow", own.ID))
	fixture.WaitFor("the new version to be tried", func() bool { return tries("slow") == 3 })
}

// What the editor shows of a trigger is what its subscription is doing.
func TestTheStateOfASubscriptionIsStored(t *testing.T) {
	consumertest.EachDriver(t, func(t *testing.T, fixture *consumertest.Fixture) {
		broker := newMemoryBroker()
		var answer atomic.Pointer[error]
		says := func(err error) { answer.Store(&err) }
		says(consumer.Lasting(triggerproblem.As(triggerproblem.LoginRefused, errors.New("broker 10.0.0.7 refused app"))))
		broker.refuse = func(consumer.Claim) error { return *answer.Load() }
		credential := fixture.Credential(fixture.Tenant, rabbitCredential("a"))
		published := fixture.Publish(fixture.Tenant, "", trigger("in", "orders", credential.ID))
		store := repository.NewPollCursorStore(fixture.DB.DB)
		status := func() repository.TriggerStatus {
			t.Helper()
			statuses, err := store.TriggerStatuses(context.Background(), fixture.Tenant, published.ID)
			if err != nil || len(statuses) != 1 {
				t.Fatalf("TriggerStatuses() = %+v, %v", statuses, err)
			}
			return statuses[0]
		}
		shows := func(connected bool, problem triggerproblem.Code) {
			t.Helper()
			fixture.Shows(published.ID, connected, problem)
		}
		edit := func() {
			t.Helper()
			if _, err := fixture.Credentials.Update(context.Background(), fixture.Tenant, credential.ID, credentials.Record{
				Name: "a", Type: nodes.RabbitMQCredentialType, Fields: map[string]string{"password": "s3cret-new"},
			}); err != nil {
				t.Fatal(err)
			}
		}
		service := fixture.Start(broker.handlers())
		shows(false, triggerproblem.LoginRefused)

		// It waits for minutes after such a failure, and an edited credential ends that.
		says(nil)
		edit()
		shows(true, triggerproblem.None)
		opened := *status().ConnectedAt
		claim := broker.subscriptions()[len(broker.subscriptions())-1]
		claim.Impaired(triggerproblem.PartitionOffline)
		shows(true, triggerproblem.PartitionOffline)
		claim.Impaired(triggerproblem.None)
		shows(true, triggerproblem.None)
		if got := status(); !got.ConnectedAt.Equal(opened) || got.ProblemSince != nil {
			t.Errorf("status = %+v, want it connected since %s", got, opened)
		}

		// One that is dropped again and again keeps its problem shown while it
		// stands for a moment, until somebody changes something.
		var dropping atomic.Bool
		dropping.Store(true)
		broker.mu.Lock()
		broker.lost = func(consumer.Message) bool { return dropping.Load() }
		broker.mu.Unlock()
		broker.publish("orders", consumer.Message{JSON: map[string]any{"content": "again"}})
		before := len(broker.subscriptions())
		fixture.WaitFor("it to be dropped a few times", func() bool { return len(broker.subscriptions()) >= before+3 })
		says(consumer.Lasting(triggerproblem.As(triggerproblem.NoAccess, errors.New("not yours"))))
		shows(false, triggerproblem.NoAccess)
		dropping.Store(false)
		says(nil)
		edit()
		shows(true, triggerproblem.None)

		// One for the version that was replaced leaves no word behind.
		says(errors.New("something nobody has a name for"))
		fixture.Publish(fixture.Tenant, published.ID, trigger("in", "orders", credential.ID))
		shows(false, triggerproblem.Other)
		service.Close()
		if got := status(); got.Live || got.Problem != "" || got.ConnectedAt != nil {
			t.Errorf("status = %+v after the process left", got)
		}
	})
}

// A full queue keeps a trigger from its broker without anything being wrong there.
func TestATriggerThatWaitsForItsQueueSaysSo(t *testing.T) {
	fixture := consumertest.New(t, "sqlite")
	broker := newMemoryBroker()
	published := fixture.Publish(fixture.Tenant, "", trigger("in", "orders", fixture.Credential(fixture.Tenant, rabbitCredential("a")).ID))
	queue := &fullQueue{Queue: fixture.Engine}
	queue.full.Store(true)
	fixture.Start(broker.handlers(), func(options *consumer.Options) { options.Queue, options.AskQueueEvery = queue, 20*time.Millisecond })
	fixture.Shows(published.ID, false, triggerproblem.QueueFull)
	if len(broker.subscriptions()) != 0 {
		t.Error("it subscribed with a full queue")
	}
	queue.full.Store(false)
	fixture.Shows(published.ID, true, triggerproblem.None)
}

// A workspace without runs left for the month leaves its messages with the broker,
// says why, and takes them once it has some again.
func TestATriggerWithoutRunsLeftLeavesItsMessages(t *testing.T) {
	fixture := consumertest.New(t, "sqlite")
	broker := newMemoryBroker()
	published := fixture.Publish(fixture.Tenant, "", trigger("in", "orders", fixture.Credential(fixture.Tenant, rabbitCredential("a")).ID))
	queue := &fullQueue{Queue: fixture.Engine}
	fixture.Start(broker.handlers(), func(options *consumer.Options) {
		options.Queue, options.AskQueueEvery, options.QueuePatience = queue, 5*time.Millisecond, 20*time.Millisecond
		options.Retry = consumer.Backoff{First: time.Millisecond, Most: time.Millisecond}
	})
	fixture.Shows(published.ID, true, triggerproblem.None)
	// They run out while it is connected: the message in hand goes back.
	queue.used.Store(true)
	messages, contents := numbered(0, 3)
	broker.publish("orders", messages...)
	fixture.Shows(published.ID, false, triggerproblem.MonthlyLimit)
	if runs := fixture.Runs(fixture.Tenant); len(runs) > 1 || len(broker.acknowledged()) != len(runs) {
		t.Errorf("%d runs and %d messages taken without runs left", len(runs), len(broker.acknowledged()))
	}
	queue.used.Store(false)
	fixture.WaitFor("the messages to be stored", func() bool { return len(broker.acknowledged()) == len(messages) })
	if got := fixture.Contents(fixture.Tenant); !reflect.DeepEqual(got, contents) {
		t.Errorf("runs = %v, want %v", got, contents)
	}
	fixture.Shows(published.ID, true, triggerproblem.None)
}

type fullQueue struct {
	consumer.Queue
	full, used atomic.Bool
}

func (queue *fullQueue) AdmitMonth(context.Context, string) error {
	if queue.used.Load() {
		return &execution.MonthlyLimitError{}
	}
	return nil
}

func (queue *fullQueue) AdmitWebhook(context.Context, string) error {
	if queue.full.Load() {
		return execution.ErrTenantQueueFull
	}
	return nil
}
