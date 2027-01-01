package nodes_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// Every value in a CSV file is text. A sum of them was 0, without a word.
func TestSummarizeReadsNumbersThatAreText(t *testing.T) {
	t.Parallel()
	all := []any{}
	for _, aggregation := range []string{"sum", "average", "min", "max"} {
		all = append(all, map[string]any{"aggregation": aggregation, "field": "amount"})
	}
	for name, test := range map[string]struct {
		amounts []any
		old     bool
		want    map[string]any
		warned  []string
	}{
		"from a CSV file": {
			[]any{"12500", " 900 ", "0.5", "", nil}, false,
			map[string]any{"sum_amount": 13400.5, "average_amount": 13400.5 / 3, "min_amount": "0.5", "max_amount": "12500"}, nil,
		},
		"numbers and text": {
			[]any{10.0, "-2.5"}, false,
			map[string]any{"sum_amount": 7.5, "average_amount": 3.75, "min_amount": "-2.5", "max_amount": 10.0}, nil,
		},
		"no clear number": {
			[]any{"Rp 5", "0812", 1.0}, false,
			map[string]any{"sum_amount": 1.0, "average_amount": 1.0, "min_amount": 1.0, "max_amount": 1.0},
			[]string{`The sum of "amount" leaves out 2 values that are text, such as "Rp 5". Make them numbers`, `The average of "amount" leaves out 2`, `The min of "amount" leaves out 2`, `The max of "amount" leaves out 2`},
		},
		"two readings": {
			[]any{"1.500"}, false,
			map[string]any{"sum_amount": 0.0, "average_amount": nil, "min_amount": "1.500", "max_amount": "1.500"},
			[]string{`leaves out 1 value that is text, such as "1.500". It can be a decimal or a thousand.`, "average", `The min of "amount" compares texts such as "1.500" as texts`, `The max of "amount" compares`},
		},
		"no numbers": {
			[]any{"b", "a"}, false,
			map[string]any{"sum_amount": 0.0, "average_amount": nil, "min_amount": "a", "max_amount": "b"}, []string{"sum", "average"},
		},
		"a saved step": {
			[]any{"12500", "900"}, true,
			map[string]any{"sum_amount": 0.0, "average_amount": nil, "min_amount": "12500", "max_amount": "900"},
			[]string{`Switch off "Results as before 0.2.0"`, "average"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			ir := flowNode(t, nodes.SummarizeNodeType, map[string]any{"fieldsToSummarize": all})
			if test.old {
				ir.Settings = map[string]any{workflow.OldResultsSetting: true}
			}
			items := make([]workflow.Item, 0, len(test.amounts))
			for _, amount := range test.amounts {
				items = append(items, workflow.Item{JSON: map[string]any{"amount": amount}})
			}
			warned := []string{}
			output, err := flowExecutor(t, nodes.SummarizeExecutorID).Execute(t.Context(), ir, workflow.NodeInput{"main": items},
				engine.Request{Events: func(event engine.NodeEvent) {
					detail := engine.ConsoleDetail{}
					if event.Name == engine.ConsoleEventName && json.Unmarshal(event.Detail, &detail) == nil {
						warned = append(warned, detail.Lines[0].Text)
					}
				}})
			if err != nil {
				t.Fatal(err)
			}
			if got := output[0][0].JSON; !reflect.DeepEqual(got, test.want) {
				t.Errorf("got %v, want %v", got, test.want)
			}
			if len(warned) != len(test.warned) {
				t.Fatalf("warnings = %q, want %d", warned, len(test.warned))
			}
			for index, want := range test.warned {
				if !strings.Contains(warned[index], want) {
					t.Errorf("warning = %q, want %q in it", warned[index], want)
				}
			}
		})
	}
}
