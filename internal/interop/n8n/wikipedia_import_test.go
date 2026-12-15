package n8n_test

// FEAT-nq1vsx: n8n's Wikipedia tool (10 templates, 19217 among them) imports
// as the native tool instead of a blocking placeholder.

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/nodes"
)

func wikipediaAgentFixture() string {
	return strings.Replace(thinkAgentFixture(`{}`), `"name":"Think","type":"@n8n/n8n-nodes-langchain.toolThink"`, `"name":"Wikipedia","type":"@n8n/n8n-nodes-langchain.toolWikipedia"`, 1)
}

func TestTheWikipediaToolImportsAsTheNativeTool(t *testing.T) {
	t.Parallel()

	fixture := strings.Replace(wikipediaAgentFixture(), `"Think": {"ai_tool"`, `"Wikipedia": {"ai_tool"`, 1)
	result := importFixture(t, fixture)
	tool := nodeByName(result.Document, "Wikipedia")
	if tool.Type != nodes.WikipediaToolNodeType {
		t.Fatalf("imported as %q, want %q", tool.Type, nodes.WikipediaToolNodeType)
	}
	if tool.Parameters["toolDescription"] != nodes.DefaultWikipediaToolDescription || tool.Parameters["language"] != "en" {
		t.Errorf("parameters = %#v, want LangChain's description and English", tool.Parameters)
	}
	if blocking := blockingFor(result, "Wikipedia"); len(blocking) != 0 {
		t.Fatalf("blocking issues = %#v, want none", blocking)
	}

	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	for _, candidate := range exported.Document.Nodes {
		if candidate.Name == "Wikipedia" && candidate.Type != "@n8n/n8n-nodes-langchain.toolWikipedia" {
			t.Fatalf("exported as %q, want n8n's Wikipedia tool", candidate.Type)
		}
	}
	for _, issue := range exported.Lossy {
		if issue.NodeName == "Wikipedia" {
			t.Errorf("lossy = %#v, want none on the Wikipedia tool for an unchanged import", issue)
		}
	}
}

func TestAnotherWikipediaEditionIsNamedOnExport(t *testing.T) {
	t.Parallel()

	fixture := strings.Replace(wikipediaAgentFixture(), `"Think": {"ai_tool"`, `"Wikipedia": {"ai_tool"`, 1)
	result := importFixture(t, fixture)
	for index := range result.Document.Nodes {
		if result.Document.Nodes[index].Name == "Wikipedia" {
			result.Document.Nodes[index].Parameters["language"] = "id"
		}
	}
	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	named := false
	for _, issue := range exported.Lossy {
		if issue.NodeName == "Wikipedia" && issue.Field == "language" {
			named = true
		}
	}
	if !named {
		t.Fatalf("lossy = %#v, want the Indonesian edition named", exported.Lossy)
	}
}
