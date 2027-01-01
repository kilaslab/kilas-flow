package nodes

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/loadoptions"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The datastore node's server-owned bindings.
const (
	DatastoreNodeType   = "kilasflow.datastore"
	DatastoreExecutorID = "core.datastore"
)

// DatastoreVersion is the version the datastore operation set registers at.
var DatastoreVersion = workflow.V(1)

// Datastore resources, using n8n's names so the cascade reads the same.
const (
	datastoreResourceRow   = "row"
	datastoreResourceTable = "table"
)

// Datastore row operations: the seven Row Actions of design-refs shot 26,
// plus Increment, which n8n has no equivalent for and which exists because a
// counter that must not lose writes cannot be built from Get and Update.
const (
	DatastoreOperationInsert      = "insert"
	DatastoreOperationGet         = "get"
	DatastoreOperationUpdate      = "update"
	DatastoreOperationUpsert      = "upsert"
	DatastoreOperationIncrement   = "increment"
	DatastoreOperationDelete      = "delete"
	DatastoreOperationIfExists    = "ifExists"
	DatastoreOperationIfNotExists = "ifNotExists"
)

// Datastore table operations: the five Table Actions of shot 26. The delete
// carries its own value because it shares one option list with the row
// delete, and the update operation is surfaced as Rename, never as a generic
// update.
const (
	DatastoreOperationCreateTable = "create"
	DatastoreOperationListTables  = "list"
	DatastoreOperationRenameTable = "rename"
	DatastoreOperationDeleteTable = "deleteTable"
	DatastoreOperationClearTable  = "clear"
)

func datastoreShownFor(operations ...string) []node.VisibilityCondition {
	conditions := make([]node.VisibilityCondition, 0, len(operations))
	for _, operation := range operations {
		conditions = append(conditions, node.VisibilityCondition{Key: "operation", Equals: operation})
	}
	return conditions
}

func datastoreNode() node.Definition {
	return node.Definition{
		Type:        DatastoreNodeType,
		Version:     DatastoreVersion,
		DisplayName: "Data table",
		Description: "Stores rows in a KilasFlow data table: insert, read, update, upsert, increment and delete without holding a database credential. A filtered update, delete or clear writes in one statement, atomic per row on both drivers: concurrent writers never interleave inside a row, the last writer wins, and nothing takes a row lock. Upsert matched on the id column or on a unique column is one statement (never inserted twice); upsert matched on any other column is read-then-write in no single transaction, so two concurrent upserts against the same filter may both insert. A counter or flag that must not lose writes uses Increment, which adds to a number column in one statement and returns the new value, never Get followed by Update.",
		Category:    "Datastore",
		Group:       []node.NodeGroup{node.GroupInput},
		Icon:        &node.NodeIcon{Light: "builtin:table"},
		IconColor:   "#0e7490",
		Subtitle:    "{{ $parameter.resource }}/{{ $parameter.operation }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Parameters: []node.PropertyDefinition{
			{
				Key: "resource", Label: "Resource", Kind: node.PropertyOptions, Required: true, Default: datastoreResourceRow,
				Options: []node.PropertyOption{
					{Label: "Row", Value: datastoreResourceRow},
					{Label: "Table", Value: datastoreResourceTable},
				},
			},
			{
				Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Required: true, Default: DatastoreOperationInsert,
				Options: offeredBy(operationLists(datastoreOperations), []node.PropertyOption{
					{Label: "Insert", Value: DatastoreOperationInsert},
					{Label: "Get", Value: DatastoreOperationGet},
					{Label: "Update", Value: DatastoreOperationUpdate},
					{Label: "Upsert", Value: DatastoreOperationUpsert},
					{Label: "Increment", Value: DatastoreOperationIncrement},
					{Label: "Delete", Value: DatastoreOperationDelete},
					{Label: "If exists", Value: DatastoreOperationIfExists},
					{Label: "If not exists", Value: DatastoreOperationIfNotExists},
					{Label: "Create", Value: DatastoreOperationCreateTable},
					{Label: "List", Value: DatastoreOperationListTables},
					{Label: "Rename", Value: DatastoreOperationRenameTable},
					{Label: "Delete", Value: DatastoreOperationDeleteTable},
					{Label: "Clear", Value: DatastoreOperationClearTable},
				}),
			},
			{
				Key: "dataTableId", Label: "Data table", Kind: node.PropertyResourceLocator, Required: true,
				Description: "Which data table this acts on.",
				// Creating a table and listing the tables act on no one table, so
				// the field is neither shown nor required there: the validator
				// never asked for it, and a required field it does not need would
				// refuse every such node with nothing chosen.
				DisplayOptions: node.Visibility{Hide: []node.Condition{{
					Key: "operation", Values: []any{DatastoreOperationCreateTable, DatastoreOperationListTables},
				}}},
				Modes: []node.PropertyMode{
					{
						Name: "list", Label: "From list", Kind: node.PropertyOptions, Placeholder: "Choose…",
						LoadOptions: &node.OptionsLoader{
							Source: property.LoaderInternal, Name: loadoptions.DatastoreListLoader,
						},
					},
					{Name: "name", Label: "By name", Kind: node.PropertyString, Placeholder: "Metrics"},
					{Name: "id", Label: "By ID", Kind: node.PropertyString, Placeholder: "datastore_…"},
				},
			},
			{
				Key: "name", Label: "Name", Kind: node.PropertyString,
				Description: "The table's name.",
				VisibleWhen: datastoreShownFor(DatastoreOperationCreateTable, DatastoreOperationRenameTable),
			},
			{
				Key: "columns", Label: "Columns", Kind: node.PropertyResourceMapper,
				Mapper: &node.ResourceMapperDeclaration{
					Schema: &node.OptionsLoader{
						Source: property.LoaderInternal, Name: loadoptions.DatastoreMappingColumnsLoader,
						DependsOn: []string{loadoptions.DatastoreDependency},
					},
					SupportsAutoMap: true,
					MatchesLoosely:  true,
					ValuesLabel:     "Values to send",
				},
				Description: "What goes into each column. Automatic maps incoming fields by name, ignoring case, spaces, underscores and hyphens when only one column fits; manual sets each column. A date without an offset is one of the workflow's time zone.",
				VisibleWhen: datastoreShownFor(DatastoreOperationInsert, DatastoreOperationUpdate, DatastoreOperationUpsert),
			},
			{
				Key: "counterColumn", Label: "Column", Kind: node.PropertyString, Required: true,
				Description: "The number column to add to. A column name, never an expression.",
				VisibleWhen: datastoreShownFor(DatastoreOperationIncrement),
			},
			{
				Key: "amount", Label: "Amount", Kind: node.PropertyNumber, Default: 1,
				Description: "Added in one statement; negative subtracts; an empty cell counts as zero.",
				VisibleWhen: datastoreShownFor(DatastoreOperationIncrement),
			},
			{
				Key: "match", Label: "Must match", Kind: node.PropertyOptions, Default: "any",
				Description: "Whether any or all of the conditions must hold for a row to match.",
				Options: []node.PropertyOption{
					{Label: "Any condition", Value: "any"},
					{Label: "All conditions", Value: "all"},
				},
				VisibleWhen: datastoreShownFor(DatastoreOperationGet, DatastoreOperationUpdate,
					DatastoreOperationUpsert, DatastoreOperationIncrement, DatastoreOperationDelete,
					DatastoreOperationIfExists, DatastoreOperationIfNotExists),
			},
			{
				Key: "filters", Label: "Conditions", Kind: node.PropertyFixedCollection,
				TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add condition"},
				Description: "Which rows this acts on. Column is the column, condition defaults to equals, value supports expressions.",
				Groups:      datastoreConditionGroups(),
				VisibleWhen: datastoreShownFor(DatastoreOperationGet, DatastoreOperationUpdate,
					DatastoreOperationUpsert, DatastoreOperationIncrement, DatastoreOperationDelete,
					DatastoreOperationIfExists, DatastoreOperationIfNotExists),
			},
			datastoreFilterGroupsProperty(2),
			{
				Key: "orderBy", Label: "Order by", Kind: node.PropertyFixedCollection,
				TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add sort key"},
				Description: "The order rows come back in, first key first, at most five. Rows that tie on every key, or with no key, come in id order. An empty cell sorts first ascending and last descending.",
				Groups: []node.PropertyGroup{{
					Key: "values", Label: "Sort key",
					Fields: []node.PropertyDefinition{
						{Key: "keyName", Label: "Column", Kind: node.PropertyString, Required: true, Description: "A column name, never an expression."},
						{Key: "direction", Label: "Direction", Kind: node.PropertyOptions, Default: "asc",
							Options: []node.PropertyOption{
								{Label: "Ascending", Value: "asc"},
								{Label: "Descending", Value: "desc"},
							}},
					},
				}},
				VisibleWhen: datastoreShownFor(DatastoreOperationGet),
			},
			{
				Key: "returnAll", Label: "Return all", Kind: node.PropertyBoolean, Default: false,
				VisibleWhen: datastoreShownFor(DatastoreOperationGet),
			},
			{
				Key: "limitPerInputRow", Label: "Limit per input row", Kind: node.PropertyNumber, Default: 50,
				Description: "How many rows one input item reads at most. An expression that gives 0 reads none.",
				DisplayOptions: node.Visibility{
					Show: []node.Condition{{Key: "operation", Values: []any{DatastoreOperationGet}}},
					Hide: []node.Condition{{Key: "returnAll", Values: []any{true}}},
				},
			},
		},
		SharedSettings: settingsSince020("An Increment by the text 1.500 adds 1.5, and a date without an offset, such as 2026-02-01, is read in UTC and not in the workflow's time zone."),
		ExecutorID:     DatastoreExecutorID,
		Validate:       validateDatastoreConfiguration,
		PortsFor:       datastorePortsFor,
	}
}

// datastoreConditionGroups is the one condition row the conditions panel
// repeats, at the top level and inside every group alike, so a condition
// reads the same wherever it sits.
func datastoreConditionGroups() []node.PropertyGroup {
	return []node.PropertyGroup{{
		Key: "conditions", Label: "Condition",
		Fields: []node.PropertyDefinition{
			{Key: "keyName", Label: "Column", Kind: node.PropertyString, Required: true, Description: "A column name, never an expression."},
			{Key: "condition", Label: "Condition", Kind: node.PropertyOptions, Default: string(datastore.CondEq),
				Options: []node.PropertyOption{
					{Label: "Equals", Value: string(datastore.CondEq)},
					{Label: "Not equals", Value: string(datastore.CondNeq)},
					{Label: "Contains (case-sensitive)", Value: string(datastore.CondLike)},
					{Label: "Contains (case-insensitive)", Value: string(datastore.CondILike)},
					{Label: "Greater than", Value: string(datastore.CondGt)},
					{Label: "Greater than or equal", Value: string(datastore.CondGte)},
					{Label: "Less than", Value: string(datastore.CondLt)},
					{Label: "Less than or equal", Value: string(datastore.CondLte)},
					{Label: "Is empty", Value: string(datastore.CondIsEmpty)},
					{Label: "Is not empty", Value: string(datastore.CondIsNotEmpty)},
				}},
			{Key: "keyValue", Label: "Value", Kind: node.PropertyString, Description: "Supports expressions."},
		},
	}}
}

// datastoreFilterGroupsProperty declares the condition groups at one level
// of nesting, depth counting the top-level panel as 1. Each group is the
// engine's own filter shape — a join, conditions, and groups of its own — so
// the node, the API, the SDK and the datastore tool all compile into one
// datastore.Filter. The declaration stops at the engine's depth cap rather
// than recursing, because a property tree is data the editor renders, and an
// editor cannot offer a level the engine would refuse.
func datastoreFilterGroupsProperty(depth int) node.PropertyDefinition {
	fields := []node.PropertyDefinition{
		{
			Key: "match", Label: "Must match", Kind: node.PropertyOptions, Default: "any",
			Description: "Whether any or all of this group's conditions and groups must hold.",
			Options: []node.PropertyOption{
				{Label: "Any condition", Value: "any"},
				{Label: "All conditions", Value: "all"},
			},
		},
		{
			Key: "filters", Label: "Conditions", Kind: node.PropertyFixedCollection,
			TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add condition"},
			Groups:      datastoreConditionGroups(),
		},
	}
	if depth < datastore.MaxFilterDepth {
		fields = append(fields, datastoreFilterGroupsProperty(depth+1))
	}
	property := node.PropertyDefinition{
		Key: "filterGroups", Label: "Condition groups", Kind: node.PropertyFixedCollection,
		TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add group"},
		Description: "Groups of conditions, each joined to the conditions beside it by that level's Must match, " +
			"for filters that mix any and all, such as status is open and (tier is pro or seats over 10). " +
			fmt.Sprintf("Groups nest up to %d levels, counting the top, and hold at most %d conditions in all.", datastore.MaxFilterDepth, datastore.MaxFilterConditions),
		Groups: []node.PropertyGroup{{Key: "groups", Label: "Group", Fields: fields}},
	}
	if depth == 2 {
		property.VisibleWhen = datastoreShownFor(DatastoreOperationGet, DatastoreOperationUpdate,
			DatastoreOperationUpsert, DatastoreOperationIncrement, DatastoreOperationDelete,
			DatastoreOperationIfExists, DatastoreOperationIfNotExists)
	}
	return property
}

// datastorePortsFor gives the branch operations their second output. Every
// other operation keeps one, so the canvas never shows a fork an insert
// cannot take.
//
// The two ports are named the way the IF node names its branches — `true` for
// the outcome the operation tests for, `false` for the one it does not —
// rather than after the operation's own vocabulary: a port's identity has to
// hold while the label follows the configuration, and `rowFound` would be the
// *first* port for If Exists and the *second* for If Not Exists. Two ports
// sharing one name is what made the second unreachable: the compiler resolves
// a connection's port by name and takes the first match, so every wire landed
// on index 0.
func datastorePortsFor(parameters map[string]any, _ workflow.TypeVersion) ([]workflow.Port, []workflow.Port) {
	switch textValue(parameters["operation"], DatastoreOperationInsert) {
	case DatastoreOperationIfExists:
		return mainInput(), []workflow.Port{
			{Name: "true", DisplayName: "Row found", Kind: workflow.ConnectionMain},
			{Name: "false", DisplayName: "No row", Kind: workflow.ConnectionMain},
		}
	case DatastoreOperationIfNotExists:
		return mainInput(), []workflow.Port{
			{Name: "true", DisplayName: "No row", Kind: workflow.ConnectionMain},
			{Name: "false", DisplayName: "Row found", Kind: workflow.ConnectionMain},
		}
	default:
		return mainInput(), mainOutput()
	}
}

// datastoreRowOperations are the operations that act on rows through the
// table the locator names.
var datastoreRowOperations = map[string]bool{
	DatastoreOperationInsert: true, DatastoreOperationGet: true,
	DatastoreOperationUpdate: true, DatastoreOperationUpsert: true,
	DatastoreOperationIncrement: true, DatastoreOperationDelete: true,
	DatastoreOperationIfExists: true, DatastoreOperationIfNotExists: true,
}

// datastoreTableOperations are the operations that act on tables.
var datastoreTableOperations = map[string]bool{
	DatastoreOperationCreateTable: true, DatastoreOperationListTables: true,
	DatastoreOperationRenameTable: true, DatastoreOperationDeleteTable: true,
	DatastoreOperationClearTable: true,
}

// datastoreOperations are the operations of each resource.
var datastoreOperations = map[string]map[string]bool{
	datastoreResourceRow: datastoreRowOperations, datastoreResourceTable: datastoreTableOperations,
}

// datastoreMatchingOperations need at least one condition: without one the
// operation addresses the whole table, which the management API refuses and
// the node must refuse first. Get without conditions reads the table, which
// is what Return All and the per-row limit are for.
var datastoreMatchingOperations = map[string]bool{
	DatastoreOperationUpdate: true, DatastoreOperationUpsert: true,
	DatastoreOperationIncrement: true, DatastoreOperationDelete: true,
	DatastoreOperationIfExists: true, DatastoreOperationIfNotExists: true,
}

func validateDatastoreConfiguration(n workflow.Node) error {
	resource := textParameter(n.Parameters, "resource")
	if resource == "" {
		resource = datastoreResourceRow
	}
	operation := textParameter(n.Parameters, "operation")
	if operation == "" {
		operation = DatastoreOperationInsert
	}
	switch resource {
	case datastoreResourceRow:
		if !datastoreRowOperations[operation] {
			return fmt.Errorf("operation %q does not act on rows", operation)
		}
	case datastoreResourceTable:
		if !datastoreTableOperations[operation] {
			return fmt.Errorf("operation %q does not act on tables", operation)
		}
	default:
		return fmt.Errorf("resource %q is not supported", resource)
	}
	// Column names are literal-only: the executor resolves the whole
	// parameter tree, so a marker in a column slot would hand an identifier
	// to whoever controls the incoming item. Refused at save, and again at
	// run against the unresolved parameters, which is the only place the
	// marker is still visible.
	if err := refuseDatastoreColumnExpressions(n.Parameters); err != nil {
		return err
	}
	if operation != DatastoreOperationCreateTable && operation != DatastoreOperationListTables {
		if !property.LocatorIsSet(n.Parameters["dataTableId"]) {
			return fmt.Errorf("%s needs a data table", operation)
		}
	}
	// A limit nothing could honour would be replaced at run by a default that
	// nobody chose. Return All hides the field, so what it holds then is unread.
	if limit := n.Parameters["limitPerInputRow"]; operation == DatastoreOperationGet && !isTrue(n.Parameters["returnAll"]) && !unwritten(limit) {
		if _, err := wholeInRange(limit, "limitPerInputRow", 1, math.MaxInt32); err != nil {
			return err
		}
	}
	switch operation {
	case DatastoreOperationCreateTable, DatastoreOperationRenameTable:
		if strings.TrimSpace(textParameter(n.Parameters, "name")) == "" {
			return fmt.Errorf("%s needs a name", operation)
		}
	case DatastoreOperationIncrement:
		// The store refuses a non-number column at run time; a missing
		// column name is refused here, where the operator can still see
		// which parameter is unset.
		if strings.TrimSpace(textParameter(n.Parameters, "counterColumn")) == "" {
			return fmt.Errorf("%s needs a column to add to", operation)
		}
	}
	if datastoreMatchingOperations[operation] {
		conditions, err := datastoreFilterRows(n.Parameters["filters"])
		if err != nil {
			return err
		}
		// A group is refused when it is empty, so any group present holds
		// a condition; the read is for the count alone.
		groups, err := datastoreFilterGroups(n.Parameters["filterGroups"], "filterGroups", 2)
		if err != nil {
			return err
		}
		if len(conditions) == 0 && len(groups) == 0 {
			return fmt.Errorf("%s needs at least one condition; a filterless %s addresses the whole table", operation, operation)
		}
	}
	return nil
}

// refuseDatastoreColumnExpressions refuses expression markers in column-name
// and operator slots: every filter condition's keyName and condition, a
// condition row that is itself a marker (its keyName and condition would then
// come from the incoming item), the increment's counterColumn, a mapper value
// that is itself a marker (its keys likewise), and matching column entries.
// Values stay expression-capable — that is what binding is for — and the
// engine re-checks every resolved name against the catalogue before it is
// quoted, so a literal that names no column still fails.
func refuseDatastoreColumnExpressions(parameters map[string]any) error {
	filters, present := parameters["filters"]
	if present && filters != nil && expression.IsExpression(filters) {
		return fmt.Errorf("filters is built from an expression, and column names cannot be: " +
			"an expression here resolves its column names from the incoming item, so a value " +
			"arriving from a webhook would choose which columns this reads or writes")
	}
	if _, err := datastoreFilterRows(filters); err != nil {
		return err
	}
	if _, err := datastoreFilterGroups(parameters["filterGroups"], "filterGroups", 2); err != nil {
		return err
	}
	if counter, present := parameters["counterColumn"]; present && counter != nil && expression.IsExpression(counter) {
		return fmt.Errorf("counterColumn is built from an expression, and a column name cannot be one: " +
			"an expression here resolves the column name from the incoming item, so a value " +
			"arriving from a webhook would choose which column this writes")
	}
	columns, present := parameters["columns"]
	if present && columns != nil && expression.IsExpression(columns) {
		return fmt.Errorf("columns is built from an expression, and column names cannot be: " +
			"map each column explicitly and keep expressions in the values")
	}
	if mapping, ok := property.ReadMapping(columns); ok {
		for _, name := range mapping.MatchingColumns {
			if expression.IsExpression(name) {
				return fmt.Errorf("columns.matchingColumns holds an expression, and a column name cannot be one")
			}
		}
	}
	return nil
}

// datastoreFilterRows reads the stored conditions panel: filters.conditions
// is the list, each row carrying the node's keyName/condition/keyValue
// triple. An expression-valued panel is left for run time, where the backstop
// refuses it before anything resolves; anything else shaped wrong is refused
// here rather than misread there.
func datastoreFilterRows(value any) ([]datastore.NodeFilterCondition, error) {
	return datastoreFilterRowsAt(value, "filters")
}

// datastoreFilterRowsAt is datastoreFilterRows for a conditions panel at any
// path, so a refusal inside a group names the group's own slot.
func datastoreFilterRowsAt(value any, path string) ([]datastore.NodeFilterCondition, error) {
	if value == nil {
		return nil, nil
	}
	if expression.IsExpression(value) {
		return nil, nil
	}
	collection, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s must be a conditions panel", path)
	}
	raw, present := collection["conditions"]
	if !present || raw == nil {
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("%s.conditions must be a list of condition rows", path)
	}
	conditions := make([]datastore.NodeFilterCondition, 0, len(list))
	for index, entry := range list {
		// A marker is a map too, so the whole-row check comes before the
		// shape check: read as a row, it has no keyName and passes as an
		// equality, then resolves into whatever row the item spells.
		if expression.IsExpression(entry) {
			return nil, fmt.Errorf("%s.conditions[%d] is built from an expression, and a condition row cannot be: "+
				"an expression here resolves the row's column and operator from the incoming item, so a value "+
				"arriving from a webhook would choose which rows this reads or writes; "+
				"write the column and condition literally and keep the expression in the value", path, index)
		}
		fields, ok := entry.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s.conditions[%d] must be a condition row", path, index)
		}
		if expression.IsExpression(fields["keyName"]) {
			return nil, fmt.Errorf("%s.conditions[%d].keyName is built from an expression, and a column name cannot be: "+
				"resolve the column to a literal name and keep the expression in the value", path, index)
		}
		// The operator decides which rows match as much as the column does:
		// eq turned into neq by the item addresses every other row.
		if expression.IsExpression(fields["condition"]) {
			return nil, fmt.Errorf("%s.conditions[%d].condition is built from an expression, and an operator cannot be: "+
				"choose the condition from the list and keep the expression in the value", path, index)
		}
		keyName, _ := fields["keyName"].(string)
		condition := datastore.CondEq
		if rawCondition, _ := fields["condition"].(string); rawCondition != "" {
			condition = datastore.Condition(rawCondition)
		}
		conditions = append(conditions, datastore.NodeFilterCondition{
			KeyName: keyName, Condition: condition, KeyValue: fields["keyValue"],
		})
	}
	return conditions, nil
}

// datastoreFilterGroups reads a Condition Groups panel into engine filter
// groups: groups[i] carries its own Must Match, a conditions panel and, below
// the depth cap, a Condition Groups panel of its own. depth is the level the
// groups sit at, the top-level conditions being 1.
//
// The structure is the workflow author's, as a condition's column and
// operator are: a group, its conditions panel or its Must Match built from an
// expression would let the incoming item decide which rows a write touches —
// "all" turned into "any" widens a delete as surely as eq turned into neq —
// so each is refused. Values inside the conditions stay expression-capable.
// A group with nothing in it is refused rather than compiled: it matches no
// row the author could name, and the engine refuses it anyway.
func datastoreFilterGroups(value any, path string, depth int) ([]datastore.Filter, error) {
	if value == nil {
		return nil, nil
	}
	if expression.IsExpression(value) {
		return nil, fmt.Errorf("%s is built from an expression, and condition groups cannot be: "+
			"an expression here resolves columns, operators and joins from the incoming item; "+
			"write the groups literally and keep expressions in the values", path)
	}
	collection, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s must be a condition groups panel", path)
	}
	raw, present := collection["groups"]
	if !present || raw == nil {
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("%s.groups must be a list of groups", path)
	}
	if len(list) > 0 && depth > datastore.MaxFilterDepth {
		return nil, fmt.Errorf("%s nests deeper than %d levels, counting the top-level conditions", path, datastore.MaxFilterDepth)
	}
	groups := make([]datastore.Filter, 0, len(list))
	for index, entry := range list {
		at := fmt.Sprintf("%s.groups[%d]", path, index)
		if expression.IsExpression(entry) {
			return nil, fmt.Errorf("%s is built from an expression, and a group cannot be: "+
				"write its conditions literally and keep the expression in a value", at)
		}
		fields, ok := entry.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s must be a group", at)
		}
		if expression.IsExpression(fields["match"]) {
			return nil, fmt.Errorf("%s.match is built from an expression, and a group's Must match cannot be: "+
				"any or all decides which rows match as much as a column does; choose it from the list", at)
		}
		if expression.IsExpression(fields["filters"]) {
			return nil, fmt.Errorf("%s.filters is built from an expression, and column names cannot be: "+
				"write the conditions literally and keep the expression in the value", at)
		}
		conditions, err := datastoreFilterRowsAt(fields["filters"], at+".filters")
		if err != nil {
			return nil, err
		}
		nested, err := datastoreFilterGroups(fields["filterGroups"], at+".filterGroups", depth+1)
		if err != nil {
			return nil, err
		}
		match, _ := fields["match"].(string)
		if strings.TrimSpace(match) == "" {
			match = "any"
		}
		group, err := datastore.NodeConditionsToFilter(match, conditions)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", at, err)
		}
		group.Groups = nested
		if group.IsEmpty() {
			return nil, fmt.Errorf("%s has no conditions; add one or remove the group", at)
		}
		groups = append(groups, *group)
	}
	return groups, nil
}

// DatastoreStore is the slice of the row store the node may use: the tenant
// arrives from the execution, never from the document.
type DatastoreStore interface {
	ListDatastores(ctx context.Context, tenantID string) ([]datastore.Datastore, error)
	GetDatastore(ctx context.Context, tenantID, id string) (*datastore.Datastore, error)
	Create(ctx context.Context, tenantID, name string, in []datastore.ColumnInput) (*datastore.Datastore, error)
	RenameDatastore(ctx context.Context, tenantID, id, name string) error
	Drop(ctx context.Context, tenantID, id string) error
	Clear(ctx context.Context, tenantID, dsID string) (int64, error)
	Insert(ctx context.Context, tenantID, dsID string, values map[string]any) (datastore.Row, error)
	Get(ctx context.Context, tenantID, dsID string, id int64) (datastore.Row, error)
	List(ctx context.Context, tenantID, dsID string, q datastore.RowQuery) (datastore.RowPage, error)
	Update(ctx context.Context, tenantID, dsID string, filter *datastore.Filter, values map[string]any, dryRun bool) (*datastore.UpdateResult, error)
	Delete(ctx context.Context, tenantID, dsID string, filter *datastore.Filter, dryRun bool) (*datastore.DeleteResult, error)
	Upsert(ctx context.Context, tenantID, dsID string, filter *datastore.Filter, values map[string]any, dryRun bool) (*datastore.UpsertResult, error)
}

// DatastoreExecutor runs the data-table operation set against the row store.
type DatastoreExecutor struct {
	store DatastoreStore
	// fromAIArguments is set only when a data table tool runs a write through
	// this executor: the agent's arguments, which the parameters' expressions
	// read through $fromAI as values. Nil for the step node.
	fromAIArguments map[string]any
	// authored is the parameters as the tool's author wrote them: a plain text's $fromAI
	// is filled in before they get here. Nil for the step node, whose own are.
	authored map[string]any
	// omitted are the columns a data table tool call sent nothing for, so the
	// write leaves them as they are. Nil for the step node.
	omitted map[string]bool
}

// NewDatastoreExecutor builds the data-table executor. A nil store refuses
// every run with the install message rather than dereferencing.
func NewDatastoreExecutor(store DatastoreStore) *DatastoreExecutor {
	return &DatastoreExecutor{store: store}
}

// Execute resolves parameters per item and runs the configured operation once
// per incoming item, so a failure on the seventh of ten rows has an item to
// blame and the continue-on-fail setting has something to mean.
func (executor *DatastoreExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if executor.store == nil {
		return nil, fmt.Errorf("node %q: datastore storage is not available on this server", ir.Name)
	}
	if request.Execution.Staging != nil {
		own := *executor
		own.store = stagedDatastoreStore(executor.store, request.Execution.Staging)
		executor = &own
	}
	// The backstop for the compile-time refusal, against the unresolved
	// parameters — the only place the marker is still visible. A document can
	// reach an executor without passing validation: an import, a direct
	// repository write, a workflow saved before the rule existed.
	if err := refuseDatastoreColumnExpressions(ir.Parameters); err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	tenant := request.Execution.TenantID
	if strings.TrimSpace(tenant) == "" {
		return nil, fmt.Errorf("node %q: this run carries no tenant", ir.Name)
	}
	items := input["main"]
	if len(items) == 0 {
		items = []workflow.Item{{JSON: map[string]any{}}}
	}
	continueOnFail := datastoreContinueOnFail(ir.Settings)
	out := make([]workflow.Item, 0, len(items))
	second := make([]workflow.Item, 0)
	branched := false
	zone := datastoreZone(workflow.KeepsOldResults(ir.Settings), request)
	unsaved := &unsavedFields{}
	defer func() { unsaved.warn(ir, request) }()
	failed := func(index int, cause error) workflow.Item {
		return workflow.Item{JSON: map[string]any{
			engine.ErrorItemKey: map[string]any{
				"message": cause.Error(),
				"node":    ir.Name,
				"item":    float64(request.ItemOffset + index + 1),
			},
		}, Paired: &workflow.PairedItem{SourceNodeID: ir.ID, SourcePort: "main", ItemIndex: index}}
	}
	for index, item := range items {
		scope := expressionContext(item, input, request, index)
		scope.FromAIArguments = executor.fromAIArguments
		parameters, err := expression.Resolve(ir.Parameters, scope)
		if err != nil {
			if !continueOnFail {
				return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
			}
			out = append(out, failed(index, err))
			continue
		}
		produced, other, isBranch, err := executor.runOne(ctx, ir, tenant, parameters, item, index, zone, unsaved)
		if err != nil {
			if !continueOnFail {
				return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
			}
			out = append(out, failed(index, err))
			continue
		}
		if isBranch {
			branched = true
			out = append(out, produced...)
			second = append(second, other...)
			continue
		}
		out = append(out, produced...)
	}
	if branched {
		return workflow.NodeOutput{out, second}, nil
	}
	return workflow.NodeOutput{out}, nil
}

// datastoreContinueOnFail reads the node's own setting, tolerating the string
// forms a hand-written document or an import can produce.
func datastoreContinueOnFail(settings map[string]any) bool {
	value, found := settings["continueOnFail"]
	if !found || value == nil {
		return false
	}
	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		return strings.EqualFold(strings.TrimSpace(typed), "true")
	case float64:
		return typed != 0
	default:
		return false
	}
}

// runOne runs the operation for one item. Branch operations return their two
// ports; every other operation returns its items on the first.
func (executor *DatastoreExecutor) runOne(ctx context.Context, ir workflow.IRNode, tenant string, parameters map[string]any, item workflow.Item, index int, zone *time.Location, unsaved *unsavedFields) ([]workflow.Item, []workflow.Item, bool, error) {
	resource := textValue(parameters["resource"], datastoreResourceRow)
	operation := textValue(parameters["operation"], DatastoreOperationInsert)
	lineage := &workflow.PairedItem{SourceNodeID: ir.ID, SourcePort: "main", ItemIndex: index}
	emit := func(rows []datastore.Row) []workflow.Item {
		produced := make([]workflow.Item, 0, len(rows))
		for _, row := range rows {
			produced = append(produced, workflow.Item{JSON: map[string]any(row), Paired: lineage})
		}
		return produced
	}
	switch resource {
	case datastoreResourceTable:
		produced, err := executor.runTable(ctx, tenant, operation, parameters, lineage)
		return produced, nil, false, err
	case datastoreResourceRow:
		if operation == DatastoreOperationIfExists || operation == DatastoreOperationIfNotExists {
			return executor.runBranch(ctx, tenant, operation, parameters, item, zone, lineage, emit)
		}
		if operation != DatastoreOperationGet {
			authored := ir.Parameters
			if executor.authored != nil {
				authored = executor.authored
			}
			for _, key := range []string{"filters", "filterGroups"} {
				if err := refuseEmptyPattern(authored[key], parameters[key], "%"); err != nil {
					return nil, nil, false, err
				}
			}
		}
		if operation == DatastoreOperationUpsert {
			authored := ir.Parameters
			if executor.authored != nil {
				authored = executor.authored
			}
			for _, key := range []string{"filters", "filterGroups"} {
				if err := refuseMissingUpsertKey(authored[key], parameters[key]); err != nil {
					return nil, nil, false, err
				}
			}
		}
		produced, err := executor.runRow(ctx, tenant, operation, ir, parameters, item, zone, emit, unsaved)
		return produced, nil, false, err
	default:
		return nil, nil, false, fmt.Errorf("resource %q is not supported", resource)
	}
}

// refuseMissingUpsertKey stops an upsert for an item that has no value for a
// column it matches on. "Equals nothing" matches every row whose column is
// empty, so items about different things were merged into one row. authored is
// the conditions as written and resolved the same with their values: an empty
// text the author typed is theirs to choose. The id column is never empty, so
// matching it on nothing inserts a new row and merges nothing.
func refuseMissingUpsertKey(authored, resolved any) error {
	switch typed := resolved.(type) {
	case []any:
		written, _ := authored.([]any)
		for index, entry := range typed {
			var from any
			if index < len(written) {
				from = written[index]
			}
			if err := refuseMissingUpsertKey(from, entry); err != nil {
				return err
			}
		}
	case map[string]any:
		written, _ := authored.(map[string]any)
		column, isCondition := typed["keyName"].(string)
		if !isCondition {
			for _, key := range sortedParameterKeys(typed) {
				if err := refuseMissingUpsertKey(written[key], typed[key]); err != nil {
					return err
				}
			}
			return nil
		}
		if textValue(typed["condition"], string(datastore.CondEq)) != string(datastore.CondEq) || strings.EqualFold(column, "id") {
			return nil
		}
		text, isText := typed["keyValue"].(string)
		computed := holdsExpressionMarker(written["keyValue"]) || holdsFromAIText(written["keyValue"])
		if typed["keyValue"] == nil || isText && strings.TrimSpace(text) == "" && computed {
			return fmt.Errorf("upsert matches rows on the column %q, and this item has no value for it. "+
				"Give the item a value, or use the Is empty condition to match rows without one", column)
		}
	}
	return nil
}

// runTable runs the five table operations. Tables carry no per-item data, so
// the item only lends its lineage.
func (executor *DatastoreExecutor) runTable(ctx context.Context, tenant, operation string, parameters map[string]any, lineage *workflow.PairedItem) ([]workflow.Item, error) {
	one := func(json map[string]any) []workflow.Item {
		return []workflow.Item{{JSON: json, Paired: lineage}}
	}
	switch operation {
	case DatastoreOperationListTables:
		definitions, err := executor.store.ListDatastores(ctx, tenant)
		if err != nil {
			return nil, err
		}
		produced := make([]workflow.Item, 0, len(definitions))
		for _, definition := range definitions {
			produced = append(produced, workflow.Item{JSON: datastoreTableJSON(definition), Paired: lineage})
		}
		return produced, nil
	case DatastoreOperationCreateTable:
		name := strings.TrimSpace(textValue(parameters["name"], ""))
		if name == "" {
			return nil, fmt.Errorf("create needs a name")
		}
		definition, err := executor.store.Create(ctx, tenant, name, nil)
		if err != nil {
			return nil, err
		}
		return one(datastoreTableJSON(*definition)), nil
	case DatastoreOperationRenameTable:
		id, err := executor.datastoreID(ctx, tenant, parameters)
		if err != nil {
			return nil, err
		}
		name := strings.TrimSpace(textValue(parameters["name"], ""))
		if name == "" {
			return nil, fmt.Errorf("rename needs a name")
		}
		if err := executor.store.RenameDatastore(ctx, tenant, id, name); err != nil {
			return nil, err
		}
		definition, err := executor.store.GetDatastore(ctx, tenant, id)
		if err != nil {
			return nil, err
		}
		return one(datastoreTableJSON(*definition)), nil
	case DatastoreOperationDeleteTable:
		id, err := executor.datastoreID(ctx, tenant, parameters)
		if err != nil {
			return nil, err
		}
		if _, err := executor.store.GetDatastore(ctx, tenant, id); err != nil {
			return nil, err
		}
		if err := executor.store.Drop(ctx, tenant, id); err != nil {
			return nil, err
		}
		return one(map[string]any{"id": id}), nil
	case DatastoreOperationClearTable:
		id, err := executor.datastoreID(ctx, tenant, parameters)
		if err != nil {
			return nil, err
		}
		deleted, err := executor.store.Clear(ctx, tenant, id)
		if err != nil {
			return nil, err
		}
		return one(map[string]any{"id": id, "deleted": float64(deleted)}), nil
	default:
		return nil, fmt.Errorf("operation %q does not act on tables", operation)
	}
}

// runRow runs the row operations that produce one port: insert, get, update,
// upsert and delete.
func (executor *DatastoreExecutor) runRow(ctx context.Context, tenant, operation string, ir workflow.IRNode, parameters map[string]any, item workflow.Item, zone *time.Location, emit func([]datastore.Row) []workflow.Item, unsaved *unsavedFields) ([]workflow.Item, error) {
	id, err := executor.datastoreID(ctx, tenant, parameters)
	if err != nil {
		return nil, err
	}
	switch operation {
	case DatastoreOperationInsert:
		values, err := executor.datastoreValues(ctx, tenant, id, operation, parameters, item, zone, unsaved)
		if err != nil {
			return nil, err
		}
		row, err := executor.store.Insert(ctx, tenant, id, values)
		if err != nil {
			return nil, err
		}
		return emit([]datastore.Row{row}), nil
	case DatastoreOperationGet:
		filter, err := executor.itemFilter(ctx, tenant, id, parameters, zone)
		if err != nil {
			return nil, err
		}
		sortKeys, err := datastoreOrderBy(parameters["orderBy"])
		if err != nil {
			return nil, err
		}
		query := datastore.RowQuery{Filter: filter, Sort: sortKeys}
		if isTrue(parameters["returnAll"]) {
			query.ReturnAll = true
		} else {
			query.Limit = int(numberValue(parameters["limitPerInputRow"]))
			if holdsExpression(ir.Parameters["limitPerInputRow"]) {
				count, err := countParameter(ir.Parameters, parameters, "limitPerInputRow", "Limit per input row", 0, 0)
				if err != nil {
					return nil, err
				}
				if count == 0 {
					// Such as what is left of a quota.
					return emit(nil), nil
				}
				query.Limit = count
			}
			if query.Limit <= 0 {
				query.Limit = 50
			}
		}
		page, err := executor.store.List(ctx, tenant, id, query)
		if err != nil {
			return nil, err
		}
		return emit(page.Rows), nil
	case DatastoreOperationUpdate:
		filter, err := executor.itemFilter(ctx, tenant, id, parameters, zone)
		if err != nil {
			return nil, err
		}
		if err := refuseEmptyNodeFilter(filter); err != nil {
			return nil, err
		}
		values, err := executor.datastoreValues(ctx, tenant, id, operation, parameters, item, zone, unsaved)
		if err != nil {
			return nil, err
		}
		result, err := executor.store.Update(ctx, tenant, id, filter, values, false)
		if err != nil {
			return nil, err
		}
		return emit(result.Rows), nil
	case DatastoreOperationUpsert:
		filter, err := executor.itemFilter(ctx, tenant, id, parameters, zone)
		if err != nil {
			return nil, err
		}
		if err := refuseEmptyNodeFilter(filter); err != nil {
			return nil, err
		}
		values, err := executor.datastoreValues(ctx, tenant, id, operation, parameters, item, zone, unsaved)
		if err != nil {
			return nil, err
		}
		result, err := executor.store.Upsert(ctx, tenant, id, filter, values, false)
		if err != nil {
			return nil, err
		}
		return emit(result.Rows), nil
	case DatastoreOperationIncrement:
		filter, err := executor.itemFilter(ctx, tenant, id, parameters, zone)
		if err != nil {
			return nil, err
		}
		if err := refuseEmptyNodeFilter(filter); err != nil {
			return nil, err
		}
		column := strings.TrimSpace(textValue(parameters["counterColumn"], ""))
		if column == "" {
			return nil, fmt.Errorf("increment needs a column to add to")
		}
		amount, err := datastoreIncrementAmount(ir, parameters)
		if err != nil {
			return nil, err
		}
		incrementer, ok := executor.store.(DatastoreIncrementer)
		if !ok {
			return nil, fmt.Errorf("increment is not available on this store")
		}
		result, err := incrementer.Increment(ctx, tenant, id, filter, column, amount)
		if err != nil {
			return nil, err
		}
		return emit(result.Rows), nil
	case DatastoreOperationDelete:
		filter, err := executor.itemFilter(ctx, tenant, id, parameters, zone)
		if err != nil {
			return nil, err
		}
		if err := refuseEmptyNodeFilter(filter); err != nil {
			return nil, err
		}
		result, err := executor.store.Delete(ctx, tenant, id, filter, false)
		if err != nil {
			return nil, err
		}
		return emit(result.Rows), nil
	default:
		return nil, fmt.Errorf("operation %q does not act on rows", operation)
	}
}

// runBranch runs If Exists and If Not Exists. The two ports are the two
// outcomes of the operation's own test: the first carries what the branch
// produced, the second the incoming item when the test did not hold, so
// downstream always has an item whose lineage names the input that was tested.
// If Exists produces the rows that matched; If Not Exists has no rows to
// produce, so the item it tested passes on the first port when the table holds
// no match — the fork is otherwise a first port that can never carry anything.
func (executor *DatastoreExecutor) runBranch(ctx context.Context, tenant, operation string, parameters map[string]any, item workflow.Item, zone *time.Location, lineage *workflow.PairedItem, emit func([]datastore.Row) []workflow.Item) ([]workflow.Item, []workflow.Item, bool, error) {
	id, err := executor.datastoreID(ctx, tenant, parameters)
	if err != nil {
		return nil, nil, false, err
	}
	filter, err := executor.itemFilter(ctx, tenant, id, parameters, zone)
	if err != nil {
		return nil, nil, false, err
	}
	if err := refuseEmptyNodeFilter(filter); err != nil {
		return nil, nil, false, err
	}
	page, err := executor.store.List(ctx, tenant, id, datastore.RowQuery{Filter: filter, Limit: 1})
	if err != nil {
		return nil, nil, false, err
	}
	// The item as it arrived, carrying this item's lineage: it is what leaves
	// on the second port when the operation's test does not hold.
	passed := []workflow.Item{{JSON: map[string]any(item.JSON), Paired: lineage}}
	if len(page.Rows) > 0 {
		if operation == DatastoreOperationIfExists {
			return emit(page.Rows), []workflow.Item{}, true, nil
		}
		return []workflow.Item{}, passed, true, nil
	}
	if operation == DatastoreOperationIfNotExists {
		return passed, []workflow.Item{}, true, nil
	}
	return []workflow.Item{}, passed, true, nil
}

// datastoreID resolves the locator to a catalogue id. From-list and By-ID
// already carry it; By-Name resolves through the tenant's own list, so one
// tenant's name can never address another tenant's table, and through
// datastore.ResolveByName, so a name two tables share is refused rather than
// taken to mean whichever the list returned first.
func (executor *DatastoreExecutor) datastoreID(ctx context.Context, tenant string, parameters map[string]any) (string, error) {
	locator, ok := property.ReadLocator(parameters["dataTableId"])
	if !ok || strings.TrimSpace(fmt.Sprint(locator.Value)) == "" {
		return "", fmt.Errorf("this operation needs a data table")
	}
	if !strings.EqualFold(locator.Mode, "name") {
		return fmt.Sprint(locator.Value), nil
	}
	definitions, err := executor.store.ListDatastores(ctx, tenant)
	if err != nil {
		return "", err
	}
	return datastore.ResolveByName(definitions, fmt.Sprint(locator.Value))
}

// datastoreValues builds one row's write from the mapper and the incoming
// item. Automatic mapping takes the intersection of the item's keys and the
// live schema — never the schema alone, which would blank untouched columns
// with explicit nulls — and manual mapping takes the mapped values as set.
func (executor *DatastoreExecutor) datastoreValues(ctx context.Context, tenant, id, operation string, parameters map[string]any, item workflow.Item, zone *time.Location, unsaved *unsavedFields) (map[string]any, error) {
	schema, columns, err := executor.datastoreSchema(ctx, tenant, id)
	if err != nil {
		return nil, err
	}
	mapping, ok := property.ReadMapping(parameters["columns"])
	if !ok {
		mapping = property.Mapping{Mode: property.MappingAuto}
	}
	// Matching columns are not required: the filter identifies the rows
	// this writes, so the mapper only supplies values. Requiring them
	// would force every update to name a match column twice.
	declaration := node.ResourceMapperDeclaration{SupportsAutoMap: true}
	if err := property.ValidateMapping(declaration, schema, mapping, operation); err != nil {
		return nil, err
	}
	if mapping.Mode == "" || mapping.Mode == property.MappingAuto {
		incoming := item.JSON
		if loose := property.LooseColumns(schema, incoming); len(loose) > 0 {
			incoming = make(map[string]any, len(item.JSON))
			for key, value := range item.JSON {
				if column, matched := loose[key]; matched {
					key = column
				}
				incoming[key] = value
			}
		}
		values, dropped := property.MappedColumns(schema, mapping, incoming)
		if len(values) == 0 && len(dropped) > 0 {
			// Every field missed, so the write would be a row of empty cells
			// and a run that says it succeeded. An item with no field of its
			// own is different: it asks for an empty row, and gets one.
			return nil, fmt.Errorf("none of the incoming fields can be saved in this data table, because it has no column with this name: %s. "+
				"Rename the fields to match the columns, or map each column instead", fieldList(dropped))
		}
		// What the hosted form stamps on every answer is not an answer: naming it
		// would put a warning on each lead that was saved whole.
		unsaved.add(slices.DeleteFunc(dropped, func(name string) bool { return name == "submittedAt" || name == "formMode" }))
		fitColumns(columns, values, zone)
		return asTimes(values), nil
	}
	values := make(map[string]any, len(mapping.Values))
	for column, value := range mapping.Values {
		// Left out only here, so that a required column the row already has
		// does not fail the mapper's check for being left out of this call.
		if !executor.omitted[column] {
			values[column] = value
		}
	}
	fitColumns(columns, values, zone)
	return asTimes(values), nil
}

// asTimes hands a date on as a time, the only form of one that the table knows.
// In an item that an expression made it is still the expression's own.
func asTimes(values map[string]any) map[string]any {
	for name, value := range values {
		if at, isDate := expression.DateOf(value); isDate {
			values[name] = at
		}
	}
	return values
}

// unsavedFields collects, over one run of the node, the incoming fields
// automatic mapping left out because the table has no column of that name.
type unsavedFields struct{ names map[string]struct{} }

func (unsaved *unsavedFields) add(names []string) {
	for _, name := range names {
		if unsaved.names == nil {
			unsaved.names = make(map[string]struct{}, len(names))
		}
		unsaved.names[name] = struct{}{}
	}
}

// warn says on the node's run which fields were not saved. A field the table
// has no column for is often right to leave out (a trigger hands over far more
// than a row needs), so the run still succeeds; but it is as often a column
// spelled another way, and that used to leave no trace at all.
func (unsaved *unsavedFields) warn(ir workflow.IRNode, request engine.Request) {
	if len(unsaved.names) == 0 {
		return
	}
	names := make([]string, 0, len(unsaved.names))
	for name := range unsaved.names {
		names = append(names, name)
	}
	sort.Strings(names)
	warnOnRun(ir, request, "Not saved, because the data table has no column with this name: "+fieldList(names))
}

// warnOnRun puts a warning on the node's run, for something to look at in a
// run that succeeded.
func warnOnRun(ir workflow.IRNode, request engine.Request, text string) {
	encoded, err := json.Marshal(engine.ConsoleDetail{Lines: []engine.ConsoleLine{{
		Level: "warn", At: time.Now().UTC(), Text: text,
	}}})
	if err != nil {
		return
	}
	request.Events.Emit(engine.NodeEvent{NodeID: ir.ID, Name: engine.ConsoleEventName, Detail: encoded})
}

// fieldList prints field names for a sentence, bounded: an item's keys are
// data, and a sentence is not the place for a thousand of them.
func fieldList(names []string) string {
	const most, longest = 10, 60
	shown := make([]string, 0, most)
	for _, name := range names[:min(len(names), most)] {
		if letters := []rune(name); len(letters) > longest {
			name = string(letters[:longest]) + "…"
		}
		shown = append(shown, name)
	}
	list := strings.Join(shown, ", ")
	if more := len(names) - most; more > 0 {
		list += fmt.Sprintf(" and %d more", more)
	}
	return list
}

// datastoreSchema reads the live column list the mapper validates and maps
// against. System columns ride along read-only, so they can be matched on
// and never written — the store refuses them on write regardless.
func (executor *DatastoreExecutor) datastoreSchema(ctx context.Context, tenant, id string) ([]property.MapperField, []datastore.ColumnDef, error) {
	definition, err := executor.store.GetDatastore(ctx, tenant, id)
	if err != nil {
		return nil, nil, err
	}
	fields := []property.MapperField{
		{ID: "id", DisplayName: "id (number)", Type: "number", ReadOnly: true, CanBeUsedToMatch: true},
		{ID: "createdAt", DisplayName: "createdAt (date)", Type: "dateTime", ReadOnly: true, CanBeUsedToMatch: true},
		{ID: "updatedAt", DisplayName: "updatedAt (date)", Type: "dateTime", ReadOnly: true, CanBeUsedToMatch: true},
	}
	for _, column := range definition.Columns {
		field := property.MapperField{
			ID: column.Name, DisplayName: column.Name + " (" + string(column.Type) + ")",
			Type: datastoreMapperType(string(column.Type)), CanBeUsedToMatch: true,
		}
		if column.Type == datastore.ColumnFile {
			// A file cell is written by uploading to it, never by a row
			// write, and no comparison matches its metadata: read it, and
			// filter it on isEmpty or isNotEmpty.
			field.ReadOnly = true
			field.CanBeUsedToMatch = false
		}
		for _, option := range column.Options {
			field.Options = append(field.Options, property.PropertyOption{Label: option, Value: option})
		}
		fields = append(fields, field)
	}
	return fields, definition.Columns, nil
}

// datastoreMapperType renders a datastore wire type in the mapper's own
// vocabulary. The loader package carries the same rule for the editor; this
// one serves the executor, which cannot import the editor's seam.
func datastoreMapperType(wire string) string {
	switch strings.ToLower(strings.TrimSpace(wire)) {
	case "number", "integer", "reference":
		return "number"
	case "boolean":
		return "boolean"
	case "date", "datetime":
		return "dateTime"
	case "options":
		return "options"
	case "json":
		return "object"
	default:
		// string, and decimal and dateOnly: a decimal is typed as text so
		// its digits survive the form exactly, and a calendar day as text so
		// no time zone moves it.
		return "string"
	}
}

// datastoreItemFilter compiles one item's conditions panel into the service
// envelope through the keyName-to-columnName mapping.
func datastoreItemFilter(parameters map[string]any) (*datastore.Filter, error) {
	conditions, err := datastoreFilterRows(parameters["filters"])
	if err != nil {
		return nil, err
	}
	groups, err := datastoreFilterGroups(parameters["filterGroups"], "filterGroups", 2)
	if err != nil {
		return nil, err
	}
	if len(conditions) == 0 && len(groups) == 0 {
		return nil, nil
	}
	match := textValue(parameters["match"], "any")
	filter, err := datastore.NodeConditionsToFilter(match, conditions)
	if err != nil {
		return nil, err
	}
	filter.Groups = groups
	return filter, nil
}

// DatastoreParametersFilter compiles a datastore node's stored conditions
// panel and condition groups into the engine filter they run as, values left
// unresolved. Nil means the parameters name no condition.
//
// Exported for the n8n adapter, which writes a filter back to n8n's flat
// Data table node only when it has a flat equivalent.
func DatastoreParametersFilter(parameters map[string]any) (*datastore.Filter, error) {
	return datastoreItemFilter(parameters)
}

// datastoreOrderBy reads the Get operation's Order By panel into sort keys.
// Like a condition's column, a sort column is never an expression: the order
// is the workflow author's choice, not the incoming item's.
func datastoreOrderBy(value any) ([]datastore.SortKey, error) {
	if value == nil || expression.IsExpression(value) {
		return nil, nil
	}
	collection, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("orderBy must be a sort-key panel")
	}
	raw, present := collection["values"]
	if !present || raw == nil {
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("orderBy.values must be a list of sort keys")
	}
	keys := make([]datastore.SortKey, 0, len(list))
	for index, entry := range list {
		if expression.IsExpression(entry) {
			return nil, fmt.Errorf("orderBy.values[%d] is built from an expression; choose the column and direction literally", index)
		}
		fields, ok := entry.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("orderBy.values[%d] must be a sort key", index)
		}
		if expression.IsExpression(fields["keyName"]) || expression.IsExpression(fields["direction"]) {
			return nil, fmt.Errorf("orderBy.values[%d] is built from an expression; choose the column and direction literally", index)
		}
		column, _ := fields["keyName"].(string)
		column = strings.TrimSpace(column)
		if column == "" {
			return nil, fmt.Errorf("orderBy.values[%d] names no column", index)
		}
		direction := strings.ToLower(strings.TrimSpace(textValue(fields["direction"], "asc")))
		switch direction {
		case "asc", "desc":
		default:
			return nil, fmt.Errorf("orderBy.values[%d].direction is %q, want asc or desc", index, direction)
		}
		keys = append(keys, datastore.SortKey{Column: column, Desc: direction == "desc"})
	}
	return keys, nil
}

// refuseEmptyNodeFilter refuses a filterless write the way the management
// API does: an empty filter matches nothing by refusal, never everything.
func refuseEmptyNodeFilter(filter *datastore.Filter) error {
	if filter.IsEmpty() {
		return fmt.Errorf("this operation needs at least one condition; a filterless write addresses the whole table")
	}
	return nil
}

// datastoreTableJSON renders a datastore as an item.
func datastoreTableJSON(definition datastore.Datastore) map[string]any {
	columns := make([]any, 0, len(definition.Columns))
	for _, column := range definition.Columns {
		columns = append(columns, datastoreColumnJSON(column))
	}
	return map[string]any{"id": definition.ID, "name": definition.Name, "columns": columns}
}

// datastoreColumnJSON renders one column with the constraints it carries,
// in the API's own field names, leaving out the ones it does not have so a
// four-type table renders exactly as it did before they existed.
func datastoreColumnJSON(column datastore.ColumnDef) map[string]any {
	out := map[string]any{"name": column.Name, "type": string(column.Type)}
	if column.Unique {
		out["unique"] = true
	}
	if column.Required {
		out["required"] = true
	}
	if column.Default != nil {
		out["default"] = datastore.OutputValue(column, column.Default)
	}
	if len(column.Options) > 0 {
		options := make([]any, len(column.Options))
		for i, option := range column.Options {
			options[i] = option
		}
		out["options"] = options
	}
	if column.References != "" {
		out["references"] = column.References
	}
	return out
}

// isTrue tolerates the forms a boolean parameter can arrive in.
func isTrue(value any) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		return strings.EqualFold(strings.TrimSpace(typed), "true")
	case float64:
		return typed != 0
	default:
		return false
	}
}

// The datastore tool's server-owned bindings: the data table as an agent
// tool, beside the step node's own bindings above.
const (
	DatastoreToolNodeType   = "kilasflow.datastoreTool"
	DatastoreToolExecutorID = "core.datastoreTool"
)

// Bounds for one datastore tool call. The row cap keeps a whole table out of
// the model's context; the byte cap keeps wide rows from doing the same.
// Past either the call fails naming the cap, so the model can narrow the
// filter or lower the limit and try again.
const (
	datastoreToolDefaultLimit = 50
	datastoreToolMaxLimit     = 200
	datastoreToolMaxBytes     = 256 * 1024
)

// datastoreToolLegacyInsertHint is the rule an editor-built tool from before
// writes existed depends on, said where the editor shows it.
const datastoreToolLegacyInsertHint = "An Insert with no column values reads rows instead; set Operation to Get to make that explicit, or map columns to write."

// datastoreToolOperations are the row operations a tool performs: the read,
// and the five writes a model drives through $fromAI. Increment is among them
// because a model that reads a counter, adds to it and writes it back loses
// the updates of the chats running beside it. The two branches stay on the
// step node — a tool has one output, never a fork — and a tool never manages
// tables.
var datastoreToolOperations = map[string]bool{
	DatastoreOperationGet: true, DatastoreOperationInsert: true,
	DatastoreOperationUpdate: true, DatastoreOperationUpsert: true,
	DatastoreOperationDelete: true, DatastoreOperationIncrement: true,
}

// datastoreToolNode exposes the data table as an agent tool, derived from
// the ordinary node rather than re-declared: same parameters, same locator,
// differing only in ports, tool naming, picker filing, and the operations a
// tool performs.
func datastoreToolNode() node.Definition {
	definition := toolVariantOf(datastoreNode(), DatastoreToolNodeType, "Data table Tool",
		"Lets an AI Agent read and write rows in a data table. "+datastoreToolLegacyInsertHint, DatastoreToolExecutorID)
	// The branch operations' second output belongs to the step node: a tool
	// emits one descriptor on one port, never a fork.
	definition.PortsFor = nil
	definition.SharedSettings = settingsSince020("A date without an offset, such as 2026-02-01, is read in UTC and not in the workflow's time zone.")
	definition.Parameters = datastoreToolParameters(definition.Parameters)
	definition.Validate = validateDatastoreToolConfiguration
	return definition
}

// datastoreToolParameters narrows the inherited resource and operation to
// what a tool performs, and defaults the operation to get.
//
// The default is get, not the step node's insert: a tool that names no
// operation has always read, and honouring insert there would turn every such
// tool into a writer on its next run. Each narrowed property is a fresh value
// with its own option slice, so nothing here can reach back into the step
// node's definition.
func datastoreToolParameters(inherited []node.PropertyDefinition) []node.PropertyDefinition {
	parameters := make([]node.PropertyDefinition, 0, len(inherited)+1)
	for _, declared := range inherited {
		switch declared.Key {
		case "resource":
			declared.Options = []node.PropertyOption{{Label: "Row", Value: datastoreResourceRow}}
		case "operation":
			options := make([]node.PropertyOption, 0, len(datastoreToolOperations))
			for _, option := range declared.Options {
				if datastoreToolOperations[option.Value] {
					options = append(options, option)
				}
			}
			declared.Options = options
			declared.Default = DatastoreOperationGet
			declared.Description = "What the tool does with its table. Get reads rows; the writes take their values from $fromAI. " +
				"Increment adds to a number column in one atomic step. " + datastoreToolLegacyInsertHint
			parameters = append(parameters, declared, node.PropertyDefinition{
				Key: "legacyInsertNotice", Label: "An insert with nothing to write reads", Kind: node.PropertyNotice,
				Description: datastoreToolLegacyInsertHint,
				VisibleWhen: datastoreShownFor(DatastoreOperationInsert),
			})
			continue
		case "columns":
			declared.Description += " On update and upsert, a column set to $fromAI that the model leaves out keeps its value."
		}
		parameters = append(parameters, declared)
	}
	return parameters
}

// DatastoreToolOperation is the operation a datastore tool with these
// parameters performs, which is not always the one it stores.
//
// Legacy compatibility, and the one place it is decided: an Insert that
// declares nothing to write reads, exactly as the tool did before it wrote
// anything. Every tool dropped on the canvas until writes existed was stored
// with the step node's default operation, insert, and was used as a read —
// its author could not have meant an insert, because the tool never inserted,
// and an insert that writes nothing is never what anyone means. Turning those
// into writers would insert an empty row on every call and take away the read
// the agent was built around. Update and upsert get no such reading: nobody
// reached either by default, so one that writes nothing is refused instead.
//
// Exported for the n8n adapter, which must know which imported tools this
// rule would turn into reads.
func DatastoreToolOperation(parameters map[string]any) string {
	operation := strings.TrimSpace(textValue(parameters["operation"], DatastoreOperationGet))
	if operation == DatastoreOperationInsert && !datastoreToolWritesValues(parameters) {
		return DatastoreOperationGet
	}
	return operation
}

// datastoreToolWritesValues reports whether a tool declares something to
// write: a column value mapped by hand, or a $fromAI call in the mapping for
// the model to fill. A mapped column left empty declares nothing, the way the
// mapper's own required-column check reads it.
func datastoreToolWritesValues(parameters map[string]any) bool {
	if mapping, ok := property.ReadMapping(parameters["columns"]); ok && mapping.Mode == property.MappingManual {
		for _, value := range mapping.Values {
			if value != nil && value != "" {
				return true
			}
		}
	}
	calls, err := ai.ExtractFromAI(map[string]any{"columns": parameters["columns"]})
	return err == nil && len(calls) > 0
}

// validateDatastoreToolConfiguration checks the tool's own binding and then
// the operation it performs, by the step node's own rules.
func validateDatastoreToolConfiguration(n workflow.Node) error {
	if err := validateToolNameAndDescription(n); err != nil {
		return err
	}
	locator, ok := property.ReadLocator(n.Parameters["dataTableId"])
	if !ok || strings.TrimSpace(fmt.Sprint(locator.Value)) == "" {
		return fmt.Errorf("a datastore tool needs a data table")
	}
	// The table is bound when the tool is built, with no item to resolve
	// against, so an expression here has nothing to resolve against. Refused
	// at save, and again at run against the unresolved parameters.
	if expression.IsExpression(locator.Value) {
		return fmt.Errorf("a datastore tool needs a fixed data table, not an expression")
	}
	return checkDatastoreToolOperation(n.Parameters)
}

// checkDatastoreToolOperation holds a tool to what it performs. It runs at
// save and again when the tool is built, because a document can reach the
// executor without passing validation: an import, a direct repository write,
// a workflow saved before the rule existed.
func checkDatastoreToolOperation(parameters map[string]any) error {
	if resource := textValue(parameters["resource"], datastoreResourceRow); resource != datastoreResourceRow {
		return fmt.Errorf("a datastore tool acts on rows; resource %q is not one it supports", resource)
	}
	stored := strings.TrimSpace(textValue(parameters["operation"], DatastoreOperationGet))
	if !datastoreToolOperations[stored] {
		return fmt.Errorf("a datastore tool gets, inserts, updates, upserts, increments or deletes rows; operation %q is not one of them", stored)
	}
	operation := DatastoreToolOperation(parameters)
	if (operation == DatastoreOperationUpdate || operation == DatastoreOperationUpsert) && !datastoreToolWritesValues(parameters) {
		return fmt.Errorf("a datastore tool that runs %s needs the values it writes: map at least one column, "+
			"with $fromAI for what the model supplies; to read rows, set the operation to Get", operation)
	}
	// The literal-structure and $fromAI rules bind only a write. A read's
	// parameters are never filled from the model nor evaluated — the read
	// schema is its own — so what they say decides nothing, and refusing it
	// there would only break a tool that has always worked.
	if operation != DatastoreOperationGet {
		if path := DatastoreToolStructureExpression(parameters); path != "" {
			return fmt.Errorf("%s is an expression, and a data table tool that writes has its structure written literally: "+
				"only a mapped column's value (columns.value.<column>) or a condition's keyValue may be an expression", path)
		}
		if err := refuseDatastoreToolStructureFromAI(parameters); err != nil {
			return err
		}
		if _, err := ai.ExtractFromAI(parameters); err != nil {
			return err
		}
		if err := ai.CheckFromAIConsistent(parameters); err != nil {
			return err
		}
	}
	// The step node's own rules for the operation the tool performs — a
	// matching write needs a condition, column names are literal — so the
	// tool and the step can never disagree about what is a valid write. The
	// copy carries the resolved operation: the step node's missing-operation
	// default is insert, which is exactly what a tool must not inherit.
	resolved := make(map[string]any, len(parameters)+2)
	for key, value := range parameters {
		resolved[key] = value
	}
	resolved["resource"] = datastoreResourceRow
	resolved["operation"] = operation
	// The tool takes its limit from the model's call and never reads this one.
	delete(resolved, "limitPerInputRow")
	return validateDatastoreConfiguration(workflow.Node{Parameters: resolved})
}

// DatastoreToolStructureExpression names the first expression in a writing
// tool's parameters that sits outside the slots a write may compute, or ""
// when there is none. Those slots are a mapped column's value
// (columns.value.<column>) and a condition's keyValue, whatever they hold, and
// the tool's own name and description, which the write never reads.
//
// Everything else is the write's structure — which column a condition reads,
// its operator, any or all, the mapping and its mode, the matching columns,
// the options — and an expression there is evaluated with the model's
// arguments in scope. $json and $input are those arguments, and a spelling
// such as ($fromAI)('v') is a call no scanner can be trusted to see, so a
// structure slot that computes anything lets the model choose which rows a
// write touches: turn eq into neq, name the column, flip manual mapping to
// automatic. Refusing every expression there, rather than every expression
// that mentions the model, is the only rule no spelling gets around. Keys are
// walked in sorted order, so the same slot is named on every run.
//
// Exported for the n8n adapter, which reports such a slot as blocking rather
// than importing a tool its save would refuse.
func DatastoreToolStructureExpression(parameters map[string]any) string {
	if paths := DatastoreToolStructureExpressions(parameters); len(paths) > 0 {
		return paths[0]
	}
	return ""
}

// DatastoreToolStructureExpressions names every structure slot
// DatastoreToolStructureExpression would refuse, in the order it meets them,
// so the first is the one a save refusal names. A map whose mode is expression
// is named whole and not walked into.
//
// Exported for the n8n adapter, which reports every such slot rather than the
// first: a slot hidden behind one the author already has to fix would still be
// refused at save, one refusal at a time.
func DatastoreToolStructureExpressions(parameters map[string]any) []string {
	var paths []string
	for _, key := range sortedParameterKeys(parameters) {
		var valueSlot func(segments []any) bool
		switch key {
		case "toolName", "toolDescription":
			continue
		case "amount":
			// The amount an increment adds is a value, like a column's.
			increments := DatastoreToolOperation(parameters) == DatastoreOperationIncrement
			valueSlot = func(segments []any) bool { return increments && len(segments) == 0 }
		case "columns":
			// columns.value.<column>: the value one mapped column receives.
			valueSlot = func(segments []any) bool {
				_, column := datastoreToolSegment(segments, 1).(string)
				return len(segments) == 2 && segments[0] == "value" && column
			}
		case "filters":
			// filters.conditions[i].keyValue: the value one condition compares.
			valueSlot = func(segments []any) bool {
				_, row := datastoreToolSegment(segments, 1).(int)
				return len(segments) == 3 && segments[0] == "conditions" && row && segments[2] == "keyValue"
			}
		case "filterGroups":
			// filterGroups.groups[i](.filterGroups.groups[j])*.filters.conditions[k].keyValue:
			// the value one grouped condition compares, at any depth.
			valueSlot = datastoreGroupValueSlot
		default:
			valueSlot = func([]any) bool { return false }
		}
		paths = datastoreToolExpressionsOutside(parameters[key], key, nil, valueSlot, paths)
	}
	return paths
}

// datastoreGroupValueSlot reports whether segments, read below
// filterGroups, end at a grouped condition's value: groups[i], then any
// number of filterGroups.groups[j], then filters.conditions[k].keyValue.
// Nothing else under the groups is a value: a join, a column and an operator
// are all structure.
func datastoreGroupValueSlot(segments []any) bool {
	rest := segments
	for {
		if len(rest) < 2 || rest[0] != "groups" {
			return false
		}
		if _, ok := rest[1].(int); !ok {
			return false
		}
		rest = rest[2:]
		if len(rest) > 0 && rest[0] == "filterGroups" {
			rest = rest[1:]
			continue
		}
		break
	}
	if len(rest) != 4 || rest[0] != "filters" || rest[1] != "conditions" || rest[3] != "keyValue" {
		return false
	}
	_, row := rest[2].(int)
	return row
}

// datastoreToolSegment returns one path segment — a map key as a string, a
// list index as an int — or nil past the end.
func datastoreToolSegment(segments []any, index int) any {
	if index < len(segments) {
		return segments[index]
	}
	return nil
}

// datastoreToolExpressionsOutside walks one parameter for expression
// markers, skipping the subtrees valueSlot allows, and appends the path of
// each one it meets to found, in walk order. Any map whose mode is expression
// counts, whatever its value holds: a structure slot is written literally, so
// there is nothing an expression-shaped map there could legitimately be.
func datastoreToolExpressionsOutside(value any, path string, segments []any, valueSlot func([]any) bool, found []string) []string {
	if valueSlot(segments) {
		return found
	}
	switch typed := value.(type) {
	case map[string]any:
		if mode, _ := typed["mode"].(string); mode == "expression" {
			return append(found, path)
		}
		for _, key := range sortedParameterKeys(typed) {
			nested := append(segments[:len(segments):len(segments)], key)
			found = datastoreToolExpressionsOutside(typed[key], path+"."+key, nested, valueSlot, found)
		}
	case []any:
		for index, entry := range typed {
			nested := append(segments[:len(segments):len(segments)], index)
			found = datastoreToolExpressionsOutside(entry, fmt.Sprintf("%s[%d]", path, index), nested, valueSlot, found)
		}
	}
	return found
}

// refuseDatastoreToolStructureFromAI holds a write to one rule: the model
// supplies values, never structure. A $fromAI call may sit only inside the
// value of one mapped column (columns.value.<column>), inside a condition's
// value (filters.conditions[i].keyValue) or as the amount an increment adds,
// in a plain string or an expression alike. Anywhere else it would let the model shape the write itself — pick
// the column a delete filters on, turn eq into neq or all into any, hand in a
// whole condition row or a whole mapping — and each of those can empty or
// rewrite the table. The search is ai.ExtractFromAI over each subtree, which
// finds a call in a plain string and inside a marker alike; a call it cannot
// even parse counts as one. An expression outside the value slots is refused
// before this, whatever it calls (DatastoreToolStructureExpression), so what
// this adds is the plain string — which is filled, never evaluated.
func refuseDatastoreToolStructureFromAI(parameters map[string]any) error {
	callsFromAI := func(value any) bool {
		calls, err := ai.ExtractFromAI(map[string]any{"slot": value})
		return err != nil || len(calls) > 0
	}
	refuse := func(path string) error {
		return fmt.Errorf("%s calls $fromAI, and on a write the model supplies values — a mapped column's value "+
			"or a condition's value — never the shape of the write", path)
	}
	// plain is a map the author wrote as structure, rather than a marker
	// whose result would be.
	plain := func(value any) (map[string]any, bool) {
		object, ok := value.(map[string]any)
		return object, ok && !expression.IsExpression(object)
	}
	for _, key := range sortedParameterKeys(parameters) {
		value := parameters[key]
		switch key {
		case "columns":
			columns, ok := plain(value)
			if !ok {
				if callsFromAI(value) {
					return refuse("columns")
				}
				continue
			}
			for _, field := range sortedParameterKeys(columns) {
				if field != "value" {
					if callsFromAI(columns[field]) {
						return refuse("columns." + field)
					}
					continue
				}
				// Each mapped column's value is the model's to fill; the
				// mapping around them is not.
				if _, ok := plain(columns[field]); !ok && callsFromAI(columns[field]) {
					return refuse("columns.value")
				}
			}
		case "filters":
			filters, ok := plain(value)
			if !ok {
				if callsFromAI(value) {
					return refuse("filters")
				}
				continue
			}
			for _, field := range sortedParameterKeys(filters) {
				rows, isList := filters[field].([]any)
				if field != "conditions" || !isList {
					if callsFromAI(filters[field]) {
						return refuse("filters." + field)
					}
					continue
				}
				for index, entry := range rows {
					row, ok := plain(entry)
					if !ok {
						if callsFromAI(entry) {
							return refuse(fmt.Sprintf("filters.conditions[%d]", index))
						}
						continue
					}
					for _, slot := range sortedParameterKeys(row) {
						if slot != "keyValue" && callsFromAI(row[slot]) {
							return refuse(fmt.Sprintf("filters.conditions[%d].%s", index, slot))
						}
					}
				}
			}
		case "amount":
			if DatastoreToolOperation(parameters) != DatastoreOperationIncrement && callsFromAI(value) {
				return refuse(key)
			}
		case "filterGroups":
			// The same rule at every depth: a grouped condition's value is
			// the model's, and every join, column and operator around it is
			// the author's.
			if path := datastoreFromAIOutside(value, key, nil, datastoreGroupValueSlot, callsFromAI); path != "" {
				return refuse(path)
			}
		default:
			if callsFromAI(value) {
				return refuse(key)
			}
		}
	}
	return nil
}

// datastoreFromAIOutside walks one parameter and names the first slot
// outside valueSlot's subtrees that calls $fromAI, or "" when none does. A
// marker is checked whole, never walked into: it is one expression, and a
// call anywhere in it shapes what the slot resolves to.
func datastoreFromAIOutside(value any, path string, segments []any, valueSlot func([]any) bool, callsFromAI func(any) bool) string {
	if valueSlot(segments) {
		return ""
	}
	switch typed := value.(type) {
	case map[string]any:
		if expression.IsExpression(typed) {
			if callsFromAI(typed) {
				return path
			}
			return ""
		}
		for _, key := range sortedParameterKeys(typed) {
			nested := append(segments[:len(segments):len(segments)], key)
			if found := datastoreFromAIOutside(typed[key], path+"."+key, nested, valueSlot, callsFromAI); found != "" {
				return found
			}
		}
	case []any:
		for index, entry := range typed {
			nested := append(segments[:len(segments):len(segments)], index)
			if found := datastoreFromAIOutside(entry, fmt.Sprintf("%s[%d]", path, index), nested, valueSlot, callsFromAI); found != "" {
				return found
			}
		}
	default:
		if callsFromAI(value) {
			return path
		}
	}
	return ""
}

// sortedParameterKeys orders a map's keys, so a refusal names the same slot
// on every run.
func sortedParameterKeys(parameters map[string]any) []string {
	keys := make([]string, 0, len(parameters))
	for key := range parameters {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// DatastoreToolExecutor emits the descriptor that exposes one data table to
// an AI Agent. The descriptor carries the table id, its frozen column list,
// the operation the tool performs and the node's parameters — never rows,
// and no secret, since the store needs no credential. That item is persisted
// in the execution record and streamed to the live feed, which is why the
// table travels as its identifier and never as its contents.
type DatastoreToolExecutor struct {
	store DatastoreStore
}

// NewDatastoreToolExecutor builds the data-table tool executor. A nil store
// refuses every run with the install message rather than dereferencing.
func NewDatastoreToolExecutor(store DatastoreStore) *DatastoreToolExecutor {
	return &DatastoreToolExecutor{store: store}
}

// Execute binds one table and emits its tool descriptor.
func (executor *DatastoreToolExecutor) Execute(ctx context.Context, ir workflow.IRNode, _ workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if executor.store == nil {
		return nil, fmt.Errorf("node %q: datastore storage is not available on this server", ir.Name)
	}
	tenant := strings.TrimSpace(request.Execution.TenantID)
	if tenant == "" {
		return nil, fmt.Errorf("node %q: this run carries no tenant", ir.Name)
	}
	// The backstop for the compile-time refusal, against the unresolved
	// parameters: a document can reach an executor without passing
	// validation, through an import or a direct repository write.
	locator, ok := property.ReadLocator(ir.Parameters["dataTableId"])
	if !ok || strings.TrimSpace(fmt.Sprint(locator.Value)) == "" {
		return nil, fmt.Errorf("node %q: a datastore tool needs a data table", ir.Name)
	}
	if expression.IsExpression(locator.Value) {
		return nil, fmt.Errorf("node %q: a datastore tool needs a fixed data table, not an expression", ir.Name)
	}
	if err := checkDatastoreToolOperation(ir.Parameters); err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	store := stagedDatastoreStore(executor.store, request.Execution.Staging)
	id, err := datastoreToolID(ctx, store, tenant, locator)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	definition, err := store.GetDatastore(ctx, tenant, id)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	columns := make([]any, 0, len(definition.Columns))
	for _, column := range definition.Columns {
		columns = append(columns, datastoreColumnJSON(column))
	}
	// The parameters travel as the workflow tool's do: a write substitutes
	// the model's $fromAI arguments into them and runs the step executor.
	parameters := make(map[string]any, len(ir.Parameters))
	for key, value := range ir.Parameters {
		parameters[key] = value
	}
	return workflow.NodeOutput{{{JSON: map[string]any{descriptorKey: map[string]any{
		"kind":          toolKindDatastore,
		"name":          toolNameFor(ir),
		"description":   textValue(ir.Parameters["toolDescription"], ""),
		"nodeName":      ir.Name,
		"datastoreId":   definition.ID,
		"datastoreName": definition.Name,
		"columns":       columns,
		"operation":     DatastoreToolOperation(ir.Parameters),
		"parameters":    parameters,
		oldDatesKey:     workflow.KeepsOldResults(ir.Settings),
	}}}}}, nil
}

// datastoreToolID resolves the locator to a catalogue id. By-Name resolves
// through the tenant's own list, so one tenant's name can never address
// another tenant's table, and through datastore.ResolveByName, so a name two
// tables share is refused; By-ID is checked against the tenant by the store
// itself on the next call.
func datastoreToolID(ctx context.Context, store DatastoreStore, tenant string, locator property.Locator) (string, error) {
	if !strings.EqualFold(strings.TrimSpace(fmt.Sprint(locator.Mode)), "name") {
		return fmt.Sprint(locator.Value), nil
	}
	definitions, err := store.ListDatastores(ctx, tenant)
	if err != nil {
		return "", err
	}
	return datastore.ResolveByName(definitions, fmt.Sprint(locator.Value))
}

// datastoreStoreOf binds the executor, keeping a typed-nil engine from
// becoming a non-nil store interface that panics on first use.
func datastoreStoreOf(engine *datastore.Engine) DatastoreStore {
	var store DatastoreStore
	if engine != nil {
		store = engine
	}
	return store
}

// datastoreToolExecutorOf binds the tool executor the way datastoreExecutorOf
// binds the step node's.
func datastoreToolExecutorOf(settings executorSettings) engine.Executor {
	return NewDatastoreToolExecutor(datastoreStoreOf(settings.datastoreEngine))
}

// datastoreToolColumn is one frozen column the tool's schema enumerates.
// Required and Options ride along so the description can tell the model what
// a write must carry and which values an options column takes.
type datastoreToolColumn struct {
	Name     string
	Type     string
	Required bool
	Options  []string
}

// datastoreToolColumns reads the frozen column list back out of a descriptor.
// Anything shaped wrong is skipped rather than misread; a descriptor left
// with no columns is refused by the caller, not repaired here.
func datastoreToolColumns(value any) []datastoreToolColumn {
	list, ok := value.([]any)
	if !ok {
		return nil
	}
	columns := make([]datastoreToolColumn, 0, len(list))
	for _, entry := range list {
		record, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		name, _ := record["name"].(string)
		if strings.TrimSpace(name) == "" {
			continue
		}
		columnType, _ := record["type"].(string)
		column := datastoreToolColumn{Name: name, Type: columnType}
		column.Required, _ = record["required"].(bool)
		if options, ok := record["options"].([]any); ok {
			for _, option := range options {
				if text, ok := option.(string); ok {
					column.Options = append(column.Options, text)
				}
			}
		}
		columns = append(columns, column)
	}
	return columns
}

// datastoreTool reads or writes rows of its bound table for the model. The
// table is fixed at construction: the schema carries no datastore identifier,
// and Invoke takes none, so an argument naming another table changes nothing.
type datastoreTool struct {
	name          string
	description   string
	nodeName      string
	agentNode     string
	tenant        string
	datastoreID   string
	datastoreName string
	columns       []datastoreToolColumn
	store         DatastoreStore
	// operation is what the tool performs: get, or one of the writes.
	operation string
	// parameters is the node's own configuration, the template a write
	// substitutes the model's $fromAI arguments into. Never written to.
	parameters map[string]any
	request    engine.Request
	// oldDates reads a date without an offset in UTC, as a tool from before 0.2.0 does.
	oldDates bool
	// item is the agent's input item this call answers (bindToolsToItem).
	item workflow.Item
}

// writes reports whether the tool performs a write rather than the read.
func (tool *datastoreTool) writes() bool {
	return tool.operation != DatastoreOperationGet
}

// datastoreToolOperators is the fixed vocabulary a filter condition may use,
// the same set the step node's conditions panel offers.
var datastoreToolOperators = []string{"eq", "neq", "like", "ilike", "gt", "gte", "lt", "lte", "isEmpty", "isNotEmpty"}

// Definition describes the tool to the model.
//
// Unlike httpRequestTool's open input object — one untyped property the model
// fills wholesale — the read schema is closed: every structural choice is an
// enum over the bound table's own columns and the fixed operator vocabulary,
// and only the compared values are free. The schema is a hint a provider may
// ignore, so Invoke re-checks every column and operator before any statement
// is built.
func (tool *datastoreTool) Definition() ai.ToolDefinition {
	names := tool.columnNames()
	if tool.writes() {
		return tool.writeDefinition(names)
	}
	description := tool.description
	if tool.datastoreName != "" {
		description += " Queries the " + strconv.Quote(tool.datastoreName) + " data table (columns: " + tool.columnSummary() + ")."
	}
	conditionSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"columnName": map[string]any{
				"type":        "string",
				"enum":        names,
				"description": "The column to compare, one of this table's columns.",
			},
			"condition": map[string]any{
				"type":        "string",
				"enum":        datastoreToolOperators,
				"description": "How to compare the column to the value.",
			},
			"value": map[string]any{
				"description": "The value to compare against. Omit for isEmpty and isNotEmpty.",
			},
		},
		"required":             []string{"columnName", "condition"},
		"additionalProperties": false,
	}
	return ai.ToolDefinition{
		Name:        tool.name,
		Description: description,
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"match": map[string]any{
					"type":        "string",
					"enum":        []string{"any", "all"},
					"description": "Whether any or all of the conditions must hold for a row to match.",
				},
				"conditions": map[string]any{
					"type":        "array",
					"description": "Which rows to return. Omit for the whole table, up to the limit.",
					"items":       conditionSchema,
				},
				"groups": map[string]any{
					"type":        "array",
					"maxItems":    float64(datastoreToolMaxGroups),
					"description": "Nested condition groups for questions that mix and/or, such as status is open and (tier is pro or seats over 10): put status in conditions, match all, and the tier and seats conditions in one group with match any. Each group is joined to the conditions above by the top-level match.",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"match": map[string]any{
								"type":        "string",
								"enum":        []string{"any", "all"},
								"description": "Whether any or all of this group's conditions must hold.",
							},
							"conditions": map[string]any{
								"type":     "array",
								"minItems": float64(1),
								"items":    conditionSchema,
							},
						},
						"required":             []string{"conditions"},
						"additionalProperties": false,
					},
				},
				"sort": map[string]any{
					"type":        "array",
					"maxItems":    float64(datastore.MaxSortKeys),
					"description": "The order to return rows in, first key first. Use it for questions like the top or latest rows. Omit for id order.",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"column": map[string]any{
								"type":        "string",
								"enum":        datastoreToolSortColumns(tool.sortableNames()),
								"description": "The column to order by.",
							},
							"direction": map[string]any{
								"type":        "string",
								"enum":        []string{"asc", "desc"},
								"description": "asc for smallest or oldest first, desc for largest or newest first. Defaults to asc.",
							},
						},
						"required":             []string{"column"},
						"additionalProperties": false,
					},
				},
				"limit": map[string]any{
					"type":        "integer",
					"minimum":     float64(1),
					"maximum":     float64(datastoreToolMaxLimit),
					"description": "How many rows to return at most. Defaults to 50.",
				},
			},
			"additionalProperties": false,
		},
	}
}

// writeDefinition describes a write. The schema is derived rather than
// hand-written, as httpRequestTool's is: every $fromAI call in the parameters
// contributes a typed property carrying its description, and nothing else is
// offered. It is closed like the read schema — a write whose parameters call
// $fromAI nowhere takes no arguments at all — and Invoke enforces the same
// closure, since a provider may ignore the schema.
func (tool *datastoreTool) writeDefinition(names []string) ai.ToolDefinition {
	parameters := map[string]any{"type": "object", "properties": map[string]any{}}
	if calls, err := ai.ExtractFromAI(tool.parameters); err == nil && len(calls) > 0 {
		parameters = ai.FromAISchema(calls)
	}
	optional := datastoreToolOptionalColumns(tool.operation, tool.parameters)
	keepOptional(parameters, optional)
	parameters["additionalProperties"] = false
	description := tool.description
	if tool.datastoreName != "" {
		table := strconv.Quote(tool.datastoreName) + " data table (columns: " + tool.columnSummary() + ")"
		switch tool.operation {
		case DatastoreOperationInsert:
			description += " Inserts one row into the " + table + "."
		case DatastoreOperationUpdate:
			description += " Updates the matching rows of the " + table + "."
		case DatastoreOperationUpsert:
			description += " Updates the matching rows of the " + table + ", or inserts one when none match."
		case DatastoreOperationDelete:
			description += " Deletes the matching rows from the " + table + "."
		case DatastoreOperationIncrement:
			amount := "the amount"
			if calls, err := ai.ExtractFromAI(map[string]any{"amount": tool.parameters["amount"]}); err == nil && len(calls) == 0 {
				amount = textValue(tool.parameters["amount"], "1")
				if expression.IsExpression(tool.parameters["amount"]) {
					amount = "the configured amount"
				}
			}
			description += " Adds " + amount + " to the " + strconv.Quote(textValue(tool.parameters["counterColumn"], "")) +
				" column of the matching rows of the " + table + " in one atomic step; a negative amount subtracts. " +
				"Send the change, not the new total."
		}
	}
	if len(optional) > 0 {
		description += " Send only the values that change: a column you leave out keeps its current value."
		if tool.operation == DatastoreOperationUpsert {
			description += " On a new row it stays empty."
		}
	}
	return ai.ToolDefinition{Name: tool.name, Description: description, Parameters: parameters}
}

// datastoreToolOptionalColumns are the columns an update or upsert may be
// called without, each with the $fromAI key that fills it: a column whose whole
// value is one call with no default. An upsert's match columns are not among
// them, and neither is a column whose key anything else reads too. Without this
// every such column was required, and a model asked to change one of them had
// to invent the others, which overwrote them.
func datastoreToolOptionalColumns(operation string, parameters map[string]any) map[string]string {
	if operation != DatastoreOperationUpdate && operation != DatastoreOperationUpsert {
		return nil
	}
	columns, _ := parameters["columns"].(map[string]any)
	values, _ := columns["value"].(map[string]any)
	var matched []string
	if operation == DatastoreOperationUpsert {
		if filter, err := datastoreItemFilter(parameters); err == nil && filter != nil {
			matched = datastoreFilterColumns(*filter)
		}
	}
	optional := map[string]string{}
	rest := map[string]any{}
	for column, value := range values {
		template, isText := value.(string)
		if expression.IsExpression(value) {
			template, isText = value.(map[string]any)["value"].(string)
		} else if !strings.Contains(template, "{{") {
			template = "{{ " + template + " }}"
		}
		call, whole := ai.WholeFromAICall(template)
		isMatch := slices.ContainsFunc(matched, func(name string) bool { return strings.EqualFold(name, column) })
		if isText && whole && !call.HasDefault && !isMatch {
			optional[column] = call.Key
			continue
		}
		rest[column] = value
	}
	others := maps.Clone(parameters)
	others["columns"] = map[string]any{"value": rest}
	needed, err := ai.ExtractFromAI(others)
	if err != nil {
		return nil
	}
	for column, key := range optional {
		if slices.ContainsFunc(needed, func(call ai.FromAIArgument) bool { return call.Key == key }) {
			delete(optional, column)
		}
	}
	return optional
}

// datastoreFilterColumns names every column a filter reads, groups included.
func datastoreFilterColumns(filter datastore.Filter) []string {
	var names []string
	for _, condition := range filter.Conditions {
		names = append(names, condition.Column)
	}
	for _, group := range filter.Groups {
		names = append(names, datastoreFilterColumns(group)...)
	}
	return names
}

// keepOptional takes the optional columns' keys out of a write schema's
// required list and says on each what leaving it out does.
func keepOptional(schema map[string]any, optional map[string]string) {
	properties, _ := schema["properties"].(map[string]any)
	required, _ := schema["required"].([]string)
	for _, key := range optional {
		property, ok := properties[key].(map[string]any)
		if !ok || !slices.Contains(required, key) {
			continue
		}
		required = slices.DeleteFunc(required, func(name string) bool { return name == key })
		described, _ := property["description"].(string)
		property["description"] = strings.TrimSpace(described + " (Leave out to keep the column's current value.)")
	}
	if len(required) == 0 {
		delete(schema, "required")
		return
	}
	schema["required"] = required
}

// datastoreToolArgs is one tool call's arguments. Unknown fields — including
// a datastore identifier, which the schema never declares — decode to
// nothing: the call always reads the bound table.
type datastoreToolArgs struct {
	Match      string                   `json:"match"`
	Conditions []datastoreToolCallCond  `json:"conditions"`
	Groups     []datastoreToolCallGroup `json:"groups"`
	Limit      int                      `json:"limit"`
	Sort       []datastoreToolSortKey   `json:"sort"`
}

// datastoreToolCallGroup is one nested condition group in a tool call's
// arguments: one level only, so the schema the model sees stays flat (no
// recursive reference, which several providers reject).
type datastoreToolCallGroup struct {
	Match      string                  `json:"match"`
	Conditions []datastoreToolCallCond `json:"conditions"`
}

// datastoreToolMaxGroups caps the groups one read may carry; the engine's
// own caps (depth and total conditions) still apply on top.
const datastoreToolMaxGroups = 10

// datastoreToolSortKey is one sort key in a tool call's arguments.
type datastoreToolSortKey struct {
	Column    string `json:"column"`
	Direction string `json:"direction"`
}

// datastoreToolSortColumns is what a tool call may order by: the table's
// columns plus the system ones a model asks about ("newest", "latest").
func datastoreToolSortColumns(names []string) []string {
	return append(append([]string{}, names...), "id", "createdAt", "updatedAt")
}

// datastoreToolCallCond is one filter row in a tool call's arguments.
type datastoreToolCallCond struct {
	ColumnName string `json:"columnName"`
	Condition  string `json:"condition"`
	Value      any    `json:"value"`
}

// callFilter turns a read call's conditions and groups into one engine
// filter, checking every column and operator against the bound table first.
// No conditions and no groups read the whole table, up to the limit. A group
// with no conditions is an error naming the group, never a clause that
// matches everything.
func (tool *datastoreTool) callFilter(args datastoreToolArgs) (*datastore.Filter, error) {
	if len(args.Groups) > datastoreToolMaxGroups {
		return nil, fmt.Errorf("node %q: tool %q: %d groups, at most %d", tool.agentNode, tool.name, len(args.Groups), datastoreToolMaxGroups)
	}
	top, err := tool.conditionsFilter(args.Match, args.Conditions)
	if err != nil {
		return nil, err
	}
	for index, group := range args.Groups {
		if len(group.Conditions) == 0 {
			return nil, fmt.Errorf("node %q: tool %q: group %d has no conditions", tool.agentNode, tool.name, index+1)
		}
		nested, err := tool.conditionsFilter(group.Match, group.Conditions)
		if err != nil {
			return nil, err
		}
		top.Groups = append(top.Groups, *nested)
	}
	if top.IsEmpty() {
		return nil, nil
	}
	return top, nil
}

// conditionsFilter checks one list of call conditions and compiles it with
// its match mode, any when unset.
func (tool *datastoreTool) conditionsFilter(match string, calls []datastoreToolCallCond) (*datastore.Filter, error) {
	known := make(map[string]bool, len(tool.columns))
	for _, column := range tool.columns {
		known[column.Name] = true
	}
	conditions := make([]datastore.NodeFilterCondition, 0, len(calls))
	for _, cond := range calls {
		if !known[cond.ColumnName] {
			return nil, fmt.Errorf("node %q: tool %q: unknown column %q (the table has columns: %s)", tool.agentNode, tool.name, cond.ColumnName, strings.Join(tool.columnNames(), ", "))
		}
		if !datastoreToolOperatorOK(cond.Condition) {
			return nil, fmt.Errorf("node %q: tool %q: unknown condition %q (supported: %s)", tool.agentNode, tool.name, cond.Condition, strings.Join(datastoreToolOperators, ", "))
		}
		conditions = append(conditions, datastore.NodeFilterCondition{
			KeyName:   cond.ColumnName,
			Condition: datastore.Condition(cond.Condition),
			KeyValue:  cond.Value,
		})
	}
	if strings.TrimSpace(match) == "" {
		match = "any"
	}
	filter, err := datastore.NodeConditionsToFilter(match, conditions)
	if err != nil {
		return nil, fmt.Errorf("node %q: tool %q: %w", tool.agentNode, tool.name, err)
	}
	return filter, nil
}

// Invoke runs the tool's operation against the bound table: a write goes to
// invokeWrite, and the read below runs one filtered read and returns the rows
// as data. A row whose contents read as an instruction is returned as data
// like any other value: it widens neither the schema nor what the next call
// accepts, because neither is ever derived from row contents.
func (tool *datastoreTool) Invoke(ctx context.Context, arguments json.RawMessage) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if tool.writes() {
		return tool.invokeWrite(ctx, arguments)
	}
	var args datastoreToolArgs
	if len(bytes.TrimSpace(arguments)) > 0 {
		if err := json.Unmarshal(arguments, &args); err != nil {
			return "", fmt.Errorf("node %q: tool %q: invalid arguments: %w", tool.agentNode, tool.name, err)
		}
	}
	filter, err := tool.callFilter(args)
	if err != nil {
		return "", err
	}
	if zone := datastoreZone(tool.oldDates, tool.request); filter != nil && zone != nil {
		*filter = fitFilter(tool.dateColumns(), *filter, zone)
	}
	limit := args.Limit
	if limit <= 0 {
		limit = datastoreToolDefaultLimit
	}
	if limit > datastoreToolMaxLimit {
		limit = datastoreToolMaxLimit
	}
	sortable := map[string]bool{}
	for _, name := range datastoreToolSortColumns(tool.sortableNames()) {
		sortable[name] = true
	}
	sortKeys := make([]datastore.SortKey, 0, len(args.Sort))
	for _, key := range args.Sort {
		if !sortable[key.Column] {
			return "", fmt.Errorf("node %q: tool %q: cannot sort by unknown column %q (the table has columns: %s)", tool.agentNode, tool.name, key.Column, strings.Join(tool.columnNames(), ", "))
		}
		switch key.Direction {
		case "", "asc", "desc":
		default:
			return "", fmt.Errorf("node %q: tool %q: sort direction %q, want asc or desc", tool.agentNode, tool.name, key.Direction)
		}
		sortKeys = append(sortKeys, datastore.SortKey{Column: key.Column, Desc: key.Direction == "desc"})
	}
	page, err := tool.store.List(ctx, tool.tenant, tool.datastoreID, datastore.RowQuery{Filter: filter, Limit: limit, Sort: sortKeys})
	if err != nil {
		return "", fmt.Errorf("node %q: tool %q: %w", tool.agentNode, tool.name, err)
	}
	rows := page.Rows
	if rows == nil {
		rows = []datastore.Row{}
	}
	encoded, err := json.Marshal(map[string]any{"rows": rows, "truncated": page.NextCursor != ""})
	if err != nil {
		return "", fmt.Errorf("node %q: tool %q: encode tool result: %w", tool.agentNode, tool.name, err)
	}
	if len(encoded) > datastoreToolMaxBytes {
		return "", fmt.Errorf("node %q: tool %q: the result is %d bytes, past the %d-byte cap: narrow the filter or lower the limit", tool.agentNode, tool.name, len(encoded), datastoreToolMaxBytes)
	}
	return string(encoded), nil
}

// invokeWrite runs one write through the step node's own executor, so the
// tool inherits the mapper, the condition rules and the whole-table refusal
// rather than reimplementing any of them.
//
// The model's arguments are data from end to end. Only the keys the
// parameters declare through $fromAI cross, each checked against its declared
// type (checkDatastoreToolArgument). An expression in the parameters is never
// rewritten with them: it is evaluated as the author wrote it, with the
// arguments in its context, where $fromAI returns each as a value the
// expression computes with — so an argument that spells `$execution.id` or
// `{{ … }}` is stored as that text, never run. Only a plain string, which
// nothing evaluates, has its $fromAI filled in place. The parameters are a
// copy, never the tool's own template, and the table is pinned to the one the
// descriptor resolved, by id, so the table the schema describes is the table
// written — a rename between build and call cannot move it, and no argument
// can.
//
// A failure returns as a tool error, never as a result the model could read
// as success.
func (tool *datastoreTool) invokeWrite(ctx context.Context, arguments json.RawMessage) (string, error) {
	supplied := map[string]any{}
	if len(bytes.TrimSpace(arguments)) > 0 {
		if err := json.Unmarshal(arguments, &supplied); err != nil {
			return "", fmt.Errorf("node %q: tool %q: invalid arguments: %w", tool.agentNode, tool.name, err)
		}
	}
	calls, err := ai.ExtractFromAI(tool.parameters)
	if err != nil {
		return "", fmt.Errorf("node %q: tool %q: %w", tool.agentNode, tool.name, err)
	}
	// Each declared key: what the model supplied, checked, or else the
	// call's own default — the default the schema advertised, parsed once, the
	// same way for an expression and a plain string. A key with neither is
	// refused by name where it is read.
	fromAI := make(map[string]any, len(calls))
	for _, call := range calls {
		if value, present := supplied[call.Key]; present && value != nil {
			if err := checkDatastoreToolArgument(call, value); err != nil {
				return "", fmt.Errorf("node %q: tool %q: %w", tool.agentNode, tool.name, err)
			}
			fromAI[call.Key] = value
			continue
		}
		if call.HasDefault {
			fromAI[call.Key] = call.Default
		}
	}
	// A column the model sent nothing for is not written. Its call is replaced
	// before the filling, which would refuse a key with no value.
	template, omitted := tool.parameters, map[string]bool{}
	for column, key := range datastoreToolOptionalColumns(tool.operation, tool.parameters) {
		if _, present := fromAI[key]; !present {
			omitted[column] = true
		}
	}
	if len(omitted) > 0 {
		columns := maps.Clone(tool.parameters["columns"].(map[string]any))
		values := maps.Clone(columns["value"].(map[string]any))
		mapping, _ := property.ReadMapping(columns)
		if tool.operation == DatastoreOperationUpdate && mapping.Mode == property.MappingManual && len(omitted) == len(values) {
			return "", fmt.Errorf("node %q: tool %q: the call sends no value to write; send at least one column to change", tool.agentNode, tool.name)
		}
		for column := range omitted {
			values[column] = true
		}
		columns["value"] = values
		template = maps.Clone(tool.parameters)
		template["columns"] = columns
	}
	parameters, err := ai.SubstituteFromAI(template, fromAI)
	if err != nil {
		return "", fmt.Errorf("node %q: tool %q: %w", tool.agentNode, tool.name, err)
	}
	if err := checkToolFilled(template, parameters, "parameters"); err != nil {
		return "", fmt.Errorf("node %q: tool %q: %w", tool.agentNode, tool.name, err)
	}
	// The item an automatic mapping writes is the columns' own $fromAI calls
	// — never a key that only a condition declares, which would write the
	// condition's value onto every row it matched.
	columnCalls, _ := ai.ExtractFromAI(map[string]any{"columns": tool.parameters["columns"]})
	item := make(map[string]any, len(columnCalls))
	for _, call := range columnCalls {
		if value, present := fromAI[call.Key]; present {
			item[call.Key] = value
		}
	}
	parameters["resource"] = datastoreResourceRow
	parameters["operation"] = tool.operation
	parameters["dataTableId"] = property.WriteLocator(property.Locator{Mode: "id", Value: tool.datastoreID})
	node := workflow.IRNode{
		ID: tool.agentNode + ":" + tool.name, Name: tool.nodeName,
		Settings: map[string]any{workflow.OldResultsSetting: tool.oldDates},
		Type:     DatastoreNodeType, TypeVersion: DatastoreVersion, Parameters: parameters,
		Definition: workflow.NodeDefinition{
			Type: DatastoreNodeType, Version: DatastoreVersion,
			Outputs: mainOutput(), ExecutorID: DatastoreExecutorID,
		},
	}
	executor := &DatastoreExecutor{store: tool.store, fromAIArguments: fromAI, authored: tool.parameters, omitted: omitted}
	output, err := executor.Execute(ctx, node, workflow.NodeInput{"main": {{JSON: item, Paired: tool.item.Paired}}}, tool.request)
	if err != nil {
		return "", fmt.Errorf("node %q: tool %q: %w", tool.agentNode, tool.name, err)
	}
	rows := make([]any, 0)
	if len(output) > 0 {
		for _, item := range output[0] {
			rows = append(rows, item.JSON)
		}
	}
	result := map[string]any{"operation": tool.operation, "affected": len(rows), "rows": rows, "truncated": false}
	encoded, err := json.Marshal(result)
	if err != nil {
		return "", fmt.Errorf("node %q: tool %q: encode tool result: %w", tool.agentNode, tool.name, err)
	}
	if len(encoded) > datastoreToolMaxBytes {
		// The write has committed, so the cap cannot be a failure the way it
		// is for a read: that would tell the model its write did not happen.
		// The count stays and the rows go.
		result["rows"] = []any{}
		result["truncated"] = true
		if encoded, err = json.Marshal(result); err != nil {
			return "", fmt.Errorf("node %q: tool %q: encode tool result: %w", tool.agentNode, tool.name, err)
		}
	}
	return string(encoded), nil
}

// checkDatastoreToolArgument holds one model-supplied argument to the type its
// $fromAI call declared, so the value a write stores is the kind the schema
// promised: a string argument must be a string, a number a number, a boolean
// a boolean. A json argument may be any shape except one holding an
// expression marker — a plain string can carry one whole into the parameter
// tree, where the step executor would evaluate it. The refusal names the
// argument and never repeats its value.
func checkDatastoreToolArgument(call ai.FromAIArgument, value any) error {
	switch call.Type {
	case "string":
		if _, ok := value.(string); !ok {
			return fmt.Errorf("tool argument %q must be a string", call.Key)
		}
	case "number":
		if _, ok := value.(float64); !ok {
			return fmt.Errorf("tool argument %q must be a number", call.Key)
		}
	case "boolean":
		if _, ok := value.(bool); !ok {
			return fmt.Errorf("tool argument %q must be true or false", call.Key)
		}
	case "json":
		if holdsExpressionMarker(value) {
			return fmt.Errorf("tool argument %q holds an expression marker, which a data table tool never accepts", call.Key)
		}
	}
	return nil
}

// columnSummary renders the frozen columns for the tool's description, each
// with its type so the model sends a value of the right shape: a decimal as
// text, a calendar day as YYYY-MM-DD, a reference as a row id, an options
// column's allowed values, and which columns a new row must carry.
func (tool *datastoreTool) columnSummary() string {
	parts := make([]string, 0, len(tool.columns))
	for _, column := range tool.columns {
		detail := column.Type
		switch column.Type {
		case "date":
			if zone := datastoreZone(tool.oldDates, tool.request); zone != nil {
				detail = "date, in ISO 8601; without an offset it is in the time zone " + zone.String()
			}
		case "decimal":
			detail = "decimal, as text such as \"12.50\""
		case "dateOnly":
			detail = "dateOnly, as YYYY-MM-DD"
		case "reference":
			detail = "reference, a row id of another data table"
		case "file":
			// The cell reads as the file's metadata. A row write cannot
			// set it, and a filter tests only whether it holds a file.
			detail = "file, read-only metadata {id, name, size, mimeType, sha256}; filter it only with isEmpty or isNotEmpty"
		case "options":
			detail = "options: " + strings.Join(column.Options, " | ")
		}
		if column.Required {
			detail += ", required"
		}
		if detail == "" {
			parts = append(parts, column.Name)
			continue
		}
		parts = append(parts, column.Name+" ("+detail+")")
	}
	return strings.Join(parts, ", ")
}

// dateColumns are the frozen columns that hold a date.
func (tool *datastoreTool) dateColumns() []datastore.ColumnDef {
	var columns []datastore.ColumnDef
	for _, column := range tool.columns {
		if column.Type == string(datastore.ColumnDate) {
			columns = append(columns, datastore.ColumnDef{Name: column.Name, Type: datastore.ColumnDate})
		}
	}
	return columns
}

// sortableNames lists the frozen columns a sort may name: every one but a
// json column, which the engine refuses to order by.
func (tool *datastoreTool) sortableNames() []string {
	names := make([]string, 0, len(tool.columns))
	for _, column := range tool.columns {
		if column.Type != "json" && column.Type != "file" {
			names = append(names, column.Name)
		}
	}
	return names
}

// columnNames lists the frozen columns for refusal messages, so a refused
// call tells the model what it may name instead.
func (tool *datastoreTool) columnNames() []string {
	names := make([]string, 0, len(tool.columns))
	for _, column := range tool.columns {
		names = append(names, column.Name)
	}
	return names
}

// datastoreToolOperatorOK reports whether the operator belongs to the fixed
// vocabulary. A switch rather than a set: an unrecognised operator is an
// error naming the supported set, never a dropped predicate.
func datastoreToolOperatorOK(operator string) bool {
	switch datastore.Condition(operator) {
	case datastore.CondEq, datastore.CondNeq, datastore.CondLike, datastore.CondILike,
		datastore.CondGt, datastore.CondGte, datastore.CondLt, datastore.CondLte,
		datastore.CondIsEmpty, datastore.CondIsNotEmpty:
		return true
	default:
		return false
	}
}
