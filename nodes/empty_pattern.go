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

func emptyPatternError(pattern string) error {
	return fmt.Errorf("an expression left only wildcards in a like or ilike pattern. %q matches every row that has a value, "+
		"so no row is touched. Check the value before this step, for example with an If. "+
		"To mean every row, type the pattern without an expression", pattern)
}

// isPatternCondition reads the operator of a condition row in any shape a node stores.
func isPatternCondition(row map[string]any) bool {
	for _, key := range []string{"condition", "operator"} {
		operator := row[key]
		if nested, ok := operator.(map[string]any); ok {
			operator = nested["operation"]
		}
		if operator == "like" || operator == "ilike" {
			return true
		}
	}
	return false
}

// onlyWildcards reports whether a pattern holds one of many, the characters that stand
// for any text, and nothing beside them but _ and space.
func onlyWildcards(pattern, many string) bool {
	return strings.ContainsAny(pattern, many) && strings.TrimFunc(pattern, func(r rune) bool {
		return r == '_' || strings.ContainsRune(many, r) || unicode.IsSpace(r)
	}) == ""
}
