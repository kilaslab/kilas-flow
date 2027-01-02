package expression_test

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/jsrun"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// fileItems are three items: two files, none, and one without a name or type.
func fileItems() []workflow.Item {
	return []workflow.Item{
		{JSON: map[string]any{"n": 1.0}, Binary: map[string]workflow.BinaryRef{
			"data":  {ID: "bin_secret1", FileName: "Invoice 7.PDF", MediaType: "application/pdf", Size: 82},
			"photo": {ID: "bin_secret2", FileName: "me.jpg", MediaType: "image/jpeg", Size: 1024},
		}},
		{JSON: map[string]any{"n": 2.0, "binary": "a field of its own"}},
		{JSON: map[string]any{"n": 3.0}, Binary: map[string]workflow.BinaryRef{"data": {ID: "bin_secret3"}}},
	}
}

func fileContext(index int, lists *expression.Lists) expression.Context {
	items := fileItems()
	data := make([]map[string]any, len(items))
	for position, item := range items {
		data[position] = item.JSON
	}
	files := workflow.FilesOf(items)
	return expression.Context{
		JSON: items[index].JSON, Binary: items[index].FileMetadata(), ItemIndex: index, Lists: lists,
		Input: map[string][]map[string]any{"main": data}, InputFiles: map[string][]workflow.ItemFiles{"main": files},
		NodeItems: map[string]expression.NodeItem{"Up": {
			JSON: data[0], Binary: files[0].Metadata(), Items: data, Files: files, OutputLengths: []int{1, 2}, Paired: data[index], PairedFiles: files[index],
		}},
		NodeBranches: map[string]int{"Up": 1},
	}
}

func TestExpressionsReadAnItemsFiles(t *testing.T) {
	t.Parallel()

	for template, want := range map[string]any{
		`{{ $binary.data.fileName }}`:                                                  "Invoice 7.PDF",
		`{{ $binary.data.fileExtension }}`:                                             "PDF",
		`{{ $binary.data.mimeType }}`:                                                  "application/pdf",
		`{{ $binary.data.fileSize }}`:                                                  82.0,
		`{{ $binary['photo'].mimeType.startsWith('image/') }}`:                         true,
		`{{ Object.keys($binary).sort().join() }}`:                                     "data,photo",
		`{{ Object.values($binary).map(f => f.fileSize).reduce((a, b) => a + b, 0) }}`: 1106.0,
		`{{ $input.item.binary.data.fileName }}`:                                       "Invoice 7.PDF",
		`{{ $input.first().binary.photo.fileName }}`:                                   "me.jpg",
		`{{ $input.last().binary.data.fileSize }}`:                                     0.0,
		`{{ $input.main[0].binary.data.fileName }}`:                                    "Invoice 7.PDF",
		`{{ $input.all().filter(i => i.binary?.data).length }}`:                        2.0,
		`{{ $items()[0].binary.data.fileName }}`:                                       "Invoice 7.PDF",
		`{{ $('Up').item.binary.data.fileName }}`:                                      "Invoice 7.PDF",
		`{{ $('Up').item['binary'].data.fileName }}`:                                   "Invoice 7.PDF",
		`{{ $('Up').all(0)[0].binary.photo.fileName }}`:                                "me.jpg",
		`{{ $('Up').last().binary.data.fileSize }}`:                                    0.0,
		`{{ $items('Up', 1)[1].binary.data.fileSize }}`:                                0.0,
		`{{ $node['Up'].binary.data.fileName }}`:                                       "Invoice 7.PDF",

		// What is not there is undefined, as a field of $json is.
		`{{ $binary.missing }}`:                                 nil,
		`{{ $binary.missing.fileName }}`:                        nil,
		`file: {{ $binary.none.x }}!`:                           "file: !",
		`{{ $binary.missing?.mimeType?.startsWith('image/') }}`: nil,
		`{{ $binary.data.data }}`:                               nil,
		`{{ $binary.data.id }}`:                                 nil,
		`{{ $input.last().binary.photo }}`:                      nil,
	} {
		for _, lists := range []*expression.Lists{nil, {}} {
			if got, err := expression.Evaluate(template, fileContext(0, lists)); err != nil || got != want {
				t.Errorf("%s = %#v, %v, want %#v", template, got, err, want)
			}
		}
	}
}

func TestAnItemWithoutFilesHasNone(t *testing.T) {
	t.Parallel()

	for template, want := range map[string]any{
		`{{ $binary.data }}`:                nil,
		`{{ $binary.data.fileName }}`:       nil,
		`{{ Object.keys($binary).length }}`: 0.0,
		`{{ $node['Up'].binary.data }}`:     nil,
		// A field that has the name is still read where there is no file.
		`{{ $input.item.binary }}`:     "a field of its own",
		`{{ $json.binary }}`:           "a field of its own",
		`{{ $('Up').item.binary }}`:    "a field of its own",
		`{{ $input.all()[1].binary }}`: "a field of its own",
	} {
		if got, err := expression.Evaluate(template, fileContext(1, nil)); err != nil || got != want {
			t.Errorf("%s = %#v, %v, want %#v", template, got, err, want)
		}
	}
}

// A bare read of an item's own field is older than `.binary`. The field keeps
// the name on an item that has a file too, and $binary reads the file.
func TestAFieldNamedBinaryComesBeforeTheFiles(t *testing.T) {
	t.Parallel()

	context := fileContext(0, nil)
	for _, field := range []any{"mine", nil, map[string]any{"data": "mine"}} {
		context.JSON["binary"] = field
		for _, template := range []string{
			`{{ $input.item.binary }}`, `{{ $input.first().binary }}`, `{{ $input.all().map(i => i.binary)[0] }}`, `{{ $input.main[0].binary }}`,
			`{{ $items()[0].binary }}`, `{{ $('Up').item.binary }}`, `{{ $('Up').item['binary'] }}`, `{{ $('Up').all(0)[0].binary }}`, `{{ $items('Up')[0].binary }}`,
			`{{ $json.binary }}`, `{{ $input.item.json.binary }}`,
		} {
			if got, err := expression.Evaluate(template, context); err != nil || !reflect.DeepEqual(got, field) {
				t.Errorf("%s = %#v, %v, want the field %#v", template, got, err, field)
			}
		}
		for _, template := range []string{`{{ $binary.data.fileName }}`, `{{ $node['Up'].binary.data.fileName }}`} {
			if got, err := expression.Evaluate(template, context); err != nil || got != "Invoice 7.PDF" {
				t.Errorf("%s = %#v, %v, want the file's name", template, got, err)
			}
		}
	}
}

// A workflow that writes whole items out writes what it always did, and
// nothing an expression reads finds a stored file.
func TestAWholeItemIsWrittenWithoutItsFiles(t *testing.T) {
	t.Parallel()

	with, without := fileContext(0, nil), fileContext(0, nil)
	without.Binary, without.InputFiles = nil, nil
	node := without.NodeItems["Up"]
	node.Binary, node.Files, node.PairedFiles = nil, nil, workflow.ItemFiles{}
	without.NodeItems = map[string]expression.NodeItem{"Up": node}
	for _, template := range []string{
		`{{ $input.item }}`, `{{ $input.all() }}`, `{{ $input }}`, `{{ JSON.stringify($input.all()) }}`, `{{ Object.keys($input.item).sort() }}`,
		`{{ $('Up').item }}`, `{{ $('Up').all() }}`, `{{ JSON.stringify($('Up').item) }}`, `items: {{ $input.all() }}`, `{{ $items('Up') }}`,
	} {
		got, err := expression.Evaluate(template, with)
		want, wantErr := expression.Evaluate(template, without)
		if err != nil || wantErr != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %#v, %v, want %#v, %v", template, got, err, want, wantErr)
		}
	}
	for _, template := range []string{`{{ $binary }}`, `{{ $node['Up'].binary }}`, `{{ JSON.stringify($input.all().map(i => i.binary)) }}`, `{{ $node }}`} {
		got, err := expression.Evaluate(template, with)
		if err != nil {
			t.Fatalf("%s: %v", template, err)
		}
		encoded, _ := json.Marshal(got)
		if !strings.Contains(string(encoded), "Invoice 7.PDF") || strings.Contains(string(encoded), "bin_") {
			t.Errorf("%s = %s, want the names of the files and not their IDs", template, encoded)
		}
	}
}

// The Code node shows the same names and values, and an ID besides.
func TestFilesReadAsInTheCodeNode(t *testing.T) {
	t.Parallel()

	result, err := jsrun.NewRunner(jsrun.Options{}).Run(context.Background(), jsrun.Task{
		Items:  fileItems(),
		Source: "return items.map((item) => ({ json: { files: item.binary ?? {} } }))",
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	for index := range fileItems() {
		want, _ := result.Items[index].JSON["files"].(map[string]any)
		for _, file := range want {
			delete(file.(map[string]any), "id")
		}
		got, err := expression.Evaluate("{{ $binary }}", fileContext(index, nil))
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("item %d: $binary = %#v, %v, the Code node has %#v", index, got, err, want)
		}
	}
}
