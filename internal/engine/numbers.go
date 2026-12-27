package engine

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strconv"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/plainjson"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// maxExactInteger is the largest integer a JSON number, which is a float64
// everywhere an item is read, still tells from its neighbours: 2^53.
const maxExactInteger = 1 << 53

// jsonNumbers gives every whole number a node produced the one type numbers
// have inside an item, float64.
//
// Items are JSON, and everything that reads one (expressions, conditions, the
// nodes after it) knows the types JSON decodes to. A database driver answers
// with int64, and until the item had been through JSON `{{ $json.qty * 2 }}`
// was not a number and `{{ $json.id > 0 }}` was false, in the run and not in
// the trace of it. It is settled here, once, because an executor cannot be
// expected to know.
//
// An integer past 2^53 keeps its type: as a float64 it would silently become
// another number, and one that is only passed along, an ID of another system,
// must arrive as it was.
//
// The maps are the node's own answer and are changed in place, and only where
// there is something to change: most output has nothing to settle.
func jsonNumbers(output workflow.NodeOutput) {
	for _, items := range output {
		for _, item := range items {
			settleNumbers(item.JSON)
		}
	}
}

func settleNumbers(value any) {
	switch typed := value.(type) {
	case map[string]any:
		for key, entry := range typed {
			if number, whole := jsonNumber(entry); whole {
				typed[key] = number
			} else {
				settleNumbers(entry)
			}
		}
	case []any:
		for index, entry := range typed {
			if number, whole := jsonNumber(entry); whole {
				typed[index] = number
			} else {
				settleNumbers(entry)
			}
		}
	}
}

// jsonNumber converts a Go integer that a float64 holds exactly.
func jsonNumber(value any) (float64, bool) {
	var number int64
	switch typed := value.(type) {
	case int64:
		number = typed
	case int32:
		number = int64(typed)
	case int:
		number = int64(typed)
	case uint32:
		number = int64(typed)
	case uint64:
		if typed > maxExactInteger {
			return 0, false
		}
		number = int64(typed)
	default:
		return 0, false
	}
	if number > maxExactInteger || number < -maxExactInteger {
		return 0, false
	}
	return float64(number), true
}

// decodeItems is json.Unmarshal for what a run stored of its items: an integer
// past 2^53 comes back as the integer it was. Everything else is what
// json.Unmarshal makes of it.
func decodeItems(raw []byte, into any) error {
	if !hasLongNumber(raw) {
		if data, one := into.(*map[string]any); one && *data == nil {
			value, err := plainjson.Unmarshal(raw)
			if fields, ok := value.(map[string]any); ok && err == nil {
				*data = fields
				return nil
			}
		}
		return json.Unmarshal(raw, into)
	}
	// A decoder reads one value and does not mind what follows it.
	if !json.Valid(raw) {
		return json.Unmarshal(raw, into)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(into); err != nil {
		return err
	}
	return settleDecoded(reflect.ValueOf(into))
}

// hasLongNumber reports whether there are 16 digits in a row, as many as the
// smallest integer has that a float64 does not hold.
func hasLongNumber(raw []byte) bool {
	digits := 0
	for _, char := range raw {
		if char < '0' || char > '9' {
			digits = 0
		} else if digits++; digits == 16 {
			return true
		}
	}
	return false
}

// settleDecoded gives every json.Number held as any its number.
func settleDecoded(value reflect.Value) error {
	switch value.Kind() {
	case reflect.Pointer:
		if !value.IsNil() {
			return settleDecoded(value.Elem())
		}
	case reflect.Struct:
		for index := range value.NumField() {
			if value.Type().Field(index).IsExported() {
				if err := settleDecoded(value.Field(index)); err != nil {
					return err
				}
			}
		}
	case reflect.Slice:
		if value.Type().Elem().Kind() == reflect.Uint8 {
			return nil
		}
		for index := range value.Len() {
			if err := settleDecoded(value.Index(index)); err != nil {
				return err
			}
		}
	case reflect.Map:
		for entries := value.MapRange(); entries.Next(); {
			// An entry of a map can't be changed in place.
			entry := reflect.New(value.Type().Elem()).Elem()
			entry.Set(entries.Value())
			if err := settleDecoded(entry); err != nil {
				return err
			}
			value.SetMapIndex(entries.Key(), entry)
		}
	case reflect.Interface:
		if value.IsNil() {
			return nil
		}
		if number, is := value.Interface().(json.Number); is {
			settled, err := decodedNumber(number.String())
			if err != nil {
				return err
			}
			value.Set(reflect.ValueOf(settled))
			return nil
		}
		return settleDecoded(value.Elem())
	}
	return nil
}

// decodedNumber is a float64, unless a float64 would be written with other
// digits: then it was an integer that jsonNumbers had left alone.
func decodedNumber(text string) (any, error) {
	number, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return nil, err
	}
	if strings.ContainsAny(text, ".eE") || strconv.FormatFloat(number, 'f', -1, 64) == text {
		return number, nil
	}
	if whole, err := strconv.ParseInt(text, 10, 64); err == nil {
		return whole, nil
	}
	if whole, err := strconv.ParseUint(text, 10, 64); err == nil {
		return whole, nil
	}
	return number, nil
}
