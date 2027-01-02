package nodes

import (
	"context"
	"fmt"

	"github.com/kilaslab/kilas-flow/internal/conditions"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// comparisonContext is what the parameters of a node that compares are read
// with: a field an item does not have stays apart from one that is null, since
// they compare differently.
func comparisonContext(item workflow.Item, input workflow.NodeInput, request engine.Request, index int) expression.Context {
	scope := expressionContext(item, input, request, index)
	scope.KeepUndefined = true
	return scope
}

// filterPasses evaluates a filter whose values were resolved in scope, reading
// its dates in the same time zone as the expressions did. A long one stops with ctx.
func filterPasses(ctx context.Context, filter conditions.Filter, scope *expression.Context, settings map[string]any) (bool, error) {
	filter.Options.Zone, filter.Options.Context = scope.Location(), ctx
	filter.Options.Before020 = workflow.KeepsOldResults(settings)
	return conditions.Evaluate(filter)
}

// readFilter reads a node's condition parameter in either shape.
//
// The rich shape is n8n's — an ordered list of
// `{leftValue, operator: {type, operation}, rightValue}` with a combinator and
// an options bag — and it is what an imported workflow carries and what a newly
// saved node writes. The flat shape is `[{field, operator, value}]`, which is
// what KilasFlow's IF stored when it accepted exactly one condition over four
// operators, and a workflow saved then still has to run.
//
// The two are told apart by shape: the rich one is an object with a
// `conditions` key, the flat one is a bare array. There is no version flag,
// because a flag is a thing every hand-authored document has to remember.
func readFilter(value any, item workflow.Item) (conditions.Filter, error) {
	switch typed := value.(type) {
	case map[string]any:
		return richFilter(typed)
	case []any:
		return flatFilter(typed, item)
	case nil:
		// No conditions is not an error: a half-built Filter lets everything
		// through rather than making the workflow unrunnable.
		return conditions.Filter{Options: conditions.Options{CaseSensitive: true}}, nil
	default:
		return conditions.Filter{}, fmt.Errorf("conditions must be a list or a filter object")
	}
}

func richFilter(declared map[string]any) (conditions.Filter, error) {
	return conditions.Parse(declared)
}

// flatFilter reads the shape IF stored before this family shared an evaluator.
//
// Its `field` is a dotted path into the item rather than a resolved value, so
// it is read here — the rich shape resolves its left value as an expression
// long before this function sees it.
func flatFilter(list []any, item workflow.Item) (conditions.Filter, error) {
	filter := conditions.Filter{
		Combinator: conditions.CombineAnd,
		Options:    conditions.Options{CaseSensitive: true},
	}
	for index, entry := range list {
		row, ok := entry.(map[string]any)
		if !ok {
			return conditions.Filter{}, fmt.Errorf("condition %d is not an object", index)
		}
		field := textOf(row["field"])
		operation := textOf(row["operator"])
		if field == "" || operation == "" {
			return conditions.Filter{}, fmt.Errorf("condition %d requires field and operator; the other form is an object, "+
				`{"combinator":"and","conditions":[{"leftValue":…,"operator":{"type":"string","operation":"equals"},"rightValue":…}]}`, index)
		}
		switch operation {
		case "equals", "notEquals":
			if _, found := row["value"]; !found {
				return conditions.Filter{}, fmt.Errorf("condition %q requires value", operation)
			}
		case "exists", "notExists":
		default:
			return conditions.Filter{}, fmt.Errorf("condition operator %q is unsupported", operation)
		}
		filter.Conditions = append(filter.Conditions, conditions.Condition{
			LeftValue:  itemPath(item.JSON, field),
			RightValue: row["value"],
			// The old shape had no declared type, and its comparison was
			// `reflect.DeepEqual`. `string` with loose validation is the
			// closest honest reading: it compares what a user sees.
			Operator: conditions.Operator{Type: conditions.TypeString, Operation: operation},
		})
	}
	if len(filter.Conditions) == 0 {
		return conditions.Filter{}, fmt.Errorf("conditions must contain at least one condition")
	}
	return filter, nil
}

// itemPath reads a dotted path out of an item, or nil.
func itemPath(item map[string]any, path string) any {
	value, _ := lookupPath(item, path)
	return value
}

func textOf(value any) string {
	text, _ := value.(string)
	return text
}

// comparedBefore020 is what settingsSince020 says of a node that compares.
const comparedBefore020 = "A date condition reads Unix seconds, such as 1767225600, as a day in January 1970. A number condition takes an empty text for 0."
