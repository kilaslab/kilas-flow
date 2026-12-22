package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/events"
)

// slowRelay is a service whose database takes the notices one call at a time,
// each when the test lets it.
func slowRelay(t *testing.T) (service *Service, logged *bytes.Buffer, calls chan []string, answer chan error) {
	t.Helper()
	calls, answer, logged = make(chan []string), make(chan error), &bytes.Buffer{}
	service = &Service{
		workerID: "w", log: slog.New(slog.NewTextHandler(logged, nil)),
		relaySend: func(_ string, payloads []string) error {
			calls <- payloads
			return <-answer
		},
	}
	return service, logged, calls, answer
}

func nodeStarted(node string) events.Event {
	return events.Event{TenantID: "t", ExecutionID: "e", NodeID: node, Type: events.NodeStarted, At: time.Unix(1, 0)}
}

func relayedNodes(t *testing.T, payloads []string) []string {
	t.Helper()
	nodes := make([]string, 0, len(payloads))
	for _, payload := range payloads {
		notice, err := decodeEventNotice(payload)
		if err != nil {
			t.Fatal(err)
		}
		nodes = append(nodes, notice.NodeID)
	}
	return nodes
}

// A run does not wait for its notices, and those published while one call is
// under way go out together in the next, in their order.
func TestNoticesPublishedDuringACallGoOutTogether(t *testing.T) {
	t.Parallel()
	service, logged, calls, answer := slowRelay(t)
	service.publish(nodeStarted("first"))
	if got := relayedNodes(t, <-calls); !slices.Equal(got, []string{"first"}) {
		t.Fatalf("the first call sent %v", got)
	}
	want := []string{}
	for index := range 20 {
		want = append(want, fmt.Sprint(index))
		service.publish(nodeStarted(want[index]))
	}
	// A call that fails costs its own notices, not the ones behind it.
	answer <- errors.New("the database is away")
	if got := relayedNodes(t, <-calls); !slices.Equal(got, want) {
		t.Fatalf("the second call sent %v, want %v", got, want)
	}

	// Whoever stops the server waits for the last of them.
	waited := make(chan struct{})
	go func() { service.relay.wait(context.Background()); close(waited) }()
	select {
	case <-waited:
		t.Fatal("wait returned while notices were being sent")
	case <-time.After(20 * time.Millisecond):
	}
	answer <- nil
	select {
	case <-waited:
	case <-time.After(5 * time.Second):
		t.Fatal("wait did not return once everything was sent")
	}
	if !strings.Contains(logged.String(), "the database is away") {
		t.Errorf("a failed call left no log line: %q", logged)
	}

	// And it starts again.
	service.publish(nodeStarted("later"))
	if got := relayedNodes(t, <-calls); !slices.Equal(got, []string{"later"}) {
		t.Fatalf("after a rest the relay sent %v", got)
	}
	expired, cancel := context.WithCancel(context.Background())
	cancel()
	service.relay.wait(expired) // does not hang on a database that is away
	answer <- nil
	service.relay.wait(context.Background())
}

// A database that stays away costs a bounded amount of memory and one line.
func TestNoticesNobodyTakesAreDroppedAndCounted(t *testing.T) {
	t.Parallel()
	service, logged, calls, answer := slowRelay(t)
	service.publish(nodeStarted("first"))
	<-calls
	node := strings.Repeat("n", 4096)
	published := 2 * relayQueueBytes / len(node)
	for range published {
		service.publish(nodeStarted(node))
	}
	service.relay.mu.Lock()
	if service.relay.bytes > relayQueueBytes {
		t.Errorf("%d bytes wait, more than %d", service.relay.bytes, relayQueueBytes)
	}
	service.relay.mu.Unlock()
	// How a run ended is kept all the same: its reader waits for nothing else.
	service.publish(events.Event{TenantID: "t", ExecutionID: "e", Type: events.ExecutionCompleted, At: time.Unix(2, 0)})
	answer <- nil
	last := <-calls
	kept := len(last) - 1
	if notice, err := decodeEventNotice(last[kept]); err != nil || notice.Type != events.ExecutionCompleted {
		t.Errorf("the end of the run was not relayed: %+v, %v", notice, err)
	}
	answer <- nil
	service.relay.wait(context.Background())
	if want := fmt.Sprintf("events=%d", published-kept); kept == 0 || !strings.Contains(logged.String(), want) {
		t.Errorf("kept %d of %d, and the log does not say %s: %q", kept, published, want, logged)
	}
}

// The database's notice about a run queued here is skipped once: a worker was
// woken for it already. Any other run's wakes one.
func TestAProcessKnowsTheRunsItQueued(t *testing.T) {
	t.Parallel()
	service := &Service{}
	service.own.add("mine")
	if service.own.forget("theirs") || !service.own.forget("mine") || service.own.forget("mine") {
		t.Error("a run is this process's own exactly once")
	}
	// One whose notice never came is not remembered for ever.
	service.own.add("old")
	service.own.queued["old"] = time.Now().Add(-2 * ownRunsRemembered)
	service.own.swept = time.Time{}
	service.own.add("new")
	if len(service.own.queued) != 1 {
		t.Errorf("remembered %v, want only the new run", service.own.queued)
	}
}
