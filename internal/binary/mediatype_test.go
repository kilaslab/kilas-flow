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
