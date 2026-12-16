package nodes

import (
	"errors"
	"fmt"

	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Airtable tool is the Airtable node offered to an AI Agent (tool_form.go
// has the table row; there is no tool-specific executor). It follows the
// Google Sheets tool: which base and which table it reaches, and how a record
// reads back, are the author's, as is what kind of call it makes. The model
// fills values: a record's ID, a search's formula, how many records to read
// and the order, and the value beside each column the author mapped.
//
// A write's shape is the author's too. Columns must be the mapping itself with
// each column named, never mapped automatically (the item a tool runs on is
// the agent's input, not a record to write), and the columns an update or an
// upsert finds records by are fixed. Options are an object the author writes,
// and the three that change what a write does are the author's: Typecast lets
// Airtable create select options, Update All Matches widens an update from one
// record to every record that matches, and Ignore Fields only means anything
// for automatic mapping. The output fields and the view a search reads may be
// the model's.

// AirtableToolNodeType is the Airtable node as an AI Agent's tool.
const AirtableToolNodeType = "kilasflow.airtableTool"

// airtableToolStructuralKeys are the Airtable tool's author-only parameters
// besides resource and operation.
var airtableToolStructuralKeys = []string{"authentication", "base", "table", "outputLayout"}

// airtableToolAuthorOptions are the options that change what a write does,
// with what each decides.
var airtableToolAuthorOptions = []struct{ key, what string }{
	{"typecast", "decides whether Airtable may convert values, creating select options and linking records by name"},
	{"updateAllMatches", "decides whether an update reaches one record or every record that matches"},
	{"ignoreFields", "decides which fields of an automatically mapped item are left out"},
}

// validateAirtableTool is the Airtable tool form's own rule, run before the
// generic ones. It names every field it refuses.
func validateAirtableTool(n workflow.Node) error {
	var refusals []error
	refuse := func(key, reason string) {
		refusals = append(refusals, &ToolFormParameterError{Key: key, Reason: reason})
	}
	if err := checkSheetsToolColumns(n.Parameters["columns"]); err != nil {
		refuse("columns", err.Error())
	} else if err := refuseAirtableToolAutoMapping(n.Parameters); err != nil {
		refuse("columns", err.Error())
	}
	if raw, present := n.Parameters["options"]; present && raw != nil {
		options, ok := plainSheetsMap(raw)
		if !ok {
			refuse("options", "options is the set of settings the call is made with, so the workflow author writes it: "+
				"it cannot call $fromAI, be an expression or hold {{ }}. Write the options out, and put "+
				toolFormMarkerHint+" in the value of Output Fields or View if the model chooses them")
		} else {
			for _, option := range airtableToolAuthorOptions {
				if authorChoiceIsOpen(options[option.key]) {
					refuse("options."+option.key, fmt.Sprintf("options.%s %s, so the workflow author sets it: it cannot "+
						"call $fromAI, be an expression or hold {{ }}", option.key, option.what))
				}
			}
		}
	}
	return errors.Join(refusals...)
}

// refuseAirtableToolAutoMapping refuses automatic column mapping on a write
// made as an agent's tool: the item a tool runs on is the agent's input, not
// a record to write.
func refuseAirtableToolAutoMapping(parameters map[string]any) error {
	switch airtableLiteral(parameters, "operation") {
	case AirtableOperationCreate, AirtableOperationUpdate, AirtableOperationUpsert:
	default:
		return nil
	}
	if mapping, ok := property.ReadMapping(parameters["columns"]); ok && mapping.Mode == property.MappingAuto {
		return fmt.Errorf("as an agent's tool this node cannot map its columns automatically: the item it runs on " +
			"is the agent's input, not a record to write. Map each column instead, using $fromAI for the values the " +
			"model supplies")
	}
	return nil
}
