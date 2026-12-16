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
		"xls":           `{"operation":"fromFile","fileFormat":"xls"}`,
		"xls to file":   `{"operation":"toFile"}`,
		"rtf":           `{"operation":"toFile","fileFormat":"rtf"}`,
		"range":         `{"operation":"fromFile","fileFormat":"csv","options":{"range":"A1:C5"}}`,
		"sheetName":     `{"operation":"fromFile","fileFormat":"xlsx","options":{"sheetName":"Q1"}}`,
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
		case "xls to file":
			needle = "xls"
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

// A fixed delimiter the native node cannot read with blocks the imported
// node with the reason, as on the legacy node, rather than importing clean and
// failing to compile.
func TestExtractFromFileImportRefusesADelimiterTheNodeCannotReadWith(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct{ parameters, needle string }{
		"two characters": {`{"operation":"csv","options":{"delimiter":";;"}}`, `the delimiter ";;"`},
		"a quote":        {`{"options":{"delimiter":"\""}}`, `the delimiter "\""`},
		"a number":       {`{"operation":"csv","options":{"delimiter":5}}`, "sets the delimiter to 5, which is not text"},
	} {
		imported, result := importNode(t, "n8n-nodes-base.extractFromFile", 1, test.parameters)
		if imported.Parameters["delimiter"] != nil {
			t.Errorf("%s: parameters = %#v, want no delimiter carried", name, imported.Parameters)
		}
		blocking := blockingFor(result, "Legacy")
		if len(blocking) != 1 || blocking[0].Field != "options.delimiter" || !strings.Contains(blocking[0].Reason, test.needle) {
			t.Errorf("%s: blocking = %#v, want the delimiter refused naming %q", name, blocking, test.needle)
		}
	}

	// An expression is checked per item at run time, so it carries.
	imported, result := importNode(t, "n8n-nodes-base.extractFromFile", 1, `{"operation":"csv","options":{"delimiter":"={{ $json.sep }}"}}`)
	if imported.Parameters["delimiter"] == nil || len(blockingFor(result, "Legacy")) != 0 {
		t.Fatalf("expression: parameters = %#v, issues %#v, want it carried with nothing blocking", imported.Parameters, result.Unsupported)
	}
	compileImported(t, result.Document, registry(t))
}

// The options n8n's CSV and XLSX readers have and the native ones do not
// block the node, because the run would read other data; ones that change
// nothing, or ask for what the native readers do anyway, carry.
func TestExtractFromFileImportBlocksReadOptionsTheNativeNodeIgnores(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		parameters string
		blocked    string
	}{
		"no header row":               {`{"operation":"csv","options":{"headerRow":false}}`, "headerRow"},
		"start at a later line":       {`{"options":{"fromLine":3}}`, "fromLine"},
		"a capped row count":          {`{"operation":"csv","options":{"maxRowCount":10}}`, "maxRowCount"},
		"a named sheet":               {`{"operation":"xlsx","options":{"sheetName":"Data"}}`, "sheetName"},
		"two at once":                 {`{"operation":"csv","options":{"headerRow":false,"fromLine":2,"delimiter":";"}}`, "fromLine, headerRow"},
		"a header row":                {`{"operation":"csv","options":{"headerRow":true}}`, ""},
		"empty cells as empty text":   {`{"operation":"csv","options":{"includeEmptyCells":true}}`, ""},
		"empty cells left out":        {`{"operation":"xlsx","options":{"includeEmptyCells":false}}`, ""},
		"a PDF read's own options":    {`{"operation":"pdf","options":{"joinPages":true}}`, ""},
		"an empty encoding on a read": {`{"operation":"csv","options":{"encoding":""}}`, ""},
	} {
		_, result := importNode(t, "n8n-nodes-base.extractFromFile", 1, test.parameters)
		var blocked []n8n.ImportIssue
		for _, issue := range blockingFor(result, "Legacy") {
			if issue.Field == "options" {
				blocked = append(blocked, issue)
			}
		}
		if test.blocked == "" {
			if len(blocked) != 0 {
				t.Errorf("%s: blocking = %#v, want none", name, blocked)
			}
			continue
		}
		if len(blocked) != 1 || !strings.Contains(blocked[0].Reason, "the option "+test.blocked+",") {
			t.Errorf("%s: blocking = %#v, want the options %q named", name, blocked, test.blocked)
		}
	}
}

// The legacy node says the same: a read without a header row is refused, not
// imported to read its first row as column names, and asking for empty cells
// as empty text asks for what the native readers do.
func TestSpreadsheetFileReadOptionsMatchExtractFromFile(t *testing.T) {
	t.Parallel()

	imported, result := importNode(t, "n8n-nodes-base.spreadsheetFile", 2, `{"fileFormat":"csv","options":{"headerRow":false}}`)
	if blocking := blockingFor(result, "Legacy"); imported.Type != n8n.UnsupportedNodeType || len(blocking) != 1 ||
		!strings.Contains(blocking[0].Reason, "the option headerRow,") {
		t.Fatalf("headerRow false: imported as %q with %#v, want the placeholder naming headerRow", imported.Type, blocking)
	}
	imported, result = importNode(t, "n8n-nodes-base.spreadsheetFile", 2, `{"fileFormat":"csv","options":{"includeEmptyCells":true}}`)
	if imported.Type != n8n.ExtractFromFileNodeType || len(blockingFor(result, "Legacy")) != 0 {
		t.Fatalf("includeEmptyCells: imported as %q with %#v, want Extract From File", imported.Type, result.Unsupported)
	}
}

// An autodetecting read's note says how the rows differ from n8n's: every
// cell as text, and an empty cell as "" unless n8n was asked for that too.
// A delimiter on it is named as applying where n8n's did not.
func TestSpreadsheetFileAutodetectNotesHowTheRowsDiffer(t *testing.T) {
	t.Parallel()

	note := func(result n8n.ImportResult, field string) string {
		for _, issue := range lossyFor(result, "Legacy") {
			if issue.Field == field {
				return issue.Reason
			}
		}
		return ""
	}
	_, result := importNode(t, "n8n-nodes-base.spreadsheetFile", 2, `{}`)
	if reason := note(result, "fileFormat"); !strings.Contains(reason, `an empty cell comes out as ""`) || !strings.Contains(reason, "a number or date comes out as text") {
		t.Fatalf("fileFormat note = %q, want empty cells and numbers named", reason)
	}
	if reason := note(result, "options.delimiter"); reason != "" {
		t.Fatalf("delimiter note = %q, want none without a delimiter", reason)
	}

	_, result = importNode(t, "n8n-nodes-base.spreadsheetFile", 2, `{"options":{"includeEmptyCells":true,"delimiter":";"}}`)
	if reason := note(result, "fileFormat"); strings.Contains(reason, "empty cell") || !strings.Contains(reason, "a number or date comes out as text") {
		t.Fatalf("includeEmptyCells: fileFormat note = %q, want numbers named and empty cells not", reason)
	}
	if reason := note(result, "options.delimiter"); !strings.Contains(reason, "text/csv") || !strings.Contains(reason, "a .tsv file's tabs included") {
		t.Fatalf("delimiter note = %q, want where n8n applied it and the .tsv override named", reason)
	}

	// Going back out, the delimiter is named as applying more narrowly in n8n.
	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	said := false
	for _, issue := range exported.Lossy {
		if issue.NodeName == "Legacy" && issue.Severity == n8n.SeverityLossy && issue.Field == "delimiter" && strings.Contains(issue.Reason, "text/csv") {
			said = true
		}
	}
	if !said {
		t.Fatalf("export issues = %#v, want the delimiter named as lossy", exported.Lossy)
	}
	_, plain := importNode(t, "n8n-nodes-base.spreadsheetFile", 2, `{}`)
	if exported, err = n8n.Export(plain.Document, registry(t)); err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	for _, issue := range exported.Lossy {
		if issue.NodeName == "Legacy" {
			t.Fatalf("export issues = %#v, want none without a delimiter", exported.Lossy)
		}
	}
}

// An expression delimiter on n8n's Extract From File arrives in n8n's
// dialect and goes back out in it.
func TestExtractFromFileImportCarriesAnExpressionDelimiter(t *testing.T) {
	t.Parallel()

	imported, result := importNode(t, "n8n-nodes-base.extractFromFile", 1, `{"operation":"csv","options":{"delimiter":"={{ $json.sep }}"}}`)
	if want := map[string]any{"mode": "expression", "value": "{{ $json.sep }}"}; !reflect.DeepEqual(imported.Parameters["delimiter"], want) {
		t.Fatalf("delimiter = %#v, want %#v", imported.Parameters["delimiter"], want)
	}
	compileImported(t, result.Document, registry(t))
	if returned := exportedLegacyNode(t, result); !reflect.DeepEqual(returned.Parameters["options"], map[string]any{"delimiter": "={{ $json.sep }}"}) {
		t.Fatalf("exported options = %#v, want the expression back in n8n's dialect", returned.Parameters["options"])
	}
}

// Reading an ODS file maps onto Extract From File's ODS operation, with the
// same note as XLSX that cells come back as text.
func TestSpreadsheetFileReadingODSMapsOntoTheODSOperation(t *testing.T) {
	t.Parallel()
	imported, result := importNode(t, "n8n-nodes-base.spreadsheetFile", 2,
		`{"operation":"fromFile","fileFormat":"ods","binaryPropertyName":"sheet","options":{"delimiter":";","headerRow":true}}`)
	if imported.Type != n8n.ExtractFromFileNodeType || imported.Parameters["operation"] != "ods" || imported.Parameters["binaryPropertyName"] != "sheet" {
		t.Fatalf("imported as %s %#v", imported.Type, imported.Parameters)
	}
	if _, carried := imported.Parameters["delimiter"]; carried {
		t.Errorf("parameters = %#v, want no delimiter on a workbook read", imported.Parameters)
	}
	if blocking := blockingFor(result, "Legacy"); len(blocking) != 0 {
		t.Fatalf("blocking issues %#v, want none", blocking)
	}
	lossy, dropped := false, false
	for _, issue := range result.Unsupported {
		lossy = lossy || issue.NodeName == "Legacy" && issue.Severity == n8n.SeverityLossy && strings.Contains(issue.Reason, "text")
		dropped = dropped || issue.NodeName == "Legacy" && issue.Severity == n8n.SeverityDropped && strings.Contains(issue.Reason, "ODS")
	}
	if !lossy || !dropped {
		t.Fatalf("issues = %#v, want the text note and the dropped delimiter", result.Unsupported)
	}
}
