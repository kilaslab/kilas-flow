package n8n_test

import (
	"reflect"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const stopAndErrorType = "n8n-nodes-base.stopAndError"

// n8n's errorType says whether the node throws a message or an object, and an
// export goes back in the same words.
func TestStopAndErrorCrossesBothWays(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		parameters string
		imported   map[string]any
		exported   map[string]any
	}{
		"message": {`{"errorMessage":"No stock"}`, map[string]any{"errorMessage": "No stock"}, map[string]any{"errorMessage": "No stock"}},
		"object": {`{"errorType":"errorObject","errorObject":"{\"message\":\"No stock\",\"code\":7}"}`,
			map[string]any{"errorObject": `{"message":"No stock","code":7}`},
			map[string]any{"errorType": "errorObject", "errorObject": `{"code":7,"message":"No stock"}`}},
		"computed object": {`{"errorType":"errorObject","errorObject":"={{ JSON.stringify($json) }}"}`,
			map[string]any{"errorObject": map[string]any{"mode": "expression", "value": "{{ JSON.stringify($json) }}"}},
			map[string]any{"errorType": "errorObject", "errorObject": "={{ JSON.stringify($json) }}"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, legacyNodeFixture(stopAndErrorType, 1, test.parameters))
			if issues := blockingFor(result, "Legacy"); len(issues) > 0 {
				t.Fatalf("issues = %+v, want none", issues)
			}
			if got := nodeByName(result.Document, "Legacy").Parameters; !reflect.DeepEqual(got, test.imported) {
				t.Errorf("imported %#v, want %#v", got, test.imported)
			}
			exported, err := n8n.Export(result.Document, registry(t))
			if err != nil {
				t.Fatal(err)
			}
			if got := exportedNode(t, exported.Document, "Legacy").Parameters; !reflect.DeepEqual(got, test.exported) {
				t.Errorf("exported %#v, want %#v", got, test.exported)
			}
		})
	}
}

// This server's own pair of a message and a description is one message in n8n,
// and a node with nothing to say is reported.
func TestStopAndErrorExportsWhatTheNodeShows(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		parameters map[string]any
		want       map[string]any
		lossy      int
	}{
		"message and description": {map[string]any{"errorObject": `{"errorMessage":{"mode":"expression","value":"{{ $json.m }}"},"errorDescription":"try again"}`},
			map[string]any{"errorMessage": "={{ $json.m }}: try again"}, 0},
		"message first": {map[string]any{"errorMessage": "a", "errorObject": `{"message":"b"}`}, map[string]any{"errorMessage": "a"}, 0},
		"nothing":       {map[string]any{}, map[string]any{}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			node := workflow.Node{ID: "a", Name: "Stop", Type: "kilasflow.stopAndError", TypeVersion: workflow.V(1), Parameters: test.parameters}
			result, err := n8n.Export(workflow.Document{SchemaVersion: 1, Name: "x", Nodes: []workflow.Node{node}}, registry(t))
			if err != nil {
				t.Fatal(err)
			}
			if got := exportedNode(t, result.Document, "Stop").Parameters; !reflect.DeepEqual(got, test.want) || len(result.Lossy) != test.lossy {
				t.Errorf("exported %#v with %+v, want %#v and %d notes", got, result.Lossy, test.want, test.lossy)
			}
		})
	}
}
