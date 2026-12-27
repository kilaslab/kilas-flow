package goja

import (
	"unicode/utf8"
	"unsafe"
)

// jsonBuffer is what JSON.stringify writes to. A large one grows by a quarter and
// not to twice its size, and mostly becomes the string without a copy: a script that
// returns much is near its memory limit just then.
type jsonBuffer struct {
	text []byte
}

const jsonBufferLarge = 256 << 10

// room makes room for n more bytes.
func (b *jsonBuffer) room(n int) {
	if len(b.text)+n <= cap(b.text) {
		return
	}
	size := 2 * cap(b.text)
	if size > jsonBufferLarge {
		size = cap(b.text) + cap(b.text)/4
	}
	grown := make([]byte, len(b.text), max(size, len(b.text)+n, 64))
	copy(grown, b.text)
	b.text = grown
}

func (b *jsonBuffer) WriteByte(c byte) error {
	b.room(1)
	b.text = append(b.text, c)
	return nil
}

func (b *jsonBuffer) WriteString(s string) {
	b.room(len(s))
	b.text = append(b.text, s...)
}

func (b *jsonBuffer) WriteRune(r rune) {
	b.room(utf8.UTFMax)
	b.text = utf8.AppendRune(b.text, r)
}

func (b *jsonBuffer) Len() int { return len(b.text) }

func (b *jsonBuffer) Bytes() []byte { return b.text }

func (b *jsonBuffer) Truncate(n int) { b.text = b.text[:n] }

// String ends the writing.
func (b *jsonBuffer) String() string {
	if len(b.text) < jsonBufferLarge || cap(b.text)-len(b.text) > len(b.text)/4 {
		return string(b.text)
	}
	// Nothing writes to it any more.
	return unsafe.String(unsafe.SliceData(b.text), len(b.text))
}
