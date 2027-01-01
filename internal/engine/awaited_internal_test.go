package engine

import (
	"fmt"
	"slices"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/repository"
)

// AwaitedForTest is how many tenants have a run that somebody waits for.
func (service *Service) AwaitedForTest() int { return len(service.awaited.tenants) }

func TestWhichRunsGoBeforeTheOldest(t *testing.T) {
	t.Parallel()
	service := &Service{}
	if of, _ := service.sooner(repository.ClaimOf{}); !of.Any() {
		t.Errorf("a claim with nobody waiting is of %+v", of)
	}
	a := repository.TenantScope{ID: "a"}
	over := service.Awaited(a, "a1")
	service.Awaited(a, "a2")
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
		service.Awaited(a, fmt.Sprint(index))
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
		over := service.Awaited(repository.TenantScope{ID: "a"}, fmt.Sprint(index))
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
