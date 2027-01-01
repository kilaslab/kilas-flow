package expression

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/datetime"
)

// arity is how many arguments a callable accepts. max of -1 means any number,
// which is what JavaScript's own variadic methods allow.
type arity struct{ min, max int }

// checkLeast refuses a call with too few arguments. The parser counts them as they
// are written, and `f(...list)` hands over as many as the list has. More than a
// function reads do no harm.
func (bounds arity) checkLeast(name string, count int) error {
	if count < bounds.min {
		return fmt.Errorf("%s() takes at least %d argument(s), got %d", name, bounds.min, count)
	}
	return nil
}

func (bounds arity) check(name string, count int) error {
	if err := bounds.checkLeast(name, count); err != nil {
		return err
	}
	switch {
	case bounds.max >= 0 && count > bounds.max:
		return fmt.Errorf("%s() takes at most %d argument(s), got %d", name, bounds.max, count)
	default:
		return nil
	}
}

// method is one entry in the callable surface.
//
// Every name here is a name JavaScript already has (or an n8n extension such as
// toJsonString), and every one of them behaves the way the JavaScript one does.
// Where KilasFlow used to invent a different meaning under the same name — a
// replace that replaced everything, a join that required a separator, a length
// that was a call — the workflow kept running and produced the wrong answer,
// which is worse than refusing.
type method struct {
	name   string
	bounds arity
	// plain is the common shape: a transformation of the receiver and its
	// arguments. withEval is for the methods that run a caller-supplied
	// function, which needs the evaluator to call it.
	plain    func(any, []any) (any, error)
	withEval func(*evaluator, any, []any) (any, error)
}

func (entry method) apply(e *evaluator, receiver any, args []any) (any, error) {
	if entry.withEval != nil {
		return entry.withEval(e, receiver, args)
	}
	return entry.plain(receiver, args)
}

var methods = map[string]method{}

// register adds one method. Duplicates are a programming error, so they panic
// at init rather than shadowing silently.
func register(name string, bounds arity, call func(any, []any) (any, error)) {
	if _, exists := methods[name]; exists {
		panic("expression: duplicate method " + name)
	}
	methods[name] = method{name: name, bounds: bounds, plain: call}
}

// registerE adds a method that needs the evaluator, which is how the list
// methods run an arrow function the workflow supplied.
func registerE(name string, bounds arity, call func(*evaluator, any, []any) (any, error)) {
	if _, exists := methods[name]; exists {
		panic("expression: duplicate method " + name)
	}
	methods[name] = method{name: name, bounds: bounds, withEval: call}
}

func fixed(count int) arity { return arity{min: count, max: count} }

var (
	spaces       = arity{min: 0, max: 2}
	oneOrTwo     = arity{min: 1, max: 2}
	noneOrOne    = arity{min: 0, max: 1}
	listMethod   = arity{min: 1, max: 1}
	anyArguments = arity{min: 0, max: -1}
	// nodeReadArity is what all, first and last accept at parse time: the
	// receiver decides how many they really take, and only a parse-time check
	// runs before the receiver is known. A node view takes (branch, run); a
	// plain list takes none, refused at evaluation in the same words.
	nodeReadArity = arity{min: 0, max: 2}
	emailPattern  = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	domainPattern = regexp.MustCompile(`(?:https?://)?([A-Za-z0-9\-]+(?:\.[A-Za-z0-9\-]+)+)`)
	urlPattern    = regexp.MustCompile(`(?:https?://|www\.)[^\s"'<>]+`)
	numberPattern = regexp.MustCompile(`-?\d+(?:\.\d+)?`)
)

func init() {
	registerStrings()
	registerLists()
	registerDates()
	registerCommon()
	registerPatterns()
	registerJSDates()
	registerExtensions()
}

func registerStrings() {
	registerE("toUpperCase", fixed(0), changeCase("toUpperCase", strings.ToUpper))
	registerE("toLowerCase", fixed(0), changeCase("toLowerCase", strings.ToLower))
	registerE("trim", fixed(0), trimText("trim", strings.TrimSpace))
	registerE("trimStart", fixed(0), trimText("trimStart", func(text string) string {
		return strings.TrimLeft(text, " \t\n\r\v\f")
	}))
	registerE("trimEnd", fixed(0), trimText("trimEnd", func(text string) string {
		return strings.TrimRight(text, " \t\n\r\v\f")
	}))
	registerE("split", spaces, stringMethod("split", func(e *evaluator, text string, args []any) (any, error) {
		limit := math.MaxInt
		if len(args) > 1 {
			if count, ok := indexOf(args[1]); ok && count >= 0 {
				limit = count
			}
		}
		separator := ""
		if len(args) > 0 && !isNullish(args[0]) {
			if of, isPattern := args[0].(*pattern); isPattern {
				return e.splitPattern(of, text, limit)
			}
			var err error
			if separator, err = e.argument(args[0]); err != nil {
				return nil, err
			}
		}
		if separator == "" {
			return e.characters(text, limit)
		}
		return e.splitText(text, separator, limit)
	}))
	// replace replaces the FIRST occurrence, which is what JavaScript does and
	// what the imported expressions assume; replaceAll replaces every one.
	registerE("replace", fixed(2), replaceText("replace", 1))
	registerE("replaceAll", fixed(2), replaceText("replaceAll", -1))
	registerE("startsWith", oneOrTwo, stringMethod("startsWith", func(e *evaluator, text string, args []any) (any, error) {
		start, err := e.argument(args[0])
		return strings.HasPrefix(text, start), err
	}))
	registerE("endsWith", oneOrTwo, stringMethod("endsWith", func(e *evaluator, text string, args []any) (any, error) {
		end, err := e.argument(args[0])
		return strings.HasSuffix(text, end), err
	}))
	registerE("indexOf", oneOrTwo, func(e *evaluator, receiver any, args []any) (any, error) {
		switch typed := storedText(receiver).(type) {
		case string:
			position, err := e.search(typed, args[0], strings.Index)
			return float64(position), err
		case []any:
			position, err := e.indexInList(typed, args[0])
			return float64(position), err
		default:
			return nil, fmt.Errorf("indexOf() needs a string or a list")
		}
	})
	registerE("lastIndexOf", oneOrTwo, func(e *evaluator, receiver any, args []any) (any, error) {
		switch typed := storedText(receiver).(type) {
		case string:
			position, err := e.search(typed, args[0], strings.LastIndex)
			return float64(position), err
		case []any:
			position, err := e.lastIndexInList(typed, args[0])
			return float64(position), err
		default:
			return nil, fmt.Errorf("lastIndexOf() needs a string or a list")
		}
	})
	registerE("slice", spaces, func(e *evaluator, receiver any, args []any) (any, error) {
		switch typed := storedText(receiver).(type) {
		case string:
			_, length, err := e.walk(typed, math.MaxInt)
			if err != nil {
				return nil, err
			}
			start, end := sliceBounds(args, length)
			return e.between(typed, start, end)
		case []any:
			start, end := sliceBounds(args, len(typed))
			if err := e.charge((end - start) / entryRate); err != nil {
				return nil, err
			}
			if err := e.holdList(end - start); err != nil {
				return nil, err
			}
			return append([]any{}, typed[start:end]...), nil
		default:
			return nil, fmt.Errorf("slice() needs a string or a list")
		}
	})
	registerE("substring", spaces, stringMethod("substring", func(e *evaluator, text string, args []any) (any, error) {
		_, length, err := e.walk(text, math.MaxInt)
		if err != nil {
			return nil, err
		}
		start := clampIndex(numberOr(args, 0, 0), length)
		end := clampIndex(numberOr(args, 1, length), length)
		return e.between(text, min(start, end), max(start, end))
	}))
	registerE("charAt", fixed(1), stringMethod("charAt", func(e *evaluator, text string, args []any) (any, error) {
		position, _ := indexOf(args[0])
		if position < 0 {
			return "", nil
		}
		char, _, err := e.charAt(text, position)
		return char, err
	}))
	registerE("at", fixed(1), func(e *evaluator, receiver any, args []any) (any, error) {
		position, ok := indexOf(args[0])
		if !ok {
			return Undefined, nil
		}
		switch typed := storedText(receiver).(type) {
		case string:
			if position < 0 {
				_, length, err := e.walk(typed, math.MaxInt)
				if err != nil {
					return nil, err
				}
				if position += length; position < 0 {
					return Undefined, nil
				}
			}
			char, found, err := e.charAt(typed, position)
			if err != nil || !found {
				return Undefined, err
			}
			return char, nil
		case []any:
			if position < 0 {
				position += len(typed)
			}
			if position < 0 || position >= len(typed) {
				return Undefined, nil
			}
			return typed[position], nil
		default:
			return Undefined, nil
		}
	})
	registerE("padStart", oneOrTwo, padMethod(true))
	registerE("padEnd", oneOrTwo, padMethod(false))
	registerE("repeat", fixed(1), stringMethod("repeat", func(e *evaluator, text string, args []any) (any, error) {
		count, _ := indexOf(args[0])
		if count <= 0 || text == "" {
			return "", nil
		}
		if count > maxBuiltString/len(text) {
			return nil, fmt.Errorf("repeat() would build a string longer than %d bytes", maxBuiltString)
		}
		if err := e.scan(count*len(text), copyRate); err != nil {
			return nil, err
		}
		if err := e.holdText(count * len(text)); err != nil {
			return nil, err
		}
		return strings.Repeat(text, count), nil
	}))
	registerE("includes", oneOrTwo, func(e *evaluator, receiver any, args []any) (any, error) {
		switch typed := storedText(receiver).(type) {
		case string:
			position, err := e.search(typed, args[0], strings.Index)
			return position >= 0, err
		case []any:
			// SameValueZero, like JavaScript: `[3,1,2,2].includes(2)` is true and
			// `includes('2')` is false. Comparing every entry as text made both
			// answers the opposite of n8n's.
			position, err := e.indexInList(typed, args[0])
			return position >= 0, err
		default:
			return nil, fmt.Errorf("includes() needs a string or a list")
		}
	})
	registerE("match", fixed(1), stringMethod("match", func(e *evaluator, text string, args []any) (any, error) {
		if of, isPattern := args[0].(*pattern); isPattern {
			return e.matchPattern(of, text)
		}
		pattern, err := e.argument(args[0])
		if err != nil {
			return nil, err
		}
		compiled, err := e.compile(pattern)
		if err != nil {
			return nil, err
		}
		found, err := e.find(compiled, text)
		if err != nil || found == nil {
			return nil, err
		}
		if err := e.holdList(len(found)); err != nil {
			return nil, err
		}
		values := make([]any, len(found))
		for index, entry := range found {
			if values[index], err = e.part(entry, text); err != nil {
				return nil, err
			}
		}
		return values, nil
	}))
}

// changeCase is toUpperCase or toLowerCase. A few letters are longer in the
// other case.
func changeCase(name string, change func(string) string) func(*evaluator, any, []any) (any, error) {
	return stringMethod(name, func(e *evaluator, text string, _ []any) (any, error) {
		if err := e.scan(len(text), convertRate); err != nil {
			return nil, err
		}
		if err := e.holdText(len(text)); err != nil {
			return nil, err
		}
		changed := change(text)
		return changed, e.hold(len(changed) - len(text))
	})
}

func trimText(name string, trim func(string) string) func(*evaluator, any, []any) (any, error) {
	return stringMethod(name, func(e *evaluator, text string, _ []any) (any, error) {
		trimmed := trim(text)
		if err := e.scan(len(text)-len(trimmed), convertRate); err != nil {
			return nil, err
		}
		return e.part(trimmed, text)
	})
}

// characters is a text as a list of its characters, limit at most.
func (e *evaluator) characters(text string, limit int) ([]any, error) {
	_, count, err := e.walk(text, limit)
	if err != nil {
		return nil, err
	}
	if err := e.charge(count / entryRate); err != nil {
		return nil, err
	}
	if err := e.holdList(count); err != nil {
		return nil, err
	}
	values := make([]any, count)
	rest := text
	for index := range values {
		_, size := utf8.DecodeRuneInString(rest)
		if values[index], err = e.part(rest[:size], text); err != nil {
			return nil, err
		}
		rest = rest[size:]
	}
	return values, nil
}

// splitText is a text cut at every separator, limit parts at most.
func (e *evaluator) splitText(text, separator string, limit int) ([]any, error) {
	if err := e.scanSearch(len(text), separator); err != nil {
		return nil, err
	}
	count := min(strings.Count(text, separator)+1, limit)
	if err := e.charge(count / entryRate); err != nil {
		return nil, err
	}
	if err := e.holdList(count); err != nil {
		return nil, err
	}
	values := make([]any, count)
	rest, more := text, true
	for index := range values {
		piece := rest
		if at := strings.Index(rest, separator); more && at >= 0 {
			piece, rest = rest[:at], rest[at+len(separator):]
		} else {
			more = false
		}
		part, err := e.part(piece, text)
		if err != nil {
			return nil, err
		}
		values[index] = part
	}
	return values, nil
}

// replaceText is replace or replaceAll: most is how many it replaces, or
// negative for all.
func replaceText(name string, most int) func(*evaluator, any, []any) (any, error) {
	return stringMethod(name, func(e *evaluator, text string, args []any) (any, error) {
		if of, isPattern := args[0].(*pattern); isPattern {
			return e.replacePattern(of, text, args[1], most < 0)
		}
		search, err := e.argument(args[0])
		if err != nil {
			return nil, err
		}
		if fn, isFunction := args[1].(closure); isFunction {
			return e.replaceBy(fn, text, search, most)
		}
		if err := isReplacement(args[1]); err != nil {
			return nil, err
		}
		if search == "" && most < 0 {
			return text, nil
		}
		e.lacks(args[1], nil)
		replacement, err := e.argument(args[1])
		if err != nil {
			return nil, err
		}
		if err := e.scanSearch(len(text), search); err != nil {
			return nil, err
		}
		count := 1
		if most < 0 {
			if count = strings.Count(text, search); count == 0 {
				return text, nil
			}
			if err := e.charge(count / 10); err != nil {
				return nil, err
			}
		}
		if err := e.holdText(len(text) + times(count, len(replacement))); err != nil {
			return nil, err
		}
		return strings.Replace(text, search, replacement, most), nil
	})
}

// replaceBy is replaceText with a function that answers for each text found.
func (e *evaluator) replaceBy(fn closure, text, search string, most int) (any, error) {
	if search == "" {
		return nil, fmt.Errorf("replace() needs a text to look for before a function")
	}
	if err := e.scanSearch(len(text), search); err != nil {
		return nil, err
	}
	var made strings.Builder
	begin, position := 0, 0
	for ; most != 0; most-- {
		found := strings.Index(text[begin:], search)
		if found < 0 {
			break
		}
		if err := e.scan(found, copyRate/2); err != nil {
			return nil, err
		}
		position += utf8.RuneCountInString(text[begin : begin+found])
		found += begin
		before := e.live
		answer, err := e.replaceWith(fn, []any{search, float64(position), text})
		if e.live = before; err != nil {
			return nil, err
		}
		if err := e.holdText(2 * (found - begin + len(answer))); err != nil {
			return nil, err
		}
		if err := e.scan(found-begin+len(answer), copyRate); err != nil {
			return nil, err
		}
		made.WriteString(text[begin:found])
		made.WriteString(answer)
		begin, position = found+len(search), position+utf8.RuneCountInString(search)
	}
	if begin == 0 {
		return text, nil
	}
	if err := e.holdText(2 * (len(text) - begin)); err != nil {
		return nil, err
	}
	made.WriteString(text[begin:])
	return made.String(), nil
}

// scanSearch counts looking for a text in another one of that length.
func (e *evaluator) scanSearch(length int, wanted string) error {
	if len(wanted) < 2 {
		// The text as a whole was counted at this rate already.
		return nil
	}
	return e.scan(length, searchRate)
}

// search is where a text is found, or -1.
func (e *evaluator) search(text string, wanted any, find func(text, wanted string) int) (int, error) {
	written, err := e.text(wanted)
	if err != nil {
		return 0, err
	}
	return find(text, written), e.scanSearch(len(text), written)
}

// maxBuiltString is the longest string, in bytes, that repeat, padStart and
// padEnd build from a count.
//
// The count is tenant data, and without a ceiling it is an allocation request
// the worker honours: `'ab'.repeat(4611686018427387904)` panicked inside
// strings.Repeat, `'x'.padStart(4611686018427387904)` panicked in makeslice,
// and a merely large count such as `'a'.repeat(1e11)` asks the runtime for
// 100 GB, which it cannot refuse with an error. JavaScript has a ceiling too —
// V8 throws a RangeError past about 2^29 characters — so a workflow written
// for n8n already treats a huge count as an error. 16 MiB is far beyond any
// padding or separator a parameter is built from.
const maxBuiltString = 16 << 20

func padMethod(start bool) func(*evaluator, any, []any) (any, error) {
	return stringMethod("pad", func(e *evaluator, text string, args []any) (any, error) {
		length, _ := indexOf(args[0])
		if length > maxBuiltString {
			return nil, fmt.Errorf("padStart() and padEnd() build at most %d characters", maxBuiltString)
		}
		padding := " "
		if len(args) > 1 && !isNullish(args[1]) {
			var err error
			if padding, err = e.argument(args[1]); err != nil {
				return nil, err
			}
		}
		_, present, err := e.walk(text, math.MaxInt)
		if err != nil {
			return nil, err
		}
		if padding == "" || present >= length {
			return text, nil
		}
		needed := length - present
		_, width, err := e.walk(padding, needed+1)
		if err != nil {
			return nil, err
		}
		repeats := needed/width + 1
		if err := e.scan(repeats*len(padding), copyRate); err != nil {
			return nil, err
		}
		// Once for the padding, and once for the text with it.
		if err := e.holdText(len(text) + 2*repeats*len(padding)); err != nil {
			return nil, err
		}
		pad, err := e.between(strings.Repeat(padding, repeats), 0, needed)
		if err != nil {
			return nil, err
		}
		if start {
			return pad + text, nil
		}
		return text + pad, nil
	})
}

func registerLists() {
	registerE("join", noneOrOne, func(e *evaluator, receiver any, args []any) (any, error) {
		list, ok := receiver.([]any)
		if !ok {
			return nil, fmt.Errorf("join() needs a list")
		}
		// JavaScript's default separator is a comma. n8n's `join()` — no
		// argument — is the same, and KilasFlow refused it as an arity error.
		separator := ","
		if len(args) > 0 && !isNullish(args[0]) {
			var err error
			if separator, err = e.argument(args[0]); err != nil {
				return nil, err
			}
		}
		return e.joinedList(list, separator)
	})
	registerE("map", listMethod, func(e *evaluator, receiver any, args []any) (any, error) {
		list, err := needList(receiver, "map")
		if err != nil {
			return nil, err
		}
		fn, err := needClosure(args[0], "map")
		if err != nil {
			return nil, err
		}
		if err := e.holdList(len(list)); err != nil {
			return nil, err
		}
		values := make([]any, len(list))
		for index, entry := range list {
			value, err := e.callClosure(fn, entryArgs(fn, entry, index, receiver))
			if err != nil {
				return nil, err
			}
			values[index] = value
		}
		return values, nil
	})
	registerE("filter", listMethod, func(e *evaluator, receiver any, args []any) (any, error) {
		list, err := needList(receiver, "filter")
		if err != nil {
			return nil, err
		}
		fn, err := needClosure(args[0], "filter")
		if err != nil {
			return nil, err
		}
		before := e.live
		if err := e.holdList(len(list)); err != nil {
			return nil, err
		}
		values := make([]any, 0, len(list))
		for index, entry := range list {
			keep, err := e.ask(fn, entryArgs(fn, entry, index, receiver))
			if err != nil {
				return nil, err
			}
			if truthy(keep) {
				values = append(values, entry)
			}
		}
		if len(values) < len(list)/2 {
			// A few of many: without the room the others would have taken.
			values = append(make([]any, 0, len(values)), values...)
		}
		e.live = before + collectionSize + len(values)*entrySize
		return values, nil
	})
	registerE("find", listMethod, func(e *evaluator, receiver any, args []any) (any, error) {
		list, err := needList(receiver, "find")
		if err != nil {
			return nil, err
		}
		fn, err := needClosure(args[0], "find")
		if err != nil {
			return nil, err
		}
		for index, entry := range list {
			found, err := e.ask(fn, entryArgs(fn, entry, index, receiver))
			if err != nil {
				return nil, err
			}
			if truthy(found) {
				return entry, nil
			}
		}
		return Undefined, nil
	})
	registerE("findIndex", listMethod, func(e *evaluator, receiver any, args []any) (any, error) {
		list, err := needList(receiver, "findIndex")
		if err != nil {
			return nil, err
		}
		fn, err := needClosure(args[0], "findIndex")
		if err != nil {
			return nil, err
		}
		for index, entry := range list {
			found, err := e.ask(fn, entryArgs(fn, entry, index, receiver))
			if err != nil {
				return nil, err
			}
			if truthy(found) {
				return float64(index), nil
			}
		}
		return float64(-1), nil
	})
	registerE("some", listMethod, listPredicate(true))
	registerE("every", listMethod, listPredicate(false))
	registerE("reduce", oneOrTwo, func(e *evaluator, receiver any, args []any) (any, error) {
		list, err := needList(receiver, "reduce")
		if err != nil {
			return nil, err
		}
		fn, err := needClosure(args[0], "reduce")
		if err != nil {
			return nil, err
		}
		var accumulator any = Undefined
		start := 0
		if len(args) > 1 {
			accumulator = args[1]
		} else if len(list) > 0 {
			accumulator = list[0]
			start = 1
		}
		// Each accumulator replaces the one before, which is garbage unless it is
		// part of the new one. To know that takes a walk through it, so it is
		// looked at only when what the calls made has doubled.
		before, look := e.live, e.live+lookAfter
		for index := start; index < len(list); index++ {
			value, err := e.callClosure(fn, foldArgs(fn, accumulator, list[index], index, receiver))
			if err != nil {
				return nil, err
			}
			accumulator = value
			if e.live > look {
				if err := e.settle(before, accumulator); err != nil {
					return nil, err
				}
				look = e.live + max(e.live-before, lookAfter)
			}
		}
		return accumulator, nil
	})
	registerE("flat", noneOrOne, func(e *evaluator, receiver any, args []any) (any, error) {
		list, err := needList(receiver, "flat")
		if err != nil {
			return nil, err
		}
		depth := numberOr(args, 0, 1)
		for depth > 1 && holdsList(list) {
			flatter, err := e.flatten(list)
			if err != nil {
				return nil, err
			}
			list, _ = flatter.([]any)
			depth--
		}
		if depth < 1 {
			return list, nil
		}
		return e.flatten(list)
	})
	registerE("flatMap", listMethod, func(e *evaluator, receiver any, args []any) (any, error) {
		mapped, err := methods["map"].apply(e, receiver, args)
		if err != nil {
			return nil, err
		}
		list, _ := mapped.([]any)
		return e.flatten(list)
	})
	registerE("reverse", fixed(0), func(e *evaluator, receiver any, _ []any) (any, error) {
		list, err := needList(receiver, "reverse")
		if err != nil {
			return nil, err
		}
		if err := e.holdList(len(list)); err != nil {
			return nil, err
		}
		reversed := make([]any, len(list))
		for index, entry := range list {
			reversed[len(list)-1-index] = entry
		}
		return reversed, nil
	})
	registerE("concat", anyArguments, func(e *evaluator, receiver any, args []any) (any, error) {
		if text, ok := storedText(receiver).(string); ok {
			pieces := append(make([]string, 0, 1+len(args)), text)
			for _, argument := range args {
				e.lacks(argument, nil)
				piece, err := e.text(argument)
				if err != nil {
					return nil, err
				}
				pieces = append(pieces, piece)
			}
			return e.joined(pieces)
		}
		list, err := needList(receiver, "concat")
		if err != nil {
			return nil, err
		}
		count := len(list)
		for _, argument := range args {
			if nested, ok := argument.([]any); ok {
				count += len(nested)
			} else {
				count++
			}
		}
		// The receiver's own entries are counted for every method.
		if err := e.charge((count - len(list)) / entryRate); err != nil {
			return nil, err
		}
		if err := e.holdList(count); err != nil {
			return nil, err
		}
		joined := append(make([]any, 0, count), list...)
		for _, argument := range args {
			if nested, ok := argument.([]any); ok {
				joined = append(joined, nested...)
				continue
			}
			joined = append(joined, argument)
		}
		return joined, nil
	})
	registerE("sort", noneOrOne, func(e *evaluator, receiver any, args []any) (any, error) {
		list, err := needList(receiver, "sort")
		if err != nil {
			return nil, err
		}
		if len(args) == 0 || isNullish(args[0]) {
			// With no comparator the order is JavaScript's default: by the text
			// of each element, which is what an imported workflow expects.
			return e.sortByText(list)
		}
		if err := e.holdList(len(list)); err != nil {
			return nil, err
		}
		sorted := append([]any{}, list...)
		// A comparator is a caller-supplied function, so it runs through the
		// evaluator and the sign of its result decides the order. Accepting the
		// argument and then sorting by the default order returned a differently
		// ordered list that the next node consumed as data.
		compare, err := needClosure(args[0], "sort")
		if err != nil {
			return nil, err
		}
		var failure error
		sort.SliceStable(sorted, func(left, right int) bool {
			if failure != nil {
				return false
			}
			result, err := e.ask(compare, []any{sorted[left], sorted[right]})
			if err != nil {
				failure = err
				return false
			}
			// A comparator that answers with something that is not a number
			// orders the pair as equal, which is JavaScript's own reading of
			// NaN and keeps the sort stable.
			order, _ := toNumber(result)
			return order < 0
		})
		if failure != nil {
			return nil, failure
		}
		return sorted, nil
	})
	// all, first and last take (branchIndex, runIndex) on a node view —
	// `$('IF').all(1)`, `$('IF').first(0, -1)` — as n8n and the Code node take
	// them. On a plain list, `$json.tags.first()` and `$input.all()`, they
	// still take no arguments, which the method itself enforces with the same
	// words the parse-time check refused by.
	registerE("first", nodeReadArity, nodeReadMethod("first", func(list []any) any {
		if len(list) == 0 {
			return Undefined
		}
		return list[0]
	}))
	registerE("last", nodeReadArity, nodeReadMethod("last", func(list []any) any {
		if len(list) == 0 {
			return Undefined
		}
		return list[len(list)-1]
	}))
	registerE("all", nodeReadArity, nodeReadMethod("all", func(list []any) any {
		return list
	}))
	registerE("sum", fixed(0), func(e *evaluator, receiver any, _ []any) (any, error) {
		list, err := needList(receiver, "sum")
		if err != nil {
			return nil, err
		}
		total := 0.0
		for _, entry := range list {
			number, err := e.number(entry)
			if err != nil {
				return nil, err
			}
			total += number
		}
		return total, nil
	})
	// removeDuplicates and unique are n8n's names for the same idea.
	registerE("removeDuplicates", anyArguments, removeDuplicates)
	registerE("unique", anyArguments, removeDuplicates)
	register("count", fixed(0), func(receiver any, _ []any) (any, error) {
		list, err := needList(receiver, "count")
		if err != nil {
			return nil, err
		}
		return float64(len(list)), nil
	})
}

// lookAfter is how much the calls of a reduce make before the first look at what
// is left of it.
const lookAfter = 1 << 20

// foldArgs is what reduce hands its function, as entryArgs has it for the others.
func foldArgs(fn closure, accumulator, entry any, index int, list any) []any {
	if fn.builtin == nil && len(fn.params) <= 2 {
		return []any{accumulator, entry}
	}
	return []any{accumulator, entry, float64(index), list}
}

// sortByText is a list in the order of its entries' texts, which are made once
// and not for every comparison.
func (e *evaluator) sortByText(list []any) (any, error) {
	type row struct {
		text  string
		entry any
	}
	if err := e.hold(collectionSize + times(len(list), textHeader+2*entrySize)); err != nil {
		return nil, err
	}
	rows, length := make([]row, len(list)), 0
	for index, entry := range list {
		text, err := e.text(entry)
		if err != nil {
			return nil, err
		}
		rows[index] = row{text, entry}
		length += len(text)
	}
	// Every entry is compared about as often as its number has binary digits.
	rounds := bits.Len(uint(len(list)))
	if err := e.charge(rounds * (len(list)/entryRate + length/copyRate)); err != nil {
		return nil, err
	}
	slices.SortStableFunc(rows, func(left, right row) int { return strings.Compare(left.text, right.text) })
	sorted := make([]any, len(rows))
	for index, row := range rows {
		sorted[index] = row.entry
	}
	return sorted, nil
}

func listPredicate(want bool) func(*evaluator, any, []any) (any, error) {
	return func(e *evaluator, receiver any, args []any) (any, error) {
		list, err := needList(receiver, "some")
		if err != nil {
			return nil, err
		}
		fn, err := needClosure(args[0], "some")
		if err != nil {
			return nil, err
		}
		for index, entry := range list {
			value, err := e.ask(fn, entryArgs(fn, entry, index, receiver))
			if err != nil {
				return nil, err
			}
			if truthy(value) == want {
				return want, nil
			}
		}
		return !want, nil
	}
}

// nodeReadMethod is all, first or last: one read of a list, whichever list the
// receiver is. On a node view the arguments name an output and a run of that
// node, read as the Code node reads them (nodeRead.list); on a plain list —
// `$json.tags.first()`, `$input.all()` — there are no arguments to give, so
// the first one is refused exactly as the fixed zero-arity check refused it.
func nodeReadMethod(name string, pick func([]any) any) func(*evaluator, any, []any) (any, error) {
	return func(e *evaluator, receiver any, args []any) (any, error) {
		if read, ok := nodeReadOf(receiver); ok {
			list, err := read.list(fmt.Sprintf(`$("%s").%s()`, read.name, name), args)
			if err != nil {
				return nil, err
			}
			value := pick(read.lists.of(needed(name, list)))
			return value, e.holdView(value)
		}
		if len(args) > 0 {
			return nil, fixed(0).check(name, len(args))
		}
		if source, ok := receiver.(inputSource); ok {
			value := pick(source.lists.of(needed(name, source.items())))
			return value, e.holdView(value)
		}
		list, ok := listFrom(receiver)
		if !ok {
			return nil, fmt.Errorf("%s() needs a list or a node", name)
		}
		return pick(list), nil
	}
}

// needed is as much of a list as the read of that name looks at. Every item of a
// node may ask for the first one, and wrapping the whole list for each of them
// takes the square of its length.
func needed(name string, items itemList) itemList {
	switch {
	case len(items.data) < 2 || name == "all":
		return items
	case name == "first":
		return items.slice(0, 1)
	default:
		return items.slice(len(items.data)-1, 1)
	}
}

func registerDates() {
	for _, name := range []string{"format", "toFormat"} {
		registerE(name, spaces, func(e *evaluator, receiver any, args []any) (any, error) {
			if number, isNumber := numberValue(receiver); isNumber && name == "format" {
				// n8n has it for a number too, where it is toLocaleString.
				return e.localNumber(number, args)
			}
			if date, isJSDate := receiver.(*jsDate); isJSDate && date.valid() && name == "format" {
				// n8n has it for both, and toFormat only for its own dates.
				receiver = date.local()
			}
			date, err := needDate(receiver, name)
			if err != nil {
				return nil, err
			}
			if len(args) == 0 {
				return nil, fmt.Errorf("%s() of a date needs a pattern, such as %s('yyyy-MM-dd')", name, name)
			}
			pattern, err := e.argument(args[0])
			if err != nil {
				return nil, err
			}
			if date, err = date.inLocaleOf(args, 1); err != nil {
				return nil, err
			}
			if len(pattern) > maxWrittenPattern {
				return nil, fmt.Errorf("%s(): the pattern is longer than %d bytes", name, maxWrittenPattern)
			}
			if err := e.charge(len(pattern) / 2); err != nil {
				return nil, err
			}
			written := luxonFormat(date.at, pattern, date.in())
			return written, e.holdText(len(written))
		})
	}
	registerE("plus", oneOrTwo, dateShift(+1))
	registerE("minus", oneOrTwo, dateShift(-1))
	register("plusDays", fixed(1), dayShift(+1))
	register("minusDays", fixed(1), dayShift(-1))
	registerE("startOf", noneOrOne, dateBound("startOf", false))
	registerE("endOf", noneOrOne, dateBound("endOf", true))
	register("toISO", noneOrOne, func(receiver any, args []any) (any, error) {
		date, err := needDate(receiver, "toISO")
		if err != nil {
			return nil, err
		}
		layout := isoMilliLayout
		if len(args) > 0 {
			options, _ := args[0].(map[string]any)
			if truthy(options["suppressMilliseconds"]) && date.at.Nanosecond()/int(time.Millisecond) == 0 {
				layout = strings.Replace(layout, ".000", "", 1)
			}
			if offset, given := options["includeOffset"]; given && !truthy(offset) {
				layout = strings.TrimSuffix(layout, "-07:00")
			}
		}
		return date.at.Format(isoOffset(date.at, layout)), nil
	})
	register("toISODate", fixed(0), func(receiver any, _ []any) (any, error) {
		date, err := needDate(receiver, "toISODate")
		if err != nil {
			return nil, err
		}
		return date.at.Format("2006-01-02"), nil
	})
	register("toISOTime", fixed(0), func(receiver any, _ []any) (any, error) {
		date, err := needDate(receiver, "toISOTime")
		if err != nil {
			return nil, err
		}
		return date.at.Format(isoOffset(date.at, "15:04:05.000-07:00")), nil
	})
	// toISOString is JavaScript's Date method: UTC, milliseconds, `Z`.
	register("toISOString", fixed(0), func(receiver any, _ []any) (any, error) {
		if date, isJSDate := receiver.(*jsDate); isJSDate {
			return date.iso()
		}
		date, err := needDate(receiver, "toISOString")
		if err != nil {
			return nil, err
		}
		return date.at.UTC().Format("2006-01-02T15:04:05.000Z"), nil
	})
	register("toMillis", fixed(0), func(receiver any, _ []any) (any, error) {
		date, err := needDate(receiver, "toMillis")
		if err != nil {
			return nil, err
		}
		return float64(date.at.UnixMilli()), nil
	})
	register("toSeconds", fixed(0), func(receiver any, _ []any) (any, error) {
		date, err := needDate(receiver, "toSeconds")
		if err != nil {
			return nil, err
		}
		return float64(date.at.Unix()), nil
	})
	register("valueOf", fixed(0), func(receiver any, _ []any) (any, error) {
		if date, isJSDate := receiver.(*jsDate); isJSDate {
			return date.time, nil
		}
		date, err := needDate(receiver, "valueOf")
		if err != nil {
			return nil, err
		}
		return float64(date.at.UnixMilli()), nil
	})
	// toJSON, toUnixInteger and toObject are Luxon's own names for values the
	// methods above already produce.
	register("toJSON", fixed(0), func(receiver any, _ []any) (any, error) {
		if date, isJSDate := receiver.(*jsDate); isJSDate {
			return date.json(), nil
		}
		date, err := needDate(receiver, "toJSON")
		if err != nil {
			return nil, err
		}
		return date.String(), nil
	})
	register("toUnixInteger", fixed(0), func(receiver any, _ []any) (any, error) {
		date, err := needDate(receiver, "toUnixInteger")
		if err != nil {
			return nil, err
		}
		return float64(date.at.Unix()), nil
	})
	register("toObject", noneOrOne, func(receiver any, _ []any) (any, error) {
		if split, isObject := receiver.(map[string]any); isObject {
			// What diff() gives for several units.
			return split, nil
		}
		date, err := needDate(receiver, "toObject")
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"year":        float64(date.at.Year()),
			"month":       float64(date.at.Month()),
			"day":         float64(date.at.Day()),
			"hour":        float64(date.at.Hour()),
			"minute":      float64(date.at.Minute()),
			"second":      float64(date.at.Second()),
			"millisecond": float64(date.at.Nanosecond() / int(time.Millisecond)),
		}, nil
	})
	register("toJSDate", fixed(0), func(receiver any, _ []any) (any, error) {
		date, err := needDate(receiver, "toJSDate")
		if err != nil {
			return nil, err
		}
		return date.at, nil
	})
	register("toUTC", arity{min: 0, max: 2}, func(receiver any, args []any) (any, error) {
		date, err := needDate(receiver, "toUTC")
		if err != nil {
			return nil, err
		}
		_ = args
		return date.moved(date.at.UTC()), nil
	})
	registerE("setZone", oneOrTwo, func(e *evaluator, receiver any, args []any) (any, error) {
		date, err := needDate(receiver, "setZone")
		if err != nil {
			return nil, err
		}
		location := time.UTC
		if args[0] != "" {
			if location, err = zoneNamed(e, args[0]); err != nil {
				return nil, fmt.Errorf("setZone(): %w", err)
			}
		}
		if len(args) > 1 {
			// 09:00 here becomes 09:00 there, another moment. The second name
			// is Luxon's older one.
			options, _ := args[1].(map[string]any)
			if truthy(options["keepLocalTime"]) || truthy(options["keepCalendarTime"]) {
				at := date.at
				return date.moved(dateOnWall(at.Year(), at.Month(), at.Day(), at.Hour(), at.Minute(), at.Second(), at.Nanosecond(), location)), nil
			}
		}
		return date.moved(date.at.In(location)), nil
	})
	registerE("diff", oneOrTwo, func(e *evaluator, receiver any, args []any) (any, error) {
		date, err := needDate(receiver, "diff")
		if err != nil {
			return nil, err
		}
		other, err := parseDate(args[0], e.ctx.location())
		if err != nil {
			return nil, err
		}
		if len(args) > 1 {
			if units, several := args[1].([]any); several {
				return e.splitDifference(date.at, other.at, units)
			}
		}
		unit, err := e.differenceUnit(args)
		if err != nil {
			return nil, err
		}
		return difference(date.at, other.at, unit), nil
	})
	register("isValid", fixed(0), func(receiver any, _ []any) (any, error) {
		return !isNullish(receiver), nil
	})
}

func registerCommon() {
	registerE("toString", fixed(0), func(e *evaluator, receiver any, _ []any) (any, error) {
		return e.text(receiver)
	})
	registerE("toNumber", fixed(0), func(e *evaluator, receiver any, _ []any) (any, error) {
		return e.number(receiver)
	})
	// toBoolean is n8n's extension, which reads what a text says and not that
	// there is one: `'false'` from a form or a sheet is false.
	register("toBoolean", fixed(0), func(receiver any, _ []any) (any, error) {
		if text, isText := receiver.(string); isText {
			if text == "0" || strings.EqualFold(text, "false") || strings.EqualFold(text, "no") {
				return false, nil
			}
		}
		return truthy(receiver), nil
	})
	registerE("toFixed", oneOrTwo, func(e *evaluator, receiver any, args []any) (any, error) {
		if err := e.scanNumbers(receiver); err != nil {
			return nil, err
		}
		number, ok := toCount(receiver)
		if !ok {
			return nil, fmt.Errorf("toFixed() needs a number")
		}
		digits, _ := indexOf(args[0])
		if digits < 0 || digits > 100 {
			return nil, fmt.Errorf("toFixed() needs a digit count between 0 and 100")
		}
		return fixedDecimal(number, digits), e.charge(5)
	})
	// toJsonString is n8n's extension: the object as JSON text, which is how a
	// workflow builds an LLM prompt or an API body out of a value.
	registerE("toJsonString", noneOrOne, func(e *evaluator, receiver any, args []any) (any, error) {
		indent := ""
		if len(args) > 0 && truthy(args[0]) {
			indent = "  "
		}
		encoded, err := e.json(receiver, indent)
		if errors.Is(err, errNotJSON) {
			return nil, fmt.Errorf("toJsonString() cannot encode this value")
		}
		return encoded, err
	})
	// toDateTime takes the format its receiver is in: a unit for a number
	// ('s', 'us', 'excel'), Luxon tokens for text.
	registerE("toDateTime", noneOrOne, func(e *evaluator, receiver any, args []any) (any, error) {
		format := ""
		if len(args) > 0 {
			format, _ = args[0].(string)
		}
		if err := e.charge(dateSteps); err != nil {
			return nil, err
		}
		if format != "" && !isDate(receiver) {
			return dateInFormat(e, receiver, format)
		}
		if text, isText := receiver.(string); isText && timeAlone.MatchString(text) {
			today := e.ctx.clock().In(e.ctx.location()).Format(time.DateOnly)
			if date, err := parseDate(today+"T"+text, e.ctx.location()); err == nil {
				return date, nil
			}
		}
		date, err := parseDate(receiver, e.ctx.location())
		if text, isText := receiver.(string); isText && err != nil {
			if date, read := e.mailDate(text); read {
				return date, nil
			}
			if len(text) == 13 && digitsInRadix(text, 10) == len(text) {
				return dateOnClock(time.UnixMilli(int64(decimalNumber(text))), e.ctx.location()), nil
			}
		}
		if err != nil {
			return nil, fmt.Errorf("toDateTime() needs a date, an ISO string or epoch milliseconds: %w", err)
		}
		return date, nil
	})
	register("isEmpty", fixed(0), func(receiver any, _ []any) (any, error) {
		switch typed := receiver.(type) {
		case nil, undefinedValue:
			return true, nil
		case string:
			return typed == "", nil
		case []any:
			return len(typed) == 0, nil
		case map[string]any:
			return len(typed) == 0, nil
		default:
			return false, nil
		}
	})
	registerE("isNumeric", fixed(0), func(e *evaluator, receiver any, _ []any) (any, error) {
		if _, ok := receiver.(float64); ok {
			return true, nil
		}
		if text, ok := receiver.(string); ok {
			if err := e.scanNumbers(text); err != nil {
				return nil, err
			}
			_, numeric := numberFromText(text)
			return numeric && strings.TrimLeftFunc(text, isJSSpace) != "", nil
		}
		return false, nil
	})
	registerE("extractEmail", fixed(0), firstMatch(emailPattern, "extractEmail"))
	// A text that is an address as a whole says which part is the domain. In any
	// other one it is the first thing that looks like one.
	firstDomain := firstMatch(domainPattern, "extractDomain")
	registerE("extractDomain", fixed(0), func(e *evaluator, receiver any, args []any) (any, error) {
		if text, isText := receiver.(string); isText {
			if err := e.scan(len(text), patternRate); err != nil {
				return nil, err
			}
			if domain, whole := domainOf(text); whole {
				return e.part(domain, text)
			}
		}
		return firstDomain(e, receiver, args)
	})
	registerE("extractUrl", fixed(0), firstMatch(urlPattern, "extractUrl"))
	extractNumber := firstMatch(numberPattern, "extractNumber")
	registerE("extractNumber", fixed(0), func(e *evaluator, receiver any, args []any) (any, error) {
		found, err := extractNumber(e, receiver, args)
		if err != nil || found == nil {
			return found, err
		}
		number, err := strconv.ParseFloat(found.(string), 64)
		if err != nil {
			return Undefined, nil
		}
		return number, nil
	})
}

func firstMatch(pattern *regexp.Regexp, name string) func(*evaluator, any, []any) (any, error) {
	return stringMethod(name, func(e *evaluator, text string, _ []any) (any, error) {
		if err := e.scan(len(text), patternRate); err != nil {
			return nil, err
		}
		found := pattern.FindStringSubmatch(text)
		if found == nil {
			return nil, nil
		}
		// The group, where the pattern has one.
		return e.part(found[len(found)-1], text)
	})
}

func stringMethod(name string, apply func(*evaluator, string, []any) (any, error)) func(*evaluator, any, []any) (any, error) {
	return func(e *evaluator, receiver any, args []any) (any, error) {
		text, ok := storedText(receiver).(string)
		if !ok {
			return nil, fmt.Errorf("%s() needs a string", name)
		}
		return apply(e, text, args)
	}
}

func needList(receiver any, name string) ([]any, error) {
	list, ok := receiver.([]any)
	if !ok {
		return nil, fmt.Errorf("%s() needs a list", name)
	}
	return list, nil
}

func needClosure(value any, name string) (closure, error) {
	fn, ok := value.(closure)
	if !ok {
		return closure{}, fmt.Errorf("%s() needs a function such as item => item.name", name)
	}
	if fn.refusal != nil {
		return closure{}, fn.refusal
	}
	return fn, nil
}

func needDate(receiver any, name string) (dateValue, error) {
	switch typed := receiver.(type) {
	case dateValue:
		if typed.invalid != nil {
			return dateValue{}, typed.invalid
		}
		return typed, nil
	case time.Time:
		return dateValue{at: typed}, nil
	default:
		return dateValue{}, fmt.Errorf("%s() needs a date such as $now, DateTime.now() or .toDateTime()", name)
	}
}

// dateShift is Luxon's plus/minus: a duration object (`{days: 1}`) or a number
// with a unit (`plus(1, 'day')`). Both spellings are in imported workflows.
func dateShift(sign int) func(*evaluator, any, []any) (any, error) {
	return func(e *evaluator, receiver any, args []any) (any, error) {
		name := "plus"
		if sign < 0 {
			name = "minus"
		}
		date, err := needDate(receiver, name)
		if err != nil {
			return nil, err
		}
		if length, isDuration := args[0].(*duration); isDuration {
			return length.total(sign).moved(date, name)
		}
		duration, ok := args[0].(map[string]any)
		if !ok {
			amount := 0.0
			if !isNullish(args[0]) {
				amount, _ = toNumber(args[0])
			}
			unit := "milliseconds"
			if len(args) > 1 {
				if unit, err = e.argument(args[1]); err != nil {
					return nil, err
				}
			}
			var total dateDuration
			total.add(float64(sign)*amount, unit)
			return total.moved(date, name)
		}
		// The largest units go first whatever order they are written in, as in
		// Luxon: a month and a day after 31 January is 1 March.
		if err := e.charge(len(duration)); err != nil {
			return nil, err
		}
		var total dateDuration
		for unit, value := range duration {
			if isNullish(value) {
				// Left out, as Luxon does with a part that has no value.
				continue
			}
			amount, err := e.number(value)
			if err != nil {
				return nil, err
			}
			if err := e.scan(len(unit), convertRate); err != nil {
				return nil, err
			}
			total.add(float64(sign)*amount, unit)
		}
		return total.moved(date, name)
	}
}

func dayShift(sign int) func(any, []any) (any, error) {
	return func(receiver any, args []any) (any, error) {
		name := "plusDays"
		if sign < 0 {
			name = "minusDays"
		}
		date, err := needDate(receiver, name)
		if err != nil {
			return nil, err
		}
		amount, ok := toCount(args[0])
		if !ok {
			return nil, fmt.Errorf("%s() needs a number of days", name)
		}
		return (&dateDuration{days: float64(sign) * math.Trunc(amount)}).moved(date, name)
	}
}

// dateDuration is a length of time in the three measures a calendar has: a
// month and a day are of no fixed length.
type dateDuration struct {
	months, days float64
	// clock is in nanoseconds.
	clock float64
}

// add counts whole units on the calendar and what is left of one on the clock,
// as Luxon does: a day and a half is a day and 12 hours, and half a month 15
// days.
func (total *dateDuration) add(amount float64, unit string) {
	whole, rest := math.Modf(amount)
	const day = 24 * float64(time.Hour)
	// Rounded, because 2.3 hours is a hair under 2 hours and 18 minutes as a
	// float, and would read as 17 minutes and 59.999 seconds.
	clock := func(length float64) { total.clock += math.Round(length) }
	switch strings.TrimSuffix(strings.ToLower(unit), "s") {
	case "year":
		total.months += 12 * whole
		clock(rest * 365 * day)
	case "quarter":
		total.months += 3 * whole
		clock(rest * 91 * day)
	case "month":
		total.months += whole
		clock(rest * 30 * day)
	case "week":
		total.days += 7 * whole
		clock(rest * 7 * day)
	case "hour":
		clock(amount * float64(time.Hour))
	case "minute":
		clock(amount * float64(time.Minute))
	case "second":
		clock(amount * float64(time.Second))
	case "millisecond":
		clock(amount * float64(time.Millisecond))
	default:
		total.days += whole
		clock(rest * day)
	}
}

// from is at moved by the duration, and false where that is no date.
func (total *dateDuration) from(at time.Time) (time.Time, bool) {
	return datetime.Move(at, total.months, total.days, total.clock)
}

func (total *dateDuration) moved(date dateValue, name string) (dateValue, error) {
	at, isDate := total.from(date.at)
	if !isDate {
		return dateValue{}, fmt.Errorf("%s() needs a number that leads to a date, before the year 275760", name)
	}
	return date.moved(at), nil
}

// dateBound is startOf or endOf, whose unit is a millisecond unless one is given.
func dateBound(name string, end bool) func(*evaluator, any, []any) (any, error) {
	return func(e *evaluator, receiver any, args []any) (any, error) {
		date, err := needDate(receiver, name)
		if err != nil {
			return nil, err
		}
		unit := "millisecond"
		if len(args) > 0 && !isNullish(args[0]) {
			if unit, err = e.argument(args[0]); err != nil {
				return nil, err
			}
		}
		return date.moved(boundOf(date.at, unit, end)), nil
	}
}

// boundOf is Luxon's startOf/endOf. Weeks start on Monday, as Luxon's do.
func boundOf(at time.Time, unit string, end bool) time.Time {
	location := at.Location()
	day := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, location)
	switch strings.TrimSuffix(strings.ToLower(unit), "s") {
	case "year":
		day = time.Date(at.Year(), 1, 1, 0, 0, 0, 0, location)
		if end {
			return time.Date(at.Year(), 12, 31, 23, 59, 59, int(999*time.Millisecond), location)
		}
		return day
	case "quarter":
		firstMonth := time.Month((int(at.Month())-1)/3*3 + 1)
		start := time.Date(at.Year(), firstMonth, 1, 0, 0, 0, 0, location)
		if end {
			return start.AddDate(0, 3, 0).Add(-time.Millisecond)
		}
		return start
	case "month":
		start := time.Date(at.Year(), at.Month(), 1, 0, 0, 0, 0, location)
		if end {
			return start.AddDate(0, 1, 0).Add(-time.Millisecond)
		}
		return start
	case "week":
		offset := (int(at.Weekday()) + 6) % 7
		start := day.AddDate(0, 0, -offset)
		if end {
			return start.AddDate(0, 0, 7).Add(-time.Millisecond)
		}
		return start
	case "day":
		if end {
			return day.AddDate(0, 0, 1).Add(-time.Millisecond)
		}
		return day
	case "hour":
		hour := time.Date(at.Year(), at.Month(), at.Day(), at.Hour(), 0, 0, 0, location)
		if end {
			return hour.Add(time.Hour).Add(-time.Millisecond)
		}
		return hour
	case "minute":
		minute := time.Date(at.Year(), at.Month(), at.Day(), at.Hour(), at.Minute(), 0, 0, location)
		if end {
			return minute.Add(time.Minute).Add(-time.Millisecond)
		}
		return minute
	case "second":
		second := time.Date(at.Year(), at.Month(), at.Day(), at.Hour(), at.Minute(), at.Second(), 0, location)
		if end {
			return second.Add(time.Second).Add(-time.Millisecond)
		}
		return second
	default:
		if end {
			return at
		}
		return at.Truncate(time.Millisecond)
	}
}

// durationUnits are the units a difference is given in, the largest first.
var durationUnits = []string{"year", "quarter", "month", "week", "day", "hour", "minute", "second", "millisecond"}

// durationUnit is the unit a name such as `days` or `Day` stands for, or "".
func durationUnit(name string) string {
	if len(name) > len("milliseconds") {
		return ""
	}
	unit := strings.TrimSuffix(strings.ToLower(name), "s")
	if slices.Contains(durationUnits, unit) {
		return unit
	}
	return ""
}

// differenceUnit is the unit the arguments of diff() ask for. Without one, and
// for a name that is none, it is the millisecond.
func (e *evaluator) differenceUnit(args []any) (string, error) {
	if len(args) < 2 || isNullish(args[1]) {
		return "millisecond", nil
	}
	name, err := e.argument(args[1])
	if err != nil {
		return "", err
	}
	return cmp.Or(durationUnit(name), "millisecond"), nil
}

// difference is how long it is from one date to a later one, in one unit.
//
// A year, a month, a week and a day are counted on the calendar, as Luxon
// counts them: from 15 January to 15 February is one month, and what is left
// at the end is a part of the unit it falls in. From a later date to an earlier
// one it is the same, below zero.
func difference(at, from time.Time, unit string) float64 {
	if at.Before(from) {
		return -difference(from, at, unit)
	}
	var step func(count int) time.Time
	start := from.In(at.Location())
	elapsed := at.Sub(from)
	estimate := 0
	months := func(length int) {
		estimate = ((at.Year()-start.Year())*12 + int(at.Month()) - int(start.Month())) / length
		step = func(count int) time.Time { return datetime.AddMonths(start, count*length) }
	}
	days := func(length int) {
		// Not from elapsed, which ends at 292 years.
		estimate = int((at.Unix()-from.Unix())/(24*60*60)) / length
		step = func(count int) time.Time { return start.AddDate(0, 0, count*length) }
	}
	switch unit {
	case "year":
		months(12)
	case "quarter":
		months(3)
	case "month":
		months(1)
	case "week":
		days(7)
	case "day":
		days(1)
	case "hour":
		return elapsed.Hours()
	case "minute":
		return elapsed.Minutes()
	case "second":
		return elapsed.Seconds()
	default:
		return float64(elapsed.Milliseconds())
	}
	// The estimate is off by the part of a unit at either end, or by an hour
	// that a clock was put back.
	for range 2 {
		if step(estimate).After(at) {
			estimate--
		} else if !step(estimate + 1).After(at) {
			estimate++
		}
	}
	reached, next := step(estimate), step(estimate+1)
	return float64(estimate) + float64(at.Sub(reached))/float64(next.Sub(reached))
}

// splitDifference is a difference spread over several units, as in one month
// and three days: `diff(other, ['months', 'days'])`. Every unit but the
// smallest is whole.
func (e *evaluator) splitDifference(at, from time.Time, names []any) (any, error) {
	if err := e.charge(len(names)); err != nil {
		return nil, err
	}
	asked := map[string]bool{}
	for _, name := range names {
		text, _ := name.(string)
		unit := durationUnit(text)
		if unit == "" {
			return nil, fmt.Errorf("diff() does not know the unit %q", brief(text))
		}
		asked[unit] = true
	}
	return differenceIn(at, from, asked).object(), nil
}

// differenceIn is how long it is from one date to another in these units, of
// which all but the smallest are whole.
func differenceIn(at, from time.Time, asked map[string]bool) *duration {
	sign := 1.0
	if at.Before(from) {
		at, from, sign = from, at, -1
	}
	split := map[string]float64{}
	left := len(asked)
	for _, unit := range durationUnits {
		if !asked[unit] {
			continue
		}
		left--
		amount := difference(at, from, unit)
		if left > 0 {
			amount = math.Floor(amount)
			var reached dateDuration
			reached.add(amount, unit)
			from, _ = reached.from(from)
		}
		// Adding zero turns a negative zero, which JSON writes as -0, into one.
		split[unit] = sign*amount + 0
	}
	return &duration{split}
}

// DifferenceIn is how long it is from one date to another, spread over units such
// as days and hours as an expression's diff() does it: by the units' names, and as
// the text ISO 8601 has for it.
func DifferenceIn(from, at time.Time, units []string) (amounts map[string]any, text string, err error) {
	asked := map[string]bool{}
	for _, name := range units {
		unit := durationUnit(name)
		if unit == "" {
			return nil, "", fmt.Errorf("%q is not a unit of time", brief(name))
		}
		asked[unit] = true
	}
	length := differenceIn(at, from, asked)
	return length.object(), length.String(), nil
}

// differenceMember reads a unit off a difference that is asked for right there:
// `$now.diff(other, 'days').days`. diff() answers with the number itself, so
// that it can be compared, and the unit it was asked in reads as that number.
// Any other one is zero, as in Luxon.
func (e *evaluator) differenceMember(call callNode, amount float64, name string) (any, error) {
	unit, err := e.unitOfDifference(call)
	if err != nil {
		return nil, err
	}
	if durationUnit(name) == unit {
		return amount, nil
	}
	return 0.0, nil
}

// unitOfDifference is the unit that a call of diff() or diffNow() asks for.
func (e *evaluator) unitOfDifference(call callNode) (string, error) {
	args, err := e.arguments(call)
	if err != nil {
		return "", err
	}
	if callee, _ := call.callee.(memberNode); callee.name == "diffNow" {
		// It has no other date in front.
		args = append([]any{nil}, args...)
	}
	return e.differenceUnit(args)
}

// sameValueZero is the comparison Array.prototype.includes uses: strict
// equality, except that NaN matches NaN.
func sameValueZero(left, right any) bool {
	if strictlyEqual(left, right) {
		return true
	}
	leftNumber, leftIsNumber := left.(float64)
	rightNumber, rightIsNumber := right.(float64)
	return leftIsNumber && rightIsNumber && math.IsNaN(leftNumber) && math.IsNaN(rightNumber)
}

// sameInstant reports two dates at one instant, whatever their time zones.
func sameInstant(left, right any) bool {
	if !isDate(left) || !isDate(right) {
		return false
	}
	leftNumber, _ := toNumber(left)
	rightNumber, _ := toNumber(right)
	return leftNumber == rightNumber
}

// indexInList is where a list first has a value, or -1.
func (e *evaluator) indexInList(list []any, value any) (int, error) {
	for index, entry := range list {
		same, err := e.sameEntry(entry, value)
		if err != nil {
			return 0, err
		}
		if same {
			return index, nil
		}
	}
	return -1, nil
}

func (e *evaluator) lastIndexInList(list []any, value any) (int, error) {
	for index := len(list) - 1; index >= 0; index-- {
		same, err := e.sameEntry(list[index], value)
		if err != nil {
			return 0, err
		}
		if same {
			return index, nil
		}
	}
	return -1, nil
}

// sameEntry is sameValueZero with the comparison of two long texts counted. The
// entries themselves are counted by the method that walks them.
func (e *evaluator) sameEntry(left, right any) (bool, error) {
	if text, ok := left.(string); ok && len(text) >= copyRate {
		if other, ok := right.(string); ok && len(other) == len(text) {
			if err := e.scan(len(text), copyRate); err != nil {
				return false, err
			}
		}
	}
	return sameValueZero(left, right), nil
}

// joinList is the entries of a list as one text. They go into it one by one: a
// text for each list inside the list would copy the innermost once a level.
func joinList(list []any, separator string) string {
	var text strings.Builder
	length := 0
	for _, entry := range list {
		if entry, ok := entry.(string); ok {
			length += len(entry)
		}
	}
	text.Grow(length + max(len(list)-1, 0)*len(separator))
	writeList(&text, list, separator)
	return text.String()
}

func writeList(text *strings.Builder, list []any, separator string) {
	for index, entry := range list {
		if index > 0 {
			text.WriteString(separator)
		}
		if nested, ok := entry.([]any); ok {
			writeList(text, nested, ",")
			continue
		}
		if isNullish(entry) {
			// `[1, null].join()` is "1,": a list writes nothing for them.
			continue
		}
		text.WriteString(jsString(entry))
	}
}

// holdsList is whether a list has another one in it.
func holdsList(list []any) bool {
	return slices.ContainsFunc(list, func(entry any) bool {
		_, nested := entry.([]any)
		return nested
	})
}

// flatten is a list with the entries of the lists in it in their place.
func (e *evaluator) flatten(list []any) (any, error) {
	count := 0
	for _, entry := range list {
		if nested, ok := entry.([]any); ok {
			count += len(nested)
		} else {
			count++
		}
	}
	if err := e.charge(count / entryRate); err != nil {
		return nil, err
	}
	if err := e.holdList(count); err != nil {
		return nil, err
	}
	values := make([]any, 0, count)
	for _, entry := range list {
		if nested, ok := entry.([]any); ok {
			values = append(values, nested...)
			continue
		}
		values = append(values, entry)
	}
	return values, nil
}

func sliceBounds(args []any, length int) (int, int) {
	start := clampIndex(numberOr(args, 0, 0), length)
	end := clampIndex(numberOr(args, 1, length), length)
	if start > end {
		start = end
	}
	return start, end
}

// clampIndex applies JavaScript's negative-index rule: -1 is the last element,
// and anything beyond either end clamps.
func clampIndex(index, length int) int {
	if index < 0 {
		index += length
	}
	if index < 0 {
		return 0
	}
	if index > length {
		return length
	}
	return index
}

func numberOr(args []any, position, fallback int) int {
	if position >= len(args) || isNullish(args[position]) {
		return fallback
	}
	value, _ := toNumber(args[position])
	if value != math.Trunc(value) {
		return fallback
	}
	return int(value)
}

// FunctionNames is the callable surface, served to the editor so the client
// does not keep a second copy that drifts from this one.
func FunctionNames() []string {
	seen := make(map[string]bool, len(methods)+len(builtins))
	names := make([]string, 0, len(methods)+len(builtins))
	add := func(name string) {
		if seen[name] {
			return
		}
		seen[name] = true
		names = append(names, name)
	}
	for name := range methods {
		add(name)
	}
	for name, function := range builtins {
		if function.refusal == nil {
			add(name)
		}
	}
	// Namespace members are part of the accepted surface too — JSON.stringify,
	// Object.keys, Math.max, DateTime.fromISO — so a client that validates
	// against this list accepts what the server accepts.
	for _, members := range namespaceFuncs {
		for name := range members {
			add(name)
		}
	}
	for _, root := range Roots() {
		if IsCallableRoot(root) {
			add(root)
		}
	}
	// What `new` makes, and RegExp and Array without it too.
	for _, name := range []string{"Array", "Date", "RegExp", "Set"} {
		add(name)
	}
	return sortedStrings(names)
}

// listFrom accepts a plain list, a node wrapper or an input port.
//
// `$('Name').first()` reads a node while `$json.tags.first()` reads a list, and
// both are forms an imported workflow uses. A node answers with its items to the
// name nodeItemsKey, so unwrapping it here keeps one function serving both
// rather than two spellings of the same idea.
func listFrom(receiver any) ([]any, bool) {
	switch typed := receiver.(type) {
	case []any:
		return typed, true
	case map[string]any:
		value, _ := member(typed, nodeItemsKey)
		list, ok := value.([]any)
		return list, ok
	case inputSource:
		return typed.all(), true
	default:
		return nil, false
	}
}

// timeAlone is a time of today.
var timeAlone = regexp.MustCompile(`^\d{2}:\d{2}(?::\d{2}(?:\.\d{1,9})?)?$`)
