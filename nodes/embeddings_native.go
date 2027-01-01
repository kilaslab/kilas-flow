package nodes

// The embeddings providers that do not speak OpenAI's /embeddings protocol as
// api.openai.com does (FEAT-gcq50s): Azure OpenAI, which addresses a
// deployment and signs with an api-key header; Cohere, whose /v2/embed takes
// texts and an input type; Mistral, which speaks the protocol at its own
// address and with its own key; and Hugging Face's feature-extraction
// pipeline, which answers a bare array of vectors. Amazon Bedrock and Google
// Vertex AI, which sign with a cloud account rather than a key, are in
// embeddings_cloud.go.
//
// Each is a node of its own named after n8n's type, so an imported
// `embeddingsCohere` maps by the identity on the last segment, its parameters
// keep n8n's names, and it exports back unchanged. Like n8n's, each is a
// sub-node only: it emits an embeddings descriptor on its Embedding port and
// a Vector Store or retrieve tool embeds through EmbedFromDescriptor, which
// reads the descriptor's provider and calls that provider's own API.
//
// The descriptor carries the credential's ID, never the key: it is an item,
// persisted in the execution record. The key is resolved when the call is
// made, its type checked against the provider's, its domain scope checked
// against the address the call goes to, and the scope carried on the
// request's context so a redirect cannot take the key elsewhere.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/panics"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The provider embeddings nodes' types and executor, and the credential types
// they add, under n8n's IDs.
const (
	ProviderEmbeddingsExecutorID = "core.providerEmbeddings"

	AzureOpenAIEmbeddingsNodeType  = "kilasflow.embeddingsAzureOpenAi"
	CohereEmbeddingsNodeType       = "kilasflow.embeddingsCohere"
	MistralCloudEmbeddingsNodeType = "kilasflow.embeddingsMistralCloud"
	HuggingFaceEmbeddingsNodeType  = "kilasflow.embeddingsHuggingFaceInference"

	CohereCredentialType       = "cohereApi"
	MistralCloudCredentialType = "mistralCloudApi"
	HuggingFaceCredentialType  = "huggingFaceApi"
)

// The descriptor's provider values. An embeddings descriptor without one is
// the OpenAI-compatible Embeddings node's.
const (
	embeddingsProviderAzureOpenAI  = "azureOpenAi"
	embeddingsProviderCohere       = "cohere"
	embeddingsProviderMistralCloud = "mistralCloud"
	embeddingsProviderHuggingFace  = "huggingFaceInference"
	embeddingsProviderAWSBedrock   = "awsBedrock"
	embeddingsProviderGoogleVertex = "googleVertex"
)

// n8n's defaults, written by a new node and read for an imported one that
// names no model.
const (
	DefaultCohereEmbeddingsModel       = "embed-english-v3.0"
	DefaultMistralCloudEmbeddingsModel = "mistral-embed"
	DefaultHuggingFaceEmbeddingsModel  = "sentence-transformers/distilbert-base-nli-mean-tokens"
)

// The providers' own addresses. Cohere's comes from its credential, which
// defaults to this one.
const (
	defaultCohereBaseURL      = "https://api.cohere.com"
	mistralCloudEmbeddingsURL = "https://api.mistral.ai/v1/embeddings"
	huggingFaceRouterURL      = "https://router.huggingface.co/hf-inference/models/"
)

// embeddingsPurpose says what the vectors are for. Cohere embeds a document
// and a search query differently, and retrieval is poorer when the two are
// mixed up; the other providers embed both the same way.
type embeddingsPurpose int

const (
	embedDocuments embeddingsPurpose = iota
	embedQuery
)

// providerEmbeddings describes one provider: its node, its credential, how a
// batch is sized, and how one batch is sent and read.
type providerEmbeddings struct {
	id             string
	nodeType       string
	credentialType string
	displayName    string
	description    string
	icon           string
	// modelKey is n8n's parameter for the model: `model` or `modelName`.
	modelKey     string
	defaultModel string
	// maxBatch is the most texts the provider takes in one request.
	// defaultBatch is what a node that sets no batch size sends.
	maxBatch     int
	defaultBatch int
	// maxBatchChars, when set, also ends a batch before its texts pass this
	// many characters, for a provider that refuses a request by its total
	// tokens rather than its count of texts.
	maxBatchChars int
	// stripNewLines is true where n8n replaces line breaks with spaces
	// before sending, which it does by default for these providers.
	stripNewLines bool
	// request builds one batch's call: where it goes, the header the key
	// rides in, and the body.
	request func(secret engine.Credential, descriptor map[string]any, texts []string, purpose embeddingsPurpose) (providerCall, error)
	// decode reads one batch's vectors out of a 200 response.
	decode func(payload []byte) ([][]float64, error)

	// The rest is for a provider that signs with a cloud account. Left out,
	// the credential's apiKey is placed as providerCall says, batches go one
	// after another, and a refused request is not sent again.

	// authorize signs one attempt, whose body is final. It runs again for a
	// retry, since a signature carries its time.
	authorize func(ctx context.Context, executor *EmbeddingsExecutor, secret engine.Credential, call providerCall, request *http.Request, body []byte) error
	// secretFields are the credential's fields withheld from an error.
	secretFields []string
	// limits answers a batch's texts and characters where they depend on the
	// model or the region, in place of maxBatch and maxBatchChars.
	limits func(secret engine.Credential, descriptor map[string]any) (texts, chars int, err error)
	// parallel is how many batches may be in flight at once.
	parallel int
	// retries is how many more times a throttled or failed request is sent,
	// unless the descriptor's maxRetries says otherwise.
	retries int
}

// maxEmbeddingsRetries is the most a node's own maxRetries is followed to. A
// retry waits up to ten seconds, so ten outlast a throttle of over a minute,
// and a mistyped number does not keep a run at a provider that is down.
const maxEmbeddingsRetries = 10

// providerCall is one batch's request before it is signed.
type providerCall struct {
	url string
	// keyHeader carries the key as it is; empty means an Authorization
	// bearer header.
	keyHeader string
	body      any
	// region is the AWS region the call is signed for.
	region string
}

var providerEmbeddingsTable = []providerEmbeddings{
	{
		id: embeddingsProviderAzureOpenAI, nodeType: AzureOpenAIEmbeddingsNodeType, credentialType: AzureOpenAICredentialType,
		displayName: "Embeddings Azure OpenAI", icon: "builtin:cloud-cog",
		description: "Turns text into vectors with an embeddings model deployed in Azure OpenAI. Attach it to a Vector Store.",
		modelKey:    "model",
		// Azure takes up to 2048 inputs per request; n8n sends 512.
		maxBatch: 2048, defaultBatch: 512, stripNewLines: true,
		request: azureEmbeddingsRequest, decode: decodeOpenAIEmbeddings,
	},
	{
		id: embeddingsProviderCohere, nodeType: CohereEmbeddingsNodeType, credentialType: CohereCredentialType,
		displayName: "Embeddings Cohere", icon: "builtin:orbit",
		description: "Turns text into vectors with a Cohere embed model. Attach it to a Vector Store.",
		modelKey:    "modelName", defaultModel: DefaultCohereEmbeddingsModel,
		// Cohere's /v2/embed takes at most 96 texts per call.
		maxBatch: 96, defaultBatch: 96,
		request: cohereEmbeddingsRequest, decode: decodeCohereEmbeddings,
	},
	{
		id: embeddingsProviderMistralCloud, nodeType: MistralCloudEmbeddingsNodeType, credentialType: MistralCloudCredentialType,
		displayName: "Embeddings Mistral Cloud", icon: "builtin:wind",
		description: "Turns text into vectors with Mistral AI's embeddings model. Attach it to a Vector Store.",
		modelKey:    "model", defaultModel: DefaultMistralCloudEmbeddingsModel,
		maxBatch: 512, defaultBatch: 512, stripNewLines: true,
		// Mistral refuses a request over 16,384 tokens in all; at about three
		// characters a token, 40,000 characters stays under it.
		maxBatchChars: 40000,
		request:       mistralEmbeddingsRequest, decode: decodeOpenAIEmbeddings,
	},
	{
		id: embeddingsProviderHuggingFace, nodeType: HuggingFaceEmbeddingsNodeType, credentialType: HuggingFaceCredentialType,
		displayName: "Embeddings Hugging Face Inference", icon: "builtin:chart-scatter",
		description: "Turns text into vectors with a feature-extraction model on Hugging Face Inference, or on an Inference Endpoint of your own. Attach it to a Vector Store.",
		modelKey:    "modelName", defaultModel: DefaultHuggingFaceEmbeddingsModel,
		// The pipeline names no limit; 64 keeps one call well inside a
		// timeout on the shared inference hardware.
		maxBatch: 64, defaultBatch: 64, stripNewLines: true,
		request: huggingFaceEmbeddingsRequest, decode: decodeHuggingFaceEmbeddings,
	},
	bedrockEmbeddingsProvider,
	vertexEmbeddingsProvider,
}

func providerEmbeddingsByID(id string) (providerEmbeddings, bool) {
	for _, provider := range providerEmbeddingsTable {
		if provider.id == id {
			return provider, true
		}
	}
	return providerEmbeddings{}, false
}

func providerEmbeddingsByNodeType(nodeType string) (providerEmbeddings, bool) {
	for _, provider := range providerEmbeddingsTable {
		if provider.nodeType == nodeType {
			return provider, true
		}
	}
	return providerEmbeddings{}, false
}

// ProviderEmbeddingsNodes builds one node definition per provider.
func ProviderEmbeddingsNodes() []node.Definition {
	definitions := make([]node.Definition, 0, len(providerEmbeddingsTable))
	for _, provider := range providerEmbeddingsTable {
		definitions = append(definitions, providerEmbeddingsNode(provider))
	}
	return definitions
}

func providerEmbeddingsNode(provider providerEmbeddings) node.Definition {
	parameters := []node.PropertyDefinition{{
		Key: "notice", Label: "Connect this to a vector store", Kind: node.PropertyNotice,
		Description: "An embeddings model is configuration for a vector store rather than a step of its own. " +
			"Wire its Embedding output into a Vector Store's Embedding input.",
	}}
	parameters = append(parameters, providerEmbeddingsParameters(provider)...)
	return node.Definition{
		Type:           provider.nodeType,
		Version:        workflow.V(1),
		Credentials:    []node.CredentialRequirement{{Type: provider.credentialType, Required: true}},
		DisplayName:    provider.displayName,
		Description:    provider.description,
		Category:       "AI",
		Group:          []node.NodeGroup{node.GroupTransform},
		Icon:           &node.NodeIcon{Light: provider.icon},
		IconColor:      "#a855f7",
		Subtitle:       "{{ $parameter." + provider.modelKey + " }}",
		Outputs:        []workflow.Port{{Name: "embedding", Kind: workflow.ConnectionEmbedding}},
		Parameters:     parameters,
		SharedSettings: sharedSettings(),
		ExecutorID:     ProviderEmbeddingsExecutorID,
		Validate:       validateProviderEmbeddings(provider),
		ValidateNew:    checkEmbeddingsOptions(provider),
		Codex:          &node.NodeCodex{Categories: []string{"AI"}, Subcategories: map[string][]string{"AI": {"Embeddings"}}},
	}
}

// batchSizeOption and stripNewLinesOption are the members n8n's Azure and
// Mistral nodes share.
func batchSizeOption(provider providerEmbeddings) node.PropertyDefinition {
	return node.PropertyDefinition{
		Key: "batchSize", Label: "Batch size", Kind: node.PropertyNumber, Default: float64(provider.defaultBatch),
		TypeOptions: &node.TypeOptions{MinValue: numberBound(1), MaxValue: numberBound(float64(provider.maxBatch))},
		Description: fmt.Sprintf("How many texts one request carries, at most %d.", provider.maxBatch),
	}
}

func stripNewLinesOption() node.PropertyDefinition {
	return node.PropertyDefinition{
		Key: "stripNewLines", Label: "Strip new lines", Kind: node.PropertyBoolean, Default: true,
		Description: "Replace every line break with a space before the text is embedded.",
	}
}

func providerEmbeddingsParameters(provider providerEmbeddings) []node.PropertyDefinition {
	switch provider.id {
	case embeddingsProviderAzureOpenAI:
		return []node.PropertyDefinition{
			{
				// A deployment name is the resource owner's own label, so it
				// is typed rather than chosen from a catalogue.
				Key: "model", Label: "Model (deployment) name", Kind: node.PropertyString, Required: true,
				Description: "The name of the embeddings deployment in your Azure OpenAI resource, such as text-embedding-3-small.",
			},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				Description: "An option you do not add keeps the provider's usual setting.",
				Fields: []node.PropertyDefinition{
					batchSizeOption(provider),
					stripNewLinesOption(),
					{
						Key: "timeout", Label: "Timeout", Kind: node.PropertyNumber, Default: float64(-1),
						Description: "How long one request may take, in seconds. -1 leaves it at 60 seconds; more than this deployment's model ceiling is refused.",
					},
					{
						// A number rather than a list, because n8n stores the
						// chosen value as a number and an export must too.
						Key: "dimensions", Label: "Dimensions", Kind: node.PropertyNumber, Default: float64(1536),
						TypeOptions: &node.TypeOptions{MinValue: numberBound(1)},
						Description: "How long each vector is: 256, 512, 1024, 1536 or 3072. Only text-embedding-3 and later models take it; leave it out for older ones.",
					},
				},
			},
		}
	case embeddingsProviderCohere:
		return []node.PropertyDefinition{{
			Key: "modelName", Label: "Model", Kind: node.PropertyOptions, Default: DefaultCohereEmbeddingsModel,
			Description: "The Cohere embed model. Vectors from one model do not match another's, so keep the model a collection was filled with.",
			Options: []node.PropertyOption{
				{Label: "Embed-English-Light-v3.0 (384 dimensions)", Value: "embed-english-light-v3.0"},
				{Label: "Embed-English-v3.0 (1024 dimensions)", Value: "embed-english-v3.0"},
				{Label: "Embed-Multilingual-Light-v3.0 (384 dimensions)", Value: "embed-multilingual-light-v3.0"},
				{Label: "Embed-Multilingual-v3.0 (1024 dimensions)", Value: "embed-multilingual-v3.0"},
			},
		}}
	case embeddingsProviderMistralCloud:
		return []node.PropertyDefinition{
			{
				Key: "model", Label: "Model", Kind: node.PropertyString, Default: DefaultMistralCloudEmbeddingsModel,
				Description: "The Mistral embeddings model, such as mistral-embed.",
			},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				Description: "An option you do not add keeps the provider's usual setting.",
				Fields:      []node.PropertyDefinition{batchSizeOption(provider), stripNewLinesOption()},
			},
		}
	case embeddingsProviderHuggingFace:
		return []node.PropertyDefinition{
			{
				Key: "modelName", Label: "Model name", Kind: node.PropertyString, Default: DefaultHuggingFaceEmbeddingsModel,
				Description: "A sentence-embedding model on the Hub, such as sentence-transformers/all-MiniLM-L6-v2.",
			},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				Description: "An option you do not add keeps the provider's usual setting.",
				Fields: []node.PropertyDefinition{
					{
						Key: "endpointUrl", Label: "Custom inference endpoint", Kind: node.PropertyString,
						Description: "The URL of a dedicated Inference Endpoint to call instead of Hugging Face's shared inference. Its host must be in the credential's Allowed domains, which hold only Hugging Face's own inference hosts until the owner adds it.",
					},
					{
						Key: "provider", Label: "Provider", Kind: node.PropertyOptions, Default: "auto",
						Description: "Who runs the model. Only Hugging Face's own inference (hf-inference) serves feature extraction here; auto means it.",
						Options: []node.PropertyOption{
							{Label: "auto", Value: "auto"}, {Label: "hf-inference", Value: "hf-inference"},
						},
					},
				},
			},
		}
	case embeddingsProviderAWSBedrock:
		return bedrockEmbeddingsParameters()
	case embeddingsProviderGoogleVertex:
		return vertexEmbeddingsParameters()
	}
	return nil
}

func validateProviderEmbeddings(provider providerEmbeddings) workflow.ConfigValidator {
	return func(n workflow.Node) error {
		switch provider.id {
		case embeddingsProviderAWSBedrock:
			return validateBedrockEmbeddings(n)
		case embeddingsProviderGoogleVertex:
			return validateVertexEmbeddings(n)
		}
		if provider.defaultModel == "" && statementText(n.Parameters, provider.modelKey) == "" {
			return fmt.Errorf("model (the deployment name) is required")
		}
		if provider.id == embeddingsProviderHuggingFace {
			if hfProvider := strings.TrimSpace(textValue(mapValue(n.Parameters["options"])["provider"], "")); hfProvider != "" &&
				hfProvider != "auto" && hfProvider != "hf-inference" {
				return fmt.Errorf("provider %q is not supported: only hf-inference (or auto) serves feature extraction here", hfProvider)
			}
		}
		return nil
	}
}

// checkEmbeddingsOptions refuses the numbers that the run refuses later, or
// replaces by its own.
func checkEmbeddingsOptions(provider providerEmbeddings) workflow.ConfigValidator {
	return func(n workflow.Node) error {
		options := mapValue(n.Parameters["options"])
		if size := options["batchSize"]; !unwritten(size) && provider.takes("batchSize") {
			if _, err := providerBatchSize(provider, options); err != nil {
				return err
			}
		}
		if size := options["dimensions"]; !unwritten(size) && provider.takes("dimensions") {
			if _, err := embeddingsDimensions(size); err != nil {
				return err
			}
		}
		if retries := options[ModelOptionMaxRetries]; !unwritten(retries) && provider.takes(ModelOptionMaxRetries) {
			if _, err := wholeInRange(retries, ModelOptionMaxRetries, 0, maxEmbeddingsRetries); err != nil {
				return err
			}
		}
		timeout := options["timeout"]
		number, _ := numberIn(timeout)
		switch {
		case !provider.takes("timeout"):
			return nil
		case provider.id == embeddingsProviderAzureOpenAI && number != -1:
			return checkEmbeddingsTimeout(timeout, time.Second)
		case provider.id == embeddingsProviderAWSBedrock && !(number == 0 && !unwritten(timeout)):
			return checkEmbeddingsTimeout(timeout, time.Millisecond)
		}
		return nil
	}
}

// takes reports whether the provider's node has the option key.
func (provider providerEmbeddings) takes(key string) bool {
	for _, parameter := range providerEmbeddingsParameters(provider) {
		if parameter.Key == "options" {
			return slices.ContainsFunc(parameter.Fields, func(field node.PropertyDefinition) bool { return field.Key == key })
		}
	}
	return false
}

// timeoutAdvice names the options the provider's node has for a request that
// took too long.
func (provider providerEmbeddings) timeoutAdvice() string {
	advice := make([]string, 0, 2)
	if provider.takes("batchSize") {
		advice = append(advice, "lower the embeddings node's Batch size")
	}
	if provider.takes("timeout") {
		advice = append(advice, "raise the embeddings node's Timeout")
	}
	if len(advice) == 0 {
		return "send fewer documents at a time"
	}
	return strings.Join(advice, " or ")
}

// executeProviderEmbeddings emits a provider embeddings node's descriptor.
// Nothing is called here: the vector store embeds through the descriptor
// when it runs, so the key is only read where it is used.
func executeProviderEmbeddings(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ir, err := resolvedEmbeddings(ir, input, request)
	if err != nil {
		return nil, err
	}
	provider, found := providerEmbeddingsByNodeType(ir.Type)
	if !found {
		return nil, fmt.Errorf("node %q: %s is not an embeddings provider node", ir.Name, ir.Type)
	}
	credentialID := strings.TrimSpace(ir.Credentials[provider.credentialType])
	if credentialID == "" {
		return nil, fmt.Errorf("node %q: a %s credential is required", ir.Name, provider.credentialType)
	}
	model := strings.TrimSpace(textValue(ir.Parameters[provider.modelKey], provider.defaultModel))
	if model == "" && provider.id == embeddingsProviderAzureOpenAI {
		return nil, fmt.Errorf("node %q: model (the deployment name) is required", ir.Name)
	}
	options := mapValue(ir.Parameters["options"])
	batchSize, err := providerBatchSize(provider, options)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	descriptor := map[string]any{
		"kind":         embeddingsDescriptorKind,
		"provider":     provider.id,
		"nodeName":     ir.Name,
		"model":        model,
		"credentialId": credentialID,
		"batchSize":    float64(batchSize),
	}
	if provider.stripNewLines {
		descriptor["stripNewLines"] = boolOr(options, "stripNewLines", true)
	}
	switch provider.id {
	case embeddingsProviderAzureOpenAI:
		// n8n's timeout is in seconds, -1 for none; the descriptor's, like
		// the Embeddings node's, is in milliseconds.
		if seconds := numberValue(options["timeout"]); seconds > 0 {
			timeout := time.Duration(seconds * float64(time.Second))
			if timeout > DefaultModelTimeoutCeiling {
				return nil, fmt.Errorf("node %q: %w", ir.Name, ErrModelTimeoutAboveCeiling)
			}
			descriptor["timeout"] = float64(timeout.Milliseconds())
		}
		if dimensions := positiveInt(numberValue(options["dimensions"])); dimensions > 0 {
			descriptor["dimensions"] = float64(dimensions)
		}
	case embeddingsProviderHuggingFace:
		if endpoint := strings.TrimSpace(textValue(options["endpointUrl"], "")); endpoint != "" {
			descriptor["endpointUrl"] = endpoint
		}
		if hfProvider := strings.TrimSpace(textValue(options["provider"], "auto")); hfProvider != "auto" && hfProvider != "hf-inference" {
			return nil, fmt.Errorf("node %q: provider %q is not supported: only hf-inference (or auto) serves feature extraction here",
				ir.Name, hfProvider)
		}
	case embeddingsProviderAWSBedrock:
		if err := describeBedrockEmbeddings(descriptor, options); err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
	case embeddingsProviderGoogleVertex:
		if err := describeVertexEmbeddings(descriptor, ir.Parameters); err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
	}
	return workflow.NodeOutput{{{JSON: map[string]any{descriptorKey: descriptor}}}}, nil
}

// resolvedEmbeddings is an embeddings node with the values of its expressions.
// One model fills a collection, so they are read once: against the first item
// where the node is a step, and against none where it is connected to a store,
// since it runs before the items do. An expression that gives nothing fails the
// node: read as not set, it would embed with the default model.
func resolvedEmbeddings(ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.IRNode, error) {
	if !holdsExpressionMarker(ir.Parameters) {
		return ir, nil
	}
	item := workflow.Item{JSON: map[string]any{}}
	if items := input["main"]; len(items) > 0 {
		item = items[0]
	}
	parameters, err := expression.Resolve(ir.Parameters, expressionContext(item, input, request, 0))
	if err != nil {
		return ir, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	for _, holder := range [][2]map[string]any{{ir.Parameters, parameters}, {mapValue(ir.Parameters["options"]), mapValue(parameters["options"])}} {
		for _, key := range slices.Sorted(maps.Keys(holder[0])) {
			if expression.IsExpression(holder[0][key]) && strings.TrimSpace(textValue(holder[1][key], "")) == "" {
				return ir, fmt.Errorf("node %q: the expression in %s gave nothing; connected to a vector store, an embeddings model is set up before the items arrive, so it cannot read $json", ir.Name, key)
			}
		}
	}
	ir.Parameters = parameters
	return ir, nil
}

// providerBatchSize reads n8n's batchSize option, refusing one the provider
// would refuse rather than quietly sending something else.
func providerBatchSize(provider providerEmbeddings, options map[string]any) (int, error) {
	raw, present := options["batchSize"]
	if !present || raw == nil {
		return provider.defaultBatch, nil
	}
	size := numberValue(raw)
	if size < 1 || size != float64(int(size)) {
		return 0, fmt.Errorf("batch size must be a whole number of at least 1")
	}
	if int(size) > provider.maxBatch {
		return 0, fmt.Errorf("batch size %d is above %d, the most texts one %s request takes", int(size), provider.maxBatch, provider.displayName)
	}
	return int(size), nil
}

// embedWithProvider embeds texts through a provider descriptor's own API, in
// batches of the descriptor's size, and returns one vector per text in order.
func (executor *EmbeddingsExecutor) embedWithProvider(ctx context.Context, nodeName string, descriptor map[string]any, request engine.Request, texts []string, purpose embeddingsPurpose) ([][]float64, error) {
	providerID := textValue(descriptor["provider"], "")
	provider, found := providerEmbeddingsByID(providerID)
	if !found {
		return nil, fmt.Errorf("node %q: the embeddings provider %q is not one this server knows", nodeName, providerID)
	}
	credentialID := strings.TrimSpace(textValue(descriptor["credentialId"], ""))
	if credentialID == "" {
		return nil, fmt.Errorf("node %q: %s needs a %s credential holding the API key", nodeName, provider.displayName, provider.credentialType)
	}
	if request.Credentials == nil {
		return nil, fmt.Errorf("node %q: credentials are not available in this runtime", nodeName)
	}
	secret, err := request.Credentials.ResolveCredential(ctx, credentialID)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", nodeName, err)
	}
	if secret.Type != provider.credentialType {
		return nil, fmt.Errorf("node %q: credential %q is a %s credential, not %s", nodeName, secret.Name, secret.Type, provider.credentialType)
	}
	if provider.authorize == nil && strings.TrimSpace(secret.Fields["apiKey"]) == "" {
		return nil, fmt.Errorf("node %q: credential %q holds no API key", nodeName, secret.Name)
	}
	batchSize, batchChars := positiveInt(numberValue(descriptor["batchSize"])), provider.maxBatchChars
	if batchSize == 0 || batchSize > provider.maxBatch {
		batchSize = provider.defaultBatch
	}
	if provider.limits != nil {
		if batchSize, batchChars, err = provider.limits(secret, descriptor); err != nil {
			return nil, fmt.Errorf("node %q: %w", nodeName, err)
		}
	}
	timeout := 60 * time.Second
	if milliseconds := numberValue(descriptor["timeout"]); milliseconds > 0 {
		timeout = min(time.Duration(milliseconds)*time.Millisecond, DefaultModelTimeoutCeiling)
	}
	prepared := texts
	if provider.stripNewLines && boolOr(descriptor, "stripNewLines", true) {
		prepared = make([]string, len(texts))
		for index, text := range texts {
			prepared[index] = strings.ReplaceAll(text, "\n", " ")
		}
	}
	scope := secret.RedirectScope()
	if provider.authorize != nil {
		// Signed for one host and path, or carrying an account-wide token:
		// neither API redirects, so nothing is followed.
		scope = safehttp.NoRedirects()
	}
	ctx = safehttp.WithCredentialScope(ctx, scope)
	retries := provider.retries
	if value, present := descriptor["maxRetries"]; present && provider.retries > 0 {
		retries = min(positiveInt(numberValue(value)), maxEmbeddingsRetries)
	}
	batches := embeddingBatches(prepared, batchSize, batchChars)
	answers, err := inParallel(ctx, len(batches), provider.parallel, func(ctx context.Context, index int) ([][]float64, error) {
		batch := batches[index]
		call, err := provider.request(secret, descriptor, batch, purpose)
		if err != nil {
			return nil, err
		}
		target, err := url.Parse(call.url)
		if err != nil || target.Host == "" {
			return nil, fmt.Errorf("the %s address is not a valid URL", provider.displayName)
		}
		if err := executor.policy.CheckURL(target); err != nil {
			return nil, err
		}
		if !secret.AllowsHost(target.Host) {
			return nil, fmt.Errorf("credential %q is not allowed for host %q", secret.Name, target.Hostname())
		}
		got, err := executor.sendProviderBatch(ctx, provider, call, secret, timeout, retries)
		if err != nil {
			return nil, embeddingsTimedOut(ctx, err, provider.displayName, len(batch), timeout, provider.timeoutAdvice())
		}
		if len(got) != len(batch) {
			return nil, fmt.Errorf("%s answered %d vectors for %d texts", provider.displayName, len(got), len(batch))
		}
		return got, nil
	})
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", nodeName, err)
	}
	vectors := make([][]float64, 0, len(prepared))
	for _, answer := range answers {
		vectors = append(vectors, answer...)
	}
	for index, vector := range vectors {
		if len(vector) == 0 {
			return nil, fmt.Errorf("node %q: %s answered an empty vector for text %d", nodeName, provider.displayName, index+1)
		}
		if len(vector) != len(vectors[0]) {
			return nil, fmt.Errorf("node %q: %s answered vectors of %d and %d dimensions in one call",
				nodeName, provider.displayName, len(vectors[0]), len(vector))
		}
	}
	return vectors, nil
}

// sendProviderBatch sends one batch and decodes its vectors. A refusal is
// reported with its status and the provider's own message, with the key
// removed should the provider echo it. Each attempt has the whole timeout, as
// a chat model's does.
func (executor *EmbeddingsExecutor) sendProviderBatch(ctx context.Context, provider providerEmbeddings, call providerCall, secret engine.Credential, timeout time.Duration, retries int) ([][]float64, error) {
	body, err := json.Marshal(call.body)
	if err != nil {
		return nil, fmt.Errorf("the %s request does not encode as JSON: %w", provider.displayName, err)
	}
	var payload []byte
	for attempt := 0; ; attempt++ {
		var again bool
		var wait time.Duration
		payload, again, wait, err = executor.sendProviderAttempt(ctx, provider, call, secret, body, timeout, attempt)
		if err == nil {
			break
		}
		if !again || attempt >= retries {
			return nil, err
		}
		if stopped := executor.sleep(ctx, wait); stopped != nil {
			return nil, stopped
		}
	}
	vectors, err := provider.decode(payload)
	if err != nil {
		return nil, fmt.Errorf("the %s response did not decode: %w", provider.displayName, err)
	}
	return vectors, nil
}

// sendProviderAttempt sends one request and answers its body. On an error,
// again says whether the same request may yet succeed and wait how long to
// leave the provider first.
func (executor *EmbeddingsExecutor) sendProviderAttempt(ctx context.Context, provider providerEmbeddings, call providerCall, secret engine.Credential, body []byte, timeout time.Duration, attempt int) (payload []byte, again bool, wait time.Duration, err error) {
	attemptCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	outbound, err := http.NewRequestWithContext(attemptCtx, http.MethodPost, call.url, bytes.NewReader(body))
	if err != nil {
		return nil, false, 0, fmt.Errorf("the %s request could not be built: %w", provider.displayName, err)
	}
	outbound.Header.Set("Content-Type", "application/json")
	apiKey := secret.Fields["apiKey"]
	switch {
	case provider.authorize != nil:
		if err := provider.authorize(attemptCtx, executor, secret, call, outbound, body); err != nil {
			// Google's token endpoint gets the request's own chances: its
			// passing failures, and an attempt whose time ran out there.
			var transient *credentials.TransientTokenError
			retryAfter := ""
			if errors.As(err, &transient) {
				retryAfter = transient.RetryAfter
			}
			again := ctx.Err() == nil && (transient != nil || errors.Is(err, context.DeadlineExceeded))
			return nil, again, embeddingsRetryDelay(attempt, retryAfter), err
		}
	case call.keyHeader != "":
		outbound.Header.Set(call.keyHeader, apiKey)
	default:
		outbound.Header.Set("Authorization", "Bearer "+apiKey)
	}
	outbound.Header.Set("Accept", "application/json")
	response, err := executor.client.Do(outbound)
	if err != nil {
		return nil, ctx.Err() == nil && !errors.Is(err, safehttp.ErrBlocked), embeddingsRetryDelay(attempt, ""), safehttp.RedactError(err)
	}
	defer response.Body.Close()
	payload, err = io.ReadAll(runmemory.Reader(ctx, io.LimitReader(response.Body, 32<<20)))
	if err != nil {
		return nil, ctx.Err() == nil, embeddingsRetryDelay(attempt, ""), fmt.Errorf("the %s response could not be read: %w", provider.displayName, err)
	}
	if response.StatusCode == http.StatusOK {
		return payload, false, 0, nil
	}
	withheld := []string{apiKey, strings.TrimPrefix(outbound.Header.Get("Authorization"), "Bearer ")}
	for _, field := range provider.secretFields {
		withheld = append(withheld, strings.TrimSpace(secret.Fields[field]))
	}
	return nil, response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= 500,
		embeddingsRetryDelay(attempt, response.Header.Get("Retry-After")),
		fmt.Errorf("%s refused the request with status %d: %s", provider.displayName, response.StatusCode, providerErrorMessage(payload, withheld...))
}

// embeddingsRetryDelay paces a retry as the chat models do: the wait the
// provider names, up to ten seconds, or a quarter of a second that doubles,
// with jitter so batches throttled together do not come back together.
func embeddingsRetryDelay(attempt int, retryAfter string) time.Duration {
	const longest = 10 * time.Second
	if seconds, err := strconv.Atoi(strings.TrimSpace(retryAfter)); err == nil && seconds > 0 {
		return min(time.Duration(min(seconds, 10))*time.Second, longest)
	}
	delay := min(250*time.Millisecond<<min(attempt, 6), longest)
	return delay + time.Duration(rand.Int64N(int64(delay/2)))
}

// inParallel runs count jobs, at most width at once, and returns their
// answers in the jobs' own order. The first failure stops the rest, and is
// the one reported: what follows it is only its cancellation.
func inParallel[T any](ctx context.Context, count, width int, job func(ctx context.Context, index int) (T, error)) ([]T, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	answers := make([]T, count)
	var (
		workers sync.WaitGroup
		next    atomic.Int64
		once    sync.Once
		failure error
		// Raised again below, where the node's own guard recovers it.
		panicked atomic.Pointer[panics.Carried]
	)
	fail := func(err error) {
		once.Do(func() {
			failure = err
			cancel()
		})
	}
	for range min(max(width, 1), count) {
		workers.Go(func() {
			defer func() {
				if value := recover(); value != nil {
					panicked.Store(panics.Carry(value))
					cancel()
				}
			}()
			for {
				index := int(next.Add(1)) - 1
				if index >= count {
					return
				}
				if err := ctx.Err(); err != nil {
					fail(err)
					return
				}
				answer, err := job(ctx, index)
				if err != nil {
					fail(err)
					return
				}
				answers[index] = answer
			}
		})
	}
	workers.Wait()
	if carried := panicked.Load(); carried != nil {
		panic(carried)
	}
	if failure != nil {
		return nil, failure
	}
	return answers, nil
}

// providerErrorMessage reads the message out of a provider's error body:
// OpenAI's and Azure's {"error":{"message"}}, Cohere's and Mistral's
// {"message"}, Hugging Face's {"error":"…"} or {"error":["…"]}, FastAPI's
// {"detail"}, AWS's {"message"} or {"Message"}. Anything else is the body itself, cut short.
//
// Each secret is redacted before the message is cut to length, so a key the
// cut would split is never left half-shown.
func providerErrorMessage(payload []byte, secrets ...string) string {
	cut := func(message string) string {
		for _, secret := range secrets {
			if secret != "" {
				message = strings.ReplaceAll(message, secret, "[redacted]")
			}
		}
		return truncateMessage(message)
	}
	var decoded map[string]any
	if json.Unmarshal(payload, &decoded) == nil {
		candidates := []any{decoded["message"], decoded["Message"], decoded["detail"], decoded["error"]}
		if nested, ok := decoded["error"].(map[string]any); ok {
			candidates = append([]any{nested["message"]}, candidates...)
		}
		for _, candidate := range candidates {
			switch typed := candidate.(type) {
			case string:
				if strings.TrimSpace(typed) != "" {
					return cut(strings.TrimSpace(typed))
				}
			case []any:
				parts := make([]string, 0, len(typed))
				for _, part := range typed {
					if text, ok := part.(string); ok && strings.TrimSpace(text) != "" {
						parts = append(parts, strings.TrimSpace(text))
					}
				}
				if len(parts) > 0 {
					return cut(strings.Join(parts, "; "))
				}
			}
		}
	}
	if text := strings.TrimSpace(string(payload)); text != "" {
		return cut(text)
	}
	return "the response had no body"
}

func truncateMessage(message string) string {
	const limit = 300
	if len(message) <= limit {
		return message
	}
	return message[:limit] + "…"
}

// azureEmbeddingsRequest addresses the deployment the node names on the
// resource the credential names, as the Azure OpenAI Chat Model does.
func azureEmbeddingsRequest(secret engine.Credential, descriptor map[string]any, texts []string, _ embeddingsPurpose) (providerCall, error) {
	endpoint := ai.AzureOpenAIEndpoint(secret.Fields["resourceName"], secret.Fields["endpoint"])
	if endpoint == "" {
		return providerCall{}, fmt.Errorf("credential %q names neither an endpoint nor a resource name "+
			"(letters, digits and hyphens, the first label of <name>.openai.azure.com)", secret.Name)
	}
	deployment := strings.TrimSpace(textValue(descriptor["model"], ""))
	if deployment == "" {
		return providerCall{}, fmt.Errorf("model (the deployment name) is required")
	}
	apiVersion := strings.TrimSpace(secret.Fields["apiVersion"])
	if apiVersion == "" {
		apiVersion = ai.DefaultAzureOpenAIAPIVersion
	}
	body := map[string]any{"input": texts}
	if dimensions := positiveInt(numberValue(descriptor["dimensions"])); dimensions > 0 {
		body["dimensions"] = dimensions
	}
	return providerCall{
		url: endpoint + "/openai/deployments/" + url.PathEscape(deployment) +
			"/embeddings?api-version=" + url.QueryEscape(apiVersion),
		keyHeader: "api-key",
		body:      body,
	}, nil
}

// cohereEmbeddingsRequest is Cohere's v2 embed: texts, an input type, and
// float vectors asked for by name.
func cohereEmbeddingsRequest(secret engine.Credential, descriptor map[string]any, texts []string, purpose embeddingsPurpose) (providerCall, error) {
	base := strings.TrimRight(strings.TrimSpace(secret.Fields["url"]), "/")
	if base == "" {
		base = defaultCohereBaseURL
	}
	inputType := "search_document"
	if purpose == embedQuery {
		inputType = "search_query"
	}
	return providerCall{
		url: base + "/v2/embed",
		body: map[string]any{
			"model":           textValue(descriptor["model"], DefaultCohereEmbeddingsModel),
			"texts":           texts,
			"input_type":      inputType,
			"embedding_types": []string{"float"},
		},
	}, nil
}

// mistralEmbeddingsRequest is OpenAI's request shape at Mistral's address.
func mistralEmbeddingsRequest(_ engine.Credential, descriptor map[string]any, texts []string, _ embeddingsPurpose) (providerCall, error) {
	return providerCall{
		url:  mistralCloudEmbeddingsURL,
		body: map[string]any{"model": textValue(descriptor["model"], DefaultMistralCloudEmbeddingsModel), "input": texts},
	}, nil
}

// huggingFaceEmbeddingsRequest calls the model's feature-extraction pipeline
// on Hugging Face's own inference, or the Inference Endpoint the node names.
// The model is a Hub path, owner/name, whose segments are escaped one by one
// so the slash between them stays a path separator.
func huggingFaceEmbeddingsRequest(_ engine.Credential, descriptor map[string]any, texts []string, _ embeddingsPurpose) (providerCall, error) {
	body := map[string]any{"inputs": texts}
	if endpoint := strings.TrimSpace(textValue(descriptor["endpointUrl"], "")); endpoint != "" {
		return providerCall{url: endpoint, body: body}, nil
	}
	model := strings.Trim(strings.TrimSpace(textValue(descriptor["model"], DefaultHuggingFaceEmbeddingsModel)), "/")
	segments := strings.Split(model, "/")
	for index, segment := range segments {
		if segment == "" || segment == "." || segment == ".." {
			return providerCall{}, fmt.Errorf("model %q is not a Hugging Face model id (owner/name)", model)
		}
		segments[index] = url.PathEscape(segment)
	}
	return providerCall{url: huggingFaceRouterURL + strings.Join(segments, "/") + "/pipeline/feature-extraction", body: body}, nil
}

// decodeOpenAIEmbeddings reads OpenAI's {"data":[{"embedding","index"}]},
// which Azure and Mistral answer, placing each vector at its index.
func decodeOpenAIEmbeddings(payload []byte) ([][]float64, error) {
	var decoded struct {
		Data []struct {
			Embedding []float64 `json:"embedding"`
			Index     int       `json:"index"`
		} `json:"data"`
	}
	if err := json.Unmarshal(payload, &decoded); err != nil {
		return nil, err
	}
	vectors := make([][]float64, len(decoded.Data))
	for _, datum := range decoded.Data {
		if datum.Index < 0 || datum.Index >= len(decoded.Data) || vectors[datum.Index] != nil {
			return nil, fmt.Errorf("a vector came back for index %d, which is out of range or repeated", datum.Index)
		}
		vectors[datum.Index] = datum.Embedding
	}
	return vectors, nil
}

// decodeCohereEmbeddings reads v2's {"embeddings":{"float":[[…]]}}, in the
// order the texts were sent.
func decodeCohereEmbeddings(payload []byte) ([][]float64, error) {
	var decoded struct {
		Embeddings struct {
			Float [][]float64 `json:"float"`
		} `json:"embeddings"`
	}
	if err := json.Unmarshal(payload, &decoded); err != nil {
		return nil, err
	}
	return decoded.Embeddings.Float, nil
}

// decodeHuggingFaceEmbeddings reads the pipeline's bare array: one pooled
// vector per input. A model with no pooling answers one vector per token,
// an array one level deeper, which is refused with what to choose instead
// rather than averaged into vectors the model never produced.
func decodeHuggingFaceEmbeddings(payload []byte) ([][]float64, error) {
	var pooled [][]float64
	if err := json.Unmarshal(payload, &pooled); err == nil {
		return pooled, nil
	}
	var tokens [][][]float64
	if err := json.Unmarshal(payload, &tokens); err == nil {
		return nil, fmt.Errorf("the model answered one vector per token rather than one per text; " +
			"choose a sentence-embedding model, such as one under sentence-transformers/")
	}
	return nil, fmt.Errorf("the answer is not an array of vectors")
}

// embeddingBatches cuts texts into batches of at most size texts and, when
// maxChars is set, at most maxChars characters. A single text longer than
// maxChars goes alone, so the provider reports its own limit for it.
func embeddingBatches(texts []string, size, maxChars int) [][]string {
	var batches [][]string
	start, chars := 0, 0
	for index, text := range texts {
		length := len(text)
		full := index-start >= size || (maxChars > 0 && index > start && chars+length > maxChars)
		if full {
			batches = append(batches, texts[start:index])
			start, chars = index, 0
		}
		chars += length
	}
	if start < len(texts) {
		batches = append(batches, texts[start:])
	}
	return batches
}
