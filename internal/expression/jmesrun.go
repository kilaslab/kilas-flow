package expression

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"math/bits"
	"slices"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// Running a query that jmespath.go has read. Each part that is asked counts as a
// step, and what is made on the way as memory, like everything else here.

// jmesPath is $jmespath(data, query).
func (e *evaluator) jmesPath(data any, query string) (any, error) {
	if err := e.charge(20 + len(query)/2); err != nil {
		return nil, err
	}
	if len(query) <= maxQuery {
		if err := e.hold(16 * len(query)); err != nil {
			return nil, err
		}
	}
	kept := e.keep()
	if kept.query == nil || kept.queryText != query {
		tree, err := parseQuery(query)
		if err != nil {
			return nil, err
		}
		kept.query, kept.queryText = tree, query
	}
	value, err := e.query(kept.query, data)
	if err != nil {
		return nil, err
	}
	if _, isRef := value.(*queryNode); isRef {
		return nil, fmt.Errorf("$jmespath(): &… is for a function such as sort_by")
	}
	return value, nil
}

// JMESPath answers a query for a caller that is no expression, within what an
// expression may use. done ends it early.
func JMESPath(data any, query string, done <-chan struct{}) (any, error) {
	all := newEvaluation(&Context{Done: done})
	all.engine = evaluator{ctx: &all.ctx}
	defer all.leave()
	value, err := all.engine.jmesPath(data, query)
	if err != nil {
		return nil, err
	}
	if err := all.engine.checkResult(value); err != nil {
		return nil, err
	}
	return value, nil
}

// JMESPathJSON is JMESPath for a script, which hands its data over as JSON and
// reads the answer as JSON. Unlike the item of an expression the data is made for
// the query, so it has a limit too: that of a value an expression hands back.
func JMESPathJSON(data, query string, done <-chan struct{}) (string, error) {
	all := newEvaluation(&Context{Done: done})
	all.engine = evaluator{ctx: &all.ctx}
	defer all.leave()
	share := server()
	unpacked := runmemory.Unpacked(data)
	if unpacked > int64(share.value()) {
		return "", fmt.Errorf("$jmespath(): the data takes more than %d MiB; query a part of it", share.value()>>20)
	}
	if unpacked > int64(share.small) {
		if err := all.engine.place(share); err != nil {
			return "", err
		}
	}
	var value any
	if err := json.Unmarshal([]byte(data), &value); err != nil {
		return "", fmt.Errorf("$jmespath(): %w", err)
	}
	if err := all.engine.look(); err != nil {
		return "", err
	}
	answer, err := all.engine.jmesPath(value, query)
	if err != nil {
		return "", err
	}
	return all.engine.json(answer, "")
}

// query runs one part of a query on a value.
func (e *evaluator) query(query *queryNode, value any) (any, error) {
	if err := e.charge(1); err != nil {
		return nil, err
	}
	switch query.kind {
	case queryCurrent:
		return plainForQuery(value), nil
	case queryLiteral:
		return query.value, nil
	case queryRef:
		return query, nil
	case queryField:
		object, _ := value.(map[string]any)
		found, _ := member(object, query.name)
		return plainForQuery(found), nil
	case queryIndex:
		list, _ := value.([]any)
		index := query.index
		if index < 0 {
			index += len(list)
		}
		if index < 0 || index >= len(list) {
			return nil, nil
		}
		return plainForQuery(list[index]), nil
	case querySlice:
		list, isList := value.([]any)
		if !isList {
			return nil, nil
		}
		return e.querySliceOf(list, query.slice)
	case queryChain, queryPipe:
		left, err := e.query(query.left, value)
		if err != nil || left == nil && query.kind == queryChain {
			return nil, err
		}
		return e.query(query.right, left)
	case queryList, queryValues, queryFilter, queryFlatten:
		return e.projected(query, value)
	case queryOr, queryAnd:
		left, err := e.query(query.left, value)
		if err != nil || queryTrue(left) == (query.kind == queryOr) {
			return left, err
		}
		return e.query(query.right, value)
	case queryNot:
		of, err := e.query(query.left, value)
		return !queryTrue(of), err
	case queryCompare:
		left, err := e.query(query.left, value)
		if err != nil {
			return nil, err
		}
		right, err := e.query(query.right, value)
		if err != nil {
			return nil, err
		}
		return e.queryCompares(query.name, left, right)
	case queryMany:
		if value == nil {
			return nil, nil
		}
		return e.askEach(query.parts, value)
	case queryObject:
		if value == nil {
			return nil, nil
		}
		if err := e.holdFields(len(query.parts)); err != nil {
			return nil, err
		}
		object := make(map[string]any, len(query.parts))
		for index, part := range query.parts {
			made, err := e.query(part, value)
			if err != nil {
				return nil, err
			}
			object[query.names[index]] = made
		}
		return object, nil
	default:
		args, err := e.askEach(query.parts, value)
		if err != nil {
			return nil, err
		}
		return queryFunctions[query.name].call(e, args)
	}
}

func (e *evaluator) askEach(parts []*queryNode, value any) ([]any, error) {
	if err := e.holdList(len(parts)); err != nil {
		return nil, err
	}
	values := make([]any, len(parts))
	for index, part := range parts {
		var err error
		if values[index], err = e.query(part, value); err != nil {
			return nil, err
		}
	}
	return values, nil
}

// projected asks the right side of every entry of the left one, and leaves out
// what is null.
func (e *evaluator) projected(query *queryNode, value any) (any, error) {
	left, err := e.query(query.left, value)
	if err != nil {
		return nil, err
	}
	var list []any
	if query.kind == queryValues {
		object, isObject := left.(map[string]any)
		if !isObject {
			return nil, nil
		}
		_, at, err := e.fieldsOf(object, "$jmespath")
		if err != nil {
			return nil, err
		}
		if err := e.holdList(len(object)); err != nil {
			return nil, err
		}
		list = make([]any, entries(members(object)))
		for index := range list {
			list[index] = at(index)
		}
	} else {
		var isList bool
		if list, isList = left.([]any); !isList {
			return nil, nil
		}
	}
	if query.kind == queryFlatten {
		flat, err := e.flatten(list)
		if err != nil {
			return nil, err
		}
		list, _ = flat.([]any)
	}
	if err := e.holdList(len(list)); err != nil {
		return nil, err
	}
	answers := make([]any, 0, len(list))
	for _, entry := range list {
		entry = plainForQuery(entry)
		if query.kind == queryFilter {
			keep, err := e.query(query.condition, entry)
			if err != nil {
				return nil, err
			}
			if !queryTrue(keep) {
				continue
			}
		}
		answer, err := e.query(query.right, entry)
		if err != nil {
			return nil, err
		}
		if answer != nil {
			answers = append(answers, answer)
		}
	}
	return answers, nil
}

// plainForQuery is a value as JSON has it: nothing is null, and a date is its text.
func plainForQuery(value any) any {
	switch typed := value.(type) {
	case undefinedValue:
		return nil
	case dateValue:
		if typed.invalid != nil {
			return nil
		}
		return typed.String()
	case time.Time:
		return storedText(typed)
	case int, int64:
		number, _ := numberValue(typed)
		return number
	case *jsDate:
		return typed.json()
	case *duration, *interval:
		return jsString(typed)
	case inputSource:
		return typed.plain()
	}
	return value
}

// queryTrue is JMESPath's truth: nothing, false, and what is empty are not true.
// The number 0 is.
func queryTrue(value any) bool {
	if truth, isBool := value.(bool); isBool {
		return truth
	}
	return !isEmptyValue(value)
}

func (e *evaluator) querySliceOf(list []any, slice [3]*int) (any, error) {
	step := 1
	if slice[2] != nil {
		step = *slice[2]
	}
	if step == 0 {
		return nil, fmt.Errorf("$jmespath(): a slice cannot have the step 0")
	}
	bound := func(given *int, otherwise, least, most int) int {
		if given == nil {
			return otherwise
		}
		at := *given
		if at < 0 {
			at += len(list)
		}
		return max(least, min(most, at))
	}
	var start, stop int
	if step > 0 {
		start, stop = bound(slice[0], 0, 0, len(list)), bound(slice[1], len(list), 0, len(list))
	} else {
		start, stop = bound(slice[0], len(list)-1, -1, len(list)-1), bound(slice[1], -1, -1, len(list)-1)
	}
	// A step longer than the list takes one entry, whatever its size.
	step = max(-len(list)-1, min(len(list)+1, step))
	count := 0
	if step > 0 && stop > start {
		count = (stop-start-1)/step + 1
	} else if step < 0 && stop < start {
		count = (start-stop-1)/-step + 1
	}
	if err := e.charge(count / entryRate); err != nil {
		return nil, err
	}
	if err := e.holdList(count); err != nil {
		return nil, err
	}
	cut := make([]any, count)
	for index := range cut {
		cut[index] = list[start+index*step]
	}
	return cut, nil
}

func (e *evaluator) queryCompares(operator string, left, right any) (any, error) {
	if operator == "==" || operator == "!=" {
		same, err := e.holdsTheSame(left, right, 0)
		return same == (operator == "=="), err
	}
	_, leftIsNumber := left.(float64)
	_, rightIsNumber := right.(float64)
	_, leftIsText := left.(string)
	_, rightIsText := right.(string)
	if leftIsNumber && rightIsNumber || leftIsText && rightIsText {
		// The order of texts is not in the specification. It is how dates are
		// compared in most queries.
		return compare(operator, left, right), e.scanComparison(left, right)
	}
	return nil, nil
}

// holdsTheSame is whether two values of JSON are the same through and through.
func (e *evaluator) holdsTheSame(left, right any, depth int) (bool, error) {
	if depth > maxValueDepth {
		return false, errValueDepth
	}
	if err := e.charge(1); err != nil {
		return false, err
	}
	left, right = plainForQuery(left), plainForQuery(right)
	switch typed := left.(type) {
	case []any:
		other, isList := right.([]any)
		if !isList || len(typed) != len(other) {
			return false, nil
		}
		for index, entry := range typed {
			if same, err := e.holdsTheSame(entry, other[index], depth+1); !same || err != nil {
				return false, err
			}
		}
		return true, nil
	case map[string]any:
		other, isObject := right.(map[string]any)
		if !isObject {
			return false, nil
		}
		typed, other = members(typed), members(other)
		if len(typed) != len(other) {
			return false, nil
		}
		for name, entry := range typed {
			if err := e.scan(len(name), copyRate); err != nil {
				return false, err
			}
			against, found := other[name]
			if !found {
				return false, nil
			}
			if same, err := e.holdsTheSame(entry, against, depth+1); !same || err != nil {
				return false, err
			}
		}
		return true, nil
	}
	return e.sameEntry(left, right)
}

// queryType is the name JMESPath has for what a value is.
func queryType(value any) string {
	switch value.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case float64:
		return "number"
	case bool:
		return "boolean"
	case []any:
		return "array"
	case *queryNode:
		return "expression"
	default:
		return "object"
	}
}

type queryFunction struct {
	bounds arity
	call   func(*evaluator, []any) (any, error)
}

// queryFunctions are the functions of a query, by their names.
var queryFunctions map[string]queryFunction

func init() {
	queryFunctions = map[string]queryFunction{}
	// define takes the types of the arguments. The last counts for all that
	// follow where there may be any number.
	define := func(name string, types []string, bounds arity, call func(*evaluator, []any) (any, error)) {
		queryFunctions[name] = queryFunction{bounds, func(e *evaluator, args []any) (any, error) {
			for index, argument := range args {
				wanted, is := types[min(index, len(types)-1)], queryType(argument)
				if wanted != "any" && !slices.Contains(strings.Split(wanted, "|"), is) || wanted == "any" && is == "expression" {
					return nil, fmt.Errorf("$jmespath(): %s() needs %s as argument %d, not %s", name, strings.ReplaceAll(wanted, "|", " or "), index+1, is)
				}
				length := entries(argument)
				if text, isText := argument.(string); isText {
					length = len(text) / convertRate
				}
				if err := e.charge(length); err != nil {
					return nil, err
				}
			}
			return call(e, args)
		}}
	}
	one := func(name, of string, call func(*evaluator, any) (any, error)) {
		define(name, []string{of}, fixed(1), func(e *evaluator, args []any) (any, error) { return call(e, args[0]) })
	}
	for name, round := range map[string]func(float64) float64{"abs": math.Abs, "ceil": math.Ceil, "floor": math.Floor} {
		one(name, "number", func(_ *evaluator, value any) (any, error) { return round(value.(float64)), nil })
	}
	one("length", "string|array|object", func(e *evaluator, value any) (any, error) {
		switch typed := value.(type) {
		case string:
			return e.length(typed)
		case map[string]any:
			return float64(len(members(typed))), nil
		}
		return float64(entries(value)), nil
	})
	for name, function := range map[string]string{"keys": "keys", "values": "values"} {
		one(name, "object", func(e *evaluator, value any) (any, error) {
			return namespaceFuncs["Object"][function].call(e, []any{value})
		})
	}
	one("type", "any", func(_ *evaluator, value any) (any, error) { return queryType(value), nil })
	one("to_array", "any", func(e *evaluator, value any) (any, error) {
		if list, isList := value.([]any); isList {
			return list, nil
		}
		return []any{value}, e.holdList(1)
	})
	one("to_string", "any", func(e *evaluator, value any) (any, error) {
		if text, isText := value.(string); isText {
			return text, nil
		}
		return e.json(value, "")
	})
	one("to_number", "any", func(e *evaluator, value any) (any, error) {
		switch typed := value.(type) {
		case float64:
			return typed, nil
		case string:
			number, err := e.number(typed)
			if err != nil || math.IsNaN(number) || strings.TrimSpace(typed) == "" {
				return nil, err
			}
			return number, nil
		}
		return nil, nil
	})
	one("reverse", "string|array", func(e *evaluator, value any) (any, error) {
		text, isText := value.(string)
		if !isText {
			return methods["reverse"].apply(e, value, nil)
		}
		if err := e.scan(2*len(text), convertRate); err != nil {
			return nil, err
		}
		if err := e.holdText(5 * len(text)); err != nil {
			return nil, err
		}
		runes := []rune(text)
		slices.Reverse(runes)
		return string(runes), nil
	})
	define("not_null", []string{"any"}, arity{min: 1, max: -1}, func(_ *evaluator, args []any) (any, error) {
		for _, argument := range args {
			if argument != nil {
				return argument, nil
			}
		}
		return nil, nil
	})
	define("contains", []string{"string|array", "any"}, fixed(2), func(e *evaluator, args []any) (any, error) {
		if text, isText := args[0].(string); isText {
			wanted, isText := args[1].(string)
			if !isText {
				return false, nil
			}
			at, err := e.search(text, wanted, strings.Index)
			return at >= 0, err
		}
		for _, entry := range args[0].([]any) {
			if same, err := e.holdsTheSame(entry, args[1], 0); same || err != nil {
				return same, err
			}
		}
		return false, nil
	})
	for name, has := range map[string]func(text, part string) bool{"starts_with": strings.HasPrefix, "ends_with": strings.HasSuffix} {
		define(name, []string{"string", "string"}, fixed(2), func(_ *evaluator, args []any) (any, error) {
			return has(args[0].(string), args[1].(string)), nil
		})
	}
	define("join", []string{"string", "array"}, fixed(2), func(e *evaluator, args []any) (any, error) {
		for _, entry := range args[1].([]any) {
			if is := queryType(plainForQuery(entry)); is != "string" {
				return nil, fmt.Errorf("$jmespath(): join() needs a list of strings, and there is %s in it", is)
			}
		}
		return e.joinedList(args[1].([]any), args[0].(string))
	})
	define("merge", []string{"object"}, arity{min: 1, max: -1}, func(e *evaluator, args []any) (any, error) {
		return merge(e, args[0], args[1:])
	})
	define("map", []string{"expression", "array"}, fixed(2), func(e *evaluator, args []any) (any, error) {
		return e.askOfEach(args[0].(*queryNode), args[1].([]any))
	})
	for name, total := range map[string]func([]float64) float64{"sum": sumOf, "avg": averageOf} {
		one(name, "array", func(e *evaluator, value any) (any, error) {
			numbers := make([]float64, 0, len(value.([]any)))
			for _, entry := range value.([]any) {
				number, isNumber := plainForQuery(entry).(float64)
				if !isNumber {
					return nil, fmt.Errorf("$jmespath(): %s() needs a list of numbers, and there is %s in it", name, queryType(plainForQuery(entry)))
				}
				numbers = append(numbers, number)
			}
			if name == "avg" && len(numbers) == 0 {
				return nil, nil
			}
			return total(numbers), nil
		})
	}
	// sort, max and min, of the entries themselves or by what is asked of each.
	for _, name := range []string{"sort", "max", "min"} {
		pick := func(e *evaluator, list, keys []any, function string) (any, error) {
			order, err := e.queryOrder(keys, function, function == "sort" || function == "sort_by")
			if err != nil || order == nil {
				return nil, err
			}
			if name == "sort" {
				if err := e.holdList(len(list)); err != nil {
					return nil, err
				}
				sorted := make([]any, len(list))
				for index, at := range order {
					sorted[index] = plainForQuery(list[at])
				}
				return sorted, nil
			}
			if len(order) == 0 {
				return nil, nil
			}
			if name == "max" {
				return plainForQuery(list[order[1]]), nil
			}
			return plainForQuery(list[order[0]]), nil
		}
		one(name, "array", func(e *evaluator, value any) (any, error) { return pick(e, value.([]any), value.([]any), name) })
		define(name+"_by", []string{"array", "expression"}, fixed(2), func(e *evaluator, args []any) (any, error) {
			list := args[0].([]any)
			keys, err := e.askOfEach(args[1].(*queryNode), list)
			if err != nil {
				return nil, err
			}
			return pick(e, list, keys, name+"_by")
		})
	}
}

// askOfEach is what &… answers for each entry, null too.
func (e *evaluator) askOfEach(query *queryNode, list []any) ([]any, error) {
	if err := e.holdList(len(list)); err != nil {
		return nil, err
	}
	answers := make([]any, len(list))
	for index, entry := range list {
		answer, err := e.query(query.left, plainForQuery(entry))
		if err != nil {
			return nil, err
		}
		answers[index] = answer
	}
	return answers, nil
}

// queryOrder is the places of the keys in their order, or only the place of the
// least and the greatest of them. The keys are all numbers, or all texts.
func (e *evaluator) queryOrder(keys []any, function string, whole bool) ([]int, error) {
	if len(keys) == 0 {
		return []int{}, nil
	}
	kind, length := "", 0
	plain := make([]any, len(keys))
	if err := e.holdList(2 * len(keys)); err != nil {
		return nil, err
	}
	for index, key := range keys {
		key = plainForQuery(key)
		is := queryType(key)
		if is != "string" && is != "number" || kind != "" && kind != is {
			return nil, fmt.Errorf("$jmespath(): %s() needs numbers alone or strings alone, and there is %s among them", function, is)
		}
		kind, plain[index] = is, key
		length += textLength(key)
	}
	compares := func(left, right int) int {
		if text, isText := plain[left].(string); isText {
			return strings.Compare(text, plain[right].(string))
		}
		return cmp.Compare(plain[left].(float64), plain[right].(float64))
	}
	rounds := 2
	if whole {
		rounds = bits.Len(uint(len(keys)))
	}
	if err := e.charge(rounds * (len(keys)/entryRate + length/copyRate)); err != nil {
		return nil, err
	}
	if !whole {
		least, greatest := 0, 0
		for index := range plain {
			if compares(index, least) < 0 {
				least = index
			}
			if compares(index, greatest) > 0 {
				greatest = index
			}
		}
		return []int{least, greatest}, nil
	}
	order := make([]int, len(keys))
	for index := range order {
		order[index] = index
	}
	slices.SortStableFunc(order, compares)
	return order, nil
}
