package n8n

import (
	"fmt"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// VectorStoreQdrantNodeType is the Qdrant store's canonical type, mirrored
// from nodes.VectorStoreQdrantNodeType like every other type here;
// TestMirroredNodeTypesMatchTheNodePack keeps the two in step.
const VectorStoreQdrantNodeType = "kilasflow.vectorStoreQdrant"

// n8nQdrantExportVersion is the version n8n's Qdrant store is written back
// at, the version the PGVector store is written at too.
const n8nQdrantExportVersion = 1.3

// qdrantCarriedKeys are the top-level parameters of n8n's Qdrant store that
// have a counterpart here, under the same name.
var qdrantCarriedKeys = map[string]bool{
	"prompt": true, "topK": true, "toolName": true, "toolDescription": true, "useReranker": true,
}

// qdrantOptionKeys are n8n's Qdrant options this store honours, under the
// same names.
var qdrantOptionKeys = map[string]bool{
	"contentPayloadKey": true, "metadataPayloadKey": true, "collectionConfig": true, "searchFilterJson": true,
}

// refuseQdrantUpdateMode keeps a store in n8n's update mode from importing as
// a store that would do something else: the Qdrant store here has no
// operation that replaces one document by id.
func refuseQdrantUpdateMode(node Node) string {
	if strings.TrimSpace(stringParameter(node.Parameters, "mode")) != "update" {
		return ""
	}
	return "this Qdrant vector store is in update mode, which KilasFlow's Qdrant store does not implement; " +
		"it was imported as an unsupported placeholder so the workflow does not run a different operation than the one it was written for"
}

// vectorStoreQdrantToKilas maps n8n's Qdrant store. The collection locator,
// the payload keys and the search filter carry over under n8n's own names;
// what has no counterpart is named, never dropped in silence.
//
// n8n omits a parameter left at its default, so a store with no mode is in
// n8n's default mode, retrieve, and is written that way: the node here reads
// an absent mode as a native insert.
func vectorStoreQdrantToKilas(node Node) (map[string]any, []Unsupported) {
	parameters := map[string]any{}
	switch mode := strings.TrimSpace(stringParameter(node.Parameters, "mode")); mode {
	case "":
		parameters["mode"] = nodes.VectorModeRetrieve
	case "load":
		parameters["mode"] = nodes.VectorModeGetMany
		parameters[nodes.VectorResultsKey] = nodes.VectorResultsDocuments
	default:
		parameters["mode"] = mode
	}

	var issues []Unsupported
	if collection, ok := qdrantCollectionToKilas(node.Parameters["qdrantCollection"]); ok {
		parameters["qdrantCollection"] = collection
	} else {
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "qdrantCollection",
			Reason: "the store names no Qdrant collection; set one before running it",
		})
	}

	for _, name := range sortedKeys(node.Parameters) {
		value := node.Parameters[name]
		switch {
		case name == "mode" || name == "qdrantCollection":
		case qdrantCarriedKeys[name]:
			parameters[name] = fromN8NValue(value)
		case name == "options":
			options, optionIssues := qdrantOptionsToKilas(value)
			if len(options) > 0 {
				parameters["options"] = options
			}
			issues = append(issues, optionIssues...)
		case name == "includeDocumentMetadata" && value == true:
			// n8n's default, and what this store always does.
		case isEmptyCollection(value):
		default:
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: name,
				Reason: fmt.Sprintf("the %q setting has no counterpart on this server's Qdrant store and was not carried", name),
			})
		}
	}
	return parameters, issues
}

// qdrantCollectionToKilas reads n8n's collection locator, or the plain string
// an older or hand-edited node may carry, into this server's locator. The
// value's expression dialect is converted; the mode is kept, so the locator
// exports back as n8n saved it.
func qdrantCollectionToKilas(value any) (map[string]any, bool) {
	switch typed := value.(type) {
	case map[string]any:
		locator, ok := property.ReadLocator(typed)
		if !ok {
			return nil, false
		}
		if text, isText := locator.Value.(string); locator.Value == nil || (isText && strings.TrimSpace(text) == "") {
			return nil, false
		}
		mode := locator.Mode
		if mode == "" {
			mode = "id"
		}
		return property.WriteLocator(property.Locator{
			Mode: mode, Value: fromN8NValue(locator.Value), CachedResultName: locator.CachedResultName,
		}), true
	case string:
		if strings.TrimSpace(typed) == "" {
			return nil, false
		}
		return property.WriteLocator(property.Locator{Mode: "id", Value: fromN8NValue(typed)}), true
	}
	return nil, false
}

func qdrantOptionsToKilas(value any) (map[string]any, []Unsupported) {
	raw, ok := value.(map[string]any)
	if !ok {
		return nil, nil
	}
	options := map[string]any{}
	var issues []Unsupported
	for _, key := range sortedKeys(raw) {
		if qdrantOptionKeys[key] {
			options[key] = fromN8NValue(raw[key])
			continue
		}
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: "options." + key,
			Reason: fmt.Sprintf("the Qdrant store does not honour the %q option; it runs without it", key),
		})
	}
	return options, issues
}

// vectorStoreQdrantToN8N is the inverse. Get Many is n8n's load, and an
// absent mode — a native insert, whose documents arrive with their vectors on
// main — goes out as n8n's insert with a note saying what to attach there.
func vectorStoreQdrantToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := map[string]any{}
	var issues []Lossy
	mode := strings.TrimSpace(stringParameter(node.Parameters, "mode"))
	switch strings.ToLower(mode) {
	case "":
		parameters["mode"] = nodes.VectorModeInsert
		issues = append(issues, Lossy{
			Severity: SeverityLossy, Field: "mode",
			Reason: "this store took its documents, with their vectors, on its main input; it goes out in n8n's insert mode, " +
				"which reads documents from a Default Data Loader and embeds them with an Embeddings sub-node, so attach both in n8n",
		})
	case strings.ToLower(nodes.VectorModeGetMany), "get_many", "search", "load":
		parameters["mode"] = "load"
	default:
		parameters["mode"] = mode
	}
	if locator, ok := property.ReadLocator(node.Parameters["qdrantCollection"]); ok {
		if locator.Mode == "" {
			locator.Mode = "id"
		}
		locator.Value = toN8NValue(locator.Value)
		parameters["qdrantCollection"] = property.WriteLocator(locator)
	}
	for name := range qdrantCarriedKeys {
		if value, present := node.Parameters[name]; present && value != nil && value != "" {
			parameters[name] = toN8NValue(value)
		}
	}
	if raw, ok := node.Parameters["options"].(map[string]any); ok && len(raw) > 0 {
		options := make(map[string]any, len(raw))
		for key, value := range raw {
			options[key] = toN8NValue(value)
		}
		parameters["options"] = options
	}
	return parameters, issues
}
