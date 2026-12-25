package engine

import (
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestWhenCallersGoFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		service := &Service{}
		small := func(workflow string) bool { return workflow == "small" }
		for run, most := range []time.Duration{30 * time.Second, 30 * time.Second, time.Second} {
			defer service.Awaited("a", fmt.Sprint("run", run), "small", most)()
		}
		defer service.Awaited("a", "large", "big", 0)()
		defer service.Awaited("b", "theirs", "small", 0)()
		for _, at := range []struct {
			after, oldest time.Duration
			want          string
		}{
			{0, 0, ""},
			{499 * time.Millisecond, 0, ""},
			{time.Millisecond, 0, "run2"},
			{1499 * time.Millisecond, 0, "run2"},
			{time.Millisecond, 0, "run0 run1 run2"},
			{0, 59 * time.Second, "run0 run1 run2"},
			{0, time.Minute, ""},
		} {
			time.Sleep(at.after)
			if got := strings.Join(service.callers.sooner("a", time.Now().Add(-at.oldest), small), " "); got != at.want {
				t.Errorf("%q go first, want %q, with an oldest run of %s", got, at.want, at.oldest)
			}
		}
	})
}
