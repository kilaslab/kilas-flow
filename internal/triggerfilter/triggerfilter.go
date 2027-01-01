// Package triggerfilter decides, before anything is queued, whether a trigger
// item is one its workflow wants to run for.
//
// A workflow listening to a high-volume source — every inbound message a host
// receives, every delivery to a busy webhook — usually cares about a slice of
// it: one channel, direct messages only, a keyword. Filtering inside the
// workflow works, but every event then becomes an execution: a queue slot, a
// worker claim, a history row and a run against the tenant's quota, all to
// discard the item at the first node. A trigger filter answers the same
// question at the boundary instead, so an event the workflow would discard
// never becomes an execution at all.
//
// # The shape is the IF node's
//
// The parameter is the same conditions value IF, Filter and Switch carry —
// n8n's rich filter shape — evaluated by the same evaluator, with its left and
// right values resolved as expressions against the trigger item. So
// `{{ $json.body.channel }}` in a webhook trigger's filter reads exactly what
// the same expression reads in the first node after the trigger.
//
// # A filter that cannot be evaluated filters out
//
// A condition that fails to evaluate — a strict type check refusing a value,
// an expression naming a field the item does not have under strict
// validation — keeps the event out, with the error as the reason. The
// parameter reads "only run when", and an event nobody could show matches is
// not one the author asked to run for. The reason is returned rather than
// swallowed so the boundary can log it and answer it.
//
// # The clock is the workflow's
//
// `$now` and `$today` read the zone the run itself would: a filter for "today"
// that compared with UTC's day let events in, and kept them out, by the wrong
// calendar for part of every day.
package triggerfilter

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/conditions"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// ParameterKey is the trigger parameter holding the filter.
//
// Not `filter`: a pack trigger declares its own parameters, and a pack whose
// service has a "filter" setting of its own would collide with it. The key is
// reserved on every trigger that carries the property.
const ParameterKey = "triggerFilter"

// Property is the parameter definition every filterable trigger carries.
//
// Optional and empty by default: a trigger with no conditions runs for every
// event, which is what it did before the property existed.
func Property() property.PropertyDefinition {
	return property.PropertyDefinition{
		Key:   ParameterKey,
		Label: "Only run when",
		Kind:  property.KindConditions,
		Description: "Conditions checked against the trigger item before a run is queued. An event that does " +
			"not match is acknowledged and dropped without creating an execution. Leave empty to run for every event.",
	}
}

// Result is the outcome of checking one trigger item.
type Result struct {
	// Matched reports whether the item may start a run.
	Matched bool
	// Reason says why an item was filtered out. Empty when Matched.
	Reason string
}

// Clock is what `$now` and `$today` read in a filter.
type Clock struct {
	// Workflow answers the workflow's zone, and whether it writes a null inside a text
	// as the word null, as one saved before 0.2.0 does. It is asked only by a filter
	// with an expression in it, because the answer can take a read of the
	// workflow. Nil means UTC, and no such word.
	Workflow func() (expression.WorkflowContext, error)
	// Now is the present. Zero means the time of the check.
	Now time.Time
	// Context stops a condition that takes long once it is over. Nil never does.
	Context context.Context
}

// Check evaluates a trigger's filter against the item the trigger would emit.
//
// parameters is the trigger node's own configuration, as the binding or
// subscription carries it; an absent or empty filter matches. item is the
// trigger item, exposed to expressions as `$json` and `$binary`.
//
// An error means that the workflow could not be read, so nothing was decided about
// the event: the caller has it sent again rather than dropping it.
func Check(parameters map[string]any, item workflow.Item, clock Clock) (Result, error) {
	declared, present := parameters[ParameterKey]
	if !present || declared == nil {
		return Result{Matched: true}, nil
	}
	return CheckFilter(declared, item, clock)
}

// CheckFilter evaluates a filter value already read out of a trigger's
// parameters.
func CheckFilter(declared any, item workflow.Item, clock Clock) (Result, error) {
	if declared == nil {
		return Result{Matched: true}, nil
	}
	if item.JSON == nil {
		item.JSON = map[string]any{}
	}
	var of expression.WorkflowContext
	if clock.Workflow != nil && hasExpression(declared) {
		var err error
		if of, err = clock.Workflow(); err != nil {
			return Result{}, err
		}
	}
	return check(clock.Context, declared, expression.Context{
		JSON: item.JSON, Binary: item.FileMetadata(), Now: clock.Now, Timezone: of.Timezone, Workflow: of,
	}), nil
}

// hasExpression reports whether any text in a filter holds a template.
func hasExpression(value any) bool {
	switch typed := value.(type) {
	case string:
		return strings.Contains(typed, "{{")
	case []any:
		return slices.ContainsFunc(typed, hasExpression)
	case map[string]any:
		for _, entry := range typed {
			if hasExpression(entry) {
				return true
			}
		}
	}
	return false
}

func check(ctx context.Context, declared any, scope expression.Context) Result {
	// A field the event does not have compares differently from a null one.
	scope.KeepUndefined = true
	resolved, err := expression.Resolve(map[string]any{ParameterKey: declared}, scope)
	if err != nil {
		return Result{Reason: fmt.Sprintf("the trigger filter could not be evaluated: %v", err)}
	}
	shape, ok := resolved[ParameterKey].(map[string]any)
	if !ok {
		return Result{Reason: "the trigger filter is not a conditions object"}
	}
	filter, err := conditions.Parse(shape)
	if err != nil {
		return Result{Reason: fmt.Sprintf("the trigger filter is malformed: %v", err)}
	}
	filter.Options.Zone, filter.Options.Context = scope.Location(), ctx
	// A workflow from before 0.2.0 read every number as milliseconds here too.
	filter.Options.SecondsAreMillis = scope.Workflow.NullsAsText
	matched, err := conditions.Evaluate(filter)
	if err != nil {
		return Result{Reason: fmt.Sprintf("the trigger filter could not be evaluated: %v", err)}
	}
	if !matched {
		return Result{Reason: "the event did not match the trigger filter"}
	}
	return Result{Matched: true}
}
