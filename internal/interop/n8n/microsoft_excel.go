package n8n

import (
	"fmt"
	"sort"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// MicrosoftExcelNodeType is the Excel node's canonical type, mirrored from the
// nodes package. TestExcelImportAgreesWithTheNode keeps the two in step.
const MicrosoftExcelNodeType = "kilasflow.microsoftExcel"

// The n8n side's defaults, which an export leaves out.
const (
	excelDefaultAuth     = "microsoftExcelOAuth2Api"
	excelDefaultResource = "workbook"
)

const excelRefusalTail = "; it was imported as an unsupported placeholder so the workflow does not change a workbook differently from how it was written"

const excelRuns = "it lists workbooks and sheets, adds sheets, reads a sheet's rows, reads a table's rows and columns, looks rows up in a table and appends rows to a sheet or a table"

var (
	// excelV2Default is the operation each resource starts on in n8n's
	// version 2 editor, and so the one an export that names none means.
	excelV2Default = map[string]string{"workbook": "getAll", "worksheet": "getAll", "table": "append"}

	// excelV2Runs is what the native node runs, under version 2's names.
	excelV2Runs = map[string]map[string]bool{
		"workbook":  {"getAll": true, "addWorksheet": true},
		"worksheet": {"getAll": true, "readRows": true, "append": true},
		"table":     {"append": true, "getRows": true, "getColumns": true, "lookup": true},
	}

	// excelV1Runs is what of version 1 is rewritten onto version 2's
	// operations. Version 1 starts its workbook and sheet resources on an
	// operation named create that it does not offer, so an export that names
	// none there runs nothing n8n can.
	excelV1Runs = map[string]map[string]string{
		"workbook":  {"getAll": "getAll", "addWorksheet": "addWorksheet"},
		"worksheet": {"getAll": "getAll", "getContent": "readRows"},
		"table":     {"addRow": "append", "getRows": "getRows", "getColumns": "getColumns", "lookup": "lookup"},
	}
	excelV1Default = map[string]string{"workbook": "create", "worksheet": "create", "table": "addRow"}

	// The parameters each version 2 operation reads at its top level, beside
	// resource, operation and the sign-in selectors, and the keys of its
	// collections.
	excelV2Parameters = map[string]map[string]bool{
		"workbook.getAll":       {"returnAll": true, "limit": true, "filters": true},
		"workbook.addWorksheet": {"workbook": true, "additionalFields": true},
		"worksheet.getAll":      {"workbook": true, "returnAll": true, "limit": true, "filters": true},
		"worksheet.readRows":    {"workbook": true, "worksheet": true, "useRange": true, "range": true, "keyRow": true, "dataStartRow": true, "options": true},
		"worksheet.append":      {"workbook": true, "worksheet": true, "dataMode": true, "data": true, "fieldsUi": true, "options": true},
		"table.append":          {"workbook": true, "worksheet": true, "table": true, "dataMode": true, "data": true, "fieldsUi": true, "options": true},
		"table.getRows":         {"workbook": true, "worksheet": true, "table": true, "returnAll": true, "limit": true, "rawData": true, "dataProperty": true, "filters": true},
		"table.getColumns":      {"workbook": true, "worksheet": true, "table": true, "returnAll": true, "limit": true, "rawData": true, "dataProperty": true, "filters": true},
		"table.lookup":          {"workbook": true, "worksheet": true, "table": true, "lookupColumn": true, "lookupValue": true, "options": true},
	}
	excelV2Collections = map[string]map[string]map[string]bool{
		"workbook.getAll":       {"filters": {"fields": true}},
		"workbook.addWorksheet": {"additionalFields": {"name": true}},
		"worksheet.getAll":      {"filters": {"fields": true}},
		"worksheet.readRows":    {"options": {"rawData": true, "dataProperty": true, "fields": true}},
		"worksheet.append":      {"options": {"rawData": true, "dataProperty": true}},
		"table.append":          {"options": {"index": true, "rawData": true, "dataProperty": true}},
		"table.getRows":         {"filters": {"fields": true, "column": true}},
		"table.getColumns":      {"filters": {"fields": true}},
		"table.lookup":          {"options": {"returnAllMatches": true}},
	}

	// Version 1's parameters for each operation it is rewritten from.
	excelV1Parameters = map[string]map[string]bool{
		"workbook.getAll":       {"returnAll": true, "limit": true, "filters": true},
		"workbook.addWorksheet": {"workbook": true, "additionalFields": true},
		"worksheet.getAll":      {"workbook": true, "returnAll": true, "limit": true, "filters": true},
		"worksheet.getContent":  {"workbook": true, "worksheet": true, "range": true, "rawData": true, "dataProperty": true, "filters": true, "keyRow": true, "dataStartRow": true},
		"table.addRow":          {"workbook": true, "worksheet": true, "table": true, "additionalFields": true},
		"table.getRows":         {"workbook": true, "worksheet": true, "table": true, "returnAll": true, "limit": true, "rawData": true, "dataProperty": true, "filters": true},
		"table.getColumns":      {"workbook": true, "worksheet": true, "table": true, "returnAll": true, "limit": true, "rawData": true, "dataProperty": true, "filters": true},
		"table.lookup":          {"workbook": true, "worksheet": true, "table": true, "lookupColumn": true, "lookupValue": true, "options": true},
	}
	excelV1Collections = map[string]map[string]map[string]bool{
		"workbook.getAll":       {"filters": {"fields": true}},
		"workbook.addWorksheet": {"additionalFields": {"name": true}},
		"worksheet.getAll":      {"filters": {"fields": true}},
		"worksheet.getContent":  {"filters": {"fields": true}},
		"table.addRow":          {"additionalFields": {"index": true}},
		"table.getRows":         {"filters": {"fields": true}},
		"table.getColumns":      {"filters": {"fields": true}},
		"table.lookup":          {"options": {"returnAllMatches": true}},
	}
)

func excelIsV1(node Node) bool {
	return node.TypeVersion > 0 && node.TypeVersion < 2
}

// excelSelection reads the resource and operation as the node's version means
// them, with the defaults an export leaves out written in.
func excelSelection(node Node) (resource, operation string, expression bool) {
	resource, resourceIsExpression := chatSelector(node, "resource", excelDefaultResource)
	if resourceIsExpression {
		return resource, "", true
	}
	defaults := excelV2Default
	if excelIsV1(node) {
		defaults = excelV1Default
	}
	operation, operationIsExpression := chatSelector(node, "operation", defaults[resource])
	return resource, operation, operationIsExpression
}

// refuseUnsupportedExcel names what the native node does not do. Signing in
// another way, a resource or operation it lacks, or a parameter it would not
// honour arrives as the placeholder: rows written somewhere else, or read
// differently, are worse than none.
func refuseUnsupportedExcel(node Node) string {
	authentication, authenticationIsExpression := chatSelector(node, "authentication", excelDefaultAuth)
	if authenticationIsExpression || authentication != excelDefaultAuth {
		return "this Microsoft Excel node signs in with " + defaultString(authentication, "an expression") +
			", and KilasFlow's Excel node signs in with an Excel OAuth2 credential (microsoftExcelOAuth2Api) to the signed-in account's own drive" +
			excelRefusalTail
	}
	resource, operation, expression := excelSelection(node)
	if expression {
		// Version 2's names are the node's own, so an expression picks among
		// them as it does in n8n, and one the node lacks fails at run time.
		// Version 1's names would need rewriting before they are known.
		if excelIsV1(node) {
			return "this Microsoft Excel node is version 1 and picks its resource or operation with an expression, whose version 1 names KilasFlow's Excel node does not read" + excelRefusalTail
		}
		return ""
	}
	parameters, collections := excelV2Parameters, excelV2Collections
	if excelIsV1(node) {
		if _, runs := excelV1Runs[resource][operation]; !runs {
			return fmt.Sprintf("this Microsoft Excel node is version 1 and runs %s: %s, which KilasFlow's Excel node does not: %s", resource, operation, excelRuns) + excelRefusalTail
		}
		parameters, collections = excelV1Parameters, excelV1Collections
	} else if !excelV2Runs[resource][operation] {
		return fmt.Sprintf("this Microsoft Excel node runs %s: %s, which KilasFlow's Excel node does not: %s", resource, operation, excelRuns) + excelRefusalTail
	}
	selected := resource + "." + operation
	var unknown []string
	for key := range node.Parameters {
		switch {
		case key == "resource" || key == "operation" || key == "authentication" || key == "notice":
		case !parameters[selected][key]:
			unknown = append(unknown, key)
		}
	}
	for collection, allowed := range collections[selected] {
		unknown = append(unknown, unknownKeys(node.Parameters[collection], allowed)...)
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return fmt.Sprintf("this Microsoft Excel node sets %s, which KilasFlow's Excel node does not read for %s %s: %s",
			strings.Join(unknown, ", "), resource, operation, excelRuns) + excelRefusalTail
	}
	return ""
}

// microsoftExcelToKilas carries version 2's parameters across under their own
// names and rewrites version 1's into version 2's, writing down the defaults
// an export leaves out.
func microsoftExcelToKilas(node Node) (map[string]any, []Unsupported) {
	resource, operation, expression := excelSelection(node)
	source := node.Parameters
	var issues []Unsupported
	if excelIsV1(node) && !expression {
		source, issues = excelV1ToV2(node.Parameters, resource, operation)
		operation = excelV1Runs[resource][operation]
	}
	parameters := make(map[string]any, len(source)+2)
	for _, key := range sortedKeys(source) {
		if key == "authentication" || key == "notice" {
			continue
		}
		parameters[key] = fromN8NTree(source[key])
	}
	if _, present := parameters["resource"]; !present {
		parameters["resource"] = resource
	}
	if !expression {
		parameters["operation"] = operation
	}
	if issues == nil {
		issues = make([]Unsupported, 0)
	}
	return parameters, issues
}

// excelV1ToV2 rewrites version 1's parameters as version 2 holds them. Only
// the shapes refuseUnsupportedExcel lets through reach it.
func excelV1ToV2(source map[string]any, resource, operation string) (map[string]any, []Unsupported) {
	parameters := make(map[string]any, len(source))
	for key, value := range source {
		parameters[key] = value
	}
	var issues []Unsupported
	switch resource + "." + operation {
	case "worksheet.getContent":
		// Version 1 reads a range it names, always; its RAW switch and
		// fields sit at the top, where version 2 keeps them under options.
		options := map[string]any{}
		for _, key := range []string{"rawData", "dataProperty"} {
			if value, present := source[key]; present {
				options[key] = value
				delete(parameters, key)
			}
		}
		if filters, _ := source["filters"].(map[string]any); filters["fields"] != nil {
			options["fields"] = filters["fields"]
		}
		delete(parameters, "filters")
		parameters["options"] = options
		parameters["useRange"] = true
		if _, present := source["range"]; !present {
			parameters["range"] = "A1:C3"
		}
		keyRow, keyLiteral := source["keyRow"].(float64)
		if _, present := source["keyRow"]; !present {
			keyRow, keyLiteral = 0, true
		}
		dataStartRow, startLiteral := source["dataStartRow"].(float64)
		if _, present := source["dataStartRow"]; !present {
			dataStartRow, startLiteral = 1, true
		}
		if keyLiteral && startLiteral && dataStartRow <= keyRow {
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: "dataStartRow",
				Reason: "version 1 also output the header row as data when the first data row came before it; the Excel node skips the header row",
			})
		}
	case "table.addRow":
		// Version 1 adds the items' fields under the table's column names,
		// as version 2's auto-mapping does.
		delete(parameters, "additionalFields")
		parameters["dataMode"] = "autoMap"
		options := map[string]any{}
		if additional, _ := source["additionalFields"].(map[string]any); additional["index"] != nil {
			options["index"] = additional["index"]
		}
		parameters["options"] = options
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "operation",
			Reason: "version 1 output Microsoft Graph's answer for the added rows as one item; the Excel node outputs one item for each added row, keyed by column",
		})
	}
	return parameters, issues
}

// microsoftExcelToN8N writes the parameters back as n8n's version 2 saves
// them: expressions with their `=`, and the defaults left out.
func microsoftExcelToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := make(map[string]any, len(node.Parameters))
	for key, value := range node.Parameters {
		parameters[key] = toN8NTree(value)
	}
	resource, _ := parameters["resource"].(string)
	if resource == excelDefaultResource {
		delete(parameters, "resource")
	}
	if resource == "" {
		resource = excelDefaultResource
	}
	if operation, isText := parameters["operation"].(string); isText {
		if selected := resource + "." + operation; excelV2Parameters[selected] != nil {
			keepRead(parameters, excelV2Parameters[selected], excelV2Collections[selected])
		}
		if operation == excelV2Default[resource] {
			delete(parameters, "operation")
		}
	}
	return parameters, nil
}
