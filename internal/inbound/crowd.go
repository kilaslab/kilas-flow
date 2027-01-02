package inbound

import (
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// A request takes memory however small it is, and many that come at once take all there
// is. So while memory is short because of them, those that come next wait, in the order
// they came: a request that starts a run before anything is done for it, where it takes a
// third of what it does later on, and a connection with the system before it is accepted,
// where it takes next to nothing. A sender notices only that the answer takes longer, and
// has nothing to send again.
//
// Requests that start no run, as those that ask whether the server is alive, don't wait
// behind the others, as long as their connections are accepted.

const (
	// perConnection is about what a connection with a request takes at first, and
	// perRun what one that starts a run takes beside that: its goroutine, with what it is
	// in the middle of, and what is made of a small request.
	perConnection = 32 << 10
	perRun        = 64 << 10
	// connectionsAlways and runsAlways are the parts of the memory that they may always have.
	connectionsAlways = 4
	runsAlways        = 8
)

// They are variables for tests, which would wait for them.
var (
	// lookAgain is how long it takes to look again whether there is room.
	lookAgain = 5 * time.Millisecond
	// oneMore is after how long one comes in although there is no room, for it may be
	// something else that takes the memory.
	oneMore = 100 * time.Millisecond
	// shown is after how long one has taken what it takes, if it was not over by then.
	shown = 10 * time.Second
)

// Room is how much memory there is for requests.
type Room interface {
	// Limit is how much there is in all, or 0 if nothing limits it.
	Limit() int64
	// Fits reports whether there is room for so much beside what is held.
	Fits(bytes int64) bool
}

// crowd are those that are inside.
type crowd struct {
	room Room
	// each is what one takes, and few how many may always be inside.
	each, few int64

	mu     sync.Mutex
	inside int64
	// fresh is how many of them don't show yet in what is held. They are all in recent.
	fresh  int64
	recent []*guest // oldest first
	// last is when one came in.
	last time.Time
}

type guest struct {
	since time.Time
	fresh bool
}

func newCrowd(room Room, each, always int64) *crowd {
	return &crowd{room: room, each: each, few: max(room.Limit()/always/each, 1)}
}

// full reports whether the next one has to wait. The caller holds the lock.
func (crowd *crowd) full() bool {
	for len(crowd.recent) > 0 && (!crowd.recent[0].fresh || time.Since(crowd.recent[0].since) > shown) {
		crowd.show(crowd.recent[0])
		crowd.recent = crowd.recent[1:]
	}
	return crowd.inside >= crowd.few && time.Since(crowd.last) < oneMore && !crowd.room.Fits((crowd.fresh+1)*crowd.each)
}

// comes takes one in. The caller holds the lock.
func (crowd *crowd) comes() *guest {
	came := &guest{since: time.Now(), fresh: true}
	crowd.inside, crowd.fresh, crowd.last = crowd.inside+1, crowd.fresh+1, came.since
	crowd.recent = append(crowd.recent, came)
	return came
}

// goes is its end. The caller holds the lock.
func (crowd *crowd) goes(came *guest) {
	crowd.show(came)
	crowd.inside--
}

// show stops counting one beside what is held. The caller holds the lock.
func (crowd *crowd) show(came *guest) {
	if came.fresh {
		came.fresh = false
		crowd.fresh--
	}
}

// Turns has the requests that start a run wait while there is no room for them. One whose
// context ends meanwhile goes on at once, for next knows what to answer then.
func Turns(room Room, starts func(*http.Request) bool, next http.Handler) http.Handler {
	if room.Limit() <= 0 {
		return next
	}
	line := &line{crowd: newCrowd(room, perRun, runsAlways)}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if starts(r) {
			if came := line.enter(r); came != nil {
				defer line.leave(came)
			}
		}
		next.ServeHTTP(w, r)
	})
}

// line are the requests that wait.
type line struct {
	*crowd
	waiting []*waiter // oldest first
	// looking is whether somebody looks again and again whether there is room.
	looking bool
}

type waiter struct {
	came chan *guest
	gone bool
}

// enter waits for the request's turn. It returns nil if the request ends before.
func (line *line) enter(r *http.Request) *guest {
	line.mu.Lock()
	if len(line.waiting) == 0 && !line.full() {
		defer line.mu.Unlock()
		return line.comes()
	}
	waits := &waiter{came: make(chan *guest, 1)}
	line.waiting = append(line.waiting, waits)
	if !line.looking {
		line.looking = true
		go line.look()
	}
	line.mu.Unlock()
	select {
	case came := <-waits.came:
		return came
	case <-r.Context().Done():
	}
	line.mu.Lock()
	defer line.mu.Unlock()
	waits.gone = true
	select {
	case came := <-waits.came:
		line.goes(came)
	default:
	}
	return nil
}

func (line *line) leave(came *guest) {
	line.mu.Lock()
	defer line.mu.Unlock()
	line.goes(came)
	line.let()
}

// look lets in who waits once there is room, until nobody does.
func (line *line) look() {
	for waits := true; waits; {
		time.Sleep(lookAgain)
		line.mu.Lock()
		line.let()
		waits = len(line.waiting) > 0
		line.looking = waits
		line.mu.Unlock()
	}
}

// let lets in as many of those who wait as there is room for. The caller holds the lock.
func (line *line) let() {
	for len(line.waiting) > 0 {
		next := line.waiting[0]
		if !next.gone {
			if line.full() {
				return
			}
			next.came <- line.comes()
		}
		line.waiting[0] = nil
		line.waiting = line.waiting[1:]
	}
}

// Outside has connections wait with the system while there is no room for them. It is
// called before the server serves, and the server is to serve on the listener that it
// returns.
//
// Senders that keep their connections could hold all places that way. So a connection
// ends with its answer as long as others wait outside.
func Outside(server *http.Server, listener net.Listener, room Room) net.Listener {
	if room.Limit() <= 0 {
		return listener
	}
	door := &door{Listener: listener, crowd: newCrowd(room, perConnection, connectionsAlways), busy: map[net.Conn]*guest{}, closed: make(chan struct{})}
	state := server.ConnState
	server.ConnState = func(connection net.Conn, now http.ConnState) {
		door.note(connection, now)
		if state != nil {
			state(connection, now)
		}
	}
	handler := server.Handler
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if door.shut.Load() {
			w.Header().Set("Connection", "close")
		}
		handler.ServeHTTP(w, r)
	})
	return door
}

// door is the listener.
type door struct {
	net.Listener
	*crowd
	// busy are the connections with a request, or that are about to send the first one.
	busy map[net.Conn]*guest
	// shut is set while others wait outside.
	shut   atomic.Bool
	close  sync.Once
	closed chan struct{}
}

func (door *door) Accept() (net.Conn, error) {
	for door.isFull() {
		door.shut.Store(true)
		select {
		case <-door.closed:
			return nil, net.ErrClosed
		case <-time.After(lookAgain):
		}
	}
	door.shut.Store(false)
	connection, err := door.Listener.Accept()
	if err != nil {
		return nil, err
	}
	door.mu.Lock()
	defer door.mu.Unlock()
	door.busy[connection] = door.comes()
	return connection, nil
}

func (door *door) isFull() bool {
	door.mu.Lock()
	defer door.mu.Unlock()
	return door.full()
}

func (door *door) Close() error {
	door.close.Do(func() { close(door.closed) })
	return door.Listener.Close()
}

// note keeps count of the connections with a request.
func (door *door) note(connection net.Conn, now http.ConnState) {
	if now == http.StateNew {
		return // Accept counted it.
	}
	door.mu.Lock()
	defer door.mu.Unlock()
	came := door.busy[connection]
	switch {
	case now != http.StateActive && came != nil:
		// It had an answer, or is gone.
		door.goes(came)
		delete(door.busy, connection)
	case now == http.StateActive && came == nil:
		door.busy[connection] = &guest{}
		door.inside++
	}
}
