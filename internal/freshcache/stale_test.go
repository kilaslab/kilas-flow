package freshcache

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

// A read that began before a change can take longer than the change needs to
// settle. Whoever asks after that is not to get what it read.
func TestAReadFromBeforeAChangeIsNotHandedOutAfterIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		changes := &Changes{}
		cache := New[string](5*time.Second, 4).Following(changes)
		stored := "old"
		slow := func(context.Context) (string, error) {
			got := stored
			time.Sleep(3 * time.Second)
			return got, nil
		}
		go func() { _, _ = cache.Get(t.Context(), "key", slow) }()
		synctest.Wait()
		stored = "new"
		changes.Changed()
		time.Sleep(settling + time.Millisecond)
		got, err := cache.Get(t.Context(), "key", func(context.Context) (string, error) { return stored, nil })
		if err != nil || got != "new" {
			t.Fatalf("got %q, %v after the change", got, err)
		}
		time.Sleep(time.Minute)
	})
}
