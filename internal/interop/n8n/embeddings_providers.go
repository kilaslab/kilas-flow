package n8n

import (
	"fmt"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// n8n's embeddings nodes whose providers have APIs of their own (FEAT-gcq50s):
// Azure OpenAI, Cohere, Mistral Cloud and Hugging Face Inference. Each lands on
// a native node of the same name whose parameters are n8n's, so the
// translation carries the model and the options it knows, names what it does
// not, and writes back the same shape.

// embeddingsProviderShape is what one n8n node carries: the key its model is
// under, the default n8n reads when it is absent (empty when the node has
// none), and the members of its options collection this server honours.
type embeddingsProviderShape struct {
	label        string
	modelKey     string
	defaultModel string
	optionKeys   []string
	// retired lists models the provider no longer serves: a node on one
	// imports with a blocking issue, since it can only fail when it runs.
	retired []string
}

// n8nCohereDefaultModel is what n8n's Cohere embeddings node reads an absent
// model as. Cohere retired it, with the other v2 embed models, on 2026-04-04.
const n8nCohereDefaultModel = "embed-english-v2.0"

var cohereRetiredModels = []string{"embed-english-v2.0", "embed-english-light-v2.0", "embed-multilingual-v2.0"}

var (
	azureEmbeddingsShape = embeddingsProviderShape{
		label: "Embeddings Azure OpenAI", modelKey: "model",
		optionKeys: []string{"batchSize", "stripNewLines", "timeout", "dimensions"},
	}
	cohereEmbeddingsShape = embeddingsProviderShape{
		label: "Embeddings Cohere", modelKey: "modelName", defaultModel: n8nCohereDefaultModel,
		retired: cohereRetiredModels,
	}
	mistralEmbeddingsShape = embeddingsProviderShape{
		label: "Embeddings Mistral Cloud", modelKey: "model", defaultModel: nodes.DefaultMistralCloudEmbeddingsModel,
		optionKeys: []string{"batchSize", "stripNewLines"},
	}
	huggingFaceEmbeddingsShape = embeddingsProviderShape{
		label: "Embeddings Hugging Face Inference", modelKey: "modelName", defaultModel: nodes.DefaultHuggingFaceEmbeddingsModel,
		optionKeys: []string{"endpointUrl", "provider"},
	}
)

// toKilas carries the model and the known options. A model left at n8n's
// default is written out, because vectors from another model would not match
// the ones a collection already holds.
func (shape embeddingsProviderShape) toKilas(node Node) (map[string]any, []Unsupported) {
	parameters := map[string]any{}
	var issues []Unsupported
	switch name := locatorName(node.Parameters[shape.modelKey]); {
	case strings.TrimSpace(name) != "":
		parameters[shape.modelKey] = fromN8NValue(name)
	case shape.defaultModel != "":
		parameters[shape.modelKey] = shape.defaultModel
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: shape.modelKey,
			Reason: fmt.Sprintf("the node names no model, which n8n reads as its default, %s; "+
				"that model was written explicitly, because vectors from another model would not match the stored ones", shape.defaultModel),
		})
	default:
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: shape.modelKey,
			Reason: "the node names no deployment; enter the name of the embeddings deployment in your Azure OpenAI resource before running",
		})
	}
	if model, _ := parameters[shape.modelKey].(string); slices.Contains(shape.retired, strings.TrimSpace(model)) {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: shape.modelKey,
			Reason: fmt.Sprintf("%s is a model the provider has retired, so every call to it fails; "+
				"pick a current model (for Cohere, a v3 embed model) and embed the stored documents again, since its vectors will not match the old ones", model),
		})
	}
	options, _ := node.Parameters["options"].(map[string]any)
	carried := map[string]any{}
	for _, key := range sortedKeys(options) {
		if slices.Contains(shape.optionKeys, key) {
			carried[key] = fromN8NValue(options[key])
			continue
		}
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: "options." + key,
			Reason: fmt.Sprintf("the %q option has no counterpart on this server's %s node and was not carried", key, shape.label),
		})
	}
	if len(carried) > 0 {
		parameters["options"] = carried
	}
	return parameters, issues
}

// toN8N writes the same parameters back under n8n's names.
func (shape embeddingsProviderShape) toN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := map[string]any{}
	if model, present := node.Parameters[shape.modelKey]; present && model != nil && model != "" {
		parameters[shape.modelKey] = toN8NValue(model)
	} else if shape.defaultModel != "" {
		parameters[shape.modelKey] = shape.defaultModel
	}
	if len(shape.optionKeys) == 0 {
		return parameters, nil
	}
	options := map[string]any{}
	if stored, ok := node.Parameters["options"].(map[string]any); ok {
		for _, key := range shape.optionKeys {
			if value, present := stored[key]; present && value != nil {
				options[key] = toN8NValue(value)
			}
		}
	}
	parameters["options"] = options
	return parameters, nil
}

func embeddingsAzureOpenAiToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, issues := azureEmbeddingsShape.toKilas(node)
	// n8n's newer versions offer Entra ID sign-in beside the API key. Only
	// the key is implemented here, so a node that signed in with Entra ID is
	// told what to attach instead.
	if auth := stringParameter(node.Parameters, "authentication"); auth != "" && auth != nodes.AzureOpenAICredentialType {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "authentication",
			Reason: fmt.Sprintf("this node signed in with %s. This server's Embeddings Azure OpenAI authenticates with the "+
				"resource's API key only: attach an %s credential before running", auth, nodes.AzureOpenAICredentialType),
		})
	}
	return parameters, issues
}

func embeddingsAzureOpenAiToN8N(node workflow.Node) (map[string]any, []Lossy) {
	return azureEmbeddingsShape.toN8N(node)
}

func embeddingsCohereToKilas(node Node) (map[string]any, []Unsupported) {
	return cohereEmbeddingsShape.toKilas(node)
}

func embeddingsCohereToN8N(node workflow.Node) (map[string]any, []Lossy) {
	return cohereEmbeddingsShape.toN8N(node)
}

func embeddingsMistralCloudToKilas(node Node) (map[string]any, []Unsupported) {
	return mistralEmbeddingsShape.toKilas(node)
}

func embeddingsMistralCloudToN8N(node workflow.Node) (map[string]any, []Lossy) {
	return mistralEmbeddingsShape.toN8N(node)
}

func embeddingsHuggingFaceInferenceToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, issues := huggingFaceEmbeddingsShape.toKilas(node)
	// n8n routes a model to any of Hugging Face's inference providers. Only
	// Hugging Face's own feature-extraction pipeline is implemented here, so
	// another provider would run the model somewhere the author did not pick.
	options, _ := node.Parameters["options"].(map[string]any)
	if provider := strings.TrimSpace(fmt.Sprint(options["provider"])); options["provider"] != nil &&
		provider != "" && provider != "auto" && provider != "hf-inference" {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "options.provider",
			Reason: fmt.Sprintf("the node runs its model on the %s inference provider. This server calls Hugging Face's own "+
				"inference (hf-inference) only: set the provider to auto or hf-inference, or name an Inference Endpoint, before running", provider),
		})
	}
	return parameters, issues
}

func embeddingsHuggingFaceInferenceToN8N(node workflow.Node) (map[string]any, []Lossy) {
	return huggingFaceEmbeddingsShape.toN8N(node)
}
