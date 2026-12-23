package n8n_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
)

// A loader with n8n's character splitter and one with its token splitter
// import onto this server's splitters, wired to the loader over
// ai_textSplitter, and go back as the n8n types with their parameters. The
// token splitter's import says its tokens are estimated.
func TestCharacterAndTokenSplittersImportAndExport(t *testing.T) {
	t.Parallel()

	fixture := `{
	  "name": "Splitters",
	  "nodes": [
	    {"id":"l1","name":"Loader A","type":"@n8n/n8n-nodes-langchain.documentDefaultDataLoader","typeVersion":1,"position":[0,0],"parameters":{}},
	    {"id":"c","name":"Character Text Splitter","type":"@n8n/n8n-nodes-langchain.textSplitterCharacterTextSplitter","typeVersion":1,"position":[0,200],
	     "parameters":{"separator":"\n\n","chunkSize":500,"chunkOverlap":50}},
	    {"id":"l2","name":"Loader B","type":"@n8n/n8n-nodes-langchain.documentDefaultDataLoader","typeVersion":1,"position":[300,0],"parameters":{}},
	    {"id":"k","name":"Token Splitter","type":"@n8n/n8n-nodes-langchain.textSplitterTokenSplitter","typeVersion":1,"position":[300,200],
	     "parameters":{"chunkSize":300,"chunkOverlap":30}}
	  ],
	  "connections": {
	    "Character Text Splitter": {"ai_textSplitter": [[{"node":"Loader A","type":"ai_textSplitter","index":0}]]},
	    "Token Splitter": {"ai_textSplitter": [[{"node":"Loader B","type":"ai_textSplitter","index":0}]]}
	  }
	}`
	result := importFixture(t, fixture)
	character := nodeByName(result.Document, "Character Text Splitter")
	token := nodeByName(result.Document, "Token Splitter")
	if character.Type != n8n.CharacterTextSplitterNodeType || token.Type != n8n.TokenTextSplitterNodeType {
		t.Fatalf("imported as %s and %s", character.Type, token.Type)
	}
	if character.Parameters["separator"] != "\n\n" {
		t.Errorf("separator = %#v", character.Parameters["separator"])
	}
	lossy := 0
	for _, issue := range result.Unsupported {
		if issue.Severity == n8n.SeverityLossy && strings.Contains(issue.Reason, "cl100k_base") {
			lossy++
			continue
		}
		if issue.Field == "topology" {
			// The fixture is the cluster alone, with no trigger feeding it.
			continue
		}
		if issue.Field == "jsonMode" && issue.Severity == n8n.SeverityLossy {
			// The loaders are at n8n's default, which loads the whole item.
			continue
		}
		t.Errorf("unexpected issue %+v", issue)
	}
	if lossy != 1 {
		t.Errorf("token splitter lossy notes = %d, want 1: %#v", lossy, result.Unsupported)
	}
	wired := 0
	for _, connection := range result.Document.Connections {
		if connection.Kind == "ai_textSplitter" {
			wired++
		}
	}
	if wired != 2 {
		t.Errorf("ai_textSplitter connections = %d, want 2", wired)
	}

	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	want := map[string]struct{ typ, parameters string }{
		"Character Text Splitter": {"@n8n/n8n-nodes-langchain.textSplitterCharacterTextSplitter", `{"chunkOverlap":50,"chunkSize":500,"separator":"\n\n"}`},
		"Token Splitter":          {"@n8n/n8n-nodes-langchain.textSplitterTokenSplitter", `{"chunkOverlap":30,"chunkSize":300}`},
	}
	for _, candidate := range exported.Document.Nodes {
		expected, listed := want[candidate.Name]
		if !listed {
			continue
		}
		parameters, _ := json.Marshal(candidate.Parameters)
		if candidate.Type != expected.typ || string(parameters) != expected.parameters {
			t.Errorf("%s exported as %s %s, want %s %s", candidate.Name, candidate.Type, parameters, expected.typ, expected.parameters)
		}
	}
}
