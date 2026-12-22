package expression

import (
	"reflect"
	"testing"
)

// TestAnAbsentMemberOfAHandBuiltObjectIsLeftOut holds an object an expression
// builds to what JSON.stringify makes of it, at any depth: a member that is
// undefined is not there, a null the author wrote is, and a list keeps its
// slots.
func TestAnAbsentMemberOfAHandBuiltObjectIsLeftOut(t *testing.T) {
	ctx := Context{JSON: map[string]any{"name": "Ada", "empty": nil}}
	for template, want := range map[string]any{
		"{{ { name: $json.name, reason: $json.missing } }}":                      map[string]any{"name": "Ada"},
		"{{ { cleared: null, copied: $json.empty } }}":                           map[string]any{"cleared": nil, "copied": nil},
		"{{ { rows: [{ a: 1, b: undefined }], list: [undefined, 1] } }}":         map[string]any{"rows": []any{map[string]any{"a": float64(1)}}, "list": []any{nil, float64(1)}},
		"{{ ['x'].map(k => ({ key: k, note: k == 'y' ? 'yes' : undefined })) }}": []any{map[string]any{"key": "x"}},
	} {
		got, err := Evaluate(template, ctx)
		if err != nil {
			t.Fatalf("Evaluate(%s) error = %v", template, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("Evaluate(%s) = %#v, want %#v", template, got, want)
		}
	}
}
