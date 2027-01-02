package nodes

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Hugging Face Inference Model supplies a model served through Hugging
// Face's Inference Providers to an agent, a chain or any other node with a
// Model input. It is named after n8n's lmOpenHuggingFaceInference, so an
// imported node maps by the identity on the last segment.
//
// n8n's node is a text-completion model that LangChain sends to the
// text-generation task. No inference provider serves that task any more, and
// the models that do answer are served as chat models, so this node speaks
// the OpenAI-compatible chat completions API the router publishes. The agent
// and the chain already send their prompt as messages, so nothing upstream
// notices the difference beyond the model having to be a chat (instruct)
// model.
const (
	HuggingFaceInferenceModelExecutorID = "core.huggingFaceInferenceModel"
	HuggingFaceInferenceModelNodeType   = "kilasflow.lmOpenHuggingFaceInference"

	// HuggingFaceInferenceBaseURL is Hugging Face's OpenAI-compatible router,
	// the one address a node that names no custom endpoint calls. It is kept
	// here alone so that a move of the router is one line.
	HuggingFaceInferenceBaseURL = "https://router.huggingface.co/v1"

	// DefaultHuggingFaceInferenceModel is what a new node offers: an
	// instruct model the router's providers serve for chat. n8n's own default
	// (mistralai/Mistral-Nemo-Base-2407) is a base model, which the router
	// does not serve as a chat model.
	DefaultHuggingFaceInferenceModel = "meta-llama/Llama-3.1-8B-Instruct"

	// HuggingFaceOptionEndpointURL is n8n's name for the custom endpoint.
	HuggingFaceOptionEndpointURL = "endpointUrl"
)

func huggingFaceInferenceModelNode() node.Definition {
	return node.Definition{
		Type:        HuggingFaceInferenceModelNodeType,
		Version:     workflow.V(1),
		Credentials: []node.CredentialRequirement{{Type: HuggingFaceCredentialType, Required: true}},
		DisplayName: "Hugging Face Inference Model",
		Description: "Supplies a model served through Hugging Face Inference Providers to an AI Agent or a chain.",
		Category:    "AI",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:face-grinning"},
		IconColor:   "#a855f7",
		Subtitle:    "{{ $parameter.model }}",
		Outputs:     []workflow.Port{{Name: "model", Kind: workflow.ConnectionLanguageModel}},
		Parameters: []node.PropertyDefinition{
			{
				Key: connectNoticeKey, Label: "Connect this to an AI agent or a chain", Kind: node.PropertyNotice,
				Description: "A model is configuration for an agent or a chain rather than a step of its own. " +
					"Wire its Model output into their Model input.",
			},
			{
				// A plain name, as n8n's is: the router serves models from
				// many providers, and a name may pin one with a suffix such as
				// :novita or :fastest.
				Key: "model", Label: "Model", Kind: node.PropertyString, Required: true, Default: DefaultHuggingFaceInferenceModel,
				Description: "A chat (instruct) model on the Hub that an inference provider serves, such as " + DefaultHuggingFaceInferenceModel +
					". Add :provider to pin one, such as :together. A base model with no chat template is not served.",
			},
			{Key: "stream", Label: "Stream output", Kind: node.PropertyBoolean, Default: true},
			huggingFaceInferenceModelOptions(),
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     HuggingFaceInferenceModelExecutorID,
		Validate:       validateHuggingFaceInferenceModel,
		ValidateNew:    checkModelOptions,
	}
}

// huggingFaceInferenceModelOptions is n8n's Options collection with its names
// and defaults, less Top K, which the chat completions API does not take, plus
// the two transport options every model here carries.
func huggingFaceInferenceModelOptions() node.PropertyDefinition {
	return node.PropertyDefinition{
		Key: modelOptionsKey, Label: "Options", Kind: node.PropertyCollection,
		Description: "An option you do not add is not sent, so the provider applies its own default.",
		Fields: []node.PropertyDefinition{
			{
				Key: HuggingFaceOptionEndpointURL, Label: "Custom inference endpoint", Kind: node.PropertyString,
				Description: "The URL of a dedicated Inference Endpoint or another OpenAI-compatible server to call instead of the router; " +
					"/v1 is added when it does not end in it. Its host must be in the credential's Allowed domains, " +
					"which hold only Hugging Face's own hosts until the owner adds it.",
			},
			{
				Key: ModelOptionFrequencyPenalty, Label: "Frequency penalty", Kind: node.PropertyNumber, Default: float64(0),
				TypeOptions: &node.TypeOptions{MinValue: numberBound(-2), MaxValue: numberBound(2)},
				Description: "Positive values discourage the model from repeating a line it has already produced.",
			},
			{
				Key: ModelOptionMaxTokens, Label: "Maximum number of tokens", Kind: node.PropertyNumber, Default: float64(128),
				TypeOptions: &node.TypeOptions{MaxValue: numberBound(32768)},
				Description: "How many tokens the answer may run to.",
			},
			{
				Key: ModelOptionMaxRetries, Label: "Max retries", Kind: node.PropertyNumber, Default: float64(defaultModelMaxRetries),
				TypeOptions: &node.TypeOptions{MinValue: numberBound(0)},
				Description: "How many times a rate-limited or failed request is sent again.",
			},
			{
				Key: ModelOptionPresencePenalty, Label: "Presence penalty", Kind: node.PropertyNumber, Default: float64(0),
				TypeOptions: &node.TypeOptions{MinValue: numberBound(-2), MaxValue: numberBound(2)},
				Description: "Positive values push the model towards topics it has not raised yet.",
			},
			{
				Key: ModelOptionTemperature, Label: "Sampling temperature", Kind: node.PropertyNumber, Default: float64(1),
				TypeOptions: &node.TypeOptions{MinValue: numberBound(0), MaxValue: numberBound(2)},
				Description: "Lower is less random; zero is sent as zero.",
			},
			{
				Key: ModelOptionTimeout, Label: "Timeout", Kind: node.PropertyNumber, Default: float64(60000),
				TypeOptions: &node.TypeOptions{MinValue: numberBound(0)},
				Description: "How long one model request may wait, in milliseconds. Above this deployment's ceiling the node is refused rather than quietly given less.",
			},
			{
				Key: ModelOptionTopP, Label: "Top P", Kind: node.PropertyNumber, Default: float64(1),
				TypeOptions: &node.TypeOptions{MinValue: numberBound(0), MaxValue: numberBound(1)},
				Description: "Nucleus sampling. Alter this or the temperature, not both.",
			},
		},
	}
}

func validateHuggingFaceInferenceModel(n workflow.Node) error {
	if statementText(n.Parameters, "model") == "" {
		return fmt.Errorf("model is required")
	}
	if id, found := n.Credentials[HuggingFaceCredentialType]; !found || strings.TrimSpace(id) == "" {
		return fmt.Errorf("a %s credential holding the access token is required", HuggingFaceCredentialType)
	}
	if endpoint, literal := mapValue(n.Parameters[modelOptionsKey])[HuggingFaceOptionEndpointURL].(string); literal &&
		!strings.Contains(endpoint, "{{") && strings.TrimSpace(endpoint) != "" {
		if _, err := huggingFaceInferenceBaseURL(endpoint); err != nil {
			return err
		}
	}
	return nil
}

// huggingFaceInferenceBaseURL is where the node's chat completions go: the
// router, or the custom endpoint with /v1 added when it lacks it. Text
// Generation Inference, which a dedicated endpoint runs, serves the OpenAI
// routes under /v1.
func huggingFaceInferenceBaseURL(endpoint string) (string, error) {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return HuggingFaceInferenceBaseURL, nil
	}
	parsed, err := url.Parse(endpoint)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
		return "", fmt.Errorf("the custom inference endpoint %q is not an http or https URL", endpoint)
	}
	if parsed.User != nil {
		return "", fmt.Errorf("the custom inference endpoint carries a user name or password; put the token in the credential instead")
	}
	parsed.RawQuery, parsed.Fragment = "", ""
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	if !strings.HasSuffix(parsed.Path, "/v1") {
		parsed.Path += "/v1"
	}
	parsed.RawPath = ""
	return parsed.String(), nil
}

// executeHuggingFaceInferenceModel emits the model descriptor. The descriptor
// carries the credential id, never the token; the agent or chain resolves the
// token when it calls the model, and checks the address against the
// credential's Allowed domains and the deployment's outbound policy first.
func executeHuggingFaceInferenceModel(ctx context.Context, ir workflow.IRNode, _ workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	credentialID := strings.TrimSpace(ir.Credentials[HuggingFaceCredentialType])
	if credentialID == "" {
		return nil, fmt.Errorf("node %q: a %s credential is required", ir.Name, HuggingFaceCredentialType)
	}
	if _, err := resolveModelCredential(ctx, ir, request, credentialID, HuggingFaceCredentialType); err != nil {
		return nil, err
	}
	model := strings.TrimSpace(textValue(ir.Parameters["model"], DefaultHuggingFaceInferenceModel))
	if model == "" {
		return nil, fmt.Errorf("node %q: model is required", ir.Name)
	}
	options := mapValue(ir.Parameters[modelOptionsKey])
	baseURL, err := huggingFaceInferenceBaseURL(textValue(options[HuggingFaceOptionEndpointURL], ""))
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	descriptor := modelDescriptorFor(ir, credentialID, HuggingFaceCredentialType, model, baseURL)
	copyPresentOptions(descriptor, options, samplingOptionKeys)
	copyPresentOptions(descriptor, options, []string{ModelOptionTimeout, ModelOptionMaxRetries})
	return workflow.NodeOutput{{{JSON: map[string]any{descriptorKey: descriptor}}}}, nil
}
