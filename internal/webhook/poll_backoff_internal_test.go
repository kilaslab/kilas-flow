package webhook

import (
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/events"
)

// A held request reads its run's stored status at once, then ever more rarely,
// and never less often than maxPollBackoff.
func TestPollBackoffSpacesOutStatusReads(t *testing.T) {
	t.Parallel()
	start := time.Now()
	var backoff pollBackoff
	var reads []time.Duration
	for elapsed := pollInterval; elapsed <= 2*time.Second; elapsed += pollInterval {
		if backoff.due(start.Add(elapsed)) {
			reads = append(reads, elapsed)
		}
	}
	if len(reads) == 0 || reads[0] != pollInterval {
		t.Fatalf("reads = %v, want the first on the first tick", reads)
	}
	for index := 1; index < len(reads); index++ {
		if gap := reads[index] - reads[index-1]; gap > maxPollBackoff {
			t.Errorf("read %d came %v after the one before, want at most %v", index, gap, maxPollBackoff)
		}
	}
	if len(reads) > 12 {
		t.Errorf("%d reads in two seconds, want them spaced out: %v", len(reads), reads)
	}
}

func TestRunEndedNamesOnlyTerminalEvents(t *testing.T) {
	t.Parallel()
	for kind, want := range map[events.Type]bool{
		events.ExecutionCompleted: true, events.ExecutionFailed: true, events.ExecutionCancelled: true,
		events.ExecutionStarted: false, events.NodeCompleted: false, events.NodeFailed: false,
	} {
		if got := runEnded(events.Event{Type: kind}); got != want {
			t.Errorf("runEnded(%s) = %v, want %v", kind, got, want)
		}
	}
}
