package expression_test

import (
	"context"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

func TestReplacerReplacesAsJavaScript(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		pattern, with string
		ignoreCase    bool
		text, want    string
	}{
		{"k", "X", false, "kakak", "Xakak"},
		{"K", "X", true, "akak", "aXak"},
		{"^(k)o(?<rest>.*)", "$1-$<rest>$$", false, "kota", "k-ta$"},
		{"z", "X", false, "kota", "kota"},
		{"^", "a_", false, "kota", "a_kota"},
	} {
		replacer, err := expression.NewReplacer(context.Background(), test.pattern, test.with, test.ignoreCase)
		if err != nil {
			t.Fatalf("NewReplacer(%q) error = %v", test.pattern, err)
		}
		// Twice: one replacer is for all the names of a step.
		for range 2 {
			if got, err := replacer.Replace(test.text); err != nil || got != test.want {
				t.Errorf("%q with %q in %q = %q, %v, want %q", test.pattern, test.with, test.text, got, err, test.want)
			}
		}
	}
	for _, pattern := range []string{"(a", "a(?=b)", "(?<=a)b", "(a)\\1"} {
		if _, err := expression.NewReplacer(context.Background(), pattern, "", false); err == nil || !strings.Contains(err.Error(), pattern) {
			t.Errorf("NewReplacer(%q) error = %v, want it refused by name", pattern, err)
		}
	}
}

// The limits of an expression are for each text and not for all of them together.
func TestReplacerHasItsLimitsForEachText(t *testing.T) {
	t.Parallel()

	replacer, err := expression.NewReplacer(context.Background(), "(a|b)+c", "x", false)
	if err != nil {
		t.Fatal(err)
	}
	for range 300_000 {
		if _, err := replacer.Replace("a_long_enough_name_of_a_field"); err != nil {
			t.Fatal(err)
		}
	}
}
