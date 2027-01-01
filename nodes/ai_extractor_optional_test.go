package nodes_test

import (
	"reflect"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// A text that says nothing of an optional attribute is no reason to fail, and a
// row from before the choice existed is still required.
func TestInformationExtractorLetsAnOptionalAttributeBeMissing(t *testing.T) {
	t.Parallel()
	attributes := func(second map[string]any) map[string]any {
		return map[string]any{"text": "Budi", "attributes": map[string]any{"values": []any{map[string]any{"name": "name"}, second}}}
	}
	optional := attributes(map[string]any{"name": "email", "required": false})
	for answer, want := range map[string]map[string]any{
		`{"name":"Budi"}`:              {"name": "Budi"},
		`{"name":"Budi","email":null}`: {"name": "Budi", "email": nil},
	} {
		run := startChainRun(t, answer)
		output, err := runChainKind(t, nodes.InformationExtractorNodeType, optional, run.provider.URL, workflow.Item{JSON: map[string]any{}})
		if err != nil || !reflect.DeepEqual(output[0][0].JSON["output"], any(want)) {
			t.Errorf("%s: output = %#v, %v, want %#v", answer, output, err, want)
		}
		if _, err := runChainKind(t, nodes.InformationExtractorNodeType, attributes(map[string]any{"name": "email"}), run.provider.URL, workflow.Item{JSON: map[string]any{}}); err == nil {
			t.Errorf("%s passed although email is required", answer)
		}
	}
}
