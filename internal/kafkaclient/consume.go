package kafkaclient

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
)

// Subscription is one topic a trigger consumes as a member of a group.
type Subscription struct {
	Topic, Group string
	// FromBeginning starts a group that has no offsets with the oldest message
	// instead of the next one.
	FromBeginning bool
	// Connected is called once, when the group has this member and has its
	// place in the topic written down.
	Connected func()
}

const (
	// A member has this long to finish with its partitions when the group
	// divides them again. Storing one record may wait for about a minute while
	// the workspace's queue is full.
	rebalanceTimeout = 3 * time.Minute

	// storeAtOnce is how many partitions are stored at the same time. The
	// records of one partition always follow each other.
	storeAtOnce = 8
	// commitEvery is how long offsets of stored records may wait for their
	// commit while there is more to store.
	commitEvery = time.Second
	// commitTimeout bounds one commit. The group takes none while it divides the
	// partitions, and records can be stored meanwhile.
	commitTimeout = 3 * time.Second
	// leaveTimeout bounds the last commit and leaving the group.
	leaveTimeout = 5 * time.Second
)

// timing is what tests make shorter.
type timing struct {
	// check is how often the topic is looked up, and patience how long a broker,
	// or a commit, may fail before the subscription does.
	check, patience time.Duration
	// session is how long the group waits for a member that went silent. The
	// library sends heartbeats from a goroutine of its own, so storing never
	// holds them up.
	session time.Duration
}

var defaultTiming = timing{check: 30 * time.Second, patience: 2 * time.Minute, session: 20 * time.Second}

// Consume joins the group and hands every record of the topic to store, one
// after the other within a partition. A record's offset is committed after store
// returned nil for it, and for all before it in its partition.
//
// It returns nil after ctx ended and the group was left, and an error when the
// subscription cannot go on or store failed. The library survives a broker that
// restarts or a partition that moves, so what comes back here is worth telling
// somebody about.
func Consume(ctx context.Context, settings Settings, subscription Subscription, store func(context.Context, *kgo.Record) error) error {
	return consume(ctx, settings, subscription, store, defaultTiming)
}

func consume(ctx context.Context, settings Settings, subscription Subscription, store func(context.Context, *kgo.Record) error, timing timing) error {
	if settings.Logger == nil {
		settings.Logger = slog.New(slog.DiscardHandler)
	}
	begin, err := prepare(ctx, settings, subscription)
	if ctx.Err() != nil {
		return nil
	}
	if err != nil {
		return err
	}
	session, end := context.WithCancelCause(ctx)
	defer end(nil)
	member := &member{
		subscription: subscription, start: begin, limits: limitsFor(settings.Policy), logger: settings.Logger,
		store: store, timing: timing, end: end, stored: map[int32]kgo.EpochOffset{}, positions: map[int32]int64{},
	}
	if err := member.join(settings); err != nil {
		return err
	}
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		member.watch(session)
	}()
	member.run(session)
	end(nil)
	<-watched
	member.leave(context.WithoutCancel(ctx))
	if ctx.Err() != nil {
		return nil
	}
	return context.Cause(session)
}

// member is one membership of the group.
type member struct {
	subscription Subscription
	start        start
	limits       limits
	logger       *slog.Logger
	store        func(context.Context, *kgo.Record) error
	timing       timing
	// end ends the subscription, with the reason. Only the first one counts.
	end      context.CancelCauseFunc
	client   *client
	expander *expander

	// assigned is set once the group gave this member its partitions, and
	// started once offsets has been applied to them.
	assigned, started atomic.Bool
	// moving asks run to stop storing after the records in hand, because the
	// group wants to divide the partitions again.
	moving atomic.Bool

	// mu is held while records are stored and while offsets are committed. A
	// callback about partitions takes it too, so once it has it, nothing of the
	// partitions is being stored, and what it takes away is never stored later.
	mu sync.Mutex
	// pending are the records taken from the library and not stored.
	pending []*kgo.Record
	// stored is the next offset of each partition whose commit is still to come.
	stored map[int32]kgo.EpochOffset
	// positions is the offset after the last record taken for each partition.
	positions map[int32]int64
	// failingSince is when the first of the commits in a row that failed did.
	failingSince time.Time
	retryCommit  time.Time
}

func (m *member) join(settings Settings) error {
	options, expander, err := m.limits.options()
	if err != nil {
		return err
	}
	m.expander = expander
	options = append(options,
		kgo.ConsumerGroup(m.subscription.Group),
		kgo.ConsumeTopics(m.subscription.Topic),
		// A partition without an offset begins at its beginning; see prepare.
		kgo.ConsumeStartOffset(kgo.NewOffset().AtStart()),
		// Records of a transaction come when it is committed, and never when it
		// is aborted.
		kgo.FetchIsolationLevel(kgo.ReadCommitted()),
		kgo.FetchMaxWait(500*time.Millisecond),
		// Also how long a partition waits whose batch had to be refused because
		// too much was in hand; see expander.
		kgo.RetryBackoffFn(func(tries int) time.Duration {
			pause := min(100*time.Millisecond<<min(tries, 5), time.Second)
			return pause/2 + rand.N(pause/2)
		}),
		// Cooperative keeps the partitions that do not move going. The others
		// are there for groups whose other members know nothing else.
		kgo.Balancers(kgo.CooperativeStickyBalancer(), kgo.StickyBalancer(), kgo.RangeBalancer(), kgo.RoundRobinBalancer()),
		kgo.RebalanceTimeout(rebalanceTimeout),
		kgo.SessionTimeout(m.timing.session),
		kgo.HeartbeatInterval(min(m.timing.session/3, 3*time.Second)),
		kgo.DisableAutoCommit(),
		// Records just taken are put into pending before the group may take
		// their partition away. From there on mu does the same.
		kgo.BlockRebalanceOnPoll(),
		kgo.OnPartitionsAssigned(func(_ context.Context, _ *kgo.Client, partitions map[string][]int32) {
			if m.start.offsets == nil || len(partitions[m.subscription.Topic]) == 0 {
				m.started.Store(true)
			}
			m.assigned.Store(true)
		}),
		kgo.OnPartitionsRevoked(func(ctx context.Context, _ *kgo.Client, partitions map[string][]int32) {
			m.release(ctx, partitions[m.subscription.Topic], true)
		}),
		// Lost means somebody else may have them already: no commit.
		kgo.OnPartitionsLost(func(ctx context.Context, _ *kgo.Client, partitions map[string][]int32) {
			m.release(ctx, partitions[m.subscription.Topic], false)
		}),
	)
	if m.start.offsets != nil {
		options = append(options, kgo.AdjustFetchOffsetsFn(m.applyStart))
	}
	m.client, err = open(settings, options...)
	if err != nil {
		return err
	}
	m.client.guard.mu.Lock()
	defer m.client.guard.mu.Unlock()
	m.client.guard.onRefused = m.end
	if m.client.guard.blocked != nil {
		m.end(m.client.guard.blocked)
	}
	return nil
}

// applyStart puts the partitions the group has no offset for where a new group
// begins, and has that committed.
func (m *member) applyStart(_ context.Context, offsets map[string]map[int32]kgo.Offset) (map[string]map[int32]kgo.Offset, error) {
	m.moving.Store(true)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.moving.Store(false)
	for partition, offset := range offsets[m.subscription.Topic] {
		place, found := m.start.offsets[partition]
		if !found || offset.EpochOffset().Offset >= 0 {
			continue
		}
		offsets[m.subscription.Topic][partition] = kgo.NewOffset().At(place)
		if _, waiting := m.stored[partition]; !waiting {
			m.stored[partition] = kgo.EpochOffset{Epoch: -1, Offset: place}
		}
	}
	m.started.Store(true)
	return offsets, nil
}

// run takes records and stores them until the subscription ends.
func (m *member) run(ctx context.Context) {
	connected := false
	for ctx.Err() == nil {
		// Short of a record, this comes back to commit what could not be
		// committed before.
		m.poll(ctx, 500*time.Millisecond)
		if !connected && m.stands(ctx) {
			connected = true
			if m.subscription.Connected != nil {
				m.subscription.Connected()
			}
		}
		m.storePending(ctx)
	}
}

// stands reports whether the group has this member and its place in the topic
// is written down. It is asked before the first record is stored, which may take
// a while.
func (m *member) stands(ctx context.Context) bool {
	if !m.assigned.Load() || !m.started.Load() {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.commit(ctx, m.stored)
	return len(m.stored) == 0
}

func (m *member) poll(ctx context.Context, wait time.Duration) {
	waiting, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	fetches := m.client.PollFetches(waiting)
	defer m.client.AllowRebalance()
	m.mu.Lock()
	fetches.EachRecord(func(record *kgo.Record) {
		m.pending = append(m.pending, record)
		m.positions[record.Partition] = record.Offset + 1
	})
	m.mu.Unlock()
	fetches.EachError(func(_ string, partition int32, err error) {
		if waiting.Err() != nil && errors.Is(err, waiting.Err()) {
			return
		}
		if fatal := m.judge(ctx, partition, err); fatal != nil {
			// What came with the error is stored first: it precedes it.
			m.storePending(ctx)
			m.end(fatal)
		}
	})
}

// judge reads an error the library passes on with its records. The library goes
// on after every one of them; this decides which of them it should not.
func (m *member) judge(ctx context.Context, partition int32, err error) error {
	var large *kgo.ErrDecompressTooLarge
	var lost *kgo.ErrDataLoss
	var answer *kerr.Error
	var topic *TopicError
	switch {
	case errors.Is(err, errExpanded):
		return nil
	case errors.Is(err, errOldFormat):
		return fmt.Errorf("kafka topic %q partition %d: %w", m.subscription.Topic, partition, err)
	case errors.As(err, &large):
		return fmt.Errorf("kafka topic %q partition %d: the compressed batch at offset %d expands to more than %d bytes, the most this server takes; "+
			"send smaller batches, raise the limit for responses, or move the group behind it",
			m.subscription.Topic, large.Partition, large.Offset, m.limits.batch)
	case tooLargeToRead(err):
		return m.tooLarge(ctx)
	case errors.As(err, &lost):
		m.logger.Warn("kafka lost messages of a partition; the trigger goes on with what is left",
			"topic", m.subscription.Topic, "partition", partition, "error", clip(err.Error()))
		return nil
	case errors.As(topicError(m.subscription.Topic, err), &topic):
		return topic
	case errors.As(err, &answer):
		// The group's own housekeeping, and whatever Kafka calls temporary.
		if answer.Retriable || errors.Is(err, kerr.UnknownMemberID) || errors.Is(err, kerr.IllegalGeneration) || errors.Is(err, kerr.RebalanceInProgress) {
			return nil
		}
		return fmt.Errorf("kafka: %w", groupError(m.subscription.Group, err))
	}
	var session *kgo.ErrGroupSession
	if errors.As(err, &session) {
		// The coordinator could not be reached. It is tried again, and watch
		// ends the subscription when that goes on.
		return nil
	}
	return fmt.Errorf("kafka topic %q partition %d: %s", m.subscription.Topic, partition, clip(err.Error()))
}

// tooLargeToRead recognises an answer over the wire limit, for which the
// library exports no error.
func tooLargeToRead(err error) bool {
	return err != nil && strings.Contains(err.Error(), "invalid large response size")
}

func (m *member) tooLarge(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()
	positions := map[int32]int64{}
	for partition, offset := range m.client.CommittedOffsets()[m.subscription.Topic] {
		positions[partition] = max(offset.Offset, 0)
	}
	m.mu.Lock()
	for partition, offset := range m.positions {
		positions[partition] = max(offset, positions[partition])
	}
	m.mu.Unlock()
	where := "one partition"
	if partition, offset, found := largeBatch(ctx, m.client.Client, m.start.topicID, m.subscription.Topic, positions); found {
		where = fmt.Sprintf("partition %d at offset %d", partition, offset)
	}
	return fmt.Errorf("kafka topic %q: %s holds a batch of more than %d bytes, and a record may have %d; "+
		"raise the limit for responses, or move the group behind it", m.subscription.Topic, where, m.limits.answer, m.limits.record)
}

// storePending stores what was taken, several partitions at a time, and commits.
// It leaves records behind when the group wants the partitions back.
func (m *member) storePending(ctx context.Context) {
	for ctx.Err() == nil {
		m.mu.Lock()
		if len(m.pending) == 0 {
			m.commit(ctx, m.stored)
			m.mu.Unlock()
			return
		}
		m.storeRound(ctx)
		m.commit(ctx, m.stored)
		m.mu.Unlock()
		// A callback that waits for mu gets it before the next round.
		for m.moving.Load() && ctx.Err() == nil {
			time.Sleep(time.Millisecond)
		}
	}
}

// storeRound stores pending records for up to commitEvery. The caller holds mu.
func (m *member) storeRound(ctx context.Context) {
	until := time.Now().Add(commitEvery)
	// One queue for each partition. Every goroutine below has one to itself.
	queues := [][]*kgo.Record{}
	places := map[int32]int{}
	for _, record := range m.pending {
		place, known := places[record.Partition]
		if !known {
			place = len(queues)
			places[record.Partition] = place
			queues = append(queues, nil)
		}
		queues[place] = append(queues[place], record)
	}
	var failed atomic.Bool
	var storing sync.Mutex // for m.stored
	var group sync.WaitGroup
	turns := make(chan struct{}, storeAtOnce)
	for place := range queues {
		group.Go(func() {
			turns <- struct{}{}
			defer func() { <-turns }()
			for len(queues[place]) > 0 && !failed.Load() && !m.moving.Load() && ctx.Err() == nil && time.Now().Before(until) {
				record := queues[place][0]
				if err := m.storeOne(ctx, record); err != nil {
					failed.Store(true)
					m.end(err)
					return
				}
				storing.Lock()
				m.stored[record.Partition] = kgo.EpochOffset{Epoch: record.LeaderEpoch, Offset: record.Offset + 1}
				storing.Unlock()
				queues[place] = queues[place][1:]
				record.Recycle()
			}
		})
	}
	group.Wait()
	m.pending = slices.Concat(queues...)
}

func (m *member) storeOne(ctx context.Context, record *kgo.Record) error {
	size := int64(len(record.Key) + len(record.Value))
	for _, header := range record.Headers {
		size += int64(len(header.Key) + len(header.Value))
	}
	if size > m.limits.record {
		return fmt.Errorf("kafka topic %q partition %d: the record at offset %d has %d bytes, and a record may have %d; "+
			"raise the limit for responses, or move the group behind it",
			record.Topic, record.Partition, record.Offset, size, m.limits.record)
	}
	return m.store(ctx, record)
}

// commit commits the given offsets, which are those of m.stored or some of them,
// and forgets the ones the group took. The caller holds mu.
func (m *member) commit(ctx context.Context, offsets map[int32]kgo.EpochOffset) {
	if len(offsets) == 0 || time.Now().Before(m.retryCommit) {
		return
	}
	// Records that are stored are worth a commit even when the subscription
	// has just ended.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commitTimeout)
	defer cancel()
	sent := make(map[int32]kgo.EpochOffset, len(offsets))
	for partition, offset := range offsets {
		sent[partition] = offset
	}
	var failure error
	m.client.CommitOffsetsSync(ctx, map[string]map[int32]kgo.EpochOffset{m.subscription.Topic: sent},
		func(_ *kgo.Client, _ *kmsg.OffsetCommitRequest, response *kmsg.OffsetCommitResponse, err error) {
			if err != nil {
				failure = err
				return
			}
			for _, topic := range response.Topics {
				for _, partition := range topic.Partitions {
					if err := kerr.ErrorForCode(partition.ErrorCode); err != nil {
						failure = err
						continue
					}
					delete(m.stored, partition.Partition)
				}
			}
		})
	if failure == nil {
		m.failingSince = time.Time{}
		return
	}
	now := time.Now()
	m.retryCommit = now.Add(3 * time.Second)
	if m.failingSince.IsZero() {
		m.failingSince = now
	}
	var answer *kerr.Error
	switch {
	case errors.Is(failure, kerr.GroupAuthorizationFailed), errors.Is(failure, kerr.TopicAuthorizationFailed):
		m.end(groupError(m.subscription.Group, topicError(m.subscription.Topic, failure)))
	case now.Sub(m.failingSince) > m.timing.patience:
		m.end(fmt.Errorf("kafka takes no offsets for the consumer group %q: %w", m.subscription.Group, m.client.explain(failure)))
	case errors.As(failure, &answer):
		m.logger.Debug("kafka did not take offsets", "group", m.subscription.Group, "answer", answer.Message)
	}
}

// release gives partitions back: what was not stored of them is dropped, and
// when this member may still commit, what was stored is committed first.
func (m *member) release(ctx context.Context, partitions []int32, commit bool) {
	if len(partitions) == 0 {
		return
	}
	m.moving.Store(true)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.moving.Store(false)
	leaving := make(map[int32]kgo.EpochOffset, len(partitions))
	gone := make(map[int32]bool, len(partitions))
	for _, partition := range partitions {
		gone[partition] = true
		if offset, waiting := m.stored[partition]; waiting {
			leaving[partition] = offset
		}
	}
	kept := m.pending[:0]
	for _, record := range m.pending {
		if gone[record.Partition] {
			record.Recycle()
			continue
		}
		kept = append(kept, record)
	}
	m.pending = kept
	if commit {
		m.retryCommit = time.Time{}
		m.commit(ctx, leaving)
	}
	for partition := range gone {
		delete(m.stored, partition)
		delete(m.positions, partition)
	}
}

// watch ends the subscription for what the library would go on trying in
// silence: a topic that was deleted, a broker nobody can reach.
func (m *member) watch(ctx context.Context) {
	ticker := time.NewTicker(m.timing.check)
	defer ticker.Stop()
	missing := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if err := m.client.guard.unreachable(m.timing.patience); err != nil {
			m.end(err)
			return
		}
		asking, cancel := context.WithTimeout(ctx, m.timing.check)
		topicID, _, err := describeTopic(asking, m.client.Client, m.subscription.Topic)
		cancel()
		var topic *TopicError
		switch {
		case err == nil && topicID != m.start.topicID:
			m.end(topicError(m.subscription.Topic, kerr.UnknownTopicID))
			return
		case errors.As(err, &topic):
			// Twice, since a broker that just started may not know it yet.
			if missing++; missing > 1 {
				m.end(err)
				return
			}
		default:
			missing = 0
		}
	}
}

// leave commits what is stored, leaves the group so that its other members get
// the partitions at once, and closes every connection.
func (m *member) leave(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, leaveTimeout)
	defer cancel()
	m.mu.Lock()
	m.retryCommit = time.Time{}
	m.commit(ctx, m.stored)
	for _, record := range m.pending {
		record.Recycle()
	}
	m.pending = nil
	m.mu.Unlock()
	if err := m.client.LeaveGroupContext(ctx); err != nil {
		m.logger.Debug("kafka: the group was not left in order", "group", m.subscription.Group, "error", clip(err.Error()))
	}
	m.client.CloseAllowingRebalance()
}
