package nodes

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

// originsIn is what the expressions in a field were made of for an item, and none for a
// field that is no expression.
func originsIn(authored any, context expression.Context) []expression.Origin {
	if !expression.IsExpression(authored) {
		return nil
	}
	template, _ := authored.(map[string]any)["value"].(string)
	return expression.Origins(template, context)
}

// partIsEmpty reports a text in which an expression came to nothing for an item. Without the
// value, "A{{ $json.row }}:F" is "A:F", and {{ 'A' + $json.row }} is "Aundefined".
func partIsEmpty(authored any, context expression.Context) bool {
	return slices.ContainsFunc(originsIn(authored, context), func(made expression.Origin) bool {
		return made.Blank || made.Missing && !made.Present
	})
}

// cameToNothing reports a text that no value of the item got into, though it was meant to.
// What the author wrote for an item without one is a value: {{ $json.customer || 'guest' }}.
func cameToNothing(origins []expression.Origin) bool {
	asked := false
	for _, made := range origins {
		if made.Present && !made.Blank {
			return false
		}
		asked = asked || made.Missing || made.Blank && made.Asked
	}
	return asked
}

// refuseSharedKey refuses a key that a text beside its expressions left standing when none
// of them had a value, since every item without one would read and write the same key.
// resolved is the key with its values, and label the name of its field.
func refuseSharedKey(authored any, resolved, label string, context expression.Context) error {
	if resolved == "" || !cameToNothing(originsIn(authored, context)) {
		return nil
	}
	return sharedKey(label, resolved)
}

func sharedKey(label, resolved string) error {
	return fmt.Errorf("the expression in %s came to nothing, which leaves %q for everyone without a value. "+
		"Check the value before this step, for example with an If, or write in the expression what to use instead: {{ $json.id || 'none' }}", label, resolved)
}

// lacksPart reports whether a value that is not there went into what a field names, or none
// at all did.
func lacksPart(origins []expression.Origin) bool {
	return cameToNothing(origins) || slices.ContainsFunc(origins, func(made expression.Origin) bool { return made.Missing })
}

// refuseOpenFilter refuses a filter with an expression that lacks a value for the item. What
// it should have matched is left out then, and the search finds everybody's documents. The
// same goes for an empty one that came from the item, unlike {} in the expression itself.
// label is the name of its field.
func refuseOpenFilter(authored, value any, label string, context expression.Context) error {
	if !expression.IsExpression(authored) {
		switch typed := authored.(type) {
		case map[string]any:
			fields, _ := value.(map[string]any)
			for _, key := range slices.Sorted(maps.Keys(typed)) {
				if err := refuseOpenFilter(typed[key], fields[key], label, context); err != nil {
					return err
				}
			}
		case []any:
			entries, _ := value.([]any)
			for index, entry := range typed {
				if index < len(entries) {
					if err := refuseOpenFilter(entry, entries[index], label, context); err != nil {
						return err
					}
				}
			}
		}
		return nil
	}
	origins := originsIn(authored, context)
	asked := slices.ContainsFunc(origins, func(made expression.Origin) bool { return made.Asked })
	if !lacksPart(origins) && !(asked && saysNothing(value)) {
		return nil
	}
	return fmt.Errorf("the expression in %s lacks a value for this item, and the search would find what belongs to others. "+
		"Check the value before this step, for example with an If, or write in the expression what to use instead: {{ $json.id || 'none' }}", label)
}

// saysNothing reports a filter without a condition in it, also as JSON text.
func saysNothing(filter any) bool {
	if text, isText := filter.(string); isText {
		var read any
		if json.Unmarshal([]byte(text), &read) != nil {
			return strings.TrimSpace(text) == ""
		}
		filter = read
	}
	fields, isObject := filter.(map[string]any)
	return filter == nil || isObject && len(fields) == 0
}
