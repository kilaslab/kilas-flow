package n8n_test

// n8n's Hugging Face Inference Model imports onto the native node of the same
// name, feeding a chain as it did in n8n, and goes back out as it came.

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/nodes"
)

const hfModelN8NType = "@n8n/n8n-nodes-langchain.lmOpenHuggingFaceInference"

// hfModelFixture is Manual → Basic LLM Chain ← the model, named Model, with
// the huggingFaceApi credential as n8n writes the reference.
func hfModelFixture(parameters string) string {
	return fmt.Sprintf(`{
  "name": "Hugging Face model",
  "nodes": [
    {"id": "m", "name": "Manual", "type": "n8n-nodes-base.manualTrigger", "typeVersion": 1, "position": [0, 0], "parameters": {}},
    {"id": "c", "name": "Chain", "type": "@n8n/n8n-nodes-langchain.chainLlm", "typeVersion": 1.4, "position": [200, 0],
     "parameters": {"promptType": "define", "text": "Write a tweet about {{ $json.topic }}"}},
    {"id": "h", "name": "Model", "type": %q, "typeVersion": 1, "position": [200, 200],
     "parameters": %s,
     "credentials": {"huggingFaceApi": {"id": "3", "name": "Hugging Face account"}}}
  ],
  "connections": {
    "Manual": {"main": [[{"node": "Chain", "type": "main", "index": 0}]]},
    "Model": {"ai_languageModel": [[{"node": "Chain", "type": "ai_languageModel", "index": 0}]]}
  }
}`, hfModelN8NType, parameters)
}

func hfModelIssues(result n8n.ImportResult) map[string]n8n.ImportIssue {
	issues := map[string]n8n.ImportIssue{}
	for _, issue := range result.Unsupported {
		if issue.NodeName == "Model" && issue.Field != "credentials" {
			if previous, seen := issues[issue.Field]; seen {
				issue.Reason = previous.Reason + " | " + issue.Reason
			}
			issues[issue.Field] = issue
		}
	}
	return issues
}

// The corpus's shape: a model and an options collection. The model and the
// options the chat API takes are carried; Top K is named as dropped; nothing
// blocks; the export writes the same parameters back at version 1, and they
// import again to the same node.
func TestTheHuggingFaceModelImportsExportsAndImportsAgain(t *testing.T) {
	t.Parallel()
	result := importFixture(t, hfModelFixture(`{
	  "model": "mistralai/Mistral-7B-Instruct-v0.3",
	  "options": {"maxTokens": 512, "temperature": 0.7, "topP": 0.9, "topK": 1, "frequencyPenalty": 0.2, "presencePenalty": 0.1}
	}`))
	imported := nodeByName(result.Document, "Model")
	if imported.Type != nodes.HuggingFaceInferenceModelNodeType {
		t.Fatalf("type = %q, want %s", imported.Type, nodes.HuggingFaceInferenceModelNodeType)
	}
	want := map[string]any{
		"model": "mistralai/Mistral-7B-Instruct-v0.3",
		"options": map[string]any{
			"maxTokens": float64(512), "temperature": 0.7, "topP": 0.9, "frequencyPenalty": 0.2, "presencePenalty": 0.1,
		},
	}
	if !reflect.DeepEqual(imported.Parameters, want) {
		t.Fatalf("parameters = %#v, want %#v", imported.Parameters, want)
	}
	issues := hfModelIssues(result)
	for _, issue := range issues {
		if issue.Severity == n8n.SeverityBlocking {
			t.Errorf("blocking issue %#v", issue)
		}
	}
	if issue, found := issues["options.topK"]; !found || issue.Severity != n8n.SeverityDropped {
		t.Errorf("topK issue = %#v, want it named as dropped", issue)
	}
	if issue, found := issues["model"]; !found || !strings.Contains(issue.Reason, "chat completions") {
		t.Errorf("model issue = %#v, want the change of protocol named", issue)
	}
	if chain := nodeByName(result.Document, "Chain"); chain.Type != "kilasflow.chainLlm" {
		t.Errorf("chain type = %q, want the model to feed a Basic LLM Chain", chain.Type)
	}

	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	var back n8n.Node
	for _, candidate := range exported.Document.Nodes {
		if candidate.Name == "Model" {
			back = candidate
		}
	}
	if back.Type != hfModelN8NType || back.TypeVersion != 1 {
		t.Fatalf("exported %s v%v, want %s v1", back.Type, back.TypeVersion, hfModelN8NType)
	}
	wantBack := map[string]any{
		"model": "mistralai/Mistral-7B-Instruct-v0.3",
		"options": map[string]any{
			"maxTokens": float64(512), "temperature": 0.7, "topP": 0.9, "frequencyPenalty": 0.2, "presencePenalty": 0.1,
		},
	}
	if !reflect.DeepEqual(back.Parameters, wantBack) {
		t.Errorf("exported parameters = %#v, want %#v", back.Parameters, wantBack)
	}
	encoded, err := json.Marshal(exported.Document)
	if err != nil {
		t.Fatalf("the export does not encode: %v", err)
	}
	again := nodeByName(importFixture(t, string(encoded)).Document, "Model")
	if again.Type != imported.Type || !reflect.DeepEqual(again.Parameters, imported.Parameters) {
		t.Errorf("re-import = %s %#v, want %s %#v", again.Type, again.Parameters, imported.Type, imported.Parameters)
	}
}

// A custom endpoint, an expression for the model and an option n8n never had
// cross as written or are named; an absent model is n8n's default written out.
func TestTheHuggingFaceModelImportsItsEdgeShapes(t *testing.T) {
	t.Parallel()
	result := importFixture(t, hfModelFixture(`{
	  "model": "={{ $json.model }}",
	  "options": {"endpointUrl": "https://abc.us-east-1.aws.endpoints.huggingface.cloud", "temperature": "={{ $json.t }}", "seed": 4}
	}`))
	imported := nodeByName(result.Document, "Model")
	model, _ := imported.Parameters["model"].(map[string]any)
	if model["mode"] != "expression" || model["value"] != "{{ $json.model }}" {
		t.Errorf("model = %#v, want the expression", imported.Parameters["model"])
	}
	options, _ := imported.Parameters["options"].(map[string]any)
	if options["endpointUrl"] != "https://abc.us-east-1.aws.endpoints.huggingface.cloud" {
		t.Errorf("endpointUrl = %#v, want it carried", options["endpointUrl"])
	}
	if temperature, _ := options["temperature"].(map[string]any); temperature["mode"] != "expression" {
		t.Errorf("temperature = %#v, want the expression carried", options["temperature"])
	}
	issues := hfModelIssues(result)
	if issue, found := issues["options.endpointUrl"]; !found || !strings.Contains(issue.Reason, "Allowed domains") {
		t.Errorf("endpointUrl issue = %#v, want the allowed domains named", issue)
	}
	if issue, found := issues["options.seed"]; !found || issue.Severity != n8n.SeverityDropped {
		t.Errorf("seed issue = %#v, want it dropped by name", issue)
	}

	bare := importFixture(t, hfModelFixture(`{}`))
	if got := nodeByName(bare.Document, "Model").Parameters["model"]; got != "mistralai/Mistral-Nemo-Base-2407" {
		t.Errorf("model = %#v, want n8n's default written out", got)
	}
	if issue := hfModelIssues(bare)["model"]; !strings.Contains(issue.Reason, "base model") {
		t.Errorf("model issue = %#v, want the base model named", issue)
	}
}
