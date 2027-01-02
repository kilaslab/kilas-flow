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
// the node evaluates them and go back as they were. What it reads in another
// way is reported.
func TestDocumentLoaderImportsItsTextAndMetadata(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		version    float64
		parameters string
		want       map[string]any
		// reported is the field of the one entry the report has, and how bad.
		reported string
		severity n8n.IssueSeverity
	}{
		"expression and metadata": {1, `{"jsonMode":"expressionData","jsonData":"={{ $json.body.text }}","options":{"metadata":{"metadataValues":[{"name":"source","value":"={{ $json.url }}"},{"name":"=kind","value":"page"}]}}}`,
			map[string]any{
				"text": expressionMarker("{{ $json.body.text }}"),
				"metadata": map[string]any{"values": []any{
					map[string]any{"name": "source", "value": expressionMarker("{{ $json.url }}")},
					map[string]any{"name": "kind", "value": "page"},
				}},
				"options": map[string]any{},
			}, "", ""},
		"version 1.1 with text around": {1.1, `{"jsonMode":"expressionData","jsonData":"=Title: {{ $('Page').item.json.title }}\n{{ $json.text }}","textSplittingMode":"custom","options":{}}`,
			map[string]any{"text": expressionMarker("Title: {{ $('Page').item.json.title }}\n{{ $json.text }}"), "textSplittingMode": "custom", "options": map[string]any{}}, "", ""},
		"written text": {1, `{"jsonMode":"expressionData","jsonData":"Opening hours","options":{}}`,
			map[string]any{"text": "Opening hours", "options": map[string]any{}}, "", ""},
		"metadata of the whole item": {1, `{"options":{"metadata":{"metadataValues":[{"name":"source","value":"={{ $json.url }}"}]}}}`,
			map[string]any{
				"text":     expressionMarker("{{ $json }}"),
				"metadata": map[string]any{"values": []any{map[string]any{"name": "source", "value": expressionMarker("{{ $json.url }}")}}},
				"options":  map[string]any{},
			}, "jsonMode", n8n.SeverityLossy},
		"the item as an expression": {1, `{"jsonMode":"expressionData","jsonData":"={{ $json }}","options":{}}`,
			map[string]any{"text": expressionMarker("{{ $json }}"), "jsonMode": "expressionData", "options": map[string]any{}}, "", ""},
		// n8n reads the item in the first of these and its files in the second,
		// and not the expression left over from another setting.
		"whole item": {1, `{"jsonMode":"allInputData","jsonData":"={{ $json.old }}","options":{}}`,
			map[string]any{"text": expressionMarker("{{ $json }}"), "jsonMode": "allInputData", "jsonData": expressionMarker("{{ $json.old }}"), "options": map[string]any{}},
			"jsonMode", n8n.SeverityLossy},
		"files": {1.1, `{"dataType":"binary","jsonMode":"expressionData","jsonData":"={{ $json.old }}","options":{}}`,
			map[string]any{"source": "files", "jsonMode": "expressionData", "jsonData": expressionMarker("{{ $json.old }}"), "options": map[string]any{}},
			"dataType", n8n.SeverityLossy},
		"one file": {1, `{"dataType":"binary","binaryMode":"specificField","binaryDataKey":"=file{{ $itemIndex }}","loader":"pdfLoader","options":{}}`,
			map[string]any{"source": "files", "binaryMode": "specificField", "binaryDataKey": expressionMarker("file{{ $itemIndex }}"), "loader": "pdfLoader", "options": map[string]any{}},
			"dataType", n8n.SeverityLossy},
		"Word files": {1.1, `{"dataType":"binary","loader":"docxLoader","options":{}}`,
			map[string]any{"source": "files", "fileFormat": "docx", "options": map[string]any{}}, "", ""},
		"EPUB files": {1.1, `{"dataType":"binary","loader":"epubLoader","options":{}}`,
			map[string]any{"source": "files", "loader": "epubLoader", "options": map[string]any{}}, "loader", n8n.SeverityBlocking},
		"part of the text": {1, `{"jsonMode":"expressionData","jsonData":"={{ $json.body }}","options":{"pointers":"/title"}}`,
			map[string]any{"text": expressionMarker("{{ $json.body }}"), "options": map[string]any{"pointers": "/title"}}, "options.pointers", n8n.SeverityLossy},
		"no text given": {1, `{"jsonMode":"expressionData","options":{}}`,
			map[string]any{"jsonMode": "expressionData", "options": map[string]any{}}, "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fixture := legacyNodeFixture(loaderType, test.version, test.parameters)
			imported, own := importOne(t, loaderType, test.version, test.parameters)
			if !reflect.DeepEqual(imported.Parameters, test.want) {
				t.Errorf("parameters = %#v, want %#v", imported.Parameters, test.want)
			}
			if test.reported == "" {
				if len(own.Unsupported) > 0 {
					t.Errorf("issues = %+v, want none", own.Unsupported)
				}
			} else if len(own.Unsupported) != 1 || own.Unsupported[0].Field != test.reported || own.Unsupported[0].Severity != test.severity {
				t.Errorf("issues = %+v, want one %s one on %s", own.Unsupported, test.severity, test.reported)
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

// The format a file is read in here is the one of n8n's loaders that reads it.
func TestDocumentLoaderExportsItsFileFormat(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ format, before, want any }{
		{"docx", nil, "docxLoader"}, {"docx", "pdfLoader", "docxLoader"}, {"pdf", nil, "pdfLoader"},
		{"text", nil, "textLoader"}, {"text", "csvLoader", "csvLoader"}, {"auto", "docxLoader", nil}, {nil, "jsonLoader", "jsonLoader"},
	} {
		parameters := map[string]any{"source": "files"}
		if test.format != nil {
			parameters["fileFormat"] = test.format
		}
		if test.before != nil {
			parameters["loader"] = test.before
		}
		exported, lossy := exportOf(t, registry(t), workflow.Node{ID: "l", Name: "Loader", Type: nodes.DocumentLoaderNodeType, TypeVersion: workflow.V(1), Parameters: parameters})
		if _, left := exported.Parameters["fileFormat"]; exported.Parameters["loader"] != test.want || left || len(lossy) > 0 {
			t.Errorf("%v with %v: exported %v with %+v, want the loader %v", test.format, test.before, exported.Parameters, lossy, test.want)
		}
	}
}

// A Text written here goes out in the mode n8n reads it in, whatever the
// loader was imported with.
func TestDocumentLoaderExportsATextWrittenHere(t *testing.T) {
	t.Parallel()
	loader, _ := importOne(t, loaderType, 1.1, `{"dataType":"binary","jsonMode":"allInputData","jsonData":"","options":{"pointers":"/a"}}`)
	loader.Parameters["source"] = "text"
	loader.Parameters["text"] = expressionMarker("{{ $json.summary }}")
	loader.Parameters["metadata"] = map[string]any{"values": []any{map[string]any{"name": "lang", "value": "id"}}}
	exported, err := n8n.Export(workflow.Document{Name: "Loader", SchemaVersion: workflow.CurrentSchemaVersion, Nodes: []workflow.Node{loader}}, registry(t))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"jsonMode": "expressionData", "jsonData": "={{ $json.summary }}",
		"options": map[string]any{"pointers": "/a", "metadata": map[string]any{"metadataValues": []any{map[string]any{"name": "lang", "value": "id"}}}},
	}
	if got := exportedNode(t, exported.Document, "Legacy").Parameters; !reflect.DeepEqual(got, want) {
		t.Errorf("exported = %#v, want %#v", got, want)
	}
	if loader.Type != nodes.DocumentLoaderNodeType {
		t.Errorf("type = %q", loader.Type)
	}
}
