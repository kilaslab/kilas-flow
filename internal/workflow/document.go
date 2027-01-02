package workflow

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"unicode/utf8"
)

// CurrentSchemaVersion is the only canonical workflow document shape supported
// by this release. It is deliberately separate from a persisted workflow
// revision, which changes on every save.
const CurrentSchemaVersion = 1

// ConnectionKind identifies the data contract carried by a graph edge.
type ConnectionKind string

// The thirteen channels n8n models, spelled exactly as n8n spells them.
//
// These strings appear verbatim in imported workflow JSON, so the casing is
// load-bearing: it is lowerCamel after the `ai_` prefix — `ai_languageModel`,
// never `ai_language_model` — and a normalising transform anywhere in the
// import path silently drops every edge on that channel.
const (
	ConnectionMain          ConnectionKind = "main"
	ConnectionAgent         ConnectionKind = "ai_agent"
	ConnectionChain         ConnectionKind = "ai_chain"
	ConnectionDocument      ConnectionKind = "ai_document"
	ConnectionEmbedding     ConnectionKind = "ai_embedding"
	ConnectionLanguageModel ConnectionKind = "ai_languageModel"
	ConnectionMemory        ConnectionKind = "ai_memory"
	ConnectionOutputParser  ConnectionKind = "ai_outputParser"
	ConnectionRetriever     ConnectionKind = "ai_retriever"
	ConnectionReranker      ConnectionKind = "ai_reranker"
	ConnectionTextSplitter  ConnectionKind = "ai_textSplitter"
	ConnectionTool          ConnectionKind = "ai_tool"
	ConnectionVectorStore   ConnectionKind = "ai_vectorStore"
	// ConnectionSkill is KilasFlow's own: n8n has no node that takes a skill.
	ConnectionSkill ConnectionKind = "ai_skill"
)

// ConnectionKinds is every channel, in a stable order.
func ConnectionKinds() []ConnectionKind {
	return []ConnectionKind{
		ConnectionMain,
		ConnectionAgent, ConnectionChain, ConnectionDocument, ConnectionEmbedding,
		ConnectionLanguageModel, ConnectionMemory, ConnectionOutputParser,
		ConnectionRetriever, ConnectionReranker, ConnectionTextSplitter,
		ConnectionTool, ConnectionVectorStore, ConnectionSkill,
	}
}

// Document is KilasFlow's canonical, persisted workflow definition. Imported
// workflow formats must be converted to this shape before compilation.
type Document struct {
	SchemaVersion int            `json:"schemaVersion"`
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	Nodes         []Node         `json:"nodes"`
	Connections   []Connection   `json:"connections"`
	Settings      map[string]any `json:"settings"`
	// Tags are short labels that group workflows in the dashboard, the CLI and
	// the API, and that an n8n import and export carry. They are optional and
	// ordered, and each revision has its own, like its name; the repository
	// keeps a per-tenant index of the latest revision's tags so a listing never
	// has to load documents. See ValidateDraft for what a tag may be.
	Tags []string `json:"tags,omitempty"`
	// PinData is node output the author pinned, keyed by node name exactly as
	// n8n keys it: the editor's P writes and removes entries, an n8n import
	// carries them, and a manual run feeds a pinned node's items as its
	// output instead of executing the node. Every other run ignores them
	// (CompileUnpinned). Optional, so every already-persisted document
	// decodes unchanged.
	PinData map[string][]Item `json:"pinData,omitempty"`
	// Staging is set on the revisions staging runs, and on no others: what the
	// run may reach. The store writes it, and refuses a draft that carries one.
	Staging *StagingScope `json:"staging,omitempty"`
}

// Node is a user-configured instance of a registered node definition.
type Node struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Type        string            `json:"type"`
	TypeVersion TypeVersion       `json:"typeVersion"`
	Position    Position          `json:"position"`
	Parameters  map[string]any    `json:"parameters,omitempty"`
	Credentials map[string]string `json:"credentials,omitempty"`
	Settings    map[string]any    `json:"settings,omitempty"`
	// Disabled marks a node the author switched off. It is never executed: it
	// passes its first item input through, which is what n8n does, and a
	// disabled trigger is never registered or started.
	Disabled bool `json:"disabled,omitempty"`
}

// Position is the canvas location owned by the canonical document.
type Position struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// Endpoint names one node port.
type Endpoint struct {
	NodeID string `json:"nodeId"`
	Port   string `json:"port"`
}

// Connection is a directed edge from one node output to one node input.
type Connection struct {
	ID     string         `json:"id"`
	Kind   ConnectionKind `json:"kind"`
	Source Endpoint       `json:"source"`
	Target Endpoint       `json:"target"`
}

// BinaryRef is what an item carries in place of a payload.
//
// The bytes live in `internal/binary`, keyed by tenant, execution and this ID.
// Only this metadata enters a workflow document, an execution record, an API
// response body or a log line — which is why the fields here are deliberately
// the ones a person needs to recognise an attachment (name, type, size) and
// nothing that could carry content.
type BinaryRef struct {
	ID        string `json:"id"`
	FileName  string `json:"fileName,omitempty"`
	MediaType string `json:"mediaType,omitempty"`
	Size      int64  `json:"size,omitempty"`
}

// PairedItem names the input item an output item descends from.
//
// n8n expresses this as `{item, input?}` pointing at an incoming item index.
// KilasFlow needs slightly more because its ports are named rather than
// positional, and because a node can run several times in one execution — so
// the origin is a node, a port, a run and an item.
//
// It is a single origin rather than n8n's list of candidates. One origin plus an
// explicit "lineage lost" marker is easier to reason about and is enough for
// every expression in the import corpus; a list would make every consumer
// handle an ambiguity that only aggregating nodes can produce.
type PairedItem struct {
	SourceNodeID string `json:"sourceNodeId"`
	SourcePort   string `json:"sourcePort,omitempty"`
	// RunIndex identifies which run of the source node this came from. A node
	// inside a loop or a fan-out produces several distinct runs.
	RunIndex int `json:"runIndex"`
	// ItemIndex is the position of the originating item in that run's port.
	ItemIndex int `json:"itemIndex"`
	// Lost marks an item whose lineage genuinely cannot be established — after
	// a merge of unrelated streams, or a node that changed the item count.
	// Recording that explicitly is what lets a lookup fail with a reason
	// instead of quietly returning the first item, which is correct only when
	// every node processed exactly one item and silently wrong otherwise.
	Lost bool `json:"lost,omitempty"`
	// Shared, on the first item of an output, says that the others there that name
	// no item in From were made from the same: the rows that one item got.
	Shared bool `json:"shared,omitempty"`
	// Parent is set on an item a fan-out made — one of several items a node
	// produced from a single origin, as Split Out does. The item is then its
	// own origin (this node, port, run and position), so a reorder or a
	// filter further down still tells it apart from its siblings, and Parent
	// is the origin it was made from, so a read of a node before the fan-out
	// still finds the item it descends from. A fan-out after another nests
	// one level deeper, up to a fixed depth. A PairedItem is never changed
	// once written, so copies of an item share its Parent.
	Parent *PairedItem `json:"parent,omitempty"`
	// From is the hop the item took, as n8n records it: the items, one hop
	// up, that this item is or was made from, each named by where it sits in
	// a node's recorded output. On an item a node was handed it is the item
	// of the delivering node's run it is a copy of, which the runner writes
	// when it delivers. On an item in a node's output it is that of the input
	// item it was made from, carried along with the rest of the PairedItem —
	// by the executor that handed the item on (IF, Filter, Merge, a loop) or
	// by the runner where it pairs one item in with one out. Two entries are
	// an item combined from two (Merge by position or by fields).
	//
	// The origin above is flat and can be shared by several items, runs and
	// ports; From is exact, and `$('X').item` walks it back through each
	// node's recorded runs to X. Nil means not recorded: an item written
	// before From existed, or one with no single item it was made from (a
	// node that changed the item count). A recorded hop is a non-nil list
	// even when it names run 0, item 0, so the two never read alike.
	From []ItemRef `json:"from,omitempty"`
	// Between names the nodes that lie between this item and From, where it was
	// made of so many items that From names what those came from instead. Several
	// items of each of them went into this one. Few items have it, so it is a pointer:
	// a run keeps tens of thousands of these.
	Between *[]string `json:"between,omitempty"`
}

// ItemRef names one item of one run of a node's recorded output: the node,
// the output (by name and by position), the run, and the item's position on
// that output. It is an address, not a copy, so a lineage walk reads the item
// itself from the run it names.
type ItemRef struct {
	NodeID string `json:"nodeId"`
	Port   string `json:"port"`
	Output int    `json:"output"`
	Run    int    `json:"run"`
	Index  int    `json:"index"`
}

// Item is the unit a node receives and emits.
type Item struct {
	JSON map[string]any `json:"json"`
	// Binary is the item's files. Items share the map, such as the rows of one
	// file and every copy of them, so nobody writes into it: WithFile adds.
	Binary map[string]BinaryRef `json:"binary,omitempty"`
	// Paired is where this item came from. Optional, and omitted when absent,
	// so every already-persisted item decodes unchanged.
	Paired *PairedItem `json:"pairedItem,omitempty"`
}

// WithFile is files with one more, or another under its name, in a new map.
func WithFile(files map[string]BinaryRef, property string, reference BinaryRef) map[string]BinaryRef {
	more := make(map[string]BinaryRef, len(files)+1)
	maps.Copy(more, files)
	more[property] = reference
	return more
}

// NodeInput contains incoming items grouped by the destination port.
type NodeInput map[string][]Item

// NodeOutput contains one item stream for every declared output port. The
// compiled IR resolves the stable output-port order.
type NodeOutput [][]Item

// DecodeDocument decodes one canonical JSON document with strict structural
// fields. Dynamic parameter and settings maps remain deliberately open for the
// server-defined node registry to validate later.
func DecodeDocument(reader io.Reader) (Document, error) {
	contents, err := io.ReadAll(reader)
	if err != nil {
		return Document{}, fmt.Errorf("read workflow document: %w", err)
	}

	decoder := json.NewDecoder(bytes.NewReader(contents))
	decoder.DisallowUnknownFields()

	var document Document
	if err := decoder.Decode(&document); err != nil {
		return Document{}, fmt.Errorf("decode workflow document: %w", err)
	}
	if err := ensureDocumentEOF(decoder); err != nil {
		return Document{}, err
	}
	if err := validateJSONSchemaShape(contents); err != nil {
		return Document{}, err
	}
	if err := ValidateDraft(document); err != nil {
		return Document{}, err
	}
	return document, nil
}

// validateJSONSchemaShape enforces the required object/array fields whose
// absence cannot be represented by a zero-valued Go struct. Field names remain
// strict through Decoder.DisallowUnknownFields above; parameter and setting
// values intentionally stay open for the node registry.
func validateJSONSchemaShape(contents []byte) error {
	object, err := rawObject(contents, "workflow document")
	if err != nil {
		return err
	}
	if err := requireFields(object, "workflow document", "schemaVersion", "id", "name", "nodes", "connections", "settings"); err != nil {
		return err
	}

	nodes, err := rawArray(object["nodes"], "workflow document nodes")
	if err != nil {
		return err
	}
	if _, err := rawArray(object["connections"], "workflow document connections"); err != nil {
		return err
	}
	if _, err := rawObject(object["settings"], "workflow document settings"); err != nil {
		return err
	}

	for index, rawNode := range nodes {
		node, err := rawObject(rawNode, fmt.Sprintf("workflow node %d", index))
		if err != nil {
			return err
		}
		if err := requireFields(node, fmt.Sprintf("workflow node %d", index), "id", "name", "type", "typeVersion", "position"); err != nil {
			return err
		}
		position, err := rawObject(node["position"], fmt.Sprintf("workflow node %d position", index))
		if err != nil {
			return err
		}
		if err := requireFields(position, fmt.Sprintf("workflow node %d position", index), "x", "y"); err != nil {
			return err
		}
		for _, field := range []string{"parameters", "credentials", "settings"} {
			if raw, exists := node[field]; exists {
				if _, err := rawObject(raw, fmt.Sprintf("workflow node %d %s", index, field)); err != nil {
					return err
				}
			}
		}
	}

	connections, _ := rawArray(object["connections"], "workflow document connections")
	for index, rawConnection := range connections {
		connection, err := rawObject(rawConnection, fmt.Sprintf("workflow connection %d", index))
		if err != nil {
			return err
		}
		if err := requireFields(connection, fmt.Sprintf("workflow connection %d", index), "id", "kind", "source", "target"); err != nil {
			return err
		}
		for _, endpointField := range []string{"source", "target"} {
			endpoint, err := rawObject(connection[endpointField], fmt.Sprintf("workflow connection %d %s", index, endpointField))
			if err != nil {
				return err
			}
			if err := requireFields(endpoint, fmt.Sprintf("workflow connection %d %s", index, endpointField), "nodeId", "port"); err != nil {
				return err
			}
		}
	}
	return nil
}

func rawObject(raw []byte, name string) (map[string]json.RawMessage, error) {
	if trimmed := bytes.TrimSpace(raw); len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, fmt.Errorf("workflow schema requires %s to be an object", name)
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		return nil, fmt.Errorf("decode workflow schema %s: %w", name, err)
	}
	return object, nil
}

func rawArray(raw []byte, name string) ([]json.RawMessage, error) {
	if trimmed := bytes.TrimSpace(raw); len(trimmed) == 0 || trimmed[0] != '[' {
		return nil, fmt.Errorf("workflow schema requires %s to be an array", name)
	}
	var array []json.RawMessage
	if err := json.Unmarshal(raw, &array); err != nil {
		return nil, fmt.Errorf("decode workflow schema %s: %w", name, err)
	}
	return array, nil
}

func requireFields(object map[string]json.RawMessage, name string, fields ...string) error {
	for _, field := range fields {
		raw, found := object[field]
		if !found || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return fmt.Errorf("workflow schema requires field %q in %s", field, name)
		}
	}
	return nil
}

func ensureDocumentEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return fmt.Errorf("decode workflow document: multiple JSON values")
		}
		return fmt.Errorf("decode workflow document: %w", err)
	}
	return nil
}

// ValidateDraft checks only document-level structure. It intentionally does
// not require a complete graph or registered node configuration, so editors can
// save a work-in-progress draft.
func ValidateDraft(document Document) error {
	if document.SchemaVersion != CurrentSchemaVersion {
		return fmt.Errorf("workflow schemaVersion %d is unsupported", document.SchemaVersion)
	}
	if document.ID == "" {
		return fmt.Errorf("workflow id is required")
	}
	if document.Name == "" {
		return fmt.Errorf("workflow name is required")
	}
	if utf8.RuneCountInString(document.Name) > 255 {
		return fmt.Errorf("workflow name must not exceed 255 characters")
	}
	if document.Nodes == nil || document.Connections == nil || document.Settings == nil {
		return fmt.Errorf("workflow nodes, connections, and settings are required")
	}
	if err := validateTags(document.Tags); err != nil {
		return err
	}

	nodeIDs := make(map[string]struct{}, len(document.Nodes))
	for _, node := range document.Nodes {
		if node.ID == "" {
			return fmt.Errorf("workflow node id is required")
		}
		if node.Name == "" {
			return fmt.Errorf("workflow node %q name is required", node.ID)
		}
		if _, exists := nodeIDs[node.ID]; exists {
			return fmt.Errorf("workflow node id %q is duplicated", node.ID)
		}
		nodeIDs[node.ID] = struct{}{}
		if node.Type == "" {
			return fmt.Errorf("workflow node %q type is required", node.ID)
		}
		// An unset typeVersion is a valid draft: it means "whichever version of
		// this node type the registry says is current", and the compiler
		// resolves it. A negative or malformed one never reaches here, because
		// TypeVersion refuses to decode from one.
		for credentialName, credentialID := range node.Credentials {
			if credentialID == "" {
				return fmt.Errorf("workflow node %q credential %q reference is required", node.ID, credentialName)
			}
		}
	}

	connectionIDs := make(map[string]struct{}, len(document.Connections))
	for _, connection := range document.Connections {
		if connection.ID == "" {
			return fmt.Errorf("workflow connection id is required")
		}
		if _, exists := connectionIDs[connection.ID]; exists {
			return fmt.Errorf("workflow connection id %q is duplicated", connection.ID)
		}
		connectionIDs[connection.ID] = struct{}{}
		if !knownConnectionKind(connection.Kind) {
			return fmt.Errorf("workflow connection %q kind is invalid", connection.ID)
		}
		if connection.Source.NodeID == "" || connection.Source.Port == "" || connection.Target.NodeID == "" || connection.Target.Port == "" {
			return fmt.Errorf("workflow connection %q source and target endpoints are required", connection.ID)
		}
	}

	return nil
}

// ValidateDraftWithServerID applies draft validation before a create handler
// assigns its server-owned workflow identity.
func ValidateDraftWithServerID(document Document) error {
	document.ID = "workflow-server-assigned"
	return ValidateDraft(document)
}

// KnownConnectionKind reports whether KilasFlow models this channel.
//
// It is exported because the n8n adapter needs the same closed set: n8n's
// connection-kind strings are exactly these values, so importing an edge is an
// identity check against this list rather than a translation table that could
// drift from it.
//
// This is the single authority. The same check used to exist twice with
// identical bodies — here and in the node registry — and widening one without
// the other produces the worst possible failure: a document that validates
// against a definition that cannot register, or the reverse, with no error
// naming the mismatch.
func KnownConnectionKind(kind ConnectionKind) bool {
	for _, known := range ConnectionKinds() {
		if kind == known {
			return true
		}
	}
	return false
}

func knownConnectionKind(kind ConnectionKind) bool { return KnownConnectionKind(kind) }
