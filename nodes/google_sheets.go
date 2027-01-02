package nodes

import (
	"fmt"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/loadoptions"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Google Sheets node pair. Operation, value and parameter names are n8n's
// own, so a workflow imported from n8n keeps meaning what it meant.
const (
	GoogleSheetsExecutorID        = "core.googleSheets"
	GoogleSheetsTriggerExecutorID = "core.googleSheetsTrigger"
	GoogleSheetsNodeType          = "kilasflow.googleSheets"
	GoogleSheetsTriggerNodeType   = "kilasflow.googleSheetsTrigger"
	// GoogleSheetsToolNodeType is the node as an AI Agent's tool, a row of the
	// tool-form table (tool_form.go).
	GoogleSheetsToolNodeType = "kilasflow.googleSheetsTool"
	// GoogleSheetsCredentialType and GoogleSheetsTriggerCredentialType are two
	// credential types because n8n has two: a workflow names one or the other,
	// and an import must land each node on the type it named.
	GoogleSheetsCredentialType        = "googleSheetsOAuth2Api"
	GoogleSheetsTriggerCredentialType = "googleSheetsTriggerOAuth2Api"

	googleSheetsAPIBase = "https://sheets.googleapis.com/v4"
)

// The Authentication values, n8n's own: the action node's OAuth2 is oAuth2,
// the trigger's is triggerOAuth2, and both spell a service account
// serviceAccount.
const (
	SheetsAuthOAuth2         = "oAuth2"
	SheetsAuthTriggerOAuth2  = "triggerOAuth2"
	SheetsAuthServiceAccount = "serviceAccount"
)

// sheetsCredentials are the credential each Authentication choice asks for:
// the node's OAuth2 type, or a Google service account.
func sheetsCredentials(oauthType, oauthValue string) []node.CredentialRequirement {
	return []node.CredentialRequirement{
		{Type: oauthType, Required: true, VisibleWhen: []node.VisibilityCondition{{Key: "authentication", Equals: oauthValue}}},
		{Type: credentials.GoogleServiceAccountType, Required: true, VisibleWhen: []node.VisibilityCondition{{Key: "authentication", Equals: SheetsAuthServiceAccount}}},
	}
}

// sheetsAuthentication is the Authentication picker, in n8n's order.
func sheetsAuthentication(oauthValue string) node.PropertyDefinition {
	return node.PropertyDefinition{
		Key: "authentication", Label: "Authentication", Kind: node.PropertyOptions, Default: oauthValue,
		Options: []node.PropertyOption{
			{Label: "Service account", Value: SheetsAuthServiceAccount},
			{Label: "OAuth2 (recommended)", Value: oauthValue},
		},
		Description: "OAuth2 acts as the Google account you connect. A service account acts as itself, " +
			"on the spreadsheets shared with its address, or as a Workspace user through domain-wide delegation.",
	}
}

// sheetsAPIRoot is a variable only so a test can aim it at a stub.
var sheetsAPIRoot = googleSheetsAPIBase

// Sheet operations, using n8n's value strings.
const (
	SheetsOperationAppend         = "append"
	SheetsOperationAppendOrUpdate = "appendOrUpdate"
	SheetsOperationClear          = "clear"
	SheetsOperationDelete         = "delete"
	SheetsOperationRead           = "read"
	SheetsOperationUpdate         = "update"
	// SheetsOperationCreate adds a tab to a spreadsheet on the sheet resource,
	// and makes a new spreadsheet on the spreadsheet resource: n8n spells both
	// create.
	SheetsOperationCreate = "create"
	// SheetsOperationRemove deletes a whole tab (n8n's "Delete" of a sheet).
	SheetsOperationRemove = "remove"
	// SheetsOperationDeleteSpreadsheet deletes a whole spreadsheet.
	SheetsOperationDeleteSpreadsheet = "deleteSpreadsheet"
)

// The resources, n8n's values: the tabs and rows of a spreadsheet, or the
// spreadsheet itself (n8n labels it Document).
const (
	SheetsResourceSheet       = "sheet"
	SheetsResourceSpreadsheet = "spreadsheet"
)

// Trigger events, using n8n's value strings. The update event is spelt
// rowUpdate, not rowUpdated.
const (
	SheetsEventRowAdded  = "rowAdded"
	SheetsEventRowUpdate = "rowUpdate"
	SheetsEventAnyUpdate = "anyUpdate"
)

// sheetsShownFor is a visibility rule keyed on the operation.
func sheetsShownFor(operations ...string) []node.VisibilityCondition {
	conditions := make([]node.VisibilityCondition, 0, len(operations))
	for _, operation := range operations {
		conditions = append(conditions, node.VisibilityCondition{Key: "operation", Equals: operation})
	}
	return conditions
}

// googleSheetsOperations are the operations of each resource, as the executor
// dispatches them: a spreadsheet is made and deleted, and everything else acts
// on a tab of one.
var googleSheetsOperations = map[string][]string{
	SheetsResourceSpreadsheet: {SheetsOperationCreate, SheetsOperationDeleteSpreadsheet},
	SheetsResourceSheet: {
		SheetsOperationRead, SheetsOperationAppend, SheetsOperationAppendOrUpdate, SheetsOperationUpdate, SheetsOperationDelete,
		SheetsOperationClear, SheetsOperationCreate, SheetsOperationRemove,
	},
}

// sheetsDocumentLocator is the "which spreadsheet" picker.
func sheetsDocumentLocator(credentialType string) node.PropertyDefinition {
	return node.PropertyDefinition{
		Key: "documentId", Label: "Document", Kind: node.PropertyResourceLocator, Required: true,
		Description: "Which spreadsheet this acts on.",
		Modes: []node.PropertyMode{
			{
				Name: "list", Label: "From list", Kind: node.PropertyOptions, Placeholder: "Choose…",
				LoadOptions: &node.OptionsLoader{
					Source: property.LoaderInternal, Name: loadoptions.GoogleSheetsDocumentsLoader, CredentialType: credentialType,
				},
			},
			{
				Name: "url", Label: "By URL", Kind: node.PropertyString,
				Placeholder: "https://docs.google.com/spreadsheets/d/1aBc…/edit",
				Pattern:     `^https://docs\.google\.com/spreadsheets/(u/[0-9]+/)?d/[A-Za-z0-9_-]+`,
				PatternHint: "Use the link of the spreadsheet, https://docs.google.com/spreadsheets/d/…",
			},
			{
				Name: "id", Label: "By ID", Kind: node.PropertyString, Placeholder: "1aBc…",
				Pattern:     `^[A-Za-z0-9_-]+$`,
				PatternHint: "The ID is the long code between /d/ and /edit in the link",
			},
		},
	}
}

// sheetsSheetLocator is the "which tab" picker.
func sheetsSheetLocator(credentialType string) node.PropertyDefinition {
	return node.PropertyDefinition{
		Key: "sheetName", Label: "Sheet", Kind: node.PropertyResourceLocator, Required: true,
		Description: "Which tab of the spreadsheet this acts on.",
		Modes: []node.PropertyMode{
			{
				Name: "list", Label: "From list", Kind: node.PropertyOptions, Placeholder: "Choose…",
				LoadOptions: &node.OptionsLoader{
					Source: property.LoaderInternal, Name: loadoptions.GoogleSheetsSheetsLoader, CredentialType: credentialType,
					DependsOn: []string{"documentId"},
				},
			},
			{
				Name: "url", Label: "By URL", Kind: node.PropertyString,
				Placeholder: "https://docs.google.com/spreadsheets/d/1aBc…/edit#gid=0",
				Pattern:     `gid=[0-9]+`,
				PatternHint: "The link must end with #gid= and the number of the tab",
			},
			{Name: "id", Label: "By ID", Kind: node.PropertyString, Placeholder: "gid=0 or 0"},
			{Name: "name", Label: "By name", Kind: node.PropertyString, Placeholder: "Sheet1"},
		},
	}
}

// sheetsSpreadsheetCreate shows a property for creating a spreadsheet only.
func sheetsSpreadsheetCreate() node.Visibility {
	return node.Visibility{Show: []node.Condition{
		{Key: "resource", Values: []any{SheetsResourceSpreadsheet}},
		{Key: "operation", Values: []any{SheetsOperationCreate}},
	}}
}

// sheetsActionDocumentLocator is the action node's spreadsheet picker. Every
// operation but creating a spreadsheet needs it, and a visibility rule cannot
// say "not this resource with this operation", so the requirement is the
// validator's (validateGoogleSheetsConfiguration) rather than the property's.
func sheetsActionDocumentLocator() node.PropertyDefinition {
	locator := sheetsDocumentLocator(GoogleSheetsCredentialType)
	locator.Required = false
	locator.Description = "Which spreadsheet this acts on. Every operation needs one but creating a spreadsheet, which ignores it."
	return locator
}

// sheetsActionSheetLocator is the action node's tab picker, hidden where no
// existing tab is named: a spreadsheet's own operations and adding a tab.
func sheetsActionSheetLocator() node.PropertyDefinition {
	locator := sheetsSheetLocator(GoogleSheetsCredentialType)
	locator.DisplayOptions = node.Visibility{Hide: []node.Condition{
		{Key: "resource", Values: []any{SheetsResourceSpreadsheet}},
		{Key: "operation", Values: []any{SheetsOperationCreate}},
	}}
	return locator
}

// googleSheetsNode is the action node.
func googleSheetsNode() node.Definition {
	shownFor := sheetsShownFor
	return node.Definition{
		Type:        GoogleSheetsNodeType,
		Version:     workflow.V(1),
		DisplayName: "Google Sheets",
		Description: "Reads, appends, updates, deletes and clears rows of a Google Sheets tab, adds and deletes tabs, and creates and deletes spreadsheets, " +
			"signed in with OAuth2 or a Google service account.",
		Category:    "Files",
		Group:       []node.NodeGroup{node.GroupOutput},
		Icon:        &node.NodeIcon{Light: "builtin:sheet"},
		IconColor:   "#0f9d58",
		Subtitle:    "{{ $parameter.operation }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Credentials: sheetsCredentials(GoogleSheetsCredentialType, SheetsAuthOAuth2),
		Parameters: []node.PropertyDefinition{
			sheetsAuthentication(SheetsAuthOAuth2),
			{
				Key: "resource", Label: "Resource", Kind: node.PropertyOptions, Default: SheetsResourceSheet,
				Options: []node.PropertyOption{
					{Label: "Document", Value: SheetsResourceSpreadsheet},
					{Label: "Sheet within document", Value: SheetsResourceSheet},
				},
			},
			{
				Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: SheetsOperationRead,
				Options: offeredBy(googleSheetsOperations, []node.PropertyOption{
					{Label: "Append row", Value: SheetsOperationAppend},
					{Label: "Append or update row", Value: SheetsOperationAppendOrUpdate},
					{Label: "Clear", Value: SheetsOperationClear},
					{Label: "Create", Value: SheetsOperationCreate},
					{Label: "Delete rows or columns", Value: SheetsOperationDelete},
					{Label: "Delete document", Value: SheetsOperationDeleteSpreadsheet},
					{Label: "Delete sheet", Value: SheetsOperationRemove},
					{Label: "Get row(s)", Value: SheetsOperationRead},
					{Label: "Update row", Value: SheetsOperationUpdate},
				}),
			},
			sheetsActionDocumentLocator(),
			sheetsActionSheetLocator(),
			{
				Key: "title", Label: "Title", Kind: node.PropertyString,
				Description: "The new spreadsheet's or tab's title. A tab with no title gets Google's next free name (Sheet2, Sheet3…), " +
					"and a spreadsheet with none is Untitled spreadsheet. If the spreadsheet has that tab already, none is added and the item ends here.",
				VisibleWhen: shownFor(SheetsOperationCreate),
			},
			{
				Key: "sheetsUi", Label: "Sheets", Kind: node.PropertyFixedCollection,
				TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add sheet"},
				Description: "The tabs the new spreadsheet starts with. With none it starts with one tab, Sheet1.",
				Groups: []node.PropertyGroup{{
					Key: "sheetValues", Label: "Sheet",
					Fields: []node.PropertyDefinition{
						{Key: "title", Label: "Title", Kind: node.PropertyString},
						{Key: "hidden", Label: "Hidden", Kind: node.PropertyBoolean, Default: false},
					},
				}},
				DisplayOptions: sheetsSpreadsheetCreate(),
			},
			{
				Key: "columns", Label: "Columns", Kind: node.PropertyResourceMapper,
				Mapper: &node.ResourceMapperDeclaration{
					Schema: &node.OptionsLoader{
						Source: property.LoaderInternal, Name: loadoptions.GoogleSheetsColumnsLoader,
						CredentialType: GoogleSheetsCredentialType,
						DependsOn:      []string{"documentId", "sheetName", "operation", "options"},
					},
					SupportsAutoMap: true,
					ValuesLabel:     "Values to send",
				},
				Description: "What goes into each column. Automatic maps incoming fields by name; manual sets each column. " +
					"Update and Append or Update need one column to match rows on; for Update, row_number addresses a row directly.",
				VisibleWhen: shownFor(SheetsOperationAppend, SheetsOperationAppendOrUpdate, SheetsOperationUpdate),
			},
			{
				Key: "filtersUI", Label: "Filters", Kind: node.PropertyFixedCollection,
				TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add filter"},
				Description: "Rows whose column holds exactly this text. Without a filter every row is returned.",
				Groups: []node.PropertyGroup{{
					Key: "values", Label: "Filter",
					Fields: []node.PropertyDefinition{
						{Key: "lookupColumn", Label: "Column", Kind: node.PropertyString, Description: "A column name."},
						{Key: "lookupValue", Label: "Value", Kind: node.PropertyString, Description: "The column must have this value to be matched."},
					},
				}},
				VisibleWhen: shownFor(SheetsOperationRead),
			},
			{
				Key: "combineFilters", Label: "Combine filters", Kind: node.PropertyOptions, Default: "AND",
				Options: []node.PropertyOption{
					{Label: "AND", Value: "AND"},
					{Label: "OR", Value: "OR"},
				},
				Description: "AND needs every filter to match; OR needs one.",
				VisibleWhen: shownFor(SheetsOperationRead),
			},
			{
				Key: "toDelete", Label: "Delete", Kind: node.PropertyOptions, Default: "rows",
				Options: []node.PropertyOption{
					{Label: "Rows", Value: "rows"},
					{Label: "Columns", Value: "columns"},
				},
				VisibleWhen: shownFor(SheetsOperationDelete),
			},
			{
				Key: "clear", Label: "Clear", Kind: node.PropertyOptions, Default: "wholeSheet",
				Options: []node.PropertyOption{
					{Label: "Whole sheet", Value: "wholeSheet"},
					{Label: "Specific rows", Value: "specificRows"},
					{Label: "Specific columns", Value: "specificColumns"},
					{Label: "Specific range", Value: "specificRange"},
				},
				VisibleWhen: shownFor(SheetsOperationClear),
			},
			{
				Key: "keepFirstRow", Label: "Keep first row", Kind: node.PropertyBoolean, Default: false,
				Description: "Leave the header row in place when clearing the whole sheet.",
				DisplayOptions: node.Visibility{Show: []node.Condition{
					{Key: "operation", Values: []any{SheetsOperationClear}},
					{Key: "clear", Values: []any{"wholeSheet"}},
				}},
			},
			{
				Key: "startIndex", Label: "Start", Kind: node.PropertyString,
				Description: "For rows, the 1-based row number to start from (2 for Delete, 1 for Clear when empty). " +
					"For columns, the column letter (A when empty). With {{ $json.row_number }} each item deletes the row it was read from. " +
					"Any other numbers delete one after another and the rest moves up, so send the last row first.",
				VisibleWhen: shownFor(SheetsOperationDelete, SheetsOperationClear),
			},
			{
				Key: "numberToDelete", Label: "Number to delete", Kind: node.PropertyNumber, Default: 1,
				VisibleWhen: shownFor(SheetsOperationDelete),
			},
			{
				Key: "rowsToDelete", Label: "Number of rows to clear", Kind: node.PropertyNumber, Default: 1,
				DisplayOptions: node.Visibility{Show: []node.Condition{
					{Key: "operation", Values: []any{SheetsOperationClear}},
					{Key: "clear", Values: []any{"specificRows"}},
				}},
			},
			{
				Key: "columnsToDelete", Label: "Number of columns to clear", Kind: node.PropertyNumber, Default: 1,
				DisplayOptions: node.Visibility{Show: []node.Condition{
					{Key: "operation", Values: []any{SheetsOperationClear}},
					{Key: "clear", Values: []any{"specificColumns"}},
				}},
			},
			{
				Key: "range", Label: "Range", Kind: node.PropertyString, Default: "A:F",
				Description: "The range to clear, in A1 notation. A sheet name before ! is ignored: the tab chosen above is used. " +
					"If a part written as {{ … }} comes to nothing, nothing is cleared. For an end that may stay open, " +
					"write one expression: {{ 'A3:F' + ($json.last || '') }}.",
				DisplayOptions: node.Visibility{Show: []node.Condition{
					{Key: "operation", Values: []any{SheetsOperationClear}},
					{Key: "clear", Values: []any{"specificRange"}},
				}},
			},
			sheetsOptionsCollection(),
		},
		// The operation is one batch against one tab, and a failure under Continue on
		// fail is one error item for the node, as in n8n. See Execute.
		WholeBatch:     true,
		SharedSettings: sharedSettings(),
		ExecutorID:     GoogleSheetsExecutorID,
		Validate:       validateGoogleSheetsConfiguration,
	}
}

// sheetsOptionsCollection is the Options control, in n8n's stored shape: each
// group is a fixed collection under a `values` key.
func sheetsOptionsCollection() node.PropertyDefinition {
	readOnly := node.Visibility{Show: []node.Condition{{Key: "operation", Values: []any{SheetsOperationRead}}}}
	// A tab's options are shown for create on the sheet resource. Hide reads an
	// absent resource as not matching, so a node that never named one (the
	// sheet resource, n8n's default) still shows them.
	tabCreate := node.Visibility{
		Show: []node.Condition{{Key: "operation", Values: []any{SheetsOperationCreate}}},
		Hide: []node.Condition{{Key: "resource", Values: []any{SheetsResourceSpreadsheet}}},
	}
	writes := node.Visibility{Show: []node.Condition{{Key: "operation", Values: []any{
		SheetsOperationAppend, SheetsOperationAppendOrUpdate, SheetsOperationUpdate,
	}}}}
	return node.PropertyDefinition{
		Key: "options", Label: "Options", Kind: node.PropertyCollection,
		VisibleWhen: sheetsShownFor(SheetsOperationRead, SheetsOperationAppend, SheetsOperationAppendOrUpdate, SheetsOperationUpdate,
			SheetsOperationCreate),
		Fields: []node.PropertyDefinition{
			{
				Key: "locale", Label: "Locale", Kind: node.PropertyString,
				Description:    "The new spreadsheet's locale, such as en_US or de_DE, which sets how dates and numbers are shown. Empty uses the account's.",
				DisplayOptions: sheetsSpreadsheetCreate(),
			},
			{
				Key: "autoRecalc", Label: "Recalculation interval", Kind: node.PropertyOptions, Default: "",
				Options: []node.PropertyOption{
					{Label: "Default", Value: ""},
					{Label: "On change", Value: "ON_CHANGE"},
					{Label: "Minute", Value: "MINUTE"},
					{Label: "Hour", Value: "HOUR"},
				},
				Description:    "How often volatile functions such as NOW and RAND are recalculated.",
				DisplayOptions: sheetsSpreadsheetCreate(),
			},
			{Key: "hidden", Label: "Hidden", Kind: node.PropertyBoolean, Default: false,
				Description: "Create the tab hidden.", DisplayOptions: tabCreate},
			{Key: "rightToLeft", Label: "Right to left", Kind: node.PropertyBoolean, Default: false,
				Description: "Lay the tab out right to left.", DisplayOptions: tabCreate},
			{Key: "sheetId", Label: "Sheet ID", Kind: node.PropertyNumber,
				Description: "The gid to give the tab, a whole number not used by another tab. Empty lets Google choose.", DisplayOptions: tabCreate},
			{Key: "index", Label: "Sheet index", Kind: node.PropertyNumber,
				Description: "Where the tab goes among the others, counted from 0. Empty adds it at the end.", DisplayOptions: tabCreate},
			{Key: "tabColor", Label: "Tab color", Kind: node.PropertyString,
				Description: "The tab's color as a hex code, such as #0aa55c.", DisplayOptions: tabCreate},
			{
				Key: "dataLocationOnSheet", Label: "Data location on sheet", Kind: node.PropertyFixedCollection,
				DisplayOptions: readOnly,
				Groups: []node.PropertyGroup{{
					Key: "values", Label: "Values",
					Fields: []node.PropertyDefinition{
						{
							Key: "rangeDefinition", Label: "Range definition", Kind: node.PropertyOptions, Default: "detectAutomatically",
							Options: []node.PropertyOption{
								{Label: "Detect automatically", Value: "detectAutomatically"},
								{Label: "Specify range (A1 notation)", Value: "specifyRangeA1"},
								{Label: "Specify range (rows)", Value: "specifyRange"},
							},
						},
						{
							Key: "readRowsUntil", Label: "Read rows until", Kind: node.PropertyOptions, Default: "lastRowInSheet",
							Options: []node.PropertyOption{
								{Label: "First empty row", Value: "firstEmptyRow"},
								{Label: "Last row in sheet", Value: "lastRowInSheet"},
							},
						},
						{Key: "headerRow", Label: "Header row", Kind: node.PropertyNumber, Default: 1,
							Description: "The row holding the column names, counted from the first row read."},
						{Key: "firstDataRow", Label: "First data row", Kind: node.PropertyNumber, Default: 2,
							Description: "The first row of data, counted from the first row read."},
						{Key: "range", Label: "Range", Kind: node.PropertyString,
							Description: "The table range to read, for example C4:E7."},
					},
				}},
			},
			{
				Key: "outputFormatting", Label: "Output formatting", Kind: node.PropertyFixedCollection,
				DisplayOptions: readOnly,
				Groups: []node.PropertyGroup{{
					Key: "values", Label: "Values",
					Fields: []node.PropertyDefinition{
						{
							Key: "general", Label: "General formatting", Kind: node.PropertyOptions, Default: "UNFORMATTED_VALUE",
							Options: []node.PropertyOption{
								{Label: "Values (unformatted)", Value: "UNFORMATTED_VALUE"},
								{Label: "Values (formatted)", Value: "FORMATTED_VALUE"},
								{Label: "Formulas", Value: "FORMULA"},
							},
						},
						{
							Key: "date", Label: "Date formatting", Kind: node.PropertyOptions, Default: "FORMATTED_STRING",
							Options: []node.PropertyOption{
								{Label: "Formatted text", Value: "FORMATTED_STRING"},
								{Label: "Serial number", Value: "SERIAL_NUMBER"},
							},
						},
					},
				}},
			},
			{
				Key: "returnFirstMatch", Label: "Return only first matching row", Kind: node.PropertyBoolean, Default: false,
				Description:    "With filters, stop at the first matching row instead of returning every match.",
				DisplayOptions: readOnly,
			},
			{
				Key: "cellFormat", Label: "Cell format", Kind: node.PropertyOptions, Default: "USER_ENTERED",
				Options: []node.PropertyOption{
					{Label: "Let Google Sheets format", Value: "USER_ENTERED"},
					{Label: "Let KilasFlow keep the input types", Value: "RAW"},
				},
				DisplayOptions: writes,
			},
			{
				Key: "locationDefine", Label: "Data location on sheet", Kind: node.PropertyFixedCollection,
				DisplayOptions: writes,
				Groups: []node.PropertyGroup{{
					Key: "values", Label: "Values",
					Fields: []node.PropertyDefinition{
						{Key: "headerRow", Label: "Header row", Kind: node.PropertyNumber, Default: 1,
							Description: "The row holding the column names."},
						{Key: "firstDataRow", Label: "First data row", Kind: node.PropertyNumber, Default: 2,
							Description: "The first row of data."},
					},
				}},
			},
			{
				Key: "handlingExtraData", Label: "Handling extra fields in input", Kind: node.PropertyOptions, Default: "insertInNewColumn",
				Options: []node.PropertyOption{
					{Label: "Insert in new column(s)", Value: "insertInNewColumn"},
					{Label: "Ignore them", Value: "ignoreIt"},
					{Label: "Error", Value: "error"},
				},
				Description:    "What to do with fields that match no column of the sheet, when the columns are mapped automatically.",
				DisplayOptions: writes,
			},
			{
				Key: "useAppend", Label: "Minimise API calls", Kind: node.PropertyBoolean, Default: false,
				Description: "Append through Google's append call instead of writing the rows after the last used row. " +
					"Cheaper, but rows can land misaligned if the sheet has gaps between rows or columns.",
				DisplayOptions: node.Visibility{Show: []node.Condition{{Key: "operation", Values: []any{
					SheetsOperationAppend, SheetsOperationAppendOrUpdate,
				}}}},
			},
		},
	}
}

// googleSheetsTrigger is the polling trigger.
func googleSheetsTrigger() node.Definition {
	return node.Definition{
		Type:        GoogleSheetsTriggerNodeType,
		Version:     workflow.V(1),
		DisplayName: "Google Sheets Trigger",
		Description: "Starts a workflow when a row is added or changed in a Google Sheets tab. Rows already in the sheet when you turn the workflow on do not start it. " +
			"Rows are compared by position, so deleting a row reports the rows below it as changed.",
		Category:    "Triggers",
		Group:       []node.NodeGroup{node.GroupTrigger},
		Icon:        &node.NodeIcon{Light: "builtin:sheet"},
		IconColor:   "#0f9d58",
		Subtitle:    "{{ $parameter.event }}",
		Outputs:     mainOutput(),
		Credentials: sheetsCredentials(GoogleSheetsTriggerCredentialType, SheetsAuthTriggerOAuth2),
		Parameters: []node.PropertyDefinition{
			sheetsAuthentication(SheetsAuthTriggerOAuth2),
			sheetsDocumentLocator(GoogleSheetsTriggerCredentialType),
			sheetsSheetLocator(GoogleSheetsTriggerCredentialType),
			{
				Key: "event", Label: "Trigger on", Kind: node.PropertyOptions, Default: SheetsEventAnyUpdate,
				Options: []node.PropertyOption{
					{Label: "Row added", Value: SheetsEventRowAdded},
					{Label: "Row updated", Value: SheetsEventRowUpdate},
					{Label: "Row added or updated", Value: SheetsEventAnyUpdate},
				},
			},
			{
				Key: "includeInOutput", Label: "Include in output", Kind: node.PropertyOptions, Default: "new",
				Options: []node.PropertyOption{{Label: "New version", Value: "new"}},
				Description: "The trigger compares fingerprints of the rows and does not keep their previous values, so only the " +
					"new version can be produced. An imported workflow that asked for the old or both versions arrives set to new, " +
					"and one that still carries either is refused.",
				DisplayOptions: node.Visibility{Show: []node.Condition{{Key: "event", Values: []any{SheetsEventRowUpdate, SheetsEventAnyUpdate}}}},
			},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				Fields: []node.PropertyDefinition{
					{
						Key: "columnsToWatch", Label: "Columns to watch", Kind: node.PropertyMultiOptions,
						LoadOptions: &node.OptionsLoader{
							Source: property.LoaderInternal, Name: loadoptions.GoogleSheetsHeadingsLoader,
							CredentialType: GoogleSheetsTriggerCredentialType,
							DependsOn:      []string{"documentId", "sheetName", "options"},
						},
						Description: "Only a change in one of these columns counts as an update. Leave empty to watch every column.",
					},
					{
						Key: "dataLocationOnSheet", Label: "Data location on sheet", Kind: node.PropertyFixedCollection,
						Groups: []node.PropertyGroup{{
							Key: "values", Label: "Values",
							Fields: []node.PropertyDefinition{
								{
									Key: "rangeDefinition", Label: "Range definition", Kind: node.PropertyOptions, Default: "specifyRangeA1",
									Options: []node.PropertyOption{
										{Label: "Specify range (A1 notation)", Value: "specifyRangeA1"},
										{Label: "Specify range (rows)", Value: "specifyRange"},
									},
								},
								{Key: "range", Label: "Range", Kind: node.PropertyString, Description: "The table range to watch, for example A:F."},
								{Key: "headerRow", Label: "Header row", Kind: node.PropertyNumber, Default: 1},
								{Key: "firstDataRow", Label: "First data row", Kind: node.PropertyNumber, Default: 2},
							},
						}},
					},
					{
						Key: "valueRender", Label: "Value render", Kind: node.PropertyOptions, Default: "UNFORMATTED_VALUE",
						Options: []node.PropertyOption{
							{Label: "Values (unformatted)", Value: "UNFORMATTED_VALUE"},
							{Label: "Values (formatted)", Value: "FORMATTED_VALUE"},
							{Label: "Formulas", Value: "FORMULA"},
						},
					},
					{
						Key: "dateTimeRenderOption", Label: "Date render", Kind: node.PropertyOptions, Default: "FORMATTED_STRING",
						Options: []node.PropertyOption{
							{Label: "Formatted text", Value: "FORMATTED_STRING"},
							{Label: "Serial number", Value: "SERIAL_NUMBER"},
						},
					},
				},
			},
			pollTimesProperty(),
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     GoogleSheetsTriggerExecutorID,
		ValidateNew:    validatePollTimes,
		Validate:       validateGoogleSheetsTriggerConfiguration,
	}
}

// literal reads a fixed string parameter. An expression marker reads as empty,
// because it cannot be judged before there is an item to evaluate it against.
func sheetsLiteral(parameters map[string]any, key string) string {
	value, _ := parameters[key].(string)
	return strings.TrimSpace(value)
}

func validateGoogleSheetsConfiguration(n workflow.Node) error {
	if authentication := sheetsLiteral(n.Parameters, "authentication"); authentication != "" &&
		authentication != SheetsAuthOAuth2 && authentication != SheetsAuthServiceAccount {
		return fmt.Errorf("authentication %q is not supported: Google Sheets signs in with OAuth2 (oAuth2) "+
			"or a service account (serviceAccount)", authentication)
	}
	resource := sheetsLiteral(n.Parameters, "resource")
	operation := sheetsLiteral(n.Parameters, "operation")
	_, operationIsExpression := n.Parameters["operation"].(map[string]any)
	switch resource {
	case "", SheetsResourceSheet:
		resource = SheetsResourceSheet
		switch operation {
		case "", SheetsOperationRead, SheetsOperationAppend, SheetsOperationAppendOrUpdate,
			SheetsOperationUpdate, SheetsOperationDelete, SheetsOperationClear, SheetsOperationCreate, SheetsOperationRemove:
		default:
			if !operationIsExpression {
				return fmt.Errorf("operation %q is not supported on a sheet: use read, append, appendOrUpdate, update, delete, clear, create or remove", operation)
			}
		}
	case SheetsResourceSpreadsheet:
		switch operation {
		case "":
			// n8n's default for a spreadsheet is create.
			operation = SheetsOperationCreate
		case SheetsOperationCreate, SheetsOperationDeleteSpreadsheet:
		default:
			if !operationIsExpression {
				return fmt.Errorf("operation %q is not supported on a spreadsheet: use create or deleteSpreadsheet", operation)
			}
		}
	default:
		if _, isExpression := n.Parameters["resource"].(map[string]any); !isExpression {
			return fmt.Errorf("resource %q is not supported: use sheet (the tabs and rows of a spreadsheet) or spreadsheet", resource)
		}
	}
	creatingSpreadsheet := resource == SheetsResourceSpreadsheet && operation == SheetsOperationCreate
	if !creatingSpreadsheet && !property.LocatorIsSet(n.Parameters["documentId"]) {
		return fmt.Errorf("documentId is not set: choose the spreadsheet, or give its ID or link")
	}
	namesTab := resource == SheetsResourceSheet && operation != SheetsOperationCreate
	if namesTab && !property.LocatorIsSet(n.Parameters["sheetName"]) {
		return fmt.Errorf("sheetName is not set: choose the tab, or give its name or gid")
	}
	if operation == SheetsOperationUpdate || operation == SheetsOperationAppendOrUpdate {
		mapping, _ := property.ReadMapping(n.Parameters["columns"])
		switch len(mapping.MatchingColumns) {
		case 0:
			return fmt.Errorf("%s needs a matching column to find the row: set one in Columns", operation)
		case 1:
		default:
			return fmt.Errorf("%s matches rows on exactly one matching column, and %d are set", operation, len(mapping.MatchingColumns))
		}
	}
	return nil
}

func validateGoogleSheetsTriggerConfiguration(n workflow.Node) error {
	if authentication := sheetsLiteral(n.Parameters, "authentication"); authentication != "" &&
		authentication != SheetsAuthTriggerOAuth2 && authentication != SheetsAuthServiceAccount {
		return fmt.Errorf("authentication %q is not supported: the Google Sheets Trigger signs in with OAuth2 (triggerOAuth2) "+
			"or a service account (serviceAccount)", authentication)
	}
	switch event := sheetsLiteral(n.Parameters, "event"); event {
	case "", SheetsEventRowAdded, SheetsEventRowUpdate, SheetsEventAnyUpdate:
	default:
		return fmt.Errorf("event %q is not supported: use rowAdded, rowUpdate or anyUpdate", event)
	}
	if include := sheetsLiteral(n.Parameters, "includeInOutput"); include != "" && include != "new" {
		return fmt.Errorf("includeInOutput %q is not supported: the trigger does not keep the previous version of a row, so it can only emit the new one", include)
	}
	if !property.LocatorIsSet(n.Parameters["documentId"]) {
		return fmt.Errorf("documentId is not set: choose the spreadsheet, or give its ID or link")
	}
	if !property.LocatorIsSet(n.Parameters["sheetName"]) {
		return fmt.Errorf("sheetName is not set: choose the tab, or give its name or gid")
	}
	return nil
}
