package n8n

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

// n8n marks an expression with a leading `=`, and its editor leaves the mark
// on a field somebody switched to an expression and then typed plain text
// into: `=gpt-4o`, `={{ 10 }}`. Those hold one value whatever item arrives, so
// a field this server reads without evaluating it can still be given it.

// isMarkedExpression reports a value n8n evaluates for each item: a string
// under its `=` mark with a {{ }} in it.
func isMarkedExpression(value any) bool {
	text, isText := value.(string)
	return isText && strings.HasPrefix(text, "=") && strings.Contains(text, "{{")
}

// constantValue is the one value a converted parameter has for every item,
// and whether it has one. A plain value is its own; an expression has one when
// it holds no {{ }}, or a single one around a JSON literal.
func constantValue(value any) (any, bool) {
	if !expression.IsExpression(value) {
		return value, true
	}
	template, _ := value.(map[string]any)["value"].(string)
	if !strings.Contains(template, "{{") {
		return template, true
	}
	trimmed := strings.TrimSpace(template)
	bodies, err := expression.Bodies(trimmed)
	if err != nil || len(bodies) != 1 || !strings.HasPrefix(trimmed, "{{") || !strings.HasSuffix(trimmed, "}}") {
		return nil, false
	}
	body := strings.TrimSpace(bodies[0])
	if inner, quoted := strings.CutPrefix(body, "'"); quoted {
		// JavaScript's other quote, read only where nothing in it is special.
		inner, quoted = strings.CutSuffix(inner, "'")
		if quoted && !strings.ContainsAny(inner, `'\\`) {
			return inner, true
		}
	}
	var literal any
	if json.Unmarshal([]byte(body), &literal) != nil {
		return nil, false
	}
	switch literal.(type) {
	case string, float64, bool:
		return literal, true
	}
	return nil, false
}

// constantOrMarker is an n8n value with the mark read: the constant it holds,
// or the expression marker when it has a different value per item.
func constantOrMarker(value any) any {
	converted := fromN8NValue(value)
	if constant, fixed := constantValue(converted); fixed {
		return constant
	}
	return converted
}

// numberOrExpression reads a numeric parameter that n8n may hold as a number,
// as numeric text or as an expression. Reading only the first two dropped the
// third without a word, and the node ran on its own default. ok is false when
// there is nothing here to read as a number.
func numberOrExpression(value any) (any, bool) {
	converted := constantOrMarker(value)
	if expression.IsExpression(converted) {
		return converted, true
	}
	if text, isText := converted.(string); isText {
		return numberInText(strings.TrimSpace(text))
	}
	return numberParameter(map[string]any{"value": converted}, "value")
}

// numberInText reads a number written as text. "NaN" and "Infinity" are not
// numbers here: JSON cannot hold them, and one in a node would keep the whole
// workflow from being saved.
func numberInText(text string) (float64, bool) {
	number, err := strconv.ParseFloat(text, 64)
	return number, err == nil && !math.IsNaN(number) && !math.IsInf(number, 0)
}

// withConstantsSettled replaces every expression marker in a parameter tree
// that has one value for every item with that value, for a node that reads the
// tree without evaluating it.
func withConstantsSettled(value any) any {
	if expression.IsExpression(value) {
		if constant, fixed := constantValue(value); fixed {
			return constant
		}
		return value
	}
	switch typed := value.(type) {
	case map[string]any:
		settled := make(map[string]any, len(typed))
		for key, nested := range typed {
			settled[key] = withConstantsSettled(nested)
		}
		return settled
	case []any:
		settled := make([]any, len(typed))
		for index, nested := range typed {
			settled[index] = withConstantsSettled(nested)
		}
		return settled
	}
	return value
}

// joinedNames is a list of field names as the comma-separated text this
// server's data-shaping nodes store. A name built by an expression makes the
// whole list one template, `id,{{ $json.key }}`, rather than text with an
// n8n `=` in the middle of it.
func joinedNames(names []string) any {
	parts := make([]string, 0, len(names))
	computed := false
	for _, name := range names {
		switch value := constantOrMarker(name).(type) {
		case string:
			parts = append(parts, strings.TrimSpace(value))
		case map[string]any:
			template, _ := value["value"].(string)
			parts = append(parts, strings.TrimSpace(template))
			computed = true
		default:
			parts = append(parts, textOf(value))
		}
	}
	joined := strings.Join(parts, ",")
	if computed {
		return expressionValue(joined)
	}
	return joined
}

// namesOf splits what joinedNames wrote back into n8n's names, each one that
// holds an expression under its `=` again. The commas inside a {{ }} belong
// to the expression.
func namesOf(value any) []string {
	text, _ := value.(string)
	computed := false
	if expression.IsExpression(value) {
		text, _ = value.(map[string]any)["value"].(string)
		computed = true
	}
	var names []string
	start, depth := 0, 0
	add := func(end int) {
		name := strings.TrimSpace(text[start:end])
		if computed && strings.Contains(name, "{{") {
			name = "=" + name
		}
		if name != "" {
			names = append(names, name)
		}
	}
	for index := 0; index < len(text); index++ {
		switch {
		case computed && strings.HasPrefix(text[index:], "{{"):
			depth++
			index++
		case computed && depth > 0 && strings.HasPrefix(text[index:], "}}"):
			depth--
			index++
		case text[index] == ',' && depth == 0:
			add(index)
			start = index + 1
		}
	}
	add(len(text))
	return names
}

// oldResultsLossy is the line of an export about a step saved before 0.2.0, which goes
// on as it did and not as n8n's does.
func oldResultsLossy(field, does string) Lossy {
	return Lossy{Severity: SeverityLossy, Field: field, Reason: "this step was saved before 0.2.0 and " + does}
}

// namesCutLossy is the line of an export about a list of fields that may hold one with
// a comma in its name. This server finds that out from the items, and a file has none.
// Most lists have no such field, so it is written for those of names with spaces in
// them, which is what the columns of a spreadsheet are called.
func namesCutLossy(field string, list any) []Lossy {
	names := namesOf(list)
	if len(names) < 2 || !slices.ContainsFunc(names, func(name string) bool { return strings.Contains(name, " ") && !strings.Contains(name, "{{") }) {
		return nil
	}
	return []Lossy{{Field: field, Reason: fmt.Sprintf("the fields %q were written as %d fields, one for each comma: where a comma is part of a name, put the name together again in n8n",
		strings.Join(names, ", "), len(names))}}
}
