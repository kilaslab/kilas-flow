package n8n

import (
	"maps"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// n8n's Default Data Loader reads the whole item, or in `expressionData` mode
// the text `jsonData` gives for it, and adds the rows under
// `options.metadata.metadataValues` to each document's metadata. The native
// node keeps those two as `text` and `metadata`; every other parameter crosses
// under its own name.
const (
	loaderJSONMode       = "jsonMode"
	loaderJSONData       = "jsonData"
	loaderExpressionData = "expressionData"
	loaderDataType       = "dataType"
	loaderMetadataValues = "metadataValues"
)

func documentLoaderToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, issues := packToKilas(node)
	text := parameters[loaderJSONData]
	given, isText := text.(string)
	// A loader of files shows neither field, and reads neither.
	readsJSON := defaultString(stringParameter(node.Parameters, loaderDataType), "json") == "json"
	if readsJSON && parameters[loaderJSONMode] == loaderExpressionData && text != nil && (!isText || strings.TrimSpace(given) != "") {
		parameters["text"] = text
		delete(parameters, loaderJSONMode)
		delete(parameters, loaderJSONData)
	}

	options, _ := parameters["options"].(map[string]any)
	metadata, _ := options["metadata"].(map[string]any)
	rows, _ := metadata[loaderMetadataValues].([]any)
	if len(rows) == 0 {
		return parameters, issues
	}
	parameters["metadata"] = map[string]any{"values": deepFromN8NValue(rows)}
	options = maps.Clone(options)
	delete(options, "metadata")
	parameters["options"] = options
	return parameters, issues
}

func documentLoaderToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters, lossy := packToN8N(node)
	text := parameters["text"]
	given, isText := text.(string)
	if _, present := parameters["text"]; present {
		delete(parameters, "text")
		if text != nil && (!isText || strings.TrimSpace(given) != "") {
			parameters[loaderJSONMode], parameters[loaderJSONData] = loaderExpressionData, text
			if parameters[loaderDataType] != nil {
				parameters[loaderDataType] = "json"
			}
		}
	}

	if expression.IsExpression(node.Parameters["metadata"]) {
		lossy = append(lossy, Lossy{
			Severity: SeverityLossy, Field: "metadata",
			Reason: "one expression gives this loader's whole Metadata list. n8n takes the list row by row, so it is not in the export; add the rows in n8n.",
		})
	}
	metadata, _ := node.Parameters["metadata"].(map[string]any)
	rows, _ := metadata["values"].([]any)
	delete(parameters, "metadata")
	if len(rows) == 0 {
		return parameters, lossy
	}
	options, _ := node.Parameters["options"].(map[string]any)
	options = maps.Clone(options)
	if options == nil {
		options = map[string]any{}
	}
	options["metadata"] = map[string]any{loaderMetadataValues: deepToN8NValue(rows)}
	parameters["options"] = options
	return parameters, lossy
}
