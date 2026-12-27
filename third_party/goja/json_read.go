package goja

import (
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/dop251/goja/unistring"
)

const (
	// jsonDeep is how deep a document may nest for jsonReader to take it.
	jsonDeep = 1000
	// jsonNames is how many property names a jsonReader remembers.
	jsonNames = 512
)

// jsonReader reads what JSON.parse is given, straight into values. It takes
// well-formed documents only: at anything else it gives up, and JSON.parse
// starts again with encoding/json, whose errors scripts see.
type jsonReader struct {
	r    *Runtime
	text string
	at   int
	// names has the property names so far. Rows share theirs.
	names map[string]unistring.String
	// items are the elements of the arrays that are still open.
	items []Value
	// like is, for each depth, how many properties the last object there had. The
	// next one mostly has as many.
	like [8]int
}

// readJSON answers false where the document is not one for jsonReader.
func (r *Runtime) readJSON(text string) (Value, bool) {
	reader := jsonReader{r: r, text: text}
	value := reader.value(0)
	reader.space()
	return value, value != nil && reader.at == len(text)
}

func (d *jsonReader) space() {
	for d.at < len(d.text) {
		switch d.text[d.at] {
		case ' ', '\t', '\n', '\r':
			d.at++
		default:
			return
		}
	}
}

// next skips blanks and answers the byte there, or 0 at the end.
func (d *jsonReader) next() byte {
	d.space()
	if d.at < len(d.text) {
		return d.text[d.at]
	}
	return 0
}

func (d *jsonReader) word(word string, value Value) Value {
	if !strings.HasPrefix(d.text[d.at:], word) {
		return nil
	}
	d.at += len(word)
	return value
}

// value reads the next value, and answers nil to give up.
func (d *jsonReader) value(depth int) Value {
	switch c := d.next(); c {
	case '{':
		if depth < jsonDeep {
			return d.object(depth)
		}
	case '[':
		if depth < jsonDeep {
			return d.array(depth)
		}
	case '"':
		if text, plain, ok := d.str(); ok {
			if plain {
				// A copy: a short text must not keep the whole document.
				return asciiString(strings.Clone(text))
			}
			return newStringValue(text)
		}
	case 't':
		return d.word("true", valueTrue)
	case 'f':
		return d.word("false", valueFalse)
	case 'n':
		return d.word("null", _null)
	default:
		if c == '-' || c >= '0' && c <= '9' {
			return d.number()
		}
	}
	return nil
}

func (d *jsonReader) object(depth int) Value {
	d.at++
	object := d.r.newBaseObject(d.r.global.ObjectPrototype, classObject)
	if d.next() == '}' {
		d.at++
		return object.val
	}
	// What the last one had is said once, not to each of those that are in it.
	like := &d.like[depth%len(d.like)]
	if n := *like; n > 0 && n <= propMapSmall {
		object.values.few = make([]propEntry, 0, n)
		object.propNames = make([]unistring.String, 0, n)
	}
	*like = 0
	for {
		if d.next() != '"' {
			return nil
		}
		text, plain, ok := d.str()
		if !ok || d.next() != ':' {
			return nil
		}
		d.at++
		name := d.name(text, plain)
		value := d.value(depth + 1)
		if value == nil {
			return nil
		}
		object._put(name, value)
		c := d.next()
		d.at++
		if c == '}' {
			*like = len(object.propNames)
			return object.val
		}
		if c != ',' {
			return nil
		}
	}
}

func (d *jsonReader) name(text string, plain bool) unistring.String {
	if name, known := d.names[text]; known {
		return name
	}
	name := unistring.String(text)
	if plain {
		name = unistring.String(strings.Clone(text))
	} else {
		name = unistring.NewFromString(text)
	}
	if len(d.names) < jsonNames {
		if d.names == nil {
			d.names = map[string]unistring.String{}
		}
		// The key may be a piece of the document, which outlives the names.
		d.names[text] = name
	}
	return name
}

func (d *jsonReader) array(depth int) Value {
	d.at++
	if d.next() == ']' {
		d.at++
		return d.r.newArrayValues(nil)
	}
	first := len(d.items)
	for {
		value := d.value(depth + 1)
		if value == nil {
			return nil
		}
		d.items = append(d.items, value)
		c := d.next()
		d.at++
		if c == ']' {
			values := make([]Value, len(d.items)-first)
			copy(values, d.items[first:])
			clear(d.items[first:])
			d.items = d.items[:first]
			return d.r.newArrayValues(values)
		}
		if c != ',' {
			return nil
		}
	}
}

func (d *jsonReader) digits() bool {
	from := d.at
	for d.at < len(d.text) && d.text[d.at] >= '0' && d.text[d.at] <= '9' {
		d.at++
	}
	return d.at > from
}

func (d *jsonReader) number() Value {
	from, whole := d.at, true
	if d.text[d.at] == '-' {
		d.at++
	}
	zero := d.at < len(d.text) && d.text[d.at] == '0'
	if start := d.at; !d.digits() || zero && d.at > start+1 {
		return nil
	}
	if d.at < len(d.text) && d.text[d.at] == '.' {
		d.at++
		whole = false
		if !d.digits() {
			return nil
		}
	}
	if d.at < len(d.text) && (d.text[d.at] == 'e' || d.text[d.at] == 'E') {
		d.at++
		whole = false
		if d.at < len(d.text) && (d.text[d.at] == '+' || d.text[d.at] == '-') {
			d.at++
		}
		if !d.digits() {
			return nil
		}
	}
	text := d.text[from:d.at]
	if whole && !zero && len(text) <= 15 {
		// Fewer digits than a number holds exactly.
		n, digits := int64(0), strings.TrimPrefix(text, "-")
		for i := range len(digits) {
			n = n*10 + int64(digits[i]-'0')
		}
		if len(digits) < len(text) {
			n = -n
		}
		return intToValue(n)
	}
	n, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return nil
	}
	return floatToValue(n)
}

// str reads the string at d.at. The text is a piece of the document where plain is
// true, and it is ASCII then.
func (d *jsonReader) str() (text string, plain, ok bool) {
	from := d.at + 1
	for i := from; i < len(d.text); i++ {
		switch c := d.text[i]; {
		case c == '"':
			d.at = i + 1
			return d.text[from:i], true, true
		case c < ' ':
			return "", false, false
		case c == '\\' || c >= utf8.RuneSelf:
			return d.unquote(from, i)
		}
	}
	return "", false, false
}

// unquote reads on from the first byte of a string that is not plain.
func (d *jsonReader) unquote(from, i int) (text string, plain, ok bool) {
	out := append(make([]byte, 0, 2*(i-from)+16), d.text[from:i]...)
	for i < len(d.text) {
		c := d.text[i]
		switch {
		case c == '"':
			d.at = i + 1
			return string(out), false, utf8.Valid(out)
		case c < ' ':
			return "", false, false
		case c != '\\':
			out = append(out, c)
			i++
			continue
		}
		if i++; i == len(d.text) {
			break
		}
		c = d.text[i]
		i++
		switch c {
		case '"', '\\', '/':
			out = append(out, c)
		case 'b':
			out = append(out, '\b')
		case 'f':
			out = append(out, '\f')
		case 'n':
			out = append(out, '\n')
		case 'r':
			out = append(out, '\r')
		case 't':
			out = append(out, '\t')
		case 'u':
			char, good := d.hex(i)
			if !good {
				return "", false, false
			}
			i += 4
			if utf16.IsSurrogate(char) {
				// Half a pair is what encoding/json makes of it, U+FFFD.
				low := rune(-1)
				if strings.HasPrefix(d.text[i:], `\u`) {
					if second, good := d.hex(i + 2); good {
						low = second
					}
				}
				if char = utf16.DecodeRune(char, low); char != utf8.RuneError {
					i += 6
				}
			}
			out = utf8.AppendRune(out, char)
		default:
			return "", false, false
		}
	}
	return "", false, false
}

func (d *jsonReader) hex(at int) (rune, bool) {
	if at+4 > len(d.text) {
		return 0, false
	}
	char := rune(0)
	for _, c := range []byte(d.text[at : at+4]) {
		switch {
		case c >= '0' && c <= '9':
			c -= '0'
		case c >= 'a' && c <= 'f':
			c -= 'a' - 10
		case c >= 'A' && c <= 'F':
			c -= 'A' - 10
		default:
			return 0, false
		}
		char = char<<4 | rune(c)
	}
	return char, true
}
