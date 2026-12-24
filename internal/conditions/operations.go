package conditions

import "errors"

// errUnsupported is what an operation its value type does not have ends with.
var errUnsupported = errors.New("is not supported")

// Operations lists the operations of each value type, for a reader that has to
// be told them: an agent writing a condition by hand has no menu to pick from.
// TestOperationsAreTheOnesMatchRuns holds the list to what Match runs.
func Operations() map[ValueType][]string {
	return map[ValueType][]string{
		TypeString: {
			"exists", "notExists", "empty", "notEmpty", "equals", "notEquals", "contains", "notContains",
			"startsWith", "notStartsWith", "endsWith", "notEndsWith", "regex", "notRegex",
		},
		TypeNumber:   {"exists", "notExists", "empty", "notEmpty", "equals", "notEquals", "gt", "lt", "gte", "lte"},
		TypeBoolean:  {"exists", "notExists", "empty", "notEmpty", "true", "false", "equals", "notEquals"},
		TypeDateTime: {"exists", "notExists", "empty", "notEmpty", "equals", "notEquals", "after", "before", "afterOrEquals", "beforeOrEquals"},
		TypeArray: {
			"exists", "notExists", "empty", "notEmpty", "contains", "notContains",
			"lengthEquals", "lengthNotEquals", "lengthGt", "lengthLt", "lengthGte", "lengthLte",
		},
		TypeObject: {"exists", "notExists", "empty", "notEmpty"},
	}
}

// Supported says whether Match has this operator at all, older spellings that
// Operations leaves out included.
func Supported(operator Operator) bool {
	sample := map[ValueType]any{
		TypeString: "a", TypeNumber: 1.0, TypeBoolean: true, TypeDateTime: "2026-01-01T00:00:00Z", TypeArray: []any{"a"}, TypeObject: map[string]any{},
	}
	left, known := sample[operator.Type]
	if !known {
		return operator.Operation == "exists" || operator.Operation == "notExists"
	}
	_, err := Match(Condition{LeftValue: left, RightValue: left, Operator: operator}, Options{})

	return !errors.Is(err, errUnsupported)
}
