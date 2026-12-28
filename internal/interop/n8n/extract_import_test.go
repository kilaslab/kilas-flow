package n8n_test

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
)

// The extractFromFile importer used to know only json/extractfromjson, so a
// template whose node says `fromJson` — n8n's own spelling, used by template
// 3647 — was rejected, while a node with no operation at all silently took
// this server's pdf default instead of n8n's csv one.
func TestImportExtractFromFileOperations(t *testing.T) {
	t.Parallel()

	fixture := func(operation string) string {
		value := ""
		if operation != "" {
			value = `"operation": "` + operation + `"`
		}
		return `{
			"name": "probe",
			"nodes": [
				{ "id": "e1", "name": "Extract", "type": "n8n-nodes-base.extractFromFile", "typeVersion": 1,
				  "position": [0, 0], "parameters": {` + value + `} }
			],
			"connections": {}
		}`
	}

	cases := map[string]string{
		"fromJson":         "json",
		"json":             "json",
		"extractFromJson":  "json",
		"":                 "csv",
		"csv":              "csv",
		"xlsx":             "xlsx",
		"binaryToPropery":  "binarytoproperty",
		"binaryToProperty": "binarytoproperty",
		"pdf":              "pdf",
		"text":             "text",
		"ods":              "ods",
		"xml":              "text",
	}
	for given, want := range cases {
		result, err := n8n.Import([]byte(fixture(given)), registry(t))
		if err != nil {
			t.Fatalf("Import(%q) error = %v", given, err)
		}
		// The fixture is a lone node, which the report rightly calls
		// unrunnable as a graph; only the conversion's own issues count here.
		var converted []n8n.ImportIssue
		for _, issue := range result.Unsupported {
			// What moves a file as base64 is reported, see
			// TestFileMovedAsBase64SaysWhereTheTextIs.
			if issue.Field != "topology" && want != "binarytoproperty" {
				converted = append(converted, issue)
			}
		}
		if len(converted) != 0 {
			t.Fatalf("Import(%q) unsupported = %#v, want none", given, converted)
		}
		node := nodeByName(result.Document, "Extract")
		if node.Parameters["operation"] != want {
			t.Errorf("Import(%q).operation = %#v, want %q", given, node.Parameters["operation"], want)
		}
	}

	// An operation with no reader is a blocking import issue, never a silent
	// run-time failure: 34 of the 94 sampled instances named an operation the
	// node could not run, and the import reported none of them.
	for _, given := range []string{"fromIcs", "rtf", "html", "xls"} {
		result, err := n8n.Import([]byte(fixture(given)), registry(t))
		if err != nil {
			t.Fatalf("Import(%q) error = %v", given, err)
		}
		found := false
		for _, issue := range result.Unsupported {
			if issue.Field == "operation" && issue.Severity == n8n.SeverityBlocking {
				found = true
			}
		}
		if !found {
			t.Errorf("Import(%q) = %#v, want a blocking operation issue", given, result.Unsupported)
		}
	}
}

// extractNodeJSON is a lone Extract From File node fed by a manual trigger, as
// n8n saves it.
func extractNodeJSON(parameters string) string {
	return `{"name":"probe","nodes":[
	  {"id":"m","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	  {"id":"e1","name":"Extract","type":"n8n-nodes-base.extractFromFile","typeVersion":1,"position":[220,0],"parameters":` + parameters + `}],
	  "connections":{"Manual":{"main":[[{"node":"Extract","type":"main","index":0}]]}}}`
}

// n8n's text, JSON and XML reads write to data unless told otherwise, and
// leave that out of the file; the import writes it down, since the native
// node's own default is text. A key the node names stays, and a PDF or a
// table read gets none.
func TestImportExtractFromFileKeepsN8NsDestinationField(t *testing.T) {
	t.Parallel()
	for parameters, want := range map[string]any{
		`{"operation":"text"}`:                                       "data",
		`{"operation":"fromJson"}`:                                   "data",
		`{"operation":"xml","binaryPropertyName":"file"}`:            "data",
		`{"operation":"xml","destinationKey":"feed"}`:                "feed",
		`{"operation":"text","destinationKey":"={{ $json.field }}"}`: map[string]any{"mode": "expression", "value": "{{ $json.field }}"},
		`{"operation":"pdf"}`:                                        nil,
		`{"operation":"ods"}`:                                        nil,
		`{}`:                                                         nil,
	} {
		result := importFixture(t, extractNodeJSON(parameters))
		node := nodeByName(result.Document, "Extract")
		if got := node.Parameters["destinationKey"]; asJSON(t, got) != asJSON(t, want) {
			t.Errorf("%s: destinationKey = %#v, want %#v", parameters, got, want)
		}
		for _, issue := range result.Unsupported {
			if issue.Severity == n8n.SeverityBlocking && issue.Field != "credentials" {
				t.Errorf("%s: blocking issue %#v", parameters, issue)
			}
		}
	}
}

// The XML read is the text read under another name: the file's text lands in
// the field for an XML node after it to parse, and the step compiles.
func TestImportExtractFromXMLReadsTheFilesText(t *testing.T) {
	t.Parallel()
	result := importFixture(t, extractNodeJSON(`{"operation":"xml","binaryPropertyName":"feed","options":{}}`))
	node := nodeByName(result.Document, "Extract")
	if node.Type != n8n.ExtractFromFileNodeType || node.Parameters["operation"] != "text" ||
		node.Parameters["binaryPropertyName"] != "feed" || node.Parameters["destinationKey"] != "data" {
		t.Fatalf("imported as %s %#v", node.Type, node.Parameters)
	}
	compileImported(t, result.Document, registry(t))
}

// An ODS read carries its options as an XLSX read does; an XLS read is
// blocked with what the file is and what to do.
func TestImportExtractFromFileReadsODSAndNamesXLS(t *testing.T) {
	t.Parallel()

	result := importFixture(t, extractNodeJSON(`{"operation":"ods","binaryPropertyName":"sheet","options":{"headerRow":true,"includeEmptyCells":true}}`))
	node := nodeByName(result.Document, "Extract")
	if node.Parameters["operation"] != "ods" || node.Parameters["binaryPropertyName"] != "sheet" {
		t.Fatalf("imported as %#v", node.Parameters)
	}
	for _, issue := range result.Unsupported {
		if issue.Severity == n8n.SeverityBlocking {
			t.Errorf("blocking issue %#v", issue)
		}
	}
	compileImported(t, result.Document, registry(t))

	result = importFixture(t, extractNodeJSON(`{"operation":"ods","options":{"range":"A2:D9"}}`))
	if !hasBlocking(result, "options", "range") {
		t.Errorf("issues = %#v, want the range option blocking", result.Unsupported)
	}

	result = importFixture(t, extractNodeJSON(`{"operation":"xls","options":{}}`))
	if !hasBlocking(result, "operation", "Excel 97-2003") || !hasBlocking(result, "operation", "XLSX, ODS and CSV") {
		t.Errorf("issues = %#v, want the XLS read blocked with the formats it can be saved as", result.Unsupported)
	}
}

// A read's encoding carries when it is UTF-8, the encoding the native readers
// read, and readAsString on asks n8n for the text every native reader
// returns; another encoding still blocks.
func TestImportExtractFromFileTakesTheOptionsItReadsTheSameWay(t *testing.T) {
	t.Parallel()
	for _, parameters := range []string{
		`{"options":{"encoding":"utf-8"}}`,
		`{"operation":"csv","options":{"encoding":"UTF8","delimiter":";","headerRow":true}}`,
		`{"operation":"xlsx","options":{"readAsString":true}}`,
		`{"operation":"xlsx","options":{"readAsString":false,"rawData":false}}`,
	} {
		result := importFixture(t, extractNodeJSON(parameters))
		for _, issue := range result.Unsupported {
			if issue.Severity == n8n.SeverityBlocking {
				t.Errorf("%s: blocking issue %#v", parameters, issue)
			}
		}
	}
	for parameters, option := range map[string]string{
		`{"operation":"csv","options":{"encoding":"latin1"}}`:      "encoding",
		`{"operation":"xlsx","options":{"rawData":"={{ true }}"}}`: "rawData",
		`{"operation":"xlsx","options":{"sheetName":"Q1"}}`:        "sheetName",
	} {
		if result := importFixture(t, extractNodeJSON(parameters)); !hasBlocking(result, "options", option) {
			t.Errorf("%s: issues = %#v, want %s blocking", parameters, result.Unsupported, option)
		}
	}
}

func hasBlocking(result n8n.ImportResult, field, needle string) bool {
	for _, issue := range result.Unsupported {
		if issue.Severity == n8n.SeverityBlocking && issue.Field == field && strings.Contains(issue.Reason, needle) {
			return true
		}
	}
	return false
}
