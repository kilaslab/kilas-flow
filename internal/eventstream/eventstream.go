// Package eventstream carries what workflows send to the callers that listen.
//
// A workflow publishes an event to a channel; every open connection on that
// channel gets it, in whichever process it is held. Nothing is stored: an event
// reaches the listeners there are at that moment, once, and a listener that
// cannot keep up is let go rather than waited for. A browser reconnects by
// itself and reads the current state again, which is what makes that enough.
//
// Who may listen is not decided here. A connection is opened by the answer of a
// workflow, which has checked its caller by then and names the channel.
package eventstream

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// MaxDataBytes is the largest event. A PostgreSQL notification holds less
	// than 8,000 bytes, so one this size travels in pieces.
	MaxDataBytes = 64 << 10
	// MaxNameLength is how many characters a channel or an event may be called.
	MaxNameLength = 200
	// DefaultEvent is what a browser calls an event that carries no name.
	DefaultEvent = "message"
	// DefaultTenantStreams and DefaultStreams bound the connections one process
	// holds open, for one tenant and in all, unless Limit says otherwise.
	DefaultTenantStreams = 2000
	DefaultStreams       = 5000
	// maxWaitingBytes is what one listener may have waiting. One that falls
	// further behind is let go: its connection has stopped taking what it is
	// sent. It is also the most that one Publish sends to a channel, which a
	// listener that keeps up therefore always has room for.
	maxWaitingBytes = 1 << 20
	// frameBytes is what a frame takes besides its text.
	frameBytes = 32
	// listenWait is how long opening a stream waits for the connection that
	// brings events from other processes to be back.
	listenWait = 5 * time.Second
)

var (
	// ErrTenantFull and ErrFull refuse one more connection.
	ErrTenantFull = errors.New("this workspace has as many open event streams as this server allows")
	ErrFull       = errors.New("this server has as many open event streams as it allows")
	// ErrDeaf is a process that cannot hear the others at the moment. A
	// stream opened now would look open and miss what they send.
	ErrDeaf = errors.New("this server cannot receive events from the other servers at the moment")
)

// CheckChannel says what is wrong with a channel's name.
func CheckChannel(channel string) error { return checkName("the channel", channel) }

// StagingChannel is the channel that stands in for one on a workflow's staging
// side. It is a digest, so that no name a workflow in production may choose is
// it by accident, and a long name stays within the limit.
func StagingChannel(channel string) string {
	sum := sha256.Sum256([]byte(channel))
	return "staging-" + hex.EncodeToString(sum[:])
}

// CheckEvent says what is wrong with an event's name. Empty is the default one.
func CheckEvent(name string) error {
	switch name {
	case "":
		return nil
	case "open", "error":
		// EventSource fires these itself, and a page could not tell them apart.
		return fmt.Errorf("the event cannot be called %q: a browser uses that name for the connection itself", name)
	}
	return checkName("the event name", name)
}

func checkName(what, name string) error {
	switch {
	case strings.TrimSpace(name) == "":
		return fmt.Errorf("%s is empty", what)
	case !utf8.ValidString(name):
		return fmt.Errorf("%s is not valid text", what)
	case utf8.RuneCountInString(name) > MaxNameLength:
		return fmt.Errorf("%s is %d characters long, and at most %d are allowed", what, utf8.RuneCountInString(name), MaxNameLength)
	case strings.ContainsFunc(name, unicode.IsControl):
		return fmt.Errorf("%s holds a line break or another control character", what)
	}
	return nil
}

// Event is one thing sent to a channel.
type Event struct {
	Channel string
	// Name is what the browser listens for; empty is DefaultEvent.
	Name string
	Data string
}

func (event Event) check() error {
	if err := CheckChannel(event.Channel); err != nil {
		return err
	}
	if err := CheckEvent(event.Name); err != nil {
		return err
	}
	return CheckData(event.Data)
}

// CheckData says whether an event may carry data.
func CheckData(data string) error {
	if len(data) > MaxDataBytes {
		return fmt.Errorf("the event's data is %d bytes, and an event holds at most %d; send an id and let the page load the rest", len(data), MaxDataBytes)
	}
	return nil
}

var lineBreaks = strings.NewReplacer("\r\n", "\n", "\r", "\n")

// Frame writes an event as server-sent events do: a line for the name unless it
// is the default, and one for each line of the data.
func Frame(name, data string) string {
	var frame strings.Builder
	if name != "" && name != DefaultEvent {
		frame.WriteString("event: " + name + "\n")
	}
	for line := range strings.SplitSeq(lineBreaks.Replace(strings.ToValidUTF8(data, "\uFFFD")), "\n") {
		frame.WriteString("data: " + line + "\n")
	}
	frame.WriteString("\n")
	return frame.String()
}

// Reason is why a connection was refused or let go.
type Reason string

const (
	// ReasonTenantFull and ReasonServerFull refuse a connection past a limit.
	ReasonTenantFull Reason = "tenant_full"
	ReasonServerFull Reason = "server_full"
	// ReasonDisconnected is a process that does not hear the others: it refuses
	// connections, and lets those it has go.
	ReasonDisconnected Reason = "disconnected"
	// ReasonSlow lets a connection go that stopped taking what it was sent.
	ReasonSlow Reason = "slow"
)

// Observer is told what happens to connections and events. The hub never calls
// it while it holds its lock, so it may ask the hub in turn.
type Observer interface {
	StreamRefused(tenantID string, reason Reason)
	// StreamsClosed counts connections the hub let go. One whose caller left,
	// or whose time was up, is none of them.
	StreamsClosed(tenantID string, reason Reason, count int)
	// StreamEvents counts the events a workflow of this process sent.
	StreamEvents(tenantID string, count int)
}

type channelKey struct{ tenant, channel string }

// Hub holds the open connections of one process.
type Hub struct {
	// origin tells this process's own notices apart from the others'.
	origin string
	// relay sends notices to every process, and is nil where there is one.
	relay func(payloads []string) error
	sent  atomic.Uint64

	maxTenantStreams, maxStreams, maxWaiting int
	observer                                 Observer

	mu        sync.Mutex
	listeners map[channelKey]map[*Listener]struct{}
	perTenant map[string]int
	open      int
	// hearing is closed while events of other processes arrive, and replaced
	// by an open one while they do not.
	hearing chan struct{}
	hears   bool
}

// NewHub makes a hub for a process that is the only one.
func NewHub() *Hub {
	id := make([]byte, 8)
	_, _ = rand.Read(id)
	return &Hub{
		origin: hex.EncodeToString(id), maxTenantStreams: DefaultTenantStreams, maxStreams: DefaultStreams, maxWaiting: maxWaitingBytes,
		listeners: map[channelKey]map[*Listener]struct{}{}, perTenant: map[string]int{},
	}
}

// Limit sets how many connections this process holds open, for one tenant and in
// all. Call it before the hub is used, as WatchedBy.
func (hub *Hub) Limit(perTenant, all int) { hub.maxTenantStreams, hub.maxStreams = perTenant, all }

// WatchedBy has observer told what happens. Nil tells nobody.
func (hub *Hub) WatchedBy(observer Observer) { hub.observer = observer }

// RelayThrough makes the hub one of several. Every event also goes out through
// send, and nothing can be listened to here until Hearing says that what the
// others send arrives. Call it before the hub is used.
func (hub *Hub) RelayThrough(send func(payloads []string) error) {
	hub.relay = send
	hub.hearing = make(chan struct{})
}

// Hearing says whether the events of the other processes arrive here. When they
// no longer do, every connection is let go: it may miss one from now on, and a
// browser that has to reconnect knows to load the state again.
func (hub *Hub) Hearing(now bool) {
	for tenantID, count := range hub.hear(now) {
		hub.closed(tenantID, ReasonDisconnected, count)
	}
}

// hear is Hearing, and says how many connections of each tenant it let go.
func (hub *Hub) hear(now bool) map[string]int {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if hub.hearing == nil || hub.hears == now {
		return nil
	}
	hub.hears = now
	if now {
		close(hub.hearing)
		return nil
	}
	hub.hearing = make(chan struct{})
	let := maps.Clone(hub.perTenant)
	for _, listeners := range hub.listeners {
		for listener := range listeners {
			hub.drop(listener)
		}
	}
	return let
}

func (hub *Hub) closed(tenantID string, reason Reason, count int) {
	if hub.observer != nil && count > 0 {
		hub.observer.StreamsClosed(tenantID, reason, count)
	}
}

// Publish sends events to everyone who listens, here and elsewhere. All of them
// are checked before the first is sent, and none is delivered here when the
// other processes could not be told.
func (hub *Hub) Publish(tenantID string, events []Event) error {
	for _, event := range events {
		if err := event.check(); err != nil {
			return err
		}
	}
	if err := checkBatch(events); err != nil {
		return err
	}
	if hub.relay != nil {
		if err := hub.send(tenantID, events); err != nil {
			return err
		}
	}
	for _, event := range events {
		hub.deliver(tenantID, event)
	}
	if hub.observer != nil && len(events) > 0 {
		hub.observer.StreamEvents(tenantID, len(events))
	}
	return nil
}

// checkBatch refuses events that go to one channel together and are more than a
// listener has room for: sent, they would cut off everyone on it.
func checkBatch(events []Event) error {
	if len(events) < 2 {
		// The largest event there may be, written out, takes half of it.
		return nil
	}
	sizes := map[string]int{}
	for _, event := range events {
		if sizes[event.Channel] += frameBytes + len(Frame(event.Name, event.Data)); sizes[event.Channel] > maxWaitingBytes {
			return fmt.Errorf("the events for one channel take more than %d KB together; send fewer or smaller ones at a time", maxWaitingBytes>>10)
		}
	}
	return nil
}

func (hub *Hub) deliver(tenantID string, event Event) {
	hub.closed(tenantID, ReasonSlow, hub.hand(tenantID, event))
}

// hand gives an event to everyone on its channel, and says how many of them it
// let go because they had no room for it.
func (hub *Hub) hand(tenantID string, event Event) (slow int) {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	listeners := hub.listeners[channelKey{tenantID, event.Channel}]
	if len(listeners) == 0 {
		return 0
	}
	// Written once, and shared by everyone it goes to.
	frame := Frame(event.Name, event.Data)
	for listener := range listeners {
		if !listener.push(frame) {
			hub.drop(listener)
			slow++
		}
	}
	return slow
}

// Listen opens a connection's place on a channel. Every event published after it
// returns reaches the listener, from this process or another.
func (hub *Hub) Listen(ctx context.Context, tenantID, channel string) (*Listener, error) {
	listener, err := hub.listen(ctx, tenantID, channel)
	if hub.observer != nil {
		switch {
		case errors.Is(err, ErrTenantFull):
			hub.observer.StreamRefused(tenantID, ReasonTenantFull)
		case errors.Is(err, ErrFull):
			hub.observer.StreamRefused(tenantID, ReasonServerFull)
		case errors.Is(err, ErrDeaf):
			hub.observer.StreamRefused(tenantID, ReasonDisconnected)
		}
	}
	return listener, err
}

func (hub *Hub) listen(ctx context.Context, tenantID, channel string) (*Listener, error) {
	if err := CheckChannel(channel); err != nil {
		return nil, err
	}
	deadline := time.NewTimer(listenWait)
	defer deadline.Stop()
	for {
		listener, hearing, err := hub.join(tenantID, channel)
		if listener != nil || err != nil {
			return listener, err
		}
		select {
		case <-hearing:
		case <-deadline.C:
			return nil, ErrDeaf
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (hub *Hub) join(tenantID, channel string) (*Listener, <-chan struct{}, error) {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	switch {
	case hub.perTenant[tenantID] >= hub.maxTenantStreams:
		return nil, nil, ErrTenantFull
	case hub.open >= hub.maxStreams:
		return nil, nil, ErrFull
	case hub.hearing != nil && !hub.hears:
		return nil, hub.hearing, nil
	}
	listener := &Listener{
		hub: hub, key: channelKey{tenantID, channel},
		ready: make(chan struct{}, 1), dropped: make(chan struct{}),
	}
	if hub.listeners[listener.key] == nil {
		hub.listeners[listener.key] = map[*Listener]struct{}{}
	}
	hub.listeners[listener.key][listener] = struct{}{}
	hub.perTenant[tenantID]++
	hub.open++
	return listener, nil, nil
}

// remove forgets a listener and reports whether it was there. The caller holds
// the lock.
func (hub *Hub) remove(listener *Listener) bool {
	listeners := hub.listeners[listener.key]
	if _, found := listeners[listener]; !found {
		return false
	}
	delete(listeners, listener)
	if len(listeners) == 0 {
		delete(hub.listeners, listener.key)
	}
	if hub.perTenant[listener.key.tenant]--; hub.perTenant[listener.key.tenant] == 0 {
		delete(hub.perTenant, listener.key.tenant)
	}
	hub.open--
	listener.waiting, listener.bytes = nil, 0
	return true
}

// drop lets a listener go. The caller holds the lock.
func (hub *Hub) drop(listener *Listener) {
	if hub.remove(listener) {
		close(listener.dropped)
	}
}

// Open is how many connections this process holds.
func (hub *Hub) Open() int {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	return hub.open
}

// OpenByTenant is how many connections this process holds for each tenant that
// has any.
func (hub *Hub) OpenByTenant() map[string]int {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	return maps.Clone(hub.perTenant)
}

// Capacity is how many connections this process holds at most.
func (hub *Hub) Capacity() int { return hub.maxStreams }

// Listener is one connection's place on a channel. The hub's lock guards it.
type Listener struct {
	hub     *Hub
	key     channelKey
	waiting []string
	bytes   int
	ready   chan struct{}
	dropped chan struct{}
}

// push queues a frame and reports whether there was room.
func (listener *Listener) push(frame string) bool {
	size := frameBytes + len(frame)
	if listener.bytes+size > listener.hub.maxWaiting {
		return false
	}
	listener.waiting = append(listener.waiting, frame)
	listener.bytes += size
	select {
	case listener.ready <- struct{}{}:
	default:
	}
	return true
}

// Ready receives when there is something to Take.
func (listener *Listener) Ready() <-chan struct{} { return listener.ready }

// Dropped is closed once the hub has let the listener go.
func (listener *Listener) Dropped() <-chan struct{} { return listener.dropped }

// Take hands over the frames that wait, in the order they were published.
func (listener *Listener) Take() []string {
	listener.hub.mu.Lock()
	defer listener.hub.mu.Unlock()
	frames := listener.waiting
	listener.waiting, listener.bytes = nil, 0
	return frames
}

// Close gives the place back.
func (listener *Listener) Close() {
	listener.hub.mu.Lock()
	defer listener.hub.mu.Unlock()
	listener.hub.remove(listener)
}
