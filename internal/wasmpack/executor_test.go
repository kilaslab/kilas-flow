package wasmpack_test

import (
	"context"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/wasmpack"
	"github.com/kilaslab/kilas-flow/internal/wasmtest"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// stubCatalog answers with one definition, which is what the executor reads
// the output ports from.
type stubCatalog struct {
	definition node.Definition
	found      bool
}

func (catalog stubCatalog) Get(string, workflow.TypeVersion) (node.Definition, bool) {
	return catalog.definition, catalog.found
}

func executorFor(t *testing.T, spec wasmpack.Spec, definition node.Definition) *wasmpack.Executor {
	t.Helper()
	registry := wasmpack.NewRegistry(testModules())
	if err := registry.Add(context.Background(), spec); err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	return wasmpack.NewExecutor(registry, stubCatalog{definition: definition, found: true}, wasmpack.HostDeps{})
}

// The executor refuses a node type no module registered, rather than running
// nothing and reporting success.
func TestTheExecutorRefusesAnUnregisteredModule(t *testing.T) {
	registry := wasmpack.NewRegistry(testModules())
	executor := wasmpack.NewExecutor(registry, stubCatalog{}, wasmpack.HostDeps{})
	_, err := executor.Execute(context.Background(), workflow.IRNode{Type: "pack.nope", TypeVersion: workflow.V(1)}, nil, engineRequest(nil))
	if err == nil || !strings.Contains(err.Error(), "no module is registered for pack.nope v1") {
		t.Fatalf("Execute() error = %v, want the unregistered refusal", err)
	}
}

// A pack that writes to more ports than its manifest declared is refused: the
// operator approved a port list, and a node that writes past it would land
// items on a connection the compiler never resolved.
func TestTheExecutorRefusesAnUndeclaredOutputPort(t *testing.T) {
	module := wasmtest.MinimalModule(`[[],[]]`)
	spec := specOf(t, module, func(spec *wasmpack.Spec) { spec.Outputs = []string{"main"} })
	definition := node.Definition{
		Type: "pack.module", Version: workflow.V(1),
		Inputs:  []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
		Outputs: []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
	}
	executor := executorFor(t, spec, definition)
	_, err := executor.Execute(context.Background(), workflow.IRNode{
		Name: "module", Type: "pack.module", TypeVersion: workflow.V(1),
	}, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, engineRequest(nil))
	if err == nil || !strings.Contains(err.Error(), "wrote to 2 ports") {
		t.Fatalf("Execute() error = %v, want the undeclared-port refusal", err)
	}
}

// An empty standard output is a pack that answered nothing, which is a failure
// rather than an empty success: a node that silently drops every item is the
// hardest kind of workflow bug to find.
func TestTheExecutorRefusesAnEmptyAnswer(t *testing.T) {
	module := wasmtest.MinimalModule("")
	spec := specOf(t, module, nil)
	definition := node.Definition{
		Type: "pack.module", Version: workflow.V(1),
		Inputs:  []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
		Outputs: []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
	}
	executor := executorFor(t, spec, definition)
	_, err := executor.Execute(context.Background(), workflow.IRNode{
		Name: "module", Type: "pack.module", TypeVersion: workflow.V(1),
	}, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, engineRequest(nil))
	if err == nil || !strings.Contains(err.Error(), "wrote nothing to standard output") {
		t.Fatalf("Execute() error = %v, want the empty-answer refusal", err)
	}
}

// answer runs a module that writes stdout, on a node with the ports "main" and
// "rest", over the given items.
func answer(t *testing.T, stdout string, items ...workflow.Item) (workflow.NodeOutput, error) {
	t.Helper()
	spec := specOf(t, wasmtest.MinimalModule(stdout), func(spec *wasmpack.Spec) { spec.Outputs = []string{"main", "rest"} })
	definition := node.Definition{
		Type: "pack.module", Version: workflow.V(1),
		Inputs: []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
		Outputs: []workflow.Port{
			{Name: "main", Kind: workflow.ConnectionMain}, {Name: "rest", Kind: workflow.ConnectionMain},
		},
	}
	return executorFor(t, spec, definition).Execute(context.Background(), workflow.IRNode{
		Name: "module", Type: "pack.module", TypeVersion: workflow.V(1),
	}, workflow.NodeInput{"main": items}, engineRequest(nil))
}

// The document the SDK writes and the bare lists the executor read before it
// both land on the declared ports. That the SDK does write this document is
// proven in internal/nodepack, by modules built from it.
func TestTheExecutorMapsTheAnswerOntoThePorts(t *testing.T) {
	for _, test := range []struct {
		name, stdout string
		// counts is how many items each port gets.
		counts [2]int
	}{
		{"items", `{"items":[{"json":{"n":1}},{"json":{"n":2}}]}` + "\n", [2]int{2, 0}},
		{"no items", `{"items":[]}`, [2]int{}},
		{"outputs", `{"outputs":[[{"json":{"n":1}}],[{"json":{"n":2}},{"json":{"n":3}}]]}`, [2]int{1, 2}},
		{"fewer outputs than ports", `{"outputs":[[{"json":{"n":1}}]]}`, [2]int{1, 0}},
		{"empty outputs", `{"outputs":[[],[]]}`, [2]int{}},
		{"no outputs", `{"outputs":[]}`, [2]int{}},
		{"a bare list", `[{"json":{"n":1}},{"json":{"n":2}}]`, [2]int{2, 0}},
		{"a bare list per port", `[[{"json":{"n":1}}],[{"json":{"n":2}},{"json":{"n":3}}]]`, [2]int{1, 2}},
		{"an empty bare list", `[]`, [2]int{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			output, err := answer(t, test.stdout, workflow.Item{JSON: map[string]any{}})
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			if len(output) != 2 || len(output[0]) != test.counts[0] || len(output[1]) != test.counts[1] {
				t.Fatalf("output = %+v, want %v items on the ports", output, test.counts)
			}
			for number, item := range append(output[0], output[1]...) {
				if item.JSON["n"] != float64(number+1) {
					t.Errorf("item %d = %+v, want the module's own JSON in order", number, item.JSON)
				}
			}
		})
	}
}

// An answer that is neither fails the node and says what is wrong with it.
func TestTheExecutorRefusesAnAnswerItCannotRead(t *testing.T) {
	for _, test := range []struct{ name, stdout, want string }{
		{"an error from a module that exited cleanly", `{"error":"no such order"}`, `node "module": no such order`},
		{"another document", `{"item":{"json":{}}}`, `neither "items" nor "outputs"`},
		{"both", `{"items":[],"outputs":[[]]}`, `both "items" and "outputs"`},
		{"items that are not a list", `{"items":{"json":{}}}`, "could not be read"},
		{"not JSON", `done`, "neither a list of items nor a list per port"},
		{"more outputs than ports", `{"outputs":[[],[],[]]}`, "wrote to 3 ports but its manifest declares 2 (main, rest)"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := answer(t, test.stdout, workflow.Item{JSON: map[string]any{}})
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Execute() error = %v, want it to say %q", err, test.want)
			}
		})
	}
}

// In item mode the module is called for every item, not only the first.
func TestTheExecutorCallsTheModuleForEveryItem(t *testing.T) {
	item := workflow.Item{JSON: map[string]any{}}
	output, err := answer(t, `[{"json":{"n":1}}]`, item, item, item)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(output[0]) != 3 {
		t.Fatalf("output = %+v, want one item for each of the three", output)
	}
}

// What the module puts out for an item came from that item, however many it
// made: the runner would otherwise pair them by position.
func TestTheExecutorPairsAnAnswerWithTheItemItWasMadeFrom(t *testing.T) {
	from := func(index int) workflow.Item {
		return workflow.Item{JSON: map[string]any{}, Paired: &workflow.PairedItem{SourceNodeID: "src", ItemIndex: index}}
	}
	output, err := answer(t, `{"items":[{"json":{"n":1}},{"json":{"n":2}}]}`, from(0), from(1))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(output[0]) != 4 {
		t.Fatalf("output = %+v, want two items for each of the two", output)
	}
	for at, item := range output[0] {
		if item.Paired == nil || item.Paired.SourceNodeID != "src" || item.Paired.ItemIndex != at/2 {
			t.Errorf("item %d is paired with %+v, want input item %d", at, item.Paired, at/2)
		}
	}
	if output[0][0].Paired == output[0][1].Paired {
		t.Error("two items share one origin, so changing one changes the other")
	}
}
