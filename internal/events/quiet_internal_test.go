package events

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// dataOf is event data of exactly size bytes.
func dataOf(size int) json.RawMessage {
	return json.RawMessage(`"` + strings.Repeat("x", size-2) + `"`)
}

func step(broker *Broker, id string, size int) {
	broker.Publish(Event{TenantID: "t", ExecutionID: id, Type: NodeCompleted, Data: dataOf(size)})
}

// sizes is how much data each event of a run's replay has.
func sizes(broker *Broker, id string, after uint64) []int {
	subscription := broker.Subscribe("t", id, after)
	subscription.Close()
	var found []int
	for event := range subscription.Events() {
		if event.DataOmitted != ((event.Type == NodeCompleted || event.Type == WebhookResponse) && len(event.Data) == 0) {
			panic("an event says that its data was left out when it was not, or the other way round")
		}
		found = append(found, len(event.Data))
	}
	return found
}

// check recounts what the broker keeps count of.
func (broker *Broker) check(t *testing.T) {
	t.Helper()
	broker.mu.Lock()
	defer broker.mu.Unlock()
	quiet, listed, finished := 0, 0, 0
	for key, current := range broker.streams {
		bytes, spare := 0, 0
		for _, event := range current.history {
			bytes += len(event.Data)
			spare += spareData(event)
		}
		if bytes != current.bytes || spare != current.spare {
			t.Fatalf("%s: counted %d bytes and %d to spare, holds %d and %d", key.executionID, current.bytes, current.spare, bytes, spare)
		}
		if want := !current.finished && len(current.subscribers) == 0 && spare > 0; want != (current.place != nil) {
			t.Fatalf("%s: listed as quiet %v, want %v", key.executionID, current.place != nil, want)
		}
		if current.place != nil {
			quiet += spare
			listed++
		}
	}
	for _, entry := range broker.finished {
		finished += entry.stream.bytes
	}
	if quiet != broker.quietBytes || listed != broker.quiet.Len() || finished != broker.finishedBytes {
		t.Fatalf("counted %d quiet bytes in %d streams and %d finished, hold %d in %d and %d",
			broker.quietBytes, broker.quiet.Len(), broker.finishedBytes, quiet, listed, finished)
	}
	if quiet > broker.options.QuietBytes {
		t.Fatalf("hold %d quiet bytes, want at most %d", quiet, broker.options.QuietBytes)
	}
}

// Runs that wait keep every event, and the longest quiet ones give their data up
// for the others.
func TestQuietRunsShareABound(t *testing.T) {
	t.Parallel()
	broker := NewBroker(BrokerOptions{QuietBytes: 10_000})
	watched := broker.Subscribe("t", "watched", 0)
	defer watched.Close()
	for _, id := range []string{"watched", "a", "b", "c"} {
		step(broker, id, 2000)
		step(broker, id, 2000)
		step(broker, id, 100)
	}
	broker.check(t)
	// b has an event again, so c is the longest quiet one by now, after a.
	step(broker, "b", 3000)
	broker.check(t)
	for id, want := range map[string][]int{
		"watched": {2000, 2000, 100},
		"a":       {0, 0, 100},
		"b":       {2000, 2000, 100, 3000},
		"c":       {0, 2000, 100},
	} {
		if got := sizes(broker, id, 0); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s replays %v, want %v", id, got, want)
		}
		broker.check(t)
	}
	if got := sizes(broker, "c", 1); fmt.Sprint(got) != fmt.Sprint([]int{2000, 100}) {
		t.Errorf("after its first event c replays %v, want what follows it", got)
	}
}

// A run that gave up part of its data stays the first to give up the rest.
func TestTheLongestQuietRunGivesUpAllItsDataFirst(t *testing.T) {
	t.Parallel()
	broker := NewBroker(BrokerOptions{QuietBytes: 6000})
	for _, id := range []string{"a", "a", "b", "c", "d"} {
		step(broker, id, 2000)
		broker.check(t)
	}
	for id, want := range map[string][]int{"a": {0, 0}, "b": {2000}, "c": {2000}, "d": {2000}} {
		if got := sizes(broker, id, 0); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s replays %v, want %v", id, got, want)
		}
	}
}

// A run somebody watches loses nothing, however much it and the others hold. Its
// data counts from the moment the last reader leaves.
func TestAWatchedRunKeepsItsData(t *testing.T) {
	t.Parallel()
	broker := NewBroker(BrokerOptions{QuietBytes: 5000})
	first, second := broker.Subscribe("t", "run", 0), broker.Subscribe("t", "run", 0)
	for range 10 {
		step(broker, "run", 2000)
		step(broker, "other", 2000)
	}
	first.Close()
	broker.check(t)
	for index, size := range sizes(broker, "run", 0) {
		if size != 2000 {
			t.Errorf("event %d replays %d bytes to a second reader, want 2000", index+1, size)
		}
	}
	received := 0
	second.Close()
	for event := range second.Events() {
		if len(event.Data) != 2000 {
			t.Errorf("event %d reached its reader with %d bytes, want 2000", event.ID, len(event.Data))
		}
		received++
	}
	if received != 10 {
		t.Errorf("the reader got %d events, want 10", received)
	}
	broker.check(t)
	if got := sizes(broker, "run", 0); fmt.Sprint(got) != fmt.Sprint([]int{0, 0, 0, 0, 0, 0, 0, 0, 2000, 2000}) {
		t.Errorf("once nobody reads it, the run replays %v, want ten events and the data of the last two", got)
	}
}

// The caller of a webhook may start to read after the run answered it, and is
// answered from that event.
func TestAnAnswerKeepsItsData(t *testing.T) {
	t.Parallel()
	broker := NewBroker(BrokerOptions{QuietBytes: 2000})
	broker.Publish(Event{TenantID: "t", ExecutionID: "run", Type: WebhookResponse, Data: dataOf(5000)})
	for range 5 {
		step(broker, "run", 2000)
		step(broker, "other", 2000)
	}
	broker.check(t)
	if got := sizes(broker, "run", 0); got[0] != 5000 {
		t.Errorf("the answer replays %d bytes, want 5000", got[0])
	}
}

// Once a caller has read the answer it counts as the rest does: a run that answers
// and then waits for days must not keep it.
func TestAnAnswerSomebodyReadIsLetGo(t *testing.T) {
	t.Parallel()
	broker := NewBroker(BrokerOptions{QuietBytes: 2000})
	answer := func(id string) {
		broker.Publish(Event{TenantID: "t", ExecutionID: id, Type: WebhookResponse, Data: dataOf(5000)})
	}
	// One caller reads before the answer, the other after it.
	early := broker.Subscribe("t", "early", 0)
	answer("early")
	answer("late")
	late := broker.Subscribe("t", "late", 0)
	for name, caller := range map[string]*Subscription{"early": early, "late": late} {
		if event := <-caller.Events(); len(event.Data) != 5000 {
			t.Errorf("the %s caller got %d bytes, want 5000", name, len(event.Data))
		}
		caller.Close()
		broker.check(t)
		if got := sizes(broker, name, 0); fmt.Sprint(got) != fmt.Sprint([]int{0}) {
			t.Errorf("after its caller left %s replays %v, want the event without its data", name, got)
		}
	}
}

// Whatever order runs start, go on, end, are cancelled, are read and are
// forgotten in, the counts hold, and at the end nothing is left.
func TestTheCountsHoldInAnyOrder(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		for seed := range int64(20) {
			random := rand.New(rand.NewSource(seed))
			broker := NewBroker(BrokerOptions{QuietBytes: 20_000, FinishedBytes: 15_000, BufferBytes: 12_000, BufferPerExecution: 8})
			var readers []*Subscription
			for range 3000 {
				id := fmt.Sprint(random.Intn(12))
				switch random.Intn(12) {
				case 0:
					broker.Publish(Event{TenantID: "t", ExecutionID: id, Type: ExecutionCompleted})
				case 1:
					broker.Publish(Event{TenantID: "t", ExecutionID: id, Type: ExecutionCancelled, Data: dataOf(1500)})
				case 2:
					readers = append(readers, broker.Subscribe("t", id, uint64(random.Intn(10))))
				case 3, 4:
					if len(readers) > 0 {
						index := random.Intn(len(readers))
						readers[index].Close()
						readers = append(readers[:index], readers[index+1:]...)
					}
				case 5:
					broker.Forget("t", id)
				case 6:
					time.Sleep(time.Duration(random.Intn(40)) * time.Second)
				case 7:
					if random.Intn(20) == 0 {
						time.Sleep(90 * time.Minute)
					}
				case 8:
					broker.Publish(Event{TenantID: "t", ExecutionID: id, Type: WebhookResponse, Data: dataOf(3000)})
				default:
					step(broker, id, 2+random.Intn(6000))
				}
				broker.check(t)
			}
			for _, reader := range readers {
				reader.Close()
			}
			time.Sleep(3 * time.Hour)
			if streams, finished, bytes := broker.held(); streams != 0 || finished != 0 || bytes != 0 || broker.quiet.Len() != 0 || broker.quietBytes != 0 {
				t.Fatalf("held %d streams, %d finished with %d bytes, %d quiet with %d bytes, want nothing",
					streams, finished, bytes, broker.quiet.Len(), broker.quietBytes)
			}
		}
	})
}

func TestQuietRunsAreCountedRightUnderConcurrentUse(t *testing.T) {
	t.Parallel()
	broker := NewBroker(BrokerOptions{QuietBytes: 50_000})
	var group sync.WaitGroup
	for worker := range 8 {
		group.Go(func() {
			for index := range 500 {
				id := fmt.Sprint((worker + index) % 20)
				step(broker, id, 2000)
				if index%5 == 0 {
					sizes(broker, id, 0)
				}
				if index%50 == 0 {
					broker.Publish(Event{TenantID: "t", ExecutionID: id, Type: ExecutionFailed})
				}
			}
		})
	}
	group.Wait()
	broker.check(t)
}

// An event of one run costs the same however many others wait.
func BenchmarkPublishWhileRunsWait(b *testing.B) {
	for _, waiting := range []int{0, 5000} {
		b.Run(fmt.Sprint(waiting), func(b *testing.B) {
			broker := NewBroker(BrokerOptions{QuietBytes: 4 << 20})
			for index := range waiting {
				step(broker, fmt.Sprint("waits", index), 20_000)
			}
			data := dataOf(20_000)
			b.ResetTimer()
			for index := range b.N {
				broker.Publish(Event{TenantID: "t", ExecutionID: fmt.Sprint("run", index%100), Type: NodeCompleted, Data: data})
			}
		})
	}
}

// The answer of a run that was started by hand has no caller who may still come for it.
// It lets its data go as any other event does.
func TestAnAnswerThatNobodyAskedForIsLetGo(t *testing.T) {
	t.Parallel()
	for _, unasked := range []bool{false, true} {
		broker := NewBroker(BrokerOptions{QuietBytes: 5000})
		broker.Publish(Event{TenantID: "t", ExecutionID: "answered", Type: WebhookResponse, Unasked: unasked, Data: json.RawMessage(`"` + strings.Repeat("a", 4000) + `"`)})
		step(broker, "answered", 2000)
		step(broker, "other", 4000)
		broker.check(t)
		feed := broker.Subscribe("t", "answered", 0)
		if answer := <-feed.Events(); answer.DataOmitted != unasked {
			t.Errorf("unasked %t: the answer's data is let go: %t", unasked, answer.DataOmitted)
		}
		feed.Close()
	}
}
