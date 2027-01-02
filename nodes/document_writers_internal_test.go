package nodes

import (
	"context"
	"errors"
	"testing"
	"time"
)

// One run at a time has a document, another tenant's run is not held up, one
// that gives up leaves the place to the next, and nothing is kept at the end.
func TestDocumentWritersGoOneAfterTheOther(t *testing.T) {
	t.Parallel()
	writers := newDocumentWriters()
	_, release, err := writers.acquire(t.Context(), "a", "sheet")
	if err != nil {
		t.Fatal(err)
	}
	_, other, err := writers.acquire(t.Context(), "b", "sheet")
	if err != nil {
		t.Fatalf("another tenant waits: %v", err)
	}
	other()

	ending, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, _, err := writers.acquire(ending, "a", "sheet"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a second writer got %v, want it to wait until its run ends", err)
	}

	next := make(chan error, 1)
	go func() {
		_, release, err := writers.acquire(t.Context(), "a", "sheet")
		if err == nil {
			release()
		}
		next <- err
	}()
	release()
	if err := <-next; err != nil {
		t.Fatalf("the next writer got %v", err)
	}
	if len(writers.held) != 0 {
		t.Errorf("%d documents are still kept", len(writers.held))
	}
}
