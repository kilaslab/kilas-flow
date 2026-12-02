package n8n_test

// Move Binary Data has tests of its own, beside the Spreadsheet File ones in
// spreadsheet_file_import_test.go that they follow: that file's tables hold
// Spreadsheet File's operations and formats, and this node's modes and options
// are a different set with different native targets.

import (
	"bytes"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// lossyFields are the fields an import reported as carried differently.
func lossyFields(result n8n.ImportResult, nodeName string) []string {
	fields := make([]string, 0)
	for _, issue := range result.Unsupported {
		if issue.NodeName == nodeName && issue.Severity == n8n.SeverityLossy {
			fields = append(fields, issue.Field)
		}
	}
	return fields
}

func TestMoveBinaryDataReadingMapsOntoExtractFromFile(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		parameters string
		file       string
		want       map[string]any
		wantLossy  []string
		wantJSON   map[string]any
	}{
		// A node saved with every default left out: the JSON object in the
		// data field's file becomes the item's whole data. The byte order
		// mark the legacy node stripped by default is skipped.
		"every default left out": {
			parameters: `{}`,
			file:       "\ufeff" + `{"name":"Ada","tags":["a"]}`,
			want:       map[string]any{"operation": "json", "binaryPropertyName": "data", "replaceJson": true},
			// The file stays on the item, and only an object can be an item.
			wantLossy: []string{"options.keepSource", "setAllData"},
			wantJSON:  map[string]any{"name": "Ada", "tags": []any{"a"}},
		},
		"all data from a named field, the file kept": {
			parameters: `{"mode":"binaryToJson","setAllData":true,"sourceKey":"upload","options":{"keepSource":true,"stripBOM":false}}`,
			file:       `{"name":"Ada"}`,
			want:       map[string]any{"operation": "json", "binaryPropertyName": "upload", "replaceJson": true},
			wantLossy:  []string{"setAllData"},
			wantJSON:   map[string]any{"name": "Ada"},
		},
		"the text of a file into the default field": {
			parameters: `{"setAllData":false,"options":{"keepSource":true,"stripBOM":false}}`,
			file:       "plain words",
			want:       map[string]any{"operation": "text", "binaryPropertyName": "data", "destinationKey": "data"},
			wantLossy:  []string{},
			wantJSON:   map[string]any{"kept": true, "data": "plain words"},
		},
		"a JSON file parsed into a named field": {
			parameters: `{"mode":"binaryToJson","setAllData":false,"sourceKey":"upload","destinationKey":"body","options":{"jsonParse":true,"encoding":"utf8"}}`,
			file:       `{"name":"Ada"}`,
			want:       map[string]any{"operation": "json", "binaryPropertyName": "upload", "destinationKey": "body"},
			// The file stays on the item, and a byte order mark is not dropped.
			wantLossy: []string{"options.keepSource", "options.stripBOM"},
			wantJSON:  map[string]any{"kept": true, "body": map[string]any{"name": "Ada"}},
		},
	} {
		imported, result := importNode(t, "n8n-nodes-base.moveBinaryData", 1.1, test.parameters)
		if imported.Type != n8n.ExtractFromFileNodeType {
			t.Fatalf("%s: imported as %q, want %q", name, imported.Type, n8n.ExtractFromFileNodeType)
		}
		if blocking := blockingFor(result, "Legacy"); len(blocking) != 0 {
			t.Fatalf("%s: blocking issues %#v, want none", name, blocking)
		}
		if !reflect.DeepEqual(imported.Parameters, test.want) {
			t.Errorf("%s: parameters = %#v, want %#v", name, imported.Parameters, test.want)
		}
		if got := lossyFields(result, "Legacy"); !reflect.DeepEqual(got, test.wantLossy) {
			t.Errorf("%s: lossy notes on %v, want %v", name, got, test.wantLossy)
		}
		compileImported(t, result.Document, registry(t))

		store := binaryStoreForImport(t)
		property := test.want["binaryPropertyName"].(string)
		reference, err := store.Put("in.txt", "text/plain", bytes.NewReader([]byte(test.file)))
		if err != nil {
			t.Fatalf("Put() error = %v", err)
		}
		output := executeImportedWithBinaries(t, imported, nodes.ExtractFromFileExecutorID,
			workflow.NodeInput{"main": {{JSON: map[string]any{"kept": true}, Binary: map[string]workflow.BinaryRef{property: reference}}}}, store)
		if item := output[0][0]; !reflect.DeepEqual(item.JSON, test.wantJSON) || item.Binary[property].ID != reference.ID {
			t.Errorf("%s: output = %#v with files %#v, want %#v and the file still on the item", name, item.JSON, item.Binary, test.wantJSON)
		}
	}
}

func TestMoveBinaryDataWritingMapsOntoConvertToFile(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		parameters string
		want       map[string]any
		wantLossy  []string
		wantFile   string
		wantMedia  string
		wantName   string
	}{
		"the whole item, every default left out": {
			parameters: `{"mode":"jsonToBinary"}`,
			want:       map[string]any{"operation": "toJson", "mode": "each", "binaryPropertyName": "data"},
			// The JSON stays on the item where the legacy node emptied it.
			wantLossy: []string{"options.keepSource"},
			wantFile:  `{"encoded":"aGVsbG8=","note":"hello"}`, wantMedia: "application/json", wantName: "file.json",
		},
		"the whole item, kept and named": {
			parameters: `{"mode":"jsonToBinary","convertAllData":true,"destinationKey":"doc","options":{"keepSource":true,"fileName":"item.json","mimeType":"application/json"}}`,
			want:       map[string]any{"operation": "toJson", "mode": "each", "binaryPropertyName": "doc", "options": map[string]any{"fileName": "item.json"}},
			wantLossy:  []string{},
			wantFile:   `{"encoded":"aGVsbG8=","note":"hello"}`, wantMedia: "application/json", wantName: "item.json",
		},
		"one text field": {
			parameters: `{"mode":"jsonToBinary","convertAllData":false,"sourceKey":"note","options":{"useRawData":true,"keepSource":true,"mimeType":"text/plain","fileName":"note.txt"}}`,
			want:       map[string]any{"operation": "toText", "sourceProperty": "note", "binaryPropertyName": "data", "options": map[string]any{"fileName": "note.txt"}},
			// A field that is not text fails instead of being written.
			wantLossy: []string{"sourceKey"},
			wantFile:  "hello", wantMedia: "text/plain", wantName: "note.txt",
		},
		"one text field, labelled and removed the legacy way": {
			parameters: `{"mode":"jsonToBinary","convertAllData":false,"sourceKey":"note","options":{"useRawData":true,"mimeType":"application/json"}}`,
			want:       map[string]any{"operation": "toText", "sourceProperty": "note", "binaryPropertyName": "data"},
			wantLossy:  []string{"options.mimeType", "sourceKey", "options.keepSource"},
			wantFile:   "hello", wantMedia: "text/plain", wantName: "file.txt",
		},
		"one base64 field": {
			parameters: `{"mode":"jsonToBinary","convertAllData":false,"sourceKey":"encoded","destinationKey":"file","options":{"dataIsBase64":true,"keepSource":true}}`,
			// The legacy default media type is written out, where the native
			// node would otherwise detect one.
			want:      map[string]any{"operation": "toBinary", "sourceProperty": "encoded", "binaryPropertyName": "file", "options": map[string]any{"mimeType": "application/json"}},
			wantLossy: []string{},
			wantFile:  "hello", wantMedia: "application/json", wantName: "file",
		},
	} {
		imported, result := importNode(t, "n8n-nodes-base.moveBinaryData", 1, test.parameters)
		if imported.Type != n8n.ConvertToFileNodeType {
			t.Fatalf("%s: imported as %q, want %q", name, imported.Type, n8n.ConvertToFileNodeType)
		}
		if blocking := blockingFor(result, "Legacy"); len(blocking) != 0 {
			t.Fatalf("%s: blocking issues %#v, want none", name, blocking)
		}
		if !reflect.DeepEqual(imported.Parameters, test.want) {
			t.Errorf("%s: parameters = %#v, want %#v", name, imported.Parameters, test.want)
		}
		if got := lossyFields(result, "Legacy"); !reflect.DeepEqual(got, test.wantLossy) {
			t.Errorf("%s: lossy notes on %v, want %v", name, got, test.wantLossy)
		}
		compileImported(t, result.Document, registry(t))

		store := binaryStoreForImport(t)
		output := executeImportedWithBinaries(t, imported, nodes.ConvertToFileExecutorID,
			workflow.NodeInput{"main": {{JSON: map[string]any{"note": "hello", "encoded": "aGVsbG8="}}}}, store)
		file := output[0][0].Binary[test.want["binaryPropertyName"].(string)]
		body, _, err := store.Get(file.ID)
		if err != nil {
			t.Fatalf("%s: Get() error = %v", name, err)
		}
		contents, _ := io.ReadAll(body)
		_ = body.Close()
		if string(contents) != test.wantFile || file.MediaType != test.wantMedia || file.FileName != test.wantName {
			t.Errorf("%s: wrote %q as %#v, want %q as %s named %s", name, contents, file, test.wantFile, test.wantMedia, test.wantName)
		}

		// It goes back out as the native node it became.
		if returned := exportedLegacyNode(t, result); returned.Type != "n8n-nodes-base.convertToFile" {
			t.Errorf("%s: exported as %s, want n8n-nodes-base.convertToFile", name, returned.Type)
		}
	}
}

func TestMoveBinaryDataRefusesWhatTheNativeNodesDoNot(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		parameters string
		needle     string
	}{
		// Without Use Raw Data the legacy node wrote a string inside quotes.
		"one field as JSON text":       {`{"mode":"jsonToBinary","convertAllData":false,"sourceKey":"note"}`, "inside quotes"},
		"keep as base64":               {`{"setAllData":false,"options":{"keepAsBase64":true}}`, "base64 string"},
		"another encoding, reading":    {`{"setAllData":false,"options":{"encoding":"latin1"}}`, "latin1"},
		"a nested destination":         {`{"setAllData":false,"destinationKey":"body.text"}`, "nested field body.text"},
		"a source named by expression": {`{"sourceKey":"={{ $json.field }}"}`, "sourceKey with an expression"},
		"a switch set by expression":   {`{"setAllData":"={{ $json.all }}"}`, "setAllData with an expression"},
		"another encoding, writing":    {`{"mode":"jsonToBinary","options":{"encoding":"utf16le"}}`, "utf16le"},
		"another type for the JSON":    {`{"mode":"jsonToBinary","options":{"mimeType":"text/csv"}}`, "text/csv"},
		"a mark on decoded base64":     {`{"mode":"jsonToBinary","convertAllData":false,"options":{"dataIsBase64":true,"addBOM":true}}`, "byte order mark"},
		"an option of the other mode":  {`{"mode":"jsonToBinary","options":{"jsonParse":true}}`, "option jsonParse"},
		"a mode it never had":          {`{"mode":"binaryToBinary"}`, "binaryToBinary"},
	} {
		imported, result := importNode(t, "n8n-nodes-base.moveBinaryData", 1, test.parameters)
		if imported.Type != n8n.UnsupportedNodeType {
			t.Errorf("%s: imported as %q, want the unsupported placeholder", name, imported.Type)
			continue
		}
		blocking := blockingFor(result, "Legacy")
		if len(blocking) != 1 || !strings.Contains(blocking[0].Reason, test.needle) {
			t.Errorf("%s: blocking = %#v, want a reason naming %q", name, blocking, test.needle)
		}
	}
}
