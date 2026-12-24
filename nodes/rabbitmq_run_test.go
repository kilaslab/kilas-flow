package nodes_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/kilaslab/kilas-flow/internal/consumer"
	"github.com/kilaslab/kilas-flow/internal/consumer/consumertest"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/rabbitmq/rabbittest"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// These tests run the trigger against a real RabbitMQ server, through the
// consumer service and into a real database.

type rabbitSetup struct {
	*consumertest.Fixture
	broker *rabbittest.Broker
	proxy  *rabbittest.Proxy
	policy safehttp.Policy
}

func rabbitSetups(t *testing.T, run func(t *testing.T, setup rabbitSetup), change ...func(*engine.ServiceDeps)) {
	rabbittest.Start(t)
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			broker := rabbittest.Start(t)
			setup := rabbitSetup{Fixture: consumertest.New(t, driver, change...), broker: broker, proxy: broker.Proxy(), policy: safehttp.DefaultPolicy()}
			setup.policy.AllowedPrivateEndpoints = []string{setup.proxy.Endpoint()}
			run(t, setup)
			if log := setup.Log.String(); strings.Contains(log, broker.Pass+"@") || strings.Contains(log, "wrong-pass") {
				t.Errorf("a password reached the log: %s", log)
			}
		})
	}
}

// credential is one for the proxy in front of the server.
func (setup rabbitSetup) credential(t *testing.T, change ...string) credentials.Record {
	t.Helper()
	fields := map[string]string{"hostname": setup.proxy.Host, "port": setup.proxy.Port, "username": setup.broker.User, "password": setup.broker.Pass, "vhost": "/"}
	for index := 0; index+1 < len(change); index += 2 {
		fields[change[index]] = change[index+1]
	}
	return setup.Credential(setup.Tenant, credentials.Record{Name: "RabbitMQ", Type: nodes.RabbitMQCredentialType, Fields: fields})
}

func (setup rabbitSetup) start(change ...func(*consumer.Options)) *consumer.Service {
	return setup.Start(nodes.ConsumerHandlers(setup.policy), change...)
}

func rabbitTrigger(queue, credentialID string, options map[string]any) workflow.Node {
	return workflow.Node{
		ID: "in", Name: "RabbitMQ Trigger", Type: nodes.RabbitMQTriggerNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"queue": queue, "options": options}, Credentials: map[string]string{nodes.RabbitMQCredentialType: credentialID},
	}
}

func numberedMessages(from, to int, named bool) (messages []amqp.Publishing, contents []string) {
	for number := from; number < to; number++ {
		message := amqp.Publishing{Body: []byte(strconv.Itoa(number))}
		if named {
			message.MessageId = "id-" + strconv.Itoa(number)
		}
		messages, contents = append(messages, message), append(contents, strconv.Itoa(number))
	}
	return messages, contents
}

func TestRabbitMQRunsEachMessageOnceAndInOrder(t *testing.T) {
	const count = 1000
	rabbitSetups(t, func(t *testing.T, setup rabbitSetup) {
		queue := setup.broker.Queue(nil)
		messages, contents := numberedMessages(0, count, true)
		setup.broker.Publish(queue, messages[:count/2]...)
		setup.Publish(setup.Tenant, "", rabbitTrigger(queue, setup.credential(t).ID, nil))
		service := setup.start()
		setup.broker.Publish(queue, messages[count/2:]...)
		setup.broker.WaitEmpty(queue)
		setup.WaitFor("the runs", func() bool { return setup.Count(setup.Tenant) >= count })
		service.Close()
		if got := setup.Contents(setup.Tenant); !reflect.DeepEqual(got, contents) {
			t.Errorf("%d runs, want %d in the order of the queue", len(got), count)
		}
		if messages, consumers := setup.broker.Depth(queue); messages != 0 || consumers != 0 || setup.proxy.Accepted() != 1 {
			t.Errorf("left: %d messages and %d consumers after %d connections", messages, consumers, setup.proxy.Accepted())
		}
		var item struct {
			Fields, Properties map[string]any
		}
		if err := json.Unmarshal(setup.Runs(setup.Tenant)[0].Input, &item); err != nil || item.Fields["routingKey"] != queue || item.Properties["messageId"] != "id-0" {
			t.Errorf("item = %+v (%v)", item, err)
		}
	})
}

// hookedQueue calls back once a run is stored, before its message can be
// acknowledged.
type hookedQueue struct {
	consumer.Queue
	stored func()
}

func (queue hookedQueue) QueueConsumed(ctx context.Context, tenant repository.TenantScope, claim repository.QueuedClaim, executionID, workflowID, versionID, triggerNodeID string, payload json.RawMessage) (execution.Record, error) {
	record, err := queue.Queue.QueueConsumed(ctx, tenant, claim, executionID, workflowID, versionID, triggerNodeID, payload)
	if err == nil {
		queue.stored()
	}
	return record, err
}

func TestRabbitMQConnectionLostBeforeTheAcknowledgement(t *testing.T) {
	rabbitSetups(t, func(t *testing.T, setup rabbitSetup) {
		for _, named := range []bool{true, false} {
			queue := setup.broker.Queue(nil)
			messages, contents := numberedMessages(0, 3, named)
			setup.broker.Publish(queue, messages...)
			tenant := repository.TenantScope{ID: "named-" + strconv.FormatBool(named)}
			credential := setup.credential(t)
			credential = setup.Credential(tenant, credentials.Record{Name: "RabbitMQ", Type: credential.Type, Fields: map[string]string{
				"hostname": setup.proxy.Host, "port": setup.proxy.Port, "username": setup.broker.User, "password": setup.broker.Pass}})
			var cut atomic.Bool
			stored := setup.Publish(tenant, "", rabbitTrigger(queue, credential.ID, nil))
			service := setup.start(func(options *consumer.Options) {
				options.Queue = hookedQueue{setup.Engine, func() {
					if !cut.Swap(true) {
						setup.proxy.Cut()
					}
				}}
			})
			// Without IDs, what was stored on the lost connection runs again.
			least := len(contents)
			if !named {
				least++
			}
			var got []string
			setup.WaitFor("the last message to run", func() bool {
				got = setup.Contents(tenant)
				return len(got) >= least && reflect.DeepEqual(got[len(got)-len(contents):], contents)
			})
			service.Close()
			if messages, _ := setup.broker.Depth(queue); messages != 0 || named && len(got) != len(contents) {
				t.Errorf("with message IDs %v: runs = %v and %d messages left", named, got, messages)
			}
			if _, err := setup.Workflows.Deactivate(context.Background(), tenant, stored.ID); err != nil {
				t.Fatal(err)
			}
		}
	})
}

func TestRabbitMQTriggerFollowsWhatIsPublished(t *testing.T) {
	rabbitSetups(t, func(t *testing.T, setup rabbitSetup) {
		first, second := setup.broker.Queue(nil), setup.broker.Name()
		wrong := setup.credential(t, "password", "wrong-pass")
		setup.Publish(setup.Tenant, "wf_rabbit", rabbitTrigger(first, wrong.ID, nil))
		setup.start()
		setup.WaitFor("the refused login in the log", func() bool {
			return strings.Contains(setup.Log.String(), "the broker refused the user or the password")
		})
		setup.Shows("wf_rabbit", false, triggerproblem.LoginRefused)
		if _, err := setup.Credentials.Update(context.Background(), setup.Tenant, wrong.ID, credentials.Record{
			Name: "RabbitMQ", Type: wrong.Type, Fields: map[string]string{"password": setup.broker.Pass},
		}); err != nil {
			t.Fatal(err)
		}
		consumes := func(queue string, want int) func() bool {
			return func() bool { _, consumers := setup.broker.Depth(queue); return consumers == want }
		}
		setup.WaitFor("the corrected credential to be used", consumes(first, 1))
		setup.Shows("wf_rabbit", true, triggerproblem.None)

		// Another version, with a queue that is to be created.
		missing := rabbitTrigger(second, wrong.ID, nil)
		setup.Publish(setup.Tenant, "wf_rabbit", missing)
		setup.WaitFor("the missing queue in the log", func() bool { return strings.Contains(setup.Log.String(), "does not exist in the virtual host") })
		setup.Shows("wf_rabbit", false, triggerproblem.NotFound)
		missing.Parameters["createQueue"] = true
		setup.Publish(setup.Tenant, "wf_rabbit", missing)
		setup.WaitFor("the new queue to be consumed and the old one left", func() bool { return consumes(second, 1)() && consumes(first, 0)() })
		setup.Shows("wf_rabbit", true, triggerproblem.None)

		// The same node, now one that polls, and back.
		row := func() (next *time.Time, id string) {
			var rows []struct {
				ID         string
				NextPollAt *time.Time
			}
			if err := setup.DB.DB.Table("poll_cursors").Find(&rows).Error; err != nil || len(rows) != 1 {
				t.Fatalf("rows = %v (%v)", rows, err)
			}
			return rows[0].NextPollAt, rows[0].ID
		}
		setup.Publish(setup.Tenant, "wf_rabbit", workflow.Node{
			ID: "in", Name: "RSS Feed Trigger", Type: nodes.RssFeedReadTriggerNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{"feedUrl": "https://example.com/feed"},
		})
		setup.WaitFor("the consumer to leave", consumes(second, 0))
		cursors := repository.NewPollCursorStore(setup.DB.DB)
		due, err := cursors.ClaimDue(context.Background(), time.Now().Add(time.Second), "poller", time.Minute)
		if err != nil || len(due) != 1 || due[0].Cursor.NodeType != nodes.RssFeedReadTriggerNodeType || due[0].Cursor.Cursor != "" {
			t.Fatalf("due polls = %+v (%v), want the trigger that polls now", due, err)
		}
		setup.Publish(setup.Tenant, "wf_rabbit", missing)
		if next, _ := row(); next != nil {
			t.Error("a trigger that consumes still has a next poll")
		}
		// The poll that was running ends now, and may not plan another one.
		if err := cursors.Complete(context.Background(), due[0], "seen", time.Now(), "poller"); err == nil {
			t.Error("a poll of the replaced node still completed")
		}
		setup.WaitFor("the queue to be consumed again", consumes(second, 1))
		if next, _ := row(); next != nil {
			t.Error("the poll that was running planned another one")
		}

		// A credential whose virtual host is not there, and none at all.
		if _, err := setup.Credentials.Update(context.Background(), setup.Tenant, wrong.ID, credentials.Record{
			Name: "RabbitMQ", Type: wrong.Type, Fields: map[string]string{"vhost": "missing", "password": setup.broker.Pass},
		}); err != nil {
			t.Fatal(err)
		}
		setup.WaitFor("the consumer to leave", consumes(second, 0))
		setup.WaitFor("the missing virtual host in the log", func() bool { return strings.Contains(setup.Log.String(), `into the virtual host \"missing\"`) })
		setup.Shows("wf_rabbit", false, triggerproblem.NotFound)
		if err := setup.Credentials.Delete(context.Background(), setup.Tenant, wrong.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := setup.Workflows.Deactivate(context.Background(), setup.Tenant, "wf_rabbit"); err != nil {
			t.Fatal(err)
		}
		setup.broker.Publish(second, amqp.Publishing{Body: []byte("nobody listens")})
		time.Sleep(200 * time.Millisecond)
		if messages, consumers := setup.broker.Depth(second); messages != 1 || consumers != 0 || len(setup.Runs(setup.Tenant)) != 0 {
			t.Errorf("after deactivating: %d messages, %d consumers, %d runs", messages, consumers, len(setup.Runs(setup.Tenant)))
		}
	})
}

func TestRabbitMQMessageThatIsTooLargeStaysInTheQueue(t *testing.T) {
	rabbitSetups(t, func(t *testing.T, setup rabbitSetup) {
		queue := setup.broker.Queue(nil)
		// Without message IDs, so that a message stored twice shows.
		setup.broker.Publish(queue, amqp.Publishing{Body: []byte("one")}, amqp.Publishing{Body: []byte("two")},
			amqp.Publishing{Body: make([]byte, 100_001)}, amqp.Publishing{Body: []byte("behind")})
		setup.Publish(setup.Tenant, "", rabbitTrigger(queue, setup.credential(t).ID, nil))
		service := setup.start(tooLargeAt(100_000), quickRetries)
		setup.WaitFor("a second connection", func() bool { return setup.proxy.Accepted() >= 2 })
		service.Close()
		if log := setup.Log.String(); !strings.Contains(log, "a message of 100001 bytes") || !strings.Contains(log, "webhook.max_body_bytes") {
			t.Errorf("log = %s, want the size and the setting", log)
		}
		if got := setup.Contents(setup.Tenant); !reflect.DeepEqual(got, []string{"one", "two"}) {
			t.Errorf("runs = %v, want the ones before the large message, once each", got)
		}
		setup.WaitFor("the rest to be back in the queue", func() bool { messages, _ := setup.broker.Depth(queue); return messages == 2 })
	})
}

func tooLargeAt(bytes int64) func(*consumer.Options) {
	return func(options *consumer.Options) { options.MaxMessageBytes = bytes }
}

// quickRetries has failures tried again at once, however long they last.
func quickRetries(options *consumer.Options) {
	options.Retry = consumer.Backoff{First: 10 * time.Millisecond, Most: 20 * time.Millisecond}
	options.LastingRetry = options.Retry
}

// RabbitMQ 4 drops a message from a quorum queue when it was returned more
// than 20 times, and a connection that ends returns all it was handed. A
// message that cannot be taken must not have the ones behind it dropped, which
// it did after 20 connections.
func TestRabbitMQMessageThatIsTooLargeKeepsTheOnesBehindIt(t *testing.T) {
	rabbitSetups(t, func(t *testing.T, setup rabbitSetup) {
		for connections, arguments := range map[int]amqp.Table{
			20: {"x-queue-type": "quorum"},
			30: {"x-queue-type": "quorum", "x-delivery-limit": int32(30)},
		} {
			dropped := setup.broker.Queue(nil)
			arguments["x-dead-letter-exchange"], arguments["x-dead-letter-routing-key"] = "", dropped
			queue := setup.broker.Queue(arguments)
			behind, contents := numberedMessages(0, 5, false)
			setup.broker.Publish(queue, append([]amqp.Publishing{{Body: make([]byte, 100_001)}}, behind...)...)
			tenant := repository.TenantScope{ID: "limit-" + strconv.Itoa(connections)}
			credential := setup.Credential(tenant, credentials.Record{Name: "RabbitMQ", Type: nodes.RabbitMQCredentialType, Fields: map[string]string{
				"hostname": setup.proxy.Host, "port": setup.proxy.Port, "username": setup.broker.User, "password": setup.broker.Pass}})
			before := setup.proxy.Accepted()
			setup.Publish(tenant, "", rabbitTrigger(queue, credential.ID, nil))
			service := setup.start(tooLargeAt(100_000), quickRetries)
			// The large one is dropped in the end, as its queue says, and only it.
			setup.WaitFor("the messages behind it", func() bool { return len(setup.Runs(tenant)) >= len(contents) })
			service.Close()
			if got := setup.Contents(tenant); !reflect.DeepEqual(got, contents) {
				t.Errorf("runs = %v, want the messages behind the large one", got)
			}
			if messages, _ := setup.broker.Depth(dropped); messages != 1 {
				t.Errorf("RabbitMQ dropped %d messages, want the large one alone", messages)
			}
			if made := setup.proxy.Accepted() - before; made <= connections {
				t.Errorf("the large message was dropped after %d connections, want more than %d", made, connections)
			}
		}
	})
}

// Limits per connection add up over the triggers of a workspace. All its
// messages get their turn within its share, one behind the other.
func TestRabbitMQTriggersShareTheirWorkspacesMemory(t *testing.T) {
	const triggers, each, size = 8, 6, 400 << 10
	rabbitSetups(t, func(t *testing.T, setup rabbitSetup) {
		budget := consumer.NewBudget(4 << 20)
		credential := setup.credential(t).ID
		for range triggers {
			queue := setup.broker.Queue(nil)
			messages := make([]amqp.Publishing, each)
			for index := range messages {
				messages[index] = amqp.Publishing{Body: bytes.Repeat([]byte("x"), size)}
			}
			setup.broker.Publish(queue, messages...)
			setup.Publish(setup.Tenant, "", rabbitTrigger(queue, credential, nil))
		}
		service := setup.start(func(options *consumer.Options) { options.Budget = budget })
		most := int64(0)
		setup.WaitFor("all messages to be stored", func() bool {
			most = max(most, budget.Held(setup.Tenant.ID))
			return setup.Count(setup.Tenant) >= triggers*each
		})
		service.Close()
		if got := setup.Count(setup.Tenant); got != triggers*each || setup.proxy.Accepted() != triggers {
			t.Errorf("%d runs over %d connections, want %d over %d", got, setup.proxy.Accepted(), triggers*each, triggers)
		}
		if most < size || most > 1<<20 {
			t.Errorf("the workspace held up to %d bytes, want one or two messages", most)
		}
		if left := budget.Held(setup.Tenant.ID); left != 0 {
			t.Errorf("%d bytes are still held after the triggers stopped", left)
		}
	})
}

func TestRabbitMQWaitsWhileTheWorkspacesQueueIsFull(t *testing.T) {
	rabbitSetups(t, func(t *testing.T, setup rabbitSetup) {
		queue := setup.broker.Queue(nil)
		setup.Publish(setup.Tenant, "", rabbitTrigger(queue, setup.credential(t).ID, nil))
		setup.start(func(options *consumer.Options) {
			options.AskQueueEvery, options.QueuePatience = 50*time.Millisecond, 500*time.Millisecond
		})
		setup.broker.Publish(queue, amqp.Publishing{Body: []byte("one")})
		setup.WaitFor("the first run", func() bool { return len(setup.Runs(setup.Tenant)) == 1 })
		time.Sleep(100 * time.Millisecond)
		setup.broker.Publish(queue, amqp.Publishing{Body: []byte("two")})
		setup.WaitFor("the message to be given back", func() bool { messages, consumers := setup.broker.Depth(queue); return messages == 1 && consumers == 0 })
		if _, err := setup.Engine.Cancel(context.Background(), setup.Tenant, setup.Runs(setup.Tenant)[0].ID); err != nil {
			t.Fatal(err)
		}
		setup.WaitFor("the second run", func() bool { return len(setup.Runs(setup.Tenant)) == 2 })
	}, func(deps *engine.ServiceDeps) { deps.MaxQueuedPerTenant = 1 })
}

func TestRabbitMQTriggerReachesNoHostItMayNot(t *testing.T) {
	broker := rabbittest.Start(t)
	fixture := consumertest.New(t, "sqlite")
	setup := rabbitSetup{Fixture: fixture, broker: broker, proxy: broker.Proxy(), policy: safehttp.DefaultPolicy()}
	queue := broker.Queue(nil)
	setup.Publish(setup.Tenant, "", rabbitTrigger(queue, setup.credential(t).ID, nil))
	scoped := setup.Credential(setup.Tenant, credentials.Record{Name: "Scoped", Type: nodes.RabbitMQCredentialType, AllowedDomains: []string{"rabbit.example.com"},
		Fields: map[string]string{"hostname": setup.proxy.Host, "port": setup.proxy.Port, "username": broker.User, "password": broker.Pass}})
	service := setup.start()
	setup.WaitFor("the refusal in the log", func() bool { return strings.Contains(setup.Log.String(), "resolved to 127.0.0.1") })
	service.Close()
	// The deployment allows the address now, and the credential does not.
	setup.policy.AllowedPrivateEndpoints = []string{net.JoinHostPort(setup.proxy.Host, setup.proxy.Port)}
	setup.Publish(setup.Tenant, "", rabbitTrigger(queue, scoped.ID, nil))
	service = setup.start()
	setup.WaitFor("the scope in the log", func() bool { return strings.Contains(setup.Log.String(), "this credential is not allowed to reach") })
	service.Close()
	if got := setup.proxy.Accepted(); got > 1 {
		t.Errorf("connections = %d, want only the one that is allowed", got)
	}
}

// One workspace's broker dies again and again, another one's is none at all,
// and a third one's sends what would end the client's process.
func TestRabbitMQBrokersThatMisbehaveDisturbNobodyElse(t *testing.T) {
	const count = 200
	broker := rabbittest.Start(t)
	fixture := consumertest.New(t, "sqlite")
	setup := rabbitSetup{Fixture: fixture, broker: broker, proxy: broker.Proxy(), policy: safehttp.DefaultPolicy()}
	dying, lying := broker.Proxy(), broker.Proxy()
	nonsense, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer nonsense.Close()
	var answered atomic.Int64
	go func() {
		for {
			client, err := nonsense.Accept()
			if err != nil {
				return
			}
			_, _ = client.Write([]byte("HTTP/1.1 400 Bad Request\r\nServer: not a broker\r\n\r\n"))
			_ = client.Close()
			answered.Add(1)
		}
	}()
	setup.policy.AllowedPrivateEndpoints = []string{setup.proxy.Endpoint(), dying.Endpoint(), lying.Endpoint(), nonsense.Addr().String()}
	for name, endpoint := range map[string]string{"dying": dying.Endpoint(), "lying": lying.Endpoint(), "nonsense": nonsense.Addr().String()} {
		tenant := repository.TenantScope{ID: name}
		host, port, _ := net.SplitHostPort(endpoint)
		credential := setup.Credential(tenant, credentials.Record{Name: "RabbitMQ", Type: nodes.RabbitMQCredentialType, Fields: map[string]string{
			"hostname": host, "port": port, "username": broker.User, "password": broker.Pass}})
		setup.Publish(tenant, "", rabbitTrigger(broker.Queue(nil), credential.ID, nil))
	}
	queue := broker.Queue(nil)
	setup.Publish(setup.Tenant, "", rabbitTrigger(queue, setup.credential(t).ID, nil))
	setup.start(quickRetries)
	messages, contents := numberedMessages(0, count, false)
	for index, message := range messages {
		setup.broker.Publish(queue, message)
		if index%10 == 0 {
			dying.Cut()
			// A heartbeat on a channel: the client panics on a frame like this.
			lying.Inject([]byte{8, 0, 1, 0, 0, 0, 0, 0xCE})
		}
	}
	setup.WaitFor("the messages of the workspace with a broker that works", func() bool { return setup.Count(setup.Tenant) >= count })
	setup.WaitFor("many tries of the others", func() bool { return dying.Accepted() > 3 && lying.Accepted() > 3 && answered.Load() > 3 })
	if got := setup.Contents(setup.Tenant); !reflect.DeepEqual(got, contents) || setup.proxy.Accepted() != 1 {
		t.Errorf("%d runs over %d connections, want %d in order over one", len(got), setup.proxy.Accepted(), count)
	}
	if log := setup.Log.String(); !strings.Contains(log, "a heartbeat that is none") || !strings.Contains(log, "tenant=nonsense") || strings.Contains(log, "panicked") {
		t.Errorf("log = %s", log)
	}
}

func TestRabbitMQConsumersLeaveNothingBehind(t *testing.T) {
	broker := rabbittest.Start(t)
	fixture := consumertest.New(t, "sqlite")
	setup := rabbitSetup{Fixture: fixture, broker: broker, proxy: broker.Proxy(), policy: safehttp.DefaultPolicy()}
	setup.policy.AllowedPrivateEndpoints = []string{setup.proxy.Endpoint()}
	credential := setup.credential(t).ID
	queues := make([]string, 10)
	for index := range queues {
		queues[index] = broker.Queue(nil)
		setup.Publish(setup.Tenant, "", rabbitTrigger(queues[index], credential, nil))
	}
	before := runtime.NumGoroutine()
	service := setup.start()
	setup.WaitFor("the connections", func() bool { return setup.proxy.Accepted() == len(queues) })
	for _, queue := range queues {
		broker.Publish(queue, amqp.Publishing{Body: []byte("x")})
	}
	setup.WaitFor("the runs", func() bool { return setup.Count(setup.Tenant) == len(queues) })
	service.Close()
	setup.WaitFor("the connections to end", func() bool { return setup.proxy.Open() == 0 })
	setup.WaitFor("the goroutines to end", func() bool { return runtime.NumGoroutine() <= before })
}

// A restart needs a server of the test's own: KILASFLOW_TEST_RABBITMQ_RESTART
// is the command that restarts it, such as "docker restart rabbitmq".
func TestRabbitMQSurvivesARestartOfTheServer(t *testing.T) {
	restart := strings.Fields(os.Getenv("KILASFLOW_TEST_RABBITMQ_RESTART"))
	if len(restart) == 0 {
		t.Skip("set KILASFLOW_TEST_RABBITMQ_RESTART to the command that restarts the server")
	}
	rabbitSetups(t, func(t *testing.T, setup rabbitSetup) {
		const count = 5000
		queue := setup.broker.Queue(nil)
		messages, contents := numberedMessages(0, count, true)
		setup.broker.Publish(queue, messages...)
		setup.Publish(setup.Tenant, "", rabbitTrigger(queue, setup.credential(t).ID, nil))
		setup.start()
		setup.WaitFor("some runs", func() bool { return setup.Count(setup.Tenant) > 200 })
		if output, err := exec.Command(restart[0], restart[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("restart: %v %s", err, output)
		}
		if got := setup.Count(setup.Tenant); got >= count {
			t.Fatal("everything was stored before the server went away")
		}
		setup.WaitFor("the rest of the runs", func() bool { return setup.Count(setup.Tenant) >= count })
		setup.broker.WaitEmpty(queue)
		if got := setup.Contents(setup.Tenant); !reflect.DeepEqual(got, contents) {
			t.Errorf("%d runs, want each of the %d messages once and in order", len(got), count)
		}
	})
}
