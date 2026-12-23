package n8n_test

import (
	"reflect"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const loaderType = "@n8n/n8n-nodes-langchain.documentDefaultDataLoader"

// The text and the metadata n8n's loader computes for each item arrive where
// the node evaluates them, leave nothing to report, and go back as they were.
func TestDocumentLoaderImportsItsTextAndMetadata(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		version    float64
		parameters string
		want       map[string]any
	}{
		"expression and metadata": {1, `{"jsonMode":"expressionData","jsonData":"={{ $json.body.text }}","options":{"metadata":{"metadataValues":[{"name":"source","value":"={{ $json.url }}"},{"name":"=kind","value":"page"}]}}}`,
			map[string]any{
				"text": expressionMarker("{{ $json.body.text }}"),
				"metadata": map[string]any{"values": []any{
					map[string]any{"name": "source", "value": expressionMarker("{{ $json.url }}")},
					map[string]any{"name": "kind", "value": "page"},
				}},
				"options": map[string]any{},
			}},
		"version 1.1 with text around": {1.1, `{"jsonMode":"expressionData","jsonData":"=Title: {{ $('Page').item.json.title }}\n{{ $json.text }}","textSplittingMode":"custom","options":{}}`,
			map[string]any{"text": expressionMarker("Title: {{ $('Page').item.json.title }}\n{{ $json.text }}"), "textSplittingMode": "custom", "options": map[string]any{}}},
		"written text": {1, `{"jsonMode":"expressionData","jsonData":"Opening hours","options":{}}`,
			map[string]any{"text": "Opening hours", "options": map[string]any{}}},
		"metadata of the whole item": {1, `{"options":{"metadata":{"metadataValues":[{"name":"source","value":"={{ $json.url }}"}]}}}`,
			map[string]any{
				"metadata": map[string]any{"values": []any{map[string]any{"name": "source", "value": expressionMarker("{{ $json.url }}")}}},
				"options":  map[string]any{},
			}},
		// Nothing of these is an expression n8n reads, so they cross as before.
		"whole item": {1, `{"jsonMode":"allInputData","jsonData":"={{ $json.old }}","options":{}}`,
			map[string]any{"jsonMode": "allInputData", "jsonData": expressionMarker("{{ $json.old }}"), "options": map[string]any{}}},
		"files": {1.1, `{"dataType":"binary","jsonMode":"expressionData","jsonData":"={{ $json.old }}","options":{}}`,
			map[string]any{"dataType": "binary", "jsonMode": "expressionData", "jsonData": expressionMarker("{{ $json.old }}"), "options": map[string]any{}}},
		"no text given": {1, `{"jsonMode":"expressionData","options":{}}`,
			map[string]any{"jsonMode": "expressionData", "options": map[string]any{}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fixture := legacyNodeFixture(loaderType, test.version, test.parameters)
			imported, own := importOne(t, loaderType, test.version, test.parameters)
			if !reflect.DeepEqual(imported.Parameters, test.want) {
				t.Errorf("parameters = %#v, want %#v", imported.Parameters, test.want)
			}
			if len(own.Unsupported) > 0 {
				t.Errorf("issues = %+v, want none", own.Unsupported)
			}
			exported, err := n8n.Export(importFixture(t, fixture).Document, registry(t))
			if err != nil {
				t.Fatal(err)
			}
			want := decodedNode(t, fixture, "Legacy")
			if name == "expression and metadata" {
				// An `=` before plain text says that text.
				want["options"].(map[string]any)["metadata"].(map[string]any)["metadataValues"].([]any)[1].(map[string]any)["name"] = "kind"
			}
			if got := exportedNode(t, exported.Document, "Legacy").Parameters; !reflect.DeepEqual(got, want) {
				t.Errorf("exported = %#v, want %#v", got, want)
			}
		})
	}
}

// A Text written here goes out in the mode n8n reads it in, whatever the
// loader was imported with.
func TestDocumentLoaderExportsATextWrittenHere(t *testing.T) {
	t.Parallel()
	loader, _ := importOne(t, loaderType, 1.1, `{"dataType":"binary","jsonMode":"allInputData","jsonData":"","options":{"pointers":"/a"}}`)
	loader.Parameters["text"] = expressionMarker("{{ $json.summary }}")
	loader.Parameters["metadata"] = map[string]any{"values": []any{map[string]any{"name": "lang", "value": "id"}}}
	exported, err := n8n.Export(workflow.Document{Name: "Loader", SchemaVersion: workflow.CurrentSchemaVersion, Nodes: []workflow.Node{loader}}, registry(t))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"dataType": "json", "jsonMode": "expressionData", "jsonData": "={{ $json.summary }}",
		"options": map[string]any{"pointers": "/a", "metadata": map[string]any{"metadataValues": []any{map[string]any{"name": "lang", "value": "id"}}}},
	}
	if got := exportedNode(t, exported.Document, "Legacy").Parameters; !reflect.DeepEqual(got, want) {
		t.Errorf("exported = %#v, want %#v", got, want)
	}
	if loader.Type != nodes.DocumentLoaderNodeType {
		t.Errorf("type = %q", loader.Type)
	}
}
