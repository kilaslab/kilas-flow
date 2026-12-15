package node

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

// requiredNodeCase is one row of the shared fixture's `nodes`.
type requiredNodeCase struct {
	Name        string               `json:"name"`
	Properties  []PropertyDefinition `json:"properties"`
	Parameters  map[string]any       `json:"parameters"`
	TypeVersion string               `json:"typeVersion,omitempty"`
	Missing     []string             `json:"missing"`
}

// TestMissingRequiredParametersMatchesTheSharedFixture pins what the compiler
// asks of a whole node to the cases the editor's live check reads, so the
// canvas badge and a refused run name the same fields.
//
// It sits inside the package because the composition it pins is the one Lookup
// hands the compiler, which is not exported.
func TestMissingRequiredParametersMatchesTheSharedFixture(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile("../property/testdata/required.json")
	if err != nil {
		t.Fatalf("reading the shared fixture: %v", err)
	}
	var fixture struct {
		Nodes []requiredNodeCase `json:"nodes"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("parsing the shared fixture: %v", err)
	}
	if len(fixture.Nodes) == 0 {
		t.Fatal("the shared fixture has no node cases")
	}
	for _, testCase := range fixture.Nodes {
		t.Run(testCase.Name, func(t *testing.T) {
			got := missingRequiredParameters(testCase.Properties, testCase.Parameters, testCase.TypeVersion)
			if !slices.Equal(got, testCase.Missing) && !(len(got) == 0 && len(testCase.Missing) == 0) {
				t.Errorf("missing = %q, want %q", got, testCase.Missing)
			}
		})
	}
}
