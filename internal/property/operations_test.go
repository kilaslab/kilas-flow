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
