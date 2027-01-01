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
	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// datastoreRowWrites are the operations that change rows.
var datastoreRowWrites = map[string]bool{
	DatastoreOperationInsert: true, DatastoreOperationUpdate: true, DatastoreOperationUpsert: true,
	DatastoreOperationIncrement: true, DatastoreOperationDelete: true,
}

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
	// A tool that reads takes its conditions and its order from the agent, and
	// what is left of them in the step is not used.
	if err != nil || step.Type == DatastoreToolNodeType && !datastoreRowWrites[operation] {
		return nil
	}

	// Of an agent's tool, text that asks the agent for a value is filled in as
	// an expression is.
	fromAgent := func(value any) bool {
		if step.Type != DatastoreToolNodeType {
			return false
		}
		calls, err := ai.ExtractFromAI(map[string]any{"value": value})
		return err != nil || len(calls) > 0
	}
	braced := func(value any) bool { return datastoreBraced(value) && !fromAgent(value) }
	later := func(value any) bool { return datastoreValueComesLater(value) || braced(value) || fromAgent(value) }
	var misfits []datastore.Misfit
	var messages []string
	switch operation {
	case DatastoreOperationInsert, DatastoreOperationUpdate, DatastoreOperationUpsert:
		mapping, ok := property.ReadMapping(step.Parameters["columns"])
		if !ok || mapping.Mode != property.MappingManual {
			break
		}
		values := make(map[string]any, len(mapping.Values))
		for column, value := range mapping.Values {
			values[column] = datastoreConstant(value)
		}
		fitColumns(definition.Columns, values, nil)
		// An upsert may never add a row, so a column it leaves out is not wrong.
		misfits = datastore.WriteMisfits(definition.Columns, values, operation == DatastoreOperationInsert, later)
		for _, column := range slices.Sorted(maps.Keys(values)) {
			if value := values[column]; braced(value) {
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
			constant := fitFilter(definition.Columns, datastoreConstantFilter(*filter), nil)
			misfits = append(misfits, datastore.FilterMisfits(definition.Columns, &constant, later)...)
			messages = append(messages, datastoreBracedConditions(constant, braced)...)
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
	case datastore.MisfitSort:
		return fmt.Sprintf("the rows cannot be sorted by the column %q, because it takes %s: choose another column, or this step fails each time it runs", misfit.Column, takes)
	default:
		if misfit.Value == "" {
			return fmt.Sprintf("the column %q takes %s and is empty: fill it in, or this step fails each time it runs", misfit.Column, takes)
		}
		if _, isText := misfit.Value.(string); isText {
			return fmt.Sprintf("the column %q takes %s, and the text %s is not that: change it, or this step fails each time it runs", misfit.Column, takes, datastoreShown(misfit.Value))
		}
		return fmt.Sprintf("the column %q takes %s, and the value %s is not that: change it, or this step fails each time it runs", misfit.Column, takes, datastoreShown(misfit.Value))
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

func datastoreBracedConditions(filter datastore.Filter, braced func(any) bool) []string {
	var messages []string
	for _, condition := range filter.Conditions {
		if condition.Condition == datastore.CondIsEmpty || condition.Condition == datastore.CondIsNotEmpty {
			continue // The value beside these is not read.
		}
		if braced(condition.Value) {
			messages = append(messages, fmt.Sprintf("the condition on the column %q compares with %s as plain text, not with the value: switch the condition to Expression", condition.Column, datastoreShown(condition.Value)))
		}
	}
	for _, group := range filter.Groups {
		messages = append(messages, datastoreBracedConditions(group, braced)...)
	}
	return messages
}

// datastoreValueComesLater reports a value an expression gives, whole or in
// part, so it is known only when the step runs.
func datastoreValueComesLater(value any) bool {
	return len(expression.ParameterExpressions(map[string]any{"value": value})) > 0
}

// datastoreConstant is the text of an expression that holds none: an empty one,
// or words typed after switching the column to Expression. It gives the same
// each time, so it can be judged now.
func datastoreConstant(value any) any {
	if marker, ok := value.(map[string]any); ok && expression.IsExpression(value) {
		if template, _ := marker["value"].(string); !strings.Contains(template, "{{") {
			return template
		}
	}
	return value
}

func datastoreConstantFilter(filter datastore.Filter) datastore.Filter {
	filter.Conditions = slices.Clone(filter.Conditions)
	for index := range filter.Conditions {
		filter.Conditions[index].Value = datastoreConstant(filter.Conditions[index].Value)
	}
	filter.Groups = slices.Clone(filter.Groups)
	for index := range filter.Groups {
		filter.Groups[index] = datastoreConstantFilter(filter.Groups[index])
	}
	return filter
}

// bracedExpression is an expression typed where fixed text was asked for. It
// has to read something an expression knows ($json, $now), so that a template
// kept as text, such as "Hi {{name}}" or "Hi {{ $name }}", is left alone.
var bracedExpression = func() *regexp.Regexp {
	roots := expression.Roots()
	for index, root := range roots {
		roots[index] = regexp.QuoteMeta(root)
	}
	// Whole names: $items is one, and $itemsTotal is a template's own.
	return regexp.MustCompile(`\{\{[^{}]*(?:` + strings.Join(roots, "|") + `)(?:[^\w{}$][^{}]*)?\}\}`)
}()

// HoldsExpression reports a text with an expression typed into it. Without the
// expression mark no step evaluates it.
func HoldsExpression(text string) bool { return bracedExpression.MatchString(text) }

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
