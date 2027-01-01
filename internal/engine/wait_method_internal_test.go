package engine

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/repository"
)

// A wait whose checkpoint is too large to read each time still says which method it takes,
// and so does one that is over.
func TestAShortenedCheckpointKeepsTheMethodOfItsWait(t *testing.T) {
	t.Parallel()
	whole := Checkpoint{Version: checkpointVersionWithoutPartial, SuspendNode: "wait", ResumeMethod: "GET"}
	raw, err := marshalCheckpoint(whole)
	if err != nil {
		t.Fatal(err)
	}
	short, err := shortCheckpoint(raw)
	if err != nil {
		t.Fatal(err)
	}
	over, err := overCheckpoint(whole)
	if err != nil {
		t.Fatal(err)
	}
	for name, checkpoint := range map[string][]byte{"whole": raw, "short": short, "over": over} {
		if got := ResumeMethodOf(repository.Wait{Checkpoint: checkpoint}); got != "GET" {
			t.Errorf("%s: method = %q, want GET", name, got)
		}
	}
	if got := ResumeMethodOf(repository.Wait{}); got != "" {
		t.Errorf("no checkpoint: method = %q", got)
	}
}
