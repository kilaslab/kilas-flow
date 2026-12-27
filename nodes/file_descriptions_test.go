package nodes_test

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The rows of a file share the description of it that expressions read. A step that puts
// it into its items and changes it there changes it for one row, not for its neighbours,
// for the step the rows came from or for the next run of a loop.
func TestARowThatChangesItsFileLeavesTheOthersAsTheyWere(t *testing.T) {
	t.Parallel()

	files, err := binary.NewFileStore(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	store := binary.For(files, "tenant-1", "exec-1")
	file, err := store.Put("rows.csv", "text/csv", strings.NewReader("n\n0\n1\n2\n3\n"))
	if err != nil {
		t.Fatal(err)
	}
	expression := func(text string) map[string]any { return map[string]any{"mode": "expression", "value": text} }
	document := workflow.Document{
		ID: "wf", Name: "wf", SchemaVersion: workflow.CurrentSchemaVersion, Settings: map[string]any{},
		Nodes: []workflow.Node{
			ragNode("start", "kilasflow.manual", map[string]any{}),
			ragNode("up", nodes.ExtractFromFileNodeType, map[string]any{"operation": "csv"}),
			// The whole description, from three places, and then a field in each.
			ragNode("set", "kilasflow.set", map[string]any{"include": "all", "assignments": map[string]any{"assignments": []any{
				map[string]any{"name": "own", "type": "object", "value": expression("{{ $binary.data }}")},
				map[string]any{"name": "paired", "type": "object", "value": expression("{{ $('up').item.binary }}")},
				map[string]any{"name": "first", "type": "object", "value": expression("{{ $('up').first().binary }}")},
				map[string]any{"name": "own.fileName", "type": "string", "value": expression("set {{ $json.n }}")},
				map[string]any{"name": "paired.data.fileName", "type": "string", "value": expression("set {{ $json.n }}")},
				map[string]any{"name": "first.data.fileName", "type": "string", "value": expression("set {{ $json.n }}")},
			}}}),
			ragNode("code", nodes.JSCodeNodeType, map[string]any{"jsCode": `
				for (const item of items) {
					item.json.before = [item.json.own.fileName, item.json.paired.data.fileName, item.json.first.data.fileName, item.binary.data.fileName].join();
					item.json.own.mimeType = "own " + item.json.n;
					item.json.paired.data.fileSize = "paired " + item.json.n;
					item.binary.data.fileName = "code " + item.json.n;
				}
				return items;`}),
			ragNode("end", "kilasflow.set", map[string]any{"include": "all", "assignments": map[string]any{"assignments": []any{
				map[string]any{"name": "after", "type": "string", "value": expression("{{ $('up').all().map(i => i.binary.data.fileName + ' ' + i.binary.data.mimeType + ' ' + i.binary.data.fileSize).join() }}")},
				map[string]any{"name": "mine", "type": "string", "value": expression("{{ $binary.data.fileName }}")},
			}}}),
		},
		Connections: []workflow.Connection{ragMain("start", "main", "up"), ragMain("up", "main", "set"), ragMain("set", "main", "code"), ragMain("code", "main", "end")},
	}
	ir, err := workflow.Compile(document, aiRegistry(t))
	if err != nil {
		t.Fatal(err)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatal(err)
	}
	result, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{
		Input: workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": file}}, Binaries: store,
		Execution: engine.ExecutionContext{ID: "exec-1", TenantID: "tenant-1", WorkflowID: "wf"}, TriggerNodeID: "start",
	})
	if err != nil {
		t.Fatal(err)
	}
	var rows []workflow.Item
	for _, run := range result.NodeRuns {
		if run.NodeID == "end" {
			rows = run.Output[0]
		}
	}
	if len(rows) != 4 {
		encoded, _ := json.Marshal(result.NodeRuns)
		t.Fatalf("%d rows: %s", len(rows), encoded)
	}
	for index, row := range rows {
		n := fmt.Sprint(index)
		description := func(name, kind string, size any) map[string]any {
			return map[string]any{"fileName": name, "fileExtension": "csv", "mimeType": kind, "fileSize": size}
		}
		for field, want := range map[string]any{
			"own":    description("set "+n, "own "+n, 10.0),
			"paired": map[string]any{"data": description("set "+n, "text/csv", "paired "+n)},
			"first":  map[string]any{"data": description("set "+n, "text/csv", 10.0)},
			"before": strings.Repeat("set "+n+",", 3) + "rows.csv",
			"after":  strings.TrimSuffix(strings.Repeat("rows.csv text/csv 10,", 4), ","),
			"mine":   "code " + n,
		} {
			if got := row.JSON[field]; !reflect.DeepEqual(got, want) {
				t.Errorf("row %d: %s is %#v, want %#v", index, field, got, want)
			}
		}
	}
}
