package expression_test

import (
	"strings"
	"testing"

	"github.com/dop251/goja"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

// A list method takes one of JavaScript's own functions by its name, and
// answers what the Code node's engine answers for the same line. parseInt
// reads the index as its radix there, and so it does here.
func TestAListMethodTakesAFunctionByName(t *testing.T) {
	t.Parallel()

	engine := goja.New()
	for _, line := range []string{
		`[1, 2.5, null, true, 'x'].map(String)`,
		`['1', ' 2 ', '', 'x', null, true].map(Number)`,
		`[0, 1, '', 'a', null, undefined, [], 'x' * 1].map(Boolean)`,
		`[0, 1, '', 'a', null, false, 'b'].filter(Boolean)`,
		`['10', '10', '10', '10', '7px'].map(parseInt)`,
		`['10', '12px', '0'].map((text) => parseInt(text))`,
		`['1.5', '2', 'x'].map(parseFloat)`,
		`['a b', 'c&d'].map(encodeURIComponent)`,
		`['a%20b'].map(decodeURIComponent)`,
		`[1, 'x' * 1, 3].some(isNaN)`,
		`[0, '', 'a'].find(Boolean)`,
		`[0, '', 'a'].findIndex(Boolean)`,
		`[0, '', 'a'].some(Boolean)`,
		`[1, 'b', 0].every(Boolean)`,
		`[1, 2].flatMap(String)`,
		`[3, 1, 2].sort(String)`,
		`[1.4, 1.5, -2.5].map(Math.round)`,
		`[2, 3].map(Math.pow)`,
		`[{a: 1}, 'x', null].map(JSON.stringify)`,
		`['{"a":1}', '2'].map(JSON.parse)`,
		`[[1], 2, 'x'].filter(Array.isArray)`,
		`[1, 1.5, '2'].filter(Number.isInteger)`,
		`[{a: 1, b: 2}].flatMap(Object.keys)`,
		`[[1, 0], [0]].map((row) => row.filter(Boolean).map(String))`,
		// A parameter that shadows the name is the function's own value.
		`[1, 2].map((parseInt) => parseInt + 1)`,
	} {
		want, err := engine.RunString("JSON.stringify(" + line + ")")
		if err != nil {
			t.Errorf("the engine refused %s: %v", line, err)
			continue
		}
		template := "{{ JSON.stringify(" + line + ") }}"
		got, err := expression.Evaluate(template, expression.Context{})
		if err != nil || got != want.String() {
			t.Errorf("%s = %v, %v, want %s", line, got, err, want)
		}
		if inspection, err := expression.Inspect(template); err != nil || len(inspection.Unresolved) != 0 {
			t.Errorf("Inspect(%s) = %+v, %v, want nothing to report", line, inspection.Unresolved, err)
		}
	}
}

// Everywhere else a function is no value, and Inspect says so before a run.
func TestAFunctionIsNoValueOutsideAListMethod(t *testing.T) {
	t.Parallel()

	for template, want := range map[string]string{
		"{{ parseInt }}":                                  "has to be called",
		"{{ [1].includes(parseInt) }}":                    "has to be called",
		"{{ [1].reduce((sum, n) => sum + n, parseInt) }}": "has to be called",
		"{{ [1].map(parsInt) }}":                          "is not defined",
		"{{ [1, 2].reduce(Math.max) }}":                   "the index and the list",
		"{{ [1].map(Math.rond) }}":                        "Math.rond is not a function",
		"{{ [1].map(Math.PI) }}":                          "Math.PI is not a function",
	} {
		if _, err := expression.Evaluate(template, expression.Context{}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Evaluate(%s) error = %v, want %q", template, err, want)
		}
		if inspection, err := expression.Inspect(template); err != nil || len(inspection.Unresolved) != 1 || !strings.Contains(inspection.Unresolved[0].Reason, want) {
			t.Errorf("Inspect(%s) = %+v, %v, want %q", template, inspection.Unresolved, err, want)
		}
	}
	// Without a list there is nothing to hand it to, so it is a warning there.
	const optional = "{{ $json.rows?.map(Math.max) }}"
	if got, err := expression.Evaluate(optional, expression.Context{}); err != nil || got != nil {
		t.Errorf("Evaluate(%s) = %v, %v, want nothing", optional, got, err)
	}
	if inspection, err := expression.Inspect(optional); err != nil || len(inspection.Unresolved) != 1 || inspection.Unresolved[0].Always {
		t.Errorf("Inspect(%s) = %+v, %v, want one that may not be read", optional, inspection.Unresolved, err)
	}
	// A shadowed name is not the function of that name.
	if _, err := expression.Evaluate("{{ [1].map((String) => [2].map(String)) }}", expression.Context{}); err == nil || !strings.Contains(err.Error(), "needs a function") {
		t.Errorf("a shadowed name was called: %v", err)
	}
}
