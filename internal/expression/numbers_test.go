package expression_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/jsrun"
)

// numberTexts are texts JavaScript and Go read differently, and their
// neighbours.
var numberTexts = []string{
	"12px", "12.5px", "12", "-12", "+12", "- 12", "--1", "0", "-0", "007", "1.5.5", "1,5", "1 000", "1_000", "0x_10",
	"", " ", "  42  ", "\t\n42", "\u200b42",
	"5.", ".5", "-.5", "+.5e1", ".", "-", "+", "-.", "e3", ".e3", "1e", "1e+", "1e-", "1e3", "1E3", "1e+3", "1e-3", "1e3.5", "1e3px", "5.e2",
	"1e308", "1e309", "-1e309", "1e400", "1e-400", "0.1", "0.30000000000000004",
	"Infinity", "-Infinity", "+Infinity", "Infinityx", "infinity", "INFINITY", "Inf", "inf", "-inf", "NaN", "nan",
	"0x10", "0X1f", "-0x10", "+0x10", "0x", "0xg", "0x1p4", "0x1.8", " 0x10 ", "0b101", "0b102", "0B1", "0o17", "0o18", "0O7", "0b", "010",
	"0xFFFFFFFF",
	"abc", "zz", "1z", "ff", "null", "undefined", "true", "Rp 12.000", "12.000,50", "12%", "$12", "2026-12-24", "１２", "١٢",
}

// A number is read out of text as the Code node reads it, which is as n8n
// does. `parseFloat('12px')` was NaN.
func TestNumbersAreReadFromTextAsInJavaScript(t *testing.T) {
	t.Parallel()

	var sources []string
	for _, text := range numberTexts {
		literal, err := json.Marshal(text)
		if err != nil {
			t.Fatalf("Marshal() error = %v", err)
		}
		quotedText := string(literal)
		sources = append(sources, "parseFloat("+quotedText+")", "Number("+quotedText+")", "parseInt("+quotedText+")",
			"Number.parseFloat("+quotedText+")", "isNaN("+quotedText+")", "+"+quotedText, quotedText+" * 1", quotedText+" == 16")
		for _, radix := range []string{"0", "2", "8", "10", "16", "36", "1", "37", "-2", "'16'", "16.9", "null", "undefined", "4294967312", "Infinity"} {
			sources = append(sources, "parseInt("+quotedText+", "+strings.ReplaceAll(radix, "Infinity", "1 / 0")+")")
		}
	}
	for _, value := range []string{"12.9", "0.0000005", "1e21", "-1.5", "null", "undefined", "true", "false", "[]", "[5]", "['7px']", "[1, 2]", "[null]", "[[8]]", "{}"} {
		sources = append(sources, "parseFloat("+value+")", "parseInt("+value+")", "Number("+value+")")
	}
	for _, value := range []string{"1 / 0", "5", "5.5", "'5'"} {
		sources = append(sources, "Number.isInteger("+value+")", "Number.isFinite("+value+")")
	}

	sources = append(sources, `1 / parseFloat("-0")`, `1 / Number("-0")`)
	sources = append(sources, "Math.pow(8, 1 / 3)", "Math.floor(Math.pow(8, 1 / 3))", "Math.pow(9, 1.5)", "Math.pow(1.0075, 360)", "Math.pow(1, 1 / 0)", "Math.pow(-8, 1 / 3)", "Math.pow('2', null)",
		"Math.log10(1e15)", "Math.log10(1000)", "Math.log10(0)")

	// Written as text on both sides, because an item has no NaN.
	for index, source := range sources {
		sources[index] = "String(" + source + ")"
	}
	result, err := jsrun.NewRunner(jsrun.Options{}).Run(context.Background(),
		jsrun.Task{Source: "return [{ json: { values: [" + strings.Join(sources, ",\n") + "] } }]"})
	if err != nil {
		t.Fatalf("the Code node: %v", err)
	}
	wanted, _ := result.Items[0].JSON["values"].([]any)
	if len(wanted) != len(sources) {
		t.Fatalf("the Code node answered %d of %d", len(wanted), len(sources))
	}
	for index, source := range sources {
		if got, err := expression.Evaluate("{{ "+source+" }}", parityContext()); err != nil || got != wanted[index] {
			t.Errorf("%s = %v (%v), JavaScript has %v", source, got, err, wanted[index])
		}
	}
}

// Where goja, the Code node's engine, is not exact itself: the answers are V8's.
func TestNumbersAreReadFromTextAsV8Does(t *testing.T) {
	t.Parallel()

	for source, want := range map[string]string{
		`isNaN("\u00a042\u00a0")`: "false", `Number("42\u3000")`: "42", `isNaN("\ufeff42")`: "false", `parseFloat("\ufeff42")`: "42",
		`Number("\u008542")`: "NaN", `1 / parseInt("-0")`: "-Infinity",
		`parseInt("9007199254740993")`:                    "9007199254740992",
		`parseInt("123456789012345678901234567890")`:      "1.2345678901234568e+29",
		`Number("0xFFFFFFFFFFFFFFFFFFFF")`:                "1.2089258196146292e+24",
		`Number("0x20000000000001")`:                      "9007199254740992",
		`Number("0x20000000000003")`:                      "9007199254740996",
		`parseInt("11111111111111111111111111111111", 2)`: "4294967295",
	} {
		if got, err := expression.Evaluate("{{ String("+source+") }}", parityContext()); err != nil || got != want {
			t.Errorf("%s = %v (%v), JavaScript has %s", source, got, err, want)
		}
	}
}

// Digits come from whoever sent the item, and there may be a megabyte of them.
func TestARowOfDigitsWithoutEndIsInfinity(t *testing.T) {
	t.Parallel()

	context := parityContext()
	context.JSON = map[string]any{"ones": strings.Repeat("1", 1<<20), "zeros": strings.Repeat("0", 1<<20) + "7"}
	for source, want := range map[string]string{
		"parseInt($json.ones, 2)": "Infinity", "parseInt($json.ones, 36)": "Infinity", "parseInt($json.ones)": "Infinity",
		"parseInt($json.zeros, 8)": "7", "parseFloat($json.ones)": "Infinity",
	} {
		if got, err := expression.Evaluate("{{ String("+source+") }}", context); err != nil || got != want {
			t.Errorf("%s = %v, %v, want %v", source, got, err, want)
		}
	}
}

func TestIsNumericReadsNumbersAsJavaScriptDoes(t *testing.T) {
	t.Parallel()

	for text, want := range map[string]bool{"12": true, " 1.5 ": true, "0x10": true, "1e3": true, "12px": false, "inf": false, "nan": false, "": false, " ": false} {
		if got, err := expression.Evaluate("{{ $json.text.isNumeric() }}", expression.Context{JSON: map[string]any{"text": text}}); err != nil || got != want {
			t.Errorf("%q.isNumeric() = %v, %v, want %v", text, got, err, want)
		}
	}
}
