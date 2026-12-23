package nodes

// The embeddings providers that sign with a cloud account instead of a key of
// their own (FEAT-gt1dor): Amazon Bedrock, whose InvokeModel request is signed
// with an AWS access key (Signature Version 4), and Google Vertex AI, whose
// predict request carries a token minted from a service account's key. They
// share embedWithProvider with the others; what is here is each one's address,
// request, limits and answer.
//
// The region, model, project and location come from a workflow or a credential
// and end up in the address, so each is held to a strict pattern first: none
// can name another host or climb out of its path segment.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/awssigv4"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const (
	AWSBedrockEmbeddingsNodeType   = "kilasflow.embeddingsAwsBedrock"
	GoogleVertexEmbeddingsNodeType = "kilasflow.embeddingsGoogleVertex"

	// DefaultGoogleVertexEmbeddingsModel is n8n's default as well.
	DefaultGoogleVertexEmbeddingsModel = "text-embedding-005"
	// DefaultGoogleVertexLocation is where a model runs when neither the node
	// nor the credential names a region.
	DefaultGoogleVertexLocation = "us-central1"

	// cloudEmbeddingsParallel bounds the batches in flight. Titan takes one
	// text a request, so one after another a long document would take minutes.
	cloudEmbeddingsParallel = 5
)

var bedrockEmbeddingsProvider = providerEmbeddings{
	id: embeddingsProviderAWSBedrock, nodeType: AWSBedrockEmbeddingsNodeType, credentialType: credentials.AWSCredentialType,
	displayName: "Embeddings AWS Bedrock", icon: "builtin:mountain",
	description: "Turns text into vectors with an Amazon Titan or Cohere embedding model on Amazon Bedrock. Attach it to a Vector Store.",
	modelKey:    "model",
	// Cohere's limit; bedrockEmbeddingsLimits narrows it for Titan.
	maxBatch: cohereTextsPerRequest, defaultBatch: cohereTextsPerRequest, stripNewLines: true,
	request: bedrockEmbeddingsRequest, decode: decodeBedrockEmbeddings,
	authorize:    authorizeBedrock,
	secretFields: []string{credentials.AWSSecretKeyField, credentials.AWSSessionTokenField},
	limits:       bedrockEmbeddingsLimits, parallel: cloudEmbeddingsParallel, retries: defaultModelMaxRetries,
}

var vertexEmbeddingsProvider = providerEmbeddings{
	id: embeddingsProviderGoogleVertex, nodeType: GoogleVertexEmbeddingsNodeType, credentialType: credentials.GoogleServiceAccountType,
	displayName: "Embeddings Google Vertex", icon: "builtin:waypoints",
	description: "Turns text into vectors with a Google embedding model on Vertex AI. Attach it to a Vector Store.",
	modelKey:    "modelName", defaultModel: DefaultGoogleVertexEmbeddingsModel,
	maxBatch: vertexTextsPerRequest, defaultBatch: vertexTextsPerRequest,
	request: vertexEmbeddingsRequest, decode: decodeVertexEmbeddings,
	authorize:    authorizeVertex,
	secretFields: []string{credentials.ServiceAccountKeyField},
	limits:       vertexEmbeddingsLimits, parallel: cloudEmbeddingsParallel, retries: defaultModelMaxRetries,
}

// --- Amazon Bedrock

const (
	cohereTextsPerRequest = 96
	// bedrockCohereBatchChars keeps a full batch of long texts under the
	// 128,000 tokens Embed v4 reads in one request, at a little over two bytes
	// a token.
	bedrockCohereBatchChars = 300_000
)

// bedrockModelID is a model ID, an inference profile's ID, or an ARN.
var bedrockModelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]*$`)

// bedrockARNRegion reads the region out of a model's ARN, which is where that
// model has to be called.
var bedrockARNRegion = regexp.MustCompile(`^arn:aws(?:-[a-z-]+)?:bedrock:([^:]*):`)

// bedrockCohereModel reports whether a model takes Cohere's request rather
// than Titan's, and refuses one that takes neither. The ARN of a provisioned
// model or an application inference profile does not say what it runs; it is
// read as Titan, as n8n reads it.
func bedrockCohereModel(model string) (bool, error) {
	switch {
	case len(model) > 2048, !bedrockModelID.MatchString(model):
		return false, fmt.Errorf("model %q is not a Bedrock model ID, inference profile ID or ARN", truncateMessage(model))
	case strings.Contains(model, "cohere.embed"):
		return true, nil
	case strings.Contains(model, "titan-embed"), strings.HasPrefix(model, "arn:"):
		return false, nil
	}
	return false, fmt.Errorf("model %q is not an embedding model this node knows: use an Amazon Titan (amazon.titan-embed-…) or Cohere (cohere.embed-…) one",
		truncateMessage(model))
}

// CheckBedrockEmbeddingsModel says why Embeddings AWS Bedrock cannot run a
// model, or nil.
func CheckBedrockEmbeddingsModel(model string) error {
	_, err := bedrockCohereModel(model)
	return err
}

func bedrockEmbeddingsParameters() []node.PropertyDefinition {
	return []node.PropertyDefinition{
		{
			Key: "model", Label: "Model", Kind: node.PropertyString, Required: true,
			Description: "The ID of a Titan or Cohere embedding model, such as amazon.titan-embed-text-v2:0, or of an inference profile, such as us.cohere.embed-v4:0. " +
				"The model has to be available in the credential's region.",
		},
		{
			Key: "options", Label: "Options", Kind: node.PropertyCollection,
			Description: "An option you do not add keeps the provider's usual setting.",
			Fields: []node.PropertyDefinition{
				{
					Key: "additionalModelRequestFields", Label: "Additional model request fields", Kind: node.PropertyJSON, Default: "{}",
					Description: `A JSON object added to each request, such as {"dimensions": 512} for Titan v2 or {"output_dimension": 512} for Cohere v4.`,
				},
				{
					Key: ModelOptionMaxRetries, Label: "Max retries", Kind: node.PropertyNumber, Default: float64(defaultModelMaxRetries),
					TypeOptions: &node.TypeOptions{MinValue: numberBound(0)},
					Description: "How many more times a throttled or failed request is sent, 10 at most.",
				},
				{
					Key: ModelOptionTimeout, Label: "Timeout", Kind: node.PropertyNumber, Default: float64(60000),
					TypeOptions: &node.TypeOptions{MinValue: numberBound(0)},
					Description: "How long one request may take, in milliseconds. 0 allows this deployment's model ceiling; more than that is refused.",
				},
			},
		},
	}
}

func validateBedrockEmbeddings(n workflow.Node) error {
	// An expression is checked when it has a value.
	if !expression.IsExpression(n.Parameters["model"]) {
		model := strings.TrimSpace(textValue(n.Parameters["model"], ""))
		if model == "" {
			return fmt.Errorf("model is required")
		}
		if _, err := bedrockCohereModel(model); err != nil {
			return err
		}
	}
	if fields, written := mapValue(n.Parameters["options"])["additionalModelRequestFields"].(string); written {
		if _, err := bedrockRequestFields(fields); err != nil {
			return err
		}
	}
	return nil
}

// describeBedrockEmbeddings checks the node's options and adds them to its
// descriptor.
func describeBedrockEmbeddings(descriptor, options map[string]any) error {
	model := textValue(descriptor["model"], "")
	if model == "" {
		return fmt.Errorf("model is required")
	}
	if _, err := bedrockCohereModel(model); err != nil {
		return err
	}
	delete(descriptor, "batchSize")
	fields, err := bedrockRequestFields(options["additionalModelRequestFields"])
	if err != nil {
		return err
	}
	if len(fields) > 0 {
		descriptor["requestFields"] = fields
	}
	if raw, present := options[ModelOptionMaxRetries]; present && raw != nil {
		retries := numberValue(raw)
		if retries < 0 || retries != float64(int(retries)) {
			return fmt.Errorf("max retries must be a whole number of at least 0")
		}
		descriptor[ModelOptionMaxRetries] = retries
	}
	if raw, present := options[ModelOptionTimeout]; present && raw != nil {
		milliseconds := numberValue(raw)
		if milliseconds < 0 {
			return fmt.Errorf("timeout must not be negative")
		}
		timeout := time.Duration(milliseconds * float64(time.Millisecond))
		if timeout > DefaultModelTimeoutCeiling {
			return ErrModelTimeoutAboveCeiling
		}
		if timeout == 0 {
			timeout = DefaultModelTimeoutCeiling
		}
		descriptor[ModelOptionTimeout] = float64(timeout.Milliseconds())
	}
	return nil
}

// bedrockRequestFields reads the extra request fields, written as JSON text or
// given as an object by an expression.
func bedrockRequestFields(raw any) (map[string]any, error) {
	var fields map[string]any
	switch typed := raw.(type) {
	case nil:
		return nil, nil
	case map[string]any:
		fields = typed
	case string:
		if strings.TrimSpace(typed) == "" {
			return nil, nil
		}
		if err := json.Unmarshal([]byte(typed), &fields); err != nil || fields == nil {
			return nil, fmt.Errorf("additional model request fields must be a JSON object")
		}
	default:
		return nil, fmt.Errorf("additional model request fields must be a JSON object")
	}
	for _, reserved := range []string{"inputText", "texts", "inputs", "images", "inputImage"} {
		if _, present := fields[reserved]; present {
			return nil, fmt.Errorf("additional model request fields cannot set %s: the node sends the texts to embed", reserved)
		}
	}
	return fields, nil
}

func bedrockEmbeddingsLimits(_ engine.Credential, descriptor map[string]any) (int, int, error) {
	cohere, err := bedrockCohereModel(textValue(descriptor["model"], ""))
	if err != nil {
		return 0, 0, err
	}
	if cohere {
		return cohereTextsPerRequest, bedrockCohereBatchChars, nil
	}
	return 1, 0, nil
}

// bedrockEmbeddingsRequest is InvokeModel with the model family's own body, at
// the runtime endpoint of the credential's region, or of the region a model's
// ARN names.
func bedrockEmbeddingsRequest(secret engine.Credential, descriptor map[string]any, texts []string, purpose embeddingsPurpose) (providerCall, error) {
	model := textValue(descriptor["model"], "")
	cohere, err := bedrockCohereModel(model)
	if err != nil {
		return providerCall{}, err
	}
	_, region, err := credentials.ParseAWS(secret.Fields)
	if err != nil {
		return providerCall{}, fmt.Errorf("credential %q: %w", secret.Name, err)
	}
	if named := bedrockARNRegion.FindStringSubmatch(model); named != nil {
		region = named[1]
		if err := awssigv4.CheckRegion(region); err != nil {
			return providerCall{}, fmt.Errorf("the model's ARN: %w", err)
		}
	}
	body := map[string]any{}
	if cohere {
		body["texts"], body["input_type"] = texts, "search_document"
		if purpose == embedQuery {
			body["input_type"] = "search_query"
		}
	} else {
		if len(texts) != 1 {
			return providerCall{}, fmt.Errorf("a Titan request takes one text, not %d", len(texts))
		}
		body["inputText"] = texts[0]
	}
	fields, err := bedrockRequestFields(descriptor["requestFields"])
	if err != nil {
		return providerCall{}, err
	}
	for key, value := range fields {
		body[key] = value
	}
	return providerCall{
		url:    "https://bedrock-runtime." + region + ".amazonaws.com/model/" + awssigv4.EscapePathSegment(model) + "/invoke",
		body:   body,
		region: region,
	}, nil
}

func authorizeBedrock(_ context.Context, executor *EmbeddingsExecutor, secret engine.Credential, call providerCall, request *http.Request, body []byte) error {
	key, _, err := credentials.ParseAWS(secret.Fields)
	if err != nil {
		return fmt.Errorf("credential %q: %w", secret.Name, err)
	}
	return awssigv4.Sign(request, body, key, call.region, "bedrock", executor.now())
}

// decodeBedrockEmbeddings reads either family's answer: Titan's one vector
// under embedding, or Cohere's list under embeddings. Both key their vectors by
// type when a request asks for types.
func decodeBedrockEmbeddings(payload []byte) ([][]float64, error) {
	var decoded struct {
		Embedding        []float64            `json:"embedding"`
		EmbeddingsByType map[string][]float64 `json:"embeddingsByType"`
		Embeddings       json.RawMessage      `json:"embeddings"`
	}
	if err := json.Unmarshal(payload, &decoded); err != nil {
		return nil, err
	}
	if decoded.Embedding != nil {
		return [][]float64{decoded.Embedding}, nil
	}
	if len(decoded.EmbeddingsByType) > 0 {
		vector, err := embeddingOfOneType(decoded.EmbeddingsByType)
		return [][]float64{vector}, err
	}
	var list [][]float64
	if json.Unmarshal(decoded.Embeddings, &list) == nil {
		return list, nil
	}
	var byType map[string][][]float64
	if json.Unmarshal(decoded.Embeddings, &byType) == nil && len(byType) > 0 {
		return embeddingOfOneType(byType)
	}
	return nil, fmt.Errorf("the answer holds no embedding")
}

// embeddingOfOneType picks the float vectors, or the only type there is.
func embeddingOfOneType[T any](byType map[string]T) (T, error) {
	if float, present := byType["float"]; present {
		return float, nil
	}
	if len(byType) == 1 {
		for _, only := range byType {
			return only, nil
		}
	}
	var none T
	return none, fmt.Errorf("the answer holds %d embedding types and none is float; ask for one", len(byType))
}

// --- Google Vertex AI

const (
	// Vertex AI takes 250 texts a request in us-central1. Google's
	// documentation has named 5 for other regions, and its own client steps
	// down to that, so 5 is what is sent there.
	vertexTextsPerRequest          = 250
	vertexTextsPerRequestElsewhere = 5
	// vertexBatchChars keeps a request under the 20,000 tokens Vertex AI
	// takes, at a little over two bytes a token.
	vertexBatchChars = 45_000
)

var (
	// vertexRegion is a Google Cloud region, such as europe-west4. The other
	// locations, global and the eu and us multi-regions, have hosts of their
	// own; see vertexHost.
	vertexRegion = regexp.MustCompile(`^[a-z]{2,20}-[a-z]{2,20}[0-9]{1,2}$`)
	// vertexProject is a project ID, a domain-scoped one, or a project number.
	vertexProject = regexp.MustCompile(`^(?:(?:[a-z0-9-]+\.)+[a-z]+:)?[a-z][a-z0-9-]{4,28}[a-z0-9]$|^[0-9]{1,20}$`)
	// vertexModel is one path segment.
	vertexModel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@-]{0,127}$`)
)

// vertexHost is the API host of a location, and refuses text that is not one.
func vertexHost(location string) (string, error) {
	switch {
	case location == "global":
		return "aiplatform.googleapis.com", nil
	case location == "eu", location == "us":
		return "aiplatform." + location + ".rep.googleapis.com", nil
	case vertexRegion.MatchString(location):
		return location + "-aiplatform.googleapis.com", nil
	}
	return "", fmt.Errorf("%q is not a Vertex AI region, such as us-central1, global, eu or us", truncateMessage(location))
}

// CheckVertexEmbeddingsModel says why Embeddings Google Vertex cannot run a
// model, or nil.
func CheckVertexEmbeddingsModel(model string) error {
	if !vertexModel.MatchString(model) {
		return fmt.Errorf("model %q is not a Vertex AI model name, such as %s", truncateMessage(model), DefaultGoogleVertexEmbeddingsModel)
	}
	if strings.HasPrefix(model, "gemini-embedding-2") {
		return fmt.Errorf("model %s is not supported: Vertex AI does not serve it through predict; use gemini-embedding-001 or %s",
			model, DefaultGoogleVertexEmbeddingsModel)
	}
	return nil
}

func checkVertexProject(project string) error {
	if project == "" {
		return fmt.Errorf("project ID is required")
	}
	if !vertexProject.MatchString(project) {
		return fmt.Errorf("%q is not a Google Cloud project ID", truncateMessage(project))
	}
	return nil
}

func vertexEmbeddingsParameters() []node.PropertyDefinition {
	return []node.PropertyDefinition{
		{
			Key: "projectId", Label: "Project ID", Kind: node.PropertyString, Required: true,
			Description: "The Google Cloud project that has the Vertex AI API enabled and is billed for the calls.",
		},
		{
			Key: "modelName", Label: "Model name", Kind: node.PropertyString, Default: DefaultGoogleVertexEmbeddingsModel,
			Description: "The embedding model, such as text-embedding-005 (768 dimensions) or gemini-embedding-001 (3072). Vectors from one model do not match another's.",
		},
		{
			Key: "location", Label: "Region", Kind: node.PropertyString,
			Description: "Where the model runs, such as us-central1, europe-west4, global, eu or us. Left empty, it is the credential's region, or us-central1 when that is empty too.",
		},
	}
}

func validateVertexEmbeddings(n workflow.Node) error {
	written := func(key string) (string, bool) {
		if expression.IsExpression(n.Parameters[key]) {
			return "", false
		}
		return strings.TrimSpace(textValue(n.Parameters[key], "")), true
	}
	if project, ok := written("projectId"); ok {
		if err := checkVertexProject(project); err != nil {
			return err
		}
	}
	if model, ok := written("modelName"); ok && model != "" {
		if err := CheckVertexEmbeddingsModel(model); err != nil {
			return err
		}
	}
	if location, ok := written("location"); ok && location != "" {
		if _, err := vertexHost(location); err != nil {
			return err
		}
	}
	return nil
}

func describeVertexEmbeddings(descriptor, parameters map[string]any) error {
	if err := CheckVertexEmbeddingsModel(textValue(descriptor["model"], "")); err != nil {
		return err
	}
	project := strings.TrimSpace(textValue(parameters["projectId"], ""))
	if err := checkVertexProject(project); err != nil {
		return err
	}
	delete(descriptor, "batchSize")
	descriptor["project"] = project
	if location := strings.TrimSpace(textValue(parameters["location"], "")); location != "" {
		if _, err := vertexHost(location); err != nil {
			return err
		}
		descriptor["location"] = location
	}
	return nil
}

func vertexLocation(secret engine.Credential, descriptor map[string]any) string {
	for _, location := range []string{textValue(descriptor["location"], ""), secret.Fields[credentials.ServiceAccountRegionField]} {
		if location = strings.TrimSpace(location); location != "" {
			return location
		}
	}
	return DefaultGoogleVertexLocation
}

func vertexEmbeddingsLimits(secret engine.Credential, descriptor map[string]any) (int, int, error) {
	switch {
	case strings.HasPrefix(textValue(descriptor["model"], ""), "gemini-embedding"):
		// gemini-embedding-001 takes a single text.
		return 1, 0, nil
	case vertexLocation(secret, descriptor) == DefaultGoogleVertexLocation:
		return vertexTextsPerRequest, vertexBatchChars, nil
	}
	return vertexTextsPerRequestElsewhere, vertexBatchChars, nil
}

// vertexEmbeddingsRequest is predict on a Google-published model. A stored
// document and a search query are embedded for their own task, as Google
// recommends for retrieval.
func vertexEmbeddingsRequest(secret engine.Credential, descriptor map[string]any, texts []string, purpose embeddingsPurpose) (providerCall, error) {
	location := vertexLocation(secret, descriptor)
	host, err := vertexHost(location)
	if err != nil {
		return providerCall{}, err
	}
	project, model := textValue(descriptor["project"], ""), textValue(descriptor["model"], "")
	if err := checkVertexProject(project); err != nil {
		return providerCall{}, err
	}
	if err := CheckVertexEmbeddingsModel(model); err != nil {
		return providerCall{}, err
	}
	task := "RETRIEVAL_DOCUMENT"
	if purpose == embedQuery {
		task = "RETRIEVAL_QUERY"
	}
	instances := make([]map[string]any, len(texts))
	for index, text := range texts {
		instances[index] = map[string]any{"content": text, "task_type": task}
	}
	return providerCall{
		url: "https://" + host + "/v1/projects/" + project + "/locations/" + location +
			"/publishers/google/models/" + model + ":predict",
		body: map[string]any{"instances": instances},
	}, nil
}

// authorizeVertex mints, or reuses, the service account's own token. The user
// a credential impersonates is left out: that is for Workspace data, and
// Vertex AI checks what the project granted the service account.
func authorizeVertex(ctx context.Context, executor *EmbeddingsExecutor, secret engine.Credential, _ providerCall, request *http.Request, _ []byte) error {
	token, err := executor.googleTokens.Token(ctx, map[string]string{
		credentials.ServiceAccountEmailField: secret.Fields[credentials.ServiceAccountEmailField],
		credentials.ServiceAccountKeyField:   secret.Fields[credentials.ServiceAccountKeyField],
	}, credentials.GoogleCloudPlatformScope)
	if err != nil {
		return fmt.Errorf("credential %q: %w", secret.Name, err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	return nil
}

// decodeVertexEmbeddings reads {"predictions":[{"embeddings":{"values":[…]}}]},
// in the order the texts were sent.
func decodeVertexEmbeddings(payload []byte) ([][]float64, error) {
	var decoded struct {
		Predictions []struct {
			Embeddings struct {
				Values []float64 `json:"values"`
			} `json:"embeddings"`
		} `json:"predictions"`
	}
	if err := json.Unmarshal(payload, &decoded); err != nil {
		return nil, err
	}
	vectors := make([][]float64, len(decoded.Predictions))
	for index, prediction := range decoded.Predictions {
		vectors[index] = prediction.Embeddings.Values
	}
	return vectors, nil
}
