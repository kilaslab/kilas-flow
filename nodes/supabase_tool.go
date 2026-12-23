package nodes

import (
	"errors"
	"fmt"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Supabase tool is the Supabase node offered to an AI Agent (tool_form.go
// has the table row; there is no tool-specific executor). It follows the
// PostgreSQL tool: what the call reaches and how it picks its rows are the
// author's, and the model fills values.
//
// The author's: the operation, the sign-in, the project, the schema and the
// table; the
// filter's mode and how its conditions combine; each condition's column, its
// comparison and, for full text, its search function; a filter written as a
// string, which is PostgREST's own syntax and so as much the statement as a
// query's SQL is (the model's values go in its $1, $2 parameters, each of
// which must be a whole value or sit inside a double-quoted value, where it
// is escaped); the order a read returns its rows in; and which columns a
// write sends, named one by one. A write never maps its columns
// automatically: the item a tool runs on is the agent's input, not a row to
// write.
//
// The model's: each condition's value, each column's value, each string
// filter parameter and how many rows to read. Run as a tool, an Update or a
// Delete refuses a like or ilike pattern made only of wildcards, which would
// match every row.

// SupabaseToolNodeType is the Supabase node as an AI Agent's tool.
const SupabaseToolNodeType = "kilasflow.supabaseTool"

// supabaseToolStructuralKeys are the Supabase tool's author-only parameters
// besides resource and operation.
var supabaseToolStructuralKeys = []string{
	"authentication", "projectRef", "useCustomSchema", "schema", "tableId",
	"filterType", "matchType", "filterString", "dataToSend", "orderBy",
}

// validateSupabaseTool is the Supabase tool form's own rule, run before the
// generic ones. It names every field it refuses.
func validateSupabaseTool(n workflow.Node) error {
	var refusals []error
	refuse := func(key, reason string) {
		refusals = append(refusals, &ToolFormParameterError{Key: key, Reason: reason})
	}
	operation, literal := wordPressLiteral(n.Parameters, "operation", SupabaseDefaultOperation)
	if literal && SupabaseSendsRow(operation) {
		if dataToSend, literal := wordPressLiteral(n.Parameters, "dataToSend", SupabaseDefineBelow); literal && dataToSend == SupabaseAutoMap {
			refuse("dataToSend", "dataToSend maps the columns automatically, which this node cannot do as an agent's tool: the item it runs "+
				"on is the agent's input, not a row to write. Set Data to send to Define Below and name each column, "+
				"using $fromAI for the values the model supplies")
		}
	}
	checkRows := func(key, group, what string, authorFields ...string) {
		raw, present := n.Parameters[key]
		if !present || raw == nil {
			return
		}
		rows, ok := supabaseToolRows(raw, group)
		if !ok {
			refuse(key, fmt.Sprintf("%s is the list of %s, so the workflow author writes it out: it cannot call $fromAI, "+
				"be an expression or hold {{ }}. The model fills the values inside it: write each of those as %s",
				key, what, toolFormMarkerHint))
			return
		}
		for index, row := range rows {
			for _, field := range authorFields {
				if authorChoiceIsOpen(row[field]) {
					path := fmt.Sprintf("%s.%s[%d].%s", key, group, index, field)
					refuse(path, fmt.Sprintf("%s is part of the %s the workflow author writes: it cannot call $fromAI, be "+
						"an expression or hold {{ }}. Only the value beside it is the model's", path, what))
				}
			}
		}
	}
	checkRows("filters", "conditions", "conditions that pick the rows", "keyName", "condition", "searchFunction")
	checkRows("fieldsUi", "fieldValues", "columns a write sends", "fieldId")
	return errors.Join(refusals...)
}

// supabaseToolRows reads a fixed collection whose shape is written out: a
// plain object whose group is a plain list of plain rows. ok is false for
// anything an expression could settle.
func supabaseToolRows(raw any, group string) (rows []map[string]any, ok bool) {
	collection, isPlain := plainSheetsMap(raw)
	if !isPlain {
		return nil, false
	}
	for key := range collection {
		if key != group {
			return nil, false
		}
	}
	inner, present := collection[group]
	if !present || inner == nil {
		return nil, true
	}
	list, isList := inner.([]any)
	if !isList {
		return nil, false
	}
	for _, entry := range list {
		row, isRow := plainSheetsMap(entry)
		if !isRow {
			return nil, false
		}
		rows = append(rows, row)
	}
	return rows, true
}
