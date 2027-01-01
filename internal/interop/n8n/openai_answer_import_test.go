package n8n_test

import (
	"reflect"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The steps after an OpenAI node read its answer where n8n's node puts it.
func TestAnImportedOpenAIStepAnswersWhereN8NDoes(t *testing.T) {
	t.Parallel()
	const message = `"modelId":{"__rl":true,"mode":"list","value":"gpt-4o"},"messages":{"values":[{"content":"hi"}]}`
	for parameters, want := range map[string]string{`{` + message + `}`: "message", `{` + message + `,"simplify":false}`: "choices"} {
		imported, own := importOne(t, "@n8n/n8n-nodes-langchain.openAi", 1.8, parameters)
		if imported.Parameters["answerAs"] != want || len(own.Unsupported) != 0 {
			t.Errorf("%s: parameters = %#v, issues = %+v, want answers as %s", parameters, imported.Parameters, own.Unsupported, want)
		}
		exported, err := n8n.Export(workflow.Document{SchemaVersion: 1, Name: "x", Nodes: []workflow.Node{imported}}, registry(t))
		if err != nil {
			t.Fatal(err)
		}
		if simplify := exportedNode(t, exported.Document, imported.Name).Parameters["simplify"]; (simplify == false) != (want == "choices") || len(exported.Lossy) != 0 {
			t.Errorf("%s: simplify = %v in the export, which reports %+v", parameters, simplify, exported.Lossy)
		}
	}

	// n8n reads a picture's address unless the step says base64, and leaves that
	// default out of its file.
	analyze := `{"resource":"image","operation":"analyze","modelId":{"__rl":true,"mode":"list","value":"gpt-4o"},"text":"what?","imageUrls":"=https://a.example/1.png, {{ $json.url }}"}`
	imported, _ := importOne(t, "@n8n/n8n-nodes-langchain.openAi", 1.8, analyze)
	if want := any(expressionMarker("https://a.example/1.png, {{ $json.url }}")); !reflect.DeepEqual(imported.Parameters["imageUrls"], want) {
		t.Errorf("imageUrls = %#v, want %#v", imported.Parameters["imageUrls"], want)
	}
	exported, err := n8n.Export(workflow.Document{SchemaVersion: 1, Name: "x", Nodes: []workflow.Node{imported}}, registry(t))
	if err != nil {
		t.Fatal(err)
	}
	if back := exportedNode(t, exported.Document, imported.Name).Parameters; back["inputType"] != "url" || back["imageUrls"] != "=https://a.example/1.png, {{ $json.url }}" {
		t.Errorf("the export holds %#v", back)
	}
}

// n8n runs these steps, and here they refused the whole workflow: the editor
// leaves an empty message row behind, and n8n's default question and the first
// versions' model are not in its file.
func TestAnImportedOpenAIStepRunsWithWhatN8NLeavesOut(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		version    float64
		parameters string
		key        string
		want       any
	}{
		{1.8, `{"modelId":{"__rl":true,"mode":"list","value":"gpt-4o"},"messages":{"values":[{"content":""},{"content":"hi"},{"role":"system"}]}}`,
			"messages", map[string]any{"messageValues": []any{map[string]any{"content": "hi"}}}},
		{1.8, `{"resource":"image","operation":"analyze","modelId":{"__rl":true,"mode":"list","value":"gpt-4o"},"imageUrls":"https://a.example/1.png"}`,
			"text", "Describe what is in this image."},
		{1.3, `{"resource":"image","operation":"analyze","inputType":"base64"}`,
			"modelId", map[string]any{"__rl": true, "mode": "list", "value": "gpt-4o"}},
	} {
		imported, _ := importOne(t, "@n8n/n8n-nodes-langchain.openAi", test.version, test.parameters)
		if got := imported.Parameters[test.key]; !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s: %s = %#v, want %#v", test.parameters, test.key, got, test.want)
		}
	}
}
