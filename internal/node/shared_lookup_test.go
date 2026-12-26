package node_test

import (
	"fmt"
	"reflect"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/shippedcatalogue"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A compiled workflow keeps what Lookup answered in each of its steps, so the
// answer is one per definition, not one per step.
func TestLookupBuildsOneAnswerPerDefinition(t *testing.T) {
	registry := shippedRegistry(t)
	for _, definition := range registry.List() {
		first, _ := registry.Lookup(definition.Type, definition.Version)
		second, visible := registry.ForTenant("acme").Lookup(definition.Type, definition.Version)
		if !visible {
			second, _ = registry.Lookup(definition.Type, definition.Version)
		}
		for name, lists := range map[string][2]any{
			"Inputs":             {first.Inputs, second.Inputs},
			"Outputs":            {first.Outputs, second.Outputs},
			"RequiredParameters": {first.RequiredParameters, second.RequiredParameters},
			"CredentialTypes":    {first.CredentialTypes, second.CredentialTypes},
		} {
			if reflect.ValueOf(lists[0]).Pointer() != reflect.ValueOf(lists[1]).Pointer() {
				t.Errorf("%s: two lookups hold two copies of %s", definition.Type, name)
			}
		}
		// An append to a shared list has to copy it, or two compiles would
		// write to the same place behind its end.
		if cap(first.Inputs) != len(first.Inputs) || cap(first.Outputs) != len(first.Outputs) ||
			cap(first.RequiredParameters) != len(first.RequiredParameters) ||
			cap(first.RequiredCredentials) != len(first.RequiredCredentials) ||
			cap(first.CredentialTypes) != len(first.CredentialTypes) {
			t.Errorf("%s: a shared list has room behind its end", definition.Type)
		}
	}

	allocations := testing.AllocsPerRun(100, func() {
		if _, found := registry.Lookup("kilasflow.set", workflow.V(1)); !found {
			t.Fatal("the Edit Fields node is not registered")
		}
	})
	if allocations != 0 {
		t.Errorf("a repeated Lookup allocated %v times, want none", allocations)
	}
}

// Every compile reads the same definitions at the same time. Run with -race,
// this fails when a compile writes into one; without it, when one is changed
// afterwards.
func TestCompilesLeaveSharedDefinitionsAsTheyWere(t *testing.T) {
	registry := shippedRegistry(t)
	definitions := registry.List()
	before := snapshot(t, registry)

	var compiles sync.WaitGroup
	for worker := range 8 {
		compiles.Go(func() {
			catalog := workflow.Catalog(registry)
			if worker%2 == 1 {
				catalog = registry.ForTenant(fmt.Sprintf("tenant-%d", worker))
			}
			for _, definition := range definitions {
				compileEveryWay(t, definition, catalog)
			}
		})
	}
	compiles.Wait()

	after := snapshot(t, registry)
	for key, want := range before {
		if !reflect.DeepEqual(after[key], want) {
			t.Errorf("%s changed while it was compiled:\n got %+v\nwant %+v", key, after[key], want)
		}
	}
}

// compileEveryWay takes one node type through the compiler with settings that
// reach each of the definition's callbacks. Most of these documents are
// refused, which is fine: it is the reading that is under test.
func compileEveryWay(t *testing.T, definition node.Definition, catalog workflow.Catalog) {
	defaults := map[string]any{}
	for _, property := range definition.Parameters {
		if property.Default != nil {
			defaults[property.Key] = property.Default
		}
	}
	for _, parameters := range []map[string]any{nil, {}, defaults} {
		for _, settings := range []map[string]any{nil, {"onError": workflow.OnErrorContinueBranch}} {
			document := workflow.Document{
				SchemaVersion: 1, ID: "shared", Name: "Shared",
				Nodes: []workflow.Node{{
					ID: "one", Name: "One", Type: definition.Type, TypeVersion: definition.Version,
					Parameters: parameters, Settings: settings,
				}, {
					ID: "two", Name: "Two", Type: definition.Type, TypeVersion: definition.Version,
					Parameters: parameters, Settings: settings,
				}},
				Connections: []workflow.Connection{},
				Settings:    map[string]any{},
			}
			// Turned away before its nodes were looked at, it proves nothing.
			if err := workflow.ValidateDraft(document); err != nil {
				t.Errorf("%s: %v", definition.Type, err)
			}
			_, _ = workflow.Compile(document, catalog)
			_, _ = workflow.CompileAdmittedUnpinned(document, catalog)
		}
		found, visible := catalog.Lookup(definition.Type, definition.Version)
		if !visible {
			return
		}
		for _, key := range found.RequiredFor(parameters, definition.Version) {
			_ = found.ParameterMissing(key, parameters[key])
		}
		_ = found.RequiredCredentialsFor(parameters, definition.Version)
		for _, property := range definition.Parameters {
			_ = found.ParameterLabel(parameters, definition.Version, []any{property.Key, "values", 0, "value"})
		}
		if found.PortsFor != nil {
			_, _ = found.PortsFor(parameters, definition.Version)
		}
	}
}

func shippedRegistry(t *testing.T) *node.Registry {
	t.Helper()
	registry := node.NewRegistry()
	if err := shippedcatalogue.Register(registry); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	return registry
}

// snapshot copies what each definition holds and what Lookup shares of it,
// without the callbacks, which cannot be compared.
func snapshot(t *testing.T, registry *node.Registry) map[string][2]any {
	t.Helper()
	copies := map[string][2]any{}
	for _, definition := range registry.List() {
		shared, found := registry.Lookup(definition.Type, definition.Version)
		if !found {
			t.Fatalf("Lookup(%s) found nothing", definition.Type)
		}
		key := definition.Type + " " + definition.Version.String()
		shared.Inputs = copyPorts(shared.Inputs)
		shared.Outputs = copyPorts(shared.Outputs)
		shared.RequiredParameters = append([]string(nil), shared.RequiredParameters...)
		shared.RequiredCredentials = append([]string(nil), shared.RequiredCredentials...)
		shared.CredentialTypes = append([]string(nil), shared.CredentialTypes...)
		copies[key] = [2]any{withoutCallbacks(definition), withoutCallbacks(shared)}
	}
	return copies
}

func copyPorts(ports []workflow.Port) []workflow.Port {
	copied := append([]workflow.Port(nil), ports...)
	for index := range copied {
		copied[index].AllowedNodeTypes = append([]string(nil), copied[index].AllowedNodeTypes...)
	}
	return copied
}

func withoutCallbacks[T any](value T) T {
	fields := reflect.ValueOf(&value).Elem()
	for index := range fields.NumField() {
		if field := fields.Field(index); field.Kind() == reflect.Func {
			field.SetZero()
		}
	}
	return value
}
