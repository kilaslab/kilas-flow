package nodes

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"math/rand/v2"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/image/draw"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// patternPicture has hard edges, soft shades and, if asked, parts that are see-through.
func patternPicture(width, height int, clear bool) *image.NRGBA {
	picture, noise := image.NewNRGBA(image.Rect(0, 0, width, height)), rand.New(rand.NewPCG(1, 2))
	for y := range height {
		for x := range width {
			shade := color.NRGBA{uint8(x * 255 / width), uint8(y * 255 / height), uint8(noise.IntN(256)), 255}
			if (x/7+y/5)%3 == 0 {
				shade = color.NRGBA{255, 255, 255, 255}
			}
			if clear && (x/11+y/13)%2 == 0 {
				shade.A = uint8(x * 255 / width)
			}
			picture.SetNRGBA(x, y, shade)
		}
	}
	return picture
}

// A picture looks the same as from draw.CatmullRom, which scaled it before.
func TestAScaledPictureLooksAsBefore(t *testing.T) {
	photo := image.NewYCbCr(image.Rect(0, 0, 301, 200), image.YCbCrSubsampleRatio420)
	source := patternPicture(301, 200, false)
	for y := range 200 {
		for x := range 301 {
			shade := source.NRGBAAt(x, y)
			luma, blue, red := color.RGBToYCbCr(shade.R, shade.G, shade.B)
			photo.Y[photo.YOffset(x, y)], photo.Cb[photo.COffset(x, y)], photo.Cr[photo.COffset(x, y)] = luma, blue, red
		}
	}
	for name, picture := range map[string]image.Image{
		"opaque": source, "see-through": patternPicture(301, 200, true), "photo": photo,
		"part of another": patternPicture(301, 200, true).SubImage(image.Rect(20, 30, 250, 190)),
	} {
		for _, size := range []image.Point{{100, 66}, {37, 180}, {301, 20}, {640, 480}, {1000, 7}, {1, 1}, {300, 201}} {
			canvas := image.NewRGBA(image.Rect(0, 0, picture.Bounds().Dx(), picture.Bounds().Dy()))
			draw.Draw(canvas, canvas.Rect, picture, picture.Bounds().Min, draw.Src)
			before := image.NewRGBA(image.Rectangle{Max: size})
			draw.CatmullRom.Scale(before, before.Rect, canvas, canvas.Rect, draw.Src, nil)
			now, err := scaleImage(t.Context(), &stepMemory{ctx: t.Context()}, picture, size.X, size.Y)
			if err != nil {
				t.Fatal(err)
			}
			most := 0
			for index := range before.Pix {
				most = max(most, int(math.Abs(float64(before.Pix[index])-float64(now.Pix[index]))))
			}
			if now.Rect != before.Rect || most > 1 {
				t.Errorf("%s to %v differs by up to %d of 255", name, size, most)
			}
		}
	}
}

func editPicture(t *testing.T, ctx context.Context, contents []byte, parameters map[string]any) (image.Image, error) {
	t.Helper()
	store, err := binary.NewFileStore(t.TempDir(), 64<<20)
	if err != nil {
		t.Fatal(err)
	}
	files := binary.For(store, "tenant-1", "exec-1")
	reference, err := files.Put("photo", "image/jpeg", bytes.NewReader(contents))
	if err != nil {
		t.Fatal(err)
	}
	item := workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": reference}}
	output, err := executeEditImage(ctx, workflow.IRNode{Name: "Edit", Parameters: parameters},
		workflow.NodeInput{"main": {item}}, engine.Request{Binaries: files})
	if err != nil {
		return nil, err
	}
	stored, _, err := files.Get(output[0][0].Binary["data"].ID)
	if err != nil {
		t.Fatal(err)
	}
	defer stored.Close()
	edited, _, err := image.Decode(stored)
	if err != nil {
		t.Fatal(err)
	}
	return edited, nil
}

// A photo of 12 megapixels is made smaller with the memory that runs have in a
// container of 128 MB, and with no more than it asked for.
func TestAPhotoIsMadeSmallerInLittleMemory(t *testing.T) {
	var photo bytes.Buffer
	if err := jpeg.Encode(&photo, image.NewYCbCr(image.Rect(0, 0, 4032, 3024), image.YCbCrSubsampleRatio420), nil); err != nil {
		t.Fatal(err)
	}
	account := runmemory.New(32<<20, false).Account()
	defer account.Close()
	ctx, _ := runmemory.Begin(t.Context(), account)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	edited, err := editPicture(t, ctx, photo.Bytes(), map[string]any{"operation": "resize", "width": 800.0, "height": 800.0})
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	if size := edited.Bounds().Size(); size != image.Pt(800, 600) {
		t.Errorf("the photo became %v", size)
	}
	asked, taken := account.Data(), int64(after.TotalAlloc-before.TotalAlloc)
	if asked < 18<<20 || taken > asked+4<<20 {
		t.Errorf("%d MB were asked for, and %d taken", asked>>20, taken>>20)
	}
}

// A picture that the server has no room for is refused before it is decoded, whatever
// is done with it.
func TestAPictureWithoutRoomIsRefusedByItsSize(t *testing.T) {
	var file bytes.Buffer
	if err := png.Encode(&file, image.NewRGBA(image.Rect(0, 0, 6000, 5000))); err != nil {
		t.Fatal(err)
	}
	for _, parameters := range []map[string]any{
		{"operation": "resize", "width": 100.0, "height": 100.0},
		{"operation": "blur"}, {"operation": "rotate", "rotate": 90.0}, {"operation": "border"},
		{"operation": "crop", "width": 10.0, "height": 10.0},
	} {
		account := runmemory.New(64<<20, false).Account()
		ctx, _ := runmemory.Begin(t.Context(), account)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := editPicture(t, ctx, file.Bytes(), parameters)
		runtime.ReadMemStats(&after)
		account.Close()
		if !runmemory.Refused(err) || !strings.Contains(err.Error(), "6000 by 5000 pixels") {
			t.Errorf("%v: %v, want a refusal with the size", parameters, err)
		}
		if taken := (after.TotalAlloc - before.TotalAlloc) >> 20; taken > 8 {
			t.Errorf("%v: %d MB were taken all the same", parameters, taken)
		}
	}
}

// Each operation asks for what it takes.
func TestEditImageAsksForWhatItTakes(t *testing.T) {
	var photo, screenshot bytes.Buffer
	picture := patternPicture(1600, 1200, false)
	if err := jpeg.Encode(&photo, picture, nil); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&screenshot, patternPicture(1600, 1200, true)); err != nil {
		t.Fatal(err)
	}
	for name, file := range map[string][]byte{"photo": photo.Bytes(), "screenshot": screenshot.Bytes()} {
		for _, parameters := range []map[string]any{
			{"operation": "resize", "width": 3000.0, "height": 3000.0},
			{"operation": "blur", "blur": 1.0}, {"operation": "rotate", "rotate": 90.0}, {"operation": "rotate", "rotate": 30.0},
			{"operation": "border"}, {"operation": "text", "text": "hello"},
			{"operation": "crop", "width": 1000.0, "height": 1000.0, "options": map[string]any{"format": "gif"}},
		} {
			t.Run(fmt.Sprint(name, parameters["operation"], parameters["rotate"]), func(t *testing.T) {
				account := runmemory.New(1<<30, false).Account()
				defer account.Close()
				ctx, _ := runmemory.Begin(t.Context(), account)
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				if _, err := editPicture(t, ctx, file, parameters); err != nil {
					t.Fatal(err)
				}
				runtime.ReadMemStats(&after)
				// The test reads the result, and what is let go on the way counts here.
				asked, taken := account.Data(), int64(after.TotalAlloc-before.TotalAlloc)
				t.Logf("%d MB asked for, %d taken in all", asked>>20, taken>>20)
				if taken > 3*asked {
					t.Errorf("%d MB were asked for, and %d taken in all", asked>>20, taken>>20)
				}
			})
		}
	}
}

// A picture of one pixel by many takes more to scale than its pixels.
func TestScalingAVeryNarrowPictureIsAskedFor(t *testing.T) {
	account := runmemory.New(64<<20, false).Account()
	defer account.Close()
	ctx, _ := runmemory.Begin(t.Context(), account)
	_, err := scaleImage(ctx, &stepMemory{ctx: ctx}, image.NewRGBA(image.Rect(0, 0, 1, 8)), 1, 10_000_000)
	if !runmemory.Refused(err) {
		t.Errorf("%v, want a refusal", err)
	}
}

func TestJPEGHeaderSaysWhatDecodingTakes(t *testing.T) {
	header := func(marker byte, parts ...byte) []byte {
		frame := []byte{8, 0, 10, 0, 10, byte(len(parts))}
		for index, sampling := range parts {
			frame = append(frame, byte(index+1), sampling, 0)
		}
		comment := []byte{0xFF, 0xD8, 0xFF, 0xFE, 0, 4, 0xFF, 0xC2} // A comment that looks like a frame.
		return append(append(comment, 0xFF, marker, 0, byte(len(frame)+2)), frame...)
	}
	for name, test := range map[string]struct {
		file        []byte
		samples     float64
		progressive bool
	}{
		"half the colour":    {header(0xC0, 0x22, 0x11, 0x11), 1.5, false},
		"all the colour":     {header(0xC0, 0x11, 0x11, 0x11), 3, false},
		"in passes":          {header(0xC2, 0x22, 0x11, 0x11), 1.5, true},
		"grey":               {header(0xC0, 0x11), 1, false},
		"four colours":       {header(0xC0, 0x11, 0x11, 0x11, 0x11), 8, false},
		"no sampling":        {header(0xC0, 0, 0, 0), 4, true},
		"cut off":            {header(0xC0, 0x22, 0x11, 0x11)[:20], 4, true},
		"nothing":            {nil, 4, true},
		"a length of nought": {[]byte{0xFF, 0xD8, 0xFF, 0xC0, 0, 0}, 4, true},
		"no frame":           {[]byte{0xFF, 0xD8, 0xFF, 0xDA, 0, 2}, 4, true},
	} {
		samples, progressive := jpegSamples(bufio.NewReader(bytes.NewReader(test.file)))
		if samples != test.samples || progressive != test.progressive {
			t.Errorf("%s: %v, %v, want %v, %v", name, samples, progressive, test.samples, test.progressive)
		}
	}
}
