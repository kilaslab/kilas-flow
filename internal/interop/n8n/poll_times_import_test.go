package n8n_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
)

// A polling trigger's Poll Times cross both ways as they are, whatever the
// mode, and an import warns about none of them.
func TestPollTimesCrossUnchanged(t *testing.T) {
	t.Parallel()

	const written = `{"item":[{"mode":"everyMinute"},{"mode":"everyHour","minute":5},{"mode":"everyDay","hour":9,"minute":30},` +
		`{"mode":"everyWeek","hour":8,"weekday":"3"},{"mode":"everyMonth","dayOfMonth":15,"hour":6},{"mode":"everyX","unit":"minutes","value":10},` +
		`{"mode":"custom","cronExpression":"0 9 * * 1-5"},{}]}`
	var want any
	if err := json.Unmarshal([]byte(written), &want); err != nil {
		t.Fatal(err)
	}
	for _, nodeType := range []string{
		"n8n-nodes-base.gmailTrigger", "n8n-nodes-base.emailReadImap", "n8n-nodes-base.googleCalendarTrigger",
		"n8n-nodes-base.googleDriveTrigger", "n8n-nodes-base.googleSheetsTrigger", "n8n-nodes-base.rssFeedReadTrigger",
	} {
		t.Run(nodeType, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, legacyNodeFixture(nodeType, 1, `{"pollTimes":`+written+`}`))
			if got := nodeByName(result.Document, "Legacy").Parameters["pollTimes"]; !reflect.DeepEqual(got, want) {
				t.Errorf("imported pollTimes = %#v, want %#v", got, want)
			}
			for _, issue := range result.Unsupported {
				if issue.Field == "pollTimes" {
					t.Errorf("the import reported %s", issue.Reason)
				}
			}
			exported, err := n8n.Export(result.Document, registry(t))
			if err != nil {
				t.Fatalf("Export() error = %v", err)
			}
			for _, node := range exported.Document.Nodes {
				if node.Name == "Legacy" && (node.Type != nodeType || !reflect.DeepEqual(node.Parameters["pollTimes"], want)) {
					t.Errorf("exported %s with pollTimes = %#v, want %#v", node.Type, node.Parameters["pollTimes"], want)
				}
			}
		})
	}
}
