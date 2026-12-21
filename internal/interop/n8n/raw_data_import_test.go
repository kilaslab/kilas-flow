package n8n_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
)

// RAW Data reads a workbook's cells typed (numbers, booleans, dates as serial
// numbers), which Extract From File now does with its own rawData, so the
// option carries from both n8n nodes that read spreadsheets and goes back out
// among n8n's options.
func TestRawDataCarriesFromSpreadsheetFileAndExtractFromFile(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		label, nodeType string
		version         float64
		parameters      string
		operation       string
		exportedType    string
	}{
		{"Spreadsheet File v1 xlsx", "n8n-nodes-base.spreadsheetFile", 1, `{"operation":"fromFile","fileFormat":"xlsx","options":{"rawData":true}}`, "xlsx", "n8n-nodes-base.extractFromFile"},
		{"Spreadsheet File v2 ods", "n8n-nodes-base.spreadsheetFile", 2, `{"fileFormat":"ods","options":{"rawData":true}}`, "ods", "n8n-nodes-base.extractFromFile"},
		{"Spreadsheet File v2 csv", "n8n-nodes-base.spreadsheetFile", 2, `{"fileFormat":"csv","options":{"rawData":true}}`, "csv", "n8n-nodes-base.extractFromFile"},
		{"Spreadsheet File v2 autodetect", "n8n-nodes-base.spreadsheetFile", 2, `{"operation":"fromFile","options":{"rawData":true}}`, "auto", "n8n-nodes-base.spreadsheetFile"},
		{"Extract From File xlsx", "n8n-nodes-base.extractFromFile", 1.2, `{"operation":"xlsx","options":{"rawData":true}}`, "xlsx", "n8n-nodes-base.extractFromFile"},
		{"Extract From File ods", "n8n-nodes-base.extractFromFile", 1, `{"operation":"ods","options":{"rawData":true,"headerRow":true}}`, "ods", "n8n-nodes-base.extractFromFile"},
	} {
		imported, result := importNode(t, test.nodeType, test.version, test.parameters)
		if blocking := blockingFor(result, "Legacy"); len(blocking) != 0 {
			t.Errorf("%s: blocking issues %#v, want none", test.label, blocking)
			continue
		}
		if imported.Type != n8n.ExtractFromFileNodeType || imported.Parameters["operation"] != test.operation || imported.Parameters["rawData"] != true {
			t.Errorf("%s: imported %s %#v, want Extract From File %s with rawData", test.label, imported.Type, imported.Parameters, test.operation)
			continue
		}
		// A workbook read with RAW Data reads what n8n's did, so it carries
		// no note that the cells come out as text.
		for _, issue := range result.Unsupported {
			if issue.NodeName == "Legacy" && strings.Contains(issue.Reason, "as text") {
				t.Errorf("%s: issue %#v still says the cells come out as text", test.label, issue)
			}
		}
		compileImported(t, result.Document, registry(t))

		returned := exportedLegacyNode(t, result)
		options, _ := returned.Parameters["options"].(map[string]any)
		if returned.Type != test.exportedType || options["rawData"] != true {
			t.Errorf("%s: exported %s %#v, want %s with options.rawData", test.label, returned.Type, returned.Parameters, test.exportedType)
		}
		if _, lingering := returned.Parameters["rawData"]; lingering {
			t.Errorf("%s: exported rawData outside the options: %#v", test.label, returned.Parameters)
		}
	}
}

// RAW Data off is n8n's default and the native node's, so it is left out;
// one set by an expression cannot be checked and still blocks.
func TestRawDataOffIsDroppedAndAnExpressionBlocks(t *testing.T) {
	t.Parallel()

	imported, result := importNode(t, "n8n-nodes-base.extractFromFile", 1, `{"operation":"xlsx","options":{"rawData":false}}`)
	if blocking := blockingFor(result, "Legacy"); len(blocking) != 0 {
		t.Fatalf("blocking issues %#v, want none", blocking)
	}
	if _, set := imported.Parameters["rawData"]; set {
		t.Fatalf("parameters = %#v, want rawData off left out", imported.Parameters)
	}
	if returned := exportedLegacyNode(t, result); !reflect.DeepEqual(returned.Parameters["options"], nil) {
		if options, _ := returned.Parameters["options"].(map[string]any); options["rawData"] != nil {
			t.Fatalf("exported %#v, want no rawData", returned.Parameters)
		}
	}

	_, result = importNode(t, "n8n-nodes-base.spreadsheetFile", 2, `{"fileFormat":"xlsx","options":{"rawData":"={{ $json.raw }}"}}`)
	if blocking := blockingFor(result, "Legacy"); len(blocking) == 0 {
		// The Spreadsheet File refusal turns the node into a placeholder.
		found := false
		for _, issue := range result.Unsupported {
			if strings.Contains(issue.Reason, "rawData") {
				found = true
			}
		}
		if !found {
			t.Fatalf("issues = %#v, want the expression rawData refused", result.Unsupported)
		}
	}
}
