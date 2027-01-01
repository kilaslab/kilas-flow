// Package freshcache remembers something read a moment ago, for a path that
// would otherwise read it for every request.
package freshcache

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kilaslab/kilas-flow/internal/panics"
)

// loadTimeout bounds a read, which outlives the request that asked for it.
const loadTimeout = 10 * time.Second

// Cache keeps values for a short while.
//
// A value is handed out for up to twice its age limit: once it is older than
// the limit the next caller still gets it, at once, and it is read again
// behind that caller's back. So a key in steady use never makes a request wait
// for the database, and one nobody asked for in a while is read before it is
// used. Callers that need the same missing value wait for one read of it.
//
// A value nobody uses any more is dropped within a few times its age limit:
// some of them are secrets.
//
// A failed read is told to whoever waited for it and is not kept.
type Cache[V any] struct {
	// age is how old a value may be before it is read again.
	age time.Duration
	// entries bounds the cache; a full one starts over.
	entries int
	now     func() time.Time

	// changes, if set, says when what the values come from was written.
	changes *Changes
	// size, if set, says what a value takes, and most is what all may take.
	size func(V) int64
	most int64

	mu     sync.Mutex
	values map[string]*entry[V]
	// held is what the values take, as size has it.
	held int64
	// sweeping is true while a sweep is due.
	sweeping bool
}

type entry[V any] struct {
	value V
	read  time.Time
	// loading is the read under way, or nil.
	loading *reading[V]
	// valid is false until a read succeeded.
	valid bool
	size  int64
}

// reading is one read of a value. Whoever waits for it is given what it read,
// whatever the entry holds by then.
type reading[V any] struct {
	began time.Time
	// done is closed when value and err are set.
	done  chan struct{}
	value V
	err   error
}

// New keeps up to entries values, each at most twice age old when it is used.
func New[V any](age time.Duration, entries int) *Cache[V] {
	return &Cache[V]{age: age, entries: entries, now: time.Now, values: map[string]*entry[V]{}}
}

// Changes is when this process last wrote what a cache is read from. Nothing
// read before that is handed out, so whoever made a change sees it in the next
// request. Another process's change is seen when the values are read again.
type Changes struct{ last atomic.Int64 }

// settling is how long after a change nothing is remembered: it is reported
// when it is written, and can be read once its transaction has ended.
const settling = time.Second

// Changed reports a change.
func (changes *Changes) Changed() { changes.last.Store(time.Now().UnixNano()) }

// settled is the moment from which what is read shows the last change.
func (changes *Changes) settled() time.Time {
	if changes == nil {
		return time.Time{}
	}
	if last := changes.last.Load(); last != 0 {
		return time.Unix(0, last).Add(settling)
	}
	return time.Time{}
}

// Following has the cache keep nothing that was read before a change.
func (cache *Cache[V]) Following(changes *Changes) *Cache[V] {
	cache.changes = changes
	return cache
}

// Holding has the cache keep values that take most together, as size has it, and
// let go of the ones read longest ago. A value that takes more by itself is
// handed out and not kept. A most of zero is no limit.
func (cache *Cache[V]) Holding(most int64, size func(V) int64) *Cache[V] {
	if most > 0 {
		cache.most, cache.size = most, size
	}
	return cache
}

// Peek is Get without a read of its own to wait for: it reports false when
// there is nothing fresh enough, and otherwise refreshes as Get does.
func (cache *Cache[V]) Peek(ctx context.Context, key string, load func(context.Context) (V, error)) (V, bool) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if found := cache.values[key]; found != nil && cache.usable(ctx, key, found, load) {
		return found.value, true
	}
	var none V
	return none, false
}

// Get returns key's value, reading it with load if there is none to use. ctx
// bounds how long this caller waits, not the read, which others may share.
func (cache *Cache[V]) Get(ctx context.Context, key string, load func(context.Context) (V, error)) (V, error) {
	if cache.now().Before(cache.changes.settled()) {
		return load(ctx)
	}
	cache.mu.Lock()
	found := cache.values[key]
	if found != nil && cache.usable(ctx, key, found, load) {
		defer cache.mu.Unlock()
		return found.value, nil
	}
	if found == nil {
		cache.startOver()
		found = &entry[V]{}
		cache.values[key] = found
	}
	// One that began before a change may have read what was there before it.
	if found.loading == nil || found.loading.began.Before(cache.changes.settled()) {
		cache.load(ctx, key, found, load)
	}
	reading := found.loading
	cache.mu.Unlock()
	select {
	case <-reading.done:
		return reading.value, reading.err
	case <-ctx.Done():
		var none V
		return none, ctx.Err()
	}
}

// Put stores a value that was read anyway.
func (cache *Cache[V]) Put(key string, value V) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if found := cache.values[key]; found != nil {
		found.value, found.read, found.valid = value, cache.now(), true
		cache.fit(key, found)
		return
	}
	cache.startOver()
	found := &entry[V]{value: value, read: cache.now(), valid: true}
	cache.values[key] = found
	cache.fit(key, found)
	cache.expire()
}

// startOver empties a cache that has no place left. The caller holds the lock.
func (cache *Cache[V]) startOver() {
	if len(cache.values) >= cache.entries {
		cache.values, cache.held = map[string]*entry[V]{}, 0
	}
}

// forget drops a value. The caller holds the lock.
func (cache *Cache[V]) forget(key string, found *entry[V]) {
	delete(cache.values, key)
	cache.held -= found.size
}

// fit counts what key's new value takes and makes room for it. The caller holds
// the lock.
func (cache *Cache[V]) fit(key string, found *entry[V]) {
	if cache.size == nil || cache.values[key] != found {
		return
	}
	size := cache.size(found.value)
	cache.held += size - found.size
	found.size = size
	for cache.held > cache.most {
		if found.size > cache.most {
			cache.forget(key, found)
			continue
		}
		// One that is being read again goes too: whoever waits for it has it.
		var oldest string
		for other, held := range cache.values {
			if held != found && held.size > 0 && (oldest == "" || held.read.Before(cache.values[oldest].read)) {
				oldest = other
			}
		}
		cache.forget(oldest, cache.values[oldest])
	}
}

// expire forgets what is too old to be used, and comes back while anything is
// left. The caller holds the lock.
func (cache *Cache[V]) expire() {
	if cache.sweeping {
		return
	}
	cache.sweeping = true
	time.AfterFunc(4*cache.age, func() {
		cache.mu.Lock()
		defer cache.mu.Unlock()
		cache.sweeping = false
		for key, found := range cache.values {
			if found.loading == nil && cache.now().Sub(found.read) >= 2*cache.age {
				cache.forget(key, found)
			}
		}
		if len(cache.values) > 0 {
			cache.expire()
		}
	})
}

// usable reports whether a value may be handed out, and starts reading one
// that is due. The caller holds the lock.
func (cache *Cache[V]) usable(ctx context.Context, key string, found *entry[V], load func(context.Context) (V, error)) bool {
	if !found.valid {
		return false
	}
	old := cache.now().Sub(found.read)
	if old >= 2*cache.age || found.read.Before(cache.changes.settled()) {
		return false
	}
	if old >= cache.age && found.loading == nil {
		cache.load(ctx, key, found, load)
	}
	return true
}

// load reads key's value in the background. The caller holds the lock.
func (cache *Cache[V]) load(ctx context.Context, key string, found *entry[V], load func(context.Context) (V, error)) {
	// What is read is as old as the moment the reading began.
	reading := &reading[V]{began: cache.now(), done: make(chan struct{})}
	found.loading = reading
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), loadTimeout)
		defer cancel()
		reading.err = panics.Catch(nil, "reading ahead", func() (err error) {
			reading.value, err = load(ctx)
			return err
		})
		cache.mu.Lock()
		defer cache.mu.Unlock()
		defer close(reading.done)
		if found.loading != reading {
			return // Another one began after a change.
		}
		found.loading = nil
		if reading.err == nil {
			found.value, found.read, found.valid = reading.value, reading.began, true
			cache.fit(key, found)
			cache.expire()
		} else if cache.now().Sub(found.read) >= 2*cache.age && cache.values[key] == found {
			cache.forget(key, found)
		}
	}()
}
