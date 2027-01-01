package n8n

import (
	"fmt"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The chat and embeddings models whose providers this server reaches through
// adapters of their own (Anthropic, Azure OpenAI) or through an
// OpenAI-compatible endpoint (Gemini embeddings).

// n8nAnthropicOptionKeys are the members of n8n's Anthropic Chat Model
// options collection that this server's node carries under the same names.
var n8nAnthropicOptionKeys = []string{"maxTokensToSample", "temperature", "topK", "topP", "thinkingBudget"}

// n8nAnthropicFallbackModel is written when an imported node names no model.
// n8n reads an absent model as its default at the node's typeVersion, which
// has changed from release to release; the name is written explicitly and
// reported, so the node says what it will call.
const n8nAnthropicFallbackModel = "claude-sonnet-4-5"

// anthropicModelToKilas maps n8n's Anthropic Chat Model onto this server's.
// The model is a locator from typeVersion 1.3 and a bare name below it; both
// are read. The options keep n8n's names, including maxTokensToSample.
func anthropicModelToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	if locatorName(node.Parameters["model"]) == "" {
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "model",
			Reason: fmt.Sprintf("the node names no model, which n8n reads as its default at this version; "+
				"%s was written explicitly — check it is the model you meant", n8nAnthropicFallbackModel),
		})
	}
	parameters := map[string]any{"model": modelLocator(node.Parameters["model"], n8nAnthropicFallbackModel)}

	options, _ := node.Parameters["options"].(map[string]any)
	carried := map[string]any{}
	for _, key := range sortedKeys(options) {
		switch {
		case slices.Contains(n8nAnthropicOptionKeys, key):
			if value, ok := numberOrExpression(options[key]); ok {
				carried[key] = value
				continue
			}
		case key == "thinking":
			if enabled, ok := options[key].(bool); ok {
				carried[key] = enabled
				continue
			}
		}
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: "options." + key,
			Reason: fmt.Sprintf("the %q option has no counterpart on this server's Anthropic Chat Model and was not carried; "+
				"the model runs with Anthropic's own default for it", key),
		})
	}
	if len(carried) > 0 {
		parameters["options"] = carried
	}
	return parameters, issues
}

func anthropicModelToN8N(node workflow.Node) (map[string]any, []Lossy) {
	lossy := make([]Lossy, 0)
	mode := "id"
	if stored, ok := node.Parameters["model"].(map[string]any); ok {
		if declared, _ := stored["mode"].(string); declared != "" {
			mode = declared
		}
	}
	parameters := map[string]any{
		"model": map[string]any{property.LocatorSentinel: true, "mode": mode, "value": locatorName(node.Parameters["model"])},
	}
	options := map[string]any{}
	if stored, ok := node.Parameters["options"].(map[string]any); ok {
		for _, key := range n8nAnthropicOptionKeys {
			if value, ok := numberParameter(stored, key); ok {
				options[key] = value
			}
		}
		if enabled, ok := stored["thinking"].(bool); ok {
			options["thinking"] = enabled
		}
		for _, key := range []string{"timeout", "maxRetries"} {
			if _, present := stored[key]; present {
				lossy = append(lossy, Lossy{
					Severity: SeverityLossy, Field: "options." + key,
					Reason: fmt.Sprintf("n8n's Anthropic Chat Model has no %q option, so the export leaves it out and n8n uses its own.", key),
				})
			}
		}
	}
	parameters["options"] = options
	if base := stringParameter(node.Parameters, "baseUrl"); base != "" && strings.TrimRight(base, "/") != "https://api.anthropic.com" {
		lossy = append(lossy, Lossy{
			Severity: SeverityLossy, Field: "baseUrl",
			Reason: fmt.Sprintf("this model called %s. n8n's Anthropic Chat Model takes its address from the credential, "+
				"so set the URL there after importing.", base),
		})
	}
	return parameters, lossy
}

// azureOpenAIModelToKilas maps n8n's Azure OpenAI Chat Model. Its model is the
// deployment name, a bare string at every published version, and its options
// are the OpenAI node's.
func azureOpenAIModelToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, issues := chatModelToKilas(node, "")
	deployment := locatorName(node.Parameters["model"])
	if strings.HasPrefix(deployment, "=") {
		parameters["model"] = fromN8NValue(deployment)
	} else {
		parameters["model"] = deployment
	}
	if deployment == "" {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "model",
			Reason: "the node names no deployment; enter the deployment name from your Azure OpenAI resource before running",
		})
	}
	// n8n's newer versions offer Entra ID sign-in beside the API key. Only the
	// key is implemented here, so a node that signed in with Entra ID is told
	// what to attach instead.
	if auth := stringParameter(node.Parameters, "authentication"); auth != "" && auth != "azureOpenAiApi" {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "authentication",
			Reason: fmt.Sprintf("this node signed in with %s. This server's Azure OpenAI Chat Model authenticates with the "+
				"resource's API key only: attach an azureOpenAiApi credential before running", auth),
		})
	}
	return parameters, issues
}

func azureOpenAIModelToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := map[string]any{"model": stringParameter(node.Parameters, "model")}
	if expression, ok := node.Parameters["model"].(map[string]any); ok {
		parameters["model"] = toN8NValue(expression)
	}
	options := map[string]any{}
	if stored, ok := node.Parameters["options"].(map[string]any); ok {
		for _, key := range n8nChatModelOptionKeys {
			if value, ok := numberParameter(stored, key); ok {
				options[key] = value
			}
		}
		if stored[nodes.ModelOptionResponseFormat] == nodes.ModelFormatJSON {
			options[nodes.ModelOptionResponseFormat] = nodes.ModelFormatJSON
		}
	}
	parameters["options"] = options
	return parameters, nil
}

// geminiEmbeddingsBaseURL is Gemini's OpenAI-compatible API, the one the
// Gemini chat model is imported onto as well.
const geminiEmbeddingsBaseURL = "https://generativelanguage.googleapis.com/v1beta/openai"

// n8nGeminiEmbeddingsDefaultModel is n8n's default for its Embeddings Google
// Gemini node.
const n8nGeminiEmbeddingsDefaultModel = "models/text-embedding-004"

// embeddingsGoogleGeminiToKilas maps n8n's Embeddings Google Gemini onto this
// server's Embeddings node, pointed at Gemini's OpenAI-compatible API. n8n
// keeps the key in a googlePalmApi credential; here the same key is a
// googleGeminiApi credential, which the note names.
func embeddingsGoogleGeminiToKilas(node Node) (map[string]any, []Unsupported) {
	parameters := map[string]any{"mode": "cluster", "baseUrl": geminiEmbeddingsBaseURL}
	var issues []Unsupported
	name := locatorName(node.Parameters["modelName"])
	switch {
	case strings.HasPrefix(name, "="):
		parameters["model"] = fromN8NValue(name)
	case strings.TrimSpace(name) != "":
		parameters["model"] = strings.TrimPrefix(name, "models/")
	default:
		parameters["model"] = strings.TrimPrefix(n8nGeminiEmbeddingsDefaultModel, "models/")
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "modelName",
			Reason: fmt.Sprintf("the node names no model, which n8n reads as its default, %s; "+
				"that model was written explicitly, because vectors from another model would not match the stored ones",
				n8nGeminiEmbeddingsDefaultModel),
		})
	}
	options, _ := node.Parameters["options"].(map[string]any)
	for _, key := range sortedKeys(options) {
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: "options." + key,
			Reason: fmt.Sprintf("the %q option has no counterpart on this server's Embeddings node and was not carried", key),
		})
	}
	return parameters, append(issues, Unsupported{
		Severity: SeverityLossy, Field: "credentials",
		Reason: "n8n keeps the Gemini key in a googlePalmApi credential; here the same key is a googleGeminiApi credential. " +
			"The base URL was set to Gemini's OpenAI-compatible API, " + geminiEmbeddingsBaseURL + ".",
	})
}

// addressOnlyCredentialTypes are n8n credentials that hold an address and no
// secret. Ollama's is the one in use: a base URL, by default
// http://localhost:11434, and nothing that authenticates. Dropping it loses
// nothing the node needs to run, so it is not a blocking credential issue;
// the node's own translator notes the address it wrote instead.
var addressOnlyCredentialTypes = []string{"ollamaApi"}
