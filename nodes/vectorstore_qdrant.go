// The Qdrant vector store: n8n's vectorStoreQdrant over Qdrant's REST API.
//
// Qdrant needs no driver. A collection is created with a vector size and a
// distance, points are upserted with a payload, and a search returns scored
// points, all as JSON over HTTP. Every request goes through the deployment's
// outbound policy (safehttp) and carries the qdrantApi credential, whose
// domain scope defaults to the host of its own URL, so a workflow editor can
// neither aim the key at another host nor reach an internal address the
// policy refuses.
//
// The node takes the four vector-store modes the other stores take: insert
// (creating the collection when it is absent), Get Many, retrieve (the
// vectorStoreSource descriptor a Vector Store Tool reads) and
// retrieve-as-tool. A document is stored as n8n's LangChain store stores it:
// its text under the `content` payload key and its metadata under `metadata`,
// both renamable through n8n's own options.
package nodes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Qdrant vector store identity.
const (
	VectorStoreQdrantExecutorID = "core.vectorStoreQdrant"
	VectorStoreQdrantNodeType   = "kilasflow.vectorStoreQdrant"
	// QdrantCredentialType is n8n's credential id, so an imported node asks
	// for the same credential.
	QdrantCredentialType = "qdrantApi"
)

// The payload keys a document's text and metadata live under when the node
// names none: n8n's defaults, which are LangChain's.
const (
	DefaultQdrantContentPayloadKey  = "content"
	DefaultQdrantMetadataPayloadKey = "metadata"
)

// vectorBackendQdrant is the backend a Qdrant store's descriptors name, the
// one the agent's retriever dispatches on.
const vectorBackendQdrant = "qdrant"

// qdrantUpsertBatch bounds the points one upsert request carries, so a large
// ingest is several modest requests rather than one body the size of the run.
const qdrantUpsertBatch = 100

// qdrantIDNamespace derives a point id from a document id that is neither a
// UUID nor an unsigned integer, the only two ids Qdrant accepts. The same
// document id always maps to the same point, so inserting it again replaces
// it instead of storing a duplicate.
var qdrantIDNamespace = uuid.MustParse("6f0c6a1e-2b7e-4f53-9a1d-6b8f0d3c2a41")

func vectorStoreQdrantNode() node.Definition {
	return node.Definition{
		Type:        VectorStoreQdrantNodeType,
		Version:     workflow.V(1),
		Credentials: []node.CredentialRequirement{{Type: QdrantCredentialType, Required: true}},
		DisplayName: "Qdrant Vector Store",
		Description: "Inserts and retrieves documents in a Qdrant collection over its REST API. Insert creates the collection when it is absent, sized to the embeddings and ranked by cosine.",
		Category:    "AI",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:hexagon"},
		IconColor:   "#dc244c",
		Subtitle:    "{{ $parameter.mode }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		PortsFor:    vectorStorePortsFor,
		Parameters: []node.PropertyDefinition{
			{
				Key: "mode", Label: "Mode", Kind: node.PropertyOptions, Default: VectorModeInsert,
				Options: []node.PropertyOption{
					{Label: "Insert documents", Value: VectorModeInsert},
					{Label: "Get many", Value: VectorModeGetMany},
					{Label: "Retrieve as tool", Value: VectorModeRetrieveAsTool},
					{Label: "Retrieve (for vector store tool)", Value: VectorModeRetrieve},
				},
			},
			{
				Key: "qdrantCollection", Label: "Collection", Kind: node.PropertyResourceLocator, Required: true,
				Description: "The Qdrant collection, by name. Insert creates it when it does not exist.",
				Modes: []node.PropertyMode{
					{Name: "list", Label: "From list", Kind: node.PropertyString, Placeholder: "documents"},
					{Name: "id", Label: "By name", Kind: node.PropertyString, Placeholder: "documents"},
				},
			},
			{
				Key: "prompt", Label: "Prompt", Kind: node.PropertyString,
				Description: "The search text Get many embeds with the Embeddings sub-node. Empty reads the first input item's text.",
			},
			{
				Key: "topK", Label: "Limit", Kind: node.PropertyNumber, Default: float64(DefaultVectorTopK),
				Description: fmt.Sprintf("How many documents a search returns, from 1 to %d.", MaxVectorTopK),
			},
			useRerankerProperty("Limit"),
			vectorResultsProperty(),
			{Key: "toolName", Label: "Tool name", Kind: node.PropertyString},
			{Key: "toolDescription", Label: "Tool description", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Rows: 2}},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				Fields: []node.PropertyDefinition{
					{
						Key: "contentPayloadKey", Label: "Content payload key", Kind: node.PropertyString, Default: DefaultQdrantContentPayloadKey,
						Description: "The payload key a document's text is stored under.",
					},
					{
						Key: "metadataPayloadKey", Label: "Metadata payload key", Kind: node.PropertyString, Default: DefaultQdrantMetadataPayloadKey,
						Description: "The payload key a document's metadata is stored under.",
					},
					{
						Key: "collectionConfig", Label: "Collection config", Kind: node.PropertyJSON,
						Description: "The body Insert creates an absent collection with, in Qdrant's own shape. Without a `vectors` entry the collection is sized to the embeddings and ranked by cosine.",
					},
					{
						Key: "searchFilterJson", Label: "Search filter", Kind: node.PropertyJSON,
						Description: "A Qdrant filter object every search applies, for example {\"must\": [{\"key\": \"metadata.source\", \"match\": {\"value\": \"handbook\"}}]}.",
					},
				},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     VectorStoreQdrantExecutorID,
		Validate:       withRerankerValidation(validateVectorStoreQdrant),
		Codex:          &node.NodeCodex{Categories: []string{"AI"}, Subcategories: map[string][]string{"AI": {"Vector Stores"}}},
	}
}

func validateVectorStoreQdrant(n workflow.Node) error {
	if !property.LocatorIsSet(n.Parameters["qdrantCollection"]) {
		return fmt.Errorf("qdrantCollection is required: name the Qdrant collection")
	}
	if locator, ok := property.ReadLocator(n.Parameters["qdrantCollection"]); ok && !expression.IsExpression(locator.Value) {
		if name, isText := locator.Value.(string); isText {
			if err := checkQdrantCollectionName(strings.TrimSpace(name)); err != nil {
				return err
			}
		}
	}
	switch mode := vectorStoreModeOf(n.Parameters); mode {
	case VectorModeInsert, VectorModeGetMany, VectorModeRetrieve, VectorModeRetrieveAsTool:
	default:
		return fmt.Errorf("mode %q is not one the Qdrant vector store runs; use insert, getMany, retrieve or retrieve-as-tool", mode)
	}
	if raw, present := n.Parameters["topK"]; present && raw != nil && !expression.IsExpression(raw) {
		if _, err := vectorToolTopK(raw); err != nil {
			return err
		}
	}
	options, _ := n.Parameters["options"].(map[string]any)
	for _, key := range []string{"collectionConfig", "searchFilterJson"} {
		if raw := options[key]; raw != nil && !expression.IsExpression(raw) {
			if _, err := vectorObject(raw); err != nil {
				return fmt.Errorf("options.%s must be a JSON object: %v", key, err)
			}
		}
	}
	return nil
}

// VectorStoreQdrantExecutor runs the Qdrant store. Its HTTP client is the
// deployment's policy client, so every dial is checked after DNS resolution.
type VectorStoreQdrantExecutor struct {
	embedder *EmbeddingsExecutor
	policy   safehttp.Policy
	client   *http.Client
}

// NewVectorStoreQdrantExecutor builds the executor for one outbound policy.
func NewVectorStoreQdrantExecutor(embedder *EmbeddingsExecutor, policy safehttp.Policy) *VectorStoreQdrantExecutor {
	return &VectorStoreQdrantExecutor{embedder: embedder, policy: policy, client: safehttp.NewClient(policy)}
}

// qdrantConfig is one node's store: the collection, the payload keys, the
// filter and creation body, and the credential by id.
type qdrantConfig struct {
	collection, contentKey, metadataKey, credentialID string
	filter, collectionConfig                          map[string]any
}

func parseQdrantConfig(ir workflow.IRNode) (qdrantConfig, error) {
	cfg := qdrantConfig{
		collection:   qdrantCollectionName(ir.Parameters["qdrantCollection"]),
		contentKey:   DefaultQdrantContentPayloadKey,
		metadataKey:  DefaultQdrantMetadataPayloadKey,
		credentialID: strings.TrimSpace(ir.Credentials[QdrantCredentialType]),
	}
	if err := checkQdrantCollectionName(cfg.collection); err != nil {
		return qdrantConfig{}, err
	}
	if cfg.credentialID == "" {
		return qdrantConfig{}, fmt.Errorf("a %s credential is required", QdrantCredentialType)
	}
	options, _ := ir.Parameters["options"].(map[string]any)
	if key := strings.TrimSpace(textValue(options["contentPayloadKey"], "")); key != "" {
		cfg.contentKey = key
	}
	if key := strings.TrimSpace(textValue(options["metadataPayloadKey"], "")); key != "" {
		cfg.metadataKey = key
	}
	var err error
	if cfg.filter, err = vectorObject(options["searchFilterJson"]); err != nil {
		return qdrantConfig{}, fmt.Errorf("options.searchFilterJson must be a JSON object: %v", err)
	}
	if cfg.collectionConfig, err = vectorObject(options["collectionConfig"]); err != nil {
		return qdrantConfig{}, fmt.Errorf("options.collectionConfig must be a JSON object: %v", err)
	}
	return cfg, nil
}

// checkQdrantCollectionName refuses a collection name that cannot be one URL
// segment below /collections: none at all, or a dot segment, which a proxy in
// front of Qdrant may resolve to another endpoint before Qdrant sees it. Any
// other character is escaped by PathSegment and left for Qdrant to judge.
func checkQdrantCollectionName(collection string) error {
	switch collection {
	case "":
		return fmt.Errorf("qdrantCollection is required: name the Qdrant collection")
	case ".", "..":
		return fmt.Errorf("qdrantCollection %q is not a collection name", collection)
	}
	return nil
}

// qdrantCollectionName reads the collection out of n8n's resource locator,
// or out of a plain string a hand-written graph may carry.
func qdrantCollectionName(raw any) string {
	locator, ok := property.ReadLocator(raw)
	if !ok {
		return ""
	}
	if value, isText := locator.Value.(string); isText {
		return strings.TrimSpace(value)
	}
	return ""
}

func (executor *VectorStoreQdrantExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	return withStoreParameters(ctx, ir, input, request, func(ir workflow.IRNode, input workflow.NodeInput) (workflow.NodeOutput, error) {
		return executor.run(ctx, ir, input, request)
	})
}

// run is Execute with every parameter a value.
func (executor *VectorStoreQdrantExecutor) run(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cfg, err := parseQdrantConfig(ir)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	switch mode := vectorStoreModeOf(ir.Parameters); mode {
	case VectorModeRetrieve:
		return retrieveDescriptor(ir, input, qdrantSourceFields(ir, cfg, input))
	case VectorModeRetrieveAsTool:
		return executor.emitTool(ir, cfg, input)
	case VectorModeGetMany:
		return executor.search(ctx, ir, cfg, input, request)
	case VectorModeInsert:
		return executor.insert(ctx, ir, cfg, input, request)
	default:
		return nil, fmt.Errorf("node %q: mode %q is not one the Qdrant vector store runs", ir.Name, mode)
	}
}

// qdrantSourceFields describes the store to the node that reads it: the
// collection, the payload keys, the filter and the credential by id, never
// its key or its URL, which the reader resolves itself per query.
func qdrantSourceFields(ir workflow.IRNode, cfg qdrantConfig, input workflow.NodeInput) map[string]any {
	fields := map[string]any{
		"nodeName":           ir.Name,
		"backend":            vectorBackendQdrant,
		"collection":         cfg.collection,
		"contentPayloadKey":  cfg.contentKey,
		"metadataPayloadKey": cfg.metadataKey,
		"credentialId":       cfg.credentialID,
	}
	if cfg.filter != nil {
		fields["searchFilter"] = cfg.filter
	}
	if embeddings := embeddingsDescriptorOf(input["embedding"]); embeddings != nil {
		fields["embeddings"] = embeddings
	}
	return fields
}

func (executor *VectorStoreQdrantExecutor) emitTool(ir workflow.IRNode, cfg qdrantConfig, input workflow.NodeInput) (workflow.NodeOutput, error) {
	name := strings.TrimSpace(textValue(ir.Parameters["toolName"], ""))
	if name == "" {
		name = workflow.NormalizeToolName(ir.Name)
	}
	description := strings.TrimSpace(textValue(ir.Parameters["toolDescription"], ""))
	if description == "" {
		description = "Retrieve relevant documents from the " + cfg.collection + " Qdrant collection."
	}
	descriptor := qdrantSourceFields(ir, cfg, input)
	if err := withStoreReranker(ir, input, descriptor); err != nil {
		return nil, err
	}
	descriptor["kind"] = toolKindVectorStore
	descriptor["name"] = name
	descriptor["description"] = description
	descriptor["topK"] = qdrantTopK(ir.Parameters["topK"])
	return workflow.NodeOutput{[]workflow.Item{{JSON: map[string]any{descriptorKey: descriptor}}}}, nil
}

// qdrantTopK reads a limit as the search runs it: the default when it is
// absent or not positive, and never more than the store's search bound.
func qdrantTopK(raw any) int {
	topK := int(numberValue(raw))
	if topK <= 0 {
		return DefaultVectorTopK
	}
	if topK > MaxVectorTopK {
		return MaxVectorTopK
	}
	return topK
}

func (executor *VectorStoreQdrantExecutor) insert(ctx context.Context, ir workflow.IRNode, cfg qdrantConfig, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	drafts := documentsFromItems(input["document"])
	if len(drafts) == 0 {
		drafts = documentsFromItems(input["main"])
	}
	if len(drafts) == 0 {
		return nil, fmt.Errorf("node %q: at least one document is required", ir.Name)
	}
	if descriptor := embeddingsDescriptorOf(input["embedding"]); descriptor != nil {
		texts := make([]string, 0, len(drafts))
		for _, draft := range drafts {
			texts = append(texts, draft.Content)
		}
		vectors, err := executor.embedder.EmbedFromDescriptor(ctx, ir.Name, descriptor, request, texts)
		if err != nil {
			return nil, err
		}
		for index := range drafts {
			drafts[index].Embedding = vectors[index]
		}
	}
	points := make([]any, 0, len(drafts))
	ids := make([]string, 0, len(drafts))
	dimension := 0
	for index, draft := range drafts {
		if len(draft.Embedding) == 0 {
			return nil, fmt.Errorf("node %q: item %d carries no embedding vector; connect an Embeddings sub-node", ir.Name, index+1)
		}
		if dimension == 0 {
			dimension = len(draft.Embedding)
		} else if len(draft.Embedding) != dimension {
			return nil, fmt.Errorf("node %q: item %d has a %d-dimension vector where the first had %d", ir.Name, index+1, len(draft.Embedding), dimension)
		}
		id, err := qdrantPointID(draft.DocumentID)
		if err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		metadata := draft.Metadata
		if metadata == nil {
			metadata = map[string]any{}
		}
		points = append(points, map[string]any{
			"id":      id,
			"vector":  draft.Embedding,
			"payload": map[string]any{cfg.contentKey: draft.Content, cfg.metadataKey: metadata},
		})
		ids = append(ids, fmt.Sprint(id))
	}
	connection, err := openQdrant(ctx, request, cfg.credentialID, executor.policy, executor.client)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if err := connection.ensureCollection(ctx, cfg.collection, dimension, cfg.collectionConfig); err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	for start := 0; start < len(points); start += qdrantUpsertBatch {
		end := min(start+qdrantUpsertBatch, len(points))
		if err := connection.upsert(ctx, cfg.collection, points[start:end]); err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
	}
	output := make([]workflow.Item, 0, len(drafts))
	seen := map[string]struct{}{}
	for index, draft := range drafts {
		output = appendUniqueInsertOutput(output, seen, vectorInsertOutput(draft, ids[index], "collection", cfg.collection))
	}
	return workflow.NodeOutput{output}, nil
}

// qdrantPointID turns a document id into one Qdrant accepts: a UUID or an
// unsigned integer is kept, any other id maps to the same name-based UUID
// every time, and no id gets a fresh random one.
func qdrantPointID(id string) (any, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		generated, err := uuid.NewRandom()
		if err != nil {
			return nil, err
		}
		return generated.String(), nil
	}
	if parsed, err := uuid.Parse(id); err == nil {
		return parsed.String(), nil
	}
	// Only an id that is the canonical text of its number is kept as that
	// number: "007" read as 7 would overwrite the document whose id is "7".
	if number, err := strconv.ParseUint(id, 10, 64); err == nil && strconv.FormatUint(number, 10) == id {
		return number, nil
	}
	return uuid.NewSHA1(qdrantIDNamespace, []byte(id)).String(), nil
}

func (executor *VectorStoreQdrantExecutor) search(ctx context.Context, ir workflow.IRNode, cfg qdrantConfig, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	queryText := strings.TrimSpace(textValue(ir.Parameters["prompt"], ""))
	if queryText == "" && len(input["main"]) > 0 {
		queryText = documentText(input["main"][0].JSON, "text")
	}
	descriptor := embeddingsDescriptorOf(input["embedding"])
	if queryText == "" || descriptor == nil {
		return nil, fmt.Errorf("node %q: a prompt and an Embeddings sub-node are required", ir.Name)
	}
	reranker, err := storeReranker(ir, input)
	if err != nil {
		return nil, err
	}
	vector, err := executor.embedder.EmbedQueryFromDescriptor(ctx, ir.Name, descriptor, request, queryText)
	if err != nil {
		return nil, err
	}
	connection, err := openQdrant(ctx, request, cfg.credentialID, executor.policy, executor.client)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	hits, err := connection.search(ctx, cfg.collection, vector, qdrantTopK(ir.Parameters["topK"]), cfg.filter)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	encoded := make([]any, 0, len(hits))
	for _, hit := range hits {
		match := hit.match(cfg.contentKey, cfg.metadataKey)
		encoded = append(encoded, map[string]any{
			"id": match.ID, "text": match.Content, "metadata": match.Metadata,
			"score": hit.Score, "distance": match.Distance,
		})
	}
	if encoded, err = executor.embedder.rerankMatchMaps(ctx, ir.Name, reranker, request, queryText, encoded, matchText); err != nil {
		return nil, err
	}
	return workflow.NodeOutput{{{JSON: map[string]any{"collection": cfg.collection, "matches": encoded}}}}, nil
}

// searchQdrantFromTool is the agent retriever's Qdrant backend: the same
// credential resolution, host scope and outbound policy as the node itself.
func searchQdrantFromTool(ctx context.Context, tool *vectorStoreTool, query []float64) ([]VectorMatch, error) {
	connection, err := openQdrant(ctx, tool.request, tool.credentialID, tool.httpPolicy, tool.httpClient)
	if err != nil {
		return nil, err
	}
	hits, err := connection.search(ctx, tool.collection, query, qdrantTopK(tool.topK), tool.filter)
	if err != nil {
		return nil, err
	}
	matches := make([]VectorMatch, 0, len(hits))
	for _, hit := range hits {
		matches = append(matches, hit.match(tool.contentPayloadKey, tool.metadataPayloadKey))
	}
	return matches, nil
}

// qdrantConnection is one resolved instance: its REST base and the
// credential every request carries.
type qdrantConnection struct {
	base       *url.URL
	credential engine.Credential
	policy     safehttp.Policy
	client     *http.Client
}

// openQdrant resolves the credential and checks, before any request is
// built, that its URL passes the outbound policy and lies inside the
// credential's own domain scope.
func openQdrant(ctx context.Context, request engine.Request, credentialID string, policy safehttp.Policy, client *http.Client) (*qdrantConnection, error) {
	if request.Credentials == nil {
		return nil, fmt.Errorf("credentials are not available in this runtime")
	}
	if strings.TrimSpace(credentialID) == "" {
		return nil, fmt.Errorf("a %s credential is required", QdrantCredentialType)
	}
	secret, err := request.Credentials.ResolveCredential(ctx, credentialID)
	if err != nil {
		return nil, err
	}
	if err := secret.CheckType(QdrantCredentialType); err != nil {
		return nil, err
	}
	raw := strings.TrimSpace(secret.Fields["qdrantUrl"])
	if raw == "" {
		return nil, fmt.Errorf("credential %q names no Qdrant URL", secret.Name)
	}
	base, err := url.Parse(raw)
	if err != nil || base.Host == "" {
		return nil, fmt.Errorf("credential %q holds a Qdrant URL that is not a valid absolute URL", secret.Name)
	}
	if err := policy.CheckURL(base); err != nil {
		return nil, err
	}
	if !secret.AllowsHost(base.Host) {
		return nil, fmt.Errorf("credential %q is not allowed for host %q", secret.Name, base.Hostname())
	}
	if client == nil {
		client = safehttp.NewClient(policy)
	}
	base.RawQuery, base.Fragment = "", ""
	return &qdrantConnection{base: base, credential: secret, policy: policy, client: client}, nil
}

// qdrantError is a refusal Qdrant answered with, carrying the status so a
// caller can tell a missing collection from a broken request.
type qdrantError struct {
	status  int
	message string
}

func (err *qdrantError) Error() string {
	if err.message == "" {
		return fmt.Sprintf("Qdrant answered %d", err.status)
	}
	return fmt.Sprintf("Qdrant answered %d: %s", err.status, err.message)
}

// call sends one request below the instance's base path and decodes the
// answer's `result`. The credential is scoped to the request and its
// redirect chain before the key is placed on it.
func (connection *qdrantConnection) call(ctx context.Context, method, path string, query url.Values, body any) (json.RawMessage, error) {
	// path is already escaped, a collection name through PathSegment, so it
	// joins the base's escaped path and the decoded form is derived from that.
	// Written into Path instead, it would be escaped a second time: "my docs"
	// would reach Qdrant as the name "my%20docs", a different collection.
	target := *connection.base
	escaped := strings.TrimRight(connection.base.EscapedPath(), "/") + path
	decoded, err := url.PathUnescape(escaped)
	if err != nil {
		return nil, fmt.Errorf("the Qdrant request could not be built")
	}
	target.Path, target.RawPath = decoded, escaped
	if query != nil {
		target.RawQuery = query.Encode()
	}
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(encoded)
	}
	httpRequest, err := http.NewRequestWithContext(ctx, method, target.String(), reader)
	if err != nil {
		return nil, fmt.Errorf("the Qdrant request could not be built")
	}
	httpRequest.Header.Set("Accept", "application/json")
	if body != nil {
		httpRequest.Header.Set("Content-Type", "application/json")
	}
	if err := connection.credential.ScopeRequest(httpRequest); err != nil {
		return nil, err
	}
	apiKey := strings.TrimSpace(connection.credential.Fields["apiKey"])
	if apiKey != "" {
		if err := credentials.Apply(httpRequest, connection.credential.Type, connection.credential.Fields); err != nil {
			return nil, err
		}
	}
	response, err := awaiting.Do(connection.client, httpRequest)
	if err != nil {
		return nil, connection.redact(safehttp.RedactError(err))
	}
	defer response.Body.Close()
	contents, truncated, err := connection.policy.ReadResponse(response)
	if err != nil {
		return nil, fmt.Errorf("read Qdrant's answer: %w", connection.redact(err))
	}
	if truncated {
		return nil, fmt.Errorf("Qdrant's answer exceeds the configured response size limit")
	}
	var answer struct {
		Result json.RawMessage `json:"result"`
		Status json.RawMessage `json:"status"`
	}
	decodeErr := json.Unmarshal(contents, &answer)
	if response.StatusCode >= 300 {
		return nil, &qdrantError{status: response.StatusCode, message: connection.redactText(qdrantStatusMessage(answer.Status))}
	}
	if decodeErr != nil {
		return nil, fmt.Errorf("Qdrant's answer was not the JSON expected")
	}
	return answer.Result, nil
}

// qdrantStatusMessage reads the reason out of Qdrant's error status, which
// is `{"error": "..."}` on a refusal.
func qdrantStatusMessage(raw json.RawMessage) string {
	var status struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(raw, &status); err != nil {
		return ""
	}
	const limit = 500
	if len(status.Error) > limit {
		return strings.ToValidUTF8(status.Error[:limit], "") + "…"
	}
	return status.Error
}

func (connection *qdrantConnection) redactText(text string) string {
	if apiKey := strings.TrimSpace(connection.credential.Fields["apiKey"]); apiKey != "" {
		text = strings.ReplaceAll(text, apiKey, "[redacted]")
	}
	return text
}

func (connection *qdrantConnection) redact(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s", connection.redactText(err.Error()))
}

func qdrantCollectionPath(collection string) string {
	return "/collections/" + safehttp.PathSegment(collection)
}

// ensureCollection creates the collection when Qdrant does not have it. The
// body is the node's collectionConfig, given a cosine vector of the
// embeddings' dimension when it names no vectors of its own. A collection
// created between the check and the create is not an error.
func (connection *qdrantConnection) ensureCollection(ctx context.Context, collection string, dimension int, config map[string]any) error {
	_, err := connection.call(ctx, http.MethodGet, qdrantCollectionPath(collection), nil, nil)
	if err == nil {
		return nil
	}
	var refused *qdrantError
	if !asQdrantError(err, &refused) || refused.status != http.StatusNotFound {
		return err
	}
	body := make(map[string]any, len(config)+1)
	for key, value := range config {
		body[key] = value
	}
	if _, named := body["vectors"]; !named {
		body["vectors"] = map[string]any{"size": dimension, "distance": "Cosine"}
	}
	_, err = connection.call(ctx, http.MethodPut, qdrantCollectionPath(collection), nil, body)
	if asQdrantError(err, &refused) && refused.status == http.StatusConflict {
		return nil
	}
	if err != nil {
		return fmt.Errorf("create the Qdrant collection %q: %w", collection, err)
	}
	return nil
}

func asQdrantError(err error, target **qdrantError) bool {
	return err != nil && errors.As(err, target)
}

// upsert writes points and waits until Qdrant has applied them, so a search
// later in the same run sees them.
func (connection *qdrantConnection) upsert(ctx context.Context, collection string, points []any) error {
	_, err := connection.call(ctx, http.MethodPut, qdrantCollectionPath(collection)+"/points", url.Values{"wait": {"true"}}, map[string]any{"points": points})
	return err
}

// qdrantHit is one scored point a search returned.
type qdrantHit struct {
	ID      any            `json:"id"`
	Score   float64        `json:"score"`
	Payload map[string]any `json:"payload"`
}

// match reads the document out of the hit's payload. Distance is 1 − score,
// which is the cosine distance for a cosine collection, so lower stays closer
// as it is for every other store.
func (hit qdrantHit) match(contentKey, metadataKey string) VectorMatch {
	match := VectorMatch{ID: qdrantIDText(hit.ID), Distance: 1 - hit.Score}
	match.Content = textValue(hit.Payload[contentKey], "")
	if metadata, ok := hit.Payload[metadataKey].(map[string]any); ok {
		match.Metadata = metadata
	}
	return match
}

func qdrantIDText(id any) string {
	switch typed := id.(type) {
	case string:
		return typed
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case json.Number:
		return typed.String()
	case nil:
		return ""
	default:
		return fmt.Sprint(typed)
	}
}

// search runs a similarity query with the payload, under the node's filter.
func (connection *qdrantConnection) search(ctx context.Context, collection string, vector []float64, limit int, filter map[string]any) ([]qdrantHit, error) {
	body := map[string]any{"vector": vector, "limit": limit, "with_payload": true}
	if filter != nil {
		body["filter"] = filter
	}
	result, err := connection.call(ctx, http.MethodPost, qdrantCollectionPath(collection)+"/points/search", nil, body)
	if err != nil {
		return nil, err
	}
	var hits []qdrantHit
	if err := json.Unmarshal(result, &hits); err != nil {
		return nil, fmt.Errorf("Qdrant's search answer was not the list of points expected")
	}
	return hits, nil
}
