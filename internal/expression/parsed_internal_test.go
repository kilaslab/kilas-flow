package expression

import (
	"fmt"
	"strings"
	"testing"
)

// What is remembered is bounded, whatever a tenant writes, and a text that
// does not parse says why each time.
func TestRememberedExpressionsAreBounded(t *testing.T) {
	remembered := parsedExpressions{trees: map[string]node{}}
	for index := range parsedCount * 2 {
		if _, err := remembered.get(fmt.Sprintf("$json.a + %d", index)); err != nil {
			t.Fatal(err)
		}
	}
	long := `"` + strings.Repeat("x", parsedLength) + `"`
	if _, err := remembered.get(long); err != nil {
		t.Fatal(err)
	}
	if _, kept := remembered.trees[long]; kept || len(remembered.trees) > parsedCount {
		t.Errorf("remembers %d expressions, the long one: %v", len(remembered.trees), kept)
	}
	for range 2 {
		if _, err := remembered.get("$json."); err == nil {
			t.Error("a broken expression parsed")
		}
	}
}

// One tree serves every evaluation, side by side and with other data.
func TestOneTreeServesEveryEvaluation(t *testing.T) {
	const template = "{{ $json.list.map(x => ({ v: x * $json.by })).filter(o => o.v > 2).length + `${$json.by}` }}"
	t.Run("group", func(t *testing.T) {
		for by := range 8 {
			t.Run(fmt.Sprint(by), func(t *testing.T) {
				t.Parallel()
				want := 0
				for x := 1; x <= 4; x++ {
					if x*by > 2 {
						want++
					}
				}
				for range 200 {
					got, err := Evaluate(template, Context{JSON: map[string]any{"by": float64(by), "list": []any{1.0, 2.0, 3.0, 4.0}}})
					if err != nil || got != fmt.Sprintf("%d%d", want, by) {
						t.Fatalf("by %d = %v, %v, want %d%d", by, got, err, want, by)
					}
				}
			})
		}
	})
}
