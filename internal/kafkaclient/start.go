package kafkaclient

import (
	"context"
	"errors"
	"fmt"

	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
)

// start is what is settled about a topic before its group is joined.
type start struct {
	topicID [16]byte
	// offsets is where partitions the group has no offset for begin, for the one
	// case in which that could not be stored beforehand. Nil otherwise.
	offsets map[int32]int64
}

// prepare checks that the topic is there and gives a new group its place in it.
//
// Where a group without offsets begins has to be written down before it reads
// anything. "At the newest message" is a different place each time it is asked:
// a trigger that restarted before its first commit would begin behind whatever
// was sent in between, and nobody would know. So the place is committed for
// every partition at once, and from then on a partition without an offset, in a
// group that has others, is a partition added since, whose messages are all new:
// it begins at its beginning.
func prepare(ctx context.Context, settings Settings, subscription Subscription) (start, error) {
	ctx, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()
	connected, err := open(settings)
	if err != nil {
		return start{}, err
	}
	defer connected.Close()
	topicID, partitions, err := describeTopic(ctx, connected.Client, subscription.Topic)
	if err != nil {
		return start{}, connected.explain(err)
	}
	begin := start{topicID: topicID}
	if subscription.FromBeginning {
		return begin, nil
	}
	known, err := hasOffsets(ctx, connected.Client, subscription, partitions)
	if err != nil {
		return start{}, connected.explain(err)
	}
	if known {
		return begin, nil
	}
	newest, err := newestOffsets(ctx, connected.Client, subscription.Topic, partitions)
	if err != nil {
		return start{}, connected.explain(err)
	}
	err = commitStart(ctx, connected.Client, subscription, newest)
	if errors.Is(err, kerr.UnknownMemberID) || errors.Is(err, kerr.IllegalGeneration) || errors.Is(err, kerr.RebalanceInProgress) || errors.Is(err, kerr.StaleMemberEpoch) {
		// Somebody else is in the group already, so only members may commit. The
		// place is committed after joining, for the partitions this member gets.
		begin.offsets = newest
		return begin, nil
	}
	return begin, connected.explain(err)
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

// hasOffsets reports whether the group has an offset for any partition.
func hasOffsets(ctx context.Context, library *kgo.Client, subscription Subscription, partitions []int32) (bool, error) {
	request := kmsg.NewPtrOffsetFetchRequest()
	request.Group = subscription.Group
	topic := kmsg.NewOffsetFetchRequestTopic()
	topic.Topic, topic.Partitions = subscription.Topic, partitions
	request.Topics = append(request.Topics, topic)
	response, err := request.RequestWith(ctx, library)
	if err != nil {
		return false, groupError(subscription.Group, err)
	}
	if err := kerr.ErrorForCode(response.ErrorCode); err != nil {
		return false, groupError(subscription.Group, err)
	}
	for _, topic := range response.Topics {
		for _, partition := range topic.Partitions {
			if err := kerr.ErrorForCode(partition.ErrorCode); err != nil {
				return false, topicError(subscription.Topic, err)
			}
			if partition.Offset >= 0 {
				return true, nil
			}
		}
	}
	return false, nil
}

// newestOffsets asks where each partition ends. A transaction that is still
// open counts as not written yet: its messages come when it is committed.
func newestOffsets(ctx context.Context, library *kgo.Client, name string, partitions []int32) (map[int32]int64, error) {
	request := kmsg.NewPtrListOffsetsRequest()
	request.ReplicaID = -1
	request.IsolationLevel = 1
	topic := kmsg.NewListOffsetsRequestTopic()
	topic.Topic = name
	for _, number := range partitions {
		partition := kmsg.NewListOffsetsRequestTopicPartition()
		partition.Partition, partition.Timestamp = number, -1
		topic.Partitions = append(topic.Partitions, partition)
	}
	request.Topics = append(request.Topics, topic)
	response, err := request.RequestWith(ctx, library)
	if err != nil {
		return nil, err
	}
	newest := make(map[int32]int64, len(partitions))
	for _, topic := range response.Topics {
		for _, partition := range topic.Partitions {
			if err := kerr.ErrorForCode(partition.ErrorCode); err != nil {
				return nil, topicError(name, err)
			}
			newest[partition.Partition] = partition.Offset
		}
	}
	for _, number := range partitions {
		if offset, found := newest[number]; !found || offset < 0 {
			return nil, fmt.Errorf("the cluster did not say where partition %d of topic %q ends", number, name)
		}
	}
	return newest, nil
}

// commitStart stores offsets for a group nobody is in.
func commitStart(ctx context.Context, library *kgo.Client, subscription Subscription, offsets map[int32]int64) error {
	request := kmsg.NewPtrOffsetCommitRequest()
	request.Group = subscription.Group
	request.Generation = -1
	topic := kmsg.NewOffsetCommitRequestTopic()
	topic.Topic = subscription.Topic
	for number, offset := range offsets {
		partition := kmsg.NewOffsetCommitRequestTopicPartition()
		partition.Partition, partition.Offset = number, offset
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
