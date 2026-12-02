package n8n_test

// Edit Image has a test file of its own, like each of its siblings; the
// closest, compression_import_test.go, is laid out the same way but holds
// archives, and nothing in it decodes a picture.

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func TestTheImporterCarriesEveryEditImageOperationAndOption(t *testing.T) {
	t.Parallel()

	for _, operation := range nodes.EditImageOperations {
		if !n8n.EditImageOperationSupported(operation) {
			t.Errorf("the node runs %q but the importer would refuse it", operation)
		}
	}
	for _, key := range nodes.EditImageOptionKeys {
		if !n8n.EditImageOptionSupported(key) {
			t.Errorf("the node implements option %q but the importer would refuse it", key)
		}
	}
}

func redPicture(t *testing.T, width, height int) []byte {
	t.Helper()
	canvas := image.NewNRGBA(image.Rect(0, 0, width, height))
	for index := 0; index < len(canvas.Pix); index += 4 {
		canvas.Pix[index], canvas.Pix[index+3] = 0xFF, 0xFF
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, canvas); err != nil {
		t.Fatalf("png.Encode() error = %v", err)
	}
	return encoded.Bytes()
}

func TestEditImageImportsRunsAndRoundTrips(t *testing.T) {
	t.Parallel()

	parameters := `{"operation":"multiStep","dataPropertyName":"photo","operations":{"operations":[` +
		`{"operation":"resize","width":100,"height":100},` +
		`{"operation":"crop","width":60,"height":40,"positionX":10,"positionY":5},` +
		`{"operation":"text","text":"=Hi {{ $json.name }}","fontSize":12,"fontColor":"#ffffff","positionX":4,"positionY":20,"font":"Arial"}` +
		`]},"options":{"format":"jpeg","quality":90,"fileName":"thumb.jpeg"}}`
	imported, result := importNode(t, "n8n-nodes-base.editImage", 1, parameters)
	if imported.Type != n8n.EditImageNodeType {
		t.Fatalf("imported as %q, want %q", imported.Type, n8n.EditImageNodeType)
	}
	if blocking := blockingFor(result, "Legacy"); len(blocking) != 0 {
		t.Fatalf("blocking issues %#v, want none", blocking)
	}
	// The font n8n named is the one thing not carried, and the import says so.
	if fields := lossyFields(result, "Legacy"); !reflect.DeepEqual(fields, []string{"font"}) {
		t.Fatalf("lossy notes on %v, want one on the font", fields)
	}
	compileImported(t, result.Document, registry(t))

	store := binaryStoreForImport(t)
	reference, err := store.Put("photo.png", "image/png", bytes.NewReader(redPicture(t, 400, 200)))
	if err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	output := executeImportedWithBinaries(t, imported, nodes.EditImageExecutorID,
		workflow.NodeInput{"main": {{JSON: map[string]any{"name": "Ada"}, Binary: map[string]workflow.BinaryRef{"photo": reference}}}}, store)
	written := output[0][0].Binary["photo"]
	body, _, err := store.Get(written.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	defer body.Close()
	config, format, err := image.DecodeConfig(body)
	// 400x200 fits 100x100 as 100x50; the crop from 10,5 keeps 60 by 40.
	if err != nil || format != "jpeg" || config.Width != 60 || config.Height != 40 || written.FileName != "thumb.jpeg" || written.MediaType != "image/jpeg" {
		t.Fatalf("wrote %#v: %s %dx%d (%v), want a 60x40 JPEG named thumb.jpeg", written, format, config.Width, config.Height, err)
	}

	returned := exportedLegacyNode(t, result)
	if returned.Type != "n8n-nodes-base.editImage" || returned.TypeVersion != 1 {
		t.Fatalf("exported as %s v%v, want n8n-nodes-base.editImage v1", returned.Type, returned.TypeVersion)
	}
	want := map[string]any{
		"operation": "multiStep", "dataPropertyName": "photo",
		"operations": map[string]any{"operations": []any{
			map[string]any{"operation": "resize", "width": 100.0, "height": 100.0},
			map[string]any{"operation": "crop", "width": 60.0, "height": 40.0, "positionX": 10.0, "positionY": 5.0},
			map[string]any{"operation": "text", "text": "=Hi {{ $json.name }}", "fontSize": 12.0, "fontColor": "#ffffff", "positionX": 4.0, "positionY": 20.0},
		}},
		"options": map[string]any{"format": "jpeg", "quality": 90.0, "fileName": "thumb.jpeg"},
	}
	if !reflect.DeepEqual(returned.Parameters, want) {
		t.Fatalf("exported parameters = %#v, want %#v", returned.Parameters, want)
	}
}

// A node saved with every default left out puts n8n's default border on the
// picture in the data field: ten black pixels on each side.
func TestEditImageImportsAnAllDefaultsNodeAsABorder(t *testing.T) {
	t.Parallel()

	imported, result := importNode(t, "n8n-nodes-base.editImage", 1, `{}`)
	compileImported(t, result.Document, registry(t))
	store := binaryStoreForImport(t)
	reference, err := store.Put("photo.png", "image/png", bytes.NewReader(redPicture(t, 30, 20)))
	if err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	output := executeImportedWithBinaries(t, imported, nodes.EditImageExecutorID,
		workflow.NodeInput{"main": {{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": reference}}}}, store)
	body, _, err := store.Get(output[0][0].Binary["data"].ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	defer body.Close()
	framed, _, err := image.Decode(body)
	if err != nil {
		t.Fatalf("the output is not a picture: %v", err)
	}
	black, red := color.NRGBA{A: 0xFF}, color.NRGBA{R: 0xFF, A: 0xFF}
	edge := color.NRGBAModel.Convert(framed.At(9, 9)).(color.NRGBA)
	inside := color.NRGBAModel.Convert(framed.At(10, 10)).(color.NRGBA)
	if size := framed.Bounds().Size(); size.X != 50 || size.Y != 40 || edge != black || inside != red {
		t.Fatalf("output is %dx%d with edge %v and inside %v, want 50x40 with a black border", size.X, size.Y, edge, inside)
	}
}

func TestEditImageInformationImportsWithItsNarrowerReportNamed(t *testing.T) {
	t.Parallel()

	_, result := importNode(t, "n8n-nodes-base.editImage", 1, `{"operation":"information"}`)
	if fields := lossyFields(result, "Legacy"); !reflect.DeepEqual(fields, []string{"operation"}) {
		t.Fatalf("lossy notes on %v, want one saying which fields are reported", fields)
	}
}

func TestEditImageRefusesWhatTheNativeNodeDoesNot(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		parameters string
		needle     string
	}{
		"draw":           {`{"operation":"draw","primitive":"circle"}`, "the draw operation"},
		"shear":          {`{"operation":"shear","degreesX":10}`, "the shear operation"},
		"transparent":    {`{"operation":"transparent","color":"#ff0000"}`, "the transparent operation"},
		"a step":         {`{"operation":"multiStep","operations":{"operations":[{"operation":"resize"},{"operation":"draw"}]}}`, "the draw operation"},
		"an operator":    {`{"operation":"composite","dataPropertyNameComposite":"logo","operator":"Multiply"}`, "the Multiply operator"},
		"a step's":       {`{"operation":"multiStep","operations":{"operations":[{"operation":"composite","operator":"Xor"}]}}`, "the Xor operator"},
		"writing WebP":   {`{"operation":"resize","options":{"format":"webp"}}`, "writes WebP"},
		"another option": {`{"operation":"resize","options":{"density":300}}`, "option density"},
	} {
		imported, result := importNode(t, "n8n-nodes-base.editImage", 1, test.parameters)
		if imported.Type != n8n.UnsupportedNodeType {
			t.Errorf("%s: imported as %q, want the unsupported placeholder", name, imported.Type)
			continue
		}
		blocking := blockingFor(result, "Legacy")
		if len(blocking) != 1 || !strings.Contains(blocking[0].Reason, test.needle) {
			t.Errorf("%s: blocking = %#v, want a reason naming %q", name, blocking, test.needle)
		}
	}
}
