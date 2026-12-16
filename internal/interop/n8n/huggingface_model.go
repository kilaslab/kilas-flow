package n8n

import (
	"fmt"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// n8n's Hugging Face Inference Model (lmOpenHuggingFaceInference, version 1)
// lands on the native node of the same name, whose parameters are n8n's.

// n8nHuggingFaceModelDefault is the model n8n's node reads when the file
// names none.
const n8nHuggingFaceModelDefault = "mistralai/Mistral-Nemo-Base-2407"

// n8nHuggingFaceNumberOptions are the numeric members of n8n's options
// collection that the native node carries under the same names.
var n8nHuggingFaceNumberOptions = []string{"frequencyPenalty", "maxTokens", "presencePenalty", "temperature", "topP"}

// huggingFaceModelProtocolNote says what changed on the wire, once per node:
// the model has to be one the router serves for chat.
const huggingFaceModelProtocolNote = "n8n sent this model's prompt to Hugging Face's text-generation task, which no inference provider serves any more; " +
	"this server sends it to the router's OpenAI-compatible chat completions instead, so the model has to be a chat (instruct) model " +
	"an inference provider serves — check it on the model's Hub page under Inference Providers"

// huggingFaceModelToKilas maps n8n's Hugging Face Inference Model.
func huggingFaceModelToKilas(node Node) (map[string]any, []Unsupported) {
	issues := []Unsupported{{Severity: SeverityLossy, Field: "model", Reason: huggingFaceModelProtocolNote}}
	parameters := map[string]any{}
	switch model, _ := node.Parameters["model"].(string); {
	case strings.TrimSpace(model) != "":
		parameters["model"] = fromN8NValue(model)
	default:
		parameters["model"] = n8nHuggingFaceModelDefault
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "model",
			Reason: fmt.Sprintf("the node names no model, which n8n reads as its default, %s; that model was written explicitly. "+
				"It is a base model, which the router does not serve for chat: pick an instruct model such as %s",
				n8nHuggingFaceModelDefault, nodes.DefaultHuggingFaceInferenceModel),
		})
	}

	options, _ := node.Parameters["options"].(map[string]any)
	carried := map[string]any{}
	for _, key := range sortedKeys(options) {
		switch {
		case key == nodes.HuggingFaceOptionEndpointURL:
			if endpoint, isText := options[key].(string); isText {
				if strings.TrimSpace(endpoint) != "" {
					carried[key] = fromN8NValue(endpoint)
					issues = append(issues, Unsupported{
						Severity: SeverityLossy, Field: "options." + key,
						Reason: "the custom endpoint is called as an OpenAI-compatible server, at its /v1/chat/completions (a dedicated Inference Endpoint " +
							"running Text Generation Inference serves it); its host must also be added to the huggingFaceApi credential's Allowed domains",
					})
				}
				continue
			}
		case key == "topK":
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "options.topK",
				Reason: "the chat completions API takes no Top K, so the option was not carried and the provider samples with its own setting",
			})
			continue
		case slices.Contains(n8nHuggingFaceNumberOptions, key):
			if value, ok := numberParameter(options, key); ok {
				carried[key] = value
				continue
			}
			if text, isText := options[key].(string); isText && strings.HasPrefix(text, "=") {
				carried[key] = fromN8NValue(text)
				continue
			}
		}
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: "options." + key,
			Reason: fmt.Sprintf("the %q option has no counterpart on this server's Hugging Face Inference Model and was not carried; "+
				"the model runs with the provider's own default for it", key),
		})
	}
	if len(carried) > 0 {
		parameters["options"] = carried
	}
	return parameters, issues
}

// huggingFaceModelToN8N writes the node back as n8n's version 1. The two
// transport options have no counterpart there.
func huggingFaceModelToN8N(node workflow.Node) (map[string]any, []Lossy) {
	var lossy []Lossy
	parameters := map[string]any{"model": toN8NValue(node.Parameters["model"])}
	if parameters["model"] == nil {
		parameters["model"] = nodes.DefaultHuggingFaceInferenceModel
	}
	options := map[string]any{}
	if stored, ok := node.Parameters["options"].(map[string]any); ok {
		if endpoint, present := stored[nodes.HuggingFaceOptionEndpointURL]; present && endpoint != nil && endpoint != "" {
			options[nodes.HuggingFaceOptionEndpointURL] = toN8NValue(endpoint)
		}
		for _, key := range n8nHuggingFaceNumberOptions {
			if value, ok := numberParameter(stored, key); ok {
				options[key] = value
			} else if expression, isExpression := stored[key].(map[string]any); isExpression {
				options[key] = toN8NValue(expression)
			}
		}
		for _, key := range []string{nodes.ModelOptionTimeout, nodes.ModelOptionMaxRetries} {
			if _, present := stored[key]; present {
				lossy = append(lossy, Lossy{
					Severity: SeverityLossy, Field: "options." + key,
					Reason: fmt.Sprintf("n8n's Hugging Face Inference Model has no %q option, so the export leaves it out and n8n uses its own.", key),
				})
			}
		}
	}
	parameters["options"] = options
	return parameters, lossy
}
