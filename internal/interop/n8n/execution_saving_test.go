package n8n_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
)

// The four execution-saving settings (FEAT-5xp08w) are honoured by the engine,
// so an import carries them, an export writes them back, and a round trip
// changes nothing n8n would read differently.
func TestExecutionSavingSettingsSurviveAnImportAndAnExport(t *testing.T) {
	t.Parallel()

	result := importFixture(t, `{
	  "name": "Quiet webhook",
	  "settings": {
	    "executionOrder": "v1",
	    "saveDataSuccessExecution": "None",
	    "saveDataErrorExecution": "all",
	    "saveManualExecutions": false,
	    "saveExecutionProgress": "DEFAULT"
	  },
	  "nodes": [
	    {"id":"a","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}}
	  ],
	  "connections": {}
	}`)
	want := map[string]any{
		"saveDataSuccessExecution": "none",
		"saveDataErrorExecution":   "all",
		"saveManualExecutions":     false,
	}
	for key, value := range want {
		if result.Document.Settings[key] != value {
			t.Errorf("imported %s = %#v, want %#v", key, result.Document.Settings[key], value)
		}
	}
	// "DEFAULT" is n8n's "the instance default", which an absent key already
	// says; carrying the sentinel would put a literal in the document that
	// means nothing here.
	if _, present := result.Document.Settings["saveExecutionProgress"]; present {
		t.Errorf("imported settings = %#v, want n8n's DEFAULT left out", result.Document.Settings)
	}
	for _, issue := range result.Unsupported {
		if strings.HasPrefix(issue.Field, "settings") {
			t.Errorf("issue = %#v, want none: every setting in the file was carried", issue)
		}
	}

	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	for key, value := range want {
		if exported.Document.Settings[key] != value {
			t.Errorf("exported %s = %#v, want %#v", key, exported.Document.Settings[key], value)
		}
	}
	if _, present := exported.Document.Settings["saveExecutionProgress"]; present {
		t.Errorf("exported settings = %#v, want a default setting left for n8n's own default", exported.Document.Settings)
	}

	encoded, err := json.Marshal(exported.Document)
	if err != nil {
		t.Fatalf("marshal export = %v", err)
	}
	again := importFixture(t, string(encoded))
	for _, key := range []string{"saveDataSuccessExecution", "saveDataErrorExecution", "saveManualExecutions", "saveExecutionProgress"} {
		if !reflect.DeepEqual(again.Document.Settings[key], result.Document.Settings[key]) {
			t.Errorf("round trip %s = %#v, want %#v", key, again.Document.Settings[key], result.Document.Settings[key])
		}
	}
}

// A value n8n would not have written is named and left out: the compiler
// refuses it, so carrying it would import a workflow that cannot be activated.
func TestAMalformedExecutionSavingSettingIsNamedNotCarried(t *testing.T) {
	t.Parallel()

	result := importFixture(t, `{
	  "name": "Typo",
	  "settings": {"saveDataErrorExecution": "sometimes", "saveExecutionProgress": "yes"},
	  "nodes": [
	    {"id":"a","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}}
	  ],
	  "connections": {}
	}`)
	for _, key := range []string{"saveDataErrorExecution", "saveExecutionProgress"} {
		if _, present := result.Document.Settings[key]; present {
			t.Errorf("imported settings = %#v, want %s left out", result.Document.Settings, key)
		}
		found := false
		for _, issue := range result.Unsupported {
			if issue.Field == "settings."+key && issue.Severity == n8n.SeverityLossy {
				found = true
			}
		}
		if !found {
			t.Errorf("unsupported = %#v, want settings.%s named as lossy", result.Unsupported, key)
		}
	}
}
