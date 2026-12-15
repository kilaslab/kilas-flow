package property_test

import (
	"encoding/json"
	"os"
	"testing"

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
