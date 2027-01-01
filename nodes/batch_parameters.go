package nodes

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// batchParameters is ir with the expressions in these parameters worked out, once, on
// the first item: for a step that takes all of its items together and so has no item
// of its own to work them out on. Read as it is written an expression is no value, and
// the step went on with its default: Limit kept one item whatever "Max items" said.
//
// One the panel does not show for the others is left as it is, for the step does not
// read it: an expression an earlier choice left behind must not stop it. What comes
// out is judged as what is written out is, and a choice has to be on its list.
func batchParameters(ir workflow.IRNode, input workflow.NodeInput, request engine.Request, definition func() node.Definition, keys ...string) (workflow.IRNode, error) {
	if !slices.ContainsFunc(keys, func(key string) bool { return holdsExpression(ir.Parameters[key]) }) {
		return ir, nil
	}
	var scope *expression.Context
	for _, port := range slices.Sorted(maps.Keys(input)) {
		if len(input[port]) > 0 {
			first := expressionContext(input[port][0], input, request, 0)
			scope = &first
			break
		}
	}
	if scope == nil {
		// No item, so nothing to work them out on and nothing they decide.
		return ir, nil
	}
	return parametersOn(*scope, ir, definition, keys...)
}

// parametersOn is ir with the expressions in these parameters worked out on one item.
func parametersOn(scope expression.Context, ir workflow.IRNode, definition func() node.Definition, keys ...string) (workflow.IRNode, error) {
	step := definition()
	ir.Parameters = maps.Clone(ir.Parameters)
	judged := maps.Clone(ir.Parameters)
	shown := map[string]any{}
	for _, declared := range step.Parameters {
		if value, set := ir.Parameters[declared.Key]; set {
			shown[declared.Key] = value
		} else {
			shown[declared.Key] = declared.Default
		}
	}
	// A parameter comes after those that decide whether it is shown.
	for _, declared := range step.Parameters {
		value := ir.Parameters[declared.Key]
		if !slices.Contains(keys, declared.Key) || !holdsExpression(value) || !property.VisibleProperty(declared, shown, step.Version.String()) {
			continue
		}
		resolved, err := expression.Resolve(map[string]any{declared.Key: value}, scope)
		if err != nil {
			return ir, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		value = resolved[declared.Key]
		if declared.Kind == node.PropertyOptions {
			if err := onTheList(declared, value); err != nil {
				return ir, fmt.Errorf("node %q: %w", ir.Name, err)
			}
		}
		ir.Parameters[declared.Key], shown[declared.Key] = value, value
		// A number is countParameter's to judge.
		if declared.Kind != node.PropertyNumber {
			judged[declared.Key] = value
		}
	}
	if err := step.Validate(workflow.Node{Parameters: judged}); err != nil {
		return ir, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	return ir, nil
}

// refuseUnlisted refuses a choice that is not on its parameter's list, where the panel
// shows it: read as it is, such a choice was the default without a word. It is for a
// ValidateNew, with the keys that the step's Validate does not check.
func refuseUnlisted(step node.Definition, parameters map[string]any, keys ...string) error {
	shown := map[string]any{}
	for _, declared := range step.Parameters {
		if shown[declared.Key] = parameters[declared.Key]; unwritten(shown[declared.Key]) {
			shown[declared.Key] = declared.Default
		}
	}
	for _, declared := range step.Parameters {
		if slices.Contains(keys, declared.Key) && !unwritten(parameters[declared.Key]) && property.VisibleProperty(declared, shown, step.Version.String()) {
			if err := onTheList(declared, parameters[declared.Key]); err != nil {
				return err
			}
		}
	}
	return nil
}

func onTheList(declared node.PropertyDefinition, value any) error {
	choices := make([]string, len(declared.Options))
	for index, option := range declared.Options {
		if choices[index] = fmt.Sprint(option.Value); choices[index] == value {
			return nil
		}
	}
	return fmt.Errorf("%q must be one of %s, not %s", declared.Label, strings.Join(choices, ", "), shownValue(value))
}

func holdsExpression(value any) bool {
	if expression.IsExpression(value) {
		return true
	}
	switch typed := value.(type) {
	case map[string]any:
		for _, nested := range typed {
			if holdsExpression(nested) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(typed, holdsExpression)
	}
	return false
}

// countParameter is a parameter that says how many, or otherwise when the author left
// it empty. An expression that comes to nothing is no count, and neither is one below
// least. A number written as text, as one out of a form or a query is, counts as that
// number.
func countParameter(authored, resolved map[string]any, key, label string, least, otherwise int) (int, error) {
	if value := authored[key]; value == nil || value == "" {
		return otherwise, nil
	}
	number, ok := numberIn(resolved[key])
	if !ok || math.IsNaN(number) || number < float64(least) {
		if datastoreBraced(authored[key]) {
			return 0, fmt.Errorf("%q holds %s as plain text: switch it to Expression", label, datastoreShown(authored[key]))
		}
		return 0, notANumber(label, fmt.Sprintf("a number of %d or more", least), resolved[key])
	}
	return int(min(number, math.MaxInt32)), nil
}

// shownValue is what an expression came to, for a sentence.
func shownValue(value any) string {
	if value == nil {
		return "empty"
	}
	return datastoreShown(value)
}
