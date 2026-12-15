package n8n_test

// FEAT-nq1vsx: n8n's SerpAPI tool imports as the native tool instead of a
// blocking placeholder: its options carry over, an option this server does
// not send is named, and its serpApi credential is reported like any other.

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/nodes"
)

func serpAPIAgentFixture(parameters string) string {
	fixture := strings.Replace(thinkAgentFixture(parameters),
		`"name":"Think","type":"@n8n/n8n-nodes-langchain.toolThink"`,
		`"name":"SerpAPI","type":"@n8n/n8n-nodes-langchain.toolSerpApi","credentials":{"serpApi":{"id":"7","name":"SerpAPI account"}}`, 1)
	return strings.Replace(fixture, `"Think": {"ai_tool"`, `"SerpAPI": {"ai_tool"`, 1)
}

func TestTheSerpAPIToolImportsAsTheNativeTool(t *testing.T) {
	t.Parallel()

	result := importFixture(t, serpAPIAgentFixture(`{"options":{"gl":"id","hl":"id","device":"mobile"}}`))
	tool := nodeByName(result.Document, "SerpAPI")
	if tool.Type != nodes.SerpAPIToolNodeType {
		t.Fatalf("imported as %q, want %q", tool.Type, nodes.SerpAPIToolNodeType)
	}
	if tool.Parameters["toolDescription"] != nodes.DefaultSerpAPIToolDescription {
		t.Errorf("toolDescription = %#v, want LangChain's", tool.Parameters["toolDescription"])
	}
	options, _ := tool.Parameters["options"].(map[string]any)
	if options["gl"] != "id" || options["hl"] != "id" || options["device"] != "mobile" {
		t.Errorf("options = %#v, want n8n's carried over", options)
	}
	// The only blocking issue is the credential every imported node with
	// one gets: it arrives unbound and names what it used.
	for _, issue := range blockingFor(result, "SerpAPI") {
		if issue.Field != "credentials" || !strings.Contains(issue.Reason, `serpApi "SerpAPI account"`) {
			t.Errorf("unexpected blocking issue %#v", issue)
		}
	}

	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	for _, candidate := range exported.Document.Nodes {
		if candidate.Name != "SerpAPI" {
			continue
		}
		if candidate.Type != "@n8n/n8n-nodes-langchain.toolSerpApi" {
			t.Fatalf("exported as %q, want n8n's SerpAPI tool", candidate.Type)
		}
		if exportedOptions, _ := candidate.Parameters["options"].(map[string]any); exportedOptions["gl"] != "id" {
			t.Errorf("exported options = %#v", candidate.Parameters["options"])
		}
	}
}

func TestAnUnknownSerpAPIOptionIsNamedOnImport(t *testing.T) {
	t.Parallel()

	result := importFixture(t, serpAPIAgentFixture(`{"options":{"gl":"us","explicitArray":true}}`))
	named := false
	for _, issue := range result.Unsupported {
		if issue.NodeName == "SerpAPI" && issue.Field == "options.explicitArray" {
			named = true
		}
	}
	if !named {
		t.Fatalf("issues = %#v, want the unsupported option named", result.Unsupported)
	}
	options, _ := nodeByName(result.Document, "SerpAPI").Parameters["options"].(map[string]any)
	if _, kept := options["explicitArray"]; kept {
		t.Fatalf("options = %#v, want the unknown option left out", options)
	}
}
