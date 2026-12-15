package conditions

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// The web editor lists, per value type, the operations a condition row can
// pick (OPERATIONS_BY_TYPE in web/src/lib/workflow-editor/conditions.ts). An
// operation listed there that this evaluator refuses for that type would be a
// choice that saves and then fails every run, so the list is read here and
// each entry is run once.
func TestEditorOperationsAllRun(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller refused to say where this test lives")
	}
	source, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", "web", "src", "lib", "workflow-editor", "conditions.ts"))
	if err != nil {
		t.Fatalf("read the editor's operator list: %v", err)
	}
	block := regexp.MustCompile(`(?s)export const OPERATIONS_BY_TYPE[^=]*= \{(.*?)\n\};`).FindSubmatch(source)
	if block == nil {
		t.Fatal("OPERATIONS_BY_TYPE not found in conditions.ts: the list or this parser changed")
	}
	rows := regexp.MustCompile(`(?m)^\s*(\w+): \[([^\]]*)\]`).FindAllSubmatch(block[1], -1)

	operands := map[ValueType][2]any{
		TypeString:   {"abc", "a"},
		TypeNumber:   {2, 1},
		TypeBoolean:  {true, true},
		TypeDateTime: {"2026-01-02T00:00:00Z", "2026-01-01T00:00:00Z"},
		TypeArray:    {[]any{1, 2}, 1},
		TypeObject:   {map[string]any{"a": 1}, nil},
	}
	seen := map[ValueType]bool{}
	for _, row := range rows {
		valueType := ValueType(row[1])
		pair, known := operands[valueType]
		if !known {
			t.Errorf("the editor lists operations for %q, a type this evaluator does not have", valueType)
			continue
		}
		seen[valueType] = true
		operations := regexp.MustCompile(`'(\w+)'`).FindAllSubmatch(row[2], -1)
		if len(operations) == 0 {
			t.Errorf("no operations parsed for %s", valueType)
		}
		for _, operation := range operations {
			condition := Condition{LeftValue: pair[0], RightValue: pair[1], Operator: Operator{Type: valueType, Operation: string(operation[1])}}
			if _, err := Match(condition, Options{CaseSensitive: true}); err != nil && strings.Contains(err.Error(), "is not supported") {
				t.Errorf("the editor offers %s %q, which the evaluator refuses: %v", valueType, operation[1], err)
			}
		}
	}
	for valueType := range operands {
		if !seen[valueType] {
			t.Errorf("the editor lists no operations for %s", valueType)
		}
	}
}
