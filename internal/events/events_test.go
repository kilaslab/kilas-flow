package events_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kilaslab/kilas-flow/internal/events"
)

func TestBrokerDeliversEventsToEverySubscriberOfThatExecution(t *testing.T) {
	t.Parallel()

	broker := events.NewBroker(events.BrokerOptions{})
	first := broker.Subscribe("tenant-a", "exec-1", 0)
	defer first.Close()
	second := broker.Subscribe("tenant-a", "exec-1", 0)
	defer second.Close()
	other := broker.Subscribe("tenant-a", "exec-2", 0)
	defer other.Close()

	broker.Publish(events.Event{
		TenantID: "tenant-a", ExecutionID: "exec-1", WorkflowID: "wf-1",
		Type: events.ExecutionStarted,
	})

	for name, subscription := range map[string]*events.Subscription{"first": first, "second": second} {
		select {
		case event := <-subscription.Events():
			if event.Type != events.ExecutionStarted || event.ExecutionID != "exec-1" {
				t.Errorf("%s received %#v", name, event)
			}
		case <-time.After(time.Second):
			t.Errorf("%s received nothing", name)
		}
	}

	select {
	case event := <-other.Events():
		t.Errorf("a subscriber of another execution received %#v", event)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestBrokerIsolatesTenants(t *testing.T) {
	t.Parallel()

	broker := events.NewBroker(events.BrokerOptions{})
	// Same execution ID, different tenant: a guessed ID must not become a feed.
	intruder := broker.Subscribe("tenant-b", "exec-1", 0)
	defer intruder.Close()

	broker.Publish(events.Event{TenantID: "tenant-a", ExecutionID: "exec-1", Type: events.ExecutionStarted})

	select {
	case event := <-intruder.Events():
		t.Fatalf("another tenant received %#v", event)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestBrokerAssignsMonotonicIDsPerExecution(t *testing.T) {
	t.Parallel()

	broker := events.NewBroker(events.BrokerOptions{})
	subscription := broker.Subscribe("tenant-a", "exec-1", 0)
	defer subscription.Close()

	for range 3 {
		broker.Publish(events.Event{TenantID: "tenant-a", ExecutionID: "exec-1", Type: events.NodeStarted})
	}

	var ids []uint64
	for range 3 {
		select {
		case event := <-subscription.Events():
			ids = append(ids, event.ID)
		case <-time.After(time.Second):
			t.Fatal("event was not delivered")
		}
	}
	if ids[0] != 1 || ids[1] != 2 || ids[2] != 3 {
		t.Fatalf("event IDs = %v, want 1,2,3", ids)
	}
}

func TestSubscribeReplaysEventsAfterTheRequestedID(t *testing.T) {
	t.Parallel()

	broker := events.NewBroker(events.BrokerOptions{BufferPerExecution: 10})
	for range 3 {
		broker.Publish(events.Event{TenantID: "tenant-a", ExecutionID: "exec-1", Type: events.NodeStarted})
	}

	// A browser reconnecting sends Last-Event-ID; it must resume, not restart.
	subscription := broker.Subscribe("tenant-a", "exec-1", 1)
	defer subscription.Close()

	var ids []uint64
	for range 2 {
		select {
		case event := <-subscription.Events():
			ids = append(ids, event.ID)
		case <-time.After(time.Second):
			t.Fatal("replayed event was not delivered")
		}
	}
	if len(ids) != 2 || ids[0] != 2 || ids[1] != 3 {
		t.Fatalf("replayed IDs = %v, want 2,3", ids)
	}
}

// IDs count within one process. A client holding an ID from before a
// restart — a run paused on a chat question, answered after the server came
// back — resumes past it, and the new process's first events, numbered from
// 1 again, must not be skipped as already seen.
func TestSubscribePastTheLastIssuedIDReplaysEverythingRetained(t *testing.T) {
	t.Parallel()

	broker := events.NewBroker(events.BrokerOptions{BufferPerExecution: 10})
	broker.Publish(events.Event{TenantID: "tenant-a", ExecutionID: "exec-1", Type: events.ExecutionStarted})
	broker.Publish(events.Event{TenantID: "tenant-a", ExecutionID: "exec-1", Type: events.NodeStarted})

	subscription := broker.Subscribe("tenant-a", "exec-1", 40)
	defer subscription.Close()
	var ids []uint64
	for range 2 {
		select {
		case event := <-subscription.Events():
			ids = append(ids, event.ID)
		case <-time.After(time.Second):
			t.Fatal("the new process's events were not replayed")
		}
	}
	if len(ids) != 2 || ids[0] != 1 || ids[1] != 2 {
		t.Fatalf("replayed IDs = %v, want 1,2", ids)
	}
	if subscription.Truncated() {
		t.Error("a restart's replay was reported as truncated")
	}

	// A resume point this process issued still resumes.
	resumed := broker.Subscribe("tenant-a", "exec-1", 2)
	defer resumed.Close()
	broker.Publish(events.Event{TenantID: "tenant-a", ExecutionID: "exec-1", Type: events.ExecutionCompleted})
	if event := <-resumed.Events(); event.ID != 3 {
		t.Fatalf("resumed at ID %d, want 3", event.ID)
	}
}

func TestSubscribeFromZeroReplaysTheWholeRetainedHistory(t *testing.T) {
	t.Parallel()

	broker := events.NewBroker(events.BrokerOptions{BufferPerExecution: 10})
	broker.Publish(events.Event{TenantID: "tenant-a", ExecutionID: "exec-1", Type: events.ExecutionStarted})
	broker.Publish(events.Event{TenantID: "tenant-a", ExecutionID: "exec-1", Type: events.ExecutionCompleted})

	// A page opened after the run finished still sees what happened.
	subscription := broker.Subscribe("tenant-a", "exec-1", 0)
	defer subscription.Close()

	first := <-subscription.Events()
	second := <-subscription.Events()
	if first.Type != events.ExecutionStarted || second.Type != events.ExecutionCompleted {
		t.Fatalf("replay = %s, %s, want the full history", first.Type, second.Type)
	}
}

// The subscriber queue used to be the replay's ceiling: Subscribe pushed the
// retained history into a 64-slot channel, so a finished run with more events
// than that lost everything after the 64th — its outcome included — and a
// trace of it ended on a reconstructed frame instead of the run's own.
func TestSubscribeReplaysAHistoryLongerThanTheSubscriberQueue(t *testing.T) {
	t.Parallel()

	broker := events.NewBroker(events.BrokerOptions{SubscriberQueue: 4, BufferPerExecution: 100})
	for range 99 {
		broker.Publish(events.Event{TenantID: "tenant-a", ExecutionID: "exec-1", Type: events.NodeCompleted})
	}
	broker.Publish(events.Event{TenantID: "tenant-a", ExecutionID: "exec-1", Type: events.ExecutionFailed})

	subscription := broker.Subscribe("tenant-a", "exec-1", 0)
	defer subscription.Close()

	var replayed []events.Event
	for drained := false; !drained; {
		select {
		case event := <-subscription.Events():
			replayed = append(replayed, event)
		default:
			drained = true
		}
	}
	if len(replayed) != 100 {
		t.Fatalf("replayed %d events, want the whole retained history of 100", len(replayed))
	}
	for index, event := range replayed {
		if event.ID != uint64(index+1) {
			t.Fatalf("replayed[%d].ID = %d, want %d: the replay is out of order", index, event.ID, index+1)
		}
	}
	if last := replayed[len(replayed)-1]; last.Type != events.ExecutionFailed {
		t.Errorf("last replayed event = %s, want the run's own outcome", last.Type)
	}
	if subscription.Lagged() || subscription.Truncated() {
		t.Errorf("Lagged() = %v, Truncated() = %v, want neither for a replay that fitted", subscription.Lagged(), subscription.Truncated())
	}
}

// A replay that starts after the requested id is missing the events in
// between, and says so rather than looking complete.
func TestSubscribeReportsHistoryThatAgedOutBeforeTheReplay(t *testing.T) {
	t.Parallel()

	broker := events.NewBroker(events.BrokerOptions{BufferPerExecution: 3})
	for range 10 {
		broker.Publish(events.Event{TenantID: "tenant-a", ExecutionID: "exec-1", Type: events.NodeStarted})
	}

	for _, test := range []struct {
		after     uint64
		truncated bool
	}{
		{after: 0, truncated: true},
		{after: 6, truncated: true},
		{after: 7, truncated: false},
		{after: 10, truncated: false},
	} {
		subscription := broker.Subscribe("tenant-a", "exec-1", test.after)
		if got := subscription.Truncated(); got != test.truncated {
			t.Errorf("Subscribe(after %d).Truncated() = %v, want %v", test.after, got, test.truncated)
		}
		subscription.Close()
	}
}

func TestRetainedHistoryIsBoundedPerExecution(t *testing.T) {
	t.Parallel()

	broker := events.NewBroker(events.BrokerOptions{BufferPerExecution: 3})
	for range 10 {
		broker.Publish(events.Event{TenantID: "tenant-a", ExecutionID: "exec-1", Type: events.NodeStarted})
	}

	subscription := broker.Subscribe("tenant-a", "exec-1", 0)
	defer subscription.Close()

	var ids []uint64
	for range 3 {
		select {
		case event := <-subscription.Events():
			ids = append(ids, event.ID)
		case <-time.After(time.Second):
			t.Fatal("replayed event was not delivered")
		}
	}
	// Only the newest three survive: an unbounded log would let one long
	// execution exhaust memory.
	if ids[0] != 8 || ids[2] != 10 {
		t.Fatalf("retained IDs = %v, want the newest three", ids)
	}
}

func TestPublishNeverBlocksOnASlowSubscriber(t *testing.T) {
	t.Parallel()

	broker := events.NewBroker(events.BrokerOptions{SubscriberQueue: 2, BufferPerExecution: 100})
	slow := broker.Subscribe("tenant-a", "exec-1", 0)
	defer slow.Close()

	// The runtime must not be held up by a client that stopped reading. This
	// would deadlock if delivery were synchronous.
	done := make(chan struct{})
	go func() {
		for range 50 {
			broker.Publish(events.Event{TenantID: "tenant-a", ExecutionID: "exec-1", Type: events.NodeStarted})
		}
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Publish blocked on a subscriber that was not reading")
	}
	if !slow.Lagged() {
		t.Error("a subscriber that fell behind was not marked as lagged")
	}
}

// What one write of a fast loop announces arrives at once, and whoever reads
// it still gets all of it, in order.
func TestABurstReachesASlowSubscriberWhole(t *testing.T) {
	t.Parallel()
	const burst = 1000
	for name, forget := range map[string]bool{"while the run goes on": false, "after its history is released": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			broker := events.NewBroker(events.BrokerOptions{})
			reader := broker.Subscribe("tenant-a", "exec-1", 0)
			defer reader.Close()
			for index := range burst {
				broker.Publish(events.Event{TenantID: "tenant-a", ExecutionID: "exec-1", Type: events.NodeStarted, Sequence: index})
			}
			if forget {
				broker.Forget("tenant-a", "exec-1")
			}
			for index := range burst {
				if event, open := <-reader.Events(); !open || event.Sequence != index {
					t.Fatalf("event %d = %d (open %v)", index, event.Sequence, open)
				}
			}
			if forget {
				if _, open := <-reader.Events(); open {
					t.Error("the channel is open after the last event")
				}
			}
			if reader.Lagged() {
				t.Error("a subscriber that was sent everything is marked as lagged")
			}
		})
	}
}

// A reader that leaves, or never reads, holds neither the publisher nor
// anything of its own.
func TestASubscriberThatLeavesABurstLetsGo(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		broker := events.NewBroker(events.BrokerOptions{})
		reader := broker.Subscribe("tenant-a", "exec-1", 0)
		for range 2000 {
			broker.Publish(events.Event{TenantID: "tenant-a", ExecutionID: "exec-1", Type: events.NodeStarted})
		}
		if !reader.Lagged() {
			t.Error("a subscriber more than its queue behind is not marked as lagged")
		}
		reader.Close()
		broker.Forget("tenant-a", "exec-1")
		synctest.Wait()
		for range reader.Events() {
		}
		// The test fails here if anything still waits.
	})
}

func TestCloseStopsDeliveryAndIsIdempotent(t *testing.T) {
	t.Parallel()

	broker := events.NewBroker(events.BrokerOptions{})
	subscription := broker.Subscribe("tenant-a", "exec-1", 0)
	subscription.Close()
	subscription.Close()

	broker.Publish(events.Event{TenantID: "tenant-a", ExecutionID: "exec-1", Type: events.NodeStarted})

	select {
	case _, open := <-subscription.Events():
		if open {
			t.Error("a closed subscription still received an event")
		}
	case <-time.After(50 * time.Millisecond):
		t.Error("a closed subscription's channel was not closed")
	}
}

func TestTerminalEventsAreIdentifiable(t *testing.T) {
	t.Parallel()

	for _, terminal := range []events.Type{events.ExecutionCompleted, events.ExecutionFailed, events.ExecutionCancelled} {
		if !terminal.Terminal() {
			t.Errorf("%s should be terminal", terminal)
		}
	}
	for _, ongoing := range []events.Type{events.ExecutionStarted, events.NodeStarted, events.NodeCompleted, events.NodeFailed, events.WorkflowSaved} {
		if ongoing.Terminal() {
			t.Errorf("%s should not be terminal", ongoing)
		}
	}
}

func TestPublishRedactsEventPayloads(t *testing.T) {
	t.Parallel()

	broker := events.NewBroker(events.BrokerOptions{})
	subscription := broker.Subscribe("tenant-a", "exec-1", 0)
	defer subscription.Close()

	broker.Publish(events.Event{
		TenantID: "tenant-a", ExecutionID: "exec-1", Type: events.NodeCompleted,
		Data: json.RawMessage(`{"headers":{"Authorization":"Bearer live-token"}}`),
	})

	event := <-subscription.Events()
	if string(event.Data) == "" {
		t.Fatal("event data was dropped entirely")
	}
	if contains(string(event.Data), "live-token") {
		t.Fatalf("event payload leaked a credential: %s", event.Data)
	}
}

func TestBrokerForgetsAnExecutionOnceItIsDone(t *testing.T) {
	t.Parallel()

	broker := events.NewBroker(events.BrokerOptions{BufferPerExecution: 10})
	broker.Publish(events.Event{TenantID: "tenant-a", ExecutionID: "exec-1", Type: events.ExecutionStarted})
	broker.Publish(events.Event{TenantID: "tenant-a", ExecutionID: "exec-1", Type: events.ExecutionCompleted})
	broker.Forget("tenant-a", "exec-1")

	subscription := broker.Subscribe("tenant-a", "exec-1", 0)
	defer subscription.Close()

	select {
	case event := <-subscription.Events():
		t.Fatalf("a forgotten execution replayed %#v", event)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestBrokerIsSafeUnderConcurrentUse(t *testing.T) {
	t.Parallel()

	broker := events.NewBroker(events.BrokerOptions{SubscriberQueue: 8, BufferPerExecution: 32})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var group sync.WaitGroup
	for worker := range 8 {
		group.Add(1)
		go func() {
			defer group.Done()
			subscription := broker.Subscribe("tenant-a", "exec-1", 0)
			defer subscription.Close()
			for range 20 {
				broker.Publish(events.Event{TenantID: "tenant-a", ExecutionID: "exec-1", Type: events.NodeStarted})
				select {
				case <-subscription.Events():
				case <-ctx.Done():
					return
				default:
				}
			}
			_ = worker
		}()
	}
	group.Wait()
}

func contains(haystack, needle string) bool {
	return len(needle) > 0 && len(haystack) >= len(needle) && (func() bool {
		for index := 0; index+len(needle) <= len(haystack); index++ {
			if haystack[index:index+len(needle)] == needle {
				return true
			}
		}
		return false
	})()
}

// A run whose steps carry much data keeps only the last of it for a reader that
// comes later, who is told that there was more.
func TestTheHistoryOfOneExecutionIsBoundedByItsData(t *testing.T) {
	broker := events.NewBroker(events.BrokerOptions{BufferBytes: 1000})
	event := func(size int) events.Event {
		return events.Event{TenantID: "t", ExecutionID: "e", Type: events.NodeCompleted, Data: json.RawMessage(`"` + strings.Repeat("x", size-2) + `"`)}
	}
	ids := func() (ids []uint64, truncated bool) {
		subscription := broker.Subscribe("t", "e", 0)
		defer subscription.Close()
		for {
			select {
			case got := <-subscription.Events():
				ids = append(ids, got.ID)
			default:
				return ids, subscription.Truncated()
			}
		}
	}
	for range 5 {
		broker.Publish(event(300))
	}
	if got, truncated := ids(); !slices.Equal(got, []uint64{3, 4, 5}) || !truncated {
		t.Errorf("after five events of 300 bytes it replays %v, truncated %v", got, truncated)
	}
	broker.Publish(event(5000))
	if got, _ := ids(); !slices.Equal(got, []uint64{6}) {
		t.Errorf("after one larger than the bound it replays %v, want that one", got)
	}
	broker.Publish(event(300))
	broker.Publish(event(300))
	if got, _ := ids(); !slices.Equal(got, []uint64{7, 8}) {
		t.Errorf("after two small ones it replays %v", got)
	}
}

// Data that is a good part of what the server has is not kept and sent beside the
// record. What a webhook's caller is answered from is always there.
func TestLargeDataIsLeftToTheRecord(t *testing.T) {
	broker := events.NewBroker(events.BrokerOptions{})
	live := broker.Subscribe("t", "e", 0)
	defer live.Close()
	large := json.RawMessage(`"` + strings.Repeat("x", 1<<20) + `"`)
	small := json.RawMessage(`"` + strings.Repeat("x", 1000) + `"`)
	for _, event := range []events.Event{{Type: events.NodeCompleted, Data: large}, {Type: events.NodeCompleted, Data: small}, {Type: events.WebhookResponse, Data: large}} {
		event.TenantID, event.ExecutionID, event.NodeID = "t", "e", "n"
		broker.Publish(event)
	}
	later := broker.Subscribe("t", "e", 0)
	defer later.Close()
	for name, subscription := range map[string]*events.Subscription{"live": live, "replayed": later} {
		for _, want := range []int{0, len(small), len(large)} {
			if got := <-subscription.Events(); got.NodeID != "n" || len(got.Data) != want || got.DataOmitted != (want == 0) {
				t.Errorf("%s: event %d has %d bytes of data, left out %v, want %d", name, got.ID, len(got.Data), got.DataOmitted, want)
			}
		}
	}
}
