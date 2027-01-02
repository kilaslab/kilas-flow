package node_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const shellType = "kilasflow.executeCommand"

func homeRegistry(t *testing.T) *node.Registry { return visibilityRegistry(t) }

// seenBy asks every way a node type is reached the same question.
func seenBy(t *testing.T, registry *node.Registry, tenant string) bool {
	t.Helper()
	view := registry.ForTenant(tenant)
	_, found := view.Lookup(shellType, workflow.V(1))
	_, resolved := registry.ResolveFor(tenant, shellType, workflow.V(1))
	listed := slices.ContainsFunc(registry.ListFor(tenant), func(definition node.Definition) bool { return definition.Type == shellType })
	restricted := view.(workflow.RestrictedCatalog).Restricted(shellType)
	answers := []bool{registry.VisibleTo(shellType, tenant), found, resolved, listed, !restricted}
	for _, answer := range answers {
		if answer != answers[0] {
			t.Fatalf("tenant %q: visible, lookup, resolve, list and restricted disagree: %v", tenant, answers)
		}
	}
	return answers[0]
}

func TestAHomeOnlyTypeIsInNoOtherWorkspace(t *testing.T) {
	registry := homeRegistry(t)
	for _, tenant := range []string{"", "default", "acme"} {
		if seenBy(t, registry, tenant) {
			t.Errorf("tenant %q sees it before the server said which workspace is its own", tenant)
		}
	}
	if err := registry.SetHome("default"); err != nil {
		t.Fatal(err)
	}
	for tenant, want := range map[string]bool{"default": true, "acme": false, "": false, "Default": false, "default ": false, "operator": false} {
		if got := seenBy(t, registry, tenant); got != want {
			t.Errorf("tenant %q sees it: %v, want %v", tenant, got, want)
		}
	}
	if !registry.Scoped(shellType) {
		t.Error("a type only some tenants have must not be served from a shared cache")
	}
	if err := registry.SetHome(""); err == nil {
		t.Error("no workspace was taken for the server's own")
	}
}

func TestOnlyAGrantByNameGivesAnotherTenantAHomeOnlyType(t *testing.T) {
	registry := homeRegistry(t)
	mustApply(t, registry, node.AvailabilityRules{Grant: []node.AvailabilityRule{{Type: shellType, Tenant: "acme"}}})
	if err := registry.SetHome("default"); err != nil {
		t.Fatal(err)
	}
	for tenant, want := range map[string]bool{"default": true, "acme": true, "globex": false} {
		if got := seenBy(t, registry, tenant); got != want {
			t.Errorf("tenant %q sees it: %v, want %v", tenant, got, want)
		}
	}

	// An allow list is no grant, whoever wrote it.
	allowed := homeRegistry(t)
	mustApply(t, allowed, node.AvailabilityRules{Allow: []node.AvailabilityRule{{Type: shellType}, {Type: shellType, Tenant: "acme"}}})
	allowed.SetTenantAvailabilitySource(settingsSource{byTenant: map[string]node.TenantAvailability{"globex": {Allow: []string{shellType}}}})
	if err := allowed.SetHome("default"); err != nil {
		t.Fatal(err)
	}
	for _, tenant := range []string{"acme", "globex"} {
		if seenBy(t, allowed, tenant) {
			t.Errorf("nodes.allow gave tenant %q a type that is the server's own", tenant)
		}
	}
	if !seenBy(t, allowed, "default") {
		t.Error("the server's own workspace lost it")
	}

	// A tenant's settings grant it, and a deny wins over every grant and home.
	settings := homeRegistry(t)
	settings.SetTenantAvailabilitySource(settingsSource{byTenant: map[string]node.TenantAvailability{
		"acme":    {Grant: []string{shellType}},
		"globex":  {Grant: []string{shellType}, Deny: []string{shellType}},
		"default": {Deny: []string{shellType}},
	}})
	if err := settings.SetHome("default"); err != nil {
		t.Fatal(err)
	}
	for tenant, want := range map[string]bool{"acme": true, "globex": false, "default": false, "other": false} {
		if got := seenBy(t, settings, tenant); got != want {
			t.Errorf("tenant %q sees it: %v, want %v", tenant, got, want)
		}
	}
}

func TestOneDenyEntryTakesAHomeOnlyTypeFromEverybody(t *testing.T) {
	registry := homeRegistry(t)
	mustApply(t, registry, node.AvailabilityRules{
		Deny:  []node.AvailabilityRule{{Type: shellType}},
		Grant: []node.AvailabilityRule{{Type: shellType, Tenant: "acme"}},
	})
	if err := registry.SetHome("default"); err != nil {
		t.Fatal(err)
	}
	for _, tenant := range []string{"default", "acme"} {
		if seenBy(t, registry, tenant) {
			t.Errorf("tenant %q still sees a denied type", tenant)
		}
	}
}

func TestSettingsThatCannotBeReadGrantNothing(t *testing.T) {
	registry := homeRegistry(t)
	registry.SetTenantAvailabilitySource(settingsSource{err: errors.New("no database")})
	if err := registry.SetHome("default"); err != nil {
		t.Fatal(err)
	}
	if seenBy(t, registry, "acme") {
		t.Error("a tenant whose settings could not be read was given a home-only type")
	}
}

func TestAGrantThatGivesNothingIsRefused(t *testing.T) {
	for name, rule := range map[string]node.AvailabilityRule{
		"a type everybody has": {Type: "kilasflow.sqlite", Tenant: "acme"},
		"an unknown type":      {Type: "kilasflow.nope", Tenant: "acme"},
		"no tenant":            {Type: shellType},
	} {
		if err := homeRegistry(t).ApplyAvailability(node.AvailabilityRules{Grant: []node.AvailabilityRule{rule}}); err == nil || !strings.Contains(err.Error(), "nodes.grant[0]") {
			t.Errorf("%s: error = %v, want nodes.grant[0] named", name, err)
		}
	}
	problems := homeRegistry(t).CheckTenantAvailability(node.TenantAvailability{Grant: []string{shellType, "kilasflow.sqlite"}})
	if len(problems) != 1 || problems[0].List != "grant" || problems[0].Index != 1 {
		t.Errorf("problems = %+v, want the second grant refused", problems)
	}
}

const pythonType = "kilasflow.pyCode"

// What is being tried out stays in the server's own workspace, whatever a grant says,
// and is there to see before anybody switches it on.
func TestAnExperimentIsNeverInAnotherWorkspace(t *testing.T) {
	registry := homeRegistry(t)
	if err := registry.SetHome("default"); err != nil {
		t.Fatal(err)
	}
	if err := registry.ApplyAvailability(node.AvailabilityRules{Grant: []node.AvailabilityRule{{Type: pythonType, Tenant: "acme"}}}); err == nil {
		t.Error("an experiment was granted to another tenant")
	}
	if problems := registry.CheckTenantAvailability(node.TenantAvailability{Grant: []string{pythonType}}); len(problems) != 1 {
		t.Errorf("a tenant's grant of an experiment: %v", problems)
	}
	// Settings written past that check are read all the same.
	registry.SetTenantAvailabilitySource(settingsSource{byTenant: map[string]node.TenantAvailability{"acme": {Grant: []string{pythonType, shellType}, Allow: []string{pythonType}}}})
	trial := func(tenant string) [2]bool {
		offered, running := registry.ForTenant(tenant).(node.TenantView).Trial(pythonType)
		return [2]bool{offered, running}
	}
	if !registry.VisibleTo("kilasflow.pyCode", "default") || trial("default") != [2]bool{true, false} {
		t.Errorf("switched off, the server's own workspace has it: %v", trial("default"))
	}
	if err := registry.SwitchOn(pythonType); err != nil {
		t.Fatal(err)
	}
	if trial("default") != [2]bool{true, true} {
		t.Errorf("switched on, the server's own workspace has it: %v", trial("default"))
	}
	for _, tenant := range []string{"acme", "", "Default"} {
		if registry.VisibleTo(pythonType, tenant) || trial(tenant) != [2]bool{} {
			t.Errorf("tenant %q has an experiment: %v", tenant, trial(tenant))
		}
	}
	if err := registry.SwitchOn(shellType); err == nil {
		t.Error("a node that is no experiment was switched on")
	}
	registry = homeRegistry(t)
	mustApply(t, registry, node.AvailabilityRules{Deny: []node.AvailabilityRule{{Type: pythonType}}})
	if err := errors.Join(registry.SetHome("default"), registry.SwitchOn(pythonType)); err != nil {
		t.Fatal(err)
	}
	if offered, running := registry.ForTenant("default").(node.TenantView).Trial(pythonType); offered || running {
		t.Error("a denied experiment is still there")
	}
}
