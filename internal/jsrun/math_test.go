package jsrun_test

import (
	"math"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/jsmath"
	"github.com/kilaslab/kilas-flow/internal/jsrun"
)

// An expression and a Code node give the same. Each has its own copy of these
// functions, because nothing but this package may use the engine.
func TestMathIsTheSameInAnExpression(t *testing.T) {
	if onNode {
		t.Skip("Node.js 24 has a power of its own, which differs in the last digit of some")
	}
	result := mustRun(t, newRunner(), jsrun.Task{Source: `
		const rows = [];
		let seed = 7;
		const next = () => (seed = (seed * 48271) % 2147483647) / 2147483647;
		for (let i = 0; i < 4000; i++) {
			const x = i < 400 ? i / 4 : (next() - 0.2) * 10 ** Math.floor(next() * 20 - 4);
			const y = [1 / 3, 1.5, -0.5, 360, next() * 10 - 5, i % 7][i % 6];
			rows.push([x, y, Math.pow(x, y), x ** y, Math.log10(x), Math.round(x), Math.hypot(x, y)].map((n) => Number.isFinite(n) ? n : String(n)));
		}
		return [{ json: { rows } }];`})
	for _, entry := range result.Items[0].JSON["rows"].([]any) {
		row := entry.([]any)
		x, y := row[0].(float64), row[1].(float64)
		for name, test := range map[string]struct {
			got  float64
			want any
		}{
			"pow": {jsmath.Pow(x, y), row[2]}, "**": {jsmath.Pow(x, y), row[3]}, "log10": {jsmath.Log10(x), row[4]},
			"round": {jsmath.Round(x), row[5]}, "hypot": {jsmath.Hypot([]float64{x, y}), row[6]},
		} {
			want, isNumber := test.want.(float64)
			switch test.want {
			case "NaN":
				want = math.NaN()
			case "Infinity":
				want = math.Inf(1)
			case "-Infinity":
				want = math.Inf(-1)
			default:
				if !isNumber {
					t.Fatalf("%s(%v, %v) = %v in a Code node", name, x, y, test.want)
				}
			}
			if test.got != want && !(math.IsNaN(test.got) && math.IsNaN(want)) {
				t.Errorf("%s(%v, %v) = %v in an expression and %v in a Code node", name, x, y, test.got, want)
			}
		}
	}
}
