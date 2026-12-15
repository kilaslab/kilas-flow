package property

import "strings"

// RequiredValueMissing reports whether a stored value leaves a required
// property unfilled.
//
// It is the one rule for "missing", and the editor's TypeScript is a checked
// port of it (web/src/lib/workflow-editor/required-parameters.ts): both read
// testdata/required.json, so a field the canvas marks as empty is exactly a
// field the compiler refuses, and a field the canvas leaves alone is one the
// compiler accepts. Before this, the compiler counted only an absent or null
// value as missing, so a URL of "" or a locator with nothing chosen passed it
// and failed later, in the node's own validator or in the run.
//
// Missing is:
//   - absent or null;
//   - text that is empty or only spaces;
//   - an expression whose body is empty or only spaces (an expression with a
//     body counts as filled: nothing can know at edit time what it gives);
//   - a resource locator that names nothing yet, read as LocatorIsSet reads it;
//   - an empty list;
//   - a list-valued fixedCollection (MultipleValues) with no entry in any group.
//
// Everything else is filled: a number (0 included), a boolean (false
// included), and any other object, because a collection, a condition set or a
// single-group fixedCollection carries its meaning in its fields, which the
// node's own validator checks.
func RequiredValueMissing(declared PropertyDefinition, value any) bool {
	if blank(value) {
		return true
	}
	if ExpressionMarker(value) {
		return false
	}
	switch declared.Kind {
	case KindResourceLocator:
		locator, ok := ReadLocator(value)
		return !ok || blank(locator.Value)
	case KindFixedCollection:
		if declared.TypeOptions != nil && declared.TypeOptions.MultipleValues {
			if groups, isObject := value.(map[string]any); isObject {
				return !anyEntry(groups)
			}
		}
	}
	return false
}

// blank is the part of the rule every kind shares: nothing, blank text, a
// blank expression, an empty list.
func blank(value any) bool {
	switch typed := value.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(typed) == ""
	case []any:
		return len(typed) == 0
	case map[string]any:
		if ExpressionMarker(typed) {
			body, _ := typed["value"].(string)
			return strings.TrimSpace(body) == ""
		}
	}
	return false
}

// anyEntry reports a fixedCollection that holds at least one entry. A group
// that holds something other than a list is counted as an entry: it is not
// this rule's business to refuse a malformed shape as "missing".
func anyEntry(groups map[string]any) bool {
	for _, entries := range groups {
		switch typed := entries.(type) {
		case nil:
		case []any:
			if len(typed) > 0 {
				return true
			}
		default:
			return true
		}
	}
	return false
}
