package n8n_test

import (
	"maps"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// n8n's Text Classifier with "Output on Extra 'Other' Branch" has one output
// more than it has categories. The branch carries across, and so does the
// edge on it: without it, the node it led to imported with no input.
func TestImportCarriesTheClassifiersOtherBranch(t *testing.T) {
	t.Parallel()

	result := importFixture(t, `{
	  "name": "Route tickets",
	  "nodes": [
	    {"id":"t","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	    {"id":"c","name":"Classify","type":"@n8n/n8n-nodes-langchain.textClassifier","typeVersion":1,"position":[200,0],
	     "parameters":{"inputText":"={{ $json.text }}","categories":{"categories":[{"category":"billing"},{"category":"bug"}]},
	       "options":{"fallback":"other"}}},
	    {"id":"m","name":"Model","type":"@n8n/n8n-nodes-langchain.lmChatOpenAi","typeVersion":1,"position":[200,200],
	     "parameters":{"model":"gpt-4o-mini"},"credentials":{"openAiApi":{"id":"1","name":"OpenAI"}}},
	    {"id":"b","name":"Billing","type":"n8n-nodes-base.noOp","typeVersion":1,"position":[400,-100],"parameters":{}},
	    {"id":"g","name":"Bug","type":"n8n-nodes-base.noOp","typeVersion":1,"position":[400,0],"parameters":{}},
	    {"id":"o","name":"Anything else","type":"n8n-nodes-base.noOp","typeVersion":1,"position":[400,100],"parameters":{}}
	  ],
	  "connections": {
	    "Manual": {"main":[[{"node":"Classify","type":"main","index":0}]]},
	    "Model": {"ai_languageModel":[[{"node":"Classify","type":"ai_languageModel","index":0}]]},
	    "Classify": {"main":[[{"node":"Billing","type":"main","index":0}],[{"node":"Bug","type":"main","index":0}],
	                         [{"node":"Anything else","type":"main","index":0}]]}
	  }
	}`)
	// The import checks the graph's shape with the credential attached as a
	// stand-in, so no blocking issue but the credential means it compiles.
	for _, issue := range result.Unsupported {
		if issue.Severity == n8n.SeverityBlocking && issue.Field != "credentials" {
			t.Errorf("blocking issue %+v, want none but the credential", issue)
		}
		if issue.Field == "options.fallback" {
			t.Errorf("fallback reported as %+v, want it carried", issue)
		}
	}
	classifier := nodeByName(result.Document, "Classify")
	options, _ := classifier.Parameters["options"].(map[string]any)
	if options["fallback"] != "other" {
		t.Fatalf("options = %#v, want the Other branch on", classifier.Parameters["options"])
	}
	other := nodeByName(result.Document, "Anything else")
	carried := false
	for _, connection := range result.Document.Connections {
		if connection.Source.NodeID == classifier.ID && connection.Target.NodeID == other.ID && connection.Source.Port == "2" {
			carried = true
		}
	}
	if !carried {
		t.Fatalf("connections = %#v, want the Other output (port 2) wired to %q", result.Document.Connections, other.Name)
	}

	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	for _, node := range exported.Document.Nodes {
		if node.Name == "Classify" {
			exportedOptions, _ := node.Parameters["options"].(map[string]any)
			if exportedOptions["fallback"] != "other" {
				t.Fatalf("exported options = %#v, want fallback other", node.Parameters["options"])
			}
		}
	}

	// Closest is this server's own: n8n gets its default, Discard Item, and
	// the report says the choice changed. So is a category to fall back to.
	closest := result.Document
	closest.Nodes = append([]workflow.Node(nil), result.Document.Nodes...)
	for index := range closest.Nodes {
		if closest.Nodes[index].ID == classifier.ID {
			parameters := maps.Clone(closest.Nodes[index].Parameters)
			parameters["options"] = map[string]any{"fallback": "closest", "fallbackCategory": "Sales"}
			closest.Nodes[index].Parameters = parameters
		}
	}
	closest.Connections = nil
	exported, err = n8n.Export(closest, registry(t))
	if err != nil {
		t.Fatalf("Export(closest) error = %v", err)
	}
	for _, node := range exported.Document.Nodes {
		if node.Name == "Classify" {
			if exportedOptions, _ := node.Parameters["options"].(map[string]any); len(exportedOptions) != 0 {
				t.Errorf("exported options = %#v, want none that n8n does not know", exportedOptions)
			}
		}
	}
	reported := map[string]bool{}
	for _, issue := range exported.Lossy {
		reported[issue.Field] = true
	}
	if !reported["options.fallback"] || !reported["options.fallbackCategory"] {
		t.Errorf("lossy = %+v, want both choices reported", exported.Lossy)
	}
}
