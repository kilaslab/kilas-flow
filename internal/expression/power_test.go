package expression_test

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

// A power with a fraction is as exact as in JavaScript, so that rounding it down gives the
// same number.
func TestPowersAreThoseOfJavaScript(t *testing.T) {
	for template, want := range map[string]float64{
		`{{ Math.pow(8, 1 / 3) }}`: 2, `{{ Math.pow(9, 1.5) }}`: 27, `{{ Math.log10(1e15) }}`: 15, `{{ Math.pow(2, 10) }}`: 1024,
	} {
		resolved, err := expression.Resolve(map[string]any{"value": map[string]any{"mode": "expression", "value": template}}, expression.Context{})
		if err != nil {
			t.Fatal(err)
		}
		if got := resolved["value"]; got != want {
			t.Errorf("%s = %v, want %v", template, got, want)
		}
	}
}
