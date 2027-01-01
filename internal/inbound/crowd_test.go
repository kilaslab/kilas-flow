package inbound_test

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/inbound"
)

// little is room for a few, of which one may always come in.
type little struct{ full atomic.Bool }

func (*little) Limit() int64         { return 4 * inbound.PerConnection }
func (room *little) Fits(int64) bool { return !room.full.Load() }

type unlimited struct{}

func (unlimited) Limit() int64    { return 0 }
func (unlimited) Fits(int64) bool { return false }

// crowd is a server whose requests stay until they are let go.
type crowd struct {
	address string
	inside  atomic.Int64
	letGo   chan struct{}
}

func crowded(t *testing.T, room inbound.Room) *crowd {
	t.Helper()
	crowd := &crowd{letGo: make(chan struct{})}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	crowd.address = "http://" + listener.Addr().String()
	server := &http.Server{ReadHeaderTimeout: time.Minute, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/stay" {
			crowd.inside.Add(1)
			<-crowd.letGo
		}
		_, _ = io.WriteString(w, "ok")
	})}
	over := make(chan error, 1)
	go func() { over <- server.Serve(inbound.Outside(server, listener, room)) }()
	t.Cleanup(func() {
		if err := server.Close(); err != nil {
			t.Error(err)
		}
		if err := <-over; err != http.ErrServerClosed {
			t.Errorf("Serve() = %v", err)
		}
	})
	return crowd
}

func (crowd *crowd) ask(client *http.Client, path string) (ends bool, err error) {
	response, err := client.Get(crowd.address + path)
	if err != nil {
		return false, err
	}
	defer func() { _ = response.Body.Close() }()
	if answer, err := io.ReadAll(response.Body); err != nil || string(answer) != "ok" {
		return false, fmt.Errorf("%q %v", answer, err)
	}
	return response.Close, nil
}

func until(t *testing.T, what string, done func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); !done(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%s: not within 20 seconds", what)
		}
	}
}

// Those who come while there is no room wait, and have their answers once there is.
func TestConnectionsWaitOutsideUntilThereIsRoom(t *testing.T) {
	inbound.LetNobodyIn(t)
	room := &little{}
	crowd := crowded(t, room)
	var group sync.WaitGroup
	stay := func() {
		group.Go(func() {
			client := &http.Client{Transport: &http.Transport{}}
			defer client.CloseIdleConnections()
			if _, err := crowd.ask(client, "/stay"); err != nil {
				t.Error(err)
			}
		})
	}
	for range 3 {
		stay()
	}
	until(t, "three come in", func() bool { return crowd.inside.Load() == 3 })
	// The next one may be let in by an Accept that waits already.
	room.full.Store(true)
	for range 6 {
		stay()
	}
	time.Sleep(200 * time.Millisecond)
	if inside := crowd.inside.Load(); inside > 4 {
		t.Errorf("%d are inside, want those who were and no more than one", inside)
	}
	room.full.Store(false)
	until(t, "all come in", func() bool { return crowd.inside.Load() == 9 })
	close(crowd.letGo)
	group.Wait()
}

// Whoever has a connection gives it up while others wait outside.
func TestAConnectionEndsWhileOthersWaitOutside(t *testing.T) {
	inbound.LetNobodyIn(t)
	room := &little{}
	crowd := crowded(t, room)
	defer close(crowd.letGo)
	kept := &http.Client{Transport: &http.Transport{MaxConnsPerHost: 1}}
	defer kept.CloseIdleConnections()
	if ends, err := crowd.ask(kept, "/"); ends || err != nil {
		t.Fatalf("with room the connection ends = %t, %v", ends, err)
	}
	stay := func() {
		go func() { _, _ = crowd.ask(&http.Client{Transport: &http.Transport{}}, "/stay") }()
	}
	stay()
	until(t, "one stays", func() bool { return crowd.inside.Load() == 1 })
	room.full.Store(true)
	stay() // by the Accept that waited
	until(t, "the connection ends", func() bool {
		ends, err := crowd.ask(kept, "/")
		if err != nil {
			t.Fatal(err)
		}
		return ends
	})
}

// However short memory is, one comes in now and then, and with nothing that limits it
// everybody does.
func TestSomebodyAlwaysComesIn(t *testing.T) {
	full := &little{}
	full.full.Store(true)
	for name, room := range map[string]inbound.Room{"no room": full, "no limit": unlimited{}} {
		t.Run(name, func(t *testing.T) {
			crowd := crowded(t, room)
			defer close(crowd.letGo)
			for range 5 {
				go func() { _, _ = crowd.ask(&http.Client{Transport: &http.Transport{}}, "/stay") }()
			}
			until(t, "all come in", func() bool { return crowd.inside.Load() == 5 })
		})
	}
}

// turning is a server that has the requests to /run take turns.
type turning struct {
	address string
	inside  atomic.Int64
	mu      sync.Mutex
	order   []string
	letGo   chan struct{}
}

func turns(t *testing.T, room inbound.Room) *turning {
	t.Helper()
	turning := &turning{letGo: make(chan struct{})}
	server := httptest.NewServer(inbound.Turns(room, func(r *http.Request) bool { return r.URL.Path == "/run" }, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/run" && r.Context().Err() == nil {
			turning.mu.Lock()
			turning.order = append(turning.order, r.URL.RawQuery)
			turning.mu.Unlock()
			turning.inside.Add(1)
			<-turning.letGo
			turning.inside.Add(-1)
		}
	})))
	t.Cleanup(server.Close)
	turning.address = server.URL
	return turning
}

func (turning *turning) ask(ctx context.Context, path string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, turning.address+path, nil)
	if err != nil {
		return err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	return response.Body.Close()
}

// Requests that start a run come in one after the other, in the order they came. Others
// don't wait for them, and one that is given up on leaves the line.
func TestRequestsThatStartARunTakeTurns(t *testing.T) {
	inbound.LetNobodyIn(t)
	room := &little{}
	room.full.Store(true)
	turning := turns(t, room)
	var group sync.WaitGroup
	for place := range 4 {
		ctx, giveUp := context.WithCancel(t.Context())
		defer giveUp()
		group.Go(func() {
			if err := turning.ask(ctx, fmt.Sprint("/run?", place)); (err != nil) != (place == 2) {
				t.Errorf("request %d: %v", place, err)
			}
		})
		time.Sleep(50 * time.Millisecond)
		if place == 2 {
			giveUp()
		}
	}
	if inside := turning.inside.Load(); inside != 1 {
		t.Errorf("%d are inside, want 1", inside)
	}
	if err := turning.ask(t.Context(), "/health"); err != nil {
		t.Error(err)
	}
	for range 3 {
		turning.letGo <- struct{}{}
	}
	group.Wait()
	if order := strings.Join(turning.order, " "); order != "0 1 3" {
		t.Errorf("they came in as %s, want 0 1 3", order)
	}
}

// Who waits comes in once there is room, though nobody leaves, and with nothing that
// limits it at once.
func TestRequestsComeInOnceThereIsRoom(t *testing.T) {
	inbound.LetNobodyIn(t)
	room := &little{}
	room.full.Store(true)
	for name, room := range map[string]inbound.Room{"room": room, "no limit": unlimited{}} {
		t.Run(name, func(t *testing.T) {
			turning := turns(t, room)
			var group sync.WaitGroup
			for range 5 {
				group.Go(func() {
					if err := turning.ask(t.Context(), "/run"); err != nil {
						t.Error(err)
					}
				})
			}
			if little, ok := room.(*little); ok {
				time.Sleep(100 * time.Millisecond)
				if inside := turning.inside.Load(); inside != 1 {
					t.Errorf("%d are inside, want 1", inside)
				}
				little.full.Store(false)
			}
			until(t, "all come in", func() bool { return turning.inside.Load() == 5 })
			close(turning.letGo)
			group.Wait()
		})
	}
}

// When the server stops, those that wait are not kept: what they get is the answer of a
// server that stops.
func TestAStoppingServerAnswersThoseThatWait(t *testing.T) {
	inbound.LetNobodyIn(t)
	room := &little{}
	room.full.Store(true)
	stay := make(chan struct{})
	var answered atomic.Int64
	handler := inbound.Turns(room, func(*http.Request) bool { return true }, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/stay" {
			<-stay
			return
		}
		if r.Context().Err() == nil {
			t.Error("one came in without room")
		}
		answered.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	stopping, stop := context.WithCancel(t.Context())
	var group sync.WaitGroup
	ask := func(path string, want int) {
		answer := httptest.NewRecorder()
		handler.ServeHTTP(answer, httptest.NewRequestWithContext(stopping, http.MethodPost, path, nil))
		if answer.Code != want {
			t.Errorf("%s: %d, want %d", path, answer.Code, want)
		}
	}
	group.Go(func() { ask("/stay", http.StatusOK) })
	time.Sleep(50 * time.Millisecond)
	for range 3 {
		group.Go(func() { ask("/run", http.StatusServiceUnavailable) })
	}
	time.Sleep(50 * time.Millisecond)
	if early := answered.Load(); early != 0 {
		t.Errorf("%d did not wait", early)
	}
	stop()
	until(t, "all are answered", func() bool { return answered.Load() == 3 })
	close(stay)
	group.Wait()
}
