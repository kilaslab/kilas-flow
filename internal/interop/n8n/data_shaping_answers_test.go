package n8n_test

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// shapingCase is a step of n8n's that shapes items, with the items n8n 2.50
// gave for it, or that it stopped with an error.
type shapingCase struct {
	Type       string           `json:"type"`
	Version    float64          `json:"version"`
	Inputs     []string         `json:"inputs"`
	Parameters json.RawMessage  `json:"parameters"`
	Want       []map[string]any `json:"want"`
	Error      bool             `json:"error"`
	// Differs says why the step gives something else here, which the report of
	// its import says too where the reader has to act on it.
	Differs string `json:"differs"`
}

// The answers were taken from n8n itself, one for each setting of the nodes that
// sort, split, gather, count, join and read: an imported step gives the same.
func TestDataShapingStepsAnswerAsN8nDoes(t *testing.T) {
	t.Parallel()
	contents, err := os.ReadFile("testdata/data_shaping_answers.json")
	if err != nil {
		t.Fatal(err)
	}
	var answers struct {
		Inputs map[string]json.RawMessage `json:"inputs"`
		Cases  []shapingCase              `json:"cases"`
	}
	if err := json.Unmarshal(contents, &answers); err != nil {
		t.Fatal(err)
	}
	for _, test := range answers.Cases {
		t.Run(test.Type, func(t *testing.T) { test.run(t, answers.Inputs) })
	}
}

func (test shapingCase) run(t *testing.T, given map[string]json.RawMessage) {
	inputs := make([]string, len(test.Inputs))
	for index, input := range test.Inputs {
		inputs[index] = string(given[input])
	}
	imported, own := importOne(t, "n8n-nodes-base."+test.Type, test.Version, string(test.Parameters))
	output, err := runImported(t, imported, inputs...)
	if test.Error {
		if test.Differs != "" {
			if err != nil || len(own.Unsupported) == 0 {
				t.Errorf("%v %s: error = %v with the report %v, want a step that runs and a line that says how", test.Version, test.Parameters, err, own.Unsupported)
			}
			return
		}
		if err == nil {
			t.Errorf("%v %s: gave %v, want it to stop as n8n's does", test.Version, test.Parameters, output[0])
		}
		return
	}
	if err != nil {
		t.Fatalf("%v %s: %v", test.Version, test.Parameters, err)
	}
	got, want := shapedJSON(t, output[0]), shapedJSON(t, test.Want)
	if same := reflect.DeepEqual(got, want); same == (test.Differs != "") {
		t.Errorf("%v %s:\n got %s\nwant %s\n(differs: %q)", test.Version, test.Parameters, asJSON(t, got), asJSON(t, want), test.Differs)
	}
	for _, issue := range own.Unsupported {
		// A date may have an offset, which the import cannot know.
		if test.Differs == "" && issue.Field != "options.timezone" {
			t.Errorf("%v %s: the report has a line on %s, and the step does the same", test.Version, test.Parameters, issue.Field)
		}
	}
}

// shapedJSON is items as JSON has them, so that 1 and 1.0 are the same.
func shapedJSON(t *testing.T, items any) []any {
	t.Helper()
	var decoded []any
	if err := json.Unmarshal([]byte(asJSON(t, items)), &decoded); err != nil {
		t.Fatal(err)
	}
	return decoded
}
