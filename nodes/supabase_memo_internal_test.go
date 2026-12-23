package nodes

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

// A key is gone from memory when its time is over, also when nothing asks for
// another, and no timer is left running for an empty memo.
func TestSupabaseMemoDropsWhatIsPastItsTime(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		memo := newSupabaseMemo[string, string]()
		held := func() (int, bool) {
			synctest.Wait()
			memo.mu.Lock()
			defer memo.mu.Unlock()
			return len(memo.kept), memo.sweep != nil
		}
		read := func(id string, stands time.Duration, err error) {
			t.Helper()
			value, got := memo.get(context.Background(), id, func(context.Context) (string, time.Duration, error) { return "of " + id, stands, err })
			if value != "of "+id || !errors.Is(got, err) {
				t.Fatalf("get(%s) = %q, %v", id, value, got)
			}
		}
		read("long", 5*time.Minute, nil)
		read("short", 10*time.Second, errors.New("refused"))
		read("never", 0, errors.New("unreachable"))
		if kept, timer := held(); kept != 2 || !timer {
			t.Fatalf("%d held, timer %v, want the two that stand", kept, timer)
		}
		time.Sleep(10*time.Second + time.Millisecond)
		if kept, _ := held(); kept != 1 {
			t.Errorf("%d held after ten seconds, want the long one", kept)
		}
		time.Sleep(4*time.Minute + 49*time.Second)
		if kept, _ := held(); kept != 1 {
			t.Errorf("%d held just before its time, want the long one", kept)
		}
		time.Sleep(time.Second)
		if kept, timer := held(); kept != 0 || timer {
			t.Errorf("%d held, timer %v after five minutes, want nothing left", kept, timer)
		}
	})
}
