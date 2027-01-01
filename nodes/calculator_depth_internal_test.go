package nodes

import (
	"strings"
	"testing"
)

// Nesting has a bound however it is written, and ordinary arithmetic is far
// below it.
func TestCalculatorBoundsHowDeepAnExpressionNests(t *testing.T) {
	for name, text := range map[string]string{
		"brackets":  strings.Repeat("(", 5000) + "1" + strings.Repeat(")", 5000),
		"signs":     strings.Repeat("-", 5000) + "1",
		"powers":    strings.Repeat("1^", 5000) + "1",
		"functions": strings.Repeat("abs(", 5000) + "1" + strings.Repeat(")", 5000),
	} {
		if _, err := evaluateCalculatorExpression(text); err == nil || !strings.Contains(err.Error(), "levels deep") {
			t.Errorf("%s: err = %v, want the nesting refused", name, err)
		}
	}
	for text, want := range map[string]float64{
		strings.Repeat("(", 400) + "2" + strings.Repeat(")", 400): 2,
		"1" + strings.Repeat("+(2-1)", 5000):                      5001,
		"-2^2":                                                    -4,
	} {
		if got, err := evaluateCalculatorExpression(text); err != nil || got != want {
			t.Errorf("%.20s: got %v, %v, want %v", text, got, err, want)
		}
	}
}

// A model reaches for floor or round the way it reaches for pi: an agent
// working out "how many times can 35 points be redeemed at 20" wrote
// floor(35/20), and a refusal cost it a call and a guess.
func TestCalculatorKnowsCommonFunctions(t *testing.T) {
	for text, want := range map[string]float64{
		"floor(35 / 20)":           1,
		"ceil(1.2) + round(2.5)":   5,
		"round(2.345, 2)":          2.35,
		"abs(-3) * sqrt(16)":       12,
		"min(4, 2, 8) + max(1, 9)": 11,
		"pow(2, 10)":               1024,
		"FLOOR(7 / 2)":             3,
		"log10(1000) + exp(0)":     4,
		"log(e)":                   1,
	} {
		if got, err := evaluateCalculatorExpression(text); err != nil || got != want {
			t.Errorf("%s: got %v, %v, want %v", text, got, err, want)
		}
	}
	for text, reason := range map[string]string{
		"Date(2027, 2, 14) - Date(2027, 1, 1)": "not a function",
		"sqrt(1, 2)":                           "takes 1 argument",
		"min()":                                "at least 1 argument",
		"floor(2":                              "missing closing parenthesis",
		"sqrt(-1)":                             "out of range",
	} {
		if _, err := evaluateCalculatorExpression(text); err == nil || !strings.Contains(err.Error(), reason) {
			t.Errorf("%s: err = %v, want one that says %q", text, err, reason)
		}
	}
}
