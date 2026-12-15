package main

import (
	"context"
	"errors"
	"testing"
	"time"
)

// The workers' drain starts at the signal, not when the HTTP server has
// finished shutting down, and its window counts from the signal: one
// server.shutdown_timeout for the whole process rather than two back to back.
func TestDrainWorkersOnSignalStartsAtTheSignalWithTheWholeWindow(t *testing.T) {
	signal, raise := context.WithCancel(context.Background())
	defer raise()
	const window = 15 * time.Second
	called := make(chan time.Duration, 1)
	drained := drainWorkersOnSignal(signal, func(ctx context.Context) error {
		deadline, ok := ctx.Deadline()
		if !ok {
			t.Error("drain context has no deadline, want it bounded by the shutdown window")
		}
		called <- time.Until(deadline)
		return errors.New("stuck")
	}, window)

	select {
	case <-called:
		t.Fatal("drain started before the signal")
	case <-drained:
		t.Fatal("drain reported before the signal")
	default:
	}
	raise()
	select {
	case left := <-called:
		if left <= window/2 || left > window {
			t.Errorf("drain window left at the signal = %v, want close to the whole %v", left, window)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("drain did not start at the signal")
	}
	if err := <-drained; err == nil || err.Error() != "stuck" {
		t.Errorf("drain result = %v, want Drain's own error passed through", err)
	}
}

// A process with no workers has nothing to drain and must not wait on one.
func TestClosedDrainReportsNothingToWaitFor(t *testing.T) {
	select {
	case err := <-closedDrain():
		if err != nil {
			t.Errorf("closedDrain() = %v, want nil", err)
		}
	default:
		t.Fatal("closedDrain() blocks, want an immediate nil")
	}
}
