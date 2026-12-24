package conditions

import (
	"os"
	"regexp"
	"slices"
	"testing"
)

func TestOperationsAreTheOnesMatchRuns(t *testing.T) {
	for valueType, operations := range Operations() {
		for _, operation := range operations {
			if !Supported(Operator{Type: valueType, Operation: operation}) {
				t.Errorf("Operations lists %s %s, which Match refuses", valueType, operation)
			}
		}
	}
	for _, operator := range []Operator{{Type: TypeString, Operation: "zzz"}, {Type: TypeObject, Operation: "gt"}, {Type: "text", Operation: "equals"}} {
		if Supported(operator) {
			t.Errorf("%v counts as supported", operator)
		}
	}

	// Every operation the evaluator names is listed, but for the older
	// spellings of the number comparisons and the words a boolean is read from.
	source, err := os.ReadFile("conditions.go")
	if err != nil {
		t.Fatal(err)
	}
	listed := []string{"larger", "largerEqual", "smaller", "smallerEqual"}
	for _, operations := range Operations() {
		listed = append(listed, operations...)
	}
	for _, line := range regexp.MustCompile(`case ((?:"[a-zA-Z]+",? ?)+):`).FindAllStringSubmatch(string(source), -1) {
		for _, name := range regexp.MustCompile(`[a-zA-Z]+`).FindAllString(line[1], -1) {
			if !slices.Contains(listed, name) {
				t.Errorf("Match has the operation %q, which Operations does not list", name)
			}
		}
	}
}
