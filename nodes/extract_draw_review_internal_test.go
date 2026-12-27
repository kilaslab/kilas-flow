package nodes

import (
	"image"
	"image/color"
	"math"
	"runtime"
	"testing"
)

// A date serial counts days in seconds, so it reaches the last day a sheet
// can hold and dates before 1900, and it reads a date-time's clock as written,
// leaving its offset aside.
func TestSpreadsheetDateSerialReachesEveryDateAndKeepsTheWallClock(t *testing.T) {
	t.Parallel()
	for value, want := range map[string]float64{
		"9999-12-31":                2958465,
		"9999-12-31T12:00:00":       2958465.5,
		"1600-01-01":                -109571,
		"1899-12-30":                0,
		"2026-07-03T18:00:00":       46206.75,
		"2026-07-03T18:00:00Z":      46206.75,
		"2026-07-03T18:00:00+07:00": 46206.75,
		"2026-07-03T18:00:00-05:00": 46206.75,
	} {
		got, ok := spreadsheetDateSerial(value)
		if !ok || math.Abs(got-want) > 1e-9 {
			t.Errorf("spreadsheetDateSerial(%q) = %v, %v, want %v", value, got, ok, want)
		}
	}
}

// A reference names columns A to XFD; one past XFD names none.
func TestXLSXColumnIndexStopsAtXFD(t *testing.T) {
	t.Parallel()
	for reference, want := range map[string]int{"A1": 0, "Z9": 25, "AA1": 26, "XFD1": 16383, "XFE1": -1, "ZZZ1": -1, "AAAA1": -1, "12": -1} {
		if got := xlsxColumnIndex(reference); got != want {
			t.Errorf("xlsxColumnIndex(%q) = %d, want %d", reference, got, want)
		}
	}
}

// A radius so large that the angle step rounds to nothing still makes a
// curve of the most points allowed, not a single chord.
func TestArcPointsClampsTheSegmentCountBeforeConvertingIt(t *testing.T) {
	t.Parallel()
	for _, radius := range []float64{1e16, 1e300, math.Inf(1)} {
		if got := len(arcPoints(nil, 0, 0, radius, 0, 2*math.Pi)); got != editImageMaxCurvePoints+1 {
			t.Errorf("arcPoints(radius %g) made %d points, want %d", radius, got, editImageMaxCurvePoints+1)
		}
	}
	if got := len(arcPoints(nil, 0, 0, 5, 0, 0)); got != 2 {
		t.Errorf("arcPoints over no angle made %d points, want 2", got)
	}
}

// Drawing a small shape on a large picture rasterizes only the shape's
// pixels, so it allocates about the shape's area rather than the picture's.
func TestDrawImagePrimitiveRasterizesOnlyTheShapesBounds(t *testing.T) {
	canvas := image.NewRGBA(image.Rect(0, 0, 4000, 4000))
	fields := map[string]any{"primitive": "rectangle", "color": "#0000ff",
		"startPositionX": 100.0, "startPositionY": 100.0, "endPositionX": 110.0, "endPositionY": 110.0}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	if err := drawImagePrimitive(&stepMemory{ctx: t.Context()}, canvas, fields); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	// A mask the size of the picture is 16 million pixels of 4 bytes each.
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 1<<20 {
		t.Errorf("drawing a 10 by 10 square allocated %d bytes, want well under the picture's 64 MiB", allocated)
	}
	if got := canvas.RGBAAt(105, 105); got != (color.RGBA{0, 0, 255, 255}) {
		t.Errorf("inside the square = %v, want blue", got)
	}
	if got := canvas.RGBAAt(111, 105); got != (color.RGBA{}) {
		t.Errorf("beside the square = %v, want untouched", got)
	}

	// A picture that is not at the origin is drawn in its own coordinates.
	offset := image.NewRGBA(image.Rect(50, 50, 70, 70))
	if err := drawImagePrimitive(&stepMemory{ctx: t.Context()}, offset, map[string]any{"primitive": "rectangle", "color": "#0000ff",
		"startPositionX": 55.0, "startPositionY": 55.0, "endPositionX": 60.0, "endPositionY": 60.0}); err != nil {
		t.Fatal(err)
	}
	if inside, outside := offset.RGBAAt(57, 57), offset.RGBAAt(61, 57); inside != (color.RGBA{0, 0, 255, 255}) || outside != (color.RGBA{}) {
		t.Errorf("offset picture: inside = %v, outside = %v, want blue and untouched", inside, outside)
	}
}

// A circle far larger than the picture, centred on it, covers every pixel.
func TestDrawImagePrimitiveFillsThePictureWithAHugeCircle(t *testing.T) {
	t.Parallel()
	canvas := image.NewRGBA(image.Rect(0, 0, 40, 30))
	if err := drawImagePrimitive(&stepMemory{ctx: t.Context()}, canvas, map[string]any{"primitive": "circle", "color": "#0000ff",
		"startPositionX": 20.0, "startPositionY": 15.0, "endPositionX": 1e9, "endPositionY": 1e9}); err != nil {
		t.Fatal(err)
	}
	for y := 0; y < 30; y++ {
		for x := 0; x < 40; x++ {
			if got := canvas.RGBAAt(x, y); got != (color.RGBA{0, 0, 255, 255}) {
				t.Fatalf("pixel (%d, %d) = %v, want blue", x, y, got)
			}
		}
	}
}
