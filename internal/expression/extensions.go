package expression

import (
	"cmp"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"math"
	"math/rand/v2"
	"strings"
	"time"
	"unicode/utf8"
)

// The functions n8n adds to JavaScript, and the few of JavaScript's own that
// change a list or look at a character. More of n8n's are in textcases.go, lists.go
// and moments.go.

func registerExtensions() {
	registerLocal()
	registerTextExtensions()
	registerListExtensions()
	registerObjectExtensions()
	registerNumberExtensions()
	registerTextCases()
	registerListTools()
	registerObjectTools()
	registerMoments()

	choose := func(name string, bounds arity, call func(args []any) (any, error)) {
		builtins[name] = builtinFunc{bounds: bounds, call: func(_ *evaluator, args []any) (any, error) { return call(args) }}
	}
	choose("$if", fixed(3), func(args []any) (any, error) {
		if truthy(args[0]) {
			return args[1], nil
		}
		return args[2], nil
	})
	choose("$ifEmpty", fixed(2), func(args []any) (any, error) {
		if isEmptyValue(args[0]) {
			return args[1], nil
		}
		return args[0], nil
	})
	choose("$not", fixed(1), func(args []any) (any, error) { return !truthy(args[0]), nil })
	// $average(1, 2) and $average([1, 2]) are the same.
	builtins["$average"] = builtinFunc{bounds: arity{min: 1, max: -1}, call: func(e *evaluator, args []any) (any, error) {
		if list, isList := args[0].([]any); isList && len(args) == 1 {
			args = list
			if err := e.charge(len(list)); err != nil {
				return nil, err
			}
		}
		numbers, err := e.numbersOf(args, "$average")
		if err != nil {
			return nil, err
		}
		return averageOf(numbers), nil
	}}
	for name, pick := range map[string]string{"$max": "max", "$min": "min"} {
		builtins[name] = builtinFunc{bounds: arity{min: 1, max: -1}, call: func(e *evaluator, args []any) (any, error) {
			for _, argument := range args {
				if _, isNumber := numberValue(argument); !isNumber {
					return nil, fmt.Errorf("%s() needs numbers, not %s", name, describeValue(argument))
				}
			}
			return namespaceFuncs["Math"][pick].call(e, args)
		}}
	}
}

func isEmptyValue(value any) bool {
	switch typed := value.(type) {
	case nil, undefinedValue:
		return true
	case string:
		return typed == ""
	case []any:
		return len(typed) == 0
	case map[string]any:
		return len(typed) == 0
	}
	return false
}

func registerLocal() {
	registerE("toLocaleString", arity{min: 0, max: 2}, func(e *evaluator, receiver any, args []any) (any, error) {
		if err := e.charge(dateSteps); err != nil {
			return nil, err
		}
		switch typed := receiver.(type) {
		case string:
			return typed, nil
		case float64, int, int64:
			number, _ := numberValue(typed)
			return e.localNumber(number, args)
		case dateValue, time.Time:
			// Luxon's takes the options first.
			date, _ := needDate(receiver, "toLocaleString")
			date, err := date.inLocaleOf(args, 1)
			if err != nil {
				return nil, err
			}
			if len(args) > 0 {
				if options, isObject := args[0].(map[string]any); !isObject && !isNullish(args[0]) {
					return nil, fmt.Errorf("toLocaleString() of a date takes its options, such as { month: 'long' }; for its language, use .setLocale('id') before it")
				} else if options["locale"] != nil {
					// Luxon takes the language among them as well.
					if date, err = date.inLocaleOf(args, 0); err != nil {
						return nil, err
					}
					without := map[string]any{}
					if err := e.copyFields(without, options); err != nil {
						return nil, err
					}
					delete(without, "locale")
					args = []any{without}
				}
			}
			if len(args) == 0 || args[0] == nil {
				args = []any{Undefined}
			}
			return e.localDate(date.at, []any{cmp.Or(date.locale, americanEnglish), args[0]}, "date", "")
		case *jsDate:
			return e.localJSDate(typed, args, "date time", "")
		}
		return nil, fmt.Errorf("toLocaleString() needs a number or a date")
	})
	for name, always := range map[string]string{"toLocaleDateString": "date", "toLocaleTimeString": "time"} {
		registerE(name, arity{min: 0, max: 2}, func(e *evaluator, receiver any, args []any) (any, error) {
			if err := e.charge(dateSteps); err != nil {
				return nil, err
			}
			date, err := needJSDate(receiver, name)
			if err != nil {
				return nil, err
			}
			return e.localJSDate(date, args, "", always)
		})
	}
	style := func(name string, fields ...string) {
		options := map[string]any{}
		for index := 0; index < len(fields); index += 2 {
			options[fields[index]] = fields[index+1]
		}
		if namespaceProps["DateTime"] == nil {
			namespaceProps["DateTime"] = map[string]any{}
		}
		namespaceProps["DateTime"][name] = options
	}
	for name, month := range map[string][]string{
		"SHORT": {"numeric"}, "MED": {"short"}, "FULL": {"long"}, "MED_WITH_WEEKDAY": {"short", "weekday", "short"}, "HUGE": {"long", "weekday", "long"},
	} {
		day := append([]string{"year", "numeric", "month", month[0], "day", "numeric"}, month[1:]...)
		style("DATE_"+name, day...)
		if name == "SHORT" || name == "MED" {
			clock := append(day, "hour", "numeric", "minute", "numeric")
			style("DATETIME_"+name, clock...)
			style("DATETIME_"+name+"_WITH_SECONDS", append(clock, "second", "numeric")...)
		}
	}
	style("TIME_SIMPLE", "hour", "numeric", "minute", "numeric")
	style("TIME_WITH_SECONDS", "hour", "numeric", "minute", "numeric", "second", "numeric")
}

// localNumber is a number in a language, counted.
func (e *evaluator) localNumber(number float64, args []any) (any, error) {
	if err := e.charge(dateSteps); err != nil {
		return nil, err
	}
	text, err := localNumber(number, args)
	if err != nil {
		return nil, err
	}
	if err := e.scan(len(text), convertRate/4); err != nil {
		return nil, err
	}
	return text, e.holdText(len(text))
}

func (e *evaluator) localJSDate(date *jsDate, args []any, want, always string) (any, error) {
	if !date.valid() {
		return "Invalid Date", nil
	}
	return e.localDate(date.local(), args, want, always)
}

// plainBase64 writes the other alphabet of Base64 in the usual one, on one line.
var plainBase64 = strings.NewReplacer("-", "+", "_", "/", "\n", "", "\r", "", " ", "")

func registerTextExtensions() {
	registerE("toLocaleUpperCase", fixed(0), changeCase("toLocaleUpperCase", strings.ToUpper))
	registerE("toLocaleLowerCase", fixed(0), changeCase("toLocaleLowerCase", strings.ToLower))
	registerE("substr", spaces, stringMethod("substr", func(e *evaluator, text string, args []any) (any, error) {
		_, length, err := e.walk(text, math.MaxInt)
		if err != nil {
			return nil, err
		}
		start := clampIndex(numberOr(args, 0, 0), length)
		count := numberOr(args, 1, length)
		return e.between(text, start, max(start, min(start+min(count, length), length)))
	}))
	char := func(name string, code func(char rune) (any, error)) {
		registerE(name, noneOrOne, stringMethod(name, func(e *evaluator, text string, args []any) (any, error) {
			position := numberOr(args, 0, 0)
			if position < 0 {
				return code(-1)
			}
			found, ok, err := e.charAt(text, position)
			if err != nil || !ok {
				if err == nil {
					return code(-1)
				}
				return nil, err
			}
			decoded, _ := utf8.DecodeRuneInString(found)
			return code(decoded)
		}))
	}
	char("charCodeAt", func(char rune) (any, error) {
		switch {
		case char < 0:
			return math.NaN(), nil
		case char > 0xFFFF:
			return nil, fmt.Errorf("charCodeAt() found a character such as an emoji, which has two codes; use codePointAt()")
		}
		return float64(char), nil
	})
	char("codePointAt", func(char rune) (any, error) {
		if char < 0 {
			return Undefined, nil
		}
		return float64(char), nil
	})
	namespaceFuncs["String"] = map[string]builtinFunc{"fromCharCode": {bounds: anyArguments, call: func(e *evaluator, args []any) (any, error) {
		if err := e.holdText(3 * len(args)); err != nil {
			return nil, err
		}
		var text strings.Builder
		high := rune(0)
		for _, argument := range args {
			number, err := e.number(argument)
			if err != nil {
				return nil, err
			}
			code := rune(0)
			if !math.IsNaN(number) && !math.IsInf(number, 0) {
				code = rune(uint16(int64(math.Mod(math.Trunc(number), 1<<16))))
			}
			isHigh, isLow := code >= firstHalf && code < 0xDC00, code >= 0xDC00 && code <= lastHalf
			switch {
			case isLow != (high != 0):
				return nil, errHalfCharacter
			case isLow:
				text.WriteRune(0x10000 + (high-firstHalf)<<10 + (code - 0xDC00))
				high = 0
			case isHigh:
				high = code
			default:
				text.WriteRune(code)
			}
		}
		if high != 0 {
			return nil, errHalfCharacter
		}
		return text.String(), nil
	}}}

	// A reader of the address, or all of it, as encodeURIComponent and encodeURI.
	for name, functions := range map[string][2]string{"urlEncode": {"encodeURIComponent", "encodeURI"}, "urlDecode": {"decodeURIComponent", "decodeURI"}} {
		encode := stringMethod(name, func(e *evaluator, text string, args []any) (any, error) {
			function := functions[0]
			if len(args) > 0 && truthy(args[0]) {
				function = functions[1]
			}
			return e.run(builtins[function], []any{text})
		})
		registerE(name, noneOrOne, func(e *evaluator, receiver any, args []any) (any, error) {
			if object, isObject := receiver.(map[string]any); isObject && name == "urlEncode" {
				return e.queryOf(object)
			}
			return encode(e, receiver, args)
		})
	}
	registerE("base64Encode", fixed(0), stringMethod("base64Encode", func(e *evaluator, text string, _ []any) (any, error) {
		if err := e.scan(len(text), convertRate); err != nil {
			return nil, err
		}
		if err := e.holdText(base64.StdEncoding.EncodedLen(len(text))); err != nil {
			return nil, err
		}
		return base64.StdEncoding.EncodeToString([]byte(text)), nil
	}))
	registerE("base64Decode", fixed(0), stringMethod("base64Decode", func(e *evaluator, text string, _ []any) (any, error) {
		if err := e.scan(len(text), convertRate/2); err != nil {
			return nil, err
		}
		if err := e.holdText(len(text)); err != nil {
			return nil, err
		}
		plain := strings.TrimRight(plainBase64.Replace(text), "=")
		decoded, err := base64.RawStdEncoding.DecodeString(plain)
		if err != nil || !utf8.Valid(decoded) {
			return nil, fmt.Errorf("base64Decode() was given something that is no text in Base64")
		}
		return string(decoded), nil
	}))
	registerE("hash", noneOrOne, stringMethod("hash", func(e *evaluator, text string, args []any) (any, error) {
		algorithm := "md5"
		if len(args) > 0 && !IsUndefined(args[0]) {
			algorithm, _ = args[0].(string)
		}
		if err := e.scan(len(text), convertRate); err != nil {
			return nil, err
		}
		var sum []byte
		switch data := []byte(text); strings.ToLower(algorithm) {
		case "md5":
			made := md5.Sum(data)
			sum = made[:]
		case "sha1":
			made := sha1.Sum(data)
			sum = made[:]
		case "sha224":
			made := sha256.Sum224(data)
			sum = made[:]
		case "sha256":
			made := sha256.Sum256(data)
			sum = made[:]
		case "sha384":
			made := sha512.Sum384(data)
			sum = made[:]
		case "sha512":
			made := sha512.Sum512(data)
			sum = made[:]
		default:
			return nil, fmt.Errorf("hash() knows md5, sha1, sha224, sha256, sha384 and sha512, not %s", describeValue(args[0]))
		}
		return hex.EncodeToString(sum), e.holdText(2 * len(sum))
	}))
	registerE("parseJson", fixed(0), stringMethod("parseJson", func(e *evaluator, text string, _ []any) (any, error) {
		return e.run(namespaceFuncs["JSON"]["parse"], []any{text})
	}))
	registerE("removeTags", fixed(0), stringMethod("removeTags", func(e *evaluator, text string, _ []any) (any, error) {
		if err := e.scan(len(text), convertRate); err != nil {
			return nil, err
		}
		if !strings.Contains(text, "<") {
			return text, nil
		}
		if err := e.holdText(len(text)); err != nil {
			return nil, err
		}
		var kept strings.Builder
		for rest := text; rest != ""; {
			before, tag, found := strings.Cut(rest, "<")
			kept.WriteString(before)
			if !found {
				break
			}
			_, rest, _ = strings.Cut(tag, ">")
		}
		return kept.String(), nil
	}))
	registerE("quote", noneOrOne, stringMethod("quote", func(e *evaluator, text string, args []any) (any, error) {
		mark := `"`
		if len(args) > 0 && !IsUndefined(args[0]) {
			if mark, _ = args[0].(string); mark != "'" && mark != `"` && mark != "`" {
				return nil, fmt.Errorf("quote() needs one of the three quotation marks")
			}
		}
		if err := e.scan(len(text), convertRate); err != nil {
			return nil, err
		}
		if err := e.holdText(len(text) + 2 + strings.Count(text, mark)); err != nil {
			return nil, err
		}
		return mark + strings.ReplaceAll(text, mark, `\`+mark) + mark, nil
	}))
}

func registerListExtensions() {
	end := func(name string, pick func(list []any) any) {
		registerE(name, fixed(0), func(_ *evaluator, receiver any, _ []any) (any, error) {
			list, err := needList(receiver, name)
			if err != nil {
				return nil, err
			}
			if len(list) == 0 {
				return Undefined, nil
			}
			return pick(list), nil
		})
	}
	registerE("has", fixed(1), func(e *evaluator, receiver any, args []any) (any, error) {
		list, err := needList(receiver, "has")
		if err != nil {
			return nil, err
		}
		if isObjectValue(args[0]) {
			return nil, fmt.Errorf("has() cannot tell whether two objects are one; use a text or a number of each")
		}
		position, err := e.indexInList(list, args[0])
		return position >= 0, err
	})
	// The parser lets these two through only where nothing else has the list.
	end("pop", func(list []any) any { return list[len(list)-1] })
	end("shift", func(list []any) any { return list[0] })
	end("randomItem", func(list []any) any { return list[rand.IntN(len(list))] })
	registerE("fill", oneOrTwo, func(e *evaluator, receiver any, args []any) (any, error) {
		list, err := needList(receiver, "fill")
		if err != nil {
			return nil, err
		}
		if err := e.holdList(len(list)); err != nil {
			return nil, err
		}
		filled := append([]any{}, list...)
		for index := clampIndex(numberOr(args, 1, 0), len(list)); index < len(filled); index++ {
			filled[index] = args[0]
		}
		return filled, nil
	})
	registerE("toSorted", noneOrOne, func(e *evaluator, receiver any, args []any) (any, error) {
		return methods["sort"].apply(e, receiver, args)
	})
	registerE("toReversed", fixed(0), func(e *evaluator, receiver any, args []any) (any, error) {
		return methods["reverse"].apply(e, receiver, args)
	})
	registerE("chunk", fixed(1), func(e *evaluator, receiver any, args []any) (any, error) {
		list, err := needList(receiver, "chunk")
		if err != nil {
			return nil, err
		}
		size, ok := indexOf(args[0])
		if _, isNumber := args[0].(float64); !ok || !isNumber || size < 1 {
			return nil, fmt.Errorf("chunk() needs how many entries a part has, such as 10")
		}
		size = min(size, max(len(list), 1))
		count := (len(list) + size - 1) / size
		if err := e.holdList(count); err != nil {
			return nil, err
		}
		if err := e.hold(times(count, collectionSize) + times(len(list), entrySize)); err != nil {
			return nil, err
		}
		parts := make([]any, 0, count)
		for ; len(list) > 0; list = list[min(size, len(list)):] {
			parts = append(parts, append([]any{}, list[:min(size, len(list))]...))
		}
		return parts, nil
	})
}

func registerObjectExtensions() {
	for name, function := range map[string]string{"keys": "keys", "values": "values"} {
		registerE(name, fixed(0), func(e *evaluator, receiver any, _ []any) (any, error) {
			if _, isObject := receiver.(map[string]any); !isObject {
				return nil, fmt.Errorf("%s() needs an object", name)
			}
			return e.run(namespaceFuncs["Object"][function], []any{receiver})
		})
	}
	for _, name := range []string{"hasField", "hasOwnProperty"} {
		register(name, fixed(1), func(receiver any, args []any) (any, error) {
			object, isObject := receiver.(map[string]any)
			field, isText := args[0].(string)
			if !isObject || !isText {
				return nil, fmt.Errorf("%s() needs an object, and the name of a field", name)
			}
			value, found := member(object, field)
			return found && !IsUndefined(value) || found && name == "hasOwnProperty", nil
		})
	}
	registerE("removeField", fixed(1), func(e *evaluator, receiver any, args []any) (any, error) {
		field, isText := args[0].(string)
		if _, isObject := receiver.(map[string]any); !isObject || !isText {
			return nil, fmt.Errorf("removeField() needs an object, and the name of a field")
		}
		kept := map[string]any{}
		if err := e.copyFields(kept, receiver); err != nil {
			return nil, err
		}
		delete(kept, field)
		return kept, nil
	})
	namespaceFuncs["Object"]["assign"] = builtinFunc{bounds: arity{min: 1, max: -1}, call: func(e *evaluator, args []any) (any, error) {
		if _, ok := args[0].(map[string]any); !ok {
			return nil, fmt.Errorf("Object.assign() needs objects")
		}
		// The parser wants a new object for the first one, and cannot tell where the
		// function is called by another name: whatever it is, it stays as it was.
		into := map[string]any{}
		for _, from := range args {
			if err := e.copyFields(into, from); err != nil {
				return nil, err
			}
		}
		return into, nil
	}}
	register("isNotEmpty", fixed(0), func(receiver any, _ []any) (any, error) { return !isEmptyValue(receiver), nil })
}

func registerNumberExtensions() {
	whole := func(name string, bounds arity, apply func(number float64, args []any) (any, error)) {
		register(name, bounds, func(receiver any, args []any) (any, error) {
			number, ok := numberValue(receiver)
			if !ok {
				return nil, fmt.Errorf("%s() needs a number, not %s", name, describeValue(receiver))
			}
			return apply(number, args)
		})
	}
	whole("abs", fixed(0), func(number float64, _ []any) (any, error) { return math.Abs(number), nil })
	whole("ceil", fixed(0), func(number float64, _ []any) (any, error) { return math.Ceil(number), nil })
	whole("floor", fixed(0), func(number float64, _ []any) (any, error) { return math.Floor(number), nil })
	whole("round", noneOrOne, func(number float64, args []any) (any, error) {
		digits := numberOr(args, 0, 0)
		if digits < 0 || digits > 100 {
			return nil, fmt.Errorf("round() needs a digit count between 0 and 100")
		}
		rounded, _ := numberFromText(fixedDecimal(number, digits))
		return rounded, nil
	})
	for name, rest := range map[string]float64{"isEven": 0, "isOdd": 1} {
		whole(name, fixed(0), func(number float64, _ []any) (any, error) {
			if number != math.Trunc(number) || math.IsInf(number, 0) {
				return nil, fmt.Errorf("%s() needs a whole number", name)
			}
			return math.Abs(math.Mod(number, 2)) == rest, nil
		})
	}
	whole("isInteger", fixed(0), func(number float64, _ []any) (any, error) {
		return number == math.Trunc(number) && !math.IsInf(number, 0), nil
	})
	register("isWeekend", fixed(0), func(receiver any, _ []any) (any, error) {
		at := time.Time{}
		if date, isJSDate := receiver.(*jsDate); isJSDate && date.valid() {
			at = date.local()
		} else {
			date, err := needDate(receiver, "isWeekend")
			if err != nil {
				return nil, err
			}
			at = date.at
		}
		return at.Weekday() == time.Saturday || at.Weekday() == time.Sunday, nil
	})
	namespaceFuncs["Math"]["random"] = builtinFunc{bounds: fixed(0), call: func(_ *evaluator, _ []any) (any, error) { return rand.Float64(), nil }}
	namespaceFuncs["Number"]["isNaN"] = builtinFunc{bounds: fixed(1), call: func(_ *evaluator, args []any) (any, error) {
		number, isNumber := args[0].(float64)
		return isNumber && math.IsNaN(number), nil
	}}
}
