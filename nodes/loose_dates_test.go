package nodes

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/jsrun"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// seenTask is an engine that runs nothing and keeps the task it was given.
type seenTask struct{ task jsrun.Task }

func (seen *seenTask) Run(_ context.Context, task jsrun.Task) (jsrun.Result, error) {
	seen.task = task
	return jsrun.Result{}, nil
}

// A step that runs JavaScript and was saved before 0.2.0 reads dates as it did then.
// A new one, one that was switched, and one that reads no date have nothing to keep.
func TestASavedScriptReadsDatesAsBefore(t *testing.T) {
	const source = "return new Date($json.at)"
	for _, step := range []struct {
		kind, key, source string
		settings          map[string]any
		saved, want       bool
	}{
		{JSCodeNodeType, "jsCode", source, nil, true, true},
		{CodeToolNodeType, "jsCode", source, nil, true, true},
		{SortNodeType, "code", source, nil, true, true},
		{JSCodeNodeType, "jsCode", source, nil, false, false},
		{JSCodeNodeType, "jsCode", source, map[string]any{workflow.OldResultsSetting: false}, true, false},
		{JSCodeNodeType, "jsCode", "return items.map((item) => item.json.updateDate)", nil, true, false},
	} {
		document := workflow.Document{Nodes: []workflow.Node{{ID: "step", Name: "Step", Type: step.kind, Settings: step.settings,
			Parameters: map[string]any{step.key: step.source, "type": "code"}}}}
		if step.saved {
			workflow.KeepOldResults(&document)
		}
		saved := document.Nodes[0]
		ir := workflow.IRNode{ID: saved.ID, Name: saved.Name, Type: saved.Type, TypeVersion: workflow.V(1), Parameters: saved.Parameters, Settings: saved.Settings}
		seen := &seenTask{}
		runtime := &JSCodeExecutor{runner: seen}
		input := workflow.NodeInput{"main": {{JSON: map[string]any{"at": "x"}}}}
		switch step.kind {
		case JSCodeNodeType:
			_, _ = runtime.Execute(context.Background(), ir, input, engine.Request{})
		case SortNodeType:
			_, _ = sortExecutor{javaScript: runtime}.Execute(context.Background(), ir, input, engine.Request{})
		case CodeToolNodeType:
			tool := codeTool{node: ir, source: step.source, javaScript: runtime}
			_, _ = tool.Invoke(context.Background(), json.RawMessage(`{"query":"x"}`))
		}
		if seen.task.Source == "" || seen.task.LooseDates != step.want {
			t.Errorf("%s, %q, saved %v, %v: ran %q with the old dates = %v, want %v",
				step.kind, step.source, step.saved, step.settings, seen.task.Source, seen.task.LooseDates, step.want)
		}
	}
}
