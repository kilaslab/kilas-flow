package n8n

import (
	"maps"
	"os"
	"regexp"
	"slices"
	"testing"
)

// The editor leaves its notice out of the same nodes as the server its warning.
func TestTheEditorKnowsWhichNodesEvaluateBraces(t *testing.T) {
	source, err := os.ReadFile("../../../web/src/lib/workflow-editor/written-as-text.ts")
	if err != nil {
		t.Fatal(err)
	}
	var listed []string
	for _, match := range regexp.MustCompile(`(?m)^\t'(kilasflow\.\w+)',$`).FindAllSubmatch(source, -1) {
		listed = append(listed, string(match[1]))
	}
	slices.Sort(listed)
	if want := slices.Sorted(maps.Keys(evaluatesBraces)); !slices.Equal(listed, want) {
		t.Errorf("the editor lists %v, want %v", listed, want)
	}
}
