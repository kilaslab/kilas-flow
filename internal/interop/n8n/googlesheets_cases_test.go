package n8n_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
)

// A write of the first version 4 left the values as they came where no cell format was
// chosen. Imported as the later default, the phone number 0812 lost its zero.
func TestSheetsWritesOfTheFirstVersion4KeepTheirValues(t *testing.T) {
	t.Parallel()
	columns := `,"columns":{"mappingMode":"defineBelow","value":{"phone":"={{ $json.phone }}"},"matchingColumns":["phone"],"schema":[]}`
	for name, test := range map[string]struct {
		version, parameters string
		want                any
	}{
		"append":                   {"4", `,"operation":"append"` + columns, "RAW"},
		"append or update":         {"4", `,"operation":"appendOrUpdate"` + columns, "RAW"},
		"update, another option":   {"4", `,"operation":"update"` + columns + `,"options":{"handlingExtraData":"ignoreIt"}`, "RAW"},
		"a format that was chosen": {"4", `,"operation":"append"` + columns + `,"options":{"cellFormat":"USER_ENTERED"}`, "USER_ENTERED"},
		"the version after it":     {"4.1", `,"operation":"append"` + columns, nil},
		"a read":                   {"4", `,"operation":"read"`, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, sheetsWorkflow(sheetsNodeJSON("Contacts", test.version, test.parameters)))
			node := nodeByName(result.Document, "Contacts")
			options, _ := node.Parameters["options"].(map[string]any)
			if options["cellFormat"] != test.want {
				t.Errorf("options = %v, want the cell format %v", options, test.want)
			}
			if strings.Contains(test.parameters, "ignoreIt") && options["handlingExtraData"] != "ignoreIt" {
				t.Errorf("options = %v, want the one that was set kept", options)
			}
			validatesAsSheets(t, node)
		})
	}
}

// Up to 4.1 a read ran once for all the items that came in. Behind a step with fifty
// items the import gave the whole sheet fifty times.
func TestSheetsReadsOfEarlyVersionsRunOnce(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		version, parameters string
		once                any
	}{
		"4":                              {"4", ``, true},
		"4.1":                            {"4.1", `,"operation":"read"`, true},
		"4.1, a fixed filter":            {"4.1", `,"filtersUI":{"values":[{"lookupColumn":"city","lookupValue":"Bandung"}]}`, true},
		"4.1, a filter from each item":   {"4.1", `,"filtersUI":{"values":[{"lookupColumn":"city","lookupValue":"={{ $json.city }}"}]}`, nil},
		"4.1, an append":                 {"4.1", `,"operation":"append","columns":{"mappingMode":"autoMapInputData","value":{},"matchingColumns":[]}`, nil},
		"4.2, which reads for each item": {"4.2", `,"operation":"read"`, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, sheetsWorkflow(sheetsNodeJSON("Shops", test.version, test.parameters)))
			if got := nodeByName(result.Document, "Shops").Settings["executeOnce"]; !reflect.DeepEqual(got, test.once) {
				t.Errorf("executeOnce = %v, want %v", got, test.once)
			}
		})
	}
}

// Two filters of which either may fit, and only the first match: until 4.6 that was a row
// for each filter, which this server's node doesn't do.
func TestSheetsImportSaysWhereOneRowPerFilterBecomesOne(t *testing.T) {
	t.Parallel()
	one := `,"filtersUI":{"values":[{"lookupColumn":"city","lookupValue":"Bandung"}]}`
	two := `,"filtersUI":{"values":[{"lookupColumn":"city","lookupValue":"Bandung"},{"lookupColumn":"city","lookupValue":"Medan"}]}`
	for name, test := range map[string]struct {
		version, parameters string
		named               bool
	}{
		"4.2, as it came":                 {"4.2", two, true},
		"4.5, both chosen":                {"4.5", two + `,"combineFilters":"OR","options":{"returnFirstMatch":true}`, true},
		"4.2, one filter":                 {"4.2", one, false},
		"4.2, every match":                {"4.2", two + `,"options":{"returnAllMatches":"returnAllMatches"}`, false},
		"4.3, where all filters must fit": {"4.3", two, false},
		"4.6, which gives one row":        {"4.6", two + `,"combineFilters":"OR","options":{"returnFirstMatch":true}`, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, sheetsWorkflow(sheetsNodeJSON("Shops", test.version, test.parameters)))
			named := false
			for _, issue := range result.Unsupported {
				if issue.NodeName == "Shops" && issue.Field == "options.returnFirstMatch" {
					named = issue.Severity == n8n.SeverityLossy
				}
			}
			if named != test.named {
				t.Errorf("issues = %+v, want the difference named: %v", result.Unsupported, test.named)
			}
		})
	}
}
