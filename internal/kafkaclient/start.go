package kafkaclient

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
)

// Where a partition without an offset begins.
//
// The offsets a group committed say where it goes on. The rules below are for
// the partitions of the topic it has none for.
//
//  1. "The newest message" is another place each time it is asked. So the place
//     is committed for every such partition before the trigger counts as
//     connected, and a restart, however the trigger ended, goes on from there.
//  2. With Read From Beginning it is the oldest message.
//  3. Without it, it is the newest one. That holds for a new group and for one
//     that has offsets for other partitions: KafkaJS, which n8n uses, commits
//     only for partitions it got a message from, so the rest of the topic is
//     old, not new.
//  4. A partition that was added after a trigger of this server stood begins at
//     its oldest message, since all in it was sent while somebody listened. How
//     many partitions the topic had then is written beside every offset this
//     server commits (see note), so a restart or another member knows it too.
//     Partitions are numbered from 0 on and never taken away.
//  5. A topic that was deleted and created again since this trigger stood takes
//     the offsets with it. All in the new one came while the trigger was there,
//     so it begins at its oldest message.
//
// Members that start together each apply this. While nobody is in the group
// anybody may commit for it, and the last one wins: none of them has stood yet,
// and what is committed is at most a moment newer. Once one has joined, Kafka
// takes offsets from members only. A member that comes then finds the offsets of
// the first. Where there are none, because the member that is there is another
// program that committed nothing, it remembers the places it found when it
// started, and commits them for the partitions the group gives it. The others it
// leaves alone: that program may be about to commit them. It writes their places
// into the note instead, where a restart and later members find them.
//
// The newest offsets are asked for before the group's. So whoever stood before
// this look at the group is seen in it, and whoever stands later finds nothing
// passed over that came since.

// start is what is settled about a topic before its group is joined.
type start struct {
	topicID [16]byte
	// partitions is how many the topic has.
	partitions int32
	// offsets is where partitions without an offset begin, when that could not
	// be committed beforehand.
	offsets map[int32]int64
	// noted is what to write beside offsets.
	noted note
}

// Memory is what a trigger keeps from one subscription to the next, for rule 5.
// It belongs to one trigger at a time.
type Memory struct {
	mu           sync.Mutex
	topic, group string
	topicID      [16]byte
	gone         bool
}

// stood notes that a subscription stands.
func (memory *Memory) stood(subscription Subscription, topicID [16]byte) {
	if memory == nil {
		return
	}
	memory.mu.Lock()
	defer memory.mu.Unlock()
	memory.topic, memory.group, memory.topicID, memory.gone = subscription.Topic, subscription.Group, topicID, false
}

// missed notes that the topic was not there.
func (memory *Memory) missed(err error) {
	if memory == nil || !errors.Is(err, kerr.UnknownTopicOrPartition) && !errors.Is(err, kerr.UnknownTopicID) {
		return
	}
	memory.mu.Lock()
	defer memory.mu.Unlock()
	memory.gone = true
}

// createdAgain reports whether the topic is another one than the one the
// trigger stood in. A cluster older than Kafka 2.8 gives topics no ID, and there
// the topic has to have been seen missing.
func (memory *Memory) createdAgain(subscription Subscription, topicID [16]byte) bool {
	if memory == nil {
		return false
	}
	memory.mu.Lock()
	defer memory.mu.Unlock()
	if memory.topic != subscription.Topic || memory.group != subscription.Group {
		return false
	}
	if topicID == [16]byte{} {
		return memory.gone
	}
	return topicID != memory.topicID
}

// prepare checks that the topic is there and gives the group its place in it.
func prepare(ctx context.Context, settings Settings, subscription Subscription) (start, error) {
	ctx, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()
	connected, err := open(ctx, settings, subscription.Topic)
	if err != nil {
		return start{}, err
	}
	defer connected.close()
	begin, err := settle(ctx, connected.Client, subscription)
	return begin, connected.explain(err)
}

func settle(ctx context.Context, library *kgo.Client, subscription Subscription) (start, error) {
	topicID, partitions, err := describeTopic(ctx, library, subscription.Topic)
	if err != nil {
		subscription.Memory.missed(err)
		return start{}, err
	}
	begin := start{topicID: topicID, partitions: int32(len(partitions)), noted: note{partitions: int32(len(partitions))}}
	newest, err := endOffsets(ctx, library, subscription.Topic, partitions, newestOffset)
	if err != nil {
		return start{}, err
	}
	committed, noted, err := groupOffsets(ctx, library, subscription, partitions)
	if err != nil {
		return start{}, err
	}
	switch {
	case subscription.FromBeginning, subscription.Memory.createdAgain(subscription, topicID):
		noted = note{}
	case noted.partitions < 0:
		// No trigger of this server was here before.
		noted.partitions = begin.partitions
	}
	places := map[int32]int64{}
	var added []int32
	for _, partition := range partitions {
		if _, known := committed[partition]; known {
			continue
		}
		if partition >= noted.partitions {
			added = append(added, partition)
			continue
		}
		place, known := noted.places[partition]
		if !known {
			place = newest[partition]
		}
		places[partition] = place
	}
	unsettled := maps.Clone(places)
	if len(added) > 0 {
		oldest, err := endOffsets(ctx, library, subscription.Topic, added, oldestOffset)
		if err != nil {
			return start{}, err
		}
		maps.Copy(places, oldest)
	}
	if len(places) == 0 {
		return begin, nil
	}
	err = commitStart(ctx, library, subscription, places, begin.noted)
	if errors.Is(err, kerr.UnknownMemberID) || errors.Is(err, kerr.IllegalGeneration) || errors.Is(err, kerr.RebalanceInProgress) || errors.Is(err, kerr.StaleMemberEpoch) {
		// Somebody else is in the group already, so only members may commit. The
		// place is committed after joining, for the partitions this member gets.
		begin.offsets = places
		begin.noted.places = unsettled
		if len(added) > 0 {
			begin.noted.partitions = noted.partitions
		}
		return begin, nil
	}
	return begin, err
}

// note is what this server writes beside every offset.
type note struct {
	// partitions is how many partitions the topic had. One from there on that
	// has no offset was added since. -1 when nothing is known about that.
	partitions int32
	// places is where partitions begin that had no offset then, because they
	// were another member's.
	places map[int32]int64
}

const (
	notePrefix = "kilasflow:"
	// longestNote is a little below what a broker takes, unless it is told
	// otherwise. Places that do not fit are left out: those partitions begin at
	// their newest message.
	longestNote = 4000
)

// text is the note as Kafka stores it, such as "kilasflow:3 1@500".
func (n note) text() *string {
	text := notePrefix + strconv.Itoa(int(n.partitions))
	for _, partition := range slices.Sorted(maps.Keys(n.places)) {
		place := fmt.Sprintf(" %d@%d", partition, n.places[partition])
		if len(text)+len(place) > longestNote {
			break
		}
		text += place
	}
	return &text
}

// readNote reads a note back. What another program wrote is none.
func readNote(text *string) note {
	none := note{partitions: -1}
	if text == nil || !strings.HasPrefix(*text, notePrefix) {
		return none
	}
	words := strings.Split(strings.TrimPrefix(*text, notePrefix), " ")
	partitions, err := strconv.ParseInt(words[0], 10, 32)
	if err != nil || partitions < 0 {
		return none
	}
	read := note{partitions: int32(partitions), places: map[int32]int64{}}
	for _, word := range words[1:] {
		left, right, _ := strings.Cut(word, "@")
		partition, err := strconv.ParseInt(left, 10, 32)
		place, wrong := strconv.ParseInt(right, 10, 64)
		if err != nil || wrong != nil || partition < 0 || place < 0 {
			return none
		}
		read.places[int32(partition)] = place
	}
	return read
}

// TopicError says that a topic cannot be consumed: it is not there, or this
// login may not read it.
type TopicError struct {
	Topic  string
	Reason string
	err    error
}

func (err *TopicError) Error() string { return fmt.Sprintf("kafka topic %q %s", err.Topic, err.Reason) }
func (err *TopicError) Unwrap() error { return err.err }

func topicError(topic string, err error) error {
	switch {
	case errors.Is(err, kerr.UnknownTopicOrPartition):
		return &TopicError{Topic: topic, Reason: "does not exist, or this login may not see it", err: err}
	case errors.Is(err, kerr.UnknownTopicID), errors.Is(err, kerr.InconsistentTopicID):
		return &TopicError{Topic: topic, Reason: "was deleted and created again", err: kerr.UnknownTopicID}
	case errors.Is(err, kerr.TopicAuthorizationFailed):
		return &TopicError{Topic: topic, Reason: "may not be read with this login", err: err}
	case errors.Is(err, kerr.InvalidTopicException):
		return &TopicError{Topic: topic, Reason: "is not a name Kafka accepts", err: err}
	}
	return err
}

func describeTopic(ctx context.Context, library *kgo.Client, topic string) ([16]byte, []int32, error) {
	request := kmsg.NewPtrMetadataRequest()
	wanted := kmsg.NewMetadataRequestTopic()
	wanted.Topic = &topic
	request.Topics = append(request.Topics, wanted)
	request.AllowAutoTopicCreation = false
	response, err := request.RequestWith(ctx, library)
	if err != nil {
		return [16]byte{}, nil, err
	}
	for _, found := range response.Topics {
		if found.Topic == nil || *found.Topic != topic {
			continue
		}
		if err := kerr.ErrorForCode(found.ErrorCode); err != nil {
			return [16]byte{}, nil, topicError(topic, err)
		}
		partitions := make([]int32, 0, len(found.Partitions))
		for _, partition := range found.Partitions {
			partitions = append(partitions, partition.Partition)
		}
		return found.TopicID, partitions, nil
	}
	return [16]byte{}, nil, topicError(topic, kerr.UnknownTopicOrPartition)
}

// groupError names the group in an answer about it.
func groupError(group string, err error) error {
	switch {
	case errors.Is(err, kerr.GroupAuthorizationFailed):
		return fmt.Errorf("the kafka consumer group %q may not be used with this login: %w", group, err)
	case errors.Is(err, kerr.InvalidGroupID):
		return fmt.Errorf("%q is not a consumer group Kafka accepts: %w", group, err)
	case errors.Is(err, kerr.InconsistentGroupProtocol):
		return fmt.Errorf("the consumer group %q has members that divide partitions in a way this server does not know; "+
			"it knows cooperative-sticky, sticky, range and roundrobin: %w", group, err)
	}
	return err
}

// groupOffsets returns the group's offsets, and what the notes beside them say
// together: the most partitions, and the first place of each.
func groupOffsets(ctx context.Context, library *kgo.Client, subscription Subscription, partitions []int32) (map[int32]int64, note, error) {
	request := kmsg.NewPtrOffsetFetchRequest()
	request.Group = subscription.Group
	// An offset that is part of an open transaction is not "none".
	request.RequireStable = true
	topic := kmsg.NewOffsetFetchRequestTopic()
	topic.Topic, topic.Partitions = subscription.Topic, partitions
	request.Topics = append(request.Topics, topic)
	response, err := request.RequestWith(ctx, library)
	if err != nil {
		return nil, note{}, groupError(subscription.Group, err)
	}
	if err := kerr.ErrorForCode(response.ErrorCode); err != nil {
		return nil, note{}, groupError(subscription.Group, err)
	}
	committed, noted := map[int32]int64{}, note{partitions: -1, places: map[int32]int64{}}
	for _, topic := range response.Topics {
		for _, partition := range topic.Partitions {
			if err := kerr.ErrorForCode(partition.ErrorCode); err != nil {
				return nil, note{}, topicError(subscription.Topic, err)
			}
			if partition.Offset >= 0 {
				committed[partition.Partition] = partition.Offset
				one := readNote(partition.Metadata)
				noted.partitions = max(noted.partitions, one.partitions)
				for number, place := range one.places {
					if known, found := noted.places[number]; !found || place < known {
						noted.places[number] = place
					}
				}
			}
		}
	}
	return committed, noted, nil
}

// The timestamps that ask for the ends of a partition.
const (
	newestOffset = -1
	oldestOffset = -2
)

// endOffsets asks where partitions begin or end. A transaction that is still open
// counts as not written yet: its messages come when it is committed.
func endOffsets(ctx context.Context, library *kgo.Client, name string, partitions []int32, end int64) (map[int32]int64, error) {
	request := kmsg.NewPtrListOffsetsRequest()
	request.ReplicaID = -1
	request.IsolationLevel = 1
	topic := kmsg.NewListOffsetsRequestTopic()
	topic.Topic = name
	for _, number := range partitions {
		partition := kmsg.NewListOffsetsRequestTopicPartition()
		partition.Partition, partition.Timestamp = number, end
		topic.Partitions = append(topic.Partitions, partition)
	}
	request.Topics = append(request.Topics, topic)
	response, err := request.RequestWith(ctx, library)
	if err != nil {
		return nil, err
	}
	places := make(map[int32]int64, len(partitions))
	for _, topic := range response.Topics {
		for _, partition := range topic.Partitions {
			if err := kerr.ErrorForCode(partition.ErrorCode); err != nil {
				return nil, topicError(name, err)
			}
			places[partition.Partition] = partition.Offset
		}
	}
	for _, number := range partitions {
		if offset, found := places[number]; !found || offset < 0 {
			return nil, fmt.Errorf("the cluster did not say where partition %d of topic %q begins or ends", number, name)
		}
	}
	return places, nil
}

// commitStart stores offsets for a group nobody is in.
func commitStart(ctx context.Context, library *kgo.Client, subscription Subscription, offsets map[int32]int64, noted note) error {
	request := kmsg.NewPtrOffsetCommitRequest()
	request.Group = subscription.Group
	request.Generation = -1
	topic := kmsg.NewOffsetCommitRequestTopic()
	topic.Topic = subscription.Topic
	for number, offset := range offsets {
		partition := kmsg.NewOffsetCommitRequestTopicPartition()
		partition.Partition, partition.Offset, partition.Metadata = number, offset, noted.text()
		topic.Partitions = append(topic.Partitions, partition)
	}
	request.Topics = append(request.Topics, topic)
	response, err := request.RequestWith(ctx, library)
	if err != nil {
		return groupError(subscription.Group, err)
	}
	for _, topic := range response.Topics {
		for _, partition := range topic.Partitions {
			if err := kerr.ErrorForCode(partition.ErrorCode); err != nil {
				return groupError(subscription.Group, topicError(subscription.Topic, err))
			}
		}
	}
	return nil
}

// largeBatch finds the partition whose next batch is too large to read. The
// library knows only that one of those it asked for together was.
func largeBatch(ctx context.Context, library *kgo.Client, topicID [16]byte, name string, positions map[int32]int64) (int32, int64, bool) {
	request := kmsg.NewPtrMetadataRequest()
	wanted := kmsg.NewMetadataRequestTopic()
	wanted.Topic = &name
	request.Topics = append(request.Topics, wanted)
	response, err := request.RequestWith(ctx, library)
	if err != nil {
		return 0, 0, false
	}
	leaders := map[int32]int32{}
	for _, topic := range response.Topics {
		for _, partition := range topic.Partitions {
			leaders[partition.Partition] = partition.Leader
		}
	}
	for number, offset := range positions {
		leader, found := leaders[number]
		if !found || leader < 0 {
			continue
		}
		fetch := kmsg.NewPtrFetchRequest()
		fetch.ReplicaID = -1
		fetch.MinBytes, fetch.MaxBytes = 1, 1
		fetch.SessionEpoch = -1
		topic := kmsg.NewFetchRequestTopic()
		topic.Topic, topic.TopicID = name, topicID
		partition := kmsg.NewFetchRequestTopicPartition()
		partition.Partition, partition.FetchOffset, partition.PartitionMaxBytes = number, offset, 1
		topic.Partitions = append(topic.Partitions, partition)
		fetch.Topics = append(fetch.Topics, topic)
		if _, err := library.Broker(int(leader)).Request(ctx, fetch); tooLargeToRead(err) {
			return number, offset, true
		}
	}
	return 0, 0, false
}
