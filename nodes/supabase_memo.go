package nodes

import (
	"context"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
)

// supabaseMemo holds what the Management API answered, a failure too, for as
// long as each answer stands, in memory only. What is past its time is dropped
// by a timer, which runs only while something is held.
type supabaseMemo[K comparable, V any] struct {
	now func() time.Time

	mu    sync.Mutex
	kept  map[K]supabaseKept[V]
	reads map[K]*supabaseRead[V]
	sweep *time.Timer
}

type supabaseKept[V any] struct {
	value       V
	err         error
	read, until time.Time
}

// supabaseRead is a read in progress, so runs that need the same answer at once
// wait for one.
type supabaseRead[V any] struct {
	done  chan struct{}
	value V
	err   error
}

// supabaseReader reads an answer and says how long it stands; one that stands
// for no time is given to those who wait for it and not held.
type supabaseReader[V any] func(ctx context.Context) (value V, stands time.Duration, err error)

func newSupabaseMemo[K comparable, V any]() *supabaseMemo[K, V] {
	return &supabaseMemo[K, V]{now: time.Now, kept: map[K]supabaseKept[V]{}, reads: map[K]*supabaseRead[V]{}}
}

// get answers what is held for id, or reads it. A read outlives the run that
// began it, since others may wait for it.
func (memo *supabaseMemo[K, V]) get(ctx context.Context, id K, read supabaseReader[V]) (V, error) {
	memo.mu.Lock()
	if kept, found := memo.kept[id]; found && memo.now().Before(kept.until) {
		memo.mu.Unlock()
		return kept.value, kept.err
	}
	current, running := memo.reads[id]
	if !running {
		current = &supabaseRead[V]{done: make(chan struct{})}
		memo.reads[id] = current
		go memo.run(awaiting.Stay(context.WithoutCancel(ctx)), id, current, read)
	}
	memo.mu.Unlock()
	select {
	case <-current.done:
		return current.value, current.err
	case <-ctx.Done():
		var none V
		return none, ctx.Err()
	}
}

func (memo *supabaseMemo[K, V]) run(ctx context.Context, id K, current *supabaseRead[V], read supabaseReader[V]) {
	ctx, cancel := context.WithTimeout(ctx, supabaseReadTimeout)
	defer cancel()
	value, stands, err := read(ctx)
	memo.mu.Lock()
	defer memo.mu.Unlock()
	current.value, current.err = value, err
	delete(memo.reads, id)
	memo.hold(id, value, err, stands)
	close(current.done)
}

// put holds an answer that no read of id gave.
func (memo *supabaseMemo[K, V]) put(id K, value V, err error, stands time.Duration) {
	memo.mu.Lock()
	defer memo.mu.Unlock()
	memo.hold(id, value, err, stands)
}

// drop forgets what is held for id when unwanted says so of the value and its
// age.
func (memo *supabaseMemo[K, V]) drop(id K, unwanted func(value V, age time.Duration) bool) {
	memo.mu.Lock()
	defer memo.mu.Unlock()
	if kept, found := memo.kept[id]; found && kept.err == nil && unwanted(kept.value, memo.now().Sub(kept.read)) {
		delete(memo.kept, id)
		memo.schedule()
	}
}

// hold keeps one answer, in the place of the oldest when there are too many.
// The caller holds the lock.
func (memo *supabaseMemo[K, V]) hold(id K, value V, err error, stands time.Duration) {
	delete(memo.kept, id)
	if stands > 0 {
		memo.dropExpired()
		for len(memo.kept) >= supabaseMemoLimit {
			var (
				oldest K
				since  time.Time
				found  bool
			)
			for other, kept := range memo.kept {
				if !found || kept.read.Before(since) {
					oldest, since, found = other, kept.read, true
				}
			}
			delete(memo.kept, oldest)
		}
		now := memo.now()
		memo.kept[id] = supabaseKept[V]{value: value, err: err, read: now, until: now.Add(stands)}
	}
	memo.schedule()
}

func (memo *supabaseMemo[K, V]) dropExpired() {
	now := memo.now()
	for id, kept := range memo.kept {
		if !now.Before(kept.until) {
			delete(memo.kept, id)
		}
	}
}

// schedule sets the timer for the first answer to pass its time, and leaves
// none when nothing is held. The caller holds the lock.
func (memo *supabaseMemo[K, V]) schedule() {
	if memo.sweep != nil {
		memo.sweep.Stop()
		memo.sweep = nil
	}
	var first time.Time
	for _, kept := range memo.kept {
		if first.IsZero() || kept.until.Before(first) {
			first = kept.until
		}
	}
	if first.IsZero() {
		return
	}
	memo.sweep = time.AfterFunc(max(first.Sub(memo.now()), time.Millisecond), func() {
		memo.mu.Lock()
		defer memo.mu.Unlock()
		memo.dropExpired()
		memo.schedule()
	})
}
