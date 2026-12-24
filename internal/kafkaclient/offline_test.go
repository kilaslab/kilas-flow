package kafkaclient

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kfake"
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
	for name, restarts := range map[string]int{"after one start": 0, "after three starts": 2} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			on := newDownCluster(t)
			topic, group := on.Topic(2), kafkatest.Unique("group")
			on.Send(topic, 1, 0, 10)
			time.Sleep(5 * time.Millisecond)
			up := on.down(topic, 1)
			subscription := Subscription{Topic: topic, Group: group}
			begin(t, on.settings(), subscription, newTaker().store, quick).up().stop()
			for round := range restarts {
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
	if err == nil || !strings.Contains(err.Error(), "none of the 2 partitions") || IsLasting(err) {
		t.Fatalf("Consume() = %v, want an error that says no partition has a leader and may pass", err)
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
