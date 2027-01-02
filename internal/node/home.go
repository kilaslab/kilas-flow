package node

import (
	"fmt"
	"slices"
	"strings"
)

// Built-ins that are the server owner's alone.
//
// Most built-ins do their work inside the engine. One that runs a program on the
// server's machine does not: whoever may place it has that machine. On a server
// of one's own that is the point of it; in a customer's workspace it is a break-in.
// So such a type (Definition.HomeOnly) is available in one workspace, the server's
// own, and in any other only where the operator named both the type and the tenant:
// in nodes.grant, or in the grant list of that tenant's settings, which only the
// operator writes.
//
// It is decided where nodes.deny is, in VisibleTo, so the catalogue, the compiler,
// activation, an import and the worker's claim all answer alike. nodes.allow gives
// nothing here: an allow list written before a type existed would otherwise hand it
// out. nodes.deny still takes the type away, also from the server's own workspace.
//
// One that is being tried out besides (Definition.Trial) is never in another
// workspace: no grant names it.
//
// A registry that was never told which workspace is the server's own gives these
// types to nobody.

// SetHome names the server's own workspace. Composition time only, like
// ApplyAvailability.
func (registry *Registry) SetHome(tenantID string) error {
	if registry == nil {
		return fmt.Errorf("node registry is required")
	}
	if err := CheckTenantID(tenantID); err != nil {
		return err
	}
	registry.home = tenantID
	return nil
}

// HomeOnlyTypes lists the registered types that are the server's own workspace's
// alone, sorted.
func (registry *Registry) HomeOnlyTypes() []string {
	if registry == nil {
		return nil
	}
	types := make([]string, 0, len(registry.homeOnly))
	for nodeType := range registry.homeOnly {
		types = append(types, nodeType)
	}
	slices.Sort(types)
	return types
}

// reserves reports whether nodeType is the server's own workspace's alone and
// tenantID is neither that nor granted it.
func (registry *Registry) reserves(nodeType, tenantID string, rules resolvedAvailability) bool {
	if len(registry.homeOnly) == 0 {
		return false
	}
	if _, reserved := registry.homeOnly[nodeType]; !reserved {
		return false
	}
	if tenantID != "" && tenantID == registry.home {
		return false
	}
	_, granted := rules.grant[nodeType]
	_, trial := registry.trials[nodeType]
	return !granted || trial
}

// SwitchOn says that this server runs a type that is being tried out. Composition
// time only.
func (registry *Registry) SwitchOn(nodeType string) error {
	if registry == nil {
		return fmt.Errorf("node registry is required")
	}
	if _, trial := registry.trials[nodeType]; !trial {
		return fmt.Errorf("node type %q is not one that is being tried out", nodeType)
	}
	registry.trials[nodeType] = true
	return nil
}

// Trial says of a type that is being tried out whether this view's tenant could have
// it at all, and whether it has: an import asks before it makes such a node. Both are
// false for any other type.
func (view TenantView) Trial(nodeType string) (offered, running bool) {
	if view.registry == nil {
		return false, false
	}
	on, trial := view.registry.trials[nodeType]
	offered = trial && view.visible(nodeType)
	return offered, offered && on
}

// checkGrantType refuses a type that needs no grant, so that a grant is never
// taken for something it does not do.
func (registry *Registry) checkGrantType(nodeType string) error {
	_, trial := registry.trials[nodeType]
	if _, reserved := registry.homeOnly[nodeType]; reserved && !trial {
		return nil
	}
	if trial {
		return fmt.Errorf("node type %q is an experiment that stays in the server's own workspace, so it cannot be granted", nodeType)
	}
	if !registry.HasType(nodeType) {
		return fmt.Errorf("node type %q is not registered, so it cannot be granted", nodeType)
	}
	return fmt.Errorf("node type %q needs no grant: only %s are kept to the server's own workspace", nodeType, strings.Join(slices.DeleteFunc(registry.HomeOnlyTypes(), func(kept string) bool {
		_, trial := registry.trials[kept]
		return trial
	}), ", "))
}
