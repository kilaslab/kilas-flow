package expression_test

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

// An expression's length and nesting are bounded before it is read, whatever it
// nests or chains, and what stays within the bounds is worked out.
func TestAnExpressionsSizeAndNestingAreBounded(t *testing.T) {
	t.Parallel()

	repeat := strings.Repeat
	for name, test := range map[string]struct {
		body string
		want string // "" is an answer
	}{
		"brackets":            {repeat("[", 1100) + repeat("]", 1100), "nested more than"},
		"parentheses":         {repeat("(", 1100) + "1" + repeat(")", 1100), "nested more than"},
		"unary operators":     {repeat("!", 1100) + "1", "nested more than"},
		"arrow functions":     {repeat("a=>", 1100) + "1", "nested more than"},
		"conditionals":        {repeat("1?1:", 1100) + "1", "nested more than"},
		"objects":             {repeat("{a:", 1100) + "1" + repeat("}", 1100), "nested more than"},
		"arguments":           {repeat("String(", 1100) + "1" + repeat(")", 1100), "nested more than"},
		"many brackets":       {repeat("[", 200_000) + repeat("]", 200_000), "longer than 128 KiB"},
		"a long sum":          {repeat("1+", 500_000) + "1", "longer than 128 KiB"},
		"a long path":         {"$json" + repeat(".a", 500_000), "longer than 128 KiB"},
		"template literals":   {repeat("`${", 500_000) + "1" + repeat("}`", 500_000), "longer than 128 KiB"},
		"a sum within bounds": {repeat("1+", 60_000) + "1", ""},
		"900 parentheses":     {repeat("(", 900) + "1" + repeat(")", 900), ""},
		"side by side":        {"[" + repeat("(1),", 5000) + "1].length", ""},
	} {
		_, err := expression.Evaluate("{{ "+test.body+" }}", expression.Context{JSON: map[string]any{}})
		switch {
		case test.want == "" && err != nil:
			t.Errorf("%s: %.200v", name, err)
		case test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)):
			t.Errorf("%s: error = %.200v, want one that says %q", name, err, test.want)
		}
	}

	// The bound is on one expression, not on the text around it.
	long := repeat("a", 300_000) + "{{ 1 }}" + repeat("b", 300_000)
	if value, err := expression.Evaluate(long, expression.Context{}); err != nil || len(value.(string)) != 600_001 {
		t.Errorf("a long text with a short expression: %v", err)
	}
}
