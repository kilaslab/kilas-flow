package property_test

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/property"
)

func TestValidateOperations(t *testing.T) {
	cases := []struct {
		name    string
		kind    property.Kind
		options *property.TypeOptions
		wantErr string
	}{
		{name: "no options", kind: property.KindConditions},
		{name: "no list", kind: property.KindConditions, options: &property.TypeOptions{Rows: 2}},
		{name: "a conditions field's list", kind: property.KindConditions, options: &property.TypeOptions{Operations: []string{"equals", "like"}}},
		{name: "another kind", kind: property.KindString, options: &property.TypeOptions{Operations: []string{"equals"}}, wantErr: "only a conditions field"},
		{name: "declared empty", kind: property.KindConditions, options: &property.TypeOptions{Operations: []string{}}, wantErr: "at least one"},
		{name: "blank name", kind: property.KindConditions, options: &property.TypeOptions{Operations: []string{"equals", " "}}, wantErr: "empty name"},
		{name: "twice", kind: property.KindConditions, options: &property.TypeOptions{Operations: []string{"gt", "equals", "gt"}}, wantErr: `"gt" twice`},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			err := property.ValidateOperations(test.kind, test.options)
			if test.wantErr == "" {
				if err != nil {
					t.Fatalf("ValidateOperations() error = %v, want none", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("ValidateOperations() error = %v, want one containing %q", err, test.wantErr)
			}
		})
	}
}

func TestOnlyNamesAndValuesMayRepeatAName(t *testing.T) {
	repeats := &property.TypeOptions{RepeatedNames: true}
	if err := property.ValidateRepeatedNames(property.KindKeyValue, repeats); err != nil {
		t.Errorf("a keyValue field is refused: %v", err)
	}
	if err := property.ValidateRepeatedNames(property.KindString, repeats); err == nil {
		t.Error("a string field may hold a name several times")
	}
}

func TestOnlyPlainTextHoldsTheNamesOfFields(t *testing.T) {
	for _, options := range []*property.TypeOptions{nil, {}, {FieldNames: property.FieldNamesOne}, {FieldNames: property.FieldNamesList}} {
		if err := property.ValidateFieldNames(property.KindString, options); err != nil {
			t.Errorf("a string field with %+v is refused: %v", options, err)
		}
	}
	if err := property.ValidateFieldNames(property.KindNumber, &property.TypeOptions{FieldNames: property.FieldNamesOne}); err == nil {
		t.Error("a number field may hold the names of fields")
	}
	if err := property.ValidateFieldNames(property.KindString, &property.TypeOptions{FieldNames: property.FieldNamesOne, Editor: property.EditorColor}); err == nil {
		t.Error("a colour field may hold the names of fields")
	}
	if err := property.ValidateFieldNames(property.KindString, &property.TypeOptions{FieldNames: "many"}); err == nil {
		t.Error("an unknown fieldNames is taken")
	}
}
