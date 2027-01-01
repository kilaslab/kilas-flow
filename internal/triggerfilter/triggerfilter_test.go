package triggerfilter

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// checked is Check without a clock of its own.
func checked(t *testing.T, parameters, item map[string]any) Result {
	t.Helper()
	result, err := Check(parameters, workflow.Item{JSON: item}, Clock{})
	if err != nil {
		t.Fatalf("Check() error = %v", err)
	}
	return result
}

func expr(template string) map[string]any {
	return map[string]any{"mode": "expression", "value": template}
}

func channelFilter(channel string) map[string]any {
	return map[string]any{
		"combinator": "and",
		"options":    map[string]any{"caseSensitive": true, "typeValidation": "loose"},
		"conditions": []any{
			map[string]any{
				"leftValue":  expr("{{ $json.body.channel }}"),
				"rightValue": channel,
				"operator":   map[string]any{"type": "string", "operation": "equals"},
			},
		},
	}
}

func TestCheckWithoutAFilterMatchesEveryItem(t *testing.T) {
	for name, parameters := range map[string]map[string]any{
		"no parameters": nil,
		"absent key":    {"path": "orders"},
		"explicit null": {ParameterKey: nil},
		"no conditions": {ParameterKey: map[string]any{"conditions": []any{}}},
		"empty object":  {ParameterKey: map[string]any{}},
	} {
		t.Run(name, func(t *testing.T) {
			if result := checked(t, parameters, map[string]any{"body": map[string]any{}}); !result.Matched {
				t.Fatalf("Check() = %+v, want a match", result)
			}
		})
	}
}

func TestCheckResolvesExpressionsAgainstTheTriggerItem(t *testing.T) {
	parameters := map[string]any{ParameterKey: channelFilter("whatsapp")}

	matched := checked(t, parameters, map[string]any{"body": map[string]any{"channel": "whatsapp"}})
	if !matched.Matched || matched.Reason != "" {
		t.Fatalf("matching item: Check() = %+v, want a match with no reason", matched)
	}

	filtered := checked(t, parameters, map[string]any{"body": map[string]any{"channel": "email"}})
	if filtered.Matched {
		t.Fatal("non-matching item: Check() matched, want it filtered out")
	}
	if !strings.Contains(filtered.Reason, "did not match") {
		t.Fatalf("non-matching item: reason = %q, want it to say the event did not match", filtered.Reason)
	}
}

// An event without the field a filter compares does not pass as a small number.
func TestCheckKeepsAMissingFieldApartFromANullOne(t *testing.T) {
	parameters := map[string]any{ParameterKey: map[string]any{"conditions": []any{map[string]any{
		"leftValue": expr("{{ $json.stock }}"), "rightValue": 5.0, "operator": map[string]any{"type": "number", "operation": "lt"},
	}}}}
	if result := checked(t, parameters, map[string]any{"id": 1.0}); result.Matched || !strings.Contains(result.Reason, "did not match") {
		t.Errorf("Check(no stock) = %+v, want an event that did not match", result)
	}
	if result := checked(t, parameters, map[string]any{"stock": nil}); !result.Matched {
		t.Errorf("Check(null stock) = %+v, want a match", result)
	}
}

func TestCheckCombinesConditionsWithOr(t *testing.T) {
	filter := map[string]any{
		"combinator": "or",
		"conditions": []any{
			map[string]any{
				"leftValue": expr("{{ $json.payload.text }}"), "rightValue": "refund",
				"operator": map[string]any{"type": "string", "operation": "contains"},
			},
			map[string]any{
				"leftValue": expr("{{ $json.payload.isGroup }}"),
				"operator":  map[string]any{"type": "boolean", "operation": "false", "singleValue": true},
			},
		},
	}
	parameters := map[string]any{ParameterKey: filter}

	cases := []struct {
		name string
		item map[string]any
		want bool
	}{
		{"keyword in a group", map[string]any{"payload": map[string]any{"text": "I want a refund", "isGroup": true}}, true},
		{"direct message without keyword", map[string]any{"payload": map[string]any{"text": "hello", "isGroup": false}}, true},
		{"group without keyword", map[string]any{"payload": map[string]any{"text": "hello", "isGroup": true}}, false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := checked(t, parameters, testCase.item).Matched; got != testCase.want {
				t.Fatalf("Check().Matched = %v, want %v", got, testCase.want)
			}
		})
	}
}

func TestCheckFiltersOutWhenTheFilterCannotBeEvaluated(t *testing.T) {
	strict := map[string]any{
		"options": map[string]any{"typeValidation": "strict"},
		"conditions": []any{
			map[string]any{
				"leftValue": expr("{{ $json.body.count }}"), "rightValue": 3,
				"operator": map[string]any{"type": "number", "operation": "gt"},
			},
		},
	}
	result := checked(t, map[string]any{ParameterKey: strict}, map[string]any{"body": map[string]any{"count": "many"}})
	if result.Matched {
		t.Fatal("a strict type failure matched, want the event filtered out")
	}
	if !strings.Contains(result.Reason, "could not be evaluated") {
		t.Fatalf("reason = %q, want it to say the filter could not be evaluated", result.Reason)
	}
}

func TestCheckFiltersOutAMalformedFilter(t *testing.T) {
	for name, declared := range map[string]any{
		"a string":           "channel == whatsapp",
		"a condition string": map[string]any{"conditions": []any{"nope"}},
		"no operator":        map[string]any{"conditions": []any{map[string]any{"leftValue": "a"}}},
	} {
		t.Run(name, func(t *testing.T) {
			result := checked(t, map[string]any{ParameterKey: declared}, map[string]any{})
			if result.Matched || result.Reason == "" {
				t.Fatalf("Check() = %+v, want it filtered out with a reason", result)
			}
		})
	}
}

func TestPropertyIsAnOptionalConditionsParameter(t *testing.T) {
	definition := Property()
	if definition.Key != ParameterKey {
		t.Fatalf("Key = %q, want %q", definition.Key, ParameterKey)
	}
	if definition.Required {
		t.Fatal("the trigger filter must be optional: a trigger without one runs for every event")
	}
	if definition.Kind != "conditions" {
		t.Fatalf("Kind = %q, want conditions", definition.Kind)
	}
}

// `$now` and `$today` are the workflow's, not UTC's: at 03:00 in Jakarta it is
// still the day before in London.
func TestCheckReadsTheClockInTheWorkflowsZone(t *testing.T) {
	now := time.Date(2026, 12, 23, 20, 0, 0, 0, time.UTC)
	for name, test := range map[string]struct {
		left, right any
		zone        string
		want        bool
	}{
		"today is the local day":      {expr("{{ $today.day }}"), 24, "Asia/Jakarta", true},
		"and not the day in UTC":      {expr("{{ $today.day }}"), 23, "Asia/Jakarta", false},
		"now is the local hour":       {expr("{{ $now.hour }}"), 3, "Asia/Jakarta", true},
		"west of UTC":                 {expr("{{ $now.hour }}"), 15, "America/New_York", true},
		"no zone is UTC":              {expr("{{ $today.day }}"), 23, "", true},
		"a date without an offset":    {expr("{{ $json.at.toDateTime().toUTC().hour }}"), 1, "Asia/Jakarta", true},
		"a clock on the right side":   {24, expr("{{ $today.day }}"), "Asia/Jakarta", true},
		"the instant is the same one": {expr("{{ $now.toMillis() }}"), float64(now.UnixMilli()), "Asia/Jakarta", true},
	} {
		t.Run(name, func(t *testing.T) {
			filter := map[string]any{"combinator": "and", "options": map[string]any{"typeValidation": "loose"}, "conditions": []any{map[string]any{
				"leftValue": test.left, "rightValue": test.right,
				"operator": map[string]any{"type": "number", "operation": "equals"},
			}}}
			result, err := Check(map[string]any{ParameterKey: filter}, workflow.Item{JSON: map[string]any{"at": "2026-12-24T08:00:00"}},
				Clock{Now: now, Workflow: func() (expression.WorkflowContext, error) {
					return expression.WorkflowContext{Timezone: test.zone}, nil
				}})
			if err != nil || result.Matched != test.want {
				t.Fatalf("Check() = %+v, %v, want matched = %v", result, err, test.want)
			}
		})
	}
}

// Asking for the zone can take a read of the workflow. A filter without an
// expression does not ask, and a zone that cannot be read decides nothing.
func TestCheckAsksForTheZoneOnlyWhenItMayMatter(t *testing.T) {
	broken := Clock{Workflow: func() (expression.WorkflowContext, error) {
		return expression.WorkflowContext{}, errors.New("the database is away")
	}}

	fixed := map[string]any{"conditions": []any{map[string]any{
		"leftValue": "a", "rightValue": "a", "operator": map[string]any{"type": "string", "operation": "equals"},
	}}}
	for name, parameters := range map[string]map[string]any{"no filter": nil, "no expression": {ParameterKey: fixed}} {
		if result, err := Check(parameters, workflow.Item{}, broken); err != nil || !result.Matched {
			t.Errorf("%s: Check() = %+v, %v, want a match", name, result, err)
		}
	}
	if result, err := Check(map[string]any{ParameterKey: channelFilter("whatsapp")}, workflow.Item{}, broken); err == nil {
		t.Errorf("Check() = %+v, want the failed read as an error", result)
	}
}

// A filter saved before 0.2.0 reads a number as milliseconds, so 1767225600 is in 1970.
func TestCheckReadsUnixSecondsAsTheWorkflowDoes(t *testing.T) {
	t.Parallel()
	parameters := map[string]any{ParameterKey: map[string]any{
		"options": map[string]any{"typeValidation": "loose"},
		"conditions": []any{map[string]any{
			"leftValue": expr("{{ $json.created }}"), "rightValue": "2025-01-01", "operator": map[string]any{"type": "dateTime", "operation": "after"},
		}},
	}}
	for _, saved := range []bool{true, false} {
		clock := Clock{Workflow: func() (expression.WorkflowContext, error) { return expression.WorkflowContext{NullsAsText: saved}, nil }}
		result, err := Check(parameters, workflow.Item{JSON: map[string]any{"created": 1767225600.0}}, clock)
		if err != nil || result.Matched == saved {
			t.Errorf("saved before 0.2.0 = %v: %+v, %v", saved, result, err)
		}
	}
}

// A filter saved before 0.2.0 was written against "order null", and goes on letting it in.
func TestCheckWritesANullInATextAsTheWorkflowDoes(t *testing.T) {
	t.Parallel()
	parameters := map[string]any{ParameterKey: map[string]any{"conditions": []any{map[string]any{
		"leftValue": expr("order {{ $json.id }}"), "rightValue": "order null", "operator": map[string]any{"type": "string", "operation": "equals"},
	}}}}
	for _, saved := range []bool{true, false} {
		clock := Clock{Workflow: func() (expression.WorkflowContext, error) { return expression.WorkflowContext{NullsAsText: saved}, nil }}
		result, err := Check(parameters, workflow.Item{JSON: map[string]any{"id": nil}}, clock)
		if err != nil || result.Matched != saved {
			t.Errorf("saved before 0.2.0 = %v: %+v, %v", saved, result, err)
		}
	}
}
