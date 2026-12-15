package n8n

import (
	"fmt"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// --- Spreadsheet File (legacy) -------------------------------------------------
//
// The legacy node reads and writes spreadsheets in one node; KilasFlow splits
// the two halves. Reading maps onto Extract From File (CSV, XLSX, or its
// detect-per-file choice) and writing onto Convert to File (CSV or XLSX),
// chosen from the node's operation. Both halves are narrower than the legacy
// node: a file format, or an option, that the native node does not have is
// refused to the placeholder with the reason named, because importing it
// would run a workflow with different data than the one its author wrote.
//
// n8n omits a parameter that equals its default, and the defaults here differ
// by operation: reading defaults to autodetecting the format, which Extract
// From File's auto operation does for CSV and XLSX, and writing defaults to
// the legacy XLS format, which Convert to File does not write, so a writing
// node that never named its format is refused and says what to choose.

func spreadsheetFileOperation(node Node) string {
	return defaultString(stringParameter(node.Parameters, "operation"), "fromFile")
}

func spreadsheetFileFormat(node Node) string {
	fallback := "autodetect"
	if spreadsheetFileOperation(node) == "toFile" {
		fallback = "xls"
	}
	return defaultString(stringParameter(node.Parameters, "fileFormat"), fallback)
}

// spreadsheetFileKilasType picks the native node for the node's operation.
func spreadsheetFileKilasType(node Node) string {
	if spreadsheetFileOperation(node) == "toFile" {
		return ConvertToFileNodeType
	}
	return ExtractFromFileNodeType
}

func refuseUnsupportedSpreadsheetFile(node Node) string {
	const tail = "; it was imported as an unsupported placeholder so the workflow does not run with different data than the one it was written for"
	operation := spreadsheetFileOperation(node)
	format := spreadsheetFileFormat(node)
	options, _ := node.Parameters["options"].(map[string]any)

	switch operation {
	case "fromFile":
		if format != "csv" && format != "xlsx" && format != "autodetect" {
			return "this Spreadsheet File node reads " + format + " files, which KilasFlow does not: Extract From File (kilasflow.extractFromFile) reads CSV and XLSX, " +
				"chosen or detected per file" + tail
		}
		unsupported := make([]string, 0)
		for _, key := range sortedKeys(options) {
			// The header row is how both native readers name their columns.
			if key == "headerRow" && textOf(options[key]) != "false" {
				continue
			}
			if key == "delimiter" {
				// A workbook has no delimiter to read with: the import drops it.
				if reason := spreadsheetFileDelimiterRefusal(options[key]); reason != "" && format != "xlsx" {
					return reason + tail
				}
				continue
			}
			if !ignorableMarkdownOption(options[key]) {
				unsupported = append(unsupported, key)
			}
		}
		if len(unsupported) > 0 {
			return "this Spreadsheet File node sets the option " + strings.Join(unsupported, ", ") +
				", which Extract From File (kilasflow.extractFromFile) does not implement" + tail
		}
	case "toFile":
		if format != "csv" && format != "xlsx" {
			return "this Spreadsheet File node writes " + format + " files, which KilasFlow does not: Convert to File (kilasflow.convertToFile) writes CSV and XLSX" + tail
		}
		unsupported := make([]string, 0)
		for _, key := range sortedKeys(options) {
			if !convertToFileSupportedOptions[key] && !convertToFileDroppedOptions[key] && !ignorableMarkdownOption(options[key]) {
				unsupported = append(unsupported, key)
			}
		}
		if len(unsupported) > 0 {
			return "this Spreadsheet File node sets the option " + strings.Join(unsupported, ", ") +
				", which Convert to File (kilasflow.convertToFile) does not implement" + tail
		}
	default:
		return fmt.Sprintf("this Spreadsheet File node uses the %q operation, which KilasFlow does not map: it maps reading (fromFile) and writing (toFile)%s", operation, tail)
	}
	return ""
}

// spreadsheetFileDelimiterRefusal names why a read's delimiter cannot carry
// across, or empty when it can. An expression carries as itself and is checked
// per item at run time; a fixed value is checked here, where the author can
// still see the node it came from.
func spreadsheetFileDelimiterRefusal(raw any) string {
	text, isText := raw.(string)
	if !isText {
		return fmt.Sprintf("this Spreadsheet File node sets the delimiter to %v, which is not text", raw)
	}
	if strings.HasPrefix(text, "=") || text == "" {
		return ""
	}
	if _, err := nodes.ParseCSVDelimiter(text); err != nil {
		return fmt.Sprintf("this Spreadsheet File node reads with the delimiter %q, and Extract From File (kilasflow.extractFromFile) separates columns with one character", text)
	}
	return ""
}

func spreadsheetFileToKilas(node Node) (map[string]any, []Unsupported) {
	format := spreadsheetFileFormat(node)
	operation := format
	if spreadsheetFileOperation(node) == "fromFile" && format == "autodetect" {
		operation = nodes.ExtractOperationAuto
	}
	converted := map[string]any{"operation": operation}
	if name := stringParameter(node.Parameters, "binaryPropertyName"); name != "" {
		converted["binaryPropertyName"] = fromN8NValue(name)
	}
	issues := make([]Unsupported, 0)
	if spreadsheetFileOperation(node) == "toFile" {
		source, _ := node.Parameters["options"].(map[string]any)
		options := map[string]any{}
		for key := range convertToFileSupportedOptions {
			if value, present := source[key]; present {
				options[key] = fromN8NValue(value)
			}
		}
		if len(options) > 0 {
			converted["options"] = options
		}
		return converted, issues
	}
	options, _ := node.Parameters["options"].(map[string]any)
	if delimiter, set := options["delimiter"]; set && delimiter != nil && delimiter != "" {
		if format == "xlsx" {
			// n8n's reader applies a delimiter to text files only.
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "options.delimiter",
				Reason: "this node reads XLSX, where a column delimiter has no effect, so it was not carried",
			})
		} else {
			converted["delimiter"] = fromN8NValue(delimiter)
		}
	}
	switch format {
	case "xlsx":
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "fileFormat",
			Reason: "this node read numbers and dates from the workbook as typed values; Extract From File reads every cell as text",
		})
	case "autodetect":
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "fileFormat",
			Reason: "this node detected each file's format; Extract From File detects CSV (.csv, .tsv, .txt) and XLSX from the file's media type and name, " +
				"fails an item whose file says neither or is another format n8n also read (XLS, ODS, HTML, RTF), and reads every workbook cell as text",
		})
	}
	return converted, issues
}

// spreadsheetFileExportMapping sends an Extract From File that detects its
// format per file back out as the legacy Spreadsheet File node reading with
// autodetect: n8n's own Extract From File has no such choice, and the legacy
// node is the one n8n node that reads a file without being told its format.
// legacyFunctionMapping is the precedent for picking the n8n type from the
// parameters.
func spreadsheetFileExportMapping(node workflow.Node) (mapping, bool) {
	if node.Type != ExtractFromFileNodeType || nodes.ExtractOperationAuto != strings.ToLower(strings.TrimSpace(stringParameter(node.Parameters, "operation"))) {
		return mapping{}, false
	}
	return mapping{
		n8nType: "n8n-nodes-base.spreadsheetFile", kilasType: ExtractFromFileNodeType,
		kilasVersion: workflow.V(1), exportTypeVersion: 2, toN8N: spreadsheetFileToN8N,
	}, true
}

// spreadsheetFileToN8N writes a detect-per-file read in the legacy node's
// shape. The format is written out rather than left to n8n's default, so the
// file says what it does.
func spreadsheetFileToN8N(node workflow.Node) (map[string]any, []Lossy) {
	written := map[string]any{"operation": "fromFile", "fileFormat": "autodetect"}
	if name, present := node.Parameters["binaryPropertyName"]; present {
		written["binaryPropertyName"] = toN8NValue(name)
	}
	if delimiter, present := node.Parameters["delimiter"]; present && delimiter != nil && delimiter != "" {
		written["options"] = map[string]any{"delimiter": toN8NValue(delimiter)}
	}
	return written, nil
}
