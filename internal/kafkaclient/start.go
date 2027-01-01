package kafkaclient

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"

	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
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
//  6. A partition without a leader cannot be asked where it ends. That is an
//     ordinary state for a topic kept on one broker each when one of them is
//     down, and no reason to leave the other partitions alone. Where such a
//     partition would begin at its newest message, it begins at the first one
//     that was sent after the trigger was there, by the time in the message.
//     That moment is written into the note before the trigger counts as
//     connected, and stays there until the partition has an offset. One moment
//     is enough: every partition without an offset, or a place in the note, was
//     without a leader all the time since. It is left alone until it has a
//     leader. Then the subscription starts over and settles it like any other.
//
//     Going by time has limits, and they are those of the clocks. A message sent
//     after the trigger came whose time is before that is passed over, as with a
//     producer whose clock is behind, or one that writes the time of an event. A
//     message sent before that whose time is later is read again. Where messages
//     are more than an hour ahead of the clock, their times say nothing at all,
//     and the partition begins at its newest message: better that than a run for
//     everything it holds.
//
//     With no partition that has a leader there is nothing to consume, and the
//     start fails.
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
	// waiting are the partitions without an offset that had no leader. They are
	// not read before another start settled where they begin.
	waiting map[int32]bool
	// offline are all partitions that had no leader, and brokers the addresses
	// of the cluster's brokers.
	offline []int32
	brokers map[string]bool
	// untimed are partitions whose messages have times nobody can go by.
	untimed []int32
	// carry says that noted holds a moment that is written nowhere yet: a member
	// has to commit an offset to write it.
	carry bool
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

const (
	// electionPause is how long a partition without a leader is given to get
	// one, twice: when a broker goes, another that keeps the partition takes
	// over within moments, and it can say where the partition ends.
	electionPause = time.Second
	elections     = 2
	// clockAhead is how far a message's time may be ahead of the clock here
	// before it is taken for no time at all.
	clockAhead = time.Hour
)

func settle(ctx context.Context, library *kgo.Client, subscription Subscription) (start, error) {
	// Before the topic is looked at, so nothing sent since is passed over.
	now := time.Now()
	topic, err := describeTopic(ctx, library, subscription.Topic)
	for wait := 0; err == nil && len(topic.offline) > 0 && wait < elections; wait++ {
		select {
		case <-ctx.Done():
			return start{}, ctx.Err()
		case <-time.After(electionPause):
		}
		topic, err = describeTopic(ctx, library, subscription.Topic)
	}
	if err != nil {
		subscription.Memory.missed(err)
		return start{}, err
	}
	begin := start{
		topicID: topic.id, partitions: int32(len(topic.partitions)), brokers: topic.brokers, waiting: map[int32]bool{},
		noted: note{partitions: int32(len(topic.partitions))},
	}
	offline := map[int32]bool{}
	for _, partition := range topic.offline {
		offline[partition] = true
	}
	// ask asks the partitions that have a leader, and notes which turn out to
	// have none.
	ask := func(partitions []int32, timestamp int64) (map[int32]int64, error) {
		timestamps := map[int32]int64{}
		for _, partition := range partitions {
			if !offline[partition] {
				timestamps[partition] = timestamp
			}
		}
		if len(timestamps) == 0 {
			return nil, nil
		}
		places, lost, err := offsetsAt(ctx, library, subscription.Topic, timestamps)
		for _, partition := range lost {
			offline[partition] = true
		}
		return places, err
	}
	newest, err := ask(topic.partitions, newestOffset)
	if err != nil {
		return start{}, err
	}
	if len(newest) == 0 {
		return start{}, &leaderlessError{topic: subscription.Topic}
	}
	committed, noted, err := groupOffsets(ctx, library, subscription, topic.partitions)
	if err != nil {
		return start{}, err
	}
	written := noted.moment
	switch {
	case subscription.FromBeginning, subscription.Memory.createdAgain(subscription, topic.id):
		noted.partitions, noted.places, noted.moment = 0, nil, 0
	case noted.partitions < 0:
		// No trigger of this server was here before.
		noted.partitions = begin.partitions
	}
	moment := noted.moment
	if moment == 0 {
		moment = now.UnixMilli()
	}
	places := map[int32]int64{}
	var added, waiting []int32
	for _, partition := range topic.partitions {
		if _, known := committed[partition]; known {
			continue
		}
		if partition >= noted.partitions {
			added = append(added, partition)
			continue
		}
		if place, known := noted.places[partition]; known {
			places[partition] = place
		} else if noted.moment > 0 || offline[partition] {
			waiting = append(waiting, partition)
		} else {
			places[partition] = newest[partition]
		}
	}
	// Those that have a leader again.
	resumed, err := ask(waiting, moment)
	if err != nil {
		return start{}, err
	}
	ahead, err := ask(slices.Collect(maps.Keys(resumed)), now.Add(clockAhead).UnixMilli())
	if err != nil {
		return start{}, err
	}
	for _, partition := range waiting {
		place, asked := resumed[partition]
		later, answered := ahead[partition]
		if !asked || !answered {
			begin.waiting[partition] = true
			begin.noted.moment = moment
			continue
		}
		if later >= 0 {
			begin.untimed = append(begin.untimed, partition)
		}
		if place < 0 || later >= 0 || place > newest[partition] {
			// Nothing was sent since, or nobody can tell what was.
			place = newest[partition]
		}
		places[partition] = place
	}
	unsettled := maps.Clone(places)
	oldest, err := ask(added, oldestOffset)
	if err != nil {
		return start{}, err
	}
	maps.Copy(places, oldest)
	for _, partition := range added {
		if _, settled := oldest[partition]; !settled {
			begin.waiting[partition] = true
			// It is still to be known as added when this starts again.
			begin.noted.partitions = noted.partitions
		}
	}
	begin.offline = slices.Sorted(maps.Keys(offline))
	commits := maps.Clone(places)
	switch {
	case begin.noted.moment == 0:
		// Nothing waits any more. A moment that stays in a note would count for
		// the next partition that loses its offset.
		for _, partition := range noted.momentAt {
			commits[partition] = committed[partition]
		}
	case begin.noted.moment != written && len(commits) == 0 && len(committed) > 0:
		// The note needs an offset to stand beside. One the group has says the
		// same when it is committed again.
		first := slices.Min(slices.Collect(maps.Keys(committed)))
		commits[first] = committed[first]
	}
	// Until something is committed.
	begin.carry = begin.noted.moment != written && begin.noted.moment > 0
	if len(commits) == 0 {
		return begin, nil
	}
	err = commitStart(ctx, library, subscription, commits, begin.noted.text(begin.partitions))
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
	begin.carry = false
	return begin, err
}

// leaderlessError says that nothing of a topic can be read at the moment.
type leaderlessError struct{ topic string }

// TriggerProblem implements the interface of package triggerproblem.
func (err *leaderlessError) TriggerProblem() triggerproblem.Code { return triggerproblem.Unreachable }

func (err *leaderlessError) Error() string {
	return fmt.Sprintf("kafka topic %q has no partition with a leader: the brokers that keep it are down", err.topic)
}

// note is what this server writes beside every offset.
type note struct {
	// partitions is how many partitions the topic had. One from there on that
	// has no offset was added since. -1 when nothing is known about that.
	partitions int32
	// places is where partitions begin that had no offset then, because they
	// were another member's.
	places map[int32]int64
	// moment is from when on, in Unix milliseconds, partitions are read that
	// have neither an offset nor a place here. 0 when no such partition waits.
	moment int64
	// momentAt are the partitions beside whose offsets it was found.
	momentAt []int32
}

const (
	momentMark = "ms"
	notePrefix = "kilasflow:"
	// longestNote is a little below what a broker takes, unless it is told
	// otherwise. Places that do not fit are left out: those partitions begin at
	// their newest message.
	longestNote = 4000
	// allNotes bounds the notes of a topic together. They come back in one
	// answer, and that one is refused above answerToOthers.
	allNotes = answerToOthers / 2
)

// text is the note as Kafka stores it, such as "kilasflow:3 1766541600000ms 1@500",
// for a topic of so many partitions.
func (n note) text(partitions int32) *string {
	longest := min(longestNote, allNotes/int(max(partitions, 1)))
	text := notePrefix + strconv.Itoa(int(n.partitions))
	if n.moment > 0 {
		text += " " + strconv.FormatInt(n.moment, 10) + momentMark
	}
	for _, partition := range slices.Sorted(maps.Keys(n.places)) {
		place := fmt.Sprintf(" %d@%d", partition, n.places[partition])
		if len(text)+len(place) > longest {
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
		if text, found := strings.CutSuffix(word, momentMark); found {
			moment, err := strconv.ParseInt(text, 10, 64)
			if err != nil || moment <= 0 {
				return none
			}
			read.moment = moment
			continue
		}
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

// TriggerProblem implements the interface of package triggerproblem.
func (err *TopicError) TriggerProblem() triggerproblem.Code {
	switch {
	case errors.Is(err.err, kerr.TopicAuthorizationFailed):
		return triggerproblem.NoAccess
	case errors.Is(err.err, kerr.UnknownTopicID):
		// The topic is there again, and so is the trigger in a moment.
		return triggerproblem.Other
	}
	return triggerproblem.NotFound
}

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

// topicState is a topic as the cluster describes it.
type topicState struct {
	id         [16]byte
	partitions []int32
	// offline are the partitions without a leader.
	offline []int32
	// brokers are the addresses of the brokers that are up.
	brokers map[string]bool
}

func describeTopic(ctx context.Context, library *kgo.Client, topic string) (topicState, error) {
	request := kmsg.NewPtrMetadataRequest()
	wanted := kmsg.NewMetadataRequestTopic()
	wanted.Topic = &topic
	request.Topics = append(request.Topics, wanted)
	request.AllowAutoTopicCreation = false
	response, err := request.RequestWith(ctx, library)
	if err != nil {
		return topicState{}, err
	}
	for _, found := range response.Topics {
		if found.Topic == nil || *found.Topic != topic {
			continue
		}
		if err := kerr.ErrorForCode(found.ErrorCode); err != nil {
			return topicState{}, topicError(topic, err)
		}
		state := topicState{id: found.TopicID, partitions: make([]int32, 0, len(found.Partitions)), brokers: map[string]bool{}}
		up := map[int32]bool{}
		for _, broker := range response.Brokers {
			up[broker.NodeID] = true
			state.brokers[net.JoinHostPort(broker.Host, strconv.Itoa(int(broker.Port)))] = true
		}
		for _, partition := range found.Partitions {
			state.partitions = append(state.partitions, partition.Partition)
			if !up[partition.Leader] {
				state.offline = append(state.offline, partition.Partition)
			}
		}
		slices.Sort(state.offline)
		return state, nil
	}
	return topicState{}, topicError(topic, kerr.UnknownTopicOrPartition)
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
// together: the most partitions, the first place of each and the first moment.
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
				if one.moment > 0 {
					noted.momentAt = append(noted.momentAt, partition.Partition)
					if noted.moment == 0 || one.moment < noted.moment {
						noted.moment = one.moment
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

// offsetsAt asks partitions for the first message at or after a time in Unix
// milliseconds, which is -1 where there is none, or for one of their ends. A
// transaction that is still open counts as not written yet: its messages come
// when it is committed. lost are the partitions that have no leader to ask.
func offsetsAt(ctx context.Context, library *kgo.Client, name string, timestamps map[int32]int64) (places map[int32]int64, lost []int32, err error) {
	request := kmsg.NewPtrListOffsetsRequest()
	request.ReplicaID = -1
	request.IsolationLevel = 1
	topic := kmsg.NewListOffsetsRequestTopic()
	topic.Topic = name
	for number, timestamp := range timestamps {
		partition := kmsg.NewListOffsetsRequestTopicPartition()
		partition.Partition, partition.Timestamp = number, timestamp
		topic.Partitions = append(topic.Partitions, partition)
	}
	request.Topics = append(request.Topics, topic)
	// What the cluster itself calls temporary is about the leader. Everything
	// else is about the topic or the way to the cluster, and ends the start.
	leaderless := func(err error) bool {
		var topic *TopicError
		return kerr.IsRetriable(err) && !errors.As(topicError(name, err), &topic)
	}
	places = make(map[int32]int64, len(timestamps))
	for _, shard := range library.RequestSharded(ctx, request) {
		if shard.Err != nil {
			asked, known := shard.Req.(*kmsg.ListOffsetsRequest)
			if !known || !leaderless(shard.Err) {
				return nil, nil, topicError(name, shard.Err)
			}
			for _, topic := range asked.Topics {
				for _, partition := range topic.Partitions {
					lost = append(lost, partition.Partition)
				}
			}
			continue
		}
		for _, topic := range shard.Resp.(*kmsg.ListOffsetsResponse).Topics {
			for _, partition := range topic.Partitions {
				if err := kerr.ErrorForCode(partition.ErrorCode); err != nil {
					if !leaderless(err) {
						return nil, nil, topicError(name, err)
					}
					lost = append(lost, partition.Partition)
					continue
				}
				places[partition.Partition] = partition.Offset
			}
		}
	}
	for number, timestamp := range timestamps {
		offset, found := places[number]
		if !found && !slices.Contains(lost, number) || found && offset < 0 && timestamp < 0 {
			return nil, nil, fmt.Errorf("the cluster did not say where partition %d of topic %q begins or ends", number, name)
		}
	}
	return places, lost, nil
}

// commitAtOnce is how many offsets one commit has at most. Kafka writes a commit
// as one batch, which may have 1 MiB, and there is a note beside each offset.
const commitAtOnce = 1 << 20 / longestNote / 2

// commitStart stores offsets for a group nobody is in.
func commitStart(ctx context.Context, library *kgo.Client, subscription Subscription, offsets map[int32]int64, text *string) error {
	for some := range slices.Chunk(slices.Sorted(maps.Keys(offsets)), commitAtOnce) {
		if err := commitSome(ctx, library, subscription, some, offsets, text); err != nil {
			return err
		}
	}
	return nil
}

func commitSome(ctx context.Context, library *kgo.Client, subscription Subscription, partitions []int32, offsets map[int32]int64, text *string) error {
	request := kmsg.NewPtrOffsetCommitRequest()
	request.Group = subscription.Group
	request.Generation = -1
	topic := kmsg.NewOffsetCommitRequestTopic()
	topic.Topic = subscription.Topic
	for _, number := range partitions {
		partition := kmsg.NewOffsetCommitRequestTopicPartition()
		partition.Partition, partition.Offset, partition.Metadata = number, offsets[number], text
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
		// The answer that was too large cost its connection, and the first request
		// after it may still be given that one: this asks again on a new one.
		if _, err := library.Broker(int(leader)).RetriableRequest(ctx, fetch); tooLargeToRead(err) {
			return number, offset, true
		}
	}
	return 0, 0, false
}
