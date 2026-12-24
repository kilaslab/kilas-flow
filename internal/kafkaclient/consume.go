package kafkaclient

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kilaslab/kilas-flow/internal/panics"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
)

// Subscription is one topic a trigger consumes as a member of a group.
type Subscription struct {
	Topic, Group string
	// FromBeginning starts a partition the group has no offset for with the
	// oldest message instead of the next one. See start for the whole rule.
	FromBeginning bool
	// Memory is the trigger's own, for all its subscriptions. Nil remembers
	// nothing.
	Memory *Memory
	// Connected is called once, when the group has this member and has its
	// place in the topic written down.
	Connected func()
	// Offline is called with the partitions that have no leader, each time they
	// are others than before, and with none once all have one. The rest are
	// consumed meanwhile. Nil is not called.
	Offline func(partitions []int32)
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
	// leaveTimeout bounds the last commit and leaving the group. After orderly,
	// the group is told by another connection than the one that waits for it.
	leaveTimeout = 5 * time.Second
	orderly      = time.Second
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
	// discover is how soon a partition added to the topic is seen. Zero leaves
	// it at the minute every client has.
	discover time.Duration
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
	err := subscribe(ctx, settings, subscription, store, timing)
	return triggerproblem.As(problem(err), settings.clean(err))
}

func subscribe(ctx context.Context, settings Settings, subscription Subscription, store func(context.Context, *kgo.Record) error, timing timing) error {
	if settings.Logger == nil {
		settings.Logger = slog.New(slog.DiscardHandler)
	}
	if subscription.Memory == nil {
		subscription.Memory = &Memory{}
	}
	if subscription.Connected != nil {
		subscription.Connected = sync.OnceFunc(subscription.Connected)
	}
	told := &outage{subscription: subscription, logger: settings.Logger}
	for {
		err := subscribeOnce(ctx, settings, subscription, store, timing, told)
		if !errors.Is(err, errLeaderBack) {
			return err
		}
		told.again(timing.check)
	}
}

// errLeaderBack ends a membership so that the next one settles where partitions
// begin that had no leader.
var errLeaderBack = errors.New("a partition has a leader again")

// outage tells about the partitions without a leader when they change.
type outage struct {
	subscription Subscription
	logger       *slog.Logger
	offline      []int32
	// pause is how long the group is left alone after the subscription started
	// over for partitions that then had no leader after all, and next when that
	// is over.
	pause time.Duration
	next  time.Time
}

// longestPause bounds outage.pause.
const longestPause = 15 * time.Minute

// again notes that the subscription starts over. Every time it does, the group
// divides its partitions, so one that does not help is not repeated soon.
func (told *outage) again(least time.Duration) {
	told.pause = min(max(2*told.pause, least), longestPause)
	told.next = time.Now().Add(told.pause)
}

func (told *outage) tell(offline []int32) {
	if slices.Equal(offline, told.offline) {
		return
	}
	told.offline = offline
	if len(offline) > 0 {
		told.logger.Warn("kafka partitions have no leader; the trigger consumes the others until the brokers that keep them are back",
			"topic", told.subscription.Topic, "partitions", some(offline), "offline", len(offline))
	} else {
		told.logger.Info("every kafka partition has a leader again", "topic", told.subscription.Topic)
	}
	if told.subscription.Offline != nil {
		told.subscription.Offline(offline)
	}
}

// some is the first partitions of a list, for a log line.
func some(partitions []int32) []int32 { return partitions[:min(len(partitions), 20)] }

func subscribeOnce(ctx context.Context, settings Settings, subscription Subscription, store func(context.Context, *kgo.Record) error, timing timing, told *outage) error {
	begin, err := prepare(ctx, settings, subscription)
	if ctx.Err() != nil {
		return nil
	}
	if err != nil {
		return err
	}
	told.tell(begin.offline)
	if len(begin.waiting) == 0 {
		told.pause, told.next = 0, time.Time{}
	}
	if len(begin.untimed) > 0 {
		settings.Logger.Warn("kafka partitions that had no leader go on with their newest message: what was sent meanwhile cannot be told by its time, because messages in them have times ahead of the clock",
			"topic", subscription.Topic, "partitions", some(begin.untimed))
	}
	session, end := context.WithCancelCause(ctx)
	defer end(nil)
	member := newMember(settings, subscription, begin, store, timing, end)
	if err := member.join(session); err != nil {
		return err
	}
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		member.watch(session, told)
	}()
	member.run(session)
	end(nil)
	<-watched
	member.leave()
	if ctx.Err() != nil {
		return nil
	}
	err = context.Cause(session)
	subscription.Memory.missed(err)
	return err
}

// member is one membership of the group.
type member struct {
	settings     Settings
	subscription Subscription
	start        start
	limits       limits
	logger       *slog.Logger
	store        func(context.Context, *kgo.Record) error
	timing       timing
	// end ends the subscription, with the reason. Only the first one counts.
	end    context.CancelCauseFunc
	client *client
	// kill ends everything the client does, also what the library does not
	// interrupt: a member that joins waits for the others as long as they may
	// take.
	kill context.CancelFunc

	// started is set once the group gave this member its partitions and it is
	// settled where they begin.
	started atomic.Bool
	// strayed is since when the group cannot be joined, in Unix nanoseconds.
	strayed atomic.Int64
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
	// waiting are the partitions this member has and does not read yet; see
	// start.waiting. It has a lock of its own, since mu can be held for as long
	// as a record waits for room.
	waitingMu sync.Mutex
	waiting   map[int32]bool
	// failingSince is when the first of the commits in a row that failed did.
	failingSince time.Time
	retryCommit  time.Time
}

func newMember(settings Settings, subscription Subscription, begin start, store func(context.Context, *kgo.Record) error, timing timing, end context.CancelCauseFunc) *member {
	return &member{
		settings: settings, subscription: subscription, start: begin, limits: limitsFor(settings.MaxRecord), logger: settings.Logger,
		store: store, timing: timing, end: end, stored: map[int32]kgo.EpochOffset{}, positions: map[int32]int64{}, waiting: map[int32]bool{},
	}
}

func (m *member) join(session context.Context) error {
	living, kill := context.WithCancel(context.Background())
	m.kill = kill
	options := []kgo.Opt{
		kgo.WithContext(living),
		kgo.ConsumerGroup(m.subscription.Group),
		kgo.ConsumeTopics(m.subscription.Topic),
		// Where a partition begins whose offset the topic no longer has. One
		// without an offset is dealt with in applyStart.
		kgo.ConsumeStartOffset(kgo.NewOffset().AtStart()),
		kgo.AdjustFetchOffsetsFn(m.applyStart),
		// Records of a transaction come when it is committed, and never when it
		// is aborted.
		kgo.FetchIsolationLevel(kgo.ReadCommitted()),
		kgo.FetchMaxWait(500 * time.Millisecond),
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
			m.strayed.Store(0)
			if len(partitions[m.subscription.Topic]) == 0 {
				m.started.Store(true)
			}
		}),
		kgo.OnPartitionsRevoked(func(ctx context.Context, _ *kgo.Client, partitions map[string][]int32) {
			m.release(ctx, partitions[m.subscription.Topic], true)
		}),
		// Lost means somebody else may have them already: no commit.
		kgo.OnPartitionsLost(func(ctx context.Context, _ *kgo.Client, partitions map[string][]int32) {
			m.release(ctx, partitions[m.subscription.Topic], false)
		}),
	}
	if m.timing.discover > 0 {
		options = append(options, kgo.MetadataMaxAge(m.timing.discover))
	}
	var err error
	if m.client, err = open(session, m.settings, m.subscription.Topic, options...); err != nil {
		kill()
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

// applyStart gives a place to the partitions the group has no offset for; see
// start. Those prepare found one for have that committed.
func (m *member) applyStart(_ context.Context, offsets map[string]map[int32]kgo.Offset) (map[string]map[int32]kgo.Offset, error) {
	m.moving.Store(true)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.moving.Store(false)
	for partition, offset := range offsets[m.subscription.Topic] {
		if offset.EpochOffset().Offset >= 0 {
			continue
		}
		if m.start.waiting[partition] {
			// Left out, the library does not read it.
			delete(offsets[m.subscription.Topic], partition)
			m.waits(partition, true)
			continue
		}
		place, found := m.start.offsets[partition]
		if !found {
			if partition < m.start.partitions {
				// It had one when this subscription began. Where it begins now is
				// a question for prepare.
				m.end(fmt.Errorf("the consumer group %q lost its offset for partition %d of topic %q", m.subscription.Group, partition, m.subscription.Topic))
			}
			// A partition added since. It begins at its beginning, and also if
			// this member ends before it has committed anything there.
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
			m.subscription.Memory.stood(m.subscription, m.start.topicID)
			if m.subscription.Connected != nil {
				m.subscription.Connected()
			}
		}
		m.storePending(ctx)
		m.mu.Lock()
		if len(m.pending) == 0 {
			m.client.gate.stored()
		}
		m.mu.Unlock()
	}
}

// stands reports whether the group has this member and its place in the topic
// is written down. It is asked before the first record is stored, which may take
// a while.
func (m *member) stands(ctx context.Context) bool {
	if !m.started.Load() {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.start.carry && len(m.stored) == 0 {
		// The note has to be written before anything else is. An offset the
		// group has says the same when it is committed again.
		for partition, offset := range m.client.CommittedOffsets()[m.subscription.Topic] {
			if offset.Offset >= 0 {
				m.stored[partition] = offset
				break
			}
		}
	}
	m.commit(ctx, m.stored)
	return len(m.stored) == 0 && !m.start.carry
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
	var session *kgo.ErrGroupSession
	switch {
	case errors.Is(err, errExpanded):
		return nil
	case errors.Is(err, kerr.MessageTooLarge):
		// What the gate says in place of a batch.
		if stuck := m.client.gate.stuckAt(partition); stuck != nil {
			return stuck
		}
	case errors.As(err, &large):
		return &RecordError{
			Topic: m.subscription.Topic, Partition: large.Partition, Offset: large.Offset, Next: large.NextOffset, Raise: true,
			Reason: fmt.Sprintf("is compressed and more than this server takes: it may expand to %d bytes, counting %d more for each header of its records, and a record may have %d headers",
				m.limits.batch, headerOverhead, maxHeaders),
		}
	case tooLargeToRead(err):
		return m.tooLarge(ctx)
	case errors.As(err, &lost):
		m.logger.Warn("kafka lost messages of a partition; the trigger goes on with what is left",
			"topic", m.subscription.Topic, "partition", partition, "error", m.settings.says(err))
		return nil
	case errors.As(topicError(m.subscription.Topic, err), &topic):
		return topic
	case errors.Is(err, kerr.SaslAuthenticationFailed), errors.Is(err, kerr.UnsupportedSaslMechanism), errors.Is(err, kerr.IllegalSaslState):
		return m.client.explain(err)
	case errors.As(err, &answer):
		// The group's own housekeeping, and whatever Kafka calls temporary.
		if answer.Retriable || errors.Is(err, kerr.UnknownMemberID) || errors.Is(err, kerr.IllegalGeneration) || errors.Is(err, kerr.RebalanceInProgress) {
			return nil
		}
		return fmt.Errorf("kafka: %w", groupError(m.subscription.Group, err))
	case errors.As(err, &session):
		// The coordinator could not be reached. It is tried again, and watch
		// ends the subscription when that goes on.
		m.strayed.CompareAndSwap(0, time.Now().UnixNano())
		return nil
	}
	return fmt.Errorf("kafka topic %q partition %d: %s", m.subscription.Topic, partition, m.settings.says(err))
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
	stuck := &RecordError{Topic: m.subscription.Topic, Partition: -1, Offset: -1, Raise: true, Reason: fmt.Sprintf(
		"has more than %d bytes, and a message may have %d", m.limits.answer, m.limits.record)}
	if partition, offset, found := largeBatch(ctx, m.client.Client, m.start.topicID, m.subscription.Topic, positions); found {
		stuck.Partition, stuck.Offset = partition, offset
	}
	return stuck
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
				// This goroutine is not the one whose panics the consumer catches.
				if err := panics.Catch(m.logger, "storing a kafka message", func() error { return m.storeOne(ctx, record) }); err != nil {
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
		size += int64(len(header.Key)+len(header.Value)) + headerOverhead
	}
	if size > m.limits.record {
		return &RecordError{
			Topic: record.Topic, Partition: record.Partition, Offset: record.Offset, Next: record.Offset + 1, Record: true, Raise: true,
			Reason: fmt.Sprintf("has %d bytes, and a message may have %d", size, m.limits.record),
		}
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
	text := m.start.noted.text(m.start.partitions)
	ctx = kgo.PreCommitFnContext(ctx, func(request *kmsg.OffsetCommitRequest) error {
		for _, topic := range request.Topics {
			for index := range topic.Partitions {
				topic.Partitions[index].Metadata = text
			}
		}
		return nil
	})
	var failure error
	for some := range slices.Chunk(slices.Sorted(maps.Keys(offsets)), commitAtOnce) {
		sent := make(map[int32]kgo.EpochOffset, len(some))
		for _, partition := range some {
			sent[partition] = offsets[partition]
		}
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
						m.start.carry = false
					}
				}
			})
		if failure != nil {
			break
		}
	}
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
		m.waits(partition, false)
	}
}

func (m *member) waits(partition int32, waits bool) {
	m.waitingMu.Lock()
	defer m.waitingMu.Unlock()
	if waits {
		m.waiting[partition] = true
	} else {
		delete(m.waiting, partition)
	}
}

// unread is the partitions that are not read, given those without a leader, and
// back says that one this member waits for has a leader.
func (m *member) unread(offline []int32) (unread []int32, back bool) {
	m.waitingMu.Lock()
	defer m.waitingMu.Unlock()
	unread = slices.Clone(offline)
	for partition := range m.waiting {
		if !slices.Contains(offline, partition) {
			unread, back = append(unread, partition), true
		}
	}
	slices.Sort(unread)
	return unread, back
}

// watch ends the subscription for what the library would go on trying in
// silence: a topic that was deleted, a cluster nobody can reach, one that takes
// connections and answers nothing, a group that cannot be joined.
func (m *member) watch(ctx context.Context, told *outage) {
	ticker := time.NewTicker(m.timing.check)
	defer ticker.Stop()
	missing := 0
	var failing time.Time
	brokers := m.start.brokers
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if since := m.strayed.Load(); since != 0 && time.Since(time.Unix(0, since)) > m.timing.patience {
			m.end(triggerproblem.As(triggerproblem.Unreachable, fmt.Errorf("the coordinator of the consumer group %q has not answered for %s", m.subscription.Group, m.timing.patience)))
			return
		}
		began := time.Now()
		asking, cancel := context.WithTimeout(ctx, m.timing.check)
		found, err := describeTopic(asking, m.client.Client, m.subscription.Topic)
		cancel()
		var topic *TopicError
		switch {
		case ctx.Err() != nil:
			return
		case err == nil && found.id != m.start.topicID:
			m.end(topicError(m.subscription.Topic, kerr.UnknownTopicID))
			return
		case err == nil:
			missing, failing = 0, time.Time{}
			unread, back := m.unread(found.offline)
			told.tell(unread)
			if back && time.Now().After(told.next) {
				m.end(errLeaderBack)
				return
			}
			brokers = found.brokers
		case errors.As(err, &topic):
			failing = time.Time{}
			// Twice, since a broker that just started may not know it yet.
			if missing++; missing > 1 {
				m.end(err)
				return
			}
		case failing.IsZero():
			missing, failing = 0, began
		case time.Since(failing) > m.timing.patience:
			m.end(m.client.explain(err))
			return
		}
		if err := m.client.guard.unreachable(m.timing.patience, brokers); err != nil {
			m.end(err)
			return
		}
	}
}

// leave commits what is stored, leaves the group so that its other members get
// the partitions at once, and closes every connection. It takes a few seconds at
// most.
func (m *member) leave() {
	defer m.kill()
	ctx, cancel := context.WithTimeout(context.Background(), leaveTimeout)
	defer cancel()
	m.mu.Lock()
	m.retryCommit = time.Time{}
	m.commit(ctx, m.stored)
	for _, record := range m.pending {
		record.Recycle()
	}
	m.pending = nil
	m.mu.Unlock()
	left := make(chan error, 1)
	go func() { left <- m.client.LeaveGroupContext(ctx) }()
	var err error
	wait := time.NewTimer(orderly)
	defer wait.Stop()
	select {
	case err = <-left:
	case <-wait.C:
		// The library first waits for a join that is under way, and Kafka answers
		// that when the other members are ready. A member that leaves meanwhile
		// is answered at once.
		m.sayGoodbye(ctx)
		err = <-left
	}
	if err != nil {
		m.logger.Debug("kafka: the group was not left in order", "group", m.subscription.Group, "error", m.settings.says(err))
	}
	// From here on nothing waits for the cluster.
	m.kill()
	m.client.CloseAllowingRebalance()
	m.client.gate.purse.close()
}

// sayGoodbye takes this member out of the group, past the library.
func (m *member) sayGoodbye(ctx context.Context) {
	memberID, _ := m.client.GroupMetadata()
	if memberID == "" {
		return
	}
	request := kmsg.NewPtrLeaveGroupRequest()
	request.Group, request.MemberID = m.subscription.Group, memberID
	leaving := kmsg.NewLeaveGroupRequestMember()
	leaving.MemberID = memberID
	request.Members = append(request.Members, leaving)
	if _, err := request.RequestWith(ctx, m.client.Client); err != nil {
		m.logger.Debug("kafka: the group did not take a goodbye", "group", m.subscription.Group, "error", m.settings.says(err))
	}
}
