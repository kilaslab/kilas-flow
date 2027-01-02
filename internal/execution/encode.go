package execution

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Redacted is JSON text that holds no credential material. Only this package
// makes one, so whoever is handed one need not redact it again.
type Redacted struct{ text json.RawMessage }

// JSON is the text. It must not be changed.
func (redacted Redacted) JSON() json.RawMessage { return redacted.text }

// Is reports whether text is this very text and not one that replaced it.
func (redacted Redacted) Is(text []byte) bool {
	return len(text) > 0 && len(text) == len(redacted.text) && &text[0] == &redacted.text[0]
}

// RedactOnce is Redact for a text that may already have been through it.
func RedactOnce(text json.RawMessage, already Redacted) json.RawMessage {
	if already.Is(text) {
		return text
	}
	return Redact(text)
}

// ItemEncoder writes the items of one execution's node runs as JSON, withholding
// what Redact withholds as it goes. The text says what Redact makes of the one
// json.Marshal gives (FuzzItemEncoderMatchesRedact), without writing the
// credentials first, reading the text back to find them, and checking that it
// is valid.
//
// An item is usually written twice, as one node's output and as the next one's
// input, and the runner hands both the same object. The encoder keeps what it
// wrote for an object and copies that the second time, so an object must not
// change once it was given to it. It is not safe for concurrent use.
type ItemEncoder struct {
	written map[uintptr]writtenObject
	held    int
	keys    map[string]encodedKey
	// shapes is, for each depth, the keys of the last object written there.
	shapes []objectShape
	depth  int
	// values holds what the objects being written have for their keys, the
	// innermost one's last.
	values []any
	// nesting is how many objects and arrays are open in the item's data.
	nesting int
	// fresh are the objects whose text is still in the buffer.
	fresh []uintptr
	// had is what the buffer had room for before anything was written.
	had int
	// length answers about how long the text being written gets. It is nil once
	// it was asked.
	length func() int64
}

// writtenObject is an object with its text. Holding the object keeps its
// address from being given to another one.
type writtenObject struct {
	object map[string]any
	text   []byte
	// start and end are where the text stands in the buffer, while text is nil.
	start, end int
}

// buffers are what texts are written into before they are cut to size. One
// that grows as it is written is copied several times over on the way, and
// keeps the room it did not need.
var buffers = sync.Pool{New: func() any { return new([]byte) }}

// largestBuffer bounds what one of them holds on to between uses.
const largestBuffer = 4 << 20

// measuredFrom is how long a text gets before its whole length is measured, so
// that the room for the rest is made once. That waits while the text is in a buffer that
// had room for more than leastRoom from the start, as most have from a text before.
const (
	measuredFrom = 256 << 10
	leastRoom    = 32 << 10
)

// objectShape is an object's keys in the order they are written. The items of
// a list nearly always have the same ones, and collecting and sorting them
// again for each was most of the work of writing it.
type objectShape struct {
	names []string
	keys  []encodedKey
	// named is the position of the keys that may name a sensitive header.
	named []int
}

// encodedKey is what one object key means and how it is written.
type encodedKey struct {
	text                   []byte
	sensitive, name, value bool
}

// An encoder forgets what it wrote past this many bytes, and the keys it met
// past this many, so that a long run does not hold its whole trace twice.
const (
	encoderHeldBytes = 8 << 20
	encoderKeys      = 1024
	// encoderObjectBytes is about what remembering one object takes besides
	// its text.
	encoderObjectBytes = 256
	// encoderNesting is how deep an item's data may nest. encoding/json reads
	// 10,000 levels, of which the lists around the items take a few, and what
	// it cannot read must not be stored.
	encoderNesting = 9990
)

// Input encodes a node's input.
func (encoder *ItemEncoder) Input(input workflow.NodeInput) (Redacted, error) {
	if input == nil {
		return Redacted{text: json.RawMessage("null")}, nil
	}
	encoder.length = func() int64 {
		length := int64(0)
		for _, items := range input {
			length += runmemory.Text(items)
		}
		return length
	}
	return keyed(encoder, input, encoder.items)
}

// Outputs encodes a run's output, which is the last nodes' by node ID.
func (encoder *ItemEncoder) Outputs(outputs map[string]workflow.NodeOutput) (Redacted, error) {
	if outputs == nil {
		return Redacted{text: json.RawMessage("null")}, nil
	}
	encoder.length = func() int64 {
		length := int64(0)
		for _, output := range outputs {
			length += outputLength(output)
		}
		return length
	}
	return keyed(encoder, outputs, encoder.output)
}

func outputLength(output workflow.NodeOutput) int64 {
	length := int64(0)
	for _, items := range output {
		length += runmemory.Text(items)
	}
	return length
}

// room makes room for the whole text at once when it turns out to be a large
// one. Growing step by step takes several times its size on the way.
func (encoder *ItemEncoder) room(text []byte, more int) []byte {
	// In JSON a character takes up to six bytes.
	fits := cap(text) == encoder.had && len(text)+6*more+leastRoom <= cap(text)
	if len(text)+more <= measuredFrom || encoder.length == nil || fits {
		return text
	}
	length := encoder.length()
	encoder.length = nil
	if whole := int(length + length/32); whole > cap(text) && whole > len(text)+more {
		return append(make([]byte, 0, whole), text...)
	}
	return text
}

// keyed encodes an object whose values write encodes.
func keyed[Values ~map[string]Value, Value any](encoder *ItemEncoder, values Values, write func([]byte, Value) ([]byte, error)) (Redacted, error) {
	return encoder.buffered(func(text []byte) ([]byte, error) { return writeKeyed(encoder, text, values, write) })
}

// buffered hands out what write appends to an empty text.
func (encoder *ItemEncoder) buffered(write func([]byte) ([]byte, error)) (Redacted, error) {
	buffer := buffers.Get().(*[]byte)
	defer buffers.Put(buffer)
	panicked := true
	defer func() {
		if panicked {
			// It stopped in the middle of an object, so nothing it remembers holds.
			*encoder = ItemEncoder{}
		}
	}()
	encoder.had = cap(*buffer)
	text, err := write((*buffer)[:0])
	panicked = false
	encoder.length = nil
	if err != nil {
		// What was written before it failed is not kept.
		for _, address := range encoder.fresh {
			delete(encoder.written, address)
		}
		encoder.fresh = encoder.fresh[:0]
		return Redacted{}, err
	}
	if cap(text) <= largestBuffer {
		*buffer = text
	}
	return encoder.finish(cut(text)), nil
}

// cut is a text without the room it was written into. One too large for the pool
// is handed out as it is, unless much of its room is left: a run's data may be a
// good part of what the server has, and a copy as much again.
func cut(text []byte) []byte {
	if cap(text) > largestBuffer && cap(text)-len(text) <= len(text)/4 {
		return text
	}
	return bytes.Clone(text)
}

func writeKeyed[Values ~map[string]Value, Value any](encoder *ItemEncoder, text []byte, values Values, write func([]byte, Value) ([]byte, error)) ([]byte, error) {
	text = append(text, '{')
	for index, name := range slices.Sorted(maps.Keys(values)) {
		if index > 0 {
			text = append(text, ',')
		}
		key := encoder.key(name)
		text = append(text, key.text...)
		if key.sensitive {
			text = append(text, redactedText...)
			continue
		}
		var err error
		if text, err = write(text, values[name]); err != nil {
			return nil, err
		}
	}
	return append(text, '}'), nil
}

// Output encodes a node's output.
func (encoder *ItemEncoder) Output(output workflow.NodeOutput) (Redacted, error) {
	encoder.length = func() int64 { return outputLength(output) }
	return encoder.buffered(func(text []byte) ([]byte, error) { return encoder.output(text, output) })
}

func (encoder *ItemEncoder) output(text []byte, output workflow.NodeOutput) ([]byte, error) {
	if output == nil {
		return append(text, "null"...), nil
	}
	text = append(text, '[')
	for index, items := range output {
		if index > 0 {
			text = append(text, ',')
		}
		var err error
		if text, err = encoder.items(text, items); err != nil {
			return nil, err
		}
	}
	return append(text, ']'), nil
}

// finish hands out a text and decides what may be remembered from it: the
// objects written so far point into it.
func (encoder *ItemEncoder) finish(text []byte) Redacted {
	for _, address := range encoder.fresh {
		written := encoder.written[address]
		written.text = text[written.start:written.end:written.end]
		encoder.written[address] = written
	}
	encoder.fresh = encoder.fresh[:0]
	encoder.held += len(text)
	if encoder.held > encoderHeldBytes {
		encoder.written, encoder.shapes, encoder.held = nil, nil, 0
	}
	return Redacted{text: text}
}

// Keeps reports whether the encoder keeps texts for objects it may meet again.
func (encoder *ItemEncoder) Keeps() bool { return len(encoder.written) > 0 }

// Forget lets go of them. The same objects are encoded again then.
func (encoder *ItemEncoder) Forget() { *encoder = ItemEncoder{keys: encoder.keys} }

func (encoder *ItemEncoder) items(text []byte, items []workflow.Item) ([]byte, error) {
	if items == nil {
		return append(text, "null"...), nil
	}
	text = append(text, '[')
	var files []byte
	for index, item := range items {
		if index > 0 {
			text = append(text, ',')
		}
		text = append(encoder.room(text, 0), `{"json":`...)
		address := reflect.ValueOf(item.JSON).Pointer()
		if known, found := encoder.written[address]; found && address != 0 {
			if known.text == nil {
				known.text = text[known.start:known.end]
			}
			text = append(encoder.room(text, len(known.text)), known.text...)
		} else {
			start := len(text)
			var err error
			if text, err = encoder.object(text, item.JSON); err != nil {
				return nil, err
			}
			if address != 0 {
				if encoder.written == nil {
					encoder.written = make(map[uintptr]writtenObject)
				}
				encoder.written[address] = writtenObject{object: item.JSON, start: start, end: len(text)}
				encoder.fresh = append(encoder.fresh, address)
				encoder.held += encoderObjectBytes
			}
		}
		if len(item.Binary) > 0 {
			// The files themselves are stored elsewhere. Rows of one file say the same.
			if index == 0 || !maps.Equal(item.Binary, items[index-1].Binary) {
				binaries, err := json.Marshal(map[string]any{"binary": item.Binary})
				if err != nil {
					return nil, err
				}
				files = Redact(binaries)
			}
			text = append(encoder.room(text, len(files)), ',')
			text = append(text, files[1:len(files)-1]...)
		}
		if item.Paired != nil {
			text = append(text, `,"pairedItem":`...)
			text = appendPaired(text, item.Paired)
		}
		text = append(text, '}')
	}
	return append(text, ']'), nil
}

func appendPaired(text []byte, paired *workflow.PairedItem) []byte {
	text = append(text, `{"sourceNodeId":`...)
	text = appendString(text, paired.SourceNodeID)
	if paired.SourcePort != "" {
		text = append(text, `,"sourcePort":`...)
		text = appendString(text, paired.SourcePort)
	}
	text = append(text, `,"runIndex":`...)
	text = strconv.AppendInt(text, int64(paired.RunIndex), 10)
	text = append(text, `,"itemIndex":`...)
	text = strconv.AppendInt(text, int64(paired.ItemIndex), 10)
	if paired.Lost {
		text = append(text, `,"lost":true`...)
	}
	if paired.Shared {
		text = append(text, `,"shared":true`...)
	}
	if paired.Parent != nil {
		text = append(text, `,"parent":`...)
		text = appendPaired(text, paired.Parent)
	}
	if len(paired.From) > 0 {
		text = append(text, `,"from":[`...)
		for index, from := range paired.From {
			if index > 0 {
				text = append(text, ',')
			}
			text = append(text, `{"nodeId":`...)
			text = appendString(text, from.NodeID)
			text = append(text, `,"port":`...)
			text = appendString(text, from.Port)
			text = append(text, `,"output":`...)
			text = strconv.AppendInt(text, int64(from.Output), 10)
			text = append(text, `,"run":`...)
			text = strconv.AppendInt(text, int64(from.Run), 10)
			text = append(text, `,"index":`...)
			text = strconv.AppendInt(text, int64(from.Index), 10)
			text = append(text, '}')
		}
		text = append(text, ']')
	}
	for index, between := range paired.Passed() {
		if index == 0 {
			text = append(text, `,"between":[`...)
		} else {
			text = append(text, ',')
		}
		text = appendString(text, between)
	}
	if len(paired.Passed()) > 0 {
		text = append(text, ']')
	}
	return append(text, '}')
}

const redactedText = `"` + RedactedValue + `"`

func (encoder *ItemEncoder) value(text []byte, value any) ([]byte, error) {
	if len(text) > measuredFrom {
		// A list of many small ones grows the text too.
		text = encoder.room(text, 0)
	}
	switch typed := value.(type) {
	case nil:
		return append(text, "null"...), nil
	case string:
		return appendString(encoder.room(text, len(typed)), typed), nil
	case bool:
		return strconv.AppendBool(text, typed), nil
	case float64:
		if whole := int64(typed); float64(whole) == typed && whole > -1e15 && whole < 1e15 && (whole != 0 || !math.Signbit(typed)) {
			return strconv.AppendInt(text, whole, 10), nil
		}
		return appendMarshalled(text, typed)
	case int:
		return strconv.AppendInt(text, int64(typed), 10), nil
	case int64:
		return strconv.AppendInt(text, typed, 10), nil
	case map[string]any:
		return encoder.object(text, typed)
	case []any:
		if typed == nil {
			return append(text, "null"...), nil
		}
		if err := encoder.nest(); err != nil {
			return nil, err
		}
		defer func() { encoder.nesting-- }()
		text = append(text, '[')
		for index, element := range typed {
			if index > 0 {
				text = append(text, ',')
			}
			var err error
			if text, err = encoder.value(text, element); err != nil {
				return nil, err
			}
		}
		return append(text, ']'), nil
	default:
		return appendMarshalled(text, value)
	}
}

// nest opens one more object or array.
func (encoder *ItemEncoder) nest() error {
	if encoder.nesting >= encoderNesting {
		return fmt.Errorf("data is nested more than %d levels deep", encoderNesting)
	}
	encoder.nesting++
	return nil
}

func (encoder *ItemEncoder) object(text []byte, object map[string]any) ([]byte, error) {
	if object == nil {
		return append(text, "null"...), nil
	}
	if err := encoder.nest(); err != nil {
		return nil, err
	}
	defer func() { encoder.nesting-- }()
	depth := encoder.depth
	if depth == len(encoder.shapes) {
		encoder.shapes = append(encoder.shapes, objectShape{})
	}
	encoder.depth++
	defer func() { encoder.depth = depth }()
	if len(encoder.shapes[depth].names) == len(object) {
		written, fits, err := encoder.shaped(text, object, encoder.shapes[depth])
		if fits || err != nil {
			return written, err
		}
	}
	shape := objectShape{names: make([]string, 0, len(object)), keys: make([]encodedKey, 0, len(object))}
	for name := range object {
		shape.names = append(shape.names, name)
	}
	slices.Sort(shape.names)
	for index, name := range shape.names {
		key := encoder.key(name)
		shape.keys = append(shape.keys, key)
		if key.name {
			shape.named = append(shape.named, index)
		}
	}
	if len(shape.names) <= encoderKeys {
		encoder.shapes[depth] = shape
	}
	text, _, err := encoder.shaped(text, object, shape)
	return text, err
}

// shaped writes an object with as many keys as shape has. It reports false,
// having written nothing, when the keys turn out to be others: found out
// halfway, the values before that would be written twice, and twice again at
// each level inside them.
func (encoder *ItemEncoder) shaped(text []byte, object map[string]any, shape objectShape) (_ []byte, fits bool, err error) {
	// The name of a sensitive header condemns the value beside it.
	base := len(encoder.values)
	defer func() {
		clear(encoder.values[base:])
		encoder.values = encoder.values[:base]
	}()
	for _, name := range shape.names {
		value, found := object[name]
		if !found {
			return text, false, nil
		}
		encoder.values = append(encoder.values, value)
	}
	withheld := false
	for _, index := range shape.named {
		switch typed := encoder.values[base+index].(type) {
		case string:
			withheld = withheld || isSensitiveKey(typed)
		case nil, bool, float64, map[string]any, []any:
		default:
			// Only its JSON says whether this is a string.
			text, err = appendMarshalled(text, object)
			return text, true, err
		}
	}
	text = append(text, '{')
	for index := range shape.names {
		if index > 0 {
			text = append(text, ',')
		}
		key := &shape.keys[index]
		text = append(text, key.text...)
		if key.sensitive || withheld && key.value {
			text = append(text, redactedText...)
			continue
		}
		if text, err = encoder.value(text, encoder.values[base+index]); err != nil {
			return nil, false, err
		}
	}
	return append(text, '}'), true, nil
}

// key looks a key up once per encoder, because the same few come back in every
// item.
func (encoder *ItemEncoder) key(name string) encodedKey {
	if known, found := encoder.keys[name]; found {
		return known
	}
	// Redact reads the key as the text spells it, where a byte that is not
	// UTF-8 has become the replacement character.
	normalized := normalizeKey(name)
	key := encodedKey{
		text:      append(appendString(nil, name), ':'),
		sensitive: isSensitiveKey(name),
		name:      normalized == headerPairKeys.name,
		value:     normalized == headerPairKeys.value,
	}
	if encoder.keys == nil || len(encoder.keys) >= encoderKeys {
		encoder.keys = make(map[string]encodedKey)
	}
	encoder.keys[name] = key
	return key
}

// appendMarshalled writes a value the encoder has no shorter way for.
func appendMarshalled(text []byte, value any) ([]byte, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("encode %T: %w", value, err)
	}
	return append(text, Redact(encoded)...), nil
}

// appendString quotes a string as json.Marshal does.
func appendString(text []byte, value string) []byte {
	plain := true
	for index := 0; index < len(value); index++ {
		if letter := value[index]; letter < ' ' || letter >= utf8.RuneSelf || letter == '"' || letter == '\\' || letter == '<' || letter == '>' || letter == '&' {
			plain = false
			break
		}
	}
	if plain {
		text = append(text, '"')
		text = append(text, value...)
		return append(text, '"')
	}
	const hexadecimal = "0123456789abcdef"
	text = append(text, '"')
	written := 0
	for index := 0; index < len(value); {
		letter := value[index]
		if letter < utf8.RuneSelf {
			if letter >= ' ' && letter != '"' && letter != '\\' && letter != '<' && letter != '>' && letter != '&' {
				index++
				continue
			}
			text = append(text, value[written:index]...)
			switch letter {
			case '"', '\\':
				text = append(text, '\\', letter)
			case '\b':
				text = append(text, `\b`...)
			case '\f':
				text = append(text, `\f`...)
			case '\n':
				text = append(text, `\n`...)
			case '\r':
				text = append(text, `\r`...)
			case '\t':
				text = append(text, `\t`...)
			default:
				text = append(text, '\\', 'u', '0', '0', hexadecimal[letter>>4], hexadecimal[letter&15])
			}
			index++
			written = index
			continue
		}
		symbol, size := utf8.DecodeRuneInString(value[index:])
		switch {
		case symbol == utf8.RuneError && size == 1:
			text = append(text, value[written:index]...)
			text = append(text, string(utf8.RuneError)...)
			written = index + size
		case symbol == '\u2028' || symbol == '\u2029':
			text = append(text, value[written:index]...)
			text = append(text, `\u202`...)
			text = append(text, hexadecimal[symbol&15])
			written = index + size
		}
		index += size
	}
	text = append(text, value[written:]...)
	return append(text, '"')
}
