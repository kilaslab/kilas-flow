package nodes

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The chat models whose providers do not speak OpenAI's protocol as it is
// spoken at api.openai.com: Anthropic, which has its own Messages API, and
// Azure OpenAI, which speaks the protocol but addresses a deployment rather
// than a model and signs with an api-key header. Both are named after n8n's
// own node types, so an imported `lmChatAnthropic` or `lmChatAzureOpenAi` maps
// by the identity on the last segment, as the OpenAI and OpenRouter ones do.
const (
	AnthropicChatModelExecutorID   = "core.anthropicChatModel"
	AzureOpenAIChatModelExecutorID = "core.azureOpenAiChatModel"

	AnthropicChatModelNodeType   = "kilasflow.lmChatAnthropic"
	AzureOpenAIChatModelNodeType = "kilasflow.lmChatAzureOpenAi"

	// AnthropicCredentialType and AzureOpenAICredentialType are n8n's IDs,
	// so an imported node names the credential it already asks for.
	AnthropicCredentialType   = "anthropicApi"
	AzureOpenAICredentialType = "azureOpenAiApi"
)

// Anthropic's option keys, n8n's names verbatim. maxTokensToSample is the name
// n8n's Anthropic node gives what the others call maxTokens; it is stored
// under n8n's name and sent as max_tokens.
const (
	AnthropicOptionMaxTokens      = "maxTokensToSample"
	AnthropicOptionTopK           = "topK"
	AnthropicOptionThinking       = "thinking"
	AnthropicOptionThinkingBudget = "thinkingBudget"
)

// defaultAnthropicModel is what a new node offers. Any current model works;
// the node only names it.
const defaultAnthropicModel = "claude-opus-5-5"

func anthropicChatModelProvider() chatModelProvider {
	return chatModelProvider{
		nodeType:       AnthropicChatModelNodeType,
		executorID:     AnthropicChatModelExecutorID,
		icon:           "builtin:asterisk",
		displayName:    "Anthropic Chat Model",
		description:    "Supplies a Claude model from Anthropic to an AI Agent.",
		credentialType: AnthropicCredentialType,
		baseURL:        ai.DefaultAnthropicBaseURL,
		defaultModel:   defaultAnthropicModel,
		modelHint:      defaultAnthropicModel,
		defaultTimeout: 60000,
	}
}

func anthropicChatModelNode() node.Definition {
	provider := anthropicChatModelProvider()
	return node.Definition{
		Type:        provider.nodeType,
		Version:     workflow.V(1),
		Credentials: []node.CredentialRequirement{{Type: provider.credentialType, Required: true}},
		DisplayName: provider.displayName,
		Description: provider.description,
		Category:    "AI",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: provider.icon},
		IconColor:   "#a855f7",
		Outputs:     []workflow.Port{{Name: "model", Kind: workflow.ConnectionLanguageModel}},
		Parameters: []node.PropertyDefinition{
			{
				Key: connectNoticeKey, Label: "Connect this to an AI agent", Kind: node.PropertyNotice,
				Description: "A chat model is configuration for an agent rather than a step of its own. " +
					"Wire its Model output into an agent's Chat Model input.",
			},
			{
				Key: "model", Label: "Model", Kind: node.PropertyResourceLocator, Required: true,
				Description: "Choose from Anthropic's catalogue, or type a model name.",
				Default: map[string]any{
					property.LocatorSentinel: true, "mode": "list", "value": provider.defaultModel,
				},
				Modes: []node.PropertyMode{
					{
						Name: "list", Label: "From list", Kind: node.PropertyOptions, Placeholder: "Choose…",
						LoadOptions: &node.OptionsLoader{
							Source: property.LoaderHTTP, Method: http.MethodGet,
							BaseURLParameter: "baseUrl",
							// The credential signs it with x-api-key and
							// anthropic-version, as it signs every call.
							// Anthropic pages its catalogue 20 at a time by
							// default; 1000 is its maximum, one page.
							Endpoint:       "/v1/models?limit=1000",
							CredentialType: provider.credentialType,
							ItemsPath:      "data",
							ValueField:     "id",
							LabelTemplate:  "{{ id }}",
							DependsOn:      []string{"baseUrl"},
						},
					},
					{Name: "id", Label: "By name", Kind: node.PropertyString, Placeholder: provider.modelHint},
				},
			},
			{
				Key: "baseUrl", Label: "Base URL", Kind: node.PropertyString, Default: provider.baseURL,
				Description: "Change this only to reach Anthropic through a gateway or a proxy. The credential's own URL is used when this is left as it is.",
			},
			{Key: "stream", Label: "Stream output", Kind: node.PropertyBoolean, Default: true},
			anthropicModelOptions(provider),
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     provider.executorID,
		Validate:       validateProviderChatModel(provider),
		ValidateNew:    checkModelOptions,
	}
}

// anthropicModelOptions is the Options collection of n8n's Anthropic node:
// its members and their defaults, plus the two transport options every chat
// model here carries.
func anthropicModelOptions(provider chatModelProvider) node.PropertyDefinition {
	return node.PropertyDefinition{
		Key: modelOptionsKey, Label: "Options", Kind: node.PropertyCollection,
		Description: "An option you do not add is not sent, so Anthropic applies its own default. " +
			"The newest Claude models refuse Temperature, Top K and Top P; leave them out for those.",
		Fields: []node.PropertyDefinition{
			{
				Key: AnthropicOptionMaxTokens, Label: "Maximum number of tokens", Kind: node.PropertyNumber,
				Default:     float64(ai.DefaultAnthropicMaxTokens),
				Description: "How many tokens the answer may run to, thinking included. Anthropic requires a bound, so a node that sets none sends 4096.",
			},
			{
				Key: ModelOptionMaxRetries, Label: "Max retries", Kind: node.PropertyNumber, Default: float64(defaultModelMaxRetries),
				TypeOptions: &node.TypeOptions{MinValue: numberBound(0)},
				Description: "How many times a rate-limited, overloaded or failed request is sent again.",
			},
			{
				Key: ModelOptionTemperature, Label: "Sampling temperature", Kind: node.PropertyNumber, Default: float64(0.7),
				TypeOptions: &node.TypeOptions{MinValue: numberBound(0), MaxValue: numberBound(1)},
				Description: "Lower is less random. Not sent while thinking is on, which Anthropic refuses.",
			},
			{
				Key: AnthropicOptionThinking, Label: "Enable thinking", Kind: node.PropertyBoolean, Default: false,
				Description: "Let the model think before it answers. Its thinking is kept across the agent's tool calls, as Anthropic requires.",
			},
			{
				// 0 rather than n8n's 1024: the default model refuses a
				// budget, so the field's default has to be the value that
				// model accepts. A budget is for the older models that
				// require one.
				Key: AnthropicOptionThinkingBudget, Label: "Thinking budget (tokens)", Kind: node.PropertyNumber, Default: float64(0),
				TypeOptions: &node.TypeOptions{MinValue: numberBound(0)},
				Description: "How many tokens the model may think for. 0 lets the model decide (adaptive thinking), which Claude 4.7 and later require; " +
					"models before Claude 4.6 need a budget of at least 1024.",
				VisibleWhen: []node.VisibilityCondition{{Key: AnthropicOptionThinking, Equals: true}},
			},
			{
				Key: ModelOptionTimeout, Label: "Timeout", Kind: node.PropertyNumber, Default: provider.defaultTimeout,
				TypeOptions: &node.TypeOptions{MinValue: numberBound(0)},
				Description: "How long one model request may wait, in milliseconds. Above this deployment's ceiling the node is refused rather than quietly given less.",
			},
			{
				Key: AnthropicOptionTopK, Label: "Top K", Kind: node.PropertyNumber, Default: float64(-1),
				Description: "Sample only from the K likeliest tokens. -1 leaves it to the model.",
			},
			{
				Key: ModelOptionTopP, Label: "Top P", Kind: node.PropertyNumber, Default: float64(1),
				TypeOptions: &node.TypeOptions{MinValue: numberBound(0), MaxValue: numberBound(1)},
				Description: "Nucleus sampling. Alter this or the temperature, not both.",
			},
		},
	}
}

// executeAnthropicChatModel emits an Anthropic model descriptor.
func executeAnthropicChatModel(ctx context.Context, ir workflow.IRNode, _ workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	provider := anthropicChatModelProvider()
	credentialID := strings.TrimSpace(ir.Credentials[provider.credentialType])
	if credentialID == "" {
		return nil, fmt.Errorf("node %q: a %s credential is required", ir.Name, provider.credentialType)
	}
	resolved, err := resolveModelCredential(ctx, ir, request, credentialID, provider.credentialType)
	if err != nil {
		return nil, err
	}
	modelName := locatorText(ir.Parameters["model"])
	if modelName == "" {
		modelName = provider.defaultModel
	}
	descriptor := modelDescriptorFor(ir, credentialID, provider.credentialType, modelName,
		providerBaseURL(provider, ir.Parameters["baseUrl"], resolved.Fields))

	options := mapValue(ir.Parameters[modelOptionsKey])
	copyPresentOptions(descriptor, options, []string{
		ModelOptionTemperature, ModelOptionTopP, AnthropicOptionTopK, AnthropicOptionThinkingBudget,
		ModelOptionTimeout, ModelOptionMaxRetries,
	})
	// Stored under n8n's name, carried under the one every consumer reads.
	if value, present := options[AnthropicOptionMaxTokens]; present && value != nil {
		descriptor[ModelOptionMaxTokens] = numberValue(value)
	}
	if boolOr(options, AnthropicOptionThinking, false) {
		descriptor[AnthropicOptionThinking] = true
	}
	return workflow.NodeOutput{{{JSON: map[string]any{descriptorKey: descriptor}}}}, nil
}

// anthropicOptionsFrom reads the Anthropic-only settings back out of a
// descriptor. A Top K below one is n8n's "unset".
func anthropicOptionsFrom(descriptor map[string]any) ai.AnthropicOptions {
	options := ai.AnthropicOptions{Thinking: boolValue(descriptor[AnthropicOptionThinking])}
	if value := presentNumber(descriptor, AnthropicOptionTopK); value != nil && *value >= 1 {
		topK := int(*value)
		options.TopK = &topK
	}
	if options.Thinking {
		options.ThinkingBudget = positiveInt(numberValue(descriptor[AnthropicOptionThinkingBudget]))
	}
	return options
}

func azureOpenAIChatModelNode() node.Definition {
	return node.Definition{
		Type:        AzureOpenAIChatModelNodeType,
		Version:     workflow.V(1),
		Credentials: []node.CredentialRequirement{{Type: AzureOpenAICredentialType, Required: true}},
		DisplayName: "Azure OpenAI Chat Model",
		Description: "Supplies a model deployed in Azure OpenAI to an AI Agent.",
		Category:    "AI",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:cloud"},
		IconColor:   "#a855f7",
		Subtitle:    "{{ $parameter.model }}",
		Outputs:     []workflow.Port{{Name: "model", Kind: workflow.ConnectionLanguageModel}},
		Parameters: []node.PropertyDefinition{
			{
				Key: connectNoticeKey, Label: "Connect this to an AI agent", Kind: node.PropertyNotice,
				Description: "A chat model is configuration for an agent rather than a step of its own. " +
					"Wire its Model output into an agent's Chat Model input.",
			},
			{
				// A deployment name, which is the resource owner's own label
				// and need not match the model behind it, so it is typed
				// rather than chosen from a model catalogue.
				Key: "model", Label: "Model (deployment) name", Kind: node.PropertyString, Required: true,
				Description: "The name of the deployment in your Azure OpenAI resource, as Deployments in Azure AI Foundry lists it, such as gpt-4o-mini.",
			},
			{Key: "stream", Label: "Stream output", Kind: node.PropertyBoolean, Default: true},
			azureOpenAIModelOptions(),
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     AzureOpenAIChatModelExecutorID,
		Validate:       validateAzureOpenAIChatModel,
		ValidateNew:    checkModelOptions,
	}
}

// azureOpenAIModelOptions is the OpenAI node's collection less what Azure
// does not take through a deployment: the reasoning effort is a model
// setting there, chosen when the deployment was made.
func azureOpenAIModelOptions() node.PropertyDefinition {
	options := chatModelOptions(chatModelProvider{defaultTimeout: 60000})
	fields := make([]node.PropertyDefinition, 0, len(options.Fields))
	for _, field := range options.Fields {
		if field.Key != ModelOptionReasoningEffort {
			fields = append(fields, field)
		}
	}
	options.Fields = fields
	return options
}

func validateAzureOpenAIChatModel(n workflow.Node) error {
	if statementText(n.Parameters, "model") == "" {
		return fmt.Errorf("model (the deployment name) is required")
	}
	if id, found := n.Credentials[AzureOpenAICredentialType]; !found || strings.TrimSpace(id) == "" {
		return fmt.Errorf("a %s credential holding the API key is required", AzureOpenAICredentialType)
	}
	return nil
}

// executeAzureOpenAIChatModel emits an Azure OpenAI model descriptor. Its base
// URL is the resource's endpoint, read from the credential, because that is
// where n8n keeps it too: a deployment belongs to one resource.
func executeAzureOpenAIChatModel(ctx context.Context, ir workflow.IRNode, _ workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	credentialID := strings.TrimSpace(ir.Credentials[AzureOpenAICredentialType])
	if credentialID == "" {
		return nil, fmt.Errorf("node %q: a %s credential is required", ir.Name, AzureOpenAICredentialType)
	}
	resolved, err := resolveModelCredential(ctx, ir, request, credentialID, AzureOpenAICredentialType)
	if err != nil {
		return nil, err
	}
	endpoint := ai.AzureOpenAIEndpoint(resolved.Fields["resourceName"], resolved.Fields["endpoint"])
	if endpoint == "" {
		return nil, fmt.Errorf("node %q: credential %q names neither an endpoint nor a resource name "+
			"(letters, digits and hyphens, the first label of <name>.openai.azure.com)", ir.Name, resolved.Name)
	}
	deployment := strings.TrimSpace(textValue(ir.Parameters["model"], ""))
	if deployment == "" {
		return nil, fmt.Errorf("node %q: model (the deployment name) is required", ir.Name)
	}
	descriptor := modelDescriptorFor(ir, credentialID, AzureOpenAICredentialType, deployment, endpoint)
	options := mapValue(ir.Parameters[modelOptionsKey])
	copyPresentOptions(descriptor, options, samplingOptionKeys)
	copyPresentOptions(descriptor, options, []string{ModelOptionTimeout, ModelOptionMaxRetries})
	copyWordOptions(descriptor, map[string]any{ModelOptionResponseFormat: options[ModelOptionResponseFormat]})
	return workflow.NodeOutput{{{JSON: map[string]any{descriptorKey: descriptor}}}}, nil
}

// chatModelFor builds the adapter a resolved credential's provider speaks.
//
// Anthropic and Azure have adapters of their own; every other credential,
// and no credential at all, is an OpenAI-compatible endpoint.
func chatModelFor(backend *modelBackend, descriptor map[string]any, secret engine.Credential, scoped bool, baseURL, apiKey string) ai.ChatModel {
	switch secret.Type {
	case AnthropicCredentialType:
		model := ai.NewAnthropic(backend.client, baseURL, apiKey, anthropicOptionsFrom(descriptor))
		model.WithCredentialScope(secret.RedirectScope())
		return model
	case AzureOpenAICredentialType:
		model := ai.NewAzureOpenAI(backend.client, baseURL, textValue(descriptor["model"], ""),
			secret.Fields["apiVersion"], apiKey)
		model.WithCredentialScope(secret.RedirectScope())
		return model
	}
	model := ai.NewOpenAICompatible(backend.client, baseURL, apiKey)
	if scoped {
		// The host check covers the base URL; the scope carries the same
		// bound through every redirect the call meets, holds a credential
		// that names no domains to this host, and refuses a step down to
		// plain http, where the key would travel in the clear.
		model.WithCredentialScope(secret.RedirectScope())
	}
	return model
}
