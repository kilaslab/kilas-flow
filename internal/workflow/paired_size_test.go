package workflow

import (
	"testing"
	"unsafe"
)

// Every item of every step that a run holds has one of these. At 128 bytes, the next
// size that Go allocates, 30 runs of 12,000 items took 35 MB more and no longer fitted
// in a container with 512 MB (e2e/resilience, memory-many-runs).
func TestAPairedItemStaysSmall(t *testing.T) {
	if size := unsafe.Sizeof(PairedItem{}); size > 96 {
		t.Errorf("a PairedItem is %d bytes, want at most 96: what few items have belongs behind a pointer", size)
	}
}
