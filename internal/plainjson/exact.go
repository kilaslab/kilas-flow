package plainjson

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
)

// Texts reads one text after another, such as those of a column. What names and short
// texts they share is there once, as it is within one of them.
type Texts struct{ names map[string]any }

// UnmarshalExact is Unmarshal, but an integer that a float64 does not hold exactly
// stays the integer it is: an int64, or a uint64 past that. An ID of another system
// has to go through a workflow as it was.
func (texts *Texts) UnmarshalExact(text []byte) (any, error) {
	if !HasLongNumber(text) {
		if texts.names == nil {
			texts.names = map[string]any{}
		}
		if value, ok := read(text, ordinaryDepth, texts.names); ok {
			return value, nil
		}
		return Unmarshal(text)
	}
	// A decoder reads one value and does not mind what follows it.
	if !json.Valid(text) {
		return Unmarshal(text)
	}
	decoder := json.NewDecoder(bytes.NewReader(text))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	return settled(value)
}

// settled gives every json.Number its Number.
func settled(value any) (any, error) {
	var err error
	switch typed := value.(type) {
	case json.Number:
		return Number(typed.String())
	case map[string]any:
		for name, entry := range typed {
			if typed[name], err = settled(entry); err != nil {
				return nil, err
			}
		}
	case []any:
		for index, entry := range typed {
			if typed[index], err = settled(entry); err != nil {
				return nil, err
			}
		}
	}
	return value, nil
}

// HasLongNumber reports whether there are 16 digits in a row, as many as the
// smallest integer has that a float64 does not hold.
func HasLongNumber(text []byte) bool {
	digits := 0
	for _, char := range text {
		if char < '0' || char > '9' {
			digits = 0
		} else if digits++; digits == 16 {
			return true
		}
	}
	return false
}

// Number is a number of a JSON text: a float64, unless it is an integer that a
// float64 would be written with other digits than.
func Number(text string) (any, error) {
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
