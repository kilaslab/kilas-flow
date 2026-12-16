package expression_test

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

func TestFillSlotsFillsOnlyTheTemplatesOwnText(t *testing.T) {
	t.Parallel()

	ctx := expression.Context{JSON: map[string]any{"data": "{slot} from data", "n": float64(2)}}
	slots := map[string]string{"{slot}": "VALUE {slot} {other}", "{other}": "O"}

	got, err := expression.FillSlots("a {slot} b {{ $json.data }} c {other} {{ $json.n + 1 }}", true, slots, ctx)
	if err != nil {
		t.Fatalf("FillSlots() error = %v", err)
	}
	if want := "a VALUE {slot} {other} b {slot} from data c O 3"; got != want {
		t.Errorf("FillSlots() = %q, want %q", got, want)
	}

	// A fixed template is all literal: its braces are never evaluated.
	got, err = expression.FillSlots("{{ $json.data }} {slot}", false, slots, ctx)
	if err != nil {
		t.Fatalf("FillSlots() error = %v", err)
	}
	if want := "{{ $json.data }} VALUE {slot} {other}"; got != want {
		t.Errorf("FillSlots(fixed) = %q, want %q", got, want)
	}

	if _, err := expression.FillSlots("{{ $json.data ", true, slots, ctx); err == nil {
		t.Error("FillSlots() with an unclosed expression = nil error, want the delimiter named")
	}
}

func TestLiteralSlotsReadsOnlyTheTemplatesOwnText(t *testing.T) {
	t.Parallel()

	found, err := expression.LiteralSlots("{{ '{context}' }} and {input}", true, "{context}", "{input}")
	if err != nil {
		t.Fatalf("LiteralSlots() error = %v", err)
	}
	if found["{context}"] || !found["{input}"] {
		t.Errorf("LiteralSlots() = %v, want only the literal {input}", found)
	}
	found, err = expression.LiteralSlots("{{ '{context}' }}", false, "{context}")
	if err != nil || !found["{context}"] {
		t.Errorf("LiteralSlots(fixed) = %v, %v, want the fixed text read whole", found, err)
	}
}

func TestRewriteLiteralsKeepsEachExpressionByteForByte(t *testing.T) {
	t.Parallel()

	template := "x {q} {{  $json['{q}']  }} y {q}{{$json.a}}"
	got, err := expression.RewriteLiterals(template, func(literal string) string {
		return "<" + literal + ">"
	})
	if err != nil {
		t.Fatalf("RewriteLiterals() error = %v", err)
	}
	if want := "<x {q} >{{  $json['{q}']  }}< y {q}>{{$json.a}}"; got != want {
		t.Errorf("RewriteLiterals() = %q, want %q", got, want)
	}
}
