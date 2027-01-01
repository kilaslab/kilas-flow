// Package plainjson reads JSON as the values a workflow's items are made of: nil, bool,
// float64, string, []any and map[string]any. It makes of a text what encoding/json does,
// in a third of the time, and leaves to it whatever is unusual: a text that is not valid,
// has half a surrogate pair or a number too large.
package plainjson

import (
	"encoding/json"
	"maps"
	"math"
	"math/bits"
	"slices"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"
)

const ordinaryDepth = 1000

// Unmarshal is json.Unmarshal into an any that was nil.
func Unmarshal(text []byte) (any, error) {
	if value, ok := Read(text, ordinaryDepth); ok {
		return value, nil
	}
	var value any
	if err := json.Unmarshal(text, &value); err != nil {
		return nil, err
	}
	return value, nil
}

// Read is what json.Unmarshal makes of a text whose arrays and objects nest no deeper
// than depth. It reports false for a deeper one, and for one that encoding/json has to
// read or refuse.
func Read(text []byte, depth int) (value any, ok bool) {
	return read(text, depth, map[string]any{})
}

func read(text []byte, depth int, names map[string]any) (value any, ok bool) {
	reader := reader{text: text, names: names}
	reader.space()
	if value, ok = reader.value(depth); !ok {
		return nil, false
	}
	reader.space()
	return value, reader.at == len(text)
}

type reader struct {
	text []byte
	at   int
	// names has the short names and texts there were, so that the same one in thousands
	// of rows is there once.
	names map[string]any
	// room is where a text with escapes is put together.
	room []byte
}

const (
	shortName = 32
	shortText = 16
	mostNames = 1024
)

func (reader *reader) space() {
	for reader.at < len(reader.text) {
		switch reader.text[reader.at] {
		case ' ', '\n', '\t', '\r':
			reader.at++
		default:
			return
		}
	}
}

func (reader *reader) next() byte {
	if reader.at < len(reader.text) {
		return reader.text[reader.at]
	}
	return 0
}

func (reader *reader) value(depth int) (any, bool) {
	switch letter := reader.next(); letter {
	case '{':
		if depth == 0 {
			return nil, false
		}
		return reader.object(depth - 1)
	case '[':
		if depth == 0 {
			return nil, false
		}
		return reader.array(depth - 1)
	case '"':
		return reader.string(false)
	case 't':
		return true, reader.word("true")
	case 'f':
		return false, reader.word("false")
	case 'n':
		return nil, reader.word("null")
	default:
		return reader.number()
	}
}

func (reader *reader) word(word string) bool {
	if len(reader.text)-reader.at < len(word) || string(reader.text[reader.at:reader.at+len(word)]) != word {
		return false
	}
	reader.at += len(word)
	return true
}

func (reader *reader) array(depth int) (any, bool) {
	reader.at++
	reader.space()
	list, fields := []any{}, 0
	if reader.next() == ']' {
		reader.at++
		return list, true
	}
	for {
		var value any
		var ok bool
		if reader.next() == '{' && depth > 0 {
			// The rows of a table have as many fields as the one before.
			var row map[string]any
			// A field takes five bytes at least.
			row, ok = reader.fields(depth-1, min(fields, (len(reader.text)-reader.at)/5))
			if places(len(row)) < places(fields) {
				// One with fewer is not to keep the room of the one before: the memory
				// that is counted for a text is that of the fields it has.
				small := make(map[string]any, len(row))
				maps.Copy(small, row)
				row = small
			}
			value, fields = row, len(row)
		} else {
			value, ok = reader.value(depth)
		}
		if !ok {
			return nil, false
		}
		list = append(list, value)
		reader.space()
		switch reader.next() {
		case ',':
			reader.at++
			reader.space()
		case ']':
			reader.at++
			return list, true
		default:
			return nil, false
		}
	}
}

// places is how many fields a map made for so many has room for: 8, 16, 32 and so on,
// of which seven in eight are used.
func places(fields int) int {
	if fields <= 8 {
		return 8
	}
	return 1 << bits.Len(uint((fields*8+6)/7-1))
}

func (reader *reader) object(depth int) (any, bool) {
	fields, ok := reader.fields(depth, 0)
	return fields, ok
}

func (reader *reader) fields(depth, expected int) (map[string]any, bool) {
	reader.at++
	reader.space()
	if reader.next() == '}' {
		reader.at++
		return map[string]any{}, true
	}
	fields := make(map[string]any, expected)
	for {
		if reader.next() != '"' {
			return nil, false
		}
		name, ok := reader.string(true)
		if !ok {
			return nil, false
		}
		reader.space()
		if reader.next() != ':' {
			return nil, false
		}
		reader.at++
		reader.space()
		value, ok := reader.value(depth)
		if !ok {
			return nil, false
		}
		fields[name.(string)] = value
		reader.space()
		switch reader.next() {
		case ',':
			reader.at++
			reader.space()
		case '}':
			reader.at++
			return fields, true
		default:
			return nil, false
		}
	}
}

// plain has the bytes that stand for themselves in a text.
var plain = func() (plain [256]bool) {
	for letter := range plain {
		plain[letter] = letter >= ' ' && letter != '"' && letter != '\\'
	}
	return plain
}()

// string reads a text, or a name, as an any that may be the one read before.
func (reader *reader) string(name bool) (any, bool) {
	start := reader.at + 1
	at, text := start, reader.text
	for at < len(text) && plain[text[at]] {
		at++
	}
	if at == len(text) {
		return nil, false
	}
	if text[at] != '"' {
		return reader.escaped(start, at)
	}
	reader.at = at + 1
	content := text[start:at]
	if len(content) <= shortName {
		if known, ok := reader.names[string(content)]; ok {
			return known, true
		}
	}
	if !utf8.Valid(content) {
		return nil, false
	}
	var made any = string(content)
	if len(content) <= shortName && (name || len(content) <= shortText) && len(reader.names) < mostNames {
		reader.names[made.(string)] = made
	}
	return made, true
}

// escaped reads on where a text has its first escape.
func (reader *reader) escaped(start, at int) (any, bool) {
	text := reader.text
	// The text is no longer than what stands for it, up to the next quote that is one.
	end := at
	for end < len(text) && text[end] != '"' {
		if text[end] == '\\' {
			end++
		}
		end++
	}
	if end >= len(text) {
		return nil, false
	}
	made := append(slices.Grow(reader.room[:0], end-start), text[start:at]...)
	for at < len(text) {
		switch letter := text[at]; {
		case letter == '"':
			reader.at, reader.room = at+1, made
			if !utf8.Valid(made) {
				return nil, false
			}
			return string(made), true
		case letter == '\\':
			if at+1 >= len(text) {
				return nil, false
			}
			at += 2
			switch text[at-1] {
			case '"', '\\', '/':
				made = append(made, text[at-1])
			case 'b':
				made = append(made, '\b')
			case 'f':
				made = append(made, '\f')
			case 'n':
				made = append(made, '\n')
			case 'r':
				made = append(made, '\r')
			case 't':
				made = append(made, '\t')
			case 'u':
				symbol, ok := hexadecimal(text, at)
				if !ok {
					return nil, false
				}
				at += 4
				if utf16.IsSurrogate(symbol) {
					if at+2 > len(text) || text[at] != '\\' || text[at+1] != 'u' {
						return nil, false
					}
					second, ok := hexadecimal(text, at+2)
					if symbol = utf16.DecodeRune(symbol, second); !ok || symbol == utf8.RuneError {
						return nil, false
					}
					at += 6
				}
				made = utf8.AppendRune(made, symbol)
			default:
				return nil, false
			}
		case letter < ' ':
			return nil, false
		default:
			from := at
			for at < len(text) && plain[text[at]] {
				at++
			}
			made = append(made, text[from:at]...)
		}
	}
	return nil, false
}

func hexadecimal(text []byte, at int) (symbol rune, ok bool) {
	if at+4 > len(text) {
		return 0, false
	}
	for _, letter := range text[at : at+4] {
		switch {
		case letter >= '0' && letter <= '9':
			symbol = symbol<<4 | rune(letter-'0')
		case letter >= 'a' && letter <= 'f':
			symbol = symbol<<4 | rune(letter-'a'+10)
		case letter >= 'A' && letter <= 'F':
			symbol = symbol<<4 | rune(letter-'A'+10)
		default:
			return 0, false
		}
	}
	return symbol, true
}

// tens are the powers of ten that a float64 has exactly.
var tens = [...]float64{1, 1e1, 1e2, 1e3, 1e4, 1e5, 1e6, 1e7, 1e8, 1e9, 1e10, 1e11, 1e12, 1e13, 1e14, 1e15}

// exactDigits is how many digits a float64 always has exactly, and with them the
// quotient by one of tens is the nearest number to the decimal one.
const exactDigits = 15

func (reader *reader) number() (any, bool) {
	text, start := reader.text, reader.at
	at := start
	digits := func() (count int) {
		from := at
		for at < len(text) && text[at]-'0' <= 9 {
			at++
		}
		return at - from
	}
	negative := at < len(text) && text[at] == '-'
	if negative {
		at++
	}
	first := at
	whole := digits()
	if whole == 0 || whole > 1 && text[first] == '0' {
		return nil, false
	}
	fraction := 0
	if at < len(text) && text[at] == '.' {
		at++
		if fraction = digits(); fraction == 0 {
			return nil, false
		}
	}
	exponent := at < len(text) && (text[at] == 'e' || text[at] == 'E')
	if exponent {
		at++
		if at < len(text) && (text[at] == '+' || text[at] == '-') {
			at++
		}
		if digits() == 0 {
			return nil, false
		}
	}
	reader.at = at
	if !exponent && whole+fraction <= exactDigits {
		number := int64(0)
		for _, letter := range text[first : first+whole] {
			number = number*10 + int64(letter-'0')
		}
		if fraction > 0 {
			for _, letter := range text[first+whole+1 : at] {
				number = number*10 + int64(letter-'0')
			}
		}
		value := float64(number) / tens[fraction]
		if negative {
			value = math.Copysign(value, -1)
		}
		return value, true
	}
	value, err := strconv.ParseFloat(string(text[start:at]), 64)
	return value, err == nil
}
