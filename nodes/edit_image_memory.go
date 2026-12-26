package nodes

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"math"

	"golang.org/x/image/draw"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A photo of a phone is a file of 4 MB, and 50 MB once each of its pixels has its four
// bytes. So a step asks for the memory of every picture before it makes one, and has
// as few of them at a time as it can.

// openImageFile opens one binary field, bounded in bytes. The store's files are read
// from the disk as they are decoded.
func openImageFile(ctx context.Context, store engine.BinaryStore, item workflow.Item, property string) (storedFile, string, error) {
	reference, found := item.Binary[property]
	if !found || reference.ID == "" {
		return nil, "", fmt.Errorf("the item has no binary field %q", property)
	}
	file, meta, err := openStored(ctx, store, reference, editImageMaxInput)
	if errors.Is(err, errLargerThan) {
		return nil, "", fmt.Errorf("binary field %q is larger than %d bytes", property, editImageMaxInput)
	}
	if err != nil {
		return nil, "", fmt.Errorf("binary field %q could not be read: %w", property, err)
	}
	return file, defaultFileName(meta.FileName, reference.FileName, property), nil
}

// readImageHeader reads a picture's format and size without decoding its
// pixels, and refuses one whose pixels would not fit the limit. A few hundred
// bytes can claim a picture of any size, so this runs before every decode.
func readImageHeader(file io.ReadSeeker, name string) (image.Config, string, error) {
	config, format, err := image.DecodeConfig(file)
	if err == nil {
		_, err = file.Seek(0, io.SeekStart)
	}
	if err != nil {
		return image.Config{}, "", fmt.Errorf("%s is not a picture Edit Image reads (PNG, JPEG, GIF, BMP, TIFF or WebP): %w", name, err)
	}
	if err := checkCanvas(config.Width, config.Height); err != nil {
		return image.Config{}, "", fmt.Errorf("%s: %w", name, err)
	}
	return config, format, nil
}

// decodeImage reads a picture as its format has it. held is the memory it takes.
func decodeImage(memory *stepMemory, file io.ReadSeeker, name string) (decoded image.Image, format string, held int64, err error) {
	config, format, err := readImageHeader(file, name)
	if err != nil {
		return nil, "", 0, err
	}
	most, err := decodingBytes(file, config, format)
	if err != nil {
		return nil, "", 0, fmt.Errorf("%s could not be decoded: %w", name, err)
	}
	if err := memory.take(most); err != nil {
		return nil, "", 0, noRoomForPicture(name, config.Width, config.Height, err)
	}
	decoded, format, err = image.Decode(file)
	if err != nil {
		memory.letGo(most)
		return nil, "", 0, fmt.Errorf("%s could not be decoded: %w", name, err)
	}
	held = min(most, pictureBytes(decoded))
	memory.letGo(most - held)
	return decoded, format, held, nil
}

func noRoomForPicture(name string, width, height int, err error) error {
	return fmt.Errorf("%s of %d by %d pixels: %w", name, width, height, err)
}

// decodingBytes is about what it takes to decode a picture.
func decodingBytes(file io.ReadSeeker, config image.Config, format string) (int64, error) {
	pixels := int64(config.Width) * int64(config.Height)
	switch format {
	case "jpeg":
		samples, progressive := jpegSamples(bufio.NewReader(file))
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return 0, err
		}
		bytes := int64(samples * float64(pixels))
		if progressive {
			bytes *= 1 + 4 // What each pass adds to is kept in four bytes a sample.
		}
		return bytes, nil
	case "gif":
		return pixels, nil
	case "webp", "tiff": // These are read whole first.
		size, err := file.Seek(0, io.SeekEnd)
		if err == nil {
			_, err = file.Seek(0, io.SeekStart)
		}
		return size + 8*pixels, err
	}
	switch model := config.ColorModel; {
	case model == color.RGBA64Model, model == color.NRGBA64Model, model == color.Gray16Model:
		return 8 * pixels, nil
	default:
		if _, paletted := model.(color.Palette); paletted {
			return pixels, nil
		}
		return 4 * pixels, nil
	}
}

// jpegSamples reads from the header of a JPEG picture how many bytes a pixel of it has
// once decoded, and whether it comes in passes. It is careful with a header that it
// does not understand.
func jpegSamples(file *bufio.Reader) (perPixel float64, progressive bool) {
	const unknown = 4
	if _, err := file.Discard(2); err != nil {
		return unknown, true
	}
	for {
		marker, err := file.ReadByte()
		if err != nil {
			return unknown, true
		}
		if marker != 0xFF {
			continue
		}
		for marker == 0xFF {
			if marker, err = file.ReadByte(); err != nil {
				return unknown, true
			}
		}
		if marker == 0 || marker == 1 || marker >= 0xD0 && marker <= 0xD8 {
			continue // These have no length.
		}
		var length [2]byte
		if _, err := io.ReadFull(file, length[:]); err != nil {
			return unknown, true
		}
		left := int(length[0])<<8 + int(length[1]) - 2
		if marker != 0xC0 && marker != 0xC1 && marker != 0xC2 {
			if left < 0 || marker == 0xDA {
				return unknown, true
			}
			if _, err := file.Discard(left); err != nil {
				return unknown, true
			}
			continue
		}
		frame := make([]byte, max(left, 0))
		if _, err := io.ReadFull(file, frame); err != nil || len(frame) < 6 || len(frame) < 6+3*int(frame[5]) {
			return unknown, true
		}
		parts := int(frame[5])
		across, down, samples := 0, 0, 0
		for part := range parts {
			sampling := frame[7+3*part]
			horizontal, vertical := int(sampling>>4), int(sampling&15)
			across, down, samples = max(across, horizontal), max(down, vertical), samples+horizontal*vertical
		}
		if across == 0 || down == 0 {
			return unknown, true
		}
		perPixel = float64(samples) / float64(across*down)
		if parts == 4 || parts == 3 && frame[6] == 'R' {
			perPixel += 4 // It is put together again as one picture.
		}
		return perPixel, marker == 0xC2
	}
}

// pictureBytes is what a decoded picture takes.
func pictureBytes(picture image.Image) int64 {
	switch typed := picture.(type) {
	case *image.RGBA:
		return int64(len(typed.Pix))
	case *image.NRGBA:
		return int64(len(typed.Pix))
	case *image.YCbCr:
		return int64(len(typed.Y) + len(typed.Cb) + len(typed.Cr))
	case *image.Paletted:
		return int64(len(typed.Pix))
	case *image.Gray:
		return int64(len(typed.Pix))
	default:
		return math.MaxInt64
	}
}

// newCanvas asks for the memory of a picture and makes it.
func newCanvas(memory *stepMemory, width, height int) (*image.RGBA, error) {
	if err := checkCanvas(width, height); err != nil {
		return nil, err
	}
	if err := memory.take(canvasBytes(width, height)); err != nil {
		return nil, noRoomForPicture("a picture", width, height, err)
	}
	return image.NewRGBA(image.Rect(0, 0, width, height)), nil
}

func canvasBytes(width, height int) int64 { return 4 * int64(width) * int64(height) }

// canvasOf is a decoded picture in the form that is edited. held is what it takes as
// it is, which is let go.
func canvasOf(memory *stepMemory, decoded image.Image, held int64) (*image.RGBA, error) {
	bounds := decoded.Bounds()
	if ready, ok := decoded.(*image.RGBA); ok && bounds.Min == (image.Point{}) {
		return ready, nil
	}
	canvas, err := newCanvas(memory, bounds.Dx(), bounds.Dy())
	if err != nil {
		return nil, err
	}
	draw.Draw(canvas, canvas.Bounds(), decoded, bounds.Min, draw.Src)
	memory.letGo(held)
	return canvas, nil
}

// scaleImage draws the whole source onto a canvas of another size, with the same
// result as draw.CatmullRom. That holds every row of the source at the new width, in
// 32 bytes a pixel. This holds the few rows that a row of the canvas is made of.
func scaleImage(ctx context.Context, memory *stepMemory, source image.Image, width, height int) (*image.RGBA, error) {
	from := source.Bounds()
	scaled, err := newCanvas(memory, width, height)
	if err != nil {
		return nil, err
	}
	weights := weightBytes(width, from.Dx()) + weightBytes(height, from.Dy())
	if err := memory.take(weights); err != nil {
		return nil, noRoomForPicture("a picture", width, height, err)
	}
	defer memory.letGo(weights)
	columns, rows := scaleWeights(width, from.Dx()), scaleWeights(height, from.Dy())
	window := 0
	for _, row := range rows {
		window = max(window, len(row.weights))
	}
	const rowBytes = 4 * 4 // four channels of four bytes
	buffers := rowBytes * int64(window) * int64(width)
	if err := memory.take(buffers); err != nil {
		return nil, noRoomForPicture("a picture", from.Dx(), from.Dy(), err)
	}
	defer memory.letGo(buffers)

	// kept has the source's rows from first on, at the new width, each in its place
	// modulo window.
	kept := make([][]float32, window)
	for index := range kept {
		kept[index] = make([]float32, 4*width)
	}
	line := image.NewRGBA(image.Rect(0, 0, from.Dx(), 1))
	next := 0
	for y, row := range rows {
		if y%32 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		for next = max(next, row.first); next < row.first+len(row.weights); next++ {
			draw.Draw(line, line.Rect, source, image.Pt(from.Min.X, from.Min.Y+next), draw.Src)
			scaleLine(kept[next%window], line.Pix, columns)
		}
		into := scaled.Pix[y*scaled.Stride : y*scaled.Stride+4*width]
		for x := 0; x < len(into); x += 4 {
			var red, green, blue, alpha float32
			for index, weight := range row.weights {
				pixel := kept[(row.first+index)%window][x : x+4 : x+4]
				red += pixel[0] * weight
				green += pixel[1] * weight
				blue += pixel[2] * weight
				alpha += pixel[3] * weight
			}
			// The curve overshoots at sharp edges, and no colour may be above its alpha.
			into[x] = channelOf(min(red, alpha))
			into[x+1] = channelOf(min(green, alpha))
			into[x+2] = channelOf(min(blue, alpha))
			into[x+3] = channelOf(alpha)
		}
	}
	return scaled, nil
}

func scaleLine(into []float32, line []uint8, columns []scaleWeight) {
	for x, column := range columns {
		var red, green, blue, alpha float32
		at := 4 * column.first
		for _, weight := range column.weights {
			pixel := line[at : at+4 : at+4]
			red += float32(pixel[0]) * weight
			green += float32(pixel[1]) * weight
			blue += float32(pixel[2]) * weight
			alpha += float32(pixel[3]) * weight
			at += 4
		}
		into[4*x], into[4*x+1], into[4*x+2], into[4*x+3] = red, green, blue, alpha
	}
}

// channelOf rounds as draw does, by way of 16 bits.
func channelOf(value float32) uint8 {
	return uint8(uint16(min(max(value*257+0.5, 0), 0xFFFF)) >> 8)
}

// scaleWeight is which pixels of a line of the source a pixel of the new line is made
// of, and how much of each.
type scaleWeight struct {
	first   int
	weights []float32
}

// weightBytes is about what scaleWeights takes, which counts for a picture of one
// pixel by many.
func weightBytes(size, from int) int64 { return 32*int64(size) + 4*5*int64(max(size, from)) }

// scaleWeights spreads the Catmull-Rom curve over the pixels of the source that a new
// pixel covers, or over its four neighbours where the picture grows.
func scaleWeights(size, from int) []scaleWeight {
	scale := float64(from) / float64(size)
	reach, narrow := 2.0, 1.0
	if scale > 1 {
		reach, narrow = 2*scale, 1/scale
	}
	all := make([]scaleWeight, size)
	for index := range all {
		centre := (float64(index)+0.5)*scale - 0.5
		first, last := max(int(math.Ceil(centre-reach)), 0), min(int(math.Floor(centre+reach)), from-1)
		weights, total := make([]float32, 0, last-first+1), 0.0
		for pixel := first; pixel <= last; pixel++ {
			weight := catmullRom(math.Abs(centre-float64(pixel)) * narrow)
			weights, total = append(weights, float32(weight)), total+weight
		}
		for pixel := range weights {
			weights[pixel] /= float32(total)
		}
		all[index] = scaleWeight{first: first, weights: weights}
	}
	return all
}

func catmullRom(distance float64) float64 {
	switch {
	case distance < 1:
		return (1.5*distance-2.5)*distance*distance + 1
	case distance < 2:
		return ((-0.5*distance+2.5)*distance-4)*distance + 2
	default:
		return 0
	}
}
