package n8n

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// VectorStorePineconeNodeType is the Pinecone store's canonical type,
// mirrored from nodes.VectorStorePineconeNodeType like every other type here;
// TestMirroredNodeTypesMatchTheNodePack keeps the two in step.
const VectorStorePineconeNodeType = "kilasflow.vectorStorePinecone"

// pineconeCarried are the n8n Pinecone store parameters that have a
// parameter of the same meaning here, by the name they take. toolName is
// handled on its own: it exists only up to version 1.2.
var pineconeCarried = map[string]string{
	"prompt": "query", "topK": "topK", "includeDocumentMetadata": "includeDocumentMetadata",
	"toolDescription": "toolDescription",
}

// pineconePublishedVersions are the typeVersions n8n's Pinecone store
// publishes; every vector store built by n8n's shared factory has the same
// four.
var pineconePublishedVersions = []float64{1, 1.1, 1.2, 1.3}

// pineconeExportVersion is the version written on export: the newest.
const pineconeExportVersion = 1.3

// pineconeToolNameUpTo is the last version whose retrieve-as-tool mode names
// its tool with a toolName parameter. From 1.3 the parameter is gone and the
// tool is called by the node's own name.
const pineconeToolNameUpTo = 1.2

// pineconeWrittenVersion is the version the exporter writes this node at,
// worked out as pinnedVersion does: a node imported at a version n8n
// publishes, other than the one this server registers, keeps it; anything
// else goes out at the newest. vectorStorePineconeToN8N needs it to know
// whether toolName is still a parameter there.
func pineconeWrittenVersion(node workflow.Node) float64 {
	if node.TypeVersion.IsZero() || node.TypeVersion == workflow.V(1) {
		return pineconeExportVersion
	}
	for _, published := range pineconePublishedVersions {
		if published == node.TypeVersion.Float() {
			return published
		}
	}
	return pineconeExportVersion
}

// pineconeCarriedOptions are the options lifted out of n8n's `options`
// collection onto a parameter of their own.
var pineconeCarriedOptions = map[string]string{
	"pineconeNamespace": "pineconeNamespace", "clearNamespace": "clearNamespace",
	"embeddingBatchSize": "embeddingBatchSize",
}

// refusePineconeUpdateMode keeps a store in n8n's update mode from importing
// as one that would do something else: the store here has no operation that
// replaces one document by id.
func refusePineconeUpdateMode(node Node) string {
	if strings.TrimSpace(stringParameter(node.Parameters, "mode")) != "update" {
		return ""
	}
	return "this Pinecone store is in update mode, which KilasFlow's Pinecone store does not implement; " +
		"it was imported as an unsupported placeholder so the workflow does not run a different operation than the one it was written for"
}

// vectorStorePineconeToKilas maps n8n's Pinecone Vector Store.
//
// n8n omits a parameter left at its default, so the defaults that differ are
// written out: no mode is n8n's retrieve, where the node here reads an absent
// mode as insert. load is Get Many and its prompt is the query. The index is
// a resource locator in n8n and a plain name (or expression) here. Of the
// options, the namespace, clearNamespace and the embedding batch size become
// parameters, and the metadata filter becomes one Pinecone filter object.
// n8n reads the filter rows (`options.metadata`) when there is at least one,
// and `options.searchFilterJson` only when there is none, so a JSON filter
// set beside rows did nothing there and is reported as dropped here.
// Everything else is named, never dropped quietly.
//
// The tool name of retrieve-as-tool is the toolName parameter up to version
// 1.2 and the node's own name from 1.3, where n8n no longer reads the
// parameter. A node at 1.3 is imported with no toolName, which the node here
// reads as its own name, as n8n does.
func vectorStorePineconeToKilas(node Node) (map[string]any, []Unsupported) {
	parameters := map[string]any{}
	var issues []Unsupported
	mode := strings.TrimSpace(stringParameter(node.Parameters, "mode"))
	switch mode {
	case "":
		parameters["mode"] = nodes.VectorModeRetrieve
	case "load":
		parameters["mode"] = nodes.VectorModeGetMany
	default:
		parameters["mode"] = mode
	}

	index := strings.TrimSpace(locatorName(node.Parameters["pineconeIndex"]))
	if index == "" {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "pineconeIndex",
			Reason: "the store names no Pinecone index; choose one before running",
		})
	} else {
		parameters["pineconeIndex"] = fromN8NValue(index)
	}

	for _, name := range sortedKeys(node.Parameters) {
		value := node.Parameters[name]
		if target, carried := pineconeCarried[name]; carried {
			parameters[target] = fromN8NValue(value)
			continue
		}
		switch {
		case name == "toolName" && node.TypeVersion <= pineconeToolNameUpTo:
			parameters["toolName"] = fromN8NValue(value)
		case name == "toolName":
			// Left behind by an upgrade from 1.2; n8n does not read it at 1.3.
		case name == "mode" || name == "pineconeIndex" || name == "options":
		case name == "useReranker" && value == false:
		case name == "useReranker":
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: name,
				Reason: "the store reranked its matches with a connected reranker, which KilasFlow's Pinecone store does not support; " +
					"matches come back in Pinecone's own order",
			})
		case isEmptyCollection(value):
		default:
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: name,
				Reason: fmt.Sprintf("the %q setting has no counterpart on KilasFlow's Pinecone store and was not carried", name),
			})
		}
	}

	options, _ := node.Parameters["options"].(map[string]any)
	filter := map[string]any{}
	filtered := false
	metadataCollection, _ := options["metadata"].(map[string]any)
	metadataRows, _ := metadataCollection["metadataValues"].([]any)
	rowsWin := len(metadataRows) > 0
	for _, name := range sortedKeys(options) {
		value := options[name]
		if target, carried := pineconeCarriedOptions[name]; carried {
			parameters[target] = fromN8NValue(value)
			continue
		}
		switch name {
		case "metadata":
			collection, _ := value.(map[string]any)
			rows, _ := collection["metadataValues"].([]any)
			for _, raw := range rows {
				row, _ := raw.(map[string]any)
				key := strings.TrimSpace(textOf(row["name"]))
				if key == "" {
					continue
				}
				if expressionText(row["name"]) || expressionText(row["value"]) {
					issues = append(issues, Unsupported{
						Severity: SeverityBlocking, Field: "options.metadata",
						Reason: fmt.Sprintf("the metadata filter on %q is written as an expression, which this store's filter, a fixed JSON object, cannot carry; "+
							"write the filter out in the node's Metadata filter, or remove it", key),
					})
					continue
				}
				filter[key] = row["value"]
				filtered = true
			}
		case "searchFilterJson":
			if value == nil || value == "" {
				continue
			}
			if rowsWin {
				issues = append(issues, Unsupported{
					Severity: SeverityDropped, Field: "options.searchFilterJson",
					Reason: "the store has metadata filter rows as well as a JSON search filter; n8n filters by the rows and ignores the JSON filter, " +
						"so only the rows were carried. Move any condition the JSON filter held into the node's Metadata filter",
				})
				continue
			}
			if expressionText(value) {
				parameters["metadataFilter"] = fromN8NValue(value)
				continue
			}
			decoded, ok := jsonObjectOf(value)
			if !ok {
				issues = append(issues, Unsupported{
					Severity: SeverityBlocking, Field: "options.searchFilterJson",
					Reason: "the search filter is not a JSON object, which a Pinecone filter must be; fix it before running",
				})
				continue
			}
			for key, condition := range decoded {
				filter[key] = condition
			}
			filtered = len(filter) > 0
		default:
			if isEmptyCollection(value) || value == "" {
				continue
			}
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "options." + name,
				Reason: fmt.Sprintf("the %q option has no counterpart on KilasFlow's Pinecone store and was not carried", name),
			})
		}
	}
	if filtered {
		parameters["metadataFilter"] = filter
	}

	// n8n clears a namespace only when one is named; with none it skips the
	// clear without a word. The node here refuses that combination rather
	// than guess, so the setting that did nothing is not carried.
	if clear, _ := parameters["clearNamespace"].(bool); clear {
		namespace, plain := parameters["pineconeNamespace"].(string)
		if parameters["pineconeNamespace"] == nil || (plain && strings.TrimSpace(namespace) == "") {
			delete(parameters, "clearNamespace")
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "options.clearNamespace",
				Reason: "clearNamespace was on with no namespace named, which n8n ignores; it was not carried, so nothing is cleared, as in n8n",
			})
		}
	}

	// The limit is read as the node validates it. A value out of range is
	// reported and replaced, never clamped into a number nobody chose.
	if raw, present := parameters["topK"]; present {
		topK, ok := raw.(float64)
		if _, expression := raw.(map[string]any); !expression && (!ok || topK != math.Trunc(topK) || topK < 1 || topK > nodes.MaxVectorTopK) {
			parameters["topK"] = float64(nodes.MaxVectorTopK)
			if !ok || topK < 1 || topK != math.Trunc(topK) {
				parameters["topK"] = float64(nodes.DefaultVectorTopK)
			}
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: "topK",
				Reason: fmt.Sprintf("the limit %v is not a whole number from 1 to %d, which this store returns at most; it returns %v matches until you set one",
					raw, nodes.MaxVectorTopK, parameters["topK"]),
			})
		}
	}
	return parameters, issues
}

// expressionText reports an n8n expression string.
func expressionText(value any) bool {
	text, ok := value.(string)
	return ok && strings.HasPrefix(text, "=")
}

// jsonObjectOf reads a JSON object given decoded or as text.
func jsonObjectOf(value any) (map[string]any, bool) {
	switch typed := value.(type) {
	case map[string]any:
		return typed, true
	case string:
		var decoded map[string]any
		if json.Unmarshal([]byte(strings.TrimSpace(typed)), &decoded) != nil || decoded == nil {
			return nil, false
		}
		return decoded, true
	}
	return nil, false
}

// vectorStorePineconeToN8N writes the store back in n8n's shape, at the
// version pineconeWrittenVersion gives (1.3 unless it came from n8n at 1.1
// or 1.2): Get Many is load with its query as the prompt, the index a
// resource locator by id, and the namespace, clearNamespace and the batch
// size back under `options`. In retrieve-as-tool the tool's name is the
// toolName parameter up to 1.2, written from the node's name when none is
// set, as n8n requires one; at 1.3 n8n calls the tool by the node's name, so
// a different toolName is named as not carried. A filter goes back as n8n's rows of name and value, which
// say "this key equals this value"; a filter that says more (an operator, a
// list, an expression) has no such rows and is named as not written.
func vectorStorePineconeToN8N(node workflow.Node) (map[string]any, []Lossy) {
	var issues []Lossy
	parameters := map[string]any{}
	mode := strings.ToLower(strings.TrimSpace(stringParameter(node.Parameters, "mode")))
	switch mode {
	case "":
		mode = nodes.VectorModeInsert
	case strings.ToLower(nodes.VectorModeGetMany), "get_many", "search":
		mode = "load"
	}
	parameters["mode"] = mode
	parameters["pineconeIndex"] = map[string]any{
		"__rl": true, "mode": "id", "value": toN8NValue(node.Parameters["pineconeIndex"]),
	}
	for n8nKey, kilasKey := range pineconeCarried {
		if value, present := node.Parameters[kilasKey]; present && value != nil && value != "" {
			parameters[n8nKey] = toN8NValue(value)
		}
	}
	if mode == nodes.VectorModeRetrieveAsTool {
		if pineconeWrittenVersion(node) <= pineconeToolNameUpTo {
			name := node.Parameters["toolName"]
			if name == nil || name == "" {
				name = nodes.NormalizeToolName(node.Name)
			}
			parameters["toolName"] = toN8NValue(name)
		} else {
			issues = append(issues, toolNameLossy(node)...)
		}
	}
	options := map[string]any{}
	for n8nKey, kilasKey := range pineconeCarriedOptions {
		if value, present := node.Parameters[kilasKey]; present && value != nil && value != "" && value != false {
			options[n8nKey] = toN8NValue(value)
		}
	}
	if raw := node.Parameters["metadataFilter"]; raw != nil && raw != "" {
		rows, ok := pineconeFilterRows(raw)
		switch {
		case mode == nodes.VectorModeInsert:
			issues = append(issues, Lossy{
				Severity: SeverityDropped, Field: "metadataFilter",
				Reason: "n8n's insert mode has no metadata filter; it was not written",
			})
		case !ok:
			issues = append(issues, Lossy{
				Severity: SeverityDropped, Field: "metadataFilter",
				Reason: "the filter uses operators, lists or an expression, which n8n's metadata filter rows (a key equal to a value) cannot say; " +
					"it was not written, so the store matches whatever the metadata until you add the filter in n8n",
			})
		case len(rows) > 0:
			options["metadata"] = map[string]any{"metadataValues": rows}
		}
	}
	if len(options) > 0 {
		parameters["options"] = options
	}
	return parameters, issues
}

// pineconeFilterRows writes a filter of plain key-equals-value conditions as
// n8n's rows, sorted by key; anything else reports false.
func pineconeFilterRows(raw any) ([]any, bool) {
	var filter map[string]any
	switch typed := raw.(type) {
	case map[string]any:
		if isExpressionMarker(typed) {
			return nil, false
		}
		filter = typed
	case string:
		decoded, ok := jsonObjectOf(typed)
		if !ok {
			return nil, false
		}
		filter = decoded
	default:
		return nil, false
	}
	rows := make([]any, 0, len(filter))
	for _, key := range sortedKeys(filter) {
		if strings.HasPrefix(key, "$") {
			return nil, false
		}
		switch value := filter[key].(type) {
		case string, float64, bool:
			rows = append(rows, map[string]any{"name": key, "value": value})
		default:
			return nil, false
		}
	}
	return rows, true
}

// isExpressionMarker reports this server's expression marker object.
func isExpressionMarker(object map[string]any) bool {
	mode, _ := object["mode"].(string)
	_, hasValue := object["value"]
	return mode == "expression" && hasValue && len(object) == 2
}
