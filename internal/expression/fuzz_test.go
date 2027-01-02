package expression_test

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

// FuzzEvaluate feeds arbitrary templates through the two entry points a
// tenant-authored parameter reaches: Bodies, which the agent-tool code reads
// without evaluating, and Evaluate, which every node parameter goes through.
//
// A template is tenant input and is evaluated inside a worker, where nothing
// recovers a panic, so the invariants are about the shape of the answer rather
// than its value:
//
//   - neither function panics, and Evaluate returns within a time budget;
//   - Bodies and Evaluate agree on whether the template splits: a template
//     Bodies refuses, Evaluate refuses too;
//   - each body Bodies returns re-splits to itself when written back as a
//     lone `{{ body }}` — the delimiter scan and the body are consistent;
//   - a template that is one expression yields a parameter value — something
//     JSON can carry (or a time.Time) — and never one of this package's own
//     types, a function, or a non-finite number;
//   - a template that mixes text and expressions yields a string.
//
// The seed corpus is every `{{ … }}` template the package's own tests already
// evaluate, read from their source, plus a few that exercise the scanner's
// quoting rules and the size of what a method can build.
func FuzzEvaluate(f *testing.F) {
	for _, seed := range expressionSeeds(f) {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, template string) {
		if len(template) > 4096 {
			t.Skip("a parameter this long is not what the fuzzer is exploring")
		}

		bodies, splitErr := expression.Bodies(template)
		if splitErr == nil {
			for _, body := range bodies {
				again, err := expression.Bodies("{{ " + body + " }}")
				if err != nil {
					t.Fatalf("body %q of %q does not split on its own: %v", body, template, err)
				}
				if len(again) != 1 || again[0] != body {
					t.Fatalf("body %q of %q re-splits as %q", body, template, again)
				}
			}
		}

		value, err := evaluateWithin(t, template, 2*time.Second)
		if splitErr != nil {
			if err == nil {
				t.Fatalf("Bodies(%q) refused (%v) but Evaluate answered %#v", template, splitErr, value)
			}
			return
		}
		if err != nil {
			return
		}
		// What ran read nothing that never has a value: a check that says
		// otherwise refuses a workflow that works.
		inspection, inspectErr := expression.Inspect(template)
		if inspectErr != nil {
			t.Fatalf("Evaluate(%q) = %#v, but Inspect refused it: %v", template, value, inspectErr)
		}
		for _, name := range inspection.Unresolved {
			if name.Always {
				t.Fatalf("Evaluate(%q) = %#v, but Inspect says %s always fails: %s", template, value, name.Name, name.Reason)
			}
		}

		lone := len(bodies) == 1 && strings.HasPrefix(template, "{{") && strings.HasSuffix(template, "}}")
		if !lone {
			if _, ok := value.(string); !ok {
				t.Fatalf("mixed template %q = %T, want a string", template, value)
			}
			return
		}
		if _, ok := value.(time.Time); ok {
			return
		}
		if _, err := json.Marshal(value); err != nil {
			t.Fatalf("Evaluate(%q) = %#v, which is not a parameter value: %v", template, value, err)
		}
	})
}

// evaluateWithin runs Evaluate and fails the input when it has not answered
// in time. Evaluate takes no context, so a runaway evaluation cannot be
// stopped from here — it is reported, which is what the fuzzer needs.
func evaluateWithin(t *testing.T, template string, budget time.Duration) (any, error) {
	t.Helper()
	type answer struct {
		value any
		err   error
	}
	done := make(chan answer, 1)
	start := time.Now()
	go func() {
		value, err := expression.Evaluate(template, fuzzContext())
		done <- answer{value, err}
	}()
	select {
	case got := <-done:
		// A timer can fire late when the evaluation hogs the processor, so
		// the clock decides rather than which channel select happened to pick.
		if elapsed := time.Since(start); elapsed > budget {
			t.Fatalf("Evaluate(%q) took %s, past the %s budget", template, elapsed, budget)
		}
		return got.value, got.err
	case <-time.After(budget):
		t.Fatalf("Evaluate(%q) did not answer within %s", template, budget)
		return nil, nil
	}
}

// fuzzContext is a context with something behind every root, so a mutated
// template reaches the evaluator's code for that root rather than stopping at
// "not found".
func fuzzContext() expression.Context {
	items := []map[string]any{
		{"id": float64(1), "name": "Ada", "tags": []any{"a", "b"}},
		{"id": float64(2), "name": "Grace", "tags": []any{}},
	}
	return expression.Context{
		JSON: map[string]any{
			"name":    "Ada",
			"count":   float64(3),
			"price":   float64(9.99),
			"active":  true,
			"none":    nil,
			"tags":    []any{"alpha", "beta", "beta"},
			"rows":    []any{map[string]any{"n": float64(1)}, map[string]any{"n": float64(2)}},
			"nested":  map[string]any{"deep": map[string]any{"value": true}},
			"when":    "2024-03-05T10:20:30Z",
			"odd key": "spaced",
			"html":    "<b>x</b>",
		},
		Input: map[string][]map[string]any{"main": items},
		Nodes: map[string]map[string]any{"Get User": {"id": "user-42"}},
		NodeItems: map[string]expression.NodeItem{
			"Get User": {JSON: map[string]any{"id": "user-42"}, Items: items},
		},
		Env:       map[string]string{"REGION": "eu-west-1"},
		Execution: expression.ExecutionContext{ID: "exec_1", Mode: "manual"},
		Workflow:  expression.WorkflowContext{ID: "wf_1", Name: "Fuzz", Timezone: "Europe/Berlin"},
		ItemIndex: 1,
		Vars:      map[string]any{"limit": float64(10)},
		Now:       time.Date(2024, 3, 5, 10, 20, 30, 0, time.UTC),
		Timezone:  "Europe/Berlin",
	}
}

// expressionSeeds collects every string literal containing `{{` from this
// package's other tests, so the corpus is the expressions the suite already
// knows to be meaningful and grows with it.
func expressionSeeds(f *testing.F) []string {
	f.Helper()
	seeds := []string{
		"",
		"plain text",
		"{{",
		"}}",
		"{{ }}",
		"a {{ $json.name }} b {{ $json.count }}",
		`{{ JSON.parse('{"a":{"b":1}}') }}`,
		"{{ `x${ {a:1}.a }y` }}",
		"{{ 'ab'.repeat(3) }}",
		"{{ 'x'.padStart(5, 'ab') }}",
		"{{ $json.tags.map((t, i) => t + i).join('|') }}",
		"{{ $now.plus({days: 1}).toFormat('yyyy-MM-dd') }}",
		"{{ JSON.stringify($json, null, 2) }}",
		"{{ (2.5).toFixed(0) }}",
		`{{ $('Get User').all().length }}`,
		`{{ $node["Get User"].json.id }}`,
	}
	fileSet := token.NewFileSet()
	for _, name := range []string{"expression_test.go", "parity_test.go", "javascript_test.go", "extensions_test.go"} {
		file, err := parser.ParseFile(fileSet, name, nil, 0)
		if err != nil {
			f.Fatalf("read seeds from %s: %v", name, err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			literal, ok := n.(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING {
				return true
			}
			text, err := strconv.Unquote(literal.Value)
			switch {
			case err != nil:
			case strings.Contains(text, "{{"):
				seeds = append(seeds, text)
			case name == "javascript_test.go", name == "extensions_test.go":
				// These are bodies alone.
				seeds = append(seeds, "{{ "+text+" }}")
			}
			return true
		})
	}
	return seeds
}
