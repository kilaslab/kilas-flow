package property

import (
	"reflect"
	"strings"
)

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
//   - text that is empty or only blank characters (BlankCharacters);
//   - an expression with nothing to evaluate: a blank body, or only empty
//     `{{ }}` placeholders (blankTemplate). An expression with something in
//     it counts as filled: nothing can know at edit time what it gives;
//   - a resource locator that names nothing yet, read as LocatorIsSet reads it;
//   - an empty list, of any element type;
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

// BlankCharacters is every character "blank" text may consist of. It is an
// explicit list, not strings.TrimSpace, because the editor's port must count
// exactly the same characters, and Go's and JavaScript's own notions of white
// space differ: Go's has U+0085 (next line) and JavaScript's has U+FEFF (the
// byte-order mark). This is both: Go's unicode.IsSpace set plus U+FEFF. The
// TypeScript port holds the same list (BLANK_CHARACTERS).
const BlankCharacters = "\t\n\v\f\r \u0085\u00a0\u1680" +
	"\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a" +
	"\u2028\u2029\u202f\u205f\u3000\ufeff"

// blank is the part of the rule every kind shares: nothing, blank text, a
// blank expression, an empty list.
func blank(value any) bool {
	switch typed := value.(type) {
	case nil:
		return true
	case string:
		return blankText(typed)
	case map[string]any:
		if ExpressionMarker(typed) {
			body, _ := typed["value"].(string)
			return blankTemplate(body)
		}
		return false
	}
	// Any list, whatever its element type: a document decoded from JSON holds
	// []any, but a node built in Go ([]string, []map[string]any) is the same
	// empty list.
	list := reflect.ValueOf(value)
	return list.Kind() == reflect.Slice && list.Len() == 0
}

// blankText reports text made of nothing but BlankCharacters.
func blankText(text string) bool {
	return strings.Trim(text, BlankCharacters) == ""
}

// blankTemplate reports an expression body with nothing to evaluate: blank, or
// only `{{ }}` placeholders with blank between the braces, around blank text.
// That is what the editor stores the moment `=` is typed into an empty field
// (`{{  }}`), before anything is written between the braces. A leading `=`,
// the prefix n8n stores an expression with, is not counted as text, so `=`
// alone and `={{ }}` are blank too. A placeholder with anything in it
// (`{{ $json.url }}`) is filled: nothing can know at edit time what it gives.
func blankTemplate(body string) bool {
	rest := strings.TrimPrefix(body, "=")
	for {
		open := strings.Index(rest, "{{")
		if open < 0 {
			break
		}
		length := strings.Index(rest[open+2:], "}}")
		if length < 0 {
			break
		}
		if !blankText(rest[open+2 : open+2+length]) {
			return false
		}
		rest = rest[:open] + rest[open+2+length+2:]
	}
	return blankText(rest)
}

// anyEntry reports a fixedCollection that holds at least one entry. A group
// that holds something other than a list is counted as an entry: it is not
// this rule's business to refuse a malformed shape as "missing".
func anyEntry(groups map[string]any) bool {
	for _, entries := range groups {
		if entries == nil {
			continue
		}
		list := reflect.ValueOf(entries)
		if list.Kind() != reflect.Slice || list.Len() > 0 {
			return true
		}
	}
	return false
}
