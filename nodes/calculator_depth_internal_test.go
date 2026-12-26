package nodes

import (
	"strings"
	"testing"
)

// Nesting has a bound however it is written, and ordinary arithmetic is far
// below it.
func TestCalculatorBoundsHowDeepAnExpressionNests(t *testing.T) {
	for name, text := range map[string]string{
		"brackets": strings.Repeat("(", 5000) + "1" + strings.Repeat(")", 5000),
		"signs":    strings.Repeat("-", 5000) + "1",
		"powers":   strings.Repeat("1^", 5000) + "1",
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
