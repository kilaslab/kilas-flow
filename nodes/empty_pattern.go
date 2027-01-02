package nodes

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

// refuseEmptyPattern stops a write whose like or ilike condition an expression left with
// wildcards alone: %{{ $json.name }}% without a name is %%, which is every row that has a
// value. authored is the conditions as they were written and resolved the same with their
// values; a pattern the author typed is theirs to choose. many are the characters that
// stand for any text in it.
func refuseEmptyPattern(authored, resolved any, many string) error {
	return refuseEmptyPatternAt(authored, resolved, many, false)
}

func refuseEmptyPatternAt(authored, resolved any, many string, computed bool) error {
	computed = computed || expression.IsExpression(authored)
	switch typed := resolved.(type) {
	case []any:
		written, _ := authored.([]any)
		for index, entry := range typed {
			var from any
			if index < len(written) {
				from = written[index]
			}
			if err := refuseEmptyPatternAt(from, entry, many, computed); err != nil {
				return err
			}
		}
	case map[string]any:
		written, _ := authored.(map[string]any)
		if isPatternCondition(typed) {
			for _, key := range []string{"keyValue", "value", "rightValue"} {
				pattern, isText := typed[key].(string)
				if isText && onlyWildcards(pattern, many) && (computed || holdsExpressionMarker(written[key]) || holdsFromAIText(written[key])) {
					return emptyPatternError(pattern)
				}
			}
			return nil
		}
		for key, entry := range typed {
			if err := refuseEmptyPatternAt(written[key], entry, many, computed); err != nil {
				return err
			}
		}
	}
	return nil
}

// refuseEmptyComparison stops a write whose condition an expression left with nothing to
// compare with. Equal to nothing is every row without a value, and not equal to it or
// greater is every row with one, so the write changed rows that the item is not about.
// nullToo is whether null counts as an empty text does: in SQL it matches no row at all.
func refuseEmptyComparison(authored, resolved any, nullToo bool) error {
	return refuseEmptyComparisonAt(authored, resolved, nullToo, false)
}

func refuseEmptyComparisonAt(authored, resolved any, nullToo, computed bool) error {
	computed = computed || expression.IsExpression(authored)
	switch typed := resolved.(type) {
	case []any:
		written, _ := authored.([]any)
		for index, entry := range typed {
			var from any
			if index < len(written) {
				from = written[index]
			}
			if err := refuseEmptyComparisonAt(from, entry, nullToo, computed); err != nil {
				return err
			}
		}
	case map[string]any:
		written, _ := authored.(map[string]any)
		column := firstText(typed, "keyName", "field", "leftValue")
		operator, given := conditionOperator(typed)
		if !given && column != "" {
			operator, given = "eq", true // What a row without an operator means.
		}
		if !given {
			for _, key := range sortedParameterKeys(typed) {
				if err := refuseEmptyComparisonAt(written[key], typed[key], nullToo, computed); err != nil {
					return err
				}
			}
			return nil
		}
		switch operator {
		case "eq", "equals":
			if strings.EqualFold(column, "id") {
				return nil // No row is without one.
			}
		case "neq", "notEquals", "gt", "gte":
		default:
			return nil
		}
		for _, key := range []string{"keyValue", "value", "rightValue"} {
			value, given := typed[key]
			if !given || !emptyText(value) || value == nil && !nullToo {
				continue
			}
			if computed || holdsExpressionMarker(written[key]) || holdsFromAIText(written[key]) {
				return fmt.Errorf("the expression in the condition on %q came to nothing, which would match rows that this item is not about, "+
					"so no row is touched. Check the value before this step, for example with an If. "+
					"To mean an empty value, type the condition without an expression", column)
			}
		}
	}
	return nil
}

// emptyText reports a value that is none: null, or a text with nothing in it.
func emptyText(value any) bool {
	text, isText := value.(string)
	return value == nil || isText && strings.TrimSpace(text) == ""
}

// firstText is the first of these fields that holds a text.
func firstText(row map[string]any, keys ...string) string {
	for _, key := range keys {
		if text, _ := row[key].(string); text != "" {
			return text
		}
	}
	return ""
}

func emptyPatternError(pattern string) error {
	return fmt.Errorf("an expression left only wildcards in a like or ilike pattern. %q matches every row that has a value, "+
		"so no row is touched. Check the value before this step, for example with an If. "+
		"To mean every row, type the pattern without an expression", pattern)
}

// isPatternCondition reads the operator of a condition row in any shape a node stores.
func isPatternCondition(row map[string]any) bool {
	operator, _ := conditionOperator(row)
	return operator == "like" || operator == "ilike"
}

// conditionOperator is the operator of a condition row, and false for what is no such row.
func conditionOperator(row map[string]any) (string, bool) {
	for _, key := range []string{"condition", "operator"} {
		operator := row[key]
		if nested, ok := operator.(map[string]any); ok {
			operator = nested["operation"]
		}
		if name, ok := operator.(string); ok {
			return name, true
		}
	}
	return "", false
}

// onlyWildcards reports whether a pattern holds one of many, the characters that stand
// for any text, and nothing beside them but _ and space.
func onlyWildcards(pattern, many string) bool {
	return strings.ContainsAny(pattern, many) && strings.TrimFunc(pattern, func(r rune) bool {
		return r == '_' || strings.ContainsRune(many, r) || unicode.IsSpace(r)
	}) == ""
}
