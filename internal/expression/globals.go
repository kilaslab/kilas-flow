package expression

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"strconv"
	"strings"
	"time"
)

// namespaceValue is a JavaScript global object whose members are functions:
// JSON, Object, Array, Math and Luxon's DateTime.
type namespaceValue struct{ name string }

// tag is what Object.prototype.toString reports for this namespace: JSON and
// Math carry a Symbol.toStringTag, the constructor-shaped names are functions
// in JavaScript and have no tag, and a plain object renders as Object.
func (namespace namespaceValue) tag() string {
	switch namespace.name {
	case "JSON", "Math":
		return namespace.name
	default:
		return "Object"
	}
}

// globals are the names an expression may read that are not roots. Arrow
// function parameters shadow them, and nothing else can.
var globals = map[string]any{
	"JSON":     namespaceValue{name: "JSON"},
	"Object":   namespaceValue{name: "Object"},
	"Array":    namespaceValue{name: "Array"},
	"Math":     namespaceValue{name: "Math"},
	"DateTime": namespaceValue{name: "DateTime"},
	"Duration": namespaceValue{name: "Duration"},
	"Interval": namespaceValue{name: "Interval"},
	"NaN":      math.NaN(),
	"Infinity": math.Inf(1),
	// Number, String and Boolean are both a namespace (`Number.isInteger`) and
	// a function (`Number(x)`). A call is dispatched to the builtin before this
	// map is consulted, so both spellings work.
	"Number":  namespaceValue{name: "Number"},
	"String":  namespaceValue{name: "String"},
	"Boolean": namespaceValue{name: "Boolean"},
}

// builtinFunc is a global function, called without a receiver.
type builtinFunc struct {
	bounds arity
	call   func(*evaluator, []any) (any, error)
	// refusal is why the function is known by name and never answers. Every
	// call to it fails with this, so a check can say so before a run does.
	refusal error
}

var builtins = map[string]builtinFunc{}

// namespaceFuncs are the members of each namespace object.
var namespaceFuncs = map[string]map[string]builtinFunc{}

// namespaceProps are the namespace members that are values rather than calls,
// such as Math.PI.
var namespaceProps = map[string]map[string]any{}

func init() {
	registerBuiltins()
	registerNamespaces()
}

func registerBuiltins() {
	define := func(name string, bounds arity, call func(*evaluator, []any) (any, error)) {
		if _, exists := builtins[name]; exists {
			panic("expression: duplicate builtin " + name)
		}
		builtins[name] = builtinFunc{bounds: bounds, call: call}
	}
	// onText defines a function that reads its argument as text.
	onText := func(name string, bounds arity, call func(e *evaluator, text string, rest []any) (any, error)) {
		define(name, bounds, func(e *evaluator, args []any) (any, error) {
			if name != "parseInt" && name != "parseFloat" {
				e.lacks(args[0], nil)
			}
			text, err := e.argument(args[0])
			if err != nil {
				return nil, err
			}
			return call(e, text, args[1:])
		})
	}
	onText("parseInt", oneOrTwo, func(_ *evaluator, text string, rest []any) (any, error) {
		radix := 0
		if len(rest) > 0 {
			radix = toInt32(rest[0])
		}
		return parseIntText(text, radix), nil
	})
	onText("parseFloat", fixed(1), func(_ *evaluator, text string, _ []any) (any, error) {
		return parseFloatText(text), nil
	})
	define("Number", fixed(1), func(e *evaluator, args []any) (any, error) {
		// A list is read as its text: none is 0, and a single entry is itself.
		if list, ok := args[0].([]any); ok && len(list) < 2 {
			if len(list) == 0 || isNullish(list[0]) {
				return 0.0, nil
			}
			text, err := e.text(list[0])
			if err != nil {
				return nil, err
			}
			return e.number(text)
		}
		number, _ := toNumber(args[0])
		return number, nil
	})
	onText("String", fixed(1), func(_ *evaluator, text string, _ []any) (any, error) {
		return text, nil
	})
	define("Boolean", fixed(1), func(_ *evaluator, args []any) (any, error) {
		return truthy(args[0]), nil
	})
	define("isNaN", fixed(1), func(_ *evaluator, args []any) (any, error) {
		number, _ := toNumber(args[0])
		return math.IsNaN(number), nil
	})
	onText("encodeURIComponent", fixed(1), func(e *evaluator, text string, _ []any) (any, error) {
		return e.encodeComponent(text, "!'()*-._~")
	})
	onText("encodeURI", fixed(1), func(e *evaluator, text string, _ []any) (any, error) {
		return e.encodeComponent(text, "!'()*-._~;/?:@&=+$,#")
	})
	for _, name := range []string{"decodeURIComponent", "decodeURI"} {
		onText(name, fixed(1), func(e *evaluator, text string, _ []any) (any, error) {
			if err := e.holdText(len(text)); err != nil {
				return nil, err
			}
			decoded, ok := decodeComponent(text)
			if !ok {
				return nil, fmt.Errorf("%s() was given a malformed escape", name)
			}
			return decoded, nil
		})
	}
	// $items() is n8n's way to read the items flowing into the current node.
	define("$items", arity{min: 0, max: 3}, func(e *evaluator, args []any) (any, error) {
		if len(args) > 0 && !isNullish(args[0]) {
			name, err := e.argument(args[0])
			if err != nil {
				return nil, err
			}
			args = append([]any{name}, args[1:]...)
		}
		e.shareLists()
		list, err := legacyItems(e.ctx, args)
		if err != nil {
			return nil, err
		}
		return list, e.holdView(list)
	})
	// Four arguments, as n8n spells it: key, description, type, default. The
	// last is only read when the agent's arguments are in the context.
	// $fromai and $fromAi are the other spellings n8n accepts, and an
	// imported workflow carries whichever its author typed. Agent tools used
	// to splice the model's value over the call before the evaluator saw it,
	// so any spelling worked there; now that the tools evaluate the call with
	// the value as data, the evaluator has to know every spelling itself.
	for _, spelling := range fromAISpellings {
		define(spelling, arity{min: 1, max: 4}, func(e *evaluator, args []any) (any, error) {
			// The name and the description are texts.
			for index := range min(len(args), 2) {
				if isNullish(args[index]) {
					continue
				}
				text, err := e.argument(args[index])
				if err != nil {
					return nil, err
				}
				args[index] = text
			}
			return callRoot(fromAIRoot, e.ctx, args)
		})
	}
	// $item(0).$node["Name"].json is how older workflows read another item. The run
	// it may name second is this one.
	define("$item", oneOrTwo, func(e *evaluator, args []any) (any, error) {
		index, ok := wholeIndex(args[0])
		if !ok {
			return nil, fmt.Errorf("$item() needs the number of an item, counted from 0, not %s", describeValue(args[0]))
		}
		if len(args) > 1 && !isNullish(args[1]) && args[1] != float64(e.ctx.RunIndex) && args[1] != float64(-1) {
			return nil, fmt.Errorf("$item() reads this run, %d, and not run %s", e.ctx.RunIndex, describeValue(args[1]))
		}
		e.shareLists()
		return e.itemAt(index)
	})
	// n8n has both spellings.
	for _, spelling := range []string{"$jmespath", "$jmesPath"} {
		define(spelling, fixed(2), func(e *evaluator, args []any) (any, error) {
			query, isText := args[1].(string)
			if !isText {
				return nil, fmt.Errorf("%s() needs the data and then a query as text: %s($json, 'rows[*].name')", spelling, spelling)
			}
			return e.jmesPath(args[0], query)
		})
	}
	builtins["$evaluateExpression"] = builtinFunc{
		bounds:  oneOrTwo,
		refusal: fmt.Errorf("$evaluateExpression is not available in this runtime, which never runs data as code; write the expression itself"),
	}
}

// globalFunction is the function a bare call such as `parseInt(…)` or
// `$items(…)` runs, or why there is none. A call and the check of an
// expression that has not run (Inspect) both ask here, so they agree.
func globalFunction(name string) (builtinFunc, error) {
	function, found := builtins[name]
	switch {
	case !found:
		return builtinFunc{}, fmt.Errorf("%s is not a function", name)
	case function.refusal != nil:
		return builtinFunc{}, function.refusal
	}
	return function, nil
}

// function is the namespace's function of that name, as `Math.round` is, or
// that it has none.
func (namespace namespaceValue) function(name string) (builtinFunc, error) {
	function, found := namespaceFuncs[namespace.name][name]
	if !found {
		return builtinFunc{}, fmt.Errorf("%s.%s is not a function", namespace.name, name)
	}
	return function, nil
}

// callbackMethods are the list methods whose first argument is a function.
var callbackMethods = map[string]bool{
	"map": true, "filter": true, "find": true, "findIndex": true, "some": true,
	"every": true, "sort": true, "reduce": true, "flatMap": true,
}

// namedCallback is the function an argument names where a list method takes
// one: `.map(String)`, `.filter(Boolean)`, `.map(Math.round)`. Anywhere else a
// function is no value and has to be called. name is "" when the argument is
// something else, an arrow function mostly, and the error is why the named
// member cannot be used. bound says which names are an arrow function's
// parameters, and so not the global.
//
// The evaluator and the check of an expression that has not run (Inspect)
// both ask here.
func namedCallback(call callNode, index int, bound func(string) bool) (name string, function builtinFunc, err error) {
	method, ok := call.callee.(memberNode)
	if !ok || index != 0 || !callbackMethods[method.name] {
		return "", builtinFunc{}, nil
	}
	switch named := call.args[index].(type) {
	case identNode:
		// $items and $fromAI read the run they are in, not an entry.
		if strings.HasPrefix(named.name, "$") || bound(named.name) {
			return "", builtinFunc{}, nil
		}
		if function, err = globalFunction(named.name); err != nil {
			return "", builtinFunc{}, nil
		}
		return named.name, function, nil
	case memberNode:
		owner, ok := named.object.(identNode)
		if !ok || bound(owner.name) {
			return "", builtinFunc{}, nil
		}
		namespace, ok := globals[owner.name].(namespaceValue)
		if !ok {
			return "", builtinFunc{}, nil
		}
		name = owner.name + "." + named.name
		function, err = namespace.function(named.name)
		if err == nil && function.bounds.max < 0 {
			// Math.max reads whatever it is given, and a list method gives it
			// the index and the whole list too: JavaScript answers NaN.
			err = fmt.Errorf("%s would also read the index and the list that %s() hands over; write %s instead",
				name, method.name, "(…) => "+name+"(…)")
		}
		return name, function, err
	}
	return "", builtinFunc{}, nil
}

func registerNamespaces() {
	namespace := func(owner, name string, bounds arity, call func(*evaluator, []any) (any, error)) {
		if namespaceFuncs[owner] == nil {
			namespaceFuncs[owner] = map[string]builtinFunc{}
		}
		namespaceFuncs[owner][name] = builtinFunc{bounds: bounds, call: call}
	}
	namespace("JSON", "stringify", arity{min: 1, max: 3}, func(e *evaluator, args []any) (any, error) {
		// JavaScript clamps the indent to ten: a number to at most ten
		// spaces, a string to its first ten characters. Repeating an
		// unclamped count panicked the worker on a large one.
		const maxIndent = 10
		indent := ""
		if len(args) > 2 && !isNullish(args[2]) {
			if text, ok := args[2].(string); ok {
				if runes := []rune(text); len(runes) > maxIndent {
					text = string(runes[:maxIndent])
				}
				indent = text
			} else if count, ok := indexOf(args[2]); ok && count > 0 {
				indent = strings.Repeat(" ", min(count, maxIndent))
			}
		}
		encoded, err := e.json(args[0], indent)
		if errors.Is(err, errNotJSON) {
			return nil, fmt.Errorf("JSON.stringify() cannot encode this value")
		}
		return encoded, err
	})
	namespace("JSON", "parse", fixed(1), func(e *evaluator, args []any) (any, error) {
		text, ok := args[0].(string)
		if !ok {
			return nil, fmt.Errorf("JSON.parse() needs text")
		}
		if err := e.holdParsed(text); err != nil {
			return nil, err
		}
		value, err := decodeJSON(text)
		if err != nil {
			return nil, fmt.Errorf("JSON.parse() could not read the text: %w", err)
		}
		return value, nil
	})
	namespace("Object", "keys", fixed(1), func(e *evaluator, args []any) (any, error) {
		keys, _, err := e.fieldsOf(args[0], "Object.keys")
		if err != nil {
			return nil, err
		}
		values := make([]any, len(keys))
		for index, key := range keys {
			values[index] = key
		}
		return values, nil
	})
	namespace("Object", "values", fixed(1), func(e *evaluator, args []any) (any, error) {
		keys, at, err := e.fieldsOf(args[0], "Object.values")
		if err != nil {
			return nil, err
		}
		values := make([]any, len(keys))
		for index := range keys {
			values[index] = at(index)
		}
		return values, nil
	})
	namespace("Object", "entries", fixed(1), func(e *evaluator, args []any) (any, error) {
		keys, at, err := e.fieldsOf(args[0], "Object.entries")
		if err != nil {
			return nil, err
		}
		if err := e.hold(times(len(keys), collectionSize+2*entrySize)); err != nil {
			return nil, err
		}
		values := make([]any, len(keys))
		for index, key := range keys {
			values[index] = []any{key, at(index)}
		}
		return values, nil
	})
	namespace("Object", "fromEntries", fixed(1), func(e *evaluator, args []any) (any, error) {
		list, err := needList(args[0], "Object.fromEntries")
		if err != nil {
			return nil, err
		}
		if err := e.charge(len(list) / 2); err != nil {
			return nil, err
		}
		if err := e.holdFields(len(list)); err != nil {
			return nil, err
		}
		object := make(map[string]any, len(list))
		for _, entry := range list {
			pair, ok := entry.([]any)
			if !ok || len(pair) != 2 {
				return nil, fmt.Errorf("Object.fromEntries() needs a list of key/value pairs")
			}
			key, err := e.text(pair[0])
			if err != nil {
				return nil, err
			}
			if err := e.scan(len(key), copyRate); err != nil {
				return nil, err
			}
			object[key] = pair[1]
		}
		return object, nil
	})
	namespace("Array", "isArray", fixed(1), func(_ *evaluator, args []any) (any, error) {
		_, isList := args[0].([]any)
		return isList, nil
	})
	namespace("Array", "from", oneOrTwo, func(e *evaluator, args []any) (any, error) {
		if len(args) > 1 && !IsUndefined(args[1]) {
			if _, err := needClosure(args[1], "Array.from"); err != nil {
				return nil, err
			}
		}
		var values []any
		switch typed := args[0].(type) {
		case []any:
			if err := e.charge(len(typed) / entryRate); err != nil {
				return nil, err
			}
			if err := e.holdList(len(typed)); err != nil {
				return nil, err
			}
			values = append([]any{}, typed...)
		case string:
			text, err := e.valid(typed)
			if err != nil {
				return nil, err
			}
			if values, err = e.characters(text, math.MaxInt); err != nil {
				return nil, err
			}
		default:
			return nil, fmt.Errorf("Array.from() needs a list or a string")
		}
		if len(args) > 1 && !IsUndefined(args[1]) {
			return methods["map"].apply(e, values, args[1:])
		}
		return values, nil
	})
	namespace("Number", "isInteger", fixed(1), func(_ *evaluator, args []any) (any, error) {
		number, ok := args[0].(float64)
		return ok && number == math.Trunc(number) && !math.IsInf(number, 0), nil
	})
	namespace("Number", "isFinite", fixed(1), func(_ *evaluator, args []any) (any, error) {
		number, ok := args[0].(float64)
		return ok && !math.IsInf(number, 0) && !math.IsNaN(number), nil
	})
	namespace("Number", "parseFloat", fixed(1), func(e *evaluator, args []any) (any, error) {
		return builtins["parseFloat"].call(e, args)
	})
	namespace("Number", "parseInt", oneOrTwo, func(e *evaluator, args []any) (any, error) {
		return builtins["parseInt"].call(e, args)
	})

	mathOne := func(name string, apply func(float64) float64) {
		namespace("Math", name, fixed(1), func(_ *evaluator, args []any) (any, error) {
			number, _ := toNumber(args[0])
			return apply(number), nil
		})
	}
	mathOne("abs", math.Abs)
	mathOne("ceil", math.Ceil)
	mathOne("floor", math.Floor)
	// JavaScript's Math.round is floor(x + 0.5), so a negative half goes up
	// towards zero: -2.5 is -2 where Go's math.Round gives -3.
	mathOne("round", roundedHalfUp)
	mathOne("trunc", math.Trunc)
	mathOne("sqrt", math.Sqrt)
	mathOne("cbrt", math.Cbrt)
	mathOne("sign", func(value float64) float64 {
		switch {
		case value > 0:
			return 1
		case value < 0:
			return -1
		default:
			return value
		}
	})
	mathOne("log", math.Log)
	mathOne("log2", math.Log2)
	mathOne("log10", math.Log10)
	mathOne("exp", math.Exp)
	mathOne("sin", math.Sin)
	mathOne("cos", math.Cos)
	mathOne("tan", math.Tan)
	for _, entry := range []struct {
		name  string
		apply func([]float64) float64
	}{
		{name: "min", apply: smallestOf},
		{name: "max", apply: largestOf},
	} {
		bounds := arity{min: 0, max: -1}
		entry := entry
		namespace("Math", entry.name, bounds, func(_ *evaluator, args []any) (any, error) {
			values := make([]float64, len(args))
			for index, argument := range args {
				values[index], _ = toNumber(argument)
			}
			return entry.apply(values), nil
		})
	}
	namespace("Math", "pow", fixed(2), func(_ *evaluator, args []any) (any, error) {
		base, _ := toNumber(args[0])
		exponent, _ := toNumber(args[1])
		return math.Pow(base, exponent), nil
	})
	namespace("Math", "hypot", anyArguments, func(_ *evaluator, args []any) (any, error) {
		total := 0.0
		for _, argument := range args {
			number, _ := toNumber(argument)
			total += number * number
		}
		return math.Sqrt(total), nil
	})
	namespaceProps["Math"] = map[string]any{"PI": math.Pi, "E": math.E}

	dateConstructor := func(name string, bounds arity, make func(*evaluator, []any) (dateValue, error)) {
		namespace("DateTime", name, bounds, func(e *evaluator, args []any) (any, error) {
			if err := e.charge(dateSteps); err != nil {
				return nil, err
			}
			value, err := make(e, args)
			if err != nil {
				return nil, err
			}
			return value, nil
		})
	}
	dateConstructor("now", fixed(0), func(e *evaluator, _ []any) (dateValue, error) {
		return dateValue{at: e.ctx.clock()}, nil
	})
	// from is a constructor that takes one value and then Luxon's options. What
	// it makes is on the workflow's clock, whatever offset the value named: the
	// hour of 02:30Z is 9 in a workflow in Jakarta.
	from := func(name string, read func(value any, options dateOptions) (at time.Time, ownOffset bool, err error)) {
		dateConstructor(name, oneOrTwo, func(e *evaluator, args []any) (dateValue, error) {
			options, err := dateOptionsAt(e, args, 1)
			if err != nil {
				return dateValue{}, fmt.Errorf("DateTime.%s(): %w", name, err)
			}
			at, ownOffset, err := read(args[0], options)
			if none := (*notADate)(nil); errors.As(err, &none) {
				// Something to ask .isValid, and an error anywhere else it goes.
				return dateValue{invalid: none}, nil
			}
			if err != nil {
				return dateValue{}, err
			}
			return options.date(at, ownOffset).inLocaleOf(args, 1)
		})
	}
	from("fromISO", func(value any, options dateOptions) (time.Time, bool, error) {
		text, ok := storedText(value).(string)
		if !ok {
			err := errors.New("DateTime.fromISO() needs an ISO string")
			if isNullish(value) {
				return time.Time{}, false, unparsable(err).invalid
			}
			return time.Time{}, false, err
		}
		at, ownOffset, err := isoDate(text, options.zone)
		if err != nil {
			err = unparsable(err).invalid
		}
		return at, ownOffset, err
	})
	from("fromMillis", func(value any, _ dateOptions) (time.Time, bool, error) {
		millis, ok := toCount(value)
		if !ok {
			return time.Time{}, false, fmt.Errorf("DateTime.fromMillis() needs milliseconds")
		}
		return time.UnixMilli(int64(millis)), false, nil
	})
	from("fromSeconds", func(value any, _ dateOptions) (time.Time, bool, error) {
		seconds, ok := toCount(value)
		if !ok {
			return time.Time{}, false, fmt.Errorf("DateTime.fromSeconds() needs seconds")
		}
		return time.UnixMilli(int64(math.Round(seconds * 1000))), false, nil
	})
	from("fromJSDate", func(value any, options dateOptions) (time.Time, bool, error) {
		date, err := parseDate(value, options.zone)
		return date.at, false, err
	})
	dateConstructor("fromFormat", arity{min: 2, max: 3}, func(e *evaluator, args []any) (dateValue, error) {
		options, err := dateOptionsAt(e, args, 2)
		if err != nil {
			return dateValue{}, fmt.Errorf("DateTime.fromFormat(): %w", err)
		}
		text, err := e.argument(args[0])
		if err != nil {
			return dateValue{}, err
		}
		pattern, err := e.argument(args[1])
		if err != nil {
			return dateValue{}, err
		}
		date, err := fromFormat(e, text, pattern, options)
		if errors.Is(err, errDateRead) {
			return unparsable(err), nil
		}
		if err != nil {
			return date, err
		}
		return date.inLocaleOf(args, 2)
	})
}

func smallestOf(values []float64) float64 {
	if len(values) == 0 {
		return math.Inf(1)
	}
	smallest := values[0]
	for _, value := range values[1:] {
		if value < smallest {
			smallest = value
		}
	}
	return smallest
}

func largestOf(values []float64) float64 {
	if len(values) == 0 {
		return math.Inf(-1)
	}
	largest := values[0]
	for _, value := range values[1:] {
		if value > largest {
			largest = value
		}
	}
	return largest
}

func isDigitInRadix(char byte, radix int) bool {
	switch {
	case char >= '0' && char <= '9':
		return int(char-'0') < radix
	case char >= 'a' && char <= 'z':
		return int(char-'a')+10 < radix
	case char >= 'A' && char <= 'Z':
		return int(char-'A')+10 < radix
	default:
		return false
	}
}

// fieldsOf is the names Object.keys, values and entries read of a value, in their
// order, and what each one holds.
//
// A list's are its positions, which is what a workflow that walks
// `Object.keys($json.rows)` expects. An object's are sorted: a JSON object has no
// order of its own, and sorted is the stable choice.
func (e *evaluator) fieldsOf(value any, name string) (keys []string, at func(int) any, err error) {
	count := 0
	switch typed := value.(type) {
	case []any, map[string]any:
		count = entries(value)
	case envSource:
		count = len(typed)
	default:
		return nil, nil, fmt.Errorf("%s() needs an object", name)
	}
	if err := e.charge(count / 2); err != nil {
		return nil, nil, err
	}
	if err := e.hold(collectionSize + times(count, entrySize+textHeader)); err != nil {
		return nil, nil, err
	}
	var object map[string]any
	switch typed := value.(type) {
	case []any:
		keys = make([]string, len(typed))
		for index := range typed {
			keys[index] = strconv.Itoa(index)
		}
		return keys, func(index int) any { return typed[index] }, nil
	case map[string]any:
		object = members(typed)
	case envSource:
		object = fieldsOfEnv(typed)
	}
	// To sort them is to compare each about as often as their number has digits.
	length := 0
	for key := range object {
		length += len(key)
	}
	if err := e.scan(times(length, 1+bits.Len(uint(count))), copyRate); err != nil {
		return nil, nil, err
	}
	keys = sortedMapKeys(object)
	return keys, func(index int) any { return object[keys[index]] }, nil
}

func sortedMapKeys(object map[string]any) []string {
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	return sortedStrings(keys)
}

// checkArity refuses a call that cannot be right before anything runs.
//
// A name that is not on any list is refused here rather than at evaluation, so
// a workflow that names a function this runtime does not have fails at save
// time — and the safety property that `$json.name.exec("rm -rf /")` cannot be
// written at all is preserved by the same check.
func checkArity(name string, args []node) error {
	if name == "" {
		return nil
	}
	count := len(args)
	if entry, found := methods[name]; found {
		return entry.bounds.check(name, count)
	}
	if entry, found := builtins[name]; found {
		return entry.bounds.check(name, count)
	}
	for _, members := range namespaceFuncs {
		if entry, found := members[name]; found {
			return entry.bounds.check(name, count)
		}
	}
	return fmt.Errorf("expression calls %s(), which is not an allowed function", name)
}

func callName(callee node) string {
	switch typed := callee.(type) {
	case memberNode:
		return typed.name
	case identNode:
		return typed.name
	default:
		return ""
	}
}

// encodeComponent is JavaScript's encodeURIComponent: unreserved characters
// pass through, everything else becomes UTF-8 percent escapes.
func (e *evaluator) encodeComponent(text, unreserved string) (string, error) {
	escaped := 0
	for index := 0; index < len(text); index++ {
		if !isUnreservedByte(text[index], unreserved) {
			escaped++
		}
	}
	if escaped == 0 {
		return text, nil
	}
	if err := e.scan(len(text)+3*escaped, convertRate); err != nil {
		return "", err
	}
	if err := e.holdText(len(text) + 2*escaped); err != nil {
		return "", err
	}
	const digits = "0123456789ABCDEF"
	var encoded strings.Builder
	encoded.Grow(len(text) + 2*escaped)
	for index := 0; index < len(text); index++ {
		char := text[index]
		if isUnreservedByte(char, unreserved) {
			encoded.WriteByte(char)
			continue
		}
		encoded.WriteByte('%')
		encoded.WriteByte(digits[char>>4])
		encoded.WriteByte(digits[char&15])
	}
	return encoded.String(), nil
}

func isUnreservedByte(char byte, unreserved string) bool {
	if char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' {
		return true
	}
	return strings.IndexByte(unreserved, char) >= 0
}

// decodeComponent undoes percent escapes, and is false where a `%` begins none.
func decodeComponent(text string) (string, bool) {
	var builder strings.Builder
	builder.Grow(len(text))
	for index := 0; index < len(text); index++ {
		if text[index] != '%' {
			builder.WriteByte(text[index])
			continue
		}
		if index+2 >= len(text) || !isDigitInRadix(text[index+1], 16) || !isDigitInRadix(text[index+2], 16) {
			return "", false
		}
		value, _ := strconv.ParseUint(text[index+1:index+3], 16, 8)
		builder.WriteByte(byte(value))
		index += 2
	}
	return builder.String(), true
}

// holdParsed counts what JSON text becomes, by the characters that begin a list,
// an object or one more value in them, and its texts at their length. A text that
// holds those characters itself only counts for more than it is.
func (e *evaluator) holdParsed(text string) error {
	lists, objects := strings.Count(text, "["), strings.Count(text, "{")
	fields, others := strings.Count(text, ":"), strings.Count(text, ",")
	if err := e.charge((lists + objects + fields + others) / 2); err != nil {
		return err
	}
	if err := e.holdText(len(text)); err != nil {
		return err
	}
	// A comma stands between two fields or between two entries, and an entry is
	// the smaller one.
	others = max(others-fields, 0) + lists + objects
	return e.hold(times(lists+objects, collectionSize) + times(fields, fieldSize) + times(others, entrySize))
}

// decodeJSON reads JSON text, keeping numbers as float64 so an expression
// cannot tell a parsed number from a literal one.
func decodeJSON(text string) (any, error) {
	var value any
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		return nil, err
	}
	return value, nil
}

func roundedHalfUp(value float64) float64 {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return value
	}
	// Not the floor of value + 0.5, which is another number above 2^52.
	whole := math.Floor(value)
	if value-whole >= 0.5 {
		whole++
	}
	return whole
}
