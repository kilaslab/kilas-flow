package events

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func publishRun(broker *Broker, id string, data json.RawMessage) {
	broker.Publish(Event{TenantID: "t", ExecutionID: id, Type: NodeCompleted, Data: data})
	broker.Publish(Event{TenantID: "t", ExecutionID: id, Type: ExecutionCompleted})
}

func (broker *Broker) held() (streams, finished, bytes int) {
	broker.mu.Lock()
	defer broker.mu.Unlock()
	return len(broker.streams), len(broker.finished), broker.finishedBytes
}

// A server that has run many executions holds none of their outputs a minute
// after the last one, without another event to prompt it.
func TestFinishedHistoriesAreReleased(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		broker := NewBroker(BrokerOptions{})
		for index := range 100 {
			publishRun(broker, fmt.Sprint(index), json.RawMessage(`{"n":1}`))
			time.Sleep(time.Second)
		}
		if streams, finished, bytes := broker.held(); streams != 59 && streams != 60 || finished != streams || bytes != 7*streams {
			t.Errorf("held %d streams, %d finished, %d bytes, want the last minute's and nothing older", streams, finished, bytes)
		}
		broker.Publish(Event{TenantID: "t", ExecutionID: "running", Type: NodeCompleted})
		time.Sleep(2 * time.Minute)
		if streams, finished, bytes := broker.held(); streams != 1 || finished != 0 || bytes != 0 {
			t.Errorf("after a quiet spell held %d streams, %d finished, %d bytes, want only the run still going", streams, finished, bytes)
		}
		// Paused here and ended in another process, which this one never hears.
		reader := broker.Subscribe("t", "running", 0)
		time.Sleep(3 * time.Hour)
		if streams, _, _ := broker.held(); streams != 1 {
			t.Errorf("held %d streams, want a run somebody watches kept", streams)
		}
		reader.Close()
		time.Sleep(2 * time.Minute)
		if streams, _, _ := broker.held(); streams != 0 {
			t.Errorf("held %d streams, want a run gone quiet for hours released", streams)
		}
	})
}

func TestFinishedHistoriesAreBoundedInSize(t *testing.T) {
	t.Parallel()
	broker := NewBroker(BrokerOptions{FinishedBytes: 1000})
	data := json.RawMessage(`"` + strings.Repeat("x", 398) + `"`)
	for index := range 10 {
		publishRun(broker, fmt.Sprint(index), data)
	}
	if streams, _, bytes := broker.held(); streams != 2 || bytes != 800 {
		t.Errorf("held %d streams and %d bytes, want the two newest, 800 bytes", streams, bytes)
	}
	// One run over the bound on its own is still there to be replayed.
	publishRun(broker, "big", json.RawMessage(`"`+strings.Repeat("x", 5000)+`"`))
	if streams, _, _ := broker.held(); streams != 1 {
		t.Errorf("held %d streams, want only the big one", streams)
	}
	subscription := broker.Subscribe("t", "big", 0)
	defer subscription.Close()
	if event := <-subscription.Events(); event.Type != NodeCompleted {
		t.Errorf("replay began with %s, want the run's first event", event.Type)
	}
}

// Releasing a stream ends the subscriptions that are still open on it, after
// what they were already sent.
func TestReleaseClosesRemainingSubscriptions(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		broker := NewBroker(BrokerOptions{})
		subscription := broker.Subscribe("t", "a", 0)
		publishRun(broker, "a", nil)
		time.Sleep(2 * time.Minute)
		var seen []Type
		for event := range subscription.Events() {
			seen = append(seen, event.Type)
		}
		if len(seen) != 2 || !seen[1].Terminal() {
			t.Errorf("events = %v, want both and then the end", seen)
		}
		// A run id seen again starts over rather than touching the old count.
		publishRun(broker, "a", json.RawMessage(`1`))
		broker.Forget("t", "a")
		publishRun(broker, "a", json.RawMessage(`1`))
		time.Sleep(2 * time.Minute)
		if streams, finished, bytes := broker.held(); streams != 0 || finished != 0 || bytes != 0 {
			t.Errorf("held %d streams, %d finished, %d bytes, want nothing", streams, finished, bytes)
		}
	})
}

func TestSubscribingToNothingLeavesNothing(t *testing.T) {
	t.Parallel()
	broker := NewBroker(BrokerOptions{})
	broker.Subscribe("t", "unknown", 0).Close()
	if streams, _, _ := broker.held(); streams != 0 {
		t.Errorf("held %d streams, want none", streams)
	}
}
