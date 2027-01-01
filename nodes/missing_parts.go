package nodes

import (
	"fmt"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

// emptyParts counts the expressions in a text, and those of them that come to nothing for
// an item. Without the value, "cart:{{ $json.customer }}" is "cart:" for everyone.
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
		if err != nil || strings.TrimSpace(textValue(value, "")) == "" {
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
	return fmt.Errorf("the expression in %s came to nothing, which leaves %q for everyone without a value. "+
		"Check the value before this step, for example with an If, or write in the expression what to use instead: {{ $json.id || 'none' }}", label, resolved)
}
