package nodes

import (
	"fmt"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Microsoft Excel node. It reads and appends to the workbooks in a
// OneDrive or Microsoft 365 account through Microsoft Graph's workbook API
// (https://graph.microsoft.com/v1.0/me/drive/items/{id}/workbook), signed with
// an OAuth2 access token from the Microsoft identity platform. Parameter
// names, option values and collection shapes are those of n8n's Microsoft
// Excel 365 node at version 2, so an imported workflow runs with its
// parameters as they were written; the importer rewrites version 1's shapes
// onto them.
const (
	MicrosoftExcelExecutorID = "core.microsoftExcel"
	MicrosoftExcelNodeType   = "kilasflow.microsoftExcel"
	// MicrosoftExcelCredentialType is n8n's credential name, so an import
	// asks for a credential of the name it was authored against.
	MicrosoftExcelCredentialType = "microsoftExcelOAuth2Api"
)

// The resources and operations the node runs, by n8n's value strings.
const (
	ExcelResourceWorkbook  = "workbook"
	ExcelResourceWorksheet = "worksheet"
	ExcelResourceTable     = "table"

	ExcelOperationAppend       = "append"
	ExcelOperationGetAll       = "getAll"
	ExcelOperationReadRows     = "readRows"
	ExcelOperationGetRows      = "getRows"
	ExcelOperationLookup       = "lookup"
	ExcelOperationAddWorksheet = "addWorksheet"
	ExcelOperationGetColumns   = "getColumns"

	// The data modes of an append, as n8n names them.
	ExcelDataModeDefine  = "define"
	ExcelDataModeAutoMap = "autoMap"
	ExcelDataModeRaw     = "raw"
)

// excelOperations are the operations each resource runs here. n8n's others
// (deleting a workbook, worksheet or table, clearing, updating or upserting
// a sheet, adding a table, converting one to a range) are refused.
var excelOperations = map[string]map[string]bool{
	ExcelResourceWorkbook:  {ExcelOperationGetAll: true, ExcelOperationAddWorksheet: true},
	ExcelResourceWorksheet: {ExcelOperationGetAll: true, ExcelOperationReadRows: true, ExcelOperationAppend: true},
	ExcelResourceTable:     {ExcelOperationAppend: true, ExcelOperationGetRows: true, ExcelOperationGetColumns: true, ExcelOperationLookup: true},
}

// excelDefaultOperation is the operation each resource starts on in n8n's
// version 2 editor, and so the one an export that names none means.
var excelDefaultOperation = map[string]string{
	ExcelResourceWorkbook:  ExcelOperationGetAll,
	ExcelResourceWorksheet: ExcelOperationGetAll,
	ExcelResourceTable:     ExcelOperationAppend,
}

// MicrosoftExcelSupports reports whether the node runs an operation of a
// resource. The importer asks it before mapping a node.
func MicrosoftExcelSupports(resource, operation string) bool {
	return excelOperations[resource][operation]
}

// MicrosoftExcelDefaultOperation is the operation a resource runs when the
// node names none.
func MicrosoftExcelDefaultOperation(resource string) string {
	return excelDefaultOperation[resource]
}

func excelShown(resources []string, operations ...string) node.Visibility {
	return outlookShown(resources, operations...)
}

// excelLocator is a resource locator for a workbook, a sheet or a table. An
// imported "From list" value is an ID too, and runs as one.
func excelLocator(key, label, description, placeholder string, shown node.Visibility, required bool) node.PropertyDefinition {
	return node.PropertyDefinition{
		Key: key, Label: label, Kind: node.PropertyResourceLocator, Required: required,
		Description: description,
		Modes: []node.PropertyMode{
			{Name: "id", Label: "By ID", Kind: node.PropertyString, Placeholder: placeholder},
		},
		DisplayOptions: shown,
	}
}

func excelRawFields(shown node.Visibility, withFields bool) []node.PropertyDefinition {
	fields := []node.PropertyDefinition{
		{
			Key: "rawData", Label: "RAW Data", Kind: node.PropertyBoolean, Default: false,
			Description: "Output Microsoft Graph's answer as it came, under Data Property, instead of one item for each row keyed by its header.",
		},
		{
			Key: "dataProperty", Label: "Data Property", Kind: node.PropertyString, Default: "data",
			Description:    "The field the RAW answer is written to.",
			DisplayOptions: node.Visibility{Show: []node.Condition{{Key: "rawData", Values: []any{true}}}},
		},
	}
	if withFields {
		fields = append(fields, node.PropertyDefinition{
			Key: "fields", Label: "Fields", Kind: node.PropertyString, Default: "",
			Description:    "The properties of the RAW answer to ask for, separated by commas.",
			DisplayOptions: node.Visibility{Show: []node.Condition{{Key: "rawData", Values: []any{true}}}},
		})
	}
	for index := range fields {
		conditions := append([]node.Condition{}, shown.Show...)
		fields[index].DisplayOptions.Show = append(conditions, fields[index].DisplayOptions.Show...)
	}
	return fields
}

func microsoftExcelNode() node.Definition {
	workbooks := []string{ExcelResourceWorkbook}
	worksheets := []string{ExcelResourceWorksheet}
	tables := []string{ExcelResourceTable}
	listing := node.Visibility{Show: []node.Condition{{Key: "operation", Values: []any{ExcelOperationGetAll, ExcelOperationGetRows, ExcelOperationGetColumns}}}}
	appends := excelShown(nil, ExcelOperationAppend)
	parameters := []node.PropertyDefinition{
		{
			Key: "resource", Label: "Resource", Kind: node.PropertyOptions, Default: ExcelResourceWorkbook,
			Options: []node.PropertyOption{
				{Label: "Table", Value: ExcelResourceTable},
				{Label: "Workbook", Value: ExcelResourceWorkbook},
				{Label: "Sheet", Value: ExcelResourceWorksheet},
			},
		},
		{
			Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: ExcelOperationGetAll,
			Description: "Workbook: getAll, addWorksheet. Sheet: getAll, readRows, append. Table: append, getRows, getColumns, lookup.",
			Options: []node.PropertyOption{
				{Label: "Add Sheet", Value: ExcelOperationAddWorksheet},
				{Label: "Append", Value: ExcelOperationAppend},
				{Label: "Get Columns", Value: ExcelOperationGetColumns},
				{Label: "Get Many", Value: ExcelOperationGetAll},
				{Label: "Get Rows", Value: ExcelOperationGetRows},
				{Label: "Get Sheet Rows", Value: ExcelOperationReadRows},
				{Label: "Lookup", Value: ExcelOperationLookup},
			},
		},
		// Every operation but the workbook listing names a workbook. The
		// editor's conditions cannot say "all but that one", so the field
		// stays in view and the listing ignores it.
		excelLocator("workbook", "Workbook", "The workbook's drive item ID, as Microsoft Graph gives it. Listing workbooks ignores it.", "01ABCDEF…", node.Visibility{}, false),
		excelLocator("worksheet", "Sheet", "The sheet's ID or its name.", "Sheet1",
			node.Visibility{Show: []node.Condition{
				{Key: "resource", Values: []any{ExcelResourceWorksheet, ExcelResourceTable}},
				{Key: "operation", Values: []any{ExcelOperationAppend, ExcelOperationReadRows, ExcelOperationGetRows, ExcelOperationGetColumns, ExcelOperationLookup}},
			}}, true),
		excelLocator("table", "Table", "The table's ID or its name.", "Table1", excelShown(tables, ExcelOperationAppend, ExcelOperationGetRows, ExcelOperationGetColumns, ExcelOperationLookup), true),
		{
			Key: "dataMode", Label: "Data Mode", Kind: node.PropertyOptions, Default: ExcelDataModeDefine,
			Options: []node.PropertyOption{
				{Label: "Auto-Map Input Data to Columns", Value: ExcelDataModeAutoMap},
				{Label: "Map Each Column Below", Value: ExcelDataModeDefine},
				{Label: "Raw", Value: ExcelDataModeRaw},
			},
			DisplayOptions: appends,
		},
		{
			Key: "data", Label: "Data", Kind: node.PropertyJSON, Default: "",
			Description:    "The rows to append, a list of lists of text: [[\"a\", \"b\"], [\"c\", \"d\"]].",
			DisplayOptions: node.Visibility{Show: []node.Condition{{Key: "operation", Values: []any{ExcelOperationAppend}}, {Key: "dataMode", Values: []any{ExcelDataModeRaw}}}},
		},
		{
			Key: "fieldsUi", Label: "Values to Send", Kind: node.PropertyFixedCollection,
			TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add field"},
			Groups: []node.PropertyGroup{{
				Key: "values", Label: "Field",
				Fields: []node.PropertyDefinition{
					{Key: "column", Label: "Column", Kind: node.PropertyString, Default: "", Description: "A header in the sheet's first row, or a table column's name."},
					{Key: "fieldValue", Label: "Value", Kind: node.PropertyString, Default: ""},
				},
			}},
			DisplayOptions: node.Visibility{Show: []node.Condition{{Key: "operation", Values: []any{ExcelOperationAppend}}, {Key: "dataMode", Values: []any{ExcelDataModeDefine}}}},
		},
		{
			Key: "useRange", Label: "Select a Range", Kind: node.PropertyBoolean, Default: false,
			DisplayOptions: excelShown(worksheets, ExcelOperationReadRows),
		},
		{
			Key: "range", Label: "Range", Kind: node.PropertyString, Default: "",
			Description:    "The cells to read, such as A1:D20. Whole columns such as A:D are not taken; leave Select a Range off to read the sheet's used range.",
			DisplayOptions: node.Visibility{Show: []node.Condition{{Key: "operation", Values: []any{ExcelOperationReadRows}}, {Key: "useRange", Values: []any{true}}}},
		},
		{
			Key: "keyRow", Label: "Header Row", Kind: node.PropertyNumber, Default: 0,
			Description:    "The row of the range that holds the column names, counted from 0.",
			DisplayOptions: node.Visibility{Show: []node.Condition{{Key: "operation", Values: []any{ExcelOperationReadRows}}, {Key: "useRange", Values: []any{true}}}},
		},
		{
			Key: "dataStartRow", Label: "First Data Row", Kind: node.PropertyNumber, Default: 1,
			Description:    "The first row of the range that holds data, counted from 0.",
			DisplayOptions: node.Visibility{Show: []node.Condition{{Key: "operation", Values: []any{ExcelOperationReadRows}}, {Key: "useRange", Values: []any{true}}}},
		},
		{
			Key: "lookupColumn", Label: "Lookup Column", Kind: node.PropertyString, Required: true, Default: "",
			Description: "The table column to look in.", DisplayOptions: excelShown(tables, ExcelOperationLookup),
		},
		{
			Key: "lookupValue", Label: "Lookup Value", Kind: node.PropertyString, Required: true, Default: "",
			Description: "The value a row's cell must equal, compared as text.", DisplayOptions: excelShown(tables, ExcelOperationLookup),
		},
		{
			Key: "returnAll", Label: "Return All", Kind: node.PropertyBoolean, Default: false,
			Description:    fmt.Sprintf("Read every result, %d to a request, instead of stopping at the limit.", excelPageSize),
			DisplayOptions: listing,
		},
		{
			Key: "limit", Label: "Limit", Kind: node.PropertyNumber, Default: 100,
			Description: "The most to return.",
			DisplayOptions: node.Visibility{Show: []node.Condition{
				{Key: "operation", Values: []any{ExcelOperationGetAll, ExcelOperationGetRows, ExcelOperationGetColumns}},
				{Key: "returnAll", Values: []any{false}},
			}},
		},
	}
	parameters = append(parameters, excelRawFields(excelShown(tables, ExcelOperationGetRows, ExcelOperationGetColumns), false)...)
	parameters = append(parameters,
		node.PropertyDefinition{
			Key: "filters", Label: "Filters", Kind: node.PropertyCollection,
			Fields: []node.PropertyDefinition{
				{Key: "fields", Label: "Fields", Kind: node.PropertyString, Default: "",
					Description: "The properties to ask for, separated by commas. For rows, only with RAW Data."},
				{Key: "column", Label: "Columns", Kind: node.PropertyString, Default: "",
					Description: "Keep only these columns of each row, named and separated by commas. Get Rows only."},
			},
			DisplayOptions: listing,
		},
		node.PropertyDefinition{
			Key: "additionalFields", Label: "Additional Fields", Kind: node.PropertyCollection,
			Fields: []node.PropertyDefinition{
				{Key: "name", Label: "Name", Kind: node.PropertyString, Default: ""},
			},
			DisplayOptions: excelShown(workbooks, ExcelOperationAddWorksheet),
		},
		node.PropertyDefinition{
			Key: "options", Label: "Options", Kind: node.PropertyCollection,
			Fields: append([]node.PropertyDefinition{
				{
					Key: "index", Label: "Index", Kind: node.PropertyNumber, Default: 0,
					Description: "Where in the table the rows go, counted from 0. Empty or 0 adds them at the end.",
				},
				{
					Key: "returnAllMatches", Label: "Return All Matches", Kind: node.PropertyBoolean, Default: false,
					Description: "Output every matching row instead of the first.",
				},
			}, excelRawFields(node.Visibility{}, true)...),
			DisplayOptions: excelShown(nil, ExcelOperationAppend, ExcelOperationReadRows, ExcelOperationLookup),
		},
	)
	return node.Definition{
		Type:        MicrosoftExcelNodeType,
		Version:     workflow.V(1),
		DisplayName: "Microsoft Excel 365",
		Description: "Lists workbooks and sheets, adds sheets, reads rows from a sheet or a table, looks rows up in a table and appends rows to either, " +
			"in OneDrive and Microsoft 365 workbooks through Microsoft Graph with an Excel OAuth2 credential.",
		Category:       "Data",
		Group:          []node.NodeGroup{node.GroupOutput},
		Icon:           &node.NodeIcon{Light: "builtin:file-spreadsheet"},
		IconColor:      "#217346",
		Subtitle:       "{{ $parameter.operation }}: {{ $parameter.resource }}",
		Inputs:         mainInput(),
		Outputs:        mainOutput(),
		Credentials:    []node.CredentialRequirement{{Type: MicrosoftExcelCredentialType, Required: true}},
		Parameters:     parameters,
		SharedSettings: sharedSettings(),
		ExecutorID:     MicrosoftExcelExecutorID,
		Validate:       validateMicrosoftExcel,
	}
}

func validateMicrosoftExcel(n workflow.Node) error {
	resource, resourceLiteral := outlookLiteral(n.Parameters, "resource", ExcelResourceWorkbook)
	if resourceLiteral && excelOperations[resource] == nil {
		return fmt.Errorf("resource %q is not supported: this node works on workbooks, sheets and tables", resource)
	}
	operation, operationLiteral := outlookLiteral(n.Parameters, "operation", excelDefaultOperation[resource])
	if resourceLiteral && operationLiteral && !MicrosoftExcelSupports(resource, operation) {
		return fmt.Errorf("operation %q of resource %q is not supported", operation, resource)
	}
	if mode, literal := outlookLiteral(n.Parameters, "dataMode", ExcelDataModeDefine); literal && operationLiteral && operation == ExcelOperationAppend {
		switch mode {
		case ExcelDataModeDefine, ExcelDataModeAutoMap, ExcelDataModeRaw:
		default:
			return fmt.Errorf("data mode %q is not one of define, autoMap or raw", mode)
		}
	}
	return nil
}
