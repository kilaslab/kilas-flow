package repository

import (
	"fmt"
	"testing"
	"time"
)

// While the database takes nothing, notices of queued runs do not pile up, and
// one sender is left once it takes them again.
func TestNoticesOfQueuedRunsAreBounded(t *testing.T) {
	db := openClaimPostgres(t).DB
	notices := &wakeNotices{sending: true} // as if a statement were under way
	for index := range 2 * wakeNoticesWaiting {
		notices.executionQueued(db, "drv-wake", fmt.Sprint(index))
	}
	if len(notices.waiting) != wakeNoticesWaiting {
		t.Fatalf("%d notices wait, want %d", len(notices.waiting), wakeNoticesWaiting)
	}
	notices.send(db)
	if notices.sending || len(notices.waiting) != 0 {
		t.Errorf("after sending, sending = %v with %d waiting", notices.sending, len(notices.waiting))
	}
	notices.executionQueued(db, "drv-wake", "next")
	deadline := time.Now().Add(5 * time.Second)
	for {
		notices.mu.Lock()
		idle := !notices.sending && len(notices.waiting) == 0
		notices.mu.Unlock()
		if idle {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("a notice queued after a rest was not sent")
		}
		time.Sleep(time.Millisecond)
	}
}
