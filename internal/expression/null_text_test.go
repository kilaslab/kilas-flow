package expression_test

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

// A null in a text for people is nothing, as in n8n. In a text that is JSON it stays,
// or the JSON would be broken, but not between quotes.
func TestANullInATextIsNothingButInJSON(t *testing.T) {
	t.Parallel()
	ctx := expression.Context{JSON: map[string]any{"none": nil, "name": "Ada", "quote": `a"b`, "list": []any{nil, 1.0}}}
	for template, want := range map[string]any{
		"{{ $json.none }}":                 nil,
		" {{ $json.none }}":                " ",
		"Hello {{ $json.none }}!":          "Hello !",
		"Hello {{ $json.missing }}!":       "Hello !",
		"{{ $json.none }}{{ $json.name }}": "Ada",
		"{{ 'Hi ' + $json.none }}.":        "Hi null.",
		"{{ `Hi ${$json.none}` }}.":        "Hi null.",
		"{{ $json.list }}.":                ",1.",
		"[Order] for {{ $json.none }}":     "[Order] for ",
		"{{ $json.none }} [x]":             " [x]",
		"[{{ $json.none }}":                "[",
		`{"a": {{ $json.none }}}`:          `{"a": null}`,
		"\n [{{ $json.none }}, 2] \n":      "\n [null, 2] \n",
		`{"a": "{{ $json.none }}"}`:        `{"a": ""}`,
		`{"a": "x {{ $json.none }} y", "b": {{ $json.none }}, "c": "{{ $json.none }}"}`: `{"a": "x  y", "b": null, "c": ""}`,
		`{"a": "say \"{{ $json.none }}\"", "b": {{ $json.none }}}`:                      `{"a": "say \"\"", "b": null}`,
		`{"a\\": {{ $json.none }}}`:                                                     `{"a\\": null}`,
		`{"q": "{{ $json.quote }}", "a": {{ $json.none }}}`:                             `{"q": "a"b", "a": null}`,
		`{"a": {{ JSON.stringify($json.none) }}}`:                                       `{"a": null}`,
		`{"a": {{ $json.missing }}}`:                                                    `{"a": }`,
	} {
		got, err := expression.Evaluate(template, ctx)
		if err != nil || got != want {
			t.Errorf("%s = %#v, %v, want %#v", template, got, err, want)
		}
	}
	// The values that a node fills in don't make a text JSON.
	got, err := expression.FillSlots("{context} and {{ $json.none }}.", true, map[string]string{"{context}": "{x}"}, ctx)
	if err != nil || got != "{x} and ." {
		t.Errorf("with a slot: %q, %v", got, err)
	}
}

// Many nulls in a long text are found in one pass over it.
func BenchmarkNullsInJSON(b *testing.B) {
	template := "["
	for range 500 {
		template += `{"a": {{ $json.none }}, "b": "{{ $json.none }}"},`
	}
	template += "1]"
	ctx := expression.Context{JSON: map[string]any{"none": nil}}
	b.ReportAllocs()
	for range b.N {
		if _, err := expression.Evaluate(template, ctx); err != nil {
			b.Fatal(err)
		}
	}
}
