package engine

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/repository"
)

// AwaitedForTest is how many tenants have a run that somebody waits for.
func (service *Service) AwaitedForTest() int { return len(service.awaited.tenants) }

// AwaitedForForTest is Awaited by somebody who came so long ago.
func (service *Service) AwaitedForForTest(tenant repository.TenantScope, workflowID, executionID string, ago time.Duration) {
	service.Awaited(tenant, workflowID, executionID)
	runs := service.awaited.tenants[tenant.ID].runs
	runs[len(runs)-1].since = time.Now().Add(-ago)
}

func TestWhichRunsGoBeforeTheOldest(t *testing.T) {
	t.Parallel()
	service := &Service{}
	if of, _ := service.sooner(repository.ClaimOf{}); !of.Any() {
		t.Errorf("a claim with nobody waiting is of %+v", of)
	}
	a := repository.TenantScope{ID: "a"}
	over := service.Awaited(a, "", "a1")
	service.Awaited(a, "", "a2")
	// claim asks for the tenants whose oldest runs these are, and takes the last one's.
	claim := func(takes bool, oldest ...[2]string) (first []string) {
		of, done := service.sooner(repository.ClaimOf{})
		var tenant, run string
		for _, queued := range oldest {
			which, some := of.Sooner(repository.QueuedRun{TenantID: queued[0], ID: queued[1]})
			if some == (len(which.OneOf) == 0) {
				t.Errorf("%t with %q", some, which.OneOf)
			}
			tenant, run, first = queued[0], queued[1], which.OneOf
		}
		if len(first) > 0 {
			run = first[0]
		}
		if !takes {
			tenant, run = "", ""
		}
		done(tenant, run)
		return first
	}
	old := [2]string{"a", "old"}
	for index, step := range []struct {
		takes  bool
		oldest [][2]string
		want   []string
	}{
		{true, [][2]string{old}, []string{"a1", "a2"}},
		// Its tenant has as many at work as it may: the turn is still the older one's.
		{false, [][2]string{old}, nil},
		{true, [][2]string{old, {"b", "other"}}, nil},
		{true, [][2]string{old}, nil},
		{false, [][2]string{old}, []string{"a2"}},
		{true, [][2]string{old}, []string{"a2"}},
		{true, [][2]string{old}, nil},
		// Nobody waits for one that no worker has.
		{true, [][2]string{old}, nil},
		// The oldest one is waited for itself, which is no turn of the others.
		{true, [][2]string{{"a", "a1"}}, nil},
	} {
		if got := claim(step.takes, step.oldest...); !slices.Equal(got, step.want) {
			t.Errorf("claim %d: %q go first, want %q", index, got, step.want)
		}
	}
	service.awaited.putBack("a", "a2")
	if got := claim(true, old); !slices.Equal(got, []string{"a2"}) {
		t.Errorf("%q go first after a2 was put back", got)
	}
	claim(true, old)
	over()
	over()
	service.awaited.over("a", "a2")
	service.awaited.over("a", "a2")
	if service.awaited.any() {
		t.Errorf("%+v are left", service.awaited.tenants)
	}
	for index := range 3 * mostAwaited {
		service.Awaited(a, "", fmt.Sprint(index))
	}
	if got := claim(true, old); len(got) != mostAwaited || got[0] != "0" {
		t.Errorf("a claim looks for %d, from %q on", len(got), got)
	}
}

// Callers who come one after the other, each when the one before has its run, leave the
// older runs every other turn too.
func TestCallersOneByOneLeaveTheOlderRunsTheirTurn(t *testing.T) {
	t.Parallel()
	service := &Service{}
	older := 0
	for index := range 100 {
		over := service.Awaited(repository.TenantScope{ID: "a"}, "", fmt.Sprint(index))
		of, done := service.sooner(repository.ClaimOf{})
		which, first := of.Sooner(repository.QueuedRun{TenantID: "a", ID: "old"})
		if first {
			done("a", which.OneOf[0])
		} else {
			done("a", "old")
			older++
		}
		over()
	}
	if older != 50 {
		t.Errorf("the older runs had %d of 100 turns, want half", older)
	}
}

// Small runs pass large ones among those that somebody waits for too, but not for ever.
func TestWhichOfTheAwaitedRunsAreNext(t *testing.T) {
	t.Parallel()
	now := time.Now()
	for _, test := range []struct {
		name, runs, want string
		mayWait          bool
	}{
		{"nobody", "", "", false},
		{"only large ones", "large 9s, large 8s", "0 1", true},
		{"a small one is behind large ones", "large 9s, large 8s, small 7s, large 6s, small 5s", "2 4", false},
		{"a small one that has just come goes with one that waited", "large 9s, small 2s, small 1s", "1 2", false},
		{"a small one that has not waited yet", "large 9s, small 1.9s", "0 1", true},
		{"a small one is next", "small 9s, large 8s, small 7s", "0 1 2", false},
		{"a large one waited for long", "large 60s, small 50s", "0 1", false},
		{"a worker has the large one", "-large 9s, small 8s, large 7s", "1 2", false},
		{"a worker has the small one", "large 9s, -small 8s", "0", true},
		{"nobody knows whose run it is", "large 9s, ? 8s", "1", false},
	} {
		tenant := &awaitedTenant{}
		for index, run := range strings.Split(test.runs, ", ") {
			if run == "" {
				continue
			}
			kind, waited, _ := strings.Cut(run, " ")
			ago, err := time.ParseDuration(waited)
			if err != nil {
				t.Fatal(err)
			}
			workflow, begun := strings.CutPrefix(kind, "-")
			tenant.runs = append(tenant.runs, awaitedRun{id: fmt.Sprint(index), workflow: strings.Trim(workflow, "?"), since: now.Add(-ago), begun: begun})
		}
		next, mayWait := tenant.next([]string{"large", "another"}, now)
		if got := strings.Join(next, " "); got != test.want || mayWait != test.mayWait {
			t.Errorf("%s: %q are next and may wait: %t, want %q, %t", test.name, got, mayWait, test.want, test.mayWait)
		}
	}
	// However many large ones came before it, a small one is found.
	crowd := &awaitedTenant{}
	for index := range 3 * mostAwaited {
		crowd.runs = append(crowd.runs, awaitedRun{id: fmt.Sprint(index), workflow: "large", since: now.Add(-9 * time.Second)})
	}
	crowd.runs = append(crowd.runs, awaitedRun{id: "small", workflow: "small", since: now.Add(-8 * time.Second)})
	if got, _ := crowd.next([]string{"large"}, now); !slices.Equal(got, []string{"small"}) {
		t.Errorf("%d are next, from %q on, want the small one", len(got), got[0])
	}
}
