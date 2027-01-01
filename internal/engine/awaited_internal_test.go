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
	if of := service.sooner(repository.ClaimOf{}); !of.Any() {
		t.Errorf("a claim with nobody waiting is of %+v", of)
	}
	over := service.Awaited(repository.TenantScope{ID: "a"}, "a1")
	service.Awaited(repository.TenantScope{ID: "a"}, "a2")
	of := service.sooner(repository.ClaimOf{})
	ask := func(tenant, oldest string) []string {
		which, some := of.Sooner(repository.QueuedRun{ID: oldest, TenantID: tenant})
		if some == (len(which.OneOf) == 0) {
			t.Errorf("%t with %q", some, which.OneOf)
		}
		return which.OneOf
	}
	for index, want := range [][]string{{"a1", "a2"}, nil, {"a1", "a2"}, nil} {
		if got := ask("a", "old"); !slices.Equal(got, want) {
			t.Errorf("claim %d: %q go first, want %q", index, got, want)
		}
	}
	// The oldest one is waited for itself, which is no turn of the others.
	if ask("a", "a1") != nil || ask("a", "old") == nil || ask("b", "old") != nil {
		t.Error("one goes before another that is waited for too, or for another tenant")
	}
	over()
	over()
	service.awaited.over("a", "a2")
	service.awaited.over("a", "a2")
	if service.awaited.any() {
		t.Errorf("%+v are left", service.awaited.tenants)
	}
	for index := range 3 * mostAwaited {
		service.Awaited(repository.TenantScope{ID: "a"}, fmt.Sprint(index))
	}
	if got := ask("a", "old"); len(got) != mostAwaited || got[0] != "0" {
		t.Errorf("a claim looks for %d, from %q on", len(got), got[0])
	}
}
