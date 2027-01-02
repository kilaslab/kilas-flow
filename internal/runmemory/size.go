package runmemory

import (
	"math"
	"math/bits"
	"reflect"
	"time"
	"unsafe"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// What Go takes for a value beside its text.
const (
	// itemBytes is what the engine keeps of an item besides its data: the item
	// in the list of the step that made it and in those of the steps it went
	// to, and where it came from in each.
	itemBytes = 360
	// copiedItem is what a copy of an item has besides its data: its place in
	// the list, and where it comes from.
	copiedItem = 120
	// mapBytes is a map with room for eight fields, and slotBytes the place of a
	// field in a larger one.
	mapBytes  = 336
	slotBytes = 36
	// fileMap and fileSlot are the same for the files of an item.
	fileMap      = 720
	fileSlot     = 82
	emptyMap     = 48
	elementBytes = 16
	numberBytes  = 8
	// itemText is what an item has beside its data and its origin, and itemRoom
	// what is set aside for both.
	itemText = 12
	itemRoom = 128
	// originText is what one level of an origin has besides its names and what it
	// was made from, and hopText one of those.
	originText = 80
	hopText    = 60
	// fileText is what one file has besides its name, its type and where it is.
	fileText = 52
	// fractionText is a number with a fraction as text, such as those of an
	// embedding.
	fractionText = 18
	// longText is a text whose place in memory is worth knowing. Steps hand
	// texts on as they are, so the same one in ten steps is there once.
	longText = 4 << 10
	// deepest is how far down a value is counted. Nothing that is written as
	// JSON may be nested deeper, and a value that holds itself has no end.
	deepest = 10_000
)

// levels is how far down a count is. Once it has been too far it counts nothing
// more, because a value that holds itself twice would take for ever.
type levels struct {
	depth   int
	endless bool
	// text is set where the text is counted and not the memory.
	text bool
}

func (levels *levels) down() bool {
	levels.depth++
	levels.endless = levels.endless || levels.depth > deepest
	return !levels.endless
}

func (levels *levels) up() { levels.depth-- }

// Data is what a run holds so far, for telling what is new.
type Data struct {
	// texts are the places of the long texts and of the items' file maps.
	texts map[*byte]struct{}
	// last is what the last Add added to them.
	last []*byte
	levels
}

// Forget takes back the last Add: the run does not keep what it was given.
func (data *Data) Forget() {
	for _, start := range data.last {
		delete(data.texts, start)
	}
	data.last = nil
}

// Add is the memory that an output takes beside what the run held before, and how
// much they would take if they shared nothing.
func (data *Data) Add(output workflow.NodeOutput) (fresh, whole int64) {
	data.last, data.levels = data.last[:0], levels{}
	for _, items := range output {
		var before *byte
		for _, item := range items {
			some, all := data.value(item.JSON)
			fresh, whole = fresh+some+itemBytes, whole+all+itemBytes
			if len(item.Binary) == 0 {
				continue
			}
			size, place := FilesOf(len(item.Binary)), (*byte)(reflect.ValueOf(item.Binary).UnsafePointer())
			whole += size
			if place != before && data.first(place) {
				fresh += size
			}
			before = place
		}
	}
	return fresh, whole
}

// first notes the place of a text or a map, and reports whether it is new.
func (data *Data) first(place *byte) bool {
	if _, known := data.texts[place]; known {
		return false
	}
	if data.texts == nil {
		data.texts = map[*byte]struct{}{}
	}
	data.texts[place] = struct{}{}
	data.last = append(data.last, place)
	return true
}

func (data *Data) value(value any) (fresh, whole int64) {
	defer data.up()
	if !data.down() {
		return 0, 0
	}
	switch typed := value.(type) {
	case string:
		size := int64(len(typed))
		if len(typed) < longText {
			return size, size
		}
		if !data.first(unsafe.StringData(typed)) {
			return 0, size
		}
		return size, size
	case map[string]any:
		fresh = MapOf(len(typed))
		whole = fresh
		for _, entry := range typed {
			some, all := data.value(entry)
			fresh, whole = fresh+some, whole+all
		}
		return fresh, whole
	case []any:
		fresh = int64(len(typed)+1) * elementBytes
		whole = fresh
		for _, entry := range typed {
			some, all := data.value(entry)
			fresh, whole = fresh+some, whole+all
		}
		return fresh, whole
	case nil, bool:
		return 0, 0
	case float64, int, int64:
		return numberBytes, numberBytes
	default:
		size := otherSize(reflect.ValueOf(value), &data.levels)
		return size, size
	}
}

// otherSize is about the memory, and the text, of a value of another type than
// JSON is read into, such as a list of names a node made.
func otherSize(value reflect.Value, levels *levels) int64 {
	defer levels.up()
	if !levels.down() {
		return 0
	}
	if value.IsValid() && value.Type() == timeType {
		// Not its zone, which all times share.
		if levels.text {
			return timeText
		}
		return timeBytes
	}
	switch value.Kind() {
	case reflect.String:
		return int64(value.Len())
	case reflect.Slice, reflect.Array:
		switch value.Type().Elem().Kind() {
		case reflect.Bool, reflect.Int8, reflect.Uint8:
			return int64(value.Len())
		case reflect.Float32, reflect.Float64:
			if levels.text {
				return int64(value.Len()) * fractionText
			}
			return int64(value.Len()) * numberBytes
		case reflect.Int, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			return int64(value.Len()) * numberBytes
		}
		size := int64(value.Len()+1) * elementBytes
		for index := range value.Len() {
			size += otherSize(value.Index(index), levels)
		}
		return size
	case reflect.Map:
		size := MapOf(value.Len())
		for entries := value.MapRange(); entries.Next(); {
			size += 2*elementBytes + otherSize(entries.Key(), levels) + otherSize(entries.Value(), levels)
		}
		return size
	case reflect.Struct:
		size := int64(0)
		for index := range value.NumField() {
			size += otherSize(value.Field(index), levels)
		}
		return size
	case reflect.Interface, reflect.Pointer:
		return numberBytes + otherSize(value.Elem(), levels)
	case reflect.Invalid:
		return 0
	default:
		return numberBytes
	}
}

var timeType = reflect.TypeFor[time.Time]()

// timeBytes is a time, and timeText its text.
const (
	timeBytes = 24
	timeText  = 32
)

// Size is the memory a value takes.
func Size(value any) int64 {
	size, _ := new(Data).value(value)
	return size
}

// MapOf is the memory a map with this many fields takes besides what is in them.
// It has places for 8, 16, 32 and so on, of which it fills seven in eight.
func MapOf(fields int) int64 {
	if fields <= 8 {
		return mapBytes
	}
	return int64(slotBytes<<bits.Len(uint((fields*8+6)/7-1))) + 88
}

// FilesOf is the memory of the map of an item with this many files, which copies of
// the item and the rows of one file share.
func FilesOf(files int) int64 {
	if files <= 8 {
		return fileMap
	}
	return int64(fileSlot<<bits.Len(uint((files*8+6)/7-1))) + 88
}

// ItemOf is the memory a new item with this many fields takes besides what is in
// them, for a step that puts items together out of those it has.
func ItemOf(fields int) int64 {
	return itemBytes + MapOf(fields)
}

// Unpacked is about what a JSON text takes once it is read into maps and lists,
// beside the text itself. Many small objects take thirty times their text. It
// reads the text once and does not check it.
func Unpacked[text ~string | ~[]byte](source text) int64 {
	size := int64(0)
	// fields has the commas seen in each open object, and -1 for a list.
	var fields []int32
	for at := 0; at < len(source); at++ {
		switch source[at] {
		case '"':
			for at++; at < len(source) && source[at] != '"'; at++ {
				if source[at] == '\\' {
					at++
				}
			}
		case '{':
			if at+1 < len(source) && source[at+1] == '}' {
				size += emptyMap
			} else {
				size += mapBytes
			}
			fields = append(fields, 0)
		case '[':
			size += 2 * elementBytes
			fields = append(fields, -1)
		case '}', ']':
			if len(fields) > 0 {
				fields = fields[:len(fields)-1]
			}
		case ',':
			if len(fields) == 0 {
				continue
			}
			open := &fields[len(fields)-1]
			if *open < 0 {
				// The list, which grows by doubling, and a number in it.
				size += elementBytes + numberBytes
				continue
			}
			if *open++; *open >= 8 {
				size += MapOf(int(*open)+1) - MapOf(int(*open))
			}
		}
	}
	return size
}

// Copied is what a copy of items takes, which has its own maps and lists and the
// same texts.
func Copied(items []workflow.Item) int64 {
	size := int64(len(items)) * copiedItem
	for _, item := range items {
		size += (&levels{}).copied(item.JSON)
	}
	return size
}

func (levels *levels) copied(value any) int64 {
	defer levels.up()
	if !levels.down() {
		return 0
	}
	size := int64(0)
	switch typed := value.(type) {
	case map[string]any:
		size = MapOf(len(typed))
		for _, entry := range typed {
			size += levels.copied(entry)
		}
	case []any:
		size = int64(len(typed)+1) * elementBytes
		for _, entry := range typed {
			size += levels.copied(entry)
		}
	}
	return size
}

// Text is about how long items are as JSON.
func Text(items []workflow.Item) int64 {
	size := int64(0)
	for _, item := range items {
		size += TextOf(item.JSON) + itemText + Origin(item.Paired)
	}
	return size + filesText(items)
}

// filesText is about how long what the items say about their files is as JSON.
func filesText(items []workflow.Item) int64 {
	size, each, before := int64(0), int64(0), uintptr(0)
	for _, item := range items {
		if len(item.Binary) == 0 {
			continue
		}
		if place := reflect.ValueOf(item.Binary).Pointer(); place != before {
			before, each = place, itemText
			for property, file := range item.Binary {
				each += fileText + textLength(property) + textLength(file.ID) + textLength(file.FileName) + textLength(file.MediaType)
			}
		}
		size += each
	}
	return size
}

// Room is what is set aside to save the items later, before what else a run asks
// for. Where they come from is seldom longer than this has it, except in lists of
// small items. One save may take more than was set aside when it comes to it, if no
// other is under way. Setting all of it aside would refuse runs that go through.
func Room(items []workflow.Item) int64 {
	size := int64(0)
	for _, item := range items {
		size += TextOf(item.JSON) + itemRoom
	}
	return size
}

// Same reports whether two lists have the same data, item by item, without looking into
// it: a copy of an item's data is not the same.
func Same(data []map[string]any, items []workflow.Item) bool {
	if len(data) != len(items) {
		return false
	}
	for index := range data {
		if address(data[index]) != address(items[index].JSON) {
			return false
		}
	}
	return true
}

func address(object map[string]any) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&object))
}

// Origins is what Text has the items take that Room does not.
func Origins(items []workflow.Item) int64 {
	size := int64(0)
	for _, item := range items {
		size += itemText + Origin(item.Paired) - itemRoom
	}
	return size + filesText(items)
}

// Origin is about how long what an item has to say about where it comes from is
// as JSON. For a small item that is more than its data.
func Origin(paired *workflow.PairedItem) int64 {
	size := int64(0)
	for ; paired != nil; paired = paired.Parent {
		size += originText + int64(len(paired.SourceNodeID)+len(paired.SourcePort))
		for _, from := range paired.From {
			size += hopText + int64(len(from.NodeID)+len(from.Port))
		}
		for _, between := range paired.Passed() {
			size += int64(len(between)) + hopText
		}
	}
	return size
}

// TextOf is about how long a value is as JSON.
func TextOf(value any) int64 { return (&levels{text: true}).textOf(value) }

func (levels *levels) textOf(value any) int64 {
	defer levels.up()
	if !levels.down() {
		return 0
	}
	switch typed := value.(type) {
	case string:
		return textLength(typed)
	case map[string]any:
		size := int64(2)
		for key, entry := range typed {
			size += int64(len(key)) + 4 + levels.textOf(entry)
		}
		return size
	case []any:
		size := int64(2)
		for _, entry := range typed {
			size += 1 + levels.textOf(entry)
		}
		return size
	case float64:
		if typed != math.Trunc(typed) {
			return fractionText
		}
		return numberBytes
	case nil, bool, int, int64:
		return numberBytes
	default:
		return otherSize(reflect.ValueOf(value), levels)
	}
}

// textLength counts what JSON writes for a text: a control character takes six
// bytes, and so does a <, > or &.
func textLength(text string) int64 {
	size := int64(len(text)) + 2
	for index := 0; index < len(text); index++ {
		switch char := text[index]; {
		case char == '"' || char == '\\' || char == '\n' || char == '\r' || char == '\t':
			size++
		case char < ' ' || char == '<' || char == '>' || char == '&':
			size += 5
		}
	}
	return size
}

// InScript is about what a script takes that is handed a value: the text here,
// that text again in the script's process, and the values it is read into there.
func InScript(value map[string]any) int64 {
	return (1+scriptTexts)*TextOf(value) + (&levels{}).inScript(value)
}

// FilesInScript is about what the description of so many files of an item takes in a
// script: a name, type, extension, size and ID each.
func FilesInScript(files int) int64 {
	return scriptField + int64(files)*(2*scriptObject+6*scriptField)
}

// These are measured. A long text is there up to six times, garbage included. A
// small field takes several times what it takes here.
const (
	scriptTexts  = 4
	scriptObject = 700
	scriptField  = 450
	scriptEntry  = 100
)

func (levels *levels) inScript(value any) int64 {
	defer levels.up()
	if !levels.down() {
		return 0
	}
	size := int64(0)
	switch typed := value.(type) {
	case map[string]any:
		size = scriptObject + int64(len(typed))*scriptField
		for _, entry := range typed {
			size += levels.inScript(entry)
		}
	case []any:
		size = scriptObject + int64(len(typed))*scriptEntry
		for _, entry := range typed {
			size += levels.inScript(entry)
		}
	}
	return size
}
