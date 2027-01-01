package expression

import (
	"errors"
	"math"
	"reflect"
	"strings"
	"time"
	"unicode/utf8"
	"unsafe"
)

// This file writes values out as text, and works out beforehand how much text
// that is. A list may hold one value twice, and that value another one twice:
// sixty lines of it are more text than there is memory in the world, and nothing
// but writing it out or looking first can tell.

// What is counted for a value that is written out, past its own text: quotes,
// commas and colons, and the copy a list or an object takes on the way.
const (
	scalarOutput = 16
	numberOutput = 24
	fieldOutput  = 8
	// copiedObject is what Go takes for an object with up to eight fields,
	// however few it has.
	copiedObject = 312
)

// outputSize adds up how large a value is written out. A value that is held
// several times counts each time, as it is written each time.
type outputSize struct {
	size, limit int
	// tooLarge is the error past limit.
	tooLarge error
	// object is what an object takes besides its fields.
	object int
	// indent is how many characters a level is indented by.
	indent int
	// escapes is whether the characters that JSON writes longer are counted.
	// That reads every text, so it is asked only near the limit.
	escapes bool
	// encoded is how much of it is JSON, and visited how many values it has.
	encoded, visited int
	// special is whether there is a value that JSON has no word for, or that Go
	// writes with another one (see normalizeJSON).
	special bool
}

func (output *outputSize) add(value any, depth int, asJSON bool) error {
	if depth > maxValueDepth {
		return errValueDepth
	}
	output.visited++
	own := scalarOutput + depth*output.indent
	switch typed := value.(type) {
	case string:
		own += len(typed)
		if asJSON && output.escapes {
			own += escapesInJSON(typed)
		}
	case float64:
		own = numberOutput + depth*output.indent
		output.special = output.special || math.IsNaN(typed) || math.IsInf(typed, 0)
	case int, int64, time.Time:
		own += numberOutput
	case dateValue:
		if typed.invalid != nil {
			return typed.invalid
		}
		own += numberOutput
	case nil, bool, namespaceValue:
	case undefinedValue, closure, lineageError:
		output.special = true
	case *jsDate:
		output.special = true
		if own += numberOutput; !asJSON {
			if err := typed.writable(); err != nil {
				return err
			}
		}
	case *duration, *interval:
		output.special = true
		own += 4 * numberOutput
	case *pattern:
		output.special = true
		own += 2 * len(typed.source)
	case []any:
		own = collectionSize + 2*depth*output.indent
		// Go writes a list that was never made as null.
		output.special = output.special || typed == nil
		for _, entry := range typed {
			if err := output.add(entry, depth+1, asJSON); err != nil {
				return err
			}
		}
	case map[string]any:
		return output.addObject(typed, depth)
	case inputSource:
		// Its items are written as they are, see plain.
		output.special = true
		for _, items := range typed.ports {
			for _, item := range items {
				if err := output.addObject(item, depth+2); err != nil {
					return err
				}
			}
		}
		return nil
	case envSource:
		output.special = true
		for name, value := range typed {
			own += fieldOutput + scalarOutput + len(name) + len(value)
		}
	default:
		// A node can leave a list or an object of Go's own in an item.
		if err := output.addOther(reflect.ValueOf(value), depth, asJSON); err != nil {
			return err
		}
	}
	return output.count(own, asJSON)
}

// count adds what a value takes besides the values in it.
func (output *outputSize) count(own int, asJSON bool) error {
	if asJSON {
		output.encoded += own
	}
	if output.size += own; output.size > output.limit {
		return output.tooLarge
	}
	return nil
}

// addObject counts an object with the members it is written with (see members).
// An object is JSON wherever it is written.
func (output *outputSize) addObject(object map[string]any, depth int) error {
	own := output.object + 2*depth*output.indent
	output.special = output.special || object == nil
	for key, entry := range object {
		if key == nodeReadKey || key == itemFilesKey {
			output.special = true
			if read, isNode := entry.(nodeRead); isNode {
				if err := output.add(read.all(), depth+1, true); err != nil {
					return err
				}
			}
			continue
		}
		own += fieldOutput + len(key)
		if output.escapes {
			own += escapesInJSON(key)
		}
		if err := output.add(entry, depth+1, true); err != nil {
			return err
		}
	}
	return output.count(own, true)
}

func (output *outputSize) addOther(value reflect.Value, depth int, asJSON bool) error {
	switch value.Kind() {
	case reflect.String:
		output.size += value.Len()
	case reflect.Slice, reflect.Array:
		output.size += collectionSize
		if value.Type().Elem().Kind() == reflect.Uint8 {
			output.size += value.Len() * 2
			return nil
		}
		for index := range value.Len() {
			if err := output.add(value.Index(index).Interface(), depth+1, asJSON); err != nil {
				return err
			}
		}
	case reflect.Map:
		output.size += collectionSize
		for entry := value.MapRange(); entry.Next(); {
			if err := output.add(entry.Key().Interface(), depth+1, asJSON); err != nil {
				return err
			}
			if err := output.add(entry.Value().Interface(), depth+1, asJSON); err != nil {
				return err
			}
		}
	}
	return nil
}

// escapeLength is how much longer each byte is in JSON, and notASCII for one that
// takes a look at its neighbours.
var escapeLength = func() (longer [256]uint8) {
	for char := range longer {
		switch {
		case char < ' ':
			longer[char] = 5
		case char == '"' || char == '\\':
			longer[char] = 1
		case char >= utf8.RuneSelf:
			longer[char] = notASCII
		}
	}
	return longer
}()

const notASCII = 255

// escapesInJSON is how much longer a text is in JSON, at most.
func escapesInJSON(text string) int {
	longer := 0
	for index := 0; index < len(text); index++ {
		switch more := escapeLength[text[index]]; more {
		case 0:
		case notASCII:
			// Two separators of Unicode are escaped, and a byte that is no
			// character at all.
			decoded, size := utf8.DecodeRuneInString(text[index:])
			if size == 1 || decoded == '\u2028' || decoded == '\u2029' {
				longer += 5
			}
			index += size - 1
		default:
			longer += int(more)
		}
	}
	return longer
}

// output is the size of a value written out, by what the expression may still
// hold.
func (e *evaluator) output(value any, asJSON bool, indent int) (outputSize, error) {
	share := server()
	room, tooLarge := share.expression-e.live, share.errMemory
	output := outputSize{limit: room, tooLarge: tooLarge, object: collectionSize, indent: indent}
	err := output.add(value, 0, asJSON)
	if err == nil && output.encoded > room/6 {
		// JSON writes some characters six times as long.
		output = outputSize{limit: room, tooLarge: tooLarge, object: collectionSize, indent: indent, escapes: true}
		err = output.add(value, 0, asJSON)
	}
	if err != nil {
		return output, err
	}
	if err := e.charge(output.visited/entryRate + output.encoded/jsonRate); err != nil {
		return output, err
	}
	if e.live+output.size > e.allowed {
		if err := e.more(e.live + output.size); err != nil {
			return output, err
		}
	}
	return output, e.scan(output.size, copyRate)
}

// checkResult refuses a value that is too large or too deep to hand back:
// whoever asked for the value copies it and writes it out.
func (e *evaluator) checkResult(value any) error {
	switch value.(type) {
	case []any, map[string]any:
		share := server()
		result := outputSize{limit: share.value(), tooLarge: share.errValue, object: copiedObject}
		if err := result.add(value, 0, true); err != nil || result.size <= share.small {
			return err
		}
		return e.place(share)
	}
	return nil
}

// text is a value as text, by JavaScript's rules (see jsString).
func (e *evaluator) text(value any) (string, error) {
	switch typed := value.(type) {
	case string:
		return typed, nil
	case dateValue:
		if typed.invalid != nil {
			return "", typed.invalid
		}
		return typed.String(), nil
	case float64, nil, undefinedValue, bool, int, int64, time.Time, namespaceValue, closure:
		return jsString(value), nil
	case *jsDate:
		if err := typed.writable(); err != nil {
			return "", err
		}
		return jsString(value), nil
	}
	output, err := e.output(value, false, 0)
	if err != nil {
		return "", err
	}
	text := ""
	if _, isObject := value.(map[string]any); !isObject {
		text = jsString(value)
	} else if text, err = encodeJSON(value, output.special, ""); err != nil {
		text = notJSON
	}
	return text, e.holdText(len(text))
}

// argument is an argument as text. One that is a text was counted when the
// function was called (see scanArguments), any other becomes one only here.
func (e *evaluator) argument(value any) (string, error) {
	text, err := e.text(value)
	if _, isText := value.(string); err != nil || isText {
		return text, err
	}
	return text, e.scan(len(text), convertRate)
}

// json is a value as JSON text, indented where there is an indent. JSON
// cannot carry every value a node leaves in an item: errNotJSON.
func (e *evaluator) json(value any, indent string) (string, error) {
	e.ctx.dropsMember(value)
	output, err := e.output(value, true, len(indent))
	if err != nil {
		return "", err
	}
	text, err := encodeJSON(value, output.special, indent)
	if err != nil {
		return "", errNotJSON
	}
	return text, e.holdText(len(text))
}

var errNotJSON = errors.New("JSON cannot carry the value")

// joined is one text of several pieces.
func (e *evaluator) joined(pieces []string) (string, error) {
	if len(pieces) > 1 && len(pieces[0]) >= growAbove {
		return e.grow(pieces[0], pieces[1:])
	}
	length := 0
	for _, piece := range pieces {
		length += len(piece)
	}
	if err := e.scan(length, copyRate); err != nil {
		return "", err
	}
	if err := e.holdText(length); err != nil {
		return "", err
	}
	return strings.Join(pieces, ""), nil
}

// growAbove is how long a text is before adding to it leaves room for more.
const growAbove = 4 << 10

// grow is a long text with others added to it.
//
// `rows.reduce((text, row) => text + row.name, "")` adds to the text it made the
// time before, and copying it for each row is the square of its length: ten
// thousand rows of a kilobyte were fifty gigabytes. So the text stays the
// beginning of a buffer, and what is added goes behind it. Only the longest text
// of a buffer is added to in place. Any other one ends in the middle of it, and
// is copied like a text from anywhere else, so no text ever changes.
func (e *evaluator) grow(text string, pieces []string) (string, error) {
	added := 0
	for _, piece := range pieces {
		added += len(piece)
	}
	if added == 0 {
		return text, nil
	}
	kept := e.keep()
	copied, held := added, added
	inPlace := len(text) == len(kept.grown) && unsafe.StringData(text) == unsafe.SliceData(kept.grown)
	if !inPlace {
		held += len(text)
	}
	if !inPlace || cap(kept.grown)-len(text) < added {
		copied += len(text)
	}
	if err := e.scan(copied, copyRate); err != nil {
		return "", err
	}
	if err := e.holdText(held); err != nil {
		return "", err
	}
	if !inPlace {
		kept.grown = append(make([]byte, 0, len(text)+added), text...)
	}
	for _, piece := range pieces {
		kept.grown = append(kept.grown, piece...)
	}
	return unsafe.String(unsafe.SliceData(kept.grown), len(kept.grown)), nil
}

// joinedList is the entries of a list as one text, with a separator between them.
func (e *evaluator) joinedList(list []any, separator string) (string, error) {
	if e.ctx.Missing != nil {
		for _, entry := range list {
			e.lacks(entry, nil)
		}
	}
	output, err := e.output(list, false, 0)
	if err != nil {
		return "", err
	}
	between := times(max(len(list)-1, 0), len(separator))
	if output.size+between > output.limit {
		return "", server().errMemory
	}
	if err := e.scan(between, copyRate); err != nil {
		return "", err
	}
	text := joinList(list, separator)
	return text, e.holdText(len(text))
}
