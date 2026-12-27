package nodes

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	binaryorder "encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/color/palette"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"math/rand/v2"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	"golang.org/x/image/tiff"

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

// allocated is all the memory that work takes on its way.
func allocated(work func()) int64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	work()
	runtime.ReadMemStats(&after)
	return int64(after.TotalAlloc - before.TotalAlloc)
}

func TestDecodingAPictureAsksForWhatItTakes(t *testing.T) {
	const width, height = 1500, 1000
	size := image.Rect(0, 0, width, height)
	write := func(encode func(io.Writer) error) []byte {
		var file bytes.Buffer
		if err := encode(&file); err != nil {
			t.Fatal(err)
		}
		return file.Bytes()
	}
	asPNG := func(picture image.Image) []byte {
		return write(func(file io.Writer) error { return png.Encode(file, picture) })
	}
	asTIFF := func(picture image.Image) []byte {
		return write(func(file io.Writer) error {
			return tiff.Encode(file, picture, &tiff.Options{Compression: tiff.Deflate})
		})
	}
	photo := write(func(file io.Writer) error { return jpeg.Encode(file, patternPicture(width, height, false), nil) })
	// The same file, said to have its colours as they are.
	plain := append([]byte{0xFF, 0xD8, 0xFF, 0xEE, 0, 14, 'A', 'd', 'o', 'b', 'e', 0, 100, 0, 0, 0, 0, 0}, photo[2:]...)
	paletted := image.NewPaletted(size, palette.Plan9)
	still := write(func(file io.Writer) error { return gif.Encode(file, paletted, nil) })
	interlaced := bytes.Clone(still)
	interlaced[bytes.Index(interlaced, []byte{0x2C, 0, 0, 0, 0})+9] |= 0x40
	for name, test := range map[string]struct {
		file []byte
		most float64 // how much more than it takes may be asked for
	}{
		"photo":                    {photo, 1.1},
		"photo with plain colours": {plain, 1.1},
		"PNG":                      {asPNG(patternPicture(width, height, true)), 1.1},
		"PNG of 16 bits":           {asPNG(image.NewNRGBA64(size)), 1.1},
		"PNG with a palette":       {asPNG(paletted), 1.1},
		"interlaced PNG":           {interlacedPNG(width, height), 1.1},
		"GIF":                      {still, 2.1},
		"interlaced GIF":           {interlaced, 1.1},
		"TIFF":                     {asTIFF(patternPicture(width, height, true)), 2.2},
		// Each of these unpacks to eight bytes a pixel, though it has one.
		"grey TIFF with too much in it":   {greyTIFF(width, height, 0, width*height*8), 1.6},
		"TIFF with a tile larger than it": {greyTIFF(16, 16, 1024, 1024*1024*8), 1.6},
		"TIFF of 16 bits":                 {asTIFF(image.NewNRGBA64(size)), 1.3},
		"WebP with many tables":           {manyTablesWebP(), 1.1},
		"BMP":                             {write(func(file io.Writer) error { return bmp.Encode(file, patternPicture(width, height, false)) }), 1.1},
	} {
		account := runmemory.New(1<<30, false).Account()
		ctx, _ := runmemory.Begin(t.Context(), account)
		memory := &stepMemory{ctx: ctx}
		var picture image.Image
		var held int64
		taken := allocated(func() {
			var err error
			if picture, _, held, err = decodeImage(memory, inMemory{bytes.NewReader(test.file)}, name, false); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		})
		asked := account.Data()
		// Up to a fifth of what is taken is let go on the way, and more where a buffer grows.
		letGo := 1.2
		if strings.HasPrefix(name, "TIFF") || strings.HasPrefix(name, "WebP") {
			letGo = 2
		}
		if BuffersTakeTwice() {
			letGo = 3
		}
		if float64(taken) > letGo*float64(asked)+1<<20 || float64(asked) > test.most*float64(taken)+1<<20 {
			t.Errorf("%s: %d KB were asked for, and %d taken", name, asked>>10, taken>>10)
		}
		if held < pictureBytes(picture)*9/10 || held > pictureBytes(picture) || memory.held != held {
			t.Errorf("%s: %d KB are held for a picture of %d", name, memory.held>>10, pictureBytes(picture)>>10)
		}
		account.Close()
	}
}

// greyTIFF is a black picture of one strip, or of one tile that wide and long, that
// unpacks to so many bytes.
func greyTIFF(width, height, tile, unpacked int) []byte {
	var body bytes.Buffer
	packed := zlib.NewWriter(&body)
	_, _ = packed.Write(make([]byte, unpacked))
	_ = packed.Close()
	fields := [][2]int{{256, width}, {257, height}, {258, 8}, {259, 8}, {262, 1}, {277, 1}}
	if tile == 0 {
		fields = append(fields[:5:5], [2]int{273, -1}, fields[5], [2]int{278, height}, [2]int{279, body.Len()})
	} else {
		fields = append(fields, [][2]int{{322, tile}, {323, tile}, {324, -1}, {325, body.Len()}}...)
	}
	file := binaryorder.LittleEndian.AppendUint16([]byte("II\x2A\x00\x08\x00\x00\x00"), uint16(len(fields)))
	for _, field := range fields {
		if field[1] < 0 { // where the strip or tile is
			field[1] = 8 + 2 + 12*len(fields) + 4
		}
		file = binaryorder.LittleEndian.AppendUint16(binaryorder.LittleEndian.AppendUint16(file, uint16(field[0])), 4)
		file = binaryorder.LittleEndian.AppendUint32(binaryorder.LittleEndian.AppendUint32(file, 1), uint32(field[1]))
	}
	return append(append(file, 0, 0, 0, 0), body.Bytes()...)
}

// A picture in many strips needs room for one at a time, and a header that doesn't say
// how large they are is taken for one with a single strip.
func TestTheLargestPieceOfATIFFIsReadFromItsHeader(t *testing.T) {
	header := func(fields ...[4]uint32) storedFile {
		file := binaryorder.BigEndian.AppendUint16([]byte("MM\x00\x2A\x00\x00\x00\x08"), uint16(len(fields)))
		for _, field := range fields { // the field, its kind, how many, the value
			file = binaryorder.BigEndian.AppendUint16(binaryorder.BigEndian.AppendUint16(file, uint16(field[0])), uint16(field[1]))
			file = binaryorder.BigEndian.AppendUint32(binaryorder.BigEndian.AppendUint32(file, field[2]), field[3])
		}
		return inMemory{bytes.NewReader(file)}
	}
	const all = 2000 * 1500
	for name, test := range map[string]struct {
		file storedFile
		want int64
	}{
		"strips":                   {header([4]uint32{278, 4, 1, 16}), 2000 * 16},
		"strips, a short number":   {header([4]uint32{278, 3, 1, 16 << 16}), 2000 * 16},
		"one strip":                {header([4]uint32{278, 4, 1, 1 << 31}), all},
		"tiles":                    {header([4]uint32{322, 4, 1, 256}, [4]uint32{323, 4, 1, 128}), 256 * 128},
		"tiles without a length":   {header([4]uint32{322, 4, 1, 256}), all},
		"tiles that are too large": {header([4]uint32{322, 4, 1, 1 << 20}, [4]uint32{323, 4, 1, 8}), all},
		"named twice":              {header([4]uint32{278, 4, 1, 16}, [4]uint32{278, 4, 1, 1500}), all},
		"a list":                   {header([4]uint32{278, 4, 2, 16}), all},
		"nothing said":             {header(), all},
		"cut off":                  {inMemory{bytes.NewReader([]byte("II"))}, all},
		"beyond its end":           {inMemory{bytes.NewReader([]byte("II\x2A\x00\xFF\xFF\xFF\xFF"))}, all},
	} {
		if got := tiffPiece(test.file, image.Config{Width: 2000, Height: 1500}); got != test.want {
			t.Errorf("%s: %d pixels, want %d", name, got, test.want)
		}
	}
}

// interlacedPNG is an empty picture that comes in seven passes.
func interlacedPNG(width, height int) []byte {
	file := []byte("\x89PNG\r\n\x1a\n")
	chunk := func(kind string, contents []byte) {
		file = binaryorder.BigEndian.AppendUint32(file, uint32(len(contents)))
		body := append([]byte(kind), contents...)
		file = binaryorder.BigEndian.AppendUint32(append(file, body...), crc32.ChecksumIEEE(body))
	}
	header := binaryorder.BigEndian.AppendUint32(binaryorder.BigEndian.AppendUint32(nil, uint32(width)), uint32(height))
	chunk("IHDR", append(header, 8, 6, 0, 0, 1))
	var rows bytes.Buffer
	packed := zlib.NewWriter(&rows)
	for _, pass := range [][4]int{{8, 8, 0, 0}, {8, 8, 4, 0}, {4, 8, 0, 4}, {4, 4, 2, 0}, {2, 4, 0, 2}, {2, 2, 1, 0}, {1, 2, 0, 1}} {
		across, down := (width-pass[2]+pass[0]-1)/pass[0], (height-pass[3]+pass[1]-1)/pass[1]
		_, _ = packed.Write(make([]byte, down*(1+4*across)))
	}
	_ = packed.Close()
	chunk("IDAT", rows.Bytes())
	chunk("IEND", nil)
	return file
}

func TestWritingAPictureAsksForWhatItTakes(t *testing.T) {
	noise, random := image.NewRGBA(image.Rect(0, 0, 1500, 1000)), rand.New(rand.NewPCG(1, 2))
	for index := range noise.Pix {
		noise.Pix[index] = uint8(random.Uint32())
	}
	for _, format := range []string{"gif", "tiff", "png", "bmp", "jpeg"} {
		for _, canvas := range []*image.RGBA{noise, image.NewRGBA(image.Rect(0, 0, 60_000, 2))} {
			asked := encodingBytes(canvas, format)
			taken := allocated(func() {
				if err := encodeImage(io.Discard, canvas, format, 75); err != nil {
					t.Fatal(err)
				}
			})
			letGo := 1.4
			if format == "tiff" { // Its buffer grows.
				letGo = 2.8
			}
			if float64(taken) > letGo*float64(asked)+2<<20 {
				t.Errorf("%s of %v: %d KB are asked for, and %d taken", format, canvas.Rect.Max, asked>>10, taken>>10)
			}
		}
	}
}

// What an operation asks for, in bytes for each pixel of the picture it starts with.
func TestEditImageAsksForWhatItTakes(t *testing.T) {
	const width, height = 800, 600
	var photo, screenshot bytes.Buffer
	if err := jpeg.Encode(&photo, patternPicture(width, height, false), nil); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&screenshot, patternPicture(width, height, true)); err != nil {
		t.Fatal(err)
	}
	const inPhoto, inScreenshot, canvas = 1.5, 4, 4
	format := func(name string) map[string]any { return map[string]any{"format": name} }
	for _, test := range []struct {
		name              string
		parameters        map[string]any
		photo, screenshot float64
	}{
		{"half the size", map[string]any{"operation": "resize", "width": 400.0, "height": 400.0}, inPhoto + 1, inScreenshot + 1},
		{"twice the size", map[string]any{"operation": "resize", "width": 1600.0, "height": 1600.0}, inPhoto + 16, inScreenshot + 16},
		{"blur", map[string]any{"operation": "blur", "blur": 1.0}, 2 * canvas, 2 * canvas},
		{"a quarter turn", map[string]any{"operation": "rotate", "rotate": 90.0}, 2 * canvas, 2 * canvas},
		{"crop", map[string]any{"operation": "crop", "width": 800.0, "height": 300.0}, 1.5 * canvas, inScreenshot + canvas},
		{"a shape over all", map[string]any{"operation": "draw", "startPositionX": 0.0, "startPositionY": 0.0, "endPositionX": 800.0, "endPositionY": 600.0}, canvas + 8, canvas + 8},
		{"text", map[string]any{"operation": "text", "text": "hello", "options": format("png")}, inPhoto + canvas, inScreenshot + canvas},
		{"as TIFF", map[string]any{"operation": "text", "text": "hello", "options": format("tiff")}, canvas + 10, canvas + 10},
	} {
		for source, file := range map[string][]byte{"photo": photo.Bytes(), "screenshot": screenshot.Bytes()} {
			account := runmemory.New(1<<30, false).Account()
			ctx, _ := runmemory.Begin(t.Context(), account)
			if _, err := editPicture(t, ctx, file, test.parameters); err != nil {
				t.Fatal(err)
			}
			want := test.photo
			if source == "screenshot" {
				want = test.screenshot
			}
			if asked := float64(account.Data()) / (width * height); asked < want-0.01 || asked > want+0.6 {
				t.Errorf("%s, %s: %.2f bytes a pixel were asked for, want %.2f", source, test.name, asked, want)
			}
			account.Close()
		}
	}
}

// Runs whose pictures fit one at a time go on one after another. None waits for
// another's memory while it holds some that the other waits for.
func TestRunsThatEditPicturesWaitForEachOther(t *testing.T) {
	var photo bytes.Buffer
	if err := jpeg.Encode(&photo, patternPicture(800, 600, false), nil); err != nil {
		t.Fatal(err)
	}
	store, err := binary.NewFileStore(t.TempDir(), 64<<20)
	if err != nil {
		t.Fatal(err)
	}
	const need = 800 * 600 * 8
	pool := runmemory.New(need*5/4, false)
	const runs = 6
	ended := make(chan error, runs)
	for run := range runs {
		files := binary.For(store, "tenant-1", fmt.Sprint("exec-", run))
		reference, err := files.Put("photo", "image/jpeg", bytes.NewReader(photo.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		item := workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": reference}}
		go func() {
			account := pool.Account()
			defer account.Close()
			ctx, _ := runmemory.Begin(t.Context(), account)
			_, err := executeEditImage(ctx, workflow.IRNode{Name: "Edit", Parameters: map[string]any{"operation": "rotate", "rotate": 90.0}},
				workflow.NodeInput{"main": {item, item, item}}, engine.Request{Binaries: files})
			ended <- err
		}()
	}
	for range runs {
		if err := <-ended; err != nil {
			t.Error(err)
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

// Only WebP without loss has tables that may take much more than its file.
func TestWebPIsAskedForByItsKind(t *testing.T) {
	webp := func(chunks ...string) storedFile {
		file := []byte("RIFF\x00\x00\x00\x00WEBP")
		for _, kind := range chunks {
			file = binaryorder.LittleEndian.AppendUint32(append(file, kind...), 1000)
			file = append(file, make([]byte, 1000)...)
		}
		return inMemory{bytes.NewReader(file)}
	}
	const each, group = 256_000, 2_700
	for name, test := range map[string]struct {
		file          storedFile
		width, height int
		want          int64
	}{
		"with loss":             {webp("VP8 "), 512, 512, 0},
		"with loss, extended":   {webp("VP8X", "ICCP", "VP8 "), 512, 512, 0},
		"without loss":          {webp("VP8L"), 512, 512, 2600*group + each},
		"alpha without loss":    {webp("VP8X", "ALPH", "VP8 "), 512, 512, 2600*group + each},
		"small":                 {webp("VP8L"), 8, 5, 4 * 53_000},
		"no picture to be seen": {webp("VP8X"), 512, 512, 2600*group + 256*1020},
	} {
		config := image.Config{Width: test.width, Height: test.height}
		if got := webpTables(test.file, config); got != test.want {
			t.Errorf("%s: %d bytes, want %d", name, got, test.want)
		}
	}
	account := runmemory.New(32<<20, false).Account()
	defer account.Close()
	ctx, _ := runmemory.Begin(t.Context(), account)
	_, _, _, err := decodeImage(&stepMemory{ctx: ctx}, inMemory{bytes.NewReader(manyTablesWebP())}, "a.webp", false)
	if !runmemory.Refused(err) || !strings.Contains(err.Error(), "JPEG") {
		t.Errorf("%v, want a refusal that says what to use", err)
	}
}

func TestJPEGHeaderSaysWhatDecodingTakes(t *testing.T) {
	const unknown = 24
	header := func(marker byte, colours ...byte) []byte {
		frame := []byte{8, 0, 10, 0, 10, byte(len(colours))}
		for index, sampling := range colours {
			frame = append(frame, byte(index+1), sampling, 0)
		}
		comment := []byte{0xFF, 0xD8, 0xFF, 0xFE, 0, 4, 0xFF, 0xC2} // A comment that looks like a frame.
		return append(append(comment, 0xFF, marker, 0, byte(len(frame)+2)), frame...)
	}
	adobe := func(kind byte, file []byte) []byte {
		return append([]byte{0xFF, 0xD8, 0xFF, 0xEE, 0, 14, 'A', 'd', 'o', 'b', 'e', 0, 100, 0, 0, 0, 0, kind}, file[2:]...)
	}
	for name, test := range map[string]struct {
		file []byte
		want float64
	}{
		"half the colour":            {header(0xC0, 0x22, 0x11, 0x11), 1.5},
		"all the colour":             {header(0xC0, 0x11, 0x11, 0x11), 3},
		"in passes":                  {header(0xC2, 0x22, 0x11, 0x11), 1.5 + 6},
		"grey":                       {header(0xC0, 0x11), 1},
		"four colours":               {header(0xC0, 0x11, 0x11, 0x11, 0x11), 4 + 4},
		"red, green and blue":        {adobe(0, header(0xC0, 0x22, 0x11, 0x11)), 1.5 + 4},
		"the usual colours by Adobe": {adobe(1, header(0xC0, 0x22, 0x11, 0x11)), 1.5},
		"unusual sampling":           {header(0xC0, 0x24, 0x11, 0x11), 3},
		"no sampling":                {header(0xC0, 0, 0, 0), unknown},
		"cut off":                    {header(0xC0, 0x22, 0x11, 0x11)[:20], unknown},
		"nothing":                    {nil, unknown},
		"a length of nought":         {[]byte{0xFF, 0xD8, 0xFF, 0xC0, 0, 0}, unknown},
		"no frame":                   {[]byte{0xFF, 0xD8, 0xFF, 0xDA, 0, 2}, unknown},
	} {
		if got := jpegBytes(bufio.NewReader(bytes.NewReader(test.file))); got != test.want {
			t.Errorf("%s: %v bytes a pixel, want %v", name, got, test.want)
		}
	}
}

// bitWriter writes what a WebP picture is made of.
type bitWriter struct {
	out []byte
	n   uint
}

func (w *bitWriter) put(v uint32, n int) {
	for i := range n {
		if w.n%8 == 0 {
			w.out = append(w.out, 0)
		}
		w.out[len(w.out)-1] |= byte(v>>i&1) << (w.n % 8)
		w.n++
	}
}

// lengthOrder is the order that the format has the lengths of codes in.
var lengthOrder = []int{17, 18, 0, 1, 2, 3, 4, 5, 16, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}

// tree: the first 1<<bits symbols of the alphabet, each with a code of so many bits.
func (w *bitWriter) tree(bits, alphabet int) {
	w.put(0, 1)
	// code length codes: {bits}: 1 bit "0", 16: 2 bits "10", 18: 2 bits "11"
	w.put(15, 4)
	for _, c := range lengthOrder {
		switch c {
		case bits:
			w.put(1, 3)
		case 16, 18:
			w.put(2, 3)
		default:
			w.put(0, 3)
		}
	}
	w.put(0, 1) // all of the alphabet
	left := 1 << bits
	w.put(0, 1)
	left--
	for left > 0 {
		if left >= 3 {
			n := min(left, 6)
			w.put(1, 2) // code 10, msb first
			w.put(uint32(n-3), 2)
			left -= n
		} else {
			w.put(0, 1)
			left--
		}
	}
	for rest := alphabet - 1<<bits; rest > 0; {
		n := min(rest, 138)
		if n < 11 {
			panic(rest)
		}
		if r := rest - n; r > 0 && r < 11 {
			n -= 11
		}
		w.put(3, 2)
		w.put(uint32(n-11), 7)
		rest -= n
	}
}

// one writes a table of one symbol.
func (w *bitWriter) one(symbol uint32) { w.put(1, 1); w.put(0, 1); w.put(1, 1); w.put(symbol, 8) }

// manyTablesWebP is a picture of 200 by 200 pixels without loss, with as many tables as
// it can have.
func manyTablesWebP() []byte {
	w := &bitWriter{}
	const across, down = 50, 50
	w.put(0x2f, 8)
	w.put(4*across-1, 14)
	w.put(4*down-1, 14)
	w.put(0, 1)
	w.put(0, 3)
	w.put(0, 1) // no transform
	w.put(1, 1)
	w.put(11, 4) // colour cache
	w.put(1, 1)  // meta
	w.put(0, 3)
	// the meta picture
	w.put(0, 1)
	w.tree(8, 280)
	w.tree(8, 256)
	w.one(0)
	w.one(0)
	w.one(0)
	for i := range across * down {
		for _, v := range []int{i & 255, i >> 8} {
			for bit := 7; bit >= 0; bit-- {
				w.put(uint32(v>>bit&1), 1)
			}
		}
	}
	for range across * down {
		w.tree(11, 2328)
		w.tree(8, 256)
		w.tree(8, 256)
		w.tree(8, 256)
		w.one(0)
	}
	for range 16 * across * down { // literal pixels
		w.put(0, 11)
		w.put(0, 24)
	}
	if len(w.out)%2 == 1 {
		w.out = append(w.out, 0)
	}
	var b bytes.Buffer
	b.WriteString("RIFF")
	_ = binaryorder.Write(&b, binaryorder.LittleEndian, uint32(12+len(w.out)))
	b.WriteString("WEBPVP8L")
	_ = binaryorder.Write(&b, binaryorder.LittleEndian, uint32(len(w.out)))
	b.Write(w.out)
	return b.Bytes()
}

// BuffersTakeTwice tells whether a buffer that grows allocates its memory twice, which
// it does in a test with -race.
func BuffersTakeTwice() bool {
	return allocated(func() { new(bytes.Buffer).Grow(4 << 20) }) > 6<<20
}
