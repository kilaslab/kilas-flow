package workflow_test

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// So is $itemIndex in a step that goes on after an error.
func TestAWorkflowFromBeforeKeepsTheItemsOfAStepThatGoesOn(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		settings map[string]any
		text     string
		want     bool
	}{
		{map[string]any{"onError": "continueRegularOutput"}, "{{ $('A').all()[$itemIndex].json.id }}", true},
		{map[string]any{"continueOnFail": true}, "{{ $input.first().json.id }}", true},
		{map[string]any{"onError": "continueErrorOutput"}, "{{ $json.id }}", false},
		{map[string]any{"onError": "stopWorkflow"}, "{{ $itemIndex }}", false},
		{nil, "{{ $itemIndex }}", false},
		{map[string]any{"onError": "continueRegularOutput"}, "{{ $('A').item.json.id }}", true},
		{map[string]any{"onError": "continueRegularOutput"}, "{{ $node['A'].json.id }}", true},
	} {
		old := workflow.Document{Nodes: []workflow.Node{{ID: "set", Type: "kilasflow.noOp", Settings: test.settings,
			Parameters: map[string]any{"id": map[string]any{"mode": "expression", "value": test.text}}}}}
		workflow.KeepOldResults(&old)
		if workflow.KeepsOldResults(old.Settings) != test.want {
			t.Errorf("%v %q keeps = %v, want %v", test.settings, test.text, !test.want, test.want)
		}
	}
}

// The expression can be in a node that is connected to the one that goes on.
func TestAWorkflowFromBeforeKeepsTheItemsOfAMemory(t *testing.T) {
	t.Parallel()
	old := workflow.Document{Nodes: []workflow.Node{
		{ID: "agent", Type: "kilasflow.aiAgent", Settings: map[string]any{"onError": "continueRegularOutput"}},
		{ID: "memory", Type: "kilasflow.memoryBuffer", Parameters: map[string]any{"sessionKey": map[string]any{"mode": "expression", "value": "{{ $input.first().json.phone }}"}}},
	}}
	workflow.KeepOldResults(&old)
	if !workflow.KeepsOldResults(old.Settings) {
		t.Error("the session key of the memory reads another item than before")
	}
}

// Edit Fields with the name of a place in a list goes on writing that name.
func TestEditFieldsFromBeforeKeepsItsNamesOfPlaces(t *testing.T) {
	t.Parallel()
	rows := func(name any) map[string]any {
		return map[string]any{"assignments": map[string]any{"assignments": []any{map[string]any{"name": name, "value": "a[0]"}}}}
	}
	for _, test := range []struct {
		parameters map[string]any
		want       bool
	}{
		{rows("choices[0].message"), true}, {rows("rows.0"), true}, {rows("a.0.b"), true},
		{rows(map[string]any{"mode": "expression", "value": "{{ $json.name }}"}), true},
		{map[string]any{"assignments": map[string]any{"a[0]": 1.0}}, true},
		{map[string]any{"assignments": map[string]any{"mode": "expression", "value": "{{ $json.rows }}"}}, true},
		{rows("a.b"), false}, {rows("v1.20x"), false}, {map[string]any{"assignments": map[string]any{"a": "b[0]"}}, false},
	} {
		old := workflow.Document{Nodes: []workflow.Node{{ID: "set", Type: "kilasflow.set", Parameters: test.parameters}}}
		workflow.KeepOldResults(&old)
		if got := workflow.KeepsOldResults(old.Nodes[0].Settings); got != test.want {
			t.Errorf("%v keeps its results = %v, want %v", test.parameters, got, test.want)
		}
	}
}

// A null inside a text is about every node, so the workflow has the mark, and only
// where it has such a text.
func TestAWorkflowFromBeforeKeepsItsNullsInTexts(t *testing.T) {
	t.Parallel()
	with := func(text string) workflow.Document {
		return workflow.Document{Settings: map[string]any{"timezone": "UTC"}, Nodes: []workflow.Node{{ID: "set", Type: "kilasflow.noOp",
			Parameters: map[string]any{"rows": []any{map[string]any{"mode": "expression", "value": text}}}}}}
	}
	for text, want := range map[string]bool{
		"Hello {{ $json.name }}": true, "{{ $json.a }} {{ $json.b }}": true, "{{ $json.a }}!": true,
		"{{ $json.a }}": false, " {{ $json.a }} ": false, "Hello": false,
	} {
		old, settings := with(text), map[string]any{}
		shared := old.Settings
		workflow.KeepOldResults(&old)
		if got := workflow.KeepsOldResults(old.Settings); got != want || len(shared) != 1 {
			t.Errorf("%q keeps its nulls = %v, want %v, the caller's settings are %v", text, got, want, shared)
		}
		// A copy from somebody who doesn't know the mark has it again, and one that says false doesn't.
		copied, off := with(text), with(text)
		off.Settings = map[string]any{workflow.OldResultsSetting: false}
		workflow.CarryOldResults(&copied, old)
		workflow.CarryOldResults(&off, old)
		if workflow.KeepsOldResults(copied.Settings) != want || workflow.KeepsOldResults(off.Settings) {
			t.Errorf("%q saved again = %v, switched off = %v", text, copied.Settings, off.Settings)
		}
		fresh := with(text)
		fresh.Settings = settings
		workflow.CarryOldResults(&fresh, with(text))
		if len(fresh.Settings) != 0 {
			t.Errorf("%q in a new workflow = %v", text, fresh.Settings)
		}
	}
}

// A trigger has no setting of its own for what a number is in a date condition, or an
// empty text in a number condition.
func TestATriggersFilterFromBeforeKeepsItsReading(t *testing.T) {
	t.Parallel()
	for kind, want := range map[string]bool{"dateTime": true, "number": true, "string": false} {
		old := workflow.Document{Nodes: []workflow.Node{{ID: "hook", Type: "kilasflow.webhook", Parameters: map[string]any{
			"triggerFilter": map[string]any{"conditions": []any{map[string]any{"operator": map[string]any{"type": kind, "operation": "after"}}}},
		}}}}
		workflow.KeepOldResults(&old)
		if got := workflow.KeepsOldResults(old.Settings); got != want {
			t.Errorf("a filter on a %s keeps its reading = %v, want %v", kind, got, want)
		}
	}
}
