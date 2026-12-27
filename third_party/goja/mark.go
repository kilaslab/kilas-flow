package goja

import (
	"math"

	"github.com/dop251/goja/unistring"
)

// MarkElements marks each object in a plain array with its index, and the object
// it has as the property name with the same. Scripts can't see a mark, copies don't
// have it, and unlike an entry in a Map it keeps nothing in memory. It answers false,
// and may have marked some, where one of them isn't an ordinary object.
func MarkElements(value Value, name string) bool {
	object, ok := value.(*Object)
	if !ok {
		return false
	}
	array, ok := object.self.(*arrayObject)
	if !ok || len(array.values) >= math.MaxInt32 {
		return false
	}
	property := unistring.NewFromString(name)
	for index, element := range array.values {
		if !setMark(element, index) || !setMark(plainProperty(element, property), index) {
			return false
		}
	}
	return true
}

// Marked is what MarkElements marked the value with, or -1.
func Marked(value Value) int {
	if object, ok := value.(*Object); ok {
		if plain, ok := object.self.(*baseObject); ok {
			return int(plain.mark) - 1
		}
	}
	return -1
}

func plainProperty(value Value, name unistring.String) Value {
	if object, ok := value.(*Object); ok {
		if plain, ok := object.self.(*baseObject); ok {
			return plain.values.at(name)
		}
	}
	return nil
}

func setMark(value Value, index int) bool {
	object, ok := value.(*Object)
	if !ok {
		return false
	}
	plain, ok := object.self.(*baseObject)
	if ok && plain.mark == 0 {
		plain.mark = int32(index) + 1
	}
	return ok
}
