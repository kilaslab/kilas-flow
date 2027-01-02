// The provider app nodes: OpenAI and Google Gemini as steps a workflow calls
// directly, with the model named on the node rather than wired in as a
// sub-node.
//
// n8n ships these as `@n8n/n8n-nodes-langchain.openAi` and
// `@n8n/n8n-nodes-langchain.googleGemini`, and they are the shapes an imported
// workflow most often uses to reach a model: a chat completion, a question
// about a picture, a transcription. Both providers publish OpenAI-compatible
// endpoints, so both nodes run over the same internal/ai adapter the chat
// model sub-node uses — the retries, the per-request timeout and the vision
// parts are that adapter's, not a copy of them here. Google's compatibility
// endpoint is https://generativelanguage.googleapis.com/v1beta/openai, which
// is also what the chat-model mapping for `lmChatGoogleGemini` writes.
//
// The parameter keys mirror n8n's stored names — `modelId`, `messages` with
// its `messageValues` rows, `options` — so an importer maps this node by type
// name alone and the parameters carry across unchanged.
package nodes

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Executor IDs for the provider app nodes.
const (
	OpenAIAppExecutorID       = "core.openAiApp"
	GoogleGeminiAppExecutorID = "core.googleGeminiApp"
)

// Node types for the provider app nodes, named after n8n's own so the mapping
// an importer needs is the identity on the last segment. The Gemini
// credential's ID lives with the other credential types in ai.go.
const (
	OpenAIAppNodeType       = "kilasflow.openAi"
	GoogleGeminiAppNodeType = "kilasflow.googleGemini"
)

// The resources and operations the app nodes carry, under n8n's names.
const (
	appResourceText  = "text"
	appResourceImage = "image"
	appResourceAudio = "audio"

	appOperationMessage    = "message"
	appOperationAnalyze    = "analyze"
	appOperationTranscribe = "transcribe"
	appOperationGenerate   = "generate"
	appOperationTranslate  = "translate"
)

// The tools the OpenAI node's message operation calls, under n8n's names.
const (
	// appToolsPortName is the port connected tools arrive on, named as the
	// AI Agent's is so the two read the same on the canvas and in a run.
	appToolsPortName = "tools"
	// appOptionMaxToolsIterations bounds the model calls of a run with
	// tools, under n8n's option key.
	appOptionMaxToolsIterations = "maxToolsIterations"
	// defaultAppToolsIterations is n8n's own default for the option.
	defaultAppToolsIterations = 15
	// maxAppToolsIterations is the bound this server keeps when the option
	// asks for none: a model that never stops asking for tools ends here
	// rather than spending until the deployment's time limit.
	maxAppToolsIterations = 100
)

// Where else a message's answer is written, for steps that read it where n8n's
// node puts it. AppAnswerKey and the shapes are what the importer writes.
const (
	AppAnswerKey     = "answerAs"
	AppAnswerMessage = "message"
	AppAnswerChoices = "choices"
	// OpenAI's Responses API answers with a list of messages, each with a list
	// of texts. AppAnswerEntries is that list's entries on the item itself.
	AppAnswerOutput  = "output"
	AppAnswerEntries = "entries"
	// Gemini answers with candidates, each with a list of parts.
	AppAnswerParts      = "parts"
	AppAnswerCandidates = "candidates"

	// AppJSONSchemaKey and AppJSONStrictKey hold the JSON Schema of a message's
	// answer, and whether the provider has to guarantee it.
	AppJSONSchemaKey = "jsonSchema"
	AppJSONStrictKey = "jsonSchemaStrict"

	appAnswerContent = "content"
)

// OpenAIAppMaxToolsIterations is the most model calls the OpenAI node's tool
// loop makes in one run, whatever its Max Tool Calls Iterations option asks;
// 0 asks for this bound. The n8n importer names it when it writes 0 for an n8n
// node that ran its tools with no bound at all.
const OpenAIAppMaxToolsIterations = maxAppToolsIterations

// maxTranscriptionUploadBytes is the size OpenAI itself refuses an audio file
// beyond. Refused here with the number named, rather than by the provider
// after the whole upload has crossed the network.
const maxTranscriptionUploadBytes = 25 << 20

// appModelProvider is one provider whose app node speaks the OpenAI
// chat-completions protocol.
type appModelProvider struct {
	nodeType       string
	executorID     string
	displayName    string
	description    string
	credentialType string
	baseURL        string
	defaultModel   string
	modelHint      string
	// modelPrefix is part of the provider's model names and not part of the
	// chat-completions endpoint's: Gemini lists `models/<id>` and completes
	// with `<id>`.
	modelPrefix    string
	artworkKey     string
	accent         string
	defaultTimeout float64
}

func openAIAppProvider() appModelProvider {
	return appModelProvider{
		nodeType:       OpenAIAppNodeType,
		executorID:     OpenAIAppExecutorID,
		displayName:    "OpenAI",
		description:    "Calls OpenAI directly: message a model, read or draw an image, transcribe, translate or speak audio.",
		credentialType: OpenAICredentialType,
		baseURL:        "https://api.openai.com/v1",
		defaultModel:   "gpt-4o-mini",
		modelHint:      "gpt-4o-mini; gpt-image-1, tts-1 or whisper-1 for media",
		artworkKey:     "openai",
		accent:         "#10a37f",
		defaultTimeout: 60000,
	}
}

func googleGeminiAppProvider() appModelProvider {
	return appModelProvider{
		nodeType:       GoogleGeminiAppNodeType,
		executorID:     GoogleGeminiAppExecutorID,
		displayName:    "Google Gemini",
		description:    "Messages a Gemini model through Google's OpenAI-compatible endpoint.",
		credentialType: GoogleGeminiCredentialType,
		baseURL:        "https://generativelanguage.googleapis.com/v1beta/openai",
		defaultModel:   "gemini-2.5-flash",
		modelHint:      "gemini-2.5-flash",
		modelPrefix:    "models/",
		artworkKey:     "gemini",
		accent:         "#4285f4",
		defaultTimeout: 60000,
	}
}

// appAPIKeyFields names the field each accepted credential type keeps its key
// in, on the same pattern as the chat models' table: a credential added to the
// registry needs one entry here and no new control flow.
var appAPIKeyFields = map[string]string{
	OpenAICredentialType:       "apiKey",
	GoogleGeminiCredentialType: "apiKey",
}

func openAIAppNode() node.Definition       { return appModelNode(openAIAppProvider(), true) }
func googleGeminiAppNode() node.Definition { return appModelNode(googleGeminiAppProvider(), false) }

// appModelNode builds one provider's app node definition.
//
// The OpenAI node carries the full resource surface (text, image, audio); the
// Gemini node carries the one resource its templates use — the chat message,
// which is also the one operation this server runs for it.
func appModelNode(provider appModelProvider, fullSurface bool) node.Definition {
	resource := node.PropertyDefinition{
		Key: "resource", Label: "Resource", Kind: node.PropertyOptions, Required: true, Default: appResourceText,
		Options: []node.PropertyOption{
			{Label: "Text", Value: appResourceText},
			{Label: "Image", Value: appResourceImage},
			{Label: "Audio", Value: appResourceAudio},
		},
		Description: "Which kind of call to make.",
	}
	operation := node.PropertyDefinition{
		// Initial and no Default: what a stored step without an operation runs
		// follows its resource (see appResourceOperation), and one default
		// would show an image step as Message a Model.
		Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Initial: appOperationMessage,
		Options: offeredBy(map[string][]string{
			appResourceText:  {appOperationMessage},
			appResourceImage: {appOperationAnalyze, appOperationGenerate},
			appResourceAudio: {appOperationTranscribe, appOperationTranslate, appOperationGenerate},
		}, []node.PropertyOption{
			{Label: "Message a model", Value: appOperationMessage},
			{Label: "Analyze image", Value: appOperationAnalyze},
			{Label: "Transcribe audio", Value: appOperationTranscribe},
			{Label: "Translate audio to English", Value: appOperationTranslate},
			{Label: "Generate", Value: appOperationGenerate},
		}),
		Description: "What to do with the model. Left empty, it messages the model, analyzes the image or transcribes the audio. Generate draws with an image model such as gpt-image-1, or speaks with a voice model such as tts-1; transcribe and translate use whisper-1.",
	}
	if !fullSurface {
		resource = node.PropertyDefinition{
			Key: "resource", Label: "Resource", Kind: node.PropertyOptions, Required: true, Default: appResourceText,
			Options:     []node.PropertyOption{{Label: "Text", Value: appResourceText}},
			Description: "The chat message, sent through Gemini's OpenAI-compatible endpoint.",
		}
		operation = node.PropertyDefinition{
			Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: appOperationMessage,
			Options:     []node.PropertyOption{{Label: "Message a model", Value: appOperationMessage}},
			Description: "Messages the model with the message list below.",
		}
	}
	parameters := []node.PropertyDefinition{
		resource,
		operation,
		{
			// A locator rather than a select, for the same reason as the chat
			// model nodes: a catalogue this server could not fetch — an
			// expired key, an outage, a model released this morning — must not
			// leave the user with an empty dropdown and no way to name a model
			// at all. The key is n8n's own `modelId`, so an imported node's
			// stored locator carries across unchanged.
			Key: "modelId", Label: "Model", Kind: node.PropertyResourceLocator, Required: true,
			Description: "Choose from the provider's catalogue, or type a model name.",
			Default: map[string]any{
				property.LocatorSentinel: true, "mode": "list", "value": provider.defaultModel,
			},
			Modes: []node.PropertyMode{
				{
					Name: "list", Label: "From list", Kind: node.PropertyOptions, Placeholder: "Choose…",
					LoadOptions: &property.OptionsLoader{
						Source: property.LoaderHTTP, Method: http.MethodGet,
						BaseURLParameter: "baseUrl",
						Endpoint:         "/models",
						CredentialType:   provider.credentialType,
						ItemsPath:        "data",
						ValueField:       "id",
						LabelTemplate:    "{{ id }}",
						// Changing the address means a different catalogue, so
						// the list is discarded rather than kept from the
						// previous one.
						DependsOn: []string{"baseUrl"},
					},
				},
				{Name: "id", Label: "By name", Kind: node.PropertyString, Placeholder: provider.modelHint},
			},
		},
		{
			Key: "baseUrl", Label: "Base URL", Kind: node.PropertyString, Default: provider.baseURL,
			Description: "Change this only to reach the provider through a gateway or a proxy.",
		},
		appMessagesParameter(),
		{
			Key: "jsonOutput", Label: "Output content as JSON", Kind: node.PropertyBoolean, Default: false,
			Description: "Ask the model for a JSON object. The parsed object is also written to the item's output field.",
			VisibleWhen: []node.VisibilityCondition{{Key: "resource", Equals: appResourceText}},
		},
	}
	if !fullSurface {
		parameters = append(parameters, node.PropertyDefinition{
			Key: AppAnswerKey, Label: "Write the answer as", Kind: node.PropertyOptions, Default: appAnswerContent,
			Options: []node.PropertyOption{
				{Label: "content", Value: appAnswerContent},
				{Label: "content.parts[0].text", Value: AppAnswerParts},
				{Label: "candidates[0].content.parts[0].text", Value: AppAnswerCandidates},
			},
			Description: "Where the next steps find the answer. Steps made in n8n read it under parts, or under candidates when Simplify Output was off. " +
				"Both also write the whole text as mergedResponse.",
		})
	}
	if fullSurface {
		parameters = append(parameters,
			node.PropertyDefinition{
				Key: AppJSONSchemaKey, Label: "JSON Schema", Kind: node.PropertyJSON, TypeOptions: &node.TypeOptions{Rows: 6},
				Description: "The shape the object has to have. Left empty, the model may answer with any JSON object.",
				VisibleWhen: []node.VisibilityCondition{{Key: "resource", Equals: appResourceText}, {Key: "jsonOutput", Equals: true}},
			},
			node.PropertyDefinition{
				Key: AppJSONStrictKey, Label: "Strict schema", Kind: node.PropertyBoolean, Default: false,
				Description: "OpenAI then guarantees the shape. It takes only schemas that list every property in required and set additionalProperties to false.",
				VisibleWhen: []node.VisibilityCondition{{Key: "resource", Equals: appResourceText}, {Key: "jsonOutput", Equals: true}},
			},
			node.PropertyDefinition{
				Key: AppAnswerKey, Label: "Also write the answer as", Kind: node.PropertyOptions, Default: appAnswerContent,
				Options: []node.PropertyOption{
					{Label: "Nothing else, only content", Value: appAnswerContent},
					{Label: "message.content", Value: AppAnswerMessage},
					{Label: "choices[0].message.content", Value: AppAnswerChoices},
					{Label: "output[0].content[0].text", Value: AppAnswerOutput},
					{Label: "0.content[0].text", Value: AppAnswerEntries},
				},
				Description: "The answer is always in content. Steps made in n8n read it in one of the other places, which depends on the version of its OpenAI node " +
					"and on Simplify Output, and with JSON output they read the parsed object there.",
				DisplayOptions: node.Visibility{
					Show: []node.Condition{{Key: "resource", Values: []any{appResourceText, appResourceImage}}},
					Hide: []node.Condition{{Key: "operation", Values: []any{appOperationGenerate}}},
				},
			},
			node.PropertyDefinition{
				Key: "text", Label: "Prompt", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Rows: 4}, Required: true,
				Description: "What to ask about the image, or the picture to draw. Supports expressions.",
				VisibleWhen: []node.VisibilityCondition{{Key: "resource", Equals: appResourceImage}},
			},
			node.PropertyDefinition{
				Key: "imageUrls", Label: "Image URLs", Kind: node.PropertyString,
				Description: "Addresses of pictures that the provider can open by itself, separated by commas. Left empty, the picture is read from the binary field below. Supports expressions.",
				DisplayOptions: node.Visibility{
					Show: []node.Condition{{Key: "resource", Values: []any{appResourceImage}}},
					Hide: []node.Condition{{Key: "operation", Values: []any{appOperationGenerate}}},
				},
			},
			node.PropertyDefinition{
				Key: "binaryInput", Label: "Input binary field", Kind: node.PropertyString, Default: "data",
				Description: "The binary field of the incoming item holding the image, or the audio file. Several images are named with commas between them.",
				// Shown for the operations that read a file: every one but
				// generate. An unset operation never hides it, so a node that
				// leaves the operation to its resource still shows the field.
				DisplayOptions: node.Visibility{
					Show: []node.Condition{{Key: "resource", Values: []any{appResourceImage, appResourceAudio}}},
					Hide: []node.Condition{{Key: "operation", Values: []any{appOperationGenerate}}},
				},
			},
			node.PropertyDefinition{
				Key: "language", Label: "Language", Kind: node.PropertyString,
				Description: "The spoken language of the audio, as an ISO-639-1 code such as en or nl. Leave it empty to auto-detect.",
				DisplayOptions: node.Visibility{
					Show: []node.Condition{{Key: "resource", Values: []any{appResourceAudio}}},
					Hide: []node.Condition{{Key: "operation", Values: []any{appOperationGenerate, appOperationTranslate}}},
				},
			},
		)
		parameters = append(parameters, appMediaParameters()...)
	}
	options := appModelOptions(provider)
	inputs := mainInput()
	var portsFor func(map[string]any, workflow.TypeVersion) ([]workflow.Port, []workflow.Port)
	if fullSurface {
		// Only the OpenAI node calls tools, and only on its message
		// operation, as n8n's does: its Gemini sibling has no tools port.
		options.Fields = append(options.Fields, node.PropertyDefinition{
			Key: appOptionMaxToolsIterations, Label: "Max tool calls iterations", Kind: node.PropertyNumber,
			Default:     float64(defaultAppToolsIterations),
			TypeOptions: &node.TypeOptions{MinValue: numberBound(0), MaxValue: numberBound(maxAppToolsIterations)},
			Description: "With tools connected to a Message a model step: how many times the model may be called while it asks for tools. One call can ask for several tools. At most " + fmt.Sprint(maxAppToolsIterations) + ": a larger value, and 0, mean " + fmt.Sprint(maxAppToolsIterations) + ", this server's own bound; the run also stops at the deployment's model time limit.",
		})
		inputs = appToolInputs()
		portsFor = appModelPortsFor
	}
	parameters = append(parameters, options)
	return node.Definition{
		Type:        provider.nodeType,
		Version:     workflow.V(1),
		Credentials: []node.CredentialRequirement{{Type: provider.credentialType, Required: true}},
		DisplayName: provider.displayName,
		Description: provider.description,
		Category:    "AI",
		Group:       []node.NodeGroup{node.GroupTransform},
		// A provider's own mark is the node's own artwork rather than a shared
		// glyph: it is served by the icon route and needs no editor change.
		Icon:      &node.NodeIcon{Light: provider.artworkKey},
		IconLight: appProviderArtwork(provider),
		IconColor: provider.accent,
		Subtitle:  "{{ $parameter.resource }}: {{ $parameter.operation }}",
		// An unconfigured node is a Message a Model step, so the catalogue
		// advertises its tools port; PortsFor takes it away for the media
		// operations, which never call a tool.
		Inputs:         inputs,
		Outputs:        mainOutput(),
		PortsFor:       portsFor,
		Parameters:     parameters,
		SharedSettings: sharedSettings(),
		ExecutorID:     provider.executorID,
		Validate:       validateAppModelNode(provider, fullSurface),
		ValidateNew:    checkModelOptions,
	}
}

// appMessagesParameter is the ordered message list both app nodes carry, in
// n8n's shape: a fixed collection of rows under `messageValues`, each a role
// and its content.
func appMessagesParameter() node.PropertyDefinition {
	return node.PropertyDefinition{
		Key: "messages", Label: "Messages", Kind: node.PropertyFixedCollection, Required: true,
		TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add message"},
		Description: "The conversation sent to the model, in order. Each row's content supports expressions.",
		VisibleWhen: []node.VisibilityCondition{{Key: "resource", Equals: appResourceText}},
		Groups: []node.PropertyGroup{{
			Key: "messageValues", Label: "Message",
			Fields: []node.PropertyDefinition{
				{
					Key: "role", Label: "Role", Kind: node.PropertyOptions, Default: chainRoleHuman,
					Options: []node.PropertyOption{
						{Label: "User", Value: chainRoleHuman},
						{Label: "Assistant", Value: chainRoleAI},
						{Label: "System", Value: chainRoleSystem},
					},
					Description: "Who says this row.",
				},
				{
					Key: "content", Label: "Content", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Rows: 4},
					Description: "The row's text. Supports expressions.",
				},
			},
		}},
	}
}

// appToolInputs are the OpenAI node's inputs on its message operation: the
// items, and as many tools as the step should offer the model, unbounded as
// the AI Agent's tools port is.
func appToolInputs() []workflow.Port {
	return []workflow.Port{
		{Name: "main", Kind: workflow.ConnectionMain},
		{Name: appToolsPortName, DisplayName: "Tools", Kind: workflow.ConnectionTool},
	}
}

// appModelPortsFor gives the OpenAI node its tools port on the one operation
// that calls tools. Mirrored in web/src/lib/workflow-editor/ports.ts
// (openAiInputs) and held to nodes/testdata/ports_for.golden.json.
func appModelPortsFor(parameters map[string]any, _ workflow.TypeVersion) ([]workflow.Port, []workflow.Port) {
	if appCallsTools(parameters) {
		return appToolInputs(), mainOutput()
	}
	return mainInput(), mainOutput()
}

// appCallsTools says whether the node is configured to message a model, the
// operation connected tools serve. It reads the resource and the operation
// as the executor does (appResourceOperation): unset is text, and an unset
// operation is the one its resource runs. A resource or operation held in an
// expression is only known at run time, so the port stays and the run
// refuses tools on any other operation.
func appCallsTools(parameters map[string]any) bool {
	resource, resourceKnown := appPortText(parameters["resource"], appResourceText)
	operation, operationKnown := appPortText(parameters["operation"], "")
	if !resourceKnown || !operationKnown {
		return true
	}
	if resource != appResourceText {
		return false
	}
	return operation == "" || operation == appOperationMessage
}

// appPortText reads a stored string, with fallback for one that is absent or
// empty; any other value cannot be read before the run.
func appPortText(value any, fallback string) (string, bool) {
	switch typed := value.(type) {
	case nil:
		return fallback, true
	case string:
		if typed == "" {
			return fallback, true
		}
		return typed, true
	default:
		return "", false
	}
}

// appModelOptions is the Options collection both app nodes carry: the same
// sampling and transport members the chat model sub-nodes offer, so a user who
// knows one surface knows the other. An option the user does not add is not
// sent, so the provider applies its own default.
func appModelOptions(provider appModelProvider) node.PropertyDefinition {
	return node.PropertyDefinition{
		Key: modelOptionsKey, Label: "Options", Kind: node.PropertyCollection,
		Description: "An option you do not add is not sent, so the provider applies its own default.",
		Fields: []node.PropertyDefinition{
			{
				Key: ModelOptionFrequencyPenalty, Label: "Frequency penalty", Kind: node.PropertyNumber, Default: float64(0),
				TypeOptions: &node.TypeOptions{MinValue: numberBound(-2), MaxValue: numberBound(2)},
			},
			{
				Key: ModelOptionMaxTokens, Label: "Maximum number of tokens", Kind: node.PropertyNumber, Default: float64(-1),
				Description: "How many tokens the completion may run to. -1 leaves it to the model.",
			},
			{
				Key: ModelOptionMaxRetries, Label: "Max retries", Kind: node.PropertyNumber, Default: float64(2),
				TypeOptions: &node.TypeOptions{MinValue: numberBound(0)},
				Description: "How many times a rate-limited or failed model request is sent again. A media request (an image, speech, a transcription) is sent once.",
			},
			{
				Key: ModelOptionPresencePenalty, Label: "Presence penalty", Kind: node.PropertyNumber, Default: float64(0),
				TypeOptions: &node.TypeOptions{MinValue: numberBound(-2), MaxValue: numberBound(2)},
			},
			reasoningEffortOption(),
			{
				Key: ModelOptionTemperature, Label: "Sampling temperature", Kind: node.PropertyNumber, Default: float64(0.7),
				TypeOptions: &node.TypeOptions{MinValue: numberBound(0), MaxValue: numberBound(2)},
			},
			{
				Key: ModelOptionTimeout, Label: "Timeout", Kind: node.PropertyNumber, Default: provider.defaultTimeout,
				TypeOptions: &node.TypeOptions{MinValue: numberBound(0)},
				Description: "How long one request may wait, in milliseconds. Above this deployment's ceiling the node is refused rather than quietly given less.",
			},
			{
				Key: ModelOptionTopP, Label: "Top P", Kind: node.PropertyNumber, Default: float64(1),
				TypeOptions: &node.TypeOptions{MinValue: numberBound(0), MaxValue: numberBound(1)},
			},
		},
	}
}

// appMessageRow is one row of the app node's message list.
type appMessageRow struct {
	Role    string
	Content string
}

// appMessageRole maps a stored role onto the wire role the adapter sends.
// n8n's own OpenAI node stores `user`/`assistant`/`system`; the chain's
// `human`/`ai` spellings are accepted so the two message surfaces agree.
func appMessageRole(role string) (ai.Role, bool) {
	switch role {
	case "", chainRoleHuman, "user":
		return ai.RoleUser, true
	case chainRoleAI, "assistant":
		return ai.RoleAssistant, true
	case chainRoleSystem:
		return ai.RoleSystem, true
	default:
		return "", false
	}
}

// appMessageRows reads the stored messages fixed collection. An
// expression-valued collection is left for run time; a shape this reader
// cannot parse is refused here rather than misread there.
func appMessageRows(value any) ([]appMessageRow, error) {
	if value == nil || expression.IsExpression(value) {
		return nil, nil
	}
	collection, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("messages must be a fixed collection of message rows")
	}
	// n8n's OpenAI/Gemini app nodes name the row list "messageValues"; accept
	// the plain "values" spelling too so documents written either way load.
	raw, present := collection["messageValues"]
	if !present {
		raw, present = collection["values"]
	}
	if !present {
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("messages.messageValues must be a list of message rows")
	}
	rows := make([]appMessageRow, 0, len(list))
	for _, entry := range list {
		fields, ok := entry.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("messages.messageValues must be a list of message rows")
		}
		rows = append(rows, appMessageRow{
			Role:    chainLiteral(fields["role"]),
			Content: chainLiteral(fields["content"]),
		})
	}
	return rows, nil
}

func validateAppModelNode(provider appModelProvider, fullSurface bool) workflow.ConfigValidator {
	return func(n workflow.Node) error {
		if id, found := n.Credentials[provider.credentialType]; !found || strings.TrimSpace(id) == "" {
			return fmt.Errorf("a %s credential holding the API key is required", provider.credentialType)
		}
		if !property.LocatorIsSet(n.Parameters["modelId"]) {
			return fmt.Errorf("modelId is required")
		}
		if !fullSurface {
			if resource := statementText(n.Parameters, "resource"); resource != "" && resource != appResourceText {
				return fmt.Errorf("resource %q is not supported by this node", resource)
			}
			rows, err := appMessageRows(n.Parameters["messages"])
			if err != nil {
				return err
			}
			return validateAppMessageRows(rows)
		}
		resource := statementText(n.Parameters, "resource")
		if resource == "" {
			resource = appResourceText
		}
		operation := statementText(n.Parameters, "operation")
		switch resource {
		case appResourceText:
			if operation != "" && operation != appOperationMessage {
				return fmt.Errorf("text/%s does not exist; this resource runs %q", operation, appOperationMessage)
			}
			rows, err := appMessageRows(n.Parameters["messages"])
			if err != nil {
				return err
			}
			if schema := n.Parameters[AppJSONSchemaKey]; !expression.IsExpression(schema) {
				if _, err := jsonObjectParameter(schema, AppJSONSchemaKey); err != nil {
					return err
				}
			}
			return validateAppMessageRows(rows)
		case appResourceImage:
			switch operation {
			case "", "expression", appOperationAnalyze:
				return nil
			case appOperationGenerate:
				return validateAppImageGeneration(n.Parameters)
			}
			return fmt.Errorf("image/%s does not exist; this resource runs %q or %q", operation, appOperationAnalyze, appOperationGenerate)
		case appResourceAudio:
			switch operation {
			case "", "expression", appOperationTranscribe, appOperationTranslate:
				return nil
			case appOperationGenerate:
				return validateAppSpeech(n.Parameters)
			}
			return fmt.Errorf("audio/%s does not exist; this resource runs %q, %q or %q",
				operation, appOperationTranscribe, appOperationTranslate, appOperationGenerate)
		default:
			return fmt.Errorf("resource %q is not supported", resource)
		}
	}
}

// validateAppMessageRows refuses a role this node cannot send and a row whose
// content is empty text. An expression-valued content is present-but-unknown
// and is judged at run time.
func validateAppMessageRows(rows []appMessageRow) error {
	if len(rows) == 0 {
		return fmt.Errorf("messages needs at least one message row")
	}
	for index, row := range rows {
		if _, known := appMessageRole(row.Role); !known && row.Role != "expression" {
			return fmt.Errorf("message %d has role %q, want user, assistant, or system", index+1, row.Role)
		}
		if strings.TrimSpace(row.Content) == "" {
			return fmt.Errorf("message %d has empty content", index+1)
		}
	}
	return nil
}

// AppModelExecutor runs one provider's app node.
type AppModelExecutor struct {
	provider appModelProvider
	models   modelBackend
	// tools builds the tools connected to a message step, through the same
	// code the AI Agent builds its own with: one shared agent executor, so a
	// tool reaches the same stores, guards and runtimes wherever it is
	// called from. Nil until withTools sets it, and then connected tools are
	// refused: a bare agent executor of its own would build them without the
	// install's memory, datastore, SQL guard, tool forms or JavaScript.
	tools *AgentExecutor
}

// NewAppModelExecutor builds the executor from the deployment's outbound
// policy and model-timeout ceiling, exactly as the agent and chain executors
// are: a model call is an outbound request and cannot reach an address the
// rest of the product refuses, and a node may not wait past the ceiling the
// deployment set.
func NewAppModelExecutor(provider appModelProvider, policy safehttp.Policy, ceiling time.Duration) *AppModelExecutor {
	backend := newModelBackend(policy)
	if ceiling > 0 {
		backend.timeoutCeiling = ceiling
	}
	return &AppModelExecutor{provider: provider, models: backend}
}

// withTools has connected tools built by the deployment's shared agent
// executor, so a datastore, vector store, form or Code tool finds the
// install's own backends. It is the only way an app executor runs tools;
// without it, a step with tools connected fails before any model call.
func (executor *AppModelExecutor) withTools(agent *AgentExecutor) *AppModelExecutor {
	executor.tools = agent
	return executor
}

// defaultMediaTimeout is how long a media request may take when the node names
// no timeout. OpenAI says that a picture can take two minutes, and nothing comes
// before it is done.
const defaultMediaTimeout = 5 * time.Minute

// resolvedAppModel is one provider app node bound to a deployment: the adapter
// to call through, the address it calls, and the settings the node's options
// declared.
type resolvedAppModel struct {
	model   ai.ChatModel
	name    string
	baseURL string
	timeout time.Duration
	// mediaTimeout is how long a picture, speech or a transcription may take.
	mediaTimeout time.Duration
	maxRetries   int
	maxTokens    int
	temperature  *float64
	topP         *float64
	frequency    *float64
	presence     *float64
	effort       string
}

// Execute runs the node once per incoming item.
func (executor *AppModelExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if executor == nil || executor.models.client == nil {
		return nil, fmt.Errorf("node %q: the app model client is not configured", ir.Name)
	}
	secret, err := executor.resolveCredential(ctx, ir, request)
	if err != nil {
		return nil, err
	}
	// An expression in a setting of the model is read for each item.
	varies := holdsExpressionMarker(ir.Parameters["modelId"]) || holdsExpressionMarker(ir.Parameters["baseUrl"]) ||
		holdsExpressionMarker(ir.Parameters[modelOptionsKey])
	var bound resolvedAppModel
	if !varies {
		if bound, err = executor.boundModel(ir, secret); err != nil {
			return nil, err
		}
	}

	items := input["main"]
	if len(items) == 0 {
		items = []workflow.Item{{JSON: map[string]any{}}}
	}
	out, ends := make([]workflow.Item, 0, len(items)), make([]int, 0, len(items))
	// The node run's call log, kept as the chains and the agent keep theirs:
	// it is what the run's row shows and what usage metering counts this
	// node's tokens from.
	calls := ai.NewCallRecorder(request.Scrub)
	connected, err := executor.connectedTools(ctx, ir, input, request)
	if err != nil {
		return nil, err
	}
	var sessions *mcpSessions
	defer func() { sessions.close(ctx) }()
	for index, item := range items {
		calls.BeginItem(index)
		parameters, err := expression.Resolve(ir.Parameters, expressionContext(item, input, request, index))
		if err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		if varies {
			if bound, err = executor.boundModelFor(ir, parameters, secret); err != nil {
				return nil, err
			}
		}
		resource, operation := appResourceOperation(parameters)
		if connected != nil && (resource != appResourceText || operation != appOperationMessage) {
			// Connected tools that this step would never offer the model are
			// a wiring mistake to name, not something to drop quietly.
			return nil, fmt.Errorf("node %q: tools are connected, but %s/%s does not call tools; only Message a model (text/message) does",
				ir.Name, resource, operation)
		}
		switch resource + "/" + operation {
		case appResourceText + "/" + appOperationMessage:
			var tools []ai.Tool
			if connected != nil {
				var sources map[string]string
				sessions = connected.sessions()
				if tools, sources, err = connected.forItem(ctx, item, input, index, sessions); err != nil {
					return nil, err
				}
				nameSources(calls, sources)
			}
			produced, err := executor.message(ctx, ir, request, calls, bound, parameters, tools, item)
			sessions.close(ctx)
			if err != nil {
				return nil, err
			}
			out = append(out, produced)
		case appResourceImage + "/" + appOperationAnalyze:
			produced, err := executor.analyze(ctx, ir, request, calls, bound, parameters, item)
			if err != nil {
				return nil, err
			}
			out = append(out, produced)
		case appResourceImage + "/" + appOperationGenerate:
			produced, err := executor.generateImage(ctx, ir, request, bound, parameters)
			if err != nil {
				return nil, err
			}
			out = append(out, produced...)
		case appResourceAudio + "/" + appOperationTranscribe, appResourceAudio + "/" + appOperationTranslate:
			produced, err := executor.recognizeSpeech(ctx, ir, request, bound, parameters, item,
				operation == appOperationTranslate)
			if err != nil {
				return nil, err
			}
			out = append(out, produced)
		case appResourceAudio + "/" + appOperationGenerate:
			produced, err := executor.generateSpeech(ctx, ir, request, bound, parameters)
			if err != nil {
				return nil, err
			}
			out = append(out, produced)
		default:
			return nil, fmt.Errorf("node %q: resource %q has no operation %q this node runs", ir.Name, resource, operation)
		}
		ends = append(ends, len(out))
	}
	workflow.PairMade(ir.ID, items, out, ends)
	return workflow.NodeOutput{out}, nil
}

// resolveCredential reads and checks the node's own credential, on the same
// pattern the chat models resolve theirs: type checked, key read from the
// field the type declares, and never carried anywhere but into the adapter.
func (executor *AppModelExecutor) resolveCredential(ctx context.Context, ir workflow.IRNode, request engine.Request) (engine.Credential, error) {
	if request.Credentials == nil {
		return engine.Credential{}, fmt.Errorf("node %q: credentials are not available in this runtime", ir.Name)
	}
	resolved, found, err := request.ResolveAttachedCredential(ctx, ir, executor.provider.credentialType)
	if err != nil {
		return engine.Credential{}, err
	}
	if !found {
		return engine.Credential{}, fmt.Errorf("node %q: a %s credential holding the API key is required",
			ir.Name, executor.provider.credentialType)
	}
	if _, known := appAPIKeyFields[resolved.Type]; !known {
		return engine.Credential{}, fmt.Errorf("node %q: credential %q is a %s credential, which this node cannot authenticate with",
			ir.Name, resolved.Name, resolved.Type)
	}
	return resolved, nil
}

// appBaseURL is where the node sends its calls: the node's own base URL when
// it names one other than the provider's, else the one an openAiApi credential
// carries, else the provider's — the same order the chat models resolve in, so
// a credential pointed at an OpenAI-compatible endpoint reaches every OpenAI
// node, as it does in n8n.
func appBaseURL(provider appModelProvider, configured any, credentialFields map[string]string) string {
	if chosen := strings.TrimSpace(textValue(configured, "")); chosen != "" && chosen != provider.baseURL {
		return chosen
	}
	if field, carries := credentialBaseURLFields[provider.credentialType]; carries {
		if fromCredential := strings.TrimSpace(credentialFields[field]); fromCredential != "" {
			return fromCredential
		}
	}
	return provider.baseURL
}

// boundModelFor is boundModel with the values one item gives the settings, held
// to what a written value is held to.
func (executor *AppModelExecutor) boundModelFor(ir workflow.IRNode, parameters map[string]any, secret engine.Credential) (resolvedAppModel, error) {
	if holdsExpressionMarker(ir.Parameters["modelId"]) && strings.TrimSpace(locatorText(parameters["modelId"])) == "" {
		return resolvedAppModel{}, fmt.Errorf("node %q: the expression in Model gave nothing for this item", ir.Name)
	}
	ir.Parameters = cloneMap(parameters)
	if err := numericSettings(modelNumbers, ir.Parameters, mapValue(ir.Parameters[modelOptionsKey])); err != nil {
		return resolvedAppModel{}, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if err := checkModelOptions(workflow.Node{Parameters: ir.Parameters}); err != nil {
		return resolvedAppModel{}, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	return executor.boundModel(ir, secret)
}

// boundModel resolves the node's provider, base URL and options once, before
// any item is served: a misconfigured node fails the run before anything is
// spent.
func (executor *AppModelExecutor) boundModel(ir workflow.IRNode, secret engine.Credential) (resolvedAppModel, error) {
	baseURL := appBaseURL(executor.provider, ir.Parameters["baseUrl"], secret.Fields)
	target, err := url.Parse(baseURL)
	if err != nil {
		return resolvedAppModel{}, fmt.Errorf("node %q: the base URL is not a valid URL", ir.Name)
	}
	if err := executor.models.policy.CheckURL(target); err != nil {
		return resolvedAppModel{}, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	// The credential's own domain scope binds the call exactly as it binds an
	// HTTP Request node's: a key scoped to a provider cannot be aimed at
	// another host by editing one parameter here.
	if !secret.AllowsHost(target.Host) {
		return resolvedAppModel{}, fmt.Errorf("node %q: credential %q is not allowed for host %q",
			ir.Name, secret.Name, target.Hostname())
	}
	options := mapValue(ir.Parameters[modelOptionsKey])
	descriptor := map[string]any{}
	copyPresentOptions(descriptor, options, []string{ModelOptionTimeout})
	timeout, err := executor.models.modelTimeout(descriptor)
	if err != nil {
		return resolvedAppModel{}, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	mediaTimeout := timeout
	if numberValue(descriptor[ModelOptionTimeout]) <= 0 {
		mediaTimeout = max(timeout, min(defaultMediaTimeout, executor.models.runTimeout()))
	}
	maxRetries := defaultModelMaxRetries
	if value, present := options[ModelOptionMaxRetries]; present && value != nil {
		maxRetries = positiveInt(numberValue(value))
	}
	apiKey := secret.Fields[appAPIKeyFields[secret.Type]]
	model := ai.NewOpenAICompatible(executor.models.client, baseURL, apiKey)
	if secret.ID != "" {
		// The host check above covers the base URL; the scope carries the
		// same bound through every redirect the call meets.
		model.WithCredentialScope(secret.RedirectScope())
	}
	name := locatorText(ir.Parameters["modelId"])
	if name == "" {
		name = executor.provider.defaultModel
	}
	// The locator may carry the provider's listing prefix, which the
	// completions endpoint does not want.
	name = strings.TrimPrefix(name, executor.provider.modelPrefix)
	return resolvedAppModel{
		model:        model,
		name:         name,
		baseURL:      baseURL,
		timeout:      timeout,
		mediaTimeout: mediaTimeout,
		maxRetries:   maxRetries,
		maxTokens:    positiveInt(numberValue(options[ModelOptionMaxTokens])),
		temperature:  presentNumber(options, ModelOptionTemperature),
		topP:         presentNumber(options, ModelOptionTopP),
		frequency:    presentNumber(options, ModelOptionFrequencyPenalty),
		presence:     presentNumber(options, ModelOptionPresencePenalty),
		effort:       strings.TrimSpace(textValue(options[ModelOptionReasoningEffort], "")),
	}, nil
}

// appResourceOperation reads the resource and the operation, defaulting the
// operation to the one its resource runs when the document left it unset.
func appResourceOperation(parameters map[string]any) (string, string) {
	resource := textValue(parameters["resource"], appResourceText)
	operation := textValue(parameters["operation"], "")
	switch {
	case operation != "":
	case resource == appResourceImage:
		operation = appOperationAnalyze
	case resource == appResourceAudio:
		operation = appOperationTranscribe
	default:
		operation = appOperationMessage
	}
	return resource, operation
}

// message runs the text resource's message operation: the stored rows as one
// conversation, one completion, with the JSON ask added when the node wants
// JSON output.
//
// With tools connected the completion becomes a tool loop over the same
// conversation (messageWithTools).
func (executor *AppModelExecutor) message(ctx context.Context, ir workflow.IRNode, request engine.Request, calls *ai.CallRecorder, bound resolvedAppModel, parameters map[string]any, tools []ai.Tool, item workflow.Item) (workflow.Item, error) {
	rows, err := appMessageRows(parameters["messages"])
	if err != nil {
		return workflow.Item{}, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if len(rows) == 0 {
		return workflow.Item{}, fmt.Errorf("node %q: messages needs at least one message row", ir.Name)
	}
	messages := make([]ai.Message, 0, len(rows)+1)
	jsonOutput := parameters["jsonOutput"] == true
	if jsonOutput {
		// A provider accepts the JSON response format only when the messages
		// mention JSON, so the ask is stated rather than left to the format
		// flag alone.
		messages = append(messages, ai.Message{Role: ai.RoleSystem, Content: "Respond with a single JSON object and nothing else."})
	}
	said := false
	for rowIndex, row := range rows {
		role, known := appMessageRole(row.Role)
		if !known {
			return workflow.Item{}, fmt.Errorf("node %q: message %d has role %q, want user, assistant, or system",
				ir.Name, rowIndex+1, row.Role)
		}
		if strings.TrimSpace(row.Content) == "" {
			// An expression can come out empty, such as the earlier messages
			// of a new chat. The rest of the conversation still goes out.
			continue
		}
		said = true
		messages = append(messages, ai.Message{Role: role, Content: row.Content})
	}
	if !said {
		return workflow.Item{}, fmt.Errorf("node %q: every message came out empty, so there is nothing to send", ir.Name)
	}
	schema, err := appResponseSchema(parameters, jsonOutput)
	if err != nil {
		return workflow.Item{}, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if len(tools) > 0 {
		return executor.messageWithTools(ctx, ir, request, calls, bound, parameters, messages, tools, jsonOutput, schema)
	}
	modelRequest := ai.ModelRequest{
		Model: bound.name, Messages: messages,
		Temperature: bound.temperature, TopP: bound.topP,
		FrequencyPenalty: bound.frequency, PresencePenalty: bound.presence,
		MaxTokens: bound.maxTokens, MaxRetries: bound.maxRetries, Timeout: bound.timeout,
		ReasoningEffort: bound.effort, ResponseSchema: schema,
	}
	if jsonOutput {
		modelRequest.ResponseFormat = "json_object"
	}
	response, err := executor.complete(ctx, ir, request, calls, bound, modelRequest)
	if err != nil {
		return workflow.Item{}, err
	}
	return withAnswerAs(parameters, appCompletionItem(bound.name, response, jsonOutput)), nil
}

// appResponseSchema is the JSON Schema the node holds its answer to, or nil.
func appResponseSchema(parameters map[string]any, jsonOutput bool) (*ai.ResponseSchema, error) {
	if !jsonOutput {
		return nil, nil
	}
	schema, err := jsonObjectParameter(parameters[AppJSONSchemaKey], AppJSONSchemaKey)
	if err != nil || len(schema) == 0 {
		return nil, err
	}
	return &ai.ResponseSchema{Schema: schema, Strict: parameters[AppJSONStrictKey] == true}, nil
}

// withAnswerAs writes an answer in the shape the node asks for, which is the
// one that the provider's own API answers with. Its text is the parsed object
// when an OpenAI step asked for JSON; Gemini's stays text, as it does in n8n.
func withAnswerAs(parameters map[string]any, item workflow.Item) workflow.Item {
	answer := item.JSON["content"]
	parsed, isJSON := item.JSON["output"]
	content := answer
	if isJSON {
		content = parsed
	}
	finish, _ := item.JSON["finishReason"].(string)
	choice := map[string]any{
		"index":         float64(0),
		"message":       map[string]any{"role": item.JSON["role"], "content": content},
		"finish_reason": finish,
	}
	said := map[string]any{
		"type": "message", "status": "completed", "role": item.JSON["role"],
		"content": []any{map[string]any{"type": "output_text", "text": content, "annotations": []any{}}},
	}
	if finish == "length" {
		said["status"] = "incomplete"
	}
	candidate := map[string]any{
		"index": float64(0), "finishReason": geminiFinishReason(finish), "mergedResponse": answer,
		"content": map[string]any{"role": "model", "parts": []any{map[string]any{"text": answer}}},
	}
	switch textValue(parameters[AppAnswerKey], "") {
	case AppAnswerMessage:
		maps.Copy(item.JSON, choice)
	case AppAnswerChoices:
		item.JSON["choices"] = []any{choice}
	case AppAnswerOutput:
		item.JSON["output"] = []any{said}
	case AppAnswerEntries:
		item.JSON["0"] = said
	case AppAnswerParts:
		maps.Copy(item.JSON, candidate)
	case AppAnswerCandidates:
		item.JSON["candidates"] = []any{candidate}
	}
	return item
}

// geminiFinishReason is a finish reason in the word Gemini has for it.
func geminiFinishReason(reason string) string {
	switch reason {
	case "length":
		return "MAX_TOKENS"
	case "content_filter":
		return "SAFETY"
	}
	return strings.ToUpper(reason)
}

// connectedTools builds the tools wired to the node's tools port, once per
// node run and in the order the runner delivers them, exactly as the AI Agent
// builds its own. It is nil when there are none.
func (executor *AppModelExecutor) connectedTools(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (*connectedTools, error) {
	if len(descriptorsFrom(input[appToolsPortName])) == 0 {
		return nil, nil
	}
	if executor.tools == nil {
		return nil, fmt.Errorf("node %q: tools are connected, but this runtime has no tool executor", ir.Name)
	}
	return executor.tools.connectTools(ctx, ir, input[appToolsPortName], request, executor.tools.toolFrom)
}

// appToolsIterations reads the Max Tool Calls Iterations option: n8n's 15
// when unset, and this server's own bound when the option asks for none.
func appToolsIterations(parameters map[string]any) int {
	options := mapValue(parameters[modelOptionsKey])
	value, present := options[appOptionMaxToolsIterations]
	if !present || value == nil {
		return defaultAppToolsIterations
	}
	iterations := positiveInt(numberValue(value))
	if iterations <= 0 || iterations > maxAppToolsIterations {
		return maxAppToolsIterations
	}
	return iterations
}

// messageWithTools runs the message operation as a tool loop: the stored rows
// open the conversation, the connected tools are offered to the model, and
// every tool it asks for runs and is answered back to it until it answers
// without one. The loop is the AI Agent's own (ai.LoopRuntime), so a tool
// that fails, one the model names wrongly and arguments that do not parse are
// all answered to the model to recover from, and every model and tool call
// lands in the node's call log and on the execution feed as an agent's do.
//
// The bound counts model calls, as n8n's OpenAI node counts its iterations:
// on the last call it allows, the node answers with that call's own text and
// the tools the call asked for do not run.
func (executor *AppModelExecutor) messageWithTools(ctx context.Context, ir workflow.IRNode, request engine.Request, calls *ai.CallRecorder, bound resolvedAppModel, parameters map[string]any, messages []ai.Message, tools []ai.Tool, jsonOutput bool, schema *ai.ResponseSchema) (workflow.Item, error) {
	agentRequest := ai.AgentRequest{
		Model: bound.model, ModelName: bound.name,
		Conversation:  messages,
		Tools:         tools,
		MaxIterations: appToolsIterations(parameters),
		AnswerAtBound: true,
		Temperature:   bound.temperature, TopP: bound.topP,
		FrequencyPenalty: bound.frequency, PresencePenalty: bound.presence,
		MaxTokens: bound.maxTokens, MaxRetries: bound.maxRetries,
		ReasoningEffort: bound.effort, ResponseSchema: schema,
		RequestTimeout: bound.timeout,
		Calls:          calls,
	}
	if jsonOutput {
		agentRequest.ResponseFormat = "json_object"
	}
	// One model request is bounded by the node's timeout; the whole loop by
	// the deployment's ceiling, as the agent's is.
	runCtx, cancel := awaiting.Limit(ctx, executor.models.runTimeout())
	defer cancel()
	result, err := ai.NewLoopRuntime().Run(runCtx, agentRequest, func(event ai.Event) {
		request.Events.Emit(engine.NodeEvent{NodeID: ir.ID, Name: string(event.Kind), Detail: eventDetail(event)})
	})
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return workflow.Item{}, fmt.Errorf("node %q: the workflow's execution time limit ended the tool loop before it finished: %w", ir.Name, err)
		}
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return workflow.Item{}, fmt.Errorf("node %q: the tool loop did not finish within the deployment's %s model timeout ceiling: %w", ir.Name, executor.models.runTimeout(), err)
		}
		return workflow.Item{}, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	item := appCompletionItem(bound.name, ai.ModelResponse{
		Message:      ai.Message{Role: ai.RoleAssistant, Content: result.Output},
		Usage:        result.Usage,
		FinishReason: result.FinishReason,
	}, jsonOutput)
	// What the loop did travels beside the answer, so a workflow can tell
	// an answer the tools informed from one the bound cut short.
	item.JSON["toolCalls"] = float64(result.ToolCalls)
	item.JSON["iterations"] = float64(result.Iterations)
	if result.MaxIterationsReached {
		item.JSON["maxToolsIterationsReached"] = true
	}
	return withAnswerAs(parameters, item), nil
}

// analyze runs the image resource's analyze operation: the item's picture and
// one prompt, through the same vision parts the agent and the chain send.
func (executor *AppModelExecutor) analyze(ctx context.Context, ir workflow.IRNode, request engine.Request, calls *ai.CallRecorder, bound resolvedAppModel, parameters map[string]any, item workflow.Item) (workflow.Item, error) {
	prompt := strings.TrimSpace(textValue(parameters["text"], ""))
	if prompt == "" {
		return workflow.Item{}, fmt.Errorf("node %q: the image prompt is empty", ir.Name)
	}
	analyzeRequest := func(images []string) ai.ModelRequest {
		return ai.ModelRequest{
			Model:       bound.name,
			Messages:    []ai.Message{{Role: ai.RoleUser, Content: prompt, Images: images}},
			Temperature: bound.temperature, TopP: bound.topP,
			FrequencyPenalty: bound.frequency, PresencePenalty: bound.presence,
			MaxTokens: bound.maxTokens, MaxRetries: bound.maxRetries, Timeout: bound.timeout,
			ReasoningEffort: bound.effort,
		}
	}
	if addresses := commaSeparated(textValue(parameters["imageUrls"], "")); len(addresses) > 0 {
		response, err := executor.complete(ctx, ir, request, calls, bound, analyzeRequest(addresses))
		if err != nil {
			return workflow.Item{}, err
		}
		return withAnswerAs(parameters, appCompletionItem(bound.name, response, false)), nil
	}
	keys := appPictureFields(parameters, item)
	references := make([]workflow.BinaryRef, 0, len(keys))
	for _, key := range keys {
		reference, ok := item.Binary[key]
		if !ok {
			return workflow.Item{}, fmt.Errorf("node %q: reads binary %q, which the item does not carry", ir.Name, key)
		}
		if !strings.HasPrefix(reference.MediaType, "image/") {
			return workflow.Item{}, fmt.Errorf("node %q: reads binary %q, which is %q rather than an image",
				ir.Name, key, reference.MediaType)
		}
		references = append(references, reference)
	}
	if request.Binaries == nil {
		return workflow.Item{}, fmt.Errorf("node %q: reads binary %q, but this run has no binary store", ir.Name, keys[0])
	}
	var held engine.HeldFiles
	defer held.Release(ctx)
	if err := held.Hold(ctx, request.Binaries, pictureCopies, maxVisionBytes, references...); err != nil {
		return workflow.Item{}, fmt.Errorf("node %q: read the picture: %w", ir.Name, err)
	}
	images := make([]string, 0, len(keys))
	for index, key := range keys {
		image, fits, err := imageDataURI(request, key, references[index])
		if err != nil {
			return workflow.Item{}, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		if !fits {
			return workflow.Item{}, fmt.Errorf("node %q: reads binary %q, which is larger than the %d MiB a vision request carries",
				ir.Name, key, maxVisionBytes>>20)
		}
		images = append(images, image)
	}
	response, err := executor.complete(ctx, ir, request, calls, bound, analyzeRequest(images))
	if err != nil {
		return workflow.Item{}, err
	}
	return withAnswerAs(parameters, appCompletionItem(bound.name, response, false)), nil
}

// appPictureFields are the binary fields that hold the pictures: one, or
// several with commas between them.
func appPictureFields(parameters map[string]any, item workflow.Item) []string {
	written := strings.TrimSpace(textValue(parameters["binaryInput"], ""))
	if _, whole := item.Binary[written]; whole {
		return []string{written}
	}
	if keys := commaSeparated(written); len(keys) > 0 {
		return keys
	}
	return []string{appDefaultOutput}
}

// commaSeparated reads a list written with commas between its entries.
func commaSeparated(list string) []string {
	var entries []string
	for _, entry := range strings.Split(list, ",") {
		if entry = strings.TrimSpace(entry); entry != "" {
			entries = append(entries, entry)
		}
	}
	return entries
}

// complete performs one model call and publishes the same nested model events
// the chain does, each carrying its half of the call-log entry, so an app
// node's run reads on the execution feed and in its stored log exactly as a
// chain's does. calls is the node run's call log; nil keeps none.
func (executor *AppModelExecutor) complete(ctx context.Context, ir workflow.IRNode, request engine.Request, calls *ai.CallRecorder, bound resolvedAppModel, modelRequest ai.ModelRequest) (ai.ModelResponse, error) {
	runCtx, cancel := awaiting.Limit(ctx, executor.models.runTimeout())
	defer cancel()
	call := calls.StartModelFor(ai.CallAnswer, 1, bound.name, modelRequest.Messages)
	request.Events.Emit(engine.NodeEvent{
		NodeID: ir.ID, Name: string(ai.EventModelStarted),
		Detail: eventDetail(ai.Event{Kind: ai.EventModelStarted, Model: bound.name, Call: call}),
	})
	response, err := bound.model.Complete(runCtx, modelRequest)
	if err != nil {
		request.Events.Emit(engine.NodeEvent{
			NodeID: ir.ID, Name: string(ai.EventAgentFailed),
			Detail: eventDetail(ai.Event{Kind: ai.EventAgentFailed, Model: bound.name, Error: err.Error(), Call: calls.FinishModel(call, ai.ModelResponse{}, err)}),
		})
		return ai.ModelResponse{}, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	usage := response.Usage
	request.Events.Emit(engine.NodeEvent{
		NodeID: ir.ID, Name: string(ai.EventModelCompleted),
		Detail: eventDetail(ai.Event{Kind: ai.EventModelCompleted, Model: bound.name, Usage: &usage, Call: calls.FinishModel(call, response, nil)}),
	})
	return response, nil
}

// appCompletionItem maps one completion to the item the node emits.
//
// `content` is the model's text under n8n's simplified key, and the usage and
// finish reason travel beside it because a workflow that bills or audits a
// model reads them off the same item. When the node asked for JSON and the
// model obliged, the parsed object is also written to `output`, the field
// every structured answer in this product lands in.
func appCompletionItem(model string, response ai.ModelResponse, jsonOutput bool) workflow.Item {
	fields := map[string]any{
		"content":      response.Message.Content,
		"role":         "assistant",
		"model":        model,
		"finishReason": response.FinishReason,
	}
	if response.Usage.TotalTokens > 0 {
		fields["usage"] = map[string]any{
			"promptTokens":     float64(response.Usage.PromptTokens),
			"completionTokens": float64(response.Usage.CompletionTokens),
			"totalTokens":      float64(response.Usage.TotalTokens),
		}
	}
	if jsonOutput {
		if value, err := ai.ParseAndValidateOutput(map[string]any{}, response.Message.Content); err == nil {
			fields["output"] = value
		}
	}
	return workflow.Item{JSON: fields}
}

// appErrorSnippet carries a bounded piece of an error body, the way the
// adapter's own status errors do: enough to read, never enough to echo a
// prompt back. The caller scrubs the body first: a cut through a secret
// leaves a piece that no later exact match would find.
func appErrorSnippet(body []byte) string {
	detail := strings.TrimSpace(string(body))
	if len(detail) > 500 {
		detail = detail[:500]
	}
	return detail
}

// appAudioFilename names the uploaded file after the binary's own file name,
// with the extension of its media type when the name has none — the
// transcription endpoint reads the format from the file name's extension.
func appAudioFilename(reference workflow.BinaryRef, media string) string {
	name := strings.TrimSpace(reference.FileName)
	switch extension := strings.ToLower(path.Ext(name)); extension {
	case "":
	case ".oga", ".opus":
		// Voice notes from Telegram and WhatsApp. They are Ogg files, and .ogg
		// is the one of the three names every provider knows.
		return name[:len(name)-len(extension)] + ".ogg"
	default:
		return name
	}
	extensions := map[string]string{
		"audio/mpeg": "mp3", "audio/mp3": "mp3", "audio/mp4": "mp4", "audio/m4a": "m4a",
		"audio/wav": "wav", "audio/x-wav": "wav", "audio/webm": "webm", "audio/ogg": "ogg",
		"audio/wave": "wav", "audio/flac": "flac", "audio/aiff": "aiff",
		"video/mp4": "mp4", "application/mp4": "mp4", "video/webm": "webm", "video/mpeg": "mpeg", "application/ogg": "ogg", "video/ogg": "ogg",
	}
	name = cmp.Or(name, "audio")
	if extension, known := extensions[strings.ToLower(mediaType(media))]; known {
		return name + "." + extension
	}
	return name
}

// appProviderArtwork is the small monochrome mark each provider app node ships
// as its own artwork, in the stroke idiom the editor's builtin glyphs draw in.
// Served by the icon route behind the same validation every node's artwork
// passes, so a provider mark reaches the canvas without an editor change.
func appProviderArtwork(provider appModelProvider) *node.IconAsset {
	marks := map[string]string{
		// A chat step: a bubble with a spark in it, for the node that talks to
		// a model directly.
		"openai": `<path d="M21 11.5a8.38 8.38 0 0 1-.9 3.8 8.5 8.5 0 0 1-7.6 4.7 8.38 8.38 0 0 1-3.8-.9L3 21l1.9-5.7a8.38 8.38 0 0 1-.9-3.8 8.5 8.5 0 0 1 4.7-7.6 8.38 8.38 0 0 1 3.8-.9h.5a8.48 8.48 0 0 1 8 8v.5z"/><path d="M12 6.5l1 2.5 2.5 1-2.5 1-1 2.5-1-2.5-2.5-1 2.5-1z"/>`,
		// Gemini's four-point star.
		"gemini": `<path d="M12 2.5l2.2 7.3 7.3 2.2-7.3 2.2-2.2 7.3-2.2-7.3-7.3-2.2 7.3-2.2z"/><path d="M19 3.5l.6 1.9 1.9.6-1.9.6-.6 1.9-.6-1.9-1.9-.6 1.9-.6z"/>`,
	}
	body, drawn := marks[provider.artworkKey]
	if !drawn {
		return nil
	}
	return &node.IconAsset{
		MediaType: node.IconSVG,
		Bytes:     []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">` + body + `</svg>`),
	}
}
