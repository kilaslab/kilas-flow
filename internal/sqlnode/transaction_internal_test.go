package sqlnode

import (
	"context"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
)

type run struct{ test *testing.T }

func (run run) Waits(int64) func() {
	run.test.Error("the run would leave its place")
	return func() {}
}

func (run) Got(int64) {}

func (run) Limit(ctx context.Context, most time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, most)
}

func (run) Kept() {}

// A transaction has rows locked that other runs may wait for. Its run keeps its place, or
// those would have all places and wait for it.
func TestARunKeepsItsPlaceInATransaction(t *testing.T) {
	if err := awaiting.Pause(new(Shared).Context(awaiting.With(t.Context(), run{t})), time.Millisecond); err != nil {
		t.Fatal(err)
	}
}
