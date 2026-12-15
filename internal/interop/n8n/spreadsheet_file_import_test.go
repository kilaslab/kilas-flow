package n8n_test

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

func TestSpreadsheetFileWritingMapsOntoConvertToFile(t *testing.T) {
	t.Parallel()

	imported, result := importNode(t, "n8n-nodes-base.spreadsheetFile", 2,
		`{"operation":"toFile","fileFormat":"csv","binaryPropertyName":"sheet","options":{"fileName":"out.csv","headerRow":true,"compression":true}}`)
	if imported.Type != n8n.ConvertToFileNodeType {
		t.Fatalf("imported as %q, want %q", imported.Type, n8n.ConvertToFileNodeType)
	}
	if blocking := blockingFor(result, "Legacy"); len(blocking) != 0 {
		t.Fatalf("blocking issues %#v, want none", blocking)
	}
	wantOptions := map[string]any{"fileName": "out.csv", "headerRow": true}
	if imported.Parameters["operation"] != "csv" || imported.Parameters["binaryPropertyName"] != "sheet" ||
		!reflect.DeepEqual(imported.Parameters["options"], wantOptions) {
		t.Fatalf("parameters = %#v", imported.Parameters)
	}
	compileImported(t, result.Document, registry(t))

	store := binaryStoreForImport(t)
	output := executeImportedWithBinaries(t, imported, nodes.ConvertToFileExecutorID,
		workflow.NodeInput{"main": {{JSON: map[string]any{"a": "1", "b": "2"}}}}, store)
	file := output[0][0].Binary["sheet"]
	body, _, err := store.Get(file.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	contents, _ := io.ReadAll(body)
	_ = body.Close()
	if file.FileName != "out.csv" || string(contents) != "a,b\n1,2\n" {
		t.Fatalf("file = %#v, contents %q", file, contents)
	}

	// It goes back out as the native node it became.
	if returned := exportedLegacyNode(t, result); returned.Type != "n8n-nodes-base.convertToFile" {
		t.Fatalf("exported as %s, want n8n-nodes-base.convertToFile", returned.Type)
	}
}

func TestSpreadsheetFileReadingMapsOntoExtractFromFile(t *testing.T) {
	t.Parallel()

	imported, result := importNode(t, "n8n-nodes-base.spreadsheetFile", 2,
		`{"operation":"fromFile","fileFormat":"csv","binaryPropertyName":"upload","options":{"headerRow":true}}`)
	if imported.Type != n8n.ExtractFromFileNodeType {
		t.Fatalf("imported as %q, want %q", imported.Type, n8n.ExtractFromFileNodeType)
	}
	if blocking := blockingFor(result, "Legacy"); len(blocking) != 0 {
		t.Fatalf("blocking issues %#v, want none", blocking)
	}
	compileImported(t, result.Document, registry(t))

	store := binaryStoreForImport(t)
	reference, err := store.Put("people.csv", "text/csv", bytes.NewReader([]byte("name,city\nAda,Jakarta\nGrace,NYC\n")))
	if err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	output := executeImportedWithBinaries(t, imported, nodes.ExtractFromFileExecutorID,
		workflow.NodeInput{"main": {{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"upload": reference}}}}, store)
	if len(output[0]) != 2 || output[0][0].JSON["name"] != "Ada" || output[0][1].JSON["city"] != "NYC" {
		t.Fatalf("output = %#v, want a row per item", output[0])
	}
}

func TestSpreadsheetFileReadingXLSXSaysCellsComeBackAsText(t *testing.T) {
	t.Parallel()

	imported, result := importNode(t, "n8n-nodes-base.spreadsheetFile", 2, `{"operation":"fromFile","fileFormat":"xlsx"}`)
	if imported.Type != n8n.ExtractFromFileNodeType {
		t.Fatalf("imported as %q, want %q", imported.Type, n8n.ExtractFromFileNodeType)
	}
	said := false
	for _, issue := range result.Unsupported {
		if issue.NodeName == "Legacy" && issue.Severity == n8n.SeverityLossy && strings.Contains(issue.Reason, "text") {
			said = true
		}
	}
	if !said {
		t.Fatalf("issues = %#v, want a lossy note that cells are read as text", result.Unsupported)
	}
}

func TestSpreadsheetFileRefusesWhatTheNativeNodesDoNot(t *testing.T) {
	t.Parallel()

	for name, parameters := range map[string]string{
		"html":          `{"fileFormat":"html"}`,
		"delimiter":     `{"operation":"fromFile","fileFormat":"csv","options":{"delimiter":";;"}}`,
		"ods":           `{"operation":"fromFile","fileFormat":"ods"}`,
		"xls":           `{"operation":"toFile"}`,
		"rtf":           `{"operation":"toFile","fileFormat":"rtf"}`,
		"range":         `{"operation":"fromFile","fileFormat":"csv","options":{"range":"A1:C5"}}`,
		"readAsString":  `{"operation":"fromFile","fileFormat":"xlsx","options":{"readAsString":true}}`,
		"rawData":       `{"operation":"toFile","fileFormat":"csv","options":{"rawData":true}}`,
		"sideEffectOps": `{"operation":"merge"}`,
	} {
		imported, result := importNode(t, "n8n-nodes-base.spreadsheetFile", 2, parameters)
		if imported.Type != n8n.UnsupportedNodeType {
			t.Errorf("%s: imported as %q, want the unsupported placeholder", name, imported.Type)
			continue
		}
		blocking := blockingFor(result, "Legacy")
		needle := name
		switch name {
		case "sideEffectOps":
			needle = "merge"
		case "delimiter":
			needle = `delimiter ";;"`
		}
		if len(blocking) != 1 || !strings.Contains(blocking[0].Reason, needle) {
			t.Errorf("%s: blocking = %#v, want a reason naming %q", name, blocking, needle)
		}
	}
}

// n8n's reading defaults to detecting the format, and a template that left the
// default alone writes no fileFormat at all: both forms import onto the
// detect-per-file choice and read each file by what it says it is.
func TestSpreadsheetFileAutodetectMapsOntoTheAutoChoice(t *testing.T) {
	t.Parallel()

	for name, parameters := range map[string]string{
		"no parameters (version 1 default)": `{}`,
		"fileFormat set to autodetect":      `{"operation":"fromFile","fileFormat":"autodetect","binaryPropertyName":"data"}`,
	} {
		imported, result := importNode(t, "n8n-nodes-base.spreadsheetFile", 1, parameters)
		if imported.Type != n8n.ExtractFromFileNodeType || imported.Parameters["operation"] != nodes.ExtractOperationAuto {
			t.Errorf("%s: imported as %q with %#v, want Extract From File on auto", name, imported.Type, imported.Parameters)
			continue
		}
		if blocking := blockingFor(result, "Legacy"); len(blocking) != 0 {
			t.Errorf("%s: blocking issues %#v, want none", name, blocking)
		}
		said := false
		for _, issue := range result.Unsupported {
			if issue.NodeName == "Legacy" && issue.Severity == n8n.SeverityLossy && issue.Field == "fileFormat" &&
				strings.Contains(issue.Reason, "XLS, ODS, HTML, RTF") {
				said = true
			}
		}
		if !said {
			t.Errorf("%s: issues = %#v, want a lossy note naming the formats n8n also detected", name, result.Unsupported)
		}
		compileImported(t, result.Document, registry(t))

		store := binaryStoreForImport(t)
		csvFile, err := store.Put("people.csv", "application/octet-stream", bytes.NewReader([]byte("name,city\nAda,Jakarta\n")))
		if err != nil {
			t.Fatalf("Put() error = %v", err)
		}
		output := executeImportedWithBinaries(t, imported, nodes.ExtractFromFileExecutorID,
			workflow.NodeInput{"main": {{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": csvFile}}}}, store)
		if len(output[0]) != 1 || output[0][0].JSON["city"] != "Jakarta" {
			t.Errorf("%s: output = %#v, want the CSV's row", name, output[0])
		}
	}
}

func TestSpreadsheetFileDelimiterCarriesAcross(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		parameters string
		operation  string
		delimiter  any
	}{
		"on a CSV read":              {`{"operation":"fromFile","fileFormat":"csv","options":{"delimiter":";"}}`, "csv", ";"},
		"on an autodetect read":      {`{"options":{"delimiter":";","headerRow":true}}`, nodes.ExtractOperationAuto, ";"},
		"a tab character":            {`{"fileFormat":"csv","options":{"delimiter":"\t"}}`, "csv", "\t"},
		"the two characters for tab": {`{"fileFormat":"csv","options":{"delimiter":"\\t"}}`, "csv", `\t`},
		"an expression":              {`{"fileFormat":"csv","options":{"delimiter":"={{ $json.sep }}"}}`, "csv", map[string]any{"mode": "expression", "value": "{{ $json.sep }}"}},
	} {
		imported, result := importNode(t, "n8n-nodes-base.spreadsheetFile", 2, test.parameters)
		if imported.Type != n8n.ExtractFromFileNodeType {
			t.Errorf("%s: imported as %q (%#v)", name, imported.Type, result.Unsupported)
			continue
		}
		if imported.Parameters["operation"] != test.operation || !reflect.DeepEqual(imported.Parameters["delimiter"], test.delimiter) {
			t.Errorf("%s: parameters = %#v, want operation %q and delimiter %#v", name, imported.Parameters, test.operation, test.delimiter)
		}
		if blocking := blockingFor(result, "Legacy"); len(blocking) != 0 {
			t.Errorf("%s: blocking issues %#v, want none", name, blocking)
		}
		compileImported(t, result.Document, registry(t))
	}

	// It reads with that delimiter.
	imported, _ := importNode(t, "n8n-nodes-base.spreadsheetFile", 2, `{"fileFormat":"csv","options":{"delimiter":";"}}`)
	store := binaryStoreForImport(t)
	file, err := store.Put("rows.csv", "text/csv", bytes.NewReader([]byte("name;note\nAda;one, two\n")))
	if err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	output := executeImportedWithBinaries(t, imported, nodes.ExtractFromFileExecutorID,
		workflow.NodeInput{"main": {{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": file}}}}, store)
	if len(output[0]) != 1 || output[0][0].JSON["note"] != "one, two" {
		t.Fatalf("output = %#v, want the row split on semicolons", output[0])
	}

	// A workbook has no delimiter: it is named as not carried, not refused.
	imported, result := importNode(t, "n8n-nodes-base.spreadsheetFile", 2, `{"fileFormat":"xlsx","options":{"delimiter":";"}}`)
	if imported.Type != n8n.ExtractFromFileNodeType || imported.Parameters["delimiter"] != nil {
		t.Fatalf("xlsx: imported as %q with %#v, want Extract From File without a delimiter", imported.Type, imported.Parameters)
	}
	dropped := false
	for _, issue := range result.Unsupported {
		if issue.NodeName == "Legacy" && issue.Severity == n8n.SeverityDropped && issue.Field == "options.delimiter" {
			dropped = true
		}
	}
	if !dropped {
		t.Fatalf("xlsx: issues = %#v, want the delimiter named as not carried", result.Unsupported)
	}
}

// A detect-per-file read goes back out as the legacy node reading with
// autodetect, the one n8n node that reads a file without being told its
// format; a read with a chosen format goes back as n8n's Extract From File,
// with the delimiter among its options.
func TestExtractFromFileExportsTheAutoChoiceAsTheLegacyNode(t *testing.T) {
	t.Parallel()

	_, result := importNode(t, "n8n-nodes-base.spreadsheetFile", 2,
		`{"operation":"fromFile","binaryPropertyName":"upload","options":{"delimiter":"|"}}`)
	returned := exportedLegacyNode(t, result)
	want := map[string]any{"operation": "fromFile", "fileFormat": "autodetect", "binaryPropertyName": "upload", "options": map[string]any{"delimiter": "|"}}
	if returned.Type != "n8n-nodes-base.spreadsheetFile" || returned.TypeVersion != 2 || !reflect.DeepEqual(returned.Parameters, want) {
		t.Fatalf("exported %s@%v with %#v, want the legacy node at 2 with %#v", returned.Type, returned.TypeVersion, returned.Parameters, want)
	}
	// And it comes back in as it went out.
	again := importFixture(t, legacyNodeFixture(returned.Type, returned.TypeVersion, mustJSON(t, returned.Parameters)))
	if back := nodeByName(again.Document, "Legacy"); back.Parameters["operation"] != nodes.ExtractOperationAuto || back.Parameters["delimiter"] != "|" ||
		back.Parameters["binaryPropertyName"] != "upload" {
		t.Fatalf("re-imported parameters = %#v", back.Parameters)
	}

	_, chosen := importNode(t, "n8n-nodes-base.spreadsheetFile", 2, `{"fileFormat":"csv","options":{"delimiter":";"}}`)
	returned = exportedLegacyNode(t, chosen)
	if returned.Type != "n8n-nodes-base.extractFromFile" || !reflect.DeepEqual(returned.Parameters["options"], map[string]any{"delimiter": ";"}) ||
		returned.Parameters["delimiter"] != nil {
		t.Fatalf("exported %s with %#v, want n8n's Extract From File with the delimiter among its options", returned.Type, returned.Parameters)
	}
}

// n8n's own Extract From File keeps the CSV delimiter among its options; it
// lands on the native node's delimiter, and the other options stay where
// they were.
func TestExtractFromFileImportLiftsTheDelimiter(t *testing.T) {
	t.Parallel()

	imported, result := importNode(t, "n8n-nodes-base.extractFromFile", 1, `{"options":{"delimiter":";","headerRow":true}}`)
	if imported.Parameters["operation"] != "csv" || imported.Parameters["delimiter"] != ";" ||
		!reflect.DeepEqual(imported.Parameters["options"], map[string]any{"headerRow": true}) {
		t.Fatalf("parameters = %#v", imported.Parameters)
	}
	compileImported(t, result.Document, registry(t))
	if returned := exportedLegacyNode(t, result); !reflect.DeepEqual(returned.Parameters["options"], map[string]any{"delimiter": ";", "headerRow": true}) {
		t.Fatalf("exported options = %#v, want the delimiter back among them", returned.Parameters["options"])
	}

	imported, result = importNode(t, "n8n-nodes-base.extractFromFile", 1, `{"operation":"xlsx","options":{"delimiter":";"}}`)
	if imported.Parameters["delimiter"] != nil || imported.Parameters["options"] != nil {
		t.Fatalf("xlsx parameters = %#v, want no delimiter", imported.Parameters)
	}
	dropped := false
	for _, issue := range result.Unsupported {
		if issue.Severity == n8n.SeverityDropped && issue.Field == "options.delimiter" {
			dropped = true
		}
	}
	if !dropped {
		t.Fatalf("xlsx issues = %#v, want the delimiter named as not carried", result.Unsupported)
	}
}
