package nodes

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/loadoptions"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Airtable node. Its parameter names, option values and stored shapes are
// those of n8n's Airtable node at version 2, so a workflow imported from n8n
// runs with its parameters as they were written; the importer translates the
// version 1 shape onto this one.
const (
	AirtableExecutorID = "core.airtable"
	AirtableNodeType   = "kilasflow.airtable"
	// AirtableCredentialType is n8n's personal access token credential, under
	// its own name, so an import asks for a credential of the name it names.
	AirtableCredentialType = "airtableTokenApi"

	// airtableAPIBase is the only address the node calls.
	airtableAPIBase = "https://api.airtable.com/v0"
)

// Record operations, using n8n's value strings.
const (
	AirtableOperationCreate = "create"
	AirtableOperationUpsert = "upsert"
	AirtableOperationDelete = "deleteRecord"
	AirtableOperationGet    = "get"
	AirtableOperationSearch = "search"
	AirtableOperationUpdate = "update"
)

// Output layouts of a read record. Nested is Airtable's own shape and n8n's
// from version 2.2; flattened is what n8n's 2 and 2.1 produced, and what an
// import of those versions is set to so the expressions after it still read.
const (
	AirtableLayoutNested    = "nested"
	AirtableLayoutFlattened = "flattened"
)

// airtableOperations are the operations the node runs.
var airtableOperations = map[string]bool{
	AirtableOperationCreate: true, AirtableOperationUpsert: true, AirtableOperationDelete: true,
	AirtableOperationGet: true, AirtableOperationSearch: true, AirtableOperationUpdate: true,
}

// The identifiers Airtable issues: a three-letter kind and fourteen letters
// and digits. A base and a record are always addressed by ID; a table may be
// addressed by ID or by name.
var (
	airtableBaseIDPattern   = regexp.MustCompile(`^app[A-Za-z0-9]{14}$`)
	airtableRecordIDPattern = regexp.MustCompile(`^rec[A-Za-z0-9]{14}$`)
	airtableBaseInURL       = regexp.MustCompile(`airtable\.com/(app[A-Za-z0-9]{14})(?:[/?#]|$)`)
	airtableTableInURL      = regexp.MustCompile(`airtable\.com/app[A-Za-z0-9]{14}/(tbl[A-Za-z0-9]{14})(?:[/?#]|$)`)
	airtableViewInURL       = regexp.MustCompile(`airtable\.com/app[A-Za-z0-9]{14}/tbl[A-Za-z0-9]{14}/(viw[A-Za-z0-9]{14})(?:[/?#]|$)`)
)

func airtableShownFor(operations ...string) []node.VisibilityCondition {
	conditions := make([]node.VisibilityCondition, 0, len(operations))
	for _, operation := range operations {
		conditions = append(conditions, node.VisibilityCondition{Key: "operation", Equals: operation})
	}
	return conditions
}

func airtableOperationIs(operations ...string) node.Visibility {
	values := make([]any, 0, len(operations))
	for _, operation := range operations {
		values = append(values, operation)
	}
	return node.Visibility{Show: []node.Condition{{Key: "operation", Values: values}}}
}

func airtableNode() node.Definition {
	writes := []string{AirtableOperationCreate, AirtableOperationUpsert, AirtableOperationUpdate}
	return node.Definition{
		Type:        AirtableNodeType,
		Version:     workflow.V(1),
		DisplayName: "Airtable",
		Description: "Creates, updates, upserts, deletes, gets and searches the records of an Airtable table, " +
			"signing in with a personal access token. Writes go ten records to a request, as Airtable allows. " +
			"Attachments are not downloaded, and bases and tables themselves are not changed.",
		Category:    "Database",
		Group:       []node.NodeGroup{node.GroupInput},
		Icon:        &node.NodeIcon{Light: "builtin:archive"},
		IconColor:   "#18bfff",
		Subtitle:    "{{ $parameter.operation }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Credentials: []node.CredentialRequirement{{Type: AirtableCredentialType, Required: true}},
		Parameters: []node.PropertyDefinition{
			{
				Key: "authentication", Label: "Authentication", Kind: node.PropertyOptions, Default: AirtableCredentialType,
				Options: []node.PropertyOption{{Label: "Access token", Value: AirtableCredentialType}},
			},
			{
				Key: "resource", Label: "Resource", Kind: node.PropertyOptions, Default: "record",
				Options: []node.PropertyOption{{Label: "Record", Value: "record"}},
			},
			{
				Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: AirtableOperationGet,
				Options: []node.PropertyOption{
					{Label: "Create", Value: AirtableOperationCreate},
					{Label: "Create or update", Value: AirtableOperationUpsert},
					{Label: "Delete", Value: AirtableOperationDelete},
					{Label: "Get", Value: AirtableOperationGet},
					{Label: "Search", Value: AirtableOperationSearch},
					{Label: "Update", Value: AirtableOperationUpdate},
				},
			},
			{
				Key: "base", Label: "Base", Kind: node.PropertyResourceLocator, Required: true,
				Description: "The base the table is in.",
				Modes: []node.PropertyMode{
					{
						Name: "list", Label: "From list", Kind: node.PropertyOptions, Placeholder: "Choose…",
						LoadOptions: &node.OptionsLoader{
							Source: property.LoaderInternal, Name: loadoptions.AirtableBasesLoader, CredentialType: AirtableCredentialType,
						},
					},
					{
						Name: "url", Label: "By URL", Kind: node.PropertyString,
						Placeholder: "https://airtable.com/appXXXXXXXXXXXXXX/…",
						Pattern:     `^https://airtable\.com/app[A-Za-z0-9]{14}`,
						PatternHint: "Use a link to the base, https://airtable.com/app…",
					},
					{
						Name: "id", Label: "By ID", Kind: node.PropertyString, Placeholder: "appXXXXXXXXXXXXXX",
						Pattern:     `^app[A-Za-z0-9]{14}$`,
						PatternHint: "A base ID starts with app and has 17 characters",
					},
				},
			},
			{
				Key: "table", Label: "Table", Kind: node.PropertyResourceLocator, Required: true,
				Description: "The table, by ID or by name.",
				Modes: []node.PropertyMode{
					{
						Name: "list", Label: "From list", Kind: node.PropertyOptions, Placeholder: "Choose…",
						LoadOptions: &node.OptionsLoader{
							Source: property.LoaderInternal, Name: loadoptions.AirtableTablesLoader, CredentialType: AirtableCredentialType,
							DependsOn: []string{"base"},
						},
					},
					{
						Name: "url", Label: "By URL", Kind: node.PropertyString,
						Placeholder: "https://airtable.com/appXXXXXXXXXXXXXX/tblXXXXXXXXXXXXXX/…",
						Pattern:     `^https://airtable\.com/app[A-Za-z0-9]{14}/tbl[A-Za-z0-9]{14}`,
						PatternHint: "Use a link to the table, https://airtable.com/app…/tbl…",
					},
					{Name: "id", Label: "By ID or name", Kind: node.PropertyString, Placeholder: "tblXXXXXXXXXXXXXX or Contacts"},
				},
			},
			{
				Key: "columns", Label: "Columns", Kind: node.PropertyResourceMapper,
				Mapper: &node.ResourceMapperDeclaration{
					Schema: &node.OptionsLoader{
						Source: property.LoaderInternal, Name: loadoptions.AirtableColumnsLoader,
						CredentialType: AirtableCredentialType,
						DependsOn:      []string{"base", "table", "operation"},
					},
					SupportsAutoMap: true,
					ValuesLabel:     "Values to send",
				},
				Description: "What goes into each field. Automatic sends the incoming item's fields by name; manual sets each field. " +
					"Update and Create or update find the record by the matching columns: id addresses a record directly, " +
					"and any other column is matched against the table's values.",
				VisibleWhen: airtableShownFor(writes...),
			},
			{
				Key: "id", Label: "Record ID", Kind: node.PropertyString, Required: true,
				Description: "The record's ID, which starts with rec.",
				VisibleWhen: airtableShownFor(AirtableOperationGet, AirtableOperationDelete),
			},
			{
				Key: "filterByFormula", Label: "Filter by formula", Kind: node.PropertyString,
				Description: "An Airtable formula, such as NOT({Status} = 'Done'); a record is returned when it evaluates to something other than 0, false, empty or an error. Empty returns every record.",
				VisibleWhen: airtableShownFor(AirtableOperationSearch),
			},
			{
				Key: "returnAll", Label: "Return all", Kind: node.PropertyBoolean, Default: true,
				Description: "Read every matching record, a page of a hundred at a time.",
				VisibleWhen: airtableShownFor(AirtableOperationSearch),
			},
			{
				Key: "limit", Label: "Limit", Kind: node.PropertyNumber, Default: 100,
				Description: "The most records to return.",
				DisplayOptions: node.Visibility{Show: []node.Condition{
					{Key: "operation", Values: []any{AirtableOperationSearch}},
					{Key: "returnAll", Values: []any{false}},
				}},
			},
			{
				Key: "sort", Label: "Sort", Kind: node.PropertyFixedCollection,
				TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add sort rule"},
				Groups: []node.PropertyGroup{{
					Key: "property", Label: "Property",
					Fields: []node.PropertyDefinition{
						{Key: "field", Label: "Field", Kind: node.PropertyString, Description: "The field to sort on, by name."},
						{
							Key: "direction", Label: "Direction", Kind: node.PropertyOptions, Default: "asc",
							Options: []node.PropertyOption{{Label: "Ascending", Value: "asc"}, {Label: "Descending", Value: "desc"}},
						},
					},
				}},
				VisibleWhen: airtableShownFor(AirtableOperationSearch),
			},
			{
				Key: "outputLayout", Label: "Output layout", Kind: node.PropertyOptions, Default: AirtableLayoutNested,
				Options: []node.PropertyOption{
					{Label: "Fields under fields", Value: AirtableLayoutNested},
					{Label: "Fields beside id", Value: AirtableLayoutFlattened},
				},
				Description: "Under fields gives each record as Airtable does, {id, createdTime, fields}. Beside id puts the fields " +
					"next to id and createdTime; a field named id or createdTime then replaces the record's own.",
				VisibleWhen: airtableShownFor(AirtableOperationGet, AirtableOperationSearch),
			},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				VisibleWhen: airtableShownFor(append(writes, AirtableOperationSearch)...),
				Fields: []node.PropertyDefinition{
					{
						Key: "typecast", Label: "Typecast", Kind: node.PropertyBoolean, Default: false,
						Description:    "Let Airtable convert text into the field's type, such as a linked record's name or a new select option.",
						DisplayOptions: airtableOperationIs(writes...),
					},
					{
						Key: "ignoreFields", Label: "Ignore fields from input", Kind: node.PropertyString,
						TypeOptions:    &node.TypeOptions{FieldNames: node.FieldNamesList},
						Description:    "Comma-separated fields of the incoming item not to send, when the columns are mapped automatically. `address.city` leaves out one inside another.",
						DisplayOptions: airtableOperationIs(writes...),
					},
					{
						Key: "updateAllMatches", Label: "Update all matches", Kind: node.PropertyBoolean, Default: false,
						Description:    "Update every record the matching columns find, not only the first.",
						DisplayOptions: airtableOperationIs(AirtableOperationUpdate, AirtableOperationUpsert),
					},
					{
						Key: "fields", Label: "Output fields", Kind: node.PropertyMultiOptions,
						LoadOptions: &node.OptionsLoader{
							Source: property.LoaderInternal, Name: loadoptions.AirtableFieldsLoader,
							CredentialType: AirtableCredentialType, DependsOn: []string{"base", "table"},
						},
						Description:    "Only these fields in each record. Empty returns every field.",
						DisplayOptions: airtableOperationIs(AirtableOperationSearch),
					},
					{
						Key: "view", Label: "View", Kind: node.PropertyResourceLocator,
						Description: "Return the records in this view, filtered and sorted as it is.",
						Modes: []node.PropertyMode{
							{Name: "id", Label: "By ID or name", Kind: node.PropertyString, Placeholder: "viwXXXXXXXXXXXXXX or Grid view"},
							{
								Name: "url", Label: "By URL", Kind: node.PropertyString,
								Placeholder: "https://airtable.com/app…/tbl…/viw…",
								Pattern:     `^https://airtable\.com/app[A-Za-z0-9]{14}/tbl[A-Za-z0-9]{14}/viw[A-Za-z0-9]{14}`,
								PatternHint: "Use a link to the view, https://airtable.com/app…/tbl…/viw…",
							},
						},
						DisplayOptions: airtableOperationIs(AirtableOperationSearch),
					},
				},
			},
		},
		// Writes are sent ten records to a request across the items, so the
		// executor sees the whole batch and reports each item's outcome.
		WholeBatch:     true,
		SharedSettings: sharedSettings(),
		ExecutorID:     AirtableExecutorID,
		Validate:       validateAirtable,
	}
}

// airtableLiteral reads a fixed string parameter, or "" for an expression or
// an absent one, which cannot be judged before an item resolves it.
func airtableLiteral(parameters map[string]any, key string) string {
	value, _ := parameters[key].(string)
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, "=") || strings.Contains(value, "{{") {
		return ""
	}
	return value
}

// airtableExpression is a value an item resolves: the expression object, or
// text in n8n's spelling of one.
func airtableExpression(value any) bool {
	if property.ExpressionMarker(value) {
		return true
	}
	text, ok := value.(string)
	text = strings.TrimSpace(text)
	return ok && (strings.HasPrefix(text, "=") || strings.Contains(text, "{{"))
}

func validateAirtable(n workflow.Node) error {
	if authentication := airtableLiteral(n.Parameters, "authentication"); authentication != "" && authentication != AirtableCredentialType {
		return airtableAuthenticationRefusal(authentication)
	}
	if resource := airtableLiteral(n.Parameters, "resource"); resource != "" && resource != "record" {
		return fmt.Errorf("resource %q is not supported: this node works on the records of a table, not on bases or table schemas", resource)
	}
	operation := airtableLiteral(n.Parameters, "operation")
	if operation != "" && !airtableOperations[operation] {
		return fmt.Errorf("operation %q is not supported: use create, upsert, update, deleteRecord, get or search", operation)
	}
	if !property.LocatorIsSet(n.Parameters["base"]) {
		return fmt.Errorf("base is not set: choose the base, or give its ID or link")
	}
	if !property.LocatorIsSet(n.Parameters["table"]) {
		return fmt.Errorf("table is not set: choose the table, or give its ID or name")
	}
	if operation == AirtableOperationUpdate || operation == AirtableOperationUpsert {
		if mapping, ok := property.ReadMapping(n.Parameters["columns"]); ok && len(mapping.MatchingColumns) == 0 {
			return fmt.Errorf("%s finds records by the columns to match on, and none is set: choose id or another column in Columns", operation)
		}
	}
	if options, _ := n.Parameters["options"].(map[string]any); options != nil {
		// An expression is judged when it resolves, by the executor.
		if download, present := options["downloadFields"]; present && !airtableExpression(download) && len(stringList(download)) > 0 {
			return fmt.Errorf("options.downloadFields is not supported: this node does not download attachments; " +
				"each attachment's url is in the record, for an HTTP Request node to fetch")
		}
	}
	return nil
}

// airtableAuthenticationRefusal explains an authentication this node does not
// sign in with.
func airtableAuthenticationRefusal(authentication string) error {
	switch authentication {
	case "airtableApi":
		return fmt.Errorf("authentication airtableApi is not supported: Airtable retired API keys. " +
			"Create a personal access token, attach it as an Airtable Personal Access Token credential and set Authentication to Access token")
	case "airtableOAuth2Api":
		return fmt.Errorf("authentication airtableOAuth2Api is not supported: this node signs in with a personal access token. " +
			"Attach an Airtable Personal Access Token credential and set Authentication to Access token")
	default:
		return fmt.Errorf("authentication %q is not supported: set it to Access token (airtableTokenApi)", authentication)
	}
}
