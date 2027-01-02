package nodes

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// toolsOf runs a sub-node's own executor and gives the tool an agent has for an item.
func toolsOf(t *testing.T, executor *AgentExecutor, kind string, describe engine.ExecutorFunc, ir workflow.IRNode, request engine.Request, item map[string]any) ai.Tool {
	t.Helper()
	emitted, err := orWritten(kind, describe)(context.Background(), ir, nil, request)
	if err != nil {
		t.Fatal(err)
	}
	connected, err := executor.connectTools(context.Background(), workflow.IRNode{Name: "AI Agent"}, emitted[0], request, executor.agentToolFrom)
	if err != nil {
		t.Fatal(err)
	}
	tools, sources, err := connected.forItem(context.Background(), workflow.Item{JSON: item}, nil, 0, connected.sessions())
	if err != nil || len(tools) != 1 || sources[tools[0].Definition().Name] != ir.Name {
		t.Fatalf("forItem() = %v from %v, %v", tools, sources, err)
	}
	return tools[0]
}

func TestTheSearchToolsReadTheirSettingsForTheItem(t *testing.T) {
	t.Parallel()
	marker := func(text string) map[string]any { return map[string]any{"mode": "expression", "value": text} }
	question := json.RawMessage(`{"query":"candi"}`)

	wikipedia := &fakeWikipedia{hits: []string{"Borobudur"}}
	wikipediaServer := httptest.NewServer(wikipedia)
	t.Cleanup(wikipediaServer.Close)
	tool := toolsOf(t, NewAgentExecutor(ai.NewLoopRuntime(), wikipediaTestPolicy(), nil, WithWikipediaEndpoint(wikipediaServer.URL+"/%s/w/api.php")),
		toolKindWikipedia, executeWikipediaTool, workflow.IRNode{Name: "Wikipedia", Type: WikipediaToolNodeType, Parameters: map[string]any{
			"toolDescription": "Looks things up", "language": marker("{{ $json.lang }}"),
		}}, engine.Request{}, map[string]any{"lang": "id"})
	if _, err := tool.Invoke(context.Background(), question); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(wikipedia.paths, "/id/w/api.php") || tool.Definition().Description != "Looks things up" {
		t.Errorf("asked %q as %+v", wikipedia.paths, tool.Definition())
	}

	search := &fakeSerpAPI{answer: map[string]any{"answer_box": map[string]any{"answer": "Borobudur"}}}
	searchServer := httptest.NewServer(search)
	t.Cleanup(searchServer.Close)
	tool = toolsOf(t, NewAgentExecutor(ai.NewLoopRuntime(), wikipediaTestPolicy(), nil, WithSerpAPIEndpoint(searchServer.URL)),
		toolKindSerpAPI, executeSerpAPITool, workflow.IRNode{Name: "Search", Type: SerpAPIToolNodeType, Parameters: map[string]any{
			"toolDescription": "Searches", "options": map[string]any{"gl": marker("{{ $json.country }}")},
		}, Credentials: map[string]string{SerpAPICredentialType: "cred-1"}}, engine.Request{Credentials: serpCredentials{credential: serpKey()}}, map[string]any{"country": "id"})
	if _, err := tool.Invoke(context.Background(), question); err != nil {
		t.Fatal(err)
	}
	if country := search.queries[0].Get("gl"); country != "id" {
		t.Errorf("searched in %q", country)
	}
}

// A descriptor can come from pinned data or a file, and says what it likes. It is read only as
// the sub-node it says it is, never run as a step that writes.
func TestAWrittenDescriptorRunsNothingButItsDescription(t *testing.T) {
	t.Parallel()
	executor := NewAgentExecutor(ai.NewLoopRuntime(), wikipediaTestPolicy(), nil)
	reader := subNodeReader{executor: executor}
	for name, descriptor := range map[string]map[string]any{
		"a store that deletes":   {"kind": toolKindVectorStore, modelNodeTypeKey: VectorStoreNodeType, modelWrittenKey: map[string]any{"operation": "delete", "collection": "docs"}},
		"a mode worked out late": {"kind": toolKindVectorStore, modelNodeTypeKey: VectorStoreNodeType, modelWrittenKey: map[string]any{"mode": map[string]any{"mode": "expression", "value": "{{ 'insert' }}"}, "collection": "docs"}},
		"another kind":           {"kind": toolKindMCP, modelNodeTypeKey: VectorStoreNodeType, modelWrittenKey: map[string]any{"mode": "retrieve-as-tool", "collection": "docs"}},
		"no sub-node":            {"kind": toolKindVectorStore, modelNodeTypeKey: HTTPToolNodeType, modelWrittenKey: map[string]any{"mode": "retrieve-as-tool"}},
	} {
		read, err := reader.read(context.Background(), descriptor, engine.Request{}.ExpressionContext(workflow.Item{}, nil, 0))
		if err == nil {
			t.Errorf("%s: read as %v", name, read)
		}
	}
}
