package pdf

import (
	"math/rand/v2"
	"strings"
	"testing"
	"time"
)

// firstOf looks through all entries, as the specification says it.
func firstOf(ranges []byteRange, code string) int {
	for i, each := range ranges {
		if len(each.low) == len(code) && each.low <= code && code <= each.high {
			return i
		}
	}
	return -1
}

func TestSpansFindTheFirstEntryForACode(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	for range 20_000 {
		length := 1 + random.IntN(3)
		code := func(length int) string {
			code := make([]byte, length)
			for i := range code {
				// Few bytes, so that ranges meet, with the first and the last among them.
				code[i] = []byte{0, 1, 2, 3, 0x7f, 0xfe, 0xff}[random.IntN(7)]
			}
			return string(code)
		}
		var ranges []byteRange
		var all []span
		for i := range random.IntN(6) {
			each := byteRange{code(length), code(1 + random.IntN(4))}
			ranges = append(ranges, each)
			all = append(all, newSpan(each.low, each.high, i))
		}
		found := newSpans(all)
		for range 10 {
			code := code(length)
			if got, want := found.first(number(code)), firstOf(ranges, code); got != want {
				t.Fatalf("%x in %x is entry %d, not %d", code, ranges, got, want)
			}
		}
	}
}

func TestFirstLetterOfAFontCounts(t *testing.T) {
	m := &cmap{bfchar: []bfchar{{"\x01", "\x00a"}, {"\x01", "\x00b"}, {"\x02", "\x00c"}}}
	m.space[0] = []byteRange{{"\x00", "\x10"}}
	m.bfrange = []bfrange{{lo: "\x02", hi: "\x05", dst: testValue("\x00p")}, {lo: "\x04", hi: "\x08", dst: testValue("\x00x")}}
	if got := m.Decode("\x01\x02\x03\x04\x05\x06\x08\x09\x20"); got != "acqrsz|\ufffd\ufffd" {
		t.Errorf("reads %q", got)
	}
}

// The time to read a text is not that of its length times that of its font.
func TestLettersAreFoundInLargeFonts(t *testing.T) {
	const entries = 60_000
	many := func(count int, each string) string { return strings.Repeat(each, count) }
	mapping := "1 begincodespacerange <0000> <ffff> endcodespacerange 1 beginbfrange <0002> <0002> <0062> endbfrange " +
		"999999 beginbfchar " + many(entries, "<0001> <0041> ") + "endbfchar 999999 beginbfrange " + many(entries, "<0003> <0004> <0041> ") + "endbfrange "
	names := "[ 1 " + many(entries, "/a ") + "/b ]"
	for name, font := range map[string]string{
		"mapped":      "<< /Type /Font /Encoding /Identity-H /ToUnicode 6 0 R >>",
		"differences": "<< /Type /Font /Encoding << /Differences " + names + " >> >>",
	} {
		started := time.Now()
		text, err := Text(file("", catalog, onePage, page, flate("BT /F 1 Tf <"+many(1<<20, "0002")+"> Tj"), font, flate(mapping)), Limits{})
		if err != nil || len(text) < 1<<20 {
			t.Errorf("%s: read %d letters: %v", name, len(text), err)
		}
		if took := time.Since(started); took > 20*time.Second {
			t.Errorf("%s: took %v", name, took)
		} else {
			t.Log(name, took)
		}
	}
}
