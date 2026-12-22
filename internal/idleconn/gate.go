package idleconn

import (
	"context"
	"sync"
	"time"
)

// Patience is how long a run waits for a connection another run is using
// before it opens one more.
const Patience = 100 * time.Millisecond

// Gate makes runs share the connections of one login instead of each opening
// its own.
//
// Many runs that each need a server for a millisecond are served sooner by a
// few connections in turn than by one each, and the server is spared a login
// for every run past those that are kept. It is a matter of patience and not a
// limit: a run whose turn has not come within Patience, because the statements
// before it are slow, goes ahead with a connection of its own, as it always
// did.
type Gate[K comparable] struct {
	mu    sync.Mutex
	lines map[K]*line
}

type line struct {
	limit   int
	busy    int
	waiting []chan struct{} // oldest first
}

// Enter returns when fewer than limit connections of key are in use, or after
// Patience, or when ctx ends. Every Enter is followed by one Leave.
func (gate *Gate[K]) Enter(ctx context.Context, key K, limit int) {
	gate.mu.Lock()
	if gate.lines == nil {
		gate.lines = map[K]*line{}
	}
	queue := gate.lines[key]
	if queue == nil {
		queue = &line{limit: limit}
		gate.lines[key] = queue
	}
	if queue.busy < limit {
		queue.busy++
		gate.mu.Unlock()
		return
	}
	turn := make(chan struct{})
	queue.waiting = append(queue.waiting, turn)
	gate.mu.Unlock()

	timer := time.NewTimer(Patience)
	defer timer.Stop()
	select {
	case <-turn:
		return
	case <-timer.C:
	case <-ctx.Done():
	}
	gate.mu.Lock()
	defer gate.mu.Unlock()
	for index, other := range queue.waiting {
		if other == turn {
			queue.waiting = append(queue.waiting[:index:index], queue.waiting[index+1:]...)
			queue.busy++
			return
		}
	}
	// Leave handed this run its turn in the same instant.
}

// Leave says that a connection of key is no longer in use, or was never
// opened. It lets the run that has waited longest take its place.
func (gate *Gate[K]) Leave(key K) {
	gate.mu.Lock()
	defer gate.mu.Unlock()
	queue := gate.lines[key]
	if queue == nil {
		return
	}
	queue.busy--
	if len(queue.waiting) > 0 && queue.busy < queue.limit {
		queue.busy++
		close(queue.waiting[0])
		queue.waiting = queue.waiting[1:]
	}
	if queue.busy <= 0 && len(queue.waiting) == 0 {
		delete(gate.lines, key)
	}
}
