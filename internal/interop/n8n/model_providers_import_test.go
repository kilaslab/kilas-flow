package n8n_test

// FEAT-ppnetz: n8n's Anthropic and Azure OpenAI chat models import onto the
// native nodes, Gemini embeddings onto the Embeddings node, and an Ollama
// node's address-only credential is a note rather than a blocking issue.

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// agentWithModel is Manual → AI Agent ← one model sub-node.
func agentWithModel(modelNode string) string {
	return fmt.Sprintf(`{
  "name": "Model provider",
  "nodes": [
    {"id": "m", "name": "Manual", "type": "n8n-nodes-base.manualTrigger", "typeVersion": 1, "position": [0, 0], "parameters": {}},
    {"id": "a", "name": "AI Agent", "type": "@n8n/n8n-nodes-langchain.agent", "typeVersion": 1.7, "position": [200, 0],
     "parameters": {"promptType": "define", "text": "Say hello."}},
    %s
  ],
  "connections": {
    "Manual": {"main": [[{"node": "AI Agent", "type": "main", "index": 0}]]},
    "Model": {"ai_languageModel": [[{"node": "AI Agent", "type": "ai_languageModel", "index": 0}]]}
  }
}`, modelNode)
}

func exportRoundTrip(t *testing.T, document workflow.Document, name string) n8n.Node {
	t.Helper()
	exported, err := n8n.Export(document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	for _, candidate := range exported.Document.Nodes {
		if candidate.Name == name {
			return candidate
		}
	}
	t.Fatalf("node %q was not exported", name)
	return n8n.Node{}
}

func TestTheAnthropicChatModelImportsAsTheNativeNode(t *testing.T) {
	t.Parallel()
	result := importFixture(t, agentWithModel(`{"id": "c", "name": "Model", "type": "@n8n/n8n-nodes-langchain.lmChatAnthropic",
     "typeVersion": 1.3, "position": [200, 200],
     "parameters": {"model": {"__rl": true, "mode": "list", "value": "claude-sonnet-4-5-20250929", "cachedResultName": "Claude Sonnet 4.5"},
       "options": {"maxTokensToSample": 2048, "temperature": 0.2, "topK": 10, "thinking": true, "thinkingBudget": 4096, "unknownKnob": 1}},
     "credentials": {"anthropicApi": {"id": "9", "name": "Anthropic account"}}}`))
	model := nodeByName(result.Document, "Model")
	if model.Type != nodes.AnthropicChatModelNodeType {
		t.Fatalf("imported as %q, want %q", model.Type, nodes.AnthropicChatModelNodeType)
	}
	locator, _ := model.Parameters["model"].(map[string]any)
	if locator["value"] != "claude-sonnet-4-5-20250929" || locator["mode"] != "list" {
		t.Errorf("model = %#v, want n8n's locator carried", model.Parameters["model"])
	}
	options, _ := model.Parameters["options"].(map[string]any)
	if options["maxTokensToSample"] != float64(2048) || options["temperature"] != 0.2 || options["topK"] != float64(10) ||
		options["thinking"] != true || options["thinkingBudget"] != float64(4096) {
		t.Errorf("options = %#v, want n8n's carried under its own names", options)
	}
	if _, kept := options["unknownKnob"]; kept {
		t.Error("an option with no counterpart was carried")
	}
	named := false
	for _, issue := range result.Unsupported {
		named = named || (issue.NodeName == "Model" && issue.Field == "options.unknownKnob")
	}
	if !named {
		t.Error("the dropped option was not named")
	}
	// The credential is the one blocking issue, and it names what to attach.
	for _, issue := range blockingFor(result, "Model") {
		if issue.Field != "credentials" || !strings.Contains(issue.Reason, `anthropicApi "Anthropic account"`) {
			t.Errorf("unexpected blocking issue %#v", issue)
		}
	}

	back := exportRoundTrip(t, result.Document, "Model")
	if back.Type != "@n8n/n8n-nodes-langchain.lmChatAnthropic" {
		t.Fatalf("exported as %q", back.Type)
	}
	exportedOptions, _ := back.Parameters["options"].(map[string]any)
	if exportedOptions["maxTokensToSample"] != float64(2048) || exportedOptions["thinking"] != true {
		t.Errorf("exported options = %#v", back.Parameters["options"])
	}
	if exportedLocator, _ := back.Parameters["model"].(map[string]any); exportedLocator["value"] != "claude-sonnet-4-5-20250929" {
		t.Errorf("exported model = %#v", back.Parameters["model"])
	}
}

func TestAnAnthropicModelImportedAsABareNameBecomesALocator(t *testing.T) {
	t.Parallel()
	result := importFixture(t, agentWithModel(`{"id": "c", "name": "Model", "type": "@n8n/n8n-nodes-langchain.lmChatAnthropic",
     "typeVersion": 1.2, "position": [200, 200], "parameters": {"model": "claude-3-5-haiku-20241022", "options": {}}}`))
	locator, _ := nodeByName(result.Document, "Model").Parameters["model"].(map[string]any)
	if locator["value"] != "claude-3-5-haiku-20241022" || locator["mode"] != "id" {
		t.Errorf("model = %#v, want the bare name as a typed locator", locator)
	}
}

func TestTheAzureOpenAIChatModelImportsWithItsDeployment(t *testing.T) {
	t.Parallel()
	result := importFixture(t, agentWithModel(`{"id": "c", "name": "Model", "type": "@n8n/n8n-nodes-langchain.lmChatAzureOpenAi",
     "typeVersion": 1, "position": [200, 200],
     "parameters": {"model": "prod-gpt-4o", "options": {"temperature": 0.1, "maxTokens": 500}},
     "credentials": {"azureOpenAiApi": {"id": "3", "name": "Azure"}}}`))
	model := nodeByName(result.Document, "Model")
	if model.Type != nodes.AzureOpenAIChatModelNodeType {
		t.Fatalf("imported as %q, want %q", model.Type, nodes.AzureOpenAIChatModelNodeType)
	}
	if model.Parameters["model"] != "prod-gpt-4o" {
		t.Errorf("model = %#v, want the deployment name as a string", model.Parameters["model"])
	}
	options, _ := model.Parameters["options"].(map[string]any)
	if options["temperature"] != 0.1 || options["maxTokens"] != float64(500) {
		t.Errorf("options = %#v", options)
	}
	for _, issue := range blockingFor(result, "Model") {
		if issue.Field != "credentials" {
			t.Errorf("unexpected blocking issue %#v", issue)
		}
	}
	back := exportRoundTrip(t, result.Document, "Model")
	if back.Type != "@n8n/n8n-nodes-langchain.lmChatAzureOpenAi" || back.Parameters["model"] != "prod-gpt-4o" {
		t.Errorf("exported = %s %#v", back.Type, back.Parameters)
	}
}

func TestAnAzureModelSignedInWithEntraIDSaysWhatToAttach(t *testing.T) {
	t.Parallel()
	result := importFixture(t, agentWithModel(`{"id": "c", "name": "Model", "type": "@n8n/n8n-nodes-langchain.lmChatAzureOpenAi",
     "typeVersion": 1, "position": [200, 200],
     "parameters": {"authentication": "azureEntraCognitiveServicesOAuth2Api", "model": "prod", "options": {}}}`))
	found := false
	for _, issue := range blockingFor(result, "Model") {
		found = found || (issue.Field == "authentication" && strings.Contains(issue.Reason, "azureOpenAiApi"))
	}
	if !found {
		t.Errorf("issues = %#v, want the Entra ID sign-in named as blocking", result.Unsupported)
	}
}

func TestGeminiEmbeddingsImportOntoTheEmbeddingsNode(t *testing.T) {
	t.Parallel()
	fixture := strings.Replace(simpleVectorStoreFixture,
		`{"id": "e", "name": "Embeddings Ollama", "type": "@n8n/n8n-nodes-langchain.embeddingsOllama", "typeVersion": 1, "position": [400, 600],
     "parameters": {"model": "nomic-embed-text:latest"}, "credentials": {"ollamaApi": {"id": "1", "name": "Ollama"}}}`,
		`{"id": "e", "name": "Embeddings Ollama", "type": "@n8n/n8n-nodes-langchain.embeddingsGoogleGemini", "typeVersion": 1, "position": [400, 600],
     "parameters": {"modelName": "models/gemini-embedding-001"}, "credentials": {"googlePalmApi": {"id": "1", "name": "Gemini"}}}`, 1)
	if fixture == simpleVectorStoreFixture {
		t.Fatal("the fixture did not change; the replacement no longer matches")
	}
	result := importFixture(t, fixture)
	embeddings := nodeByName(result.Document, "Embeddings Ollama")
	if embeddings.Type != nodes.EmbeddingsNodeType {
		t.Fatalf("imported as %q, want %q", embeddings.Type, nodes.EmbeddingsNodeType)
	}
	if embeddings.Parameters["model"] != "gemini-embedding-001" ||
		embeddings.Parameters["baseUrl"] != "https://generativelanguage.googleapis.com/v1beta/openai" ||
		embeddings.Parameters["mode"] != "cluster" {
		t.Errorf("parameters = %#v, want Gemini's OpenAI-compatible endpoint and the model without models/", embeddings.Parameters)
	}
	noted := false
	for _, issue := range result.Unsupported {
		noted = noted || (issue.NodeName == "Embeddings Ollama" && strings.Contains(issue.Reason, "googleGeminiApi"))
	}
	if !noted {
		t.Error("the import does not say which credential to attach")
	}
}

// TestAnOllamaCredentialIsANoteNotABlockingIssue: n8n's ollamaApi credential
// holds Ollama's address and no secret, and the native nodes run without a
// credential, so leaving it behind blocks nothing.
func TestAnOllamaCredentialIsANoteNotABlockingIssue(t *testing.T) {
	t.Parallel()
	for _, modelNode := range []string{
		`{"id": "c", "name": "Model", "type": "@n8n/n8n-nodes-langchain.lmChatOllama", "typeVersion": 1, "position": [200, 200],
		  "parameters": {"model": "llama3.2:latest", "options": {}}, "credentials": {"ollamaApi": {"id": "1", "name": "Ollama account"}}}`,
	} {
		result := importFixture(t, agentWithModel(modelNode))
		if blocking := blockingFor(result, "Model"); len(blocking) != 0 {
			t.Errorf("blocking issues = %#v, want none for an address-only credential", blocking)
		}
		noted := false
		for _, issue := range result.Unsupported {
			if issue.NodeName == "Model" && issue.Field == "credentials" {
				noted = issue.Severity != n8n.SeverityBlocking && strings.Contains(issue.Reason, "No credential is needed")
			}
		}
		if !noted {
			t.Errorf("issues = %#v, want a non-blocking note saying no credential is needed", result.Unsupported)
		}
	}

	result := importFixture(t, simpleVectorStoreFixture)
	if blocking := blockingFor(result, "Embeddings Ollama"); len(blocking) != 0 {
		t.Errorf("Embeddings Ollama blocking issues = %#v, want none", blocking)
	}
	for _, issue := range result.Unsupported {
		if issue.NodeName == "Embeddings Ollama" && strings.Contains(issue.Reason, "bearer credential") {
			t.Errorf("the note still asks for a bearer credential: %s", issue.Reason)
		}
	}
}
