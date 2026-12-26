package nodes

import (
	"strings"
	"testing"
)

// A dotted name makes an object for every dot, and the name may come from
// data. A name of any length used to be written, and what read the item next
// went into it object by object until the server ran out of stack.
func TestADottedNameHasABoundOnItsDepth(t *testing.T) {
	t.Parallel()
	object := map[string]any{}
	if err := writeField(object, strings.Repeat("a.", 2000)+"a", 1, true); err == nil || !strings.Contains(err.Error(), "shorter") {
		t.Errorf("writeField() = %v, want a name this deep refused", err)
	}
	if len(object) != 0 {
		t.Errorf("the refused name left %d fields behind", len(object))
	}
	if err := writeField(object, strings.Repeat("a.", 2000)+"a", 1, false); err != nil || len(object) != 1 {
		t.Errorf("without dot notation it is one plain name: %v, %d fields", err, len(object))
	}
	deep := strings.Repeat("b.", 500) + "b"
	if err := writeField(object, deep, 2, true); err != nil {
		t.Fatal(err)
	}
	if value, found := lookupPath(object, deep); !found || value != 2 {
		t.Errorf("read back %v, %v, want 2", value, found)
	}
}
