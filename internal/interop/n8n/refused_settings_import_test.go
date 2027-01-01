package n8n_test

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
)

// A setting that the imported step refuses or reads another way is in the report
// of the import, and not first in the error of a run.
func TestAnImportNamesSettingsItsStepRefuses(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		nodeType   string
		version    float64
		parameters string
		field      string
		severity   n8n.IssueSeverity
	}{
		"some fields, none named": {"n8n-nodes-base.aggregate", 1, `{"aggregate":"aggregateAllItemData","include":"specifiedFields"}`, "fieldsToInclude", n8n.SeverityBlocking},
		"three inputs, both values": {"n8n-nodes-base.merge", 3, `{"mode":"combine","fieldsToMatchString":"id","numberInputs":3,"options":{"clashHandling":{"values":{"resolveClash":"addSuffix"}}}}`,
			"options.clashHandling", n8n.SeverityBlocking},
		"an expression for a missing field": {"n8n-nodes-base.summarize", 1.1, `{"fieldsToSummarize":{"values":[{"field":"a"}]},"options":{"continueIfFieldNotFound":"={{ $json.go }}"}}`,
			"options.continueIfFieldNotFound", n8n.SeverityLossy},
	} {
		_, own := importOne(t, test.nodeType, test.version, test.parameters)
		found := false
		for _, issue := range own.Unsupported {
			found = found || issue.Field == test.field && issue.Severity == test.severity
		}
		if !found {
			t.Errorf("%s: report = %+v, want a line on %s", name, own.Unsupported, test.field)
		}
	}
	imported, _ := importOne(t, "n8n-nodes-base.renameKeys", 1, `{"additionalOptions":{"regexReplacement":{"replacements":[{"searchRegex":" ","replaceRegex":"_"}]}}}`)
	if rows, _ := imported.Parameters["patterns"].(map[string]any); len(rows) == 0 {
		t.Errorf("a pattern that is a space came over as %v", imported.Parameters)
	}
}
