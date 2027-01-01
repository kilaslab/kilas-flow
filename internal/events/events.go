// Package events carries the standardized execution event contract and the
// in-process broker that fans events out to live subscribers.
//
// The contract is deliberately independent of any node type: node progress,
// webhook processing, and AI token traces all arrive on this one channel, so a
// later feature adds an event type rather than a parallel delivery mechanism.
//
// Delivery is best effort by design. Durable execution and node-run records
// are the source of truth; a run must succeed whether or not anyone is
// watching, so nothing here can block or fail a workflow.
package events

import (
	"container/list"
	"encoding/json"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/execution"
)

// Type names one standardized event.
type Type string

const (
	ExecutionStarted   Type = "execution.started"
	ExecutionCompleted Type = "execution.completed"
	ExecutionFailed    Type = "execution.failed"
	ExecutionCancelled Type = "execution.cancelled"
	NodeStarted        Type = "node.started"
	NodeOutput         Type = "node.output"
	NodeCompleted      Type = "node.completed"
	NodeFailed         Type = "node.failed"
	WorkflowSaved      Type = "workflow.saved"
	// WebhookResponse carries what a node answers the caller of a webhook or an
	// endpoint. It is the one event whose data is published as it is: the
	// caller is answered from it, and a cookie or a token in it is meant for
	// them. Whoever shows it to anyone else passes it through
	// execution.RedactResponse first.
	WebhookResponse Type = "webhook.response"
)

// Terminal reports whether an event ends an execution's stream. A live feed
// closes after one, which is what lets a client stop reconnecting.
func (eventType Type) Terminal() bool {
	switch eventType {
	case ExecutionCompleted, ExecutionFailed, ExecutionCancelled:
		return true
	default:
		return false
	}
}

// Event is one standardized occurrence.
//
// Correlation IDs are always present so a consumer can join an event to the
// durable record it describes without parsing Data.
type Event struct {
	// ID is monotonic per execution and is what a reconnecting client sends
	// back as Last-Event-ID.
	ID          uint64           `json:"id"`
	Type        Type             `json:"type"`
	TenantID    string           `json:"-"`
	ExecutionID string           `json:"executionId"`
	WorkflowID  string           `json:"workflowId,omitempty"`
	NodeID      string           `json:"nodeId,omitempty"`
	Status      execution.Status `json:"status,omitempty"`
	Sequence    int              `json:"sequence,omitempty"`
	// RunIndex is which run of the node a node run's event is about, which the
	// tries of one run share.
	RunIndex int       `json:"runIndex,omitempty"`
	At       time.Time `json:"at"`
	// Data carries type-specific detail. It is redacted on publish, so a
	// subscriber can never see credential material even if a node returned it.
	// More than largestData is left out, and more than smallData can be missing
	// from a replay: the durable record has it.
	Data json.RawMessage `json:"data,omitempty"`
	// DataOmitted says that the event had data which was left out here.
	DataOmitted bool `json:"dataOmitted,omitempty"`
	// Redacted is Data when an execution.ItemEncoder wrote it, which spares
	// Publish redacting it a second time. Anything else in Data is redacted.
	Redacted execution.Redacted `json:"-"`
	// Unasked is set on a WebhookResponse that has no caller, as in a run that was
	// started by hand.
	Unasked bool `json:"-"`
	// taken says that somebody read the event, live or in a replay.
	taken bool
}

// BrokerOptions tunes fan-out and retention.
type BrokerOptions struct {
	// SubscriberQueue bounds one subscriber's pending live events. The replay
	// a subscription opens with is on top of it, so a retained history longer
	// than the queue is never cut short.
	SubscriberQueue int
	// BufferPerExecution bounds the replay history kept per execution.
	BufferPerExecution int
	// BufferBytes bounds the event data that history holds. The latest event
	// is always kept.
	BufferBytes int
	// FinishedRetention is how long a finished execution's history stays
	// available for replay.
	FinishedRetention time.Duration
	// FinishedBytes bounds the event data finished executions hold together,
	// whatever their age. The one that finished last is always kept.
	FinishedBytes int
	// QuietBytes bounds the event data that executions which have not ended hold
	// together while nobody reads them, a run that waits above all. Over it the
	// events stay and lose their data, those of the longest quiet run first.
	QuietBytes int
	// IdleRetention is how long the history of an execution that has not
	// ended here is kept without a new event or a reader.
	IdleRetention time.Duration
}

const (
	// A step's events are published once its row is saved, and the steps of a
	// fast loop are saved many to a write: their events reach the broker
	// together, faster than a subscriber writes them to its client.
	defaultSubscriberQueue = 1024
	// subscriberBuffer is as much of the queue as every subscription has from
	// its start. The rest is made when a reader falls behind: most subscriptions
	// are a caller waiting for one answer.
	subscriberBuffer          = 64
	defaultBufferPerExecution = 256
	defaultBufferBytes        = 16 << 20
	defaultFinishedRetention  = time.Minute
	defaultFinishedBytes      = 64 << 20
	defaultQuietBytes         = 64 << 20
	defaultIdleRetention      = time.Hour
	// largestData is the most data an event has. The history of a run keeps its
	// latest event whatever its size, and each subscriber its queue, so a run
	// with a step of 100 MB kept that much once more until it was over, and a
	// while longer. An event of another process has no data either.
	largestData = 1 << 20
	// smallData is what an event keeps in any case: until when a run waits, a
	// piece of a model's answer, why a node failed.
	smallData = 1 << 10
)

// Broker fans standardized events out to live subscribers and retains a
// bounded per-execution history for replay after a reconnect.
//
// The history is a convenience over the durable record, which holds the same
// node runs. So it is let go some time after an execution ends; before that it
// was kept for as long as the process lived, every node's output included, and
// a busy server grew by its whole traffic until it ran out of memory.
type Broker struct {
	options BrokerOptions

	mu      sync.Mutex
	streams map[streamKey]*stream
	// finished lists the streams that saw their terminal event, oldest first,
	// and finishedBytes the event data they hold.
	finished      []finishedStream
	finishedBytes int
	// quiet lists the streams that nobody reads, that have not ended and whose
	// events have data to let go, the one without an event for longest first.
	// quietBytes is that data.
	quiet      list.List
	quietBytes int
	// sweeping is set while a timer waits to release what has expired.
	sweeping bool
	// base is the highest event ID among the idle streams released. A new
	// stream counts on from it: one of those executions may go on here after
	// all, and a client that held its last ID would otherwise skip the events
	// numbered below it.
	base uint64
}

type finishedStream struct {
	key    streamKey
	stream *stream
	at     time.Time
}

type streamKey struct {
	tenantID    string
	executionID string
}

type stream struct {
	// base is where this stream's IDs count from.
	base    uint64
	lastID  uint64
	history []Event
	// bytes is the event data history holds, and finished whether the broker
	// counts it in finishedBytes.
	bytes    int
	finished bool
	// spare is the part of bytes that can be let go while the run goes on, and
	// place where the stream stands in the broker's quiet list, if it does.
	spare int
	place *list.Element
	// touched is when the stream last gained an event or lost a reader.
	touched time.Time
	// subscribers is keyed by subscription so Close is O(1) and idempotent.
	subscribers map[*Subscription]struct{}
}

// Subscription is one live feed. Events closes after Close, or after the
// stream's terminal event has been delivered.
type Subscription struct {
	events chan Event
	key    streamKey
	broker *Broker

	// left is closed when the reader closes the subscription.
	left chan struct{}

	mu     sync.Mutex
	closed bool
	lagged bool
	// gone is set with left, and pumping while a goroutine moves waiting, the
	// events the channel had no room for, into it.
	gone    bool
	pumping bool
	waiting []Event
	// spare is how many events may wait there.
	spare int
	// truncated is set once, at Subscribe: the retained history no longer
	// reached back to the requested id, so the replay starts after a gap.
	truncated bool
	// blank is set once, at Subscribe: nothing of the execution was held here.
	blank bool
}

// NewBroker creates an in-process broker.
func NewBroker(options BrokerOptions) *Broker {
	if options.SubscriberQueue <= 0 {
		options.SubscriberQueue = defaultSubscriberQueue
	}
	if options.BufferPerExecution <= 0 {
		options.BufferPerExecution = defaultBufferPerExecution
	}
	if options.BufferBytes <= 0 {
		options.BufferBytes = defaultBufferBytes
	}
	if options.FinishedRetention <= 0 {
		options.FinishedRetention = defaultFinishedRetention
	}
	if options.FinishedBytes <= 0 {
		options.FinishedBytes = defaultFinishedBytes
	}
	if options.QuietBytes <= 0 {
		options.QuietBytes = defaultQuietBytes
	}
	if options.IdleRetention <= 0 {
		options.IdleRetention = defaultIdleRetention
	}
	return &Broker{options: options, streams: make(map[streamKey]*stream)}
}

// Publish assigns the next ID, retains the event for replay, and delivers it to
// current subscribers.
//
// It never blocks: a subscriber whose queue is full is marked lagged and the
// event is dropped for that subscriber only. The client learns it fell behind
// and can re-read the durable record, which is a better failure than stalling
// the engine behind a browser that stopped reading.
func (broker *Broker) Publish(event Event) {
	if broker == nil || event.ExecutionID == "" {
		return
	}
	if event.At.IsZero() {
		event.At = time.Now().UTC()
	}
	if event.Type != WebhookResponse {
		if len(event.Data) > largestData {
			event.Data, event.DataOmitted = nil, true
		}
		event.Data = execution.RedactOnce(event.Data, event.Redacted)
		event.Redacted = execution.Redacted{}
	}

	key := streamKey{tenantID: event.TenantID, executionID: event.ExecutionID}
	now := time.Now()

	broker.mu.Lock()
	current, found := broker.streams[key]
	if !found {
		current = broker.open(key)
	}
	current.lastID++
	event.ID = current.lastID
	event.taken = len(current.subscribers) > 0
	current.history = append(current.history, event)
	broker.leaveQuiet(current)
	current.spare += spareData(event)
	grown, overflow := len(event.Data), 0
	for overflow < len(current.history)-1 &&
		(len(current.history)-overflow > broker.options.BufferPerExecution || current.bytes+grown > broker.options.BufferBytes) {
		grown -= len(current.history[overflow].Data)
		current.spare -= spareData(current.history[overflow])
		overflow++
	}
	if overflow > 0 {
		kept := copy(current.history, current.history[overflow:])
		clear(current.history[kept:])
		current.history = current.history[:kept]
	}
	current.touched = now
	current.bytes += grown
	if current.finished {
		broker.finishedBytes += grown
	}
	// Under the lock that gave the ID: otherwise another publisher's next event
	// could overtake this one, and a reader that resumes after that one's ID
	// would never get it.
	for subscriber := range current.subscribers {
		subscriber.deliver(event)
	}
	var released []*Subscription
	if event.Type.Terminal() && !current.finished {
		current.finished = true
		broker.finished = append(broker.finished, finishedStream{key: key, stream: current, at: now})
		broker.finishedBytes += current.bytes
		released = broker.release(now)
	}
	broker.joinQuiet(current)
	broker.arm(now)
	broker.mu.Unlock()

	for _, subscriber := range released {
		subscriber.end(false)
	}
}

// open starts the stream for an execution. The caller holds the lock.
func (broker *Broker) open(key streamKey) *stream {
	current := &stream{base: broker.base, lastID: broker.base, subscribers: make(map[*Subscription]struct{})}
	broker.streams[key] = current
	return current
}

// spareData is how much of an event's data its history can do without: all of
// it, unless it is small. The run's record has it, and an event of another
// process never had it. The answer to a webhook's caller is kept until somebody
// took it, because the caller may start to read only after it was given. A run without
// a caller has its answer in the record, as any output.
func spareData(event Event) int {
	if len(event.Data) <= smallData || event.Type == WebhookResponse && !event.taken && !event.Unasked {
		return 0
	}
	return len(event.Data)
}

// joinQuiet puts a stream that nobody reads at the end of the quiet list, and
// then lets go of data while the list holds too much. The caller holds the lock.
func (broker *Broker) joinQuiet(current *stream) {
	if current.place != nil || current.finished || len(current.subscribers) > 0 || current.spare == 0 {
		return
	}
	current.place = broker.quiet.PushBack(current)
	broker.quietBytes += current.spare
	// Each round takes a stream out for good or ends within the bound.
	for broker.quietBytes > broker.options.QuietBytes && broker.quiet.Len() > 0 {
		longest := broker.quiet.Front().Value.(*stream)
		broker.leaveQuiet(longest)
		for index := range longest.history {
			event := &longest.history[index]
			if spared := spareData(*event); spared > 0 {
				event.Data, event.DataOmitted = nil, true
				longest.spare -= spared
				longest.bytes -= spared
				if broker.quietBytes+longest.spare <= broker.options.QuietBytes {
					break
				}
			}
		}
		if longest.spare > 0 && broker.quietBytes+longest.spare <= broker.options.QuietBytes {
			longest.place = broker.quiet.PushFront(longest)
			broker.quietBytes += longest.spare
		}
	}
}

// leaveQuiet takes a stream out of the quiet list: it has a new event or a
// reader, or it ended or is dropped. The caller holds the lock.
func (broker *Broker) leaveQuiet(current *stream) {
	if current.place == nil {
		return
	}
	broker.quiet.Remove(current.place)
	current.place = nil
	broker.quietBytes -= current.spare
}

// release drops the histories of finished executions that are past their
// retention, or the oldest ones while together they hold too much. The caller
// holds the lock, and closes the returned subscriptions once it has let go of
// it: whoever still reads one was sent the terminal event, or missed it and
// finds the outcome in the durable record.
func (broker *Broker) release(now time.Time) []*Subscription {
	var orphans []*Subscription
	drop := 0
	for ; drop < len(broker.finished); drop++ {
		oldest := broker.finished[drop]
		expired := now.Sub(oldest.at) >= broker.options.FinishedRetention
		crowded := broker.finishedBytes > broker.options.FinishedBytes && drop < len(broker.finished)-1
		if !expired && !crowded {
			break
		}
		broker.finishedBytes -= oldest.stream.bytes
		oldest.stream.finished = false
		// Forget may have dropped it already, and a later event started a new
		// stream under the same key.
		if broker.streams[oldest.key] == oldest.stream {
			delete(broker.streams, oldest.key)
			for subscriber := range oldest.stream.subscribers {
				orphans = append(orphans, subscriber)
			}
		}
	}
	// Cleared, so the dropped entries do not keep their histories reachable
	// from the front of the slice.
	clear(broker.finished[:drop])
	broker.finished = broker.finished[drop:]
	return orphans
}

// arm starts the timer for the next sweep unless one is waiting: when the
// oldest finished history expires, or a retention from now while only
// unfinished ones are held. The caller holds the lock.
func (broker *Broker) arm(now time.Time) {
	if broker.sweeping || len(broker.streams) == 0 && len(broker.finished) == 0 {
		return
	}
	wait := broker.options.FinishedRetention
	if len(broker.finished) > 0 {
		wait -= now.Sub(broker.finished[0].at)
	}
	broker.sweeping = true
	time.AfterFunc(wait, broker.sweep)
}

// sweep releases what has expired since, so a server that goes quiet gives the
// memory back without waiting for the next event.
//
// It also releases an execution that went quiet without ending here. A run
// that paused in this process may resume and end in another, and a process
// that only works the queue is never told; nor does a run whose worker crashed
// publish an end. Were it to go on here after all, its events start a new
// history, as they do after a restart.
func (broker *Broker) sweep() {
	now := time.Now()
	broker.mu.Lock()
	broker.sweeping = false
	orphans := broker.release(now)
	for key, current := range broker.streams {
		if !current.finished && len(current.subscribers) == 0 && now.Sub(current.touched) >= broker.options.IdleRetention {
			broker.base = max(broker.base, current.lastID)
			broker.leaveQuiet(current)
			delete(broker.streams, key)
		}
	}
	broker.arm(now)
	broker.mu.Unlock()
	for _, subscriber := range orphans {
		subscriber.end(false)
	}
}

// Subscribe opens a live feed for one execution, replaying every retained event
// after afterID first. Passing 0 replays the whole retained history, which is
// what makes a page opened mid-run — or after it finished — correct.
//
// The tenant is part of the key, so guessing an execution ID from another
// tenant yields an empty feed rather than someone else's data.
//
// The queue is sized to hold the whole replay plus the live allowance. It used
// to be the live allowance alone — 64 slots against 256 retained events — so a
// finished run with more than 64 events lost everything after them, its
// outcome included. The replay is queued before the subscription is visible to
// Publish, so a live event can never overtake the history it follows.
func (broker *Broker) Subscribe(tenantID, executionID string, afterID uint64) *Subscription {
	key := streamKey{tenantID: tenantID, executionID: executionID}
	subscription := &Subscription{key: key, broker: broker, left: make(chan struct{})}

	broker.mu.Lock()
	defer broker.mu.Unlock()
	current, found := broker.streams[key]
	if !found {
		current = broker.open(key)
	}
	subscription.blank = len(current.history) == 0
	// IDs count within one process. A resume point past the last one issued
	// here was issued by an earlier process — the server restarted while the
	// client held it, as a run paused on a chat question can — so every
	// event retained here is one the client has not seen.
	if afterID > current.lastID {
		afterID = 0
	}
	broker.leaveQuiet(current)
	replay := make([]Event, 0, len(current.history))
	for index := range current.history {
		event := &current.history[index]
		if event.ID > afterID {
			replay = append(replay, *event)
			if !event.taken {
				current.spare -= spareData(*event)
				event.taken = true
				current.spare += spareData(*event)
			}
		}
	}
	// Retained IDs are consecutive, so a replay whose first event is not the
	// one right after afterID is missing the events the history released. From
	// the start means from this stream's first event.
	from := afterID
	if from == 0 {
		from = current.base
	}
	subscription.truncated = len(replay) > 0 && replay[0].ID > from+1

	buffer := min(broker.options.SubscriberQueue, subscriberBuffer)
	subscription.spare = broker.options.SubscriberQueue - buffer
	subscription.events = make(chan Event, len(replay)+buffer)
	for _, event := range replay {
		subscription.events <- event
	}
	current.subscribers[subscription] = struct{}{}
	return subscription
}

// Forget drops an execution's retained history and closes its subscribers.
// The durable record remains; only the live buffer is released.
func (broker *Broker) Forget(tenantID, executionID string) {
	key := streamKey{tenantID: tenantID, executionID: executionID}

	broker.mu.Lock()
	current, found := broker.streams[key]
	if found {
		broker.leaveQuiet(current)
		delete(broker.streams, key)
	}
	broker.mu.Unlock()

	if !found {
		return
	}
	for subscriber := range current.subscribers {
		subscriber.end(false)
	}
}

// Events is the channel a consumer reads. It is closed when the subscription
// is closed.
func (subscription *Subscription) Events() <-chan Event {
	return subscription.events
}

// Lagged reports whether this subscription ever dropped an event because it
// was not reading fast enough.
func (subscription *Subscription) Lagged() bool {
	subscription.mu.Lock()
	defer subscription.mu.Unlock()
	return subscription.lagged
}

// Truncated reports whether the replay began after a gap: events after the
// requested id had already aged out of the retained history.
func (subscription *Subscription) Truncated() bool {
	subscription.mu.Lock()
	defer subscription.mu.Unlock()
	return subscription.truncated
}

// Blank reports whether nothing of the execution was held here when the subscription
// opened: it has published nothing yet, or the process started since, or the history
// of a quiet run was let go.
func (subscription *Subscription) Blank() bool { return subscription.blank }

// Close detaches the subscription and closes its channel. It is safe to call
// more than once, which matters because both the reader and Forget may close.
func (subscription *Subscription) Close() { subscription.end(true) }

// end closes the subscription to new events. The channel closes behind those
// already queued, unless it is the reader who leaves.
func (subscription *Subscription) end(leaving bool) {
	subscription.mu.Lock()
	if leaving && !subscription.gone {
		subscription.gone = true
		close(subscription.left)
	}
	if subscription.closed {
		subscription.mu.Unlock()
		return
	}
	subscription.closed = true
	if !subscription.pumping {
		close(subscription.events)
	}
	subscription.mu.Unlock()

	broker := subscription.broker
	broker.mu.Lock()
	if current, found := broker.streams[subscription.key]; found {
		if _, reading := current.subscribers[subscription]; reading {
			delete(current.subscribers, subscription)
			current.touched = time.Now()
			broker.joinQuiet(current)
		}
		// Subscribing to an execution with no events yet, or none left, made
		// the stream; without a reader it holds nothing.
		if len(current.subscribers) == 0 && len(current.history) == 0 {
			delete(broker.streams, subscription.key)
		}
	}
	broker.mu.Unlock()
}

// deliver hands over one event and never waits. The broker calls it with its
// lock held, so nothing here may take that one.
func (subscription *Subscription) deliver(event Event) {
	subscription.mu.Lock()
	defer subscription.mu.Unlock()
	if subscription.closed {
		return
	}
	if !subscription.pumping {
		select {
		case subscription.events <- event:
			return
		default:
		}
	}
	if len(subscription.waiting) >= subscription.spare {
		subscription.lagged = true
		return
	}
	subscription.waiting = append(subscription.waiting, event)
	if !subscription.pumping {
		subscription.pumping = true
		go subscription.pump()
	}
}

// pump hands the waiting events to the reader in their order, until none is
// left or the reader is. While it runs it is the only one that sends, and so
// the one to close the channel.
func (subscription *Subscription) pump() {
	for {
		subscription.mu.Lock()
		if len(subscription.waiting) == 0 || subscription.gone {
			subscription.waiting, subscription.pumping = nil, false
			if subscription.closed {
				close(subscription.events)
			}
			subscription.mu.Unlock()
			return
		}
		event := subscription.waiting[0]
		subscription.waiting[0] = Event{}
		subscription.waiting = subscription.waiting[1:]
		subscription.mu.Unlock()
		select {
		case subscription.events <- event:
		case <-subscription.left:
		}
	}
}
