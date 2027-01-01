package nodes

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

// emptyParts counts the expressions in a text, and those of them that come to nothing for
// an item. Without the value, "cart:{{ $json.customer }}" is "cart:" for everyone, and
// {{ 'cart:' + $json.customer }} is "cart:undefined".
func emptyParts(authored any, context expression.Context) (empty, all int) {
	marker, _ := authored.(map[string]any)
	if !expression.IsExpression(marker) {
		return 0, 0
	}
	template, _ := marker["value"].(string)
	bodies, err := expression.Bodies(template)
	if err != nil {
		return 0, 0
	}
	for _, body := range bodies {
		value, err := expression.Evaluate("{{"+body+"}}", context)
		if err != nil || strings.TrimSpace(textValue(value, "")) == "" || expression.OnlyText(body, context) {
			empty++
		}
	}
	return empty, len(bodies)
}

// refuseSharedKey refuses a key that a text beside its expressions left standing when none
// of them had a value, since every item without one would read and write the same key.
// resolved is the key with its values, and label the name of its field.
func refuseSharedKey(authored any, resolved, label string, context expression.Context) error {
	if resolved == "" {
		return nil
	}
	if empty, all := emptyParts(authored, context); all == 0 || empty < all {
		return nil
	}
	return sharedKey(label, resolved)
}

func sharedKey(label, resolved string) error {
	return fmt.Errorf("the expression in %s came to nothing, which leaves %q for everyone without a value. "+
		"Check the value before this step, for example with an If, or write in the expression what to use instead: {{ $json.id || 'none' }}", label, resolved)
}

// lacksPart reports whether a value that is not there went into what an expression makes:
// one of the expressions in a text, a part of a text that JavaScript puts together, or a
// member of an object.
func lacksPart(authored any, context expression.Context) bool {
	marker, _ := authored.(map[string]any)
	template, _ := marker["value"].(string)
	missing := false
	context.Missing = &missing
	if _, err := expression.Evaluate(template, context); err != nil || missing {
		return true
	}
	empty, all := emptyParts(authored, context)
	return all > 0 && empty == all
}

// refuseOpenFilter refuses a filter with an expression that lacks a value for the item. What
// it should have matched is left out then, and the search finds everybody's documents. A
// filter that is empty as written says so itself. label is the name of its field.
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
	template, _ := authored.(map[string]any)["value"].(string)
	if !lacksPart(authored, context) && emptyLeaves(filterValue(value)) <= emptyLeaves(filterValue(writtenOut(template))) {
		return nil
	}
	return fmt.Errorf("the expression in %s lacks a value for this item, and the search would find what belongs to others. "+
		"Check the value before this step, for example with an If, or write in the expression what to use instead: {{ $json.id || 'none' }}", label)
}

// writtenOut is a template with a value for each expression, so that what is empty in it was
// written so.
func writtenOut(template string) string {
	runs, err := expression.Runs(template)
	if err != nil {
		return ""
	}
	var text strings.Builder
	for _, run := range runs {
		if run.IsExpression {
			run.Text = "1"
		}
		text.WriteString(run.Text)
	}
	return text.String()
}

// filterValue is a filter that came as JSON text, read. Another text is itself.
func filterValue(value any) any {
	if text, isText := value.(string); isText {
		var read any
		if json.Unmarshal([]byte(text), &read) == nil {
			return read
		}
	}
	return value
}

// emptyLeaves counts the values in a filter that say nothing.
func emptyLeaves(value any) int {
	count := 0
	switch typed := value.(type) {
	case nil:
		return 1
	case string:
		if strings.TrimSpace(typed) == "" {
			return 1
		}
	case map[string]any:
		if len(typed) == 0 {
			return 1
		}
		for _, member := range typed {
			count += emptyLeaves(member)
		}
	case []any:
		if len(typed) == 0 {
			return 1
		}
		for _, entry := range typed {
			count += emptyLeaves(entry)
		}
	}
	return count
}
