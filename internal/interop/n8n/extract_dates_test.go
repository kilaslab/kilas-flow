package n8n_test

import "testing"

// n8n gives a workbook's date as the sheet shows it, and the number the file
// stores only with RAW Data. An import read the number either way.
func TestAnImportedWorkbookReadGivesDatesAsText(t *testing.T) {
	for _, test := range []struct {
		nodeType   string
		version    float64
		parameters string
		want       any
	}{
		{"n8n-nodes-base.extractFromFile", 1, `{"operation":"xlsx"}`, "iso"},
		{"n8n-nodes-base.extractFromFile", 1, `{"operation":"ods","options":{"rawData":false}}`, "iso"},
		{"n8n-nodes-base.extractFromFile", 1, `{"operation":"xlsx","options":{"rawData":true}}`, nil},
		{"n8n-nodes-base.extractFromFile", 1, `{"operation":"csv"}`, nil},
		{"n8n-nodes-base.extractFromFile", 1, `{"operation":"pdf"}`, nil},
		{"n8n-nodes-base.spreadsheetFile", 2, `{}`, "iso"},
		{"n8n-nodes-base.spreadsheetFile", 2, `{"fileFormat":"xlsx","options":{"rawData":true}}`, nil},
		{"n8n-nodes-base.spreadsheetFile", 2, `{"fileFormat":"csv"}`, nil},
	} {
		node, _ := importNode(t, test.nodeType, test.version, test.parameters)
		if got := node.Parameters["dates"]; got != test.want {
			t.Errorf("%s %s: dates = %v, want %v", test.nodeType, test.parameters, got, test.want)
		}
	}
}
