package freshcache

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/panics"
)

// clock is a time that stands still until a test moves it.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (clock *clock) read() time.Time {
	clock.mu.Lock()
	defer clock.mu.Unlock()
	return clock.now
}

func (clock *clock) forward(by time.Duration) {
	clock.mu.Lock()
	defer clock.mu.Unlock()
	clock.now = clock.now.Add(by)
}

func fixture(entries int) (*Cache[int64], *clock, *atomic.Int64, func(context.Context) (int64, error)) {
	reads := &atomic.Int64{}
	now := &clock{now: time.Unix(1_000, 0)}
	cache := New[int64](time.Second, entries)
	cache.now = now.read
	return cache, now, reads, func(context.Context) (int64, error) { return reads.Add(1), nil }
}

func want(t *testing.T, cache *Cache[int64], load func(context.Context) (int64, error), value int64) {
	t.Helper()
	if got, err := cache.Get(context.Background(), "key", load); err != nil || got != value {
		t.Errorf("Get() = %d, %v, want %d", got, err, value)
	}
}

func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !done(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal(what)
		}
	}
}

func TestAValueIsReadAgainBehindItsReaderAndNeverUsedOnceOld(t *testing.T) {
	t.Parallel()
	cache, now, reads, load := fixture(10)
	want(t, cache, load, 1)
	now.forward(999 * time.Millisecond)
	want(t, cache, load, 1)
	if reads.Load() != 1 {
		t.Fatalf("a fresh value was read %d times", reads.Load())
	}
	now.forward(time.Millisecond)
	// Due: this reader still gets the old value, and the next the new one.
	want(t, cache, load, 1)
	eventually(t, "a due value was not read again", func() bool {
		value, _ := cache.Get(context.Background(), "key", load)
		return value == 2
	})
	now.forward(2 * time.Second)
	want(t, cache, load, 3)
}

// What a slow read returns is as old as its beginning.
func TestAgeCountsFromTheBeginningOfTheRead(t *testing.T) {
	t.Parallel()
	cache, now, reads, load := fixture(10)
	want(t, cache, func(ctx context.Context) (int64, error) {
		now.forward(3 * time.Second)
		return load(ctx)
	}, 1)
	want(t, cache, load, 2)
	if reads.Load() != 2 {
		t.Errorf("reads = %d, want the outdated value read again", reads.Load())
	}
}

func TestReadersAtOnceShareOneRead(t *testing.T) {
	t.Parallel()
	cache, _, reads, load := fixture(10)
	release := make(chan struct{})
	var group sync.WaitGroup
	for range 20 {
		group.Go(func() {
			want(t, cache, func(ctx context.Context) (int64, error) {
				<-release
				return load(ctx)
			}, 1)
		})
	}
	time.Sleep(20 * time.Millisecond)
	// One that gives up leaves the read to the others.
	impatient, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := cache.Get(impatient, "key", load); !errors.Is(err, context.Canceled) {
		t.Errorf("a reader that left got %v", err)
	}
	close(release)
	group.Wait()
	if reads.Load() != 1 {
		t.Errorf("%d reads for one value", reads.Load())
	}
}

func TestAFailedReadIsToldAndNotKept(t *testing.T) {
	t.Parallel()
	cache, now, _, load := fixture(10)
	broken := func(context.Context) (int64, error) { return 0, errors.New("away") }
	if _, err := cache.Get(context.Background(), "key", broken); err == nil {
		t.Error("a failed read was not told")
	}
	want(t, cache, load, 1)
	// While the source is away a value lasts to twice its age, and no longer.
	now.forward(1500 * time.Millisecond)
	want(t, cache, broken, 1)
	now.forward(500 * time.Millisecond)
	eventually(t, "an old value was still used", func() bool {
		_, err := cache.Get(context.Background(), "key", broken)
		return err != nil
	})
}

func TestPeekNeverWaitsAndPutFillsIt(t *testing.T) {
	t.Parallel()
	cache, now, reads, load := fixture(1)
	if _, found := cache.Peek(context.Background(), "key", load); found || reads.Load() != 0 {
		t.Error("Peek found or read something in an empty cache")
	}
	cache.Put("key", 7)
	if value, found := cache.Peek(context.Background(), "key", load); !found || value != 7 {
		t.Errorf("Peek() = %d, %v, want what was put", value, found)
	}
	cache.Put("other", 8)
	if _, found := cache.Peek(context.Background(), "key", load); found {
		t.Error("a full cache kept growing")
	}
	now.forward(2 * time.Second)
	if _, found := cache.Peek(context.Background(), "other", load); found {
		t.Error("Peek handed out an old value")
	}
}

func TestValuesThatTakeTooMuchTogetherMakeRoomOldestFirst(t *testing.T) {
	t.Parallel()
	cache, now, _, _ := fixture(100)
	cache.Holding(10, func(value int64) int64 { return value })
	kept := func() string {
		cache.mu.Lock()
		defer cache.mu.Unlock()
		total := int64(0)
		for _, found := range cache.values {
			total += found.size
		}
		if total != cache.held || total > 10 {
			t.Errorf("the cache counts %d, holds %d and may hold 10", cache.held, total)
		}
		return strings.Join(slices.Sorted(maps.Keys(cache.values)), " ")
	}
	get := func(key string, value int64) {
		t.Helper()
		got, err := cache.Get(context.Background(), key, func(context.Context) (int64, error) { return value, nil })
		if err != nil || got != value {
			t.Errorf("Get(%s) = %d, %v, want %d", key, got, err, value)
		}
		now.forward(time.Millisecond)
	}
	get("a", 4)
	get("b", 4)
	get("c", 4)
	if got := kept(); got != "b c" {
		t.Errorf("kept %q, want the two read last", got)
	}
	// One that takes everything is handed out, but does not push out the rest.
	get("whole", 11)
	if got := kept(); got != "b c" {
		t.Errorf("kept %q, want what was there before", got)
	}
	cache.Put("d", 9)
	if got := kept(); got != "d" {
		t.Errorf("kept %q, want d alone", got)
	}
	cache.Put("d", 1)
	get("e", 9)
	if got := kept(); got != "d e" {
		t.Errorf("kept %q, want both now that d takes less", got)
	}
}

// Values come, are read again and go from many goroutines at once, and the count
// stays that of what is there.
func TestTheCountIsThatOfWhatIsKept(t *testing.T) {
	t.Parallel()
	cache := New[int64](time.Millisecond, 8).Holding(100, func(value int64) int64 { return value })
	var readers sync.WaitGroup
	for reader := range int64(8) {
		readers.Go(func() {
			for turn := range int64(500) {
				_, _ = cache.Get(context.Background(), strconv.FormatInt((turn+reader)%12, 10), func(context.Context) (int64, error) {
					if turn%7 == 0 {
						return 0, errors.New("no answer")
					}
					return 1 + (turn*reader)%60, nil
				})
				if turn%50 == 0 {
					cache.Put("put", turn%90)
				}
			}
		})
	}
	readers.Wait()
	eventually(t, "the cache counts what it no longer holds", func() bool {
		cache.mu.Lock()
		defer cache.mu.Unlock()
		return len(cache.values) == 0 && cache.held == 0
	})
}

func TestAValueNobodyUsesIsForgotten(t *testing.T) {
	t.Parallel()
	cache := New[int64](5*time.Millisecond, 10)
	cache.Put("put", 1)
	if _, err := cache.Get(context.Background(), "read", func(context.Context) (int64, error) { return 2, nil }); err != nil {
		t.Fatal(err)
	}
	eventually(t, "unused values stay in memory", func() bool {
		cache.mu.Lock()
		defer cache.mu.Unlock()
		return len(cache.values) == 0 && !cache.sweeping
	})
	// And it starts again.
	cache.Put("later", 3)
	eventually(t, "a later value stays in memory", func() bool {
		cache.mu.Lock()
		defer cache.mu.Unlock()
		return len(cache.values) == 0
	})
}

// What is read here is compiled here too, on a goroutine of the cache's own. A
// panic in that is a failed read.
func TestAPanicInAReadIsAFailedRead(t *testing.T) {
	t.Parallel()
	cache, _, _, load := fixture(10)
	if _, err := cache.Get(context.Background(), "key", func(context.Context) (int64, error) { panic("a bug") }); !errors.Is(err, panics.ErrStopped) {
		t.Errorf("Get() error = %v", err)
	}
	want(t, cache, load, 1)
}
