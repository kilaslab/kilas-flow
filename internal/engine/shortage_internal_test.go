package engine

import (
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/execution"
)

// Two workers can put the same run back shortly after one another. Whichever of them hears
// that there is room, the run may be claimed again.
func TestARunThatWasPutBackTwiceIsToldOfRoom(t *testing.T) {
	t.Parallel()
	var shortage shortage
	record := execution.Record{ID: "run", TenantID: "tenant"}
	first := shortage.add(record, 1, time.Time{})
	shortage.done(record.ID)
	again := shortage.add(record, 1, time.Time{})
	if first == again {
		t.Fatal("the run was not noted anew")
	}
	if of := shortage.claimOf(); len(of.Except) != 1 {
		t.Fatalf("a claim leaves out %q before there is room", of.Except)
	}
	shortage.tell(first.id)
	if of := shortage.claimOf(); len(of.Except) != 0 {
		t.Errorf("a claim still leaves out %q", of.Except)
	}
	select {
	case <-again.room:
	default:
		t.Error("who made room for it does not hear of it")
	}
	// One that has begun is not noted for it.
	shortage.done(record.ID)
	shortage.tell(record.ID)
	if run, _ := shortage.longest(); run != nil {
		t.Errorf("%s still waits", run.id)
	}
}
