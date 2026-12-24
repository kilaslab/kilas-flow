package n8n_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/expression"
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
		"message first":       {map[string]any{"errorMessage": "a", "errorObject": `{"message":"b"}`}, map[string]any{"errorMessage": "a"}, 0},
		"n8n's name and ours": {map[string]any{"errorObject": `{"message":"A","errorDescription":"B"}`}, map[string]any{"errorMessage": "A: B"}, 0},
		"a description alone": {map[string]any{"errorObject": `{"errorDescription":"B","code":7}`}, map[string]any{"errorMessage": "B"}, 0},
		"a plain template":    {map[string]any{"errorMessage": "no stock of {{ $json.sku }}"}, map[string]any{"errorMessage": "=no stock of {{ $json.sku }}"}, 0},
		"computed fields": {map[string]any{"errorObject": map[string]any{"message": map[string]any{"mode": "expression", "value": "{{ $json.m }}"}, "note": "say \"{{ $json.n }}\"", "code": 7.0, "list": []any{"a", nil}}},
			map[string]any{"errorType": "errorObject", "errorObject": `={"code":7,"list":["a",null],"message":{{ JSON.stringify(($json.m) ?? null) }},"note":{{ JSON.stringify("" + "say \"" + (($json.n) ?? "") + "\"") }}}`}, 0},
		"an empty object": {map[string]any{"errorObject": "{}"}, map[string]any{"errorType": "errorObject", "errorObject": "{}"}, 0},
		"not an object":   {map[string]any{"errorObject": "oops"}, map[string]any{}, 1},
		"nothing":         {map[string]any{}, map[string]any{}, 1},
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

// The computed error object is JSON whatever the fields it reads hold.
func TestAnExportedErrorObjectIsJSONOnceComputed(t *testing.T) {
	t.Parallel()
	node := workflow.Node{ID: "a", Name: "Stop", Type: "kilasflow.stopAndError", TypeVersion: workflow.V(1), Parameters: map[string]any{
		"errorObject": `{"message":{"mode":"expression","value":"{{ $json.m }}"},"missing":"{{ $json.none }}","note":"{{ $json.c }}{{ $json.c }} }} {{ $json.m }}","code":{"mode":"expression","value":"{{ $json.c }}"}}`,
	}}
	exported, _ := exportOf(t, registry(t), node)
	text, _ := exported.Parameters["errorObject"].(string)
	value, err := expression.Evaluate(strings.TrimPrefix(text, "="), expression.Context{JSON: map[string]any{"m": `say "no"`, "c": 7.0}})
	if err != nil {
		t.Fatalf("%s: %v", text, err)
	}
	var fields map[string]any
	if written, _ := value.(string); json.Unmarshal([]byte(written), &fields) != nil {
		t.Fatalf("%s is %#v, which is no JSON", text, value)
	}
	if want := map[string]any{"message": `say "no"`, "missing": nil, "code": 7.0, "note": `77 }} say "no"`}; !reflect.DeepEqual(fields, want) {
		t.Errorf("%s is %v, want %v", text, fields, want)
	}
}
