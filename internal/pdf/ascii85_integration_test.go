package pdf

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
)

func TestReadASCII85StreamWithZeroGroup(t *testing.T) {
	file, err := os.ReadFile("testdata/ascii85_zero_group.pdf")
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	contents := r.Page(1).V.Key("Contents")
	decoded, err := io.ReadAll(contents.Reader())
	if err != nil {
		t.Fatalf("read content stream: %v", err)
	}
	want := []byte("BT /F1 12 Tf 72 720 Td (Hello ASCII85 A\x00\x00\x00\x00\x00\x00\x00\x00B) Tj ET")
	if !bytes.Equal(decoded, want) {
		t.Fatalf("decoded content stream:\n%q\nwant:\n%q", decoded, want)
	}
}

func TestReadASCII85FlateChainedStream(t *testing.T) {
	file, err := os.ReadFile("testdata/ascii85_flate_chain.pdf")
	if err != nil {
		t.Fatal(err)
	}
	text, _, err := Text(file, Limits{})
	if err != nil {
		t.Fatalf("Text: %v", err)
	}
	if !strings.Contains(text, "Hello chained filters") {
		t.Fatalf("extracted text %q, want it to contain %q", text, "Hello chained filters")
	}
}
