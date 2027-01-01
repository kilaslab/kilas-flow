package expression

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

// The functions n8n adds to a list and to an object, besides those in
// extensions.go. Two entries are the same here when they hold the same: n8n
// compares lists and objects by what is in them.

// sameKey is what two entries share when they are the same: the entry itself
// where Go can compare it, and its JSON for a list or an object, whose fields
// are in one order there.
func (e *evaluator) sameKey(entry any) (any, error) {
	type (
		notANumber struct{}
		instant    float64
		written    string
	)
	switch typed := entry.(type) {
	case nil, undefinedValue, bool:
		return typed, nil
	case string:
		// Counted first: to look it up is to read it.
		return typed, e.scan(len(typed), copyRate)
	case float64, int, int64:
		number, _ := numberValue(typed)
		if number != number {
			// NaN is the same as itself here, but not as a key.
			return notANumber{}, nil
		}
		return number, nil
	case dateValue, time.Time:
		millis, _ := toNumber(typed)
		return instant(millis), nil
	case []any, map[string]any:
		text, err := e.json(typed, "")
		if err != nil {
			return nil, err
		}
		return written(text), e.scan(len(text), copyRate)
	}
	// Nothing is the same as a function or a Date of JavaScript's.
	return new(byte), nil
}

// keysOf is the sameKey of every entry of a list.
func (e *evaluator) keysOf(list []any) (map[any]bool, error) {
	if err := e.hold(collectionSize + times(len(list), fieldSize)); err != nil {
		return nil, err
	}
	if err := e.charge(len(list)); err != nil {
		return nil, err
	}
	keys := make(map[any]bool, len(list))
	for _, entry := range list {
		key, err := e.sameKey(entry)
		if err != nil {
			return nil, err
		}
		keys[key] = true
	}
	return keys, nil
}

// distinct is the first of the entries with each key, where keep says so.
func (e *evaluator) distinct(list []any, key func(entry any) (any, error), keep func(key any) bool) ([]any, error) {
	// The entries, and as much again for what was seen.
	if err := e.hold(collectionSize + times(len(list), entrySize+fieldSize)); err != nil {
		return nil, err
	}
	seen := make(map[any]struct{}, len(list))
	kept := make([]any, 0, len(list))
	for _, entry := range list {
		of, err := key(entry)
		if err != nil {
			return nil, err
		}
		if _, found := seen[of]; !found && keep(of) {
			seen[of] = struct{}{}
			kept = append(kept, entry)
		}
	}
	return kept, nil
}

// whatever keeps every key.
func whatever(any) bool { return true }

// removeDuplicates keeps the first of the entries that are the same. With names
// it looks at those fields of an object alone.
func removeDuplicates(e *evaluator, receiver any, args []any) (any, error) {
	list, err := needList(receiver, "removeDuplicates")
	if err != nil {
		return nil, err
	}
	names, err := e.fieldNames(args, "removeDuplicates")
	if err != nil {
		return nil, err
	}
	key := e.sameKey
	if len(names) > 0 {
		if err := e.charge(times(len(list), len(names))); err != nil {
			return nil, err
		}
		key = func(entry any) (any, error) {
			object, isObject := entry.(map[string]any)
			if !isObject {
				return e.sameKey(entry)
			}
			read := make([]any, len(names))
			for index, name := range names {
				if value, found := member(object, name); found {
					// In a list of its own, so that a field that holds null is
					// another one than none.
					read[index] = []any{value}
				}
			}
			return e.sameKey(read)
		}
	}
	return e.distinct(list, key, whatever)
}

// fieldNames reads the arguments of a function that takes names of fields, one
// by one or several in a list.
func (e *evaluator) fieldNames(args []any, function string) ([]string, error) {
	var names []string
	for _, argument := range args {
		switch typed := argument.(type) {
		case string:
			names = append(names, typed)
		case []any:
			if err := e.charge(len(typed)); err != nil {
				return nil, err
			}
			for _, name := range typed {
				text, isText := name.(string)
				if !isText {
					return nil, fmt.Errorf("%s() needs the names of fields as texts", function)
				}
				names = append(names, text)
			}
		case undefinedValue:
		default:
			return nil, fmt.Errorf("%s() needs the names of fields as texts, not %s", function, describeValue(argument))
		}
	}
	length := 0
	for _, name := range names {
		length += len(name)
	}
	return names, e.scan(length, copyRate)
}

// scanKeys counts looking names up in each of the entries of a list.
func (e *evaluator) scanKeys(list []any, names []string) error {
	length := 0
	for _, name := range names {
		length += len(name)
	}
	return e.charge(times(len(list), len(names)+length/copyRate))
}

// numbersOf is the entries of a list as numbers. A text that says one is one, as
// for sum().
func (e *evaluator) numbersOf(receiver any, name string) ([]float64, error) {
	list, err := needList(receiver, name)
	if err != nil {
		return nil, err
	}
	if err := e.holdList(len(list)); err != nil {
		return nil, err
	}
	numbers := make([]float64, len(list))
	for index, entry := range list {
		number := math.NaN()
		switch typed := entry.(type) {
		case string:
			if strings.TrimSpace(typed) != "" {
				if number, err = e.number(typed); err != nil {
					return nil, err
				}
			}
		case float64, int, int64:
			number, _ = numberValue(typed)
		}
		if math.IsNaN(number) {
			return nil, fmt.Errorf("%s() needs a list of numbers, and entry %d is %s", name, index, describeValue(entry))
		}
		numbers[index] = number
	}
	return numbers, nil
}

func averageOf(numbers []float64) float64 {
	if len(numbers) == 0 {
		return 0
	}
	return sumOf(numbers) / float64(len(numbers))
}

func sumOf(numbers []float64) float64 {
	total := 0.0
	for _, number := range numbers {
		total += number
	}
	return total
}

func registerListTools() {
	for name, pick := range map[string]func([]float64) float64{
		"average": averageOf,
		"max":     largestOf,
		"min":     smallestOf,
	} {
		registerE(name, fixed(0), func(e *evaluator, receiver any, _ []any) (any, error) {
			numbers, err := e.numbersOf(receiver, name)
			if err != nil {
				return nil, err
			}
			return pick(numbers), nil
		})
	}
	registerE("append", arity{min: 1, max: -1}, func(e *evaluator, receiver any, args []any) (any, error) {
		list, err := needList(receiver, "append")
		if err != nil {
			return nil, err
		}
		if err := e.holdList(len(list) + len(args)); err != nil {
			return nil, err
		}
		return append(append(make([]any, 0, len(list)+len(args)), list...), args...), nil
	})
	// Two lists as sets: what comes out has no entry twice.
	for _, name := range []string{"union", "intersection", "difference"} {
		registerE(name, fixed(1), func(e *evaluator, receiver any, args []any) (any, error) {
			list, err := needList(receiver, name)
			if err != nil {
				return nil, err
			}
			other, isList := args[0].([]any)
			if !isList {
				return nil, fmt.Errorf("%s() needs another list, such as %s([1, 2]), not %s", name, name, describeValue(args[0]))
			}
			if name == "union" {
				if err := e.holdList(len(list) + len(other)); err != nil {
					return nil, err
				}
				if err := e.charge(len(other)); err != nil {
					return nil, err
				}
				both := append(append(make([]any, 0, len(list)+len(other)), list...), other...)
				return e.distinct(both, e.sameKey, whatever)
			}
			keys, err := e.keysOf(other)
			if err != nil {
				return nil, err
			}
			return e.distinct(list, e.sameKey, func(key any) bool { return keys[key] == (name == "intersection") })
		})
	}
	registerE("pluck", anyArguments, pluck)
	registerE("smartJoin", fixed(2), func(e *evaluator, receiver any, args []any) (any, error) {
		list, err := needList(receiver, "smartJoin")
		if err != nil {
			return nil, err
		}
		names, err := e.fieldNames(args, "smartJoin")
		if err != nil {
			return nil, err
		}
		if len(names) != 2 {
			return nil, fmt.Errorf("smartJoin() needs the field with the names and the field with the values")
		}
		if err := e.scanKeys(list, names); err != nil {
			return nil, err
		}
		if err := e.holdFields(len(list)); err != nil {
			return nil, err
		}
		joined := make(map[string]any, len(list))
		for _, entry := range list {
			object, _ := entry.(map[string]any)
			name, hasName := member(object, names[0])
			value, hasValue := member(object, names[1])
			if !hasName || !hasValue {
				continue
			}
			key, err := e.text(name)
			if err != nil {
				return nil, err
			}
			if err := e.scan(len(key), copyRate); err != nil {
				return nil, err
			}
			joined[key] = value
		}
		return joined, nil
	})
	registerE("renameKeys", arity{min: 2, max: -1}, renameKeys)
	registerE("merge", arity{min: 0, max: -1}, merge)
	methods["mergeIntoObject"] = method{name: "mergeIntoObject", bounds: methods["merge"].bounds, withEval: merge}
}

// pluck is one field of every object in a list, or a list of several of them.
func pluck(e *evaluator, receiver any, args []any) (any, error) {
	list, err := needList(receiver, "pluck")
	if err != nil {
		return nil, err
	}
	names, err := e.fieldNames(args, "pluck")
	if err != nil || len(names) == 0 {
		return list, err
	}
	if err := e.scanKeys(list, names); err != nil {
		return nil, err
	}
	if err := e.holdList(len(list)); err != nil {
		return nil, err
	}
	plucked := make([]any, 0, len(list))
	for _, entry := range list {
		object, _ := entry.(map[string]any)
		if len(names) == 1 {
			if value, found := member(object, names[0]); found {
				plucked = append(plucked, value)
			}
			continue
		}
		if err := e.holdList(len(names)); err != nil {
			return nil, err
		}
		values := make([]any, 0, len(names))
		for _, name := range names {
			if value, found := member(object, name); found {
				values = append(values, value)
			}
		}
		// An object with one of the fields gives its value, as n8n does.
		switch len(values) {
		case 0:
		case 1:
			plucked = append(plucked, values[0])
		default:
			plucked = append(plucked, values)
		}
	}
	return plucked, nil
}

// renameKeys takes a name and its new one, as many pairs as there are.
func renameKeys(e *evaluator, receiver any, args []any) (any, error) {
	list, err := needList(receiver, "renameKeys")
	if err != nil {
		return nil, err
	}
	names, err := e.fieldNames(args, "renameKeys")
	if err != nil {
		return nil, err
	}
	if len(names) == 0 || len(names)%2 != 0 {
		return nil, fmt.Errorf("renameKeys() needs pairs of names: renameKeys('old', 'new')")
	}
	if err := e.scanKeys(list, names); err != nil {
		return nil, err
	}
	if err := e.holdList(len(list)); err != nil {
		return nil, err
	}
	renamed := make([]any, len(list))
	for index, entry := range list {
		if _, isObject := entry.(map[string]any); !isObject {
			renamed[index] = entry
			continue
		}
		object := map[string]any{}
		if err := e.copyFields(object, entry); err != nil {
			return nil, err
		}
		for at := 0; at < len(names); at += 2 {
			if value, found := object[names[at]]; found {
				delete(object, names[at])
				object[names[at+1]] = value
			}
		}
		renamed[index] = object
	}
	return renamed, nil
}

// merge is an object with the fields of others, the last of which counts where
// several have a field. Of lists it is one object of what their entries hold,
// pair by pair as far as both go, and there the first one counts, as in n8n.
func merge(e *evaluator, receiver any, args []any) (any, error) {
	merged := map[string]any{}
	if _, isObject := receiver.(map[string]any); isObject {
		for _, from := range append([]any{receiver}, args...) {
			if _, isObject := from.(map[string]any); !isObject {
				return nil, fmt.Errorf("merge() of an object needs another object, not %s", describeValue(from))
			}
			if err := e.copyFields(merged, from); err != nil {
				return nil, err
			}
		}
		return merged, nil
	}
	list, err := needList(receiver, "merge")
	if err != nil {
		return nil, err
	}
	lists, pairs := [][]any{list}, len(list)
	if len(args) > 0 {
		other, isList := args[0].([]any)
		if !isList {
			return nil, fmt.Errorf("merge() of a list needs another list of objects, not %s", describeValue(args[0]))
		}
		lists, pairs = append(lists, other), min(len(list), len(other))
	}
	if err := e.charge(pairs * len(lists)); err != nil {
		return nil, err
	}
	// From the last to the first, so that what is written last is the first.
	for index := pairs - 1; index >= 0; index-- {
		for _, from := range slices.Backward(lists) {
			if _, isObject := from[index].(map[string]any); !isObject {
				return nil, fmt.Errorf("merge() needs lists of objects, and entry %d is %s", index, describeValue(from[index]))
			}
			if err := e.copyFields(merged, from[index]); err != nil {
				return nil, err
			}
		}
	}
	return merged, nil
}

func registerObjectTools() {
	registerE("compact", fixed(0), func(e *evaluator, receiver any, _ []any) (any, error) {
		switch receiver.(type) {
		case []any, map[string]any:
			return e.compacted(receiver, 0)
		}
		return nil, fmt.Errorf("compact() needs a list or an object")
	})
	for name, keeps := range map[string]bool{"keepFieldsContaining": true, "removeFieldsContaining": false} {
		registerE(name, fixed(1), func(e *evaluator, receiver any, args []any) (any, error) {
			object, isObject := receiver.(map[string]any)
			wanted, isText := args[0].(string)
			if !isObject || !isText || wanted == "" {
				return nil, fmt.Errorf("%s() needs an object, and a text to look for in its fields", name)
			}
			if err := e.holdFields(len(object)); err != nil {
				return nil, err
			}
			kept := map[string]any{}
			for field, value := range members(object) {
				text, isText := value.(string)
				if err := e.scan(len(field)+len(text), copyRate); err != nil {
					return nil, err
				}
				if err := e.scanSearch(len(text), wanted); err != nil {
					return nil, err
				}
				if (isText && strings.Contains(text, wanted)) == keeps {
					kept[field] = value
				}
			}
			return kept, nil
		})
	}
}

// compacted is a list or an object without what is empty in it, at any depth: a
// field or an entry that is null, an empty text, or a list or an object with
// nothing left in it.
func (e *evaluator) compacted(value any, depth int) (any, error) {
	if depth > maxValueDepth {
		return nil, errValueDepth
	}
	empty := func(entry any) (any, bool, error) {
		switch entry.(type) {
		case []any, map[string]any:
			smaller, err := e.compacted(entry, depth+1)
			return smaller, isEmptyValue(smaller), err
		}
		return entry, isEmptyValue(entry), nil
	}
	if list, isList := value.([]any); isList {
		if err := e.charge(len(list) / entryRate); err != nil {
			return nil, err
		}
		if err := e.holdList(len(list)); err != nil {
			return nil, err
		}
		kept := make([]any, 0, len(list))
		for _, entry := range list {
			smaller, isEmpty, err := empty(entry)
			if err != nil {
				return nil, err
			}
			// What is left empty keeps its place, as in n8n.
			if !isEmpty || !isEmptyValue(entry) {
				kept = append(kept, smaller)
			}
		}
		return kept, nil
	}
	fields := map[string]any{}
	if err := e.copyFields(fields, value); err != nil {
		return nil, err
	}
	for name, entry := range fields {
		smaller, isEmpty, err := empty(entry)
		if err != nil {
			return nil, err
		}
		if fields[name] = smaller; isEmpty {
			delete(fields, name)
		}
	}
	return fields, nil
}

// queryOf is an object as the query of an address, written as a form is:
// `name=Ada+Lovelace&city=London`.
func (e *evaluator) queryOf(object map[string]any) (any, error) {
	keys, at, err := e.fieldsOf(object, "urlEncode")
	if err != nil {
		return nil, err
	}
	var pieces []string
	for index, key := range keys {
		value := at(index)
		if IsUndefined(value) {
			continue
		}
		text, err := e.argument(value)
		if err != nil {
			return nil, err
		}
		if err := e.scan(len(key), convertRate); err != nil {
			return nil, err
		}
		for position, piece := range []string{key, text} {
			if piece, err = e.encodeComponent(piece, "*-._ "); err != nil {
				return nil, err
			}
			pieces = append(pieces, strings.ReplaceAll(piece, " ", "+"), "=&"[position:position+1])
		}
	}
	if len(pieces) == 0 {
		return "", nil
	}
	return e.joined(pieces[:len(pieces)-1])
}
