// Copyright 2014 The Go Authors.  All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package pdf

import (
	"fmt"
	"strings"
)

// A Page represent a single page in a PDF file.
// The methods interpret a Page dictionary stored in V.
type Page struct {
	V Value
}

// Page returns the page for the given page number.
// Page numbers are indexed starting at 1, not 0.
// If the page is not found, Page returns a Page with p.V.IsNull().
func (r *Reader) Page(num int) Page {
	num-- // now 0-indexed
	defer r.meter.since(r.meter.now())
	if r.top == nil {
		r.top = r.branch(r.Trailer().Key("Root").Key("Pages"), objptr{})
	}
	page := r.top
Search:
	for level := 0; page.isPages; level++ {
		if level == maxLevels {
			panic(fmt.Errorf("malformed PDF: more than %d levels of pages", maxLevels))
		}
		if page.count < num {
			return Page{}
		}
		if num < page.before {
			page.next, page.before = 0, 0
		}
		num -= page.before
		before := r.meter.now()
		for ; page.next < page.kids.Len(); page.next++ {
			r.meter.does(1)
			r.meter.since(before)
			kid := page.kids.Index(page.next)
			pages := 0
			switch kid.Key("Type").Name() {
			case "Pages":
				pages = int(kid.Key("Count").Int64())
				if num < pages {
					page = r.branch(kid, page.kids.ref(page.next))
					continue Search
				}
			case "Page":
				if num == 0 {
					return Page{kid}
				}
				pages = 1
			}
			num -= pages
			page.before += pages
		}
		break
	}
	return Page{}
}

// A branch is a part of the page tree. It remembers how far it was searched, so that
// finding the next page does not read all the ones before it again.
type branch struct {
	isPages bool
	count   int
	kids    Value
	// next is the kid that the last page was in, and before the pages in the ones
	// before it.
	next, before int
}

// branch is what page has, which is the object that ref names. ref is empty for one
// that is written in place.
func (r *Reader) branch(page Value, ref objptr) *branch {
	if known, ok := r.branches[ref]; ok {
		return known
	}
	before := r.meter.now()
	found := &branch{
		isPages: page.Key("Type").Name() == "Pages",
		count:   int(page.Key("Count").Int64()),
		kids:    page.Key("Kids"),
	}
	r.meter.since(before)
	if ref == (objptr{}) {
		return found
	}
	r.meter.keeps(branchSize + int64(elementSize*found.kids.Len()))
	if r.branches == nil {
		r.branches = map[objptr]*branch{}
	}
	r.branches[ref] = found
	return found
}

// ref names the object that element i of the array v is, if it is not written in place.
func (v Value) ref(i int) objptr {
	list, _ := v.data.(array)
	ref, _ := list[i].(objptr)
	return ref
}

// NumPage returns the number of pages in the PDF file.
func (r *Reader) NumPage() int {
	defer r.meter.since(r.meter.now())
	return int(r.Trailer().Key("Root").Key("Pages").Key("Count").Int64())
}

func (p Page) findInherited(key string) Value {
	for level, v := 0, p.V; level < maxLevels && !v.IsNull(); level, v = level+1, v.Key("Parent") {
		if r := v.Key(key); !r.IsNull() {
			return r
		}
	}
	return Value{}
}

// Resources returns the resources dictionary associated with the page.
func (p Page) Resources() Value {
	return p.findInherited("Resources")
}

// Fonts returns a list of the fonts associated with the page.
func (p Page) Fonts() []string {
	return p.Resources().Key("Font").Keys()
}

// Font returns the font with the given name associated with the page.
func (p Page) Font(name string) Font {
	return Font{p.Resources().Key("Font").Key(name), nil}
}

// fontCache returns the page's fonts keyed by name, parsing each font only
// once so that repeated text operations don't re-parse its charmap.
func (p Page) fontCache() map[string]*Font {
	fonts := make(map[string]*Font)
	list := p.Resources().Key("Font")
	if entries, ok := list.data.(dict); ok {
		p.V.meter().takes(int64(fontSize * len(entries)))
	}
	for _, name := range list.Keys() {
		fonts[name] = &Font{list.Key(name), nil}
	}
	return fonts
}

// A Font represent a font in a PDF file.
// The methods interpret a Font dictionary stored in V.
type Font struct {
	V   Value
	enc TextEncoding
}

// BaseFont returns the font's name (BaseFont property).
func (f Font) BaseFont() string {
	return f.V.Key("BaseFont").Name()
}

// Encoder returns the encoding between font code point sequences and UTF-8.
//
// The receiver is a pointer so the parsed encoding is cached on the Font;
// with a value receiver the assignment to f.enc would be discarded with the
// copy, defeating the caching entirely.
func (f *Font) Encoder() TextEncoding {
	if f.enc == nil { // caching the Encoder so we don't have to continually parse charmap
		f.enc = f.getEncoder()
	}
	return f.enc
}

func (f Font) getEncoder() TextEncoding {
	enc := f.V.Key("Encoding")
	switch enc.Kind() {
	case Name:
		switch enc.Name() {
		case "WinAnsiEncoding":
			return &byteEncoder{&winAnsiEncoding}
		case "MacRomanEncoding":
			return &byteEncoder{&macRomanEncoding}
		case "Identity-H":
			return f.charmapEncoding()
		case "UniGB-UCS2-H":
			return &ucs2Encoder{}
		default:
			if DebugOn {
				println("unknown encoding", enc.Name())
			}
			return &nopEncoder{}
		}
	case Dict:
		return &dictEncoder{v: enc.Key("Differences")}
	case Null:
		return f.charmapEncoding()
	default:
		if DebugOn {
			println("unexpected encoding", enc.String())
		}
		return &nopEncoder{}
	}
}

func (f *Font) charmapEncoding() TextEncoding {
	toUnicode := f.V.Key("ToUnicode")
	if toUnicode.Kind() == Stream {
		m := readCmap(toUnicode)
		if m == nil {
			return &nopEncoder{}
		}
		return m
	}

	return &byteEncoder{&pdfDocEncoding}
}

type dictEncoder struct {
	v Value
	// letters are the ones that were looked up before.
	letters [256]rune
	known   [256]bool
}

func (e *dictEncoder) Decode(raw string) (text string) {
	r := make([]rune, 0, len(raw))
	e.v.meter().takes(int64(4 * len(raw)))
	for i := 0; i < len(raw); i++ {
		if code := raw[i]; !e.known[code] {
			e.letters[code], e.known[code] = e.letter(code), true
		}
		r = append(r, e.letters[raw[i]])
	}
	return string(r)
}

func (e *dictEncoder) letter(code byte) rune {
	meter := e.v.meter()
	defer meter.since(meter.now())
	meter.does(8 * e.v.Len())
	n := -1
	for j := 0; j < e.v.Len(); j++ {
		x := e.v.Index(j)
		if x.Kind() == Integer {
			n = int(x.Int64())
			continue
		}
		if x.Kind() == Name {
			if int(code) == n {
				if letter := nameToRune[x.Name()]; letter != 0 {
					return letter
				}
			}
			n++
		}
	}
	return rune(code)
}

// A TextEncoding represents a mapping between
// font code points and UTF-8 text.
type TextEncoding interface {
	// Decode returns the UTF-8 text corresponding to
	// the sequence of code points in raw.
	Decode(raw string) (text string)
}

type nopEncoder struct {
}

func (e *nopEncoder) Decode(raw string) (text string) {
	return raw
}

type ucs2Encoder struct{}

func (e *ucs2Encoder) Decode(raw string) (text string) {
	return utf16Decode(raw)
}

type byteEncoder struct {
	table *[256]rune
}

func (e *byteEncoder) Decode(raw string) (text string) {
	r := make([]rune, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		r = append(r, e.table[raw[i]])
	}
	return string(r)
}

type byteRange struct {
	low  string
	high string
}

type bfchar struct {
	orig string
	repl string
}

type bfrange struct {
	lo  string
	hi  string
	dst Value
}

type cmap struct {
	space   [4][]byteRange // codespace range
	bfrange []bfrange
	bfchar  []bfchar
	meter   *meter
	// found is for looking codes up, once all of the above is read.
	found *codes
}

func (m *cmap) Decode(raw string) (text string) {
	var r []rune
	counted := 0
	if m.found == nil {
		m.found = m.codes()
	}
Parse:
	for len(raw) > 0 {
		m.meter.does(64)
		m.meter.takes(int64(12 * (len(r) - counted)))
		counted = len(r)
		for n := 1; n <= 4 && n <= len(raw); n++ { // number of digits in character replacement (1-4 possible)
			code := number(raw[:n])
			if m.found.space[n-1].first(code) < 0 { // see if value is in a codespace range
				continue
			}
			text := raw[:n]
			raw = raw[n:]
			if repl, ok := m.found.bfchar[text]; ok { // check for matching bfchar
				r = m.replace(r, repl)
				continue Parse
			}
			if i := m.found.bfrange[n-1].first(code); i >= 0 { // check for matching bfrange
				bfrange := m.bfrange[i]
				if bfrange.dst.Kind() == String {
					s := bfrange.dst.RawString()
					if bfrange.lo != text { // value isn't at the beginning of the range so scale result
						m.meter.does(len(s))
						m.meter.takes(int64(2 * len(s)))
						b := []byte(s)
						b[len(b)-1] += text[len(text)-1] - bfrange.lo[len(bfrange.lo)-1] // increment last byte by difference
						s = string(b)
					}
					r = m.replace(r, s)
					continue Parse
				}
				if bfrange.dst.Kind() == Array {
					n := text[len(text)-1] - bfrange.lo[len(bfrange.lo)-1]
					v := bfrange.dst.Index(int(n))
					if v.Kind() == String {
						s := v.RawString()
						r = m.replace(r, s)
						continue Parse
					}
					if DebugOn {
						fmt.Printf("array %v\n", bfrange.dst)
					}
				} else {
					if DebugOn {
						fmt.Printf("unknown dst %v\n", bfrange.dst)
					}
				}
			}
			r = append(r, noRune)
			continue Parse
		}
		if DebugOn {
			println("no code space found")
		}
		r = append(r, noRune)
		raw = raw[1:]
	}
	return string(r)
}

// replace adds repl to text, in UTF-16. It may be long, so what that takes is asked for
// before.
func (m *cmap) replace(text []rune, repl string) []rune {
	m.meter.does(len(repl))
	defer m.meter.since(m.meter.now())
	m.meter.takes(int64(12 * len(repl)))
	return append(text, []rune(utf16Decode(repl))...)
}

func readCmap(toUnicode Value) *cmap {
	n := -1
	m := cmap{meter: toUnicode.meter()}
	ok := true
	Interpret(toUnicode, func(stk *Stack, op string) {
		if !ok {
			return
		}
		switch op {
		case "findresource":
			stk.Pop() // category
			stk.Pop() // key
			stk.Push(newDict())
		case "begincmap":
			stk.Push(newDict())
		case "endcmap":
			stk.Pop()
		case "begincodespacerange":
			n = int(stk.Pop().Int64())
		case "endcodespacerange":
			if n < 0 {
				if DebugOn {
					println("missing begincodespacerange")
				}
				ok = false
				return
			}
			for i := 0; i < n; i++ {
				hi, lo := stk.Pop().RawString(), stk.Pop().RawString()
				if len(lo) == 0 || len(lo) != len(hi) {
					if DebugOn {
						println("bad codespace range")
					}
					ok = false
					return
				}
				m.meter.keeps(mappingSize)
				m.space[len(lo)-1] = append(m.space[len(lo)-1], byteRange{lo, hi})
			}
			n = -1
		case "beginbfchar":
			n = int(stk.Pop().Int64())
		case "endbfchar":
			if n < 0 {
				panic("missing beginbfchar")
			}
			for i := 0; i < n; i++ {
				if stk.Len() == 0 {
					break // It says there are more than there are.
				}
				repl, orig := stk.Pop().RawString(), stk.Pop().RawString()
				m.meter.keeps(mappingSize + int64(len(repl)+len(orig)))
				m.bfchar = append(m.bfchar, bfchar{orig, repl})
			}
		case "beginbfrange":
			n = int(stk.Pop().Int64())
		case "endbfrange":
			if n < 0 {
				panic("missing beginbfrange")
			}
			for i := 0; i < n; i++ {
				if stk.Len() == 0 {
					break
				}
				dst, srcHi, srcLo := stk.Pop(), stk.Pop().RawString(), stk.Pop().RawString()
				m.meter.keeps(mappingSize + int64(len(srcLo)+len(srcHi)+len(dst.RawString())+elementSize*dst.Len()))
				m.bfrange = append(m.bfrange, bfrange{srcLo, srcHi, dst})
			}
		case "defineresource":
			stk.Pop().Name() // category
			value := stk.Pop()
			stk.Pop().Name() // key
			stk.Push(value)
		default:
			if DebugOn {
				println("interp\t", op)
			}
		}
	})
	if !ok {
		return nil
	}
	return &m
}

// popArgs pops every value currently on the stack and returns them with the
// bottom of the stack at args[0], matching the operand order expected by PDF
// content-stream operators.
func popArgs(stk *Stack) []Value {
	n := stk.Len()
	args := make([]Value, n)
	for i := n - 1; i >= 0; i-- {
		args[i] = stk.Pop()
	}
	return args
}

// recoverTo recovers from a panic raised while parsing PDF content and stores
// it in err, after calling reset to discard any partially built result. It is
// meant to be deferred by methods that use panic-based parse error handling.
func recoverTo(err *error, reset func()) {
	if r := recover(); r != nil {
		reset()
		*err = caught(r)
	}
}

// decodeText decodes raw font code points with enc and returns UTF-8 text.
func decodeText(enc TextEncoding, raw string) string {
	var b strings.Builder
	for _, ch := range enc.Decode(raw) {
		b.WriteRune(ch)
	}
	return b.String()
}

// GetPlainText returns the page's all text without format.
func (p Page) GetPlainText() (result string, err error) {
	var all strings.Builder
	err = p.text(&all)
	return all.String(), err
}

// text adds the page's text to all.
func (p Page) text(all *strings.Builder) (err error) {
	defer recoverTo(&err, func() {})

	meter := p.V.meter()
	if meter != nil {
		kept, passing := meter.kept, meter.passing
		defer func() { meter.kept, meter.passing = kept, passing }()
	}

	// Handle in case the content page is empty
	if p.V.IsNull() || p.V.Key("Contents").Kind() == Null {
		return nil
	}
	strm := p.V.Key("Contents")
	var enc TextEncoding = &nopEncoder{}
	fonts := p.fontCache()

	showText := func(s string) {
		meter.shows(len(s))
		all.WriteString(s)
	}
	showEncodedText := func(s string) {
		meter.takes(int64(8 * len(s)))
		showText(decodeText(enc, s))
	}

	Interpret(strm, func(stk *Stack, op string) {
		args := popArgs(stk)

		switch op {
		default:
			// Easier debug
			// fmt.Println("<DEBUG><op>", op, "</op><args>", args, "</args>")
			return
		case "BT": // add a space between text objects
			showText("\n")
		case "T*": // move to start of next line
			showEncodedText("\n")
		case "Tf": // set text font and size
			if len(args) != 2 {
				panic("bad TL")
			}
			if font, ok := fonts[args[0].Name()]; ok {
				enc = font.Encoder()
			} else {
				enc = &nopEncoder{}
			}
		case "\"": // set spacing, move to next line, and show text
			if len(args) != 3 {
				panic("bad \" operator")
			}
			fallthrough
		case "'": // move to next line and show text
			if len(args) != 1 {
				panic("bad ' operator")
			}
			fallthrough
		case "Tj": // show text
			if len(args) != 1 {
				panic("bad Tj operator")
			}
			showEncodedText(args[0].RawString())
		case "TJ": // show text, allowing individual glyph positioning
			v := args[0]
			for i := 0; i < v.Len(); i++ {
				x := v.Index(i)
				if x.Kind() == String {
					showEncodedText(x.RawString())
				}
			}
		}
	})
	return nil
}
