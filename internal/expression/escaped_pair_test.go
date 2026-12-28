package expression_test

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

// JavaScript writes a character past U+FFFF as two \u escapes.
func TestAnEscapedPairIsOneCharacter(t *testing.T) {
	t.Parallel()

	for template, want := range map[string]string{
		`{{ "\ud83d\ude00" }}`:       "😀",
		"{{ `a\\ud83d\\ude00b` }}":   "a😀b",
		`{{ "\u00e9\u0041" }}`:       "éA",
		`{{ "\ud83d" }}`:             "\uFFFD",
		`{{ "\ud83d\u0041" }}`:       "\uFFFDA",
		`{{ "\ud83dx" }}`:            "\uFFFDx",
		`{{ "\ude00\ud83d\ude00" }}`: "\uFFFD😀",
	} {
		got, err := expression.Evaluate(template, testContext())
		if err != nil || got != want {
			t.Errorf("Evaluate(%s) = %q, %v, want %q", template, got, err, want)
		}
	}
}
