package nodes_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/kilaslab/kilas-flow/internal/consumer"
	"github.com/kilaslab/kilas-flow/internal/consumer/consumertest"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/kafkaclient/kafkatest"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// These tests run the trigger against a real Kafka broker, through the consumer
// service and into a real database.

type kafkaSetup struct {
	*consumertest.Fixture
	cluster *kafkatest.Cluster
	policy  safehttp.Policy
}

func newKafkaSetup(t *testing.T, driver string, change ...func(*engine.ServiceDeps)) kafkaSetup {
	t.Helper()
	cluster := kafkatest.Start(t)
	setup := kafkaSetup{Fixture: consumertest.New(t, driver, change...), cluster: cluster, policy: safehttp.DefaultPolicy()}
	setup.policy.AllowedPrivateEndpoints = strings.Split(cluster.Brokers, ",")
	return setup
}

func kafkaSetups(t *testing.T, run func(t *testing.T, setup kafkaSetup), change ...func(*engine.ServiceDeps)) {
	kafkatest.Start(t)
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) { run(t, newKafkaSetup(t, driver, change...)) })
	}
}

func (setup kafkaSetup) credential(t *testing.T) string {
	t.Helper()
	return setup.Credential(setup.Tenant, credentials.Record{Name: "Kafka", Type: nodes.KafkaCredentialType,
		Fields: map[string]string{"brokers": setup.cluster.Brokers, "ssl": "false"}}).ID
}

func (setup kafkaSetup) start(change ...func(*consumer.Options)) *consumer.Service {
	return setup.Start(nodes.ConsumerHandlers(setup.policy), change...)
}

// standing waits until the group has its place in the topic.
func (setup kafkaSetup) standing(group, topic string) {
	setup.WaitFor("the group to have its place", func() bool { return setup.cluster.Committed(group, topic, 0) >= 0 })
}

// texts are the messages of the runs by partition, in the order they were
// stored.
func (setup kafkaSetup) texts(t *testing.T) map[int32][]string {
	t.Helper()
	byPartition := map[int32][]string{}
	for _, run := range setup.Runs(setup.Tenant) {
		var item struct {
			Message   string
			Partition int32
		}
		if err := json.Unmarshal(run.Input, &item); err != nil {
			t.Fatalf("input of %s: %v", run.ID, err)
		}
		byPartition[item.Partition] = append(byPartition[item.Partition], item.Message)
	}
	return byPartition
}

func (setup kafkaSetup) wantTexts(t *testing.T, want map[int32][]string) {
	t.Helper()
	got := setup.texts(t)
	for partition, texts := range want {
		if !slices.Equal(got[partition], texts) {
			t.Errorf("partition %d: %d runs, want each of %d messages once and in order", partition, len(got[partition]), len(texts))
		}
	}
}

func kafkaNode(topic, group, credentialID string, options map[string]any) workflow.Node {
	return workflow.Node{
		ID: "in", Name: "Kafka Trigger", Type: nodes.KafkaTriggerNodeType, TypeVersion: workflow.V(1),
		Parameters:  map[string]any{"topic": topic, "groupId": group, "options": options},
		Credentials: map[string]string{nodes.KafkaCredentialType: credentialID},
	}
}

func TestKafkaRunsEachMessageOnceAndInOrder(t *testing.T) {
	kafkaSetups(t, func(t *testing.T, setup kafkaSetup) {
		topic, group := setup.cluster.Topic(4), kafkatest.Unique("group")
		setup.cluster.Send(topic, 0, 0, 10)
		setup.Publish(setup.Tenant, "", kafkaNode(topic, group, setup.credential(t), nil))
		service := setup.start()
		setup.standing(group, topic)
		for partition := range int32(4) {
			setup.cluster.Send(topic, partition, 100, 200)
		}
		setup.WaitFor("some runs", func() bool { return setup.Count(setup.Tenant) >= 100 })
		// One process hands over to the next, and messages go on coming.
		service.Close()
		for partition := range int32(4) {
			setup.cluster.Send(topic, partition, 300, 50)
		}
		service = setup.start()
		setup.WaitFor("every run", func() bool { return setup.Count(setup.Tenant) >= 1000 })
		service.Close()
		want := map[int32][]string{}
		for partition := range int32(4) {
			want[partition] = kafkatest.Numbered(partition, 100, 250)
		}
		setup.wantTexts(t, want)
		if got := setup.Count(setup.Tenant); got != 1000 {
			t.Errorf("%d runs, want 1000: nothing from before the trigger stood, and nothing twice", got)
		}
		if got := setup.cluster.Committed(group, topic, 1); got != 250 {
			t.Errorf("committed %d, want 250", got)
		}
	})
}

// failingQueue fails once a number of runs is stored: the store of the next one
// happens, and nobody hears of it.
type failingQueue struct {
	consumer.Queue
	left *atomic.Int32
}

func (queue failingQueue) QueueConsumed(ctx context.Context, tenant repository.TenantScope, claim repository.QueuedClaim, executionID, workflowID, versionID, triggerNodeID string, payload json.RawMessage) (execution.Record, error) {
	record, err := queue.Queue.QueueConsumed(ctx, tenant, claim, executionID, workflowID, versionID, triggerNodeID, payload)
	if err == nil && queue.left.Add(-1) == 0 {
		return record, errors.New("the connection to the database broke")
	}
	return record, err
}

// The run is in the database and its offset is not committed. Kafka hands the
// record out again, and it does not run again; nor does what an administrator
// has consumed a second time within a day.
func TestAKafkaRecordThatIsStoredAlreadyIsNotRunAgain(t *testing.T) {
	kafkaSetups(t, func(t *testing.T, setup kafkaSetup) {
		topic, group := setup.cluster.Topic(1), kafkatest.Unique("group")
		setup.cluster.Send(topic, 0, 0, 20)
		setup.Publish(setup.Tenant, "", kafkaNode(topic, group, setup.credential(t), map[string]any{"fromBeginning": true}))
		var left atomic.Int32
		left.Store(8)
		service := setup.start(func(options *consumer.Options) { options.Queue = failingQueue{setup.Engine, &left} })
		setup.WaitFor("the rest after the failure", func() bool { return setup.cluster.Committed(group, topic, 0) == 20 })
		service.Close()
		if left.Load() > 0 {
			t.Fatal("no store failed")
		}
		setup.wantTexts(t, map[int32][]string{0: kafkatest.Numbered(0, 0, 20)})

		setup.cluster.Commit(group, topic, 0, 0)
		setup.start()
		setup.WaitFor("the topic to be read again", func() bool { return setup.cluster.Committed(group, topic, 0) == 20 })
		setup.wantTexts(t, map[int32][]string{0: kafkatest.Numbered(0, 0, 20)})
	})
}

func TestTheKafkaTriggerFollowsWhatIsPublished(t *testing.T) {
	kafkaSetups(t, func(t *testing.T, setup kafkaSetup) {
		first, missing, group := setup.cluster.Topic(1), kafkatest.Unique("topic"), kafkatest.Unique("group")
		credential := setup.credential(t)
		setup.Publish(setup.Tenant, "wf_kafka", kafkaNode(first, group, credential, nil))
		setup.start(func(options *consumer.Options) {
			options.LastingRetry = consumer.Backoff{First: 100 * time.Millisecond, Most: time.Second}
		})
		setup.standing(group, first)
		setup.cluster.Send(first, 0, 0, 1)
		setup.WaitFor("the first run", func() bool { return setup.Count(setup.Tenant) == 1 })

		// Another version, with a topic that comes only later.
		setup.Publish(setup.Tenant, "wf_kafka", kafkaNode(missing, group, credential, nil))
		setup.WaitFor("the missing topic in the log", func() bool {
			return strings.Contains(setup.Log.String(), missing) && strings.Contains(setup.Log.String(), "does not exist")
		})
		setup.cluster.Create(missing, 1)
		t.Cleanup(func() { setup.cluster.Remove(missing) })
		setup.standing(group, missing)
		setup.cluster.Send(first, 0, 1, 1)
		setup.cluster.Send(missing, 0, 10, 1)
		setup.WaitFor("a run from the new topic", func() bool { return setup.Count(setup.Tenant) == 2 })

		if _, err := setup.Workflows.Deactivate(context.Background(), setup.Tenant, "wf_kafka"); err != nil {
			t.Fatal(err)
		}
		setup.WaitFor("the consumer to end", func() bool { return setup.cluster.Committed(group, missing, 0) == 1 })
		time.Sleep(200 * time.Millisecond)
		setup.cluster.Send(missing, 0, 11, 1)
		time.Sleep(500 * time.Millisecond)
		setup.wantTexts(t, map[int32][]string{0: {"p0-0", "p0-10"}})
		// Switched on again, it goes on where it was.
		if _, err := setup.Workflows.Activate(context.Background(), setup.Tenant, "wf_kafka", setup.Catalogue); err != nil {
			t.Fatal(err)
		}
		setup.WaitFor("what was sent meanwhile", func() bool { return setup.Count(setup.Tenant) == 3 })
	})
}

func TestTwoTriggersInOneKafkaGroupShareTheTopic(t *testing.T) {
	kafkaSetups(t, func(t *testing.T, setup kafkaSetup) {
		topic, group := setup.cluster.Topic(6), kafkatest.Unique("group")
		credential := setup.credential(t)
		one := setup.Publish(setup.Tenant, "", kafkaNode(topic, group, credential, nil))
		other := setup.Publish(setup.Tenant, "", kafkaNode(topic, group, credential, nil))
		service := setup.start()
		setup.standing(group, topic)
		runsOf := func(id string) (count int) {
			for _, run := range setup.Runs(setup.Tenant) {
				if run.WorkflowID == id {
					count++
				}
			}
			return count
		}
		sent := 0
		setup.WaitFor("both to get messages", func() bool {
			for partition := range int32(6) {
				setup.cluster.Send(topic, partition, sent, 5)
			}
			sent += 5
			return runsOf(one.ID) > 0 && runsOf(other.ID) > 0
		})
		setup.WaitFor("every run", func() bool { return setup.Count(setup.Tenant) >= 6*sent })
		service.Close()
		if got := setup.Count(setup.Tenant); got != 6*sent {
			t.Errorf("%d runs of %d messages", got, 6*sent)
		}
	})
}

func TestAKafkaRecordThatIsTooLargeStaysInTheTopic(t *testing.T) {
	kafkaSetups(t, func(t *testing.T, setup kafkaSetup) {
		limited := func(options *consumer.Options) { options.MaxMessageBytes = 100_000 }
		topic, group := setup.cluster.Topic(1), kafkatest.Unique("group")
		setup.cluster.Send(topic, 0, 0, 2)
		setup.cluster.Produce(&kgo.Record{Topic: topic, Value: make([]byte, 100_001)})
		setup.cluster.Send(topic, 0, 3, 1)
		setup.Publish(setup.Tenant, "", kafkaNode(topic, group, setup.credential(t), map[string]any{"fromBeginning": true}))
		service := setup.start(limited)
		setup.WaitFor("the record in the log", func() bool {
			log := setup.Log.String()
			return strings.Contains(log, "partition 0: the record at offset 2 has 100001 bytes") && strings.Contains(log, topic) && strings.Contains(log, "webhook.max_body_bytes")
		})
		service.Close()
		if got := setup.cluster.Committed(group, topic, 0); got != 2 {
			t.Errorf("committed %d, want 2", got)
		}
		// Moved behind it, the group goes on.
		setup.cluster.Commit(group, topic, 0, 3)
		setup.start(limited)
		setup.WaitFor("the message behind it", func() bool { return setup.Count(setup.Tenant) == 3 })
		setup.wantTexts(t, map[int32][]string{0: {"p0-0", "p0-1", "p0-3"}})
	})
}

func TestKafkaWaitsWhileTheWorkspacesQueueIsFull(t *testing.T) {
	kafkaSetups(t, func(t *testing.T, setup kafkaSetup) {
		topic, group := setup.cluster.Topic(1), kafkatest.Unique("group")
		setup.Publish(setup.Tenant, "", kafkaNode(topic, group, setup.credential(t), nil))
		setup.start(func(options *consumer.Options) {
			options.AskQueueEvery, options.QueuePatience = 50*time.Millisecond, 500*time.Millisecond
		})
		setup.standing(group, topic)
		setup.cluster.Send(topic, 0, 0, 1)
		setup.WaitFor("the first run", func() bool { return len(setup.Runs(setup.Tenant)) == 1 })
		time.Sleep(100 * time.Millisecond)
		setup.cluster.Send(topic, 0, 1, 1)
		time.Sleep(time.Second)
		if got := setup.cluster.Committed(group, topic, 0); got != 1 || len(setup.Runs(setup.Tenant)) != 1 {
			t.Errorf("committed %d with %d runs, want the second message to wait", got, len(setup.Runs(setup.Tenant)))
		}
		if _, err := setup.Engine.Cancel(context.Background(), setup.Tenant, setup.Runs(setup.Tenant)[0].ID); err != nil {
			t.Fatal(err)
		}
		setup.WaitFor("the second run", func() bool { return len(setup.Runs(setup.Tenant)) == 2 })
	}, func(deps *engine.ServiceDeps) { deps.MaxQueuedPerTenant = 1 })
}

func TestTheKafkaTriggerReachesNoBrokerItMayNot(t *testing.T) {
	setup := newKafkaSetup(t, "sqlite")
	topic := setup.cluster.Topic(1)
	setup.Publish(setup.Tenant, "wf_kafka", kafkaNode(topic, "g", setup.credential(t), nil))
	allowed := setup.policy
	setup.policy = safehttp.DefaultPolicy()
	service := setup.start()
	setup.WaitFor("the refusal in the log", func() bool { return strings.Contains(setup.Log.String(), "resolved to 127.0.0.1") })
	setup.Shows("wf_kafka", false, triggerproblem.AddressNotAllowed)
	service.Close()
	setup.policy = allowed
	scoped := setup.Credential(setup.Tenant, credentials.Record{Name: "Scoped", Type: nodes.KafkaCredentialType, AllowedDomains: []string{"kafka.example.com"},
		Fields: map[string]string{"brokers": setup.cluster.Brokers, "ssl": "false"}})
	setup.Publish(setup.Tenant, "wf_kafka", kafkaNode(topic, "g", scoped.ID, nil))
	setup.start()
	setup.WaitFor("the scope in the log", func() bool { return strings.Contains(setup.Log.String(), "this credential is not allowed to reach") })
	setup.Shows("wf_kafka", false, triggerproblem.AddressNotAllowed)
}

func TestTheStateOfAKafkaTriggerIsShown(t *testing.T) {
	kafkaSetups(t, func(t *testing.T, setup kafkaSetup) {
		topic, group := setup.cluster.Topic(1), kafkatest.Unique("group")
		credential := setup.credential(t)
		setup.Publish(setup.Tenant, "wf_kafka", kafkaNode(topic+"-none", group, credential, nil))
		setup.start()
		setup.Shows("wf_kafka", false, triggerproblem.NotFound)
		setup.Publish(setup.Tenant, "wf_kafka", kafkaNode(topic, group, credential, nil))
		setup.Shows("wf_kafka", true, triggerproblem.None)
		// The broker's port speaks no TLS.
		if _, err := setup.Credentials.Update(context.Background(), setup.Tenant, credential, credentials.Record{
			Name: "Kafka", Type: nodes.KafkaCredentialType, Fields: map[string]string{"ssl": "true"},
		}); err != nil {
			t.Fatal(err)
		}
		setup.Shows("wf_kafka", false, triggerproblem.TLS)
	})
}

func TestKafkaConsumersLeaveNothingBehind(t *testing.T) {
	setup := newKafkaSetup(t, "sqlite")
	credential := setup.credential(t)
	topics := make([]string, 5)
	for index := range topics {
		topics[index] = setup.cluster.Topic(2)
		setup.Publish(setup.Tenant, "", kafkaNode(topics[index], kafkatest.Unique("group"), credential, map[string]any{"fromBeginning": true}))
		setup.cluster.Send(topics[index], 1, 0, 1)
	}
	before := runtime.NumGoroutine()
	service := setup.start()
	setup.WaitFor("the runs", func() bool { return setup.Count(setup.Tenant) == len(topics) })
	began := time.Now()
	service.Close()
	if took := time.Since(began); took > 10*time.Second {
		t.Errorf("stopping took %s", took)
	}
	setup.WaitFor("the goroutines to end", func() bool { return runtime.NumGoroutine() <= before })
}

// A restart needs a broker of the test's own: KILASFLOW_TEST_KAFKA_RESTART is
// the command that restarts it, such as "docker restart kafka".
func TestKafkaSurvivesARestartOfTheBroker(t *testing.T) {
	restart := strings.Fields(os.Getenv("KILASFLOW_TEST_KAFKA_RESTART"))
	if len(restart) == 0 {
		t.Skip("set KILASFLOW_TEST_KAFKA_RESTART to the command that restarts the broker")
	}
	kafkaSetups(t, func(t *testing.T, setup kafkaSetup) {
		const each = 3000
		topic, group := setup.cluster.Topic(2), kafkatest.Unique("group")
		want := map[int32][]string{}
		for partition := range int32(2) {
			setup.cluster.Send(topic, partition, 0, each)
			want[partition] = kafkatest.Numbered(partition, 0, each)
		}
		setup.Publish(setup.Tenant, "", kafkaNode(topic, group, setup.credential(t), map[string]any{"fromBeginning": true}))
		setup.start()
		setup.WaitFor("some runs", func() bool { return setup.Count(setup.Tenant) > 200 })
		if output, err := exec.Command(restart[0], restart[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("restart: %v %s", err, output)
		}
		for partition := range int32(2) {
			setup.cluster.Send(topic, partition, each, 10)
			want[partition] = kafkatest.Numbered(partition, 0, each+10)
		}
		// As long as it takes, while there are more and more of them.
		for stored := 0; stored < 2*(each+10); stored = setup.Count(setup.Tenant) {
			setup.WaitFor("more runs", func() bool { return setup.Count(setup.Tenant) > stored })
		}
		setup.wantTexts(t, want)
	})
}
