package nodes_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

var (
	imageRed   = color.NRGBA{R: 0xFF, A: 0xFF}
	imageBlue  = color.NRGBA{B: 0xFF, A: 0xFF}
	imageWhite = color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF}
)

// pictureOf is a PNG whose pixels come from `paint`.
func pictureOf(t *testing.T, width, height int, paint func(x, y int) color.NRGBA) []byte {
	t.Helper()
	canvas := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			canvas.SetNRGBA(x, y, paint(x, y))
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, canvas); err != nil {
		t.Fatalf("png.Encode() error = %v", err)
	}
	return encoded.Bytes()
}

func plain(colour color.NRGBA) func(int, int) color.NRGBA {
	return func(int, int) color.NRGBA { return colour }
}

func pictureItem(t *testing.T, store engine.BinaryStore, contents []byte) workflow.Item {
	t.Helper()
	return workflow.Item{
		JSON:   map[string]any{"keep": "me"},
		Binary: map[string]workflow.BinaryRef{"data": putFile(t, store, "photo.png", "image/png", contents)},
	}
}

func runEditImageErr(t *testing.T, store engine.BinaryStore, parameters map[string]any, items ...workflow.Item) ([]workflow.Item, error) {
	t.Helper()
	output, err := flowExecutor(t, nodes.EditImageExecutorID).Execute(context.Background(),
		flowNode(t, nodes.EditImageNodeType, parameters), workflow.NodeInput{"main": items}, engine.Request{Binaries: store})
	if err != nil {
		return nil, err
	}
	return output[0], nil
}

// editedPicture runs the node over one picture and decodes what it wrote.
func editedPicture(t *testing.T, store engine.BinaryStore, parameters map[string]any, item workflow.Item) (image.Image, workflow.BinaryRef) {
	t.Helper()
	out, err := runEditImageErr(t, store, parameters, item)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	reference := out[0].Binary["data"]
	decoded, _, err := image.Decode(bytes.NewReader(readFile(t, store, reference)))
	if err != nil {
		t.Fatalf("the output is not a picture: %v", err)
	}
	return decoded, reference
}

func pixelAt(picture image.Image, x, y int) color.NRGBA {
	return color.NRGBAModel.Convert(picture.At(x, y)).(color.NRGBA)
}

func TestEditImageResizesToTheSizeEachOptionGives(t *testing.T) {
	t.Parallel()

	store := binaryStore(t)
	source := pictureOf(t, 400, 200, plain(imageRed))
	for name, test := range map[string]struct {
		parameters map[string]any
		wantWidth  int
		wantHeight int
	}{
		"the defaults fit inside 500 by 500":  {map[string]any{}, 500, 250},
		"maximum area fits inside":            {map[string]any{"width": 100.0, "height": 100.0, "resizeOption": "maximumArea"}, 100, 50},
		"minimum area covers":                 {map[string]any{"width": 100.0, "height": 100.0, "resizeOption": "minimumArea"}, 200, 100},
		"ignore aspect ratio stretches":       {map[string]any{"width": 100.0, "height": 100.0, "resizeOption": "ignoreAspectRatio"}, 100, 100},
		"percent scales each side":            {map[string]any{"width": 50.0, "height": 25.0, "resizeOption": "percent"}, 200, 50},
		"only if larger shrinks a larger one": {map[string]any{"width": 100.0, "height": 100.0, "resizeOption": "onlyIfLarger"}, 100, 50},
		"only if larger leaves a smaller one": {map[string]any{"width": 1000.0, "height": 1000.0, "resizeOption": "onlyIfLarger"}, 400, 200},
		"only if smaller grows a smaller one": {map[string]any{"width": 800.0, "height": 800.0, "resizeOption": "onlyIfSmaller"}, 800, 400},
		"only if smaller leaves a larger one": {map[string]any{"width": 300.0, "height": 300.0, "resizeOption": "onlyIfSmaller"}, 400, 200},
		"a side never rounds down to nothing": {map[string]any{"width": 1.0, "height": 1.0, "resizeOption": "maximumArea"}, 1, 1},
		"a number an expression gave as text": {map[string]any{"width": "200", "height": "200"}, 200, 100},
	} {
		test.parameters["operation"] = "resize"
		resized, reference := editedPicture(t, store, test.parameters, pictureItem(t, store, source))
		if size := resized.Bounds().Size(); size.X != test.wantWidth || size.Y != test.wantHeight {
			t.Errorf("%s: resized to %dx%d, want %dx%d", name, size.X, size.Y, test.wantWidth, test.wantHeight)
		}
		if got := pixelAt(resized, 0, 0); got != imageRed {
			t.Errorf("%s: the corner is %v, want the picture's red", name, got)
		}
		if reference.FileName != "photo.png" || reference.MediaType != "image/png" {
			t.Errorf("%s: wrote %#v, want the picture's own name and format", name, reference)
		}
	}
}

func TestEditImageCropsTheAreaAskedFor(t *testing.T) {
	t.Parallel()

	store := binaryStore(t)
	// Red on the left half, blue on the right.
	source := pictureOf(t, 200, 100, func(x, _ int) color.NRGBA {
		if x < 100 {
			return imageRed
		}
		return imageBlue
	})
	for name, test := range map[string]struct {
		parameters map[string]any
		wantWidth  int
		wantHeight int
		wantCorner color.NRGBA
	}{
		"an area inside the picture":         {map[string]any{"width": 60.0, "height": 40.0, "positionX": 20.0, "positionY": 10.0}, 60, 40, imageRed},
		"an area on the other half":          {map[string]any{"width": 50.0, "height": 50.0, "positionX": 120.0, "positionY": 0.0}, 50, 50, imageBlue},
		"an area past the edge is cut to it": {map[string]any{"width": 500.0, "height": 500.0, "positionX": 150.0, "positionY": 60.0}, 50, 40, imageBlue},
		"the defaults keep what there is":    {map[string]any{}, 200, 100, imageRed},
	} {
		test.parameters["operation"] = "crop"
		cropped, _ := editedPicture(t, store, test.parameters, pictureItem(t, store, source))
		if size := cropped.Bounds().Size(); size.X != test.wantWidth || size.Y != test.wantHeight {
			t.Errorf("%s: cropped to %dx%d, want %dx%d", name, size.X, size.Y, test.wantWidth, test.wantHeight)
		}
		if got := pixelAt(cropped, 0, 0); got != test.wantCorner {
			t.Errorf("%s: the corner is %v, want %v", name, got, test.wantCorner)
		}
	}

	_, err := runEditImageErr(t, store, map[string]any{"operation": "crop", "positionX": 900.0}, pictureItem(t, store, source))
	if err == nil || !strings.Contains(err.Error(), "outside the picture") {
		t.Fatalf("a crop off the picture = %v, want it refused", err)
	}
}

// changedArea is the box around every pixel that differs from white.
func changedArea(picture image.Image) (image.Rectangle, int) {
	area, count := image.Rectangle{}, 0
	bounds := picture.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			if pixelAt(picture, x, y) != imageWhite {
				area = area.Union(image.Rect(x, y, x+1, y+1))
				count++
			}
		}
	}
	return area, count
}

func TestEditImageWritesTextWhereItIsPut(t *testing.T) {
	t.Parallel()

	store := binaryStore(t)
	source := pictureOf(t, 300, 200, plain(imageWhite))
	written, _ := editedPicture(t, store, map[string]any{
		"operation": "text", "text": "Hello", "fontSize": 20.0, "fontColor": "#ff0000", "positionX": 40.0, "positionY": 100.0,
	}, pictureItem(t, store, source))
	area, count := changedArea(written)
	if count == 0 {
		t.Fatalf("the text changed no pixel")
	}
	// The baseline is at y=100 and the text starts at x=40: the letters stand
	// on the baseline, within a font size above it, and run to the right.
	if !area.In(image.Rect(38, 78, 120, 103)) {
		t.Fatalf("the text changed %v, want it within a line's height above the baseline at 40,100", area)
	}
	solid := 0
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; x++ {
			if pixelAt(written, x, y) == imageRed {
				solid++
			}
		}
	}
	if solid == 0 {
		t.Fatalf("no pixel took the font colour")
	}

	// A line longer than the limit breaks at a space onto a second line.
	wrapped, _ := editedPicture(t, store, map[string]any{
		"operation": "text", "text": "Hello there", "fontSize": 20.0, "positionX": 40.0, "positionY": 100.0, "lineLength": 6.0,
	}, pictureItem(t, store, source))
	if wrappedArea, _ := changedArea(wrapped); wrappedArea.Max.Y <= area.Max.Y+10 || wrappedArea.Max.X > 120 {
		t.Fatalf("the wrapped text changed %v, want a second line under the first (%v)", wrappedArea, area)
	}
}

// pictureClaiming is a PNG whose header claims a size its data does not have:
// what a decompression bomb looks like before anything is decoded.
func pictureClaiming(t *testing.T, width, height uint32) []byte {
	t.Helper()
	contents := pictureOf(t, 1, 1, plain(imageRed))
	// The header chunk follows the 8-byte signature: length, "IHDR", 13 bytes
	// of data beginning with the width and height, then the checksum.
	binary.BigEndian.PutUint32(contents[16:], width)
	binary.BigEndian.PutUint32(contents[20:], height)
	binary.BigEndian.PutUint32(contents[29:], crc32.ChecksumIEEE(contents[12:29]))
	return contents
}

func TestEditImageRefusesAPictureOverThePixelLimit(t *testing.T) {
	t.Parallel()

	store := binaryStore(t)
	bomb := pictureItem(t, store, pictureClaiming(t, 20000, 20000))
	for _, operation := range []string{"resize", "information", "composite"} {
		parameters := map[string]any{"operation": operation}
		item := bomb
		if operation == "composite" {
			// The picture laid over is bounded like the one underneath.
			item = pictureItem(t, store, pictureOf(t, 4, 4, plain(imageRed)))
			item.Binary["over"] = bomb.Binary["data"]
			parameters["dataPropertyNameComposite"] = "over"
		}
		_, err := runEditImageErr(t, store, parameters, item)
		if err == nil || !strings.Contains(err.Error(), "over the limit of 40000000 pixels") {
			t.Errorf("%s: error = %v, want the picture refused for its size", operation, err)
		}
	}

	// An operation may not make a canvas over the limit either.
	small := pictureItem(t, store, pictureOf(t, 10, 10, plain(imageRed)))
	for name, parameters := range map[string]map[string]any{
		"resize": {"operation": "resize", "width": 9000.0, "height": 9000.0, "resizeOption": "ignoreAspectRatio"},
		"create": {"operation": "create", "width": 9000.0, "height": 9000.0},
		"border": {"operation": "border", "borderWidth": 4000.0, "borderHeight": 4000.0},
	} {
		if _, err := runEditImageErr(t, store, parameters, small); err == nil || !strings.Contains(err.Error(), "over the limit") {
			t.Errorf("%s: error = %v, want the canvas refused for its size", name, err)
		}
	}

	if _, err := runEditImageErr(t, store, map[string]any{"operation": "resize"}, workflow.Item{
		Binary: map[string]workflow.BinaryRef{"data": putFile(t, store, "notes.txt", "text/plain", []byte("not a picture"))},
	}); err == nil || !strings.Contains(err.Error(), "notes.txt is not a picture") {
		t.Errorf("a text file: error = %v, want it named as not a picture", err)
	}
}

func TestEditImageNamesAnOperationItDoesNotRun(t *testing.T) {
	t.Parallel()

	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, _ := registry.Lookup(nodes.EditImageNodeType, workflow.V(1))
	store := binaryStore(t)
	item := pictureItem(t, store, pictureOf(t, 10, 10, plain(imageRed)))

	for name, test := range map[string]struct {
		parameters map[string]any
		needle     string
	}{
		"a primitive": {map[string]any{"operation": "draw", "primitive": "ellipse"}, `primitive "ellipse" is not supported`},
		"shear":       {map[string]any{"operation": "shear"}, `"shear" operation is not supported`},
		"transparent": {map[string]any{"operation": "transparent"}, `"transparent" operation is not supported`},
		"a step": {map[string]any{"operation": "multiStep", "operations": map[string]any{"operations": []any{
			map[string]any{"operation": "resize"}, map[string]any{"operation": "shear"},
		}}}, `step 2: the "shear" operation is not supported`},
		"information as a step": {map[string]any{"operation": "multiStep", "operations": map[string]any{"operations": []any{
			map[string]any{"operation": "information"},
		}}}, `"information" operation cannot be a step`},
		"an operator":       {map[string]any{"operation": "composite", "dataPropertyNameComposite": "data", "operator": "Multiply"}, `composite operator "Multiply" is not supported`},
		"a resize option":   {map[string]any{"operation": "resize", "resizeOption": "fill"}, `resize option "fill" is not supported`},
		"writing WebP":      {map[string]any{"operation": "resize", "options": map[string]any{"format": "webp"}}, "format webp is not supported"},
		"an unknown option": {map[string]any{"operation": "resize", "options": map[string]any{"font": "Arial"}}, `option "font" is not supported`},
	} {
		if err := definition.Validate(workflow.Node{Parameters: test.parameters}); err == nil || !strings.Contains(err.Error(), test.needle) {
			t.Errorf("%s: Validate() = %v, want an error holding %q", name, err, test.needle)
		}
		if name == "an unknown option" {
			continue // Only validation knows the option list; the run ignores a key it never reads.
		}
		out, err := runEditImageErr(t, store, test.parameters, item)
		if err == nil || !strings.Contains(err.Error(), test.needle) {
			t.Errorf("%s: Execute() = %v (%d items), want an error holding %q and no picture passed through", name, err, len(out), test.needle)
		}
	}

	if err := definition.Validate(workflow.Node{Parameters: map[string]any{}}); err != nil {
		t.Errorf("Validate() of an all-defaults node = %v", err)
	}
}

func TestEditImageRunsTheOtherOperations(t *testing.T) {
	t.Parallel()

	store := binaryStore(t)
	// A red picture, 40 wide and 20 high, with one blue pixel in the top-left.
	source := pictureOf(t, 40, 20, func(x, y int) color.NRGBA {
		if x == 0 && y == 0 {
			return imageBlue
		}
		return imageRed
	})

	t.Run("a quarter turn moves the pixels clockwise", func(t *testing.T) {
		turned, _ := editedPicture(t, store, map[string]any{"operation": "rotate", "rotate": 90.0}, pictureItem(t, store, source))
		if size := turned.Bounds().Size(); size.X != 20 || size.Y != 40 {
			t.Fatalf("turned to %dx%d, want 20x40", size.X, size.Y)
		}
		if got := pixelAt(turned, 19, 0); got != imageBlue {
			t.Fatalf("the top-right pixel is %v, want the blue one that was top-left", got)
		}
		back, _ := editedPicture(t, store, map[string]any{"operation": "rotate", "rotate": -90.0}, pictureItem(t, store, source))
		if got := pixelAt(back, 0, 39); got != imageBlue {
			t.Fatalf("turned the other way the bottom-left pixel is %v, want blue", got)
		}
	})

	t.Run("another angle grows the canvas and shows the background", func(t *testing.T) {
		turned, _ := editedPicture(t, store, map[string]any{"operation": "rotate", "rotate": 45.0, "backgroundColor": "#00ff00"},
			pictureItem(t, store, pictureOf(t, 100, 100, plain(imageRed))))
		if size := turned.Bounds().Size(); size.X != 142 || size.Y != 142 {
			t.Fatalf("turned to %dx%d, want 142x142", size.X, size.Y)
		}
		if corner, centre := pixelAt(turned, 2, 2), pixelAt(turned, 71, 71); corner != (color.NRGBA{G: 0xFF, A: 0xFF}) || centre != imageRed {
			t.Fatalf("corner %v and centre %v, want the green background and the red picture", corner, centre)
		}
		// With no colour named the corners are see-through.
		clear, _ := editedPicture(t, store, map[string]any{"operation": "rotate", "rotate": 45.0},
			pictureItem(t, store, pictureOf(t, 100, 100, plain(imageRed))))
		if corner := pixelAt(clear, 2, 2); corner.A != 0 {
			t.Fatalf("the default corner is %v, want it transparent", corner)
		}
	})

	t.Run("a border frames the picture", func(t *testing.T) {
		framed, _ := editedPicture(t, store, map[string]any{"operation": "border", "borderWidth": 5.0, "borderHeight": 3.0, "borderColor": "#0000ff"},
			pictureItem(t, store, source))
		if size := framed.Bounds().Size(); size.X != 50 || size.Y != 26 {
			t.Fatalf("framed to %dx%d, want 50x26", size.X, size.Y)
		}
		if edge, inside := pixelAt(framed, 4, 10), pixelAt(framed, 6, 10); edge != imageBlue || inside != imageRed {
			t.Fatalf("edge %v and inside %v, want the blue border around the red picture", edge, inside)
		}
	})

	t.Run("a blur spreads an edge and keeps the size", func(t *testing.T) {
		halves := pictureOf(t, 40, 20, func(x, _ int) color.NRGBA {
			if x < 20 {
				return imageRed
			}
			return imageBlue
		})
		blurred, _ := editedPicture(t, store, map[string]any{"operation": "blur", "blur": 4.0, "sigma": 2.0}, pictureItem(t, store, halves))
		if size := blurred.Bounds().Size(); size.X != 40 || size.Y != 20 {
			t.Fatalf("blurred to %dx%d, want 40x20", size.X, size.Y)
		}
		edge, far := pixelAt(blurred, 19, 10), pixelAt(blurred, 2, 10)
		if edge.R == 0xFF || edge.B == 0 || far != imageRed {
			t.Fatalf("edge %v and far %v, want the colours mixed at the edge and untouched away from it", edge, far)
		}
	})

	t.Run("create makes a picture from nothing", func(t *testing.T) {
		created, reference := editedPicture(t, store, map[string]any{"operation": "create", "width": 30.0, "height": 10.0, "backgroundColor": "#0000ff80"},
			workflow.Item{JSON: map[string]any{}})
		if size := created.Bounds().Size(); size.X != 30 || size.Y != 10 {
			t.Fatalf("created %dx%d, want 30x10", size.X, size.Y)
		}
		// The last pair is how transparent the colour is: 80 of ff leaves 7f.
		if got := pixelAt(created, 5, 5); got != (color.NRGBA{B: 0xFF, A: 0x7F}) {
			t.Fatalf("the picture is %v, want half-transparent blue", got)
		}
		if reference.FileName != "image.png" || reference.MediaType != "image/png" {
			t.Fatalf("wrote %#v, want a PNG named image.png", reference)
		}
		blank, _ := editedPicture(t, store, map[string]any{"operation": "create"}, workflow.Item{JSON: map[string]any{}})
		if size, got := blank.Bounds().Size(), pixelAt(blank, 0, 0); size.X != 50 || size.Y != 50 || got != imageWhite {
			t.Fatalf("the default is %dx%d of %v, want 50x50 of solid white", size.X, size.Y, got)
		}
	})

	t.Run("composite lays a second picture over the first", func(t *testing.T) {
		item := pictureItem(t, store, source)
		item.Binary["badge"] = putFile(t, store, "badge.png", "image/png", pictureOf(t, 4, 4, plain(imageBlue)))
		layered, _ := editedPicture(t, store, map[string]any{
			"operation": "composite", "dataPropertyNameComposite": "badge", "positionX": 10.0, "positionY": 5.0,
		}, item)
		if on, off := pixelAt(layered, 11, 6), pixelAt(layered, 15, 6); on != imageBlue || off != imageRed {
			t.Fatalf("on %v and off %v, want the badge at 10,5 and the picture around it", on, off)
		}
	})

	t.Run("information reports the size and leaves the file alone", func(t *testing.T) {
		item := pictureItem(t, store, source)
		out, err := runEditImageErr(t, store, map[string]any{"operation": "information"}, item)
		if err != nil {
			t.Fatalf("Execute() error = %v", err)
		}
		size, _ := out[0].JSON["size"].(map[string]any)
		if out[0].JSON["format"] != "PNG" || out[0].JSON["Geometry"] != "40x20" || size["width"] != 40.0 || size["height"] != 20.0 {
			t.Fatalf("information = %#v", out[0].JSON)
		}
		if out[0].Binary["data"] != item.Binary["data"] {
			t.Fatalf("the file changed: %#v", out[0].Binary)
		}
	})

	t.Run("the options choose the format and the name", func(t *testing.T) {
		for format, mediaType := range map[string]string{"jpeg": "image/jpeg", "gif": "image/gif", "bmp": "image/bmp", "tiff": "image/tiff", "png": "image/png"} {
			out, err := runEditImageErr(t, store, map[string]any{"operation": "resize", "width": 20.0, "height": 20.0, "options": map[string]any{"format": format, "quality": 80.0}},
				pictureItem(t, store, source))
			if err != nil {
				t.Fatalf("%s: Execute() error = %v", format, err)
			}
			reference := out[0].Binary["data"]
			_, decodedFormat, err := image.DecodeConfig(bytes.NewReader(readFile(t, store, reference)))
			if err != nil || decodedFormat != format || reference.MediaType != mediaType || reference.FileName != "photo."+format {
				t.Errorf("%s: wrote %#v as %q (%v)", format, reference, decodedFormat, err)
			}
			if out[0].JSON["keep"] != "me" {
				t.Errorf("%s: the item's data = %#v, want it kept", format, out[0].JSON)
			}
		}
		_, reference := editedPicture(t, store, map[string]any{"operation": "resize", "options": map[string]any{"fileName": "thumb.png"}}, pictureItem(t, store, source))
		if reference.FileName != "thumb.png" {
			t.Fatalf("wrote %q, want the name the option gives", reference.FileName)
		}
	})

	t.Run("multi step runs its operations in order on one picture", func(t *testing.T) {
		stepped, _ := editedPicture(t, store, map[string]any{"operation": "multiStep", "operations": map[string]any{"operations": []any{
			map[string]any{"operation": "create", "width": 100.0, "height": 60.0, "backgroundColor": "#ff0000"},
			map[string]any{"operation": "crop", "width": 50.0, "height": 50.0},
			map[string]any{"operation": "border", "borderWidth": 2.0, "borderHeight": 2.0, "borderColor": "#0000ff"},
			map[string]any{"operation": "resize", "width": 27.0, "height": 27.0},
		}}}, workflow.Item{JSON: map[string]any{}})
		if size := stepped.Bounds().Size(); size.X != 27 || size.Y != 27 {
			t.Fatalf("stepped to %dx%d, want 27x27", size.X, size.Y)
		}
		// Resampling may move an edge pixel by a shade, so the border is read as mostly blue.
		if edge, centre := pixelAt(stepped, 0, 0), pixelAt(stepped, 13, 13); edge.B < 0xF0 || edge.R > 0x10 || centre != imageRed {
			t.Fatalf("edge %v and centre %v, want the border around the cropped picture", edge, centre)
		}
	})

	t.Run("an item with no picture is an error, not a pass", func(t *testing.T) {
		if _, err := runEditImageErr(t, store, map[string]any{"operation": "resize"}, workflow.Item{JSON: map[string]any{}}); err == nil || !strings.Contains(err.Error(), `no binary field "data"`) {
			t.Fatalf("error = %v, want the missing field named", err)
		}
	})
}
