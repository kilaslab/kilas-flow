package jsrun

import (
	"testing"
	"time"
)

// Code is not charged for as long as the server says it waited, and for the rest of the
// question it is: asking again and again must not make its time longer.
func TestOnlyTheServersWaitIsFree(t *testing.T) {
	const slept = 50 * time.Millisecond
	for _, test := range []struct {
		waited   time.Duration
		from, to time.Duration
	}{
		{waited: 0, from: slept, to: time.Second},
		{waited: slept, to: slept / 2},
		{waited: time.Hour, to: slept / 2},
	} {
		clock := newClock(time.Minute, func() { t.Error("the time was over") })
		clock.start()
		clock.ask(func() time.Duration { time.Sleep(slept); return test.waited })
		clock.stop()
		if spent := clock.spent(); spent < test.from || spent > test.to {
			t.Errorf("waited %s of %s: charged %s", test.waited, slept, spent)
		}
	}

	over := make(chan struct{})
	clock := newClock(slept, func() { close(over) })
	clock.start()
	clock.ask(func() time.Duration { time.Sleep(2 * slept); return 0 })
	select {
	case <-over:
	case <-time.After(10 * time.Second):
		t.Error("a question that took all of the time did not end it")
	}
}
