package workflow_test

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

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
