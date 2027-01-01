package expression_test

import (
	"encoding/json"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

// What JSON.stringify gives in Node.js. Math.pow(8, 1 / 3) was 1.9999999999999998, and
// rounding moved whole numbers beyond 2^52.
func TestMathGivesWhatNodeGives(t *testing.T) {
	t.Parallel()
	for written, want := range map[string]string{
		"Math.pow(8, 1 / 3)":                 "2",
		"Math.pow(27, 1 / 3)":                "3",
		"Math.pow(9, 1.5)":                   "27",
		"Math.pow(1.0075, 360)":              "14.73057612304044",
		"Math.pow(1.1, 10)":                  "2.5937424601000023",
		"Math.pow(10, -3)":                   "0.001",
		"Math.pow(-2, 3)":                    "-8",
		"Math.pow(2, 10)":                    "1024",
		"Math.pow(1, 1 / 0)":                 "null",
		"Math.pow(4, 0.5)":                   "2",
		"Math.log10(1e15)":                   "15",
		"Math.log10(1000)":                   "3",
		"Math.log10(5e-324)":                 "-323.3062153431158",
		"Math.floor(Math.log10(1e15)) + 1":   "16",
		"Math.round(0.49999999999999994)":    "0",
		"Math.round(2.5)":                    "3",
		"Math.round(-2.5)":                   "-2",
		"Math.round(-0.4)":                   "0",
		"Math.round(4503599627370497)":       "4503599627370497",
		"Math.round(9007199254740991)":       "9007199254740991",
		"Math.round(1.005 * 100)":            "100",
		"Math.min(3, 0 / 0)":                 "null",
		"Math.max(3, 0 / 0)":                 "null",
		"Math.min(2, 1, 3)":                  "1",
		"Math.max()":                         "null",
		"Math.hypot(3, 4)":                   "5",
		"Math.hypot(1e200, 1e200)":           "1.414213562373095e+200",
		"Math.hypot(519, 45628181.14442201)": "45628181.1473737",
		"Math.hypot()":                       "0",
		"Math.hypot(0 / 0, 1 / 0)":           "null",
		"Math.ceil(-0.5)":                    "0",
		"-1 * 0":                             "0",
		"[Math.trunc(-0.5)]":                 "[0]",
		"Math.cbrt(27)":                      "3",
		"Math.log2(8)":                       "3",
		"Math.sign(-3)":                      "-1",
	} {
		value, err := expression.Resolve(map[string]any{"a": map[string]any{"mode": "expression", "value": "{{ " + written + " }}"}}, expression.Context{})
		if err != nil {
			t.Errorf("%s: %v", written, err)
			continue
		}
		if got, err := json.Marshal(value["a"]); err != nil || string(got) != want {
			t.Errorf("%s = %s, %v, want %s", written, got, err, want)
		}
	}
}
