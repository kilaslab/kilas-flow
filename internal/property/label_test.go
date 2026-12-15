package property_test

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/property"
)

func expressionValue(template string) map[string]any {
	return map[string]any{"mode": "expression", "value": template}
}

// labelProperties is one of each shape a parameter path runs through.
func labelProperties() []property.PropertyDefinition {
	return []property.PropertyDefinition{
		{Key: "url", Label: "URL", Kind: property.KindString},
		{Key: "nameless", Kind: property.KindString},
		{
			Key: "assignments", Label: "Fields to Set", Kind: property.KindAssignmentCollection,
		},
		{
			Key: "options", Label: "Options", Kind: property.KindCollection,
			Fields: []property.PropertyDefinition{
				{Key: "timeout", Label: "Timeout", Kind: property.KindNumber},
				{
					Key: "retry", Label: "Retry", Kind: property.KindCollection,
					Fields: []property.PropertyDefinition{{Key: "wait", Label: "Wait Between Tries", Kind: property.KindNumber}},
				},
			},
		},
		{
			Key: "rows", Label: "Rows", Kind: property.KindCollection,
			TypeOptions: &property.TypeOptions{MultipleValues: true},
			Fields:      []property.PropertyDefinition{{Key: "column", Label: "Column", Kind: property.KindString}},
		},
		{
			Key: "formParts", Label: "Form parts", Kind: property.KindFixedCollection,
			TypeOptions: &property.TypeOptions{MultipleValues: true},
			Groups: []property.PropertyGroup{{Key: "parameters", Label: "Part", Fields: []property.PropertyDefinition{
				{Key: "name", Label: "Name", Kind: property.KindString},
				{Key: "value", Label: "Value", Kind: property.KindString},
				{Key: "contentType", Label: "Content Type", Kind: property.KindString},
			}}},
		},
		{
			Key: "sort", Label: "Sort", Kind: property.KindFixedCollection,
			Groups: []property.PropertyGroup{
				{Key: "property", Label: "Property", Fields: []property.PropertyDefinition{{Key: "field", Label: "Field", Kind: property.KindString}}},
				{Key: "expression", Label: "Expression", Fields: []property.PropertyDefinition{{Key: "formula", Label: "Formula", Kind: property.KindString}}},
			},
		},
		{Key: "headers", Label: "Headers", Kind: property.KindKeyValue},
		{Key: "columns", Label: "Columns", Kind: property.KindResourceMapper},
		{Key: "conditions", Label: "Conditions", Kind: property.KindConditions},
		{Key: "jsonBody", Label: "JSON Body", Kind: property.KindJSON},
		// Two properties under one key, as n8n declares them: the label
		// named is the one these parameters show.
		{
			Key: "target", Label: "Channel", Kind: property.KindString,
			VisibleWhen: []property.VisibilityCondition{{Key: "resource", Equals: "channel"}},
		},
		{
			Key: "target", Label: "User", Kind: property.KindString,
			VisibleWhen: []property.VisibilityCondition{{Key: "resource", Equals: "user"}},
		},
	}
}

func TestParameterLabelNamesEachStepTheWayTheEditorDoes(t *testing.T) {
	parameters := map[string]any{
		"resource": "user",
		"assignments": map[string]any{"assignments": []any{
			map[string]any{"id": "a", "name": "x", "type": "string", "value": expressionValue("{{ 1 }}")},
			map[string]any{"id": "b", "name": "", "type": "string", "value": expressionValue("{{ 2 }}")},
			map[string]any{"id": "c", "name": expressionValue("{{ $json.key }}"), "type": "string", "value": "v"},
			map[string]any{"id": "d", "name": "Grüße – \"quoted\"", "type": "string", "value": expressionValue("{{ 3 }}")},
		}},
		"rows": []any{map[string]any{"column": expressionValue("{{ 1 }}")}},
		"formParts": map[string]any{"parameters": []any{
			map[string]any{"name": "avatar", "value": expressionValue("{{ 1 }}"), "contentType": expressionValue("{{ 2 }}")},
			map[string]any{"name": "", "value": expressionValue("{{ 3 }}")},
		}},
		"sort": map[string]any{"expression": map[string]any{"formula": expressionValue("{{ 1 }}")}},
	}
	for _, row := range []struct {
		name string
		path []any
		want string
	}{
		{"a top-level field", []any{"url"}, "URL"},
		{"a field with no label is named by its key", []any{"nameless"}, "nameless"},
		{"an assignment is named by its row's name", []any{"assignments", "assignments", 0, "value"}, "Fields to Set → x"},
		{"an assignment with no name is named by its position", []any{"assignments", "assignments", 1, "value"}, "Fields to Set → row 2"},
		{"an assignment whose name is an expression is named by its position", []any{"assignments", "assignments", 2, "name"}, "Fields to Set → row 3"},
		{"a name with quotes and unicode is kept as written", []any{"assignments", "assignments", 3, "value"}, "Fields to Set → Grüße – \"quoted\""},
		{"an assignment past the end is named by its position", []any{"assignments", "assignments", 9, "value"}, "Fields to Set → row 10"},
		{"a collection's field", []any{"options", "timeout"}, "Options → Timeout"},
		{"a collection inside a collection", []any{"options", "retry", "wait"}, "Options → Retry → Wait Between Tries"},
		{"a field the collection does not declare stops at the collection", []any{"options", "undeclared"}, "Options"},
		{"a list collection's row and field", []any{"rows", 0, "column"}, "Rows → row 1 → Column"},
		{"a lone group is not named; the row is named by its name", []any{"formParts", "parameters", 0, "value"}, "Form parts → avatar"},
		{"a named row's other field is named after the row", []any{"formParts", "parameters", 0, "contentType"}, "Form parts → avatar → Content Type"},
		{"an unnamed row of a group", []any{"formParts", "parameters", 1, "value"}, "Form parts → row 2 → Value"},
		{"a group is named where there is a choice of groups", []any{"sort", "expression", "formula"}, "Sort → Expression → Formula"},
		{"a key/value row is named by its key", []any{"headers", "Authorization"}, "Headers → Authorization"},
		{"a mapped column", []any{"columns", "value", "email"}, "Columns → email"},
		{"a condition is named by its position", []any{"conditions", "conditions", 1, "leftValue"}, "Conditions → condition 2"},
		{"the inside of a JSON value is not named", []any{"jsonBody", "a", 0}, "JSON Body"},
		{"the shown one of two properties under one key", []any{"target"}, "User"},
		{"a key no property declares", []any{"undeclared"}, ""},
		{"no path", nil, ""},
		{"a path that does not start with a key", []any{0}, ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			if got := property.ParameterLabel(labelProperties(), parameters, "1", row.path); got != row.want {
				t.Errorf("ParameterLabel(%v) = %q, want %q", row.path, got, row.want)
			}
		})
	}
}

// With nothing deciding which of two same-key properties is shown, the first
// declared is named: a hidden field still has a name, and a value stored
// under it says the author filled it in.
func TestParameterLabelFallsBackToTheFirstPropertyWithTheKey(t *testing.T) {
	if got := property.ParameterLabel(labelProperties(), map[string]any{}, "1", []any{"target"}); got != "Channel" {
		t.Errorf("ParameterLabel(target) with no resource = %q, want Channel", got)
	}
}

// A group or a list can itself be one expression — an n8n import turns any
// `=…` value into a marker, whatever it stands in for — so a failing
// template's path can end at the group or the list. That place is named as
// far as it goes, and naming it must not index past the end of the path.
func TestParameterLabelNamesAnExpressionInPlaceOfAGroupOrAList(t *testing.T) {
	parameters := map[string]any{
		"assignments": map[string]any{"assignments": expressionValue("{{ $json.rows }}")},
		"formParts":   map[string]any{"parameters": expressionValue("{{ $json.parts }}")},
		"sort":        map[string]any{"expression": expressionValue("{{ $json.sort }}")},
		"rows":        expressionValue("{{ $json.rows }}"),
		"options":     map[string]any{"retry": expressionValue("{{ $json.retry }}")},
	}
	for _, row := range []struct {
		name string
		path []any
		want string
	}{
		{"an assignments list that is an expression", []any{"assignments", "assignments"}, "Fields to Set"},
		{"a lone group that is an expression", []any{"formParts", "parameters"}, "Form parts"},
		{"one of several groups that is an expression", []any{"sort", "expression"}, "Sort → Expression"},
		{"a list collection that is an expression", []any{"rows"}, "Rows"},
		{"a nested collection that is an expression", []any{"options", "retry"}, "Options → Retry"},
	} {
		t.Run(row.name, func(t *testing.T) {
			if got := property.ParameterLabel(labelProperties(), parameters, "1", row.path); got != row.want {
				t.Errorf("ParameterLabel(%v) = %q, want %q", row.path, got, row.want)
			}
		})
	}
}
