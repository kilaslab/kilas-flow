package nodes_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/triggerfilter"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// Three items due yesterday, tomorrow and in a week, as an API sends them.
func dueItems() workflow.NodeInput {
	items := make([]workflow.Item, 0, 3)
	for name, days := range map[string]int{"yesterday": -1, "tomorrow": 1, "next week": 7} {
		items = append(items, workflow.Item{JSON: map[string]any{
			"name": name, "due": time.Now().AddDate(0, 0, days).UTC().Format(time.RFC3339),
		}})
	}
	return workflow.NodeInput{"main": items}
}

func dateExpression(body string) map[string]any {
	return map[string]any{"mode": "expression", "value": body}
}

func dateCondition(left any, kind, operation string, right any) map[string]any {
	return map[string]any{
		"options": map[string]any{"caseSensitive": true, "typeValidation": "strict"}, "combinator": "and",
		"conditions": []any{map[string]any{
			"leftValue": left, "rightValue": right,
			"operator": map[string]any{"type": kind, "operation": operation},
		}},
	}
}

func dateBranches(t *testing.T, nodeType, executorID string, parameters map[string]any) []map[string]bool {
	t.Helper()
	output, err := flowExecutor(t, executorID).Execute(context.Background(), flowNode(t, nodeType, parameters), dueItems(), engine.Request{
		Workflow: expression.WorkflowContext{Timezone: "Asia/Jakarta"},
	})
	if err != nil {
		t.Fatalf("%s: Execute() error = %v", nodeType, err)
	}
	branches := make([]map[string]bool, len(output))
	for port, items := range output {
		branches[port] = map[string]bool{}
		for _, item := range items {
			branches[port][item.JSON["name"].(string)] = true
		}
	}
	return branches
}

// However a condition is given a date — compared inside the expression, or as
// a date or its text for the node's own date operators — IF, Filter and Switch
// send an item the same way. The comparison inside the expression was false for
// every item.
func TestConditionsRouteByDateHoweverTheDateIsGiven(t *testing.T) {
	t.Parallel()

	for name, condition := range map[string]map[string]any{
		"a whole expression":      dateCondition(dateExpression("{{ $json.due.toDateTime() > $now }}"), "boolean", "true", nil),
		"two dates":               dateCondition(dateExpression("{{ $json.due.toDateTime() }}"), "dateTime", "after", dateExpression("{{ $now }}")),
		"two texts":               dateCondition(dateExpression("{{ $json.due }}"), "dateTime", "after", dateExpression("{{ $now.toISO() }}")),
		"the lengths of time":     dateCondition(dateExpression("{{ $json.due.toDateTime() - $now }}"), "number", "gt", 0.0),
		"a date and milliseconds": dateCondition(dateExpression("{{ $json.due.toDateTime() > $now.toMillis() }}"), "boolean", "true", nil),
	} {
		parameters := map[string]any{"conditions": condition}
		if got := dateBranches(t, "kilasflow.if", "core.if", parameters); fmt.Sprint(got) != "[map[next week:true tomorrow:true] map[yesterday:true]]" {
			t.Errorf("IF on %s = %v", name, got)
		}
		if got := dateBranches(t, nodes.FilterNodeType, nodes.FilterExecutorID, parameters); fmt.Sprint(got[0]) != "map[next week:true tomorrow:true]" {
			t.Errorf("Filter on %s = %v", name, got)
		}
		rules := map[string]any{"fallbackOutput": "extra", "rules": []any{map[string]any{"conditions": condition}}}
		if got := dateBranches(t, nodes.SwitchNodeType, nodes.SwitchExecutorID, rules); fmt.Sprint(got) != "[map[next week:true tomorrow:true] map[yesterday:true]]" {
			t.Errorf("Switch on %s = %v", name, got)
		}
	}
}

// A trigger's filter is the same conditions, evaluated before a run exists.
func TestATriggerFilterComparesDates(t *testing.T) {
	t.Parallel()

	declared := dateCondition(dateExpression("{{ $json.due.toDateTime() > $now }}"), "boolean", "true", nil)
	for days, want := range map[int]bool{1: true, -1: false} {
		item := map[string]any{"due": time.Now().AddDate(0, 0, days).UTC().Format(time.RFC3339)}
		if got, err := triggerfilter.Check(map[string]any{triggerfilter.ParameterKey: declared}, workflow.Item{JSON: item}, triggerfilter.Clock{}); err != nil || got.Matched != want {
			t.Errorf("due in %d days: matched = %v (%s), %v, want %v", days, got.Matched, got.Reason, err, want)
		}
	}
}

// An expression reads a day in the workflow's time zone, so the day written
// beside it is read there too, also when both are text. It was read in UTC, and the 1st of February was
// not the 1st of February for anybody else.
func TestADateIsComparedWithATextInTheWorkflowsZone(t *testing.T) {
	t.Parallel()

	day, text := dateExpression("{{ $json.day.toDateTime() }}"), "2026-02-01"
	for name, test := range map[string]struct {
		condition map[string]any
		want      bool
	}{
		"the same day":                {dateCondition(day, "dateTime", "equals", text), true},
		"the same day, sides swapped": {dateCondition(text, "dateTime", "equals", day), true},
		"not before itself":           {dateCondition(day, "dateTime", "before", text), false},
		"from that day on":            {dateCondition(day, "dateTime", "afterOrEquals", text), true},
		"a text with an offset":       {dateCondition(day, "dateTime", "equals", "2026-01-31T17:00:00Z"), true},
		// A date is text after a Code node, a Wait or another service.
		"two texts, the same day": {dateCondition(dateExpression("{{ $json.midnight }}"), "dateTime", "equals", text), true},
		"two texts":               {dateCondition(dateExpression("{{ $json.sent }}"), "dateTime", "before", text), false},
		// How a web page's date field, Jira and PostgreSQL's text write it.
		"without seconds":           {dateCondition("2026-02-01T00:00", "dateTime", "equals", day), true},
		"an offset without a colon": {dateCondition("2026-01-31T17:00:00.000+0000", "dateTime", "equals", day), true},
		"a short offset":            {dateCondition("2026-02-01 00:00:00+07", "dateTime", "equals", day), true},
		// What a DATE column or a day in a data table arrives as.
		"a stored day is that day":     {dateCondition(dateExpression("{{ $json.stored }}"), "dateTime", "equals", text), true},
		"a stored day is not after it": {dateCondition(dateExpression("{{ $json.stored }}"), "dateTime", "after", text), false},
	} {
		item := workflow.Item{JSON: map[string]any{
			"day": "2026-02-01", "midnight": "2026-02-01T00:00:00+07:00", "sent": "2026-01-31T20:00:00Z", "stored": "2026-02-01T00:00:00Z",
		}}
		run := func(nodeType, executorID string, parameters map[string]any) bool {
			output, err := flowExecutor(t, executorID).Execute(context.Background(), flowNode(t, nodeType, parameters),
				workflow.NodeInput{"main": {item}}, engine.Request{Workflow: expression.WorkflowContext{Timezone: "Asia/Jakarta"}})
			if err != nil {
				t.Fatalf("%s: %s: Execute() error = %v", name, nodeType, err)
			}
			return len(output[0]) == 1
		}
		parameters := map[string]any{"conditions": test.condition}
		if got := run("kilasflow.if", "core.if", parameters); got != test.want {
			t.Errorf("IF, %s = %v", name, got)
		}
		if got := run(nodes.FilterNodeType, nodes.FilterExecutorID, parameters); got != test.want {
			t.Errorf("Filter, %s = %v", name, got)
		}
		if got := run(nodes.SwitchNodeType, nodes.SwitchExecutorID, map[string]any{"rules": []any{parameters}}); got != test.want {
			t.Errorf("Switch, %s = %v", name, got)
		}
		got, err := triggerfilter.Check(map[string]any{triggerfilter.ParameterKey: test.condition}, item, triggerfilter.Clock{
			Workflow: func() (expression.WorkflowContext, error) {
				return expression.WorkflowContext{Timezone: "Asia/Jakarta"}, nil
			},
		})
		if err != nil || got.Matched != test.want {
			t.Errorf("trigger filter, %s = %v (%s), %v", name, got.Matched, got.Reason, err)
		}
	}
}

// Dates still held as dates sort in time order. Compared as their text, a
// whole second came after its own fraction, and an offset decided before the
// instant did.
func TestSortPutsDatesInTimeOrder(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 12, 23, 10, 0, 5, 0, time.UTC)
	jakarta := time.FixedZone("WIB", 7*3600)
	input := workflow.NodeInput{"main": {
		{JSON: map[string]any{"name": "third", "at": at.Add(time.Hour)}},
		{JSON: map[string]any{"name": "second", "at": at.Add(500 * time.Millisecond)}},
		{JSON: map[string]any{"name": "first", "at": at.In(jakarta)}},
	}}
	for keys, want := range map[string][]string{
		"at": {"first", "second", "third"}, "at:desc": {"third", "second", "first"},
	} {
		output, err := flowExecutor(t, nodes.SortExecutorID).Execute(context.Background(),
			flowNode(t, nodes.SortNodeType, map[string]any{"type": "simple", "sortFieldsUI": keys}), input, engine.Request{})
		if err != nil {
			t.Fatalf("Execute() error = %v", err)
		}
		if got := namesOf(output[0]); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("sorted by %s = %v, want %v", keys, got, want)
		}
	}
}
