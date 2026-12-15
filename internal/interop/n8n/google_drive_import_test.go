package n8n_test

import (
	"encoding/json"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
)

// n8n's shared-drive parameters (a search filter's driveId, an upload's
// driveId, the Shared Drive resource) and the trigger's newer events import
// as written and go back unchanged.
func TestGoogleDriveSharedDrivesAndTriggerEventsRoundTrip(t *testing.T) {
	t.Parallel()

	fixture := `{
	  "name": "Drive",
	  "nodes": [
	    {"id":"t","name":"Trigger","type":"n8n-nodes-base.googleDriveTrigger","typeVersion":1,"position":[0,0],
	     "parameters":{"triggerOn":"specificFolder","event":"folderCreated","folderToWatch":{"__rl":true,"mode":"id","value":"inbox"},"options":{"fileType":"all"}}},
	    {"id":"s","name":"Search","type":"n8n-nodes-base.googleDrive","typeVersion":3,"position":[220,0],
	     "parameters":{"resource":"fileFolder","searchMethod":"name","queryString":"budget",
	       "filter":{"driveId":{"__rl":true,"mode":"id","value":"0AShared"},"whatToSearch":"files"}}},
	    {"id":"d","name":"Drives","type":"n8n-nodes-base.googleDrive","typeVersion":3,"position":[440,0],
	     "parameters":{"resource":"drive","operation":"list","returnAll":true}}
	  ],
	  "connections": {
	    "Trigger": {"main": [[{"node":"Search","type":"main","index":0}]]},
	    "Search": {"main": [[{"node":"Drives","type":"main","index":0}]]}
	  }
	}`
	result := importFixture(t, fixture)
	for _, issue := range result.Unsupported {
		t.Errorf("import reported %+v", issue)
	}
	search := nodeByName(result.Document, "Search")
	if search.Type != n8n.GoogleDriveNodeType {
		t.Fatalf("Search imported as %s", search.Type)
	}
	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	want := map[string]string{
		"Trigger": `{"event":"folderCreated","folderToWatch":{"__rl":true,"mode":"id","value":"inbox"},"options":{"fileType":"all"},"triggerOn":"specificFolder"}`,
		"Search":  `{"filter":{"driveId":{"__rl":true,"mode":"id","value":"0AShared"},"whatToSearch":"files"},"queryString":"budget","resource":"fileFolder","searchMethod":"name"}`,
		"Drives":  `{"operation":"list","resource":"drive","returnAll":true}`,
	}
	for _, candidate := range exported.Document.Nodes {
		expected, listed := want[candidate.Name]
		if !listed {
			continue
		}
		got, _ := json.Marshal(candidate.Parameters)
		if string(got) != expected {
			t.Errorf("%s exported %s, want %s", candidate.Name, got, expected)
		}
	}
}
