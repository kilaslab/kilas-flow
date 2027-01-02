package n8n

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Google Sheets pair's canonical types, mirrored from
// nodes.GoogleSheetsNodeType and nodes.GoogleSheetsTriggerNodeType rather than
// imported, for the same reason every other type here is.
// TestSheetsTypesMatchTheNodePack keeps them in step.
const (
	GoogleSheetsNodeType        = "kilasflow.googleSheets"
	GoogleSheetsTriggerNodeType = "kilasflow.googleSheetsTrigger"
)

// googleSheetsPublishedVersions are the typeVersions of n8n's Google Sheets
// node that this server reads and writes. Versions 1 and 2 are read too, by
// googleSheetsV1ToKilas, and go back out at 4.7 in the shape they became. n8n
// also publishes 3, whose parameters are a different shape (a data mode, a
// column to match on, a list of fields); an import of it is blocked and an
// export never writes it.
var googleSheetsPublishedVersions = []float64{4, 4.1, 4.2, 4.3, 4.4, 4.5, 4.6, 4.7}

// googleSheetsExportVersion is the version a node goes back out at, by the
// same rule as the mapping table: its own when n8n publishes it, else the pin.
func googleSheetsExportVersion(node workflow.Node) float64 {
	version := node.TypeVersion.Float()
	for _, published := range googleSheetsPublishedVersions {
		if published == version {
			return version
		}
	}
	return 4.7
}

// googleSheetsOperations are the operations of the sheet resource this server
// runs: the six on rows, create (add a tab) and remove (delete a tab).
var googleSheetsOperations = map[string]bool{
	"read": true, "append": true, "appendOrUpdate": true, "update": true, "delete": true, "clear": true,
	"create": true, "remove": true,
}

// googleSpreadsheetOperations are the operations of the spreadsheet resource
// (n8n's Document): create, its default, and deleteSpreadsheet.
var googleSpreadsheetOperations = map[string]bool{"create": true, "deleteSpreadsheet": true}

// googleSheetsDefaultTabTitle is the title n8n gives a tab its Create names
// none for. n8n leaves a default out of the file, so a node that kept it
// carries no title at all.
const googleSheetsDefaultTabTitle = "n8n-sheet"

// copyTree is a deep copy of a JSON-shaped value.
func copyTree(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		copied := make(map[string]any, len(typed))
		for key, nested := range typed {
			copied[key] = copyTree(nested)
		}
		return copied
	case []any:
		copied := make([]any, len(typed))
		for index, nested := range typed {
			copied[index] = copyTree(nested)
		}
		return copied
	default:
		return value
	}
}

// sheetsMapper converts a resourceMapper value in either direction. Only the
// values are expressions: the schema rows, the matching columns and the flags
// around them are data, and a column labelled "=total" must not turn into one.
func sheetsMapper(raw any, convertValue func(any) any) any {
	mapper, ok := raw.(map[string]any)
	if !ok {
		return copyTree(raw)
	}
	converted := make(map[string]any, len(mapper))
	for key, value := range mapper {
		if key == "value" {
			converted[key] = convertValue(value)
			continue
		}
		converted[key] = copyTree(value)
	}
	return converted
}

func googleSheetsIssue(field, reason string, severity IssueSeverity) Unsupported {
	return Unsupported{Severity: severity, Field: field, Reason: reason}
}

// keepUnsetExpressions keeps a column's text that has {{ }} in it and is not set
// to be an expression. n8n writes such text into the cell as it stands, and this
// server's node would read it as an expression. The author most likely meant one,
// so the import says what it found.
func keepUnsetExpressions(columns any) []Unsupported {
	mapper, _ := columns.(map[string]any)
	values, _ := mapper["value"].(map[string]any)
	var issues []Unsupported
	for _, name := range slices.Sorted(maps.Keys(values)) {
		text, plain := values[name].(string)
		if !plain || !strings.Contains(text, "{{") {
			continue
		}
		literal, err := json.Marshal(text)
		if err != nil {
			continue
		}
		values[name] = expressionValue("{{ " + string(literal) + " }}")
		issues = append(issues, googleSheetsIssue("columns", fmt.Sprintf(
			"the column %q holds the text %s, which is not set to be an expression, so n8n writes it into the cell as it stands, and so does this server. "+
				"If a value was meant, write the expression again, and check that the node it names is in this workflow", name, text), SeverityLossy))
	}
	return issues
}

// googleSheetsToKilas maps n8n's Google Sheets node onto the native one.
//
// The parameters cross as they are, with expressions marked, because the native
// node reads n8n's own names and values. What is rewritten is what n8n's
// version decided and a native node has one meaning for: the operation a
// missing key defaults to, the way filters combine, and the first-match option.
func googleSheetsToKilas(node Node) (map[string]any, []Unsupported) {
	if version := node.TypeVersion; version >= 1 && version < 3 {
		return googleSheetsV1ToKilas(node)
	}
	issues := make([]Unsupported, 0)
	parameters := make(map[string]any, len(node.Parameters)+2)
	for key, value := range node.Parameters {
		switch key {
		case "columns":
			parameters[key] = sheetsMapper(value, fromN8NTree)
			issues = append(issues, keepUnsetExpressions(parameters[key])...)
		default:
			parameters[key] = fromN8NTree(value)
		}
	}
	version := node.TypeVersion

	if version != 0 && version < 4 {
		issues = append(issues, googleSheetsIssue("typeVersion", fmt.Sprintf(
			"this node is Google Sheets version %s, whose parameters (a data mode, a column to match on and a list of fields) "+
				"are a shape this server does not implement. It was imported with what it carried: rebuild its columns on "+
				"version 4 or later in n8n, or set them again here, before activating.", formatN8NVersion(version)), SeverityBlocking))
	}
	// Authentication carries over as it is: oAuth2 and serviceAccount are this
	// node's values too, and the credential either one used is left behind by
	// the importer's credentials issue like any other.

	resource := stringParameter(node.Parameters, "resource")
	operation := stringParameter(node.Parameters, "operation")
	_, operationPresent := node.Parameters["operation"]
	switch resource {
	case "", "sheet":
		if !operationPresent || operation == "" {
			// n8n leaves its default out of the file. Reading none as "do
			// nothing" would be a guess; read is what n8n runs.
			operation = "read"
			parameters["operation"] = operation
		}
		switch {
		case googleSheetsOperations[operation]:
		case !isExpressionText(operation):
			issues = append(issues, googleSheetsIssue("operation", fmt.Sprintf(
				"this node ran the operation %q, which this server does not implement. "+
					"It was imported with that operation: set the operation before activating.", operation), SeverityBlocking))
		}
		if operation == "create" {
			if _, titled := node.Parameters["title"]; !titled {
				parameters["title"] = googleSheetsDefaultTabTitle
			}
		}
	case "spreadsheet":
		if !operationPresent || operation == "" {
			// A Document's default operation is create.
			operation = "create"
			parameters["operation"] = operation
		}
		if !googleSpreadsheetOperations[operation] && !isExpressionText(operation) {
			issues = append(issues, googleSheetsIssue("operation", fmt.Sprintf(
				"this node ran the operation %q on a spreadsheet, which this server does not implement: it creates "+
					"spreadsheets (create) and deletes them (deleteSpreadsheet). It was imported with that operation: "+
					"set the operation before activating.", operation), SeverityBlocking))
		}
	default:
		issues = append(issues, googleSheetsIssue("resource", fmt.Sprintf(
			"this node worked on the %q resource, which this server does not implement: it works on a spreadsheet's tabs "+
				"and rows (sheet) and on spreadsheets themselves (spreadsheet). It was imported with that setting: replace "+
				"the node before activating.", resource), SeverityBlocking))
	}

	if version != 0 && version < 4.1 && resource != "spreadsheet" && (operation == "append" || operation == "appendOrUpdate" || operation == "update") {
		// Until 4.1 a write without a cell format kept the values as they came, so
		// 0812 stayed 0812. Since then Google reads them as typed, here too.
		options, _ := parameters["options"].(map[string]any)
		if options == nil {
			options = map[string]any{}
		}
		if _, chosen := options["cellFormat"]; !chosen {
			options["cellFormat"] = "RAW"
		}
		parameters["options"] = options
	}
	if operation == "read" {
		if _, present := parameters["combineFilters"]; !present {
			// The default moved at 4.3, and a native node has the one meaning.
			if version != 0 && version < 4.3 {
				parameters["combineFilters"] = "OR"
			} else {
				parameters["combineFilters"] = "AND"
			}
		}
		if version != 0 && version < 4.5 {
			options, _ := parameters["options"].(map[string]any)
			if options == nil {
				options = map[string]any{}
			}
			// Before 4.5 the option was a choice between the first match and
			// all of them, defaulting to the first. From 4.5 it is a flag.
			options["returnFirstMatch"] = stringFrom(options["returnAllMatches"]) != "returnAllMatches"
			delete(options, "returnAllMatches")
			parameters["options"] = options
		}
		options, _ := parameters["options"].(map[string]any)
		filters, _ := node.Parameters["filtersUI"].(map[string]any)
		if values, _ := filters["values"].([]any); version != 0 && version < 4.6 && len(values) > 1 &&
			parameters["combineFilters"] == "OR" && options["returnFirstMatch"] == true {
			issues = append(issues, googleSheetsIssue("options.returnFirstMatch", "until version 4.6 n8n gave the first row that each of these filters "+
				"finds. This server gives the first row that any of them finds: for the others too, turn off Return only first matching row, "+
				"or read the sheet with one step for each filter.", SeverityLossy))
		}
	}
	return parameters, issues
}

// googleSheetsSettings is the node setting a Google Sheets import needs beyond the
// ones n8n wrote: up to version 4.1 a read ran once for all the items that came in,
// where later ones, and this server, read for each of them. Those versions looked up
// every item's filter values in that one read, so a filter with an expression in it
// still needs each item.
func googleSheetsSettings(node Node) map[string]any {
	operation := stringParameter(node.Parameters, "operation")
	if node.TypeVersion == 0 || node.TypeVersion > 4.1 || stringParameter(node.Parameters, "resource") == "spreadsheet" || operation != "" && operation != "read" {
		return nil
	}
	filters, _ := node.Parameters["filtersUI"].(map[string]any)
	values, _ := filters["values"].([]any)
	for _, filter := range values {
		fields, _ := filter.(map[string]any)
		if strings.HasPrefix(stringFrom(fields["lookupValue"]), "=") || strings.HasPrefix(stringFrom(fields["lookupColumn"]), "=") {
			return nil
		}
	}
	return map[string]any{"executeOnce": true}
}

// stringFrom reads a parameter that may be text.
func stringFrom(value any) string {
	text, _ := value.(string)
	return text
}

// isExpressionText reports an operation n8n computed rather than chose.
func isExpressionText(text string) bool {
	return strings.Contains(text, "{{")
}

// googleSheetsToN8N writes the native node back in n8n's shape, at the version
// it came from, so the options that changed between versions go out in that
// version's spelling.
func googleSheetsToN8N(node workflow.Node) (map[string]any, []Lossy) {
	version := googleSheetsExportVersion(node)
	parameters := make(map[string]any, len(node.Parameters))
	for key, value := range node.Parameters {
		switch key {
		case "columns":
			parameters[key] = sheetsMapper(value, toN8NTree)
		default:
			parameters[key] = toN8NTree(value)
		}
	}
	if options, ok := parameters["options"].(map[string]any); ok && version < 4.5 {
		if first, present := options["returnFirstMatch"]; present {
			if firstOnly, isBool := first.(bool); isBool && !firstOnly {
				options["returnAllMatches"] = "returnAllMatches"
			} else {
				options["returnAllMatches"] = "returnFirstMatch"
			}
			delete(options, "returnFirstMatch")
		}
	}
	return parameters, nil
}

// googleSheetsTriggerToKilas maps n8n's Google Sheets Trigger.
func googleSheetsTriggerToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	parameters := make(map[string]any, len(node.Parameters))
	for key, value := range node.Parameters {
		parameters[key] = fromN8NTree(value)
	}
	// Authentication carries over as it is, triggerOAuth2 or serviceAccount,
	// as on the action node.
	switch include := stringParameter(node.Parameters, "includeInOutput"); include {
	case "old", "both":
		parameters["includeInOutput"] = "new"
		issues = append(issues, googleSheetsIssue("includeInOutput", fmt.Sprintf(
			"this trigger put the %s version of an updated row in its output. This server compares fingerprints of the rows and does not keep "+
				"their previous values, so it emits the new version only.", map[string]string{"old": "old", "both": "old and new"}[include]), SeverityLossy))
	}
	return parameters, issues
}

func googleSheetsTriggerToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := make(map[string]any, len(node.Parameters))
	for key, value := range node.Parameters {
		parameters[key] = toN8NTree(value)
	}
	return parameters, nil
}
