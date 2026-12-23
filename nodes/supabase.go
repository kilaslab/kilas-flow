package nodes

import (
	"fmt"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/loadoptions"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Supabase node: the rows of a table in a Supabase project, through the
// project's REST API (PostgREST). It signs with the project's key, from the
// supabaseApi credential the Supabase Vector Store uses, or read from the
// Supabase account a supabaseOAuth2Api credential is connected to
// (supabase_oauth.go). Either way the key is only ever sent to the project's
// own host. Parameter names, option values and collection shapes
// are those of n8n's Supabase node at version 1, so an imported workflow runs
// with its parameters as they were written.
const (
	SupabaseExecutorID = "core.supabase"
	SupabaseNodeType   = "kilasflow.supabase"
	// SupabaseSecretKey signs in with the project URL and a service role or
	// secret key in a supabaseApi credential.
	SupabaseSecretKey = "secretKey"
	// SupabaseOAuth2 signs in with a connected Supabase account in a
	// supabaseOAuth2Api credential, on the project projectRef names.
	SupabaseOAuth2 = "oAuth2"
	// SupabaseOAuthCredentialType is the credential of SupabaseOAuth2.
	SupabaseOAuthCredentialType = credentials.SupabaseOAuthType
	// SupabaseResourceRow is the node's one resource.
	SupabaseResourceRow = "row"
	// SupabaseDefaultLimit is n8n's limit for a Get Many whose node leaves
	// it out.
	SupabaseDefaultLimit = 50
)

// The filter modes, the match types and the two ways to send a row, by n8n's
// value strings.
const (
	SupabaseFilterNone   = "none"
	SupabaseFilterManual = "manual"
	SupabaseFilterString = "string"

	SupabaseMatchAny = "anyFilter"
	SupabaseMatchAll = "allFilters"

	SupabaseAutoMap     = "autoMapInputData"
	SupabaseDefineBelow = "defineBelow"
)

// supabaseOperations are the row operations, the first being the one n8n
// runs when the export leaves the operation out.
var supabaseOperations = []string{"create", "delete", "get", "getAll", "update"}

// SupabaseDefaultOperation is the operation n8n runs for a node whose
// operation is left out.
const SupabaseDefaultOperation = "create"

// supabaseConditions maps each condition of a built filter to the PostgREST
// operator it sends; fullText sends its search function instead.
var supabaseConditions = map[string]string{
	"eq": "eq", "neq": "neq", "gt": "gt", "gte": "gte", "lt": "lt", "lte": "lte",
	"like": "like", "ilike": "ilike", "is": "is", "fullText": "",
}

// supabaseSearchFunctions are the full-text operators, by the PostgreSQL
// function each stands for.
var supabaseSearchFunctions = map[string]string{
	"fts": "to_tsquery", "plfts": "plainto_tsquery", "phfts": "phraseto_tsquery", "wfts": "websearch_to_tsquery",
}

// supabaseIsValues are what the is condition compares with.
var supabaseIsValues = map[string]bool{"null": true, "not_null": true, "true": true, "false": true, "unknown": true}

// SupabaseSupports reports whether the node runs an authentication, resource
// and operation. The importer asks before it maps a node here.
func SupabaseSupports(authentication, resource, operation string) bool {
	if (authentication != SupabaseSecretKey && authentication != SupabaseOAuth2) || resource != SupabaseResourceRow {
		return false
	}
	for _, known := range supabaseOperations {
		if known == operation {
			return true
		}
	}
	return false
}

// SupabaseKnowsCondition and SupabaseKnowsSearchFunction report a built
// filter's condition and full-text function the node sends.
func SupabaseKnowsCondition(condition string) bool {
	_, known := supabaseConditions[condition]
	return known
}

func SupabaseKnowsSearchFunction(function string) bool {
	_, known := supabaseSearchFunctions[function]
	return known
}

// SupabaseFilterModes lists the filter modes an operation takes, or nil for
// one that takes none (Create, and Get, whose conditions always match with
// equals).
func SupabaseFilterModes(operation string) []string {
	switch operation {
	case "getAll":
		return []string{SupabaseFilterNone, SupabaseFilterManual, SupabaseFilterString}
	case "delete", "update":
		return []string{SupabaseFilterManual, SupabaseFilterString}
	}
	return nil
}

// SupabaseSendsRow reports the operations that write a row's columns.
func SupabaseSendsRow(operation string) bool {
	return operation == "create" || operation == "update"
}

// supabaseMaxTableName is PostgreSQL's longest identifier, in bytes.
const supabaseMaxTableName = 63

// SupabaseTableProblem says why a table name cannot be sent, or "" when it
// can. The name is read trimmed, and goes into the request path as one escaped segment, so it may
// hold anything PostgreSQL allows in a quoted name (capitals, spaces, dashes,
// non-ASCII letters) but nothing that could leave that segment: no slash,
// backslash, question mark, hash or percent sign, no control character, and
// not "." or "..".
func SupabaseTableProblem(name string) string {
	switch {
	case strings.TrimSpace(name) == "":
		return "the table name is empty"
	case !utf8.ValidString(name):
		return "the table name is not valid UTF-8"
	case len(name) > supabaseMaxTableName:
		return fmt.Sprintf("the table name is %d bytes long, and PostgreSQL names are at most %d", len(name), supabaseMaxTableName)
	case name == "." || name == "..":
		return fmt.Sprintf("%q is not a table name", name)
	case strings.ContainsAny(name, `/\?#%`):
		return fmt.Sprintf("the table name %q holds a character (/ \\ ? # %%) that would leave the table's address", name)
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return fmt.Sprintf("the table name %q holds a control character", name)
		}
	}
	return ""
}

// supabaseShown is a rule that shows a property for some operations.
func supabaseShown(operations ...string) node.Visibility {
	values := make([]any, 0, len(operations))
	for _, operation := range operations {
		values = append(values, operation)
	}
	return node.Visibility{Show: []node.Condition{{Key: "operation", Values: values}}}
}

// supabaseShownWith shows a property for some operations when another
// parameter holds one of some values.
func supabaseShownWith(operations []string, key string, values ...any) node.Visibility {
	visibility := supabaseShown(operations...)
	visibility.Show = append(visibility.Show, node.Condition{Key: key, Values: values})
	return visibility
}

func supabaseNode() node.Definition {
	filtered := []string{"delete", "getAll", "update"}
	writes := []string{"create", "update"}
	conditionOptions := []node.PropertyOption{
		{Label: "Equals", Value: "eq"}, {Label: "Not Equals", Value: "neq"},
		{Label: "Greater Than", Value: "gt"}, {Label: "Greater Than or Equal", Value: "gte"},
		{Label: "Less Than", Value: "lt"}, {Label: "Less Than or Equal", Value: "lte"},
		{Label: "LIKE", Value: "like"}, {Label: "ILIKE (case-insensitive)", Value: "ilike"},
		{Label: "Is", Value: "is"}, {Label: "Full-Text", Value: "fullText"},
	}
	parameters := []node.PropertyDefinition{
		{
			Key: "authentication", Label: "Authentication", Kind: node.PropertyOptions, Default: SupabaseSecretKey,
			Options: []node.PropertyOption{{Label: "Secret Key", Value: SupabaseSecretKey}, {Label: "OAuth2", Value: SupabaseOAuth2}},
			Description: "The project URL and a service role or secret key in a Supabase credential, or a Supabase account signed in " +
				"with Connect, whose projects you choose from.",
		},
		{
			// Not marked required: the mark would also hold for an authentication
			// given by an expression, which may well say Secret Key.
			// validateSupabase asks for it.
			Key: "projectRef", Label: "Project", Kind: node.PropertyOptions,
			Description: "Required with OAuth2: the project to work in, one the connected account can see. An expression gives the project's reference, the " +
				"20 letters and digits before .supabase.co in its URL.",
			LoadOptions: &node.OptionsLoader{
				Source: property.LoaderInternal, Name: loadoptions.SupabaseProjectsLoader, CredentialType: SupabaseOAuthCredentialType,
			},
			DisplayOptions: node.Visibility{Show: []node.Condition{{Key: "authentication", Values: []any{SupabaseOAuth2}}}},
		},
		{
			Key: "resource", Label: "Resource", Kind: node.PropertyOptions, Default: SupabaseResourceRow,
			Options: []node.PropertyOption{{Label: "Row", Value: SupabaseResourceRow}},
		},
		{
			Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: SupabaseDefaultOperation,
			Options: []node.PropertyOption{
				{Label: "Create", Value: "create"}, {Label: "Delete", Value: "delete"}, {Label: "Get", Value: "get"},
				{Label: "Get Many", Value: "getAll"}, {Label: "Update", Value: "update"},
			},
		},
		{
			Key: "useCustomSchema", Label: "Use Custom Schema", Kind: node.PropertyBoolean, Default: false,
			Description: "Work in a schema other than public. The schema must be exposed in the project's API settings.",
		},
		{
			Key: "schema", Label: "Schema", Kind: node.PropertyString, Default: "public",
			Description:    "The schema the table is in, sent as Accept-Profile on a read and Content-Profile on a write.",
			DisplayOptions: node.Visibility{Show: []node.Condition{{Key: "useCustomSchema", Values: []any{true}}}},
		},
		{
			Key: "tableId", Label: "Table Name", Kind: node.PropertyString, Required: true,
			Description: "The table (or view) to work on, by its name as PostgreSQL has it, capitals included. An expression is read for each item.",
		},
		{
			Key: "filterType", Label: "Filter", Kind: node.PropertyOptions, Default: SupabaseFilterManual,
			Options: []node.PropertyOption{
				{Label: "None (Get Many only)", Value: SupabaseFilterNone},
				{Label: "Build Manually", Value: SupabaseFilterManual},
				{Label: "String", Value: SupabaseFilterString},
			},
			Description:    "Which rows to work on. Update and Delete need a filter: an empty one would change every row, so it is refused.",
			DisplayOptions: supabaseShown(filtered...),
		},
		{
			Key: "matchType", Label: "Must Match", Kind: node.PropertyOptions, Default: SupabaseMatchAny,
			Options: []node.PropertyOption{
				{Label: "Any Condition", Value: SupabaseMatchAny}, {Label: "All Conditions", Value: SupabaseMatchAll},
			},
			DisplayOptions: supabaseShownWith(filtered, "filterType", SupabaseFilterManual),
		},
		{
			Key: "filters", Label: "Conditions", Kind: node.PropertyFixedCollection,
			TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add condition"},
			Description: "For Get, the columns that identify the row, each matched with Equals. For the others, the conditions a row must meet.",
			Groups: []node.PropertyGroup{{
				Key: "conditions", Label: "Condition",
				Fields: []node.PropertyDefinition{
					{Key: "keyName", Label: "Column", Kind: node.PropertyString, Default: "", Description: "The column's name."},
					{
						Key: "condition", Label: "Condition", Kind: node.PropertyOptions, Default: "eq", Options: conditionOptions, Required: true,
						Description: "How the column is compared with the value. Get reads Equals only. In LIKE and ILIKE, * and % both match any text. " +
							"Is takes null, not_null, true, false or unknown.",
					},
					{
						Key: "searchFunction", Label: "Search Function", Kind: node.PropertyOptions, Default: "fts", Required: true,
						Description: "In order: PostgreSQL's to_tsquery, plainto_tsquery, phraseto_tsquery and websearch_to_tsquery.",
						Options: []node.PropertyOption{
							{Label: "Search terms with operators", Value: "fts"}, {Label: "Every word", Value: "plfts"},
							{Label: "Exact phrase", Value: "phfts"}, {Label: "As a web search", Value: "wfts"},
						},
						DisplayOptions: node.Visibility{Show: []node.Condition{{Key: "condition", Values: []any{"fullText"}}}},
					},
					{Key: "keyValue", Label: "Value", Kind: node.PropertyString, Default: "", Description: "Sent as written; quoted for PostgREST where it needs to be."},
				},
			}},
			DisplayOptions: node.Visibility{
				Show: []node.Condition{{Key: "operation", Values: []any{"delete", "get", "getAll", "update"}}},
				Hide: []node.Condition{{Key: "filterType", Values: []any{SupabaseFilterNone, SupabaseFilterString}}},
			},
		},
		{
			Key: "filterString", Label: "Filters (String)", Kind: node.PropertyString, Default: "",
			Description: "PostgREST filters as query parameters, such as name=eq.Ada&age=gte.18 or or=(a.eq.1,b.eq.2). Write values as text; " +
				"they are encoded for you. $1, $2 and so on stand for the parameters below.",
			DisplayOptions: supabaseShownWith(filtered, "filterType", SupabaseFilterString),
		},
		{
			Key: "filterStringParameters", Label: "Filters (String) Parameters", Kind: node.PropertyFixedCollection,
			TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add parameter"},
			Description: "Values for $1, $2 and so on in the filter string, encoded as values so that they cannot add a filter. " +
				"A parameter goes where a value goes: after an operator (name=eq.$1), after a condition's operator inside or=(...) or and=(...), " +
				"or in an in list; one put anywhere else is refused. One used inside parentheses is also quoted.",
			Groups: []node.PropertyGroup{{
				Key: "values", Label: "Parameter",
				Fields: []node.PropertyDefinition{{Key: "value", Label: "Value", Kind: node.PropertyString, Default: ""}},
			}},
			DisplayOptions: supabaseShownWith(filtered, "filterType", SupabaseFilterString),
		},
		{
			Key: "dataToSend", Label: "Data to Send", Kind: node.PropertyOptions, Default: SupabaseDefineBelow,
			Options: []node.PropertyOption{
				{Label: "Auto-Map Input Data to Columns", Value: SupabaseAutoMap},
				{Label: "Define Below for Each Column", Value: SupabaseDefineBelow},
			},
			Description:    "Auto-map sends each of the item's fields as the column of the same name.",
			DisplayOptions: supabaseShown(writes...),
		},
		{
			Key: "inputsToIgnore", Label: "Inputs to Ignore", Kind: node.PropertyString, Default: "",
			Description:    "The item's fields not to send, separated by commas. Empty sends them all.",
			DisplayOptions: supabaseShownWith(writes, "dataToSend", SupabaseAutoMap),
		},
		{
			Key: "fieldsUi", Label: "Fields to Send", Kind: node.PropertyFixedCollection,
			TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add field to send"},
			Groups: []node.PropertyGroup{{
				Key: "fieldValues", Label: "Field",
				Fields: []node.PropertyDefinition{
					{Key: "fieldId", Label: "Column", Kind: node.PropertyString, Default: ""},
					{Key: "fieldValue", Label: "Value", Kind: node.PropertyString, Default: "", Description: "An expression's value is sent with its type: a number, a list or an object for a json column."},
				},
			}},
			DisplayOptions: supabaseShownWith(writes, "dataToSend", SupabaseDefineBelow),
		},
		{
			Key: "returnAll", Label: "Return All", Kind: node.PropertyBoolean, Default: false,
			Description:    fmt.Sprintf("Read every row, a thousand to a request, instead of stopping at the limit. A read stops with an error past %d rows.", supabaseMaxRows),
			DisplayOptions: supabaseShown("getAll"),
		},
		{
			Key: "limit", Label: "Limit", Kind: node.PropertyNumber, Default: SupabaseDefaultLimit,
			Description:    "The most rows to return.",
			DisplayOptions: supabaseShownWith([]string{"getAll"}, "returnAll", false),
		},
		{
			Key: "orderBy", Label: "Order By", Kind: node.PropertyString, Default: "",
			Description: "PostgREST's order, such as id or created_at.desc,id. Set one when reading more than a page, or rows " +
				"may repeat or go missing between pages.",
			DisplayOptions: supabaseShown("getAll"),
		},
	}

	return node.Definition{
		Type:        SupabaseNodeType,
		Version:     workflow.V(1),
		DisplayName: "Supabase",
		Description: "Creates, reads, updates and deletes rows in a table of your Supabase project through its REST API, " +
			"with filters built from conditions or written as PostgREST query parameters.",
		Category:  "Database",
		Group:     []node.NodeGroup{node.GroupInput},
		Icon:      &node.NodeIcon{Light: "builtin:table-properties"},
		IconColor: "#3ecf8e",
		Subtitle:  "{{ $parameter.operation }}: {{ $parameter.resource }}",
		Inputs:    mainInput(),
		Outputs:   mainOutput(),
		Credentials: []node.CredentialRequirement{
			{Type: SupabaseCredentialType, Required: true, OnlyWhenFixed: true, VisibleWhen: []node.VisibilityCondition{{Key: "authentication", Equals: SupabaseSecretKey}}},
			{Type: SupabaseOAuthCredentialType, Required: true, OnlyWhenFixed: true, VisibleWhen: []node.VisibilityCondition{{Key: "authentication", Equals: SupabaseOAuth2}}},
		},
		Parameters:     parameters,
		SharedSettings: sharedSettings(),
		ExecutorID:     SupabaseExecutorID,
		Validate:       validateSupabase,
	}
}

// validateSupabase refuses at save time what the run would refuse, for the
// parts written as fixed values: an expression is judged when it runs.
func validateSupabase(n workflow.Node) error {
	parameters := n.Parameters
	if authentication, literal := wordPressLiteral(parameters, "authentication", SupabaseSecretKey); literal {
		switch authentication {
		case SupabaseSecretKey:
		case SupabaseOAuth2:
			if supabaseBlankValue(parameters["projectRef"]) {
				return fmt.Errorf("projectRef is required: choose the Supabase project to work in")
			}
			if ref, literal := wordPressLiteral(parameters, "projectRef", ""); literal {
				if _, err := credentials.SupabaseProjectURL(ref); err != nil {
					return fmt.Errorf("projectRef: %w", err)
				}
			}
		default:
			return unsupportedSupabaseAuthentication(authentication)
		}
	} else if strings.TrimSpace(n.Credentials[SupabaseCredentialType]) == "" && strings.TrimSpace(n.Credentials[SupabaseOAuthCredentialType]) == "" {
		// Which of the two it needs is known when it runs; that it needs one is
		// known now.
		return fmt.Errorf("authentication is an expression: attach the credential it chooses, supabaseApi for secretKey or supabaseOAuth2Api for oAuth2")
	}
	if resource, literal := wordPressLiteral(parameters, "resource", SupabaseResourceRow); literal && resource != SupabaseResourceRow {
		return fmt.Errorf("resource %q is not supported: the node works on rows (row)", resource)
	}
	if supabaseBlankValue(parameters["tableId"]) {
		return fmt.Errorf("tableId is required: name the table to work on")
	}
	if table, literal := wordPressLiteral(parameters, "tableId", ""); literal {
		if problem := SupabaseTableProblem(table); problem != "" {
			return fmt.Errorf("tableId: %s", problem)
		}
	}
	if custom, isBool := parameters["useCustomSchema"].(bool); isBool && custom {
		if schema, literal := wordPressLiteral(parameters, "schema", ""); literal && schema == "" {
			return fmt.Errorf("schema is empty: name the schema, or turn Use Custom Schema off")
		}
	}
	operation, literal := wordPressLiteral(parameters, "operation", SupabaseDefaultOperation)
	if !literal {
		return nil
	}
	if !SupabaseSupports(SupabaseSecretKey, SupabaseResourceRow, operation) {
		return fmt.Errorf("operation %q is not one of the row resource's: use %s", operation, strings.Join(supabaseOperations, ", "))
	}
	if SupabaseSendsRow(operation) {
		if err := validateSupabaseRow(parameters); err != nil {
			return err
		}
	}
	switch operation {
	case "get":
		return validateSupabaseConditions(parameters["filters"], true, true)
	case "getAll":
		if err := validateSupabaseLimit(parameters); err != nil {
			return err
		}
	}
	modes := SupabaseFilterModes(operation)
	if modes == nil {
		return nil
	}
	filterType, literal := wordPressLiteral(parameters, "filterType", SupabaseFilterManual)
	if !literal {
		return nil
	}
	if !supabaseIn(filterType, modes) {
		return fmt.Errorf("filterType %q is not one %s takes: use %s", filterType, operation, strings.Join(modes, ", "))
	}
	switch filterType {
	case SupabaseFilterManual:
		if matchType, literal := wordPressLiteral(parameters, "matchType", SupabaseMatchAny); literal && matchType != SupabaseMatchAny && matchType != SupabaseMatchAll {
			return fmt.Errorf("matchType %q is not supported: use anyFilter or allFilters", matchType)
		}
		return validateSupabaseConditions(parameters["filters"], false, operation != "getAll")
	case SupabaseFilterString:
		if operation != "getAll" && supabaseBlankValue(parameters["filterString"]) {
			return fmt.Errorf("filterString is empty: %s needs a filter, since one with none would change every row of the table", operation)
		}
	}
	return nil
}

func unsupportedSupabaseAuthentication(authentication string) error {
	return fmt.Errorf("authentication %q is not supported: this node signs in with a project URL and secret key (secretKey) in a supabaseApi "+
		"credential, or with a connected Supabase account (oAuth2) in a supabaseOAuth2Api credential", authentication)
}

func validateSupabaseRow(parameters map[string]any) error {
	dataToSend, literal := wordPressLiteral(parameters, "dataToSend", SupabaseDefineBelow)
	if !literal {
		return nil
	}
	switch dataToSend {
	case SupabaseAutoMap:
		return nil
	case SupabaseDefineBelow:
		rows, listed := supabaseCollectionRows(parameters["fieldsUi"], "fieldValues")
		if !listed {
			return nil
		}
		for index, row := range rows {
			if supabaseBlankValue(row["fieldId"]) {
				return fmt.Errorf("fieldsUi: field %d names no column", index+1)
			}
		}
		return nil
	}
	return fmt.Errorf("dataToSend %q is not supported: use autoMapInputData or defineBelow", dataToSend)
}

func validateSupabaseLimit(parameters map[string]any) error {
	if returnAll, isBool := parameters["returnAll"].(bool); isBool && returnAll {
		return nil
	}
	if value, isNumber := parameters["limit"].(float64); isNumber && (value < 1 || value > supabaseMaxRows || value != math.Trunc(value)) {
		return fmt.Errorf("limit must be a whole number between 1 and %d, got %v", supabaseMaxRows, value)
	}
	return nil
}

// validateSupabaseConditions checks the rows of a built filter that are
// written out. equalsOnly is Get's rule; required says the filter needs a row.
func validateSupabaseConditions(raw any, equalsOnly, required bool) error {
	rows, listed := supabaseCollectionRows(raw, "conditions")
	if !listed {
		return nil
	}
	if len(rows) == 0 {
		if required {
			return fmt.Errorf("filters: add at least one condition")
		}
		return nil
	}
	for index, row := range rows {
		if supabaseBlankValue(row["keyName"]) {
			return fmt.Errorf("filters: condition %d names no column", index+1)
		}
		condition, literal := wordPressLiteral(row, "condition", "")
		if !literal {
			continue
		}
		if equalsOnly {
			if condition != "" && condition != "eq" {
				return fmt.Errorf("filters: condition %d is %q, and Get matches each column with equals (eq) only", index+1, condition)
			}
			continue
		}
		if err := supabaseCheckCondition(index, condition, row, false); err != nil {
			return err
		}
		if condition == "is" {
			if value, literal := wordPressLiteral(row, "keyValue", "null"); literal && !supabaseIsValues[strings.ToLower(value)] {
				return fmt.Errorf("filters: condition %d compares with is, which takes null, not_null, true, false or unknown, not %q", index+1, value)
			}
		}
	}
	return nil
}

// supabaseCheckCondition checks one row's condition and, for full text, its
// search function. At save time (resolved false) a search function written
// as an expression is left for the run to judge; at run time every value is
// resolved, and the function must be one of the four whatever its text looks
// like, since it is sent as the operator.
func supabaseCheckCondition(index int, condition string, row map[string]any, resolved bool) error {
	if condition == "" {
		return fmt.Errorf("filters: condition %d has no condition: choose how to compare the column", index+1)
	}
	if !SupabaseKnowsCondition(condition) {
		return fmt.Errorf("filters: condition %d is %q, which is not one of eq, neq, gt, gte, lt, lte, like, ilike, is and fullText", index+1, condition)
	}
	if condition != "fullText" {
		return nil
	}
	var function string
	if resolved {
		function = strings.TrimSpace(textValue(row["searchFunction"], ""))
	} else {
		var literal bool
		if function, literal = wordPressLiteral(row, "searchFunction", ""); !literal {
			return nil
		}
	}
	if function == "" {
		return fmt.Errorf("filters: condition %d is Full-Text but has no search function: choose fts, plfts, phfts or wfts", index+1)
	}
	if !SupabaseKnowsSearchFunction(function) {
		return fmt.Errorf("filters: condition %d searches full text with %q, which is not one of fts, plfts, phfts and wfts", index+1, function)
	}
	return nil
}

// supabaseCollectionRows reads the rows of a fixed collection: {group: [rows]}. listed
// is false for a collection only an item can settle (an expression).
func supabaseCollectionRows(raw any, group string) (rows []map[string]any, listed bool) {
	switch typed := raw.(type) {
	case nil:
		return nil, true
	case map[string]any:
		if property.ExpressionMarker(typed) {
			return nil, false
		}
		inner, present := typed[group]
		if !present || inner == nil {
			return nil, true
		}
		list, isList := inner.([]any)
		if !isList {
			return nil, false
		}
		for _, entry := range list {
			if fields, isMap := entry.(map[string]any); isMap {
				rows = append(rows, fields)
			}
		}
		return rows, true
	}
	return nil, false
}

// supabaseBlankValue is an absent value or blank fixed text. An expression
// is not blank: what it gives is only known per item.
func supabaseBlankValue(value any) bool {
	return wordPressBlank(value)
}

func supabaseIn(value string, list []string) bool {
	for _, entry := range list {
		if entry == value {
			return true
		}
	}
	return false
}
