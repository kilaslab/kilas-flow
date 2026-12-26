package engine

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"hash/maphash"
	"maps"
	"math"
	"reflect"
	"slices"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A run's state names the same data many times: an item is in the output of the
// node that made it, in that node's runs, in what expressions read of the node,
// in the input of the nodes behind it, and again in the output of each node that
// passed it on. Written out each time, 40 MB of data made a checkpoint of 420.
//
// A large checkpoint is therefore written with every piece of data once, in a
// list at its front, and a reference wherever the state names it:
//
//	{"shared":[{"text":"…"},{"id":7}],"version":4,…,"input":{"main":[{"json":{"$shared":0}}]},…}
const (
	checkpointVersionShared = 4
	// sharedFrom is how much data a checkpoint holds before it is written that
	// way. A smaller one stays as servers before this version read it.
	sharedFrom = 256 << 10
	// sharedKey is the only field of a reference. The data of an item that has
	// a field of this name itself is always written into the list, so that
	// whatever has it elsewhere is a reference.
	sharedKey = "$shared"
	// sharedItemFrom is how much data an item holds before a reference to it is
	// smaller than the item.
	sharedItemFrom = 64
	// deepestData is how deep data may be nested, which is how deep JSON is read.
	deepestData  = 10_000
	sharedPrefix = `{"shared":[`
)

// errSharedData is a checkpoint whose list and references do not agree. The run
// fails with it: to go on without the data would be to go on with other data.
var errSharedData = errors.New("wait checkpoint refers to data it does not hold")

// dataSize is about how many bytes a value has as JSON, or some number past most
// once it is larger than that.
func dataSize(value any, most int) int {
	size := 0
	switch typed := value.(type) {
	case string:
		return len(typed) + 2
	case map[string]any:
		for key, entry := range typed {
			if size += len(key) + 4 + dataSize(entry, most-size); size > most {
				break
			}
		}
	case []any:
		for _, entry := range typed {
			if size += 1 + dataSize(entry, most-size); size > most {
				break
			}
		}
	case nil, bool, float64, int, int64:
		return 8
	default:
		// A node's own type, such as an embedding's list of numbers.
		return int(min(runmemory.TextOf(value), int64(max(most, 0))+1))
	}
	return size + 2
}

// eachData visits the data of every item the checkpoint holds, and puts what
// visit answers in its place. The maps and lists around the data are the
// checkpoint's own (see snapshotCheckpoint).
func (checkpoint *Checkpoint) eachData(visit func(map[string]any) (map[string]any, error)) error {
	return checkpoint.eachItem(visit, func(int64) {})
}

// eachItem is eachData that also says about how long the origin of each item is.
func (checkpoint *Checkpoint) eachItem(visit func(map[string]any) (map[string]any, error), origin func(int64)) error {
	items := func(items []workflow.Item) error {
		for index := range items {
			origin(runmemory.Origin(items[index].Paired))
			data, err := visit(items[index].JSON)
			if err != nil {
				return err
			}
			items[index].JSON = data
		}
		return nil
	}
	input := func(input workflow.NodeInput) error {
		for _, stream := range input {
			if err := items(stream); err != nil {
				return err
			}
		}
		return nil
	}
	output := func(output workflow.NodeOutput) error {
		for _, stream := range output {
			if err := items(stream); err != nil {
				return err
			}
		}
		return nil
	}
	if err := input(checkpoint.Input); err != nil {
		return err
	}
	for _, completed := range checkpoint.Completed {
		if err := output(completed); err != nil {
			return err
		}
	}
	for _, runs := range checkpoint.Runs {
		for _, run := range runs {
			if err := output(run); err != nil {
				return err
			}
		}
	}
	for _, reached := range checkpoint.Output {
		if err := output(reached); err != nil {
			return err
		}
	}
	for _, pending := range checkpoint.Pending {
		if err := input(pending.Input); err != nil {
			return err
		}
	}
	if checkpoint.Partial != nil {
		if err := errors.Join(input(checkpoint.Partial.Input), output(checkpoint.Partial.Output)); err != nil {
			return err
		}
	}
	for name, fields := range checkpoint.NodeOutputs {
		data, err := visit(fields)
		if err != nil {
			return err
		}
		checkpoint.NodeOutputs[name] = data
	}
	for name, item := range checkpoint.NodeItems {
		if item.JSON != nil {
			data, err := visit(item.JSON)
			if err != nil {
				return err
			}
			item.JSON = data
		}
		for index := range item.Items {
			data, err := visit(item.Items[index])
			if err != nil {
				return err
			}
			item.Items[index] = data
		}
		if item.Paired != nil {
			data, err := visit(item.Paired)
			if err != nil {
				return err
			}
			item.Paired = data
		}
		checkpoint.NodeItems[name] = item
	}
	for _, fields := range checkpoint.NodeState {
		for _, value := range fields {
			switch typed := value.(type) {
			case []workflow.Item:
				if err := items(typed); err != nil {
					return err
				}
			case []any:
				// The same items after a checkpoint was read.
				for _, entry := range typed {
					item, _ := entry.(map[string]any)
					if held, is := item["json"].(map[string]any); is {
						data, err := visit(held)
						if err != nil {
							return err
						}
						item["json"] = data
						origin(runmemory.TextOf(item["pairedItem"]))
					}
				}
			}
		}
	}
	return nil
}

// large reports whether the checkpoint holds so much data that it is worth
// writing each piece once.
func (checkpoint *Checkpoint) large() bool {
	size := 0
	enough := errors.New("enough")
	return checkpoint.eachData(func(data map[string]any) (map[string]any, error) {
		if size += dataSize(data, sharedFrom-size); size > sharedFrom {
			return data, enough
		}
		return data, nil
	}) != nil
}

// text is about how long the checkpoint is as JSON, written with each piece of
// data once.
func (checkpoint *Checkpoint) text() int64 {
	size, seen := int64(0), map[uintptr]struct{}{}
	_ = checkpoint.eachItem(func(data map[string]any) (map[string]any, error) {
		address := reflect.ValueOf(data).Pointer()
		if _, known := seen[address]; !known {
			seen[address] = struct{}{}
			size += runmemory.TextOf(data)
		}
		size += sharedItemFrom
		return data, nil
	}, func(origin int64) { size += origin })
	return size
}

// sharedList writes the list and knows what is in it.
type sharedList struct {
	text    []byte
	entries []sharedEntry
	seed    maphash.Seed
	byMap   map[uintptr]int
	byText  map[uint64][]int
}

type sharedEntry struct {
	start, end int
	// data keeps the map from being freed while its address is known.
	data map[string]any
}

// place is where in the list a piece of data is, after adding it if it was new.
// The same map is known without writing it out again, and another map with the
// same content by its text.
func (list *sharedList) place(data map[string]any) (int, error) {
	address := reflect.ValueOf(data).Pointer()
	if known, found := list.byMap[address]; found {
		return known, nil
	}
	before := len(list.text)
	if len(list.entries) > 0 {
		list.text = append(list.text, ',')
	}
	start := len(list.text)
	var err error
	if list.text, err = appendData(list.text, data, 0); err != nil {
		return 0, err
	}
	text := list.text[start:]
	sum := maphash.Bytes(list.seed, text)
	for _, index := range list.byText[sum] {
		same := list.entries[index]
		if bytes.Equal(list.text[same.start:same.end], text) {
			list.text = list.text[:before]
			return index, nil
		}
	}
	index := len(list.entries)
	list.entries = append(list.entries, sharedEntry{start: start, end: len(list.text), data: data})
	list.byMap[address] = index
	list.byText[sum] = append(list.byText[sum], index)
	return index, nil
}

// appendData writes a piece of data as JSON straight into the list. json.Marshal
// writes it into a buffer first, which for a large text is another two or three
// times its size.
func appendData(text []byte, value any, depth int) ([]byte, error) {
	if depth > deepestData {
		return nil, fmt.Errorf("data is nested more than %d levels deep", deepestData)
	}
	switch typed := value.(type) {
	case string:
		// The error is for a text that is not UTF-8, which is written with
		// replacement characters, as json.Marshal does.
		quoted, _ := jsontext.AppendQuote(text, typed)
		return quoted, nil
	case map[string]any:
		if typed == nil {
			return append(text, "null"...), nil
		}
		text = append(text, '{')
		// In order, so that the same data is the same text.
		for index, key := range slices.Sorted(maps.Keys(typed)) {
			if index > 0 {
				text = append(text, ',')
			}
			text, _ = jsontext.AppendQuote(text, key)
			text = append(text, ':')
			var err error
			if text, err = appendData(text, typed[key], depth+1); err != nil {
				return nil, err
			}
		}
		return append(text, '}'), nil
	case []any:
		if typed == nil {
			return append(text, "null"...), nil
		}
		text = append(text, '[')
		for index, entry := range typed {
			if index > 0 {
				text = append(text, ',')
			}
			var err error
			if text, err = appendData(text, entry, depth+1); err != nil {
				return nil, err
			}
		}
		return append(text, ']'), nil
	default:
		encoded, err := json.Marshal(value)
		return append(text, encoded...), err
	}
}

// marshalShared writes a checkpoint with each piece of its data once.
func marshalShared(checkpoint Checkpoint) ([]byte, error) {
	list := &sharedList{seed: maphash.MakeSeed(), byMap: map[uintptr]int{}, byText: map[uint64][]int{}}
	// All at once: growing doubles it, and for a while holds both.
	size := checkpoint.text()
	list.text = append(make([]byte, 0, size+size/50), sharedPrefix...)
	// An item is in several of the checkpoint's lists, and is the same reference
	// in each: nobody changes them.
	var references []map[string]any
	err := checkpoint.eachData(func(data map[string]any) (map[string]any, error) {
		if _, named := data[sharedKey]; !named && dataSize(data, sharedItemFrom) <= sharedItemFrom {
			return data, nil
		}
		place, err := list.place(data)
		if err != nil {
			return nil, err
		}
		if place == len(references) {
			references = append(references, map[string]any{sharedKey: place})
		}
		return references[place], nil
	})
	if err != nil {
		return nil, err
	}
	if len(list.entries) == 0 {
		// All of it small items: nothing to gain, and nothing was replaced.
		return json.Marshal(checkpoint)
	}
	checkpoint.Version = checkpointVersionShared
	// The rest is an object: its fields go on behind the list. They are written
	// there at once, since for many small items they are longer than their data.
	list.text = append(list.text, ']')
	begins := len(list.text)
	if err := jsonv2.MarshalWrite(list, checkpoint, json.DefaultOptionsV1()); err != nil {
		return nil, err
	}
	list.text[begins] = ','
	return list.text, nil
}

// Write adds to the text, for an encoder.
func (list *sharedList) Write(text []byte) (int, error) {
	list.text = append(list.text, text...)
	return len(text), nil
}

// sharedData is the list of a checkpoint that was read. A piece of data is
// decoded when something refers to it, and once.
type sharedData struct {
	texts   [][]byte
	decoded []map[string]any
}

// readShared takes a checkpoint apart into its list and the rest. A checkpoint
// without a list is all rest.
func readShared(raw []byte) (*sharedData, []byte, error) {
	list, found := bytes.CutPrefix(raw, []byte(sharedPrefix))
	if !found {
		return nil, raw, nil
	}
	shared := &sharedData{}
	for {
		end := objectEnd(list)
		if end < 0 || end+1 >= len(list) {
			return nil, nil, errSharedData
		}
		shared.texts = append(shared.texts, list[:end])
		after := list[end]
		list = list[end+1:]
		if after == ',' {
			continue
		}
		if after != ']' || list[0] != ',' {
			return nil, nil, errSharedData
		}
		shared.decoded = make([]map[string]any, len(shared.texts))
		return shared, append([]byte{'{'}, list[1:]...), nil
	}
}

// objectEnd is where the JSON object that text starts with ends, or -1. What is
// between is read when it is decoded.
func objectEnd(text []byte) int {
	depth := 0
	for at := 0; at < len(text); at++ {
		switch text[at] {
		case '{', '[':
			depth++
		case '}', ']':
			if depth--; depth == 0 && text[0] == '{' {
				return at + 1
			}
		case '"':
			for escaped := true; escaped; {
				next := bytes.IndexByte(text[at+1:], '"')
				if next < 0 {
					return -1
				}
				at += next + 1
				escaped = false
				for before := at - 1; text[before] == '\\'; before-- {
					escaped = !escaped
				}
			}
		}
		if depth <= 0 {
			return -1
		}
	}
	return -1
}

// data is what stands in the place of a value the checkpoint holds: the piece of
// data it refers to, or the value itself.
//
// Whoever refers to the same piece gets the same map, which is how the run held
// it before it paused: what a node produced is only read from then on, and a
// node is handed a copy of its input (see shareItems).
func (shared *sharedData) data(value map[string]any) (map[string]any, error) {
	reference, is := value[sharedKey]
	if !is {
		return value, nil
	}
	number, whole := reference.(float64)
	if len(value) != 1 || !whole || number != math.Trunc(number) || number < 0 || number >= float64(len(shared.texts)) {
		return nil, errSharedData
	}
	index := int(number)
	if shared.decoded[index] == nil {
		var data map[string]any
		if err := decodeItems(shared.texts[index], &data); err != nil {
			return nil, err
		}
		if data == nil {
			return nil, errSharedData
		}
		shared.decoded[index] = data
	}
	return shared.decoded[index], nil
}

// withShared puts the data back in the place of the references to it.
func (checkpoint *Checkpoint) withShared(shared *sharedData) error {
	if (checkpoint.Version == checkpointVersionShared) != (shared != nil) {
		return errSharedData
	}
	if shared == nil {
		return nil
	}
	return checkpoint.eachData(shared.data)
}

// withOwnItems is node items whose lists are nobody else's, over the same data.
func withOwnItems(item expression.NodeItem) expression.NodeItem {
	if item.Items != nil {
		item.Items = append(make([]map[string]any, 0, len(item.Items)), item.Items...)
	}
	return item
}
