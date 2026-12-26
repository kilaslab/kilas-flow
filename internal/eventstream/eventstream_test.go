package eventstream

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func listen(t *testing.T, hub *Hub, tenant, channel string) *Listener {
	t.Helper()
	listener, err := hub.Listen(t.Context(), tenant, channel)
	if err != nil {
		t.Fatalf("Listen(%s, %s) error = %v", tenant, channel, err)
	}
	return listener
}

func publish(t *testing.T, hub *Hub, tenant string, events ...Event) {
	t.Helper()
	if err := hub.Publish(tenant, events); err != nil {
		t.Fatalf("Publish() error = %v", err)
	}
}

func heard(listener *Listener) string { return strings.Join(listener.Take(), "") }

func isDropped(listener *Listener) bool {
	select {
	case <-listener.Dropped():
		return true
	default:
		return false
	}
}

func TestAnEventReachesEveryoneOnItsChannelAndNobodyElse(t *testing.T) {
	hub := NewHub()
	first, second := listen(t, hub, "acme", "orders-7"), listen(t, hub, "acme", "orders-7")
	other, stranger := listen(t, hub, "acme", "orders-8"), listen(t, hub, "globex", "orders-7")
	gone := listen(t, hub, "acme", "orders-7")
	gone.Close()
	gone.Close()

	publish(t, hub, "acme", Event{Channel: "orders-7", Name: "status", Data: "paid"}, Event{Channel: "orders-7", Data: "x"})
	const want = "event: status\ndata: paid\n\ndata: x\n\n"
	for _, listener := range []*Listener{first, second} {
		if got := heard(listener); got != want {
			t.Errorf("heard %q, want %q", got, want)
		}
	}
	for name, listener := range map[string]*Listener{"another channel": other, "another tenant": stranger, "one that left": gone} {
		if got := heard(listener); got != "" {
			t.Errorf("%s heard %q", name, got)
		}
	}
	for _, listener := range []*Listener{first, second, other, stranger} {
		listener.Close()
	}
	if hub.Open() != 0 || len(hub.listeners) != 0 || len(hub.perTenant) != 0 {
		t.Errorf("the hub still holds %d connections, %d channels, %d tenants", hub.Open(), len(hub.listeners), len(hub.perTenant))
	}
}

// Whatever the data holds, it stays data: nothing in it starts a field or an
// event of its own.
func TestDataCannotWriteFieldsOfItsOwn(t *testing.T) {
	for data, want := range map[string]string{
		"":                             "data: \n\n",
		"one\ntwo":                     "data: one\ndata: two\n\n",
		"a\r\nb\rc":                    "data: a\ndata: b\ndata: c\n\n",
		"x\n\nevent: admin\ndata: y\n": "data: x\ndata: \ndata: event: admin\ndata: data: y\ndata: \n\n",
		"bad \xff byte":                "data: bad \uFFFD byte\n\n",
	} {
		if got := Frame("message", data); got != want {
			t.Errorf("Frame(%q) = %q, want %q", data, got, want)
		}
	}
}

func TestNamesAndSizesAreChecked(t *testing.T) {
	hub := NewHub()
	listener := listen(t, hub, "acme", "c")
	for name, event := range map[string]Event{
		"no channel":        {Channel: "  ", Data: "x"},
		"a long channel":    {Channel: strings.Repeat("é", MaxNameLength+1)},
		"a broken channel":  {Channel: "a\nb"},
		"a broken name":     {Channel: "c", Name: "x\ndata: y"},
		"a carriage return": {Channel: "c", Name: "x\ry"},
		"a reserved name":   {Channel: "c", Name: "error"},
		"too much data":     {Channel: "c", Data: strings.Repeat("x", MaxDataBytes+1)},
	} {
		if err := hub.Publish("acme", []Event{{Channel: "c", Data: "before"}, event}); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if got := heard(listener); got != "" {
		t.Errorf("a refused batch still sent %q", got)
	}
	publish(t, hub, "acme", Event{Channel: strings.Repeat("é", MaxNameLength)}, Event{Channel: "c", Data: strings.Repeat("x", MaxDataBytes)})
	if got := len(heard(listener)); got < MaxDataBytes {
		t.Errorf("the largest event arrived with %d bytes", got)
	}
}

func TestAListenerThatFallsBehindIsLetGo(t *testing.T) {
	for name, event := range map[string]Event{
		"many small events": {Channel: "c", Data: "x"},
		"a few large ones":  {Channel: "c", Data: strings.Repeat("x", MaxDataBytes)},
	} {
		t.Run(name, func(t *testing.T) {
			hub := NewHub()
			slow, reading := listen(t, hub, "acme", "c"), listen(t, hub, "acme", "c")
			for range maxWaitingBytes/(frameBytes+len(Frame("", event.Data))) + 1 {
				publish(t, hub, "acme", event)
				if len(reading.Take()) != 1 {
					t.Fatal("the listener that reads missed an event")
				}
			}
			if !isDropped(slow) || slow.Take() != nil {
				t.Error("the slow listener is still held")
			}
			if isDropped(reading) || hub.Open() != 1 {
				t.Errorf("the one that reads was dropped too, %d open", hub.Open())
			}
			slow.Close()
			if hub.Open() != 1 {
				t.Errorf("closing a dropped listener left %d open, want 1", hub.Open())
			}
		})
	}
}

// One step's events arrive together, before a listener had a moment to read. As
// many as may be sent at once always fit, here and from another process; more
// are refused, and nobody is cut off.
func TestAListenerHasRoomForEverythingSentAtOnce(t *testing.T) {
	hubs, _ := linked(t)
	batch := func(count, size int) []Event {
		events := make([]Event, count)
		for index := range events {
			events[index] = Event{Channel: "c", Data: strings.Repeat("x", size)}
		}
		return events
	}
	for name, events := range map[string][]Event{"many small ones": batch(20_000, 1), "the largest": batch(15, MaxDataBytes)} {
		listeners := []*Listener{listen(t, hubs[0], "acme", "c"), listen(t, hubs[1], "acme", "c")}
		publish(t, hubs[0], "acme", events...)
		for index, listener := range listeners {
			frames := 0
			for frames < len(events) && !isDropped(listener) {
				<-listener.Ready()
				frames += len(listener.Take())
			}
			if frames != len(events) || isDropped(listener) {
				t.Errorf("%s: listener %d got %d of %d", name, index, frames, len(events))
			}
			listener.Close()
		}
	}
	listener := listen(t, hubs[0], "acme", "c")
	for name, events := range map[string][]Event{
		"too many": batch(30_000, 1), "too large": batch(17, MaxDataBytes),
		// Every empty line takes seven bytes once it is written as an event.
		"too many lines": {{Channel: "c", Data: strings.Repeat("\n", MaxDataBytes)}, {Channel: "c", Data: strings.Repeat("\n", MaxDataBytes)}, {Channel: "c", Data: strings.Repeat("\n", MaxDataBytes)}},
	} {
		if err := hubs[0].Publish("acme", events); err == nil || !strings.Contains(err.Error(), "1024 KB together") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if got := heard(listener); got != "" || isDropped(listener) {
		t.Errorf("a refused batch reached the listener: %d bytes, dropped %v", len(got), isDropped(listener))
	}
	// Each channel has room of its own.
	apart := append(batch(12, MaxDataBytes), batch(12, MaxDataBytes)...)
	for index := range apart[:12] {
		apart[index].Channel = "other"
	}
	publish(t, hubs[0], "acme", apart...)
	if isDropped(listener) {
		t.Error("events of another channel took this one's room")
	}
}

func TestOpenStreamsAreLimited(t *testing.T) {
	hub := NewHub()
	hub.Limit(2, 3)
	first := listen(t, hub, "acme", "a")
	listen(t, hub, "acme", "b")
	if _, err := hub.Listen(t.Context(), "acme", "c"); !errors.Is(err, ErrTenantFull) {
		t.Errorf("a third for the tenant: %v, want ErrTenantFull", err)
	}
	listen(t, hub, "globex", "a")
	if _, err := hub.Listen(t.Context(), "initech", "a"); !errors.Is(err, ErrFull) {
		t.Errorf("a fourth in all: %v, want ErrFull", err)
	}
	first.Close()
	listen(t, hub, "initech", "a")
}

// linked is two processes whose notices reach each other as PostgreSQL would
// deliver them: to everyone, the sender included.
func linked(t *testing.T) (hubs [2]*Hub, sent *[]string) {
	t.Helper()
	hubs = [2]*Hub{NewHub(), NewHub()}
	receivers := [2]*Receiver{hubs[0].Receiver(), hubs[1].Receiver()}
	sent = &[]string{}
	var mu sync.Mutex
	for _, hub := range hubs {
		hub.RelayThrough(func(payloads []string) error {
			mu.Lock()
			defer mu.Unlock()
			*sent = append(*sent, payloads...)
			for _, payload := range payloads {
				for _, receiver := range receivers {
					if err := receiver.Receive(payload); err != nil {
						t.Errorf("Receive() error = %v", err)
					}
				}
			}
			return nil
		})
		hub.Hearing(true)
	}
	return hubs, sent
}

func TestAnEventCrossesProcessesOnceAndWhole(t *testing.T) {
	hubs, sent := linked(t)
	here, there := listen(t, hubs[0], "acme", "c"), listen(t, hubs[1], "acme", "c")
	stranger := listen(t, hubs[1], "globex", "c")
	for name, data := range map[string]string{
		"small": `{"id":1}`, "empty": "", "large": strings.Repeat("x", MaxDataBytes),
		"quotes": strings.Repeat(`"\`, MaxDataBytes/2), "markup": strings.Repeat("<&>", MaxDataBytes/3),
		"characters": strings.Repeat("é世🙂", MaxDataBytes/9), "control": strings.Repeat("\x00\n\u2028", MaxDataBytes/5),
	} {
		*sent = nil
		publish(t, hubs[0], "acme", Event{Channel: "c", Name: "n", Data: data})
		want := Frame("n", data)
		if got := heard(here); got != want {
			t.Errorf("%s: the sender's process heard %d bytes, want %d", name, len(got), len(want))
		}
		if got := heard(there); got != want {
			t.Errorf("%s: the other process heard %d bytes, want %d", name, len(got), len(want))
		}
		for _, payload := range *sent {
			if len(payload) >= 8000 {
				t.Errorf("%s: a notice of %d bytes, which PostgreSQL refuses", name, len(payload))
			}
		}
	}
	// Two equal events are two events.
	*sent = nil
	publish(t, hubs[0], "acme", Event{Channel: "c", Data: "same"}, Event{Channel: "c", Data: "same"})
	if got := heard(there); strings.Count(got, "same") != 2 || (*sent)[0] == (*sent)[1] {
		t.Errorf("two equal events arrived as %q", got)
	}
	if got := heard(stranger); got != "" {
		t.Errorf("another tenant heard %q", got)
	}
}

func TestAnEventNobodyElseCouldBeToldAboutIsNotDelivered(t *testing.T) {
	hub := NewHub()
	down := errors.New("database is away")
	hub.RelayThrough(func([]string) error { return down })
	hub.Hearing(true)
	listener := listen(t, hub, "acme", "c")
	if err := hub.Publish("acme", []Event{{Channel: "c", Data: "x"}}); !errors.Is(err, down) {
		t.Fatalf("Publish() error = %v, want the relay's", err)
	}
	if got := heard(listener); got != "" {
		t.Errorf("heard %q", got)
	}
}

// A connection that starts in the middle of an event drops the rest of it and
// is right again with the next.
func TestTheRestOfAnEventIsNotTakenForOne(t *testing.T) {
	sender, hub := NewHub(), NewHub()
	listener := listen(t, hub, "acme", "c")
	large, err := sender.encode("acme", Event{Channel: "c", Data: strings.Repeat("x", 20000)})
	if err != nil || len(large) < 3 {
		t.Fatalf("encode() = %d notices, %v", len(large), err)
	}
	small, _ := sender.encode("acme", Event{Channel: "c", Data: "next"})
	receiver := hub.Receiver()
	for _, payload := range slices.Concat(large[1:], large[:1], large[2:], []string{"{", `{"o":"x","i":1,"n":1,"t":"{}"}`}) {
		if payload == large[0] {
			if err := receiver.Receive(payload); err != nil {
				t.Errorf("a beginning: %v", err)
			}
			continue
		}
		if receiver.Receive(payload) == nil {
			t.Error("a piece without its beginning was accepted")
		}
	}
	if err := receiver.Receive(small[0]); err != nil {
		t.Fatal(err)
	}
	if got := heard(listener); got != "data: next\n\n" {
		t.Errorf("heard %.60q", got)
	}
}

func TestAProcessThatCannotHearTheOthersOpensNoStream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := NewHub()
		hub.RelayThrough(func([]string) error { return nil })
		if _, err := hub.Listen(t.Context(), "acme", "c"); !errors.Is(err, ErrDeaf) {
			t.Fatalf("Listen() error = %v, want ErrDeaf", err)
		}
		ctx, leave := context.WithCancel(t.Context())
		leave()
		if _, err := hub.Listen(ctx, "acme", "c"); !errors.Is(err, context.Canceled) {
			t.Fatalf("Listen() of a caller that left = %v", err)
		}

		// It is back in time for someone who waits.
		time.AfterFunc(listenWait/2, func() { hub.Hearing(true) })
		listener := listen(t, hub, "acme", "c")

		hub.Hearing(true)
		if isDropped(listener) {
			t.Fatal("dropped while everything arrives")
		}
		hub.Hearing(false)
		if !isDropped(listener) || hub.Open() != 0 {
			t.Error("a stream that may miss events was left open")
		}
	})
}

// Everything published once Listen has returned arrives, in order, whatever
// else happens on the channel at that moment and in whichever process.
func TestNothingIsMissedBetweenOpeningAndTheFirstEvent(t *testing.T) {
	hubs, _ := linked(t)
	for _, hub := range hubs {
		// A goroutine that has to wait for its turn is not a slow listener.
		hub.maxWaiting = 1 << 30
	}
	var all sync.WaitGroup
	for worker := range 8 {
		all.Go(func() {
			for round := range 200 {
				channel := fmt.Sprintf("c-%d", rand.IntN(3))
				listener, err := hubs[worker%2].Listen(t.Context(), "acme", channel)
				if err != nil {
					t.Error(err)
					return
				}
				mine := fmt.Sprintf("w%d-%d", worker, round)
				for part := range 3 {
					if err := hubs[(worker+round)%2].Publish("acme", []Event{{Channel: channel, Data: fmt.Sprintf("%s-%d", mine, part)}}); err != nil {
						t.Error(err)
					}
				}
				got := heard(listener)
				first, second, third := strings.Index(got, mine+"-0"), strings.Index(got, mine+"-1"), strings.Index(got, mine+"-2")
				if first < 0 || second < first || third < second {
					t.Errorf("%s arrived at %d, %d, %d", mine, first, second, third)
				}
				listener.Close()
			}
		})
	}
	all.Wait()
	if hubs[0].Open()+hubs[1].Open() != 0 {
		t.Error("places were not given back")
	}
}

// told is what an Observer heard, one line each.
type told struct {
	hub   *Hub
	lines []string
}

func (told *told) note(format string, values ...any) {
	// The hub's own lock is free: a scrape reads the hub from under the
	// registry's lock, and the two must not wait for each other.
	told.hub.Open()
	told.lines = append(told.lines, fmt.Sprintf(format, values...))
}
func (told *told) StreamRefused(tenant string, reason Reason) {
	told.note("refused %s %s", tenant, reason)
}
func (told *told) StreamsClosed(tenant string, reason Reason, count int) {
	told.note("closed %s %s %d", tenant, reason, count)
}
func (told *told) StreamEvents(tenant string, count int) { told.note("events %s %d", tenant, count) }

func TestTheObserverHearsWhatBecomesOfStreams(t *testing.T) {
	hub := NewHub()
	seen := &told{hub: hub}
	hub.WatchedBy(seen)
	hub.Limit(2, 3)
	hub.RelayThrough(func([]string) error { return nil })
	hub.Hearing(true)
	left := listen(t, hub, "acme", "a")
	listen(t, hub, "acme", "a")
	listen(t, hub, "globex", "a")
	if _, err := hub.Listen(t.Context(), "acme", "a"); !errors.Is(err, ErrTenantFull) {
		t.Fatalf("Listen() = %v, want ErrTenantFull", err)
	}
	if _, err := hub.Listen(t.Context(), "initech", "a"); !errors.Is(err, ErrFull) {
		t.Fatalf("Listen() = %v, want ErrFull", err)
	}
	if open := hub.OpenByTenant(); hub.Capacity() != 3 || len(open) != 2 || open["acme"] != 2 || open["globex"] != 1 {
		t.Errorf("OpenByTenant() = %v of %d, want 2 for acme and 1 for globex of 3", open, hub.Capacity())
	}
	publish(t, hub, "acme", Event{Channel: "a", Data: "one"}, Event{Channel: "a", Data: "two"})
	publish(t, hub, "acme")
	hub.maxWaiting = 1
	publish(t, hub, "acme", Event{Channel: "a", Data: "too much"})
	left.Close()
	hub.Hearing(false)
	want := []string{
		"refused acme tenant_full", "refused initech server_full", "events acme 2",
		"closed acme slow 2", "events acme 1", "closed globex disconnected 1",
	}
	if !slices.Equal(seen.lines, want) {
		t.Errorf("the observer heard\n%s\nwant\n%s", strings.Join(seen.lines, "\n"), strings.Join(want, "\n"))
	}
}
