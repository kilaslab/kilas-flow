// The Pinecone vector store: a vector store whose documents live in a
// Pinecone index the customer owns, reached over Pinecone's REST API.
//
// It runs the same four modes as the PGVector store: insert (documents from a
// document loader, embedded by an Embeddings sub-node, upserted into the
// index), Get Many (one similarity query per input item), retrieve (the store
// handed to a Vector Store Tool) and retrieve-as-tool (the store as an agent
// tool). The index is named, never its address: the node describes the index
// on Pinecone's control plane and talks to the host that answer names, and
// only to a host under pinecone.io over https, so a describe answer cannot
// steer the API key anywhere else.
package nodes

import (
	"fmt"
	"math"
	"regexp"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Pinecone vector store identity.
const (
	VectorStorePineconeExecutorID = "core.vectorStorePinecone"
	VectorStorePineconeNodeType   = "kilasflow.vectorStorePinecone"
	// PineconeCredentialType is n8n's credential ID, so an imported store
	// asks for a credential of the name it was authored against.
	PineconeCredentialType = "pineconeApi"
	// PineconeAPIVersion is the dated API version every request names in
	// X-Pinecone-Api-Version. Pinecone answers in that version's shapes
	// whatever its current default is.
	PineconeAPIVersion = "2026-04"
)

// pineconeBackend is the backend a Pinecone store's descriptor names, which
// the agent's retrieval tool dispatches on.
const pineconeBackend = "pinecone"

// DefaultPineconeEmbeddingBatch is how many documents one embeddings call
// carries during an insert when the node names no batch size.
const DefaultPineconeEmbeddingBatch = 200

// MaxPineconeEmbeddingBatch bounds one embeddings call: OpenAI's embeddings
// endpoint takes at most 2,048 inputs a request.
const MaxPineconeEmbeddingBatch = 2048

// pineconeIndexName is Pinecone's rule for an index name: lowercase letters,
// digits and hyphens, at most 45 characters. Checked before the name goes
// into a URL path, so a name cannot carry a path of its own.
var pineconeIndexName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,44}$`)

func vectorStorePineconeNode() node.Definition {
	return node.Definition{
		Type:        VectorStorePineconeNodeType,
		Version:     workflow.V(1),
		Credentials: []node.CredentialRequirement{{Type: PineconeCredentialType, Required: true}},
		DisplayName: "Pinecone Vector Store",
		Description: "Inserts documents into and retrieves them from a Pinecone index you own. The index must already exist, with the dimension of the connected embeddings model.",
		Category:    "AI",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:tree-pine"},
		IconColor:   "#1c17ff",
		Subtitle:    "{{ $parameter.mode }} {{ $parameter.pineconeIndex }}",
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
				Key: "pineconeIndex", Label: "Pinecone index", Kind: node.PropertyString, Required: true,
				Description: "The index's name. Its host is looked up on Pinecone's control plane on every run.",
			},
			{
				Key: "pineconeNamespace", Label: "Namespace", Kind: node.PropertyString,
				Description: "The namespace to write to or search. Empty is the index's default namespace.",
			},
			{
				Key: "clearNamespace", Label: "Clear namespace", Kind: node.PropertyBoolean, Default: false,
				Description: "Insert only: delete every record in the namespace before inserting. Needs a namespace; the default namespace is never cleared.",
			},
			{
				Key: "metadataFilter", Label: "Metadata filter", Kind: node.PropertyJSON,
				Description: `A Pinecone metadata filter every match must satisfy, for example {"genre": {"$eq": "drama"}}.`,
			},
			{
				Key: "query", Label: "Query", Kind: node.PropertyString,
				Description: "Get many: the text to search for. Empty reads each input item's text.",
			},
			{
				Key: "topK", Label: "Top K", Kind: node.PropertyNumber, Default: float64(DefaultVectorTopK),
				Description: fmt.Sprintf("How many matches a search returns, from 1 to %d.", MaxVectorTopK),
			},
			useRerankerProperty("Top K"),
			{
				Key: "includeDocumentMetadata", Label: "Include metadata", Kind: node.PropertyBoolean, Default: true,
				Description: "Get many: whether each document carries its metadata.",
			},
			{
				Key: "embeddingBatchSize", Label: "Embedding batch size", Kind: node.PropertyNumber, Default: float64(DefaultPineconeEmbeddingBatch),
				Description: fmt.Sprintf("Insert: how many documents one embeddings request carries, from 1 to %d.", MaxPineconeEmbeddingBatch),
			},
			{Key: "toolName", Label: "Tool name", Kind: node.PropertyString},
			{Key: "toolDescription", Label: "Tool description", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Rows: 2}},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     VectorStorePineconeExecutorID,
		Validate:       withRerankerValidation(validateVectorStorePinecone),
		Codex:          &node.NodeCodex{Categories: []string{"AI"}, Subcategories: map[string][]string{"AI": {"Vector Stores"}}},
	}
}

// validateVectorStorePinecone checks what can be checked before a run. A
// value given as an expression is checked once it resolves.
func validateVectorStorePinecone(n workflow.Node) error {
	if strings.TrimSpace(n.Credentials[PineconeCredentialType]) == "" {
		return fmt.Errorf("a %s credential holding the Pinecone API key is required", PineconeCredentialType)
	}
	config := pineconeConfigFrom(n.Parameters, true)
	return config.err
}

// pineconeConfig is one node's settings, read and checked.
type pineconeConfig struct {
	index, namespace          string
	clearNamespace            bool
	filter                    map[string]any
	query                     string
	topK                      int
	includeMetadata           bool
	embeddingBatch            int
	toolName, toolDescription string
	err                       error
}

// pineconeConfigFrom reads the node's parameters. With lenient set, as at
// save time, a value that is still an expression is skipped rather than
// read; at run time every value has resolved and is checked.
func pineconeConfigFrom(parameters map[string]any, lenient bool) pineconeConfig {
	config := pineconeConfig{topK: DefaultVectorTopK, includeMetadata: true, embeddingBatch: DefaultPineconeEmbeddingBatch}
	pending := func(key string) bool { return lenient && expression.IsExpression(parameters[key]) }
	fail := func(format string, args ...any) pineconeConfig {
		config.err = fmt.Errorf(format, args...)
		return config
	}

	if !pending("pineconeIndex") {
		config.index = strings.TrimSpace(textValue(parameters["pineconeIndex"], ""))
		if config.index == "" {
			return fail("pineconeIndex is required: name the Pinecone index")
		}
		if !pineconeIndexName.MatchString(config.index) {
			return fail("pineconeIndex %q is not a Pinecone index name: lowercase letters, digits and hyphens, at most 45 characters", config.index)
		}
	}
	namespacePending := pending("pineconeNamespace")
	if !namespacePending {
		config.namespace = strings.TrimSpace(textValue(parameters["pineconeNamespace"], ""))
	}
	if !pending("clearNamespace") {
		switch raw := parameters["clearNamespace"].(type) {
		case nil:
		case bool:
			config.clearNamespace = raw
		default:
			return fail("clearNamespace must be true or false")
		}
	}
	if config.clearNamespace && !namespacePending && config.namespace == "" && vectorStoreModeOf(parameters) == VectorModeInsert {
		return fail("clearNamespace deletes every record in a namespace and needs one: name the namespace, or turn clearNamespace off")
	}
	if !pending("metadataFilter") {
		filter, err := vectorObject(parameters["metadataFilter"])
		if err != nil {
			return fail("metadataFilter must be a JSON object: %v", err)
		}
		if len(filter) > 0 {
			config.filter = filter
		}
	}
	if !pending("query") {
		config.query = strings.TrimSpace(textValue(parameters["query"], ""))
	}
	if raw, present := parameters["topK"]; present && raw != nil && !pending("topK") {
		topK, err := vectorToolTopK(raw)
		if err != nil {
			return fail("%v", err)
		}
		config.topK = topK
	}
	if !pending("includeDocumentMetadata") {
		switch raw := parameters["includeDocumentMetadata"].(type) {
		case nil:
		case bool:
			config.includeMetadata = raw
		default:
			return fail("includeDocumentMetadata must be true or false")
		}
	}
	if raw, present := parameters["embeddingBatchSize"]; present && raw != nil && !pending("embeddingBatchSize") {
		size := numberValue(raw)
		if size != math.Trunc(size) || size < 1 || size > MaxPineconeEmbeddingBatch {
			return fail("embeddingBatchSize must be a whole number from 1 to %d, got %v", MaxPineconeEmbeddingBatch, raw)
		}
		config.embeddingBatch = int(size)
	}
	config.toolName = strings.TrimSpace(textValue(parameters["toolName"], ""))
	config.toolDescription = strings.TrimSpace(textValue(parameters["toolDescription"], ""))
	return config
}
