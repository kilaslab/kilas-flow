package kafkaclient

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"

	"github.com/kilaslab/kilas-flow/internal/kafkaclient/kafkatest"
)

// member joins a group as another program does, which commits nothing unless
// the test makes it.
func (on *cluster) member(topic, group string, options ...kgo.Opt) *kgo.Client {
	on.T.Helper()
	other, err := kgo.NewClient(append([]kgo.Opt{
		kgo.SeedBrokers(strings.Split(on.Brokers, ",")...), kgo.ConsumerGroup(group), kgo.ConsumeTopics(topic),
		kgo.ConsumeStartOffset(kgo.NewOffset().AtEnd()), kgo.DisableAutoCommit(), kgo.Balancers(kgo.RangeBalancer()),
	}, options...)...)
	if err != nil {
		on.T.Fatal(err)
	}
	on.T.Cleanup(other.CloseAllowingRebalance)
	kafkatest.Eventually(on.T, "the other member to be in the group", func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		other.PollFetches(ctx)
		_, generation := other.GroupMetadata()
		return generation > 0
	})
	return other
}

// grow adds partitions and waits until every broker knows them.
func (on *cluster) grow(topic string, partitions int) {
	on.T.Helper()
	on.AddPartitions(topic, int32(partitions))
	kafkatest.Eventually(on.T, "the new partitions", func() bool {
		known, err := describeTopic(context.Background(), on.Admin, topic)
		if err != nil || len(known.partitions) != partitions {
			return false
		}
		_, lost, err := offsetsAt(context.Background(), on.Admin, topic, all(known.partitions, newestOffset))
		return err == nil && len(lost) == 0
	})
}

// moved is what another program leaves in a group: an offset without a note.
type moved map[int32]int64

// Rules 1 to 4 of start.go for one member, by what the group and the topic look
// like when it starts. Every partition holds 10 records then, and gets 5 more
// while the trigger is not there.
func TestWhereAPartitionWithoutAnOffsetBegins(t *testing.T) {
	t.Parallel()
	const old, new = 10, 5
	onClusters(t, func(t *testing.T, on *cluster) {
		for name, test := range map[string]struct {
			before        moved
			fromBeginning bool
			// want is the first record of each partition the trigger is to get.
			want []int
		}{
			"a new group":                     {nil, false, []int{old, old, old}},
			"a new group, from the beginning": {nil, true, []int{0, 0, 0}},
			"a group with an offset for one partition, as KafkaJS leaves it": {moved{0: 4}, false, []int{4, old, old}},
			"the same, from the beginning":                                   {moved{0: 4}, true, []int{4, 0, 0}},
			"a group with an offset for every partition":                     {moved{0: 4, 1: 0, 2: 10}, false, []int{4, 0, 10}},
		} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				on := newCluster(t, on.Brokers)
				topic, group := on.Topic(3), kafkatest.Unique("group")
				for partition := range int32(3) {
					on.Send(topic, partition, 0, old)
				}
				for partition, offset := range test.before {
					on.Commit(group, topic, partition, offset)
				}
				subscription := Subscription{Topic: topic, Group: group, FromBeginning: test.fromBeginning}
				// It stands, and is gone before it could store anything.
				refusing := func(context.Context, *kgo.Record) error { return errStop }
				begin(t, on.settings(), subscription, refusing).up().cancel()
				for partition := range int32(3) {
					on.Send(topic, partition, old, new)
				}
				taker := newTaker()
				running := begin(t, on.settings(), subscription, taker.store)
				all := 0
				for _, first := range test.want {
					all += old + new - first
				}
				kafkatest.Eventually(t, "the records", func() bool { return taker.count() >= all })
				running.stop()
				for partition, first := range test.want {
					want := kafkatest.Numbered(int32(partition), first, old+new-first)
					if got := taker.of(int32(partition)); !slices.Equal(got, want) {
						t.Errorf("partition %d: %v, want %v", partition, got, want)
					}
				}
			})
		}
	})
}

// Rule 4 with everything that can happen to the trigger around it: the partition
// comes while it runs, while it is down, and while it runs next to another
// member, and the trigger dies before it has an offset for it.
func TestAPartitionAddedSinceTheTriggerStoodBeginsAtItsBeginning(t *testing.T) {
	t.Parallel()
	onClusters(t, func(t *testing.T, on *cluster) {
		topic, group := on.Topic(2), kafkatest.Unique("group")
		on.Send(topic, 0, 0, 3)
		on.Send(topic, 1, 0, 3)
		// A group another program used, with an offset for one partition only.
		on.Commit(group, topic, 0, 3)
		subscription := Subscription{Topic: topic, Group: group}
		begin(t, on.settings(), subscription, newTaker().store).up().stop()

		// While it is down.
		on.grow(topic, 3)
		newCluster(t, on.Brokers).Send(topic, 2, 0, 4)
		// It starts with somebody else in the group, so it cannot write down
		// where partition 2 begins until that is its own, and it dies first.
		other := on.member(topic, group)
		begin(t, on.settings(), subscription, func(context.Context, *kgo.Record) error { return errStop }).up().cancel()
		other.CloseAllowingRebalance()
		if got := on.Committed(group, topic, 2); got > 0 {
			t.Fatalf("partition 2 is at %d already", got)
		}
		taker := newTaker()
		running := begin(t, on.settings(), subscription, taker.store).up()
		kafkatest.Eventually(t, "what came to the new partition", func() bool { return taker.count() >= 4 })

		// While it runs.
		on.grow(topic, 4)
		newCluster(t, on.Brokers).Send(topic, 3, 0, 4)
		// The library looks for new partitions once a minute; a restart does too.
		running.stop()
		running = begin(t, on.settings(), subscription, taker.store).up()
		kafkatest.Eventually(t, "what came to the next one", func() bool { return taker.count() >= 8 })
		running.stop()
		for partition, want := range [][]string{nil, nil, kafkatest.Numbered(2, 0, 4), kafkatest.Numbered(3, 0, 4)} {
			if got := taker.of(int32(partition)); !slices.Equal(got, want) {
				t.Errorf("partition %d: %v, want %v", partition, got, want)
			}
		}
	})
}

// A partition added while the subscription is open, found by the library.
func TestAPartitionAddedWhileATriggerRunsLosesNothing(t *testing.T) {
	t.Parallel()
	onClusters(t, func(t *testing.T, on *cluster) {
		topic, group := on.Topic(1), kafkatest.Unique("group")
		on.Send(topic, 0, 0, 3)
		taker := newTaker()
		pace := defaultTiming
		pace.discover = 5 * time.Second
		running := begin(t, on.settings(), Subscription{Topic: topic, Group: group}, taker.store, pace).up()
		on.grow(topic, 2)
		newCluster(t, on.Brokers).Send(topic, 1, 0, 4)
		kafkatest.Eventually(t, "the new partition to be found", func() bool { return taker.count() >= 4 })
		running.stop()
		if got := taker.of(1); !slices.Equal(got, kafkatest.Numbered(1, 0, 4)) || len(taker.of(0)) != 0 {
			t.Errorf("partition 1 gave %v and partition 0 %v", got, taker.of(0))
		}
	})
}

// The partition another program holds, and never committed for, is the trigger's
// only after a restart. What came to it since the trigger first stood is run.
func TestAPlaceThatCouldNotBeCommittedIsKnownAfterARestart(t *testing.T) {
	t.Parallel()
	onClusters(t, func(t *testing.T, on *cluster) {
		topic, group := on.Topic(2), kafkatest.Unique("group")
		on.Send(topic, 0, 0, 5)
		on.Send(topic, 1, 0, 5)
		other := on.member(topic, group)
		subscription := Subscription{Topic: topic, Group: group}
		begin(t, on.settings(), subscription, newTaker().store).up().stop()
		on.Send(topic, 0, 5, 3)
		on.Send(topic, 1, 5, 3)
		other.CloseAllowingRebalance()
		taker := newTaker()
		running := begin(t, on.settings(), subscription, taker.store)
		kafkatest.Eventually(t, "six records", func() bool { return taker.count() >= 6 })
		running.stop()
		for partition := range int32(2) {
			if got := taker.of(partition); !slices.Equal(got, kafkatest.Numbered(partition, 5, 3)) {
				t.Errorf("partition %d: %v", partition, got)
			}
		}
	})
}

// Several members start at once on a topic with a past, some next to a program
// that committed nothing. Whoever gets a partition, no old record is run, and
// no record sent after the first of them stood is missing.
func TestMembersThatStartTogetherAgreeWhereTheyBegin(t *testing.T) {
	t.Parallel()
	onClusters(t, func(t *testing.T, on *cluster) {
		for name, test := range map[string]struct {
			before  moved
			crowded bool
		}{
			"a new group":                             {},
			"a group with some offsets":               {before: moved{1: 10}},
			"a new group somebody is in":              {crowded: true},
			"a group with some offsets, and somebody": {before: moved{1: 10}, crowded: true},
		} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				on := newCluster(t, on.Brokers)
				const partitions, members = 6, 3
				topic, group := on.Topic(partitions), kafkatest.Unique("group")
				for partition := range int32(partitions) {
					on.Send(topic, partition, 0, 10)
				}
				for partition, offset := range test.before {
					on.Commit(group, topic, partition, offset)
				}
				var other *kgo.Client
				if test.crowded {
					other = on.member(topic, group)
				}
				var old, sent atomic.Int64
				taker := newTaker()
				taker.before = func(record *kgo.Record) error {
					if record.Offset < 10 {
						old.Add(1)
					}
					return nil
				}
				subscription := Subscription{Topic: topic, Group: group}
				running := []*consuming{}
				for range members {
					running = append(running, begin(t, on.settings(), subscription, taker.store))
				}
				for _, one := range running {
					one.up()
				}
				if other != nil {
					other.CloseAllowingRebalance()
				}
				for round := range 10 {
					for partition := range int32(partitions) {
						on.Send(topic, partition, 10+round, 1)
						sent.Add(1)
					}
					if round == 4 {
						// One leaves in the middle, and comes back.
						running[0].stop()
						running[0] = begin(t, on.settings(), subscription, taker.store)
					}
				}
				kafkatest.Eventually(t, "every new record", func() bool { return int64(taker.count()) >= sent.Load() })
				for _, one := range running {
					one.stop()
				}
				if old.Load() != 0 {
					t.Errorf("%d records from before were run", old.Load())
				}
				for partition := range int32(partitions) {
					// A record can come twice when a partition moves.
					got := taker.of(partition)
					slices.SortFunc(got, func(a, b string) int { return len(a) - len(b) })
					if got = slices.Compact(slices.Sorted(slices.Values(got))); len(got) != 10 {
						t.Errorf("partition %d: %v, want ten", partition, got)
					}
				}
			})
		}
	})
}

// Rule 5: what a trigger remembers of the topic it stood in tells a topic of the
// same name from it. The one it stood in keeps rule 3, also after a failure.
func TestATopicCreatedAgainIsReadFromItsBeginningByWhoStoodInIt(t *testing.T) {
	t.Parallel()
	onClusters(t, func(t *testing.T, on *cluster) {
		name, group := kafkatest.Unique("topic"), kafkatest.Unique("group")
		on.Create(name, 2)
		t.Cleanup(func() { on.Remove(name) })
		on.Send(name, 0, 0, 5)
		on.Send(name, 1, 0, 5)
		subscription := Subscription{Topic: name, Group: group, Memory: &Memory{}}
		// Another program keeps the group from taking a place beforehand.
		other := on.member(name, group)
		first := newTaker()
		first.before = func(*kgo.Record) error { return errStop }
		running := begin(t, on.settings(), subscription, first.store).up()
		running.cancel()
		_ = running.failed()
		other.CloseAllowingRebalance()
		// The same topic: the partition that program had is not read again.
		second := newTaker()
		running = begin(t, on.settings(), subscription, second.store).up()
		on.Send(name, 0, 5, 1)
		on.Send(name, 1, 5, 1)
		kafkatest.Eventually(t, "the new records", func() bool { return second.count() >= 2 })
		running.stop()
		if second.count() != 2 {
			t.Errorf("%d records after a failure, want the two new ones", second.count())
		}

		on.Remove(name)
		on.forgetGroup(group)
		on.Create(name, 2)
		on.Admin.PurgeTopicsFromClient(name)
		on.Send(name, 0, 50, 3)
		third := newTaker()
		running = begin(t, on.settings(), subscription, third.store)
		kafkatest.Eventually(t, "what the new topic holds", func() bool { return third.count() >= 3 })
		running.stop()
		if got := third.of(0); !slices.Equal(got, kafkatest.Numbered(0, 50, 3)) {
			t.Errorf("the new topic gave %v", got)
		}
	})
}

// forgetGroup does what Kafka does with the offsets of a topic that is deleted.
// The in-memory cluster keeps them.
func (on *cluster) forgetGroup(group string) {
	on.T.Helper()
	request := kmsg.NewPtrDeleteGroupsRequest()
	request.Groups = []string{group}
	if _, err := request.RequestWith(context.Background(), on.Admin); err != nil {
		on.T.Fatal(err)
	}
}

func TestANoteIsReadBackAndAnotherProgramsIsNot(t *testing.T) {
	t.Parallel()
	for _, want := range []note{
		{partitions: 0, places: map[int32]int64{}, since: map[int32]int64{}}, {partitions: 12, places: map[int32]int64{}, since: map[int32]int64{}},
		{partitions: 3, places: map[int32]int64{0: 500, 2: 0}, since: map[int32]int64{}},
		{partitions: 3, places: map[int32]int64{0: 500}, since: map[int32]int64{1: 1766541600000, 4: 1766541600000, 5: 1766541600000, 6: 1766541600000, 9: 3}},
	} {
		if got := readNote(want.text()); !reflect.DeepEqual(got, want) {
			t.Errorf("readNote(%q) = %v, want %v", *want.text(), got, want)
		}
	}
	for _, text := range []string{"", "12", "kilasflow:", "kilasflow:-3", "kilasflow:x", "kilasflow:99999999999", "kilasflow:3 1", "kilasflow:3 1@", "kilasflow:3 x@4", "kilasflow:3 1@-4", "kilasflow:3 1@ms", "kilasflow:3 1@4s", "kilasflow:3 5-2@4ms", "kilasflow:3 0-2000000000@4ms", "kilasflow:3 1,@4ms", "kilasflow:3 0-@4ms"} {
		if got := readNote(&text); got.partitions != -1 {
			t.Errorf("readNote(%q) = %v, want none", text, got)
		}
	}
	if readNote(nil).partitions != -1 {
		t.Error("no note is a note")
	}
	if text := *(note{partitions: 9, since: map[int32]int64{2: 7, 5: 7, 6: 7, 7: 7}}).text(); text != "kilasflow:9 2,5-7@7ms" {
		t.Errorf("partitions that wait since the same moment are written %q", text)
	}
	scattered := note{partitions: maxPartitions, since: map[int32]int64{}}
	for partition := int32(0); partition < maxPartitions; partition += 3 {
		scattered.since[partition] = 1766541600000
	}
	if text := scattered.text(); len(*text) > longestNote || len(readNote(text).since) < 500 {
		t.Errorf("a note of %d bytes with %d moments", len(*text), len(readNote(text).since))
	}
	// A broker refuses an offset whose note is too long.
	many := note{partitions: maxPartitions, places: map[int32]int64{}}
	for partition := range int32(maxPartitions) {
		many.places[partition] = 1 << 40
	}
	text := many.text()
	if got := readNote(text); len(*text) > 4096 || got.partitions != maxPartitions || got.places[0] != 1<<40 || len(got.places) < 100 {
		t.Errorf("a note of %d bytes with %d places", len(*text), len(got.places))
	}
}

// The library writes a note of its own beside an offset unless it is told.
func TestEveryOffsetCarriesTheNote(t *testing.T) {
	t.Parallel()
	onClusters(t, func(t *testing.T, on *cluster) {
		topic, group := on.Topic(2), kafkatest.Unique("group")
		taker := newTaker()
		running := begin(t, on.settings(), Subscription{Topic: topic, Group: group}, taker.store).up()
		on.Send(topic, 1, 0, 3)
		kafkatest.Eventually(t, "3 records", func() bool { return taker.count() >= 3 })
		running.stop()
		for partition := range int32(2) {
			offsets, noted, err := groupOffsets(context.Background(), on.Admin, Subscription{Topic: topic, Group: group}, []int32{partition})
			if want := fmt.Sprint(map[int32]int64{partition: int64(partition) * 3}); err != nil || fmt.Sprint(offsets) != want || noted.partitions != 2 {
				t.Errorf("partition %d: offsets %v with note %d, %v", partition, offsets, noted, err)
			}
		}
	})
}
