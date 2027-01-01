package n8n_test

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A Merge from before 0.2.0 keeps an unmatched item in its place and adds no _source, and
// its export says so, as it does of a step with the switches off.
func TestTheExportOfAnOldMergeNamesItsOrder(t *testing.T) {
	for join, field := range map[string]string{"keepEverything": "matchesFirst", "keepNonMatches": "markSource"} {
		for name, node := range map[string]workflow.Node{
			"switched off": {Parameters: map[string]any{"mode": "combineByFields", "fieldsToMatch": "id", "joinMode": join, field: false}},
			"from before":  {Parameters: map[string]any{"mode": "combineByFields", "fieldsToMatch": "id", "joinMode": join}, Settings: map[string]any{workflow.OldResultsSetting: true}},
		} {
			node.ID, node.Name, node.Type, node.TypeVersion = "m", "Merge", "kilasflow.merge", workflow.V(1)
			_, lossy := exportOf(t, registry(t), node)
			named := false
			for _, issue := range lossy {
				named = named || issue.Field == field
			}
			if !named {
				t.Errorf("%s, %s: report = %+v, want %s named", join, name, lossy, field)
			}
		}
	}
}
