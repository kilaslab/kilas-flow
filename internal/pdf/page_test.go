package pdf

import (
	"testing"
)

func TestUcs2Encoder(t *testing.T) {
	// raw content in PDF (hexed for pretty)
	// 6c5f82cf94f6884c005c284ea4661362636b3e56de5355005c29

	// raw bytes in showEncodedText (hexed for pretty)
	// 6c5f82cf94f6884c00284ea4661362636b3e56de53550029
	data := []byte{
		0x6C, 0x5F, // 江
		0x82, 0xCF, // 苏
		0x94, 0xF6, // 银
		0x88, 0x4C, // 行
		0x00, 0x28, // (
		0x4E, 0xA4, // 交
		0x66, 0x13, // 易
		0x62, 0x63, // 扣
		0x6B, 0x3E, // 款
		0x56, 0xDE, // 回
		0x53, 0x55, // 单
		0x00, 0x29, // )
	}

	var e ucs2Encoder
	text := e.Decode(string(data))

	const want = "江苏银行(交易扣款回单)"
	if text != want {
		t.Errorf("got %q, want %q", text, want)
	}
}

func TestNopEncoder(t *testing.T) {
	e := &nopEncoder{}
	if got := e.Decode("abc"); got != "abc" {
		t.Fatalf("Decode = %q, want %q", got, "abc")
	}
}

func TestByteEncoderWinAnsi(t *testing.T) {
	e := &byteEncoder{&winAnsiEncoding}
	if got := e.Decode("A"); got != "A" {
		t.Fatalf("Decode(A) = %q, want %q", got, "A")
	}
	if got := e.Decode("\x80"); got != "\u20ac" {
		t.Fatalf("Decode(0x80) = %q, want %q (euro)", got, "\u20ac")
	}
}

func TestByteEncoderMacRoman(t *testing.T) {
	e := &byteEncoder{&macRomanEncoding}
	if got := e.Decode("A"); got != "A" {
		t.Fatalf("Decode(A) = %q, want %q", got, "A")
	}
	// 0x80 is Ä in MacRomanEncoding.
	if got := e.Decode("\x80"); got != "\u00c4" {
		t.Fatalf("Decode(0x80) = %q, want %q", got, "\u00c4")
	}
}

func TestDictEncoder(t *testing.T) {
	// Differences array: code 65 -> /Alpha (0x0391).
	e := &dictEncoder{v: testValue(array{int64(65), name("Alpha")})}
	if got := e.Decode("A"); got != "\u0391" {
		t.Fatalf("Decode(A) = %q, want %q", got, "\u0391")
	}

	// Unknown glyph name falls back to the raw byte.
	e2 := &dictEncoder{v: testValue(array{int64(65), name("NotAGlyphName")})}
	if got := e2.Decode("A"); got != "A" {
		t.Fatalf("Decode(A) = %q, want %q (fallback)", got, "A")
	}
}

func TestCmapDecodeBFChar(t *testing.T) {
	m := &cmap{
		space:  [4][]byteRange{},
		bfchar: []bfchar{{orig: "\x00\x01", repl: "\x00A"}}, // 0x0001 -> UTF-16BE "A"
	}
	m.space[1] = []byteRange{{low: "\x00\x00", high: "\xff\xff"}}

	if got := m.Decode("\x00\x01\x00\x01"); got != "AA" {
		t.Fatalf("Decode = %q, want %q", got, "AA")
	}
}

func TestFontEncoderCaches(t *testing.T) {
	f := &Font{V: testValue(dict{name("Encoding"): name("WinAnsiEncoding")})}
	e1 := f.Encoder()
	e2 := f.Encoder()
	if f.enc == nil {
		t.Fatal("encoding was not cached on the Font")
	}
	if e1 != e2 {
		t.Fatal("Encoder() returned different instances; caching is broken")
	}
}
