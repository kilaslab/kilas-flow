package engine_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// A caller who waits for a run does not wait for all that its tenant queued before, and
// those that nobody waits for go on meanwhile.
func TestRunsThatSomebodyWaitsForGoFirst(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	id := setup.save(t, chainOf("Ordinary", "after test.little"))
	queue := func(count int) (runs []string) {
		for range count {
			runs = append(runs, setup.queueWith(t, id, json.RawMessage(`{}`)))
		}
		return runs
	}
	tenant := repository.TenantScope{ID: setup.read(t, queue(1)[0]).TenantID}
	earlier, called, later := queue(60), queue(10), queue(20)
	var overs []func()
	for _, run := range called {
		overs = append(overs, setup.service.Awaited(tenant, run))
	}
	setup.works(t, 1)
	began := func(run string) time.Time {
		setup.ends(t, run, 20*time.Second)
		runs, err := setup.service.Get(t.Context(), tenant, run)
		if err != nil || len(runs.NodeRuns) == 0 {
			t.Fatalf("Get() = %+v, %v", runs, err)
		}
		return runs.NodeRuns[0].StartedAt
	}
	last := began(called[len(called)-1])
	before := 0
	for _, run := range earlier {
		if began(run).Before(last) {
			before++
		}
	}
	// One of theirs for each of the ten, and the first run of all.
	if before < 8 || before > 11 {
		t.Errorf("%d of 60 older runs began before the last of 10 that somebody waits for, want about 10", before)
	}
	for index := 1; index < len(called); index++ {
		if began(called[index]).Before(began(called[index-1])) {
			t.Errorf("caller %d was served before the one that came earlier", index)
		}
	}
	for _, over := range overs {
		over()
		over()
	}
	for _, run := range later {
		if began(run).Before(last) {
			t.Error("a later run that nobody waits for went first")
		}
	}
	if known := setup.service.AwaitedForTest(); known != 0 {
		t.Errorf("%d tenants are still known", known)
	}
	if record := setup.read(t, called[0]); record.Status != execution.StatusSucceeded {
		t.Errorf("the run is %s", record.Status)
	}
}
