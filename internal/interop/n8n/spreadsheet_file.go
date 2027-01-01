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
// the two halves. Reading maps onto Extract From File (CSV, XLSX, ODS, or its
// detect-per-file choice of CSV or XLSX) and writing onto Convert to File (CSV or XLSX),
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
		if format != "csv" && format != "xlsx" && format != "ods" && format != "autodetect" {
			return "this Spreadsheet File node reads " + format + " files, which KilasFlow does not: Extract From File (kilasflow.extractFromFile) reads CSV and XLSX, " +
				"chosen or detected per file, and ODS" + tail
		}
		// A workbook has no delimiter to read with: the import drops it.
		if delimiter, set := options["delimiter"]; set && format != "xlsx" && format != "ods" {
			if reason := spreadsheetFileDelimiterRefusal("this Spreadsheet File node", delimiter); reason != "" {
				return reason + tail
			}
		}
		if unsupported := spreadsheetReadUnsupportedOptions(options); len(unsupported) > 0 {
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

// spreadsheetReadUnsupportedOptions names the read options, other than the
// delimiter, that Extract From File's CSV and XLSX readers do not implement,
// so the data would differ from n8n's. A header row is how both native
// readers name their columns, so headerRow carries unless it is false;
// includeEmptyCells on asks n8n for what the native readers always do (an
// empty cell comes out as ""), and so does readAsString on (every cell comes
// out as text); and encoding carries when it names UTF-8, the encoding the
// native readers read, and rawData on carries to Extract From File's own
// rawData. An option left at its off value changes nothing.
func spreadsheetReadUnsupportedOptions(options map[string]any) []string {
	unsupported := make([]string, 0)
	for _, key := range sortedKeys(options) {
		switch key {
		case "delimiter":
			continue
		case "headerRow":
			if textOf(options[key]) != "false" {
				continue
			}
			unsupported = append(unsupported, key)
			continue
		case "includeEmptyCells":
			if options[key] == true {
				continue
			}
		case "rawData":
			// Extract From File's rawData reads a workbook's cells typed,
			// as n8n's RAW Data does; a CSV file's text is read as it is
			// either way.
			if options[key] == true {
				continue
			}
		case "readAsString":
			// Every native reader returns each cell as text, which is what
			// this option asks n8n for.
			if options[key] == true {
				continue
			}
		case "encoding":
			// The native readers read UTF-8, n8n's default encoding.
			switch strings.ToLower(strings.TrimSpace(textOf(options[key]))) {
			case "utf8", "utf-8":
				continue
			}
		}
		if !ignorableMarkdownOption(options[key]) {
			unsupported = append(unsupported, key)
		}
	}
	return unsupported
}

// spreadsheetFileDelimiterRefusal names why a read's delimiter cannot carry
// across, or empty when it can. An expression carries as itself and is checked
// per item at run time; a fixed value is checked here, where the author can
// still see the node it came from. subject names that node in the reason.
func spreadsheetFileDelimiterRefusal(subject string, raw any) string {
	text, isText := raw.(string)
	if !isText {
		return fmt.Sprintf("%s sets the delimiter to %v, which is not text", subject, raw)
	}
	if strings.HasPrefix(text, "=") || text == "" {
		return ""
	}
	if _, err := nodes.ParseCSVDelimiter(text); err != nil {
		return fmt.Sprintf("%s reads with the delimiter %q, and Extract From File (kilasflow.extractFromFile) separates columns with one character", subject, text)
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
		if format == "xlsx" || format == "ods" {
			// n8n's reader applies a delimiter to text files only.
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "options.delimiter",
				Reason: "this node reads " + strings.ToUpper(format) + ", where a column delimiter has no effect, so it was not carried",
			})
		} else {
			converted["delimiter"] = fromN8NValue(delimiter)
			if format == "autodetect" {
				issues = append(issues, Unsupported{
					Severity: SeverityLossy, Field: "options.delimiter",
					Reason: autodetectDelimiterNote + "; here it separates the columns of every file read as CSV, a .tsv file's tabs included",
				})
			}
		}
	}
	rawData := options["rawData"] == true
	if rawData {
		converted["rawData"] = true
	}
	if format != "csv" {
		extractDatesToKilas(converted)
	}
	switch format {
	case "xlsx", "ods":
		if !rawData {
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: "fileFormat",
				Reason: "this node read numbers and dates from the workbook as typed values; Extract From File reads every cell as text",
			})
		}
	case "autodetect":
		reason := "this node detected each file's format; Extract From File detects CSV (.csv, .tsv, .txt) and XLSX from the file's media type and name, " +
			"fails an item whose file says neither or is another format n8n also read (XLS, ODS, HTML, RTF), and reads every cell as text: " +
			"a number or date comes out as text, where n8n typed those in a workbook and in a text file it did not label text/csv"
		if rawData {
			// RAW Data types a workbook's cells and leaves a text file's
			// as text, in both readers.
			reason = "this node detected each file's format; Extract From File detects CSV (.csv, .tsv, .txt) and XLSX from the file's media type and name, " +
				"and fails an item whose file says neither or is another format n8n also read (XLS, ODS, HTML, RTF)"
		}
		if options["includeEmptyCells"] != true {
			reason += `, and an empty cell comes out as "", where n8n left the field out`
		}
		issues = append(issues, Unsupported{Severity: SeverityLossy, Field: "fileFormat", Reason: reason})
	}
	return converted, issues
}

// autodetectDelimiterNote says where n8n's autodetecting read applies a
// delimiter: only a file it hands to its CSV parser, one labelled text/csv
// (or text/plain and named .csv). Any other text file, a .tsv among them,
// goes to its spreadsheet reader, which ignores the delimiter and finds the
// separator itself.
const autodetectDelimiterNote = "n8n's autodetecting read applies a delimiter only to a file labelled text/csv (or text/plain and named .csv), " +
	"and reads any other text file, a .tsv among them, with a separator it finds itself"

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
	var issues []Lossy
	options := map[string]any{}
	if node.Parameters["rawData"] == true {
		options["rawData"] = true
	}
	if delimiter, present := node.Parameters["delimiter"]; present && delimiter != nil && delimiter != "" {
		options["delimiter"] = toN8NValue(delimiter)
		issues = append(issues, Lossy{
			Severity: SeverityLossy, Field: "delimiter",
			Reason: "this node separates the columns of every file it reads as CSV with the delimiter; " + autodetectDelimiterNote +
				", so a file with another media type or name may split differently there",
		})
	}
	if len(options) > 0 {
		written["options"] = options
	}
	return written, issues
}
