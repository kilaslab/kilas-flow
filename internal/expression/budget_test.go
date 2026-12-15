package expression_test

import (
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

func budgetContext(length int) expression.Context {
	ctx := testContext()
	list := make([]any, length)
	for index := range list {
		list[index] = float64(index)
	}
	ctx.JSON = map[string]any{"xs": list}
	return ctx
}

// Nested closures over one list multiply. Three levels over 1,000 elements is
// a billion steps, which used to hold the goroutine evaluating the parameter
// for good: an execution's timeout ends the run, not this computation. It now
// stops at the step budget, quickly, with an error that says so.
func TestAnExpressionStopsAtItsStepBudget(t *testing.T) {
	t.Parallel()

	for _, template := range []string{
		"{{ $json.xs.map(a => $json.xs.map(b => $json.xs.map(c => a + b + c))) }}",
		"{{ $json.xs.reduce((sum, a) => sum + $json.xs.filter(b => $json.xs.some(c => c > a + b)).length, 0) }}",
		"{{ $json.xs.map(a => $json.xs.slice().sort((x, y) => $json.xs.indexOf(y) - $json.xs.indexOf(x)).length) }}",
	} {
		started := time.Now()
		_, err := expression.Evaluate(template, budgetContext(1000))
		elapsed := time.Since(started)
		if err == nil || !strings.Contains(err.Error(), "evaluation steps") {
			t.Errorf("Evaluate(%q) error = %v, want the step budget", template, err)
		}
		if elapsed > 30*time.Second {
			t.Errorf("Evaluate(%q) took %s before stopping", template, elapsed)
		}
	}
}

// Within the budget nothing changes: a map over 100,000 items, a sort with a
// comparator over 10,000 and a nested pass over 300 by 300 all finish.
func TestRealisticExpressionsFitTheStepBudget(t *testing.T) {
	t.Parallel()

	cases := []struct {
		template string
		length   int
		want     any
	}{
		{"{{ $json.xs.map(x => x * 2 + 1).filter(x => x % 3 === 0).length }}", 100_000, float64(33_333)},
		{"{{ $json.xs.slice().sort((a, b) => b - a)[0] }}", 10_000, float64(9_999)},
		{"{{ $json.xs.map(a => $json.xs.filter(b => b < a).length).reduce((s, n) => s + n, 0) }}", 300, float64(44_850)},
	}
	for _, c := range cases {
		got, err := expression.Evaluate(c.template, budgetContext(c.length))
		if err != nil || got != c.want {
			t.Errorf("Evaluate(%q) over %d = %#v, %v; want %#v", c.template, c.length, got, err, c.want)
		}
	}
}
