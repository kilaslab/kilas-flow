package nodes_test

import (
	"image/color"
	"strings"
	"testing"
	"time"
)

// drawn runs one draw over a white 20 by 20 picture with the parameters given.
func drawn(t *testing.T, parameters map[string]any) func(x, y int) color.NRGBA {
	t.Helper()
	store := binaryStore(t)
	parameters["operation"] = "draw"
	picture, _ := editedPicture(t, store, parameters, pictureItem(t, store, pictureOf(t, 20, 20, plain(imageWhite))))
	return func(x, y int) color.NRGBA { return pixelAt(picture, x, y) }
}

func TestEditImageDrawsEachPrimitive(t *testing.T) {
	t.Parallel()
	blue := "#0000ff"

	// A rectangle fills between its corners, whichever way round they come.
	rectangle := drawn(t, map[string]any{"primitive": "rectangle", "color": blue,
		"startPositionX": 8.0, "startPositionY": 6.0, "endPositionX": 1.0, "endPositionY": 1.0})
	for _, point := range [][2]int{{1, 1}, {7, 5}, {4, 3}} {
		if got := rectangle(point[0], point[1]); got != imageBlue {
			t.Errorf("rectangle: pixel %v = %v, want blue", point, got)
		}
	}
	for _, point := range [][2]int{{0, 0}, {8, 5}, {7, 6}, {19, 19}} {
		if got := rectangle(point[0], point[1]); got != imageWhite {
			t.Errorf("rectangle: pixel %v = %v, want untouched white", point, got)
		}
	}

	// A circle fills around its start out to its end: radius 5 here.
	circle := drawn(t, map[string]any{"primitive": "circle", "color": blue,
		"startPositionX": 10.0, "startPositionY": 10.0, "endPositionX": 15.0, "endPositionY": 10.0})
	for _, point := range [][2]int{{10, 10}, {6, 10}, {10, 13}} {
		if got := circle(point[0], point[1]); got != imageBlue {
			t.Errorf("circle: pixel %v = %v, want blue", point, got)
		}
	}
	for _, point := range [][2]int{{10, 16}, {16, 10}, {4, 4}, {0, 0}} {
		if got := circle(point[0], point[1]); got != imageWhite {
			t.Errorf("circle: pixel %v = %v, want untouched white", point, got)
		}
	}

	// A line is one pixel wide: the diagonal is mostly blue, the pixels
	// beside it untouched.
	line := drawn(t, map[string]any{"primitive": "line", "color": blue,
		"startPositionX": 0.0, "startPositionY": 0.0, "endPositionX": 19.0, "endPositionY": 19.0})
	if got := line(10, 10); got.B != 0xFF || got.R > 0x30 {
		t.Errorf("line: pixel (10,10) = %v, want mostly blue", got)
	}
	for _, point := range [][2]int{{10, 0}, {0, 10}, {12, 10}, {10, 12}} {
		if got := line(point[0], point[1]); got != imageWhite {
			t.Errorf("line: pixel %v = %v, want untouched white", point, got)
		}
	}
	// A horizontal line along a row's middle fills that row alone.
	row := drawn(t, map[string]any{"primitive": "line", "color": blue,
		"startPositionX": 2.0, "startPositionY": 5.5, "endPositionX": 12.0, "endPositionY": 5.5})
	if got := row(6, 5); got != imageBlue {
		t.Errorf("row: pixel (6,5) = %v, want blue", got)
	}
	if got, got2 := row(6, 4), row(6, 6); got != imageWhite || got2 != imageWhite {
		t.Errorf("row: pixels above and below = %v %v, want white", got, got2)
	}
}

func TestEditImageDrawRoundsARectanglesCorners(t *testing.T) {
	t.Parallel()
	square := drawn(t, map[string]any{"primitive": "rectangle", "color": "#0000ff",
		"startPositionX": 0.0, "startPositionY": 0.0, "endPositionX": 20.0, "endPositionY": 20.0, "cornerRadius": 0.0})
	rounded := drawn(t, map[string]any{"primitive": "rectangle", "color": "#0000ff",
		"startPositionX": 0.0, "startPositionY": 0.0, "endPositionX": 20.0, "endPositionY": 20.0, "cornerRadius": 6.0})
	if got := square(0, 0); got != imageBlue {
		t.Errorf("square corner = %v, want blue", got)
	}
	for _, point := range [][2]int{{0, 0}, {19, 0}, {0, 19}, {19, 19}} {
		if got := rounded(point[0], point[1]); got != imageWhite {
			t.Errorf("rounded corner %v = %v, want white outside the curve", point, got)
		}
	}
	for _, point := range [][2]int{{0, 10}, {10, 0}, {10, 10}, {3, 3}} {
		if got := rounded(point[0], point[1]); got != imageBlue {
			t.Errorf("rounded rectangle %v = %v, want blue", point, got)
		}
	}
	// A radius past half the side rounds the square into a circle, and a
	// negative one is square, as n8n treats it.
	circle := drawn(t, map[string]any{"primitive": "rectangle", "color": "#0000ff",
		"startPositionX": 0.0, "startPositionY": 0.0, "endPositionX": 20.0, "endPositionY": 20.0, "cornerRadius": 500.0})
	if got, centre := circle(1, 1), circle(10, 10); got != imageWhite || centre != imageBlue {
		t.Errorf("over-long radius: (1,1) = %v and centre %v, want white and blue", got, centre)
	}
	negative := drawn(t, map[string]any{"primitive": "rectangle", "color": "#0000ff",
		"startPositionX": 0.0, "startPositionY": 0.0, "endPositionX": 20.0, "endPositionY": 20.0, "cornerRadius": -4.0})
	if got := negative(0, 0); got != imageBlue {
		t.Errorf("negative radius corner = %v, want blue", got)
	}
}

func TestEditImageDrawReadsColoursAsN8NDoes(t *testing.T) {
	t.Parallel()
	draw := func(colour any) color.NRGBA {
		parameters := map[string]any{"primitive": "rectangle",
			"startPositionX": 0.0, "startPositionY": 0.0, "endPositionX": 20.0, "endPositionY": 20.0}
		if colour != nil {
			parameters["color"] = colour
		}
		return drawn(t, parameters)(5, 5)
	}
	// n8n's default, #ff000000, is solid red: the last pair is how
	// transparent the colour is.
	if got := draw(nil); got != imageRed {
		t.Errorf("default colour = %v, want solid red", got)
	}
	if got := draw("#0000ff00"); got != imageBlue {
		t.Errorf("#0000ff00 = %v, want solid blue", got)
	}
	if got := draw("#0000ffff"); got != imageWhite {
		t.Errorf("#0000ffff = %v, want nothing drawn over the white", got)
	}
	// Half transparent blue blends over the white.
	if got := draw("#0000ff80"); got.B != 0xFF || got.R < 0x70 || got.R > 0x90 || got.A != 0xFF {
		t.Errorf("#0000ff80 = %v, want blue blended half over white", got)
	}

	store := binaryStore(t)
	_, err := runEditImageErr(t, store, map[string]any{"operation": "draw", "color": "blue"},
		pictureItem(t, store, pictureOf(t, 4, 4, plain(imageWhite))))
	if err == nil || !strings.Contains(err.Error(), "color must be a hex colour") {
		t.Errorf("Execute() error = %v, want the colour named", err)
	}
}

func TestEditImageDrawClipsShapesOffThePicture(t *testing.T) {
	t.Parallel()
	// A shape partly off the picture draws its part on it.
	partial := drawn(t, map[string]any{"primitive": "rectangle", "color": "#0000ff",
		"startPositionX": -50.0, "startPositionY": -50.0, "endPositionX": 5.0, "endPositionY": 5.0})
	if got, outside := partial(2, 2), partial(6, 6); got != imageBlue || outside != imageWhite {
		t.Errorf("partly off: (2,2) = %v and (6,6) = %v, want blue and white", got, outside)
	}
	// One wholly off it changes nothing, and a circle whose edge is a
	// billion pixels away is drawn in bounded time, covering the picture.
	off := drawn(t, map[string]any{"primitive": "line", "color": "#0000ff",
		"startPositionX": -100.0, "startPositionY": 30.0, "endPositionX": 100.0, "endPositionY": 30.0})
	if got := off(10, 19); got != imageWhite {
		t.Errorf("off the picture: (10,19) = %v, want white", got)
	}
	started := time.Now()
	huge := drawn(t, map[string]any{"primitive": "circle", "color": "#0000ff",
		"startPositionX": 10.0, "startPositionY": -1e9 + 30, "endPositionX": 10.0, "endPositionY": 10.0})
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Errorf("a huge circle took %v", elapsed)
	}
	if got, outside := huge(10, 5), huge(10, 15); got != imageBlue || outside != imageWhite {
		t.Errorf("huge circle: (10,5) = %v and (10,15) = %v, want blue above its edge at y=10 and white below", got, outside)
	}
}

func TestEditImageDrawRunsAsAStepOfAMultiStepEdit(t *testing.T) {
	t.Parallel()
	store := binaryStore(t)
	picture, _ := editedPicture(t, store, map[string]any{"operation": "multiStep", "operations": map[string]any{"operations": []any{
		map[string]any{"operation": "create", "width": 30.0, "height": 30.0, "backgroundColor": "#ffffff00"},
		map[string]any{"operation": "draw", "primitive": "rectangle", "color": "#0000ff00",
			"startPositionX": 0.0, "startPositionY": 0.0, "endPositionX": 10.0, "endPositionY": 10.0},
		map[string]any{"operation": "draw", "primitive": "circle", "color": "#ff000000",
			"startPositionX": 20.0, "startPositionY": 20.0, "endPositionX": 24.0, "endPositionY": 20.0},
	}}}, pictureItem(t, store, pictureOf(t, 4, 4, plain(imageWhite))))
	if size := picture.Bounds().Size(); size.X != 30 || size.Y != 30 {
		t.Fatalf("size = %v, want the 30 by 30 picture the first step made", size)
	}
	for point, want := range map[[2]int]color.NRGBA{{5, 5}: imageBlue, {20, 20}: imageRed, {15, 15}: imageWhite, {29, 0}: imageWhite} {
		if got := pixelAt(picture, point[0], point[1]); got != want {
			t.Errorf("pixel %v = %v, want %v", point, got, want)
		}
	}
}
