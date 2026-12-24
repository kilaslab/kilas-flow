package binary_test

import (
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/kilaslab/kilas-flow/internal/binary"
)

const (
	oggPage = "OggS\x00\x02\x00\x00\x00\x00\x00\x00\x00\x00\x01\x02\x03\x04\x00\x00\x00\x00\x05\x06\x07\x08\x01\x13"
	pngHead = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"

	jpegHead = "\xff\xd8\xff\xe0\x00\x10JFIF"
	webpHead = "RIFF\x24\x00\x00\x00WEBPVP8 "
	heicHead = "\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1heic"
)

func TestMediaTypeOfADownload(t *testing.T) {
	for name, test := range map[string]struct {
		declared, file, contents, want string
	}{
		"a declared type holds":             {"image/webp", "photo.png", pngHead, "image/webp"},
		"with its parameters":               {"text/csv; charset=latin1", "a.txt", "a,b", "text/csv; charset=latin1"},
		"a declared page stays one":         {"text/html", "page.pdf", "%PDF-1.7", "text/html"},
		"a voice note by its name":          {"application/octet-stream", "file_12.oga", "\x00\x01", "audio/ogg"},
		"nothing declared":                  {"", "song.MP3", "\x00\x01", "audio/mpeg"},
		"just bytes, with a parameter":      {"application/octet-stream; charset=binary", "a.pdf", "\x00\x01", "application/pdf"},
		"just bytes, as Amazon S3 says it":  {"binary/octet-stream", "a.xlsx", "PK\x03\x04", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"},
		"no extension: Opus by its bytes":   {"application/octet-stream", "file_12", oggPage + "OpusHead\x01\x01", "audio/ogg"},
		"no extension: Vorbis":              {"", "", oggPage + "\x01vorbis\x00", "audio/ogg"},
		"no extension: Theora is a film":    {"", "", oggPage + "\x80theora\x03", "video/ogg"},
		"no extension: Ogg of another kind": {"", "", oggPage + "Skeleton", "application/ogg"},
		"no extension: M4A is sound":        {"", "data", "\x00\x00\x00\x20ftypM4A \x00\x00\x02\x00isommp42", "audio/mp4"},
		"no extension: MP4 is a film":       {"", "data", "\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00isommp42", "video/mp4"},
		"no extension: FLAC":                {"", "data", "fLaC\x00\x00\x00\x22", "audio/flac"},
		"no extension: AMR":                 {"", "data", "#!AMR\n\x3c", "audio/amr"},
		"no extension: a picture":           {"application/octet-stream", "download", pngHead, "image/png"},
		"an extension nobody knows":         {"", "photo.bin", pngHead, "image/png"},
		"Ogg of a kind left open":           {"application/ogg", "data", oggPage + "OpusHead\x01\x01", "audio/ogg"},
		"nothing says it":                   {"application/octet-stream", "data", "\x00\x01\x02\x03", "application/octet-stream"},
		"nothing at all":                    {"", "", "", ""},
		// A picture is what its bytes are, and one of four kinds. A provider
		// refuses a PNG called a JPEG, and a kind it does not know.
		"a photo by its name and bytes":     {"application/octet-stream", "photos/file_9.jpg", jpegHead, "image/jpeg"},
		"a PNG with a photo's name":         {"application/octet-stream", "photo.jpg", pngHead, "image/png"},
		"a WebP with a photo's name":        {"", "photo.jpg", webpHead, "image/webp"},
		"a GIF with a film's name":          {"", "fun.mp4", "GIF89a\x01\x00", "image/gif"},
		"a phone's photo":                   {"application/octet-stream", "IMG_1.HEIC", heicHead, "application/octet-stream"},
		"a phone's photo with a JPEG name":  {"application/octet-stream", "IMG_1.jpg", heicHead, "application/octet-stream"},
		"a scan":                            {"", "scan.tiff", "II*\x00\x08\x00", ""},
		"a bitmap":                          {"", "old.bmp", "BM\x46\x00\x00\x00", ""},
		"an icon":                           {"", "favicon.ico", "\x00\x00\x01\x00", ""},
		"an empty photo":                    {"", "photo.jpg", "", ""},
		"a table that begins like a bitmap": {"", "cars", "BMW,Audi", ""},
		"a declared phone photo":            {"image/heic", "IMG_1.jpg", heicHead, "image/heic"},
		"a declared JPEG that is a PNG":     {"image/jpeg", "photo.jpg", pngHead, "image/jpeg"},
		"a PDF with a text's name":          {"application/octet-stream", "invoice.txt", "%PDF-1.7", "application/pdf"},
		// One name for a kind, by its name or its bytes.
		"WAV by its bytes":  {"", "sound", "RIFF\x24\x00\x00\x00WAVEfmt ", "audio/wav"},
		"WAV by its name":   {"", "sound.wav", "RIFF\x24\x00\x00\x00WAVEfmt ", "audio/wav"},
		"AIFF by its bytes": {"", "sound", "FORM\x00\x00\x00\x24AIFF", "audio/aiff"},
		"AVI by its bytes":  {"", "film", "RIFF\x24\x00\x00\x00AVI LIST", "video/x-msvideo"},
		"gzip by its bytes": {"", "log", "\x1f\x8b\x08\x00", "application/gzip"},
		"RAR by its bytes":  {"", "old", "Rar!\x1a\x07\x00", "application/vnd.rar"},
		// A guess never makes a page.
		"a page by its name":     {"application/octet-stream", "page.html", "<html><script>x()</script>", "application/octet-stream"},
		"a page by its bytes":    {"", "data", "<!DOCTYPE html><script>x()</script>", ""},
		"a drawing by its name":  {"application/octet-stream", "logo.svg", "<svg xmlns='http://www.w3.org/2000/svg'/>", "application/octet-stream"},
		"a drawing by its bytes": {"", "logo", "<?xml version=\"1.0\"?><svg/>", ""},
		"a script by its name":   {"", "app.js", "alert(1)", ""},
		"text says too little":   {"application/octet-stream", "data", "name,amount", "application/octet-stream"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := binary.MediaType(test.declared, test.file, []byte(test.contents)); got != test.want {
				t.Errorf("MediaType() = %q, want %q", got, test.want)
			}
			got, body := binary.Identify(test.declared, test.file, iotest.OneByteReader(strings.NewReader(test.contents)))
			if got != test.want {
				t.Errorf("Identify() = %q, want %q", got, test.want)
			}
			if rest, err := io.ReadAll(body); err != nil || string(rest) != test.contents {
				t.Errorf("the body afterwards = %q, %v, want all of it", rest, err)
			}
		})
	}
}

// A body that breaks while it is looked at breaks for whoever stores it too.
func TestIdentifyKeepsAFailingBodysError(t *testing.T) {
	broken := errors.New("connection reset")
	_, body := binary.Identify("", "", io.MultiReader(strings.NewReader("ab"), iotest.ErrReader(broken)))
	if contents, err := io.ReadAll(body); !errors.Is(err, broken) || string(contents) != "ab" {
		t.Fatalf("the body afterwards = %q, %v, want what came and the error", contents, err)
	}
}
