// Package kafkatest prepares topics on a Kafka cluster for tests, and looks at
// what a consumer left there.
package kafkatest

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"fmt"
	"hash"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
)

// Cluster is a cluster a test writes to.
type Cluster struct {
	T testing.TB
	// Brokers is the list as a credential holds it.
	Brokers string
	Admin   *kgo.Client
}

// Start uses the broker KILASFLOW_TEST_KAFKA_BROKERS names, which has to take
// clients without a login, and skips the test without one.
func Start(t testing.TB) *Cluster {
	t.Helper()
	brokers := os.Getenv("KILASFLOW_TEST_KAFKA_BROKERS")
	if brokers == "" {
		t.Skip("set KILASFLOW_TEST_KAFKA_BROKERS to run this against a broker")
	}
	return Open(t, brokers)
}

// Open connects to a cluster. Its client writes to the partition a record names,
// uncompressed unless an option says otherwise.
func Open(t testing.TB, brokers string, options ...kgo.Opt) *Cluster {
	t.Helper()
	admin, err := kgo.NewClient(append([]kgo.Opt{
		kgo.SeedBrokers(strings.Split(brokers, ",")...), kgo.RecordPartitioner(kgo.ManualPartitioner()),
		kgo.ProducerBatchMaxBytes(30 << 20), kgo.MetadataMinAge(50 * time.Millisecond), kgo.ProducerBatchCompression(kgo.NoCompression()),
	}, options...)...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	return &Cluster{T: t, Brokers: brokers, Admin: admin}
}

// Unique is a name no other test uses.
func Unique(name string) string {
	return name + "-" + strings.ToLower(rand.Text()[:10])
}

// Topic creates one of a new name and removes it when the test ends. The
// configs are names and values in turn.
func (cluster *Cluster) Topic(partitions int32, configs ...string) string {
	cluster.T.Helper()
	name := Unique("topic")
	cluster.Create(name, partitions, configs...)
	cluster.T.Cleanup(func() { cluster.Remove(name) })
	return name
}

// Create makes a topic and waits until it can be used.
func (cluster *Cluster) Create(name string, partitions int32, configs ...string) {
	cluster.T.Helper()
	request := kmsg.NewPtrCreateTopicsRequest()
	topic := kmsg.NewCreateTopicsRequestTopic()
	topic.Topic, topic.NumPartitions, topic.ReplicationFactor = name, partitions, 1
	for index := 0; index < len(configs); index += 2 {
		config := kmsg.NewCreateTopicsRequestTopicConfig()
		config.Name, config.Value = configs[index], &configs[index+1]
		topic.Configs = append(topic.Configs, config)
	}
	request.Topics = append(request.Topics, topic)
	// A topic that was just deleted is still going for a moment.
	Eventually(cluster.T, "create "+name, func() bool {
		response, err := request.RequestWith(context.Background(), cluster.Admin)
		return err == nil && kerr.ErrorForCode(response.Topics[0].ErrorCode) == nil
	})
	cluster.waitForPartitions(name, partitions)
}

// waitForPartitions waits until every partition has a leader that knows it.
func (cluster *Cluster) waitForPartitions(name string, partitions int32) {
	cluster.T.Helper()
	Eventually(cluster.T, "see "+name, func() bool {
		request := kmsg.NewPtrListOffsetsRequest()
		request.ReplicaID = -1
		topic := kmsg.NewListOffsetsRequestTopic()
		topic.Topic = name
		for number := range partitions {
			partition := kmsg.NewListOffsetsRequestTopicPartition()
			partition.Partition, partition.Timestamp = number, -1
			topic.Partitions = append(topic.Partitions, partition)
		}
		request.Topics = append(request.Topics, topic)
		response, err := request.RequestWith(context.Background(), cluster.Admin)
		if err != nil {
			return false
		}
		ready := int32(0)
		for _, topic := range response.Topics {
			for _, partition := range topic.Partitions {
				if partition.ErrorCode == 0 {
					ready++
				}
			}
		}
		return ready == partitions
	})
}

// Remove deletes a topic.
func (cluster *Cluster) Remove(name string) {
	request := kmsg.NewPtrDeleteTopicsRequest()
	request.TopicNames = []string{name}
	topic := kmsg.NewDeleteTopicsRequestTopic()
	topic.Topic = &name
	request.Topics = append(request.Topics, topic)
	_, _ = request.RequestWith(context.Background(), cluster.Admin)
	cluster.Admin.PurgeTopicsFromClient(name)
}

// AddPartitions grows a topic.
func (cluster *Cluster) AddPartitions(name string, count int32) {
	cluster.T.Helper()
	request := kmsg.NewPtrCreatePartitionsRequest()
	topic := kmsg.NewCreatePartitionsRequestTopic()
	topic.Topic, topic.Count = name, count
	request.Topics = append(request.Topics, topic)
	response, err := request.RequestWith(context.Background(), cluster.Admin)
	if err == nil {
		err = kerr.ErrorForCode(response.Topics[0].ErrorCode)
	}
	if err != nil {
		cluster.T.Fatal(err)
	}
	cluster.waitForPartitions(name, count)
	cluster.Admin.PurgeTopicsFromClient(name)
}

// Send writes count texts to one partition, numbered from from on.
func (cluster *Cluster) Send(topic string, partition int32, from, count int) {
	cluster.T.Helper()
	records := make([]*kgo.Record, 0, count)
	for _, text := range Numbered(partition, from, count) {
		records = append(records, &kgo.Record{Topic: topic, Partition: partition, Value: []byte(text)})
	}
	cluster.Produce(records...)
}

// Numbered are the texts Send writes.
func Numbered(partition int32, from, count int) []string {
	texts := make([]string, 0, count)
	for number := from; number < from+count; number++ {
		texts = append(texts, fmt.Sprintf("p%d-%d", partition, number))
	}
	return texts
}

// Produce writes records and waits until the cluster has them.
func (cluster *Cluster) Produce(records ...*kgo.Record) {
	cluster.T.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := cluster.Admin.ProduceSync(ctx, records...).FirstErr(); err != nil {
		cluster.T.Fatalf("produce: %v", err)
	}
}

// Committed is a group's offset for a partition, -1 for none.
func (cluster *Cluster) Committed(group, topic string, partition int32) int64 {
	cluster.T.Helper()
	request := kmsg.NewPtrOffsetFetchRequest()
	request.Group = group
	wanted := kmsg.NewOffsetFetchRequestTopic()
	wanted.Topic, wanted.Partitions = topic, []int32{partition}
	request.Topics = append(request.Topics, wanted)
	response, err := request.RequestWith(context.Background(), cluster.Admin)
	if err != nil || len(response.Topics) != 1 || len(response.Topics[0].Partitions) != 1 {
		cluster.T.Fatalf("offset of %s: %+v (%v)", group, response, err)
	}
	return response.Topics[0].Partitions[0].Offset
}

// Commit moves a group nobody is in, as an administrator does.
func (cluster *Cluster) Commit(group, topic string, partition int32, offset int64) {
	cluster.T.Helper()
	request := kmsg.NewPtrOffsetCommitRequest()
	request.Group, request.Generation = group, -1
	moved := kmsg.NewOffsetCommitRequestTopic()
	moved.Topic = topic
	place := kmsg.NewOffsetCommitRequestTopicPartition()
	place.Partition, place.Offset = partition, offset
	moved.Partitions = append(moved.Partitions, place)
	request.Topics = append(request.Topics, moved)
	response, err := request.RequestWith(context.Background(), cluster.Admin)
	if err == nil {
		err = kerr.ErrorForCode(response.Topics[0].Partitions[0].ErrorCode)
	}
	if err != nil {
		cluster.T.Fatalf("move %s: %v", group, err)
	}
}

// AddUser gives the cluster a SCRAM login for the mechanism of so many bits.
func (cluster *Cluster) AddUser(user, password string, bits int) {
	cluster.T.Helper()
	request := kmsg.NewPtrAlterUserSCRAMCredentialsRequest()
	upsertion := kmsg.NewAlterUserSCRAMCredentialsRequestUpsertion()
	upsertion.Name, upsertion.Mechanism, upsertion.Iterations = user, 1, 4096
	upsertion.Salt = []byte("salt-of-this-test")
	digest := func() hash.Hash { return sha256.New() }
	if bits == 512 {
		upsertion.Mechanism, digest = 2, func() hash.Hash { return sha512.New() }
	}
	salted, err := pbkdf2.Key(digest, password, upsertion.Salt, int(upsertion.Iterations), bits/8)
	if err != nil {
		cluster.T.Fatal(err)
	}
	upsertion.SaltedPassword = salted
	request.Upsertions = append(request.Upsertions, upsertion)
	response, err := request.RequestWith(context.Background(), cluster.Admin)
	if err == nil {
		err = kerr.ErrorForCode(response.Results[0].ErrorCode)
	}
	if err != nil {
		cluster.T.Fatal(err)
	}
}

// Eventually waits for something that takes a moment, and a long one on a slow
// machine.
func Eventually(t testing.TB, what string, holds func() bool) {
	t.Helper()
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if holds() {
			return
		}
	}
	t.Fatalf("waited a minute: %s", what)
}
