package nodes

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/activation"
	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// datastoreAdviceLimit bounds the notices about one step: a step whose table
// was replaced by another one is wrong in every column at once.
const datastoreAdviceLimit = 5

// DatastoreAdvice names the Data table steps, and the Data table tools of an
// agent, that the table they use refuses each time they run: a value that does
// not fit its column, a column or a table that is no longer there. Such a
// workflow used to switch on without a word and fail on its first customer.
//
// Only what is written in the workflow is judged. A value from an expression or
// from the agent is known when the step runs, and not before. A store that
// cannot be read gives no advice, and never a wrong one.
func DatastoreAdvice(store DatastoreStore) activation.Advisor {
	return func(ctx context.Context, tenantID string, document workflow.Document) []webhook.Notice {
		if store == nil {
			return nil
		}
		executor := NewDatastoreExecutor(store)
		var notices []webhook.Notice
		for _, step := range document.Nodes {
			if step.Disabled || step.Type != DatastoreNodeType && step.Type != DatastoreToolNodeType {
				continue
			}
			for index, message := range executor.advice(ctx, tenantID, step, document) {
				if index == datastoreAdviceLimit {
					break
				}
				notices = append(notices, webhook.Notice{NodeID: step.ID, NodeType: step.Type, Message: message})
			}
		}
		return notices
	}
}

func (executor *DatastoreExecutor) advice(ctx context.Context, tenantID string, step workflow.Node, document workflow.Document) []string {
	resource := textValue(step.Parameters["resource"], datastoreResourceRow)
	operation := textValue(step.Parameters["operation"], DatastoreOperationInsert)
	if step.Type == DatastoreToolNodeType {
		resource, operation = datastoreResourceRow, DatastoreToolOperation(step.Parameters)
	}
	locator, ok := property.ReadLocator(step.Parameters["dataTableId"])
	if resource != datastoreResourceRow || !ok || datastoreValueComesLater(locator.Value) {
		return nil
	}
	id, err := executor.datastoreID(ctx, tenantID, step.Parameters)
	var definition *datastore.Datastore
	if err == nil {
		definition, err = executor.store.GetDatastore(ctx, tenantID, id)
	}
	if datastore.IsUnknown(err) && !(strings.EqualFold(locator.Mode, "name") && createsDatastores(document)) {
		return []string{"the data table this step uses no longer exists: choose another one, or this step fails each time it runs"}
	}
	if err != nil {
		return nil
	}

	later := func(value any) bool { return datastoreValueComesLater(value) || datastoreBraced(value) }
	var misfits []datastore.Misfit
	var messages []string
	switch operation {
	case DatastoreOperationInsert, DatastoreOperationUpdate, DatastoreOperationUpsert:
		mapping, ok := property.ReadMapping(step.Parameters["columns"])
		if !ok || mapping.Mode != property.MappingManual {
			break
		}
		// An upsert adds a row with what its conditions say, and a new row may be
		// the exception; an update adds none.
		var given []string
		switch operation {
		case DatastoreOperationInsert:
			given = []string{}
		case DatastoreOperationUpsert:
			given = []string{}
			if filter, err := datastoreItemFilter(step.Parameters); err == nil && filter != nil {
				for _, condition := range filter.Conditions {
					given = append(given, condition.Column)
				}
			}
		}
		misfits = datastore.WriteMisfits(definition.Columns, mapping.Values, given, later)
		for _, column := range slices.Sorted(maps.Keys(mapping.Values)) {
			if value := mapping.Values[column]; datastoreBraced(value) {
				messages = append(messages, fmt.Sprintf("the column %q is filled with %s as plain text, so that text is saved and not the value: switch the column to Expression", column, datastoreShown(value)))
			}
		}
	case DatastoreOperationIncrement:
		misfits = datastore.CounterMisfits(definition.Columns, strings.TrimSpace(textValue(step.Parameters["counterColumn"], "")))
	case DatastoreOperationGet:
		if keys, err := datastoreOrderBy(step.Parameters["orderBy"]); err == nil {
			misfits = datastore.SortMisfits(definition.Columns, keys)
		}
	}
	if operation != DatastoreOperationInsert {
		if filter, err := datastoreItemFilter(step.Parameters); err == nil && filter != nil {
			misfits = append(misfits, datastore.FilterMisfits(definition.Columns, filter, later)...)
			messages = append(messages, datastoreBracedConditions(*filter)...)
		}
	}
	for _, misfit := range misfits {
		messages = append(messages, datastoreMisfitMessage(misfit))
	}
	return messages
}

// datastoreMisfitMessage is a misfit as a sentence for the person who set the
// step. The editor says each one in its own language
// (web/src/lib/workflow-editor/server-messages.ts), the column types included.
func datastoreMisfitMessage(misfit datastore.Misfit) string {
	takes := datastoreColumnTakes[misfit.Type]
	switch misfit.Kind {
	case datastore.MisfitNoColumn:
		return fmt.Sprintf("the data table has no column %q: open this step and choose its columns again, or it fails each time it runs", misfit.Column)
	case datastore.MisfitNotWritable:
		return fmt.Sprintf("the column %q cannot be filled in by this step: remove it, or this step fails each time it runs", misfit.Column)
	case datastore.MisfitRequired:
		return fmt.Sprintf("the data table needs a value in the column %q, and this step gives it none: fill it in, or no new row is saved", misfit.Column)
	case datastore.MisfitCondition:
		return fmt.Sprintf("the condition on the column %q does not fit it, because it takes %s: change the condition, or this step fails each time it runs", misfit.Column, takes)
	case datastore.MisfitCounter:
		return fmt.Sprintf("the column %q cannot be counted up, because it takes %s: choose a number column, or this step fails each time it runs", misfit.Column, takes)
	default:
		if misfit.Value == "" {
			return fmt.Sprintf("the column %q takes %s and is empty: fill it in, or this step fails each time it runs", misfit.Column, takes)
		}
		return fmt.Sprintf("the column %q takes %s, and %s is not one: change the value, or this step fails each time it runs", misfit.Column, takes, datastoreShown(misfit.Value))
	}
}

// datastoreColumnTakes says what a column of each type is filled with.
var datastoreColumnTakes = map[datastore.ColumnType]string{
	datastore.ColumnString:    "text",
	datastore.ColumnNumber:    "a number",
	datastore.ColumnBoolean:   "true or false",
	datastore.ColumnDate:      "a date and time",
	datastore.ColumnInteger:   "a whole number",
	datastore.ColumnDecimal:   "a decimal number",
	datastore.ColumnDateOnly:  "a date",
	datastore.ColumnOptions:   "one of its options",
	datastore.ColumnJSON:      "a JSON value",
	datastore.ColumnReference: "the id of a row",
	datastore.ColumnFile:      "a file",
}

func datastoreBracedConditions(filter datastore.Filter) []string {
	var messages []string
	for _, condition := range filter.Conditions {
		if datastoreBraced(condition.Value) {
			messages = append(messages, fmt.Sprintf("the condition on the column %q compares with %s as plain text, not with the value: switch the condition to Expression", condition.Column, datastoreShown(condition.Value)))
		}
	}
	for _, group := range filter.Groups {
		messages = append(messages, datastoreBracedConditions(group)...)
	}
	return messages
}

// datastoreValueComesLater reports a value an expression gives, whole or in
// part, so it is known only when the step runs.
func datastoreValueComesLater(value any) bool {
	return len(expression.ParameterExpressions(map[string]any{"value": value})) > 0
}

// bracedExpression is an expression typed where fixed text was asked for. It
// has to read something ($json, $now), so that a template kept as text, such as
// "Hi {{name}}", is left alone.
var bracedExpression = regexp.MustCompile(`\{\{[^{}]*\$[^{}]*\}\}`)

func datastoreBraced(value any) bool {
	text, ok := value.(string)
	return ok && bracedExpression.MatchString(text)
}

// datastoreShown quotes a value for a sentence, cut to what a sentence holds.
func datastoreShown(value any) string {
	text, ok := value.(string)
	if !ok {
		encoded, err := json.Marshal(value)
		if err != nil {
			return `"?"`
		}
		text = string(encoded)
	}
	const longest = 60
	if letters := []rune(text); len(letters) > longest {
		text = string(letters[:longest]) + "…"
	}
	return fmt.Sprintf("%q", text)
}

// createsDatastores reports whether the workflow creates a table itself: one it
// reads by name may then be there by the time it is read.
func createsDatastores(document workflow.Document) bool {
	return slices.ContainsFunc(document.Nodes, func(step workflow.Node) bool {
		return !step.Disabled && step.Type == DatastoreNodeType &&
			textValue(step.Parameters["operation"], "") == DatastoreOperationCreateTable
	})
}
