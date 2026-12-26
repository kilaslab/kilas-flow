package kafkaclient

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"

	"github.com/kilaslab/kilas-flow/internal/kafkaclient/kafkatest"
)

func TestEveryRecordIsStoredOnceAndInOrderOfItsPartition(t *testing.T) {
	t.Parallel()
	onClusters(t, func(t *testing.T, on *cluster) {
		topic, group := on.Topic(4), kafkatest.Unique("group")
		taker := newTaker()
		running := begin(t, on.settings(), Subscription{Topic: topic, Group: group, FromBeginning: true}, taker.store)
		for round := range 5 {
			for partition := range int32(4) {
				on.Send(topic, partition, round*200, 200)
			}
		}
		kafkatest.Eventually(t, "4000 records", func() bool { return taker.count() >= 4000 })
		running.stop()
		for partition := range int32(4) {
			if got := taker.of(partition); !slices.Equal(got, kafkatest.Numbered(partition, 0, 1000)) {
				t.Errorf("partition %d: %d records, or out of order", partition, len(got))
			}
			if got := on.Committed(group, topic, partition); got != 1000 {
				t.Errorf("partition %d: committed offset %d, want 1000", partition, got)
			}
		}
	})
}

func TestAStoreThatFailsLeavesItsRecordAndTheOnesAfterItWithTheBroker(t *testing.T) {
	t.Parallel()
	onClusters(t, func(t *testing.T, on *cluster) {
		topic, group := on.Topic(2), kafkatest.Unique("group")
		on.Send(topic, 0, 0, 50)
		on.Send(topic, 1, 0, 50)
		subscription := Subscription{Topic: topic, Group: group, FromBeginning: true}
		first := newTaker()
		first.before = func(record *kgo.Record) error {
			if string(record.Value) == "p0-20" {
				return errStop
			}
			return nil
		}
		if err := begin(t, on.settings(), subscription, first.store).failed(); !errors.Is(err, errStop) {
			t.Fatalf("Consume = %v, want the store's error", err)
		}
		if got := on.Committed(group, topic, 0); got != 20 {
			t.Fatalf("committed offset of the partition that failed = %d, want 20", got)
		}
		second := newTaker()
		running := begin(t, on.settings(), subscription, second.store)
		kafkatest.Eventually(t, "the rest", func() bool { return first.count()+second.count() >= 100 })
		running.stop()
		for partition := range int32(2) {
			if got := append(first.of(partition), second.of(partition)...); !slices.Equal(got, kafkatest.Numbered(partition, 0, 50)) {
				t.Errorf("partition %d: %v", partition, got)
			}
		}
	})
}

func TestANewGroupBeginsWithTheNextMessageAndNeverSkipsOne(t *testing.T) {
	t.Parallel()
	onClusters(t, func(t *testing.T, on *cluster) {
		topic, group := on.Topic(3), kafkatest.Unique("group")
		on.Send(topic, 0, 0, 10)
		subscription := Subscription{Topic: topic, Group: group}

		// It stands, and goes away before it has seen a single message.
		begin(t, on.settings(), subscription, newTaker().store).up().stop()
		for partition, want := range []int64{10, 0, 0} {
			if got := on.Committed(group, topic, int32(partition)); got != want {
				t.Fatalf("partition %d begins at %d, want %d", partition, got, want)
			}
		}
		// Sent while nobody was there.
		on.Send(topic, 0, 10, 5)
		on.Send(topic, 1, 0, 5)
		taker := newTaker()
		running := begin(t, on.settings(), subscription, taker.store)
		kafkatest.Eventually(t, "10 records", func() bool { return taker.count() >= 10 })
		running.stop()
		if got := taker.of(0); !slices.Equal(got, kafkatest.Numbered(0, 10, 5)) {
			t.Errorf("partition 0: %v, want what came after the trigger stood", got)
		}
		if got := taker.of(1); !slices.Equal(got, kafkatest.Numbered(1, 0, 5)) {
			t.Errorf("partition 1: %v", got)
		}
	})
}

func TestAGroupInUseIsJoinedAtItsOffsetsAndANewOneInUseAtTheNextMessage(t *testing.T) {
	t.Parallel()
	onClusters(t, func(t *testing.T, on *cluster) {
		topic, group := on.Topic(2), kafkatest.Unique("group")
		on.Send(topic, 0, 0, 7)
		on.Send(topic, 1, 0, 7)
		// Another program is in the group and has never committed anything, so
		// nobody else may write the group's offsets.
		other, err := kgo.NewClient(kgo.SeedBrokers(strings.Split(on.Brokers, ",")...), kgo.ConsumerGroup(group), kgo.ConsumeTopics(topic),
			kgo.DisableAutoCommit(), kgo.Balancers(kgo.RangeBalancer()))
		if err != nil {
			t.Fatal(err)
		}
		defer other.Close()
		if other.PollRecords(context.Background(), 1).NumRecords() == 0 {
			t.Fatal("the other member got nothing")
		}
		taker := newTaker()
		running := begin(t, on.settings(), Subscription{Topic: topic, Group: group}, taker.store).up()
		other.Close()
		// It has both partitions now, one of them only since the other left.
		kafkatest.Eventually(t, "both partitions", func() bool {
			return on.Committed(group, topic, 0) == 7 && on.Committed(group, topic, 1) == 7
		})
		on.Send(topic, 0, 7, 3)
		on.Send(topic, 1, 7, 3)
		kafkatest.Eventually(t, "6 records", func() bool { return taker.count() >= 6 })
		running.stop()
		for partition := range int32(2) {
			if got := taker.of(partition); !slices.Equal(got, kafkatest.Numbered(partition, 7, 3)) {
				t.Errorf("partition %d: %v", partition, got)
			}
		}
	})
}

func TestAPartitionAddedLaterIsReadFromItsBeginning(t *testing.T) {
	t.Parallel()
	onClusters(t, func(t *testing.T, on *cluster) {
		topic, group := on.Topic(1), kafkatest.Unique("group")
		on.Send(topic, 0, 0, 3)
		subscription := Subscription{Topic: topic, Group: group}
		begin(t, on.settings(), subscription, newTaker().store).up().stop()
		on.AddPartitions(topic, 2)
		kafkatest.Eventually(t, "the new partition", func() bool {
			found, err := describeTopic(context.Background(), on.Admin, topic)
			if err != nil || len(found.partitions) != 2 {
				return false
			}
			_, lost, err := offsetsAt(context.Background(), on.Admin, topic, all(found.partitions, newestOffset))
			return err == nil && len(lost) == 0
		})
		newCluster(t, on.Brokers).Send(topic, 1, 0, 4)
		taker := newTaker()
		running := begin(t, on.settings(), subscription, taker.store)
		kafkatest.Eventually(t, "4 records", func() bool { return taker.count() >= 4 })
		running.stop()
		if got := taker.of(1); !slices.Equal(got, kafkatest.Numbered(1, 0, 4)) {
			t.Errorf("the new partition gave %v", got)
		}
		if got := taker.of(0); len(got) != 0 {
			t.Errorf("the old partition gave %v again", got)
		}
	})
}

// Members come and go while records flow. No record is skipped, none is stored
// for a partition after another member began with it, and a record is stored
// twice only when its offset could not be committed in time.
func TestMembersShareTheTopicAndNothingIsLostWhenTheyComeAndGo(t *testing.T) {
	t.Parallel()
	onClusters(t, func(t *testing.T, on *cluster) {
		topic, group := on.Topic(6), kafkatest.Unique("group")
		// Most of it is there from the start and takes seconds to store, so that
		// a member always has records in hand when its partitions move.
		const each, backlog = 1600, 1200
		for partition := range int32(6) {
			on.Send(topic, partition, 0, backlog)
		}
		subscription := Subscription{Topic: topic, Group: group, FromBeginning: true}

		var mu sync.Mutex
		highest := map[int32]int64{}
		repeats, total := 0, 0
		slow := func(member string) func(context.Context, *kgo.Record) error {
			return func(_ context.Context, record *kgo.Record) error {
				time.Sleep(4 * time.Millisecond)
				mu.Lock()
				defer mu.Unlock()
				next, known := highest[record.Partition]
				switch {
				case !known && record.Offset != 0, known && record.Offset > next+1:
					t.Errorf("%s got offset %d of partition %d after %d", member, record.Offset, record.Partition, next)
				case known && record.Offset <= next:
					repeats++
				default:
					highest[record.Partition] = record.Offset
					total++
				}
				return nil
			}
		}
		first := begin(t, on.settings(), subscription, slow("first")).up()
		go func() {
			for round := range 20 {
				records := []*kgo.Record{}
				for partition := range int32(6) {
					for number := range (each - backlog) / 20 {
						records = append(records, &kgo.Record{Topic: topic, Partition: partition, Value: fmt.Appendf(nil, "%d", round*20+number)})
					}
				}
				_ = on.Admin.ProduceSync(context.Background(), records...)
				time.Sleep(50 * time.Millisecond)
			}
		}()
		second := begin(t, on.settings(), subscription, slow("second")).up()
		third := begin(t, on.settings(), subscription, slow("third")).up()
		second.stop()
		fourth := begin(t, on.settings(), subscription, slow("fourth")).up()
		first.stop()
		kafkatest.Eventually(t, "every record", func() bool {
			mu.Lock()
			defer mu.Unlock()
			return total == 6*each
		})
		third.stop()
		fourth.stop()
		if repeats != 0 {
			t.Errorf("%d records were stored twice although every member left in order", repeats)
		}
		for partition := range int32(6) {
			if got := on.Committed(group, topic, partition); got != each {
				t.Errorf("partition %d: committed %d, want %d", partition, got, each)
			}
		}
	})
}

// A full queue holds one record for a long time. The member must stay in the
// group meanwhile, and a member that joins must wait for that record.
func TestARecordThatTakesLongerThanTheSessionIsStoredOnce(t *testing.T) {
	t.Parallel()
	onClusters(t, func(t *testing.T, on *cluster) {
		topic, group := on.Topic(2), kafkatest.Unique("group")
		on.Send(topic, 0, 0, 1)
		on.Send(topic, 1, 0, 1)
		// The shortest session a broker allows.
		pace := defaultTiming
		pace.session = 6 * time.Second
		var holding, stored atomic.Int32
		store := func(context.Context, *kgo.Record) error {
			holding.Add(1)
			time.Sleep(9 * time.Second)
			stored.Add(1)
			return nil
		}
		subscription := Subscription{Topic: topic, Group: group, FromBeginning: true}
		first := begin(t, on.settings(), subscription, store, pace).up()
		kafkatest.Eventually(t, "a record in hand", func() bool { return holding.Load() > 0 })
		second := begin(t, on.settings(), subscription, store, pace).up()
		kafkatest.Eventually(t, "both records", func() bool { return stored.Load() >= 2 })
		first.stop()
		second.stop()
		if holding.Load() != 2 {
			t.Errorf("the store was given a record %d times, want each of the two once", holding.Load())
		}
	})
}

func TestARecordStoredBeforeTheClientDiedComesAgain(t *testing.T) {
	t.Parallel()
	onClusters(t, func(t *testing.T, on *cluster) {
		topic, group := on.Topic(1), kafkatest.Unique("group")
		on.Send(topic, 0, 0, 5)
		subscription := Subscription{Topic: topic, Group: group, FromBeginning: true}
		first := newTaker()
		// The process is gone between storing the records and their commit.
		first.before = func(record *kgo.Record) error {
			if record.Offset == 3 {
				return errStop
			}
			return nil
		}
		dying, err := prepareAndDie(on, subscription, first.store)
		if !errors.Is(err, errStop) {
			t.Fatalf("the first client ended with %v", err)
		}
		dying.Close()
		if got := on.Committed(group, topic, 0); got != 0 {
			t.Fatalf("committed %d although the client died", got)
		}
		second := newTaker()
		running := begin(t, on.settings(), subscription, second.store)
		kafkatest.Eventually(t, "all five", func() bool { return second.count() >= 5 })
		running.stop()
		if got := second.of(0); !slices.Equal(got, kafkatest.Numbered(0, 0, 5)) {
			t.Errorf("after the crash came %v", got)
		}
	})
}

// prepareAndDie runs a member that stores and never commits.
func prepareAndDie(on *cluster, subscription Subscription, store func(context.Context, *kgo.Record) error) (*kgo.Client, error) {
	settings := on.settings()
	settings.Logger = slog.New(slog.DiscardHandler)
	begin, err := prepare(context.Background(), settings, subscription)
	if err != nil {
		return nil, err
	}
	ctx, end := context.WithCancelCause(context.Background())
	defer end(nil)
	m := newMember(settings, subscription, begin, store, defaultTiming, end)
	if err := m.join(ctx); err != nil {
		return nil, err
	}
	for ctx.Err() == nil {
		m.poll(ctx, time.Second)
		m.mu.Lock()
		m.storeRound(ctx)
		m.mu.Unlock()
	}
	m.mu.Lock()
	clear(m.stored)
	m.mu.Unlock()
	return m.client.Client, context.Cause(ctx)
}

func TestATopicThatIsMissingDeletedOrCreatedAgainEndsTheSubscription(t *testing.T) {
	t.Parallel()
	onClusters(t, func(t *testing.T, on *cluster) {
		name, group := kafkatest.Unique("topic"), kafkatest.Unique("group")
		pace := timing{check: 300 * time.Millisecond, patience: time.Minute, session: defaultTiming.session}
		subscription := Subscription{Topic: name, Group: group, FromBeginning: true}
		err := begin(t, on.settings(), subscription, newTaker().store).failed()
		var missing *TopicError
		if !errors.As(err, &missing) || !strings.Contains(err.Error(), name) || !strings.Contains(err.Error(), "does not exist") {
			t.Fatalf("a missing topic: %v", err)
		}
		if _, err := describeTopic(context.Background(), on.Admin, name); err == nil {
			t.Fatal("asking for the topic created it")
		}

		on.Create(name, 1)
		on.Send(name, 0, 0, 3)
		first := newTaker()
		running := begin(t, on.settings(), subscription, first.store, pace).up()
		kafkatest.Eventually(t, "3 records", func() bool { return first.count() == 3 })
		on.Remove(name)
		if err := running.failed(); !errors.As(err, &missing) {
			t.Fatalf("a deleted topic: %v", err)
		}

		on.Create(name, 1)
		t.Cleanup(func() { on.Remove(name) })
		on.Admin.PurgeTopicsFromClient(name)
		on.Send(name, 0, 100, 2)
		second := newTaker()
		running = begin(t, on.settings(), subscription, second.store, pace).up()
		kafkatest.Eventually(t, "the new topic's records", func() bool { return second.count() == 2 })
		if got := second.offsets[0]; !slices.Equal(got, []int64{0, 1}) {
			t.Errorf("offsets of the new topic: %v", got)
		}

		// Deleted and created again between two looks at it.
		on.Remove(name)
		on.Create(name, 1)
		if err := running.failed(); !errors.As(err, &missing) {
			t.Fatalf("a topic created again: %v", err)
		}
	})
}

func TestCompactedAndTransactionalTopicsAreReadThroughTheirGaps(t *testing.T) {
	t.Parallel()
	onClusters(t, func(t *testing.T, on *cluster) {
		topic, group := on.Topic(1), kafkatest.Unique("group")
		writer, err := kgo.NewClient(kgo.SeedBrokers(strings.Split(on.Brokers, ",")...), kgo.TransactionalID(kafkatest.Unique("txn")), kgo.DefaultProduceTopic(topic))
		if err != nil {
			t.Fatal(err)
		}
		defer writer.Close()
		transaction := func(text string, outcome kgo.TransactionEndTry) {
			t.Helper()
			if err := writer.BeginTransaction(); err != nil {
				t.Fatal(err)
			}
			if err := writer.ProduceSync(context.Background(), &kgo.Record{Value: []byte(text)}).FirstErr(); err != nil {
				t.Fatal(err)
			}
			if err := writer.EndTransaction(context.Background(), outcome); err != nil {
				t.Fatal(err)
			}
		}
		transaction("one", kgo.TryCommit)
		for range 5 {
			transaction("taken back", kgo.TryAbort)
		}
		transaction("two", kgo.TryCommit)
		transaction("taken back", kgo.TryAbort)
		taker := newTaker()
		subscription := Subscription{Topic: topic, Group: group, FromBeginning: true}
		running := begin(t, on.settings(), subscription, taker.store)
		kafkatest.Eventually(t, "two records", func() bool { return taker.count() >= 2 })
		transaction("three", kgo.TryCommit)
		kafkatest.Eventually(t, "the third", func() bool { return taker.count() >= 3 })
		running.stop()
		if got := taker.of(0); !slices.Equal(got, []string{"one", "two", "three"}) {
			t.Errorf("records = %v", got)
		}
		// What follows the last record is only the end of its transaction.
		again := newTaker()
		running = begin(t, on.settings(), subscription, again.store).up()
		transaction("four", kgo.TryCommit)
		kafkatest.Eventually(t, "the fourth", func() bool { return again.count() >= 1 })
		running.stop()
		if got := again.of(0); !slices.Equal(got, []string{"four"}) {
			t.Errorf("records after a restart = %v", got)
		}
	})
}

func TestACompactedTopicIsReadThroughItsGaps(t *testing.T) {
	t.Parallel()
	fake := startFake(t, kfake.NumBrokers(1))
	on := newCluster(t, strings.Join(fake.ListenAddrs(), ","))
	topic, group := on.Topic(1, "cleanup.policy", "compact", "min.compaction.lag.ms", "0"), kafkatest.Unique("group")
	keyed := func(key, value string) *kgo.Record {
		return &kgo.Record{Topic: topic, Key: []byte(key), Value: []byte(value)}
	}
	for round := range 20 {
		on.Produce(keyed("a", fmt.Sprint("a", round)), keyed("b", fmt.Sprint("b", round)))
	}
	on.Produce(keyed("c", "c"))
	fake.Compact()
	taker := newTaker()
	running := begin(t, on.settings(), Subscription{Topic: topic, Group: group, FromBeginning: true}, taker.store)
	kafkatest.Eventually(t, "the last record", func() bool { return slices.Contains(taker.of(0), "c") })
	if got := taker.count(); got >= 41 {
		t.Fatalf("%d records: nothing was compacted, so nothing was tested", got)
	}
	on.Produce(keyed("d", "d"))
	kafkatest.Eventually(t, "a record after the gaps", func() bool { return slices.Contains(taker.of(0), "d") })
	running.stop()
	if got := on.Committed(group, topic, 0); got != 42 {
		t.Errorf("committed %d, want 42", got)
	}
}

// Consume is back within seconds of its end, whatever it was at, and leaves no
// member behind that the group would wait for or give partitions to.
func TestConsumeComesBackSoonFromEveryPhase(t *testing.T) {
	t.Parallel()
	const soon = 9 * time.Second
	onClusters(t, func(t *testing.T, on *cluster) {
		members := func(t *testing.T, on *cluster, group string) int {
			t.Helper()
			request := kmsg.NewPtrDescribeGroupsRequest()
			request.Groups = []string{group}
			response, err := request.RequestWith(context.Background(), on.Admin)
			if err != nil {
				t.Fatal(err)
			}
			return len(response.Groups[0].Members)
		}
		for name, phase := range map[string]struct {
			// others is how many members stay.
			others int
			begin  func(t *testing.T, on *cluster, subscription Subscription) *consuming
		}{
			"joining a group whose other member is busy": {1, func(t *testing.T, on *cluster, subscription Subscription) *consuming {
				// It polled, and does not come back to join again.
				on.member(subscription.Topic, subscription.Group, kgo.BlockRebalanceOnPoll(), kgo.RebalanceTimeout(5*time.Minute))
				running := begin(t, on.settings(), subscription, newTaker().store)
				kafkatest.Eventually(t, "the join", func() bool { return members(t, on, subscription.Group) == 2 })
				time.Sleep(200 * time.Millisecond)
				return running
			}},
			"standing": {0, func(t *testing.T, on *cluster, subscription Subscription) *consuming {
				return begin(t, on.settings(), subscription, newTaker().store).up()
			}},
			"storing": {0, func(t *testing.T, on *cluster, subscription Subscription) *consuming {
				storing := make(chan struct{})
				store := func(ctx context.Context, _ *kgo.Record) error {
					close(storing)
					<-ctx.Done()
					return ctx.Err()
				}
				running := begin(t, on.settings(), subscription, store).up()
				on.Send(subscription.Topic, 0, 0, 2)
				<-storing
				return running
			}},
			"another member joining while a record is stored": {1, func(t *testing.T, on *cluster, subscription Subscription) *consuming {
				storing := make(chan struct{})
				store := func(ctx context.Context, _ *kgo.Record) error {
					close(storing)
					<-ctx.Done()
					return ctx.Err()
				}
				running := begin(t, on.settings(), subscription, store).up()
				on.Send(subscription.Topic, 0, 0, 1)
				<-storing
				other := begin(t, on.settings(), subscription, newTaker().store)
				kafkatest.Eventually(t, "the other to join", func() bool { return members(t, on, subscription.Group) == 2 })
				t.Cleanup(func() { other.up().stop() })
				return running
			}},
		} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				on := newCluster(t, on.Brokers)
				subscription := Subscription{Topic: on.Topic(2), Group: kafkatest.Unique("group")}
				running := phase.begin(t, on, subscription)
				began := time.Now()
				running.stop()
				if took := time.Since(began); took > soon {
					t.Errorf("Consume came back after %s", took)
				}
				if got := members(t, on, subscription.Group); got != phase.others {
					t.Errorf("%d members are left, want %d", got, phase.others)
				}
			})
		}
	})
}

// The same with a cluster that takes every connection and answers nothing, from
// the first question on or once the subscription stands.
func TestConsumeComesBackSoonFromASilentCluster(t *testing.T) {
	t.Parallel()
	for name, later := range map[string]bool{"from the start": false, "later": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fake := startFake(t)
			on := newCluster(t, strings.Join(fake.ListenAddrs(), ","))
			topic := on.Topic(1)
			silence := make(chan struct{})
			t.Cleanup(sync.OnceFunc(func() { close(silence) }))
			hush := func() {
				fake.Control(func(kmsg.Request) (kmsg.Response, error, bool) {
					fake.KeepControl()
					fake.SleepControl(func() { <-silence })
					return nil, nil, false
				})
			}
			if !later {
				hush()
			}
			running := begin(t, on.settings(), Subscription{Topic: topic, Group: "g"}, newTaker().store)
			if later {
				running.up()
				hush()
			}
			time.Sleep(time.Second)
			began := time.Now()
			running.stop()
			if took := time.Since(began); took > 9*time.Second {
				t.Errorf("Consume came back after %s", took)
			}
		})
	}
}
