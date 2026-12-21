package n8n_test

import (
	"bytes"
	"image"
	"image/color"
	"reflect"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The draw operation carries with its shape, colour, positions and corner
// radius, on the node and as a step of a multi-step edit, runs, and goes back
// out as n8n wrote it.
func TestEditImageDrawImportsRunsAndRoundTrips(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		label, parameters string
		want              map[string]any
		blue              [2]int
	}{
		{
			label:      "the node's own operation",
			parameters: `{"operation":"draw","primitive":"rectangle","color":"#0000ff00","startPositionX":2,"startPositionY":2,"endPositionX":12,"endPositionY":8,"cornerRadius":1}`,
			want: map[string]any{"operation": "draw", "primitive": "rectangle", "color": "#0000ff00",
				"startPositionX": 2.0, "startPositionY": 2.0, "endPositionX": 12.0, "endPositionY": 8.0, "cornerRadius": 1.0},
			blue: [2]int{6, 5},
		},
		{
			label: "a step",
			parameters: `{"operation":"multiStep","operations":{"operations":[{"operation":"resize","width":20,"height":20,"resizeOption":"ignoreAspectRatio"},` +
				`{"operation":"draw","primitive":"circle","color":"#0000ff00","startPositionX":10,"startPositionY":10,"endPositionX":14,"endPositionY":10}]}}`,
			want: map[string]any{"operation": "multiStep", "operations": map[string]any{"operations": []any{
				map[string]any{"operation": "resize", "width": 20.0, "height": 20.0, "resizeOption": "ignoreAspectRatio"},
				map[string]any{"operation": "draw", "primitive": "circle", "color": "#0000ff00",
					"startPositionX": 10.0, "startPositionY": 10.0, "endPositionX": 14.0, "endPositionY": 10.0},
			}}},
			blue: [2]int{10, 10},
		},
	} {
		imported, result := importNode(t, "n8n-nodes-base.editImage", 1, test.parameters)
		if imported.Type != n8n.EditImageNodeType {
			t.Errorf("%s: imported as %q, want %q (%#v)", test.label, imported.Type, n8n.EditImageNodeType, result.Unsupported)
			continue
		}
		if blocking := blockingFor(result, "Legacy"); len(blocking) != 0 {
			t.Errorf("%s: blocking issues %#v, want none", test.label, blocking)
			continue
		}
		compileImported(t, result.Document, registry(t))

		store := binaryStoreForImport(t)
		reference, err := store.Put("photo.png", "image/png", bytes.NewReader(redPicture(t, 20, 20)))
		if err != nil {
			t.Fatalf("Put() error = %v", err)
		}
		output := executeImportedWithBinaries(t, imported, nodes.EditImageExecutorID,
			workflow.NodeInput{"main": {{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": reference}}}}, store)
		body, _, err := store.Get(output[0][0].Binary["data"].ID)
		if err != nil {
			t.Fatalf("Get() error = %v", err)
		}
		picture, _, err := image.Decode(body)
		_ = body.Close()
		if err != nil {
			t.Fatalf("%s: the output is not a picture: %v", test.label, err)
		}
		blue, red := color.NRGBA{B: 0xFF, A: 0xFF}, color.NRGBA{R: 0xFF, A: 0xFF}
		if got := color.NRGBAModel.Convert(picture.At(test.blue[0], test.blue[1])).(color.NRGBA); got != blue {
			t.Errorf("%s: pixel %v = %v, want the drawn blue", test.label, test.blue, got)
		}
		if got := color.NRGBAModel.Convert(picture.At(19, 0)).(color.NRGBA); got != red {
			t.Errorf("%s: pixel (19,0) = %v, want the untouched red", test.label, got)
		}

		if returned := exportedLegacyNode(t, result); returned.Type != "n8n-nodes-base.editImage" || !reflect.DeepEqual(returned.Parameters, test.want) {
			t.Errorf("%s: exported %s %#v, want %#v", test.label, returned.Type, returned.Parameters, test.want)
		}
	}
}
