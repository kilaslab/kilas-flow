package nodes_test

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/nodes"
)

// A loop may pass through a Wait, because every pass then costs a pause. The
// compiler learns that from the catalogue, so the Wait must say so there, and
// nothing else in the shipped catalogue may: a reentry point on a node that
// does not pause would let a loop spin.
func TestOnlyTheWaitIsAReentryPoint(t *testing.T) {
	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	if err := nodes.RegisterPackToolForms(catalog); err != nil {
		t.Fatalf("RegisterPackToolForms() error = %v", err)
	}
	for _, definition := range catalog.List() {
		want := definition.Type == nodes.WaitNodeType
		if definition.ReentryPoint != want {
			t.Errorf("%s ReentryPoint = %t, want %t", definition.Type, definition.ReentryPoint, want)
		}
		compiled, found := catalog.Lookup(definition.Type, definition.Version)
		if !found {
			t.Fatalf("Lookup(%s) found nothing", definition.Type)
		}
		if compiled.ReentryPoint != want {
			t.Errorf("Lookup(%s).ReentryPoint = %t, want %t: the compiler would not see it", definition.Type, compiled.ReentryPoint, want)
		}
	}
}
