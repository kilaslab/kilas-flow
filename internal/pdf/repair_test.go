package pdf

import (
	"bytes"
	"math/rand/v2"
	"strings"
	"testing"
)

// A file is read by the objects in it where its table of them is missing or wrong.
func TestTextOfADamagedFile(t *testing.T) {
	content := "BT /F 12 Tf (Hello) Tj ET"
	whole := file("", catalog, onePage, page, flate(content), font)
	table := bytes.LastIndex(whole, []byte("xref\n0 "))
	packedObjects := inStreams(0, catalog, onePage, page, flate(content), font)
	older := file("", catalog, onePage, page, flate("BT /F 12 Tf (Old) Tj ET"), font)
	newer := append(bytes.Clone(older[:bytes.LastIndex(older, []byte("startxref"))]), "4 0 obj\n"+flate(content)+"\nendobj\n%%EOF\n"...)
	inner := file("", catalog, onePage, page, flate("BT /F 12 Tf (Inner) Tj ET"), font)
	attached := file("", catalog, onePage, page, flate(content), font, streamOf("", string(inner)))
	replace := func(from, to string) []byte { return bytes.Replace(whole, []byte(from), []byte(to), 1) }
	for name, damaged := range map[string][]byte{
		"whole":                       whole,
		"no startxref":                append(bytes.Clone(whole[:bytes.LastIndex(whole, []byte("startxref"))]), "%%EOF"...),
		"no table, no trailer":        whole[:table],
		"a startxref that is wrong":   replace("startxref\n", "startxref\n1"),
		"offsets that are wrong":      replace("0000000009 00000 n", "0000000011 00000 n"),
		"something before the header": append([]byte("HTTP/1.1 200 OK\r\n\r\n"), whole...),
		"something after the end":     append(bytes.Clone(whole), strings.Repeat("<!-- -->", 30)...),
		"version 2.0":                 replace("%PDF-1.7", "%PDF-2.0"),
		"line ends made longer":       bytes.Replace(whole[:table], []byte("obj\n<<"), []byte("obj\r\n<<"), -1),
		"objects in a stream":         packedObjects[:bytes.LastIndex(packedObjects, []byte("startxref"))],
		"an object that was replaced": newer,
		"another file inside":         attached[:bytes.LastIndex(attached, []byte("startxref"))],
	} {
		if text, err := read(t, damaged, 1<<20); err != nil || text != "Hello" {
			t.Errorf("%s: text = %q, %v, want Hello", name, text, err)
		}
	}
	// The first error stands.
	for name, damaged := range map[string]struct {
		file []byte
		want string
	}{
		"no PDF":     {[]byte("<html>" + strings.Repeat(" ", 200) + "4 0 obj << /Type /Catalog >> endobj"), "invalid header"},
		"no objects": {[]byte("%PDF-1.4\n" + strings.Repeat("x", 200)), "EOF"},
		"no catalog": {whole[:20], ""},
	} {
		if text, err := read(t, damaged.file, 1<<20); err == nil || text != "" || !strings.Contains(err.Error(), damaged.want) {
			t.Errorf("%s: text = %q, %v, want %q", name, text, err, damaged.want)
		}
	}
}

// Whatever is broken in a file, reading it ends, without a panic and within its room.
func TestTextOfAnyDamageEnds(t *testing.T) {
	t.Parallel()
	random := rand.New(rand.NewPCG(1, 2))
	files := [][]byte{
		file("", catalog, onePage, page, flate("BT /F 12 Tf (Hello) Tj ET"), font),
		inStreams(3, catalog, onePage, page, flate("BT /F 12 Tf (Hello) Tj ET"), font),
	}
	for round := range 3000 {
		damaged := bytes.Clone(files[round%2])
		for range 1 + random.IntN(6) {
			at := random.IntN(len(damaged))
			switch random.IntN(3) {
			case 0:
				damaged[at] = byte(random.IntN(256))
			case 1:
				damaged = append(damaged[:at], damaged[min(len(damaged), at+random.IntN(40)):]...)
			default:
				from := random.IntN(len(damaged))
				piece := bytes.Clone(damaged[from:min(len(damaged), from+random.IntN(60))])
				damaged = append(damaged[:at:at], append(piece, damaged[at:]...)...)
			}
			if len(damaged) == 0 {
				break
			}
		}
		asked := int64(0)
		_, _ = Text(damaged, Limits{GoOn: func() error { return nil }, Grow: func(bytes int64) error {
			if asked += bytes; asked > 8<<20 {
				return errFull
			}
			return nil
		}})
	}
}
