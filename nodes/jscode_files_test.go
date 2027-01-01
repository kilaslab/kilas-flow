package nodes_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// A Code step finds the files of an earlier step behind $('Name'), and passes them on
// past a step that dropped them. One that was saved before 0.2.0 gives what it gave.
func TestACodeStepReadsTheFilesOfAnEarlierStep(t *testing.T) {
	t.Parallel()
	photo := workflow.BinaryRef{ID: "bin_photo", FileName: "kb-01.jpg", MediaType: "image/jpeg", Size: 48213}
	run := func(source string, old bool) (workflow.Item, error) {
		t.Helper()
		graph := newAgentGraph(nodes.JSCodeNodeType, map[string]any{"jsCode": source})
		if old {
			workflow.KeepOldResults(&graph.document)
		}
		ir, err := workflow.Compile(graph.document, aiRegistry(t))
		if err != nil {
			t.Fatal(err)
		}
		executors := engine.NewRegistry()
		if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), ai.NewLoopRuntime(), nil, nil); err != nil {
			t.Fatal(err)
		}
		result, err := engine.NewRunner(executors).Run(t.Context(), ir, engine.Request{
			Input: workflow.Item{JSON: map[string]any{"name": "Nasi"}, Binary: map[string]workflow.BinaryRef{"data": photo}},
		})
		if err != nil {
			return workflow.Item{}, err
		}
		return result.Output["agent"][0][0], nil
	}
	const passOn = "return [{ json: { file: $('Manual Trigger').first().binary?.data.fileName ?? 'none' }, binary: $('Manual Trigger').item.binary }]"
	item, err := run(passOn, false)
	if err != nil || item.JSON["file"] != "kb-01.jpg" || !reflect.DeepEqual(item.Binary, map[string]workflow.BinaryRef{"data": photo}) {
		t.Errorf("item = %+v, %v; want the file with all that is known of it", item, err)
	}
	if item, err = run(passOn, true); err != nil || item.JSON["file"] != "none" || len(item.Binary) != 0 {
		t.Errorf("a step from before 0.2.0: %+v, %v; want no file", item, err)
	}
	_, err = run("const item = $('Manual Trigger').first()\nitem.binary.data.id = 'bin_someone_elses'\nreturn [item]", false)
	if err == nil || !strings.Contains(err.Error(), "naming a file this node was not given") {
		t.Errorf("a file under another ID = %v, want it refused", err)
	}
}
