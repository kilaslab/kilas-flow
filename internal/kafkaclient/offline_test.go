package kafkaclient

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"

	"github.com/kilaslab/kilas-flow/internal/kafkaclient/kafkatest"
)

// downCluster is a cluster in memory that can take the leader of a partition
// away, as when the one broker that keeps the partition is down.
type downCluster struct {
	*cluster
	fake *kfake.Cluster
}

func newDownCluster(t *testing.T) *downCluster {
	t.Helper()
	fake := startFake(t)
	return &downCluster{newCluster(t, strings.Join(fake.ListenAddrs(), ",")), fake}
}

// down leaves partitions without a leader until up is called.
func (on *downCluster) down(topic string, partitions ...int32) (up func()) {
	var faults []kfake.Fault
	for _, key := range []kmsg.Key{kmsg.Metadata, kmsg.ListOffsets, kmsg.Fetch, kmsg.Produce, kmsg.OffsetForLeaderEpoch} {
		faults = append(faults, kfake.Fault{Keys: []kmsg.Key{key}, Topic: topic, Partitions: partitions, Err: kerr.LeaderNotAvailable, Count: -1})
	}
	return on.fake.Fault(faults...).Remove
}

// quick sees soon that a leader came or went.
var quick = timing{check: 200 * time.Millisecond, patience: 2 * time.Minute, session: 20 * time.Second, discover: 5 * time.Second}

func (taker *taker) has(partition int32, first, count int) func() bool {
	return func() bool { return slices.Equal(taker.of(partition), kafkatest.Numbered(partition, first, count)) }
}

// One partition of three has no leader when the trigger starts. The others are
// consumed at once, and it is read, from where it should be, when its broker is
// back.
func TestATriggerStartsWithoutThePartitionsThatHaveNoLeader(t *testing.T) {
	t.Parallel()
	const old, new = 10, 5
	for name, test := range map[string]struct {
		before        moved
		fromBeginning bool
		// want is the first record the trigger is to get of the partition that
		// was down.
		want int
	}{
		"a new group":                                   {nil, false, old},
		"a new group, from the beginning":               {nil, true, 0},
		"a group with an offset for it":                 {moved{1: 4}, false, 4},
		"a group with an offset for the others":         {moved{0: old, 2: old}, false, old},
		"the same, from the beginning":                  {moved{0: old, 2: old}, true, 0},
		"a group whose offset for it is its last place": {moved{1: old}, false, old},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			on := newDownCluster(t)
			topic, group := on.Topic(3), kafkatest.Unique("group")
			for partition := range int32(3) {
				on.Send(topic, partition, 0, old)
			}
			for partition, offset := range test.before {
				on.Commit(group, topic, partition, offset)
			}
			time.Sleep(5 * time.Millisecond)
			up := on.down(topic, 1)

			taker := newTaker()
			var mu sync.Mutex
			var told []string
			running := begin(t, on.settings(), Subscription{Topic: topic, Group: group, FromBeginning: test.fromBeginning, Offline: func(partitions []int32) {
				mu.Lock()
				defer mu.Unlock()
				told = append(told, fmt.Sprint(partitions))
			}}, taker.store, quick).up()
			first := old
			if test.fromBeginning && test.before[0] == 0 {
				first = 0
			}
			for _, partition := range []int32{0, 2} {
				on.Send(topic, partition, old, new)
			}
			for _, partition := range []int32{0, 2} {
				kafkatest.Eventually(t, fmt.Sprintf("the records of partition %d", partition), taker.has(partition, first, old+new-first))
			}
			if got := taker.of(1); len(got) > 0 {
				t.Fatalf("a partition without a leader gave %v", got)
			}
			up()
			newCluster(t, on.Brokers).Send(topic, 1, old, new)
			kafkatest.Eventually(t, "the records of the partition that was down", taker.has(1, test.want, old+new-test.want))
			kafkatest.Eventually(t, "both changes to be told", func() bool {
				mu.Lock()
				defer mu.Unlock()
				return slices.Equal(told, []string{"[1]", "[]"})
			})
			running.stop()
			if got := on.Committed(group, topic, 1); got != old+new {
				t.Errorf("committed %d for the partition that was down, want %d", got, old+new)
			}
		})
	}
}

// The trigger stood while the partition was down, and is down itself when the
// partition comes back and gets messages. They were sent to a trigger that was
// there, so the next start reads them, and none from before.
func TestAPartitionThatCameBackWhileTheTriggerWasAwayLosesNothing(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		restarts int
		// before is what another program left in the group. With an offset for
		// every partition but the one that is down, nothing has to be committed
		// but the moment itself.
		before moved
	}{
		"after one start":                             {0, nil},
		"after three starts":                          {2, nil},
		"in a group with an offset for the other":     {0, moved{0: 0}},
		"in the same group, after three quiet starts": {-2, moved{0: 0}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			on := newDownCluster(t)
			topic, group := on.Topic(2), kafkatest.Unique("group")
			on.Send(topic, 1, 0, 10)
			for partition, offset := range test.before {
				on.Commit(group, topic, partition, offset)
			}
			time.Sleep(5 * time.Millisecond)
			up := on.down(topic, 1)
			subscription := Subscription{Topic: topic, Group: group}
			begin(t, on.settings(), subscription, newTaker().store, quick).up().stop()
			for range -test.restarts {
				begin(t, on.settings(), subscription, newTaker().store, quick).up().stop()
			}
			for round := range test.restarts {
				on.Send(topic, 0, round, 1)
				taker := newTaker()
				running := begin(t, on.settings(), subscription, taker.store, quick)
				kafkatest.Eventually(t, "a record of the other partition", taker.has(0, round, 1))
				running.stop()
			}
			up()
			later := newCluster(t, on.Brokers)
			later.Send(topic, 1, 10, 5)
			taker := newTaker()
			running := begin(t, on.settings(), subscription, taker.store, quick).up()
			later.Send(topic, 1, 15, 5)
			kafkatest.Eventually(t, "what came since the trigger first stood", taker.has(1, 10, 10))
			running.stop()
		})
	}
}

// Nothing came after the partition was back: the next message is the first.
func TestAPartitionThatCameBackEmptyHandedBeginsAtItsNextMessage(t *testing.T) {
	t.Parallel()
	on := newDownCluster(t)
	topic, group := on.Topic(2), kafkatest.Unique("group")
	on.Send(topic, 1, 0, 10)
	time.Sleep(5 * time.Millisecond)
	up := on.down(topic, 1)
	subscription := Subscription{Topic: topic, Group: group}
	begin(t, on.settings(), subscription, newTaker().store, quick).up().stop()
	up()
	begin(t, on.settings(), subscription, newTaker().store, quick).up().stop()
	if got := on.Committed(group, topic, 1); got != 10 {
		t.Fatalf("committed %d, want the end of the partition", got)
	}
	newCluster(t, on.Brokers).Send(topic, 1, 10, 3)
	taker := newTaker()
	running := begin(t, on.settings(), subscription, taker.store, quick)
	kafkatest.Eventually(t, "the records", taker.has(1, 10, 3))
	running.stop()
}

// Rule 4 for a partition that was added while the trigger was away and is down
// when it comes back.
func TestAnAddedPartitionWithoutALeaderIsStillReadFromItsBeginning(t *testing.T) {
	t.Parallel()
	on := newDownCluster(t)
	topic, group := on.Topic(2), kafkatest.Unique("group")
	subscription := Subscription{Topic: topic, Group: group}
	begin(t, on.settings(), subscription, newTaker().store, quick).up().stop()
	on.grow(topic, 4)
	newCluster(t, on.Brokers).Send(topic, 3, 0, 4)
	up := on.down(topic, 3)
	begin(t, on.settings(), subscription, newTaker().store, quick).up().stop()
	up()
	taker := newTaker()
	running := begin(t, on.settings(), subscription, taker.store, quick)
	kafkatest.Eventually(t, "the records of the added partition", taker.has(3, 0, 4))
	running.stop()
}

// The description of the topic is older than the leader's going.
func TestALeaderThatIsGoneWhenItIsAskedIsTakenAsNone(t *testing.T) {
	t.Parallel()
	on := newDownCluster(t)
	topic, group := on.Topic(2), kafkatest.Unique("group")
	on.fake.Fault(kfake.Fault{Keys: []kmsg.Key{kmsg.ListOffsets}, Topic: topic, Partitions: []int32{1}, Err: kerr.KafkaStorageError, Count: -1})
	taker := newTaker()
	running := begin(t, on.settings(), Subscription{Topic: topic, Group: group}, taker.store, quick).up()
	on.Send(topic, 0, 0, 3)
	kafkatest.Eventually(t, "the records of the other partition", taker.has(0, 0, 3))
	running.stop()
}

func TestATopicWithoutAnyLeaderEndsTheStart(t *testing.T) {
	t.Parallel()
	on := newDownCluster(t)
	topic := on.Topic(2)
	up := on.down(topic, 0, 1)
	subscription := Subscription{Topic: topic, Group: kafkatest.Unique("group")}
	err := begin(t, on.settings(), subscription, newTaker().store, quick).failed()
	if err == nil || !strings.HasPrefix(err.Error(), fmt.Sprintf("kafka topic %q has no partition with a leader", topic)) || IsLasting(err) {
		t.Fatalf("Consume() = %v, want an error that says only that no partition has a leader, and may pass", err)
	}
	up()
	begin(t, on.settings(), subscription, newTaker().store, quick).up().stop()
}

// Another member of the group has the partitions, so nothing can be committed
// before this one joins.
func TestAPartitionWithoutALeaderIsLeftOutNextToAnotherMember(t *testing.T) {
	t.Parallel()
	on := newDownCluster(t)
	topic, group := on.Topic(3), kafkatest.Unique("group")
	for partition := range int32(3) {
		on.Send(topic, partition, 0, 10)
	}
	time.Sleep(5 * time.Millisecond)
	other := on.member(topic, group)
	up := on.down(topic, 1)
	taker := newTaker()
	running := begin(t, on.settings(), Subscription{Topic: topic, Group: group}, taker.store, quick)
	ctx, cancel := context.WithCancel(context.Background())
	polled := make(chan struct{})
	go func() {
		defer close(polled)
		for ctx.Err() == nil {
			other.PollFetches(ctx)
			other.AllowRebalance()
		}
	}()
	running.up()
	cancel()
	<-polled
	other.CloseAllowingRebalance()
	up()
	later := newCluster(t, on.Brokers)
	for partition := range int32(3) {
		later.Send(topic, partition, 10, 2)
	}
	for partition := range int32(3) {
		kafkatest.Eventually(t, fmt.Sprintf("the records of partition %d", partition), taker.has(partition, 10, 2))
	}
	running.stop()
}

// Another member has the partitions and stays, so only a member's commit can
// write down since when the partition is waited for.
func TestTheMomentIsWrittenDownNextToAnotherMember(t *testing.T) {
	t.Parallel()
	on := newDownCluster(t)
	topic, group := on.Topic(3), kafkatest.Unique("group")
	for _, partition := range []int32{0, 2} {
		on.Commit(group, topic, partition, 0)
	}
	on.Send(topic, 1, 0, 10)
	time.Sleep(5 * time.Millisecond)
	other := on.member(topic, group)
	on.down(topic, 1)
	ctx, cancel := context.WithCancel(context.Background())
	polled := make(chan struct{})
	go func() {
		defer close(polled)
		for ctx.Err() == nil {
			other.PollFetches(ctx)
			other.AllowRebalance()
		}
	}()
	defer func() { cancel(); <-polled }()
	began := time.Now().UnixMilli()
	running := begin(t, on.settings(), Subscription{Topic: topic, Group: group}, newTaker().store, quick).up()
	_, noted, err := groupOffsets(context.Background(), on.Admin, Subscription{Topic: topic, Group: group}, []int32{0, 1, 2})
	if moment := noted.moment; err != nil || moment < began || moment > time.Now().UnixMilli() {
		t.Errorf("the note says %v, %v; want when the trigger came", noted, err)
	}
	running.stop()
}

// Once the partition is back, it has an offset like any other, and what comes
// after goes by that and not by its time.
func TestAPartitionThatIsBackGoesByItsOffsetAgain(t *testing.T) {
	t.Parallel()
	on := newDownCluster(t)
	topic, group := on.Topic(2), kafkatest.Unique("group")
	on.Send(topic, 1, 0, 10)
	time.Sleep(5 * time.Millisecond)
	up := on.down(topic, 1)
	subscription := Subscription{Topic: topic, Group: group}
	running := begin(t, on.settings(), subscription, newTaker().store, quick).up()
	up()
	kafkatest.Eventually(t, "an offset for the partition that is back", func() bool { return on.Committed(group, topic, 1) == 10 })
	running.stop()
	newCluster(t, on.Brokers).Produce(&kgo.Record{Topic: topic, Partition: 1, Value: []byte("p1-10"), Timestamp: time.Now().Add(-time.Hour)})
	taker := newTaker()
	running = begin(t, on.settings(), subscription, taker.store, quick)
	kafkatest.Eventually(t, "a message that says it is an hour old", taker.has(1, 10, 1))
	running.stop()
}

// A producer that writes microseconds, or a clock that runs ahead: by their
// times, all the old messages came after the trigger.
func TestMessagesWithTimesAheadOfTheClockAreNotReadAgain(t *testing.T) {
	t.Parallel()
	on := newDownCluster(t)
	topic, group := on.Topic(2), kafkatest.Unique("group")
	for _, text := range kafkatest.Numbered(1, 0, 10) {
		on.Produce(&kgo.Record{Topic: topic, Partition: 1, Value: []byte(text), Timestamp: time.UnixMilli(time.Now().UnixMicro())})
	}
	up := on.down(topic, 1)
	taker := newTaker()
	running := begin(t, on.settings(), Subscription{Topic: topic, Group: group}, taker.store, quick).up()
	up()
	kafkatest.Eventually(t, "an offset for the partition that is back", func() bool { return on.Committed(group, topic, 1) == 10 })
	newCluster(t, on.Brokers).Send(topic, 1, 10, 3)
	kafkatest.Eventually(t, "the new records", taker.has(1, 10, 3))
	running.stop()
}

// The credential may name the broker that is down, and name it first: the
// library then asks it about the partition again and again. It is known to be
// down, so it does not end the subscription.
func TestABrokerThatIsKnownToBeDownDoesNotEndTheSubscription(t *testing.T) {
	t.Parallel()
	on := newDownCluster(t)
	topic, group := on.Topic(2), kafkatest.Unique("group")
	on.Send(topic, 1, 0, 3)
	begin(t, on.settings(), Subscription{Topic: topic, Group: group}, newTaker().store, quick).up().stop()
	// An offset with the epoch of its leader, which the library checks first.
	on.Send(topic, 1, 3, 1)
	taker := newTaker()
	running := begin(t, on.settings(), Subscription{Topic: topic, Group: group}, taker.store, quick)
	kafkatest.Eventually(t, "a record", taker.has(1, 3, 1))
	running.stop()

	on.down(topic, 1)
	settings := on.settings()
	settings.Brokers = "127.0.0.1:1," + settings.Brokers
	impatient := quick
	impatient.patience = 3 * time.Second
	running = begin(t, settings, Subscription{Topic: topic, Group: group}, taker.store, impatient).up()
	select {
	case <-running.done:
		t.Fatalf("the subscription ended: %v", running.err)
	case <-time.After(10 * time.Second):
	}
	running.stop()
}

// The cluster names a leader that then does not answer for the partition.
// Starting over does not help, and is not done at every look, since the group
// divides its partitions each time.
func TestStartingOverForALeaderThatDoesNotAnswerIsNotRepeatedSoon(t *testing.T) {
	t.Parallel()
	on := newDownCluster(t)
	topic, group := on.Topic(2), kafkatest.Unique("group")
	on.fake.Fault(kfake.Fault{Keys: []kmsg.Key{kmsg.ListOffsets}, Topic: topic, Partitions: []int32{1}, Err: kerr.KafkaStorageError, Count: -1})
	joins := on.fake.Fault(kfake.Fault{Keys: []kmsg.Key{kmsg.JoinGroup}, Group: group, Observe: true, Count: -1})
	var mu sync.Mutex
	var told []string
	taker := newTaker()
	running := begin(t, on.settings(), Subscription{Topic: topic, Group: group, Offline: func(partitions []int32) {
		mu.Lock()
		defer mu.Unlock()
		told = append(told, fmt.Sprint(partitions))
	}}, taker.store, quick).up()
	time.Sleep(20 * quick.check)
	running.stop()
	// After 1, 2, 4 and 8 looks. A join is answered twice when the member is new.
	if got := joins.Hits(); got < 4 || got > 12 {
		t.Errorf("the group was joined with %d requests in 20 looks, want 5 joins at most, and more than one", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(told, []string{"[1]"}) {
		t.Errorf("told %v, want the partition that is not read, once", told)
	}
}

// The pause between tries grows, and ends with the outage.
func TestThePauseBetweenTriesGrowsToABound(t *testing.T) {
	t.Parallel()
	told := outage{}
	var pauses []time.Duration
	for range 7 {
		told.again(30 * time.Second)
		pauses = append(pauses, told.pause)
	}
	want := []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 15 * time.Minute, 15 * time.Minute}
	if !slices.Equal(pauses, want) {
		t.Fatalf("pauses = %v, want %v", pauses, want)
	}
}

// This member gets only the partition that is down, and the other one stays with
// a program that writes no note. Nothing says since when it waits, so it does
// not count as connected.
func TestATriggerThatCannotWriteDownItsMomentIsNotConnected(t *testing.T) {
	t.Parallel()
	on := newDownCluster(t)
	topic, group := on.Topic(2), kafkatest.Unique("group")
	on.Commit(group, topic, 0, 0)
	other := on.member(topic, group)
	on.down(topic, 1)
	ctx, cancel := context.WithCancel(context.Background())
	polled := make(chan struct{})
	go func() {
		defer close(polled)
		for ctx.Err() == nil {
			other.PollFetches(ctx)
			other.AllowRebalance()
		}
	}()
	running := begin(t, on.settings(), Subscription{Topic: topic, Group: group}, newTaker().store, quick)
	select {
	case <-running.connected:
		_, noted, err := groupOffsets(context.Background(), on.Admin, Subscription{Topic: topic, Group: group}, []int32{0, 1})
		if err != nil || noted.moment == 0 {
			t.Errorf("connected with nothing written down: %v, %v", noted, err)
		}
	case <-running.done:
		t.Errorf("the subscription ended: %v", running.err)
	case <-time.After(8 * time.Second):
		// The other member keeps the partition with the offset.
	}
	cancel()
	<-polled
	other.CloseAllowingRebalance()
	// Alone, it gets both.
	running.up()
	if _, noted, err := groupOffsets(context.Background(), on.Admin, Subscription{Topic: topic, Group: group}, []int32{0, 1}); err != nil || noted.moment == 0 {
		t.Errorf("the note says %v, %v; want when the trigger came", noted, err)
	}
	running.stop()
}

// A moment that is over leaves the notes: it would count for the next partition
// whose offset somebody deletes.
func TestAMomentThatIsOverLeavesTheNotes(t *testing.T) {
	t.Parallel()
	on := newDownCluster(t)
	topic, group := on.Topic(3), kafkatest.Unique("group")
	up := on.down(topic, 1)
	subscription := Subscription{Topic: topic, Group: group}
	running := begin(t, on.settings(), subscription, newTaker().store, quick).up()
	said := func() int64 {
		_, noted, err := groupOffsets(context.Background(), on.Admin, subscription, []int32{0, 1, 2})
		if err != nil {
			t.Fatal(err)
		}
		return noted.moment
	}
	if said() == 0 {
		t.Error("the notes say no moment during the outage")
	}
	up()
	kafkatest.Eventually(t, "the notes to say no moment", func() bool { return said() == 0 })
	running.stop()
}

// Kafka writes a commit as one batch, with a note beside each offset.
func TestNoCommitHasMoreOffsetsThanABrokerTakes(t *testing.T) {
	t.Parallel()
	on := newDownCluster(t)
	const partitions = 3 * commitAtOnce
	topic, group := on.Topic(partitions), kafkatest.Unique("group")
	var most atomic.Int32
	on.fake.Fault(kfake.Fault{Keys: []kmsg.Key{kmsg.OffsetCommit}, Group: group, Observe: true, Count: -1, When: func(request kmsg.Request) bool {
		for _, topic := range request.(*kmsg.OffsetCommitRequest).Topics {
			most.Store(max(most.Load(), int32(len(topic.Partitions))))
		}
		return true
	}})
	taker := newTaker()
	running := begin(t, on.settings(), Subscription{Topic: topic, Group: group}, taker.store, quick).up()
	if got := most.Swap(0); got != commitAtOnce {
		t.Errorf("a commit before joining has %d offsets, want %d at most", got, commitAtOnce)
	}
	records := make([]*kgo.Record, partitions)
	for partition := range records {
		records[partition] = &kgo.Record{Topic: topic, Partition: int32(partition), Value: []byte("x")}
	}
	on.Produce(records...)
	kafkatest.Eventually(t, "a record of each partition", func() bool { return taker.count() == partitions })
	running.stop()
	if got := most.Load(); got == 0 || got > commitAtOnce {
		t.Errorf("a member's commit has %d offsets, want %d at most", got, commitAtOnce)
	}
}

func TestOnlyABrokerTheClusterListsIsMissed(t *testing.T) {
	t.Parallel()
	now := time.Now()
	away := &guard{failing: map[string]dialFailure{"wrong:9092": {since: now.Add(-time.Hour), latest: now, err: errStop}}}
	if err := away.unreachable(time.Minute, map[string]bool{"wrong:9092": true, "other:9092": true}); !errors.Is(err, errStop) {
		t.Errorf("a broker the cluster lists and nobody reaches: %v, want why", err)
	}
	if err := away.unreachable(time.Minute, map[string]bool{"other:9092": true}); err != nil {
		t.Errorf("a broker the cluster does not list: %v, want nothing", err)
	}
}

func all(partitions []int32, timestamp int64) map[int32]int64 {
	timestamps := make(map[int32]int64, len(partitions))
	for _, partition := range partitions {
		timestamps[partition] = timestamp
	}
	return timestamps
}
