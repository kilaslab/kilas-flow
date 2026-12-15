package engine

import (
	"context"
	"testing"
	"time"
)

// The window Drain leaves the runs in flight: the time to the deadline less
// min(2 s, a quarter of it), cancel at once for a deadline already passed, and
// no window at all without a deadline.
func TestDrainGraceKeepsASettleMarginBeforeTheDeadline(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name      string
		remaining time.Duration
		want      time.Duration
	}{
		{"default 15s keeps the 2s cap", 15 * time.Second, 13 * time.Second},
		{"8s is exactly where the cap meets the quarter", 8 * time.Second, 6 * time.Second},
		{"4s keeps a quarter", 4 * time.Second, 3 * time.Second},
		{"tiny keeps a quarter", 100 * time.Millisecond, 75 * time.Millisecond},
		{"one nanosecond rounds the margin to nothing", time.Nanosecond, time.Nanosecond},
		{"zero cancels at once", 0, 0},
		{"a passed deadline cancels at once", -time.Second, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithDeadline(context.Background(), now.Add(tc.remaining))
			defer cancel()
			got, bounded := drainGrace(ctx, now)
			if !bounded || got != tc.want {
				t.Errorf("drainGrace(%v left) = (%v, %v), want (%v, true)", tc.remaining, got, bounded, tc.want)
			}
		})
	}
	if got, bounded := drainGrace(context.Background(), now); bounded || got != 0 {
		t.Errorf("drainGrace(no deadline) = (%v, %v), want (0, false): the runs keep going until ctx ends", got, bounded)
	}
}

// Drain on a service that was never started has nothing to wait for, and a
// pool started after a Drain takes no work.
func TestDrainBeforeStartStopsTheLaterPoolClaiming(t *testing.T) {
	service := &Service{}
	if err := service.Drain(context.Background()); err != nil {
		t.Fatalf("Drain(never started) error = %v, want nil", err)
	}
	claimCtx, runCtx := service.lifecycle.start(context.Background())
	if claimCtx.Err() == nil {
		t.Error("claim context of a pool started after Drain is live, want it already ended")
	}
	if runCtx.Err() != nil {
		t.Errorf("run context of a pool started after Drain = %v, want live: only the claiming stopped", runCtx.Err())
	}
	service.lifecycle.cancelRuns()
}
