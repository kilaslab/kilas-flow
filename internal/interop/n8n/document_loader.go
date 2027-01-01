package n8n

import (
	"fmt"
	"maps"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// n8n's Default Data Loader reads the whole item, or in `expressionData` mode
// the text `jsonData` gives for it, and adds the rows under
// `options.metadata.metadataValues` to each document's metadata. The native
// node keeps those two as `text` and `metadata`; every other parameter crosses
// under its own name. The native node reads one field of the item when it has
// no text, so a loader of whole items is given the item as its text.
const (
	loaderJSONMode       = "jsonMode"
	loaderJSONData       = "jsonData"
	loaderExpressionData = "expressionData"
	loaderAllInputData   = "allInputData"
	loaderDataType       = "dataType"
	loaderFileKind       = "loader"
	loaderMetadataValues = "metadataValues"
	loaderPointers       = "pointers"
)

// loaderWholeItem is the Text of a loader that reads whole items. An export
// writes it as n8n's own mode for that, unless `jsonMode` says that the n8n
// node held it as an expression.
const loaderWholeItem = "{{ $json }}"

func documentLoaderToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, issues := packToKilas(node)
	text := parameters[loaderJSONData]
	given, isText := text.(string)
	// A loader of files shows neither field, and reads neither.
	readsJSON := defaultString(stringParameter(node.Parameters, loaderDataType), "json") == "json"
	if readsJSON && parameters[loaderJSONMode] == loaderExpressionData && text != nil && (!isText || strings.TrimSpace(given) != "") {
		parameters["text"] = text
		delete(parameters, loaderJSONData)
		if stringParameter(node.Parameters, loaderJSONData) != "="+loaderWholeItem {
			delete(parameters, loaderJSONMode)
		}
	}
	switch mode := stringParameter(node.Parameters, loaderJSONMode); {
	case stringParameter(node.Parameters, loaderDataType) == "binary":
		delete(parameters, loaderDataType)
		parameters[nodes.LoaderSourceKey] = nodes.LoaderReadsFiles
		kind := stringParameter(node.Parameters, loaderFileKind)
		if kind == "docxLoader" {
			// One document of each file, as here.
			delete(parameters, loaderFileKind)
			parameters[nodes.LoaderFormatKey] = nodes.ExtractOperationDOCX
			break
		}
		if kind == "epubLoader" {
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: loaderFileKind,
				Reason: "this loader reads EPUB files, which no step here takes the text out of: convert them to Word (.docx), PDF or text first",
			})
			break
		}
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: loaderDataType,
			Reason: "the loader here stores each file as one text. n8n's makes a document of each page of a PDF, each row of a CSV and " +
				"each value of a JSON file, so the chunks are cut elsewhere. An EPUB file fails the step",
		})
	case readsJSON && (mode == "" || mode == loaderAllInputData):
		if parameters == nil {
			parameters = map[string]any{}
		}
		parameters["text"] = expressionValue(loaderWholeItem)
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: loaderJSONMode,
			Reason: "n8n loads each whole item, its JSON written out as lines of text; here the document is the item's JSON as it is, so " +
				"it holds the same values and is cut into other chunks. To store one field, such as {{ $json.text }}, set Text to it",
		})
	}
	if written, _ := node.Parameters["options"].(map[string]any); readsJSON && textOf(written[loaderPointers]) != "" {
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "options." + loaderPointers,
			Reason: fmt.Sprintf("this loader took only the parts of the JSON under %s, which the loader here does not read: the whole text "+
				"is stored, so set Text to the fields to keep", shownText(textOf(written[loaderPointers]))),
		})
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
	if parameters[loaderJSONMode] != loaderExpressionData && parameters["text"] == "="+loaderWholeItem {
		delete(parameters, "text")
	}
	source := stringParameter(node.Parameters, nodes.LoaderSourceKey)
	delete(parameters, nodes.LoaderSourceKey)
	if source == nodes.LoaderReadsFiles {
		// The fields of a loader of text are hidden then, and not read.
		delete(parameters, "text")
		parameters[loaderDataType] = "binary"
		switch kind := parameters[loaderFileKind]; parameters[nodes.LoaderFormatKey] {
		case nodes.ExtractOperationDOCX:
			parameters[loaderFileKind] = "docxLoader"
		case nodes.ExtractOperationPDF:
			parameters[loaderFileKind] = "pdfLoader"
		case nodes.ExtractOperationText:
			if kind != "csvLoader" && kind != "jsonLoader" {
				parameters[loaderFileKind] = "textLoader"
			}
		case "auto":
			delete(parameters, loaderFileKind)
		}
		if expression.IsExpression(node.Parameters[nodes.LoaderFormatKey]) {
			lossy = append(lossy, Lossy{
				Severity: SeverityLossy, Field: nodes.LoaderFormatKey,
				Reason: "an expression chooses this loader's File format, and n8n names its formats otherwise; choose the Data Format in n8n",
			})
		}
	}
	delete(parameters, nodes.LoaderFormatKey)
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
