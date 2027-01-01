package engine_test

import (
	"encoding/json"
	"fmt"
	"strings"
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
		overs = append(overs, setup.service.Awaited(tenant, id, run))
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

// A caller whose run is small does not wait until the large runs of other callers are
// through, while the runs that nobody waits for still have every other turn. Large ones do
// not pass anybody because somebody waits for them, or those whose callers gave up would
// stay behind.
func TestSmallRunsGoBeforeLargeOnesThatSomebodyWaitsFor(t *testing.T) {
	setup, small, large := newSmallAndLarge(t)
	setup.inOrder(t, 1, setup.queueAgo(t, large, time.Hour)+" first")
	var names []string
	queue := func(workflow, name string, ago time.Duration, awaited bool) {
		run := setup.queueAgo(t, workflow, ago)
		names = append(names, run+" "+name)
		if awaited {
			setup.service.AwaitedForForTest(setup.tenant, workflow, run, ago)
		}
	}
	for index := range 6 {
		queue(small, fmt.Sprint("job", index), 50*time.Second, false)
	}
	queue(large, "abandoned", 40*time.Second, false)
	for index := range 3 {
		queue(large, fmt.Sprint("large", index), 25*time.Second, true)
	}
	for index := range 2 {
		queue(small, fmt.Sprint("small", index), time.Duration(20-index)*time.Second, true)
	}
	var called []string
	jobs := 0
	for _, name := range strings.Fields(setup.inOrder(t, len(names), names...)) {
		if strings.HasPrefix(name, "job") {
			jobs++
			continue
		}
		called = append(called, name)
		if want := map[int]int{2: 1, 3: 6}[len(called)]; want > 0 && jobs != want {
			t.Errorf("%d of the small runs that nobody waits for went before %s, want %d", jobs, name, want)
		}
	}
	if got, want := strings.Join(called, " "), "small0 small1 abandoned large0 large1 large2"; got != want {
		t.Errorf("the callers were served in the order %q, want %q", got, want)
	}
}

// A large run that somebody waits for has its turn while small ones keep coming, whether
// somebody waits for those or not.
func TestALargeRunThatSomebodyWaitsForHasItsTurn(t *testing.T) {
	setup, small, large := newSmallAndLarge(t)
	setup.inOrder(t, 1, setup.queueAgo(t, large, time.Hour)+" first")
	for _, older := range []bool{false, true} {
		for range 4 {
			if older {
				setup.queueAgo(t, small, 2*time.Minute)
			}
		}
		run := setup.queueAgo(t, large, 61*time.Second)
		setup.service.AwaitedForForTest(setup.tenant, large, run, 61*time.Second)
		turns := 0
		for setup.read(t, run).Status == execution.StatusQueued {
			for range 2 {
				setup.service.AwaitedForForTest(setup.tenant, small, setup.queueAgo(t, small, 30*time.Second), 30*time.Second)
			}
			if turns++; turns > 2 {
				t.Fatalf("with older runs in the queue %t: it has not begun after %d others", older, turns)
			}
			setup.inOrder(t, 1)
		}
	}
}
