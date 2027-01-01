package property_test

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/property"
)

// The editor reads the same file.
func TestReadTextMatchesTheSharedFixture(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("testdata/texts.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct {
			Kind  property.Kind
			Text  string
			Reads any
		}
	}
	if err := json.Unmarshal(raw, &fixture); err != nil || len(fixture.Cases) == 0 {
		t.Fatal("no cases", err)
	}
	for _, test := range fixture.Cases {
		value, ok := property.ReadText(test.Kind, test.Text)
		if !ok {
			value = nil
		}
		if ok != (test.Reads != nil) || !reflect.DeepEqual(value, test.Reads) {
			t.Errorf("%s %q reads %#v, %v, want %#v", test.Kind, test.Text, value, ok, test.Reads)
		}
	}
}

func TestReadTextsReachesEveryDepth(t *testing.T) {
	t.Parallel()
	flag := func(key string) property.PropertyDefinition {
		return property.PropertyDefinition{Key: key, Kind: property.KindBoolean}
	}
	count := func(key string) property.PropertyDefinition {
		return property.PropertyDefinition{Key: key, Kind: property.KindNumber}
	}
	name := property.PropertyDefinition{Key: "name", Kind: property.KindString}
	shownFor := func(declared property.PropertyDefinition, mode string) property.PropertyDefinition {
		declared.VisibleWhen = []property.VisibilityCondition{{Key: "mode", Equals: mode}}
		return declared
	}
	properties := []property.PropertyDefinition{
		flag("all"), count("limit"), name,
		{Key: "options", Kind: property.KindCollection, Fields: []property.PropertyDefinition{flag("deep"), name,
			{Key: "rows", Kind: property.KindFixedCollection, Groups: []property.PropertyGroup{{Key: "row", Fields: []property.PropertyDefinition{count("size"), name}}}}}},
		{Key: "one", Kind: property.KindFixedCollection, Groups: []property.PropertyGroup{{Key: "values", Fields: []property.PropertyDefinition{flag("on")}}}},
		{Key: "many", Kind: property.KindNumber, TypeOptions: &property.TypeOptions{MultipleValues: true}},
		// One key, a number in one mode and a text in another.
		{Key: "value", Kind: property.KindNumber, VisibleWhen: []property.VisibilityCondition{{Key: "mode", Equals: "number"}}},
		shownFor(property.PropertyDefinition{Key: "value", Kind: property.KindString}, "text"),
	}
	expression := map[string]any{"mode": "expression", "value": "{{ $json.n }}"}
	stored := map[string]any{
		"all": "true", "limit": expression, "name": "true", "mode": "text", "value": "5", "unknown": "true",
		"options": map[string]any{"deep": "false", "name": "2", "rows": map[string]any{"row": []any{map[string]any{"size": "3", "name": "4"}, map[string]any{"size": 5.0}}}},
		"one":     map[string]any{"values": map[string]any{"on": "true"}}, "many": []any{"1", 2.0, "x"},
	}
	before, _ := json.Marshal(stored)
	got, changed := property.ReadTexts(properties, stored, "1")
	want := map[string]any{
		"all": true, "limit": map[string]any{"mode": "expression", "value": "{{ $json.n }}", "as": "number"}, "name": "true", "mode": "text", "value": "5", "unknown": "true",
		"options": map[string]any{"deep": false, "name": "2", "rows": map[string]any{"row": []any{map[string]any{"size": 3.0, "name": "4"}, map[string]any{"size": 5.0}}}},
		"one":     map[string]any{"values": map[string]any{"on": true}}, "many": []any{1.0, 2.0, "x"},
	}
	if !changed || !reflect.DeepEqual(got, want) {
		t.Errorf("read %v\nwant %v", got, want)
	}
	if after, _ := json.Marshal(stored); string(after) != string(before) {
		t.Errorf("the stored parameters were written to: %s", after)
	}
	stored["mode"] = "number"
	if got, _ := property.ReadTexts(properties, stored, "1"); got["value"] != 5.0 {
		t.Errorf("the number shown in its mode reads %#v", got["value"])
	}
	if _, changed := property.ReadTexts(properties, map[string]any{"all": true, "limit": 2.0, "name": "2", "options": map[string]any{"deep": nil}}, "1"); changed {
		t.Error("parameters without a text were copied")
	}

	unread := property.UnreadTexts(properties, map[string]any{
		"all": "yes", "limit": "", "many": []any{"1", "x"}, "options": map[string]any{"deep": "{{ $json.a }}", "name": "no"},
	}, "1")
	if want := []property.UnreadText{{Path: []any{"all"}, Kind: property.KindBoolean}, {Path: []any{"many", 1}, Kind: property.KindNumber}}; !reflect.DeepEqual(unread, want) {
		t.Errorf("unread = %v, want %v", unread, want)
	}
}
