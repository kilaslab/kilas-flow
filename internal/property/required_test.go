package property_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"unicode"

	"github.com/kilaslab/kilas-flow/internal/property"
)

// requiredValueCase is one row of the shared fixture's `values`.
type requiredValueCase struct {
	Name     string                      `json:"name"`
	Property property.PropertyDefinition `json:"property"`
	Value    json.RawMessage             `json:"value"`
	Missing  bool                        `json:"missing"`
}

// TestRequiredValueMissingMatchesTheSharedFixture is half of the anti-drift
// mechanism for "missing": the editor's live check reads the same file.
func TestRequiredValueMissingMatchesTheSharedFixture(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile("testdata/required.json")
	if err != nil {
		t.Fatalf("reading the shared fixture: %v", err)
	}
	var fixture struct {
		Values []requiredValueCase `json:"values"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("parsing the shared fixture: %v", err)
	}
	if len(fixture.Values) == 0 {
		t.Fatal("the shared fixture has no value cases")
	}
	for _, testCase := range fixture.Values {
		t.Run(testCase.Name, func(t *testing.T) {
			// No `value` key is the parameter left out of the node.
			var value any
			if testCase.Value != nil {
				if err := json.Unmarshal(testCase.Value, &value); err != nil {
					t.Fatalf("parsing the value: %v", err)
				}
			}
			if got := property.RequiredValueMissing(testCase.Property, value); got != testCase.Missing {
				t.Errorf("RequiredValueMissing(%s, %#v) = %v, want %v", testCase.Property.Kind, value, got, testCase.Missing)
			}
		})
	}
}

// TestBlankCharactersMatchTheSharedFixture pins the characters blank text may
// consist of, code point by code point, to the fixture's list, which the
// editor's port is checked against the same way. Go's strings.TrimSpace and
// JavaScript's trim disagree on U+0085 and U+FEFF, so neither is used.
func TestBlankCharactersMatchTheSharedFixture(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile("testdata/required.json")
	if err != nil {
		t.Fatalf("reading the shared fixture: %v", err)
	}
	var fixture struct {
		BlankCharacters string `json:"blankCharacters"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("parsing the shared fixture: %v", err)
	}
	if fixture.BlankCharacters != property.BlankCharacters {
		t.Fatalf("property.BlankCharacters = %+q, the fixture lists %+q", property.BlankCharacters, fixture.BlankCharacters)
	}
	text := property.PropertyDefinition{Kind: property.KindString}
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if r >= 0xd800 && r <= 0xdfff {
			continue // surrogates are not characters
		}
		want := unicode.IsSpace(r) || r == '\ufeff'
		if got := property.RequiredValueMissing(text, string(r)); got != want {
			t.Errorf("RequiredValueMissing(%U) = %v, want %v", r, got, want)
		}
		if listed := strings.ContainsRune(fixture.BlankCharacters, r); listed != want {
			t.Errorf("fixture lists %U = %v, want %v", r, listed, want)
		}
	}
}

// TestRequiredValueMissingReadsListsOfAnyElementType covers what the shared
// fixture cannot: JSON decodes every list as []any, but a node built in Go
// carries []string or []map[string]any, and an empty one is as empty.
func TestRequiredValueMissingReadsListsOfAnyElementType(t *testing.T) {
	t.Parallel()

	options := property.PropertyDefinition{Kind: property.KindMultiOptions}
	rows := property.PropertyDefinition{Kind: property.KindFixedCollection, TypeOptions: &property.TypeOptions{MultipleValues: true}}
	cases := []struct {
		name     string
		declared property.PropertyDefinition
		value    any
		missing  bool
	}{
		{"empty []string", options, []string{}, true},
		{"nil []string", options, []string(nil), true},
		{"filled []string", options, []string{"a"}, false},
		{"empty []map[string]any", options, []map[string]any{}, true},
		{"filled []map[string]any", options, []map[string]any{{"a": 1}}, false},
		{"a group of empty []map[string]any", rows, map[string]any{"values": []map[string]any{}}, true},
		{"a group of filled []map[string]any", rows, map[string]any{"values": []map[string]any{{"a": 1}}}, false},
		{"a group of empty []string", rows, map[string]any{"values": []string{}}, true},
		{"a group of filled []string", rows, map[string]any{"values": []string{"a"}}, false},
		{"a group holding an object", rows, map[string]any{"values": map[string]any{}}, false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := property.RequiredValueMissing(testCase.declared, testCase.value); got != testCase.missing {
				t.Errorf("RequiredValueMissing(%#v) = %v, want %v", testCase.value, got, testCase.missing)
			}
		})
	}
}
